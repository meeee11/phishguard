package sqlite

import (
	"context"
	"encoding/json"
	"strings"

	"fishtool/internal/doctime"
	domainsite "fishtool/internal/domain/site"
)

type SiteCallbackCapture = domainsite.CallbackCapture

const siteCallbackCaptureCols = `id, site_service_id, rule_path, method, request_path, query_json, headers_json, body_preview, body_bytes, body_truncated, content_type, redacted_keys_json, source_ip, user_agent, referer, origin, campaign_id, target_id, token_id, target_email, attributed, created_at`

func scanSiteCallbackCapture(r rowScanner) (SiteCallbackCapture, error) {
	var c SiteCallbackCapture
	var truncated, attributed int
	var redactedRaw string
	err := r.Scan(
		&c.ID, &c.SiteServiceID, &c.RulePath, &c.Method, &c.RequestPath,
		&c.QueryJSON, &c.HeadersJSON, &c.BodyPreview, &c.BodyBytes, &truncated,
		&c.ContentType, &redactedRaw, &c.SourceIP, &c.UserAgent, &c.Referer,
		&c.Origin, &c.CampaignID, &c.TargetID, &c.TokenID, &c.TargetEmail,
		&attributed, &c.CreatedAt,
	)
	if err != nil {
		return c, err
	}
	c.BodyTruncated = truncated != 0
	c.Attributed = attributed != 0
	if strings.TrimSpace(redactedRaw) != "" && redactedRaw != "[]" {
		_ = json.Unmarshal([]byte(redactedRaw), &c.RedactedKeys)
	}
	return c, nil
}

func (s *Store) CreateSiteCallbackCapture(ctx context.Context, item SiteCallbackCapture) (SiteCallbackCapture, error) {
	if err := ensureID(&item.ID); err != nil {
		return item, wrapErr("generate callback capture id", err)
	}
	if !item.CreatedAt.Valid() {
		item.CreatedAt = doctime.Now()
	}
	if strings.TrimSpace(item.QueryJSON) == "" {
		item.QueryJSON = "{}"
	}
	if strings.TrimSpace(item.HeadersJSON) == "" {
		item.HeadersJSON = "{}"
	}
	redactedJSON := "[]"
	if len(item.RedactedKeys) > 0 {
		if b, err := json.Marshal(item.RedactedKeys); err == nil {
			redactedJSON = string(b)
		}
	}
	trunc, attr := 0, 0
	if item.BodyTruncated {
		trunc = 1
	}
	if item.Attributed {
		attr = 1
	}
	return execRet(ctx, s.executor(ctx), item, "create site callback capture",
		`INSERT INTO site_callback_captures (`+siteCallbackCaptureCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		item.ID, item.SiteServiceID, item.RulePath, item.Method, item.RequestPath,
		item.QueryJSON, item.HeadersJSON, item.BodyPreview, item.BodyBytes, trunc,
		item.ContentType, redactedJSON, item.SourceIP, item.UserAgent, item.Referer,
		item.Origin, item.CampaignID, item.TargetID, item.TokenID, item.TargetEmail,
		attr, item.CreatedAt,
	)
}

func (s *Store) ListSiteCallbackCaptures(ctx context.Context, siteID, search, attributedFilter string, page, pageSize int) ([]SiteCallbackCapture, int, error) {
	var w whereBuilder
	w.eq("site_service_id", siteID)
	switch strings.ToLower(strings.TrimSpace(attributedFilter)) {
	case "true", "1", "attributed":
		w.add("attributed = 1")
	case "false", "0", "unattributed":
		w.add("attributed = 0")
	}
	w.like(strings.TrimSpace(search), "request_path", "rule_path", "query_json", "body_preview", "target_email", "source_ip", "origin")
	where := w.sql()
	items, total, err := listPage(
		ctx, s.reader(ctx),
		`SELECT COUNT(*) FROM site_callback_captures`+where,
		`SELECT `+siteCallbackCaptureCols+` FROM site_callback_captures`+where+` ORDER BY created_at DESC, rowid DESC`,
		w.args, page, pageSize, scanSiteCallbackCapture,
	)
	return items, total, wrapErr("list site callback captures", err)
}

func (s *Store) CountSiteCallbackCaptures(ctx context.Context, siteID string) (int, int, error) {
	var total, attributed int
	err := s.reader(ctx).QueryRowContext(ctx,
		`SELECT COUNT(*), COALESCE(SUM(attributed), 0) FROM site_callback_captures WHERE site_service_id = ?`,
		siteID,
	).Scan(&total, &attributed)
	return total, attributed, wrapErr("count site callback captures", err)
}

func (s *Store) DeleteSiteCallbackCapture(ctx context.Context, siteID, captureID string) error {
	return wrapErr("delete site callback capture", execMustAffect(ctx, s.executor(ctx),
		`DELETE FROM site_callback_captures WHERE id = ? AND site_service_id = ?`, captureID, siteID))
}

func (s *Store) ClearSiteCallbackCaptures(ctx context.Context, siteID string) (int64, error) {
	res, err := s.executor(ctx).ExecContext(ctx, `DELETE FROM site_callback_captures WHERE site_service_id = ?`, siteID)
	if err != nil {
		return 0, wrapErr("clear site callback captures", err)
	}
	n, _ := res.RowsAffected()
	return n, nil
}
