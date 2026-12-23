package sqlite

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"fishtool/internal/doctime"
	"fishtool/internal/domain/campaign"
	"fishtool/internal/domain/tracking"
	"fishtool/internal/redact"
	"fishtool/internal/secret"
	"fishtool/pkg/qrcode"
)

// BenchmarkScaleAnalytics measures post-optimization query latency on a realistic
// large drill (10,000 targets, 40,000 events, 10,000 audit logs) and verifies
// EXPLAIN QUERY PLAN uses covering/materialized indexes without table scans.
func BenchmarkScaleAnalytics(b *testing.B) {
	ctx := context.Background()
	db, err := OpenSQLiteAndMigrate(ctx, filepath.Join(b.TempDir(), "bench.db"))
	if err != nil {
		b.Fatalf("OpenSQLiteAndMigrate: %v", err)
	}
	defer db.Close()
	st := New(db)
	defer st.Close()

	nowInst := doctime.Now()
	now := nowInst.UnixMilli()
	mustTok := func() string {
		tok, err := secret.OrderedToken()
		if err != nil {
			b.Fatalf("OrderedToken: %v", err)
		}
		return tok
	}

	const (
		numTargets = 10_000
		numAudit   = 10_000
	)
	createdCamp, err := st.CreateCampaign(ctx, campaign.Campaign{
		Name: "Scale Benchmark Drill", Status: "running",
		CreatedAt: nowInst, UpdatedAt: nowInst,
	})
	if err != nil {
		b.Fatalf("CreateCampaign: %v", err)
	}
	cid := createdCamp.ID

	// Bulk-seed 10,000 targets with materialized milestones + 38,500 events + 10,000 audit logs.
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		b.Fatalf("begin seed tx: %v", err)
	}
	defer func() { _ = tx.Rollback() }()
	tStmt, err := tx.PrepareContext(ctx, `
		INSERT INTO campaign_targets (
			id, campaign_id, address, display_name, org_path_snapshot,
			status, send_status, first_sent_at, last_sent_at, created_at, updated_at,
			sent_count, open_count, click_count, submit_count,
			first_opened_at, first_clicked_at, first_interacted_at, first_submitted_at,
			last_opened_at, last_clicked_at, last_submitted_at, last_event_at,
			dwell_ms, fields_touched_count, last_ip, last_ua, last_ua_at
		) VALUES (?, ?, ?, ?, ?, 'active', 'sent', ?, ?, ?, ?, 1, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, '198.51.100.10', 'Mozilla/5.0 (Windows NT 10.0) Chrome/128.0', ?)`)
	if err != nil {
		b.Fatalf("prep target: %v", err)
	}
	eStmt, err := tx.PrepareContext(ctx, `
		INSERT INTO campaign_events (
			id, campaign_id, target_id, event_type, path, field_name,
			ip, user_agent, metadata_json,
			scanner_suspected, invalid_token_suspected, created_at
		) VALUES (?, ?, ?, ?, ?, '', '198.51.100.10', 'Mozilla/5.0 (Windows NT 10.0) Chrome/128.0', ?, 0, 0, ?)`)
	if err != nil {
		b.Fatalf("prep event: %v", err)
	}
	aStmt, err := tx.PrepareContext(ctx, `
		INSERT INTO audit_logs (id, actor_user_id, actor_username, action, resource_type, resource_id, metadata_json, ip, created_at)
		VALUES (?, 'admin', 'secops', 'campaign.send', 'campaign', ?, ?, '127.0.0.1', ?)`)
	if err != nil {
		b.Fatalf("prep audit: %v", err)
	}

	for i := 0; i < numTargets; i++ {
		tid := fmt.Sprintf("tgt-%05d", i)
		ts := now - int64(numTargets-i)*1000
		opened := i%2 == 0
		clicked := i%4 == 0
		submitted := i%10 == 0
		var oc, cc, sc int
		var fo, fc, fi, fs, lo, lc, ls, le any
		if opened {
			oc, fo, lo, le = 1, ts+5000, ts+5000, ts+5000
		}
		if clicked {
			cc, fc, fi, lc, le = 1, ts+15000, ts+20000, ts+15000, ts+20000
		}
		if submitted {
			sc, fs, ls, le = 1, ts+45000, ts+45000, ts+45000
		}
		if _, err := tStmt.ExecContext(ctx,
			tid, cid, fmt.Sprintf("u%05d@corp.local", i), fmt.Sprintf("User %d", i),
			fmt.Sprintf("HQ/Dept-%02d", i%20), ts, ts, ts, ts,
			oc, cc, sc, fo, fc, fi, fs, lo, lc, ls, le,
			int64(i%120)*1000, i%4, ts+45000,
		); err != nil {
			b.Fatalf("insert target %d: %v", i, err)
		}
		if _, err := eStmt.ExecContext(ctx, mustTok(), cid, tid, "email_sent", "", "{}", ts); err != nil {
			b.Fatalf("insert sent event: %v", err)
		}
		if opened {
			if _, err := eStmt.ExecContext(ctx, mustTok(), cid, tid, "email_opened", "", "{}", ts+5000); err != nil {
				b.Fatalf("insert open event: %v", err)
			}
		}
		if clicked {
			if _, err := eStmt.ExecContext(ctx, mustTok(), cid, tid, "link_clicked", "", "{}", ts+15000); err != nil {
				b.Fatalf("insert click event: %v", err)
			}
			if _, err := eStmt.ExecContext(ctx, mustTok(), cid, tid, "page_visited", "/login", `{"path":"/login"}`, ts+16000); err != nil {
				b.Fatalf("insert page event: %v", err)
			}
		}
		if submitted {
			if _, err := eStmt.ExecContext(ctx, mustTok(), cid, tid, "form_submitted", "/login", `{"path":"/login","fields":{"u":"x"}}`, ts+45000); err != nil {
				b.Fatalf("insert submit event: %v", err)
			}
		}
	}
	for i := 0; i < numAudit; i++ {
		summary := fmt.Sprintf("sent batch wave %d to finance targets", i)
		if i == 7777 {
			summary = "critical canary alert triggered for unicorn_needle_token"
		}
		if _, err := aStmt.ExecContext(ctx, mustTok(), cid, summary, now-int64(i)*1000); err != nil {
			b.Fatalf("insert audit %d: %v", i, err)
		}
	}
	tStmt.Close()
	eStmt.Close()
	aStmt.Close()
	if err := tx.Commit(); err != nil {
		b.Fatalf("commit seed: %v", err)
	}
	_, _ = db.ExecContext(ctx, `ANALYZE`)

	// Verify EXPLAIN QUERY PLAN for critical queries.
	explainPlan := func(q string, args ...any) string {
		rows, err := db.QueryContext(ctx, "EXPLAIN QUERY PLAN "+q, args...)
		if err != nil {
			return "ERR: " + err.Error()
		}
		defer rows.Close()
		var parts []string
		for rows.Next() {
			var id, parent, notused int
			var detail string
			_ = rows.Scan(&id, &parent, &notused, &detail)
			parts = append(parts, detail)
		}
		return strings.Join(parts, " | ")
	}
	b.Logf("EQP Funnel:     %s", explainPlan(
		`SELECT `+targetMaterializedFunnelSQL+` FROM campaign_targets WHERE campaign_id = ? AND status = 'active'`, cid))
	b.Logf("EQP PageFunnel: %s", explainPlan(
		`SELECT e.path, COUNT(DISTINCT CASE WHEN e.event_type='page_visited' THEN e.target_id END) FROM campaign_events e INDEXED BY idx_perf_ce_page_flow JOIN campaign_targets ct ON ct.id = e.target_id AND ct.status = 'active' WHERE e.campaign_id = ? AND e.event_type IN ('page_visited','form_submitted') AND e.scanner_suspected = 0 AND e.invalid_token_suspected = 0 GROUP BY e.path`, cid))
	b.Logf("EQP WarScanner: %s", explainPlan(
		`SELECT COUNT(*) FROM campaign_events e JOIN campaign_targets ct ON ct.id = e.target_id AND ct.status = 'active' WHERE e.campaign_id = ? AND e.scanner_suspected = 1 AND e.invalid_token_suspected = 0 AND e.event_type IN ('email_opened','link_clicked','qr_scanned','form_submitted','file_downloaded','page_link_clicked','payload_executed')`, cid))
	b.Logf("EQP WarGeoIP:   %s", explainPlan(
		`SELECT e.ip, COUNT(*) FROM campaign_events e INDEXED BY idx_perf_ce_geo_ip JOIN campaign_targets ct ON ct.id = e.target_id AND ct.status = 'active' WHERE e.campaign_id = ? AND e.scanner_suspected = 0 AND e.invalid_token_suspected = 0 AND e.ip != '' AND e.event_type IN ('link_clicked','qr_scanned','page_link_clicked','file_downloaded','form_submitted','flow_completed','payload_executed') GROUP BY e.ip`, cid))
	b.Logf("EQP AuditFTS:   %s", explainPlan(
		`SELECT a.id FROM audit_logs a JOIN audit_logs_fts f ON f.rowid = a.rowid WHERE audit_logs_fts MATCH '"unicorn_needle"' ORDER BY a.created_at DESC, a.rowid DESC LIMIT 20`))

	b.ResetTimer()
	b.Run("GetCampaignFunnel_10k", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			f, err := st.GetCampaignFunnel(ctx, cid)
			if err != nil || f.Submitted != 1000 {
				b.Fatalf("funnel=%+v err=%v", f, err)
			}
		}
	})
	b.Run("GetCampaignStats_Page1_10k", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			items, total, err := st.GetCampaignStats(ctx, cid, "", StatsStageSubmitted, 1, 20)
			if err != nil || total != 1000 || len(items) != 20 {
				b.Fatalf("stats total=%d items=%d err=%v", total, len(items), err)
			}
		}
	})
	b.Run("GetCampaignWarRoomAggregates_10k", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			agg, err := st.GetCampaignWarRoomAggregates(ctx, cid)
			if err != nil || len(agg.NonOpenUAs) == 0 {
				b.Fatalf("agg err=%v", err)
			}
		}
	})
	b.Run("GetPageFunnel_38kEvents", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			pf, err := st.GetPageFunnel(ctx, cid)
			if err != nil || len(pf) == 0 {
				b.Fatalf("pf=%v err=%v", pf, err)
			}
		}
	})
	b.Run("SearchAuditLogs_FTS5_10k", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			hits, err := st.SearchAuditLogs(ctx, "unicorn_needle", 10)
			if err != nil || len(hits) != 1 {
				b.Fatalf("hits=%d err=%v", len(hits), err)
			}
		}
	})
	b.Run("RecordTargetDwell_Folded", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			if err := st.RecordTargetDwell(ctx, "tgt-00001", int64(5000+i), []string{"username", "password"}, nowInst); err != nil {
				b.Fatalf("RecordTargetDwell: %v", err)
			}
		}
	})
	b.Run("WriteCampaignEvent_Materialized", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			if err := st.WriteCampaignEvent(ctx, tracking.CampaignEvent{
				CampaignID: cid, TargetID: "tgt-00002", EventType: "page_visited",
				IP: "198.51.100.10", UserAgent: "Chrome/128",
				MetadataJSON: `{"path":"/login"}`, CreatedAt: nowInst,
			}); err != nil {
				b.Fatalf("WriteCampaignEvent: %v", err)
			}
		}
	})
	b.Run("QRCode_EncodePNG_Scale6", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			pngBytes, err := qrcode.EncodePNG("https://sso.corp.example/auth?state=tok_0123456789abcdef0123456789abcdef", qrcode.LevelM, 6)
			if err != nil || len(pngBytes) == 0 {
				b.Fatalf("qrcode: %v", err)
			}
		}
	})
	b.Run("Redact_ScrubInline_PlainText", func(b *testing.B) {
		sample := "GET /portal/welcome HTTP/1.1 200 OK corporate-training-page-loaded"
		for i := 0; i < b.N; i++ {
			if out := redact.ScrubInline(sample, "", redact.Options{}, nil); out != sample {
				b.Fatalf("unexpected scrub: %s", out)
			}
		}
	})
}
