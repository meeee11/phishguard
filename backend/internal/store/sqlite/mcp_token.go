package sqlite

import (
	"context"

	"fishtool/internal/doctime"
	domainmcp "fishtool/internal/domain/mcp"
	"fishtool/internal/secret"
)

type MCPToken = domainmcp.Token

const mcpTokenColumns = `id, name, token_hash, read_only, created_at, last_used_at, revoked_at`

func instantMS(t doctime.Instant) int64 {
	if t.Valid() {
		return t.UnixMilli()
	}
	return 0
}
func scanMCPToken(rows rowScanner) (MCPToken, error) {
	var t MCPToken
	var readOnly int
	var createdMS, lastUsedMS, revokedMS int64
	if err := rows.Scan(&t.ID, &t.Name, &t.TokenHash, &readOnly, &createdMS, &lastUsedMS, &revokedMS); err != nil {
		return MCPToken{}, err
	}
	t.ReadOnly = readOnly != 0
	t.CreatedAt, _ = doctime.FromMillis(createdMS)
	t.LastUsedAt, _ = doctime.FromMillis(lastUsedMS)
	t.RevokedAt, _ = doctime.FromMillis(revokedMS)
	return t, nil
}
func (s *Store) ListMCPTokens(ctx context.Context) ([]MCPToken, error) {
	out, err := queryAll(ctx, s.reader(ctx), `SELECT `+mcpTokenColumns+` FROM mcp_tokens ORDER BY created_at DESC, rowid DESC`, nil, scanMCPToken)
	return out, wrapErr("list mcp tokens", err)
}
func (s *Store) CreateMCPToken(ctx context.Context, t MCPToken) (MCPToken, error) {
	id, err := secret.Token(128)
	if err != nil {
		return MCPToken{}, err
	}
	t.ID = id
	if !t.CreatedAt.Valid() {
		t.CreatedAt = doctime.Now()
	}
	return execRet(ctx, s.executor(ctx), t, "create mcp token", `INSERT INTO mcp_tokens (`+mcpTokenColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		t.ID, t.Name, t.TokenHash, boolToInt(t.ReadOnly), t.CreatedAt.UnixMilli(), instantMS(t.LastUsedAt), instantMS(t.RevokedAt))
}
func (s *Store) GetMCPTokenByHash(ctx context.Context, tokenHash string) (MCPToken, error) {
	t, err := getOne(ctx, s.reader(ctx), `SELECT `+mcpTokenColumns+` FROM mcp_tokens WHERE token_hash = ?`, []any{tokenHash}, scanMCPToken)
	return t, wrapErr("get mcp token", err)
}
func (s *Store) TouchMCPTokenLastUsed(ctx context.Context, id string, at doctime.Instant) error {
	return execOp(ctx, s.executor(ctx), "touch mcp token", `UPDATE mcp_tokens SET last_used_at = ? WHERE id = ?`, instantMS(at), id)
}
func (s *Store) RevokeMCPToken(ctx context.Context, id string, at doctime.Instant) error {
	return wrapErr("revoke mcp token", execMustAffect(ctx, s.executor(ctx), `UPDATE mcp_tokens SET revoked_at = ? WHERE id = ? AND revoked_at = 0`, instantMS(at), id))
}
