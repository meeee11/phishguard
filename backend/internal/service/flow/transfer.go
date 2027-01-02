package flow

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	domainflow "phishguard/internal/domain/flow"
	domainkit "phishguard/internal/domain/kit"
	domainsite "phishguard/internal/domain/site"
	domaintracking "phishguard/internal/domain/tracking"
	"phishguard/internal/store"
	"phishguard/pkg/apperr"
	"phishguard/pkg/contract"
	"phishguard/pkg/msg"
	"phishguard/pkg/safeweb"
)

type ScenarioTransferStore interface {
	GetScenario(ctx context.Context, id string) (store.Scenario, error)
	CreateScenario(ctx context.Context, s store.Scenario) (store.Scenario, error)
	UpdateScenario(ctx context.Context, s store.Scenario) (store.Scenario, error)
	SaveScenarioPublishedSnapshot(ctx context.Context, scenarioID string, snap domainflow.ScenarioPublishedSnapshot) error
	ListScenarioPages(ctx context.Context, scenarioID string) ([]store.ScenarioPage, int, error)
	CreateScenarioPage(ctx context.Context, p store.ScenarioPage) (store.ScenarioPage, error)
	ListAllScenarioTransitions(ctx context.Context, scenarioID string) ([]store.ScenarioTransition, error)
	CreateScenarioTransition(ctx context.Context, t store.ScenarioTransition) (store.ScenarioTransition, error)
}

type InstantiateOptions struct {
	NameOverride        string
	FallbackDescription string
	AccentColor         string
	DefaultGridLayout   bool
	FallbackFirstEntry  bool
	OldPageIDs          []string
	LayoutByOldID       map[string]domainflow.CanvasNodePos
}

func ValidScenarioPathFormat(canonPath string) bool {
	if canonPath == "" || strings.Contains(canonPath, "..") || strings.Contains(canonPath, "\\") || strings.Contains(canonPath, "//") {
		return false
	}
	return !strings.ContainsFunc(canonPath, func(r rune) bool {
		return !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '/')
	})
}

func ReservedScenarioPagePrefix(canonPath string) (string, bool) {
	prefix := strings.ToLower(strings.SplitN(canonPath, "/", 2)[0])
	if slices.ContainsFunc(domainsite.DefaultVictimRoutePrefixes, func(p string) bool { return strings.EqualFold(p, prefix) }) {
		return prefix, true
	}
	return "", false
}

func IsValidScenarioPagePath(canonPath string) bool {
	if !ValidScenarioPathFormat(canonPath) {
		return false
	}
	_, reserved := ReservedScenarioPagePrefix(canonPath)
	return !reserved
}

func ValidateScenarioPage(page store.ScenarioPage, requireTitle bool) *apperr.AppError {
	page.Path = domainflow.CanonicalPagePath(page.Path)
	if page.Path == "" || (requireTitle && strings.TrimSpace(page.Title) == "") {
		return apperr.NewValidationKey(msg.M("flow.page_path_required", nil))
	}
	if !ValidScenarioPathFormat(page.Path) {
		return apperr.NewValidationKey(msg.M("flow.page_path_invalid", nil))
	}
	if prefix, reserved := ReservedScenarioPagePrefix(page.Path); reserved {
		return apperr.NewValidationKey(msg.M(contract.FlowPagePathReserved, msg.Params{"prefix": prefix}))
	}
	if page.PageType != "" && !domainflow.PageType(page.PageType).Valid() {
		return apperr.NewValidationKey(msg.M("flow.page_type_invalid", nil))
	}
	if page.RequireToken != 0 && page.RequireToken != 1 {
		return apperr.NewValidationKey(msg.M("flow.require_token_invalid", nil))
	}
	if page.ConfigJSON != "" && !json.Valid([]byte(page.ConfigJSON)) {
		return apperr.NewValidationKey(msg.M("flow.config_json_invalid", nil))
	}
	pc := domainflow.ParsePageConfig(page.ConfigJSON)
	if err := pc.Validate(); err != nil {
		return apperr.NewValidation(err.Error())
	}
	if _, err := domaintracking.ParseTrackBehaviors(page.TrackBehaviors); err != nil {
		return apperr.NewValidationKey(msg.M("flow.track_behaviors_invalid", nil))
	}
	if (page.PageType == string(domainflow.PageRedirect) || page.PageType == string(domainflow.PageExternal)) &&
		strings.TrimSpace(pc.URL) != "" && !safeweb.ValidRedirectTarget(pc.URL) {
		return apperr.NewValidationKey(msg.M("flow.redirect_url_invalid", nil))
	}
	if page.PageType == string(domainflow.PageProxy) && strings.TrimSpace(pc.TargetURL) != "" {
		if _, err := safeweb.ValidateURL(strings.TrimSpace(pc.TargetURL)); err != nil {
			return apperr.NewValidationKey(msg.M("flow.redirect_url_invalid", nil))
		}
	}
	return nil
}

