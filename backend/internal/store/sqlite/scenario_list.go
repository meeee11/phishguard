package sqlite

import (
	"context"
	"database/sql"
	"fmt"

	domainflow "fishtool/internal/domain/flow"
	"fishtool/internal/store"
)

type (
	ScenarioListItem = domainflow.ScenarioListItem
	ScenarioStats    = domainflow.ScenarioStats
)

const (
	listScenarioEntryJoin = ` LEFT JOIN scenario_pages ep ON ep.id = COALESCE(NULLIF(s.entry_page_id, ''), (SELECT p.id FROM scenario_pages p WHERE p.scenario_id = s.id ORDER BY p.sort_order ASC, p.created_at ASC, p.rowid ASC LIMIT 1))`
	listScenarioSelectBase = `SELECT s.id, s.name, s.description, s.layout_html, s.theme_css, s.entry_page_id, s.access_policy, s.completion_path, s.status, s.config_json, s.created_at, s.updated_at, (SELECT COUNT(*) FROM scenario_pages p WHERE p.scenario_id = s.id) AS page_count, (SELECT COUNT(*) FROM scenario_transitions t WHERE t.scenario_id = s.id AND t.status != 'deleted') AS transition_count, COALESCE(ep.path, '') AS entry_path`
	listScenarioSelect        = listScenarioSelectBase + `, '' AS entry_html FROM scenarios s` + listScenarioEntryJoin
	listScenarioSelectPreview = listScenarioSelectBase + `, COALESCE(ep.html_content, '') AS entry_html FROM scenarios s` + listScenarioEntryJoin
)

func (s *Store) ListScenarioItems(ctx context.Context, search, status string, page, pageSize int) ([]ScenarioListItem, int, error) {
	var w whereBuilder
	w.add(`s.status != 'deleted'`)
	if search != "" {
		pat := "%" + escapeLike(search) + "%"
		w.add(`(s.name LIKE ? ESCAPE '\' OR s.description LIKE ? ESCAPE '\' OR s.entry_page_id IN (SELECT id FROM scenario_pages WHERE path LIKE ? ESCAPE '\'))`, pat, pat, pat)
	}
	if status == "active" || status == "draft" || status == "archived" {
		w.add(`s.status = ?`, status)
	}
	where := w.sql()
	sel := listScenarioSelect
	if store.ScenarioPreviewFromContext(ctx) {
		sel = listScenarioSelectPreview
	}
	return listPage(ctx, s.reader(ctx), `SELECT COUNT(*) FROM scenarios s`+where,
		sel+where+` ORDER BY s.updated_at DESC, s.rowid DESC`,
		w.args, page, pageSize, func(r rowScanner) (ScenarioListItem, error) {
			var item ScenarioListItem
			var entryPageID sql.NullString
			var cfgJSON string
			if err := r.Scan(&item.ID, &item.Name, &item.Description, &item.LayoutHTML, &item.ThemeCSS, &entryPageID, &item.AccessPolicy, &item.CompletionPath, &item.Status, &cfgJSON, &item.CreatedAt, &item.UpdatedAt, &item.PageCount, &item.TransitionCount, &item.EntryPath, &item.EntryHTML); err != nil {
				return item, err
			}
			item.EntryPageID = entryPageID.String
			cfg, err := decodeScenarioConfig(item.ID, cfgJSON)
			if err != nil {
				return item, err
			}
			item.Config = cfg
			return item, nil
		})
}
func (s *Store) GetScenarioStats(ctx context.Context) (ScenarioStats, error) {
	var st ScenarioStats
	if err := s.cachedQueryRow(ctx,
		`SELECT COUNT(*), COALESCE(SUM(CASE WHEN status = 'active' THEN 1 ELSE 0 END), 0), COALESCE(SUM(CASE WHEN status = 'draft' THEN 1 ELSE 0 END), 0), COALESCE(SUM(CASE WHEN status = 'archived' THEN 1 ELSE 0 END), 0), MAX(updated_at) FROM scenarios WHERE status != 'deleted'`).Scan(
		&st.Total, &st.Active, &st.Draft, &st.Archived, &st.LastUpdatedAt); err != nil {
		return ScenarioStats{}, fmt.Errorf("scenario stats aggregate: %w", err)
	}
	err := s.cachedQueryRow(ctx, `SELECT (SELECT COUNT(*) FROM scenario_pages WHERE scenario_id IN (SELECT id FROM scenarios WHERE status != 'deleted')), (SELECT COUNT(*) FROM scenario_transitions WHERE status != 'deleted' AND scenario_id IN (SELECT id FROM scenarios WHERE status != 'deleted'))`).Scan(&st.Pages, &st.Transitions)
	return st, wrapErr("scenario stats child counts", err)
}
