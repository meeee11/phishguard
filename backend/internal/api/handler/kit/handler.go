package kit

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"fishtool/internal/api/dto"
	"fishtool/internal/api/handler/crud"
	"fishtool/internal/api/response"
	"fishtool/internal/api/shared"
	"fishtool/internal/builtin"
	domainkit "fishtool/internal/domain/kit"
	domainsite "fishtool/internal/domain/site"
	domaintemplate "fishtool/internal/domain/template"
	flowservice "fishtool/internal/service/flow"
	"fishtool/internal/store"
	"fishtool/pkg/apperr"
	"fishtool/pkg/msg"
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
		hasEmailOnly, hasScenarioOnly := shared.BoolParam(r, "has_email", false), shared.BoolParam(r, "has_scenario", false)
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
		src, err := h.loadKit(r.Context(), id, requestLocale(r, req.Locale))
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
		k, err := h.loadKit(r.Context(), id, requestLocale(r, req.Locale))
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
		k, err := h.loadKit(r.Context(), r.PathValue("id"), requestLocale(r, ""))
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

func (h *Handler) loadKit(ctx context.Context, id, locale string) (domainkit.DrillKit, error) {
	if k, ok := builtin.GetKitRaw(id, locale); ok {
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
	snap, sc, err := flowservice.CaptureScenarioSnapshot(ctx, h.store, scenarioID)
	if err != nil {
		return nil, "", err
	}
	return snap, sc.Name, nil
}

func (h *Handler) instantiateScenarioTx(txCtx context.Context, snap domainkit.ScenarioSnapshot, name, fallbackDesc, accent string) (store.Scenario, error) {
	return flowservice.InstantiateScenarioTx(txCtx, h.store, snap, flowservice.InstantiateOptions{
		NameOverride:        name,
		FallbackDescription: fallbackDesc,
		AccentColor:         accent,
		DefaultGridLayout:   true,
		FallbackFirstEntry:  true,
		ForceUpdate:         true,
	})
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
		if _, aerr := flowservice.ValidateScenarioSnapshot(k.Scenario, maxKitPages, maxKitTransitions, maxKitHTMLBytes, true); aerr != nil {
			return aerr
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
