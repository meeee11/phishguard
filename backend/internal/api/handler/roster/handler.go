package roster

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"fishtool/internal/api/dto"
	"fishtool/internal/api/handler/crud"
	"fishtool/internal/api/response"
	"fishtool/internal/api/shared"
	"fishtool/internal/store"
	"fishtool/internal/util"
	"fishtool/pkg/apperr"
	"fishtool/pkg/contract"
	"fishtool/pkg/msg"
)

type Handler struct {
	store store.Store
	audit shared.AuditFn
}

func New(st store.Store, a shared.AuditFn) *Handler { return &Handler{store: st, audit: a} }

var rosterErrRules = []crud.ErrRule{
	{Target: store.ErrNotFound, Make: apperr.NewNotFoundKey, Key: "roster.not_found"},
	{Target: store.ErrRosterVersionFrozen, Make: apperr.NewValidationKey, Key: "roster.frozen"},
	{Target: store.ErrAddressNotOwned, Make: apperr.NewValidationKey, Key: "roster.address_not_owned"},
	{Target: store.ErrRosterNameExists, Make: apperr.NewConflictKey, Key: "roster.name_exists"},
	{Target: store.ErrRosterNameAmbiguous, Make: apperr.NewConflictKey, Key: "roster.name_ambiguous"},
	{Target: store.ErrRosterDiffCrossRoster, Make: apperr.NewValidationKey, Key: "roster.diff_cross_roster"},
	{Target: store.ErrRosterDiffOrder, Make: apperr.NewValidationKey, Key: "roster.diff_order"},
	{Target: store.ErrRosterHasPublishedVersion, Make: apperr.NewConflictKey, Key: "roster.has_published_versions"},
	{Target: store.ErrRosterInUse, Make: apperr.NewConflictKey, Key: "roster.in_use"},
	{Target: store.ErrRosterVersionPublished, Make: apperr.NewConflictKey, Key: "roster.version_published"},
}

func checkRoster(err error, fallbackKey string) {
	if errors.Is(err, store.ErrRosterVersionFull) {
		crud.Fail(apperr.NewValidationKey(msg.M(contract.RosterVersionFull, msg.Params{"max": store.MaxRosterMembersPerVersion})))
	}
	crud.MustMappedErr(err, fallbackKey, rosterErrRules)
}

func mustRoster[T any](v T, err error) T { checkRoster(err, "roster.query_failed"); return v }

func (h *Handler) checkOrgUnit(r *http.Request, orgUnitID string) {
	if orgUnitID != "" {
		if _, err := h.store.GetUnit(r.Context(), orgUnitID); err != nil {
			if errors.Is(err, store.ErrNotFound) {
				crud.Fail(apperr.NewNotFoundKey(msg.M("org.not_found", nil)))
			}
			checkRoster(err, "roster.query_failed")
		}
	}
}

func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	page, pageSize, q := 0, 0, r.URL.Query()
	page, pageSize = shared.PageParams(r)
	list, total, err := h.store.ListRosters(r.Context(),
		strings.TrimSpace(q.Get("org_unit_id")), shared.BoolParam(r, "include_descendants", true),
		strings.TrimSpace(q.Get("q")), page, pageSize)
	crud.WriteListResponse(w, r, dto.RosterResponsesFromStore(list), total, page, pageSize, err, "roster.query_failed")
}

func (h *Handler) HandleVersionDiff(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		from, to := strings.TrimSpace(r.URL.Query().Get("from")), strings.TrimSpace(r.URL.Query().Get("to"))
		crud.ReqVal(from != "" && to != "", "roster.diff_params")
		fv, tv := mustRoster(h.store.GetRosterVersion(r.Context(), from)), mustRoster(h.store.GetRosterVersion(r.Context(), to))
		diff, err := h.store.DiffRosterVersions(r.Context(), from, to)
		checkRoster(err, "roster.diff_failed")
		response.WriteJSON(w, http.StatusOK, dto.RosterDiffResponse{
			From: dto.RosterVersionResponseFromStore(fv), To: dto.RosterVersionResponseFromStore(tv),
			Added: dto.RosterMemberResponsesFromStore(diff.Added), Removed: dto.RosterMemberResponsesFromStore(diff.Removed),
		})
	})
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
		id := r.PathValue("id")
		roster := mustRoster(h.store.GetRoster(r.Context(), id))
		versions := mustRoster(h.store.ListRosterVersions(r.Context(), id))
		response.WriteJSON(w, http.StatusOK, dto.RosterDetailResponse{
			Roster: dto.RosterResponseFromStore(roster), Versions: dto.RosterVersionResponsesFromStore(versions),
		})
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
		crud.Audit(h.audit, r, "roster_deleted", "roster", id, fmt.Sprintf(`{"name":%q,"versions":%d}`, roster.Name, roster.VersionCount))
		w.WriteHeader(http.StatusNoContent)
	})
}

