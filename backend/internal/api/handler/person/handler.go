package person

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/mail"
	"strings"

	"fishtool/internal/api/dto"
	"fishtool/internal/api/handler/crud"
	"fishtool/internal/api/response"
	"fishtool/internal/api/shared"
	"fishtool/internal/csvutil"
	"fishtool/internal/doctime"
	"fishtool/internal/domain/tracking"
	"fishtool/internal/geoip"
	"fishtool/internal/store"
	"fishtool/internal/util"
	"fishtool/pkg/apperr"
	"fishtool/pkg/contract"
	"fishtool/pkg/i18n"
	"fishtool/pkg/msg"
)

type Handler struct {
	store store.Store
	audit shared.AuditFn
	geoip *geoip.Service
}

func New(st store.Store, a shared.AuditFn) *Handler { return &Handler{store: st, audit: a} }
func (h *Handler) SetGeoIP(g *geoip.Service)        { h.geoip = g }

const (
	resolveAddressesMax = 5000
	maxCSVRowErrors     = 50
)

var (
	csvColumnAliases = map[string][]string{
		"email": {"email", "邮箱", "邮件", "mail"}, "display_name": {"name", "display_name", "姓名", "名字"},
		"org_path": {"org_path", "path", "组织", "组织路径", "部门路径"}, "tags": {"tags", "标签"}, "status": {"status", "状态"},
		"notes": {"notes", "note", "备注"}, "title": {"title", "职位", "头衔"},
	}
	personErrRules = []crud.ErrRule{
		{Target: store.ErrNotFound, Make: apperr.NewNotFoundKey, Key: "person.not_found"},
		{Target: store.ErrPersonExists, Make: apperr.NewValidationKey, Key: "person.address_taken"},
		{Target: store.ErrNoAddress, Make: apperr.NewValidationKey, Key: "person.address_required"},
		{Target: store.ErrInvalidAddress, Make: apperr.NewValidationKey, Key: "validator.email"},
		{Target: store.ErrMembershipExists, Make: apperr.NewValidationKey, Key: "org.membership_exists"},
		{Target: store.ErrMembershipEnded, Make: apperr.NewValidationKey, Key: "org.membership_ended"},
		{Target: store.ErrMembershipOverlap, Make: apperr.NewConflictKey, Key: "org.membership_overlap"},
		{Target: store.ErrMembershipWindowInvalid, Make: apperr.NewValidationKey, Key: "org.membership_window_invalid"},
		{Target: store.ErrRosterNameAmbiguous, Make: apperr.NewConflictKey, Key: "roster.name_ambiguous"},
		{Target: store.ErrOrgUnitInUse, Make: apperr.NewValidationKey, Key: "org.in_use"},
		{Target: store.ErrMultiplePrimaryAddresses, Make: apperr.NewValidationKey, Key: "person.multiple_primary"},
		{Target: store.ErrPersonInPublishedRoster, Make: apperr.NewConflictKey, Key: "person.in_published_roster"},
	}
)

func checkPerson(err error, key string)  { crud.MustMappedErr(err, key, personErrRules) }
func mustPerson[T any](v T, err error) T { checkPerson(err, "person.query_failed"); return v }

type (
	csvSkippedRow struct {
		Line   int    `json:"line"`
		Email  string `json:"email,omitempty"`
		Reason string `json:"reason"`
	}
	csvImportResponse struct {
		dto.ImportPeopleResponse
		Skipped []csvSkippedRow `json:"skipped"`
	}
	csvRowError struct {
		Line    int    `json:"line"`
		Email   string `json:"email,omitempty"`
		Message string `json:"message"`
	}
	csvImportProblem struct {
		response.ErrorResponse
		Rows []csvRowError `json:"rows"`
	}
)

func (p csvImportProblem) ProblemStatus() int { return p.Status }

