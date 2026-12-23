package sqlite

import (
	"context"
	"crypto/sha256"
	"database/sql"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"fishtool/internal/doctime"
	domainflow "fishtool/internal/domain/flow"
	domainsite "fishtool/internal/domain/site"
	"fishtool/internal/logutil"
)

//go:embed migrations/schema.sql
var schemaSQL string

const (
	schemaVersion       = "schema"
	schemaStampSQL      = `CREATE TABLE IF NOT EXISTS schema_stamp (version TEXT PRIMARY KEY, applied_at INTEGER NOT NULL, checksum TEXT NOT NULL)`
	schemaMigrationsSQL = `CREATE TABLE IF NOT EXISTS schema_migrations (version INTEGER PRIMARY KEY, name TEXT NOT NULL, checksum TEXT NOT NULL, applied_at INTEGER NOT NULL)`
)

// knownBaselineStamps maps historical schema_stamp checksums to migration versions.
var knownBaselineStamps = map[string]int{
	"64109a416da9207ab5ae9a89d5f760dff241440e42dbec15d2f3cafa51d121d1": 0,  // v2.12.0 baseline
	"875691a1e846a866f83e3fa95cfb84151e49b4f03aa36bbdcf47f5e4e8b1f91d": 3,  // v2.12.0 post-v3
	"3319d07df292579b5ef069a1e6f3568477d16f2f58eb70abbb725de24f65d09c": 4,  // v2.14.0 post-v4
	"662a76074b91a000f1e015802a20297364e0baff35582d4c615dc753ed74645c": 7,  // v2.15.0 post-v7
	"fa7abcb2a165fdce20725abce31f3383c3fec1545e621b09f333d80349a706fc": 8,  // v2.15.0 post-v8
	"ef93fa19f61125ebdac58ee668babb0947aa47c02c7cd6334567dc18691d5e40": 9,  // v2.15.0 post-v9
	"4ad7756052a129aa8a2577a1fba1aa93704f29ce9675a881c8ac1e6d6bfa30fe": 10, // v2.15.0 post-v10
	"e2f6979d78b0dd4fb7b0096494df6590ae3b2d25431d9103cbf65e0cf290f5d7": 11, // v2.16.0 post-v11
	"99579977a0e6df21aa8730cca3c8dffb724a5bebaca966c1c0fdb4d80cd8c3ce": 16, // post-v16
}

type schemaMigration struct {
	Version          int
	Name             string
	SQL              string
	NonTransactional bool
	ApplyDB          func(ctx context.Context, db *sql.DB) error
	ApplyTx          func(ctx context.Context, tx *sql.Tx) error
}

