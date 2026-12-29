package dto

import (
	"context"
	"sort"
	"strings"

	"phishguard/internal/doctime"
	domainperson "phishguard/internal/domain/person"
	"phishguard/internal/store"
	"phishguard/pkg/contract"
	"phishguard/pkg/i18n"
	"phishguard/pkg/msg"
	"phishguard/pkg/validator"
)

type CreateOrgUnitRequest struct {
	ParentID string `json:"parent_id" mcp:"optional;desc=Parent org unit ID (omit or empty to create a root company)"`
	Kind     string `json:"kind" mcp:"optional;enum=company|department;desc=Node kind (defaults to company for root, department under a parent)"`
	Name     string `json:"name" mcp:"desc=Organization unit name"`
	Code     string `json:"code" mcp:"optional"`
	Industry string `json:"industry" mcp:"optional"`
	Notes    string `json:"notes" mcp:"optional"`
}

func (r CreateOrgUnitRequest) Validate(ctx context.Context) *validator.Validator {
	v := validator.NewCtx(ctx)
	valName(v, r.Name, 120)
	v.MaxLength("parent_id", r.ParentID, 128).MaxLength("code", r.Code, 64).MaxLength("industry", r.Industry, 120)
	v.OneOf("kind", r.Kind, "company", "department", "")
	return v
}

type UpdateOrgUnitRequest struct {
	Name     *string `json:"name"`
	Code     *string `json:"code"`
	Industry *string `json:"industry"`
	Notes    *string `json:"notes"`
}

func (r UpdateOrgUnitRequest) Validate(ctx context.Context) *validator.Validator {
	v := validator.NewCtx(ctx)
	valOptName(v, r.Name, 120)
	valOptMax(v, "code", r.Code, 64)
	valOptMax(v, "industry", r.Industry, 120)
	return v
}

type MoveOrgUnitRequest struct {
	ParentID *string `json:"parent_id"`
}

func (r MoveOrgUnitRequest) Validate(ctx context.Context) *validator.Validator {
	v := validator.NewCtx(ctx)
	if r.ParentID == nil {
		v.CustomKey("parent_id", "validator.parent_id_required", nil)
	} else {
		v.MaxLength("parent_id", *r.ParentID, 128)
	}
	return v
}

type OrgUnitResponse struct {
	ID          string          `json:"id"`
	ParentID    string          `json:"parent_id"`
	Kind        string          `json:"kind"`
	Name        string          `json:"name"`
	Path        string          `json:"path"`
	NamePath    string          `json:"name_path"`
	Depth       int             `json:"depth"`
	Code        string          `json:"code"`
	Industry    string          `json:"industry"`
	Notes       string          `json:"notes"`
	ChildCount  int             `json:"child_count"`
	MemberCount int             `json:"member_count"`
	CreatedAt   doctime.Instant `json:"created_at"`
	UpdatedAt   doctime.Instant `json:"updated_at"`
}

func OrgUnitResponseFromStore(u store.OrgUnit) OrgUnitResponse {
	return OrgUnitResponse{
		ID: u.ID, ParentID: u.ParentID, Kind: u.Kind, Name: u.Name, Path: u.Path, NamePath: u.NamePath,
		Depth: u.Depth, Code: u.Code, Industry: u.Industry, Notes: u.Notes, ChildCount: u.ChildCount,
		MemberCount: u.MemberCount, CreatedAt: u.CreatedAt, UpdatedAt: u.UpdatedAt,
	}
}

func OrgUnitResponsesFromStore(units []store.OrgUnit) []OrgUnitResponse {
	return mapSlice(units, OrgUnitResponseFromStore)
}

