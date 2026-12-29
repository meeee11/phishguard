package sqlite

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"phishguard/internal/doctime"
	domaincampaign "phishguard/internal/domain/campaign"
	"phishguard/internal/store"
)

func archiveFixture(t *testing.T) (*Store, string, string) {
	t.Helper()
	ctx := context.Background()
	st := openTestStore(t)

	finished, err := st.CreateCampaign(ctx, Campaign{Name: "finished", Status: string(domaincampaign.StatusCompleted)})
	mustOK(t, err)
	other, err := st.CreateCampaign(ctx, Campaign{Name: "other", Status: string(domaincampaign.StatusCompleted)})
	mustOK(t, err)
	for _, id := range []string{finished.ID, other.ID} {
		_, err := st.AddTargets(ctx, id, []string{"victim-" + id[:4] + "@example.test"})
		mustOK(t, err)
	}
	targets, _, err := st.ListTargets(ctx, finished.ID, 0, 0)
	mustOK(t, err)
	for _, ev := range []string{"email_opened", "form_submitted"} {
		mustOK(t, st.WriteCampaignEvent(ctx, CampaignEvent{CampaignID: finished.ID, TargetID: targets[0].ID, EventType: ev}))
	}
	seedArchiveRows(t, st, finished.ID, targets[0].ID, "a")
	otherTargets, _, err := st.ListTargets(ctx, other.ID, 0, 0)
	mustOK(t, err)
	seedArchiveRows(t, st, other.ID, otherTargets[0].ID, "other")
	return st, finished.ID, other.ID
}

func seedArchiveRows(t *testing.T, st *Store, campaignID, targetID, suffix string) {
	t.Helper()
	now := doctime.Now().UnixMilli()
	exec := func(q string, args ...any) {
		t.Helper()
		_, err := st.db.Exec(q, args...)
		mustOK(t, err)
	}
	exec(`INSERT INTO campaign_tracking_tokens (id, campaign_id, target_id, token_hash, token_type, status, expires_at, created_at) VALUES (?,?,?,?, 'click', 'active', ?, ?)`,
		"tok-"+suffix, campaignID, targetID, "hash-"+suffix, now+3600_000, now)
	exec(`INSERT INTO campaign_send_logs (id, campaign_id, target_id, email, action, status, message, created_at) VALUES (?,?,?,?, 'send', 'sent', '', ?)`,
		"log-"+suffix, campaignID, targetID, "victim@example.test", now)
	exec(`INSERT INTO campaign_send_jobs (id, campaign_id, kind, run_at, status, created_at, updated_at) VALUES (?,?, 'immediate', ?, 'succeeded', ?, ?)`,
		"job-"+suffix, campaignID, now, now, now)
	exec(`INSERT INTO issued_payloads (payload_id, build_id, campaign_id, target_id, status, created_at) VALUES (?,?,?,?, 'active', ?)`,
		"payload-"+suffix, "build-"+suffix, campaignID, targetID, now)
	exec(`INSERT INTO drop_events (id, kind, campaign_id, target_id, email, channel, detail, created_at) VALUES (?, 'duplicate_submit', ?,?,?, 'web', '', ?)`,
		"drop-"+suffix, campaignID, targetID, "victim@example.test", now)
	exec(`INSERT INTO flow_sessions (id, page_token_hash, scenario_id, campaign_id, target_id, current_page_id, started_at, last_active_at) VALUES (?,?,?,?,?, 'page-1', ?, ?)`,
		"flow-"+suffix, "flow-hash-"+suffix, "scenario-1", campaignID, targetID, now, now)
	hostID, runID, payloadID := "host-"+suffix, "run-"+suffix, "payload-"+suffix
	exec(`INSERT INTO beacon_hosts (id, fingerprint, hostname, first_seen_at, last_seen_at, checkin_count, created_at, updated_at) VALUES (?,?,?,?,?,1,?,?)`,
		hostID, "fp-"+suffix, "host-"+suffix, now, now, now, now)
	exec(`INSERT INTO host_payload_links (host_id, payload_id, campaign_id, target_id, target_label, first_seen_at, last_seen_at, checkin_count) VALUES (?,?,?,?,?,?,?,1)`,
		hostID, payloadID, campaignID, targetID, "victim@example.test", now, now)
	exec(`INSERT INTO payload_runs (id, payload_id, listener_id, host_id, session_id, source_ip, client_version, started_at, received_at, created_at) VALUES (?,?,?,?,?,?,?,?,?,?)`,
		runID, payloadID, "listener-1", hostID, "session-"+suffix, "203.0.113.10", "v2", now, now, now)
	exec(`INSERT INTO payload_observations (id, run_id, payload_id, host_id, instance, module_type, schema_version, data_json, captured_at, created_at) VALUES (?,?,?,?,?,?,1,'{}',?,?)`,
		"obs-"+suffix, runID, payloadID, hostID, "id", "system.identity", now, now)
	sha := "abc-" + suffix
	exec(`INSERT INTO evidence_blobs (sha256, size_bytes, mime_type, rel_path, ref_count, created_at) VALUES (?,4,'image/jpeg',?,1,?)`,
		sha, "blobs/aa/bb/"+sha, now)
	exec(`INSERT INTO evidence_links (id, payload_id, run_id, host_id, campaign_id, category, name, blob_sha256, pinned, received_at, created_at) VALUES (?,?,?,?,?,?,?,?,0,?,?)`,
		"ev-"+suffix, payloadID, runID, hostID, campaignID, "screenshots", "shot.jpg", sha, now, now)
	exec(`INSERT INTO payload_seq_windows (payload_id, session_id, max_seq, bitmap, updated_at) VALUES (?,?,2,1,?)`,
		payloadID, []byte("12345678"), now)
}

