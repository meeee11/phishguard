package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"phishguard/internal/doctime"
	"phishguard/internal/payload/model"
)

func TestRunInTxInsideRunInReadTxReturnsError(t *testing.T) {
	ctx, st := context.Background(), openTestStore(t)
	err := st.RunInReadTx(ctx, func(readCtx context.Context) error {
		return st.RunInTx(readCtx, func(txCtx context.Context) error {
			return nil
		})
	})
	if err == nil {
		t.Fatal("expected error when nesting RunInTx inside RunInReadTx")
	}
	if !strings.Contains(err.Error(), "RunInReadTx") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestMigrationV5DeduplicatesRunsAndRestoresDroppedV4Indexes(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "v5_upgrade.db")

	db, err := OpenSQLiteAndMigrate(ctx, dbPath)
	mustOK(t, err)
	dbClosed := false
	t.Cleanup(func() {
		if !dbClosed {
			_ = db.Close()
		}
	})

	// Simulate a DB that finished v4 migration (dropped v4 indexes + missing unique session index + duplicate rows).
	for _, idx := range []string{
		"idx_payload_runs_session",
		"idx_payload_runs_host",
		"idx_payload_observations_run",
		"idx_host_payload_links_payload",
		"idx_beacon_hosts_last_seen",
		"idx_build_records_campaign",
		"idx_build_records_payload",
		"idx_issued_payloads_recipe",
		"idx_issued_payloads_status",
		"idx_issued_payloads_key_status",
		"idx_evidence_links_blob",
	} {
		_, err = db.ExecContext(ctx, "DROP INDEX IF EXISTS "+idx)
		mustOK(t, err)
	}
	now := doctime.Now()
	_, err = db.ExecContext(ctx,
		`INSERT INTO payload_runs(id, payload_id, listener_id, host_id, session_id, source_ip, client_version, started_at, received_at, created_at)
		 VALUES ('run-old', 'p1', 'l1', 'h1', 'sess-dup', '1.1.1.1', 'v4', ?, ?, ?),
		        ('run-new', 'p1', 'l1', 'h1', 'sess-dup', '1.1.1.2', 'v4', ?, ?, ?)`,
		now.UnixMilli()-2000, now.UnixMilli()-2000, now.UnixMilli()-2000,
		now.UnixMilli(), now.UnixMilli(), now.UnixMilli(),
	)
	mustOK(t, err)
	_, err = db.ExecContext(ctx,
		`INSERT INTO payload_observations(id, run_id, payload_id, host_id, instance, module_type, schema_version, data_json, captured_at, created_at)
		 VALUES ('obs-1', 'run-old', 'p1', 'h1', 'sys', 'system.identity', 1, '{}', ?, ?)`,
		now.UnixMilli()-2000, now.UnixMilli()-2000,
	)
	mustOK(t, err)
	_, err = db.ExecContext(ctx,
		`INSERT INTO evidence_blobs(sha256, size_bytes, mime_type, rel_path, ref_count, created_at)
		 VALUES ('deadbeef', 128, 'image/png', 'blobs/de/ad/deadbeef', 1, ?)`,
		now.UnixMilli()-2000,
	)
	mustOK(t, err)
	_, err = db.ExecContext(ctx,
		`INSERT INTO evidence_links(id, payload_id, run_id, host_id, campaign_id, category, name, blob_sha256, pinned, received_at, created_at)
		 VALUES ('evl-1', 'p1', 'run-old', 'h1', '', 'screenshots', 's.png', 'deadbeef', 0, ?, ?)`,
		now.UnixMilli()-2000, now.UnixMilli()-2000,
	)
	mustOK(t, err)
	_, err = db.ExecContext(ctx, `DELETE FROM schema_migrations WHERE version >= 5`)
	mustOK(t, err)
	mustOK(t, db.Close())
	dbClosed = true

	// Re-open with migrations: v5 should repoint child rows, collapse duplicates, and recreate all indexes.
	db2, err := OpenSQLiteAndMigrate(ctx, dbPath)
	mustOK(t, err)
	defer db2.Close()

	var runCount int
	mustOK(t, db2.QueryRowContext(ctx, `SELECT COUNT(*) FROM payload_runs WHERE payload_id='p1' AND session_id='sess-dup'`).Scan(&runCount))
	if runCount != 1 {
		t.Fatalf("expected duplicate payload_runs collapsed to 1 row, got %d", runCount)
	}
	var obsRunID, evRunID string
	mustOK(t, db2.QueryRowContext(ctx, `SELECT run_id FROM payload_observations WHERE id='obs-1'`).Scan(&obsRunID))
	mustOK(t, db2.QueryRowContext(ctx, `SELECT run_id FROM evidence_links WHERE id='evl-1'`).Scan(&evRunID))
	if obsRunID != "run-new" || evRunID != "run-new" {
		t.Fatalf("migration v5 left orphaned child run_ids: obs=%q ev=%q, want run-new", obsRunID, evRunID)
	}

	rows, err := db2.QueryContext(ctx, `SELECT name FROM sqlite_master WHERE type='index'`)
	mustOK(t, err)
	defer rows.Close()
	existing := map[string]bool{}
	for rows.Next() {
		var name string
		mustOK(t, rows.Scan(&name))
		existing[name] = true
	}
	mustOK(t, rows.Err())

	for _, want := range []string{
		"idx_payload_runs_session",
		"idx_payload_runs_host",
		"idx_payload_observations_run",
		"idx_host_payload_links_payload",
		"idx_beacon_hosts_last_seen",
		"idx_build_records_campaign",
		"idx_build_records_payload",
		"idx_issued_payloads_recipe",
		"idx_issued_payloads_status",
		"idx_issued_payloads_key_status",
		"idx_evidence_links_blob",
	} {
		if !existing[want] {
			t.Fatalf("migration v5 failed to recreate index %s", want)
		}
	}
}

