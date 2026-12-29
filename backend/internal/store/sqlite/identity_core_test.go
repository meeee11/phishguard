package sqlite

import (
	"context"
	"errors"
	"testing"
	"time"

	"phishguard/internal/doctime"
	domainorg "phishguard/internal/domain/org"
	domainperson "phishguard/internal/domain/person"
)

func TestOrgTreeCRUDMoveCycleAndDeleteGuards(t *testing.T) {
	ctx, st := context.Background(), openTestStore(t)

	acme, err := st.CreateUnit(ctx, OrgUnit{Kind: domainorg.KindCompany, Name: "ACME"})
	mustOK(t, err)
	fin, err := st.CreateUnit(ctx, OrgUnit{Kind: domainorg.KindDepartment, Name: "Finance", ParentID: acme.ID})
	mustOK(t, err)
	sub, err := st.CreateUnit(ctx, OrgUnit{Kind: domainorg.KindDepartment, Name: "AP", ParentID: fin.ID})
	mustOK(t, err)
	eng, err := st.CreateUnit(ctx, OrgUnit{Kind: domainorg.KindDepartment, Name: "Eng", ParentID: acme.ID})
	mustOK(t, err)

	// Duplicate sibling & invalid kind refused.
	if _, err := st.CreateUnit(ctx, OrgUnit{Kind: domainorg.KindDepartment, Name: "Finance", ParentID: acme.ID}); !errors.Is(err, ErrOrgUnitExists) {
		t.Fatalf("dup unit err = %v, want ErrOrgUnitExists", err)
	}
	if _, err := st.CreateUnit(ctx, OrgUnit{Kind: domainorg.KindCompany, Name: "NestedCo", ParentID: acme.ID}); !errors.Is(err, ErrOrgUnitKind) {
		t.Fatalf("nested company err = %v, want ErrOrgUnitKind", err)
	}
	// Cycle refused on move; valid move rewrites subtree path.
	if _, err := st.MoveUnit(ctx, fin.ID, sub.ID); !errors.Is(err, ErrOrgUnitCycle) {
		t.Fatalf("cycle move err = %v, want ErrOrgUnitCycle", err)
	}
	moved, err := st.MoveUnit(ctx, fin.ID, eng.ID)
	mustOK(t, err)
	subAfter, err := st.GetUnit(ctx, sub.ID)
	mustOK(t, err)
	if moved.ParentID != eng.ID || subAfter.Depth != 3 || subAfter.NamePath != "ACME / Eng / Finance / AP" {
		t.Fatalf("moved subtree mismatch: moved=%+v sub=%+v", moved, subAfter)
	}

	// Delete guards: children -> ErrOrgUnitInUse; active membership -> ErrOrgUnitInUse; ended -> ErrOrgUnitHasHistory unless purgeHistory.
	if err := st.DeleteUnit(ctx, fin.ID, true); !errors.Is(err, ErrOrgUnitInUse) {
		t.Fatalf("delete parent with child err = %v", err)
	}
	p, err := st.CreatePerson(ctx, Person{DisplayName: "Alice", Addresses: []PersonAddress{{Address: "alice@acme.test", IsPrimary: true}}})
	mustOK(t, err)
	m, err := st.AssignMembership(ctx, Membership{PersonID: p.ID, OrgUnitID: sub.ID, Tags: "vip"})
	mustOK(t, err)
	if err := st.DeleteUnit(ctx, sub.ID, true); !errors.Is(err, ErrOrgUnitInUse) {
		t.Fatalf("delete active member unit err = %v", err)
	}
	mustOK(t, st.EndMembership(ctx, m.ID))
	imp, err := st.GetOrgUnitDeletionImpact(ctx, sub.ID)
	mustOK(t, err)
	if imp.EndedMemberships != 1 || imp.ActiveMemberships != 0 {
		t.Fatalf("impact = %+v", imp)
	}
	if err := st.DeleteUnit(ctx, sub.ID, false); !errors.Is(err, ErrOrgUnitHasHistory) {
		t.Fatalf("delete unit with history err = %v", err)
	}
	mustOK(t, st.DeleteUnit(ctx, sub.ID, true))
}