// incrementalMigrations is append-only; never edit a released migration's SQL (checksummed).
var incrementalMigrations = []schemaMigration{
	{
		Version:          1,
		Name:             "auto_vacuum_incremental",
		SQL:              "PRAGMA auto_vacuum = INCREMENTAL;\nVACUUM;",
		NonTransactional: true,
		ApplyDB:          ensureIncrementalAutoVacuum,
	},
	{
		Version: 2,
		Name:    "dkim_custom_headers_and_sendlog_idx",
		SQL: strings.Join([]string{
			`ALTER TABLE smtp_accounts ADD COLUMN dkim_enabled INTEGER NOT NULL DEFAULT 0 CHECK (dkim_enabled IN (0, 1));`,
			`ALTER TABLE smtp_accounts ADD COLUMN dkim_domain TEXT NOT NULL DEFAULT '';`,
			`ALTER TABLE smtp_accounts ADD COLUMN dkim_selector TEXT NOT NULL DEFAULT '';`,
			`ALTER TABLE smtp_accounts ADD COLUMN dkim_private_key_enc TEXT NOT NULL DEFAULT '';`,
			`ALTER TABLE smtp_accounts ADD COLUMN custom_headers_json TEXT NOT NULL DEFAULT '';`,
			`ALTER TABLE campaigns ADD COLUMN custom_headers_json TEXT NOT NULL DEFAULT '';`,
			`CREATE INDEX IF NOT EXISTS idx_campaign_send_logs_smtp_day ON campaign_send_logs(smtp_account_id, status, created_at);`,
		}, "\n"),
		ApplyTx: func(ctx context.Context, tx *sql.Tx) error {
			for _, c := range [][3]string{
				{"smtp_accounts", "dkim_enabled", "INTEGER NOT NULL DEFAULT 0 CHECK (dkim_enabled IN (0, 1))"},
				{"smtp_accounts", "dkim_domain", "TEXT NOT NULL DEFAULT ''"},
				{"smtp_accounts", "dkim_selector", "TEXT NOT NULL DEFAULT ''"},
				{"smtp_accounts", "dkim_private_key_enc", "TEXT NOT NULL DEFAULT ''"},
				{"smtp_accounts", "custom_headers_json", "TEXT NOT NULL DEFAULT ''"},
				{"campaigns", "custom_headers_json", "TEXT NOT NULL DEFAULT ''"},
			} {
				if err := addColumnIfMissing(ctx, tx, c[0], c[1], c[2]); err != nil {
					return err
				}
			}
			_, err := tx.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS idx_campaign_send_logs_smtp_day ON campaign_send_logs(smtp_account_id, status, created_at)`)
			return wrapErr("create idx_campaign_send_logs_smtp_day", err)
		},
	},
	{
		Version:          3,
		Name:             "beacon_victims_soft_listener_ref",
		SQL:              "rebuild beacon_victims without hard listener_id foreign key so archived campaigns remain restorable after listener deletion",
		NonTransactional: true,
		ApplyDB:          migrateBeaconVictimsSoftListenerRef,
	},
	{
		Version: 4,
		Name:    "perf_indexes_warmup_and_bounces",
		SQL: strings.Join([]string{
			`CREATE INDEX IF NOT EXISTS idx_campaign_events_token ON campaign_events(token_id);`,
			`CREATE INDEX IF NOT EXISTS idx_campaign_events_archive_token ON campaign_events_archive(token_id);`,
			`CREATE INDEX IF NOT EXISTS idx_campaign_events_archive_created_type ON campaign_events_archive(created_at, event_type);`,
			`CREATE INDEX IF NOT EXISTS idx_campaign_tracking_tokens_parent ON campaign_tracking_tokens(parent_token_id);`,
			`CREATE INDEX IF NOT EXISTS idx_campaigns_site_service ON campaigns(site_service_id);`,
			`CREATE INDEX IF NOT EXISTS idx_flow_sessions_campaign ON flow_sessions(campaign_id);`,
			`CREATE INDEX IF NOT EXISTS idx_flow_sessions_target_active ON flow_sessions(target_id, last_active_at);`,
			`CREATE INDEX IF NOT EXISTS idx_campaign_send_logs_target ON campaign_send_logs(target_id);`,
			`CREATE INDEX IF NOT EXISTS idx_user_sessions_expires ON user_sessions(expires_at);`,
			`CREATE INDEX IF NOT EXISTS idx_campaign_targets_status_send ON campaign_targets(status, send_status);`,
			`DROP INDEX IF EXISTS idx_campaign_tracking_tokens_hash;`,
			`DROP INDEX IF EXISTS idx_flow_sessions_token;`,
			`DROP INDEX IF EXISTS idx_user_sessions_token_hash;`,
			`ALTER TABLE smtp_accounts ADD COLUMN warmup_enabled INTEGER NOT NULL DEFAULT 0 CHECK (warmup_enabled IN (0, 1));`,
			`ALTER TABLE smtp_accounts ADD COLUMN warmup_start_cap INTEGER NOT NULL DEFAULT 0;`,
			`ALTER TABLE smtp_accounts ADD COLUMN warmup_daily_step INTEGER NOT NULL DEFAULT 0;`,
			`ALTER TABLE smtp_accounts ADD COLUMN warmup_started_at INTEGER;`,
			`CREATE TABLE IF NOT EXISTS email_bounces (email TEXT PRIMARY KEY, reason TEXT NOT NULL DEFAULT '', smtp_account_id TEXT NOT NULL DEFAULT '', campaign_id TEXT NOT NULL DEFAULT '', bounce_count INTEGER NOT NULL DEFAULT 1, last_bounced_at INTEGER NOT NULL, created_at INTEGER NOT NULL);`,
			`CREATE INDEX IF NOT EXISTS idx_email_bounces_last_bounced ON email_bounces(last_bounced_at DESC);`,
		}, "\n"),
		ApplyTx: migrateV4WarmupAndBounces,
	},
	{
		Version: 5,
		Name:    "drill_kits_library",
		SQL: strings.Join([]string{
			`CREATE TABLE IF NOT EXISTS drill_kits (id TEXT PRIMARY KEY, kind TEXT NOT NULL CHECK (kind IN ('bundle', 'email', 'scenario')), name TEXT NOT NULL, description TEXT NOT NULL DEFAULT '', category TEXT NOT NULL DEFAULT 'general', channel TEXT NOT NULL DEFAULT '', difficulty TEXT NOT NULL DEFAULT '', accent_color TEXT NOT NULL DEFAULT '#2563eb', tags_json TEXT NOT NULL DEFAULT '[]', highlights_json TEXT NOT NULL DEFAULT '[]', email_snapshot_json TEXT NOT NULL DEFAULT '', scenario_snapshot_json TEXT NOT NULL DEFAULT '', created_by TEXT NOT NULL DEFAULT '', created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL);`,
			`CREATE INDEX IF NOT EXISTS idx_drill_kits_kind_updated ON drill_kits(kind, updated_at DESC);`,
		}, "\n"),
	},
	{
		Version: 6,
		Name:    "mcp_tool_call_stats",
		SQL: strings.Join([]string{
			`CREATE TABLE IF NOT EXISTS mcp_tool_call_stats (tool_name TEXT NOT NULL, tool_group TEXT NOT NULL, token_id TEXT NOT NULL DEFAULT '', call_count INTEGER NOT NULL DEFAULT 0, success_count INTEGER NOT NULL DEFAULT 0, error_count INTEGER NOT NULL DEFAULT 0, total_duration_ms INTEGER NOT NULL DEFAULT 0, last_called_at INTEGER NOT NULL DEFAULT 0, PRIMARY KEY (tool_name, token_id));`,
			`CREATE INDEX IF NOT EXISTS idx_mcp_tool_call_stats_group ON mcp_tool_call_stats(tool_group);`,
			`CREATE INDEX IF NOT EXISTS idx_mcp_tool_call_stats_token ON mcp_tool_call_stats(token_id);`,
			`CREATE INDEX IF NOT EXISTS idx_mcp_tool_call_stats_last ON mcp_tool_call_stats(last_called_at DESC);`,
		}, "\n"),
	},
	{
		Version:          7,
		Name:             "campaign_events_page_link_download",
		SQL:              "ALTER TABLE campaign_events CHECK ADD ('page_link_clicked','file_downloaded');\nALTER TABLE campaign_events_archive CHECK ADD ('page_link_clicked','file_downloaded');",
		NonTransactional: true,
		ApplyDB:          migrateCampaignEventsPageLinkDownload,
	},
	{
		Version: 8,
		Name:    "attachments_dynamic_docs",
		SQL: strings.Join([]string{
			`ALTER TABLE attachments ADD COLUMN kind TEXT NOT NULL DEFAULT 'static';`,
			`ALTER TABLE attachments ADD COLUMN spec_json TEXT NOT NULL DEFAULT '';`,
		}, "\n"),
		ApplyTx: func(ctx context.Context, tx *sql.Tx) error {
			ok, err := tableExists(ctx, tx, "attachments")
			if err != nil || !ok {
				return err
			}
			for _, c := range [][3]string{
				{"attachments", "kind", "TEXT NOT NULL DEFAULT 'static'"},
				{"attachments", "spec_json", "TEXT NOT NULL DEFAULT ''"},
			} {
				if err := addColumnIfMissing(ctx, tx, c[0], c[1], c[2]); err != nil {
					return err
				}
			}
			return nil
		},
	},
	{
		Version: 9,
		Name:    "campaign_redact_passwords_and_site_callbacks",
		SQL: strings.Join([]string{
			`ALTER TABLE campaigns ADD COLUMN redact_passwords INTEGER NOT NULL DEFAULT 0 CHECK (redact_passwords IN (0, 1));`,
			`CREATE TABLE IF NOT EXISTS site_callback_captures (id TEXT PRIMARY KEY, site_service_id TEXT NOT NULL, rule_path TEXT NOT NULL DEFAULT '', method TEXT NOT NULL DEFAULT 'GET', request_path TEXT NOT NULL DEFAULT '/', query_json TEXT NOT NULL DEFAULT '{}', headers_json TEXT NOT NULL DEFAULT '{}', body_preview TEXT NOT NULL DEFAULT '', body_bytes INTEGER NOT NULL DEFAULT 0, body_truncated INTEGER NOT NULL DEFAULT 0 CHECK (body_truncated IN (0, 1)), content_type TEXT NOT NULL DEFAULT '', redacted_keys_json TEXT NOT NULL DEFAULT '[]', source_ip TEXT NOT NULL DEFAULT '', user_agent TEXT NOT NULL DEFAULT '', referer TEXT NOT NULL DEFAULT '', origin TEXT NOT NULL DEFAULT '', campaign_id TEXT NOT NULL DEFAULT '', target_id TEXT NOT NULL DEFAULT '', token_id TEXT NOT NULL DEFAULT '', target_email TEXT NOT NULL DEFAULT '', attributed INTEGER NOT NULL DEFAULT 0 CHECK (attributed IN (0, 1)), created_at INTEGER NOT NULL, FOREIGN KEY (site_service_id) REFERENCES site_services(id) ON DELETE CASCADE);`,
			`CREATE INDEX IF NOT EXISTS idx_site_callback_captures_site_created ON site_callback_captures(site_service_id, created_at DESC);`,
			`CREATE INDEX IF NOT EXISTS idx_site_callback_captures_campaign ON site_callback_captures(campaign_id, created_at DESC);`,
		}, "\n"),
		ApplyTx: func(ctx context.Context, tx *sql.Tx) error {
			if ok, err := tableExists(ctx, tx, "campaigns"); err != nil {
				return err
			} else if ok {
				if err := addColumnIfMissing(ctx, tx, "campaigns", "redact_passwords", "INTEGER NOT NULL DEFAULT 0 CHECK (redact_passwords IN (0, 1))"); err != nil {
					return err
				}
			}
			for _, stmt := range []string{
				`CREATE TABLE IF NOT EXISTS site_callback_captures (id TEXT PRIMARY KEY, site_service_id TEXT NOT NULL, rule_path TEXT NOT NULL DEFAULT '', method TEXT NOT NULL DEFAULT 'GET', request_path TEXT NOT NULL DEFAULT '/', query_json TEXT NOT NULL DEFAULT '{}', headers_json TEXT NOT NULL DEFAULT '{}', body_preview TEXT NOT NULL DEFAULT '', body_bytes INTEGER NOT NULL DEFAULT 0, body_truncated INTEGER NOT NULL DEFAULT 0 CHECK (body_truncated IN (0, 1)), content_type TEXT NOT NULL DEFAULT '', redacted_keys_json TEXT NOT NULL DEFAULT '[]', source_ip TEXT NOT NULL DEFAULT '', user_agent TEXT NOT NULL DEFAULT '', referer TEXT NOT NULL DEFAULT '', origin TEXT NOT NULL DEFAULT '', campaign_id TEXT NOT NULL DEFAULT '', target_id TEXT NOT NULL DEFAULT '', token_id TEXT NOT NULL DEFAULT '', target_email TEXT NOT NULL DEFAULT '', attributed INTEGER NOT NULL DEFAULT 0 CHECK (attributed IN (0, 1)), created_at INTEGER NOT NULL, FOREIGN KEY (site_service_id) REFERENCES site_services(id) ON DELETE CASCADE)`,
				`CREATE INDEX IF NOT EXISTS idx_site_callback_captures_site_created ON site_callback_captures(site_service_id, created_at DESC)`,
				`CREATE INDEX IF NOT EXISTS idx_site_callback_captures_campaign ON site_callback_captures(campaign_id, created_at DESC)`,
			} {
				if _, err := tx.ExecContext(ctx, stmt); err != nil {
					return fmt.Errorf("migration v9 (%s): %w", stmt[:40], err)
				}
			}
			return nil
		},
	},
	{
		Version:          10,
		Name:             "fix_archive_fk_and_cleanup_indexes",
		SQL:              "rebuild campaign_events_archive with campaign_id FK only;\nDROP INDEX IF EXISTS idx_campaign_events_created_date;\nDROP INDEX IF EXISTS idx_campaign_events_type;",
		NonTransactional: true,
		ApplyDB:          migrateV10ArchiveFKAndIndexCleanup,
	},
	{
		Version:          11,
		Name:             "entity_config_columns_and_snapshots",
		SQL:              "move site_config/cf_tunnel_token/scenario_config/scenario_snapshot out of system_settings into entity columns and scenario_published_snapshots; add FK cascade on site_assets",
		NonTransactional: true,
		ApplyDB:          migrateV11EntityConfigAndSnapshots,
	},
	{
		Version: 12,
		Name:    "campaign_canary_runs",
		SQL: strings.Join([]string{
			`CREATE TABLE IF NOT EXISTS campaign_canary_targets (id TEXT PRIMARY KEY, campaign_id TEXT NOT NULL, email TEXT NOT NULL, display_name TEXT NOT NULL DEFAULT '', smtp_account_id TEXT NOT NULL DEFAULT '', smtp_account_name TEXT NOT NULL DEFAULT '', send_status TEXT NOT NULL DEFAULT 'pending' CHECK (send_status IN ('pending', 'sent', 'failed')), send_error TEXT NOT NULL DEFAULT '', sent_at INTEGER, opened_at INTEGER, clicked_at INTEGER, qr_scanned_at INTEGER, visited_at INTEGER, downloaded_at INTEGER, submitted_at INTEGER, callback_at INTEGER, last_event_type TEXT NOT NULL DEFAULT '', last_event_at INTEGER, last_ip TEXT NOT NULL DEFAULT '', created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL, FOREIGN KEY (campaign_id) REFERENCES campaigns(id) ON DELETE CASCADE);`,
			`CREATE INDEX IF NOT EXISTS idx_campaign_canary_targets_campaign ON campaign_canary_targets(campaign_id, created_at DESC);`,
			`CREATE TABLE IF NOT EXISTS campaign_canary_tokens (id TEXT PRIMARY KEY, campaign_id TEXT NOT NULL, canary_target_id TEXT NOT NULL, token_hash TEXT NOT NULL UNIQUE, token_type TEXT NOT NULL CHECK (token_type IN ('open', 'click', 'qr', 'page')), parent_token_id TEXT, label TEXT NOT NULL DEFAULT '', expires_at INTEGER NOT NULL, first_seen_at INTEGER, last_seen_at INTEGER, created_at INTEGER NOT NULL, FOREIGN KEY (campaign_id) REFERENCES campaigns(id) ON DELETE CASCADE, FOREIGN KEY (canary_target_id) REFERENCES campaign_canary_targets(id) ON DELETE CASCADE, FOREIGN KEY (parent_token_id) REFERENCES campaign_canary_tokens(id) ON DELETE CASCADE);`,
			`CREATE INDEX IF NOT EXISTS idx_campaign_canary_tokens_campaign ON campaign_canary_tokens(campaign_id);`,
			`CREATE INDEX IF NOT EXISTS idx_campaign_canary_tokens_target ON campaign_canary_tokens(canary_target_id);`,
			`CREATE TABLE IF NOT EXISTS campaign_canary_events (id TEXT PRIMARY KEY, campaign_id TEXT NOT NULL, canary_target_id TEXT NOT NULL, token_id TEXT, event_type TEXT NOT NULL, page_id TEXT NOT NULL DEFAULT '', ip TEXT NOT NULL DEFAULT '', user_agent TEXT NOT NULL DEFAULT '', metadata_json TEXT NOT NULL DEFAULT '{}', created_at INTEGER NOT NULL, FOREIGN KEY (campaign_id) REFERENCES campaigns(id) ON DELETE CASCADE, FOREIGN KEY (canary_target_id) REFERENCES campaign_canary_targets(id) ON DELETE CASCADE);`,
			`CREATE INDEX IF NOT EXISTS idx_campaign_canary_events_campaign_created ON campaign_canary_events(campaign_id, created_at DESC);`,
			`CREATE INDEX IF NOT EXISTS idx_campaign_canary_events_target ON campaign_canary_events(canary_target_id, created_at DESC);`,
		}, "\n"),
	},
	{
		Version: 13,
		Name:    "campaign_send_jobs_target_ids",
		SQL:     `ALTER TABLE campaign_send_jobs ADD COLUMN target_ids_json TEXT NOT NULL DEFAULT '';`,
		ApplyTx: func(ctx context.Context, tx *sql.Tx) error {
			if ok, err := tableExists(ctx, tx, "campaign_send_jobs"); err != nil {
				return err
			} else if ok {
				return addColumnIfMissing(ctx, tx, "campaign_send_jobs", "target_ids_json", "TEXT NOT NULL DEFAULT ''")
			}
			return nil
		},
	},
	{
		Version: 14,
		Name:    "cleanup_dynamic_attachments",
		SQL: strings.Join([]string{
			`DELETE FROM attachments WHERE kind IN ('pdf_doc', 'ics_invite') OR storage_name LIKE 'virtual-%';`,
			`UPDATE attachments SET kind = 'static', spec_json = '' WHERE kind != 'static' OR spec_json != '';`,
		}, "\n"),
		ApplyTx: func(ctx context.Context, tx *sql.Tx) error {
			ok, err := tableExists(ctx, tx, "attachments")
			if err != nil || !ok {
				return err
			}
			hasKind, err := columnExists(ctx, tx, "attachments", "kind")
			if err != nil || !hasKind {
				return err
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM attachments WHERE kind IN ('pdf_doc', 'ics_invite') OR storage_name LIKE 'virtual-%'`); err != nil {
				return fmt.Errorf("migration v14 (delete virtual attachments): %w", err)
			}
			if _, err := tx.ExecContext(ctx, `UPDATE attachments SET kind = 'static', spec_json = '' WHERE kind != 'static' OR spec_json != ''`); err != nil {
				return fmt.Errorf("migration v14 (normalize attachments): %w", err)
			}
			return nil
		},
	},
	{
		Version:          15,
		Name:             "site_callback_captures_soft_site_ref",
		SQL:              "rebuild site_callback_captures without hard site_service_id foreign key so archived campaigns remain restorable after site deletion",
		NonTransactional: true,
		ApplyDB:          migrateSiteCallbackCapturesSoftSiteRef,
	},
	{
		Version: 16,
		Name:    "smtp_account_and_pool_rate_caps",
		SQL: strings.Join([]string{
			`ALTER TABLE smtp_accounts ADD COLUMN min_interval_sec INTEGER NOT NULL DEFAULT 0;`,
			`ALTER TABLE smtp_accounts ADD COLUMN daily_cap INTEGER NOT NULL DEFAULT 0;`,
			`ALTER TABLE smtp_accounts ADD COLUMN hourly_cap INTEGER NOT NULL DEFAULT 0;`,
			`ALTER TABLE smtp_pool_members ADD COLUMN hourly_cap INTEGER NOT NULL DEFAULT 0;`,
			`ALTER TABLE smtp_pool_members ADD COLUMN min_interval_sec INTEGER NOT NULL DEFAULT 0;`,
		}, "\n"),
		ApplyTx: func(ctx context.Context, tx *sql.Tx) error {
			if ok, err := tableExists(ctx, tx, "smtp_accounts"); err != nil {
				return err
			} else if ok {
				for _, c := range [][3]string{
					{"smtp_accounts", "min_interval_sec", "INTEGER NOT NULL DEFAULT 0"},
					{"smtp_accounts", "daily_cap", "INTEGER NOT NULL DEFAULT 0"},
					{"smtp_accounts", "hourly_cap", "INTEGER NOT NULL DEFAULT 0"},
				} {
					if err := addColumnIfMissing(ctx, tx, c[0], c[1], c[2]); err != nil {
						return err
					}
				}
			}
			if ok, err := tableExists(ctx, tx, "smtp_pool_members"); err != nil {
				return err
			} else if ok {
				for _, c := range [][3]string{
					{"smtp_pool_members", "hourly_cap", "INTEGER NOT NULL DEFAULT 0"},
					{"smtp_pool_members", "min_interval_sec", "INTEGER NOT NULL DEFAULT 0"},
				} {
					if err := addColumnIfMissing(ctx, tx, c[0], c[1], c[2]); err != nil {
						return err
					}
				}
			}
			return nil
		},
	},
	{
		Version:          17,
		Name:             "schema_cleanup_bindings_and_perf_indexes",
		SQL:              "merge campaign_events_archive into campaign_events; drop dead columns/CHECKs/indexes; add site_scenario_bindings; backfill send_logs/targets/webhooks/snapshots; fold perf indexes into schema",
		NonTransactional: true,
		ApplyDB:          migrateV17SchemaCleanup,
	},
}

