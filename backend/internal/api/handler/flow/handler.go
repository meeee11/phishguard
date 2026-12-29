// Package flow provides HTTP handlers for scenario CRUD and flow endpoints.
package flow

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"phishguard/internal/api/dto"
	"phishguard/internal/api/handler/crud"
	"phishguard/internal/api/response"
	"phishguard/internal/api/shared"
	domainflow "phishguard/internal/domain/flow"
	flowengine "phishguard/internal/service/flow"
	"phishguard/internal/store"
	"phishguard/pkg/apperr"
	"phishguard/pkg/contract"
	"phishguard/pkg/i18n"
	"phishguard/pkg/msg"
)

type Handler struct {
	store                  store.Store
	engine                 *flowengine.FlowEngine
	editor                 *flowengine.Editor
	audit                  shared.AuditFn
	siteRuntime            func(siteID string) bool
	renderCacheInvalidator func()
	llmResolver            LLMProviderResolver
}

func New(st store.Store, engine *flowengine.FlowEngine) *Handler {
	return &Handler{store: st, engine: engine, editor: flowengine.NewEditor(st)}
}
func (h *Handler) SetAudit(audit shared.AuditFn)              { h.audit = audit }
func (h *Handler) SetSiteRuntime(fn func(siteID string) bool) { h.siteRuntime = fn }
func (h *Handler) SetRenderCacheInvalidator(fn func())        { h.renderCacheInvalidator = fn }
func (h *Handler) auditLog(r *http.Request, action, id, m string) {
	crud.Audit(h.audit, r, action, "scenario", id, m)
}
func auditMetaName(name string) string { return fmt.Sprintf(`{"name":%q}`, name) }
func (h *Handler) invalidateCaches() {
	if h.engine != nil {
		h.engine.InvalidateScenarioCache()
	}
	if h.renderCacheInvalidator != nil {
		h.renderCacheInvalidator()
	}
}
func (h *Handler) afterScenarioWrite(ctx context.Context, sid string) {
	if sc, err := h.store.GetScenario(ctx, sid); err == nil && !sc.Config.DraftDirty {
		sc.Config.DraftDirty = true
		_ = h.store.UpdateScenarioConfig(ctx, sid, sc.Config)
	}
	h.invalidateCaches()
}

type condKey = crud.CondKey

func tern[T any](cond bool, a, b T) T { return crud.Tern(cond, a, b) }
func nonNil[T any](s []T) []T         { return crud.NonNil(s) }
func setOpt[T any](dst, src *T) {
	if src != nil {
		*dst = *src
	}
}
func setTrim(dst, src *string) {
	if src != nil {
		*dst = strings.TrimSpace(*src)
	}
}
func setJSON(dst *string, src *dto.JSONText) {
	if src != nil {
		*dst = string(*src)
	}
}
func errKey(code apperr.ErrorCode, key string) error {
	return crud.ErrKey(code, key)
}
func firstCondErr(ctx context.Context, checks ...condKey) error {
	for _, c := range checks {
		if c.Bad {
			return errors.New(i18n.T(ctx, c.Key))
		}
	}
	return nil
}
func fail(w http.ResponseWriter, r *http.Request, err error) bool {
	return crud.WriteErr(w, r, err)
}
func failVal(w http.ResponseWriter, r *http.Request, err error) bool {
	return crud.WriteValErr(w, r, err)
}
func failInt(w http.ResponseWriter, r *http.Request, phrase string, err error) bool {
	return crud.WriteInternal(w, r, phrase, err)
}
func failCond(w http.ResponseWriter, r *http.Request, checks ...condKey) bool {
	return crud.WriteCond(w, r, checks...)
}
func writeOrInternal(w http.ResponseWriter, r *http.Request, status int, v any, err error, phrase string) {
	crud.WriteOrInternal(w, r, status, v, err, phrase)
}
func isNavAction(at string) bool {
	return at == string(domainflow.ActionNavigate) || at == string(domainflow.ActionLanding) || at == string(domainflow.ActionEndFlow)
}
func (h *Handler) getScenario(w http.ResponseWriter, r *http.Request, id string) (store.Scenario, bool) {
	return crud.GetByID(w, r, id, h.store.GetScenario, "scenario.not_found", "scenario.query_failed")
}
func (h *Handler) loadGraph(w http.ResponseWriter, r *http.Request, id string) (store.Scenario, []store.ScenarioPage, []store.ScenarioTransition, bool) {
	sc, ok := h.getScenario(w, r, id)
	if !ok {
		return sc, nil, nil, false
	}
	pages, _, err := h.store.ListScenarioPages(r.Context(), id)
	if failInt(w, r, "list failed", err) {
		return sc, nil, nil, false
	}
	allTrans, err := h.store.ListAllScenarioTransitions(r.Context(), id)
	return sc, pages, allTrans, !failInt(w, r, "list failed", err)
}