func testTableCount(t *testing.T, st *Store, table, campaignID string) int {
	t.Helper()
	var n int
	mustOK(t, st.db.QueryRow(`SELECT COUNT(*) FROM `+table+` WHERE `+archiveTableFilter(table), campaignID).Scan(&n))
	return n
}

type testTableDump struct {
	Columns []string
	Rows    [][]store.ArchiveCell
}

func expectedCounts(dumps map[string]testTableDump) map[string]int {
	out := make(map[string]int, len(dumps))
	for k, v := range dumps {
		out[k] = len(v.Rows)
	}
	return out
}

func dumpCampaignTablesForTest(ctx context.Context, st *Store, id string) (map[string]testTableDump, error) {
	out := make(map[string]testTableDump, len(campaignArchiveTables))
	err := st.StreamCampaignTables(ctx, id, func(table string, columns []string, next store.ArchiveRowIter) error {
		dump := testTableDump{Columns: append([]string(nil), columns...), Rows: [][]store.ArchiveCell{}}
		for {
			row, ok, err := next()
			if err != nil {
				return err
			}
			if !ok {
				break
			}
			dump.Rows = append(dump.Rows, row)
		}
		out[table] = dump
		return nil
	})
	return out, err
}

func restoreCampaignDataForTest(ctx context.Context, st *Store, id string, tables map[string]testTableDump) error {
	return st.RestoreCampaignDataStream(ctx, id, func(restore func(table string, columns []string, next store.ArchiveRowIter) error) error {
		for _, table := range campaignArchiveTables {
			if dump, ok := tables[table]; ok && len(dump.Rows) > 0 {
				idx := 0
				next := func() ([]store.ArchiveCell, bool, error) {
					if idx >= len(dump.Rows) {
						return nil, false, nil
					}
					row := dump.Rows[idx]
					idx++
					return row, true, nil
				}
				if err := restore(table, dump.Columns, next); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

func TestArchiveDumpPruneRestoreRoundTrip(t *testing.T) {
	ctx := context.Background()
	st, campaignID, otherID := archiveFixture(t)

	dumps, err := dumpCampaignTablesForTest(ctx, st, campaignID)
	mustOK(t, err)
	wantRows := map[string]int{
		"campaign_targets": 1, "campaign_tracking_tokens": 1, "campaign_events": 2,
		"campaign_send_logs": 1, "campaign_send_jobs": 1, "issued_payloads": 1, "drop_events": 1, "flow_sessions": 1,
		"host_payload_links": 1, "payload_runs": 1, "payload_observations": 1, "evidence_links": 1, "payload_seq_windows": 1,
	}
	for tbl, want := range wantRows {
		if got := len(dumps[tbl].Rows); got != want {
			t.Fatalf("%s dumped %d, want %d", tbl, got, want)
		}
	}
	if err := restoreCampaignDataForTest(ctx, st, campaignID, dumps); !errors.Is(err, store.ErrCampaignNotArchived) {
		t.Fatalf("restore before archive = %v", err)
	}

	at := doctime.Now()
	_, err = st.CompleteCampaignArchive(ctx, campaignID, at, "campaign.zip", 4242, `{"campaign_events":2}`, expectedCounts(dumps))
	mustOK(t, err)
	if arch, err := st.GetCampaignArchive(ctx, campaignID); err != nil || !arch.ArchivedAt.Valid() || arch.File != "campaign.zip" || arch.Size != 4242 {
		t.Fatalf("archive stamp = %+v, err=%v", arch, err)
	}
	for _, tbl := range campaignPruneTables {
		if got := testTableCount(t, st, tbl, campaignID); got != 0 {
			t.Fatalf("%s kept %d rows after prune", tbl, got)
		}
	}
	if testTableCount(t, st, "campaign_targets", campaignID) != 1 || testTableCount(t, st, "campaign_tracking_tokens", otherID) != 1 {
		t.Fatal("targets or isolation campaign rows unexpectedly changed")
	}
	if _, err := st.CompleteCampaignArchive(ctx, campaignID, at, "again.zip", 1, "", nil); !errors.Is(err, store.ErrCampaignAlreadyArchived) {
		t.Fatalf("second archive = %v, want ErrCampaignAlreadyArchived", err)
	}

	// Archived campaign leaves live list/overview, appears under archived filter; clone is live.
	live, liveTotal, err := st.ListCampaigns(ctx, "", "", 1, 50)
	mustOK(t, err)
	archived, archTotal, err := st.ListCampaigns(ctx, "", "archived", 1, 50)
	mustOK(t, err)
	overview, err := st.GetDashboardCampaignOverview(ctx)
	mustOK(t, err)
	if liveTotal != 1 || live[0].ID != otherID || archTotal != 1 || archived[0].ID != campaignID ||
		overview.CampaignTotal != 1 || overview.ArchivedCount != 1 || overview.TargetTotal != 1 {
		t.Fatalf("archive visibility mismatch: live=%d arch=%d overview=%+v", liveTotal, archTotal, overview)
	}
	clone, err := st.CloneCampaign(ctx, campaignID)
	mustOK(t, err)
	if clone.Status != string(domaincampaign.StatusDraft) || clone.ArchivedAt.Valid() || clone.ArchiveSize != 0 {
		t.Fatalf("clone of archived not live: %+v", clone)
	}

	// Restore brings every row back atomically and clears stamp.
	mustOK(t, restoreCampaignDataForTest(ctx, st, campaignID, dumps))
	for tbl, want := range wantRows {
		if got := testTableCount(t, st, tbl, campaignID); got != want {
			t.Fatalf("%s restored %d, want %d", tbl, got, want)
		}
	}
	var restoredSize int64
	var restoredMime string
	var restoredRefs int
	mustOK(t, st.db.QueryRow(`SELECT size_bytes, mime_type, ref_count FROM evidence_blobs WHERE sha256 = ?`, "abc-a").Scan(&restoredSize, &restoredMime, &restoredRefs))
	if restoredSize != 4 || restoredMime != "image/jpeg" || restoredRefs != 1 {
		t.Fatalf("restored evidence_blobs = (%d, %q, ref=%d), want (4, image/jpeg, ref=1)", restoredSize, restoredMime, restoredRefs)
	}
	if arch, err := st.GetCampaignArchive(ctx, campaignID); err != nil || arch.ArchivedAt.Valid() || arch.File != "" {
		t.Fatalf("stamp survived restore: %+v, err=%v", arch, err)
	}
}

func TestArchiveGuardsAndCellJSONRoundTrip(t *testing.T) {
	ctx := context.Background()
	st, campaignID, _ := archiveFixture(t)

	// Refuses live drill and missing drill.
	running, err := st.CreateCampaign(ctx, Campaign{Name: "running", Status: string(domaincampaign.StatusRunning)})
	mustOK(t, err)
	if _, err := st.CompleteCampaignArchive(ctx, running.ID, doctime.Now(), "x.zip", 1, "", nil); !errors.Is(err, store.ErrCampaignNotArchivable) {
		t.Fatalf("archive running = %v", err)
	}
	if _, err := st.CompleteCampaignArchive(ctx, "missing", doctime.Now(), "x.zip", 1, "", nil); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("archive missing = %v", err)
	}

	// Refuses stale snapshot when a late event arrives after dump.
	dumps, err := dumpCampaignTablesForTest(ctx, st, campaignID)
	mustOK(t, err)
	targets, _, err := st.ListTargets(ctx, campaignID, 0, 0)
	mustOK(t, err)
	mustOK(t, st.WriteCampaignEvent(ctx, CampaignEvent{CampaignID: campaignID, TargetID: targets[0].ID, EventType: "link_clicked"}))
	if _, err := st.CompleteCampaignArchive(ctx, campaignID, doctime.Now(), "x.zip", 1, "", expectedCounts(dumps)); !errors.Is(err, store.ErrCampaignArchiveChanged) {
		t.Fatalf("stale snapshot = %v, want ErrCampaignArchiveChanged", err)
	}
	fresh, err := dumpCampaignTablesForTest(ctx, st, campaignID)
	mustOK(t, err)
	_, err = st.CompleteCampaignArchive(ctx, campaignID, doctime.Now(), "x.zip", 1, "", expectedCounts(fresh))
	mustOK(t, err)

	// Restore rejects unknown future column and preserves archive stamp.
	bad := fresh["campaign_send_logs"]
	bad.Columns = append(append([]string{}, bad.Columns...), "column_from_the_future")
	for i := range bad.Rows {
		bad.Rows[i] = append(bad.Rows[i], store.NullCell())
	}
	fresh["campaign_send_logs"] = bad
	if err := restoreCampaignDataForTest(ctx, st, campaignID, fresh); err == nil {
		t.Fatal("restore accepted unknown column")
	}
	if arch, err := st.GetCampaignArchive(ctx, campaignID); err != nil || !arch.ArchivedAt.Valid() {
		t.Fatalf("failed restore cleared stamp: %+v, err=%v", arch, err)
	}

	// Typed ArchiveCell JSON roundtrip.
	for _, want := range []store.ArchiveCell{
		store.StringCell("123"), store.IntCell(123), store.FloatCell(1.5), store.BlobCell([]byte{0, 1, 2}), store.NullCell(),
	} {
		raw, err := json.Marshal(want)
		mustOK(t, err)
		var got store.ArchiveCell
		mustOK(t, json.Unmarshal(raw, &got))
		if got.Kind != want.Kind || got.S != want.S || got.I != want.I || got.F != want.F || string(got.B) != string(want.B) {
			t.Fatalf("cell roundtrip %+v -> %+v", want, got)
		}
	}
}

func TestArchiveRestoreRejectsCrossCampaignInjection(t *testing.T) {
	ctx := context.Background()
	st, campaignID, otherID := archiveFixture(t)

	dumps, err := dumpCampaignTablesForTest(ctx, st, campaignID)
	mustOK(t, err)
	_, err = st.CompleteCampaignArchive(ctx, campaignID, doctime.Now(), "c.zip", 100, `{}`, expectedCounts(dumps))
	mustOK(t, err)

	// Tamper one row in campaign_send_logs so its campaign_id points at otherID.
	logs := dumps["campaign_send_logs"]
	cidCol := -1
	for i, col := range logs.Columns {
		if col == "campaign_id" {
			cidCol = i
			break
		}
	}
	if cidCol < 0 || len(logs.Rows) == 0 {
		t.Fatalf("unexpected send_logs dump: %+v", logs)
	}
	logs.Rows[0][cidCol] = store.StringCell(otherID)
	dumps["campaign_send_logs"] = logs

	if err := restoreCampaignDataForTest(ctx, st, campaignID, dumps); err == nil {
		t.Fatal("RestoreCampaignData accepted a row carrying another campaign's campaign_id")
	}
	if arch, err := st.GetCampaignArchive(ctx, campaignID); err != nil || !arch.ArchivedAt.Valid() {
		t.Fatalf("rejected cross-campaign restore should preserve archive stamp: %+v err=%v", arch, err)
	}
}

func TestArchiveCanaryIsolationFunnelAndMutationGuards(t *testing.T) {
	ctx := context.Background()
	st, campaignID, _ := archiveFixture(t)

	// Insert a canary flow_session for campaignID; Dump/Archive/Restore must ignore it cleanly.
	now := doctime.Now().UnixMilli()
	_, err := st.db.Exec(
		`INSERT INTO flow_sessions (id, page_token_hash, scenario_id, campaign_id, target_id, current_page_id, started_at, last_active_at) VALUES (?,?,?,?,?, 'page-1', ?, ?)`,
		"flow-canary-1", "flow-hash-canary", "scenario-1", campaignID, "canary_run1_t1", now, now,
	)
	mustOK(t, err)

	dumps, err := dumpCampaignTablesForTest(ctx, st, campaignID)
	mustOK(t, err)
	if len(dumps["flow_sessions"].Rows) != 1 {
		t.Fatalf("dumpCampaignTables included canary flow_session: got %d rows, want 1", len(dumps["flow_sessions"].Rows))
	}

	_, err = st.CompleteCampaignArchive(ctx, campaignID, doctime.Now(), "c.zip", 256, `{}`, expectedCounts(dumps))
	mustOK(t, err)

	// Workspace funnel must exclude targets belonging to the archived campaign (only otherID's 1 target remains).
	wf, err := st.GetWorkspaceFunnel(ctx)
	mustOK(t, err)
	if wf.TargetTotal != 1 {
		t.Fatalf("GetWorkspaceFunnel TargetTotal = %d after archiving 1 of 2 campaigns, want 1", wf.TargetTotal)
	}

	// Archived campaign refuses UpdateCampaign and SetCampaignStatus.
	c, err := st.GetCampaign(ctx, campaignID)
	mustOK(t, err)
	c.Name = "Mutated While Archived"
	if _, err := st.UpdateCampaign(ctx, c); !errors.Is(err, store.ErrCampaignAlreadyArchived) {
		t.Fatalf("UpdateCampaign on archived err = %v, want ErrCampaignAlreadyArchived", err)
	}
	if err := st.SetCampaignStatus(ctx, campaignID, string(domaincampaign.StatusDraft)); !errors.Is(err, store.ErrCampaignAlreadyArchived) {
		t.Fatalf("SetCampaignStatus on archived err = %v, want ErrCampaignAlreadyArchived", err)
	}
	if err := st.SetCampaignStatus(ctx, campaignID, "bogus_status"); err == nil {
		t.Fatal("SetCampaignStatus accepted invalid status")
	}

	// Restore succeeds even when the canary flow_session row was kept or absent.
	mustOK(t, restoreCampaignDataForTest(ctx, st, campaignID, dumps))
}
