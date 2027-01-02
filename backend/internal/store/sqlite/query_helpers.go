package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"phishguard/internal/secret"
)

const defaultChunkSize = 500

func defaultLimit(limit, def int) int {
	if limit <= 0 {
		return def
	}
	return limit
}

func defaultStr(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func nullIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func escapeLike(value string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(value)
}

func placeholders(n int) string {
	if n <= 0 {
		return "NULL"
	}
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}

func toAnySlice[T any](ids []T) []any {
	out := make([]any, len(ids))
	for i, id := range ids {
		out[i] = id
	}
	return out
}

func chunkedSize[T any](ids []T, size int, fn func(chunk []T) error) error {
	if size <= 0 {
		size = defaultChunkSize
	}
	for start := 0; start < len(ids); start += size {
		if err := fn(ids[start:min(start+size, len(ids))]); err != nil {
			return err
		}
	}
	return nil
}

func chunked[T any](ids []T, fn func(chunk []T) error) error {
	return chunkedSize(ids, chunkSize, fn)
}

func wrapErr(op string, err error) error {
	if err == nil || errors.Is(err, ErrNotFound) {
		return err
	}
	return fmt.Errorf("%s: %w", op, err)
}

func ensureID(id *string) error {
	if *id != "" {
		return nil
	}
	tok, err := secret.Token(128)
	if err != nil {
		return err
	}
	*id = tok
	return nil
}

func scanString(r rowScanner) (string, error) { var s string; return s, r.Scan(&s) }
func scanInt(r rowScanner) (int, error)       { var n int; return n, r.Scan(&n) }

func scanAll[T any](rows *sql.Rows, qerr error, scan func(rowScanner) (T, error)) ([]T, error) {
	if qerr != nil {
		return nil, qerr
	}
	defer rows.Close()
	out := []T{}
	for rows.Next() {
		item, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func queryAll[T any](ctx context.Context, exec sqlExecutor, query string, args []any, scan func(rowScanner) (T, error)) ([]T, error) {
	rows, err := exec.QueryContext(ctx, query, args...)
	return scanAll(rows, err, scan)
}

func forEachRows(rows *sql.Rows, qerr error, fn func(rowScanner) error) error {
	if qerr != nil {
		return qerr
	}
	defer rows.Close()
	for rows.Next() {
		if err := fn(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

func forEachRow(ctx context.Context, exec sqlExecutor, query string, args []any, fn func(rowScanner) error) error {
	rows, err := exec.QueryContext(ctx, query, args...)
	return forEachRows(rows, err, fn)
}

func queryScalar[T any](ctx context.Context, exec sqlExecutor, query string, args ...any) (T, error) {
	var v T
	return v, exec.QueryRowContext(ctx, query, args...).Scan(&v)
}

func queryCount(ctx context.Context, exec sqlExecutor, query string, args ...any) (int, error) {
	return queryScalar[int](ctx, exec, query, args...)
}

func queryStrings(ctx context.Context, exec sqlExecutor, query string, args ...any) ([]string, error) {
	return queryAll(ctx, exec, query, args, scanString)
}

func queryMap[K comparable, V any](ctx context.Context, exec sqlExecutor, query string, args ...any) (map[K]V, error) {
	out := map[K]V{}
	err := forEachRow(ctx, exec, query, args, func(r rowScanner) error {
		var k K
		var v V
		if err := r.Scan(&k, &v); err != nil {
			return err
		}
		out[k] = v
		return nil
	})
	return out, err
}

func execAffected(ctx context.Context, exec sqlExecutor, query string, args ...any) (int64, error) {
	res, err := exec.ExecContext(ctx, query, args...)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func execMustAffect(ctx context.Context, exec sqlExecutor, query string, args ...any) error {
	n, err := execAffected(ctx, exec, query, args...)
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func execOp(ctx context.Context, exec sqlExecutor, op, q string, args ...any) error {
	_, err := exec.ExecContext(ctx, q, args...)
	return wrapErr(op, err)
}

func execRet[T any](ctx context.Context, exec sqlExecutor, v T, op, q string, args ...any) (T, error) {
	if err := execOp(ctx, exec, op, q, args...); err != nil {
		var z T
		return z, err
	}
	return v, nil
}

func execMustRet[T any](ctx context.Context, exec sqlExecutor, v T, op, q string, args ...any) (T, error) {
	if err := execMustAffect(ctx, exec, q, args...); err != nil {
		var z T
		return z, wrapErr(op, err)
	}
	return v, nil
}

func listLikePage[T any](ctx context.Context, exec sqlExecutor, table, cols, orderBy, search string, searchCols []string, page, pageSize int, scan func(rowScanner) (T, error)) ([]T, int, error) {
	var w whereBuilder
	w.like(search, searchCols...)
	where := w.sql()
	return listPage(ctx, exec, `SELECT COUNT(*) FROM `+table+where, `SELECT `+cols+` FROM `+table+where+` ORDER BY `+orderBy, w.args, page, pageSize, scan)
}

func searchLike[T any](ctx context.Context, exec sqlExecutor, table, cols, orderBy, search string, searchCols []string, limit int, scan func(rowScanner) (T, error)) ([]T, error) {
	pat, parts, args := "%"+escapeLike(search)+"%", make([]string, len(searchCols)), make([]any, 0, len(searchCols)+1)
	for i, c := range searchCols {
		parts[i], args = c+` LIKE ? ESCAPE '\'`, append(args, pat)
	}
	return queryAll(ctx, exec, `SELECT `+cols+` FROM `+table+` WHERE `+strings.Join(parts, ` OR `)+` ORDER BY `+orderBy+` LIMIT ?`, append(args, defaultLimit(limit, 10)), scan)
}

func querySet(ctx context.Context, exec sqlExecutor, q string, args ...any) (map[string]struct{}, error) {
	out := map[string]struct{}{}
	return out, forEachRow(ctx, exec, q, args, func(r rowScanner) error {
		var v string
		if err := r.Scan(&v); err != nil {
			return err
		}
		out[v] = struct{}{}
		return nil
	})
}

func queryMultiMap(ctx context.Context, exec sqlExecutor, q string, args ...any) (map[string][]string, error) {
	out := map[string][]string{}
	return out, forEachRow(ctx, exec, q, args, func(r rowScanner) error {
		var k, v string
		if err := r.Scan(&k, &v); err != nil {
			return err
		}
		out[k] = append(out[k], v)
		return nil
	})
}

func deleteByID(ctx context.Context, exec sqlExecutor, table, id string) error {
	return execMustAffect(ctx, exec, "DELETE FROM "+table+" WHERE id = ?", id)
}

func chunkStrings(ids []string, size int, fn func([]string) error) error {
	return chunkedSize(ids, size, fn)
}

type whereBuilder struct {
	conds []string
	args  []any
}

func (w *whereBuilder) add(cond string, args ...any) {
	w.conds = append(w.conds, cond)
	w.args = append(w.args, args...)
}

func (w *whereBuilder) eq(col, val string) {
	if val != "" {
		w.add(col+" = ?", val)
	}
}

func (w *whereBuilder) like(val string, cols ...string) {
	if val == "" || len(cols) == 0 {
		return
	}
	pat := "%" + escapeLike(val) + "%"
	parts := make([]string, len(cols))
	for i, c := range cols {
		parts[i] = c + ` LIKE ? ESCAPE '\'`
		w.args = append(w.args, pat)
	}
	if len(parts) == 1 {
		w.conds = append(w.conds, parts[0])
	} else {
		w.conds = append(w.conds, "("+strings.Join(parts, " OR ")+")")
	}
}

func (w *whereBuilder) in(col string, vals []string) {
	if len(vals) == 0 {
		return
	}
	w.add(col+" IN ("+placeholders(len(vals))+")", toAnySlice(vals)...)
}

func (w *whereBuilder) sql() string {
	if len(w.conds) == 0 {
		return ""
	}
	return " WHERE " + strings.Join(w.conds, " AND ")
}