func TestPersonAddressUniquenessImportReclaimAndMemberships(t *testing.T) {
	ctx, st := context.Background(), openTestStore(t)

	if _, err := st.CreatePerson(ctx, Person{DisplayName: "NoMail"}); !errors.Is(err, ErrNoAddress) {
		t.Fatalf("no address err = %v", err)
	}
	if _, err := st.CreatePerson(ctx, Person{DisplayName: "BadMail", Addresses: []PersonAddress{{Address: "not-an-email"}}}); !errors.Is(err, ErrInvalidAddress) {
		t.Fatalf("bad address err = %v", err)
	}
	if _, err := st.CreatePerson(ctx, Person{
		DisplayName: "TwoPrimary",
		Addresses:   []PersonAddress{{Address: "a@x.test", IsPrimary: true}, {Address: "b@x.test", IsPrimary: true}},
	}); !errors.Is(err, ErrMultiplePrimaryAddresses) {
		t.Fatalf("two primaries err = %v", err)
	}

	alice, err := st.CreatePerson(ctx, Person{
		DisplayName: "Alice",
		Addresses:   []PersonAddress{{Address: "Alice <ALICE@corp.test>", IsPrimary: true}, {Address: "alice2@corp.test"}},
	})
	mustOK(t, err)
	if alice.PrimaryAddress != "alice@corp.test" || len(alice.Addresses) != 2 {
		t.Fatalf("normalized person = %+v", alice)
	}
	if _, err := st.CreatePerson(ctx, Person{DisplayName: "Dup", Addresses: []PersonAddress{{Address: "ALICE@CORP.TEST"}}}); !errors.Is(err, ErrPersonExists) {
		t.Fatalf("duplicate address err = %v, want ErrPersonExists", err)
	}

	// Membership window validation, overlap refusal, primary promotion, and as-of queries.
	unitID, err := st.ResolveOrgPath(ctx, "ACME/Security")
	mustOK(t, err)
	unit2ID, err := st.ResolveOrgPath(ctx, "ACME/Ops")
	mustOK(t, err)
	t0 := doctime.New(time.Now().Add(-2 * time.Hour))
	t1 := doctime.New(time.Now().Add(-1 * time.Hour))
	if _, err := st.AssignMembership(ctx, Membership{PersonID: alice.ID, OrgUnitID: unitID, ValidFrom: t1, ValidTo: t0}); !errors.Is(err, ErrMembershipWindowInvalid) {
		t.Fatalf("backwards window err = %v", err)
	}
	m1, err := st.AssignMembership(ctx, Membership{PersonID: alice.ID, OrgUnitID: unitID, ValidFrom: t0, Tags: "sec, blue"})
	mustOK(t, err)
	if _, err := st.AssignMembership(ctx, Membership{PersonID: alice.ID, OrgUnitID: unitID}); !errors.Is(err, ErrMembershipExists) {
		t.Fatalf("duplicate open membership err = %v", err)
	}
	m2, err := st.AssignMembership(ctx, Membership{PersonID: alice.ID, OrgUnitID: unit2ID, ValidFrom: t0, Tags: "ops"})
	mustOK(t, err)
	promoted, err := st.PromoteMembership(ctx, unit2ID, m2.ID)
	mustOK(t, err)
	if !promoted.IsPrimary {
		t.Fatalf("PromoteMembership did not set primary: %+v", promoted)
	}
	gotAlice, err := st.GetPerson(ctx, alice.ID)
	mustOK(t, err)
	if gotAlice.OrgUnitID != unit2ID || gotAlice.PlacementCount != 2 {
		t.Fatalf("promoted primary unit not reflected: %+v", gotAlice)
	}
	mustOK(t, st.EndMembership(ctx, m1.ID))
	if _, err := st.PromoteMembership(ctx, unitID, m1.ID); !errors.Is(err, ErrMembershipEnded) {
		t.Fatalf("promote ended err = %v, want ErrMembershipEnded", err)
	}

	// Orphan target reclamation on ImportPersons + roster version creation.
	camp, err := st.CreateCampaign(ctx, Campaign{Name: "orphan drill"})
	mustOK(t, err)
	_, err = st.AddTargets(ctx, camp.ID, []string{"bob@corp.test"})
	mustOK(t, err)
	impRes, err := st.ImportPersons(ctx, []PersonImportRow{
		{DisplayName: "Bob", Addresses: []PersonAddress{{Address: "bob@corp.test", IsPrimary: true}}, OrgUnitID: unitID, Tags: "imp"},
		{DisplayName: "Alice Updated", Addresses: []PersonAddress{{Address: "alice@corp.test", IsPrimary: true}}, OrgUnitID: unitID},
	}, "", "Q1 Import", "initial", domainorg.SourceImport, domainperson.ImportModeMove)
	mustOK(t, err)
	if impRes.Created != 1 || impRes.Updated != 1 || impRes.MemberCount != 2 || impRes.ClosedPlacements != 1 {
		t.Fatalf("ImportPersons = %+v", impRes)
	}
	targets, _, err := st.ListTargets(ctx, camp.ID, 0, 0)
	mustOK(t, err)
	if len(targets) != 1 || targets[0].PersonID == "" {
		t.Fatalf("orphan target not reclaimed: %+v", targets)
	}

	// Regression: ImportPersons resolves existing person across ANY address in row (not only addresses[0])
	// and rejects rows whose addresses span two different existing people.
	impMulti, err := st.ImportPersons(ctx, []PersonImportRow{
		{
			DisplayName: "Alice Alias",
			Addresses: []PersonAddress{
				{Address: "alice-new-alias@corp.test", IsPrimary: true},
				{Address: "alice@corp.test"},
			},
			OrgUnitID: unitID,
		},
	}, "", "Q1 Alias Merge", "", domainorg.SourceImport, domainperson.ImportModeMove)
	mustOK(t, err)
	if impMulti.Created != 0 || impMulti.Updated != 1 {
		t.Fatalf("multi-address existing match = %+v, want Created=0 Updated=1", impMulti)
	}
	if _, err := st.ImportPersons(ctx, []PersonImportRow{
		{
			DisplayName: "Conflict",
			Addresses: []PersonAddress{
				{Address: "alice@corp.test", IsPrimary: true},
				{Address: "bob@corp.test"},
			},
			OrgUnitID: unitID,
		},
	}, "", "Q1 Conflict", "", domainorg.SourceImport, domainperson.ImportModeMove); !errors.Is(err, ErrPersonExists) {
		t.Fatalf("cross-person address conflict err = %v, want ErrPersonExists", err)
	}
}

