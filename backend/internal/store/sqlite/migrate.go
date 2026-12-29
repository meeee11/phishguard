package sqlite

import (
	"context"
	"crypto/sha256"
	"database/sql"
	_ "embed"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"phishguard/internal/doctime"
	"phishguard/internal/logutil"
)

//go:embed migrations/schema.sql
var schemaSQL string

const (
	baselineMigrationVersion = 1
	baselineMigrationName    = "initial_schema"
	maxPreMigrationBackups   = 3
	schemaMigrationsSQL      = `CREATE TABLE IF NOT EXISTS schema_migrations (version INTEGER PRIMARY KEY, name TEXT NOT NULL, checksum TEXT NOT NULL, applied_at INTEGER NOT NULL)`
)

type schemaMigration struct {
	Version          int
	Name             string
	SQL              string
	NonTransactional bool
	ApplyDB          func(ctx context.Context, db *sql.DB) error
	ApplyTx          func(ctx context.Context, tx *sql.Tx) error
}

// incrementalMigrations holds append-only schema upgrades starting at version 2.
// Version 1 is the embedded baseline migrations/schema.sql.
var incrementalMigrations = []schemaMigration{
	{
		Version: 2,
		Name:    "campaign_code",
		SQL: `ALTER TABLE campaigns ADD COLUMN code TEXT NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS idx_campaigns_code ON campaigns(code);`,
		ApplyTx: applyMigrationV2CampaignCode,
	},
	{
		Version: 3,
		Name:    "campaign_sender_routes",
		SQL: `CREATE TABLE IF NOT EXISTS campaign_sender_routes (
  campaign_id TEXT NOT NULL REFERENCES campaigns(id) ON DELETE CASCADE,
  org_unit_id TEXT NOT NULL,
  smtp_account_id TEXT NOT NULL,
  PRIMARY KEY (campaign_id, org_unit_id)
);
CREATE INDEX IF NOT EXISTS idx_campaign_sender_routes_account ON campaign_sender_routes(smtp_account_id);
CREATE INDEX IF NOT EXISTS idx_campaign_sender_routes_org ON campaign_sender_routes(org_unit_id);`,
		ApplyTx: applyMigrationV3CampaignSenderRoutes,
	},
	{
		Version: 4,
		Name:    "payload_v4_architecture",
		SQL:     v4SchemaSQL,
		ApplyTx: applyMigrationV4PayloadArchitecture,
	},
	{
		Version: 5,
		Name:    "payload_v4_indexes",
		SQL:     v5PayloadIndexesSQL,
		ApplyTx: applyMigrationV5PayloadIndexes,
	},
	{
		Version: 6,
		Name:    "cleanup_unused_telemetry_metadata",
		SQL:     v6CleanupTelemetryMetadataSQL,
		ApplyTx: applyMigrationV6CleanupTelemetryMetadata,
	},
	{
		Version: 7,
		Name:    "runtime_headers",
		SQL: `CREATE TABLE IF NOT EXISTS runtime_headers (
  name TEXT PRIMARY KEY COLLATE NOCASE,
  description TEXT NOT NULL DEFAULT '',
  content TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL
);`,
	},
}

const v6CleanupTelemetryMetadataSQL = `
DROP TABLE IF EXISTS host_merge_conflicts;
ALTER TABLE host_identities DROP COLUMN confidence;
`

func applyMigrationV6CleanupTelemetryMetadata(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx, `DROP TABLE IF EXISTS host_merge_conflicts`); err != nil {
		return fmt.Errorf("drop host_merge_conflicts: %w", err)
	}
	hasConf, err := columnExistsTx(ctx, tx, "host_identities", "confidence")
	if err != nil {
		return fmt.Errorf("check host_identities.confidence: %w", err)
	}
	if hasConf {
		if _, err := tx.ExecContext(ctx, `ALTER TABLE host_identities DROP COLUMN confidence`); err != nil {
			return fmt.Errorf("drop host_identities.confidence: %w", err)
		}
	}
	return nil
}

func columnExistsTx(ctx context.Context, tx *sql.Tx, table, column string) (bool, error) {
	rows, err := tx.QueryContext(ctx, fmt.Sprintf(`PRAGMA table_info(%s)`, table))
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var cid int
		var name, ctype string
		var notnull int
		var dflt sql.NullString
		var pk int
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			return false, err
		}
		if strings.EqualFold(name, column) {
			return true, nil
		}
	}
	return false, rows.Err()
}