func (h *Handler) BatchDelete(w http.ResponseWriter, r *http.Request) {
	crud.BatchIDs(w, r, shared.MaxBatchSize, func(ctx context.Context, id string) error {
		err := h.store.DeleteRoster(ctx, id)
		switch {
		case errors.Is(err, store.ErrRosterHasPublishedVersion):
			return apperr.NewConflictKey(msg.M("roster.has_published_versions", nil))
		case errors.Is(err, store.ErrRosterInUse):
			return apperr.NewConflictKey(msg.M("roster.in_use", nil))
		default:
			return err
		}
	}, h.audit, "rosters_batch_deleted", "roster")
}

func (h *Handler) ListVersions(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		id := r.PathValue("id")
		mustRoster(h.store.GetRoster(r.Context(), id))
		versions := mustRoster(h.store.ListRosterVersions(r.Context(), id))
		response.WriteJSON(w, http.StatusOK, dto.RosterVersionsListResponse{Versions: dto.RosterVersionResponsesFromStore(versions)})
	})
}

func (h *Handler) CreateVersion(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		id := r.PathValue("id")
		req := crud.MustDecodeValid[dto.CreateRosterVersionRequest](r)
		v, err := h.store.CreateRosterVersion(r.Context(), id, req.Note, req.ResolvedMembers())
		checkRoster(err, "roster.version_failed")
		if v.RosterName == "" {
			if roster, rerr := h.store.GetRoster(r.Context(), id); rerr == nil {
				v.RosterName = roster.Name
			}
		}
		crud.Audit(h.audit, r, "roster_version_created", "roster", id, fmt.Sprintf(`{"version":%d,"members":%d}`, v.VersionNo, v.MemberCount))
		response.WriteJSON(w, http.StatusCreated, dto.RosterVersionResponseFromStore(v))
	})
}

func (h *Handler) GetVersion(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		id := r.PathValue("vid")
		v := mustRoster(h.store.GetRosterVersion(r.Context(), id))
		members := mustRoster(h.store.ListRosterMembers(r.Context(), id))
		response.WriteJSON(w, http.StatusOK, dto.RosterVersionDetail{
			Version: dto.RosterVersionResponseFromStore(v), Members: dto.RosterMemberResponsesFromStore(members),
		})
	})
}

func (h *Handler) PublishVersion(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		v, err := h.store.PublishRosterVersion(r.Context(), r.PathValue("vid"))
		checkRoster(err, "roster.publish_failed")
		crud.Audit(h.audit, r, "roster_version_published", "roster", v.RosterID, fmt.Sprintf(`{"version":%d}`, v.VersionNo))
		response.WriteJSON(w, http.StatusOK, dto.RosterVersionResponseFromStore(v))
	})
}

func (h *Handler) VersionUsage(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		id := r.PathValue("vid")
		v := mustRoster(h.store.GetRosterVersion(r.Context(), id))
		usages := mustRoster(h.store.ListCampaignsByRosterVersion(r.Context(), id))
		response.WriteJSON(w, http.StatusOK, dto.RosterVersionUsageResponseFromStore(v, usages))
	})
}