func personFilterFromQuery(r *http.Request, defaultDesc bool) store.PersonFilter {
	q := r.URL.Query()
	return store.PersonFilter{
		Search: strings.TrimSpace(q.Get("q")), Address: strings.TrimSpace(q.Get("address")),
		OrgUnitID: strings.TrimSpace(q.Get("org_unit_id")), IncludeDescendants: shared.BoolParam(r, "include_descendants", defaultDesc),
		RosterVersionID: strings.TrimSpace(q.Get("roster_version_id")), Tag: strings.TrimSpace(q.Get("tag")),
		Status: strings.TrimSpace(q.Get("status")), Unplaced: shared.BoolParam(r, "unplaced", false),
	}
}

func (h *Handler) ResolveAddresses(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		req := crud.MustDecode[struct {
			Addresses []string `json:"addresses"`
		}](r)
		crud.ReqVal(len(req.Addresses) > 0, "person.addresses_required")
		if len(req.Addresses) > resolveAddressesMax {
			crud.Fail(apperr.NewValidationKey(msg.M(contract.PersonResolveLimit, msg.Params{"max": resolveAddressesMax})))
		}
		people, err := h.store.ListPersonsByAddresses(r.Context(), req.Addresses)
		crud.CheckInt(err, "resolve addresses failed")
		wanted := make(map[string]struct{}, len(req.Addresses))
		for _, raw := range req.Addresses {
			trimmed := strings.TrimSpace(raw)
			if trimmed == "" {
				continue
			}
			norm := strings.ToLower(trimmed)
			if parsed, perr := mail.ParseAddress(trimmed); perr == nil && strings.TrimSpace(parsed.Address) != "" {
				norm = strings.ToLower(strings.TrimSpace(parsed.Address))
			}
			wanted[norm] = struct{}{}
		}
		matches := make([]dto.PersonResolveMatch, 0, len(people))
		for _, p := range people {
			for _, a := range p.Addresses {
				if _, ok := wanted[strings.ToLower(strings.TrimSpace(a.Address))]; !ok {
					continue
				}
				matches = append(matches, dto.PersonResolveMatch{Address: a.Address, PersonID: p.ID, DisplayName: p.DisplayName, IsPrimary: a.IsPrimary})
			}
		}
		response.WriteJSON(w, http.StatusOK, dto.PersonResolveResponse{Matches: matches})
	})
}

func (h *Handler) Import(w http.ResponseWriter, r *http.Request) {
	shared.RunCommanded(w, r, "persons.import", h.importRows)
}

func (h *Handler) mustExecImport(r *http.Request, req dto.ImportPeopleRequest) store.PersonImportResult {
	var result store.PersonImportResult
	if err := h.store.RunInTx(r.Context(), func(txc context.Context) error {
		imp, err := h.importOneByOne(txc, req)
		result = imp
		return err
	}); err != nil {
		var ae *apperr.AppError
		if errors.As(err, &ae) {
			crud.Fail(ae)
		} else if errors.Is(err, store.ErrNotFound) {
			crud.Fail(apperr.NewNotFoundKey(msg.M("roster.not_found", nil)))
		}
		checkPerson(err, "person.import_failed")
	}
	return result
}

func toImportResp(res store.PersonImportResult) dto.ImportPeopleResponse {
	return dto.ImportPeopleResponse{
		Created: res.Created, Updated: res.Updated, Unplaced: res.Unplaced, RosterID: res.RosterID,
		VersionID: res.VersionID, VersionNo: res.VersionNo, MemberCount: res.MemberCount, ClosedPlacements: res.ClosedPlacements,
	}
}

func (h *Handler) importRows(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		res := h.mustExecImport(r, crud.MustDecodeValid[dto.ImportPeopleRequest](r))
		crud.Audit(h.audit, r, "people_import", "person", "", fmt.Sprintf(`{"created":%d,"updated":%d,"unplaced":%d,"version":%q}`, res.Created, res.Updated, res.Unplaced, res.VersionID))
		response.WriteJSON(w, http.StatusOK, toImportResp(res))
	})
}