func ValidateScenarioTransition(t store.ScenarioTransition) *apperr.AppError {
	if !domainflow.TriggerType(t.TriggerType).Valid() {
		return apperr.NewValidationKey(msg.M("flow.trigger_type_invalid", nil))
	}
	if !domainflow.ActionType(t.ActionType).Valid() {
		return apperr.NewValidationKey(msg.M("flow.action_type_invalid", nil))
	}
	for _, f := range [3][2]string{{"trigger_config", t.TriggerConfig}, {"conditions_json", t.ConditionsJSON}, {"action_config", t.ActionConfig}} {
		if f[1] != "" && !json.Valid([]byte(f[1])) {
			return apperr.NewValidationKey(msg.M(contract.FlowFieldJSONInvalid, msg.Params{"field": f[0]}))
		}
	}
	var cfg domainflow.ActionConfig
	if t.ActionConfig != "" {
		if err := json.Unmarshal([]byte(t.ActionConfig), &cfg); err != nil {
			return apperr.NewValidationKey(msg.M("flow.action_config_invalid", nil)).WithCause(err)
		}
	}
	switch t.ActionType {
	case string(domainflow.ActionNavigate), string(domainflow.ActionLanding), string(domainflow.ActionEndFlow):
		path, err := domainflow.NavigateActionPath(t.ActionConfig)
		if err != nil {
			return apperr.NewValidationKey(msg.M("flow.action_config_invalid", nil)).WithCause(err)
		}
		if path == "" && strings.TrimSpace(cfg.TargetPageID) == "" {
			if t.ActionType == string(domainflow.ActionNavigate) {
				return apperr.NewValidationKey(msg.M("flow.navigate_path_required", nil))
			}
			return apperr.NewValidationKey(msg.M(contract.FlowActionCompletePathRequired, msg.Params{"action": t.ActionType}))
		}
	case string(domainflow.ActionRedirect):
		if strings.TrimSpace(cfg.URL) != "" && !safeweb.ValidRedirectTarget(cfg.URL) {
			return apperr.NewValidationKey(msg.M("flow.redirect_url_invalid", nil))
		}
	case string(domainflow.ActionWebhook):
		if strings.TrimSpace(cfg.URL) != "" {
			if _, err := safeweb.ValidateURL(strings.TrimSpace(cfg.URL)); err != nil {
				return apperr.NewValidationKey(msg.M("flow.redirect_url_invalid", nil))
			}
		}
	case string(domainflow.ActionFeedback):
		if !cfg.FeedbackMode.Valid() {
			return apperr.NewValidation(fmt.Sprintf("invalid feedback_mode: %q", cfg.FeedbackMode))
		}
		if cfg.DelayMs < 0 || cfg.DelayMs > domainflow.MaxFeedbackDelayMs {
			return apperr.NewValidation(fmt.Sprintf("delay_ms must be between 0 and %d", domainflow.MaxFeedbackDelayMs))
		}
	case string(domainflow.ActionPipeline):
		if len(cfg.Steps) == 0 {
			return apperr.NewValidation("pipeline requires at least one step")
		}
		if len(cfg.Steps) > domainflow.MaxPipelineSteps {
			return apperr.NewValidation(fmt.Sprintf("pipeline exceeds maximum of %d steps", domainflow.MaxPipelineSteps))
		}
		for _, step := range cfg.Steps {
			if err := domainflow.ValidatePipelineStep(step); err != nil {
				return apperr.NewValidation(err.Error())
			}
		}
	}
	return nil
}

