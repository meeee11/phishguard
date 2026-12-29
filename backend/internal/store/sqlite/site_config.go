package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"phishguard/internal/doctime"
	domainsite "phishguard/internal/domain/site"
)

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
func uniqueNonEmpty(in []string) []string {
	seen, out := make(map[string]struct{}, len(in)), make([]string, 0, len(in))
	for _, v := range in {
		if _, ok := seen[v]; v != "" && !ok {
			seen[v], out = struct{}{}, append(out, v)
		}
	}
	return out
}

type normalizableConfig interface {
	IsDefault() bool
}

func encodeEntityConfig[T normalizableConfig, PT interface {
	*T
	Normalize()
}](cfg T, label string) (string, error) {
	PT(&cfg).Normalize()
	if cfg.IsDefault() {
		return "{}", nil
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		return "", fmt.Errorf("marshal %s: %w", label, err)
	}
	return string(raw), nil
}

func decodeEntityConfig[T any, PT interface {
	*T
	Normalize()
}](id, raw, label string) (T, error) {
	var cfg T
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "{}" {
		return cfg, nil
	}
	if err := json.Unmarshal([]byte(trimmed), &cfg); err != nil {
		return cfg, fmt.Errorf("decode %s %s: %w", label, id, err)
	}
	PT(&cfg).Normalize()
	return cfg, nil
}

func encodeSiteConfig(cfg domainsite.Config) (string, error) {
	return encodeEntityConfig[domainsite.Config, *domainsite.Config](cfg, "site config")
}
func decodeSiteConfig(siteID, raw string) (domainsite.Config, error) {
	return decodeEntityConfig[domainsite.Config, *domainsite.Config](siteID, raw, "site config")
}
func (s *Store) SetSiteCFTunnelToken(ctx context.Context, siteID, encryptedToken string) error {
	enc := strings.TrimSpace(encryptedToken)
	return execOp(ctx, s.executor(ctx), "save site cf tunnel token",
		`UPDATE site_services SET cf_tunnel_token_enc = ?, updated_at = ? WHERE id = ?`, enc, doctime.Now(), siteID)
}
func (s *Store) GetSiteCFTunnelToken(ctx context.Context, siteID string) (string, error) {
	raw, err := queryScalar[string](ctx, s.reader(ctx), `SELECT cf_tunnel_token_enc FROM site_services WHERE id = ?`, siteID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return strings.TrimSpace(raw), wrapErr("get site cf tunnel token", err)
}