func (h *Handler) ImportCSV(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseMultipartForm(csvutil.MaxUploadBytes); err != nil {
		response.WriteAppError(w, r, apperr.NewValidationKey(msg.M("person.import_bad_upload", nil)).WithCause(err))
		return
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	shared.RunCommandedFingerprint(w, r, "persons.import", func() string { return shared.MultipartFingerprint(r) }, h.importCSVRows)
}

func (h *Handler) importCSVRows(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		file, _, err := r.FormFile("file")
		crud.ReqVal(err == nil, "person.import_no_file")
		defer file.Close()
		data, err := io.ReadAll(io.LimitReader(file, csvutil.MaxUploadBytes+1))
		crud.ReqVal(err == nil && int64(len(data)) <= csvutil.MaxUploadBytes, "person.import_too_large")
		text, err := csvutil.Decode(data)
		if err != nil {
			crud.Fail(apperr.NewValidationKey(msg.M("person.import_bad_encoding", nil)).WithCause(err))
		}
		table, err := csvutil.Parse(text)
		if err != nil {
			crud.Fail(apperr.NewValidationKey(msg.M("person.import_parse_failed", nil)).WithCause(err))
		}
		col := func(key string) int {
			for _, alias := range csvColumnAliases[key] {
				for i, c := range table.Header.Cells {
					if strings.ToLower(strings.TrimSpace(c)) == alias {
						return i
					}
				}
			}
			return -1
		}
		emailIdx := col("email")
		crud.ReqVal(emailIdx >= 0, "person.import_missing_email_column")
		nameIdx, pathIdx, tagsIdx, statusIdx, notesIdx, titleIdx := col("display_name"), col("org_path"), col("tags"), col("status"), col("notes"), col("title")
		req := dto.ImportPeopleRequest{
			RosterName: strings.TrimSpace(r.FormValue("roster_name")), RosterID: strings.TrimSpace(r.FormValue("roster_id")),
			Note: strings.TrimSpace(r.FormValue("note")), PlacementMode: strings.TrimSpace(r.FormValue("placement_mode")),
		}
		skipped, rowErrs := []csvSkippedRow{}, []csvRowError{}
		for _, row := range table.Rows {
			cell := func(idx int) string {
				if idx < 0 || idx >= len(row.Cells) {
					return ""
				}
				return strings.TrimSpace(row.Cells[idx])
			}
			email := cell(emailIdx)
			if email == "" {
				skipped = append(skipped, csvSkippedRow{Line: row.Line, Reason: i18n.T(r.Context(), "person.import_skip_no_email")})
				continue
			}
			p := dto.CreatePersonRequest{
				Email: email, DisplayName: cell(nameIdx), OrgPath: cell(pathIdx),
				Status: cell(statusIdx), Notes: cell(notesIdx), Title: cell(titleIdx),
			}
			if rawTags := cell(tagsIdx); rawTags != "" {
				parts := strings.FieldsFunc(rawTags, func(ch rune) bool { return ch == ',' || ch == '，' || ch == ';' || ch == '；' })
				seenTag := make(map[string]struct{}, len(parts))
				cleaned := make([]string, 0, len(parts))
				for _, t := range parts {
					if t = strings.TrimSpace(t); t != "" {
						if _, dup := seenTag[t]; !dup {
							seenTag[t] = struct{}{}
							cleaned = append(cleaned, t)
						}
					}
				}
				p.Tags = cleaned
			}
			if v := p.Validate(r.Context()); !v.Valid() {
				rowErrs = append(rowErrs, csvRowError{Line: row.Line, Email: email, Message: dto.FirstValidationError(r.Context(), v.Errors())})
				continue
			}
			req.People = append(req.People, p)
		}
		if len(rowErrs) > 0 {
			env := response.NewEnvelope(w, http.StatusUnprocessableEntity, apperr.ErrValidation, "person.import_row_errors",
				i18n.RenderCtx(r.Context(), msg.M("person.import_row_errors", msg.Params{"count": len(rowErrs)})))
			response.WriteProblemExtended(w, csvImportProblem{ErrorResponse: env, Rows: rowErrs[:min(len(rowErrs), maxCSVRowErrors)]})
			return
		}
		crud.ReqVal(len(req.People) > 0, "person.import_empty")
		crud.MustValid(req.Validate(r.Context()))
		res := h.mustExecImport(r, req)
		crud.Audit(h.audit, r, "people_import_csv", "person", "", fmt.Sprintf(`{"created":%d,"updated":%d,"unplaced":%d,"skipped":%d}`, res.Created, res.Updated, res.Unplaced, len(skipped)))
		response.WriteJSON(w, http.StatusOK, csvImportResponse{ImportPeopleResponse: toImportResp(res), Skipped: skipped})
	})
}

