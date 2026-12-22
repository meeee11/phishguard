package kit

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"fishtool/internal/api/dto"
	"fishtool/internal/api/handler/crud"
	"fishtool/internal/api/response"
	"fishtool/internal/api/shared"
	"fishtool/internal/builtin"
	domainflow "fishtool/internal/domain/flow"
	domainkit "fishtool/internal/domain/kit"
	domainsite "fishtool/internal/domain/site"
	domaintemplate "fishtool/internal/domain/template"
	domaintracking "fishtool/internal/domain/tracking"
	"fishtool/internal/service/sitehost"
	"fishtool/internal/store"
	"fishtool/pkg/apperr"
	"fishtool/pkg/contract"
	"fishtool/pkg/msg"
	"fishtool/pkg/safeweb"
)

type Handler struct {
	store store.Store
	audit shared.AuditFn
}

func New(st store.Store, audit shared.AuditFn) *Handler { return &Handler{store: st, audit: audit} }

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

func requestLocale(r *http.Request, explicit string) string {
	return firstNonEmpty(explicit, r.URL.Query().Get("locale"), r.Header.Get("Accept-Language"))
}

func matchFilter(k domainkit.DrillKit, f domainkit.Filter, hasEmailOnly, hasScenarioOnly bool) bool {
	if (f.Source != "" && string(k.Source) != f.Source) || (f.Kind != "" && string(k.Kind) != f.Kind) ||
		(f.Category != "" && k.Category != f.Category) || (f.Channel != "" && k.Channel != f.Channel) ||
		(f.Difficulty != "" && k.Difficulty != f.Difficulty) || (hasEmailOnly && !k.HasEmail) || (hasScenarioOnly && !k.HasScenario) {
		return false
	}
	if q := strings.ToLower(strings.TrimSpace(f.Search)); q != "" {
		return strings.Contains(strings.ToLower(strings.Join([]string{
			k.Name, k.Description, k.Category, k.Channel, strings.Join(k.Tags, " "), strings.Join(k.Highlights, " "),
		}, " ")), q)
	}
	return true
}

func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		q := r.URL.Query()
		f := domainkit.Filter{
			Source: strings.TrimSpace(q.Get("source")), Kind: strings.TrimSpace(q.Get("kind")),
			Category: strings.TrimSpace(q.Get("category")), Channel: strings.TrimSpace(q.Get("channel")),
			Difficulty: strings.TrimSpace(q.Get("difficulty")), Search: strings.TrimSpace(q.Get("q")),
		}
		hasEmailOnly, hasScenarioOnly := q.Get("has_email") == "1" || q.Get("has_email") == "true", q.Get("has_scenario") == "1" || q.Get("has_scenario") == "true"
		builtinKits := builtin.ListKits(requestLocale(r, ""))
		customKits, err := h.store.ListDrillKits(r.Context(), domainkit.Filter{})
		crud.CheckInt(err, "list drill kits failed")
		all := append(append(make([]domainkit.DrillKit, 0, len(customKits)+len(builtinKits)), customKits...), builtinKits...)
		counts, items := dto.DrillKitCounts{Total: len(all)}, make([]domainkit.DrillKit, 0, len(all))
		for _, k := range all {
			if k.Source == domainkit.SourceBuiltin {
				counts.Builtin++
			} else {
				counts.Custom++
			}
			switch k.Kind {
			case domainkit.KindBundle:
				counts.Bundle++
			case domainkit.KindEmail:
				counts.Email++
			case domainkit.KindScenario:
				counts.Scenario++
			}
			if matchFilter(k, f, hasEmailOnly, hasScenarioOnly) {
				items = append(items, k)
			}
		}
		response.WriteJSON(w, http.StatusOK, dto.DrillKitListResponse{Items: items, Total: len(items), Counts: counts})
	})
}

func (h *Handler) PagePresets(w http.ResponseWriter, r *http.Request) {
	response.WriteJSON(w, http.StatusOK, dto.PagePresetsResponse{Presets: builtin.ListPagePresets(requestLocale(r, ""))})
}

func (h *Handler) Get(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if k, ok := builtin.GetKit(id, requestLocale(r, "")); ok {
		response.WriteJSON(w, http.StatusOK, k)
		return
	}
	if k, ok := crud.GetByID(w, r, id, h.store.GetDrillKit, "kit.not_found", "kit.query_failed"); ok {
		response.WriteJSON(w, http.StatusOK, k)
	}
}

