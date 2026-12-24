package sqlite

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fishtool/internal/doctime"
	"fishtool/internal/payload/model"
)

func doNowMilli() int64 { return doctime.Now().UnixMilli() }

func TestV4MigrationConvertsLegacyDataAndEvidenceCAS(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "legacy.db")
	db, err := sql.Open(SQLiteDriverName, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	stmts, err := splitSQLStatements(schemaSQL)
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range stmts {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			t.Fatalf("apply legacy schema: %v", err)
		}
	}
	if _, err := db.ExecContext(ctx, schemaMigrationsSQL); err != nil {
		t.Fatal(err)
	}
	now := doNowMilli()
	if _, err := db.ExecContext(ctx, `INSERT INTO schema_migrations (version, name, checksum, applied_at) VALUES (1, ?, ?, ?)`, baselineMigrationName, schemaChecksum(schemaSQL), now); err != nil {
		t.Fatal(err)
	}
	for _, m := range incrementalMigrations {
		if m.Version >= 4 {
			break
		}
		if _, err := db.ExecContext(ctx, `INSERT INTO schema_migrations (version, name, checksum, applied_at) VALUES (?, ?, ?, ?)`, m.Version, m.Name, schemaChecksum(m.SQL), now); err != nil {
			t.Fatal(err)
		}
	}

	legacyCfg := map[string]any{
		"schema_version": 1, "arch": "x64",
		"modules": []map[string]any{{"id": "id", "type": "system.identity", "fields": []string{"hostname", "username"}}},
		"actions": []map[string]any{
			{"type": "collect", "params": map[string]any{"instances": []string{"id"}}, "when": "has_desktop"},
			{"type": "send", "params": map[string]any{"what": "events"}},
		},
		"wire": map[string]any{
			"transport": "https_post", "method": "POST", "path": "/old/callback",
			"content_type": "application/json", "body_format": "json", "user_agent": "OldUA",
		},
		"runtime":    map[string]any{"execution_timeout_sec": 30},
		"executable": map[string]any{"icon_attachment_id": "icon-1", "strip_manifest": true},
	}
	cfgJSON, _ := json.Marshal(legacyCfg)
	deliveryCfg, _ := json.Marshal(map[string]any{
		"schema_version": 1, "entry": "exe",
		"nodes": []map[string]any{{"id": "exe", "type": "executable", "filename": "old.exe"}},
	})
	mustExec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, q, args...); err != nil {
			t.Fatalf("legacy seed: %v", err)
		}
	}
	mustExec(`INSERT INTO beacon_listeners (id, name, bind_addr, callback_host, port, status, created_at, updated_at) VALUES ('l-1','L','127.0.0.1','127.0.0.1',9443,'running',?,?)`, now, now)
	mustExec(`INSERT INTO agent_profiles (id, name, description, revision, schema_version, arch, config_json, created_at, updated_at) VALUES ('ap-1','Old Agent','desc',2,1,'x64',?,?,?)`, string(cfgJSON), now, now)
	mustExec(`INSERT INTO delivery_profiles (id, name, description, revision, schema_version, config_json, created_at, updated_at) VALUES ('dp-1','Old Delivery','d',1,1,?,?,?)`, string(deliveryCfg), now, now)
	mustExec(`INSERT INTO build_recipes (id, name, description, revision, listener_id, callback_host, callback_port, arch, agent_profile_id, agent_profile_revision, delivery_profile_id, delivery_profile_revision, output_name, created_at, updated_at) VALUES ('rec-1','Old Recipe','',3,'l-1','127.0.0.1',9443,'x64','ap-1',2,'dp-1',1,'old.exe',?,?)`, now, now)
	mustExec(`INSERT INTO payload_builds (id, recipe_id, recipe_revision, agent_profile_id, agent_profile_revision, delivery_profile_id, delivery_profile_revision, arch, build_kind, campaign_id, target_id, target_label, payload_id, result, error_message, duration_ms, stage_timings_json, snapshot_json, output_kind, artifact_filename, artifact_sha256, manifest_json, created_at) VALUES ('build-1','rec-1',3,'ap-1',2,'dp-1',1,'x64','target','camp-1','t-1','victim@example.test','0123456789abcdef0123456789abcdef','success','',12,'{}','{}','exe','old.exe','sha','{}',?)`, now)
	mustExec(`INSERT INTO issued_payloads (payload_id, build_id, recipe_id, campaign_id, target_id, target_label, source, key_id, output_kind, artifact_filename, artifact_sha256, manifest_json, agent_snapshot_json, delivery_snapshot_json, artifact_password, status, created_at) VALUES ('0123456789abcdef0123456789abcdef','build-1','rec-1','camp-1','t-1','victim@example.test','manual','oldkey','exe','old.exe','sha','{}',?,?,'','active',?)`, string(cfgJSON), string(deliveryCfg), now)
	mustExec(`INSERT INTO beacon_hosts (id, fingerprint, hostname, username, domain, os_version, mac_addresses, internal_ips, public_ip, first_seen_at, last_seen_at, checkin_count, created_at, updated_at) VALUES ('host-1','old-host|AA:BB','old-host','alice','ACME','Windows', 'AA:BB','10.0.0.1','1.2.3.4',?,?,1,?,?)`, now, now, now, now)
	mustExec(`INSERT INTO host_payload_links (host_id, payload_id, campaign_id, target_id, target_label, first_seen_at, last_seen_at, checkin_count) VALUES ('host-1','0123456789abcdef0123456789abcdef','camp-1','t-1','victim@example.test',?,?,1)`, now, now)
	mustExec(`INSERT INTO payload_runs (id, payload_id, listener_id, host_id, session_id, source_ip, client_version, started_at, received_at, created_at) VALUES ('run-1','0123456789abcdef0123456789abcdef','l-1','host-1','session','1.2.3.4','v2',?,?,?)`, now, now, now)
	mustExec(`INSERT INTO payload_observations (id, run_id, payload_id, host_id, instance, module_type, schema_version, data_json, captured_at, created_at) VALUES ('obs-1','run-1','0123456789abcdef0123456789abcdef','host-1','id','system.identity',1,'{}',?,?)`, now, now)
	evData := []byte("legacy-evidence-bytes")
	evSum := sha256.Sum256(evData)
	evSHA := hex.EncodeToString(evSum[:])
	mustExec(`INSERT INTO beacon_evidence (id, payload_id, run_id, host_id, category, name, storage_name, content_type, size_bytes, sha256, received_at, created_at) VALUES ('ev-1','0123456789abcdef0123456789abcdef','run-1','host-1','screenshots','shot.jpg','shot.jpg','image/jpeg',?,?,?,?)`, len(evData), evSHA, now, now)
	mustExec(`INSERT INTO payload_replay_sessions (payload_id, session_id, max_seq, updated_at) VALUES ('0123456789abcdef0123456789abcdef',?,5,?)`, []byte("session1"), now)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	db, err = OpenSQLiteAndMigrate(ctx, dbPath)
	if err != nil {
		t.Fatalf("migrate legacy db: %v", err)
	}
	defer db.Close()
	st := New(db)

	// Builtin transports seeded.
	for _, id := range []string{model.BuiltinTransportRawID, model.BuiltinTransportJSONID, model.BuiltinTransportFormID} {
		if _, err := st.GetProfile(ctx, model.KindTransport, id); err != nil {
			t.Fatalf("builtin transport %s missing: %v", id, err)
		}
	}
	behavior, err := st.GetProfile(ctx, model.KindBehavior, "ap-1")
	if err != nil {
		t.Fatalf("migrated behavior missing: %v", err)
	}
	var bp model.BehaviorProfile
	if err := json.Unmarshal([]byte(behavior.ConfigJSON), &bp); err != nil {
		t.Fatal(err)
	}
	if bp.SchemaVersion != 4 || len(bp.Actions) != 2 || bp.Actions[0].When == nil || bp.Actions[0].When.Op != "eq" {
		t.Fatalf("behavior migration mismatch: %+v", bp)
	}
	recipe, err := st.GetRecipe(ctx, "rec-1")
	if err != nil {
		t.Fatalf("migrated recipe missing: %v", err)
	}
	if recipe.Refs.Behavior.ID != "ap-1" || recipe.Refs.Behavior.Revision != 1 || recipe.Refs.Behavior.Pin != "pinned" ||
		recipe.Refs.Transport == nil || recipe.Endpoint.ListenerID != "l-1" {
		t.Fatalf("recipe migration mismatch: %+v", recipe)
	}
	if !strings.HasPrefix(recipe.Refs.Transport.ID, "tp-mig-") {
		t.Fatalf("migrated transport id not deterministic hash id: %+v", recipe.Refs.Transport)
	}
	transport, err := st.GetProfile(ctx, model.KindTransport, recipe.Refs.Transport.ID)
	if err != nil {
		t.Fatalf("migrated transport missing: %v", err)
	}
	var tp model.TransportProfile
	_ = json.Unmarshal([]byte(transport.ConfigJSON), &tp)
	if tp.Codec != "json_b64" || tp.Path != "/old/callback" || tp.UserAgent != "OldUA" {
		t.Fatalf("transport migration mismatch: %+v", tp)
	}
	if !strings.HasPrefix(recipe.Refs.Packaging.ID, "pp-mig-") {
		t.Fatalf("migrated packaging id not deterministic hash id: %+v", recipe.Refs.Packaging)
	}
	if _, err := st.GetProfile(ctx, model.KindPackaging, recipe.Refs.Packaging.ID); err != nil {
		t.Fatalf("migrated packaging missing: %v", err)
	}
	if _, err := st.GetBuildRecord(ctx, "build-1"); err != nil {
		t.Fatalf("migrated build missing: %v", err)
	}
	issued, err := st.GetIssuedPayload(ctx, "0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatalf("migrated issued payload missing: %v", err)
	}
	if issued.Status != model.PayloadExpired || issued.CampaignID != "camp-1" {
		t.Fatalf("issued migration mismatch: %+v", issued)
	}
	host, err := st.GetHost(ctx, "host-1")
	if err != nil {
		t.Fatalf("host missing: %v", err)
	}
	composites, err := st.ListHostIdentityHashes(ctx, host.ID, "composite")
	if err != nil || len(composites) != 1 {
		t.Fatalf("host identity backfill missing: %v %v", composites, err)
	}
	listener, err := st.GetListener(ctx, "l-1")
	if err != nil || listener.CodecMode != "auto" || listener.Status != model.ListenerStopped {
		t.Fatalf("listener migration mismatch: %+v err=%v", listener, err)
	}
	ev, ok, err := st.GetEvidence(ctx, "ev-1")
	if err != nil || !ok || ev.CampaignID != "camp-1" {
		t.Fatalf("evidence migration mismatch: %+v ok=%v err=%v", ev, ok, err)
	}
	// Legacy evidence file is moved into CAS by the startup migrator.
	legacyPath := filepath.Join(dir, "evidence", "screenshots", "0123456789abcdef0123456789abcdef", "shot.jpg")
	if err := os.MkdirAll(filepath.Dir(legacyPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacyPath, evData, 0o600); err != nil {
		t.Fatal(err)
	}
	n, err := st.MigrateLegacyEvidenceCAS(ctx, filepath.Join(dir, "evidence"))
	if err != nil || n != 1 {
		t.Fatalf("MigrateLegacyEvidenceCAS = %d, %v", n, err)
	}
	ev2, ok, err := st.GetEvidence(ctx, "ev-1")
	if err != nil || !ok || !strings.HasPrefix(ev2.StorageName, "blobs/") {
		t.Fatalf("migrated evidence path = %+v err=%v", ev2, err)
	}
	blobPath := filepath.Join(dir, "evidence", filepath.FromSlash(ev2.StorageName))
	if got, err := os.ReadFile(blobPath); err != nil || string(got) != string(evData) {
		t.Fatalf("migrated blob content mismatch: %q err=%v", got, err)
	}
	// Legacy tables are gone.
	for _, tbl := range []string{"agent_profiles", "delivery_profiles", "beacon_evidence", "payload_replay_sessions"} {
		var count int
		if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name=?`, tbl).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count != 0 {
			t.Fatalf("legacy table %s still exists", tbl)
		}
	}
}

func TestEvidenceCASDedupePrunePinAndGC(t *testing.T) {
	ctx := context.Background()
	db, err := OpenSQLiteAndMigrate(ctx, filepath.Join(t.TempDir(), "evidence.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	st := New(db)
	now := doctime.Now()
	old := doctime.New(time.Now().Add(-100 * 24 * time.Hour))
	blob := model.EvidenceBlob{SHA256: strings.Repeat("a", 64), SizeBytes: 10, MimeType: "image/jpeg", RelPath: "blobs/aa/aa/" + strings.Repeat("a", 64)}
	if err := st.InsertEvidenceBlobAndLink(ctx, blob, model.EvidenceLink{ID: "l1", PayloadID: "p1", CampaignID: "c1", Category: "screenshots", Name: "a.jpg", BlobSHA256: blob.SHA256, ReceivedAt: old, CreatedAt: old}); err != nil {
		t.Fatal(err)
	}
	if err := st.InsertEvidenceBlobAndLink(ctx, blob, model.EvidenceLink{ID: "l2", PayloadID: "p1", CampaignID: "c1", Category: "screenshots", Name: "b.jpg", BlobSHA256: blob.SHA256, ReceivedAt: now, CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	var refs int
	if err := db.QueryRow(`SELECT ref_count FROM evidence_blobs WHERE sha256=?`, blob.SHA256).Scan(&refs); err != nil || refs != 2 {
		t.Fatalf("dedupe ref_count = %d err=%v", refs, err)
	}
	// Pin the oldest link: prune must keep pinned rows and drop the newer unpinned one.
	if err := st.SetEvidencePinned(ctx, "l1", true); err != nil {
		t.Fatal(err)
	}
	removed, orphans, err := st.PruneEvidenceLinks(ctx, "p1", "screenshots", 1, 1, "", 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(removed) != 0 || len(orphans) != 0 {
		t.Fatalf("pinned blob should not be orphaned: %v %v", removed, orphans)
	}
	evs, err := st.ListEvidenceByPayload(ctx, "p1")
	if err != nil || len(evs) != 1 || evs[0].ID != "l1" {
		t.Fatalf("after prune evidence = %+v err=%v", evs, err)
	}
	// GC with a future cutoff removes the unpinned link and its orphan blob.
	removed, orphans, err = st.GCExpiredEvidence(ctx, doctime.New(time.Now().Add(time.Hour)), 1<<30)
	if err != nil {
		t.Fatal(err)
	}
	if len(removed) != 0 || len(orphans) != 0 {
		t.Fatalf("pinned evidence was GC'd: %v %v", removed, orphans)
	}
	if err := st.SetEvidencePinned(ctx, "l1", false); err != nil {
		t.Fatal(err)
	}
	removed, orphans, err = st.GCExpiredEvidence(ctx, doctime.New(time.Now().Add(time.Hour)), 1<<30)
	if err != nil {
		t.Fatal(err)
	}
	if len(removed) != 1 || len(orphans) != 1 || orphans[0].SHA256 != blob.SHA256 {
		t.Fatalf("GC result removed=%v orphans=%+v", removed, orphans)
	}
	if _, ok, _ := st.GetEvidence(ctx, "l1"); ok {
		t.Fatal("GC kept evidence link")
	}
}

var _ = model.SchemaVersion