func (h *Handler) importOneByOne(txc context.Context, req dto.ImportPeopleRequest) (store.PersonImportResult, error) {
	rows := make([]store.PersonImportRow, 0, len(req.People))
	pathCache, verifiedUnits := map[string]string{}, map[string]struct{}{}
	for _, p := range req.People {
		orgUnitID := strings.TrimSpace(p.OrgUnitID)
		if orgUnitID == "" {
			if path := p.ResolvedOrgPath(); path != "" {
				if cached, ok := pathCache[path]; ok {
					orgUnitID = cached
				} else {
					resolved, err := h.store.ResolveOrgPath(txc, path)
					if err != nil {
						return store.PersonImportResult{}, apperr.NewInternal("resolve org failed", err)
					}
					pathCache[path], orgUnitID = resolved, resolved
				}
			}
		} else if _, ok := verifiedUnits[orgUnitID]; !ok {
			if _, err := h.store.GetUnit(txc, orgUnitID); err != nil {
				if errors.Is(err, store.ErrNotFound) {
					return store.PersonImportResult{}, apperr.NewNotFoundKey(msg.M("org.not_found", nil))
				}
				return store.PersonImportResult{}, apperr.NewInternal("person.query_failed", err)
			}
			verifiedUnits[orgUnitID] = struct{}{}
		}
		rows = append(rows, store.PersonImportRow{
			DisplayName: p.DisplayName, Addresses: p.ResolvedImportAddresses(), Status: p.Status,
			Notes: p.Notes, OrgUnitID: orgUnitID, Title: p.Title, Tags: strings.Join(p.Tags, ","),
		})
	}
	return h.store.ImportPersons(txc, rows, req.RosterID, req.RosterName, req.Note, "import", req.PlacementMode)
}

func (h *Handler) Facets(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		f := personFilterFromQuery(r, true)
		f.Address, f.Tag = "", ""
		tags, err := h.store.ListPersonTags(r.Context(), f)
		crud.CheckInt(err, "query failed")
		unplaced, err := h.store.CountUnplacedPersons(r.Context())
		crud.CheckInt(err, "query failed")
		if tags == nil {
			tags = []string{}
		}
		response.WriteJSON(w, http.StatusOK, dto.PersonFacetsResponse{Tags: tags, Unplaced: unplaced})
	})
}

func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	page, pageSize := shared.PageParams(r)
	people, total, err := h.store.ListPersons(shared.SortContext(r), personFilterFromQuery(r, false), page, pageSize)
	crud.WriteListResponse(w, r, dto.PersonResponsesFromStore(people), total, page, pageSize, err, "person.query_failed")
}

func (h *Handler) Export(w http.ResponseWriter, r *http.Request) {
	done, ok := shared.BeginExport(w, r)
	if !ok {
		return
	}
	defer done()
	crud.Serve(w, r, func() {
		filter := personFilterFromQuery(r, false)
		var (
			exported  int
			exportErr error
		)
		response.ExportCSV(w, fmt.Sprintf("people_%s.csv", util.Now().Format("20060102_150405")),
			[]string{"email", "name", "org_path", "tags", "status", "notes"},
			func(write func(...string)) error {
				exportErr = shared.RunInReadSnapshot(r.Context(), h.store, func(snapCtx context.Context) error {
					return shared.ForEachPage(
						func(page int) ([]store.Person, int, error) {
							return h.store.ListPersons(snapCtx, filter, page, shared.ExportPageSize)
						},
						func(batch []store.Person) error {
							for _, p := range batch {
								write(p.PrimaryAddress, p.DisplayName, p.OrgPath, strings.Join(p.Tags, ","), p.Status, p.Notes)
								exported++
							}
							return nil
						})
				})
				return exportErr
			})
		if exportErr == nil {
			crud.Audit(h.audit, r, "people_exported", "person", "", fmt.Sprintf(`{"count":%d,"q":%q,"org_unit_id":%q}`, exported, filter.Search, filter.OrgUnitID))
		}
	})
}

