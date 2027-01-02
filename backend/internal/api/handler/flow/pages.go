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
	"phishguard/pkg/msg"
)

func checkPageStore(err error, phrase string) {
	if err == nil {
		return
	}
	if errors.Is(err, store.ErrNotFound) {
		crud.MustLookupErr(err, "page.not_found", "page.query_failed")
	}
	if m := strings.ToLower(err.Error()); strings.Contains(m, "unique constraint failed") && strings.Contains(m, "scenario_pages.scenario_id") && strings.Contains(m, "scenario_pages.path") {
		crud.Fail(apperr.NewConflictKey(msg.M("page.path_taken", nil)))
	}
	crud.CheckInt(err, phrase)
}

func (h *Handler) Pages(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		sid, ctx := r.PathValue("id"), r.Context()
		h.mustScenario(ctx, sid)
		switch r.Method {
		case http.MethodGet:
			pages, total, err := h.store.ListScenarioPages(ctx, sid)
			crud.WriteListResponse(w, r, pages, total, 1, total, err, "page.query_failed")
		case http.MethodPost:
			crud.Check(h.requireEditable(ctx, sid, true))
			req := crud.MustDecode[dto.CreateScenarioPageRequest](r)
			p := pageReqToStore(req, sid, "active")
			crud.CheckVal(validatePage(p))
			crud.Check(h.ensurePagePathFree(ctx, sid, p.Path, ""))
			created, err := h.store.CreateScenarioPage(ctx, p)
			checkPageStore(err, "create failed")
			h.afterScenarioWrite(ctx, sid)
			response.WriteJSON(w, http.StatusCreated, created)
		}
	})
}

func (h *Handler) PagesOrder(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		sid, ctx := r.PathValue("id"), r.Context()
		h.mustScenario(ctx, sid)
		crud.Check(h.requireEditable(ctx, sid, true))
		var req struct {
			PageIDs []string `json:"page_ids"`
		}
		crud.Check(crud.Decode(r, &req))
		pages, _, err := h.store.ListScenarioPages(ctx, sid)
		crud.CheckInt(err, "query failed")
		mustValidCompletePageOrder(pages, req.PageIDs)
		err = h.store.UpdateScenarioPagesOrder(ctx, sid, req.PageIDs)
		if errors.Is(err, store.ErrNotFound) {
			crud.Fail(apperr.NewConflictKey(msg.M("page.list_changed", nil)))
		}
		crud.CheckInt(err, "reorder failed")
		h.afterScenarioWrite(ctx, sid)
		response.WriteJSON(w, http.StatusOK, dto.ScenarioPagesOrderResponse{PageIDs: req.PageIDs})
	})
}

func mustValidCompletePageOrder(pages []store.ScenarioPage, ids []string) {
	crud.ReqVal(len(ids) <= 400, "flow.page_limit")
	crud.ReqVal(len(ids) == len(pages), "flow.page_order_incomplete")
	want, seen := make(map[string]bool, len(pages)), make(map[string]bool, len(ids))
	for _, p := range pages {
		want[p.ID] = true
	}
	for _, id := range ids {
		crud.ReqVal(strings.TrimSpace(id) != "", "flow.page_id_required")
		crud.ReqVal(!seen[id], "flow.page_order_duplicate")
		crud.ReqVal(want[id], "flow.page_order_foreign")
		seen[id] = true
	}
}

func (h *Handler) ensurePagePathFree(ctx context.Context, sid, path, exceptID string) error {
	existing, err := h.store.GetScenarioPageByPath(ctx, sid, domainflow.CanonicalPagePath(path))
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return apperr.NewInternal("check path failed", err)
	}
	if existing.ID != exceptID {
		return apperr.NewConflictKey(msg.M("page.path_taken", nil))
	}
	return nil
}

func (h *Handler) PageByID(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		sid, pid, ctx := r.PathValue("id"), r.PathValue("pid"), r.Context()
		cur, err := h.pageInScenario(ctx, sid, pid)
		crud.MustLookupErr(err, "page.not_found", "page.query_failed")
		if r.Method == http.MethodGet {
			trans, _, err := h.store.ListScenarioTransitions(ctx, pid)
			crud.CheckInt(err, "list failed")
			cur.Transitions = trans
			response.WriteJSON(w, http.StatusOK, cur)
			return
		}
		crud.Check(h.requireEditable(ctx, sid, true))
		if r.Method == http.MethodDelete {
			crud.CheckInt(h.editor.DeletePage(ctx, cur), "delete failed")
			h.afterScenarioWrite(ctx, sid)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		oldPath := cur.Path
		patch := crud.MustDecode[dto.UpdateScenarioPageRequest](r)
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
		crud.CheckVal(validatePage(cur))
		crud.ReqVal(cur.Status == "active" || cur.Status == "draft" || cur.Status == "archived", "page.invalid_status")
		crud.Check(h.ensurePagePathFree(ctx, sid, cur.Path, cur.ID))
		updated, err := h.editor.UpdatePage(ctx, cur, oldPath)
		checkPageStore(err, "update failed")
		h.afterScenarioWrite(ctx, sid)
		response.WriteJSON(w, http.StatusOK, updated)
	})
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

func validatePage(page store.ScenarioPage) error {
	if aerr := flowservice.ValidateScenarioPage(page, true); aerr != nil {
		return aerr
	}
	return nil
}
