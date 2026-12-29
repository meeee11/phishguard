package sqlite

import (
	"context"
	"testing"

	"phishguard/internal/doctime"
	domaincampaign "phishguard/internal/domain/campaign"
	"phishguard/internal/store"
)

func TestCampaignCodeTypeFilterAndOverviewAggregates(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()

	// Seed minimal SMTP, Site, Person, and 3 campaigns of distinct drill types.
	smtpAcct, err := st.CreateSMTPAccount(ctx, store.SMTPAccount{
		Name: "relay-01", Host: "smtp.demo.test", Port: 587, FromAddress: "drill@demo.test", TLSMode: "starttls",
	})
	mustOK(t, err)
	site, err := st.CreateSiteService(ctx, store.SiteService{
		Name: "SSO Portal", Port: 18080, Status: "running", PublicURL: "https://sso.demo.test/login",
	})
	mustOK(t, err)
	_, err = st.CreatePerson(ctx, store.Person{
		DisplayName: "Alice", Status: "active",
		Addresses: []store.PersonAddress{{Address: "alice@demo.test", Kind: "work", IsPrimary: true}},
	})
	mustOK(t, err)
	_, err = st.CreatePerson(ctx, store.Person{
		DisplayName: "Bob", Status: "active",
		Addresses: []store.PersonAddress{{Address: "bob@demo.test", Kind: "work", IsPrimary: true}},
	})
	mustOK(t, err)

	cCred, err := st.CreateCampaign(ctx, Campaign{
		Name: "Credential Drill", OrgName: "Engineering", Status: string(domaincampaign.StatusRunning),
		SMTPAccountID: smtpAcct.ID, SiteServiceID: site.ID,
	})
	mustOK(t, err)
	if cCred.Code == "" || cCred.DrillType != domaincampaign.DrillTypeCredential {
		t.Fatalf("credential campaign got code=%q drillType=%q", cCred.Code, cCred.DrillType)
	}

	schedAt := doctime.Now()
	cBeacon, err := st.CreateCampaign(ctx, Campaign{
		Name: "Beacon Drill", OrgName: "Finance", Status: string(domaincampaign.StatusScheduled),
		SMTPAccountID: smtpAcct.ID, BuildRecipeID: "recipe-demo-1", ScheduledAt: schedAt,
	})
	mustOK(t, err)
	if cBeacon.Code == "" || cBeacon.Code == cCred.Code || cBeacon.DrillType != domaincampaign.DrillTypeBeacon {
		t.Fatalf("beacon campaign got code=%q drillType=%q", cBeacon.Code, cBeacon.DrillType)
	}

	cClick, err := st.CreateCampaign(ctx, Campaign{
		Name: "Click Only Drill", OrgName: "HR", Status: string(domaincampaign.StatusDraft),
	})
	mustOK(t, err)
	if cClick.DrillType != domaincampaign.DrillTypeClick {
		t.Fatalf("click campaign got drillType=%q", cClick.DrillType)
	}

	// Cloning assigns a new sequential code.
	cloned, err := st.CloneCampaign(ctx, cCred.ID)
	mustOK(t, err)
	if cloned.Code == "" || cloned.Code == cCred.Code {
		t.Fatalf("cloned campaign code = %q, source = %q", cloned.Code, cCred.Code)
	}

	// Search by code works in both ListCampaigns and SearchCampaigns.
	byCode, total, err := st.ListCampaigns(ctx, cBeacon.Code, "", 1, 20)
	mustOK(t, err)
	if total != 1 || len(byCode) != 1 || byCode[0].ID != cBeacon.ID {
		t.Fatalf("ListCampaigns by code %q: total=%d len=%d", cBeacon.Code, total, len(byCode))
	}
	hits, err := st.SearchCampaigns(ctx, cBeacon.Code, 5)
	mustOK(t, err)
	if len(hits) != 1 || hits[0].Code != cBeacon.Code {
		t.Fatalf("SearchCampaigns by code %q: %+v", cBeacon.Code, hits)
	}

	// Filter by drill type via context option.
	beacons, bTotal, err := st.ListCampaigns(store.WithCampaignType(ctx, domaincampaign.DrillTypeBeacon), "", "", 1, 20)
	mustOK(t, err)
	if bTotal != 1 || beacons[0].ID != cBeacon.ID {
		t.Fatalf("ListCampaigns type=beacon: total=%d items=%+v", bTotal, beacons)
	}
	creds, cTotal, err := st.ListCampaigns(store.WithCampaignType(ctx, domaincampaign.DrillTypeCredential), "", "", 1, 20)
	mustOK(t, err)
	if cTotal != 2 || creds[0].SitePublicURL != "https://sso.demo.test/login" {
		t.Fatalf("ListCampaigns type=credential: total=%d siteURL=%q", cTotal, creds[0].SitePublicURL)
	}

	// Add target & verify overview aggregates.
	_, err = st.AddTargets(ctx, cCred.ID, []string{"alice@demo.test"})
	mustOK(t, err)
	ov, err := st.GetDashboardCampaignOverview(ctx)
	mustOK(t, err)
	if ov.OrgPeopleTotal != 2 || ov.SmtpAccountTotal != 1 || ov.UniqueTargetsCovered != 1 || !ov.NextScheduledAt.Valid() {
		t.Fatalf("unexpected overview aggregates: %+v", ov)
	}
}
