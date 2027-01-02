package flow

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"phishguard/internal/api/dto"
	"phishguard/internal/api/handler/crud"
	"phishguard/internal/api/response"
	domainflow "phishguard/internal/domain/flow"
	flowservice "phishguard/internal/service/flow"
	"phishguard/internal/store"
	"phishguard/internal/util"
	"phishguard/pkg/apperr"
	"phishguard/pkg/contract"
	"phishguard/pkg/i18n"
	"phishguard/pkg/msg"
)

func (h *Handler) Transitions(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		sid, pid, ctx := r.PathValue("id"), r.PathValue("pid"), r.Context()
		switch r.Method {
		case http.MethodGet:
			_, err := h.pageInScenario(ctx, sid, pid)
			crud.MustLookupErr(err, "page.not_found", "page.query_failed")
			list, total, err := h.store.ListScenarioTransitions(ctx, pid)
			crud.WriteListResponse(w, r, list, total, 1, total, err, "transition.list_failed")
		case http.MethodPost:
			req := crud.MustDecode[dto.CreateScenarioTransitionRequest](r)
			page, err := h.pageInScenario(ctx, sid, pid)
			crud.MustLookupErr(err, "page.not_found", "page.query_failed")
			t := transReqToStore(req, page.ScenarioID, pid, "active")
			crud.Check(h.requireEditable(ctx, sid, true))
			crud.Check(h.prepareTransition(ctx, sid, &t, false))
			created, err := h.store.CreateScenarioTransition(ctx, t)
			crud.CheckInt(err, "create failed")
			h.afterScenarioWrite(ctx, sid)
			response.WriteJSON(w, http.StatusCreated, created)
		}
	})
}

func (h *Handler) prepareTransition(ctx context.Context, sid string, t *store.ScenarioTransition, checkStatus bool) error {
	if aerr := flowservice.ValidateScenarioTransition(*t); aerr != nil {
		return aerr
	}
	if checkStatus && t.Status != "active" && t.Status != "disabled" {
		return apperr.NewValidationKey(msg.M("transition.invalid_status", nil))
	}
	if err := h.validateNavigateTarget(ctx, sid, *t); err != nil {
		return apperr.NewValidation(err.Error())
	}
	t.ActionConfig = h.syncActionTargetPageID(ctx, sid, t.ActionType, t.ActionConfig)
	return nil
}

func (h *Handler) TransitionByID(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		sid, pid, tid, ctx := r.PathValue("id"), r.PathValue("pid"), r.PathValue("tid"), r.Context()
		if r.Method == http.MethodDelete {
			crud.Check(h.requireEditable(ctx, sid, true))
		}
		t, err := h.transitionInPage(ctx, sid, pid, tid)
		crud.MustLookupErr(err, "page.rule_not_found", "page.rule_query_failed")
		switch r.Method {
		case http.MethodDelete:
			crud.CheckInt(h.store.DeleteScenarioTransition(ctx, tid), "delete failed")
			h.afterScenarioWrite(ctx, sid)
			w.WriteHeader(http.StatusNoContent)
		case http.MethodPut:
			crud.Check(h.requireEditable(ctx, sid, true))
			patch := crud.MustDecode[dto.UpdateScenarioTransitionRequest](r)
			setTrim(&t.TriggerType, patch.TriggerType)
			setJSON(&t.TriggerConfig, patch.TriggerConfig)
			setJSON(&t.ConditionsJSON, patch.ConditionsJSON)
			setOpt(&t.Priority, patch.Priority)
			setTrim(&t.ActionType, patch.ActionType)
			setJSON(&t.ActionConfig, patch.ActionConfig)
			setTrim(&t.Status, patch.Status)
			crud.Check(h.prepareTransition(ctx, sid, &t, true))
			updated, err := h.store.UpdateScenarioTransition(ctx, t)
			crud.CheckInt(err, "update failed")
			h.afterScenarioWrite(ctx, sid)
			response.WriteJSON(w, http.StatusOK, updated)
		}
	})
}

func (h *Handler) transitionInPage(ctx context.Context, sid, pid, tid string) (store.ScenarioTransition, error) {
	if _, err := h.pageInScenario(ctx, sid, pid); err != nil {
		return store.ScenarioTransition{}, err
	}
	tr, err := h.store.GetScenarioTransition(ctx, tid)
	if err == nil && (tr.ScenarioID != sid || tr.FromPageID != pid) {
		return store.ScenarioTransition{}, store.ErrNotFound
	}
	return tr, err
}

func (h *Handler) validateNavigateTarget(ctx context.Context, sid string, tr store.ScenarioTransition) error {
	refs, err := domainflow.ExtractTransitionTargetRefs(tr.ActionType, tr.ActionConfig)
	if err != nil {
		return err
	}
	if len(refs) == 0 {
		return util.Pick[error](isNavAction(tr.ActionType), errors.New(i18n.RenderCtx(ctx, msg.M(contract.FlowActionPathRequired, msg.Params{"action": tr.ActionType}))), nil)
	}
	for _, ref := range refs {
		if ref.TargetPageID != "" {
			if p, err := h.store.GetScenarioPage(ctx, ref.TargetPageID); err == nil && p.ScenarioID == sid {
				continue
			}
		}
		if ref.Path == "" {
			return errors.New(i18n.RenderCtx(ctx, msg.M(contract.FlowActionPathRequired, msg.Params{"action": ref.Action})))
		}
		if _, err := h.store.GetScenarioPageByPath(ctx, sid, ref.Path); err != nil {
			return errors.New(i18n.RenderCtx(ctx, msg.M(contract.FlowTransitionTargetMissing, msg.Params{"action": ref.Action, "path": ref.Path})))
		}
	}
	return nil
}

func (h *Handler) syncActionTargetPageID(ctx context.Context, sid, actionType, rawCfg string) string {
	var rawMap map[string]any
	if strings.TrimSpace(rawCfg) == "" || rawCfg == "{}" || json.Unmarshal([]byte(rawCfg), &rawMap) != nil {
		return rawCfg
	}
	pages, _, err := h.store.ListScenarioPages(ctx, sid)
	if err != nil || len(pages) == 0 {
		return rawCfg
	}
	byID, changed := make(map[string]string, len(pages)), false
	for _, p := range pages {
		byID[p.ID] = domainflow.CanonicalPagePath(p.Path)
	}
	syncObj := func(m map[string]any) {
		idVal, _ := m["target_page_id"].(string)
		pathVal, _ := m["path"].(string)
		if want, ok := byID[strings.TrimSpace(idVal)]; ok && domainflow.CanonicalPagePath(pathVal) != want {
			m["path"], changed = want, true
		}
	}
	if isNavAction(actionType) {
		syncObj(rawMap)
	} else if steps, ok := rawMap["steps"].([]any); actionType == string(domainflow.ActionPipeline) && ok {
		for _, item := range steps {
			if m, ok := item.(map[string]any); ok {
				if st, _ := m["type"].(string); isNavAction(st) {
					syncObj(m)
				}
			}
		}
	}
	if changed {
		if b, err := json.Marshal(rawMap); err == nil {
			return string(b)
		}
	}
	return rawCfg
}
