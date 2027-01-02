package flow

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"phishguard/internal/api/dto"
	"phishguard/internal/api/handler/crud"
	"phishguard/internal/api/response"
	"phishguard/internal/builtin"
	domainflow "phishguard/internal/domain/flow"
	domainkit "phishguard/internal/domain/kit"
	flowservice "phishguard/internal/service/flow"
	"phishguard/internal/store"
	"phishguard/pkg/apperr"
	"phishguard/pkg/i18n"
	"phishguard/pkg/msg"
)

func transReqToStore(t dto.CreateScenarioTransitionRequest, sid, pid, status string) store.ScenarioTransition {
	return store.ScenarioTransition{
		ScenarioID: sid, FromPageID: pid, TriggerType: t.TriggerType, TriggerConfig: string(t.TriggerConfig),
		ConditionsJSON: string(t.ConditionsJSON), Priority: t.Priority, ActionType: t.ActionType, ActionConfig: string(t.ActionConfig), Status: status,
	}
}

func pageReqToStore(p dto.CreateScenarioPageRequest, sid, status string) store.ScenarioPage {
	reqTok := 1
	if p.RequireToken != nil {
		reqTok = *p.RequireToken
	}
	return store.ScenarioPage{
		ScenarioID: sid, Path: domainflow.CanonicalPagePath(p.Path), Title: p.Title, PageType: p.PageType,
		HTMLContent: p.HTMLContent, ConfigJSON: string(p.ConfigJSON), TrackBehaviors: string(p.TrackBehaviors),
		RequireToken: reqTok, SortOrder: p.SortOrder, Status: status,
	}
}

func importPageToStore(p dto.ScenarioImportPage, sid, status string) store.ScenarioPage {
	reqTok := 1
	if p.RequireToken != nil {
		reqTok = *p.RequireToken
	}
	return store.ScenarioPage{
		ScenarioID: sid, Path: domainflow.CanonicalPagePath(p.Path), Title: p.Title, PageType: p.PageType,
		HTMLContent: p.HTMLContent, ConfigJSON: string(p.ConfigJSON), TrackBehaviors: string(p.TrackBehaviors),
		RequireToken: reqTok, SortOrder: p.SortOrder, Status: status,
	}
}

func importReqToKitSnapshot(imp dto.ScenarioImportRequest) domainkit.ScenarioSnapshot {
	snap := domainkit.ScenarioSnapshot{
		FormatVersion: imp.FormatVersion, Name: imp.Name, Description: imp.Description,
		LayoutHTML: imp.LayoutHTML, ThemeCSS: imp.ThemeCSS, EntryPagePath: imp.EntryPagePath,
		AccessPolicy: imp.AccessPolicy, CompletionPath: imp.CompletionPath,
		Pages: make([]domainkit.ScenarioPageSnapshot, len(imp.Pages)),
	}
	if imp.Config != nil {
		snap.Config = &domainkit.ScenarioConfigSnapshot{
			ReentryPolicy: imp.Config.ReentryPolicy,
			DecisionHosts: append([]string(nil), imp.Config.DecisionHosts...),
			CanvasLayout:  imp.Config.CanvasLayout,
		}
	}
	for i, p := range imp.Pages {
		trs := make([]domainkit.ScenarioTransitionSnapshot, len(p.Transitions))
		for j, t := range p.Transitions {
			trs[j] = domainkit.ScenarioTransitionSnapshot{
				TriggerType: t.TriggerType, TriggerConfig: string(t.TriggerConfig), ConditionsJSON: string(t.ConditionsJSON),
				Priority: t.Priority, ActionType: t.ActionType, ActionConfig: string(t.ActionConfig),
			}
		}
		snap.Pages[i] = domainkit.ScenarioPageSnapshot{
			Path: domainflow.CanonicalPagePath(p.Path), Title: p.Title, PageType: p.PageType, HTMLContent: p.HTMLContent,
			ConfigJSON: string(p.ConfigJSON), TrackBehaviors: string(p.TrackBehaviors), RequireToken: p.RequireToken, SortOrder: p.SortOrder, Transitions: trs,
		}
	}
	return snap
}

func (h *Handler) instantiateScenario(ctx context.Context, snap domainkit.ScenarioSnapshot, opts flowservice.InstantiateOptions) (store.Scenario, error) {
	var created store.Scenario
	err := h.store.RunInTx(ctx, func(tx context.Context) error {
		var err error
		created, err = flowservice.InstantiateScenarioTx(tx, h.store, snap, opts)
		return err
	})
	return created, err
}

