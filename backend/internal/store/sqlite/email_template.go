package sqlite

import (
	"context"
	"fmt"
	"strings"

	"phishguard/internal/doctime"
	domaincampaign "phishguard/internal/domain/campaign"
	domaintemplate "phishguard/internal/domain/template"
	"phishguard/internal/secret"
)

type EmailTemplate = domaintemplate.EmailTemplate

const emailTemplateCols = `id, name, type, subject, html_body, text_body, notes, status, link_labels, created_at, updated_at`

func scanEmailTemplate(r rowScanner) (EmailTemplate, error) {
	var t EmailTemplate
	err := r.Scan(&t.ID, &t.Name, &t.Type, &t.Subject, &t.HTMLBody, &t.TextBody, &t.Notes, &t.Status, &t.LinkLabels, &t.CreatedAt, &t.UpdatedAt)
	t.AttachmentIDs = []string{}
	return t, err
}

// SearchEmailTemplates performs a lightweight metadata search without fetching
// HTML/Text bodies, attachment mappings, usage counts, or COUNT(*).
func (s *Store) SearchEmailTemplates(ctx context.Context, search string, limit int) ([]EmailTemplate, error) {
	var w whereBuilder
	w.like(strings.TrimSpace(search), "name", "type", "subject", "notes")
	args := append(append([]any{}, w.args...), defaultLimit(limit, 8))
	list, err := queryAll(ctx, s.reader(ctx),
		`SELECT id, name, type, status FROM email_templates`+w.sql()+` ORDER BY created_at DESC, rowid DESC LIMIT ?`,
		args, func(r rowScanner) (EmailTemplate, error) {
			var t EmailTemplate
			return t, r.Scan(&t.ID, &t.Name, &t.Type, &t.Status)
		})
	return list, wrapErr("search email templates", err)
}

