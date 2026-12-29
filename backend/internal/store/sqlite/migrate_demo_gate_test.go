package sqlite

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"phishguard/internal/payload/model"
)

func copyFileForTest(t *testing.T, src, dst string) {
	t.Helper()
	in, err := os.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	if _, err := io.Copy(out, in); err != nil {
		t.Fatal(err)
	}
}

func demoDBMigrationPath(t *testing.T) string {
	t.Helper()
	if env := strings.TrimSpace(os.Getenv("PHISHGUARD_DEMO_DB")); env != "" {
		return env
	}
	dataDir := filepath.Join("..", "..", "..", "data")
	// Stage-0 backups (pre-v4) are the intended migration drill source. Pick the
	// newest backup which has not applied schema version 4 yet.
	backups, _ := filepath.Glob(filepath.Join(dataDir, "phishguard.db.pre-migrate-*.bak"))
	sort.Sort(sort.Reverse(sort.StringSlice(backups)))
	candidates := append(backups, filepath.Join(dataDir, "phishguard.db"))
	for _, cand := range candidates {
		if _, err := os.Stat(cand); err != nil {
			continue
		}
		db, err := sql.Open(SQLiteDriverName, "file:"+filepath.ToSlash(cand)+"?mode=ro")
		if err != nil {
			continue
		}
		var n int
		_ = db.QueryRow(`SELECT COUNT(*) FROM schema_migrations WHERE version >= 4`).Scan(&n)
		_ = db.Close()
		if n == 0 {
			return cand
		}
	}
	return ""
}