func migrateV4WarmupAndBounces(ctx context.Context, tx *sql.Tx) error {
	if ok, err := tableExists(ctx, tx, "smtp_accounts"); err != nil {
		return err
	} else if ok {
		for _, c := range [][3]string{
			{"smtp_accounts", "warmup_enabled", "INTEGER NOT NULL DEFAULT 0 CHECK (warmup_enabled IN (0, 1))"},
			{"smtp_accounts", "warmup_start_cap", "INTEGER NOT NULL DEFAULT 0"},
			{"smtp_accounts", "warmup_daily_step", "INTEGER NOT NULL DEFAULT 0"},
			{"smtp_accounts", "warmup_started_at", "INTEGER"},
		} {
			if err := addColumnIfMissing(ctx, tx, c[0], c[1], c[2]); err != nil {
				return err
			}
		}
	}
	if _, err := tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS email_bounces (email TEXT PRIMARY KEY, reason TEXT NOT NULL DEFAULT '', smtp_account_id TEXT NOT NULL DEFAULT '', campaign_id TEXT NOT NULL DEFAULT '', bounce_count INTEGER NOT NULL DEFAULT 1, last_bounced_at INTEGER NOT NULL, created_at INTEGER NOT NULL)`); err != nil {
		return fmt.Errorf("migration v4 (create email_bounces): %w", err)
	}
	for _, idx := range [][2]string{
		{"email_bounces", `CREATE INDEX IF NOT EXISTS idx_email_bounces_last_bounced ON email_bounces(last_bounced_at DESC)`},
		{"campaign_events", `CREATE INDEX IF NOT EXISTS idx_campaign_events_token ON campaign_events(token_id)`},
		{"campaign_events_archive", `CREATE INDEX IF NOT EXISTS idx_campaign_events_archive_token ON campaign_events_archive(token_id)`},
		{"campaign_events_archive", `CREATE INDEX IF NOT EXISTS idx_campaign_events_archive_created_type ON campaign_events_archive(created_at, event_type)`},
		{"campaign_tracking_tokens", `CREATE INDEX IF NOT EXISTS idx_campaign_tracking_tokens_parent ON campaign_tracking_tokens(parent_token_id)`},
		{"campaigns", `CREATE INDEX IF NOT EXISTS idx_campaigns_site_service ON campaigns(site_service_id)`},
		{"flow_sessions", `CREATE INDEX IF NOT EXISTS idx_flow_sessions_campaign ON flow_sessions(campaign_id)`},
		{"flow_sessions", `CREATE INDEX IF NOT EXISTS idx_flow_sessions_target_active ON flow_sessions(target_id, last_active_at)`},
		{"campaign_send_logs", `CREATE INDEX IF NOT EXISTS idx_campaign_send_logs_target ON campaign_send_logs(target_id)`},
		{"user_sessions", `CREATE INDEX IF NOT EXISTS idx_user_sessions_expires ON user_sessions(expires_at)`},
		{"campaign_targets", `CREATE INDEX IF NOT EXISTS idx_campaign_targets_status_send ON campaign_targets(status, send_status)`},
	} {
		if ok, err := tableExists(ctx, tx, idx[0]); err != nil {
			return err
		} else if ok {
			if _, err := tx.ExecContext(ctx, idx[1]); err != nil {
				return fmt.Errorf("migration v4 (%s): %w", idx[1], err)
			}
		}
	}
	for _, drop := range []string{
		`DROP INDEX IF EXISTS idx_campaign_tracking_tokens_hash`,
		`DROP INDEX IF EXISTS idx_flow_sessions_token`,
		`DROP INDEX IF EXISTS idx_user_sessions_token_hash`,
	} {
		if _, err := tx.ExecContext(ctx, drop); err != nil {
			return fmt.Errorf("migration v4 (%s): %w", drop, err)
		}
	}
	return nil
}

func ensureIncrementalAutoVacuum(ctx context.Context, db *sql.DB) error {
	mode, err := queryScalar[int](ctx, db, `PRAGMA auto_vacuum`)
	if err != nil {
		return fmt.Errorf("read auto_vacuum: %w", err)
	}
	if mode == 2 {
		return nil
	}
	if _, err := db.ExecContext(ctx, `PRAGMA auto_vacuum = INCREMENTAL`); err != nil {
		return fmt.Errorf("enable auto_vacuum=INCREMENTAL: %w", err)
	}
	_, err = db.ExecContext(ctx, `VACUUM`)
	return wrapErr("rewrite database for incremental auto_vacuum", err)
}

func schemaChecksum(sqlText string) string {
	sum := sha256.Sum256([]byte(strings.ReplaceAll(sqlText, "\r\n", "\n")))
	return hex.EncodeToString(sum[:])
}

func Migrate(ctx context.Context, db *sql.DB) error {
	if db == nil {
		return errors.New("migrate: nil database")
	}
	fresh, err := databaseIsEmpty(ctx, db)
	if err != nil {
		return err
	}
	if fresh {
		return applySchema(ctx, db)
	}
	return verifyOrUpgrade(ctx, db)
}

func databaseIsEmpty(ctx context.Context, db *sql.DB) (bool, error) {
	n, err := queryCount(ctx, db, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'`)
	return n == 0, wrapErr("probe database", err)
}

func tableExists(ctx context.Context, exec sqlExecutor, name string) (bool, error) {
	n, err := queryCount(ctx, exec, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?`, name)
	return n > 0, wrapErr("probe table "+name, err)
}

func columnExists(ctx context.Context, exec sqlExecutor, table, column string) (bool, error) {
	n, err := queryCount(ctx, exec, `SELECT COUNT(*) FROM pragma_table_info(?) WHERE name = ?`, table, column)
	return n > 0, wrapErr("probe column "+table+"."+column, err)
}

func withForeignKeysOff(ctx context.Context, db *sql.DB, label string, fn func(tx *sql.Tx) error) error {
	if _, err := db.ExecContext(ctx, `PRAGMA foreign_keys=OFF`); err != nil {
		return fmt.Errorf("%s: disable foreign keys: %w", label, err)
	}
	defer func() { _, _ = db.ExecContext(context.Background(), `PRAGMA foreign_keys=ON`) }()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("%s: begin tx: %w", label, err)
	}
	defer tx.Rollback()
	if err := fn(tx); err != nil {
		return err
	}
	if err := checkForeignKeys(ctx, tx, label); err != nil {
		return err
	}
	return wrapErr(label+": commit", tx.Commit())
}

func applySchema(ctx context.Context, db *sql.DB) error {
	statements, err := splitSQLStatements(schemaSQL)
	if err != nil {
		return fmt.Errorf("parse schema: %w", err)
	}
	if len(statements) == 0 {
		return errors.New("schema is empty")
	}
	prevMax := db.Stats().MaxOpenConnections
	db.SetMaxOpenConns(1)
	defer db.SetMaxOpenConns(prevMax)

	if err := ensureIncrementalAutoVacuum(ctx, db); err != nil {
		return fmt.Errorf("schema apply: %w", err)
	}
	if err := withForeignKeysOff(ctx, db, "schema apply", func(tx *sql.Tx) error {
		for _, stmt := range statements {
			if _, err := tx.ExecContext(ctx, stmt); err != nil {
				return fmt.Errorf("apply schema: %w", err)
			}
		}
		for _, ddl := range []string{schemaStampSQL, schemaMigrationsSQL} {
			if _, err := tx.ExecContext(ctx, ddl); err != nil {
				return fmt.Errorf("apply schema bookkeeping: %w", err)
			}
		}
		now := doctime.Now()
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_stamp (version, applied_at, checksum) VALUES (?, ?, ?)`,
			schemaVersion, now, schemaChecksum(schemaSQL)); err != nil {
			return fmt.Errorf("apply schema: stamp: %w", err)
		}
		for _, m := range incrementalMigrations {
			if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations (version, name, checksum, applied_at) VALUES (?, ?, ?, ?)`,
				m.Version, m.Name, schemaChecksum(m.SQL), now); err != nil {
				return fmt.Errorf("apply schema: record migration %d: %w", m.Version, err)
			}
		}
		return nil
	}); err != nil {
		return err
	}
	logutil.Infof("migrate: applied fresh schema (%d statements, %d migrations recorded, auto_vacuum=INCREMENTAL)",
		len(statements), len(incrementalMigrations))
	return nil
}

func verifyOrUpgrade(ctx context.Context, db *sql.DB) error {
	hasStamp, err := tableExists(ctx, db, "schema_stamp")
	if err != nil {
		return err
	}
	hasMigrations, err := tableExists(ctx, db, "schema_migrations")
	if err != nil {
		return err
	}
	if !hasStamp && !hasMigrations {
		return errors.New("this database has tables but no schema stamp — it was not created by this build. Move the file aside (e.g. rename fishtool.db to fishtool.db.old) and start again; a fresh database is created from the current schema")
	}

	currentStamp := schemaChecksum(schemaSQL)
	if !hasMigrations {
		checksum, err := readSchemaStamp(ctx, db)
		if err != nil {
			return err
		}
		if checksum == currentStamp {
			return bootstrapMigrationsBookkeeping(ctx, db, latestMigrationVersion())
		}
		baseVer, known := knownBaselineStamps[checksum]
		if !known {
			return fmt.Errorf("unrecognized schema stamp (recorded %s, build has %s) — cannot safely upgrade in place. If this database is from an unsupported dev build, move the file aside (e.g. rename fishtool.db to fishtool.db.old) and start again",
				shortChecksum(checksum), shortChecksum(currentStamp))
		}
		return runPendingMigrations(ctx, db, migrationsAfter(baseVer), baseVer)
	}

	applied, maxApplied, err := loadAppliedMigrations(ctx, db)
	if err != nil {
		return err
	}
	if latest := latestMigrationVersion(); maxApplied > latest {
		return fmt.Errorf("database schema migration version %d is newer than this build (max %d) — refusing to downgrade", maxApplied, latest)
	}

	byVersion := make(map[int]schemaMigration, len(incrementalMigrations))
	for _, m := range incrementalMigrations {
		byVersion[m.Version] = m
	}
	for ver, got := range applied {
		m, ok := byVersion[ver]
		if !ok {
			return fmt.Errorf("database records unknown migration version %d — refusing to open divergent schema", ver)
		}
		if want := schemaChecksum(m.SQL); got != want {
			return fmt.Errorf("migration %03d_%s checksum mismatch (recorded %s, build has %s) — database history diverges from this build",
				m.Version, m.Name, shortChecksum(got), shortChecksum(want))
		}
	}

	var pending []schemaMigration
	for _, m := range incrementalMigrations {
		if _, ok := applied[m.Version]; !ok {
			pending = append(pending, m)
		}
	}
	if len(pending) == 0 {
		if hasStamp {
			checksum, err := readSchemaStamp(ctx, db)
			if err != nil {
				return err
			}
			if checksum != currentStamp {
				if _, known := knownBaselineStamps[checksum]; known {
					// Recover cleanly when a previous upgrade recorded all migrations in
					// schema_migrations but crashed before updating schema_stamp.
					if _, err := db.ExecContext(ctx,
						`UPDATE schema_stamp SET applied_at = ?, checksum = ? WHERE version = ?`,
						doctime.Now(), currentStamp, schemaVersion); err != nil {
						return fmt.Errorf("heal schema_stamp after interrupted upgrade: %w", err)
					}
					logutil.Warnf("migrate: healed stale baseline schema_stamp (%s -> %s)", shortChecksum(checksum), shortChecksum(currentStamp))
					return nil
				}
				return fmt.Errorf("unrecognized schema stamp (recorded %s, build has %s) — schema_stamp disagrees with the current build even though all migrations are recorded",
					shortChecksum(checksum), shortChecksum(currentStamp))
			}
		}
		return nil
	}
	return runPendingMigrations(ctx, db, pending, maxApplied)
}

func readSchemaStamp(ctx context.Context, db *sql.DB) (string, error) {
	checksum, err := queryScalar[string](ctx, db, `SELECT checksum FROM schema_stamp WHERE version = ?`, schemaVersion)
	if errors.Is(err, sql.ErrNoRows) {
		return "", errors.New("schema stamp row missing — this database's bookkeeping is inconsistent with the current build. Move the file aside (e.g. rename fishtool.db to fishtool.db.old) and start again")
	}
	return checksum, wrapErr("read schema stamp", err)
}

func loadAppliedMigrations(ctx context.Context, db *sql.DB) (map[int]string, int, error) {
	applied, err := queryMap[int, string](ctx, db, `SELECT version, checksum FROM schema_migrations ORDER BY version ASC`)
	if err != nil {
		return nil, 0, fmt.Errorf("read schema_migrations: %w", err)
	}
	maxVer := 0
	for ver := range applied {
		if ver > maxVer {
			maxVer = ver
		}
	}
	return applied, maxVer, nil
}

func latestMigrationVersion() int {
	maxVer := 0
	for _, m := range incrementalMigrations {
		if m.Version > maxVer {
			maxVer = m.Version
		}
	}
	return maxVer
}

func migrationsAfter(version int) []schemaMigration {
	var out []schemaMigration
	for _, m := range incrementalMigrations {
		if m.Version > version {
			out = append(out, m)
		}
	}
	return out
}

func bootstrapMigrationsBookkeeping(ctx context.Context, db *sql.DB, upTo int) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin migrations bootstrap: %w", err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, schemaMigrationsSQL); err != nil {
		return fmt.Errorf("create schema_migrations: %w", err)
	}
	now := doctime.Now()
	for _, m := range incrementalMigrations {
		if m.Version > upTo {
			continue
		}
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO schema_migrations (version, name, checksum, applied_at) VALUES (?, ?, ?, ?)`,
			m.Version, m.Name, schemaChecksum(m.SQL), now); err != nil {
			return fmt.Errorf("seed migration %d: %w", m.Version, err)
		}
	}
	return tx.Commit()
}

