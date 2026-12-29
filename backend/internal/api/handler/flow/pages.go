package flow

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"phishguard/internal/api/dto"
	"phishguard/internal/api/handler/crud"
	"phishguard/internal/api/response"
	domainflow "phishguard/internal/domain/flow"
	flowservice "phishguard/internal/service/flow"
	"phishguard/internal/store"
	"phishguard/pkg/apperr"
)

func failPageStore(w http.ResponseWriter, r *http.Request, err error, phrase string) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, store.ErrNotFound) {
		crud.WriteLookupError(w, r, err, "page.not_found", "page.query_failed")
		return true
	}
	if m := strings.ToLower(err.Error()); strings.Contains(m, "unique constraint failed") && strings.Contains(m, "scenario_pages.scenario_id") && strings.Contains(m, "scenario_pages.path") {
		return fail(w, r, errKey(apperr.ErrConflict, "page.path_taken"))
	}
	return failInt(w, r, phrase, err)
}

func (h *Handler) Pages(w http.ResponseWriter, r *http.Request) {
	sid, ctx := r.PathValue("id"), r.Context()
	if _, ok := h.getScenario(w, r, sid); !ok {
		return
	}
	switch r.Method {
	case http.MethodGet:
		pages, total, err := h.store.ListScenarioPages(ctx, sid)
		crud.WriteListResponse(w, r, pages, total, 1, total, err, "page.query_failed")
	case http.MethodPost:
		var req dto.CreateScenarioPageRequest
		if fail(w, r, h.requireEditable(ctx, sid, true)) || fail(w, r, crud.Decode(r, &req)) {
			return
		}
		p := pageReqToStore(req, sid, "active")
		if failVal(w, r, validatePage(ctx, p)) || fail(w, r, h.ensurePagePathFree(ctx, sid, p.Path, "")) {
			return
		}
		if created, err := h.store.CreateScenarioPage(ctx, p); !failPageStore(w, r, err, "create failed") {
			h.afterScenarioWrite(ctx, sid)
			response.WriteJSON(w, http.StatusCreated, created)
		}
	}
}

func (h *Handler) PagesOrder(w http.ResponseWriter, r *http.Request) {
	sid, ctx := r.PathValue("id"), r.Context()
	var req struct {
		PageIDs []string `json:"page_ids"`
	}
	if _, ok := h.getScenario(w, r, sid); !ok || fail(w, r, h.requireEditable(ctx, sid, true)) || fail(w, r, crud.Decode(r, &req)) {
		return
	}
	pages, _, err := h.store.ListScenarioPages(ctx, sid)
	if failInt(w, r, "query failed", err) || failVal(w, r, validateCompletePageOrder(ctx, pages, req.PageIDs)) {
		return
	}
	if err := h.store.UpdateScenarioPagesOrder(ctx, sid, req.PageIDs); errors.Is(err, store.ErrNotFound) {
		fail(w, r, errKey(apperr.ErrConflict, "page.list_changed"))
	} else if !failInt(w, r, "reorder failed", err) {
		h.afterScenarioWrite(ctx, sid)
		response.WriteJSON(w, http.StatusOK, dto.ScenarioPagesOrderResponse{PageIDs: req.PageIDs})
	}
}

func validateCompletePageOrder(ctx context.Context, pages []store.ScenarioPage, ids []string) error {
	if err := firstCondErr(ctx, condKey{Bad: len(ids) > 400, Key: "flow.page_limit"}, condKey{Bad: len(ids) != len(pages), Key: "flow.page_order_incomplete"}); err != nil {
		return err
	}
	want, seen := make(map[string]bool, len(pages)), make(map[string]bool, len(ids))
	for _, p := range pages {
		want[p.ID] = true
	}
	for _, id := range ids {
		if err := firstCondErr(ctx, condKey{Bad: strings.TrimSpace(id) == "", Key: "flow.page_id_required"}, condKey{Bad: seen[id], Key: "flow.page_order_duplicate"}, condKey{Bad: !want[id], Key: "flow.page_order_foreign"}); err != nil {
			return err
		}
		seen[id] = true
	}
	return nil
}

func (h *Handler) ensurePagePathFree(ctx context.Context, sid, path, exceptID string) error {
	existing, err := h.store.GetScenarioPageByPath(ctx, sid, domainflow.CanonicalPagePath(path))
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return apperr.NewInternal("check path failed", err)
	}
	return tern[error](existing.ID != exceptID, errKey(apperr.ErrConflict, "page.path_taken"), nil)
}

func (h *Handler) PageByID(w http.ResponseWriter, r *http.Request) {
	sid, pid, ctx := r.PathValue("id"), r.PathValue("pid"), r.Context()
	cur, err := h.pageInScenario(ctx, sid, pid)
	if err != nil {
		crud.WriteLookupError(w, r, err, "page.not_found", "page.query_failed")
		return
	}
	if r.Method == http.MethodGet {
		trans, _, err := h.store.ListScenarioTransitions(ctx, pid)
		cur.Transitions = trans
		writeOrInternal(w, r, http.StatusOK, cur, err, "list failed")
		return
	}
	if fail(w, r, h.requireEditable(ctx, sid, true)) {
		return
	}
	if r.Method == http.MethodDelete {
		if !failInt(w, r, "delete failed", h.editor.DeletePage(ctx, cur)) {
			h.afterScenarioWrite(ctx, sid)
			w.WriteHeader(http.StatusNoContent)
		}
		return
	}
	oldPath := cur.Path
	var patch dto.UpdateScenarioPageRequest
	if fail(w, r, crud.Decode(r, &patch)) {
		return
	}
	if patch.Path != nil {
		cur.Path = domainflow.CanonicalPagePath(*patch.Path)
	}
	setTrim(&cur.Title, patch.Title)
	setTrim(&cur.PageType, patch.PageType)
	setOpt(&cur.HTMLContent, patch.HTMLContent)
	setJSON(&cur.ConfigJSON, patch.ConfigJSON)
	setJSON(&cur.TrackBehaviors, patch.TrackBehaviors)
	setOpt(&cur.RequireToken, patch.RequireToken)
	setOpt(&cur.SortOrder, patch.SortOrder)
	setTrim(&cur.Status, patch.Status)
	if failVal(w, r, validatePage(ctx, cur)) || failCond(w, r, condKey{Bad: cur.Status != "active" && cur.Status != "draft" && cur.Status != "archived", Key: "page.invalid_status"}) || fail(w, r, h.ensurePagePathFree(ctx, sid, cur.Path, cur.ID)) {
		return
	}
	if updated, err := h.editor.UpdatePage(ctx, cur, oldPath); !failPageStore(w, r, err, "update failed") {
		h.afterScenarioWrite(ctx, sid)
		response.WriteJSON(w, http.StatusOK, updated)
	}
}

func (h *Handler) pageInScenario(ctx context.Context, sid, pid string) (store.ScenarioPage, error) {
	if _, err := h.store.GetScenario(ctx, sid); err != nil {
		return store.ScenarioPage{}, err
	}
	page, err := h.store.GetScenarioPage(ctx, pid)
	if err == nil && page.ScenarioID != sid {
		return store.ScenarioPage{}, store.ErrNotFound
	}
	return page, err
}

func validatePage(_ context.Context, page store.ScenarioPage) error {
	if aerr := flowservice.ValidateScenarioPage(page, true); aerr != nil {
		return aerr
	}
	return nil
}
