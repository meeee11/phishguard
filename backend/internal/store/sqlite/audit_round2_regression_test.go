package sqlite

import (
	"context"
	"errors"
	"testing"
	"time"

	"phishguard/internal/doctime"
)

// P1-16: A membership with a future valid_to is active across queries, promotion, delete guards, and EndMembership.
func TestFutureValidToMembershipLifecycle(t *testing.T) {
	ctx, st := context.Background(), openTestStore(t)

	co, err := st.CreateUnit(ctx, OrgUnit{Kind: "company", Name: "FutureCo"})
	mustOK(t, err)
	dept, err := st.CreateUnit(ctx, OrgUnit{Kind: "department", ParentID: co.ID, Name: "TempTeam"})
	mustOK(t, err)
	p, err := st.CreatePerson(ctx, Person{DisplayName: "Intern", Addresses: []PersonAddress{{Address: "intern@future.test", IsPrimary: true}}})
	mustOK(t, err)

	futureEnd := doctime.New(time.Now().Add(48 * time.Hour))
	m, err := st.AssignMembership(ctx, Membership{
		PersonID: p.ID, OrgUnitID: dept.ID, ValidTo: futureEnd, IsPrimary: false,
	})
	mustOK(t, err)
	if !m.Active() {
		t.Fatal("expected Membership.Active() == true for future valid_to")
	}

	// Visible in active person memberships list.
	activeMems, err := st.ListPersonMemberships(ctx, p.ID, false)
	mustOK(t, err)
	if len(activeMems) != 1 || activeMems[0].ID != m.ID {
		t.Fatalf("expected future valid_to membership in active list, got %+v", activeMems)
	}

	// PromoteMembership must succeed on active future valid_to membership.
	promoted, err := st.PromoteMembership(ctx, dept.ID, m.ID)
	mustOK(t, err)
	if !promoted.IsPrimary {
		t.Fatal("expected PromoteMembership to set IsPrimary=true")
	}

	// DeleteUnit & GetOrgUnitDeletionImpact must treat it as active (in-use).
	imp, err := st.GetOrgUnitDeletionImpact(ctx, dept.ID)
	mustOK(t, err)
	if imp.ActiveMemberships != 1 || imp.EndedMemberships != 0 {
		t.Fatalf("impact for future valid_to = %+v, want Active=1 Ended=0", imp)
	}
	if err := st.DeleteUnit(ctx, dept.ID, true); !errors.Is(err, ErrOrgUnitInUse) {
		t.Fatalf("DeleteUnit with future valid_to err = %v, want ErrOrgUnitInUse", err)
	}

	// EndMembership must terminate it immediately.
	mustOK(t, st.EndMembership(ctx, m.ID))
	impAfter, err := st.GetOrgUnitDeletionImpact(ctx, dept.ID)
	mustOK(t, err)
	if impAfter.ActiveMemberships != 0 || impAfter.EndedMemberships != 1 {
		t.Fatalf("impact after EndMembership = %+v, want Active=0 Ended=1", impAfter)
	}
}

// P1-17 & P2-22b: Re-importing an existing person via an alias address must NOT hijack their primary email,
// and result.Unplaced must only count distinct persons who actually have no active membership.
func TestImportPersonsAliasPreservesPrimaryAndUnplacedAccurate(t *testing.T) {
	ctx, st := context.Background(), openTestStore(t)

	co, err := st.CreateUnit(ctx, OrgUnit{Kind: "company", Name: "PrimaryCo"})
	mustOK(t, err)
	dept, err := st.CreateUnit(ctx, OrgUnit{Kind: "department", ParentID: co.ID, Name: "Sec"})
	mustOK(t, err)

	p, err := st.CreatePerson(ctx, Person{
		DisplayName: "Alice",
		Addresses: []PersonAddress{
			{Address: "alice@primary.test", Kind: "work", IsPrimary: true},
			{Address: "alice.alias@primary.test", Kind: "other", IsPrimary: false},
		},
	})
	mustOK(t, err)
	_, err = st.AssignMembership(ctx, Membership{PersonID: p.ID, OrgUnitID: dept.ID, IsPrimary: true})
	mustOK(t, err)

	// Import Alice via her alias email WITHOUT OrgUnitID and WITHOUT explicit IsPrimary=true,
	// plus a brand-new unplaced person Bob.
	res, err := st.ImportPersons(ctx, []PersonImportRow{
		{DisplayName: "Alice Updated", Addresses: []PersonAddress{{Address: "alice.alias@primary.test", IsPrimary: false}}},
		{DisplayName: "Bob New", Addresses: []PersonAddress{{Address: "bob@primary.test", IsPrimary: false}}},
	}, "", "", "", "import", "move")
	mustOK(t, err)

	// Alice already has an active membership in Sec, so only Bob should be counted as Unplaced!
	if res.Created != 1 || res.Updated != 1 || res.Unplaced != 1 {
		t.Fatalf("unexpected import result: %+v (want Created=1 Updated=1 Unplaced=1)", res)
	}

	// Alice's primary email MUST remain alice@primary.test!
	reloaded, err := st.GetPerson(ctx, p.ID)
	mustOK(t, err)
	if reloaded.PrimaryAddress != "alice@primary.test" {
		t.Fatalf("Alice's primary email was hijacked: got %q, want alice@primary.test", reloaded.PrimaryAddress)
	}

	// Bob (newly created) MUST have bob@primary.test promoted as primary!
	bobs, err := st.ListPersonsByAddresses(ctx, []string{"bob@primary.test"})
	mustOK(t, err)
	if len(bobs) != 1 || bobs[0].PrimaryAddress != "bob@primary.test" {
		t.Fatalf("Bob primary address missing: %+v", bobs)
	}
}

// P2-22a: ListUnitsAt respects historical asOf timestamp for member counts.
func TestListUnitsAtRespectsAsOf(t *testing.T) {
	ctx, st := context.Background(), openTestStore(t)

	co, _ := st.CreateUnit(ctx, OrgUnit{Kind: "company", Name: "HistCo"})
	p, _ := st.CreatePerson(ctx, Person{DisplayName: "OldEmp", Addresses: []PersonAddress{{Address: "old@hist.test", IsPrimary: true}}})
	t1 := time.Now().Add(-72 * time.Hour)
	t2 := time.Now().Add(-24 * time.Hour)
	_, err := st.AssignMembership(ctx, Membership{
		PersonID: p.ID, OrgUnitID: co.ID, ValidFrom: doctime.New(t1), ValidTo: doctime.New(t2),
	})
	mustOK(t, err)

	nowUnits, err := st.ListUnitsAt(ctx, 0)
	mustOK(t, err)
	if len(nowUnits) != 1 || nowUnits[0].MemberCount != 0 {
		t.Fatalf("current MemberCount = %+v, want 0", nowUnits)
	}
	midMs := t1.Add(12 * time.Hour).UnixMilli()
	histUnits, err := st.ListUnitsAt(ctx, midMs)
	mustOK(t, err)
	if len(histUnits) != 1 || histUnits[0].MemberCount != 1 {
		t.Fatalf("historical MemberCount at %d = %+v, want 1", midMs, histUnits)
	}
}
