package flow

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"fishtool/internal/api/dto"
	"fishtool/internal/api/handler/crud"
	"fishtool/internal/api/response"
	domainflow "fishtool/internal/domain/flow"
	domainsite "fishtool/internal/domain/site"
	flowengine "fishtool/internal/service/flow"
	"fishtool/internal/store"
	"fishtool/pkg/apperr"
	"fishtool/pkg/i18n"
	"fishtool/pkg/msg"
)

func (h *Handler) runningSitesForScenario(ctx context.Context, sid string) ([]string, error) {
	lister, ok := h.store.(interface {
		ListSiteServices(context.Context, string, int, int) ([]store.SiteService, int, error)
	})
	if !ok {
		return nil, nil
	}
	sites, _, err := lister.ListSiteServices(ctx, "", 0, 0)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, site := range sites {
		serving := site.Status == "running"
		if h.siteRuntime != nil {
			serving = h.siteRuntime(site.ID)
		}
		if serving && (site.ScenarioID == sid || slices.ContainsFunc(site.Config.Mounts, func(m domainsite.RouteMount) bool {
			return m.Kind == domainsite.MountKindScenario && m.ScenarioID == sid
		})) {
			names = append(names, site.Name)
		}
	}
	return names, nil
}

func (h *Handler) canEditWhileRunning(ctx context.Context, sid string) bool {
	sc, err := h.store.GetScenario(ctx, sid)
	if err != nil || sc.Config.PublishMode != domainflow.PublishModeSnapshot {
		return false
	}
	_, err = h.store.GetScenarioPublishedSnapshot(ctx, sid)
	return err == nil
}

func (h *Handler) requireEditable(ctx context.Context, sid string, allowSnapshot bool) error {
	running, err := h.runningSitesForScenario(ctx, sid)
	if err != nil {
		return apperr.NewInternal("running sites failed", err)
	}
	if len(running) == 0 || (allowSnapshot && h.canEditWhileRunning(ctx, sid)) {
		return nil
	}
	return errKey(apperr.ErrConflict, "scenario.in_use")
}

func (h *Handler) PreviewScenario(w http.ResponseWriter, r *http.Request) {
	if sc, ok := h.getScenario(w, r, r.PathValue("id")); ok {
		entryPath := "/"
		if sc.EntryPageID != "" {
			if page, err := h.store.GetScenarioPage(r.Context(), sc.EntryPageID); err == nil && page.Path != "" {
				entryPath = "/" + strings.TrimPrefix(page.Path, "/")
			}
		}
		response.WriteJSON(w, http.StatusOK, dto.ScenarioPreviewResponse{ScenarioID: sc.ID, EntryPath: entryPath})
	}
}

func (h *Handler) ValidateScenario(w http.ResponseWriter, r *http.Request) {
	if sc, pages, allTrans, ok := h.loadGraph(w, r, r.PathValue("id")); ok {
		response.WriteJSON(w, http.StatusOK, runScenarioValidation(r.Context(), sc, pages, allTrans))
	}
}

func runScenarioValidation(ctx context.Context, sc store.Scenario, pages []store.ScenarioPage, allTrans []store.ScenarioTransition) dto.ScenarioValidationResponse {
	lang := string(i18n.Lang(ctx))
	rep := flowengine.ValidateScenarioGraph(sc, pages, allTrans, lang)
	issues := make([]dto.ScenarioValidationIssue, 0, len(rep.Issues))
	for _, iss := range rep.Issues {
		issues = append(issues, dto.ScenarioValidationIssue{Level: iss.Level, Code: iss.Code, Message: iss.Message, Params: iss.Params})
	}
	for _, qrep := range analyzeScenarioPagesQuality(ctx, pages, allTrans) {
		for _, iss := range qrep.Issues {
			switch iss.Code {
			case "empty_html", "truncated_html", "form_missing_tag", "form_external_action", "form_input_missing_name",
				"form_submit_hijack", "retry_missing_error_slot", "external_asset_dependency",
				"unknown_template_var", "missing_action_trigger":
				issues = append(issues, dto.ScenarioValidationIssue{
					Level:   "warning",
					Code:    "page_" + iss.Code,
					Message: i18n.RenderCtx(ctx, msg.M("flow.validate_page_prefix", msg.Params{"path": qrep.Path, "message": iss.Message})),
					Params:  iss.Params,
				})
			}
		}
	}
	return dto.ScenarioValidationResponse{
		ScenarioID: rep.ScenarioID,
		Valid:      rep.Valid,
		ErrorCount: rep.ErrorCount,
		Issues:     issues,
		PageCount:  rep.PageCount,
		TransCount: rep.TransCount,
	}
}