func runPendingMigrations(ctx context.Context, db *sql.DB, pending []schemaMigration, baselineVersion int) error {
	if len(pending) == 0 {
		return nil
	}
	prevMax := db.Stats().MaxOpenConnections
	db.SetMaxOpenConns(1)
	defer db.SetMaxOpenConns(prevMax)

	backupPath, err := createPreMigrationBackup(ctx, db)
	if err != nil {
		return fmt.Errorf("pre-migration backup failed (database untouched): %w", err)
	}
	if backupPath != "" {
		logutil.Infof("migrate: created pre-migration hot backup at %s", backupPath)
	}
	for _, ddl := range []string{schemaStampSQL, schemaMigrationsSQL} {
		if _, err := db.ExecContext(ctx, ddl); err != nil {
			return fmt.Errorf("ensure migration bookkeeping: %w", err)
		}
	}
	if baselineVersion > 0 {
		if err := bootstrapMigrationsBookkeeping(ctx, db, baselineVersion); err != nil {
			return err
		}
	}
	for i, m := range pending {
		isLast := i == len(pending)-1
		if err := applyOneMigration(ctx, db, m, isLast); err != nil {
			if backupPath != "" {
				return fmt.Errorf("migration %03d_%s failed (rollback backup saved at %s): %w", m.Version, m.Name, backupPath, err)
			}
			return fmt.Errorf("migration %03d_%s failed: %w", m.Version, m.Name, err)
		}
		logutil.Infof("migrate: applied %03d_%s", m.Version, m.Name)
	}
	if pending[len(pending)-1].NonTransactional {
		if _, err := db.ExecContext(ctx,
			`INSERT INTO schema_stamp (version, applied_at, checksum) VALUES (?, ?, ?) ON CONFLICT(version) DO UPDATE SET applied_at = excluded.applied_at, checksum = excluded.checksum`,
			schemaVersion, doctime.Now(), schemaChecksum(schemaSQL)); err != nil {
			return fmt.Errorf("update schema_stamp: %w", err)
		}
	}
	logutil.Infof("migrate: completed %d incremental migration(s)", len(pending))
	return nil
}

func execSQLStatements(ctx context.Context, exec sqlExecutor, sqlText string) error {
	stmts, err := splitSQLStatements(sqlText)
	if err != nil {
		return fmt.Errorf("parse SQL: %w", err)
	}
	for _, stmt := range stmts {
		if _, err := exec.ExecContext(ctx, stmt); err != nil {
			return err
		}
	}
	return nil
}

func applyOneMigration(ctx context.Context, db *sql.DB, m schemaMigration, updateStamp bool) error {
	checksum := schemaChecksum(m.SQL)
	if m.NonTransactional {
		if m.ApplyDB != nil {
			if err := m.ApplyDB(ctx, db); err != nil {
				return err
			}
		} else if err := execSQLStatements(ctx, db, m.SQL); err != nil {
			return err
		}
		_, err := db.ExecContext(ctx, `INSERT INTO schema_migrations (version, name, checksum, applied_at) VALUES (?, ?, ?, ?)`,
			m.Version, m.Name, checksum, doctime.Now())
		return err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback()
	if m.ApplyTx != nil {
		if err := m.ApplyTx(ctx, tx); err != nil {
			return err
		}
	} else if err := execSQLStatements(ctx, tx, m.SQL); err != nil {
		return err
	}
	if err := checkForeignKeys(ctx, tx, fmt.Sprintf("migration %03d_%s", m.Version, m.Name)); err != nil {
		return err
	}
	now := doctime.Now()
	if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations (version, name, checksum, applied_at) VALUES (?, ?, ?, ?)`,
		m.Version, m.Name, checksum, now); err != nil {
		return fmt.Errorf("record migration: %w", err)
	}
	if updateStamp {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO schema_stamp (version, applied_at, checksum) VALUES (?, ?, ?) ON CONFLICT(version) DO UPDATE SET applied_at = excluded.applied_at, checksum = excluded.checksum`,
			schemaVersion, now, schemaChecksum(schemaSQL)); err != nil {
			return fmt.Errorf("update schema_stamp: %w", err)
		}
	}
	return tx.Commit()
}

func checkForeignKeys(ctx context.Context, tx *sql.Tx, label string) error {
	violations := 0
	err := forEachRow(ctx, tx, `SELECT "table", rowid FROM pragma_foreign_key_check`, nil, func(rowScanner) error {
		violations++
		return nil
	})
	if err != nil {
		return fmt.Errorf("%s: foreign_key_check: %w", label, err)
	}
	if violations > 0 {
		return fmt.Errorf("%s: %d foreign-key violation(s); rolled back", label, violations)
	}
	return nil
}

func addColumnIfMissing(ctx context.Context, tx *sql.Tx, table, column, columnDef string) error {
	n, err := queryCount(ctx, tx, `SELECT COUNT(*) FROM pragma_table_info(?) WHERE name = ?`, table, column)
	if err != nil {
		return fmt.Errorf("inspect %s.%s: %w", table, column, err)
	}
	if n > 0 {
		return nil
	}
	_, err = tx.ExecContext(ctx, fmt.Sprintf(`ALTER TABLE "%s" ADD COLUMN "%s" %s`, table, column, columnDef))
	return wrapErr("add column "+table+"."+column, err)
}

func migrateBeaconVictimsSoftListenerRef(ctx context.Context, db *sql.DB) error {
	if ok, err := tableExists(ctx, db, "beacon_victims"); err != nil || !ok {
		return err
	}
	hasFK := false
	if err := forEachRow(ctx, db, `PRAGMA foreign_key_list(beacon_victims)`, nil, func(rowScanner) error {
		hasFK = true
		return nil
	}); err != nil {
		return fmt.Errorf("inspect beacon_victims foreign keys: %w", err)
	}
	if !hasFK {
		return nil
	}
	const cols = `id, listener_id, hostname, username, mac_address, internal_ips, public_ip, os_version, uptime, screenshot_file, screenshot_local, socket_source_ip, first_seen_at, last_seen_at, created_at, updated_at, payload_id, extra_data, campaign_id, target_id`
	const createSQL = `CREATE TABLE "beacon_victims_new" (id TEXT PRIMARY KEY, listener_id TEXT NOT NULL, hostname TEXT NOT NULL DEFAULT 'Unknown', username TEXT NOT NULL DEFAULT 'Unknown', mac_address TEXT NOT NULL DEFAULT '', internal_ips TEXT NOT NULL DEFAULT '', public_ip TEXT NOT NULL DEFAULT '', os_version TEXT NOT NULL DEFAULT 'Unknown', uptime TEXT NOT NULL DEFAULT '', screenshot_file TEXT NOT NULL DEFAULT '', screenshot_local TEXT NOT NULL DEFAULT '', socket_source_ip TEXT NOT NULL DEFAULT '', first_seen_at INTEGER NOT NULL, last_seen_at INTEGER NOT NULL, created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL, payload_id TEXT NOT NULL DEFAULT '', extra_data TEXT NOT NULL DEFAULT '', campaign_id TEXT NOT NULL DEFAULT '', target_id TEXT NOT NULL DEFAULT '')`
	return withForeignKeysOff(ctx, db, "migration 003_beacon_victims_soft_listener_ref", func(tx *sql.Tx) error {
		for _, stmt := range []string{
			createSQL,
			`INSERT INTO "beacon_victims_new" (` + cols + `) SELECT ` + cols + ` FROM "beacon_victims"`,
			`DROP TABLE "beacon_victims"`,
			`ALTER TABLE "beacon_victims_new" RENAME TO "beacon_victims"`,
			`CREATE INDEX idx_beacon_victims_campaign ON beacon_victims(campaign_id)`,
			`CREATE INDEX idx_beacon_victims_listener ON beacon_victims(listener_id, last_seen_at)`,
			`CREATE INDEX idx_beacon_victims_mac ON beacon_victims(mac_address)`,
			`CREATE INDEX idx_beacon_victims_target ON beacon_victims(target_id)`,
		} {
			if _, err := tx.ExecContext(ctx, stmt); err != nil {
				return fmt.Errorf("rebuild beacon_victims: %w", err)
			}
		}
		return nil
	})
}

func migrateSiteCallbackCapturesSoftSiteRef(ctx context.Context, db *sql.DB) error {
	if ok, err := tableExists(ctx, db, "site_callback_captures"); err != nil || !ok {
		return err
	}
	hasFK := false
	if err := forEachRow(ctx, db, `PRAGMA foreign_key_list(site_callback_captures)`, nil, func(rowScanner) error {
		hasFK = true
		return nil
	}); err != nil {
		return fmt.Errorf("inspect site_callback_captures foreign keys: %w", err)
	}
	if !hasFK {
		return nil
	}
	const cols = `id, site_service_id, rule_path, method, request_path, query_json, headers_json, body_preview, body_bytes, body_truncated, content_type, redacted_keys_json, source_ip, user_agent, referer, origin, campaign_id, target_id, token_id, target_email, attributed, created_at`
	const createSQL = `CREATE TABLE "site_callback_captures_new" (id TEXT PRIMARY KEY, site_service_id TEXT NOT NULL, rule_path TEXT NOT NULL DEFAULT '', method TEXT NOT NULL DEFAULT 'GET', request_path TEXT NOT NULL DEFAULT '/', query_json TEXT NOT NULL DEFAULT '{}', headers_json TEXT NOT NULL DEFAULT '{}', body_preview TEXT NOT NULL DEFAULT '', body_bytes INTEGER NOT NULL DEFAULT 0, body_truncated INTEGER NOT NULL DEFAULT 0 CHECK (body_truncated IN (0, 1)), content_type TEXT NOT NULL DEFAULT '', redacted_keys_json TEXT NOT NULL DEFAULT '[]', source_ip TEXT NOT NULL DEFAULT '', user_agent TEXT NOT NULL DEFAULT '', referer TEXT NOT NULL DEFAULT '', origin TEXT NOT NULL DEFAULT '', campaign_id TEXT NOT NULL DEFAULT '', target_id TEXT NOT NULL DEFAULT '', token_id TEXT NOT NULL DEFAULT '', target_email TEXT NOT NULL DEFAULT '', attributed INTEGER NOT NULL DEFAULT 0 CHECK (attributed IN (0, 1)), created_at INTEGER NOT NULL)`
	return withForeignKeysOff(ctx, db, "migration 015_site_callback_captures_soft_site_ref", func(tx *sql.Tx) error {
		for _, stmt := range []string{
			createSQL,
			`INSERT INTO "site_callback_captures_new" (` + cols + `) SELECT ` + cols + ` FROM "site_callback_captures"`,
			`DROP TABLE "site_callback_captures"`,
			`ALTER TABLE "site_callback_captures_new" RENAME TO "site_callback_captures"`,
			`CREATE INDEX idx_site_callback_captures_site_created ON site_callback_captures(site_service_id, created_at DESC)`,
			`CREATE INDEX idx_site_callback_captures_campaign ON site_callback_captures(campaign_id, created_at DESC)`,
		} {
			if _, err := tx.ExecContext(ctx, stmt); err != nil {
				return fmt.Errorf("rebuild site_callback_captures: %w", err)
			}
		}
		return nil
	})
}

