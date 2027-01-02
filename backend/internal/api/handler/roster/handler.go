package roster

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"phishguard/internal/api/dto"
	"phishguard/internal/api/handler/crud"
	"phishguard/internal/api/response"
	"phishguard/internal/api/shared"
	"phishguard/internal/store"
	"phishguard/internal/util"
	"phishguard/pkg/apperr"
	"phishguard/pkg/contract"
	"phishguard/pkg/msg"
)

type Handler struct {
	store store.Store
	audit shared.AuditFn
}

func New(st store.Store, a shared.AuditFn) *Handler { return &Handler{store: st, audit: a} }

var rosterErrRules = []crud.ErrRule{
	{Target: store.ErrNotFound, Make: apperr.NewNotFoundKey, Key: "roster.not_found"},
	{Target: store.ErrAddressNotOwned, Make: apperr.NewValidationKey, Key: "roster.address_not_owned"},
	{Target: store.ErrRosterNameExists, Make: apperr.NewConflictKey, Key: "roster.name_exists"},
}

func checkRoster(err error, fallbackKey string) {
	if errors.Is(err, store.ErrRosterFull) {
		crud.Fail(apperr.NewValidationKey(msg.M(contract.RosterFull, msg.Params{"max": store.MaxRosterMembers})))
	}
	crud.MustMappedErr(err, fallbackKey, rosterErrRules)
}

func mustRoster[T any](v T, err error) T { checkRoster(err, "roster.query_failed"); return v }

func (h *Handler) checkOrgUnit(r *http.Request, orgUnitID string) {
	crud.MustCheckOrgUnit(r.Context(), h.store, orgUnitID, "roster.query_failed", rosterErrRules)
}

func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	page, pageSize := shared.PageParams(r)
	q := r.URL.Query()
	list, total, err := h.store.ListRosters(r.Context(),
		strings.TrimSpace(q.Get("org_unit_id")), shared.BoolParam(r, "include_descendants", true),
		strings.TrimSpace(q.Get("q")), page, pageSize)
	crud.WriteListResponse(w, r, dto.RosterResponsesFromStore(list), total, page, pageSize, err, "roster.query_failed")
}

func (h *Handler) Create(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		req := crud.MustDecodeValid[dto.CreateRosterRequest](r)
		orgUnitID := strings.TrimSpace(req.OrgUnitID)
		h.checkOrgUnit(r, orgUnitID)
		created, err := h.store.CreateRoster(r.Context(), store.Roster{Name: req.Name, Notes: req.Notes, OrgUnitID: orgUnitID})
		checkRoster(err, "roster.create_failed")
		crud.Audit(h.audit, r, "roster_created", "roster", created.ID, fmt.Sprintf(`{"name":%q}`, created.Name))
		response.WriteJSON(w, http.StatusCreated, dto.RosterResponseFromStore(created))
	})
}

func (h *Handler) Get(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		roster := mustRoster(h.store.GetRoster(r.Context(), r.PathValue("id")))
		response.WriteJSON(w, http.StatusOK, dto.RosterResponseFromStore(roster))
	})
}

func (h *Handler) Update(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		id := r.PathValue("id")
		cur := mustRoster(h.store.GetRoster(r.Context(), id))
		req := crud.MustDecodeValid[dto.UpdateRosterRequest](r)
		if req.Name != nil {
			cur.Name = *req.Name
		}
		if req.Notes != nil {
			cur.Notes = *req.Notes
		}
		if req.OrgUnitID != nil {
			cur.OrgUnitID = strings.TrimSpace(*req.OrgUnitID)
			h.checkOrgUnit(r, cur.OrgUnitID)
		}
		updated, err := h.store.UpdateRoster(r.Context(), cur)
		checkRoster(err, "roster.update_failed")
		crud.Audit(h.audit, r, "roster_updated", "roster", id, fmt.Sprintf(`{"name":%q}`, updated.Name))
		response.WriteJSON(w, http.StatusOK, dto.RosterResponseFromStore(updated))
	})
}

