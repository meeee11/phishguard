package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func openTestStore(t *testing.T) *Store {
	t.Helper()
	db, err := OpenSQLiteAndMigrate(context.Background(), filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("OpenSQLiteAndMigrate: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return New(db)
}

func mustOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestMigrateFreshIdempotentAndRefusals(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "fishtool.db")
	db, err := OpenSQLiteAndMigrate(ctx, path)
	mustOK(t, err)

	var av, fk, applied int
	var checksum string
	mustOK(t, db.QueryRow(`PRAGMA auto_vacuum`).Scan(&av))
	mustOK(t, db.QueryRow(`PRAGMA foreign_keys`).Scan(&fk))
	mustOK(t, db.QueryRow(`SELECT checksum FROM schema_stamp WHERE version = ?`, schemaVersion).Scan(&checksum))
	mustOK(t, db.QueryRow(`SELECT COUNT(*) FROM schema_migrations`).Scan(&applied))
	if av != 2 || fk != 1 || checksum != schemaChecksum(schemaSQL) || applied != len(incrementalMigrations) {
		t.Fatalf("fresh schema state mismatch: av=%d fk=%d applied=%d/%d checksumMatch=%v",
			av, fk, applied, len(incrementalMigrations), checksum == schemaChecksum(schemaSQL))
	}
	if _, err := db.Exec(`INSERT INTO user_sessions (id, user_id, token_hash, status, expires_at, created_at) VALUES ('s1', 'missing', 'h1', 'active', 1, 1)`); err == nil {
		t.Fatal("expected FK violation to fail")
	}
	for _, idx := range []string{"idx_perf_ce_funnel", "idx_perf_persons_display", "idx_perf_mem_active_person", "idx_perf_mem_active_org", "idx_perf_pa_person_primary"} {
		var n int
		mustOK(t, db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='index' AND name=?`, idx).Scan(&n))
		if n != 1 {
			t.Fatalf("missing runtime perf index %s", idx)
		}
	}
	mustOK(t, db.Close())

	// Idempotent reopen produces zero pre-migration backups.
	db2, err := OpenSQLiteAndMigrate(ctx, path)
	mustOK(t, err)
	mustOK(t, Migrate(ctx, db2))
	if baks, _ := filepath.Glob(path + ".pre-migrate-*.bak"); len(baks) != 0 {
		t.Fatalf("unexpected backups on idempotent reopen: %v", baks)
	}
	mustOK(t, db2.Close())

	// Refuses foreign DB without schema stamp.
	foreignPath := filepath.Join(t.TempDir(), "foreign.db")
	fdb, err := sql.Open(SQLiteDriverName, foreignPath)
	mustOK(t, err)
	_, err = fdb.Exec(`CREATE TABLE something (id TEXT PRIMARY KEY)`)
	mustOK(t, err)
	mustOK(t, fdb.Close())
	if _, err = OpenSQLiteAndMigrate(ctx, foreignPath); err == nil || !strings.Contains(err.Error(), "no schema stamp") {
		t.Fatalf("foreign DB err = %v, want no schema stamp", err)
	}

	// Refuses tampered stamp, tampered migration checksum, and future migration version.
	for _, tc := range []struct{ sql, want string }{
		{`UPDATE schema_stamp SET checksum = 'stale'`, "unrecognized schema stamp"},
		{`UPDATE schema_migrations SET checksum = 'bad' WHERE version = 1`, "checksum mismatch"},
		{`INSERT INTO schema_migrations (version, name, checksum, applied_at) VALUES (999, 'future', 'abc', 1700000000000)`, "refusing to downgrade"},
	} {
		p := filepath.Join(t.TempDir(), "bad.db")
		d, err := OpenSQLiteAndMigrate(ctx, p)
		mustOK(t, err)
		_, err = d.Exec(tc.sql)
		mustOK(t, err)
		mustOK(t, d.Close())
		if _, err = OpenSQLiteAndMigrate(ctx, p); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("case %q: err = %v, want %q", tc.want, err, tc.want)
		}
	}
}

func TestMigrateUpgradesV2120BaselineWithHotBackup(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "legacy-v2120.db")
	rawDB, err := sql.Open(SQLiteDriverName, path)
	mustOK(t, err)
	_, err = rawDB.Exec(`
	CREATE TABLE smtp_accounts (id TEXT PRIMARY KEY, name TEXT NOT NULL, host TEXT NOT NULL, port INTEGER NOT NULL, username TEXT, password_encrypted TEXT, from_address TEXT NOT NULL, from_name TEXT NOT NULL DEFAULT '', tls_mode TEXT NOT NULL, mode TEXT NOT NULL DEFAULT 'relay', ehlo_name TEXT NOT NULL DEFAULT '', status TEXT NOT NULL, is_default INTEGER NOT NULL DEFAULT 0, last_test_at INTEGER, last_test_ok INTEGER NOT NULL DEFAULT 0, created_at INTEGER, updated_at INTEGER);
	CREATE TABLE campaigns (id TEXT PRIMARY KEY, name TEXT NOT NULL, org_unit_id TEXT NOT NULL DEFAULT '', status TEXT NOT NULL, smtp_account_id TEXT NOT NULL DEFAULT '', smtp_pool_id TEXT NOT NULL DEFAULT '', email_template_id TEXT NOT NULL DEFAULT '', notes TEXT NOT NULL DEFAULT '', org_name TEXT NOT NULL DEFAULT '', track_pixel INTEGER NOT NULL DEFAULT 1, send_batch_size INTEGER NOT NULL DEFAULT 10, send_interval_seconds INTEGER NOT NULL DEFAULT 60, site_service_id TEXT NOT NULL DEFAULT '', batch_schedule TEXT NOT NULL DEFAULT '', send_per_email_interval_seconds INTEGER NOT NULL DEFAULT 0, send_per_email_interval_max_seconds INTEGER NOT NULL DEFAULT 0, schedule_version INTEGER NOT NULL DEFAULT 0, scheduled_at INTEGER, starts_at INTEGER, ends_at INTEGER, created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL, archived_at INTEGER NOT NULL DEFAULT 0, archive_file TEXT NOT NULL DEFAULT '', archive_size INTEGER NOT NULL DEFAULT 0, archive_summary TEXT NOT NULL DEFAULT '');
	CREATE TABLE campaign_send_logs (id TEXT PRIMARY KEY, campaign_id TEXT NOT NULL, target_id TEXT NOT NULL, email TEXT NOT NULL, smtp_account_id TEXT NOT NULL DEFAULT '', action TEXT NOT NULL, status TEXT NOT NULL, message TEXT NOT NULL DEFAULT '', created_at INTEGER);
	CREATE TABLE beacon_listeners (id TEXT PRIMARY KEY, name TEXT NOT NULL, bind_addr TEXT NOT NULL DEFAULT '0.0.0.0', port INTEGER NOT NULL, status TEXT NOT NULL, created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL);
	CREATE TABLE beacon_victims (id TEXT PRIMARY KEY, listener_id TEXT NOT NULL, hostname TEXT NOT NULL DEFAULT 'Unknown', username TEXT NOT NULL DEFAULT 'Unknown', mac_address TEXT NOT NULL DEFAULT '', internal_ips TEXT NOT NULL DEFAULT '', public_ip TEXT NOT NULL DEFAULT '', os_version TEXT NOT NULL DEFAULT 'Unknown', uptime TEXT NOT NULL DEFAULT '', screenshot_file TEXT NOT NULL DEFAULT '', screenshot_local TEXT NOT NULL DEFAULT '', socket_source_ip TEXT NOT NULL DEFAULT '', first_seen_at INTEGER NOT NULL, last_seen_at INTEGER NOT NULL, created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL, payload_id TEXT NOT NULL DEFAULT '', extra_data TEXT NOT NULL DEFAULT '', campaign_id TEXT NOT NULL DEFAULT '', target_id TEXT NOT NULL DEFAULT '', FOREIGN KEY (listener_id) REFERENCES beacon_listeners(id) ON DELETE CASCADE);
	CREATE TABLE schema_stamp (version TEXT PRIMARY KEY, applied_at INTEGER NOT NULL, checksum TEXT NOT NULL);
	INSERT INTO smtp_accounts (id, name, host, port, from_address, tls_mode, status, created_at, updated_at) VALUES ('acct-1', 'Legacy Relay', 'smtp.legacy.test', 587, 'ops@legacy.test', 'starttls', 'active', 1700000000000, 1700000000000);
	INSERT INTO beacon_listeners (id, name, bind_addr, port, status, created_at, updated_at) VALUES ('lst-1', 'Legacy C2', '0.0.0.0', 4444, 'stopped', 1700000000000, 1700000000000);
	INSERT INTO beacon_victims (id, listener_id, hostname, username, first_seen_at, last_seen_at, created_at, updated_at) VALUES ('vic-1', 'lst-1', 'WORKSTATION-01', 'alice', 1700000000000, 1700000000000, 1700000000000, 1700000000000);
	INSERT INTO schema_stamp (version, applied_at, checksum) VALUES ('schema', 1700000000000, '64109a416da9207ab5ae9a89d5f760dff241440e42dbec15d2f3cafa51d121d1');`)
	mustOK(t, err)
	mustOK(t, rawDB.Close())

	db, err := OpenSQLiteAndMigrate(ctx, path)
	mustOK(t, err)
	defer db.Close()

	baks, _ := filepath.Glob(path + ".pre-migrate-*.bak")
	if len(baks) != 1 {
		t.Fatalf("expected 1 pre-migrate backup, got %v", baks)
	}
	var av int
	mustOK(t, db.QueryRow(`PRAGMA auto_vacuum`).Scan(&av))
	if av != 2 {
		t.Fatalf("upgraded auto_vacuum = %d, want 2", av)
	}
	acct, err := New(db).GetSMTPAccount(ctx, "acct-1")
	if err != nil || acct.Name != "Legacy Relay" || acct.DKIMEnabled {
		t.Fatalf("upgraded smtp = %+v, err=%v", acct, err)
	}
	fkRows, err := db.Query(`PRAGMA foreign_key_list(beacon_victims)`)
	mustOK(t, err)
	hasFK := fkRows.Next()
	_ = fkRows.Close()
	if hasFK {
		t.Fatal("beacon_victims still has hard FK after v3 migration")
	}
}

func TestWALReaderSplitStmtCacheAndNestedTxJoin(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "wal.db")
	db, err := OpenSQLiteAndMigrate(ctx, path)
	mustOK(t, err)
	defer db.Close()
	readDB, err := OpenSQLiteReader(ctx, path)
	mustOK(t, err)
	defer readDB.Close()

	st := New(db)
	st.SetReadDB(readDB)
	mustOK(t, st.Ping(ctx))

	var qo int
	mustOK(t, readDB.QueryRow(`PRAGMA query_only`).Scan(&qo))
	if qo != 1 {
		t.Fatalf("readDB query_only = %d, want 1", qo)
	}
	if _, err := readDB.Exec(`INSERT INTO system_settings (key, value_json, created_at, updated_at) VALUES ('k','{}',1,1)`); err == nil {
		t.Fatal("readDB accepted write")
	}

	// Nested RunInTx joins outer tx and rolls back atomically on error.
	sentinel := errors.New("abort")
	err = st.RunInTx(ctx, func(txCtx context.Context) error {
		mustOK(t, st.SetSystemSetting(txCtx, "tx_key", `{"v":1}`))
		return st.RunInTx(txCtx, func(inner context.Context) error {
			val, ok, err := st.GetSystemSetting(inner, "tx_key")
			if err != nil || !ok || val != `{"v":1}` {
				t.Fatalf("uncommitted read inside nested tx = %q, %v, %v", val, ok, err)
			}
			return sentinel
		})
	})
	if !errors.Is(err, sentinel) {
		t.Fatalf("RunInTx err = %v, want sentinel", err)
	}
	if _, ok, err := st.GetSystemSetting(ctx, "tx_key"); err != nil || ok {
		t.Fatalf("rolled back key still visible: ok=%v err=%v", ok, err)
	}

	// Statement cache populates and serves repeated static reads.
	c, err := st.CreateCampaign(ctx, Campaign{Name: "cache probe"})
	mustOK(t, err)
	for i := 0; i < 2; i++ {
		if _, err := st.GetCampaignStatus(ctx, c.ID); err != nil {
			t.Fatalf("GetCampaignStatus(%d): %v", i, err)
		}
	}
	if st.readStmts.count.Load() == 0 {
		t.Fatal("expected readStmts cache to hold prepared statements")
	}

	// splitSQLStatements keeps semicolons inside quotes.
	stmts, err := splitSQLStatements(`INSERT INTO t VALUES ('a;b'); INSERT INTO t VALUES ("quoted;id");`)
	if err != nil || len(stmts) != 2 || !strings.Contains(stmts[0], "a;b") {
		t.Fatalf("splitSQLStatements = %q, err=%v", stmts, err)
	}
}

func TestMigrateV10ArchiveFKCleanupAndStoreFixes(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)

	// 1. Fresh DB must NOT have redundant campaign_events indexes or retired campaign_events_archive table.
	for _, dropped := range []string{"idx_campaign_events_created_date", "idx_campaign_events_type", "idx_campaign_events_created_type", "idx_audit_logs_action", "idx_perf_user_sessions_expires"} {
		var n int
		mustOK(t, st.db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='index' AND name=?`, dropped).Scan(&n))
		if n != 0 {
			t.Fatalf("redundant index %s still exists", dropped)
		}
	}
	var archTbl int
	mustOK(t, st.db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='campaign_events_archive'`).Scan(&archTbl))
	if archTbl != 0 {
		t.Fatal("retired table campaign_events_archive still exists on fresh DB")
	}
	var evDDL string
	mustOK(t, st.db.QueryRow(`SELECT sql FROM sqlite_master WHERE type='table' AND name='campaign_events'`).Scan(&evDDL))
	if strings.Contains(evDDL, "REFERENCES campaign_targets") || strings.Contains(evDDL, "REFERENCES campaign_tracking_tokens") {
		t.Fatalf("campaign_events has unintended target/token FK: %s", evDDL)
	}

	// 2. Simulate pre-v17 DB with campaign_events_archive + target FK + redundant indexes, then run v10..v17 migration.
	_, err := st.db.Exec(`
		PRAGMA foreign_keys=OFF;
		CREATE TABLE campaign_events_archive (id TEXT PRIMARY KEY, campaign_id TEXT NOT NULL, target_id TEXT NOT NULL, token_id TEXT, event_type TEXT NOT NULL, ip TEXT, user_agent TEXT, referer TEXT, page_id TEXT, visible_state TEXT, duration_ms INTEGER, metadata_json TEXT NOT NULL DEFAULT '{}', scanner_suspected INTEGER NOT NULL DEFAULT 0, forward_suspected INTEGER NOT NULL DEFAULT 0, invalid_token_suspected INTEGER NOT NULL DEFAULT 0, created_at INTEGER NOT NULL, created_date TEXT NOT NULL DEFAULT '', FOREIGN KEY (campaign_id) REFERENCES campaigns(id) ON DELETE CASCADE, FOREIGN KEY (target_id) REFERENCES campaign_targets(id) ON DELETE CASCADE);
		CREATE INDEX idx_campaign_events_created_date ON campaign_events(created_date);
		CREATE INDEX idx_campaign_events_type ON campaign_events(event_type);
		DELETE FROM schema_migrations WHERE version >= 10;
		PRAGMA foreign_keys=ON;
	`)
	mustOK(t, err)
	mustOK(t, Migrate(ctx, st.db))
	mustOK(t, st.db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='campaign_events_archive'`).Scan(&archTbl))
	if archTbl != 0 {
		t.Fatal("v17 did not merge and drop campaign_events_archive")
	}

	// 3. ListScenarios & ListScenarioItems with pageSize=0 must return all rows (not LIMIT 0).
	for _, name := range []string{"ScA", "ScB"} {
		_, err := st.CreateScenario(ctx, Scenario{Name: name})
		mustOK(t, err)
	}
	if scs, tot, err := st.ListScenarios(ctx, "", 0, 0); err != nil || tot != 2 || len(scs) != 2 {
		t.Fatalf("ListScenarios(0,0) = (len=%d tot=%d err=%v), want 2", len(scs), tot, err)
	}
	if items, tot, err := st.ListScenarioItems(ctx, "", "", 0, 0); err != nil || tot != 2 || len(items) != 2 {
		t.Fatalf("ListScenarioItems(0,0) = (len=%d tot=%d err=%v), want 2", len(items), tot, err)
	}

	// 4. GetSMTPStats counts send logs from SMTP-pool campaigns (c.smtp_account_id == '', l.smtp_account_id != '').
	acct, err := st.CreateSMTPAccount(ctx, SMTPAccount{Name: "PoolMember", Host: "smtp.test", Port: 587, FromAddress: "a@test.com", TLSMode: "starttls"})
	mustOK(t, err)
	camp, err := st.CreateCampaign(ctx, Campaign{Name: "PoolCamp", SMTPPoolID: "pool-1"})
	mustOK(t, err)
	_, err = st.AddTargets(ctx, camp.ID, []string{"u@test.com"})
	mustOK(t, err)
	tgts, _, err := st.ListTargets(ctx, camp.ID, 1, 10)
	mustOK(t, err)
	mustOK(t, st.writeSendLog(ctx, CampaignSendLog{
		CampaignID: camp.ID, TargetID: tgts[0].ID, Email: "u@test.com",
		SMTPAccountID: acct.ID, Action: "send", Status: "sent",
	}))
	stats, err := st.GetSMTPStats(ctx, "2026-12")
	mustOK(t, err)
	if stats.SentTotal != 1 {
		t.Fatalf("GetSMTPStats.SentTotal = %d, want 1 for SMTP-pool campaign", stats.SentTotal)
	}
}