func (h *Handler) Create(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		req := crud.MustDecode[dto.CreateDrillKitRequest](r)
		emailSnap, scenarioSnap, defaultName := req.Email, req.Scenario, strings.TrimSpace(req.Name)
		if cid := strings.TrimSpace(req.FromCampaignID); cid != "" {
			camp, err := h.store.GetCampaign(r.Context(), cid)
			camp = crud.Lookup("campaign.not_found", "campaign.query_failed", camp, err)
			defaultName = firstNonEmpty(defaultName, camp.Name)
			if emailSnap == nil && req.FromEmailTemplateID == "" && camp.EmailTemplateID != "" {
				req.FromEmailTemplateID = camp.EmailTemplateID
			}
			if scenarioSnap == nil && req.FromScenarioID == "" && camp.SiteServiceID != "" {
				if site, err := h.store.GetSiteService(r.Context(), camp.SiteServiceID); err == nil {
					if site.ScenarioID != "" {
						req.FromScenarioID = site.ScenarioID
					} else {
						for _, m := range site.Config.Mounts {
							if m.Kind == domainsite.MountKindScenario && m.ScenarioID != "" {
								req.FromScenarioID = m.ScenarioID
								break
							}
						}
					}
				}
			}
		}
		if tid := strings.TrimSpace(req.FromEmailTemplateID); tid != "" && emailSnap == nil {
			snap, tplName, err := h.captureEmailTemplate(r.Context(), tid)
			crud.MustLookupErr(err, "template.not_found", "kit.query_failed")
			emailSnap, defaultName = snap, firstNonEmpty(defaultName, tplName)
		}
		if sid := strings.TrimSpace(req.FromScenarioID); sid != "" && scenarioSnap == nil {
			snap, scName, err := h.captureScenario(r.Context(), sid)
			crud.MustLookupErr(err, "scenario.not_found", "scenario.query_failed")
			scenarioSnap, defaultName = snap, firstNonEmpty(defaultName, scName)
		}
		h.mustSaveNewKit(w, r, domainkit.DrillKit{
			Source: domainkit.SourceCustom, Name: defaultName, Description: strings.TrimSpace(req.Description),
			Category: strings.TrimSpace(req.Category), Channel: strings.TrimSpace(req.Channel),
			Difficulty: strings.TrimSpace(req.Difficulty), AccentColor: req.AccentColor,
			Tags: cleanStringSlice(req.Tags), Highlights: cleanStringSlice(req.Highlights),
			Email: emailSnap, Scenario: scenarioSnap, CreatedBy: actorName(r),
		}, "drill_kit_created", "create drill kit failed")
	})
}

func (h *Handler) Update(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		id := r.PathValue("id")
		if builtin.IsBuiltinID(id) {
			crud.Fail(apperr.NewForbiddenKey(msg.M("kit.builtin_read_only", nil)))
		}
		existing, err := h.store.GetDrillKit(r.Context(), id)
		existing = crud.Lookup("kit.not_found", "kit.query_failed", existing, err)
		req := crud.MustDecode[dto.UpdateDrillKitRequest](r)
		for _, p := range [5][2]*string{
			{&existing.Name, req.Name}, {&existing.Description, req.Description}, {&existing.Category, req.Category},
			{&existing.Channel, req.Channel}, {&existing.Difficulty, req.Difficulty},
		} {
			if p[1] != nil {
				*p[0] = strings.TrimSpace(*p[1])
			}
		}
		if req.AccentColor != nil {
			existing.AccentColor = *req.AccentColor
		}
		if req.Tags != nil {
			existing.Tags = cleanStringSlice(req.Tags)
		}
		if req.Highlights != nil {
			existing.Highlights = cleanStringSlice(req.Highlights)
		}
		switch {
		case req.ClearEmail:
			existing.Email = nil
		case req.Email != nil:
			existing.Email = req.Email
		case strings.TrimSpace(req.FromEmailTemplateID) != "":
			snap, _, err := h.captureEmailTemplate(r.Context(), strings.TrimSpace(req.FromEmailTemplateID))
			crud.MustLookupErr(err, "template.not_found", "kit.query_failed")
			existing.Email = snap
		}
		switch {
		case req.ClearScenario:
			existing.Scenario = nil
		case req.Scenario != nil:
			existing.Scenario = req.Scenario
		case strings.TrimSpace(req.FromScenarioID) != "":
			snap, _, err := h.captureScenario(r.Context(), strings.TrimSpace(req.FromScenarioID))
			crud.MustLookupErr(err, "scenario.not_found", "scenario.query_failed")
			existing.Scenario = snap
		}
		crud.Check(validateKitForSave(&existing))
		updated, err := h.store.UpdateDrillKit(r.Context(), existing)
		crud.CheckInt(err, "update drill kit failed")
		h.writeAudit(r, "drill_kit_updated", updated.ID, map[string]any{"name": updated.Name, "kind": updated.Kind})
		response.WriteJSON(w, http.StatusOK, updated)
	})
}