const (
	campaignEventCols = `id, campaign_id, target_id, token_id, event_type, ip, user_agent, referer, page_id, visible_state, duration_ms, metadata_json, scanner_suspected, forward_suspected, invalid_token_suspected, created_at, created_date`

	campaignEventColumnsDef = `id TEXT PRIMARY KEY, campaign_id TEXT NOT NULL, target_id TEXT NOT NULL, token_id TEXT, event_type TEXT NOT NULL CHECK (event_type IN ('email_queued','email_sent','email_failed','email_opened','link_scanned','link_clicked','qr_scanned','page_visited','page_heartbeat','input_focused','input_blurred','page_left','input_typed','button_clicked','page_link_clicked','file_downloaded','form_submitted','education_opened','flow_completed','payload_executed','reported_by_user')), ip TEXT, user_agent TEXT, referer TEXT, page_id TEXT, visible_state TEXT CHECK (visible_state IS NULL OR visible_state IN ('visible', 'hidden')), duration_ms INTEGER, metadata_json TEXT NOT NULL DEFAULT '{}', scanner_suspected INTEGER NOT NULL DEFAULT 0 CHECK (scanner_suspected IN (0, 1)), forward_suspected INTEGER NOT NULL DEFAULT 0 CHECK (forward_suspected IN (0, 1)), invalid_token_suspected INTEGER NOT NULL DEFAULT 0 CHECK (invalid_token_suspected IN (0, 1)), created_at INTEGER NOT NULL, created_date TEXT NOT NULL DEFAULT ''`

	liveEventBody    = ` (` + campaignEventColumnsDef + `, FOREIGN KEY (campaign_id) REFERENCES campaigns(id) ON DELETE CASCADE, FOREIGN KEY (target_id) REFERENCES campaign_targets(id) ON DELETE CASCADE, FOREIGN KEY (token_id) REFERENCES campaign_tracking_tokens(id) ON DELETE CASCADE)`
	archiveEventBody = ` (` + campaignEventColumnsDef + `, FOREIGN KEY (campaign_id) REFERENCES campaigns(id) ON DELETE CASCADE)`
)

func rebuildCampaignEventsTable(ctx context.Context, tx *sql.Tx, name, body string, indexes []string) error {
	tmp := name + "_new"
	stmts := append([]string{
		`CREATE TABLE "` + tmp + `"` + body,
		`INSERT INTO "` + tmp + `" (` + campaignEventCols + `) SELECT ` + campaignEventCols + ` FROM "` + name + `"`,
		`DROP TABLE "` + name + `"`,
		`ALTER TABLE "` + tmp + `" RENAME TO "` + name + `"`,
	}, indexes...)
	for _, stmt := range stmts {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("rebuild %s: %w", name, err)
		}
	}
	return nil
}

func migrateCampaignEventsPageLinkDownload(ctx context.Context, db *sql.DB) error {
	needsRebuild := func(table string) (bool, error) {
		ddl, err := queryScalar[string](ctx, db, `SELECT COALESCE(sql, '') FROM sqlite_master WHERE type = 'table' AND name = ?`, table)
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		if err != nil {
			return false, fmt.Errorf("inspect %s ddl: %w", table, err)
		}
		return !strings.Contains(ddl, "'page_link_clicked'") || !strings.Contains(ddl, "'file_downloaded'"), nil
	}
	rebuildLive, err := needsRebuild("campaign_events")
	if err != nil {
		return err
	}
	rebuildArchive, err := needsRebuild("campaign_events_archive")
	if err != nil {
		return err
	}
	if !rebuildLive && !rebuildArchive {
		return nil
	}

	return withForeignKeysOff(ctx, db, "migration 007_campaign_events_page_link_download", func(tx *sql.Tx) error {
		if rebuildLive {
			if err := rebuildCampaignEventsTable(ctx, tx, "campaign_events", liveEventBody, []string{
				`CREATE INDEX idx_campaign_events_campaign_created ON campaign_events(campaign_id, created_at DESC)`,
				`CREATE INDEX idx_campaign_events_campaign_target_created ON campaign_events(campaign_id, target_id, created_at)`,
				`CREATE INDEX idx_campaign_events_campaign_type_created ON campaign_events(campaign_id, event_type, created_at)`,
				`CREATE INDEX idx_campaign_events_created_date ON campaign_events(created_date)`,
				`CREATE INDEX idx_campaign_events_created_type ON campaign_events(created_at, event_type)`,
				`CREATE INDEX idx_campaign_events_target_created ON campaign_events(target_id, created_at)`,
				`CREATE INDEX idx_campaign_events_type ON campaign_events(event_type)`,
				`CREATE INDEX idx_campaign_events_token ON campaign_events(token_id)`,
			}); err != nil {
				return err
			}
		}
		if rebuildArchive {
			if err := rebuildCampaignEventsTable(ctx, tx, "campaign_events_archive", archiveEventBody, []string{
				`CREATE INDEX idx_campaign_events_archive_campaign ON campaign_events_archive(campaign_id, created_at)`,
				`CREATE INDEX idx_campaign_events_archive_target ON campaign_events_archive(target_id, campaign_id, created_at)`,
				`CREATE INDEX idx_campaign_events_archive_type ON campaign_events_archive(campaign_id, event_type, created_at)`,
				`CREATE INDEX idx_campaign_events_archive_token ON campaign_events_archive(token_id)`,
				`CREATE INDEX idx_campaign_events_archive_created_type ON campaign_events_archive(created_at, event_type)`,
			}); err != nil {
				return err
			}
		}
		_, _ = tx.ExecContext(ctx, `DROP INDEX IF EXISTS idx_perf_ce_funnel`)
		_, _ = tx.ExecContext(ctx, `DROP INDEX IF EXISTS idx_perf_cea_funnel`)
		return nil
	})
}

func migrateV10ArchiveFKAndIndexCleanup(ctx context.Context, db *sql.DB) error {
	ddl, err := queryScalar[string](ctx, db, `SELECT COALESCE(sql, '') FROM sqlite_master WHERE type = 'table' AND name = 'campaign_events_archive'`)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("inspect campaign_events_archive ddl: %w", err)
	}
	needsArchiveFix := ddl != "" && (strings.Contains(ddl, "REFERENCES campaign_targets") || strings.Contains(ddl, "REFERENCES campaign_tracking_tokens"))

	return withForeignKeysOff(ctx, db, "migration 010_fix_archive_fk_and_cleanup_indexes", func(tx *sql.Tx) error {
		if needsArchiveFix {
			if err := rebuildCampaignEventsTable(ctx, tx, "campaign_events_archive", archiveEventBody, []string{
				`CREATE INDEX idx_campaign_events_archive_campaign ON campaign_events_archive(campaign_id, created_at)`,
				`CREATE INDEX idx_campaign_events_archive_target ON campaign_events_archive(target_id, campaign_id, created_at)`,
				`CREATE INDEX idx_campaign_events_archive_type ON campaign_events_archive(campaign_id, event_type, created_at)`,
				`CREATE INDEX idx_campaign_events_archive_token ON campaign_events_archive(token_id)`,
				`CREATE INDEX idx_campaign_events_archive_created_type ON campaign_events_archive(created_at, event_type)`,
			}); err != nil {
				return err
			}
		}
		for _, drop := range []string{
			`DROP INDEX IF EXISTS idx_campaign_events_created_date`,
			`DROP INDEX IF EXISTS idx_campaign_events_type`,
		} {
			if _, err := tx.ExecContext(ctx, drop); err != nil {
				return fmt.Errorf("migration 010 (%s): %w", drop, err)
			}
		}
		return nil
	})
}