// TestRealDemoBackupMigrationGate validates the zero-write preflight and full
// one-shot v4 migration against the real demo database backup committed in
// stage 0, including foreign-key integrity and per-campaign queries for
// historical campaigns, hosts and evidence. It skips cleanly when no pre-v4
// demo database is present in the workspace.
func TestRealDemoBackupMigrationGate(t *testing.T) {
	src := demoDBMigrationPath(t)
	if src == "" {
		t.Skip("no pre-v4 demo database/backup available")
	}
	ctx := context.Background()
	tmp := t.TempDir()
	dst := filepath.Join(tmp, "demo-migration.db")
	copyFileForTest(t, src, dst)

	pre, err := sql.Open(SQLiteDriverName, dst)
	if err != nil {
		t.Fatal(err)
	}
	countTable := func(db *sql.DB, table string) int {
		t.Helper()
		var n int
		if err := db.QueryRow(`SELECT COUNT(*) FROM "` + table + `"`).Scan(&n); err != nil {
			t.Fatalf("count %s: %v", table, err)
		}
		return n
	}
	preCampaigns := countTable(pre, "campaigns")
	preHosts := countTable(pre, "beacon_hosts")
	preEvidence := countTable(pre, "beacon_evidence")
	preRecipes := countTable(pre, "build_recipes")
	preBuilds := countTable(pre, "payload_builds")
	preIssued := countTable(pre, "issued_payloads")
	preLinks := countTable(pre, "host_payload_links")
	var preCampaignIDs []string
	rows, err := pre.Query(`SELECT id FROM campaigns ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		preCampaignIDs = append(preCampaignIDs, id)
	}
	rows.Close()
	if preCampaigns == 0 || preHosts == 0 {
		_ = pre.Close()
		t.Skipf("demo database %s lacks historical campaigns/hosts (%d/%d)", src, preCampaigns, preHosts)
	}

	// Dry-run preflight executes before any schema write.
	if err := preflightV4Migration(ctx, pre); err != nil {
		_ = pre.Close()
		t.Fatalf("demo preflight failed: %v", err)
	}
	var v4Tables int
	if err := pre.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name IN ('behavior_profiles','evidence_blobs','host_identities')`).Scan(&v4Tables); err != nil {
		t.Fatal(err)
	}
	if v4Tables != 0 {
		t.Fatalf("preflight wrote v4 tables (%d) — must be zero-write", v4Tables)
	}
	if err := pre.Close(); err != nil {
		t.Fatal(err)
	}

	db, err := OpenSQLiteAndMigrate(ctx, dst)
	if err != nil {
		t.Fatalf("formal v4 migration failed on %s: %v", src, err)
	}
	defer db.Close()
	st := New(db)

	// 0 foreign-key violations after migration.
	fkRows, err := db.QueryContext(ctx, `PRAGMA foreign_key_check`)
	if err != nil {
		t.Fatal(err)
	}
	fkViolations := 0
	for fkRows.Next() {
		fkViolations++
	}
	fkRows.Close()
	if fkViolations != 0 {
		t.Fatalf("foreign_key_check reported %d violation(s)", fkViolations)
	}

	// Historical campaigns and their bound recipes must survive with intact IDs.
	campaigns, total, err := st.ListCampaigns(ctx, "", "", 1, 200)
	if err != nil || total != preCampaigns || len(campaigns) != preCampaigns {
		t.Fatalf("campaign list after migration: total=%d len=%d want=%d err=%v", total, len(campaigns), preCampaigns, err)
	}
	for _, c := range campaigns {
		if _, err := st.GetCampaign(ctx, c.ID); err != nil {
			t.Fatalf("campaign %s missing after migration: %v", c.ID, err)
		}
		if c.BuildRecipeID != "" {
			if _, err := st.GetRecipe(ctx, c.BuildRecipeID); err != nil {
				t.Fatalf("campaign %s build_recipe_id %s broken: %v", c.ID, c.BuildRecipeID, err)
			}
		}
	}
	recipes, _, err := st.ListRecipes(ctx, "", 1, 200)
	if err != nil || len(recipes) != preRecipes {
		t.Fatalf("recipe count after migration: got=%d want=%d err=%v", len(recipes), preRecipes, err)
	}
	for _, r := range recipes {
		if _, err := st.GetProfile(ctx, model.KindBehavior, r.Refs.Behavior.ID); err != nil {
			t.Fatalf("recipe %s behavior ref broken: %v", r.ID, err)
		}
		if _, err := st.GetProfile(ctx, model.KindPackaging, r.Refs.Packaging.ID); err != nil {
			t.Fatalf("recipe %s packaging ref broken: %v", r.ID, err)
		}
		if r.Refs.Transport != nil {
			if _, err := st.GetProfile(ctx, model.KindTransport, r.Refs.Transport.ID); err != nil {
				t.Fatalf("recipe %s transport ref broken: %v", r.ID, err)
			}
		}
	}

	// Historical hosts are queryable both globally and filtered by each campaign.
	_, hostTotal, err := st.QueryHosts(ctx, model.HostQuery{Page: 1, PageSize: 200})
	if err != nil || hostTotal != preHosts {
		t.Fatalf("host total after migration = %d want %d err=%v", hostTotal, preHosts, err)
	}
	sumCampaignHosts := 0
	for _, cid := range preCampaignIDs {
		_, htotal, herr := st.QueryHosts(ctx, model.HostQuery{Page: 1, PageSize: 200, CampaignID: cid})
		if herr != nil {
			t.Fatalf("host query by campaign %s: %v", cid, herr)
		}
		_, etotal, eerr := st.QueryEvidence(ctx, model.EvidenceQuery{Page: 1, PageSize: 200, CampaignID: cid})
		if eerr != nil {
			t.Fatalf("evidence query by campaign %s: %v", cid, eerr)
		}
		_, _, rerr := st.QueryRuns(ctx, model.RunQuery{Page: 1, PageSize: 200, CampaignID: cid})
		if rerr != nil {
			t.Fatalf("run query by campaign %s: %v", cid, rerr)
		}
		_, _, oerr := st.QueryObservations(ctx, model.ObservationQuery{Page: 1, PageSize: 200, CampaignID: cid})
		if oerr != nil {
			t.Fatalf("observation query by campaign %s: %v", cid, oerr)
		}
		sumCampaignHosts += htotal
		if etotal > preEvidence {
			t.Fatalf("campaign %s evidence total %d exceeds demo evidence %d", cid, etotal, preEvidence)
		}
	}
	if sumCampaignHosts > preHosts {
		t.Fatalf("per-campaign host sums %d exceed distinct hosts %d", sumCampaignHosts, preHosts)
	}
	var evidenceTotal int
	if err := db.QueryRow(`SELECT COUNT(*) FROM evidence_links`).Scan(&evidenceTotal); err != nil {
		t.Fatal(err)
	}
	if evidenceTotal != preEvidence {
		t.Fatalf("evidence link count after migration = %d want %d", evidenceTotal, preEvidence)
	}
	var buildTotal int
	if err := db.QueryRow(`SELECT COUNT(*) FROM build_records`).Scan(&buildTotal); err != nil {
		t.Fatal(err)
	}
	if buildTotal < preBuilds {
		t.Fatalf("build records after migration = %d < legacy %d", buildTotal, preBuilds)
	}
	var issuedTotal int
	if err := db.QueryRow(`SELECT COUNT(*) FROM issued_payloads`).Scan(&issuedTotal); err != nil {
		t.Fatal(err)
	}
	if issuedTotal != preIssued {
		t.Fatalf("issued payloads after migration = %d want %d", issuedTotal, preIssued)
	}
	// Legacy tables must be gone, listeners forced stopped, builtin transports seeded.
	for _, tbl := range []string{"agent_profiles", "delivery_profiles", "beacon_evidence", "payload_replay_sessions"} {
		if ok, err := tableExists(ctx, db, tbl); err != nil || ok {
			t.Fatalf("legacy table %s still present (ok=%v err=%v)", tbl, ok, err)
		}
	}
	for _, id := range []string{model.BuiltinTransportRawID, model.BuiltinTransportJSONID, model.BuiltinTransportFormID} {
		if _, err := st.GetProfile(ctx, model.KindTransport, id); err != nil {
			t.Fatalf("builtin transport %s missing: %v", id, err)
		}
	}
	listeners, _, err := st.ListListeners(ctx, "", 1, 200)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range listeners {
		if l.Status != model.ListenerStopped {
			t.Fatalf("legacy listener %s was not stopped: %s", l.ID, l.Status)
		}
	}
	var v4Applied int
	if err := db.QueryRow(`SELECT COUNT(*) FROM schema_migrations WHERE version = 4 AND name = 'payload_v4_architecture'`).Scan(&v4Applied); err != nil || v4Applied != 1 {
		t.Fatalf("schema_migrations v4 row missing: %d err=%v", v4Applied, err)
	}
	t.Logf("real demo migration gate OK: source=%s campaigns=%d recipes=%d hosts=%d links=%d evidence=%d builds=%d issued=%d fk_violations=%d",
		filepath.Base(src), preCampaigns, preRecipes, preHosts, preLinks, preEvidence, preBuilds, preIssued, fkViolations)
}

