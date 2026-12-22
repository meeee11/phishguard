package flow

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"fishtool/internal/api/dto"
	"fishtool/internal/api/handler/crud"
	"fishtool/internal/api/response"
	domainflow "fishtool/internal/domain/flow"
	"fishtool/internal/store"
	"fishtool/pkg/apperr"
	"fishtool/pkg/contract"
	"fishtool/pkg/i18n"
	"fishtool/pkg/msg"
)

type seedPage struct {
	oldID       string
	page        store.ScenarioPage
	isEntry     bool
	transitions []store.ScenarioTransition
}

type scenarioSeed struct {
	scenario                    store.Scenario
	pages                       []seedPage
	layoutByOldID, layoutByPath map[string]domainflow.CanvasNodePos
	forceUpdate                 bool
}

type transferScenarioConfig struct {
	ReentryPolicy domainflow.ReentryPolicy            `json:"reentry_policy,omitempty"`
	DecisionHosts []string                            `json:"decision_hosts,omitempty"`
	CanvasLayout  map[string]domainflow.CanvasNodePos `json:"canvas_layout,omitempty"`
}

type transferTrans struct {
	TriggerType    string       `json:"trigger_type"`
	TriggerConfig  dto.JSONText `json:"trigger_config"`
	ConditionsJSON dto.JSONText `json:"conditions_json"`
	Priority       int          `json:"priority"`
	ActionType     string       `json:"action_type"`
	ActionConfig   dto.JSONText `json:"action_config"`
}

type transferPage struct {
	Path           string          `json:"path"`
	Title          string          `json:"title"`
	PageType       string          `json:"page_type"`
	HTMLContent    string          `json:"html_content"`
	ConfigJSON     dto.JSONText    `json:"config_json"`
	TrackBehaviors dto.JSONText    `json:"track_behaviors"`
	RequireToken   *int            `json:"require_token"`
	SortOrder      int             `json:"sort_order"`
	Transitions    []transferTrans `json:"transitions"`
}

type transferScenario struct {
	FormatVersion  string                  `json:"format_version"`
	Name           string                  `json:"name"`
	Description    string                  `json:"description"`
	LayoutHTML     string                  `json:"layout_html"`
	ThemeCSS       string                  `json:"theme_css"`
	EntryPagePath  string                  `json:"entry_page_path"`
	AccessPolicy   string                  `json:"access_policy"`
	CompletionPath string                  `json:"completion_path"`
	Config         *transferScenarioConfig `json:"config,omitempty"`
	Pages          []transferPage          `json:"pages"`
}

func (t transferTrans) toStoreTrans(sid, pid, status string) store.ScenarioTransition {
	return store.ScenarioTransition{ScenarioID: sid, FromPageID: pid, TriggerType: t.TriggerType, TriggerConfig: string(t.TriggerConfig), ConditionsJSON: string(t.ConditionsJSON), Priority: t.Priority, ActionType: t.ActionType, ActionConfig: string(t.ActionConfig), Status: status}
}

func (p transferPage) toStorePage(sid, status string) store.ScenarioPage {
	reqTok := 1
	if p.RequireToken != nil {
		reqTok = *p.RequireToken
	}
	return store.ScenarioPage{ScenarioID: sid, Path: domainflow.CanonicalPagePath(p.Path), Title: p.Title, PageType: p.PageType, HTMLContent: p.HTMLContent, ConfigJSON: string(p.ConfigJSON), TrackBehaviors: string(p.TrackBehaviors), RequireToken: reqTok, SortOrder: p.SortOrder, Status: status}
}