func migrateV11EntityConfigAndSnapshots(ctx context.Context, db *sql.DB) error {
	siteAssetsDDL, err := queryScalar[string](ctx, db, `SELECT COALESCE(sql, '') FROM sqlite_master WHERE type = 'table' AND name = 'site_assets'`)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("inspect site_assets ddl: %w", err)
	}
	needsSiteAssetsFK := siteAssetsDDL != "" && !strings.Contains(siteAssetsDDL, "REFERENCES site_services")

	return withForeignKeysOff(ctx, db, "migration 011_entity_config_columns_and_snapshots", func(tx *sql.Tx) error {
		hasSites, err := tableExists(ctx, tx, "site_services")
		if err != nil {
			return err
		}
		if hasSites {
			for _, col := range [][2]string{
				{"config_json", "TEXT NOT NULL DEFAULT '{}'"},
				{"cf_tunnel_token_enc", "TEXT NOT NULL DEFAULT ''"},
			} {
				if err := addColumnIfMissing(ctx, tx, "site_services", col[0], col[1]); err != nil {
					return err
				}
			}
		}

		hasScenarios, err := tableExists(ctx, tx, "scenarios")
		if err != nil {
			return err
		}
		if hasScenarios {
			if err := addColumnIfMissing(ctx, tx, "scenarios", "config_json", "TEXT NOT NULL DEFAULT '{}'"); err != nil {
				return err
			}
		}

		if _, err := tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS "scenario_published_snapshots" (
			scenario_id TEXT PRIMARY KEY REFERENCES scenarios(id) ON DELETE CASCADE,
			snapshot_json TEXT NOT NULL DEFAULT '',
			updated_at INTEGER NOT NULL
		)`); err != nil {
			return fmt.Errorf("create scenario_published_snapshots: %w", err)
		}

		if needsSiteAssetsFK && hasSites {
			if _, err := tx.ExecContext(ctx, `DELETE FROM site_assets WHERE site_id NOT IN (SELECT id FROM site_services)`); err != nil {
				return fmt.Errorf("prune orphan site_assets: %w", err)
			}
			for _, step := range []string{
				`CREATE TABLE "site_assets__new" (
					id TEXT PRIMARY KEY,
					site_id TEXT NOT NULL REFERENCES site_services(id) ON DELETE CASCADE,
					name TEXT NOT NULL,
					content_type TEXT NOT NULL,
					size_bytes INTEGER NOT NULL DEFAULT 0,
					sha256 TEXT NOT NULL DEFAULT '',
					storage_name TEXT NOT NULL,
					created_at INTEGER NOT NULL,
					UNIQUE(site_id, name)
				)`,
				`INSERT INTO site_assets__new (id, site_id, name, content_type, size_bytes, sha256, storage_name, created_at)
				 SELECT id, site_id, name, content_type, size_bytes, sha256, storage_name, created_at FROM site_assets`,
				`DROP TABLE site_assets`,
				`ALTER TABLE site_assets__new RENAME TO site_assets`,
				`CREATE INDEX idx_site_assets_site ON site_assets(site_id)`,
			} {
				if _, err := tx.ExecContext(ctx, step); err != nil {
					return fmt.Errorf("rebuild site_assets with FK: %w", err)
				}
			}
		}

		hasSettings, err := tableExists(ctx, tx, "system_settings")
		if err != nil || !hasSettings {
			return err
		}
		type kvRow struct {
			key, val  string
			updatedAt int64
		}
		var legacy []kvRow
		if err := forEachRow(ctx, tx,
			`SELECT key, value_json, updated_at FROM system_settings WHERE key LIKE 'site_config:%' OR key LIKE 'site_cf_tunnel_token:%' OR key LIKE 'scenario_config:%' OR key LIKE 'scenario_snapshot:%'`,
			nil, func(r rowScanner) error {
				var row kvRow
				if err := r.Scan(&row.key, &row.val, &row.updatedAt); err != nil {
					return err
				}
				legacy = append(legacy, row)
				return nil
			}); err != nil {
			return fmt.Errorf("read legacy entity system_settings: %w", err)
		}
		for _, row := range legacy {
			switch {
			case strings.HasPrefix(row.key, "site_config:") && hasSites:
				id := strings.TrimPrefix(row.key, "site_config:")
				val := strings.TrimSpace(row.val)
				if val == "" {
					val = "{}"
				}
				if _, err := tx.ExecContext(ctx, `UPDATE site_services SET config_json = ? WHERE id = ?`, val, id); err != nil {
					return fmt.Errorf("migrate %s: %w", row.key, err)
				}
			case strings.HasPrefix(row.key, "site_cf_tunnel_token:") && hasSites:
				id := strings.TrimPrefix(row.key, "site_cf_tunnel_token:")
				if _, err := tx.ExecContext(ctx, `UPDATE site_services SET cf_tunnel_token_enc = ? WHERE id = ?`, strings.TrimSpace(row.val), id); err != nil {
					return fmt.Errorf("migrate %s: %w", row.key, err)
				}
			case strings.HasPrefix(row.key, "scenario_config:") && hasScenarios:
				id := strings.TrimPrefix(row.key, "scenario_config:")
				val := strings.TrimSpace(row.val)
				if val == "" {
					val = "{}"
				}
				if _, err := tx.ExecContext(ctx, `UPDATE scenarios SET config_json = ? WHERE id = ?`, val, id); err != nil {
					return fmt.Errorf("migrate %s: %w", row.key, err)
				}
			case strings.HasPrefix(row.key, "scenario_snapshot:") && hasScenarios:
				id := strings.TrimPrefix(row.key, "scenario_snapshot:")
				if _, err := tx.ExecContext(ctx,
					`INSERT OR REPLACE INTO scenario_published_snapshots (scenario_id, snapshot_json, updated_at) SELECT id, ?, ? FROM scenarios WHERE id = ?`,
					row.val, row.updatedAt, id); err != nil {
					return fmt.Errorf("migrate %s: %w", row.key, err)
				}
			}
		}
		if len(legacy) > 0 {
			if _, err := tx.ExecContext(ctx, `DELETE FROM system_settings WHERE key LIKE 'site_config:%' OR key LIKE 'site_cf_tunnel_token:%' OR key LIKE 'scenario_config:%' OR key LIKE 'scenario_snapshot:%'`); err != nil {
				return fmt.Errorf("purge migrated entity system_settings: %w", err)
			}
		}
		return nil
	})
}

func migrateV17SchemaCleanup(ctx context.Context, db *sql.DB) error {
	return withForeignKeysOff(ctx, db, "migration 017_schema_cleanup_bindings_and_perf_indexes", func(tx *sql.Tx) error {
		// 1. Rebuild campaign_events (drop forward_suspected, dead CHECK values, and target/token hard FKs),
		// merge campaign_events_archive into campaign_events, and drop campaign_events_archive.
		if ok, err := tableExists(ctx, tx, "campaign_events"); err != nil {
			return err
		} else if ok {
			const v17EventCols = `id, campaign_id, target_id, token_id, event_type, ip, user_agent, referer, page_id, visible_state, duration_ms, metadata_json, scanner_suspected, invalid_token_suspected, created_at, created_date`
			const v17EventDDL = `CREATE TABLE "campaign_events_v17" (
  id TEXT PRIMARY KEY,
  campaign_id TEXT NOT NULL,
  target_id TEXT NOT NULL,
  token_id TEXT,
  event_type TEXT NOT NULL CHECK (event_type IN (
    'email_sent',
    'email_failed',
    'email_opened',
    'link_clicked',
    'qr_scanned',
    'page_visited',
    'page_heartbeat',
    'input_focused',
    'input_blurred',
    'page_left',
    'input_typed',
    'button_clicked',
    'page_link_clicked',
    'file_downloaded',
    'form_submitted',
    'education_opened',
    'flow_completed',
    'payload_executed'
  )),
  ip TEXT,
  user_agent TEXT,
  referer TEXT,
  page_id TEXT,
  visible_state TEXT CHECK (visible_state IS NULL OR visible_state IN ('visible', 'hidden')),
  duration_ms INTEGER,
  metadata_json TEXT NOT NULL DEFAULT '{}',
  scanner_suspected INTEGER NOT NULL DEFAULT 0 CHECK (scanner_suspected IN (0, 1)),
  invalid_token_suspected INTEGER NOT NULL DEFAULT 0 CHECK (invalid_token_suspected IN (0, 1)),
  created_at INTEGER NOT NULL,
  created_date TEXT NOT NULL DEFAULT '',
  FOREIGN KEY (campaign_id) REFERENCES campaigns(id) ON DELETE CASCADE
)`
			const deadTypesFilter = ` WHERE event_type NOT IN ('email_queued', 'link_scanned', 'reported_by_user')`
			if _, err := tx.ExecContext(ctx, v17EventDDL); err != nil {
				return fmt.Errorf("create campaign_events_v17: %w", err)
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO "campaign_events_v17" (`+v17EventCols+`) SELECT `+v17EventCols+` FROM "campaign_events"`+deadTypesFilter); err != nil {
				return fmt.Errorf("copy campaign_events: %w", err)
			}
			if hasArch, err := tableExists(ctx, tx, "campaign_events_archive"); err != nil {
				return err
			} else if hasArch {
				if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO "campaign_events_v17" (`+v17EventCols+`) SELECT `+v17EventCols+` FROM "campaign_events_archive"`+deadTypesFilter); err != nil {
					return fmt.Errorf("merge campaign_events_archive: %w", err)
				}
				if _, err := tx.ExecContext(ctx, `DROP TABLE "campaign_events_archive"`); err != nil {
					return fmt.Errorf("drop campaign_events_archive: %w", err)
				}
			}
			for _, stmt := range []string{
				`DROP TABLE "campaign_events"`,
				`ALTER TABLE "campaign_events_v17" RENAME TO "campaign_events"`,
				`CREATE INDEX idx_campaign_events_campaign_created ON campaign_events(campaign_id, created_at DESC)`,
				`CREATE INDEX idx_campaign_events_campaign_target_created ON campaign_events(campaign_id, target_id, created_at)`,
				`CREATE INDEX idx_campaign_events_campaign_type_created ON campaign_events(campaign_id, event_type, created_at)`,
				`CREATE INDEX idx_campaign_events_target_created ON campaign_events(target_id, created_at)`,
				`CREATE INDEX idx_campaign_events_token ON campaign_events(token_id)`,
			} {
				if _, err := tx.ExecContext(ctx, stmt); err != nil {
					return fmt.Errorf("finalize campaign_events: %w", err)
				}
			}
		} else if hasArch, err := tableExists(ctx, tx, "campaign_events_archive"); err != nil {
			return err
		} else if hasArch {
			if _, err := tx.ExecContext(ctx, `DROP TABLE "campaign_events_archive"`); err != nil {
				return fmt.Errorf("drop standalone campaign_events_archive: %w", err)
			}
		}

		// 2. Tighten campaign_targets CHECK (drop dead 'excluded' status).
		if ok, err := tableExists(ctx, tx, "campaign_targets"); err != nil {
			return err
		} else if ok {
			ddl, err := queryScalar[string](ctx, tx, `SELECT COALESCE(sql, '') FROM sqlite_master WHERE type = 'table' AND name = 'campaign_targets'`)
			if err != nil {
				return fmt.Errorf("inspect campaign_targets ddl: %w", err)
			}
			if strings.Contains(ddl, "'excluded'") {
				if _, err := tx.ExecContext(ctx, `UPDATE campaign_targets SET status = 'removed' WHERE status = 'excluded'`); err != nil {
					return fmt.Errorf("normalize excluded campaign_targets: %w", err)
				}
				const ctCols = `id, campaign_id, person_id, roster_version_id, org_unit_id, address, display_name, org_path_snapshot, tags, status, send_status, send_error, claim_action, claim_at, claim_job_id, first_sent_at, last_sent_at, created_at, updated_at`
				for _, stmt := range []string{
					`CREATE TABLE "campaign_targets_v17" (
  id TEXT PRIMARY KEY,
  campaign_id TEXT NOT NULL,
  person_id TEXT NOT NULL DEFAULT '',
  roster_version_id TEXT NOT NULL DEFAULT '',
  org_unit_id TEXT NOT NULL DEFAULT '',
  address TEXT NOT NULL,
  display_name TEXT,
  org_path_snapshot TEXT NOT NULL DEFAULT '',
  tags TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL CHECK (status IN ('active', 'removed')),
  send_status TEXT NOT NULL DEFAULT 'pending'
    CHECK (send_status IN ('pending', 'claimed', 'sent', 'failed')),
  send_error TEXT NOT NULL DEFAULT '',
  claim_action TEXT NOT NULL DEFAULT '' CHECK (claim_action IN ('', 'send', 'resend')),
  claim_at INTEGER,
  claim_job_id TEXT NOT NULL DEFAULT '',
  first_sent_at INTEGER,
  last_sent_at INTEGER,
  created_at INTEGER,
  updated_at INTEGER,
  FOREIGN KEY (campaign_id) REFERENCES campaigns(id) ON DELETE CASCADE
)`,
					`INSERT INTO "campaign_targets_v17" (` + ctCols + `) SELECT ` + ctCols + ` FROM "campaign_targets"`,
					`DROP TABLE "campaign_targets"`,
					`ALTER TABLE "campaign_targets_v17" RENAME TO "campaign_targets"`,
					`CREATE INDEX idx_campaign_targets_campaign_created ON campaign_targets(campaign_id, created_at)`,
					`CREATE INDEX idx_campaign_targets_campaign_status ON campaign_targets(campaign_id, status)`,
					`CREATE INDEX idx_campaign_targets_status_send ON campaign_targets(status, send_status)`,
					`CREATE INDEX idx_campaign_targets_claimed ON campaign_targets(claim_at) WHERE send_status = 'claimed'`,
					`CREATE INDEX idx_campaign_targets_pending_created ON campaign_targets(campaign_id, send_status, status, created_at, id)`,
					`CREATE INDEX idx_campaign_targets_person ON campaign_targets(person_id)`,
					`CREATE INDEX idx_campaign_targets_roster_version ON campaign_targets(roster_version_id)`,
					`CREATE UNIQUE INDEX ux_campaign_targets_active_address ON campaign_targets(campaign_id, lower(trim(address))) WHERE status != 'removed' OR send_status = 'sent'`,
				} {
					if _, err := tx.ExecContext(ctx, stmt); err != nil {
						return fmt.Errorf("rebuild campaign_targets: %w", err)
					}
				}
			}
		}

		// 3. Drop dead columns from site_services, attachments, and users.
		dropColIfExists := func(table, col string) error {
			ok, err := tableExists(ctx, tx, table)
			if err != nil || !ok {
				return err
			}
			has, err := columnExists(ctx, tx, table, col)
			if err != nil || !has {
				return err
			}
			_, err = tx.ExecContext(ctx, fmt.Sprintf(`ALTER TABLE "%s" DROP COLUMN "%s"`, table, col))
			return wrapErr("drop column "+table+"."+col, err)
		}
		for _, tc := range [][2]string{
			{"site_services", "web_template_id"},
			{"site_services", "landing_page_id"},
			{"attachments", "kind"},
			{"attachments", "spec_json"},
		} {
			if err := dropColIfExists(tc[0], tc[1]); err != nil {
				return err
			}
		}
		if hasUsers, err := tableExists(ctx, tx, "users"); err != nil {
			return err
		} else if hasUsers {
			if hasMCC, err := columnExists(ctx, tx, "users", "must_change_credentials"); err != nil {
				return err
			} else if hasMCC {
				const uCols = `id, username, password_hash, status, created_at, updated_at`
				for _, stmt := range []string{
					`CREATE TABLE "users_v17" (id TEXT PRIMARY KEY, username TEXT NOT NULL UNIQUE, password_hash TEXT NOT NULL, status TEXT NOT NULL CHECK (status IN ('active', 'disabled', 'locked')), created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL)`,
					`INSERT INTO "users_v17" (` + uCols + `) SELECT ` + uCols + ` FROM "users"`,
					`DROP TABLE "users"`,
					`ALTER TABLE "users_v17" RENAME TO "users"`,
				} {
					if _, err := tx.ExecContext(ctx, stmt); err != nil {
						return fmt.Errorf("rebuild users: %w", err)
					}
				}
			}
		}

		// 4. Create and backfill site_scenario_bindings projection table.
		if hasSites, err := tableExists(ctx, tx, "site_services"); err != nil {
			return err
		} else if hasSites {
			for _, stmt := range []string{
				`CREATE TABLE IF NOT EXISTS "site_scenario_bindings" (
  site_id TEXT NOT NULL REFERENCES site_services(id) ON DELETE CASCADE,
  path_prefix TEXT NOT NULL DEFAULT '',
  scenario_id TEXT NOT NULL,
  PRIMARY KEY (site_id, path_prefix)
)`,
				`CREATE INDEX IF NOT EXISTS idx_site_scenario_bindings_scenario ON site_scenario_bindings(scenario_id, site_id)`,
			} {
				if _, err := tx.ExecContext(ctx, stmt); err != nil {
					return fmt.Errorf("create site_scenario_bindings: %w", err)
				}
			}
			type siteBindRow struct{ id, scenarioID, cfgJSON string }
			var rows []siteBindRow
			if err := forEachRow(ctx, tx, `SELECT id, COALESCE(scenario_id, ''), COALESCE(config_json, '{}') FROM site_services`, nil, func(r rowScanner) error {
				var row siteBindRow
				if err := r.Scan(&row.id, &row.scenarioID, &row.cfgJSON); err != nil {
					return err
				}
				rows = append(rows, row)
				return nil
			}); err != nil {
				return fmt.Errorf("scan site_services for bindings: %w", err)
			}
			for _, row := range rows {
				cfg, _ := decodeSiteConfig(row.id, row.cfgJSON)
				if err := syncSiteScenarioBindingsTx(ctx, tx, row.id, row.scenarioID, cfg); err != nil {
					return err
				}
			}
		}

		// 5. Backfill historical campaign_send_logs.smtp_account_id and campaign_targets.org_unit_id.
		if hasLogs, err := tableExists(ctx, tx, "campaign_send_logs"); err != nil {
			return err
		} else if hasLogs {
			if hasCamps, err := tableExists(ctx, tx, "campaigns"); err != nil {
				return err
			} else if hasCamps {
				if _, err := tx.ExecContext(ctx, `UPDATE campaign_send_logs SET smtp_account_id = COALESCE((SELECT c.smtp_account_id FROM campaigns c WHERE c.id = campaign_send_logs.campaign_id), '') WHERE smtp_account_id = ''`); err != nil {
					return fmt.Errorf("backfill campaign_send_logs.smtp_account_id: %w", err)
				}
			}
		}
		if hasTargets, err := tableExists(ctx, tx, "campaign_targets"); err != nil {
			return err
		} else if hasTargets {
			if hasMems, err := tableExists(ctx, tx, "memberships"); err != nil {
				return err
			} else if hasMems {
				if _, err := tx.ExecContext(ctx, `UPDATE campaign_targets SET org_unit_id = COALESCE((
					SELECT m.org_unit_id FROM memberships m
					WHERE m.person_id = campaign_targets.person_id
					ORDER BY (m.valid_to IS NULL) DESC, m.is_primary DESC, m.valid_from DESC, m.id ASC
					LIMIT 1
				), '') WHERE org_unit_id = '' AND person_id != ''`); err != nil {
					return fmt.Errorf("backfill campaign_targets.org_unit_id: %w", err)
				}
			}
		}

		// 6. Migrate legacy feishu_webhook into notification_webhooks in system_settings.
		if hasSettings, err := tableExists(ctx, tx, "system_settings"); err != nil {
			return err
		} else if hasSettings {
			fRaw, err := queryScalar[string](ctx, tx, `SELECT value_json FROM system_settings WHERE key = 'feishu_webhook'`)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return fmt.Errorf("read legacy feishu_webhook: %w", err)
			}
			if err == nil {
				hasUnified, uerr := queryCount(ctx, tx, `SELECT COUNT(*) FROM system_settings WHERE key = 'notification_webhooks'`)
				if uerr != nil {
					return fmt.Errorf("probe notification_webhooks: %w", uerr)
				}
				if hasUnified == 0 {
					var legacy struct {
						URL       string `json:"url"`
						SecretEnc string `json:"secret_enc"`
					}
					if json.Unmarshal([]byte(fRaw), &legacy) == nil && strings.TrimSpace(legacy.URL) != "" {
						u := strings.TrimSpace(legacy.URL)
						payload, merr := json.Marshal(map[string]any{
							"feishu": map[string]any{
								"enabled":    true,
								"url":        u,
								"secret_enc": strings.TrimSpace(legacy.SecretEnc),
							},
						})
						if merr != nil {
							return fmt.Errorf("marshal migrated feishu webhook: %w", merr)
						}
						now := doctime.Now()
						if _, err := tx.ExecContext(ctx, `INSERT INTO system_settings (key, value_json, created_at, updated_at) VALUES ('notification_webhooks', ?, ?, ?)`, string(payload), now, now); err != nil {
							return fmt.Errorf("insert migrated notification_webhooks: %w", err)
						}
					}
				}
				if _, err := tx.ExecContext(ctx, `DELETE FROM system_settings WHERE key = 'feishu_webhook'`); err != nil {
					return fmt.Errorf("delete legacy feishu_webhook: %w", err)
				}
			}
		}

		// 7. Rewrite legacy ActionAlert ('alert') -> 'feedback' in scenario_transitions and snapshots,
		// and materialize initial published snapshots for live-mode scenarios.
		if hasTrans, err := tableExists(ctx, tx, "scenario_transitions"); err != nil {
			return err
		} else if hasTrans {
			if _, err := tx.ExecContext(ctx, `UPDATE scenario_transitions SET action_type = 'feedback' WHERE action_type = 'alert'`); err != nil {
				return fmt.Errorf("rewrite alert transitions: %w", err)
			}
			type pipeRow struct{ id, cfg string }
			var pipeRows []pipeRow
			if err := forEachRow(ctx, tx, `SELECT id, action_config FROM scenario_transitions WHERE action_type = 'pipeline' AND action_config LIKE '%"alert"%'`, nil, func(r rowScanner) error {
				var row pipeRow
				if err := r.Scan(&row.id, &row.cfg); err != nil {
					return err
				}
				pipeRows = append(pipeRows, row)
				return nil
			}); err != nil {
				return fmt.Errorf("scan pipeline alert transitions: %w", err)
			}
			for _, pr := range pipeRows {
				var cfg map[string]any
				if json.Unmarshal([]byte(pr.cfg), &cfg) != nil {
					continue
				}
				steps, ok := cfg["steps"].([]any)
				if !ok {
					continue
				}
				changed := false
				for _, rawStep := range steps {
					if m, ok := rawStep.(map[string]any); ok && m["type"] == "alert" {
						m["type"] = "feedback"
						changed = true
					}
				}
				if changed {
					if encoded, merr := json.Marshal(cfg); merr == nil {
						if _, err := tx.ExecContext(ctx, `UPDATE scenario_transitions SET action_config = ? WHERE id = ?`, string(encoded), pr.id); err != nil {
							return fmt.Errorf("update pipeline alert transition %s: %w", pr.id, err)
						}
					}
				}
			}
		}
		if hasSc, err := tableExists(ctx, tx, "scenarios"); err != nil {
			return err
		} else if hasSc {
			hasSnaps, err := tableExists(ctx, tx, "scenario_published_snapshots")
			if err != nil {
				return err
			}
			hasPages, err := tableExists(ctx, tx, "scenario_pages")
			if err != nil {
				return err
			}
			hasTrans, err := tableExists(ctx, tx, "scenario_transitions")
			if err != nil {
				return err
			}
			if hasSnaps {
				// Normalize any existing snapshots that still contain alert transitions.
				type snapRow struct{ id, raw string }
				var existingSnaps []snapRow
				if err := forEachRow(ctx, tx, `SELECT scenario_id, snapshot_json FROM scenario_published_snapshots`, nil, func(r rowScanner) error {
					var row snapRow
					if err := r.Scan(&row.id, &row.raw); err != nil {
						return err
					}
					existingSnaps = append(existingSnaps, row)
					return nil
				}); err != nil {
					return fmt.Errorf("scan scenario_published_snapshots: %w", err)
				}
				hasSnapSet := make(map[string]bool, len(existingSnaps))
				for _, sr := range existingSnaps {
					hasSnapSet[sr.id] = true
					var snap domainflow.ScenarioPublishedSnapshot
					if json.Unmarshal([]byte(sr.raw), &snap) != nil {
						continue
					}
					changed := false
					for i := range snap.Transitions {
						if snap.Transitions[i].ActionType == "alert" {
							snap.Transitions[i].ActionType = string(domainflow.ActionFeedback)
							changed = true
						}
					}
					if changed {
						if encoded, merr := json.Marshal(snap); merr == nil {
							if _, err := tx.ExecContext(ctx, `UPDATE scenario_published_snapshots SET snapshot_json = ? WHERE scenario_id = ?`, string(encoded), sr.id); err != nil {
								return fmt.Errorf("normalize snapshot %s: %w", sr.id, err)
							}
						}
					}
				}
				// Materialize initial v1 snapshots for non-deleted scenarios lacking one, and normalize publish_mode.
				var liveScenarios []domainflow.Scenario
				if err := forEachRow(ctx, tx, `SELECT `+scenarioCols+` FROM scenarios WHERE status != 'deleted'`, nil, func(r rowScanner) error {
					sc, serr := scanScenario(r)
					if serr != nil {
						return serr
					}
					liveScenarios = append(liveScenarios, sc)
					return nil
				}); err != nil {
					return fmt.Errorf("scan scenarios for snapshot backfill: %w", err)
				}
				now := doctime.Now()
				for _, sc := range liveScenarios {
					needsConfigUpdate := sc.Config.PublishMode != domainflow.PublishModeSnapshot
					if !hasSnapSet[sc.ID] {
						var pages []domainflow.ScenarioPage
						var trans []domainflow.ScenarioTransition
						if hasPages {
							pages, err = queryAll(ctx, tx, `SELECT `+scenarioPageCols+` FROM scenario_pages WHERE scenario_id = ? ORDER BY sort_order ASC, created_at ASC, rowid ASC`, []any{sc.ID}, scanScenarioPage)
							if err != nil {
								return fmt.Errorf("load pages for snapshot %s: %w", sc.ID, err)
							}
						}
						if hasTrans {
							trans, err = queryAll(ctx, tx, `SELECT `+scenarioTransitionCols+` FROM scenario_transitions WHERE scenario_id = ? ORDER BY priority ASC, created_at ASC, rowid ASC`, []any{sc.ID}, scanScenarioTransition)
							if err != nil {
								return fmt.Errorf("load transitions for snapshot %s: %w", sc.ID, err)
							}
						}
						ver := sc.Config.PublishedVersion
						if ver < 1 {
							ver = 1
						}
						sc.Config.PublishMode = domainflow.PublishModeSnapshot
						sc.Config.PublishedVersion = ver
						if sc.Config.PublishedAt == "" {
							sc.Config.PublishedAt = now.String()
						}
						sc.Config.DraftDirty = false
						snap := domainflow.ScenarioPublishedSnapshot{
							Version:     ver,
							PublishedAt: sc.Config.PublishedAt,
							Scenario:    sc,
							Pages:       pages,
							Transitions: trans,
						}
						rawSnap, merr := json.Marshal(snap)
						if merr != nil {
							return fmt.Errorf("marshal snapshot %s: %w", sc.ID, merr)
						}
						if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO scenario_published_snapshots (scenario_id, snapshot_json, updated_at) VALUES (?, ?, ?)`, sc.ID, string(rawSnap), now); err != nil {
							return fmt.Errorf("insert snapshot %s: %w", sc.ID, err)
						}
						needsConfigUpdate = true
					} else if needsConfigUpdate {
						sc.Config.PublishMode = domainflow.PublishModeSnapshot
					}
					if needsConfigUpdate {
						rawCfg, eerr := encodeScenarioConfig(sc.Config)
						if eerr != nil {
							return eerr
						}
						if _, err := tx.ExecContext(ctx, `UPDATE scenarios SET config_json = ? WHERE id = ?`, rawCfg, sc.ID); err != nil {
							return fmt.Errorf("update scenario config %s: %w", sc.ID, err)
						}
					}
				}
			}
		}

		// 8. Drop all 23 redundant/unused indexes plus obsolete perf indexes, and create the 33 surviving perf indexes.
		for _, drop := range []string{
			`DROP INDEX IF EXISTS idx_perf_user_sessions_expires`,
			`DROP INDEX IF EXISTS idx_audit_logs_action`,
			`DROP INDEX IF EXISTS idx_audit_logs_resource_type`,
			`DROP INDEX IF EXISTS idx_memberships_org_unit`,
			`DROP INDEX IF EXISTS idx_memberships_person`,
			`DROP INDEX IF EXISTS idx_person_addresses_person`,
			`DROP INDEX IF EXISTS idx_notifications_unread`,
			`DROP INDEX IF EXISTS idx_org_units_parent`,
			`DROP INDEX IF EXISTS idx_site_assets_site`,
			`DROP INDEX IF EXISTS idx_perf_ce_scanner_flag`,
			`DROP INDEX IF EXISTS idx_perf_cea_scanner_flag`,
			`DROP INDEX IF EXISTS idx_campaign_events_created_type`,
			`DROP INDEX IF EXISTS idx_campaign_events_archive_created_type`,
			`DROP INDEX IF EXISTS idx_mcp_tool_call_stats_group`,
			`DROP INDEX IF EXISTS idx_mcp_tool_call_stats_token`,
			`DROP INDEX IF EXISTS idx_mcp_tool_call_stats_last`,
			`DROP INDEX IF EXISTS idx_beacon_victims_mac`,
			`DROP INDEX IF EXISTS idx_site_visit_logs_created_date`,
			`DROP INDEX IF EXISTS idx_memberships_roster_version`,
			`DROP INDEX IF EXISTS idx_campaign_tracking_tokens_campaign_created`,
			`DROP INDEX IF EXISTS idx_campaign_tracking_tokens_type_status`,
			`DROP INDEX IF EXISTS idx_campaigns_status_scheduled`,
			`DROP INDEX IF EXISTS idx_scenarios_name`,
			`DROP INDEX IF EXISTS idx_campaign_send_logs_smtp_day`,
			`DROP INDEX IF EXISTS idx_perf_mem_open_org`,
			`DROP INDEX IF EXISTS idx_perf_mem_open_person`,
		} {
			if _, err := tx.ExecContext(ctx, drop); err != nil {
				return fmt.Errorf("drop redundant index (%s): %w", drop, err)
			}
		}

		const (
			funnelTypes    = `'email_opened','link_clicked','qr_scanned','input_focused','input_blurred','input_typed','button_clicked','page_link_clicked','file_downloaded','form_submitted'`
			dayRollupTypes = `'email_sent','email_opened','link_clicked','qr_scanned','form_submitted'`
			recentHitTypes = `'form_submitted','file_downloaded','payload_executed','link_clicked','qr_scanned','email_opened'`
		)
		for _, idx := range [][2]string{
			{"campaign_events", `CREATE INDEX IF NOT EXISTS idx_perf_ce_funnel ON campaign_events(campaign_id, target_id, event_type, created_date) WHERE scanner_suspected = 0 AND event_type IN (` + funnelTypes + `)`},
			{"campaign_events", `CREATE INDEX IF NOT EXISTS idx_perf_ce_day_rollup ON campaign_events(created_at, event_type, created_date) WHERE scanner_suspected = 0 AND event_type IN (` + dayRollupTypes + `)`},
			{"campaign_targets", `CREATE INDEX IF NOT EXISTS idx_perf_ct_org_status_camp ON campaign_targets(org_unit_id, status, campaign_id, send_status, id)`},
			{"campaign_targets", `CREATE INDEX IF NOT EXISTS idx_perf_ct_orphan_addr ON campaign_targets(lower(trim(address))) WHERE person_id = ''`},
			{"persons", `CREATE INDEX IF NOT EXISTS idx_perf_persons_display ON persons(display_name, id)`},
			{"site_visit_logs", `CREATE INDEX IF NOT EXISTS idx_perf_svl_orphan_email ON site_visit_logs(lower(trim(target_email))) WHERE person_id = '' AND target_email != ''`},
			{"memberships", `CREATE INDEX IF NOT EXISTS idx_perf_mem_active_org ON memberships(org_unit_id, valid_from, valid_to, person_id)`},
			{"memberships", `CREATE INDEX IF NOT EXISTS idx_perf_mem_active_person ON memberships(person_id, is_primary DESC, valid_from ASC, id ASC, valid_to, org_unit_id, tags)`},
			{"person_addresses", `CREATE INDEX IF NOT EXISTS idx_perf_pa_person_primary ON person_addresses(person_id, is_primary DESC, created_at ASC, id ASC, address)`},
			{"campaign_send_logs", `CREATE INDEX IF NOT EXISTS idx_perf_csl_smtp_action_status ON campaign_send_logs(smtp_account_id, action, status)`},
			{"campaigns", `CREATE INDEX IF NOT EXISTS idx_perf_campaigns_smtp_account ON campaigns(smtp_account_id)`},
			{"campaigns", `CREATE INDEX IF NOT EXISTS idx_perf_campaigns_email_template ON campaigns(email_template_id)`},
			{"campaign_events", `CREATE INDEX IF NOT EXISTS idx_perf_ce_form_sub ON campaign_events(campaign_id, created_at, target_id) WHERE event_type = 'form_submitted' AND scanner_suspected = 0`},
			{"beacon_victims", `CREATE INDEX IF NOT EXISTS idx_beacon_victims_last_seen ON beacon_victims(last_seen_at DESC, id DESC)`},
			{"beacon_victims", `CREATE INDEX IF NOT EXISTS idx_beacon_victims_payload ON beacon_victims(payload_id) WHERE payload_id != ''`},
			{"scenario_transitions", `CREATE INDEX IF NOT EXISTS idx_scenario_transitions_scenario ON scenario_transitions(scenario_id)`},
			{"campaign_send_logs", `CREATE INDEX IF NOT EXISTS idx_perf_csl_status_created ON campaign_send_logs(status, created_at)`},
			{"campaigns", `CREATE INDEX IF NOT EXISTS idx_perf_campaigns_smtp_pool ON campaigns(smtp_pool_id)`},
			{"audit_logs", `CREATE INDEX IF NOT EXISTS idx_perf_audit_logs_action_created ON audit_logs(action, created_at DESC)`},
			{"audit_logs", `CREATE INDEX IF NOT EXISTS idx_perf_audit_logs_res_created ON audit_logs(resource_type, created_at DESC)`},
			{"site_callback_captures", `CREATE INDEX IF NOT EXISTS idx_perf_scc_site_attr_created ON site_callback_captures(site_service_id, attributed, created_at DESC)`},
			{"campaign_events", `CREATE INDEX IF NOT EXISTS idx_perf_ce_form_sub_created ON campaign_events(created_at) WHERE event_type = 'form_submitted' AND scanner_suspected = 0`},
			{"scenario_transitions", `CREATE INDEX IF NOT EXISTS idx_perf_st_from_page_priority ON scenario_transitions(from_page_id, priority ASC)`},
			{"site_services", `CREATE INDEX IF NOT EXISTS idx_perf_site_services_updated ON site_services(updated_at DESC)`},
			{"scenarios", `CREATE INDEX IF NOT EXISTS idx_perf_scenarios_updated ON scenarios(updated_at DESC)`},
			{"campaigns", `CREATE INDEX IF NOT EXISTS idx_perf_campaigns_status_created ON campaigns(status, created_at DESC)`},
			{"notifications", `CREATE INDEX IF NOT EXISTS idx_perf_notif_type_created ON notifications(type, created_at DESC)`},
			{"notifications", `CREATE INDEX IF NOT EXISTS idx_perf_notif_read_created_level ON notifications(read, created_at DESC, level)`},
			{"site_visit_logs", `CREATE INDEX IF NOT EXISTS idx_perf_svl_site_target_email ON site_visit_logs(site_service_id, target_email)`},
			{"campaign_events", `CREATE INDEX IF NOT EXISTS idx_perf_ce_recent_hits ON campaign_events(campaign_id, created_at DESC) WHERE scanner_suspected = 0 AND event_type IN (` + recentHitTypes + `)`},
			{"campaign_events", `CREATE INDEX IF NOT EXISTS idx_perf_ce_page_flow ON campaign_events(campaign_id, event_type, target_id, created_at) WHERE scanner_suspected = 0 AND event_type IN ('page_visited','form_submitted')`},
			{"user_sessions", `CREATE INDEX IF NOT EXISTS idx_perf_user_sessions_revoked ON user_sessions(revoked_at) WHERE status = 'revoked' AND revoked_at IS NOT NULL`},
			{"email_template_attachments", `CREATE INDEX IF NOT EXISTS idx_perf_eta_attachment ON email_template_attachments(attachment_id)`},
		} {
			if ok, err := tableExists(ctx, tx, idx[0]); err != nil {
				return err
			} else if ok {
				if _, err := tx.ExecContext(ctx, idx[1]); err != nil {
					return fmt.Errorf("create perf index on %s: %w", idx[0], err)
				}
			}
		}
		return nil
	})
}