func (h *Handler) FlowGraph(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	sc, ok := h.getScenario(w, r, id)
	if !ok {
		return
	}
	var pages []store.ScenarioPage
	var err error
	if fast, ok := h.store.(interface {
		ListScenarioPagesMeta(context.Context, string) ([]store.ScenarioPage, int, error)
	}); ok {
		pages, _, err = fast.ListScenarioPagesMeta(r.Context(), id)
	} else {
		pages, _, err = h.store.ListScenarioPages(r.Context(), id)
	}
	if failInt(w, r, "list failed", err) {
		return
	}
	allTrans, err := h.store.ListAllScenarioTransitions(r.Context(), id)
	if failInt(w, r, "list failed", err) {
		return
	}
	nodes, edges := make([]dto.FlowGraphNode, 0, len(pages)), make([]dto.FlowGraphEdge, 0, len(allTrans))
	pathToID, pageIDs := make(map[string]string, len(pages)), make(map[string]bool, len(pages))
	for _, p := range pages {
		pCfg := domainflow.ParsePageConfig(p.ConfigJSON)
		var pos *domainflow.CanvasNodePos
		if cp, ok := sc.Config.CanvasLayout[p.ID]; ok {
			pos = &cp
		}
		nodes = append(nodes, dto.FlowGraphNode{ID: p.ID, Path: p.Path, Title: p.Title, PageType: p.PageType, IsEntry: p.ID == sc.EntryPageID, SubmitPolicy: string(pCfg.EffectiveSubmitPolicy()), MaxSubmits: pCfg.EffectiveMaxSubmits(), Position: pos})
		pathToID[domainflow.CanonicalPagePath(p.Path)], pageIDs[p.ID] = p.ID, true
	}
	for _, t := range allTrans {
		if !pageIDs[t.FromPageID] || t.ActionType == string(domainflow.ActionAlert) || t.ActionType == string(domainflow.ActionFeedback) || t.ActionType == string(domainflow.ActionRedirect) {
			continue
		}
		condSum := t.TriggerType + tern(t.ConditionsJSON != "" && t.ConditionsJSON != "{}", i18n.T(r.Context(), "flow.graph_cond_suffix"), "")
		refs, _ := domainflow.ExtractTransitionTargetRefs(t.ActionType, t.ActionConfig)
		for idx, ref := range refs {
			if targetID := tern(pageIDs[ref.TargetPageID], ref.TargetPageID, pathToID[domainflow.CanonicalPagePath(ref.Path)]); targetID != "" {
				kind := tern(ref.Action == string(domainflow.ActionLanding) || ref.Action == string(domainflow.ActionEndFlow), "exit", tern(t.ActionType == string(domainflow.ActionPipeline), "pipeline", "navigate"))
				edges = append(edges, dto.FlowGraphEdge{ID: tern(idx > 0, fmt.Sprintf("%s:%d", t.ID, idx), t.ID), Source: t.FromPageID, Target: targetID, TriggerType: t.TriggerType, ConditionSum: condSum, ActionType: t.ActionType, Label: t.TriggerType, Priority: t.Priority, Kind: kind})
			}
		}
	}
	response.WriteJSON(w, http.StatusOK, dto.ScenarioFlowGraphResponse{Scenario: sc, Nodes: nodes, Edges: edges})
}