func (h *Handler) createScenarioTx(ctx context.Context, seed scenarioSeed) (store.Scenario, error) {
	var created store.Scenario
	err := h.store.RunInTx(ctx, func(tx context.Context) error {
		var err error
		if created, err = h.store.CreateScenario(tx, seed.scenario); err != nil {
			return fmt.Errorf("create scenario: %w", err)
		}
		oldToNew, pathToNew, newIDs := make(map[string]string, len(seed.pages)), make(map[string]string, len(seed.pages)), make([]string, len(seed.pages))
		for i, sp := range seed.pages {
			p := sp.page
			p.ScenarioID = created.ID
			np, err := h.store.CreateScenarioPage(tx, p)
			if err != nil {
				return fmt.Errorf("create page %s: %w", p.Path, err)
			}
			newIDs[i], pathToNew[domainflow.CanonicalPagePath(p.Path)] = np.ID, np.ID
			if sp.oldID != "" {
				oldToNew[sp.oldID] = np.ID
			}
			if sp.isEntry {
				created.EntryPageID = np.ID
			}
		}
		for _, pair := range []struct {
			src    map[string]domainflow.CanvasNodePos
			lookup map[string]string
			canon  bool
		}{{seed.layoutByOldID, oldToNew, false}, {seed.layoutByPath, pathToNew, true}} {
			if len(pair.src) > 0 {
				out := make(map[string]domainflow.CanvasNodePos, len(pair.src))
				for k, pos := range pair.src {
					if nid, ok := pair.lookup[tern(pair.canon, domainflow.CanonicalPagePath(k), k)]; ok {
						out[nid] = pos
					}
				}
				created.Config.CanvasLayout = out
			}
		}
		remapOld := tern(len(oldToNew) > 0, oldToNew, nil)
		for i, sp := range seed.pages {
			for _, tr := range sp.transitions {
				tr.ScenarioID, tr.FromPageID, tr.ActionConfig = created.ID, newIDs[i], domainflow.RemapTransitionPageIDs(tr.ActionType, tr.ActionConfig, remapOld, pathToNew)
				if _, err := h.store.CreateScenarioTransition(tx, tr); err != nil {
					return fmt.Errorf("create transition for %s: %w", sp.page.Path, err)
				}
			}
		}
		if seed.forceUpdate || created.EntryPageID != "" || len(created.Config.CanvasLayout) > 0 {
			if created, err = h.store.UpdateScenario(tx, created); err != nil {
				return fmt.Errorf("set entry page: %w", err)
			}
		}
		return nil
	})
	return created, err
}

func (h *Handler) DuplicateScenario(w http.ResponseWriter, r *http.Request) {
	orig, pages, transitions, ok := h.loadGraph(w, r, r.PathValue("id"))
	if !ok {
		return
	}
	byPage, pageSet := make(map[string][]store.ScenarioTransition, len(pages)), make(map[string]bool, len(pages))
	for _, p := range pages {
		pageSet[p.ID] = true
	}
	for _, t := range transitions {
		if !pageSet[t.FromPageID] {
			failInt(w, r, "clone failed", fmt.Errorf("transition %s references a missing source page", t.ID))
			return
		}
		byPage[t.FromPageID] = append(byPage[t.FromPageID], store.ScenarioTransition{TriggerType: t.TriggerType, TriggerConfig: t.TriggerConfig, ConditionsJSON: t.ConditionsJSON, Priority: t.Priority, ActionType: t.ActionType, ActionConfig: t.ActionConfig})
	}
	seedPages := make([]seedPage, len(pages))
	for i, p := range pages {
		seedPages[i] = seedPage{oldID: p.ID, isEntry: p.ID == orig.EntryPageID, transitions: byPage[p.ID], page: store.ScenarioPage{Path: p.Path, Title: p.Title, PageType: p.PageType, HTMLContent: p.HTMLContent, ConfigJSON: p.ConfigJSON, TrackBehaviors: p.TrackBehaviors, RequireToken: p.RequireToken, SortOrder: p.SortOrder}}
	}
	if newSc, err := h.createScenarioTx(r.Context(), scenarioSeed{
		scenario: store.Scenario{Name: orig.Name + " (副本)", Description: orig.Description, LayoutHTML: orig.LayoutHTML, ThemeCSS: orig.ThemeCSS, AccessPolicy: orig.AccessPolicy, CompletionPath: orig.CompletionPath, Config: domainflow.ScenarioConfig{ReentryPolicy: orig.Config.ReentryPolicy, DecisionHosts: append([]string(nil), orig.Config.DecisionHosts...)}},
		pages:    seedPages, layoutByOldID: orig.Config.CanvasLayout,
	}); !failInt(w, r, "clone failed", err) {
		h.auditLog(r, "scenario_duplicated", newSc.ID, auditMetaName(newSc.Name))
		response.WriteJSON(w, http.StatusCreated, dto.ScenarioSingleResponse{Scenario: newSc})
	}
}