func syncSiteScenarioBindingsTx(ctx context.Context, exec sqlExecutor, siteID, primaryScenarioID string, cfg domainsite.Config) error {
	if _, err := exec.ExecContext(ctx, `DELETE FROM site_scenario_bindings WHERE site_id = ?`, siteID); err != nil {
		return fmt.Errorf("clear site scenario bindings: %w", err)
	}
	if sid := strings.TrimSpace(primaryScenarioID); sid != "" {
		if _, err := exec.ExecContext(ctx, `INSERT OR REPLACE INTO site_scenario_bindings (site_id, path_prefix, scenario_id) VALUES (?, '', ?)`, siteID, sid); err != nil {
			return fmt.Errorf("insert root site scenario binding: %w", err)
		}
	}
	for _, m := range cfg.Mounts {
		if m.Kind == domainsite.MountKindScenario && strings.TrimSpace(m.ScenarioID) != "" {
			if _, err := exec.ExecContext(ctx, `INSERT OR REPLACE INTO site_scenario_bindings (site_id, path_prefix, scenario_id) VALUES (?, ?, ?)`, siteID, m.PathPrefix, strings.TrimSpace(m.ScenarioID)); err != nil {
				return fmt.Errorf("insert mount site scenario binding: %w", err)
			}
		}
	}
	return nil
}

