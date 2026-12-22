package org

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"fishtool/internal/api/dto"
	"fishtool/internal/api/handler/crud"
	"fishtool/internal/api/response"
	"fishtool/internal/api/shared"
	"fishtool/internal/doctime"
	"fishtool/internal/store"
	"fishtool/internal/util"
	"fishtool/pkg/apperr"
	"fishtool/pkg/msg"
)

type Handler struct {
	store store.Store
	audit shared.AuditFn
}

func New(st store.Store, a shared.AuditFn) *Handler { return &Handler{store: st, audit: a} }

var orgErrRules = []crud.ErrRule{
	{Target: store.ErrNotFound, Make: apperr.NewNotFoundKey, Key: "org.not_found"},
	{Target: store.ErrOrgUnitExists, Make: apperr.NewValidationKey, Key: "org.name_exists"},
	{Target: store.ErrMembershipOverlap, Make: apperr.NewConflictKey, Key: "org.membership_overlap"},
	{Target: store.ErrMembershipWindowInvalid, Make: apperr.NewValidationKey, Key: "org.membership_window_invalid"},
	{Target: store.ErrOrgUnitInUse, Make: apperr.NewValidationKey, Key: "org.in_use"},
	{Target: store.ErrOrgUnitCycle, Make: apperr.NewValidationKey, Key: "org.cycle"},
	{Target: store.ErrOrgUnitHasHistory, Make: apperr.NewConflictKey, Key: "org.has_history"},
	{Target: store.ErrOrgUnitKind, Make: apperr.NewValidationKey, Key: "org.kind_mismatch"},
	{Target: store.ErrMembershipExists, Make: apperr.NewValidationKey, Key: "org.membership_exists"},
	{Target: store.ErrMembershipEnded, Make: apperr.NewValidationKey, Key: "org.membership_ended"},
	{Target: store.ErrMultiplePrimaryAddresses, Make: apperr.NewValidationKey, Key: "person.multiple_primary"},
}

func mustOrg[T any](v T, err error) T {
	return crud.MustMapped(v, err, "org.query_failed", orgErrRules)
}
func checkOrg(err error, key string) { crud.MustMappedErr(err, key, orgErrRules) }

func mustAsOf(r *http.Request) int64 {
	raw := strings.TrimSpace(r.URL.Query().Get("as_of"))
	if raw == "" {
		return 0
	}
	if n, err := strconv.ParseInt(raw, 10, 64); err == nil {
		_, ok := doctime.FromMillis(n)
		crud.ReqVal(ok, "org.as_of_invalid")
		return n
	}
	if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		ms := t.UnixMilli()
		_, ok := doctime.FromMillis(ms)
		crud.ReqVal(ok, "org.as_of_invalid")
		return ms
	}
	if t, err := time.ParseInLocation("2006-01-02", raw, util.Location()); err == nil {
		ms := t.Add(24*time.Hour - time.Millisecond).UnixMilli()
		_, ok := doctime.FromMillis(ms)
		crud.ReqVal(ok, "org.as_of_invalid")
		return ms
	}
	crud.ReqVal(false, "org.as_of_invalid")
	return 0
}

func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		asOf := mustAsOf(r)
		var (
			units []store.OrgUnit
			err   error
		)
		if asOf > 0 {
			if lister, ok := h.store.(interface {
				ListUnitsAt(context.Context, int64) ([]store.OrgUnit, error)
			}); ok {
				units, err = lister.ListUnitsAt(r.Context(), asOf)
			} else {
				units, err = h.store.ListUnits(r.Context())
			}
		} else {
			units, err = h.store.ListUnits(r.Context())
		}
		crud.CheckInt(err, "query failed")
		payload := dto.OrgUnitListResponse{Units: dto.OrgUnitResponsesFromStore(units)}
		if shared.BoolParam(r, "stats", false) {
			stats, err := h.store.GetOrgStats(r.Context(), util.Now().Format("2006-01"), asOf)
			crud.CheckInt(err, "stats failed")
			payload.Stats = &stats
		}
		response.WriteJSON(w, http.StatusOK, payload)
	})
}

func (h *Handler) HandleUnitStats(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		stats, err := h.store.GetOrgStats(r.Context(), util.Now().Format("2006-01"), mustAsOf(r))
		crud.CheckInt(err, "stats failed")
		response.WriteJSON(w, http.StatusOK, stats)
	})
}