func (h *Handler) ListBlueprints(w http.ResponseWriter, r *http.Request) {
	bps := domainflow.BuiltInBlueprints()
	out := make([]domainflow.ScenarioBlueprintSummary, len(bps))
	for i, bp := range bps {
		out[i] = bp.Summary
	}
	response.WriteJSON(w, http.StatusOK, dto.ScenarioBlueprintsResponse{Blueprints: out})
}

func (h *Handler) CreateFromBlueprint(w http.ResponseWriter, r *http.Request) {
	var req dto.CreateScenarioFromBlueprintRequest
	if fail(w, r, crud.Decode(r, &req)) {
		return
	}
	lang := i18n.Lang(r.Context())
	bp, found := domainflow.GetBlueprint(strings.TrimSpace(req.BlueprintID), string(lang))
	if failCond(w, r, condKey{!found, "scenario.blueprint_not_found"}) {
		return
	}
	entryPath, layoutByPath, seedPages := domainflow.CanonicalPagePath(bp.EntryPagePath), make(map[string]domainflow.CanvasNodePos, len(bp.Pages)), make([]seedPage, len(bp.Pages))
	for i, p := range bp.Pages {
		cp := domainflow.CanonicalPagePath(p.Path)
		layoutByPath[cp] = p.Pos
		trs := make([]store.ScenarioTransition, len(p.Transitions))
		for j, tr := range p.Transitions {
			trs[j] = store.ScenarioTransition{TriggerType: tr.TriggerType, TriggerConfig: tr.TriggerConfig, ConditionsJSON: tr.ConditionsJSON, Priority: tr.Priority, ActionType: tr.ActionType, ActionConfig: tr.ActionConfig, Status: "active"}
		}
		seedPages[i] = seedPage{isEntry: cp == entryPath, transitions: trs, page: store.ScenarioPage{Path: cp, Title: p.Title, PageType: p.PageType, HTMLContent: p.HTMLContent, ConfigJSON: p.ConfigJSON, RequireToken: p.RequireToken, SortOrder: p.SortOrder, Status: "active"}}
	}
	name := strings.TrimSpace(req.Name)
	defaultName := tern(lang == i18n.EN && bp.Summary.NameEN != "", bp.Summary.NameEN, bp.Summary.Name)
	defaultDesc := tern(lang == i18n.EN && bp.Summary.DescEN != "", bp.Summary.DescEN, bp.Summary.Description)
	if createdSc, err := h.createScenarioTx(r.Context(), scenarioSeed{
		scenario: store.Scenario{Name: tern(name != "", name, defaultName), Description: defaultDesc, LayoutHTML: bp.LayoutHTML, ThemeCSS: bp.ThemeCSS, AccessPolicy: string(bp.AccessPolicy), CompletionPath: bp.CompletionPath, Status: "active", Config: domainflow.ScenarioConfig{ReentryPolicy: bp.ReentryPolicy}},
		pages:    seedPages, layoutByPath: layoutByPath, forceUpdate: true,
	}); !failInt(w, r, "create from blueprint failed", err) {
		h.auditLog(r, "scenario_created", createdSc.ID, auditMetaName(createdSc.Name))
		response.WriteJSON(w, http.StatusCreated, createdSc)
	}
}

