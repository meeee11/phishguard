package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"phishguard/internal/store"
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

func TestMigrateFreshIdempotentRefusalsAndIncrementalUpgrade(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "phishguard.db")
	db, err := OpenSQLiteAndMigrate(ctx, path)
	mustOK(t, err)

	var av, fk, applied int
	var checksum string
	mustOK(t, db.QueryRow(`PRAGMA auto_vacuum`).Scan(&av))
	mustOK(t, db.QueryRow(`PRAGMA foreign_keys`).Scan(&fk))
	mustOK(t, db.QueryRow(`SELECT checksum FROM schema_migrations WHERE version = ?`, baselineMigrationVersion).Scan(&checksum))
	mustOK(t, db.QueryRow(`SELECT COUNT(*) FROM schema_migrations`).Scan(&applied))
	if av != 2 || fk != 1 || checksum != schemaChecksum(schemaSQL) || applied != 1+len(incrementalMigrations) {
		t.Fatalf("fresh schema state mismatch: av=%d fk=%d applied=%d checksumMatch=%v",
			av, fk, applied, checksum == schemaChecksum(schemaSQL))
	}
	if _, err := db.Exec(`INSERT INTO user_sessions (id, user_id, token_hash, status, expires_at, created_at) VALUES ('s1', 'missing', 'h1', 'active', 1, 1)`); err == nil {
		t.Fatal("expected FK violation to fail")
	}
	// Verify partial covering indexes on campaign_events include invalid_token_suspected = 0.
	for _, idx := range []string{
		"idx_perf_ce_day_rollup", "idx_perf_ce_form_sub",
		"idx_perf_ce_recent_hits", "idx_perf_ce_page_flow",
	} {
		var ddl string
		mustOK(t, db.QueryRow(`SELECT sql FROM sqlite_master WHERE type='index' AND name=?`, idx).Scan(&ddl))
		if !strings.Contains(ddl, "invalid_token_suspected = 0") {
			t.Fatalf("partial index %s missing invalid_token_suspected = 0 predicate: %s", idx, ddl)
		}
	}
	// Verify newly added hot-path & FK cascade indexes exist.
	for _, idx := range []string{
		"idx_campaign_tracking_tokens_target",
		"idx_perf_ct_campaign_active_created", "idx_rosters_updated_at",
		"idx_perf_campaigns_live", "idx_perf_site_services_status_updated",
		"idx_perf_csj_failed_finished", "idx_perf_scenarios_entry_page",
		"idx_perf_smtp_pool_members_account", "idx_campaigns_build_recipe_id",
		"idx_memberships_roster_id", "idx_host_payload_links_campaign",
		"idx_builder_profiles_kind_updated",
	} {
		var n int
		mustOK(t, db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='index' AND name=?`, idx).Scan(&n))
		if n != 1 {
			t.Fatalf("missing index %s", idx)
		}
	}
	// Verify clean baseline schema does not contain retired tables or redundant indexes.
	for _, name := range []string{
		"smtp_pool_routes", "idx_perf_smtp_pool_routes_account",
		"idx_perf_smtp_pool_routes_org", "idx_resource_revisions_resource",
		"host_merge_conflicts", "agent_profiles", "delivery_profiles",
		"campaign_canary_targets", "campaign_canary_tokens", "campaign_canary_events",
		"roster_versions", "ux_roster_versions_no", "idx_campaign_targets_roster_version",
		"idx_payload_runs_payload", "idx_drill_kits_kind_updated",
		"idx_llm_configs_created_at", "idx_mcp_tokens_created_at",
		"idx_site_services_created_at", "idx_scenarios_status",
		"behavior_profiles", "transport_profiles", "packaging_profiles",
	} {
		var n int
		mustOK(t, db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE name=?`, name).Scan(&n))
		if n != 0 {
			t.Fatalf("retired object %s should not exist in clean baseline schema", name)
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

	// Simulated future incremental migration creates a hot backup and records next version.
	orig := incrementalMigrations
	t.Cleanup(func() { incrementalMigrations = orig })
	nextVer := latestMigrationVersion() + 1
	incrementalMigrations = append(append([]schemaMigration(nil), orig...), schemaMigration{
		Version: nextVer,
		Name:    "test_future_note_idx",
		SQL:     `CREATE INDEX IF NOT EXISTS idx_test_future_audit_ip ON audit_logs(ip);`,
	})
	db3, err := OpenSQLiteAndMigrate(ctx, path)
	mustOK(t, err)
	baks, _ := filepath.Glob(path + ".pre-migrate-*.bak")
	if len(baks) != 1 {
		t.Fatalf("expected 1 pre-migrate backup on v%d upgrade, got %v", nextVer, baks)
	}
	var idxCnt int
	mustOK(t, db3.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='index' AND name='idx_test_future_audit_ip'`).Scan(&idxCnt))
	if idxCnt != 1 {
		t.Fatalf("v%d incremental migration index not created", nextVer)
	}
	mustOK(t, db3.Close())
	incrementalMigrations = orig

	// Refuses downgrade when DB has v(next) but build only knows current max.
	if _, err = OpenSQLiteAndMigrate(ctx, path); err == nil || !strings.Contains(err.Error(), "refusing to downgrade") {
		t.Fatalf("downgrade err = %v, want refusing to downgrade", err)
	}

	// Refuses foreign DB without schema_migrations.
	foreignPath := filepath.Join(t.TempDir(), "foreign.db")
	fdb, err := sql.Open(SQLiteDriverName, foreignPath)
	mustOK(t, err)
	_, err = fdb.Exec(`CREATE TABLE something (id TEXT PRIMARY KEY)`)
	mustOK(t, err)
	mustOK(t, fdb.Close())
	if _, err = OpenSQLiteAndMigrate(ctx, foreignPath); err == nil || !strings.Contains(err.Error(), "no schema_migrations") {
		t.Fatalf("foreign DB err = %v, want no schema_migrations", err)
	}

	// Refuses tampered baseline checksum and future version.
	for _, tc := range []struct{ sql, want string }{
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

func TestWALReaderSplitAndNestedTxJoin(t *testing.T) {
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

	// Repeated static reads work through the WAL reader pool.
	c, err := st.CreateCampaign(ctx, Campaign{Name: "reader probe"})
	mustOK(t, err)
	for i := 0; i < 2; i++ {
		if _, err := st.GetCampaignStatus(ctx, c.ID); err != nil {
			t.Fatalf("GetCampaignStatus(%d): %v", i, err)
		}
	}

	// splitSQLStatements keeps semicolons inside quotes.
	stmts, err := splitSQLStatements(`INSERT INTO t VALUES ('a;b'); INSERT INTO t VALUES ("quoted;id");`)
	if err != nil || len(stmts) != 2 || !strings.Contains(stmts[0], "a;b") {
		t.Fatalf("splitSQLStatements = %q, err=%v", stmts, err)
	}
}

func TestStoreSchemaInvariantsAndCleanup(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)

	// 1. DeleteScenario removes orphaned scenario_pages and scenario_transitions.
	sc, err := st.CreateScenario(ctx, Scenario{Name: "ToDelete"})
	mustOK(t, err)
	pg, err := st.CreateScenarioPage(ctx, ScenarioPage{ScenarioID: sc.ID, Path: "login", Title: "Login", HTMLContent: "<p>huge</p>"})
	mustOK(t, err)
	_, err = st.CreateScenarioTransition(ctx, ScenarioTransition{ScenarioID: sc.ID, FromPageID: pg.ID, TriggerType: "form_submit", ActionType: "end_flow"})
	mustOK(t, err)
	mustOK(t, st.DeleteScenario(ctx, sc.ID))
	var pageCnt, trCnt int
	mustOK(t, st.db.QueryRow(`SELECT COUNT(*) FROM scenario_pages WHERE scenario_id = ?`, sc.ID).Scan(&pageCnt))
	mustOK(t, st.db.QueryRow(`SELECT COUNT(*) FROM scenario_transitions WHERE scenario_id = ?`, sc.ID).Scan(&trCnt))
	if pageCnt != 0 || trCnt != 0 {
		t.Fatalf("DeleteScenario left orphaned rows: pages=%d transitions=%d", pageCnt, trCnt)
	}

	// 2. ListScenarios & ListScenarioItems with pageSize=0 must return all rows (not LIMIT 0).
	for _, name := range []string{"ScA", "ScB"} {
		_, err := st.CreateScenario(ctx, Scenario{Name: name})
		mustOK(t, err)
	}
	if scs, tot, err := st.ListScenarios(ctx, "", 0, 0); err != nil || tot != 2 || len(scs) != 2 {
		t.Fatalf("ListScenarios(0,0) = (len=%d tot=%d err=%v), want 2", len(scs), tot, err)
	}
	if items, tot, err := st.ListScenarioItems(ctx, "", "", false, 0, 0); err != nil || tot != 2 || len(items) != 2 {
		t.Fatalf("ListScenarioItems(0,0) = (len=%d tot=%d err=%v), want 2", len(items), tot, err)
	}

	// 3. GetSMTPStats counts send logs from SMTP-pool campaigns.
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

	// 4. Campaigns CHECK rejects setting both smtp_account_id and smtp_pool_id.
	if _, err := st.CreateCampaign(ctx, Campaign{Name: "DualSender", SMTPAccountID: acct.ID, SMTPPoolID: "pool-1"}); err == nil {
		t.Fatal("expected CHECK constraint error when both smtp_account_id and smtp_pool_id are set")
	}

	// 5. MCP tokens & stats store NULL for unset timestamps and round-trip cleanly.
	tok, err := st.CreateMCPToken(ctx, store.MCPToken{Name: "ro", TokenHash: "hash-null-ts", ReadOnly: true})
	mustOK(t, err)
	if tok.LastUsedAt.Valid() || tok.RevokedAt.Valid() {
		t.Fatalf("expected unset timestamps on new MCP token: %+v", tok)
	}
	loaded, err := st.GetMCPTokenByHash(ctx, "hash-null-ts")
	mustOK(t, err)
	if loaded.LastUsedAt.Valid() || loaded.RevokedAt.Valid() {
		t.Fatalf("expected NULL timestamps on loaded MCP token: %+v", loaded)
	}
}