func TestMergeHostsPreservesTargetIDAndTimestampBounds(t *testing.T) {
	ctx, st := context.Background(), openTestStore(t)
	t1 := doctime.New(time.Now().UTC().Add(-2 * time.Hour))
	t2 := doctime.New(time.Now().UTC().Add(-1 * time.Hour))
	t3 := doctime.New(time.Now().UTC().Add(-10 * time.Minute))

	dst, err := st.CreateHost(ctx, model.Host{
		Fingerprint: "fp-dst", Hostname: "WIN-DST", Username: "alice", CheckinCount: 2,
	})
	mustOK(t, err)
	src, err := st.CreateHost(ctx, model.Host{
		Fingerprint: "fp-src", Hostname: "WIN-SRC", Domain: "CORP", CheckinCount: 3,
	})
	mustOK(t, err)
	_, err = st.db.ExecContext(ctx, `UPDATE beacon_hosts SET first_seen_at=?, last_seen_at=? WHERE id=?`, t2, t2, dst.ID)
	mustOK(t, err)
	_, err = st.db.ExecContext(ctx, `UPDATE beacon_hosts SET first_seen_at=?, last_seen_at=? WHERE id=?`, t1, t3, src.ID)
	mustOK(t, err)

	merged, err := st.MergeHosts(ctx, dst.ID, src.ID)
	mustOK(t, err)
	if merged.ID != dst.ID {
		t.Fatalf("merged.ID = %q, want %q", merged.ID, dst.ID)
	}
	if merged.FirstSeenAt.UnixMilli() != t1.UnixMilli() {
		t.Fatalf("FirstSeenAt = %d, want min %d", merged.FirstSeenAt.UnixMilli(), t1.UnixMilli())
	}
	if merged.LastSeenAt.UnixMilli() != t3.UnixMilli() {
		t.Fatalf("LastSeenAt = %d, want max %d", merged.LastSeenAt.UnixMilli(), t3.UnixMilli())
	}
	if merged.CheckinCount != 5 {
		t.Fatalf("CheckinCount = %d, want 5", merged.CheckinCount)
	}
	if _, err := st.GetHost(ctx, src.ID); err == nil {
		t.Fatal("expected source host to be deleted after merge")
	}
}

