package flow

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"phishguard/internal/api/dto"
	"phishguard/internal/api/handler/crud"
	"phishguard/internal/api/response"
	domainflow "phishguard/internal/domain/flow"
	flowengine "phishguard/internal/service/flow"
	"phishguard/internal/store"
	"phishguard/pkg/apperr"
	"phishguard/pkg/i18n"
	"phishguard/pkg/msg"
)

func (h *Handler) runningSitesForScenario(ctx context.Context, sid string) ([]string, error) {
	bound, err := h.store.ListSitesUsingScenario(ctx, sid)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, site := range bound {
		serving := site.Status == "running"
		if h.siteRuntime != nil {
			serving = h.siteRuntime(site.ID)
		}
		if serving {
			names = append(names, site.Name)
		}
	}
	return names, nil
}

func (h *Handler) canEditWhileRunning(ctx context.Context, sid string) bool {
	_, err := h.store.GetScenarioPublishedSnapshot(ctx, sid)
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
	return apperr.NewConflictKey(msg.M("scenario.in_use", nil))
}

func (h *Handler) ValidateScenario(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		sc, pages, allTrans := h.mustLoadGraph(r.Context(), r.PathValue("id"))
		response.WriteJSON(w, http.StatusOK, runScenarioValidation(r.Context(), sc, pages, allTrans))
	})
}

func runScenarioValidation(ctx context.Context, sc store.Scenario, pages []store.ScenarioPage, allTrans []store.ScenarioTransition) dto.ScenarioValidationResponse {
	return runScenarioValidationWithReports(ctx, sc, pages, allTrans, analyzeScenarioPagesQuality(ctx, pages, allTrans))
}

func runScenarioValidationWithReports(ctx context.Context, sc store.Scenario, pages []store.ScenarioPage, allTrans []store.ScenarioTransition, reports []domainflow.PageQualityReport) dto.ScenarioValidationResponse {
	lang := string(i18n.Lang(ctx))
	rep := flowengine.ValidateScenarioGraph(sc, pages, allTrans, lang)
	issues := make([]dto.ScenarioValidationIssue, 0, len(rep.Issues))
	for _, iss := range rep.Issues {
		issues = append(issues, dto.ScenarioValidationIssue{Level: iss.Level, Code: iss.Code, Message: iss.Message, Params: iss.Params})
	}
	for _, qrep := range reports {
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

func (h *Handler) buildPublishStatus(ctx context.Context, sc store.Scenario) (dto.ScenarioPublishStatusResponse, error) {
	running, err := h.runningSitesForScenario(ctx, sc.ID)
	if err != nil {
		return dto.ScenarioPublishStatusResponse{}, err
	}
	return dto.ScenarioPublishStatusResponse{ScenarioID: sc.ID, PublishedVersion: sc.Config.PublishedVersion, PublishedAt: sc.Config.PublishedAt, DraftDirty: sc.Config.DraftDirty, BoundRunningSites: running, EditableWhileRunning: len(running) == 0 || h.canEditWhileRunning(ctx, sc.ID)}, nil
}

func (h *Handler) GetPublishStatus(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		sc := h.mustScenario(r.Context(), r.PathValue("id"))
		st, err := h.buildPublishStatus(r.Context(), sc)
		crud.CheckInt(err, "publish status failed")
		response.WriteJSON(w, http.StatusOK, st)
	})
}

func (h *Handler) PublishScenario(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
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
		crud.MustLookupMappedErr(txErr, "scenario.not_found", "publish failed", nil)
		h.invalidateCaches()
		h.auditLog(r, "scenario_published", id, fmt.Sprintf(`{"name":%q,"version":%d}`, sc.Name, nextVer))
		st, err := h.buildPublishStatus(ctx, sc)
		crud.CheckInt(err, "publish status failed")
		response.WriteJSON(w, http.StatusOK, st)
	})
}

func (h *Handler) UpdateLayout(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		id := r.PathValue("id")
		sc := h.mustScenario(r.Context(), id)
		req := crud.MustDecode[dto.ScenarioLayoutUpdateRequest](r)
		sc.Config.CanvasLayout = req.CanvasLayout
		sc.Config.Normalize()
		crud.CheckVal(sc.Config.Validate())
		crud.CheckInt(h.store.UpdateScenarioConfig(r.Context(), id, sc.Config), "save layout failed")
		response.WriteJSON(w, http.StatusOK, dto.ActionOKResponse{OK: true})
	})
}