func ValidateScenarioSnapshot(snap *domainkit.ScenarioSnapshot, maxPages, maxTransitions, maxHTMLBytes int, defaultMissingTitle bool) (domainflow.ScenarioConfig, *apperr.AppError) {
	if len(snap.Pages) == 0 {
		return domainflow.ScenarioConfig{}, apperr.NewValidationKey(msg.M("scenario.page_required", nil))
	}
	if maxPages > 0 && len(snap.Pages) > maxPages {
		return domainflow.ScenarioConfig{}, apperr.NewValidationKey(msg.M("flow.page_limit", nil))
	}
	if maxHTMLBytes > 0 && (len(snap.LayoutHTML) > maxHTMLBytes || len(snap.ThemeCSS) > maxHTMLBytes) {
		return domainflow.ScenarioConfig{}, apperr.NewValidation("scenario layout or theme exceeds size limit")
	}
	if snap.AccessPolicy != "" && !domainflow.AccessPolicy(snap.AccessPolicy).Valid() {
		return domainflow.ScenarioConfig{}, apperr.NewValidationKey(msg.M("scenario.invalid_access_policy", nil))
	}
	var scCfg domainflow.ScenarioConfig
	if snap.Config != nil {
		scCfg = domainflow.ScenarioConfig{
			ReentryPolicy: snap.Config.ReentryPolicy,
			DecisionHosts: snap.Config.DecisionHosts,
			CanvasLayout:  snap.Config.CanvasLayout,
		}
		scCfg.Normalize()
		if err := scCfg.Validate(); err != nil {
			return domainflow.ScenarioConfig{}, apperr.NewValidation(err.Error())
		}
		snap.Config.ReentryPolicy = scCfg.ReentryPolicy
		snap.Config.DecisionHosts = scCfg.DecisionHosts
		snap.Config.CanvasLayout = scCfg.CanvasLayout
	}
	seen := make(map[string]bool, len(snap.Pages))
	totalTransitions := 0
	for i := range snap.Pages {
		p := &snap.Pages[i]
		p.Path = domainflow.CanonicalPagePath(p.Path)
		if defaultMissingTitle && strings.TrimSpace(p.Title) == "" && p.Path != "" {
			p.Title = p.Path
		}
		if p.PageType == "" {
			p.PageType = string(domainflow.PageStatic)
		}
		reqTok := p.EffectiveRequireToken()
		p.RequireToken = &reqTok
		if maxHTMLBytes > 0 && len(p.HTMLContent) > maxHTMLBytes {
			return domainflow.ScenarioConfig{}, apperr.NewValidation(fmt.Sprintf("page %q html_content exceeds size limit", p.Path))
		}
		if aerr := ValidateScenarioPage(store.ScenarioPage{
			Path: p.Path, Title: p.Title, PageType: p.PageType, HTMLContent: p.HTMLContent,
			ConfigJSON: p.ConfigJSON, TrackBehaviors: p.TrackBehaviors, RequireToken: reqTok, SortOrder: p.SortOrder,
		}, true); aerr != nil {
			return domainflow.ScenarioConfig{}, aerr
		}
		if seen[p.Path] {
			return domainflow.ScenarioConfig{}, apperr.NewValidationKey(msg.M("scenario.duplicate_paths", msg.Params{"path": p.Path}))
		}
		seen[p.Path] = true
		totalTransitions += len(p.Transitions)
		if maxTransitions > 0 && totalTransitions > maxTransitions {
			return domainflow.ScenarioConfig{}, apperr.NewValidation("scenario exceeds maximum transitions limit")
		}
		for _, tr := range p.Transitions {
			if aerr := ValidateScenarioTransition(store.ScenarioTransition{
				TriggerType: tr.TriggerType, TriggerConfig: tr.TriggerConfig, ConditionsJSON: tr.ConditionsJSON,
				Priority: tr.Priority, ActionType: tr.ActionType, ActionConfig: tr.ActionConfig,
			}); aerr != nil {
				return domainflow.ScenarioConfig{}, aerr
			}
		}
	}
	for _, p := range snap.Pages {
		for _, tr := range p.Transitions {
			refs, err := domainflow.ExtractTransitionTargetRefs(tr.ActionType, tr.ActionConfig)
			if err != nil {
				return domainflow.ScenarioConfig{}, apperr.NewValidationKey(msg.M("flow.action_config_invalid", nil))
			}
			for _, ref := range refs {
				if ref.Path != "" && !seen[ref.Path] {
					return domainflow.ScenarioConfig{}, apperr.NewValidationKey(msg.M(contract.FlowTransitionTargetMissing, msg.Params{"action": ref.Action, "path": ref.Path}))
				}
				if ref.Path == "" && ref.TargetPageID != "" {
					return domainflow.ScenarioConfig{}, apperr.NewValidationKey(msg.M(contract.FlowTransitionTargetMissing, msg.Params{"action": ref.Action, "path": ref.TargetPageID}))
				}
			}
		}
	}
	snap.EntryPagePath = domainflow.CanonicalPagePath(snap.EntryPagePath)
	if snap.EntryPagePath != "" && !seen[snap.EntryPagePath] {
		return domainflow.ScenarioConfig{}, apperr.NewValidationKey(msg.M("scenario.entry_missing", nil))
	}
	snap.CompletionPath = domainflow.CanonicalPagePath(snap.CompletionPath)
	if snap.CompletionPath != "" && !seen[snap.CompletionPath] {
		return domainflow.ScenarioConfig{}, apperr.NewValidationKey(msg.M("scenario.completion_missing", msg.Params{"path": snap.CompletionPath}))
	}
	return scCfg, nil
}