const v5PayloadIndexesSQL = `
CREATE UNIQUE INDEX IF NOT EXISTS idx_payload_runs_session ON payload_runs(payload_id, session_id);
CREATE INDEX IF NOT EXISTS idx_payload_runs_host ON payload_runs(host_id, received_at DESC);
CREATE INDEX IF NOT EXISTS idx_payload_observations_run ON payload_observations(run_id);
CREATE INDEX IF NOT EXISTS idx_host_payload_links_payload ON host_payload_links(payload_id);
CREATE INDEX IF NOT EXISTS idx_beacon_hosts_last_seen ON beacon_hosts(last_seen_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS idx_build_records_campaign ON build_records(campaign_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_build_records_payload ON build_records(payload_id);
CREATE INDEX IF NOT EXISTS idx_issued_payloads_recipe ON issued_payloads(recipe_id);
CREATE INDEX IF NOT EXISTS idx_issued_payloads_status ON issued_payloads(status, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_issued_payloads_key_status ON issued_payloads(key_id, status);
CREATE INDEX IF NOT EXISTS idx_evidence_links_blob ON evidence_links(blob_sha256);
`

func applyMigrationV5PayloadIndexes(ctx context.Context, tx *sql.Tx) error {
	// Deduplicate any duplicate (payload_id, session_id) rows created after v4 dropped
	// idx_payload_runs_session, repointing child observations/evidence links to the
	// surviving run_id and preserving earliest started_at before deleting duplicates.
	dedupSQL := `
CREATE TEMP TABLE _v5_dup_runs AS
SELECT id AS dup_id, keep_id FROM (
	SELECT id,
	       FIRST_VALUE(id) OVER (PARTITION BY payload_id, session_id ORDER BY received_at DESC, rowid DESC) AS keep_id,
	       ROW_NUMBER() OVER (PARTITION BY payload_id, session_id ORDER BY received_at DESC, rowid DESC) AS rn
	FROM payload_runs
) WHERE rn > 1;
UPDATE payload_observations
	SET run_id = (SELECT keep_id FROM _v5_dup_runs WHERE dup_id = payload_observations.run_id)
	WHERE run_id IN (SELECT dup_id FROM _v5_dup_runs);
UPDATE evidence_links
	SET run_id = (SELECT keep_id FROM _v5_dup_runs WHERE dup_id = evidence_links.run_id)
	WHERE run_id IN (SELECT dup_id FROM _v5_dup_runs);
UPDATE payload_runs
	SET started_at = COALESCE((
		SELECT MIN(r2.started_at) FROM payload_runs r2
		WHERE r2.payload_id = payload_runs.payload_id AND r2.session_id = payload_runs.session_id AND r2.started_at > 0
	), started_at)
	WHERE id IN (SELECT DISTINCT keep_id FROM _v5_dup_runs);
DELETE FROM payload_runs WHERE id IN (SELECT dup_id FROM _v5_dup_runs);
DROP TABLE _v5_dup_runs;
`
	if err := execSQLStatements(ctx, tx, dedupSQL); err != nil {
		return fmt.Errorf("deduplicate payload_runs: %w", err)
	}
	return execSQLStatements(ctx, tx, v5PayloadIndexesSQL)
}