func (h *Handler) mustCheckOrgRef(r *http.Request, orgUnitID string) {
	if orgUnitID != "" {
		if _, err := h.store.GetUnit(r.Context(), orgUnitID); err != nil {
			if errors.Is(err, store.ErrNotFound) {
				crud.Fail(apperr.NewNotFoundKey(msg.M("org.not_found", nil)))
			}
			checkPerson(err, "person.query_failed")
		}
	}
}

func (h *Handler) Create(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		req := crud.MustDecodeValid[dto.CreatePersonRequest](r)
		orgUnitID := strings.TrimSpace(req.OrgUnitID)
		h.mustCheckOrgRef(r, orgUnitID)
		var created store.Person
		err := h.store.RunInTx(r.Context(), func(txCtx context.Context) error {
			var cerr error
			created, cerr = h.store.CreatePerson(txCtx, store.Person{
				DisplayName: req.DisplayName, Status: req.Status, Notes: req.Notes, Addresses: req.ResolvedAddresses(),
			})
			if cerr != nil {
				return cerr
			}
			if orgUnitID == "" {
				if path := req.ResolvedOrgPath(); path != "" {
					resolved, rerr := h.store.ResolveOrgPath(txCtx, path)
					if rerr != nil {
						return rerr
					}
					orgUnitID = resolved
				}
			}
			if orgUnitID != "" {
				if _, aerr := h.store.AssignMembership(txCtx, store.Membership{
					PersonID: created.ID, OrgUnitID: orgUnitID, Title: req.Title, Tags: strings.Join(req.Tags, ","), Source: "manual",
				}); aerr != nil {
					return aerr
				}
			}
			return nil
		})
		checkPerson(err, "person.create_failed")
		crud.Audit(h.audit, r, "person_created", "person", created.ID, fmt.Sprintf(`{"org_unit":%q}`, orgUnitID))
		h.writeDetail(w, r, created.ID, http.StatusCreated)
	})
}

func (h *Handler) Get(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() { h.writeDetail(w, r, r.PathValue("id"), http.StatusOK) })
}

func (h *Handler) writeDetail(w http.ResponseWriter, r *http.Request, id string, status int) {
	p := mustPerson(h.store.GetPerson(r.Context(), id))
	memberships := mustPerson(h.store.ListPersonMemberships(r.Context(), id, true))
	response.WriteJSON(w, status, dto.PersonDetailResponse{
		Person: dto.PersonResponseFromStore(p), Memberships: dto.MembershipResponsesFromStore(memberships),
	})
}

func (h *Handler) Update(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		id := r.PathValue("id")
		cur := mustPerson(h.store.GetPerson(r.Context(), id))
		crud.MustDecodeValid[dto.UpdatePersonRequest](r).ApplyTo(&cur)
		_, err := h.store.UpdatePerson(r.Context(), cur)
		checkPerson(err, "person.update_failed")
		crud.Audit(h.audit, r, "person_updated", "person", id, "{}")
		h.writeDetail(w, r, id, http.StatusOK)
	})
}

func (h *Handler) Delete(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		id := r.PathValue("id")
		mustPerson(h.store.GetPerson(r.Context(), id))
		checkPerson(h.store.DeletePerson(r.Context(), id), "person.delete_failed")
		crud.Audit(h.audit, r, "person_deleted", "person", id, "{}")
		w.WriteHeader(http.StatusNoContent)
	})
}

