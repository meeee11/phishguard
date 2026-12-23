package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"

	"fishtool/internal/doctime"
	domainflow "fishtool/internal/domain/flow"
	domainsite "fishtool/internal/domain/site"
	"fishtool/internal/store"
)

type (
	Scenario           = domainflow.Scenario
	ScenarioPage       = domainflow.ScenarioPage
	ScenarioTransition = domainflow.ScenarioTransition
	FlowSession        = domainflow.FlowSession
)

const (
	scenarioCols           = `id, name, description, layout_html, theme_css, entry_page_id, access_policy, completion_path, status, config_json, created_at, updated_at`
	scenarioPageCols       = `id, scenario_id, path, title, page_type, html_content, config_json, track_behaviors, require_token, sort_order, status, created_at, updated_at`
	scenarioPageMetaCols   = `id, scenario_id, path, title, page_type, config_json, track_behaviors, require_token, sort_order, status, created_at, updated_at`
	scenarioTransitionCols = `id, scenario_id, from_page_id, trigger_type, trigger_config, conditions_json, priority, action_type, action_config, status, created_at, updated_at`
	flowSessionCols        = `id, page_token_hash, scenario_id, campaign_id, target_id, current_page_id, variables_json, visited_pages, submitted_pages, started_at, last_active_at, finished_at, status`
)

func scanScenario(r rowScanner) (Scenario, error) {
	var sc Scenario
	var entryPageID sql.NullString
	var cfgJSON string
	if err := r.Scan(&sc.ID, &sc.Name, &sc.Description, &sc.LayoutHTML, &sc.ThemeCSS, &entryPageID, &sc.AccessPolicy, &sc.CompletionPath, &sc.Status, &cfgJSON, &sc.CreatedAt, &sc.UpdatedAt); err != nil {
		return sc, err
	}
	sc.EntryPageID = entryPageID.String
	cfg, err := decodeScenarioConfig(sc.ID, cfgJSON)
	if err != nil {
		return sc, err
	}
	sc.Config = cfg
	return sc, nil
}
func scanScenarioPage(r rowScanner) (ScenarioPage, error) {
	var p ScenarioPage
	return p, r.Scan(&p.ID, &p.ScenarioID, &p.Path, &p.Title, &p.PageType, &p.HTMLContent, &p.ConfigJSON, &p.TrackBehaviors, &p.RequireToken, &p.SortOrder, &p.Status, &p.CreatedAt, &p.UpdatedAt)
}
func scanScenarioPageMeta(r rowScanner) (ScenarioPage, error) {
	var p ScenarioPage
	return p, r.Scan(&p.ID, &p.ScenarioID, &p.Path, &p.Title, &p.PageType, &p.ConfigJSON, &p.TrackBehaviors, &p.RequireToken, &p.SortOrder, &p.Status, &p.CreatedAt, &p.UpdatedAt)
}
func scanScenarioTransition(r rowScanner) (ScenarioTransition, error) {
	var t ScenarioTransition
	return t, r.Scan(&t.ID, &t.ScenarioID, &t.FromPageID, &t.TriggerType, &t.TriggerConfig, &t.ConditionsJSON, &t.Priority, &t.ActionType, &t.ActionConfig, &t.Status, &t.CreatedAt, &t.UpdatedAt)
}
func scanFlowSession(r rowScanner) (FlowSession, error) {
	var fs FlowSession
	return fs, r.Scan(&fs.ID, &fs.PageTokenHash, &fs.ScenarioID, &fs.CampaignID, &fs.TargetID, &fs.CurrentPageID, &fs.VariablesJSON, &fs.VisitedPages, &fs.SubmittedPages, &fs.StartedAt, &fs.LastActiveAt, &fs.FinishedAt, &fs.Status)
}
func scanJourneyEvent(r rowScanner) (domainflow.FlowJourneyEvent, error) {
	var ev domainflow.FlowJourneyEvent
	return ev, r.Scan(&ev.Time, &ev.EventType, &ev.IP, &ev.UserAgent, &ev.Metadata)
}
func (s *Store) SearchScenarios(ctx context.Context, search string, limit int) ([]Scenario, error) {
	var w whereBuilder
	w.add(`status!='deleted'`)
	w.like(search, "name", "description")
	args := append(append([]any{}, w.args...), defaultLimit(limit, 8))
	list, err := queryAll(ctx, s.reader(ctx),
		`SELECT id, name, description, status FROM scenarios`+w.sql()+` ORDER BY updated_at DESC, rowid DESC LIMIT ?`,
		args, func(r rowScanner) (Scenario, error) {
			var sc Scenario
			return sc, r.Scan(&sc.ID, &sc.Name, &sc.Description, &sc.Status)
		})
	return list, wrapErr("search scenarios", err)
}