func applyMigrationV3CampaignSenderRoutes(ctx context.Context, tx *sql.Tx) error {
	if err := execSQLStatements(ctx, tx, `CREATE TABLE IF NOT EXISTS campaign_sender_routes (
  campaign_id TEXT NOT NULL REFERENCES campaigns(id) ON DELETE CASCADE,
  org_unit_id TEXT NOT NULL,
  smtp_account_id TEXT NOT NULL,
  PRIMARY KEY (campaign_id, org_unit_id)
);
CREATE INDEX IF NOT EXISTS idx_campaign_sender_routes_account ON campaign_sender_routes(smtp_account_id);
CREATE INDEX IF NOT EXISTS idx_campaign_sender_routes_org ON campaign_sender_routes(org_unit_id);`); err != nil {
		return err
	}
	// Migrate any legacy smtp_pool_routes onto campaigns currently referencing those pools.
	_, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO campaign_sender_routes (campaign_id, org_unit_id, smtp_account_id)
		SELECT c.id, r.org_unit_id, r.smtp_account_id
		FROM campaigns c
		JOIN smtp_pool_routes r ON r.pool_id = c.smtp_pool_id
		WHERE c.smtp_pool_id != ''`)
	return err
}

func applyMigrationV2CampaignCode(ctx context.Context, tx *sql.Tx) error {
	if err := execSQLStatements(ctx, tx, `ALTER TABLE campaigns ADD COLUMN code TEXT NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS idx_campaigns_code ON campaigns(code);`); err != nil {
		return err
	}
	type row struct {
		id        string
		createdAt doctime.Instant
	}
	var rows []row
	qRows, err := tx.QueryContext(ctx, `SELECT id, created_at FROM campaigns WHERE code = '' ORDER BY created_at ASC, rowid ASC`)
	if err != nil {
		return err
	}
	defer qRows.Close()
	for qRows.Next() {
		var r row
		if err := qRows.Scan(&r.id, &r.createdAt); err != nil {
			return err
		}
		rows = append(rows, r)
	}
	if err := qRows.Err(); err != nil {
		return err
	}
	seqByYear := make(map[int]int)
	for _, r := range rows {
		year := time.Now().In(doctime.Location()).Year()
		if r.createdAt.Valid() {
			year = r.createdAt.In(doctime.Location()).Year()
		}
		seqByYear[year]++
		code := fmt.Sprintf("PG-%04d-%03d", year, seqByYear[year])
		if _, err := tx.ExecContext(ctx, `UPDATE campaigns SET code = ? WHERE id = ?`, code, r.id); err != nil {
			return err
		}
	}
	return nil
}

func schemaChecksum(sqlText string) string {
	sum := sha256.Sum256([]byte(sqlText))
	return hex.EncodeToString(sum[:])
}

func Migrate(ctx context.Context, db *sql.DB) error {
	empty, err := isEmptyDatabase(ctx, db)
	if err != nil {
		return err
	}
	if empty {
		if err := applyFreshSchema(ctx, db); err != nil {
			return err
		}
	} else {
		if err := verifyOrUpgrade(ctx, db); err != nil {
			return err
		}
	}
	// Populate sqlite_stat1 with bounded analysis on startup so the query planner
	// has accurate cardinality statistics across all indexes.
	_, _ = db.ExecContext(ctx, `PRAGMA optimize=0x10002`)
	return nil
}

func isEmptyDatabase(ctx context.Context, db *sql.DB) (bool, error) {
	n, err := queryCount(ctx, db, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'`)
	if err != nil {
		return false, fmt.Errorf("inspect database: %w", err)
	}
	return n == 0, nil
}