func TestRosterVersioningFreezeInUseGuardAndDiff(t *testing.T) {
	ctx, st := context.Background(), openTestStore(t)

	alice, err := st.CreatePerson(ctx, Person{DisplayName: "Alice", Addresses: []PersonAddress{{Address: "alice@r.test", IsPrimary: true}}})
	mustOK(t, err)
	bob, err := st.CreatePerson(ctx, Person{DisplayName: "Bob", Addresses: []PersonAddress{{Address: "bob@r.test", IsPrimary: true}}})
	mustOK(t, err)
	roster, err := st.CreateRoster(ctx, Roster{Name: "Core List"})
	mustOK(t, err)
	if _, err := st.CreateRoster(ctx, Roster{Name: "Core List"}); !errors.Is(err, ErrRosterNameExists) {
		t.Fatalf("dup roster name err = %v", err)
	}

	// Pinned address owned by another person refused.
	if _, err := st.CreateRosterVersion(ctx, roster.ID, "bad", []RosterMember{{PersonID: alice.ID, AddressID: bob.Addresses[0].ID}}); !errors.Is(err, ErrAddressNotOwned) {
		t.Fatalf("foreign pinned addr err = %v", err)
	}
	v1, err := st.CreateRosterVersion(ctx, roster.ID, "v1", []RosterMember{{PersonID: alice.ID}})
	mustOK(t, err)
	v1, err = st.PublishRosterVersion(ctx, v1.ID)
	mustOK(t, err)

	// Published version is frozen, blocks deleting version, roster, and member person.
	if _, err := st.AddRosterMembers(ctx, v1.ID, []RosterMember{{PersonID: bob.ID}}); !errors.Is(err, ErrRosterVersionFrozen) {
		t.Fatalf("add to published err = %v", err)
	}
	if err := st.RemoveRosterMember(ctx, v1.ID, alice.ID); !errors.Is(err, ErrRosterVersionFrozen) {
		t.Fatalf("remove from published err = %v", err)
	}
	if err := st.DeleteRosterVersion(ctx, v1.ID); !errors.Is(err, ErrRosterVersionPublished) {
		t.Fatalf("delete published version err = %v", err)
	}
	if err := st.DeleteRoster(ctx, roster.ID); !errors.Is(err, ErrRosterHasPublishedVersion) {
		t.Fatalf("delete roster with published version err = %v", err)
	}
	if err := st.DeletePerson(ctx, alice.ID); !errors.Is(err, ErrPersonInPublishedRoster) {
		t.Fatalf("delete person in published roster err = %v", err)
	}

	// Diff between v1 and v2 + order guard.
	v2, err := st.CreateRosterVersion(ctx, roster.ID, "v2", []RosterMember{{PersonID: bob.ID}})
	mustOK(t, err)
	diff, err := st.DiffRosterVersions(ctx, v1.ID, v2.ID)
	mustOK(t, err)
	if len(diff.Added) != 1 || diff.Added[0].PersonID != bob.ID || len(diff.Removed) != 1 || diff.Removed[0].PersonID != alice.ID {
		t.Fatalf("diff = %+v", diff)
	}
	if _, err := st.DiffRosterVersions(ctx, v2.ID, v1.ID); !errors.Is(err, ErrRosterDiffOrder) {
		t.Fatalf("reversed diff err = %v", err)
	}

	// Enrolling campaign pins v2 (draft) so DeleteRosterVersion refuses ErrRosterVersionInUse.
	camp, err := st.CreateCampaign(ctx, Campaign{Name: "roster drill"})
	mustOK(t, err)
	added, skipped, err := st.AddTargetsFromRosterVersion(ctx, camp.ID, v2.ID)
	mustOK(t, err)
	if added != 1 || skipped != 0 {
		t.Fatalf("AddTargetsFromRosterVersion = %d/%d", added, skipped)
	}
	if err := st.DeleteRosterVersion(ctx, v2.ID); !errors.Is(err, ErrRosterVersionInUse) {
		t.Fatalf("delete in-use draft version err = %v", err)
	}
}
