package flow

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"

	"fishtool/internal/api/dto"
	"fishtool/internal/api/handler/crud"
	"fishtool/internal/api/response"
	domainflow "fishtool/internal/domain/flow"
	domaintracking "fishtool/internal/domain/tracking"
	"fishtool/internal/service/sitehost"
	"fishtool/internal/store"
	"fishtool/pkg/apperr"
	"fishtool/pkg/contract"
	"fishtool/pkg/i18n"
	"fishtool/pkg/msg"
	"fishtool/pkg/safeweb"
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
		var req transferPage
		if fail(w, r, h.requireEditable(ctx, sid, true)) || fail(w, r, crud.Decode(r, &req)) {
			return
		}
		p := req.toStorePage(sid, "active")
		if failVal(w, r, validatePage(ctx, p)) || fail(w, r, h.ensurePagePathFree(ctx, sid, p.Path, "")) {
			return
		}
		if created, err := h.store.CreateScenarioPage(ctx, p); !failPageStore(w, r, err, "create failed") {
			h.afterScenarioWrite(ctx, sid)
			response.WriteJSON(w, http.StatusCreated, created)
		}
	default:
		response.WriteMethodNotAllowed(w, r)
	}
}

func (h *Handler) PagesOrder(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPut {
		response.WriteMethodNotAllowed(w, r)
		return
	}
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
	if err := firstCondErr(ctx, condKey{len(ids) > 400, "flow.page_limit"}, condKey{len(ids) != len(pages), "flow.page_order_incomplete"}); err != nil {
		return err
	}
	want, seen := make(map[string]bool, len(pages)), make(map[string]bool, len(ids))
	for _, p := range pages {
		want[p.ID] = true
	}
	for _, id := range ids {
		if err := firstCondErr(ctx, condKey{strings.TrimSpace(id) == "", "flow.page_id_required"}, condKey{seen[id], "flow.page_order_duplicate"}, condKey{!want[id], "flow.page_order_foreign"}); err != nil {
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
	if r.Method != http.MethodGet && r.Method != http.MethodPut && r.Method != http.MethodDelete {
		response.WriteMethodNotAllowed(w, r)
		return
	}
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
	var patch struct {
		Path           *string       `json:"path"`
		Title          *string       `json:"title"`
		PageType       *string       `json:"page_type"`
		HTMLContent    *string       `json:"html_content"`
		ConfigJSON     *dto.JSONText `json:"config_json"`
		TrackBehaviors *dto.JSONText `json:"track_behaviors"`
		RequireToken   *int          `json:"require_token"`
		SortOrder      *int          `json:"sort_order"`
		Status         *string       `json:"status"`
	}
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
	if failVal(w, r, validatePage(ctx, cur)) || failCond(w, r, condKey{cur.Status == "" || cur.Status == "deleted", "page.invalid_status"}) || fail(w, r, h.ensurePagePathFree(ctx, sid, cur.Path, cur.ID)) {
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

func validScenarioPathFormat(canonPath string) bool {
	if canonPath == "" || strings.Contains(canonPath, "..") || strings.Contains(canonPath, "\\") || strings.Contains(canonPath, "//") {
		return false
	}
	return !strings.ContainsFunc(canonPath, func(r rune) bool {
		return !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '/')
	})
}

func validatePage(ctx context.Context, page store.ScenarioPage) error {
	page.Path = domainflow.CanonicalPagePath(page.Path)
	badPath := !validScenarioPathFormat(page.Path)
	if err := firstCondErr(ctx, condKey{page.Path == "" || strings.TrimSpace(page.Title) == "", "flow.page_path_required"}, condKey{badPath, "flow.page_path_invalid"}); err != nil {
		return err
	}
	if prefix := strings.ToLower(strings.SplitN(page.Path, "/", 2)[0]); slices.ContainsFunc(sitehost.VictimRoutePrefixes, func(p string) bool { return strings.EqualFold(p, prefix) }) {
		return errors.New(i18n.RenderCtx(ctx, msg.M(contract.FlowPagePathReserved, msg.Params{"prefix": prefix})))
	}
	if err := firstCondErr(ctx, condKey{page.PageType != "" && !domainflow.PageType(page.PageType).Valid(), "flow.page_type_invalid"}, condKey{page.RequireToken != 0 && page.RequireToken != 1, "flow.require_token_invalid"}, condKey{page.ConfigJSON != "" && !json.Valid([]byte(page.ConfigJSON)), "flow.config_json_invalid"}); err != nil {
		return err
	}
	if err := domainflow.ParsePageConfig(page.ConfigJSON).Validate(); err != nil {
		return err
	}
	if _, err := domaintracking.ParseTrackBehaviors(page.TrackBehaviors); err != nil {
		return errors.New(i18n.T(ctx, "flow.track_behaviors_invalid"))
	}
	if (page.PageType == "redirect" || page.PageType == "external" || page.PageType == "proxy") && page.ConfigJSON != "" {
		var cfg struct {
			URL       string `json:"url"`
			TargetURL string `json:"target_url"`
		}
		if json.Unmarshal([]byte(page.ConfigJSON), &cfg) == nil {
			if (page.PageType == "redirect" || page.PageType == "external") && strings.TrimSpace(cfg.URL) != "" && !safeweb.ValidRedirectTarget(cfg.URL) {
				return errors.New(i18n.T(ctx, "flow.redirect_url_invalid"))
			}
			if page.PageType == "proxy" && strings.TrimSpace(cfg.TargetURL) != "" {
				if _, err := safeweb.ValidateURL(strings.TrimSpace(cfg.TargetURL)); err != nil {
					return errors.New(i18n.T(ctx, "flow.redirect_url_invalid"))
				}
			}
		}
	}
	return nil
}