type MembershipResponse struct {
	ID              string          `json:"id"`
	PersonID        string          `json:"person_id"`
	PersonName      string          `json:"person_name,omitempty"`
	PrimaryAddress  string          `json:"primary_address,omitempty"`
	OrgUnitID       string          `json:"org_unit_id"`
	UnitName        string          `json:"unit_name,omitempty"`
	UnitPath        string          `json:"unit_path,omitempty"`
	Title           string          `json:"title"`
	Tags            []string        `json:"tags"`
	Source          string          `json:"source"`
	RosterVersionID string          `json:"roster_version_id"`
	ValidFrom       doctime.Instant `json:"valid_from"`
	ValidTo         doctime.Instant `json:"valid_to"`
	Active          bool            `json:"active"`
	IsPrimary       bool            `json:"is_primary"`
	CreatedAt       doctime.Instant `json:"created_at"`
}

func MembershipResponseFromStore(m store.Membership) MembershipResponse {
	return MembershipResponse{
		ID: m.ID, PersonID: m.PersonID, PersonName: m.PersonName, PrimaryAddress: m.PrimaryAddr,
		OrgUnitID: m.OrgUnitID, UnitName: m.UnitName, UnitPath: m.UnitPath, Title: m.Title, Tags: splitCSVTags(m.Tags),
		Source: m.Source, RosterVersionID: m.RosterVersionID, ValidFrom: m.ValidFrom, ValidTo: m.ValidTo,
		Active: m.Active(), CreatedAt: m.CreatedAt, IsPrimary: m.IsPrimary,
	}
}

func MembershipResponsesFromStore(rows []store.Membership) []MembershipResponse {
	return mapSlice(rows, MembershipResponseFromStore)
}

type AssignMembershipRequest struct {
	PersonID  string   `json:"person_id" mcp:"desc=Person ID to place"`
	OrgUnitID string   `json:"org_unit_id" mcp:"optional;desc=Optional when already specified in URL path (org_unit_memberships_assign)"`
	Title     string   `json:"title" mcp:"optional"`
	Tags      []string `json:"tags" mcp:"optional"`
	ValidFrom *int64   `json:"valid_from" mcp:"optional;desc=Placement start timestamp in UTC milliseconds (omit = now)"`
	ValidTo   *int64   `json:"valid_to" mcp:"optional;desc=Placement end timestamp in UTC milliseconds (omit = still active)"`
	IsPrimary bool     `json:"is_primary" mcp:"optional;desc=Mark this placement as the person's primary unit (default false)"`
}

func (r AssignMembershipRequest) Validate(ctx context.Context) *validator.Validator {
	v := validator.NewCtx(ctx)
	v.Required("person_id", r.PersonID).MaxLength("person_id", r.PersonID, 128)
	if r.OrgUnitID != "" {
		v.MaxLength("org_unit_id", r.OrgUnitID, 128)
	}
	v.MaxLength("title", r.Title, 120).MaxLength("tags", strings.Join(r.Tags, ","), 480)
	v.NoSeparatorInItem("tags", r.Tags)
	var vfOK, vtOK bool
	if r.ValidFrom != nil {
		_, vfOK = doctime.FromMillis(*r.ValidFrom)
		if !vfOK {
			v.CustomKey("valid_from", "org.membership_window_invalid", nil)
		}
	}
	if r.ValidTo != nil {
		_, vtOK = doctime.FromMillis(*r.ValidTo)
		if !vtOK {
			v.CustomKey("valid_to", "org.membership_window_invalid", nil)
		}
	}
	if r.ValidFrom != nil && r.ValidTo != nil && vfOK && vtOK && *r.ValidTo < *r.ValidFrom {
		v.CustomKey("valid_to", "org.membership_window_invalid", nil)
	}
	return v
}

func (r AssignMembershipRequest) ToMembership(personID, orgUnitID string) (store.Membership, bool) {
	m := store.Membership{
		PersonID: personID, OrgUnitID: orgUnitID, Title: r.Title, Tags: strings.Join(r.Tags, ","), Source: "manual", IsPrimary: r.IsPrimary,
	}
	if r.ValidFrom != nil {
		vf, ok := doctime.FromMillis(*r.ValidFrom)
		if !ok {
			return store.Membership{}, false
		}
		m.ValidFrom = vf
	}
	if r.ValidTo != nil {
		vt, ok := doctime.FromMillis(*r.ValidTo)
		if !ok {
			return store.Membership{}, false
		}
		m.ValidTo = vt
	}
	return m, true
}

