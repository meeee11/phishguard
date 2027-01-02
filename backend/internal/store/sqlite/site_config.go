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
