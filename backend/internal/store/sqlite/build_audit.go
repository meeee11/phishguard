package sqlite

import (
	"context"
	"encoding/json"
	"fmt"

	"fishtool/internal/doctime"
	domainexetools "fishtool/internal/domain/exetools"
	"fishtool/internal/logutil"
	"fishtool/internal/secret"
)

func (s *Store) WriteBuildAudit(ctx context.Context, a domainexetools.BuildAudit) error {
	id, err := secret.Token(128)
	if err != nil {
		return err
	}
	if !a.CreatedAt.Valid() {
		a.CreatedAt = doctime.Now()
	}
	stepNamesJSON, _ := json.Marshal(a.StepNames)
	attachIDsJSON, _ := json.Marshal(a.AttachmentIDs)
	return execOp(ctx, s.executor(ctx), "write build audit",
		`INSERT INTO build_audits (id, code_template_id, profile_id, step_names, attachment_ids, output_kind, build_kind, payload_id, campaign_id, target_id, result, error_message, duration_ms, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, a.CodeTemplateID, a.ProfileID, string(stepNamesJSON), string(attachIDsJSON), a.OutputKind, a.BuildKind, a.PayloadID, a.CampaignID, a.TargetID, a.Result, a.ErrorMessage, a.DurationMs, a.CreatedAt)
}
func decodeAuditStrings(raw, id, field string) []string {
	var out []string
	if err := json.Unmarshal([]byte(raw), &out); err != nil && field != "" {
		logutil.Warnf("build_audit: unmarshal %s for audit %s: %v", field, id, err)
	}
	if out == nil {
		return []string{}
	}
	return out
}
func (s *Store) ListBuildAudits(ctx context.Context, codeTemplateID, result, q string, page, pageSize int) ([]domainexetools.BuildAudit, int, error) {
	var w whereBuilder
	w.eq("ba.code_template_id", codeTemplateID)
	w.eq("ba.result", result)
	w.like(q, "ba.payload_id", "ba.campaign_id", "COALESCE(ct.name,'')", "COALESCE(c.name,'')")
	where, fromJoin := w.sql(), ` FROM build_audits ba LEFT JOIN code_templates ct ON ct.id = ba.code_template_id LEFT JOIN campaigns c ON c.id = ba.campaign_id`
	return listPage(ctx, s.reader(ctx), `SELECT COUNT(*)`+fromJoin+where,
		`SELECT ba.id, ba.code_template_id, COALESCE(ct.name,''), ba.profile_id, ba.step_names, ba.attachment_ids, ba.output_kind, ba.build_kind, ba.payload_id, ba.campaign_id, COALESCE(c.name,''), ba.target_id, ba.result, ba.error_message, ba.duration_ms, ba.revoked, ba.created_at`+fromJoin+where+` ORDER BY ba.created_at DESC, ba.rowid DESC`,
		w.args, page, pageSize, func(r rowScanner) (domainexetools.BuildAudit, error) {
			var a domainexetools.BuildAudit
			var stepNamesStr, attachIDsStr string
			var revoked int
			if err := r.Scan(&a.ID, &a.CodeTemplateID, &a.CodeTemplateName, &a.ProfileID, &stepNamesStr, &attachIDsStr, &a.OutputKind, &a.BuildKind, &a.PayloadID, &a.CampaignID, &a.CampaignName, &a.TargetID, &a.Result, &a.ErrorMessage, &a.DurationMs, &revoked, &a.CreatedAt); err != nil {
				return domainexetools.BuildAudit{}, err
			}
			a.Revoked, a.StepNames, a.AttachmentIDs = revoked != 0, decodeAuditStrings(stepNamesStr, a.ID, "step_names"), decodeAuditStrings(attachIDsStr, a.ID, "attachment_ids")
			return a, nil
		})
}
func (s *Store) GetBuildAuditByPayloadID(ctx context.Context, payloadID string) (domainexetools.BuildAudit, error) {
	var a domainexetools.BuildAudit
	var stepNamesStr, attachIDsStr string
	var revoked int
	if err := s.reader(ctx).QueryRowContext(ctx,
		`SELECT id, code_template_id, profile_id, step_names, attachment_ids, output_kind, build_kind, payload_id, campaign_id, target_id, result, error_message, duration_ms, revoked, created_at FROM build_audits WHERE payload_id = ? AND result = 'success' AND revoked = 0 ORDER BY created_at DESC, rowid DESC LIMIT 1`,
		payloadID).Scan(&a.ID, &a.CodeTemplateID, &a.ProfileID, &stepNamesStr, &attachIDsStr, &a.OutputKind, &a.BuildKind, &a.PayloadID, &a.CampaignID, &a.TargetID, &a.Result, &a.ErrorMessage, &a.DurationMs, &revoked, &a.CreatedAt); err != nil {
		return domainexetools.BuildAudit{}, fmt.Errorf("get build audit by payload_id: %w", err)
	}
	a.Revoked, a.StepNames, a.AttachmentIDs = revoked != 0, decodeAuditStrings(stepNamesStr, a.ID, ""), decodeAuditStrings(attachIDsStr, a.ID, "")
	return a, nil
}
func (s *Store) RevokeBuildAudit(ctx context.Context, payloadID string) error {
	if payloadID == "" {
		return fmt.Errorf("revoke build audit: empty payload id")
	}
	return execOp(ctx, s.executor(ctx), "revoke build audit", `UPDATE build_audits SET revoked = 1 WHERE payload_id = ? AND result = 'success' AND revoked = 0`, payloadID)
}
func (s *Store) ClaimPayloadSequence(ctx context.Context, payloadID string, session []byte, seq int64) (bool, error) {
	n, err := execAffected(ctx, s.executor(ctx), `UPDATE build_audits SET last_session = ?, last_seq = ? WHERE payload_id = ? AND result = 'success' AND revoked = 0 AND (last_session != ? OR last_seq < ?)`, session, seq, payloadID, session, seq)
	return n == 1, wrapErr("claim payload sequence", err)
}