func splitCSVTags(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return []string{}
	}
	out, seen := []string{}, map[string]struct{}{}
	for _, part := range strings.Split(raw, ",") {
		if tag := strings.TrimSpace(part); tag != "" {
			if _, dup := seen[tag]; !dup {
				seen[tag] = struct{}{}
				out = append(out, tag)
			}
		}
	}
	return out
}

type AddressRequest struct {
	Address   string `json:"address"`
	Kind      string `json:"kind" mcp:"optional;enum=work|personal|other;desc=Mailbox kind (default work)"`
	IsPrimary bool   `json:"is_primary" mcp:"optional"`
}

type CreatePersonRequest struct {
	DisplayName string           `json:"display_name" mcp:"optional"`
	Status      string           `json:"status" mcp:"optional;enum=active|disabled;desc=Person status (default active)"`
	Notes       string           `json:"notes" mcp:"optional"`
	Addresses   []AddressRequest `json:"addresses" mcp:"optional;desc=Full mailbox list (alternative to shorthand email)"`
	Email       string           `json:"email" mcp:"optional;desc=Shorthand primary email address"`
	AddressKind string           `json:"address_kind" mcp:"optional;enum=work|personal|other;desc=Kind for shorthand email (default work)"`
	OrgUnitID   string           `json:"org_unit_id" mcp:"optional;desc=Optional existing org unit ID; automatically creates an active org membership placement for this person"`
	OrgPath     string           `json:"org_path" mcp:"optional;desc=Optional slash-separated org path (e.g. Company/Finance); auto-creates missing nodes and assigns an active membership"`
	Title       string           `json:"title" mcp:"optional;desc=Job title recorded on the auto-created org membership"`
	Tags        []string         `json:"tags" mcp:"optional;desc=Tags recorded on the auto-created org membership"`
}

func validateAddressRequests(ctx context.Context, v *validator.Validator, addrs []AddressRequest) {
	for _, a := range addrs {
		if strings.TrimSpace(a.Address) == "" {
			valErr(ctx, v, "addresses", "person.address_empty")
			return
		}
		v.Email("addresses", a.Address)
		v.OneOf("addresses", a.Kind, "work", "personal", "other", "")
	}
}

func (r CreatePersonRequest) Validate(ctx context.Context) *validator.Validator {
	v := validator.NewCtx(ctx)
	v.MaxLength("display_name", r.DisplayName, 120).MaxLength("notes", r.Notes, 480)
	v.OneOf("status", r.Status, "active", "disabled", "").OneOf("address_kind", r.AddressKind, "work", "personal", "other", "")
	v.MaxLength("org_unit_id", r.OrgUnitID, 128).MaxLength("org_path", r.OrgPath, 480).MaxLength("title", r.Title, 120)
	if op := strings.TrimSpace(r.OrgPath); op != "" {
		for _, seg := range strings.Split(strings.ReplaceAll(op, "\\", "/"), "/") {
			if s := strings.TrimSpace(seg); s != "" {
				v.MaxLength("org_path", s, 120)
			}
		}
	}
	v.MaxLength("tags", strings.Join(r.Tags, ","), 480).NoSeparatorInItem("tags", r.Tags)
	if len(r.Addresses) == 0 && strings.TrimSpace(r.Email) == "" {
		valErr(ctx, v, "addresses", "person.address_required")
		return v
	}
	v.Email("email", r.Email)
	validateAddressRequests(ctx, v, r.Addresses)
	return v
}