func (h *Handler) Delete(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		id := r.PathValue("id")
		if builtin.IsBuiltinID(id) {
			crud.Fail(apperr.NewForbiddenKey(msg.M("kit.builtin_read_only", nil)))
		}
		existing, err := h.store.GetDrillKit(r.Context(), id)
		existing = crud.Lookup("kit.not_found", "kit.query_failed", existing, err)
		crud.CheckInt(h.store.DeleteDrillKit(r.Context(), id), "delete drill kit failed")
		h.writeAudit(r, "drill_kit_deleted", id, map[string]any{"name": existing.Name, "kind": existing.Kind})
		w.WriteHeader(http.StatusNoContent)
	})
}

func mustDecodeOptional[T any](r *http.Request) T {
	var req T
	crud.Check(crud.DecodeOptional(r, &req))
	return req
}

func (h *Handler) Clone(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		id, req := r.PathValue("id"), mustDecodeOptional[dto.CloneDrillKitRequest](r)
		src, err := h.loadKit(r.Context(), id, requestLocale(r, req.Locale), true)
		src = crud.Lookup("kit.not_found", "kit.query_failed", src, err)
		src.ID, src.Source, src.CreatedBy, src.Name = "", domainkit.SourceCustom, actorName(r), firstNonEmpty(req.Name, src.Name+" (Copy)")
		created, err := h.store.CreateDrillKit(r.Context(), src)
		crud.CheckInt(err, "clone drill kit failed")
		h.writeAudit(r, "drill_kit_cloned", created.ID, map[string]any{"name": created.Name, "source_id": id})
		response.WriteJSON(w, http.StatusCreated, created)
	})
}

func (h *Handler) Instantiate(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		id, req := r.PathValue("id"), mustDecodeOptional[dto.InstantiateDrillKitRequest](r)
		k, err := h.loadKit(r.Context(), id, requestLocale(r, req.Locale), true)
		k = crud.Lookup("kit.not_found", "kit.query_failed", k, err)
		wantEmail, wantScenario := k.HasEmail, k.HasScenario
		if req.CreateEmail != nil {
			wantEmail = *req.CreateEmail
		}
		if req.CreateScenario != nil {
			wantScenario = *req.CreateScenario
		}
		crud.ReqVal(wantEmail || wantScenario, "kit.instantiate_empty")
		crud.ReqVal(!wantEmail || k.HasEmail, "kit.no_email")
		crud.ReqVal(!wantScenario || k.HasScenario, "kit.no_scenario")
		accent := k.AccentColor
		if strings.TrimSpace(req.AccentColor) != "" {
			accent = domainkit.SanitizeAccentColor(req.AccentColor)
		}
		emailName, scenarioName := firstNonEmpty(req.EmailName, req.NamePrefix, k.Name), firstNonEmpty(req.ScenarioName, req.NamePrefix, k.Name)
		var out dto.InstantiateDrillKitResponse
		crud.CheckInt(h.store.RunInTx(r.Context(), func(txCtx context.Context) error {
			if wantEmail && k.Email != nil {
				em := *k.Email
				createdTpl, err := h.store.CreateEmailTemplate(txCtx, store.EmailTemplate{
					Name: emailName, Type: firstNonEmpty(em.Type, k.Category, "general"), Subject: em.Subject,
					HTMLBody: domainkit.ApplyAccent(em.HTMLBody, accent), TextBody: em.TextBody, Notes: em.Notes, Status: "active", LinkLabels: em.LinkLabels,
				})
				if err != nil {
					return err
				}
				out.EmailTemplate = &createdTpl
			}
			if wantScenario && k.Scenario != nil {
				createdSc, err := h.instantiateScenarioTx(txCtx, *k.Scenario, scenarioName, k.Description, accent)
				if err != nil {
					return err
				}
				out.Scenario = &createdSc
			}
			return nil
		}), "instantiate drill kit failed")
		meta := map[string]any{"kit_id": id, "kit_name": k.Name}
		if out.EmailTemplate != nil {
			meta["email_template_id"] = out.EmailTemplate.ID
		}
		if out.Scenario != nil {
			meta["scenario_id"] = out.Scenario.ID
		}
		h.writeAudit(r, "drill_kit_instantiated", id, meta)
		response.WriteJSON(w, http.StatusCreated, out)
	})
}