func (h *Handler) DuplicateScenario(w http.ResponseWriter, r *http.Request) {
	orig, pages, transitions, ok := h.loadGraph(w, r, r.PathValue("id"))
	if !ok {
		return
	}
	byPage, pageSet := make(map[string][]domainkit.ScenarioTransitionSnapshot, len(pages)), make(map[string]bool, len(pages))
	for _, p := range pages {
		pageSet[p.ID] = true
	}
	for _, t := range transitions {
		if !pageSet[t.FromPageID] {
			failInt(w, r, "clone failed", fmt.Errorf("transition %s references a missing source page", t.ID))
			return
		}
		byPage[t.FromPageID] = append(byPage[t.FromPageID], domainkit.ScenarioTransitionSnapshot{TriggerType: t.TriggerType, TriggerConfig: t.TriggerConfig, ConditionsJSON: t.ConditionsJSON, Priority: t.Priority, ActionType: t.ActionType, ActionConfig: t.ActionConfig})
	}
	snap := domainkit.ScenarioSnapshot{
		Name: orig.Name + " (副本)", Description: orig.Description, LayoutHTML: orig.LayoutHTML, ThemeCSS: orig.ThemeCSS,
		AccessPolicy: orig.AccessPolicy, CompletionPath: orig.CompletionPath,
		Config: &domainkit.ScenarioConfigSnapshot{ReentryPolicy: orig.Config.ReentryPolicy, DecisionHosts: append([]string(nil), orig.Config.DecisionHosts...)},
		Pages:  make([]domainkit.ScenarioPageSnapshot, len(pages)),
	}
	oldIDs := make([]string, len(pages))
	for i, p := range pages {
		oldIDs[i] = p.ID
		if p.ID == orig.EntryPageID {
			snap.EntryPagePath = p.Path
		}
		reqTok := p.RequireToken
		snap.Pages[i] = domainkit.ScenarioPageSnapshot{Path: p.Path, Title: p.Title, PageType: p.PageType, HTMLContent: p.HTMLContent, ConfigJSON: p.ConfigJSON, TrackBehaviors: p.TrackBehaviors, RequireToken: &reqTok, SortOrder: p.SortOrder, Transitions: byPage[p.ID]}
	}
	if newSc, err := h.instantiateScenario(r.Context(), snap, flowservice.InstantiateOptions{
		OldPageIDs: oldIDs, LayoutByOldID: orig.Config.CanvasLayout,
	}); !failInt(w, r, "clone failed", err) {
		h.auditLog(r, "scenario_duplicated", newSc.ID, auditMetaName(newSc.Name))
		response.WriteJSON(w, http.StatusCreated, dto.ScenarioSingleResponse{Scenario: newSc})
	}
}

func (h *Handler) ListBlueprints(w http.ResponseWriter, r *http.Request) {
	response.WriteJSON(w, http.StatusOK, dto.ScenarioBlueprintsResponse{Blueprints: builtin.ListScenarioBlueprints()})
}

func (h *Handler) CreateFromBlueprint(w http.ResponseWriter, r *http.Request) {
	var req dto.CreateScenarioFromBlueprintRequest
	if fail(w, r, crud.Decode(r, &req)) {
		return
	}
	lang := i18n.Lang(r.Context())
	kit, summary, found := builtin.GetScenarioBlueprint(strings.TrimSpace(req.BlueprintID), string(lang))
	if failCond(w, r, condKey{Bad: !found || kit.Scenario == nil, Key: "scenario.blueprint_not_found"}) {
		return
	}
	name := strings.TrimSpace(req.Name)
	defaultName := tern(lang == i18n.EN && summary.NameEN != "", summary.NameEN, summary.Name)
	defaultDesc := tern(lang == i18n.EN && summary.DescEN != "", summary.DescEN, summary.Description)
	if createdSc, err := h.instantiateScenario(r.Context(), *kit.Scenario, flowservice.InstantiateOptions{
		NameOverride: tern(name != "", name, defaultName), FallbackDescription: defaultDesc,
	}); !failInt(w, r, "create from blueprint failed", err) {
		h.auditLog(r, "scenario_created", createdSc.ID, auditMetaName(createdSc.Name))
		response.WriteJSON(w, http.StatusCreated, createdSc)
	}
}

func (h *Handler) ExportScenario(w http.ResponseWriter, r *http.Request) {
	snap, _, err := flowservice.CaptureScenarioSnapshot(r.Context(), h.store, r.PathValue("id"))
	if err != nil {
		crud.WriteLookupError(w, r, err, "scenario.not_found", "scenario.query_failed")
		return
	}
	response.WriteJSON(w, http.StatusOK, snap)
}

func validateImportScenario(_ context.Context, imp *dto.ScenarioImportRequest) (domainkit.ScenarioSnapshot, error) {
	if imp.FormatVersion != "1.0" {
		return domainkit.ScenarioSnapshot{}, apperr.NewValidationKey(msg.M("scenario.unsupported_version", msg.Params{"version": imp.FormatVersion}))
	}
	if strings.TrimSpace(imp.Name) == "" {
		return domainkit.ScenarioSnapshot{}, errKey(apperr.ErrValidation, "scenario.name_required")
	}
	snap := importReqToKitSnapshot(*imp)
	if _, aerr := flowservice.ValidateScenarioSnapshot(&snap, 400, 0, 0, false); aerr != nil {
		return domainkit.ScenarioSnapshot{}, aerr
	}
	return snap, nil
}

func (h *Handler) HandleScenarioImport(w http.ResponseWriter, r *http.Request) {
	var imp dto.ScenarioImportRequest
	if fail(w, r, crud.Decode(r, &imp)) {
		return
	}
	snap, err := validateImportScenario(r.Context(), &imp)
	if fail(w, r, err) {
		return
	}
	if sc, err := h.instantiateScenario(r.Context(), snap, flowservice.InstantiateOptions{}); !failInt(w, r, "import failed", err) {
		h.auditLog(r, "scenario_imported", sc.ID, auditMetaName(sc.Name))
		response.WriteJSON(w, http.StatusCreated, dto.ScenarioImportResponse{Scenario: sc, Pages: len(snap.Pages)})
	}
}