func (r CreatePersonRequest) ResolvedAddresses() []store.PersonAddress {
	out := mapSlice(r.Addresses, func(a AddressRequest) store.PersonAddress {
		return store.PersonAddress{Address: a.Address, Kind: a.Kind, IsPrimary: a.IsPrimary}
	})
	if len(out) == 0 && strings.TrimSpace(r.Email) != "" {
		out = append(out, store.PersonAddress{Address: r.Email, Kind: r.AddressKind, IsPrimary: true})
	}
	return out
}

// ResolvedImportAddresses preserves explicit is_primary flags from structured JSON
// addresses, while leaving single-email (CSV or flat email field) imports non-primary
// so re-importing an existing person via an alias does not hijack their primary email.
func (r CreatePersonRequest) ResolvedImportAddresses() []store.PersonAddress {
	out := mapSlice(r.Addresses, func(a AddressRequest) store.PersonAddress {
		return store.PersonAddress{Address: a.Address, Kind: a.Kind, IsPrimary: a.IsPrimary}
	})
	if len(out) == 0 && strings.TrimSpace(r.Email) != "" {
		out = append(out, store.PersonAddress{Address: r.Email, Kind: r.AddressKind, IsPrimary: false})
	}
	return out
}

type UpdatePersonRequest struct {
	DisplayName *string           `json:"display_name"`
	Status      *string           `json:"status"`
	Notes       *string           `json:"notes"`
	Addresses   *[]AddressRequest `json:"addresses"`
}

func (r UpdatePersonRequest) Validate(ctx context.Context) *validator.Validator {
	v := validator.NewCtx(ctx)
	valOptMax(v, "display_name", r.DisplayName, 120)
	valOptOneOf(v, "status", r.Status, "active", "disabled")
	if r.Addresses != nil {
		if len(*r.Addresses) == 0 {
			valErr(ctx, v, "addresses", "person.address_required")
			return v
		}
		validateAddressRequests(ctx, v, *r.Addresses)
	}
	return v
}

func (r UpdatePersonRequest) ApplyTo(p *store.Person) {
	setTrim(&p.DisplayName, r.DisplayName)
	setTrim(&p.Status, r.Status)
	setTrim(&p.Notes, r.Notes)
	if r.Addresses != nil {
		p.Addresses = mapSlice(*r.Addresses, func(a AddressRequest) store.PersonAddress {
			return store.PersonAddress{Address: a.Address, Kind: a.Kind, IsPrimary: a.IsPrimary}
		})
	}
}

type ImportPeopleRequest struct {
	People        []CreatePersonRequest `json:"people" mcp:"desc=Array of person rows to upsert (1..10000)"`
	RosterName    string                `json:"roster_name" mcp:"optional;desc=Optional roster name to record this import as a new version (empty skips roster creation)"`
	RosterID      string                `json:"roster_id" mcp:"optional;desc=Optional existing roster ID to append the new version to"`
	Note          string                `json:"note" mcp:"optional"`
	PlacementMode string                `json:"placement_mode" mcp:"optional;enum=move|add;desc=How org placement updates existing memberships: move (default, closes prior) or add (keeps concurrent)"`
}

func (r ImportPeopleRequest) Validate(ctx context.Context) *validator.Validator {
	v := validator.NewCtx(ctx)
	v.MaxLength("roster_name", r.RosterName, 120).MaxLength("roster_id", r.RosterID, 128).MaxLength("note", r.Note, 480)
	v.OneOf("placement_mode", r.PlacementMode, domainperson.ImportModeMove, domainperson.ImportModeAdd, "")
	if len(r.People) == 0 {
		valErr(ctx, v, "people", "person.import_empty")
		return v
	}
	if len(r.People) > 10000 {
		valErr(ctx, v, "people", "person.import_limit")
		return v
	}
	for i, p := range r.People {
		if errs := p.Validate(ctx).Errors(); len(errs) > 0 {
			line, rowErr := i+1, FirstValidationError(ctx, errs)
			v.Custom("people", func() string {
				return i18n.RenderCtx(ctx, msg.M(contract.ErrorImportRow, msg.Params{"line": line})) + rowErr
			})
			break
		}
	}
	return v
}