func (h *Handler) Export(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		k, err := h.loadKit(r.Context(), r.PathValue("id"), requestLocale(r, ""), true)
		k = crud.Lookup("kit.not_found", "kit.query_failed", k, err)
		response.WriteJSON(w, http.StatusOK, dto.DrillKitExportDocument{
			FormatVersion: "1.0", Name: k.Name, Description: k.Description, Category: k.Category,
			Channel: k.Channel, Difficulty: k.Difficulty, AccentColor: k.AccentColor,
			Tags: k.Tags, Highlights: k.Highlights, Email: k.Email, Scenario: k.Scenario,
		})
	})
}

func (h *Handler) Import(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		doc := crud.MustDecode[dto.DrillKitExportDocument](r)
		if doc.FormatVersion != "" && doc.FormatVersion != "1.0" {
			crud.Fail(apperr.NewValidationKey(msg.M("kit.unsupported_version", msg.Params{"version": doc.FormatVersion})))
		}
		h.mustSaveNewKit(w, r, domainkit.DrillKit{
			Source: domainkit.SourceCustom, Name: strings.TrimSpace(doc.Name), Description: strings.TrimSpace(doc.Description),
			Category: strings.TrimSpace(doc.Category), Channel: strings.TrimSpace(doc.Channel),
			Difficulty: strings.TrimSpace(doc.Difficulty), AccentColor: doc.AccentColor,
			Tags: cleanStringSlice(doc.Tags), Highlights: cleanStringSlice(doc.Highlights),
			Email: doc.Email, Scenario: doc.Scenario, CreatedBy: actorName(r),
		}, "drill_kit_imported", "import drill kit failed")
	})
}

func (h *Handler) mustSaveNewKit(w http.ResponseWriter, r *http.Request, k domainkit.DrillKit, auditAction, errMsg string) {
	crud.Check(validateKitForSave(&k))
	created, err := h.store.CreateDrillKit(r.Context(), k)
	crud.CheckInt(err, errMsg)
	h.writeAudit(r, auditAction, created.ID, map[string]any{"name": created.Name, "kind": created.Kind})
	response.WriteJSON(w, http.StatusCreated, created)
}

func (h *Handler) loadKit(ctx context.Context, id, locale string, rawAccent bool) (domainkit.DrillKit, error) {
	if rawAccent {
		if k, ok := builtin.GetKitRaw(id, locale); ok {
			return k, nil
		}
	} else if k, ok := builtin.GetKit(id, locale); ok {
		return k, nil
	}
	return h.store.GetDrillKit(ctx, id)
}

func (h *Handler) captureEmailTemplate(ctx context.Context, templateID string) (*domainkit.EmailSnapshot, string, error) {
	tpl, err := h.store.GetEmailTemplate(ctx, templateID)
	if err != nil {
		return nil, "", err
	}
	return &domainkit.EmailSnapshot{
		Name: tpl.Name, Type: tpl.Type, Subject: tpl.Subject, HTMLBody: tpl.HTMLBody,
		TextBody: tpl.TextBody, Notes: tpl.Notes, LinkLabels: tpl.LinkLabels,
	}, tpl.Name, nil
}

