package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"fishtool/internal/auth"
	"fishtool/internal/doctime"
	domainuser "fishtool/internal/domain/user"
	"fishtool/internal/secret"
	"fishtool/internal/util"
)

type (
	User           = domainuser.User
	Session        = domainuser.Session
	AuditLog       = domainuser.AuditLog
	AuditLogFilter = domainuser.AuditLogFilter
)

const userCols = `id, username, password_hash, status, created_at, updated_at`

func scanUser(r rowScanner) (User, error) {
	var u User
	return u, r.Scan(&u.ID, &u.Username, &u.PasswordHash, &u.Status, &u.CreatedAt, &u.UpdatedAt)
}
func (s *Store) EnsureAdmin(ctx context.Context) (username, password string, err error) {
	var existing, status string
	if err = s.reader(ctx).QueryRowContext(ctx, `SELECT username, status FROM users ORDER BY created_at LIMIT 1`).Scan(&existing, &status); err == nil {
		if status != domainuser.StatusActive {
			return existing, "", fmt.Errorf("%w: %s (status %q)", ErrAdminNotActive, existing, status)
		}
		return existing, "", nil
	} else if !errors.Is(err, sql.ErrNoRows) {
		return "", "", err
	}
	uTok, err := secret.Token(128)
	if err != nil {
		return "", "", err
	}
	if password, err = secret.Token(192); err != nil {
		return "", "", err
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		return "", "", err
	}
	userID, err := secret.Token(128)
	if err != nil {
		return "", "", err
	}
	username, now := "admin-"+uTok[:12], doctime.Now()
	if err := execOp(ctx, s.executor(ctx), "create admin",
		`INSERT INTO users (id, username, password_hash, status, created_at, updated_at) VALUES (?, ?, ?, 'active', ?, ?)`,
		userID, username, hash, now, now); err != nil {
		return "", "", err
	}
	return username, password, nil
}
func (s *Store) GetUserByUsername(ctx context.Context, username string) (User, error) {
	return getOneCached(ctx, s, `SELECT `+userCols+` FROM users WHERE username = ?`, []any{username}, scanUser)
}
func (s *Store) GetAdminUser(ctx context.Context) (User, error) {
	return getOneCached(ctx, s, `SELECT `+userCols+` FROM users WHERE status = ? ORDER BY created_at LIMIT 1`, []any{domainuser.StatusActive}, scanUser)
}
func (s *Store) GetUserByID(ctx context.Context, id string) (User, error) {
	return getOneCached(ctx, s, `SELECT `+userCols+` FROM users WHERE id = ?`, []any{id}, scanUser)
}
func (s *Store) CreateSession(ctx context.Context, userID string, ttl time.Duration) (string, Session, error) {
	token, err := secret.Token(256)
	if err != nil {
		return "", Session{}, err
	}
	sid, err := secret.Token(128)
	if err != nil {
		return "", Session{}, err
	}
	now := doctime.Now()
	sess := Session{ID: sid, UserID: userID, TokenHash: secret.SHA256Hex(token), Status: "active", ExpiresAt: doctime.New(now.Add(ttl)), CreatedAt: now}
	if err := execOp(ctx, s.executor(ctx), "create session",
		`INSERT INTO user_sessions (id, user_id, token_hash, status, expires_at, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		sess.ID, sess.UserID, sess.TokenHash, sess.Status, sess.ExpiresAt, sess.CreatedAt); err != nil {
		return "", Session{}, err
	}
	return token, sess, nil
}
func (s *Store) GetActiveSessionByToken(ctx context.Context, token string) (Session, error) {
	sess, err := getOneCached(ctx, s, `SELECT id, user_id, token_hash, status, expires_at, revoked_at, created_at FROM user_sessions WHERE token_hash = ? AND status = 'active'`,
		[]any{secret.SHA256Hex(token)}, func(r rowScanner) (Session, error) {
			var s Session
			return s, r.Scan(&s.ID, &s.UserID, &s.TokenHash, &s.Status, &s.ExpiresAt, &s.RevokedAt, &s.CreatedAt)
		})
	if err != nil {
		return Session{}, err
	}
	if !sess.ExpiresAt.After(doctime.Now()) {
		return Session{}, ErrSessionExpired
	}
	return sess, nil
}
func (s *Store) RevokeSessionByToken(ctx context.Context, token string) error {
	_, err := s.executor(ctx).ExecContext(ctx, `UPDATE user_sessions SET status = 'revoked', revoked_at = ? WHERE token_hash = ? AND status = 'active'`, doctime.Now(), secret.SHA256Hex(token))
	return err
}
func (s *Store) UpdateUserPassword(ctx context.Context, userID, passwordHash string) error {
	return wrapErr("update user password", execMustAffect(ctx, s.executor(ctx), `UPDATE users SET password_hash = ?, updated_at = ? WHERE id = ?`, passwordHash, doctime.Now(), userID))
}
func (s *Store) RevokeUserSessionsExcept(ctx context.Context, userID, keepSessionID string) error {
	return execOp(ctx, s.executor(ctx), "revoke other sessions", `UPDATE user_sessions SET status = 'revoked', revoked_at = ? WHERE user_id = ? AND status = 'active' AND id <> ?`, doctime.Now(), userID, keepSessionID)
}
func (s *Store) DeleteStaleSessions(ctx context.Context, before doctime.Instant, limit int) (int64, error) {
	if limit <= 0 {
		return 0, nil
	}
	exec := s.executor(ctx)
	n1, err := execAffected(ctx, exec, `DELETE FROM user_sessions WHERE id IN (SELECT id FROM user_sessions WHERE expires_at < ? LIMIT ?)`, before, limit)
	if err != nil {
		return n1, wrapErr("delete stale sessions (expired)", err)
	}
	rem := limit - int(n1)
	if rem <= 0 {
		return n1, nil
	}
	n2, err := execAffected(ctx, exec, `DELETE FROM user_sessions WHERE id IN (SELECT id FROM user_sessions WHERE status = 'revoked' AND revoked_at IS NOT NULL AND revoked_at < ? LIMIT ?)`, before, rem)
	return n1 + n2, wrapErr("delete stale sessions (revoked)", err)
}
func (s *Store) resolveAuditActorUsername(ctx context.Context, actorUserID string) string {
	if actorUserID == "" {
		return ""
	}
	uid, suffix := actorUserID, ""
	if idx := strings.Index(actorUserID, " via mcp:"); idx > 0 {
		uid, suffix = actorUserID[:idx], actorUserID[idx:]
	}
	if uname, err := queryScalar[string](ctx, s.cached(), `SELECT username FROM users WHERE id = ?`, uid); err == nil && uname != "" {
		return uname + suffix
	}
	return ""
}

func (s *Store) WriteAudit(ctx context.Context, actorUserID, action, resourceType, resourceID, metadataJSON, ip, userAgent string) error {
	id, err := secret.OrderedToken()
	if err != nil {
		return err
	}
	actorUsername := s.resolveAuditActorUsername(ctx, actorUserID)
	_, err = s.cachedExec(ctx,
		`INSERT INTO audit_logs (id, actor_user_id, actor_username, action, resource_type, resource_id, metadata_json, ip, user_agent, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, nullIfEmpty(actorUserID), actorUsername, action, resourceType, nullIfEmpty(resourceID), defaultStr(metadataJSON, "{}"), nullIfEmpty(ip), nullIfEmpty(userAgent), doctime.Now())
	return err
}
func (s *Store) PruneAuditLogs(ctx context.Context, before doctime.Instant, limit int) (int64, error) {
	n, err := execAffected(ctx, s.executor(ctx), `DELETE FROM audit_logs WHERE id IN (SELECT id FROM audit_logs WHERE created_at < ? LIMIT ?)`, before, limit)
	return n, wrapErr("prune audit logs", err)
}
const auditActorUsernameExpr = `COALESCE((SELECT CASE
	WHEN INSTR(audit_logs.actor_user_id, ' via mcp:') > 0
		THEN u.username || SUBSTR(audit_logs.actor_user_id, INSTR(audit_logs.actor_user_id, ' via mcp:'))
	ELSE u.username
END FROM users u WHERE u.id = CASE
	WHEN INSTR(audit_logs.actor_user_id, ' via mcp:') > 0
		THEN SUBSTR(audit_logs.actor_user_id, 1, INSTR(audit_logs.actor_user_id, ' via mcp:') - 1)
	ELSE audit_logs.actor_user_id
END), '')`

const auditActorUsernameSelect = `CASE WHEN audit_logs.actor_username != '' THEN audit_logs.actor_username ELSE ` + auditActorUsernameExpr + ` END`

func (s *Store) ListAuditLogs(ctx context.Context, filter AuditLogFilter, page, pageSize int) ([]AuditLog, int, error) {
	where, args := buildAuditLogWhere(filter)
	orderBy := resolveOrderBy(ctx, map[string]string{"created_at": "created_at", "action": "action", "resource_type": "resource_type", "ip": "ip"}, "rowid", "created_at DESC, rowid DESC")
	return listPage(ctx, s.reader(ctx), `SELECT COUNT(*) FROM audit_logs`+where,
		`SELECT id, COALESCE(actor_user_id,''), `+auditActorUsernameSelect+`, action, resource_type, COALESCE(resource_id,''), metadata_json, COALESCE(ip,''), COALESCE(user_agent,''), created_at FROM audit_logs`+where+` ORDER BY `+orderBy,
		args, page, pageSize, func(r rowScanner) (AuditLog, error) {
			var a AuditLog
			return a, r.Scan(&a.ID, &a.ActorUserID, &a.ActorUsername, &a.Action, &a.ResourceType, &a.ResourceID, &a.MetadataJSON, &a.IP, &a.UserAgent, &a.CreatedAt)
		})
}

// SearchAuditLogs uses the trigram FTS5 index for queries >= 3 runes (avoiding
// full-table LIKE scans and discarded COUNT(*) during global search).
func (s *Store) SearchAuditLogs(ctx context.Context, query string, limit int) ([]AuditLog, error) {
	q := strings.TrimSpace(query)
	limit = defaultLimit(limit, 8)
	if q == "" {
		return []AuditLog{}, nil
	}
	if len([]rune(q)) >= 3 {
		ftsQuery := `"` + strings.ReplaceAll(q, `"`, `""`) + `"`
		list, err := queryAllCached(ctx, s,
			`SELECT a.id, COALESCE(a.actor_user_id,''), a.actor_username, a.action, a.resource_type, COALESCE(a.resource_id,''), a.created_at
			FROM audit_logs_fts f JOIN audit_logs a ON a.rowid = f.rowid
			WHERE audit_logs_fts MATCH ?
			ORDER BY a.created_at DESC, a.rowid DESC LIMIT ?`,
			[]any{ftsQuery, limit}, func(r rowScanner) (AuditLog, error) {
				var a AuditLog
				return a, r.Scan(&a.ID, &a.ActorUserID, &a.ActorUsername, &a.Action, &a.ResourceType, &a.ResourceID, &a.CreatedAt)
			})
		if err == nil {
			return list, nil
		}
	}
	pat := "%" + escapeLike(q) + "%"
	list, err := queryAllCached(ctx, s,
		`SELECT id, COALESCE(actor_user_id,''), actor_username, action, resource_type, COALESCE(resource_id,''), created_at
		FROM audit_logs
		WHERE action LIKE ? ESCAPE '\' OR resource_type LIKE ? ESCAPE '\' OR resource_id LIKE ? ESCAPE '\' OR actor_username LIKE ? ESCAPE '\' OR ip LIKE ? ESCAPE '\'
		ORDER BY created_at DESC, rowid DESC LIMIT ?`,
		[]any{pat, pat, pat, pat, pat, limit}, func(r rowScanner) (AuditLog, error) {
			var a AuditLog
			return a, r.Scan(&a.ID, &a.ActorUserID, &a.ActorUsername, &a.Action, &a.ResourceType, &a.ResourceID, &a.CreatedAt)
		})
	return list, wrapErr("search audit logs", err)
}

func buildAuditLogWhere(filter AuditLogFilter) (string, []any) {
	var w whereBuilder
	w.eq("action", strings.TrimSpace(filter.Action))
	w.eq("resource_type", strings.TrimSpace(filter.ResourceType))
	q := strings.TrimSpace(filter.Query)
	if q != "" {
		if len([]rune(q)) >= 3 {
			ftsQuery := `"` + strings.ReplaceAll(q, `"`, `""`) + `"`
			w.add(`rowid IN (SELECT rowid FROM audit_logs_fts WHERE audit_logs_fts MATCH ?)`, ftsQuery)
		} else {
			w.like(q, "action", "resource_type", "resource_id", "ip", "COALESCE(actor_user_id,'')", "actor_username", "COALESCE(metadata_json,'')")
		}
	}
	if t, _, ok := parseAuditLogBound(strings.TrimSpace(filter.From)); ok {
		w.add(`created_at >= ?`, doctime.New(t))
	}
	if t, dateOnly, ok := parseAuditLogBound(strings.TrimSpace(filter.To)); ok {
		if dateOnly {
			w.add(`created_at < ?`, doctime.New(t.AddDate(0, 0, 1)))
		} else {
			w.add(`created_at <= ?`, doctime.New(t))
		}
	}
	return w.sql(), w.args
}
func parseAuditLogBound(raw string) (t time.Time, dateOnly, ok bool) {
	if day, err := time.ParseInLocation("2006-01-02", raw, util.Location()); raw != "" && err == nil {
		return day, true, true
	}
	if ts, err := time.Parse(time.RFC3339Nano, raw); raw != "" && err == nil {
		return ts, false, true
	}
	return time.Time{}, false, false
}
func (s *Store) ListAuditLogFacets(ctx context.Context, filter AuditLogFilter) ([]string, []string, error) {
	query := func(col string, f AuditLogFilter) ([]string, error) {
		where, args := buildAuditLogWhere(f)
		sep := ` WHERE `
		if where != "" {
			sep = ` AND `
		}
		return queryStrings(ctx, s.reader(ctx), `SELECT DISTINCT `+col+` FROM audit_logs`+where+sep+col+` != '' ORDER BY `+col, args...)
	}
	af, rf := filter, filter
	af.Action, rf.ResourceType = "", ""
	actions, err := query("action", af)
	if err != nil {
		return nil, nil, err
	}
	resourceTypes, err := query("resource_type", rf)
	return actions, resourceTypes, err
}