type (
	AddressResponse struct {
		ID        string          `json:"id"`
		Address   string          `json:"address"`
		Kind      string          `json:"kind"`
		IsPrimary bool            `json:"is_primary"`
		CreatedAt doctime.Instant `json:"created_at"`
		UpdatedAt doctime.Instant `json:"updated_at"`
	}
	PersonResponse struct {
		ID             string            `json:"id"`
		DisplayName    string            `json:"display_name"`
		Status         string            `json:"status"`
		Notes          string            `json:"notes"`
		Addresses      []AddressResponse `json:"addresses"`
		AddressCount   int               `json:"address_count"`
		PlacementCount int               `json:"placement_count"`
		PrimaryAddress string            `json:"primary_address"`
		OrgUnitID      string            `json:"org_unit_id"`
		OrgPath        string            `json:"org_path"`
		Tags           []string          `json:"tags"`
		CreatedAt      doctime.Instant   `json:"created_at"`
		UpdatedAt      doctime.Instant   `json:"updated_at"`
	}
	ImportPeopleResponse struct {
		Created          int    `json:"created"`
		Updated          int    `json:"updated"`
		Unplaced         int    `json:"unplaced"`
		RosterID         string `json:"roster_id"`
		VersionID        string `json:"version_id"`
		VersionNo        int    `json:"version_no"`
		MemberCount      int    `json:"member_count"`
		ClosedPlacements int    `json:"closed_placements"`
	}
)

func PersonResponseFromStore(p store.Person) PersonResponse {
	tags := p.Tags
	if tags == nil {
		tags = []string{}
	}
	return PersonResponse{
		ID: p.ID, DisplayName: p.DisplayName, Status: p.Status, Notes: p.Notes,
		Addresses: mapSlice(p.Addresses, func(a store.PersonAddress) AddressResponse {
			return AddressResponse{ID: a.ID, Address: a.Address, Kind: a.Kind, IsPrimary: a.IsPrimary, CreatedAt: a.CreatedAt, UpdatedAt: a.UpdatedAt}
		}),
		AddressCount: p.AddressCount, PlacementCount: p.PlacementCount, PrimaryAddress: p.PrimaryAddress,
		OrgUnitID: p.OrgUnitID, OrgPath: p.OrgPath, Tags: tags, CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt,
	}
}

func PersonResponsesFromStore(list []store.Person) []PersonResponse {
	return mapSlice(list, PersonResponseFromStore)
}

func FirstValidationError(ctx context.Context, errs map[string][]string) string {
	fields := make([]string, 0, len(errs))
	for field := range errs {
		fields = append(fields, field)
	}
	sort.Strings(fields)
	for _, field := range fields {
		if len(errs[field]) > 0 {
			return errs[field][0]
		}
	}
	return i18n.T(ctx, "error.validation")
}

type CreateRosterRequest struct {
	Name      string `json:"name" mcp:"desc=Roster display name"`
	Notes     string `json:"notes" mcp:"optional"`
	OrgUnitID string `json:"org_unit_id" mcp:"optional;desc=Optional owning organization unit ID"`
}

func (r CreateRosterRequest) Validate(ctx context.Context) *validator.Validator {
	v := validator.NewCtx(ctx)
	valName(v, r.Name, 120)
	v.MaxLength("notes", r.Notes, 480).MaxLength("org_unit_id", r.OrgUnitID, 128)
	return v
}

type UpdateRosterRequest struct {
	Name      *string `json:"name"`
	Notes     *string `json:"notes"`
	OrgUnitID *string `json:"org_unit_id"`
}

func (r UpdateRosterRequest) Validate(ctx context.Context) *validator.Validator {
	v := validator.NewCtx(ctx)
	valOptName(v, r.Name, 120)
	valOptMax(v, "notes", r.Notes, 480)
	valOptMax(v, "org_unit_id", r.OrgUnitID, 128)
	return v
}

