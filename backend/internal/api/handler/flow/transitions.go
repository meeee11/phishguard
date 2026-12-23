package flow

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"fishtool/internal/api/dto"
	"fishtool/internal/api/handler/crud"
	"fishtool/internal/api/response"
	domainflow "fishtool/internal/domain/flow"
	flowservice "fishtool/internal/service/flow"
	"fishtool/internal/store"
	"fishtool/pkg/apperr"
	"fishtool/pkg/contract"
	"fishtool/pkg/i18n"
	"fishtool/pkg/msg"
)

func (h *Handler) Transitions(w http.ResponseWriter, r *http.Request) {
	sid, pid, ctx := r.PathValue("id"), r.PathValue("pid"), r.Context()
	switch r.Method {
	case http.MethodGet:
		if _, err := h.pageInScenario(ctx, sid, pid); err != nil {
			crud.WriteLookupError(w, r, err, "page.not_found", "page.query_failed")
			return
		}
		list, total, err := h.store.ListScenarioTransitions(ctx, pid)
		crud.WriteListResponse(w, r, list, total, 1, total, err, "transition.list_failed")
	case http.MethodPost:
		var req transferTrans
		if fail(w, r, crud.Decode(r, &req)) {
			return
		}
		page, err := h.pageInScenario(ctx, sid, pid)
		if err != nil {
			crud.WriteLookupError(w, r, err, "page.not_found", "page.query_failed")
			return
		}
		t := req.toStoreTrans(page.ScenarioID, pid, "active")
		if fail(w, r, h.requireEditable(ctx, sid, true)) || fail(w, r, h.prepareTransition(ctx, sid, &t, false)) {
			return
		}
		if created, err := h.store.CreateScenarioTransition(ctx, t); !failInt(w, r, "create failed", err) {
			h.afterScenarioWrite(ctx, sid)
			response.WriteJSON(w, http.StatusCreated, created)
		}
	default:
		response.WriteMethodNotAllowed(w, r)
	}
}

func (h *Handler) prepareTransition(ctx context.Context, sid string, t *store.ScenarioTransition, checkStatus bool) error {
	if aerr := flowservice.ValidateScenarioTransition(*t); aerr != nil {
		return aerr
	}
	if checkStatus && (t.Status == "" || t.Status == "deleted") {
		return errKey(apperr.ErrValidation, "transition.invalid_status")
	}
	if err := h.validateNavigateTarget(ctx, sid, *t); err != nil {
		return apperr.NewValidation(err.Error())
	}
	t.ActionConfig = h.syncActionTargetPageID(ctx, sid, t.ActionType, t.ActionConfig)
	return nil
}

func (h *Handler) TransitionByID(w http.ResponseWriter, r *http.Request) {
	sid, pid, tid, ctx := r.PathValue("id"), r.PathValue("pid"), r.PathValue("tid"), r.Context()
	if r.Method != http.MethodGet && r.Method != http.MethodPut && r.Method != http.MethodDelete {
		response.WriteMethodNotAllowed(w, r)
		return
	}
	if r.Method == http.MethodDelete && fail(w, r, h.requireEditable(ctx, sid, true)) {
		return
	}
	t, err := h.transitionInPage(ctx, sid, pid, tid)
	if err != nil {
		crud.WriteLookupError(w, r, err, "page.rule_not_found", "page.rule_query_failed")
		return
	}
	switch r.Method {
	case http.MethodGet:
		response.WriteJSON(w, http.StatusOK, t)
	case http.MethodDelete:
		if !failInt(w, r, "delete failed", h.store.DeleteScenarioTransition(ctx, tid)) {
			h.afterScenarioWrite(ctx, sid)
			w.WriteHeader(http.StatusNoContent)
		}
	case http.MethodPut:
		var patch struct {
			TriggerType    *string       `json:"trigger_type"`
			TriggerConfig  *dto.JSONText `json:"trigger_config"`
			ConditionsJSON *dto.JSONText `json:"conditions_json"`
			Priority       *int          `json:"priority"`
			ActionType     *string       `json:"action_type"`
			ActionConfig   *dto.JSONText `json:"action_config"`
			Status         *string       `json:"status"`
		}
		if fail(w, r, h.requireEditable(ctx, sid, true)) || fail(w, r, crud.Decode(r, &patch)) {
			return
		}
		setTrim(&t.TriggerType, patch.TriggerType)
		setJSON(&t.TriggerConfig, patch.TriggerConfig)
		setJSON(&t.ConditionsJSON, patch.ConditionsJSON)
		setOpt(&t.Priority, patch.Priority)
		setTrim(&t.ActionType, patch.ActionType)
		setJSON(&t.ActionConfig, patch.ActionConfig)
		setTrim(&t.Status, patch.Status)
		if !fail(w, r, h.prepareTransition(ctx, sid, &t, true)) {
			if updated, err := h.store.UpdateScenarioTransition(ctx, t); !failInt(w, r, "update failed", err) {
				h.afterScenarioWrite(ctx, sid)
				response.WriteJSON(w, http.StatusOK, updated)
			}
		}
	}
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
		return tern[error](isNavAction(tr.ActionType), errors.New(i18n.RenderCtx(ctx, msg.M(contract.FlowActionPathRequired, msg.Params{"action": tr.ActionType}))), nil)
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