func (s *Store) ListScenarios(ctx context.Context, search string, page, pageSize int) ([]Scenario, int, error) {
	var w whereBuilder
	w.add(`status!='deleted'`)
	w.like(search, "name")
	where := w.sql()
	return listPage(ctx, s.reader(ctx), `SELECT COUNT(*) FROM scenarios`+where,
		`SELECT `+scenarioCols+` FROM scenarios`+where+` ORDER BY created_at DESC, rowid DESC`,
		w.args, page, pageSize, scanScenario)
}
func (s *Store) GetScenario(ctx context.Context, id string) (Scenario, error) {
	return getOne(ctx, s.reader(ctx), `SELECT `+scenarioCols+` FROM scenarios WHERE id=? AND status!='deleted'`, []any{id}, scanScenario)
}
func (s *Store) CreateScenario(ctx context.Context, sc Scenario) (Scenario, error) {
	if err := ensureID(&sc.ID); err != nil {
		return sc, fmt.Errorf("generate scenario id: %w", err)
	}
	now := doctime.Now()
	sc.CreatedAt, sc.UpdatedAt, sc.AccessPolicy, sc.Status = now, now, defaultStr(sc.AccessPolicy, "visited_or_current"), defaultStr(sc.Status, "active")
	sc.Config.Normalize()
	cfgJSON, err := encodeScenarioConfig(sc.Config)
	if err != nil {
		return sc, err
	}
	return execRet(ctx, s.executor(ctx), sc, "create scenario", `INSERT INTO scenarios (`+scenarioCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		sc.ID, sc.Name, sc.Description, sc.LayoutHTML, sc.ThemeCSS, sc.EntryPageID, sc.AccessPolicy, sc.CompletionPath, sc.Status, cfgJSON, sc.CreatedAt, sc.UpdatedAt)
}
func (s *Store) UpdateScenario(ctx context.Context, sc Scenario) (Scenario, error) {
	sc.UpdatedAt = doctime.Now()
	sc.Config.Normalize()
	cfgJSON, err := encodeScenarioConfig(sc.Config)
	if err != nil {
		return sc, err
	}
	return execMustRet(ctx, s.executor(ctx), sc, "update scenario", `UPDATE scenarios SET name=?, description=?, layout_html=?, theme_css=?, entry_page_id=?, access_policy=?, completion_path=?, status=?, config_json=?, updated_at=? WHERE id=? AND status!='deleted'`,
		sc.Name, sc.Description, sc.LayoutHTML, sc.ThemeCSS, sc.EntryPageID, sc.AccessPolicy, sc.CompletionPath, sc.Status, cfgJSON, sc.UpdatedAt, sc.ID)
}
func siteIDsUsingScenario(ctx context.Context, exec sqlExecutor, id string) ([]string, error) {
	return queryStrings(ctx, exec, `SELECT DISTINCT site_id FROM site_scenario_bindings WHERE scenario_id = ?`, id)
}
func (s *Store) CountSitesUsingScenario(ctx context.Context, id string) (int, error) {
	return queryCount(ctx, s.reader(ctx), `SELECT COUNT(DISTINCT site_id) FROM site_scenario_bindings WHERE scenario_id = ?`, id)
}