type RosterMemberRequest struct {
	PersonID  string `json:"person_id" mcp:"desc=Person ID"`
	AddressID string `json:"address_id" mcp:"optional;desc=Specific mailbox ID (omit to use the person's primary mailbox)"`
}

type CreateRosterVersionRequest struct {
	Note      string                `json:"note" mcp:"optional;desc=Optional version note"`
	PersonIDs []string              `json:"person_ids" mcp:"optional;desc=Person IDs to include (provide person_ids and/or members)"`
	Members   []RosterMemberRequest `json:"members" mcp:"optional;desc=Explicit person+address pairs (provide person_ids and/or members)"`
}

func (r CreateRosterVersionRequest) Validate(ctx context.Context) *validator.Validator {
	v := validator.NewCtx(ctx)
	v.MaxLength("note", r.Note, 480)
	if len(r.PersonIDs) == 0 && len(r.Members) == 0 {
		valErr(ctx, v, "person_ids", "roster.version_member_required")
	} else if len(r.PersonIDs)+len(r.Members) > maxEnrollAddresses {
		valErr(ctx, v, "person_ids", "roster.snapshot_limit")
	}
	return v
}

func (r CreateRosterVersionRequest) ResolvedMembers() []store.RosterMember {
	out := make([]store.RosterMember, 0, len(r.PersonIDs)+len(r.Members))
	for _, id := range r.PersonIDs {
		if pid := strings.TrimSpace(id); pid != "" {
			out = append(out, store.RosterMember{PersonID: pid})
		}
	}
	for _, m := range r.Members {
		if pid := strings.TrimSpace(m.PersonID); pid != "" {
			out = append(out, store.RosterMember{PersonID: pid, AddressID: strings.TrimSpace(m.AddressID)})
		}
	}
	return out
}

type AddRosterMembersRequest struct {
	PersonIDs []string              `json:"person_ids" mcp:"optional;desc=Person IDs to add (provide person_ids and/or members)"`
	Members   []RosterMemberRequest `json:"members" mcp:"optional;desc=Explicit person+address pairs (provide person_ids and/or members)"`
}

func (r AddRosterMembersRequest) Validate(ctx context.Context) *validator.Validator {
	v := validator.NewCtx(ctx)
	n := len(r.PersonIDs) + len(r.Members)
	v.RequiredSlice("person_ids", n)
	if n > maxEnrollAddresses {
		valErr(ctx, v, "person_ids", "roster.add_limit")
	}
	return v
}

func (r AddRosterMembersRequest) ResolvedMembers() []store.RosterMember {
	return CreateRosterVersionRequest{PersonIDs: r.PersonIDs, Members: r.Members}.ResolvedMembers()
}