func (h *Handler) buildPublishStatus(ctx context.Context, sc store.Scenario) (dto.ScenarioPublishStatusResponse, error) {
	running, err := h.runningSitesForScenario(ctx, sc.ID)
	if err != nil {
		return dto.ScenarioPublishStatusResponse{}, err
	}
	return dto.ScenarioPublishStatusResponse{ScenarioID: sc.ID, PublishMode: tern(sc.Config.PublishMode != "", string(sc.Config.PublishMode), string(domainflow.PublishModeLive)), PublishedVersion: sc.Config.PublishedVersion, PublishedAt: sc.Config.PublishedAt, DraftDirty: sc.Config.DraftDirty, BoundRunningSites: running, EditableWhileRunning: len(running) == 0 || h.canEditWhileRunning(ctx, sc.ID)}, nil
}

func (h *Handler) GetPublishStatus(w http.ResponseWriter, r *http.Request) {
	if sc, ok := h.getScenario(w, r, r.PathValue("id")); ok {
		st, err := h.buildPublishStatus(r.Context(), sc)
		writeOrInternal(w, r, http.StatusOK, st, err, "publish status failed")
	}
}

func (h *Handler) PublishScenario(w http.ResponseWriter, r *http.Request) {
	id, ctx := r.PathValue("id"), r.Context()
	var (
		sc      store.Scenario
		nextVer int
	)
	txErr := h.store.RunInTx(ctx, func(tx context.Context) error {
		loadedSc, err := h.store.GetScenario(tx, id)
		if err != nil {
			return err
		}
		pages, _, err := h.store.ListScenarioPages(tx, id)
		if err != nil {
			return err
		}
		allTrans, err := h.store.ListAllScenarioTransitions(tx, id)
		if err != nil {
			return err
		}
		if v := runScenarioValidation(tx, loadedSc, pages, allTrans); !v.Valid {
			msgText := "scenario validation failed"
			if len(v.Issues) > 0 {
				msgText = v.Issues[0].Message
			}
			return apperr.NewValidation(msgText)
		}
		nextVer = loadedSc.Config.PublishedVersion + 1
		nowStr := time.Now().UTC().Format(time.RFC3339)
		loadedSc.Config.PublishMode = domainflow.PublishModeSnapshot
		loadedSc.Config.PublishedVersion = nextVer
		loadedSc.Config.PublishedAt = nowStr
		loadedSc.Config.DraftDirty = false
		snap := domainflow.ScenarioPublishedSnapshot{Version: nextVer, PublishedAt: nowStr, Scenario: loadedSc, Pages: pages, Transitions: allTrans}
		if err := h.store.SaveScenarioPublishedSnapshot(tx, id, snap); err != nil {
			return err
		}
		if err := h.store.UpdateScenarioConfig(tx, id, loadedSc.Config); err != nil {
			return err
		}
		sc = loadedSc
		return nil
	})
	if txErr != nil {
		var ae *apperr.AppError
		if errors.As(txErr, &ae) {
			fail(w, r, ae)
			return
		}
		crud.WriteLookupError(w, r, txErr, "scenario.not_found", "publish failed")
		return
	}
	h.invalidateCaches()
	h.auditLog(r, "scenario_published", id, fmt.Sprintf(`{"name":%q,"version":%d}`, sc.Name, nextVer))
	st, err := h.buildPublishStatus(ctx, sc)
	writeOrInternal(w, r, http.StatusOK, st, err, "publish status failed")
}

func (h *Handler) UpdateLayout(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	sc, ok := h.getScenario(w, r, id)
	var req dto.ScenarioLayoutUpdateRequest
	if !ok || fail(w, r, crud.Decode(r, &req)) {
		return
	}
	sc.Config.CanvasLayout = req.CanvasLayout
	sc.Config.Normalize()
	if !failVal(w, r, sc.Config.Validate()) {
		writeOrInternal(w, r, http.StatusOK, dto.ActionOKResponse{OK: true}, h.store.UpdateScenarioConfig(r.Context(), id, sc.Config), "save layout failed")
	}
}