type (
	colSig struct {
		name, typ string
		notnull   int
		dflt      string
		pk        int
	}
	fkSig struct {
		table, from, to, onDelete string
	}
	idxSig struct {
		name   string
		unique int
		cols   []string
	}
	schemaSnapshot struct {
		tables []string
		cols   map[string]map[string]colSig
		fks    map[string][]fkSig
		idxs   map[string][]idxSig
	}
)

func inspectSchemaSnapshot(t *testing.T, db *sql.DB) schemaSnapshot {
	t.Helper()
	snap := schemaSnapshot{
		cols: map[string]map[string]colSig{},
		fks:  map[string][]fkSig{},
		idxs: map[string][]idxSig{},
	}
	rows, err := db.Query(`SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%' ORDER BY name`)
	mustOK(t, err)
	for rows.Next() {
		var name string
		mustOK(t, rows.Scan(&name))
		snap.tables = append(snap.tables, name)
	}
	mustOK(t, rows.Err())
	_ = rows.Close()

	for _, tbl := range snap.tables {
		// Columns (unordered map by column name so ALTER TABLE column append order matches fresh CREATE TABLE).
		cMap := map[string]colSig{}
		cRows, err := db.Query(`PRAGMA table_info("` + tbl + `")`)
		mustOK(t, err)
		for cRows.Next() {
			var cid, notnull, pk int
			var name, typ string
			var dflt sql.NullString
			mustOK(t, cRows.Scan(&cid, &name, &typ, &notnull, &dflt, &pk))
			cMap[name] = colSig{name: name, typ: strings.ToUpper(typ), notnull: notnull, dflt: dflt.String, pk: pk}
		}
		mustOK(t, cRows.Err())
		_ = cRows.Close()
		snap.cols[tbl] = cMap

		// Foreign keys.
		var fks []fkSig
		fRows, err := db.Query(`PRAGMA foreign_key_list("` + tbl + `")`)
		mustOK(t, err)
		for fRows.Next() {
			var id, seq int
			var table, from, to, onUpdate, onDelete, match string
			mustOK(t, fRows.Scan(&id, &seq, &table, &from, &to, &onUpdate, &onDelete, &match))
			fks = append(fks, fkSig{table: table, from: from, to: to, onDelete: strings.ToUpper(onDelete)})
		}
		mustOK(t, fRows.Err())
		_ = fRows.Close()
		slices.SortFunc(fks, func(a, b fkSig) int {
			return strings.Compare(fmt.Sprintf("%s:%s:%s:%s", a.table, a.from, a.to, a.onDelete), fmt.Sprintf("%s:%s:%s:%s", b.table, b.from, b.to, b.onDelete))
		})
		snap.fks[tbl] = fks

		// Named indexes (ignore SQLite autoindexes, which are covered by UNIQUE/PK constraints).
		var idxs []idxSig
		iRows, err := db.Query(`PRAGMA index_list("` + tbl + `")`)
		mustOK(t, err)
		var idxNames []struct {
			name   string
			unique int
		}
		for iRows.Next() {
			var seq, unique, partial int
			var name, origin string
			mustOK(t, iRows.Scan(&seq, &name, &unique, &origin, &partial))
			if strings.HasPrefix(name, "sqlite_autoindex_") {
				continue
			}
			idxNames = append(idxNames, struct {
				name   string
				unique int
			}{name: name, unique: unique})
		}
		mustOK(t, iRows.Err())
		_ = iRows.Close()
		for _, ix := range idxNames {
			var cols []string
			iiRows, err := db.Query(`PRAGMA index_info("` + ix.name + `")`)
			mustOK(t, err)
			for iiRows.Next() {
				var seqno, cid int
				var cname sql.NullString
				mustOK(t, iiRows.Scan(&seqno, &cid, &cname))
				cols = append(cols, cname.String)
			}
			mustOK(t, iiRows.Err())
			_ = iiRows.Close()
			idxs = append(idxs, idxSig{name: ix.name, unique: ix.unique, cols: cols})
		}
		slices.SortFunc(idxs, func(a, b idxSig) int { return strings.Compare(a.name, b.name) })
		snap.idxs[tbl] = idxs
	}
	return snap
}