func (h *Handler) ExportScenario(w http.ResponseWriter, r *http.Request) {
	sc, pages, allTrans, ok := h.loadGraph(w, r, r.PathValue("id"))
	if !ok {
		return
	}
	exp := transferScenario{FormatVersion: "2.0", Name: sc.Name, Description: sc.Description, LayoutHTML: sc.LayoutHTML, ThemeCSS: sc.ThemeCSS, AccessPolicy: sc.AccessPolicy, CompletionPath: sc.CompletionPath, Pages: make([]transferPage, 0, len(pages))}
	idToPath, transByPage := make(map[string]string, len(pages)), make(map[string][]transferTrans, len(pages))
	for _, p := range pages {
		idToPath[p.ID] = domainflow.CanonicalPagePath(p.Path)
	}
	for _, t := range allTrans {
		cfg := t.ActionConfig
		for pid, ppath := range idToPath {
			if rewritten, changed, rerr := domainflow.RewriteTransitionPageRefs(t.ActionType, cfg, pid, "", ppath); rerr == nil && changed {
				cfg = rewritten
			}
		}
		cfg = domainflow.StripTransitionPageIDs(t.ActionType, cfg)
		transByPage[t.FromPageID] = append(transByPage[t.FromPageID], transferTrans{TriggerType: t.TriggerType, TriggerConfig: dto.JSONText(t.TriggerConfig), ConditionsJSON: dto.JSONText(t.ConditionsJSON), Priority: t.Priority, ActionType: t.ActionType, ActionConfig: dto.JSONText(cfg)})
	}
	for _, p := range pages {
		if p.ID == sc.EntryPageID {
			exp.EntryPagePath = p.Path
		}
		reqTok := p.RequireToken
		exp.Pages = append(exp.Pages, transferPage{Path: p.Path, Title: p.Title, PageType: p.PageType, HTMLContent: p.HTMLContent, ConfigJSON: dto.JSONText(p.ConfigJSON), TrackBehaviors: dto.JSONText(p.TrackBehaviors), RequireToken: &reqTok, SortOrder: p.SortOrder, Transitions: nonNil(transByPage[p.ID])})
	}
	if !sc.Config.IsDefault() {
		cfgOut := &transferScenarioConfig{ReentryPolicy: sc.Config.ReentryPolicy, DecisionHosts: append([]string(nil), sc.Config.DecisionHosts...)}
		if len(sc.Config.CanvasLayout) > 0 {
			cfgOut.CanvasLayout = make(map[string]domainflow.CanvasNodePos, len(sc.Config.CanvasLayout))
			for pid, pos := range sc.Config.CanvasLayout {
				if ppath, ok := idToPath[pid]; ok {
					cfgOut.CanvasLayout[ppath] = pos
				}
			}
		}
		exp.Config = cfgOut
	}
	response.WriteJSON(w, http.StatusOK, exp)
}