func (h *Handler) Get(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		response.WriteJSON(w, http.StatusOK, dto.OrgUnitResponseFromStore(mustOrg(h.store.GetUnit(r.Context(), r.PathValue("id")))))
	})
}

func (h *Handler) Create(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		req := crud.MustDecodeValid[dto.CreateOrgUnitRequest](r)
		created, err := h.store.CreateUnit(r.Context(), store.OrgUnit{
			ParentID: strings.TrimSpace(req.ParentID), Kind: strings.TrimSpace(req.Kind),
			Name: req.Name, Code: req.Code, Industry: req.Industry, Notes: req.Notes,
		})
		checkOrg(err, "org.create_failed")
		crud.Audit(h.audit, r, "org_unit_created", "org_unit", created.ID, fmt.Sprintf(`{"name":%q,"parent":%q,"kind":%q}`, created.Name, created.ParentID, created.Kind))
		response.WriteJSON(w, http.StatusCreated, dto.OrgUnitResponseFromStore(created))
	})
}

func (h *Handler) Update(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		cur := mustOrg(h.store.GetUnit(r.Context(), r.PathValue("id")))
		req := crud.MustDecodeValid[dto.UpdateOrgUnitRequest](r)
		for _, kv := range [4][2]*string{{&cur.Name, req.Name}, {&cur.Code, req.Code}, {&cur.Industry, req.Industry}, {&cur.Notes, req.Notes}} {
			if kv[1] != nil {
				*kv[0] = *kv[1]
			}
		}
		updated, err := h.store.UpdateUnit(r.Context(), cur)
		checkOrg(err, "org.update_failed")
		crud.Audit(h.audit, r, "org_unit_updated", "org_unit", updated.ID, fmt.Sprintf(`{"name":%q}`, updated.Name))
		response.WriteJSON(w, http.StatusOK, dto.OrgUnitResponseFromStore(updated))
	})
}

func (h *Handler) Move(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		parentID := strings.TrimSpace(*crud.MustDecodeValid[dto.MoveOrgUnitRequest](r).ParentID)
		moved, err := h.store.MoveUnit(r.Context(), r.PathValue("id"), parentID)
		checkOrg(err, "org.move_failed")
		crud.Audit(h.audit, r, "org_unit_moved", "org_unit", moved.ID, fmt.Sprintf(`{"parent":%q}`, parentID))
		response.WriteJSON(w, http.StatusOK, dto.OrgUnitResponseFromStore(moved))
	})
}

func (h *Handler) Delete(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		id := r.PathValue("id")
		unit := mustOrg(h.store.GetUnit(r.Context(), id))
		checkOrg(h.store.DeleteUnit(r.Context(), id, shared.BoolParam(r, "purge_history", false)), "org.delete_failed")
		crud.Audit(h.audit, r, "org_unit_deleted", "org_unit", id, fmt.Sprintf(`{"name":%q}`, unit.Name))
		w.WriteHeader(http.StatusNoContent)
	})
}

func (h *Handler) PromoteMembership(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		response.WriteJSON(w, http.StatusOK, dto.MembershipResponseFromStore(mustOrg(h.store.PromoteMembership(r.Context(), r.PathValue("id"), r.PathValue("mid")))))
	})
}

func (h *Handler) DeletionImpact(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		id := r.PathValue("id")
		mustOrg(h.store.GetUnit(r.Context(), id))
		response.WriteJSON(w, http.StatusOK, mustOrg(h.store.GetOrgUnitDeletionImpact(r.Context(), id)))
	})
}

func (h *Handler) Members(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		asOf, page, pageSize := mustAsOf(r), 0, 0
		page, pageSize = shared.PageParams(r)
		people, total, err := h.store.ListUnitMembers(r.Context(), r.PathValue("id"), shared.BoolParam(r, "include_descendants", true), strings.TrimSpace(r.URL.Query().Get("q")), asOf, page, pageSize)
		checkOrg(err, "org.members_failed")
		crud.WriteListResponse(w, r, dto.PersonResponsesFromStore(people), total, page, pageSize, nil, "org.members_failed")
	})
}