func CaptureScenarioSnapshot(ctx context.Context, st ScenarioTransferStore, scenarioID string) (*domainkit.ScenarioSnapshot, store.Scenario, error) {
	sc, err := st.GetScenario(ctx, scenarioID)
	if err != nil {
		return nil, store.Scenario{}, err
	}
	pages, _, err := st.ListScenarioPages(ctx, scenarioID)
	if err != nil {
		return nil, store.Scenario{}, err
	}
	allTrans, err := st.ListAllScenarioTransitions(ctx, scenarioID)
	if err != nil {
		return nil, store.Scenario{}, err
	}
	snap := &domainkit.ScenarioSnapshot{
		FormatVersion: "1.0", Name: sc.Name, Description: sc.Description, LayoutHTML: sc.LayoutHTML,
		ThemeCSS: sc.ThemeCSS, AccessPolicy: sc.AccessPolicy, CompletionPath: sc.CompletionPath,
		Pages: make([]domainkit.ScenarioPageSnapshot, 0, len(pages)),
	}
	idToPath := make(map[string]string, len(pages))
	for _, p := range pages {
		cp := domainflow.CanonicalPagePath(p.Path)
		idToPath[p.ID] = cp
		if p.ID == sc.EntryPageID {
			snap.EntryPagePath = cp
		}
	}
	transByPage := make(map[string][]domainkit.ScenarioTransitionSnapshot, len(pages))
	for _, tr := range allTrans {
		cfg := domainflow.ExportTransitionActionConfig(tr.ActionType, tr.ActionConfig, idToPath)
		transByPage[tr.FromPageID] = append(transByPage[tr.FromPageID], domainkit.ScenarioTransitionSnapshot{
			TriggerType: tr.TriggerType, TriggerConfig: tr.TriggerConfig, ConditionsJSON: tr.ConditionsJSON,
			Priority: tr.Priority, ActionType: tr.ActionType, ActionConfig: cfg,
		})
	}
	for _, p := range pages {
		reqTok := p.RequireToken
		ts := transByPage[p.ID]
		if ts == nil {
			ts = []domainkit.ScenarioTransitionSnapshot{}
		}
		snap.Pages = append(snap.Pages, domainkit.ScenarioPageSnapshot{
			Path: p.Path, Title: p.Title, PageType: p.PageType, HTMLContent: p.HTMLContent, ConfigJSON: p.ConfigJSON,
			TrackBehaviors: p.TrackBehaviors, RequireToken: &reqTok, SortOrder: p.SortOrder, Transitions: ts,
		})
	}
	if !sc.Config.IsDefault() {
		cfgOut := &domainkit.ScenarioConfigSnapshot{ReentryPolicy: sc.Config.ReentryPolicy, DecisionHosts: append([]string(nil), sc.Config.DecisionHosts...)}
		if len(sc.Config.CanvasLayout) > 0 {
			cfgOut.CanvasLayout = make(map[string]domainflow.CanvasNodePos, len(sc.Config.CanvasLayout))
			for pid, pos := range sc.Config.CanvasLayout {
				if ppath, ok := idToPath[pid]; ok {
					cfgOut.CanvasLayout[ppath] = pos
				}
			}
		}
		snap.Config = cfgOut
	}
	return snap, sc, nil
}

