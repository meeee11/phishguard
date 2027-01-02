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

func nonNil[T any](s []T) []T { return crud.NonNil(s) }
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
func isNavAction(at string) bool {
	return at == string(domainflow.ActionNavigate) || at == string(domainflow.ActionLanding) || at == string(domainflow.ActionEndFlow)
}
func (h *Handler) mustScenario(ctx context.Context, id string) store.Scenario {
	sc, err := h.store.GetScenario(ctx, id)
	return crud.Lookup("scenario.not_found", "scenario.query_failed", sc, err)
}
func (h *Handler) mustLoadGraph(ctx context.Context, id string) (store.Scenario, []store.ScenarioPage, []store.ScenarioTransition) {
	sc := h.mustScenario(ctx, id)
	pages, _, err := h.store.ListScenarioPages(ctx, id)
	crud.CheckInt(err, "list failed")
	allTrans, err := h.store.ListAllScenarioTransitions(ctx, id)
	crud.CheckInt(err, "list failed")
	return sc, pages, allTrans
}

// --- Scenario CRUD, Sandbox & Flow Stats ---

func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	page, pageSize := shared.PageParams(r)
	list, total, err := h.store.ListScenarios(r.Context(), r.URL.Query().Get("q"), page, pageSize)
	crud.WriteListResponse(w, r, list, total, page, pageSize, err, "scenario.query_failed")
}
func (h *Handler) Create(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		req := crud.MustDecode[dto.CreateScenarioRequest](r)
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
		crud.ReqVal(sc.Name != "", "scenario.name_required")
		crud.ReqVal(sc.AccessPolicy == "" || domainflow.AccessPolicy(sc.AccessPolicy).Valid(), "scenario.invalid_access_policy")
		crud.ReqVal(sc.CompletionPath == "" || flowengine.ValidScenarioPathFormat(sc.CompletionPath), "flow.page_path_invalid")
		crud.CheckVal(sc.Config.Validate())
		var created store.Scenario
		crud.CheckInt(h.store.RunInTx(r.Context(), func(tx context.Context) error {
			var cerr error
			created, cerr = h.store.CreateScenario(tx, sc)
			if cerr != nil {
				return cerr
			}
			return h.store.SaveScenarioPublishedSnapshot(tx, created.ID, domainflow.ScenarioPublishedSnapshot{
				Version: 1, PublishedAt: nowStr, Scenario: created,
			})
		}), "create failed")
		h.auditLog(r, "scenario_created", created.ID, auditMetaName(created.Name))
		response.WriteJSON(w, http.StatusCreated, created)
	})
}
func (h *Handler) GetScenario(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		id := r.PathValue("id")
		sc, pages, allTrans := h.mustLoadGraph(r.Context(), id)
		transByPage := make(map[string][]store.ScenarioTransition)
		for _, t := range allTrans {
			transByPage[t.FromPageID] = append(transByPage[t.FromPageID], t)
		}
		for i := range pages {
			pages[i].Transitions = nonNil(transByPage[pages[i].ID])
		}
		running, _ := h.runningSitesForScenario(r.Context(), id)
		response.WriteJSON(w, http.StatusOK, dto.ScenarioDetailResponse{Scenario: sc, Pages: nonNil(pages), BoundRunningSites: running, EditableWhileRunning: len(running) == 0 || h.canEditWhileRunning(r.Context(), id)})
	})
}
func (h *Handler) UpdateScenario(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		id, ctx := r.PathValue("id"), r.Context()
		cur := h.mustScenario(ctx, id)
		crud.Check(h.requireEditable(ctx, id, true))
		patch := crud.MustDecode[dto.UpdateScenarioRequest](r)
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
			crud.ReqVal(cur.CompletionPath == "" || flowengine.ValidScenarioPathFormat(cur.CompletionPath), "flow.page_path_invalid")
		}
		if patch.Config != nil {
			cfg := *patch.Config
			cfg.PublishedVersion, cfg.PublishedAt, cfg.DraftDirty = before.Config.PublishedVersion, before.Config.PublishedAt, before.Config.DraftDirty
			if cfg.CanvasLayout == nil {
				cfg.CanvasLayout = before.Config.CanvasLayout
			}
			cfg.Normalize()
			crud.CheckVal(cfg.Validate())
			cur.Config = cfg
		}
		cur.Config.DraftDirty = true
		crud.ReqVal(cur.Name != "", "scenario.name_required")
		crud.ReqVal(domainflow.AccessPolicy(cur.AccessPolicy).Valid(), "scenario.invalid_access_policy")
		crud.ReqVal(cur.Status == "active" || cur.Status == "draft" || cur.Status == "archived", "scenario.invalid_status")
		if cur.EntryPageID != "" {
			_, err := h.pageInScenario(ctx, id, cur.EntryPageID)
			crud.ReqVal(err == nil, "scenario.entry_foreign")
		}
		updated, err := h.store.UpdateScenario(ctx, cur)
		crud.MustLookupErr(err, "scenario.not_found", "scenario.update_failed")
		h.invalidateCaches()
		scAudit := func(s store.Scenario) map[string]any {
			return map[string]any{"name": s.Name, "description": s.Description, "entry_page_id": s.EntryPageID, "access_policy": s.AccessPolicy, "completion_path": s.CompletionPath, "status": s.Status}
		}
		h.auditLog(r, "scenario_updated", id, shared.AuditChangeDiff(updated.Name, scAudit(before), scAudit(updated)))
		response.WriteJSON(w, http.StatusOK, updated)
	})
}
func (h *Handler) DeleteScenario(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		id, ctx := r.PathValue("id"), r.Context()
		crud.Check(h.requireEditable(ctx, id, false))
		n, err := h.store.CountSitesUsingScenario(ctx, id)
		crud.CheckInt(err, "refs failed")
		if n > 0 {
			crud.Fail(apperr.NewConflictKey(msg.M(contract.ScenarioInUseSites, msg.Params{"count": n})))
		}
		crud.MustLookupErr(h.store.DeleteScenario(ctx, id), "scenario.not_found", "delete failed")
		h.invalidateCaches()
		h.auditLog(r, "scenario_deleted", id, "{}")
		w.WriteHeader(http.StatusNoContent)
	})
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
	crud.Serve(w, r, func() {
		var req flowengine.SandboxRequest
		crud.Check(crud.DecodeOptional(r, &req))
		res, err := h.engine.SimulateSandbox(r.Context(), r.PathValue("id"), req)
		if errors.Is(err, flowengine.ErrNoPublishedSnapshot) {
			crud.Fail(apperr.NewPrecondition("scenario has no published snapshot"))
		}
		crud.MustLookupErr(err, "scenario.not_found", "scenario.query_failed")
		response.WriteJSON(w, http.StatusOK, res)
	})
}
func (h *Handler) HandleScenarioStats(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		v, err := h.store.GetScenarioStats(r.Context())
		crud.CheckInt(err, "stats failed")
		response.WriteJSON(w, http.StatusOK, v)
	})
}
func (h *Handler) HandleScenarioCatalog(w http.ResponseWriter, r *http.Request) {
	page, pageSize := shared.PageParams(r)
	q := r.URL.Query()
	list, total, err := h.store.ListScenarioItems(r.Context(), q.Get("q"), q.Get("status"), shared.BoolParam(r, "include_preview", false), page, pageSize)
	crud.WriteListResponse(w, r, list, total, page, pageSize, err, "scenario.catalog_failed")
}
func serveCampaignFlowSlice[T any](w http.ResponseWriter, r *http.Request, phrase string, fetch func(context.Context, string) ([]T, error)) {
	crud.Serve(w, r, func() {
		cid := r.URL.Query().Get("campaign_id")
		crud.ReqVal(cid != "", "flow.campaign_id_missing")
		data, err := fetch(r.Context(), cid)
		crud.CheckInt(err, phrase)
		response.WriteJSON(w, http.StatusOK, nonNil(data))
	})
}
func (h *Handler) HandleFlowFunnel(w http.ResponseWriter, r *http.Request) {
	serveCampaignFlowSlice(w, r, "funnel failed", h.store.GetPageFunnel)
}
func (h *Handler) HandleFlowBranches(w http.ResponseWriter, r *http.Request) {
	serveCampaignFlowSlice(w, r, "branches failed", h.store.GetBranchDistribution)
}
func mustFlowActor(r *http.Request) (string, string) {
	q := r.URL.Query()
	tok, tid := q.Get("token"), q.Get("target_id")
	crud.ReqVal(tok != "" || tid != "", "flow.token_or_target_missing")
	return tok, tid
}
func (h *Handler) HandleFlowJourney(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		tok, tid := mustFlowActor(r)
		data, count, err := func() ([]domainflow.FlowJourneyEvent, int, error) {
			if tok != "" {
				return h.store.GetFlowJourney(r.Context(), flowengine.TokenHash(tok))
			}
			return h.store.GetFlowJourneyByTarget(r.Context(), tid)
		}()
		crud.WriteListResponse(w, r, data, count, 1, count, err, "flow.journey_failed")
	})
}
func (h *Handler) HandleFlowStatus(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		tok, tid := mustFlowActor(r)
		session, err := func() (store.FlowSession, error) {
			if tok != "" {
				return h.store.GetFlowSessionByToken(r.Context(), flowengine.TokenHash(tok))
			}
			return h.store.GetFlowSessionByTarget(r.Context(), tid)
		}()
		crud.ReqNF(err == nil, "flow.session_not_found")
		response.WriteJSON(w, http.StatusOK, dto.FlowSessionStatusResponse{Status: session.Status, CurrentPage: session.CurrentPageID, ScenarioID: session.ScenarioID, Variables: session.GetPublicVariables(), StartedAt: session.StartedAt, LastActiveAt: session.LastActiveAt, FinishedAt: session.FinishedAt})
	})
}