func (s *Store) ListEmailTemplates(ctx context.Context, filterType, status, search string, page, pageSize int) ([]EmailTemplate, int, error) {
	var w whereBuilder
	w.eq("type", filterType)
	w.eq("status", status)
	w.like(strings.TrimSpace(search), "name", "type", "subject", "notes")
	where := w.sql()
	orderBy := resolveOrderBy(ctx, map[string]string{"name": "name", "type": "type", "status": "status", "created_at": "created_at", "updated_at": "updated_at"}, "rowid", "created_at DESC, rowid DESC")
	list, total, err := listPage(ctx, s.reader(ctx), `SELECT COUNT(*) FROM email_templates`+where,
		`SELECT `+emailTemplateCols+` FROM email_templates`+where+` ORDER BY `+orderBy, w.args, page, pageSize,
		scanEmailTemplate)
	if err != nil {
		return nil, 0, err
	}
	ids := make([]string, len(list))
	for i := range list {
		ids[i] = list[i].ID
	}
	attachMap, err := s.loadAttachmentIDs(ctx, ids)
	if err != nil {
		return nil, 0, err
	}
	usage, err := s.loadTemplateUsageCounts(ctx, ids)
	if err != nil {
		return nil, 0, err
	}
	for i := range list {
		if aids, ok := attachMap[list[i].ID]; ok {
			list[i].AttachmentIDs = aids
		}
		list[i].UsageCount = usage[list[i].ID]
	}
	return list, total, nil
}
func (s *Store) loadTemplateUsageCounts(ctx context.Context, templateIDs []string) (map[string]int, error) {
	out := make(map[string]int, len(templateIDs))
	if len(templateIDs) == 0 {
		return out, nil
	}
	err := chunked(templateIDs, func(chunk []string) error {
		part, err := queryMap[string, int](ctx, s.reader(ctx), `SELECT email_template_id, COUNT(*) FROM campaigns WHERE email_template_id IN (`+placeholders(len(chunk))+`) GROUP BY email_template_id`, toAnySlice(chunk)...)
		if err != nil {
			return err
		}
		for k, v := range part {
			out[k] = v
		}
		return nil
	})
	return out, wrapErr("template usage counts", err)
}
func (s *Store) GetEmailTemplate(ctx context.Context, id string) (EmailTemplate, error) {
	t, err := getOne(ctx, s.reader(ctx), `SELECT `+emailTemplateCols+` FROM email_templates WHERE id = ?`, []any{id}, scanEmailTemplate)
	if err != nil {
		return EmailTemplate{}, wrapErr("get email template", err)
	}
	aids, err := s.loadAttachmentIDs(ctx, []string{id})
	if err != nil {
		return EmailTemplate{}, err
	}
	if a, ok := aids[id]; ok {
		t.AttachmentIDs = a
	}
	return t, nil
}
func (s *Store) CreateEmailTemplate(ctx context.Context, t EmailTemplate) (EmailTemplate, error) {
	id, err := secret.Token(128)
	if err != nil {
		return EmailTemplate{}, err
	}
	now := doctime.Now()
	t.ID, t.CreatedAt, t.UpdatedAt, t.Status = id, now, now, defaultStr(t.Status, string(domaincampaign.StatusDraft))
	err = RunInTx(ctx, s.db, func(txCtx context.Context) error {
		if err := execOp(txCtx, s.executor(txCtx), "create email template",
			`INSERT INTO email_templates (`+emailTemplateCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			t.ID, t.Name, t.Type, t.Subject, t.HTMLBody, t.TextBody, t.Notes, t.Status, t.LinkLabels, t.CreatedAt, t.UpdatedAt); err != nil {
			return err
		}
		if len(t.AttachmentIDs) > 0 {
			return wrapErr("create email template attachments", s.setTemplateAttachments(txCtx, t.ID, t.AttachmentIDs))
		}
		return nil
	})
	if err != nil {
		return EmailTemplate{}, err
	}
	return t, nil
}
func (s *Store) UpdateEmailTemplate(ctx context.Context, t EmailTemplate) (EmailTemplate, error) {
	t.UpdatedAt = doctime.Now()
	t.Status = defaultStr(t.Status, string(domaincampaign.StatusDraft))
	err := RunInTx(ctx, s.db, func(txCtx context.Context) error {
		if err := execMustAffect(txCtx, s.executor(txCtx),
			`UPDATE email_templates SET name=?, type=?, subject=?, html_body=?, text_body=?, notes=?, status=?, link_labels=?, updated_at=? WHERE id=?`,
			t.Name, t.Type, t.Subject, t.HTMLBody, t.TextBody, t.Notes, t.Status, t.LinkLabels, t.UpdatedAt, t.ID); err != nil {
			return wrapErr("update email template", err)
		}
		return wrapErr("update email template attachments", s.setTemplateAttachments(txCtx, t.ID, t.AttachmentIDs))
	})
	if err != nil {
		return EmailTemplate{}, err
	}
	return t, nil
}
func (s *Store) DeleteEmailTemplate(ctx context.Context, id string) error {
	n, err := execAffected(ctx, s.executor(ctx), `DELETE FROM email_templates WHERE id = ? AND NOT EXISTS (SELECT 1 FROM campaigns c WHERE c.email_template_id = email_templates.id)`, id)
	if err != nil {
		return fmt.Errorf("delete email template: %w", err)
	}
	if n > 0 {
		return nil
	}
	if used, err := s.CountCampaignsUsingEmailTemplate(ctx, id); err != nil {
		return fmt.Errorf("delete email template: %w", err)
	} else if used > 0 {
		return ErrEmailTemplateInUse
	}
	return ErrNotFound
}
func (s *Store) CountCampaignsUsingEmailTemplate(ctx context.Context, id string) (int, error) {
	return queryCount(ctx, s.reader(ctx), `SELECT COUNT(*) FROM campaigns WHERE email_template_id = ?`, id)
}
func (s *Store) ListEmailTemplateNamesByAttachment(ctx context.Context, attachmentID string) ([]string, error) {
	return queryAll(ctx, s.reader(ctx), `SELECT et.name FROM email_template_attachments eta JOIN email_templates et ON et.id = eta.template_id WHERE eta.attachment_id = ? ORDER BY et.name`, []any{attachmentID}, func(r rowScanner) (string, error) {
		var name string
		return name, r.Scan(&name)
	})
}
func (s *Store) loadAttachmentIDs(ctx context.Context, templateIDs []string) (map[string][]string, error) {
	out := make(map[string][]string, len(templateIDs))
	if len(templateIDs) == 0 {
		return out, nil
	}
	err := chunked(templateIDs, func(chunk []string) error {
		part, err := queryMultiMap(ctx, s.reader(ctx), `SELECT template_id, attachment_id FROM email_template_attachments WHERE template_id IN (`+placeholders(len(chunk))+`)`, toAnySlice(chunk)...)
		if err != nil {
			return err
		}
		for k, v := range part {
			out[k] = v
		}
		return nil
	})
	return out, wrapErr("load attachment IDs", err)
}
func (s *Store) setTemplateAttachments(ctx context.Context, templateID string, ids []string) error {
	ex := s.executor(ctx)
	if _, err := ex.ExecContext(ctx, `DELETE FROM email_template_attachments WHERE template_id = ?`, templateID); err != nil {
		return err
	}
	var vals []string
	args := make([]any, 0, len(ids)*2)
	seen := make(map[string]bool, len(ids))
	for _, aid := range ids {
		aid = strings.TrimSpace(aid)
		if aid != "" && !seen[aid] {
			seen[aid] = true
			vals, args = append(vals, "(?, ?)"), append(args, templateID, aid)
		}
	}
	if len(vals) == 0 {
		return nil
	}
	_, err := ex.ExecContext(ctx, `INSERT INTO email_template_attachments (template_id, attachment_id) VALUES `+strings.Join(vals, ", "), args...)
	return err
}