func tableExists(ctx context.Context, db sqlExecutor, name string) (bool, error) {
	n, err := queryCount(ctx, db, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?`, name)
	return n > 0, err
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
		return fmt.Errorf("set auto_vacuum=INCREMENTAL: %w", err)
	}
	if _, err := db.ExecContext(ctx, `VACUUM`); err != nil {
		return fmt.Errorf("vacuum to enable incremental auto_vacuum: %w", err)
	}
	return nil
}

func withForeignKeysOff(ctx context.Context, db *sql.DB, op string, fn func(tx *sql.Tx) error) (retErr error) {
	if _, err := db.ExecContext(ctx, `PRAGMA foreign_keys = OFF`); err != nil {
		return fmt.Errorf("%s: disable foreign keys: %w", op, err)
	}
	defer func() {
		if _, err := db.ExecContext(context.Background(), `PRAGMA foreign_keys = ON`); err != nil && retErr == nil {
			retErr = fmt.Errorf("%s: re-enable foreign keys: %w", op, err)
		}
	}()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("%s: begin tx: %w", op, err)
	}
	defer tx.Rollback()
	if err := fn(tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("%s: commit: %w", op, err)
	}
	return nil
}

func applyFreshSchema(ctx context.Context, db *sql.DB) error {
	statements, err := splitSQLStatements(schemaSQL)
	if err != nil {
		return fmt.Errorf("parse schema: %w", err)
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
		if _, err := tx.ExecContext(ctx, schemaMigrationsSQL); err != nil {
			return fmt.Errorf("apply schema bookkeeping: %w", err)
		}
		now := doctime.Now()
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations (version, name, checksum, applied_at) VALUES (?, ?, ?, ?)`,
			baselineMigrationVersion, baselineMigrationName, schemaChecksum(schemaSQL), now); err != nil {
			return fmt.Errorf("apply schema: record baseline: %w", err)
		}
		for _, m := range incrementalMigrations {
			if m.ApplyTx != nil {
				if err := m.ApplyTx(ctx, tx); err != nil {
					return fmt.Errorf("apply schema: run migration %d: %w", m.Version, err)
				}
			} else if err := execSQLStatements(ctx, tx, m.SQL); err != nil {
				return fmt.Errorf("apply schema: run migration %d: %w", m.Version, err)
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations (version, name, checksum, applied_at) VALUES (?, ?, ?, ?)`,
				m.Version, m.Name, schemaChecksum(m.SQL), now); err != nil {
				return fmt.Errorf("apply schema: record migration %d: %w", m.Version, err)
			}
		}
		return nil
	}); err != nil {
		return err
	}
	logutil.Infof("migrate: applied fresh schema (%d statements, version=%d, auto_vacuum=INCREMENTAL)",
		len(statements), latestMigrationVersion())
	return nil
}

func verifyOrUpgrade(ctx context.Context, db *sql.DB) error {
	hasMigrations, err := tableExists(ctx, db, "schema_migrations")
	if err != nil {
		return err
	}
	if !hasMigrations {
		return errors.New("this database has tables but no schema_migrations bookkeeping — it was not created by this build. Move the file aside (e.g. rename phishguard.db to phishguard.db.old) and start again")
	}

	applied, maxApplied, err := loadAppliedMigrations(ctx, db)
	if err != nil {
		return err
	}
	if latest := latestMigrationVersion(); maxApplied > latest {
		return fmt.Errorf("database schema migration version %d is newer than this build (max %d) — refusing to downgrade", maxApplied, latest)
	}

	expected := make(map[int]struct{ name, checksum string }, len(incrementalMigrations)+1)
	expected[baselineMigrationVersion] = struct{ name, checksum string }{
		name:     baselineMigrationName,
		checksum: schemaChecksum(schemaSQL),
	}
	for _, m := range incrementalMigrations {
		expected[m.Version] = struct{ name, checksum string }{
			name:     m.Name,
			checksum: schemaChecksum(m.SQL),
		}
	}

	for ver, got := range applied {
		want, ok := expected[ver]
		if !ok {
			return fmt.Errorf("database records unknown migration version %d — refusing to open divergent schema", ver)
		}
		if got != want.checksum {
			return fmt.Errorf("migration %03d_%s checksum mismatch (recorded %s, build has %s) — database schema diverges from this build",
				ver, want.name, shortChecksum(got), shortChecksum(want.checksum))
		}
	}
	if _, ok := applied[baselineMigrationVersion]; !ok {
		return errors.New("database is missing baseline schema_migrations version 1 — move the file aside and start with a fresh database")
	}

	var pending []schemaMigration
	for _, m := range incrementalMigrations {
		if _, ok := applied[m.Version]; !ok {
			pending = append(pending, m)
		}
	}
	if len(pending) == 0 {
		return nil
	}
	return runPendingMigrations(ctx, db, pending)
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
	maxVer := baselineMigrationVersion
	for _, m := range incrementalMigrations {
		if m.Version > maxVer {
			maxVer = m.Version
		}
	}
	return maxVer
}

func runPendingMigrations(ctx context.Context, db *sql.DB, pending []schemaMigration) error {
	if len(pending) == 0 {
		return nil
	}
	prevMax := db.Stats().MaxOpenConnections
	db.SetMaxOpenConns(1)
	defer db.SetMaxOpenConns(prevMax)

	for _, m := range pending {
		if m.Version == 4 {
			if err := preflightV4Migration(ctx, db); err != nil {
				return err
			}
			break
		}
	}
	backupPath, err := createPreMigrationBackup(ctx, db)
	if err != nil {
		return fmt.Errorf("pre-migration backup failed (database untouched): %w", err)
	}
	if backupPath != "" {
		logutil.Infof("migrate: created pre-migration hot backup at %s", backupPath)
	}
	for _, m := range pending {
		if err := applyOneMigration(ctx, db, m); err != nil {
			if backupPath != "" {
				return fmt.Errorf("migration %03d_%s failed (rollback backup saved at %s): %w", m.Version, m.Name, backupPath, err)
			}
			return fmt.Errorf("migration %03d_%s failed: %w", m.Version, m.Name, err)
		}
		logutil.Infof("migrate: applied %03d_%s", m.Version, m.Name)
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

func applyOneMigration(ctx context.Context, db *sql.DB, m schemaMigration) error {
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
	if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations (version, name, checksum, applied_at) VALUES (?, ?, ?, ?)`,
		m.Version, m.Name, checksum, doctime.Now()); err != nil {
		return fmt.Errorf("record migration %d: %w", m.Version, err)
	}
	return tx.Commit()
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
	prunePreMigrationBackups(mainPath, maxPreMigrationBackups)
	return backupPath, nil
}

func prunePreMigrationBackups(mainPath string, keep int) {
	if keep <= 0 || mainPath == "" {
		return
	}
	matches, err := filepath.Glob(mainPath + ".pre-migrate-*.bak")
	if err != nil || len(matches) <= keep {
		return
	}
	sort.Strings(matches)
	for _, old := range matches[:len(matches)-keep] {
		_ = os.Remove(old)
	}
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
			s := strings.TrimSpace(statement.String())
			if s != "" {
				upper := strings.ToUpper(s)
				// Keep CREATE TRIGGER ... BEGIN ... END; together as one statement.
				if strings.HasPrefix(upper, "CREATE TRIGGER") && !strings.HasSuffix(upper, "END") {
					statement.WriteByte(ch)
					continue
				}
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
