package sqlite

import (
	"context"
	"strings"

	"fishtool/internal/doctime"
	domainexetools "fishtool/internal/domain/exetools"
	"fishtool/internal/secret"
	"fishtool/internal/store"
)

type CodeTemplate = domainexetools.CodeTemplate

const (
	defaultCodeTemplateName        = "Default Beacon"
	defaultCodeTemplateDescription = "默认 Windows C++ Beacon 模板，采集系统信息、截图、TCP 回连"
	codeTemplateCols               = `id, name, description, code, server_ip, server_port, web_port, output_name, post_process, post_process_profile_id, created_at, updated_at`
	codeTemplateSummaryCols        = `id, name, description, server_ip, server_port, web_port, output_name, post_process, post_process_profile_id, created_at, updated_at`
)

func scanCodeTemplate(r rowScanner) (CodeTemplate, error) {
	var t CodeTemplate
	return t, r.Scan(&t.ID, &t.Name, &t.Description, &t.Code, &t.ServerIP, &t.ServerPort, &t.WebPort, &t.OutputName, &t.PostProcess, &t.PostProcessProfileID, &t.CreatedAt, &t.UpdatedAt)
}
func scanCodeTemplateSummary(r rowScanner) (CodeTemplate, error) {
	var t CodeTemplate
	return t, r.Scan(&t.ID, &t.Name, &t.Description, &t.ServerIP, &t.ServerPort, &t.WebPort, &t.OutputName, &t.PostProcess, &t.PostProcessProfileID, &t.CreatedAt, &t.UpdatedAt)
}
func (s *Store) SearchCodeTemplates(ctx context.Context, search string, limit int) ([]CodeTemplate, error) {
	return searchLike(ctx, s.reader(ctx), "code_templates", `id, name, description, server_ip, server_port, created_at, updated_at`,
		`created_at DESC, rowid DESC`, search, []string{"name", "description", "server_ip"}, limit,
		func(r rowScanner) (CodeTemplate, error) {
			var t CodeTemplate
			return t, r.Scan(&t.ID, &t.Name, &t.Description, &t.ServerIP, &t.ServerPort, &t.CreatedAt, &t.UpdatedAt)
		})
}
func (s *Store) ListCodeTemplates(ctx context.Context, page, pageSize int) ([]CodeTemplate, int, error) {
	return listLikePage(ctx, s.reader(ctx), "code_templates", codeTemplateSummaryCols, `created_at DESC, rowid DESC`, strings.TrimSpace(store.SearchFilterFromContext(ctx)), []string{"name", "description", "server_ip", "output_name"}, page, pageSize, scanCodeTemplateSummary)
}
func (s *Store) GetCodeTemplate(ctx context.Context, id string) (CodeTemplate, error) {
	t, err := getOne(ctx, s.reader(ctx), `SELECT `+codeTemplateCols+` FROM code_templates WHERE id = ?`, []any{id}, scanCodeTemplate)
	return t, wrapErr("get code template", err)
}
func (s *Store) CreateCodeTemplate(ctx context.Context, t CodeTemplate) (CodeTemplate, error) {
	id, err := secret.Token(128)
	if err != nil {
		return CodeTemplate{}, err
	}
	now := doctime.Now()
	t.ID, t.CreatedAt, t.UpdatedAt = id, now, now
	return execRet(ctx, s.executor(ctx), t, "create code template", `INSERT INTO code_templates (`+codeTemplateCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		t.ID, t.Name, t.Description, t.Code, t.ServerIP, t.ServerPort, t.WebPort, t.OutputName, t.PostProcess, t.PostProcessProfileID, t.CreatedAt, t.UpdatedAt)
}
func (s *Store) UpdateCodeTemplate(ctx context.Context, t CodeTemplate) (CodeTemplate, error) {
	t.UpdatedAt = doctime.Now()
	return execMustRet(ctx, s.executor(ctx), t, "update code template", `UPDATE code_templates SET name=?, description=?, code=?, server_ip=?, server_port=?, web_port=?, output_name=?, post_process=?, post_process_profile_id=?, updated_at=? WHERE id=?`,
		t.Name, t.Description, t.Code, t.ServerIP, t.ServerPort, t.WebPort, t.OutputName, t.PostProcess, t.PostProcessProfileID, t.UpdatedAt, t.ID)
}
func (s *Store) DeleteCodeTemplate(ctx context.Context, id string) error {
	return wrapErr("delete code template", deleteByID(ctx, s.executor(ctx), "code_templates", id))
}
func (s *Store) EnsureDefaultTemplate(ctx context.Context, defaultCode string) error {
	if count, err := queryCount(ctx, s.reader(ctx), `SELECT COUNT(*) FROM code_templates`); err != nil {
		return wrapErr("count code templates", err)
	} else if count > 0 {
		return execOp(ctx, s.executor(ctx), "refresh stale default template",
			`UPDATE code_templates SET code = ?, description = ?, updated_at = ? WHERE name = ? AND description = ? AND ((code LIKE ? AND code LIKE ? AND code NOT LIKE ?) OR (code LIKE '%{{PAYLOAD_ID}}%' AND code LIKE '%upload-screenshot%' AND code NOT LIKE '%X-Beacon-Payload-ID:%') OR (code LIKE '%{{STEP_INIT}}%' AND code LIKE '%{{PAYLOAD_ID}}%' AND code NOT LIKE '%{{TARGET_LABEL}}%') OR (code LIKE '%{{TARGET_LABEL}}%' AND code LIKE '%std::ostringstream%'))`,
			defaultCode, defaultCodeTemplateDescription, doctime.Now(), defaultCodeTemplateName, defaultCodeTemplateDescription, `%{{HAS_PDF}}%`, `%{{PDF_MARKER}}%`, `%{{STEP_INIT}}%`)
	}
	_, err := s.CreateCodeTemplate(ctx, CodeTemplate{Name: defaultCodeTemplateName, Description: defaultCodeTemplateDescription, Code: defaultCode, ServerIP: "127.0.0.1", ServerPort: 443, WebPort: 8080})
	return err
}