func TestSetEvidencePinnedCapsUnboundManualPayload(t *testing.T) {
	ctx, st := context.Background(), openTestStore(t)
	host, err := st.CreateHost(ctx, model.Host{Fingerprint: "fp-pin", Hostname: "PIN-HOST"})
	mustOK(t, err)
	mustOK(t, st.IssuePayload(ctx, model.IssuedPayload{
		PayloadID: "manual-payload-01", Source: "manual", Status: "active", KeyID: "k1",
	}, nil))
	now := doctime.Now()
	for i := 0; i <= maxPinnedPerCampaignFiles; i++ {
		blobHash := fmt.Sprintf("%064x", i+1)
		evID := fmt.Sprintf("ev-%03d", i)
		mustOK(t, st.InsertEvidenceBlobAndLink(ctx, model.EvidenceBlob{
			SHA256: blobHash, RelPath: blobHash, SizeBytes: 128, MimeType: "image/png", CreatedAt: now,
		}, model.EvidenceLink{
			ID: evID, PayloadID: "manual-payload-01", HostID: host.ID, Category: "screenshots",
			Name: fmt.Sprintf("s%d.png", i), BlobSHA256: blobHash, ReceivedAt: now, CreatedAt: now,
		}))
		err = st.SetEvidencePinned(ctx, evID, true)
		if i < maxPinnedPerCampaignFiles && err != nil {
			t.Fatalf("pin #%d failed unexpectedly: %v", i, err)
		}
		if i == maxPinnedPerCampaignFiles && err == nil {
			t.Fatalf("expected pin #%d (over manual payload cap %d) to fail", i, maxPinnedPerCampaignFiles)
		}
	}
}

