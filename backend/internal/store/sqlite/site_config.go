package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"fishtool/internal/doctime"
	domainsite "fishtool/internal/domain/site"
)

const (
	// SiteCFTunnelTokenKeyPrefix is retained only so cmd/fishtool rotate-master-key
	// can still re-encrypt any unmigrated pre-v11 rows in system_settings.
	SiteCFTunnelTokenKeyPrefix = "site_cf_tunnel_token:"
	upsertSystemSettingSQL     = `INSERT INTO system_settings (key, value_json, created_at, updated_at) VALUES (?, ?, ?, ?) ON CONFLICT(key) DO UPDATE SET value_json = excluded.value_json, updated_at = excluded.updated_at`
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
func encodeSiteConfig(cfg domainsite.Config) (string, error) {
	cfg.Normalize()
	if cfg.IsDefault() {
		return "{}", nil
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		return "", fmt.Errorf("marshal site config: %w", err)
	}
	return string(raw), nil
}
func decodeSiteConfig(siteID, raw string) (domainsite.Config, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "{}" {
		return domainsite.Config{}, nil
	}
	var cfg domainsite.Config
	if err := json.Unmarshal([]byte(trimmed), &cfg); err != nil {
		return domainsite.Config{}, fmt.Errorf("decode site config %s: %w", siteID, err)
	}
	cfg.Normalize()
	return cfg, nil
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
