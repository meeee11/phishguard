package sqlite

import (
	"context"
	"strings"
	"testing"
	"time"

	"fishtool/internal/doctime"
	domaincampaign "fishtool/internal/domain/campaign"
	domaintracking "fishtool/internal/domain/tracking"
)

func TestTrackingFunnelScannerStatsStageAndEvents(t *testing.T) {
	ctx, st := context.Background(), openTestStore(t)

	camp, err := st.CreateCampaign(ctx, Campaign{Name: "funnel stats", Status: string(domaincampaign.StatusRunning)})
	mustOK(t, err)
	_, err = st.AddTargets(ctx, camp.ID, []string{
		"张三<zhangsan@corp.test>",
		"lisi@corp.test",
		"removed@corp.test",
	})
	mustOK(t, err)
	targets, _, err := st.ListTargets(ctx, camp.ID, 0, 0)
	mustOK(t, err)
	t1, t2, t3 := targets[0], targets[1], targets[2]
	_, err = st.RemoveTargets(ctx, camp.ID, []string{t3.ID})
	mustOK(t, err)

	// Mark t1 sent, open, click, submit; mark t2 with scanner-suspected click (must be excluded from funnel).
	ok, err := st.ClaimTargetSend(ctx, t1.ID, "j1")
	mustOK(t, err)
	if !ok {
		t.Fatal("claim t1 failed")
	}
	_, err = st.RecordTargetOutcome(ctx, CampaignTargetOutcome{
		CampaignID: camp.ID, TargetID: t1.ID, Email: t1.Email, Action: "send",
		ClaimJobID: "j1", Status: domaincampaign.SendSent, EventType: string(domaintracking.EventEmailSent),
	})
	mustOK(t, err)
	for _, ev := range []CampaignEvent{
		{CampaignID: camp.ID, TargetID: t1.ID, EventType: "email_opened", UserAgent: "Mozilla/5.0 Chrome"},
		{CampaignID: camp.ID, TargetID: t1.ID, EventType: "link_clicked", UserAgent: "Microsoft Office/16.0"},
		{CampaignID: camp.ID, TargetID: t1.ID, EventType: "form_submitted", UserAgent: "Mozilla/5.0 Chrome"},
		{CampaignID: camp.ID, TargetID: t2.ID, EventType: "link_clicked", ScannerSuspected: 1},
	} {
		mustOK(t, st.WriteCampaignEvent(ctx, ev))
	}

	// Funnel excludes removed targets and scanner-suspected events; batch funnel matches single query.
	funnel, err := st.GetCampaignFunnel(ctx, camp.ID)
	mustOK(t, err)
	if funnel.TargetTotal != 2 || funnel.Sent != 1 || funnel.Opened != 1 || funnel.Clicked != 1 || funnel.Submitted != 1 {
		t.Fatalf("funnel = %+v, want 2/1/1/1/1", funnel)
	}
	batch, err := st.GetCampaignFunnels(ctx, []string{camp.ID})
	mustOK(t, err)
	if batch[camp.ID] != funnel {
		t.Fatalf("batch funnel %+v != single %+v", batch[camp.ID], funnel)
	}

	// GetCampaignStats pagination, search (with LIKE escape), and stage filter.
	stats, total, err := st.GetCampaignStats(ctx, camp.ID, "", "", 1, 20)
	mustOK(t, err)
	if total != 2 || len(stats) != 2 {
		t.Fatalf("stats total/len = %d/%d, want 2/2", total, len(stats))
	}
	if s, tot, err := st.GetCampaignStats(ctx, camp.ID, "张三", "", 1, 20); err != nil || tot != 1 || s[0].Email != "zhangsan@corp.test" {
		t.Fatalf("search 张三 = %+v (%d, %v)", s, tot, err)
	}
	if _, tot, err := st.GetCampaignStats(ctx, camp.ID, "100%", "", 1, 20); err != nil || tot != 0 {
		t.Fatalf("LIKE escape search total = %d, err=%v", tot, err)
	}
	if s, tot, err := st.GetCampaignStats(ctx, camp.ID, "", "submitted", 1, 20); err != nil || tot != 1 || s[0].TargetID != t1.ID {
		t.Fatalf("stage=submitted = %+v (%d, %v)", s, tot, err)
	}

	// ListTargetEventsFiltered excludes matching user agents.
	evs, evTot, err := st.ListTargetEventsFiltered(ctx, camp.ID, t1.ID, 1, 20, []string{"Microsoft"})
	mustOK(t, err)
	if evTot != 3 {
		t.Fatalf("filtered events total = %d, want 3 (sent+opened+submitted)", evTot)
	}
	for _, e := range evs {
		if strings.Contains(e.UserAgent, "Microsoft") {
			t.Fatalf("Microsoft UA leaked through filter: %q", e.UserAgent)
		}
	}

	// ArchiveEndedCampaignEvents tiers completed campaign events while funnel/list UNION reads keep working.
	mustOK(t, st.SetCampaignStatus(ctx, camp.ID, string(domaincampaign.StatusCompleted)))
	pastEnd := doctime.New(time.Now().Add(-48 * time.Hour))
	_, err = st.db.Exec(`UPDATE campaigns SET ends_at = ?, updated_at = ? WHERE id = ?`, pastEnd, pastEnd, camp.ID)
	mustOK(t, err)
	moved, err := st.ArchiveEndedCampaignEvents(ctx, doctime.New(time.Now().Add(-24*time.Hour)))
	mustOK(t, err)
	if moved != 5 {
		t.Fatalf("ArchiveEndedCampaignEvents moved = %d, want 5", moved)
	}
	funnelAfter, err := st.GetCampaignFunnel(ctx, camp.ID)
	mustOK(t, err)
	if funnelAfter != funnel {
		t.Fatalf("funnel after event tiering %+v != before %+v", funnelAfter, funnel)
	}
	if _, tot, err := st.ListCampaignEvents(ctx, camp.ID, 1, 20); err != nil || tot != 5 {
		t.Fatalf("ListCampaignEvents after tiering total = %d, err=%v", tot, err)
	}
}

func TestDropEventKindsAndSchemaCheck(t *testing.T) {
	ctx, st := context.Background(), openTestStore(t)
	camp, err := st.CreateCampaign(ctx, Campaign{Name: "drops"})
	mustOK(t, err)

	for _, kind := range []string{
		domaintracking.DropEmailBlocked, domaintracking.DropDuplicateSubmit, domaintracking.DropScanner,
		domaintracking.DropInvalidToken, domaintracking.DropWrongPageType, domaintracking.DropTriggerRejected, domaintracking.DropStalePage,
	} {
		mustOK(t, st.WriteDropEvent(ctx, DropEvent{CampaignID: camp.ID, Kind: kind, Channel: "web"}))
	}
	counts, err := st.CountDropEventsByKind(ctx, camp.ID)
	mustOK(t, err)
	if len(counts) != 7 {
		t.Fatalf("CountDropEventsByKind = %v, want 7 kinds", counts)
	}
	if _, err := st.db.Exec(`INSERT INTO drop_events (id, kind) VALUES ('bad', 'not_a_real_kind')`); err == nil {
		t.Fatal("CHECK constraint accepted unknown drop_event kind")
	}
}