func (h *Handler) captureScenario(ctx context.Context, scenarioID string) (*domainkit.ScenarioSnapshot, string, error) {
	sc, err := h.store.GetScenario(ctx, scenarioID)
	if err != nil {
		return nil, "", err
	}
	pages, _, err := h.store.ListScenarioPages(ctx, scenarioID)
	if err != nil {
		return nil, "", err
	}
	snap := &domainkit.ScenarioSnapshot{
		FormatVersion: "2.0", Name: sc.Name, Description: sc.Description, LayoutHTML: sc.LayoutHTML,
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
	for _, p := range pages {
		trans, _, err := h.store.ListScenarioTransitions(ctx, p.ID)
		if err != nil {
			return nil, "", err
		}
		ts := make([]domainkit.ScenarioTransitionSnapshot, 0, len(trans))
		for _, tr := range trans {
			cfg := tr.ActionConfig
			for pid, ppath := range idToPath {
				if rewritten, changed, rerr := domainflow.RewriteTransitionPageRefs(tr.ActionType, cfg, pid, "", ppath); rerr == nil && changed {
					cfg = rewritten
				}
			}
			cfg = domainflow.StripTransitionPageIDs(tr.ActionType, cfg)
			ts = append(ts, domainkit.ScenarioTransitionSnapshot{
				TriggerType: tr.TriggerType, TriggerConfig: tr.TriggerConfig, ConditionsJSON: tr.ConditionsJSON,
				Priority: tr.Priority, ActionType: tr.ActionType, ActionConfig: cfg,
			})
		}
		reqTok := p.RequireToken
		snap.Pages = append(snap.Pages, domainkit.ScenarioPageSnapshot{
			Path: p.Path, Title: p.Title, PageType: p.PageType, HTMLContent: p.HTMLContent, ConfigJSON: p.ConfigJSON,
			TrackBehaviors: p.TrackBehaviors, RequireToken: &reqTok, SortOrder: p.SortOrder, Transitions: ts,
		})
	}
	return snap, sc.Name, nil
}

func (h *Handler) instantiateScenarioTx(txCtx context.Context, snap domainkit.ScenarioSnapshot, name, fallbackDesc, accent string) (store.Scenario, error) {
	policy := strings.TrimSpace(snap.AccessPolicy)
	if !domainflow.AccessPolicy(policy).Valid() {
		policy = string(domainflow.AccessVisitedOrCurrent)
	}
	var scCfg domainflow.ScenarioConfig
	if snap.Config != nil {
		scCfg.ReentryPolicy, scCfg.DecisionHosts = snap.Config.ReentryPolicy, append([]string(nil), snap.Config.DecisionHosts...)
	}
	scCfg.Normalize()
	createdSc, err := h.store.CreateScenario(txCtx, store.Scenario{
		Name: name, Description: firstNonEmpty(snap.Description, fallbackDesc),
		LayoutHTML: domainkit.ApplyAccent(snap.LayoutHTML, accent), ThemeCSS: domainkit.ApplyAccent(snap.ThemeCSS, accent),
		AccessPolicy: policy, CompletionPath: domainflow.CanonicalPagePath(snap.CompletionPath), Status: "active", Config: scCfg,
	})
	if err != nil {
		return store.Scenario{}, err
	}
	pathToID, layout, entryNorm := make(map[string]string, len(snap.Pages)), make(map[string]domainflow.CanvasNodePos, len(snap.Pages)), domainflow.CanonicalPagePath(snap.EntryPagePath)
	for i, p := range snap.Pages {
		cpPath, pType := domainflow.CanonicalPagePath(p.Path), strings.TrimSpace(p.PageType)
		if !domainflow.PageType(pType).Valid() {
			pType = string(domainflow.PageStatic)
		}
		cp, err := h.store.CreateScenarioPage(txCtx, store.ScenarioPage{
			ScenarioID: createdSc.ID, Path: cpPath, Title: p.Title, PageType: pType,
			HTMLContent: domainkit.ApplyAccent(p.HTMLContent, accent), ConfigJSON: firstNonEmpty(p.ConfigJSON, "{}"),
			TrackBehaviors: p.TrackBehaviors, RequireToken: p.EffectiveRequireToken(), SortOrder: p.SortOrder, Status: "active",
		})
		if err != nil {
			return store.Scenario{}, err
		}
		pathToID[cpPath] = cp.ID
		if snap.Config != nil && len(snap.Config.CanvasLayout) > 0 {
			if pos, ok := snap.Config.CanvasLayout[cpPath]; ok {
				layout[cp.ID] = pos
			} else if pos, ok := snap.Config.CanvasLayout[strings.TrimPrefix(cpPath, "/")]; ok {
				layout[cp.ID] = pos
			}
		}
		if _, ok := layout[cp.ID]; !ok {
			layout[cp.ID] = domainflow.CanvasNodePos{X: 80 + i*340, Y: 140}
		}
		if cpPath == entryNorm || (createdSc.EntryPageID == "" && i == 0) {
			createdSc.EntryPageID = cp.ID
		}
	}
	for _, p := range snap.Pages {
		fromID := pathToID[domainflow.CanonicalPagePath(p.Path)]
		for _, tr := range p.Transitions {
			if _, err := h.store.CreateScenarioTransition(txCtx, store.ScenarioTransition{
				ScenarioID: createdSc.ID, FromPageID: fromID, TriggerType: tr.TriggerType,
				TriggerConfig: firstNonEmpty(tr.TriggerConfig, "{}"), ConditionsJSON: firstNonEmpty(tr.ConditionsJSON, "{}"),
				Priority: tr.Priority, ActionType: tr.ActionType,
				ActionConfig: domainflow.RemapTransitionPageIDs(tr.ActionType, tr.ActionConfig, nil, pathToID), Status: "active",
			}); err != nil {
				return store.Scenario{}, err
			}
		}
	}
	createdSc.Config.CanvasLayout = layout
	return h.store.UpdateScenario(txCtx, createdSc)
}

func validateKitForSave(k *domainkit.DrillKit) error {
	k.Name = strings.TrimSpace(k.Name)
	if k.Name == "" {
		return apperr.NewValidationKey(msg.M("kit.name_required", nil))
	}
	k.Normalize()
	if !k.HasEmail && !k.HasScenario {
		return apperr.NewValidationKey(msg.M("kit.content_required", nil))
	}
	if k.HasEmail && k.Email != nil {
		if strings.TrimSpace(k.Email.Subject) == "" {
			return apperr.NewValidationKey(msg.M("kit.email_subject_required", nil))
		}
		if strings.TrimSpace(k.Email.HTMLBody) == "" && strings.TrimSpace(k.Email.TextBody) == "" {
			return apperr.NewValidationKey(msg.M("validator.body_required", nil))
		}
		stripKitAccent := func(s string) string { return strings.ReplaceAll(s, "{{KIT_ACCENT}}", "") }
		if unknown := domaintemplate.UnknownPlaceholders(k.Email.LinkLabels, []string{stripKitAccent(k.Email.Subject), stripKitAccent(k.Email.HTMLBody), stripKitAccent(k.Email.TextBody)}); len(unknown) > 0 {
			return apperr.NewValidationKey(msg.M("validator.template_unknown_vars", msg.Params{"vars": strings.Join(unknown, ", ")}))
		}
	}
	if k.HasScenario && k.Scenario != nil {
		const (
			maxKitPages       = 128
			maxKitTransitions = 1000
			maxKitHTMLBytes   = 2 << 20
		)
		if len(k.Scenario.Pages) == 0 {
			return apperr.NewValidationKey(msg.M("scenario.page_required", nil))
		}
		if len(k.Scenario.Pages) > maxKitPages {
			return apperr.NewValidationKey(msg.M("flow.page_limit", nil))
		}
		if len(k.Scenario.LayoutHTML) > maxKitHTMLBytes || len(k.Scenario.ThemeCSS) > maxKitHTMLBytes {
			return apperr.NewValidation("scenario layout or theme exceeds size limit")
		}
		if k.Scenario.AccessPolicy != "" && !domainflow.AccessPolicy(k.Scenario.AccessPolicy).Valid() {
			return apperr.NewValidationKey(msg.M("scenario.invalid_access_policy", nil))
		}
		if k.Scenario.Config != nil {
			scCfg := domainflow.ScenarioConfig{
				ReentryPolicy: k.Scenario.Config.ReentryPolicy,
				DecisionHosts: k.Scenario.Config.DecisionHosts,
				CanvasLayout:  k.Scenario.Config.CanvasLayout,
			}
			scCfg.Normalize()
			if err := scCfg.Validate(); err != nil {
				return apperr.NewValidation(err.Error())
			}
			k.Scenario.Config.ReentryPolicy = scCfg.ReentryPolicy
			k.Scenario.Config.DecisionHosts = scCfg.DecisionHosts
			k.Scenario.Config.CanvasLayout = scCfg.CanvasLayout
		}
		validPath := func(cp string) bool {
			if cp == "" || strings.Contains(cp, "..") || strings.Contains(cp, "\\") || strings.Contains(cp, "//") {
				return false
			}
			if strings.ContainsFunc(cp, func(r rune) bool {
				return !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '/')
			}) {
				return false
			}
			prefix := strings.ToLower(strings.SplitN(cp, "/", 2)[0])
			return !slices.ContainsFunc(sitehost.VictimRoutePrefixes, func(p string) bool { return strings.EqualFold(p, prefix) })
		}
		seen := make(map[string]bool, len(k.Scenario.Pages))
		totalTransitions := 0
		for i := range k.Scenario.Pages {
			p := &k.Scenario.Pages[i]
			p.Path = domainflow.CanonicalPagePath(p.Path)
			if p.Path == "" {
				return apperr.NewValidationKey(msg.M("flow.page_path_required", nil))
			}
			if strings.TrimSpace(p.Title) == "" {
				p.Title = p.Path
			}
			if !validPath(p.Path) {
				return apperr.NewValidationKey(msg.M("flow.page_path_invalid", nil))
			}
			if len(p.HTMLContent) > maxKitHTMLBytes {
				return apperr.NewValidation(fmt.Sprintf("page %q html_content exceeds size limit", p.Path))
			}
			if seen[p.Path] {
				return apperr.NewValidationKey(msg.M("scenario.duplicate_paths", msg.Params{"path": p.Path}))
			}
			seen[p.Path] = true
			if p.PageType == "" {
				p.PageType = string(domainflow.PageStatic)
			}
			if !domainflow.PageType(p.PageType).Valid() {
				return apperr.NewValidation(fmt.Sprintf("invalid page_type %q", p.PageType))
			}
			reqTok := p.EffectiveRequireToken()
			if reqTok != 0 && reqTok != 1 {
				return apperr.NewValidationKey(msg.M("flow.require_token_invalid", nil))
			}
			p.RequireToken = &reqTok
			if _, err := domaintracking.ParseTrackBehaviors(p.TrackBehaviors); err != nil {
				return apperr.NewValidationKey(msg.M("flow.track_behaviors_invalid", nil))
			}
			if p.ConfigJSON != "" {
				if !json.Valid([]byte(p.ConfigJSON)) {
					return apperr.NewValidationKey(msg.M("flow.config_json_invalid", nil))
				}
				pc := domainflow.ParsePageConfig(p.ConfigJSON)
				if err := pc.Validate(); err != nil {
					return apperr.NewValidation(err.Error())
				}
				if (p.PageType == string(domainflow.PageRedirect) || p.PageType == string(domainflow.PageExternal)) &&
					strings.TrimSpace(pc.URL) != "" && !safeweb.ValidRedirectTarget(pc.URL) {
					return apperr.NewValidationKey(msg.M("flow.redirect_url_invalid", nil))
				}
				if p.PageType == string(domainflow.PageProxy) && strings.TrimSpace(pc.TargetURL) != "" {
					if _, err := safeweb.ValidateURL(strings.TrimSpace(pc.TargetURL)); err != nil {
						return apperr.NewValidationKey(msg.M("flow.redirect_url_invalid", nil))
					}
				}
			}
			totalTransitions += len(p.Transitions)
			if totalTransitions > maxKitTransitions {
				return apperr.NewValidation("scenario exceeds maximum transitions limit")
			}
			for _, tr := range p.Transitions {
				if !domainflow.TriggerType(tr.TriggerType).Valid() {
					return apperr.NewValidation(fmt.Sprintf("invalid trigger_type %q", tr.TriggerType))
				}
				if !domainflow.ActionType(tr.ActionType).Valid() {
					return apperr.NewValidation(fmt.Sprintf("invalid action_type %q", tr.ActionType))
				}
				if tr.TriggerConfig != "" && !json.Valid([]byte(tr.TriggerConfig)) {
					return apperr.NewValidationKey(msg.M("flow.field_json_invalid", msg.Params{"field": "trigger_config"}))
				}
				if tr.ConditionsJSON != "" && !json.Valid([]byte(tr.ConditionsJSON)) {
					return apperr.NewValidationKey(msg.M("flow.field_json_invalid", msg.Params{"field": "conditions_json"}))
				}
				if tr.ActionConfig != "" && !json.Valid([]byte(tr.ActionConfig)) {
					return apperr.NewValidationKey(msg.M("flow.action_config_invalid", nil))
				}
				var ac domainflow.ActionConfig
				if tr.ActionConfig != "" {
					if err := json.Unmarshal([]byte(tr.ActionConfig), &ac); err != nil {
						return apperr.NewValidationKey(msg.M("flow.action_config_invalid", nil))
					}
				}
				if tr.ActionType == string(domainflow.ActionNavigate) || tr.ActionType == string(domainflow.ActionLanding) || tr.ActionType == string(domainflow.ActionEndFlow) {
					if domainflow.CanonicalPagePath(ac.Path) == "" && strings.TrimSpace(ac.TargetPageID) == "" {
						if tr.ActionType == string(domainflow.ActionNavigate) {
							return apperr.NewValidationKey(msg.M("flow.navigate_path_required", nil))
						}
						return apperr.NewValidationKey(msg.M(contract.FlowActionCompletePathRequired, msg.Params{"action": tr.ActionType}))
					}
				}
				if tr.ActionType == string(domainflow.ActionRedirect) && strings.TrimSpace(ac.URL) != "" && !safeweb.ValidRedirectTarget(ac.URL) {
					return apperr.NewValidationKey(msg.M("flow.redirect_url_invalid", nil))
				}
				if tr.ActionType == string(domainflow.ActionWebhook) && strings.TrimSpace(ac.URL) != "" {
					if _, err := safeweb.ValidateURL(strings.TrimSpace(ac.URL)); err != nil {
						return apperr.NewValidationKey(msg.M("flow.redirect_url_invalid", nil))
					}
				}
				if tr.ActionType == string(domainflow.ActionFeedback) || tr.ActionType == string(domainflow.ActionAlert) {
					if !ac.FeedbackMode.Valid() {
						return apperr.NewValidation(fmt.Sprintf("invalid feedback_mode: %q", ac.FeedbackMode))
					}
					if ac.DelayMs < 0 || ac.DelayMs > domainflow.MaxFeedbackDelayMs {
						return apperr.NewValidation(fmt.Sprintf("delay_ms must be between 0 and %d", domainflow.MaxFeedbackDelayMs))
					}
				}
				if tr.ActionType == string(domainflow.ActionPipeline) {
					if len(ac.Steps) == 0 || len(ac.Steps) > domainflow.MaxPipelineSteps {
						return apperr.NewValidationKey(msg.M("flow.action_config_invalid", nil))
					}
					for _, st := range ac.Steps {
						if err := domainflow.ValidatePipelineStep(st); err != nil {
							return apperr.NewValidation(err.Error())
						}
					}
				}
			}
		}
		for _, p := range k.Scenario.Pages {
			for _, tr := range p.Transitions {
				refs, rerr := domainflow.ExtractTransitionTargetRefs(tr.ActionType, tr.ActionConfig)
				if rerr != nil {
					return apperr.NewValidationKey(msg.M("flow.action_config_invalid", nil))
				}
				for _, ref := range refs {
					if ref.Path != "" && !seen[ref.Path] {
						return apperr.NewValidationKey(msg.M(contract.FlowTransitionTargetMissing, msg.Params{"action": ref.Action, "path": ref.Path}))
					}
					if ref.Path == "" && ref.TargetPageID != "" {
						return apperr.NewValidationKey(msg.M(contract.FlowTransitionTargetMissing, msg.Params{"action": ref.Action, "path": ref.TargetPageID}))
					}
				}
			}
		}
		k.Scenario.EntryPagePath = domainflow.CanonicalPagePath(k.Scenario.EntryPagePath)
		if k.Scenario.EntryPagePath != "" && (!validPath(k.Scenario.EntryPagePath) || !seen[k.Scenario.EntryPagePath]) {
			return apperr.NewValidationKey(msg.M("scenario.entry_missing", nil))
		}
		k.Scenario.CompletionPath = domainflow.CanonicalPagePath(k.Scenario.CompletionPath)
		if k.Scenario.CompletionPath != "" && (!validPath(k.Scenario.CompletionPath) || !seen[k.Scenario.CompletionPath]) {
			return apperr.NewValidationKey(msg.M("scenario.completion_missing", msg.Params{"path": k.Scenario.CompletionPath}))
		}
	}
	return nil
}

func cleanStringSlice(in []string) []string {
	out, seen := make([]string, 0, len(in)), make(map[string]bool, len(in))
	for _, s := range in {
		if s = strings.TrimSpace(s); s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

func actorName(r *http.Request) string {
	if u, ok := shared.ActorFromContext(r.Context()); ok && strings.TrimSpace(u.Username) != "" {
		return u.Username
	}
	return "admin"
}

func (h *Handler) writeAudit(r *http.Request, action, id string, meta map[string]any) {
	if h.audit != nil {
		raw, _ := json.Marshal(meta)
		h.audit(r, action, "drill_kit", id, string(raw))
	}
}