func (s *Store) ListSitesUsingScenario(ctx context.Context, scenarioID string) ([]store.ScenarioBoundSite, error) {
	out, err := queryAll(ctx, s.reader(ctx),
		`SELECT DISTINCT ss.id, ss.name, ss.status FROM site_scenario_bindings b
		JOIN site_services ss ON ss.id = b.site_id
		WHERE b.scenario_id = ?
		ORDER BY ss.name ASC`, []any{scenarioID}, func(r rowScanner) (store.ScenarioBoundSite, error) {
			var b store.ScenarioBoundSite
			return b, r.Scan(&b.ID, &b.Name, &b.Status)
		})
	return out, wrapErr("list sites using scenario", err)
}
func (s *Store) DeleteScenario(ctx context.Context, id string) error {
	now := doctime.Now()
	return RunInTx(ctx, s.db, func(txCtx context.Context) error {
		exec := s.executor(txCtx)
		if err := execOp(txCtx, exec, "clear scenario site references", `UPDATE site_services SET scenario_id='', updated_at=? WHERE scenario_id=?`, now, id); err != nil {
			return err
		}
		type mountUpdate struct {
			siteID string
			rawCfg string
		}
		var mountUpdates []mountUpdate
		if err := forEachRow(txCtx, exec,
			`SELECT ss.id, ss.config_json FROM site_services ss WHERE ss.id IN (SELECT DISTINCT site_id FROM site_scenario_bindings WHERE scenario_id = ? AND path_prefix != '')`,
			[]any{id}, func(r rowScanner) error {
				var siteID, raw string
				if err := r.Scan(&siteID, &raw); err != nil {
					return err
				}
				cfg, derr := decodeSiteConfig(siteID, raw)
				if derr != nil || len(cfg.Mounts) == 0 {
					return nil
				}
				filtered := cfg.Mounts[:0]
				changed := false
				for _, m := range cfg.Mounts {
					if m.Kind == domainsite.MountKindScenario && m.ScenarioID == id {
						changed = true
						continue
					}
					filtered = append(filtered, m)
				}
				if !changed {
					return nil
				}
				cfg.Mounts = filtered
				encoded, eerr := encodeSiteConfig(cfg)
				if eerr != nil {
					return eerr
				}
				mountUpdates = append(mountUpdates, mountUpdate{siteID: siteID, rawCfg: encoded})
				return nil
			}); err != nil {
			return fmt.Errorf("clear scenario mount references: %w", err)
		}
		for _, u := range mountUpdates {
			if err := execOp(txCtx, exec, "clear scenario mount reference", `UPDATE site_services SET config_json=?, updated_at=? WHERE id=?`, u.rawCfg, now, u.siteID); err != nil {
				return err
			}
		}
		if err := execOp(txCtx, exec, "clear scenario bindings", `DELETE FROM site_scenario_bindings WHERE scenario_id = ?`, id); err != nil {
			return err
		}
		if err := execMustAffect(txCtx, exec, `UPDATE scenarios SET status='deleted', entry_page_id='', layout_html='', theme_css='', config_json='{}', updated_at=? WHERE id=? AND status!='deleted'`, now, id); err != nil {
			return wrapErr("delete scenario", err)
		}
		if err := execOp(txCtx, exec, "delete scenario transitions", `DELETE FROM scenario_transitions WHERE scenario_id = ?`, id); err != nil {
			return err
		}
		if err := execOp(txCtx, exec, "delete scenario pages", `DELETE FROM scenario_pages WHERE scenario_id = ?`, id); err != nil {
			return err
		}
		return execOp(txCtx, exec, "delete scenario snapshot", `DELETE FROM scenario_published_snapshots WHERE scenario_id = ?`, id)
	})
}
func (s *Store) ListScenarioPages(ctx context.Context, scenarioID string) ([]ScenarioPage, int, error) {
	list, err := queryAll(ctx, s.reader(ctx), `SELECT `+scenarioPageCols+` FROM scenario_pages WHERE scenario_id=? ORDER BY sort_order ASC, created_at ASC, rowid ASC`, []any{scenarioID}, scanScenarioPage)
	return list, len(list), wrapErr("list scenario pages", err)
}
func (s *Store) ListScenarioPagesMeta(ctx context.Context, scenarioID string) ([]ScenarioPage, int, error) {
	list, err := queryAllCached(ctx, s, `SELECT `+scenarioPageMetaCols+` FROM scenario_pages WHERE scenario_id=? ORDER BY sort_order ASC, created_at ASC, rowid ASC`, []any{scenarioID}, scanScenarioPageMeta)
	return list, len(list), wrapErr("list scenario pages meta", err)
}
func (s *Store) GetScenarioPage(ctx context.Context, id string) (ScenarioPage, error) {
	return getOne(ctx, s.reader(ctx), `SELECT `+scenarioPageCols+` FROM scenario_pages WHERE id=?`, []any{id}, scanScenarioPage)
}
func (s *Store) GetScenarioPageByPath(ctx context.Context, scenarioID, path string) (ScenarioPage, error) {
	return getOne(ctx, s.reader(ctx), `SELECT `+scenarioPageCols+` FROM scenario_pages WHERE scenario_id=? AND path=?`, []any{scenarioID, strings.Trim(strings.TrimSpace(path), "/")}, scanScenarioPage)
}
func (s *Store) DeleteScenarioPage(ctx context.Context, id string) error {
	now := doctime.Now()
	return RunInTx(ctx, s.db, func(txCtx context.Context) error {
		exec := s.executor(txCtx)
		if err := wrapErr("delete scenario page", execMustAffect(txCtx, exec, `DELETE FROM scenario_pages WHERE id=?`, id)); err != nil {
			return err
		}
		_, err := exec.ExecContext(txCtx, `UPDATE scenarios SET entry_page_id='', updated_at=? WHERE entry_page_id=?`, now, id)
		return wrapErr("clear deleted entry page reference", err)
	})
}
func (s *Store) CreateScenarioPage(ctx context.Context, p ScenarioPage) (ScenarioPage, error) {
	if err := ensureID(&p.ID); err != nil {
		return p, fmt.Errorf("generate page id: %w", err)
	}
	now := doctime.Now()
	p.CreatedAt, p.UpdatedAt, p.PageType, p.ConfigJSON, p.Status = now, now, defaultStr(p.PageType, "form"), defaultStr(p.ConfigJSON, "{}"), defaultStr(p.Status, "active")
	return execRet(ctx, s.executor(ctx), p, "create scenario page", `INSERT INTO scenario_pages (`+scenarioPageCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		p.ID, p.ScenarioID, p.Path, p.Title, p.PageType, p.HTMLContent, p.ConfigJSON, p.TrackBehaviors, p.RequireToken, p.SortOrder, p.Status, p.CreatedAt, p.UpdatedAt)
}
func (s *Store) UpdateScenarioPage(ctx context.Context, p ScenarioPage) (ScenarioPage, error) {
	p.UpdatedAt = doctime.Now()
	return execMustRet(ctx, s.executor(ctx), p, "update scenario page", `UPDATE scenario_pages SET path=?, title=?, page_type=?, html_content=?, config_json=?, track_behaviors=?, require_token=?, sort_order=?, status=?, updated_at=? WHERE id=?`,
		p.Path, p.Title, p.PageType, p.HTMLContent, p.ConfigJSON, p.TrackBehaviors, p.RequireToken, p.SortOrder, p.Status, p.UpdatedAt, p.ID)
}
func (s *Store) UpdateScenarioPagesOrder(ctx context.Context, scenarioID string, ids []string) error {
	if strings.TrimSpace(scenarioID) == "" {
		return ErrNotFound
	}
	if len(ids) > 400 {
		return fmt.Errorf("reorder scenario pages: too many pages")
	}
	seen := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		if strings.TrimSpace(id) == "" {
			return fmt.Errorf("reorder scenario pages: empty page id")
		}
		if _, exists := seen[id]; exists {
			return fmt.Errorf("reorder scenario pages: duplicate page id %s", id)
		}
		seen[id] = struct{}{}
	}
	return RunInTx(ctx, s.db, func(txCtx context.Context) error {
		active, err := querySet(txCtx, s.reader(txCtx), `SELECT id FROM scenario_pages WHERE scenario_id=?`, scenarioID)
		if err != nil {
			return fmt.Errorf("reorder scenario pages list: %w", err)
		}
		if len(active) != len(ids) {
			return ErrNotFound
		}
		for _, id := range ids {
			if _, ok := active[id]; !ok {
				return ErrNotFound
			}
		}
		if len(ids) == 0 {
			return nil
		}
		caseParts, args := make([]string, len(ids)), make([]any, 0, len(ids)*3+2)
		for i, id := range ids {
			caseParts[i], args = `WHEN ? THEN ?`, append(args, id, i)
		}
		n, err := execAffected(txCtx, s.executor(txCtx),
			`UPDATE scenario_pages SET sort_order = CASE id `+strings.Join(caseParts, " ")+` END, updated_at = ? WHERE scenario_id = ? AND id IN (`+placeholders(len(ids))+`)`,
			append(append(args, doctime.Now(), scenarioID), toAnySlice(ids)...)...)
		if err != nil {
			return fmt.Errorf("reorder scenario pages: %w", err)
		}
		if n != int64(len(ids)) {
			return ErrNotFound
		}
		return nil
	})
}
func (s *Store) ListScenarioTransitions(ctx context.Context, pageID string) ([]ScenarioTransition, int, error) {
	list, err := queryAll(ctx, s.reader(ctx), `SELECT `+scenarioTransitionCols+` FROM scenario_transitions WHERE from_page_id=? AND status!='deleted' ORDER BY priority DESC`, []any{pageID}, scanScenarioTransition)
	return list, len(list), wrapErr("list transitions", err)
}
func (s *Store) GetScenarioTransition(ctx context.Context, id string) (ScenarioTransition, error) {
	return getOne(ctx, s.reader(ctx), `SELECT `+scenarioTransitionCols+` FROM scenario_transitions WHERE id=? AND status!='deleted'`, []any{id}, scanScenarioTransition)
}
func (s *Store) DeleteScenarioTransition(ctx context.Context, id string) error {
	return wrapErr("delete transition", execMustAffect(ctx, s.executor(ctx), `UPDATE scenario_transitions SET status='deleted', updated_at=? WHERE id=? AND status!='deleted'`, doctime.Now(), id))
}
func (s *Store) ListAllScenarioTransitions(ctx context.Context, scenarioID string) ([]ScenarioTransition, error) {
	list, err := queryAll(ctx, s.reader(ctx), `SELECT `+scenarioTransitionCols+` FROM scenario_transitions WHERE scenario_id=? AND status!='deleted' ORDER BY priority DESC`, []any{scenarioID}, scanScenarioTransition)
	return list, wrapErr("list all transitions", err)
}
func (s *Store) CreateScenarioTransition(ctx context.Context, t ScenarioTransition) (ScenarioTransition, error) {
	if err := ensureID(&t.ID); err != nil {
		return t, fmt.Errorf("generate transition id: %w", err)
	}
	now := doctime.Now()
	t.CreatedAt, t.UpdatedAt, t.Status, t.TriggerConfig, t.ConditionsJSON, t.ActionConfig = now, now, defaultStr(t.Status, "active"), defaultStr(t.TriggerConfig, "{}"), defaultStr(t.ConditionsJSON, "{}"), defaultStr(t.ActionConfig, "{}")
	return execRet(ctx, s.executor(ctx), t, "create transition", `INSERT INTO scenario_transitions (`+scenarioTransitionCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		t.ID, t.ScenarioID, t.FromPageID, t.TriggerType, t.TriggerConfig, t.ConditionsJSON, t.Priority, t.ActionType, t.ActionConfig, t.Status, t.CreatedAt, t.UpdatedAt)
}
func (s *Store) UpdateScenarioTransition(ctx context.Context, t ScenarioTransition) (ScenarioTransition, error) {
	t.UpdatedAt = doctime.Now()
	return execMustRet(ctx, s.executor(ctx), t, "update transition", `UPDATE scenario_transitions SET trigger_type=?, trigger_config=?, conditions_json=?, priority=?, action_type=?, action_config=?, status=?, updated_at=? WHERE id=? AND status!='deleted'`,
		t.TriggerType, t.TriggerConfig, t.ConditionsJSON, t.Priority, t.ActionType, t.ActionConfig, t.Status, t.UpdatedAt, t.ID)
}
func (s *Store) CreateFlowSession(ctx context.Context, fs FlowSession) (FlowSession, error) {
	if err := ensureID(&fs.ID); err != nil {
		return fs, fmt.Errorf("generate session id: %w", err)
	}
	now := doctime.Now()
	if !fs.StartedAt.Valid() {
		fs.StartedAt = now
	}
	if !fs.LastActiveAt.Valid() {
		fs.LastActiveAt = now
	}
	fs.Status, fs.VariablesJSON, fs.VisitedPages, fs.SubmittedPages = defaultStr(fs.Status, "active"), defaultStr(fs.VariablesJSON, "{}"), defaultStr(fs.VisitedPages, "[]"), defaultStr(fs.SubmittedPages, "[]")
	return execRet(ctx, s.cached(), fs, "create flow session",
		`INSERT INTO flow_sessions (id, page_token_hash, scenario_id, campaign_id, target_id, current_page_id, variables_json, visited_pages, submitted_pages, started_at, last_active_at, status) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		fs.ID, fs.PageTokenHash, fs.ScenarioID, fs.CampaignID, fs.TargetID, fs.CurrentPageID, fs.VariablesJSON, fs.VisitedPages, fs.SubmittedPages, fs.StartedAt, fs.LastActiveAt, fs.Status)
}
func (s *Store) GetFlowSessionByToken(ctx context.Context, tokenHash string) (FlowSession, error) {
	return getOneCached(ctx, s, `SELECT `+flowSessionCols+` FROM flow_sessions WHERE page_token_hash=?`, []any{tokenHash}, scanFlowSession)
}
func (s *Store) GetFlowSessionByTarget(ctx context.Context, targetID string) (FlowSession, error) {
	return getOneCached(ctx, s, `SELECT `+flowSessionCols+` FROM flow_sessions WHERE target_id=? ORDER BY last_active_at DESC LIMIT 1`, []any{targetID}, scanFlowSession)
}
func (s *Store) UpdateFlowSession(ctx context.Context, fs FlowSession) (FlowSession, error) {
	fs.LastActiveAt = doctime.Now()
	return execMustRet(ctx, s.cached(), fs, "update flow session", `UPDATE flow_sessions SET current_page_id=?, variables_json=?, visited_pages=?, submitted_pages=?, last_active_at=?, status=? WHERE id=? AND status='active'`,
		fs.CurrentPageID, fs.VariablesJSON, fs.VisitedPages, fs.SubmittedPages, fs.LastActiveAt, fs.Status, fs.ID)
}
func (s *Store) FinishFlowSession(ctx context.Context, id, status string) error {
	now := doctime.Now()
	return wrapErr("finish flow session", execMustAffect(ctx, s.cached(), `UPDATE flow_sessions SET status=?, finished_at=?, last_active_at=? WHERE id=? AND status='active'`, status, now, now, id))
}
func (s *Store) BatchExpireFlowSessions(ctx context.Context, before doctime.Instant, limit int) ([]string, error) {
	limit, now := defaultLimit(limit, 200), doctime.Now()
	var hashes []string
	err := RunInTx(ctx, s.db, func(txctx context.Context) error {
		var ids []any
		if err := forEachRow(txctx, s.reader(txctx), `SELECT id, page_token_hash FROM flow_sessions WHERE status='active' AND last_active_at < ? LIMIT ?`,
			[]any{before, limit}, func(r rowScanner) error {
				var id, hash string
				if err := r.Scan(&id, &hash); err != nil {
					return err
				}
				ids, hashes = append(ids, id), append(hashes, hash)
				return nil
			}); err != nil {
			return fmt.Errorf("list expired sessions for batch: %w", err)
		}
		if len(ids) == 0 {
			return nil
		}
		_, err := s.executor(txctx).ExecContext(txctx, `UPDATE flow_sessions SET status='expired', finished_at=?, last_active_at=? WHERE status='active' AND id IN (`+placeholders(len(ids))+`)`, append([]any{now, now}, ids...)...)
		return err
	})
	return hashes, err
}
func (s *Store) queryFlowJourney(ctx context.Context, col, val, op string) ([]domainflow.FlowJourneyEvent, int, error) {
	const cols = `created_at, event_type, ip, user_agent, metadata_json`
	events, err := queryAllCached(ctx, s, `SELECT `+cols+` FROM campaign_events WHERE `+col+` = ? ORDER BY created_at ASC`, []any{val}, scanJourneyEvent)
	return events, len(events), wrapErr(op, err)
}
func (s *Store) GetFlowJourney(ctx context.Context, tokenHash string) ([]domainflow.FlowJourneyEvent, int, error) {
	tokenID, err := queryScalar[string](ctx, s.cached(), `SELECT id FROM campaign_tracking_tokens WHERE token_hash = ?`, tokenHash)
	if errors.Is(err, sql.ErrNoRows) {
		return []domainflow.FlowJourneyEvent{}, 0, nil
	}
	if err != nil {
		return nil, 0, fmt.Errorf("flow journey token lookup: %w", err)
	}
	return s.queryFlowJourney(ctx, "token_id", tokenID, "flow journey")
}
func (s *Store) GetFlowJourneyByTarget(ctx context.Context, targetID string) ([]domainflow.FlowJourneyEvent, int, error) {
	return s.queryFlowJourney(ctx, "target_id", targetID, "flow journey by target")
}
func (s *Store) GetPageFunnel(ctx context.Context, campaignID string) ([]domainflow.PageFunnelRow, error) {
	const q = `SELECT e.path AS page_path,
		COUNT(DISTINCT CASE WHEN e.event_type='page_visited' THEN e.target_id END) AS visits,
		COUNT(DISTINCT CASE WHEN e.event_type='form_submitted' THEN e.target_id END) AS submissions
		FROM campaign_events e INDEXED BY idx_perf_ce_page_flow
		JOIN campaign_targets ct ON ct.id = e.target_id AND ct.status = 'active'
		WHERE e.campaign_id = ? AND e.event_type IN ('page_visited','form_submitted') AND e.scanner_suspected = 0 AND e.invalid_token_suspected = 0
		GROUP BY e.path HAVING visits > 0 ORDER BY MIN(CASE WHEN e.event_type='page_visited' THEN e.created_at END) ASC`
	funnel, err := queryAllCached(ctx, s, q, []any{campaignID}, func(r rowScanner) (domainflow.PageFunnelRow, error) {
		var row domainflow.PageFunnelRow
		return row, r.Scan(&row.PagePath, &row.Visits, &row.Submissions)
	})
	if err != nil {
		return nil, fmt.Errorf("page funnel: %w", err)
	}
	paths := make([]string, len(funnel))
	for i, r := range funnel {
		paths[i] = r.PagePath
	}
	titles := resolvePageTitles(ctx, s.reader(ctx), campaignID, paths)
	for i := range funnel {
		funnel[i].PageTitle = titles[funnel[i].PagePath]
	}
	return funnel, nil
}
func resolvePageTitles(ctx context.Context, q sqlExecutor, campaignID string, paths []string) map[string]string {
	titles := map[string]string{}
	if len(paths) == 0 {
		return titles
	}
	wanted := make(map[string]bool, len(paths))
	for _, p := range paths {
		wanted[strings.Trim(p, "/")] = true
	}
	_ = forEachRow(ctx, q,
		`SELECT b.path_prefix, p.path, COALESCE(p.title, '')
		FROM campaigns c
		JOIN site_scenario_bindings b ON b.site_id = c.site_service_id
		JOIN scenario_pages p ON p.scenario_id = b.scenario_id
		WHERE c.id = ?
		ORDER BY b.path_prefix ASC`,
		[]any{campaignID}, func(r rowScanner) error {
			var pfx, path, title string
			if r.Scan(&pfx, &path, &title) != nil {
				return nil
			}
			pfx = strings.Trim(pfx, "/")
			norm := strings.Trim(path, "/")
			cand := norm
			if pfx != "" {
				if norm == "" {
					cand = pfx
				} else {
					cand = pfx + "/" + norm
				}
			}
			if wanted[cand] || wanted[norm] {
				if _, ok := titles[cand]; !ok {
					titles[cand], titles["/"+cand] = title, title
				}
				if pfx == "" {
					titles[path] = title
				}
			}
			return nil
		})
	return titles
}
func (s *Store) GetBranchDistribution(ctx context.Context, campaignID string) ([]domainflow.BranchRow, error) {
	const q = `SELECT e.target_id, e.event_type, NULLIF(e.path, ''), e.created_at
		FROM campaign_events e INDEXED BY idx_perf_ce_page_flow
		JOIN campaign_targets ct ON ct.id = e.target_id AND ct.status = 'active'
		WHERE e.campaign_id = ? AND e.scanner_suspected = 0 AND e.invalid_token_suspected = 0 AND e.event_type IN ('page_visited', 'form_submitted')
		ORDER BY e.target_id ASC, e.created_at ASC`
	type branchKey struct{ from, to string }
	counts := make(map[branchKey]int)
	var (
		curTarget         string
		lastSubmitPath    string
		pendingSubmitTs   int64
		pendingSubmitPath string
		hasPendingSubmit  bool
		seenForTarget     = make(map[branchKey]struct{})
	)
	if err := forEachRow(ctx, s.cached(), q, []any{campaignID}, func(r rowScanner) error {
		var targetID, eventType string
		var rawPath sql.NullString
		var ts int64
		if err := r.Scan(&targetID, &eventType, &rawPath, &ts); err != nil {
			return err
		}
		if targetID != curTarget {
			curTarget = targetID
			lastSubmitPath = "(entry)"
			hasPendingSubmit = false
			clear(seenForTarget)
		}
		if hasPendingSubmit && ts > pendingSubmitTs {
			lastSubmitPath = pendingSubmitPath
			hasPendingSubmit = false
		}
		if eventType == "form_submitted" {
			pendingSubmitTs = ts
			if rawPath.Valid {
				pendingSubmitPath = rawPath.String
			} else {
				pendingSubmitPath = "(entry)"
			}
			hasPendingSubmit = true
			return nil
		}
		key := branchKey{from: lastSubmitPath, to: rawPath.String}
		if _, dup := seenForTarget[key]; !dup {
			seenForTarget[key] = struct{}{}
			counts[key]++
		}
		return nil
	}); err != nil {
		return nil, wrapErr("branch distribution", err)
	}
	branches := make([]domainflow.BranchRow, 0, len(counts))
	for k, cnt := range counts {
		branches = append(branches, domainflow.BranchRow{
			FromPage: normalizeAnalyticsPath(k.from),
			ToPage:   normalizeAnalyticsPath(k.to),
			Count:    cnt,
		})
	}
	sort.Slice(branches, func(i, j int) bool {
		if branches[i].Count != branches[j].Count {
			return branches[i].Count > branches[j].Count
		}
		if branches[i].FromPage != branches[j].FromPage {
			return branches[i].FromPage < branches[j].FromPage
		}
		return branches[i].ToPage < branches[j].ToPage
	})
	return branches, nil
}
func normalizeAnalyticsPath(path string) string {
	if path = strings.TrimSpace(path); path == "" || path == "(entry)" {
		return path
	}
	return "/" + strings.Trim(path, "/")
}
