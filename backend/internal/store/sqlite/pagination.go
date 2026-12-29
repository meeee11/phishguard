package sqlite

import (
	"context"
	"database/sql"
	"errors"

	"phishguard/internal/store"
)

const maxPage = 1_000_000

type rowScanner interface{ Scan(dest ...any) error }

func resolveOrderBy(ctx context.Context, allowlist map[string]string, tieBreaker, defaultOrder string) string {
	so, ok := store.SortFromContext(ctx)
	if !ok {
		return defaultOrder
	}
	col, allowed := allowlist[so.By]
	if !allowed {
		return defaultOrder
	}
	dir := "DESC"
	if so.Dir == "asc" {
		dir = "ASC"
	}
	if tieBreaker == "" {
		return col + " " + dir
	}
	return col + " " + dir + ", " + tieBreaker + " " + dir
}

func pageLimitOffset(page, pageSize int) (limit, offset int, paged bool) {
	if pageSize <= 0 {
		return 0, 0, false
	}
	if page < 1 {
		page = 1
	} else if page > maxPage {
		page = maxPage
	}
	return pageSize, (page - 1) * pageSize, true
}

func countIfPaged(ctx context.Context, exec sqlExecutor, query string, args []any, pageSize int) (int, error) {
	if pageSize <= 0 {
		return 0, nil
	}
	return queryCount(ctx, exec, query, args...)
}

func queryPage(ctx context.Context, exec sqlExecutor, query string, args []any, page, pageSize int) (*sql.Rows, bool, error) {
	limit, offset, paged := pageLimitOffset(page, pageSize)
	if !paged {
		rows, err := exec.QueryContext(ctx, query, args...)
		return rows, false, err
	}
	rows, err := exec.QueryContext(ctx, query+` LIMIT ? OFFSET ?`, append(append([]any{}, args...), limit, offset)...)
	return rows, true, err
}

func listPage[T any](ctx context.Context, exec sqlExecutor, countSQL, dataSQL string, args []any, page, pageSize int, scan func(rowScanner) (T, error)) ([]T, int, error) {
	limit, offset, paged := pageLimitOffset(page, pageSize)
	// Skip COUNT(*) entirely for streaming batch callers (e.g. CSV exports) that ignore total.
	if paged && store.SkipCountFromContext(ctx) {
		rows, _, err := queryPage(ctx, exec, dataSQL, args, page, pageSize)
		out, err := scanAll(rows, err, scan)
		if err != nil {
			return nil, 0, err
		}
		return out, len(out), nil
	}
	// Page-1 optimization: fetch limit+1 rows first to skip COUNT(*) when all rows fit on page 1.
	if paged && offset == 0 {
		qArgs := append(append([]any{}, args...), limit+1)
		out, err := queryAll(ctx, exec, dataSQL+` LIMIT ?`, qArgs, scan)
		if err != nil {
			return nil, 0, err
		}
		if len(out) <= limit {
			return out, len(out), nil
		}
		total, err := countIfPaged(ctx, exec, countSQL, args, pageSize)
		if err != nil {
			return nil, 0, err
		}
		return out[:limit], total, nil
	}
	total, err := countIfPaged(ctx, exec, countSQL, args, pageSize)
	if err != nil {
		return nil, 0, err
	}
	if paged && (total == 0 || offset >= total) {
		return []T{}, total, nil
	}
	rows, paged, err := queryPage(ctx, exec, dataSQL, args, page, pageSize)
	out, err := scanAll(rows, err, scan)
	if err != nil {
		return nil, 0, err
	}
	if !paged {
		total = len(out)
	}
	return out, total, nil
}

func getOne[T any](ctx context.Context, exec sqlExecutor, query string, args []any, scan func(rowScanner) (T, error)) (T, error) {
	var zero T
	item, err := scan(exec.QueryRowContext(ctx, query, args...))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return zero, ErrNotFound
		}
		return zero, err
	}
	return item, nil
}