// --- Scenario CRUD, Sandbox & Flow Stats ---

func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	page, pageSize := shared.PageParams(r)
	list, total, err := h.store.ListScenarios(r.Context(), r.URL.Query().Get("q"), page, pageSize)
	crud.WriteListResponse(w, r, list, total, page, pageSize, err, "scenario.query_failed")
}
func (h *Handler) Create(w http.ResponseWriter, r *http.Request) {
	var req dto.CreateScenarioRequest
	if fail(w, r, crud.Decode(r, &req)) {
		return
	}
	sc := store.Scenario{
		Name:           strings.TrimSpace(req.Name),
		Description:    req.Description,
		LayoutHTML:     req.LayoutHTML,
		ThemeCSS:       req.ThemeCSS,
		AccessPolicy:   strings.TrimSpace(req.AccessPolicy),
		CompletionPath: domainflow.CanonicalPagePath(req.CompletionPath),
		Status:         "active",
	}
	if req.Config != nil {
		sc.Config = *req.Config
	}
	sc.Config.Normalize()
	nowStr := time.Now().UTC().Format(time.RFC3339)
	sc.Config.PublishedVersion = 1
	sc.Config.PublishedAt = nowStr
	sc.Config.DraftDirty = false
	if failCond(w, r, condKey{Bad: sc.Name == "", Key: "scenario.name_required"}, condKey{Bad: sc.AccessPolicy != "" && !domainflow.AccessPolicy(sc.AccessPolicy).Valid(), Key: "scenario.invalid_access_policy"}, condKey{Bad: sc.CompletionPath != "" && !flowengine.ValidScenarioPathFormat(sc.CompletionPath), Key: "flow.page_path_invalid"}) || failVal(w, r, sc.Config.Validate()) {
		return
	}
	var created store.Scenario
	err := h.store.RunInTx(r.Context(), func(tx context.Context) error {
		var cerr error
		created, cerr = h.store.CreateScenario(tx, sc)
		if cerr != nil {
			return cerr
		}
		return h.store.SaveScenarioPublishedSnapshot(tx, created.ID, domainflow.ScenarioPublishedSnapshot{
			Version: 1, PublishedAt: nowStr, Scenario: created,
		})
	})
	if !failInt(w, r, "create failed", err) {
		h.auditLog(r, "scenario_created", created.ID, auditMetaName(created.Name))
		response.WriteJSON(w, http.StatusCreated, created)
	}
}
func (h *Handler) GetScenario(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	sc, pages, allTrans, ok := h.loadGraph(w, r, id)
	if !ok {
		return
	}
	transByPage := make(map[string][]store.ScenarioTransition)
	for _, t := range allTrans {
		transByPage[t.FromPageID] = append(transByPage[t.FromPageID], t)
	}
	for i := range pages {
		pages[i].Transitions = nonNil(transByPage[pages[i].ID])
	}
	running, _ := h.runningSitesForScenario(r.Context(), id)
	response.WriteJSON(w, http.StatusOK, dto.ScenarioDetailResponse{Scenario: sc, Pages: nonNil(pages), BoundRunningSites: running, EditableWhileRunning: len(running) == 0 || h.canEditWhileRunning(r.Context(), id)})
}
func (h *Handler) UpdateScenario(w http.ResponseWriter, r *http.Request) {
	id, ctx := r.PathValue("id"), r.Context()
	cur, ok := h.getScenario(w, r, id)
	var patch dto.UpdateScenarioRequest
	if !ok || fail(w, r, h.requireEditable(ctx, id, true)) || fail(w, r, crud.Decode(r, &patch)) {
		return
	}
	before := cur
	setTrim(&cur.Name, patch.Name)
	setOpt(&cur.Description, patch.Description)
	setOpt(&cur.LayoutHTML, patch.LayoutHTML)
	setOpt(&cur.ThemeCSS, patch.ThemeCSS)
	setTrim(&cur.EntryPageID, patch.EntryPageID)
	setTrim(&cur.AccessPolicy, patch.AccessPolicy)
	setTrim(&cur.Status, patch.Status)
	if patch.CompletionPath != nil {
		cur.CompletionPath = domainflow.CanonicalPagePath(*patch.CompletionPath)
		if cur.CompletionPath != "" && !flowengine.ValidScenarioPathFormat(cur.CompletionPath) {
			fail(w, r, errKey(apperr.ErrValidation, "flow.page_path_invalid"))
			return
		}
	}
	if patch.Config != nil {
		cfg := *patch.Config
		cfg.PublishedVersion, cfg.PublishedAt, cfg.DraftDirty = before.Config.PublishedVersion, before.Config.PublishedAt, before.Config.DraftDirty
		if cfg.CanvasLayout == nil {
			cfg.CanvasLayout = before.Config.CanvasLayout
		}
		cfg.Normalize()
		if failVal(w, r, cfg.Validate()) {
			return
		}
		cur.Config = cfg
	}
	cur.Config.DraftDirty = true
	if failCond(w, r, condKey{Bad: cur.Name == "", Key: "scenario.name_required"}, condKey{Bad: !domainflow.AccessPolicy(cur.AccessPolicy).Valid(), Key: "scenario.invalid_access_policy"}, condKey{Bad: cur.Status != "active" && cur.Status != "draft" && cur.Status != "archived", Key: "scenario.invalid_status"}) {
		return
	}
	if cur.EntryPageID != "" {
		if _, err := h.pageInScenario(ctx, id, cur.EntryPageID); err != nil {
			fail(w, r, errKey(apperr.ErrValidation, "scenario.entry_foreign"))
			return
		}
	}
	updated, err := h.store.UpdateScenario(ctx, cur)
	if err != nil {
		crud.WriteLookupError(w, r, err, "scenario.not_found", "scenario.update_failed")
		return
	}
	h.invalidateCaches()
	scAudit := func(s store.Scenario) map[string]any {
		return map[string]any{"name": s.Name, "description": s.Description, "entry_page_id": s.EntryPageID, "access_policy": s.AccessPolicy, "completion_path": s.CompletionPath, "status": s.Status}
	}
	h.auditLog(r, "scenario_updated", id, shared.AuditChangeDiff(updated.Name, scAudit(before), scAudit(updated)))
	response.WriteJSON(w, http.StatusOK, updated)
}
func (h *Handler) DeleteScenario(w http.ResponseWriter, r *http.Request) {
	id, ctx := r.PathValue("id"), r.Context()
	if fail(w, r, h.requireEditable(ctx, id, false)) {
		return
	}
	if n, err := h.store.CountSitesUsingScenario(ctx, id); failInt(w, r, "refs failed", err) {
		return
	} else if n > 0 {
		fail(w, r, apperr.NewConflictKey(msg.M(contract.ScenarioInUseSites, msg.Params{"count": n})))
		return
	}
	if err := h.store.DeleteScenario(ctx, id); err != nil {
		crud.WriteLookupError(w, r, err, "scenario.not_found", "delete failed")
		return
	}
	h.invalidateCaches()
	h.auditLog(r, "scenario_deleted", id, "{}")
	w.WriteHeader(http.StatusNoContent)
}
func (h *Handler) BatchDeleteScenarios(w http.ResponseWriter, r *http.Request) {
	crud.BatchIDs(w, r, shared.MaxBatchSize, func(ctx context.Context, id string) error {
		if n, err := h.store.CountSitesUsingScenario(ctx, id); err != nil {
			return err
		} else if n > 0 {
			return apperr.NewConflictKey(msg.M(contract.ScenarioInUseSites, msg.Params{"count": n}))
		}
		if err := h.store.DeleteScenario(ctx, id); err != nil {
			return err
		}
		h.invalidateCaches()
		return nil
	}, h.audit, "scenarios_batch_deleted", "scenario")
}
func (h *Handler) SandboxRender(w http.ResponseWriter, r *http.Request) {
	var req flowengine.SandboxRequest
	if fail(w, r, crud.DecodeOptional(r, &req)) {
		return
	}
	if res, err := h.engine.SimulateSandbox(r.Context(), r.PathValue("id"), req); err != nil {
		if errors.Is(err, flowengine.ErrNoPublishedSnapshot) {
			fail(w, r, apperr.NewPrecondition("scenario has no published snapshot"))
			return
		}
		crud.WriteLookupError(w, r, err, "scenario.not_found", "scenario.query_failed")
	} else {
		response.WriteJSON(w, http.StatusOK, res)
	}
}
func (h *Handler) HandleScenarioStats(w http.ResponseWriter, r *http.Request) {
	v, err := h.store.GetScenarioStats(r.Context())
	writeOrInternal(w, r, http.StatusOK, v, err, "stats failed")
}
func (h *Handler) HandleScenarioCatalog(w http.ResponseWriter, r *http.Request) {
	page, pageSize := shared.PageParams(r)
	q := r.URL.Query()
	list, total, err := h.store.ListScenarioItems(r.Context(), q.Get("q"), q.Get("status"), shared.BoolParam(r, "include_preview", false), page, pageSize)
	crud.WriteListResponse(w, r, list, total, page, pageSize, err, "scenario.catalog_failed")
}
func serveCampaignFlowSlice[T any](w http.ResponseWriter, r *http.Request, phrase string, fetch func(context.Context, string) ([]T, error)) {
	if cid := r.URL.Query().Get("campaign_id"); !failCond(w, r, condKey{Bad: cid == "", Key: "flow.campaign_id_missing"}) {
		data, err := fetch(r.Context(), cid)
		writeOrInternal(w, r, http.StatusOK, nonNil(data), err, phrase)
	}
}
func (h *Handler) HandleFlowFunnel(w http.ResponseWriter, r *http.Request) {
	serveCampaignFlowSlice(w, r, "funnel failed", h.store.GetPageFunnel)
}
func (h *Handler) HandleFlowBranches(w http.ResponseWriter, r *http.Request) {
	serveCampaignFlowSlice(w, r, "branches failed", h.store.GetBranchDistribution)
}
func flowActor(w http.ResponseWriter, r *http.Request) (string, string, bool) {
	q := r.URL.Query()
	tok, tid := q.Get("token"), q.Get("target_id")
	return tok, tid, !failCond(w, r, condKey{Bad: tok == "" && tid == "", Key: "flow.token_or_target_missing"})
}
func (h *Handler) HandleFlowJourney(w http.ResponseWriter, r *http.Request) {
	if tok, tid, ok := flowActor(w, r); ok {
		data, count, err := func() ([]domainflow.FlowJourneyEvent, int, error) {
			if tok != "" {
				return h.store.GetFlowJourney(r.Context(), flowengine.TokenHash(tok))
			}
			return h.store.GetFlowJourneyByTarget(r.Context(), tid)
		}()
		crud.WriteListResponse(w, r, data, count, 1, count, err, "flow.journey_failed")
	}
}
func (h *Handler) HandleFlowStatus(w http.ResponseWriter, r *http.Request) {
	if tok, tid, ok := flowActor(w, r); ok {
		session, err := func() (store.FlowSession, error) {
			if tok != "" {
				return h.store.GetFlowSessionByToken(r.Context(), flowengine.TokenHash(tok))
			}
			return h.store.GetFlowSessionByTarget(r.Context(), tid)
		}()
		if err != nil {
			fail(w, r, errKey(apperr.ErrNotFound, "flow.session_not_found"))
			return
		}
		response.WriteJSON(w, http.StatusOK, dto.FlowSessionStatusResponse{Status: session.Status, CurrentPage: session.CurrentPageID, ScenarioID: session.ScenarioID, Variables: session.GetPublicVariables(), StartedAt: session.StartedAt, LastActiveAt: session.LastActiveAt, FinishedAt: session.FinishedAt})
	}
}