func (h *Handler) DeleteVersion(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		id := r.PathValue("vid")
		v := mustRoster(h.store.GetRosterVersion(r.Context(), id))
		if err := h.store.DeleteRosterVersion(r.Context(), id); err != nil {
			if errors.Is(err, store.ErrRosterVersionInUse) {
				count, _ := h.store.CountRosterVersionUsages(r.Context(), id)
				crud.Fail(apperr.NewConflictKey(msg.M("roster.version_in_use", msg.Params{"count": count})))
			}
			checkRoster(err, "roster.delete_failed")
		}
		crud.Audit(h.audit, r, "roster_version_deleted", "roster", v.RosterID, fmt.Sprintf(`{"version":%d,"members":%d}`, v.VersionNo, v.MemberCount))
		w.WriteHeader(http.StatusNoContent)
	})
}

func (h *Handler) AddMembers(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		id := r.PathValue("vid")
		req := crud.MustDecodeValid[dto.AddRosterMembersRequest](r)
		added, err := h.store.AddRosterMembers(r.Context(), id, req.ResolvedMembers())
		checkRoster(err, "roster.member_add_failed")
		crud.Audit(h.audit, r, "roster_members_added", "roster_version", id, fmt.Sprintf(`{"added":%d}`, added))
		response.WriteJSON(w, http.StatusOK, dto.AddRosterMembersResponse{Added: added})
	})
}

func (h *Handler) RemoveMember(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		vid, pid := r.PathValue("vid"), r.PathValue("pid")
		checkRoster(h.store.RemoveRosterMember(r.Context(), vid, pid), "roster.member_remove_failed")
		crud.Audit(h.audit, r, "roster_member_removed", "roster_version", vid, fmt.Sprintf(`{"person":%q}`, pid))
		w.WriteHeader(http.StatusNoContent)
	})
}

func (h *Handler) ListVersionMembers(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		page, pageSize := shared.PageParams(r)
		members, total, err := h.store.ListRosterMembersPage(r.Context(), r.PathValue("vid"), strings.TrimSpace(r.URL.Query().Get("q")), page, pageSize)
		checkRoster(err, "roster.query_failed")
		crud.WriteListResponse(w, r, dto.RosterMemberResponsesFromStore(members), total, page, pageSize, nil, "roster.query_failed")
	})
}

func (h *Handler) BatchRemoveMembers(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		vid := r.PathValue("vid")
		req := crud.MustDecode[dto.BatchIDsRequest](r)
		rawIDs := req.IDs
		if len(rawIDs) == 0 {
			rawIDs = req.PersonIDs
		}
		ids := shared.NormalizeBatchIDs(rawIDs, shared.MaxBatchSize)
		crud.ReqVal(len(ids) > 0, "batch.ids_required")
		res := dto.BatchResultResponse{Succeeded: []string{}, Failed: []dto.BatchItemError{}}
		for _, pid := range ids {
			if err := h.store.RemoveRosterMember(r.Context(), vid, pid); err != nil {
				res.Failed = append(res.Failed, dto.BatchItemError{ID: pid, Error: crud.BatchItemErrorMessage(r.Context(), err, rosterErrRules...)})
			} else {
				res.Succeeded = append(res.Succeeded, pid)
			}
		}
		if len(res.Succeeded) > 0 {
			crud.Audit(h.audit, r, "roster_members_batch_removed", "roster_version", vid, fmt.Sprintf(`{"count":%d,"failed":%d}`, len(res.Succeeded), len(res.Failed)))
		}
		response.WriteJSON(w, http.StatusOK, res)
	})
}

func (h *Handler) ExportVersion(w http.ResponseWriter, r *http.Request) {
	done, ok := shared.BeginExport(w, r)
	if !ok {
		return
	}
	defer done()
	crud.Serve(w, r, func() {
		vid := r.PathValue("vid")
		ver, members := mustRoster(h.store.GetRosterVersion(r.Context(), vid)), mustRoster(h.store.ListRosterMembers(r.Context(), vid))
		response.ExportCSV(w, fmt.Sprintf("roster_v%d_%s.csv", ver.VersionNo, util.Now().Format("20060102_150405")),
			[]string{"email", "name", "status"}, func(write func(...string)) error {
				for _, m := range members {
					write(m.Address, m.DisplayName, m.Status)
				}
				return nil
			})
		crud.Audit(h.audit, r, "roster_version_exported", "roster_version", vid, fmt.Sprintf(`{"version_no":%d,"count":%d}`, ver.VersionNo, len(members)))
	})
}