func validateImportScenario(ctx context.Context, imp *transferScenario) (domainflow.ScenarioConfig, error) {
	if imp.FormatVersion != "" && imp.FormatVersion != "1.0" && imp.FormatVersion != "2.0" {
		return domainflow.ScenarioConfig{}, apperr.NewValidationKey(msg.M("scenario.unsupported_version", msg.Params{"version": imp.FormatVersion}))
	}
	for _, ck := range []condKey{{strings.TrimSpace(imp.Name) == "", "scenario.name_required"}, {len(imp.Pages) == 0, "scenario.page_required"}, {len(imp.Pages) > 400, "flow.page_limit"}, {imp.AccessPolicy != "" && !domainflow.AccessPolicy(imp.AccessPolicy).Valid(), "scenario.invalid_access_policy"}} {
		if ck.bad {
			return domainflow.ScenarioConfig{}, errKey(apperr.ErrValidation, ck.key)
		}
	}
	seenPaths := make(map[string]bool, len(imp.Pages))
	for i := range imp.Pages {
		imp.Pages[i].Path = domainflow.CanonicalPagePath(imp.Pages[i].Path)
		p := imp.Pages[i]
		if err := validatePage(ctx, p.toStorePage("", "")); err != nil {
			return domainflow.ScenarioConfig{}, apperr.NewValidation(err.Error())
		}
		if seenPaths[p.Path] {
			return domainflow.ScenarioConfig{}, apperr.NewValidationKey(msg.M("scenario.duplicate_paths", msg.Params{"path": p.Path}))
		}
		seenPaths[p.Path] = true
		for _, t := range p.Transitions {
			if err := validateTransition(ctx, t.toStoreTrans("", "", "")); err != nil {
				return domainflow.ScenarioConfig{}, apperr.NewValidation(err.Error())
			}
		}
	}
	for _, p := range imp.Pages {
		for _, t := range p.Transitions {
			refs, err := domainflow.ExtractTransitionTargetRefs(t.ActionType, string(t.ActionConfig))
			if err != nil {
				return domainflow.ScenarioConfig{}, apperr.NewValidationKey(msg.M("flow.action_config_invalid", nil))
			}
			for _, ref := range refs {
				if ref.Path != "" && !seenPaths[ref.Path] {
					return domainflow.ScenarioConfig{}, apperr.NewValidationKey(msg.M(contract.FlowTransitionTargetMissing, msg.Params{"action": ref.Action, "path": ref.Path}))
				}
				if ref.Path == "" && ref.TargetPageID != "" {
					return domainflow.ScenarioConfig{}, apperr.NewValidationKey(msg.M(contract.FlowTransitionTargetMissing, msg.Params{"action": ref.Action, "path": ref.TargetPageID}))
				}
			}
		}
	}
	imp.CompletionPath, imp.EntryPagePath = domainflow.CanonicalPagePath(imp.CompletionPath), domainflow.CanonicalPagePath(imp.EntryPagePath)
	if imp.CompletionPath != "" && !seenPaths[imp.CompletionPath] {
		return domainflow.ScenarioConfig{}, apperr.NewValidationKey(msg.M("scenario.completion_missing", msg.Params{"path": imp.CompletionPath}))
	}
	if imp.EntryPagePath != "" && !seenPaths[imp.EntryPagePath] {
		return domainflow.ScenarioConfig{}, errKey(apperr.ErrValidation, "scenario.entry_missing")
	}
	var baseCfg domainflow.ScenarioConfig
	if imp.Config != nil {
		baseCfg.ReentryPolicy, baseCfg.DecisionHosts = imp.Config.ReentryPolicy, imp.Config.DecisionHosts
		baseCfg.Normalize()
		if err := baseCfg.Validate(); err != nil {
			return domainflow.ScenarioConfig{}, apperr.NewValidation(err.Error())
		}
	}
	return baseCfg, nil
}

func (h *Handler) HandleScenarioImport(w http.ResponseWriter, r *http.Request) {
	var imp transferScenario
	if fail(w, r, crud.Decode(r, &imp)) {
		return
	}
	baseCfg, err := validateImportScenario(r.Context(), &imp)
	if fail(w, r, err) {
		return
	}
	var layoutByPath map[string]domainflow.CanvasNodePos
	if imp.Config != nil {
		layoutByPath = imp.Config.CanvasLayout
	}
	seedPages := make([]seedPage, len(imp.Pages))
	for i, p := range imp.Pages {
		trs := make([]store.ScenarioTransition, len(p.Transitions))
		for j, t := range p.Transitions {
			trs[j] = t.toStoreTrans("", "", "")
		}
		seedPages[i] = seedPage{isEntry: p.Path == imp.EntryPagePath, transitions: trs, page: p.toStorePage("", "")}
	}
	if sc, err := h.createScenarioTx(r.Context(), scenarioSeed{
		scenario: store.Scenario{Name: imp.Name, Description: imp.Description, LayoutHTML: imp.LayoutHTML, ThemeCSS: imp.ThemeCSS, AccessPolicy: imp.AccessPolicy, CompletionPath: imp.CompletionPath, Config: baseCfg},
		pages:    seedPages, layoutByPath: layoutByPath,
	}); !failInt(w, r, "import failed", err) {
		h.auditLog(r, "scenario_imported", sc.ID, auditMetaName(sc.Name))
		response.WriteJSON(w, http.StatusCreated, dto.ScenarioImportResponse{Scenario: sc, Pages: len(imp.Pages)})
	}
}