func InstantiateScenarioTx(txCtx context.Context, st ScenarioTransferStore, snap domainkit.ScenarioSnapshot, opts InstantiateOptions) (store.Scenario, error) {
	policy := strings.TrimSpace(snap.AccessPolicy)
	if !domainflow.AccessPolicy(policy).Valid() {
		policy = string(domainflow.AccessVisitedOrCurrent)
	}
	var scCfg domainflow.ScenarioConfig
	if snap.Config != nil {
		scCfg.ReentryPolicy, scCfg.DecisionHosts = snap.Config.ReentryPolicy, append([]string(nil), snap.Config.DecisionHosts...)
	}
	scCfg.Normalize()
	applyAccent := func(s string) string {
		if opts.AccentColor == "" {
			return s
		}
		return domainkit.ApplyAccent(s, opts.AccentColor)
	}
	createdSc, err := st.CreateScenario(txCtx, store.Scenario{
		Name:           cmp.Or(strings.TrimSpace(opts.NameOverride), snap.Name),
		Description:    cmp.Or(strings.TrimSpace(snap.Description), strings.TrimSpace(opts.FallbackDescription)),
		LayoutHTML:     applyAccent(snap.LayoutHTML),
		ThemeCSS:       applyAccent(snap.ThemeCSS),
		AccessPolicy:   policy,
		CompletionPath: domainflow.CanonicalPagePath(snap.CompletionPath),
		Status:         "active",
		Config:         scCfg,
	})
	if err != nil {
		return store.Scenario{}, fmt.Errorf("create scenario: %w", err)
	}
	oldToNew := make(map[string]string, len(opts.OldPageIDs))
	pathToID := make(map[string]string, len(snap.Pages))
	newIDs := make([]string, len(snap.Pages))
	entryNorm := domainflow.CanonicalPagePath(snap.EntryPagePath)
	layout := make(map[string]domainflow.CanvasNodePos, len(snap.Pages))
	var createdPages []store.ScenarioPage
	var createdTransitions []store.ScenarioTransition
	for i, p := range snap.Pages {
		cpPath := domainflow.CanonicalPagePath(p.Path)
		pType := strings.TrimSpace(p.PageType)
		if !domainflow.PageType(pType).Valid() {
			pType = string(domainflow.PageStatic)
		}
		cp, err := st.CreateScenarioPage(txCtx, store.ScenarioPage{
			ScenarioID: createdSc.ID, Path: cpPath, Title: p.Title, PageType: pType,
			HTMLContent: applyAccent(p.HTMLContent), ConfigJSON: cmp.Or(strings.TrimSpace(p.ConfigJSON), "{}"),
			TrackBehaviors: p.TrackBehaviors, RequireToken: p.EffectiveRequireToken(), SortOrder: p.SortOrder, Status: "active",
		})
		if err != nil {
			return store.Scenario{}, fmt.Errorf("create page %s: %w", cpPath, err)
		}
		createdPages = append(createdPages, cp)
		newIDs[i] = cp.ID
		pathToID[cpPath] = cp.ID
		if i < len(opts.OldPageIDs) && opts.OldPageIDs[i] != "" {
			oldToNew[opts.OldPageIDs[i]] = cp.ID
		}
		if opts.LayoutByOldID != nil && i < len(opts.OldPageIDs) {
			if pos, ok := opts.LayoutByOldID[opts.OldPageIDs[i]]; ok {
				layout[cp.ID] = pos
			}
		} else if snap.Config != nil && len(snap.Config.CanvasLayout) > 0 {
			if pos, ok := snap.Config.CanvasLayout[cpPath]; ok {
				layout[cp.ID] = pos
			}
		}
		if opts.DefaultGridLayout {
			if _, ok := layout[cp.ID]; !ok {
				layout[cp.ID] = domainflow.CanvasNodePos{X: 80 + i*340, Y: 140}
			}
		}
		if cpPath == entryNorm || (opts.FallbackFirstEntry && createdSc.EntryPageID == "" && i == 0) {
			createdSc.EntryPageID = cp.ID
		}
	}
	var remapOld map[string]string
	if len(oldToNew) > 0 {
		remapOld = oldToNew
	}
	for i, p := range snap.Pages {
		for _, tr := range p.Transitions {
			createdTr, err := st.CreateScenarioTransition(txCtx, store.ScenarioTransition{
				ScenarioID: createdSc.ID, FromPageID: newIDs[i], TriggerType: tr.TriggerType,
				TriggerConfig: cmp.Or(strings.TrimSpace(tr.TriggerConfig), "{}"), ConditionsJSON: cmp.Or(strings.TrimSpace(tr.ConditionsJSON), "{}"),
				Priority: tr.Priority, ActionType: tr.ActionType,
				ActionConfig: domainflow.RemapTransitionPageIDs(tr.ActionType, tr.ActionConfig, remapOld, pathToID), Status: "active",
			})
			if err != nil {
				return store.Scenario{}, fmt.Errorf("create transition for %s: %w", p.Path, err)
			}
			createdTransitions = append(createdTransitions, createdTr)
		}
	}
	if len(layout) > 0 {
		createdSc.Config.CanvasLayout = layout
	}
	nowStr := time.Now().UTC().Format(time.RFC3339)
	createdSc.Config.PublishedVersion = 1
	createdSc.Config.PublishedAt = nowStr
	createdSc.Config.DraftDirty = false
	if createdSc, err = st.UpdateScenario(txCtx, createdSc); err != nil {
		return store.Scenario{}, fmt.Errorf("update scenario entry/layout: %w", err)
	}
	if err := st.SaveScenarioPublishedSnapshot(txCtx, createdSc.ID, domainflow.ScenarioPublishedSnapshot{
		Version: 1, PublishedAt: nowStr, Scenario: createdSc, Pages: createdPages, Transitions: createdTransitions,
	}); err != nil {
		return store.Scenario{}, fmt.Errorf("save initial scenario snapshot: %w", err)
	}
	return createdSc, nil
}