type (
	RosterResponse struct {
		ID              string          `json:"id"`
		OrgUnitID       string          `json:"org_unit_id"`
		OrgUnitName     string          `json:"org_unit_name"`
		Name            string          `json:"name"`
		Notes           string          `json:"notes"`
		VersionCount    int             `json:"version_count"`
		LatestVersionNo int             `json:"latest_version_no"`
		CreatedAt       doctime.Instant `json:"created_at"`
		UpdatedAt       doctime.Instant `json:"updated_at"`
	}
	RosterVersionResponse struct {
		ID          string          `json:"id"`
		RosterID    string          `json:"roster_id"`
		RosterName  string          `json:"roster_name"`
		VersionNo   int             `json:"version_no"`
		Status      string          `json:"status"`
		Note        string          `json:"note"`
		MemberCount int             `json:"member_count"`
		UsageCount  int             `json:"usage_count"`
		Editable    bool            `json:"editable"`
		CreatedAt   doctime.Instant `json:"created_at"`
	}
	RosterVersionUsageCampaign struct {
		CampaignID   string `json:"campaign_id"`
		CampaignName string `json:"campaign_name"`
		Status       string `json:"status"`
		TargetCount  int    `json:"target_count"`
	}
	RosterVersionUsageResponse struct {
		Version   RosterVersionResponse        `json:"version"`
		Campaigns []RosterVersionUsageCampaign `json:"campaigns"`
	}
	RosterMemberResponse struct {
		PersonID    string `json:"person_id"`
		AddressID   string `json:"address_id"`
		Address     string `json:"address"`
		DisplayName string `json:"display_name"`
		Status      string `json:"status"`
	}
	RosterVersionDetail struct {
		Version RosterVersionResponse  `json:"version"`
		Members []RosterMemberResponse `json:"members"`
	}
	RosterDiffResponse struct {
		From    RosterVersionResponse  `json:"from"`
		To      RosterVersionResponse  `json:"to"`
		Added   []RosterMemberResponse `json:"added"`
		Removed []RosterMemberResponse `json:"removed"`
	}
	PersonRosterRefResponse struct {
		RosterID        string          `json:"roster_id"`
		RosterName      string          `json:"roster_name"`
		LatestVersionID string          `json:"latest_version_id"`
		LatestVersionNo int             `json:"latest_version_no"`
		VersionCount    int             `json:"version_count"`
		LastAddedAt     doctime.Instant `json:"last_added_at"`
	}
)

func RosterResponseFromStore(r store.Roster) RosterResponse {
	return RosterResponse{
		ID: r.ID, OrgUnitID: r.OrgUnitID, OrgUnitName: r.OrgUnitName, Name: r.Name, Notes: r.Notes,
		VersionCount: r.VersionCount, LatestVersionNo: r.LatestVersionNo, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
	}
}

func RosterResponsesFromStore(list []store.Roster) []RosterResponse {
	return mapSlice(list, RosterResponseFromStore)
}

func RosterVersionResponseFromStore(v store.RosterVersion) RosterVersionResponse {
	return RosterVersionResponse{
		ID: v.ID, RosterID: v.RosterID, RosterName: v.RosterName, VersionNo: v.VersionNo, Status: v.Status,
		Note: v.Note, MemberCount: v.MemberCount, UsageCount: v.UsageCount, Editable: v.Editable(), CreatedAt: v.CreatedAt,
	}
}

func RosterVersionResponsesFromStore(list []store.RosterVersion) []RosterVersionResponse {
	return mapSlice(list, RosterVersionResponseFromStore)
}

func RosterVersionUsageResponseFromStore(version store.RosterVersion, usages []store.RosterVersionUsage) RosterVersionUsageResponse {
	return RosterVersionUsageResponse{
		Version: RosterVersionResponseFromStore(version),
		Campaigns: mapSlice(usages, func(u store.RosterVersionUsage) RosterVersionUsageCampaign {
			return RosterVersionUsageCampaign{CampaignID: u.CampaignID, CampaignName: u.CampaignName, Status: u.Status, TargetCount: u.TargetCount}
		}),
	}
}

func RosterMemberResponseFromStore(m store.RosterMember) RosterMemberResponse {
	return RosterMemberResponse{PersonID: m.PersonID, AddressID: m.AddressID, Address: m.Address, DisplayName: m.DisplayName, Status: m.Status}
}

func RosterMemberResponsesFromStore(list []store.RosterMember) []RosterMemberResponse {
	return mapSlice(list, RosterMemberResponseFromStore)
}

func PersonRosterRefsFromStore(refs []store.PersonRosterRef) []PersonRosterRefResponse {
	return mapSlice(refs, func(ref store.PersonRosterRef) PersonRosterRefResponse {
		return PersonRosterRefResponse{
			RosterID: ref.RosterID, RosterName: ref.RosterName, LatestVersionID: ref.LatestVersionID,
			LatestVersionNo: ref.LatestVersionNo, VersionCount: ref.VersionCount, LastAddedAt: ref.LastAddedAt,
		}
	})
}