func TestReviveTargetResetsDenormalizedCounters(t *testing.T) {
	ctx, st := context.Background(), openTestStore(t)
	camp, err := st.CreateCampaign(ctx, Campaign{Name: "revive-camp", Status: "draft"})
	mustOK(t, err)
	_, err = st.AddTargets(ctx, camp.ID, []string{"revive@x.test"})
	mustOK(t, err)
	targets, _, err := st.ListTargets(ctx, camp.ID, 1, 10)
	mustOK(t, err)
	tid := targets[0].ID

	mustOK(t, st.WriteCampaignEvent(ctx, CampaignEvent{
		CampaignID: camp.ID, TargetID: tid, EventType: "link_clicked", CreatedAt: doctime.Now(),
	}))
	nowMs := doctime.Now().UnixMilli()
	_, err = st.db.ExecContext(ctx,
		`UPDATE campaign_targets
		 SET first_opened_at=?, first_clicked_at=?, first_submitted_at=?, open_count=2, click_count=1, submit_count=1,
		     dwell_ms=4200, last_ua='Chrome', send_status='sent', status='removed'
		 WHERE id=?`,
		nowMs, nowMs, nowMs, tid,
	)
	mustOK(t, err)

	added, err := st.AddTargets(ctx, camp.ID, []string{"revive@x.test"})
	mustOK(t, err)
	if added != 1 {
		t.Fatalf("expected removed sent target to be revived (added=1), got %d", added)
	}

	var openedAt, clickedAt, submittedAt, dwellMs sql.NullInt64
	var openCount, clickCount, submitCount, evCount int
	var lastUA string
	mustOK(t, st.db.QueryRowContext(ctx,
		`SELECT first_opened_at, first_clicked_at, first_submitted_at, open_count, click_count, submit_count, dwell_ms, last_ua FROM campaign_targets WHERE id=?`, tid,
	).Scan(&openedAt, &clickedAt, &submittedAt, &openCount, &clickCount, &submitCount, &dwellMs, &lastUA))
	if openedAt.Valid || clickedAt.Valid || submittedAt.Valid || openCount != 0 || clickCount != 0 || submitCount != 0 || dwellMs.Int64 != 0 || lastUA != "" {
		t.Fatalf("revived target retained stale denormalized fields: opened=%v clicked=%v submitted=%v counts=(%d,%d,%d) dwell=%d ua=%q",
			openedAt, clickedAt, submittedAt, openCount, clickCount, submitCount, dwellMs.Int64, lastUA)
	}
	mustOK(t, st.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM campaign_events WHERE campaign_id=? AND target_id=?`, camp.ID, tid).Scan(&evCount))
	if evCount != 0 {
		t.Fatalf("expected historical campaign_events cleared on target revive, got %d", evCount)
	}
}

func TestMigrationV6DropsHostMergeConflictsAndConfidenceColumn(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "v6_upgrade.db")

	db, err := OpenSQLiteAndMigrate(ctx, dbPath)
	mustOK(t, err)
	dbClosed := false
	t.Cleanup(func() {
		if !dbClosed {
			_ = db.Close()
		}
	})

	// Simulate an existing v5 DB that still has host_merge_conflicts and host_identities.confidence.
	_, err = db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS host_merge_conflicts (
		id TEXT PRIMARY KEY, kind TEXT NOT NULL, value_hash TEXT NOT NULL,
		host_id TEXT NOT NULL, other_host_id TEXT NOT NULL, resolver_version TEXT NOT NULL,
		detail_json TEXT NOT NULL DEFAULT '{}', created_at INTEGER NOT NULL)`)
	mustOK(t, err)
	_, err = db.ExecContext(ctx, `ALTER TABLE host_identities ADD COLUMN confidence REAL NOT NULL DEFAULT 1.0`)
	mustOK(t, err)
	_, err = db.ExecContext(ctx, `DELETE FROM schema_migrations WHERE version >= 6`)
	mustOK(t, err)
	mustOK(t, db.Close())
	dbClosed = true

	db2, err := OpenSQLiteAndMigrate(ctx, dbPath)
	mustOK(t, err)
	defer db2.Close()

	var conflictTables int
	mustOK(t, db2.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='host_merge_conflicts'`).Scan(&conflictTables))
	if conflictTables != 0 {
		t.Fatalf("expected host_merge_conflicts dropped by migration v6, got %d", conflictTables)
	}
	rows, err := db2.QueryContext(ctx, `PRAGMA table_info(host_identities)`)
	mustOK(t, err)
	defer rows.Close()
	for rows.Next() {
		var cid, notnull, pk int
		var name, ctype string
		var dflt sql.NullString
		mustOK(t, rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk))
		if strings.EqualFold(name, "confidence") {
			t.Fatal("expected host_identities.confidence dropped by migration v6")
		}
	}
	mustOK(t, rows.Err())
}

func TestEvidenceQuotaIncludesPinnedBytesAndConfiguredLimits(t *testing.T) {
	ctx, st := context.Background(), openTestStore(t)
	host, err := st.CreateHost(ctx, model.Host{Fingerprint: "fp-quota", Hostname: "QUOTA-HOST"})
	mustOK(t, err)
	mustOK(t, st.IssuePayload(ctx, model.IssuedPayload{
		PayloadID: "quota-payload-01", Source: "manual", Status: "active", KeyID: "k1",
	}, nil))
	now := doctime.Now()
	b1 := fmt.Sprintf("%064x", 101)
	b2 := fmt.Sprintf("%064x", 102)
	mustOK(t, st.InsertEvidenceBlobAndLink(ctx, model.EvidenceBlob{
		SHA256: b1, RelPath: b1, SizeBytes: 256, MimeType: "image/png", CreatedAt: now,
	}, model.EvidenceLink{
		ID: "ev-q1", PayloadID: "quota-payload-01", HostID: host.ID, Category: "screenshots",
		Name: "a.png", BlobSHA256: b1, ReceivedAt: now, CreatedAt: now,
	}))
	mustOK(t, st.InsertEvidenceBlobAndLink(ctx, model.EvidenceBlob{
		SHA256: b2, RelPath: b2, SizeBytes: 512, MimeType: "image/png", CreatedAt: now,
	}, model.EvidenceLink{
		ID: "ev-q2", PayloadID: "quota-payload-01", HostID: host.ID, Category: "screenshots",
		Name: "b.png", BlobSHA256: b2, ReceivedAt: now, CreatedAt: now,
	}))
	mustOK(t, st.SetEvidencePinned(ctx, "ev-q1", true))

	q, err := st.EvidenceQuota(ctx)
	mustOK(t, err)
	if q.Files != 2 || q.PinnedFiles != 1 || q.Bytes != 768 || q.PinnedBytes != 256 {
		t.Fatalf("unexpected quota counts/bytes: %+v", q)
	}
	if q.MaxBytes != maxEvidenceGlobalBytes || q.MaxPinnedGlobalFiles != maxPinnedGlobalFiles ||
		q.MaxPinnedGlobalBytes != maxPinnedGlobalBytes || q.MaxPinnedPerCampaignFiles != maxPinnedPerCampaignFiles ||
		q.MaxPinnedPerCampaignBytes != maxPinnedPerCampaignBytes {
		t.Fatalf("unexpected quota limits: %+v", q)
	}
}