func (h *Handler) Memberships(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		asOf, page, pageSize := mustAsOf(r), 0, 0
		page, pageSize = shared.PageParams(r)
		rows, total, err := h.store.ListUnitMemberships(store.WithSearchFilter(r.Context(), r.URL.Query().Get("q")), r.PathValue("id"), shared.BoolParam(r, "include_descendants", false), shared.BoolParam(r, "include_ended", false), asOf, page, pageSize)
		checkOrg(err, "org.memberships_failed")
		crud.WriteListResponse(w, r, dto.MembershipResponsesFromStore(rows), total, page, pageSize, nil, "org.memberships_failed")
	})
}

func (h *Handler) AssignMembership(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		req := crud.MustDecodeValid[dto.AssignMembershipRequest](r)
		orgUnitID := cmp.Or(strings.TrimSpace(r.PathValue("id")), strings.TrimSpace(req.OrgUnitID))
		mustOrg(h.store.GetUnit(r.Context(), orgUnitID))
		if _, err := h.store.GetPerson(r.Context(), req.PersonID); err != nil {
			if errors.Is(err, store.ErrNotFound) {
				crud.Fail(apperr.NewNotFoundKey(msg.M("person.not_found", nil)))
			}
			checkOrg(err, "person.query_failed")
		}
		m := store.Membership{PersonID: req.PersonID, OrgUnitID: orgUnitID, Title: req.Title, Tags: strings.Join(req.Tags, ","), Source: "manual", IsPrimary: req.IsPrimary}
		if req.ValidFrom != nil {
			vf, ok := doctime.FromMillis(*req.ValidFrom)
			crud.ReqVal(ok, "org.membership_window_invalid")
			m.ValidFrom = vf
		}
		if req.ValidTo != nil {
			vt, ok := doctime.FromMillis(*req.ValidTo)
			crud.ReqVal(ok, "org.membership_window_invalid")
			m.ValidTo = vt
		}
		created, err := h.store.AssignMembership(r.Context(), m)
		checkOrg(err, "org.assign_failed")
		crud.Audit(h.audit, r, "membership_assigned", "org_unit", orgUnitID, fmt.Sprintf(`{"person":%q,"membership":%q}`, req.PersonID, created.ID))
		response.WriteJSON(w, http.StatusCreated, dto.MembershipResponseFromStore(created))
	})
}

func (h *Handler) EndMembership(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		orgUnitID, mid := r.PathValue("id"), r.PathValue("mid")
		m := mustOrg(h.store.GetMembership(r.Context(), mid))
		crud.ReqNF(m.OrgUnitID == orgUnitID, "org.membership_not_found")
		checkOrg(h.store.EndMembership(r.Context(), mid), "org.end_membership_failed")
		crud.Audit(h.audit, r, "membership_ended", "org_unit", orgUnitID, fmt.Sprintf(`{"person":%q,"membership":%q}`, m.PersonID, mid))
		w.WriteHeader(http.StatusNoContent)
	})
}

func (h *Handler) BatchEndMemberships(w http.ResponseWriter, r *http.Request) {
	orgUnitID := r.PathValue("id")
	auditFn := shared.AuditFn(func(req *http.Request, action, rt, _, meta string) {
		crud.Audit(h.audit, req, action, rt, orgUnitID, meta)
	})
	crud.BatchIDs(w, r, shared.MaxBatchSize, func(ctx context.Context, mid string) error {
		m, err := h.store.GetMembership(ctx, mid)
		if err != nil {
			return err
		}
		if m.OrgUnitID != orgUnitID {
			return apperr.NewNotFoundKey(msg.M("org.membership_not_found", nil))
		}
		return h.store.EndMembership(ctx, mid)
	}, auditFn, "memberships_batch_ended", "org_unit")
}

func (h *Handler) RiskTrend(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		id, includeDesc := r.PathValue("id"), shared.BoolParam(r, "include_descendants", true)
		limit := 0
		if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
			if n, err := strconv.Atoi(raw); err == nil && n > 0 {
				limit = min(n, 100)
			}
		}
		unit := mustOrg(h.store.GetUnit(r.Context(), id))
		points := mustOrg(h.store.GetOrgUnitRiskTrend(r.Context(), id, includeDesc))
		if points == nil {
			points = []store.OrgRiskTrendPoint{}
		}
		if limit > 0 && len(points) > limit {
			points = points[len(points)-limit:]
		}
		response.WriteJSON(w, http.StatusOK, map[string]any{"org_unit_id": unit.ID, "org_unit_name": unit.Name, "include_descendants": includeDesc, "points": points})
	})
}