// TestDemoBackupHistoricalTelemetryCampaignQueries verifies the deterministic
// migration mapping for legacy telemetry rows on a copy of the real demo
// backup, then proves historical host/run/observation/evidence rows are
// queryable by campaign id after migration (including evidence CAS move and
// issued_payloads campaign backfill).
func TestDemoBackupHistoricalTelemetryCampaignQueries(t *testing.T) {
	src := demoDBMigrationPath(t)
	if src == "" {
		t.Skip("no pre-v4 demo database/backup available")
	}
	ctx := context.Background()
	tmp := t.TempDir()
	dst := filepath.Join(tmp, "demo-telemetry.db")
	evidenceDir := filepath.Join(tmp, "evidence")
	copyFileForTest(t, src, dst)

	raw, err := sql.Open(SQLiteDriverName, dst)
	if err != nil {
		t.Fatal(err)
	}
	var campaignID, hostID string
	if err := raw.QueryRow(`SELECT id FROM campaigns ORDER BY id LIMIT 1`).Scan(&campaignID); err != nil {
		_ = raw.Close()
		t.Fatal(err)
	}
	if err := raw.QueryRow(`SELECT id FROM beacon_hosts ORDER BY id LIMIT 1`).Scan(&hostID); err != nil {
		_ = raw.Close()
		t.Fatal(err)
	}
	now := time.Now().UnixMilli()
	payloadID := "11111111111111111111111111111111"
	runID := "run-demo-gate-1"
	obsID := "obs-demo-gate-1"
	evID := "ev-demo-gate-1"
	evData := []byte("demo-gate-evidence-bytes")
	evSum := sha256.Sum256(evData)
	evSHA := hex.EncodeToString(evSum[:])
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := raw.ExecContext(ctx, q, args...); err != nil {
			_ = raw.Close()
			t.Fatalf("seed demo telemetry: %v", err)
		}
	}
	exec(`INSERT INTO issued_payloads (payload_id, build_id, recipe_id, campaign_id, target_id, target_label, source, key_id, output_kind, artifact_filename, artifact_sha256, status, created_at) VALUES (?, ?, ?, ?, ?, ?, 'manual', 'legacy-key', 'exe', 'old.exe', 'sha', 'active', ?)`,
		payloadID, "build-demo-gate-1", "recipe-demo-gate-1", campaignID, "target-demo-gate-1", "victim@example.test", now)
	exec(`INSERT INTO host_payload_links (host_id, payload_id, campaign_id, target_id, target_label, first_seen_at, last_seen_at, checkin_count) VALUES (?, ?, ?, ?, ?, ?, ?, 1)`,
		hostID, payloadID, campaignID, "target-demo-gate-1", "victim@example.test", now, now)
	exec(`INSERT INTO payload_runs (id, payload_id, listener_id, host_id, session_id, source_ip, client_version, started_at, received_at, created_at) VALUES (?, ?, '', ?, 'session-demo', '192.0.2.10', 'v2', ?, ?, ?)`,
		runID, payloadID, hostID, now, now, now)
	exec(`INSERT INTO payload_observations (id, run_id, payload_id, host_id, instance, module_type, schema_version, data_json, captured_at, created_at) VALUES (?, ?, ?, ?, 'id', 'system.identity', 1, '{"hostname":"demo"}', ?, ?)`,
		obsID, runID, payloadID, hostID, now, now)
	exec(`INSERT INTO beacon_evidence (id, payload_id, run_id, host_id, category, name, storage_name, content_type, size_bytes, sha256, received_at, created_at) VALUES (?, ?, ?, ?, 'screenshots', 'demo-gate.jpg', 'demo-gate.jpg', 'image/jpeg', ?, ?, ?, ?)`,
		evID, payloadID, runID, hostID, len(evData), evSHA, now, now)
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
	legacyPath := filepath.Join(evidenceDir, "screenshots", payloadID, "demo-gate.jpg")
	if err := os.MkdirAll(filepath.Dir(legacyPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacyPath, evData, 0o600); err != nil {
		t.Fatal(err)
	}

	db, err := OpenSQLiteAndMigrate(ctx, dst)
	if err != nil {
		t.Fatalf("migrate seeded demo copy: %v", err)
	}
	defer db.Close()
	st := New(db)
	if moved, err := st.MigrateLegacyEvidenceCAS(ctx, evidenceDir); err != nil || moved != 1 {
		t.Fatalf("MigrateLegacyEvidenceCAS = %d, %v", moved, err)
	}

	hosts, hostTotal, err := st.QueryHosts(ctx, model.HostQuery{Page: 1, PageSize: 50, CampaignID: campaignID})
	if err != nil || hostTotal < 1 || len(hosts) == 0 {
		t.Fatalf("historical hosts query by campaign %s: total=%d len=%d err=%v", campaignID, hostTotal, len(hosts), err)
	}
	evidence, evTotal, err := st.QueryEvidence(ctx, model.EvidenceQuery{Page: 1, PageSize: 50, CampaignID: campaignID})
	if err != nil || evTotal != 1 || len(evidence) != 1 || evidence[0].Name != "demo-gate.jpg" || evidence[0].CampaignID != campaignID {
		t.Fatalf("historical evidence query by campaign %s: total=%d rows=%+v err=%v", campaignID, evTotal, evidence, err)
	}
	if _, err := os.Stat(filepath.Join(evidenceDir, filepath.FromSlash(evidence[0].StorageName))); err != nil {
		t.Fatalf("migrated evidence CAS blob missing: %v", err)
	}
	runs, runTotal, err := st.QueryRuns(ctx, model.RunQuery{Page: 1, PageSize: 50, CampaignID: campaignID})
	if err != nil || runTotal < 1 || len(runs) == 0 || runs[0].HostID != hostID {
		t.Fatalf("historical runs query by campaign %s: total=%d len=%d err=%v", campaignID, runTotal, len(runs), err)
	}
	obs, obsTotal, err := st.QueryObservations(ctx, model.ObservationQuery{Page: 1, PageSize: 50, CampaignID: campaignID})
	if err != nil || obsTotal < 1 || len(obs) == 0 {
		t.Fatalf("historical observations query by campaign %s: total=%d len=%d err=%v", campaignID, obsTotal, len(obs), err)
	}
	issued, err := st.GetIssuedPayload(ctx, payloadID)
	if err != nil || issued.Status != model.PayloadExpired || issued.CampaignID != campaignID {
		t.Fatalf("legacy issued payload migration: %+v err=%v", issued, err)
	}
	t.Logf("demo campaign telemetry query gate OK: campaign=%s hosts=%d runs=%d observations=%d evidence=%d cas=%s",
		campaignID, hostTotal, runTotal, obsTotal, evTotal, evidence[0].StorageName)
}