func createPreMigrationBackup(ctx context.Context, db *sql.DB) (string, error) {
	mainPath, err := mainDatabaseFilePath(ctx, db)
	if err != nil || mainPath == "" {
		return "", err
	}
	ts := time.Now().Format("20060102-150405")
	backupPath := fmt.Sprintf("%s.pre-migrate-%s.bak", mainPath, ts)
	if _, err := os.Stat(backupPath); err == nil {
		backupPath = fmt.Sprintf("%s.pre-migrate-%s-%09d.bak", mainPath, ts, time.Now().Nanosecond())
	}
	if strings.ContainsRune(backupPath, 0) {
		return "", errors.New("VACUUM INTO: invalid backup path")
	}
	if _, err := db.ExecContext(ctx, `VACUUM INTO ?`, backupPath); err != nil {
		_ = os.Remove(backupPath)
		return "", fmt.Errorf("VACUUM INTO %s: %w", backupPath, err)
	}
	_ = os.Chmod(backupPath, 0600)
	return backupPath, nil
}

func mainDatabaseFilePath(ctx context.Context, exec sqlExecutor) (string, error) {
	var mainFile string
	err := forEachRow(ctx, exec, `PRAGMA database_list`, nil, func(r rowScanner) error {
		var seq int
		var name, file string
		if err := r.Scan(&seq, &name, &file); err != nil {
			return err
		}
		if name == "main" {
			mainFile = strings.TrimSpace(file)
		}
		return nil
	})
	return mainFile, wrapErr("pragma database_list", err)
}

func shortChecksum(checksum string) string {
	if len(checksum) > 12 {
		return checksum[:12]
	}
	return checksum
}

func splitSQLStatements(sqlText string) ([]string, error) {
	var statements []string
	var statement strings.Builder
	var inSingle, inDouble, inLine, inBlock bool

	for i := 0; i < len(sqlText); i++ {
		ch := sqlText[i]
		var next byte
		if i+1 < len(sqlText) {
			next = sqlText[i+1]
		}
		switch {
		case inLine:
			statement.WriteByte(ch)
			if ch == '\n' {
				inLine = false
			}
			continue
		case inBlock:
			statement.WriteByte(ch)
			if ch == '*' && next == '/' {
				statement.WriteByte(next)
				i++
				inBlock = false
			}
			continue
		case inSingle:
			statement.WriteByte(ch)
			if ch == '\'' {
				if next == '\'' {
					statement.WriteByte(next)
					i++
				} else {
					inSingle = false
				}
			}
			continue
		case inDouble:
			statement.WriteByte(ch)
			if ch == '"' {
				if next == '"' {
					statement.WriteByte(next)
					i++
				} else {
					inDouble = false
				}
			}
			continue
		}
		switch {
		case ch == '-' && next == '-':
			statement.WriteString("--")
			i++
			inLine = true
		case ch == '/' && next == '*':
			statement.WriteString("/*")
			i++
			inBlock = true
		case ch == '\'':
			statement.WriteByte(ch)
			inSingle = true
		case ch == '"':
			statement.WriteByte(ch)
			inDouble = true
		case ch == ';':
			if s := strings.TrimSpace(statement.String()); s != "" {
				statements = append(statements, s)
			}
			statement.Reset()
		default:
			statement.WriteByte(ch)
		}
	}
	if inSingle {
		return nil, errors.New("unterminated single-quoted string")
	}
	if inDouble {
		return nil, errors.New("unterminated double-quoted identifier")
	}
	if inBlock {
		return nil, errors.New("unterminated block comment")
	}
	if s := strings.TrimSpace(statement.String()); s != "" {
		statements = append(statements, s)
	}
	return statements, nil
}