func (h *Handler) Delete(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		id := r.PathValue("id")
		roster := mustRoster(h.store.GetRoster(r.Context(), id))
		checkRoster(h.store.DeleteRoster(r.Context(), id), "roster.delete_failed")
		crud.Audit(h.audit, r, "roster_deleted", "roster", id, fmt.Sprintf(`{"name":%q,"members":%d}`, roster.Name, roster.MemberCount))
		w.WriteHeader(http.StatusNoContent)
	})
}

func (h *Handler) BatchDelete(w http.ResponseWriter, r *http.Request) {
	crud.BatchIDs(w, r, shared.MaxBatchSize, func(ctx context.Context, id string) error {
		return h.store.DeleteRoster(ctx, id)
	}, h.audit, "rosters_batch_deleted", "roster")
}

func (h *Handler) Usage(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		id := r.PathValue("id")
		roster := mustRoster(h.store.GetRoster(r.Context(), id))
		usages := mustRoster(h.store.ListCampaignsByRoster(r.Context(), id))
		response.WriteJSON(w, http.StatusOK, dto.RosterUsageResponseFromStore(roster, usages))
	})
}

func (h *Handler) ListMembers(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		page, pageSize := shared.PageParams(r)
		members, total, err := h.store.ListRosterMembersPage(r.Context(), r.PathValue("id"), strings.TrimSpace(r.URL.Query().Get("q")), page, pageSize)
		checkRoster(err, "roster.query_failed")
		crud.WriteListResponse(w, r, dto.RosterMemberResponsesFromStore(members), total, page, pageSize, nil, "roster.query_failed")
	})
}

func (h *Handler) AddMembers(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		id := r.PathValue("id")
		req := crud.MustDecodeValid[dto.AddRosterMembersRequest](r)
		added, err := h.store.AddRosterMembers(r.Context(), id, req.ResolvedMembers())
		checkRoster(err, "roster.member_add_failed")
		crud.Audit(h.audit, r, "roster_members_added", "roster", id, fmt.Sprintf(`{"added":%d}`, added))
		response.WriteJSON(w, http.StatusOK, dto.AddRosterMembersResponse{Added: added})
	})
}

func (h *Handler) RemoveMember(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		id, pid := r.PathValue("id"), r.PathValue("pid")
		checkRoster(h.store.RemoveRosterMember(r.Context(), id, pid), "roster.member_remove_failed")
		crud.Audit(h.audit, r, "roster_member_removed", "roster", id, fmt.Sprintf(`{"person":%q}`, pid))
		w.WriteHeader(http.StatusNoContent)
	})
}

func (h *Handler) BatchRemoveMembers(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	req, ok := crud.DecodeJSON[dto.BatchIDsRequest](w, r)
	if !ok {
		return
	}
	ids := shared.NormalizeBatchIDs(req.IDs, shared.MaxBatchSize)
	if len(ids) == 0 {
		response.WriteAppError(w, r, apperr.NewValidationKey(msg.M("batch.ids_required", nil)))
		return
	}
	crud.RunBatchIDs(w, r, ids, func(ctx context.Context, pid string) error {
		return h.store.RemoveRosterMember(ctx, id, pid)
	}, rosterErrRules, h.audit, "roster_members_batch_removed", "roster")
}

func (h *Handler) Export(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	roster, err := h.store.GetRoster(r.Context(), id)
	if err != nil {
		crud.Serve(w, r, func() { checkRoster(err, "roster.query_failed") })
		return
	}
	crud.ExportPagedCSV(w, r, h.store,
		fmt.Sprintf("roster_%s_%s.csv", roster.ID, util.Now().Format("20060102_150405")),
		[]string{"email", "name", "status"},
		"roster export truncated at page fetch",
		func(snapCtx context.Context, p int) ([]store.RosterMember, int, error) {
			return h.store.ListRosterMembersPage(snapCtx, id, "", p, shared.ExportPageSize)
		},
		func(_ context.Context, batch []store.RosterMember, write func(...string)) int {
			for _, m := range batch {
				write(m.Address, m.DisplayName, m.Status)
			}
			return len(batch)
		},
		func(count int) {
			crud.Audit(h.audit, r, "roster_exported", "roster", id, fmt.Sprintf(`{"name":%q,"count":%d}`, roster.Name, count))
		},
	)
}