func (h *Handler) BatchDelete(w http.ResponseWriter, r *http.Request) {
	crud.BatchIDs(w, r, shared.MaxBatchSize, func(ctx context.Context, id string) error {
		err := h.store.DeletePerson(ctx, id)
		if errors.Is(err, store.ErrPersonInPublishedRoster) {
			return apperr.NewConflictKey(msg.M("person.in_published_roster", nil))
		}
		return err
	}, h.audit, "persons_batch_deleted", "person")
}

func (h *Handler) ListMemberships(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		rows := mustPerson(h.store.ListPersonMemberships(r.Context(), r.PathValue("id"), shared.BoolParam(r, "include_ended", false)))
		response.WriteJSON(w, http.StatusOK, dto.PersonMembershipsResponse{Memberships: dto.MembershipResponsesFromStore(rows)})
	})
}

func (h *Handler) AssignMembership(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		id := r.PathValue("id")
		req := crud.MustDecode[dto.AssignMembershipRequest](r)
		req.PersonID = id
		req.OrgUnitID = strings.TrimSpace(req.OrgUnitID)
		crud.ReqVal(req.OrgUnitID != "", "org.unit_required")
		crud.MustValid(req.Validate(r.Context()))
		mustPerson(h.store.GetPerson(r.Context(), id))
		h.mustCheckOrgRef(r, req.OrgUnitID)
		m := store.Membership{
			PersonID: id, OrgUnitID: req.OrgUnitID, Title: req.Title, Tags: strings.Join(req.Tags, ","), Source: "manual", IsPrimary: req.IsPrimary,
		}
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
		checkPerson(err, "person.place_failed")
		crud.Audit(h.audit, r, "membership_assigned", "person", id, fmt.Sprintf(`{"org_unit":%q}`, req.OrgUnitID))
		response.WriteJSON(w, http.StatusCreated, dto.MembershipResponseFromStore(created))
	})
}

func (h *Handler) Rosters(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		response.WriteJSON(w, http.StatusOK, dto.PersonRostersResponse{Rosters: dto.PersonRosterRefsFromStore(mustPerson(h.store.ListPersonRosters(r.Context(), r.PathValue("id"))))})
	})
}

func (h *Handler) Risk(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		response.WriteJSON(w, http.StatusOK, mustPerson(h.store.GetPersonRiskProfile(r.Context(), r.PathValue("id"))))
	})
}

func (h *Handler) Submissions(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		page, pageSize := shared.PageParams(r)
		rows, total, err := h.store.ListPersonFormSubmissions(r.Context(), r.PathValue("id"), page, pageSize)
		checkPerson(err, "person.query_failed")
		items := make([]dto.PersonFormSubmissionItem, 0, len(rows))
		for _, row := range rows {
			fields := tracking.FormFieldsFromMetadata(row.MetadataJSON)
			if fields == nil {
				fields = map[string]string{}
			}
			pagePath := row.PagePath
			if pagePath == "" && row.MetadataJSON != "" {
				var meta map[string]any
				if json.Unmarshal([]byte(row.MetadataJSON), &meta) == nil {
					if p, ok := meta["path"].(string); ok {
						pagePath = strings.TrimSpace(p)
					}
				}
			}
			loc := h.geoip.Lookup(row.IP)
			items = append(items, dto.PersonFormSubmissionItem{
				EventID: row.EventID, CampaignID: row.CampaignID, CampaignName: row.CampaignName,
				CampaignStatus: row.CampaignStatus, TargetID: row.TargetID, Email: row.Email,
				PagePath: pagePath, PageTitle: row.PageTitle, SubmittedAt: response.CSVTime(row.CreatedAt),
				IP: row.IP, Country: loc.Country, Province: loc.Province, City: loc.City,
				District: loc.District, ISP: loc.ISP, Location: loc.Display, UserAgent: row.UserAgent, Fields: fields,
			})
		}
		response.WriteJSON(w, http.StatusOK, dto.PersonFormSubmissionsResponse{Submissions: items, Total: total, Page: page, PageSize: pageSize})
	})
}