func TestBaselineSchemaMatchesFullMigrationPath(t *testing.T) {
	ctx := context.Background()
	baselineSQL, err := os.ReadFile(filepath.Join("testdata", "v2120_baseline.sql"))
	mustOK(t, err)

	// 1. Build a real v2.12.0 DB populated with legacy entity rows in system_settings,
	// an orphan site_asset, and an archived event referencing a deleted target.
	legacyPath := filepath.Join(t.TempDir(), "legacy-full.db")
	rawDB, err := sql.Open(SQLiteDriverName, legacyPath)
	mustOK(t, err)
	stmts, err := splitSQLStatements(string(baselineSQL))
	mustOK(t, err)
	for _, stmt := range stmts {
		_, err = rawDB.ExecContext(ctx, stmt)
		mustOK(t, err)
	}
	_, err = rawDB.ExecContext(ctx, schemaStampSQL)
	mustOK(t, err)
	_, err = rawDB.ExecContext(ctx, `INSERT INTO schema_stamp (version, applied_at, checksum) VALUES ('schema', 1700000000000, ?)`, schemaChecksum(string(baselineSQL)))
	mustOK(t, err)

	// Seed historical data prior to v1..v11 upgrade.
	_, err = rawDB.ExecContext(ctx, `
		INSERT INTO scenarios (id, name, status, created_at, updated_at) VALUES ('sc-leg', 'Legacy Scenario', 'active', 1700000000000, 1700000000000);
		INSERT INTO site_services (id, name, port, status, scenario_id, created_at, updated_at) VALUES ('site-leg', 'Legacy Site', 8081, 'stopped', '', 1700000000000, 1700000000000);
		INSERT INTO site_assets (id, site_id, name, content_type, size_bytes, sha256, storage_name, created_at) VALUES ('ast-ok', 'site-leg', 'logo.png', 'image/png', 10, 'abc', 'logo.bin', 1700000000000);
		INSERT INTO site_assets (id, site_id, name, content_type, size_bytes, sha256, storage_name, created_at) VALUES ('ast-orphan', 'site-gone', 'ghost.png', 'image/png', 10, 'def', 'ghost.bin', 1700000000000);
		INSERT INTO campaigns (id, name, status, created_at, updated_at) VALUES ('camp-leg', 'Legacy Campaign', 'completed', 1700000000000, 1700000000000);
		INSERT INTO campaign_events_archive (id, campaign_id, target_id, token_id, event_type, created_at, created_date) VALUES ('ev-arch-1', 'camp-leg', 'deleted-target', 'deleted-token', 'form_submitted', 1700000000000, '2026-01-01');
		INSERT INTO system_settings (key, value_json, created_at, updated_at) VALUES
			('site_config:site-leg', '{"mounts":[{"path_prefix":"/portal","kind":"scenario","scenario_id":"sc-leg"}]}', 1700000000000, 1700000000000),
			('site_cf_tunnel_token:site-leg', 'v1:encrypted-cf-token', 1700000000000, 1700000000000),
			('scenario_config:sc-leg', '{"publish_mode":"snapshot","published_version":2}', 1700000000000, 1700000000000),
			('scenario_snapshot:sc-leg', '{"version":2,"scenario":{"id":"sc-leg","name":"Legacy Scenario"}}', 1700000000000, 1700000000000),
			('retention_policy', '{"audit_log_days":180}', 1700000000000, 1700000000000);
	`)
	mustOK(t, err)
	mustOK(t, rawDB.Close())

	// 2. Run full migration path v0 -> v11.
	upgradedDB, err := OpenSQLiteAndMigrate(ctx, legacyPath)
	mustOK(t, err)
	defer upgradedDB.Close()

	// 3. Build a fresh DB directly from current embedded schema.sql.
	freshDB, err := OpenSQLiteAndMigrate(ctx, filepath.Join(t.TempDir(), "fresh.db"))
	mustOK(t, err)
	defer freshDB.Close()

	// 4. Verify complete structural parity (tables, columns, FKs, indexes).
	upSnap := inspectSchemaSnapshot(t, upgradedDB)
	frSnap := inspectSchemaSnapshot(t, freshDB)
	if !reflect.DeepEqual(upSnap.tables, frSnap.tables) {
		t.Fatalf("table set mismatch:\nupgraded: %v\nfresh:    %v", upSnap.tables, frSnap.tables)
	}
	for _, tbl := range frSnap.tables {
		if !reflect.DeepEqual(upSnap.cols[tbl], frSnap.cols[tbl]) {
			t.Errorf("table %s columns mismatch:\nupgraded: %+v\nfresh:    %+v", tbl, upSnap.cols[tbl], frSnap.cols[tbl])
		}
		if !reflect.DeepEqual(upSnap.fks[tbl], frSnap.fks[tbl]) {
			t.Errorf("table %s FKs mismatch:\nupgraded: %+v\nfresh:    %+v", tbl, upSnap.fks[tbl], frSnap.fks[tbl])
		}
		if !reflect.DeepEqual(upSnap.idxs[tbl], frSnap.idxs[tbl]) {
			t.Errorf("table %s indexes mismatch:\nupgraded: %+v\nfresh:    %+v", tbl, upSnap.idxs[tbl], frSnap.idxs[tbl])
		}
	}

	// 5. Verify v11 migrated entity data cleanly out of system_settings without losing archive rows.
	st := New(upgradedDB)
	site, err := st.GetSiteService(ctx, "site-leg")
	mustOK(t, err)
	if !site.HasCFTunnelToken || len(site.Config.Mounts) != 1 || site.Config.Mounts[0].ScenarioID != "sc-leg" {
		t.Fatalf("migrated site mismatch: %+v", site)
	}
	if tok, err := st.GetSiteCFTunnelToken(ctx, "site-leg"); err != nil || tok != "v1:encrypted-cf-token" {
		t.Fatalf("migrated cf tunnel token = %q, err=%v", tok, err)
	}
	if cnt, err := st.CountSitesUsingScenario(ctx, "sc-leg"); err != nil || cnt != 1 {
		t.Fatalf("CountSitesUsingScenario = %d, err=%v", cnt, err)
	}
	sc, err := st.GetScenario(ctx, "sc-leg")
	mustOK(t, err)
	if sc.Config.PublishMode != "snapshot" || sc.Config.PublishedVersion != 2 {
		t.Fatalf("migrated scenario config mismatch: %+v", sc.Config)
	}
	snap, err := st.GetScenarioPublishedSnapshot(ctx, "sc-leg")
	mustOK(t, err)
	if snap.Version != 2 || snap.Scenario.ID != "sc-leg" {
		t.Fatalf("migrated scenario snapshot mismatch: %+v", snap)
	}
	var legacyKeyCount int
	mustOK(t, upgradedDB.QueryRow(`SELECT COUNT(*) FROM system_settings WHERE key LIKE 'site_config:%' OR key LIKE 'site_cf_tunnel_token:%' OR key LIKE 'scenario_config:%' OR key LIKE 'scenario_snapshot:%'`).Scan(&legacyKeyCount))
	if legacyKeyCount != 0 {
		t.Fatalf("expected 0 legacy entity keys left in system_settings, got %d", legacyKeyCount)
	}
	if raw, ok, err := st.GetSystemSetting(ctx, "retention_policy"); err != nil || !ok || !strings.Contains(raw, "180") {
		t.Fatalf("unrelated system_settings key disturbed: ok=%v raw=%q err=%v", ok, raw, err)
	}
	var archCount, archTableCount int
	mustOK(t, upgradedDB.QueryRow(`SELECT COUNT(*) FROM campaign_events WHERE id = 'ev-arch-1'`).Scan(&archCount))
	if archCount != 1 {
		t.Fatalf("historical archive row lost during v17 merge into campaign_events, count=%d", archCount)
	}
	mustOK(t, upgradedDB.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='campaign_events_archive'`).Scan(&archTableCount))
	if archTableCount != 0 {
		t.Fatalf("retired campaign_events_archive table still exists after v17 upgrade")
	}
	// Orphan site asset pruned and surviving asset cascade-deletes with site.
	var assetCount int
	mustOK(t, upgradedDB.QueryRow(`SELECT COUNT(*) FROM site_assets`).Scan(&assetCount))
	if assetCount != 1 {
		t.Fatalf("expected 1 surviving site_asset (orphan pruned), got %d", assetCount)
	}
	_, err = upgradedDB.ExecContext(ctx, `DELETE FROM site_services WHERE id = 'site-leg'`)
	mustOK(t, err)
	mustOK(t, upgradedDB.QueryRow(`SELECT COUNT(*) FROM site_assets`).Scan(&assetCount))
	if assetCount != 0 {
		t.Fatalf("site_assets did not cascade-delete on site removal, remaining=%d", assetCount)
	}
}
