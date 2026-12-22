package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"fishtool/internal/doctime"

	_ "modernc.org/sqlite"
)

const (
	SQLiteDriverName     = "sqlite"
	sqliteWriterMaxConns = 1
)

var sqliteReaderMaxConns = max(4, min(8, runtime.NumCPU()))

// ReaderMaxConns returns the configured SQLite read-pool concurrency cap.
func ReaderMaxConns() int { return sqliteReaderMaxConns }

type Store struct {
	db          *sql.DB
	readDB      *sql.DB
	writeStmts  *stmtCache
	readStmts   *stmtCache
	onDropEvent func()
}

func (s *Store) SetOnDropEvent(fn func()) {
	if s != nil {
		s.onDropEvent = fn
	}
}

func New(db *sql.DB) *Store {
	return &Store{db: db, writeStmts: newStmtCache(db)}
}

func (s *Store) SetReadDB(readDB *sql.DB) {
	if s.readStmts != nil && s.readDB != readDB {
		s.readStmts.close()
	}
	s.readDB = readDB
	s.readStmts = newStmtCache(readDB)
}

func (s *Store) DB() *sql.DB { return s.db }

// Close releases cached prepared statements on both writer and reader pools.
// Call before closing the underlying *sql.DB pools.
func (s *Store) Close() error {
	if s == nil {
		return nil
	}
	if s.readStmts != nil {
		s.readStmts.close()
	}
	if s.writeStmts != nil {
		s.writeStmts.close()
	}
	return nil
}

func (s *Store) Ping(ctx context.Context) error {
	if err := s.db.PingContext(ctx); err != nil {
		return err
	}
	if s.readDB != nil {
		return s.readDB.PingContext(ctx)
	}
	return nil
}

func OpenSQLiteAndMigrate(ctx context.Context, dataSourceName string) (*sql.DB, error) {
	db, err := sql.Open(SQLiteDriverName, ensureSQLitePragmas(dataSourceName))
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	db.SetMaxOpenConns(sqliteWriterMaxConns)
	db.SetMaxIdleConns(sqliteWriterMaxConns)
	if err := Migrate(ctx, db); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

func OpenSQLiteReader(ctx context.Context, dataSourceName string) (*sql.DB, error) {
	if isInMemorySQLiteDSN(dataSourceName) {
		return nil, nil
	}
	readDB, err := sql.Open(SQLiteDriverName, ensureSQLiteReaderPragmas(dataSourceName))
	if err != nil {
		return nil, fmt.Errorf("open sqlite reader: %w", err)
	}
	readDB.SetMaxOpenConns(sqliteReaderMaxConns)
	readDB.SetMaxIdleConns(min(4, sqliteReaderMaxConns))
	readDB.SetConnMaxIdleTime(5 * time.Minute)
	if err := readDB.PingContext(ctx); err != nil {
		_ = readDB.Close()
		return nil, fmt.Errorf("ping sqlite reader: %w", err)
	}
	return readDB, nil
}

func isInMemorySQLiteDSN(dsn string) bool {
	lower := strings.ToLower(strings.TrimSpace(dsn))
	return lower == ":memory:" || strings.Contains(lower, ":memory:") || strings.Contains(lower, "mode=memory")
}

func appendSQLiteParams(dsn string, params []string) string {
	sep := "?"
	if strings.Contains(dsn, "?") {
		sep = "&"
	}
	return dsn + sep + strings.Join(params, "&")
}

func ensureSQLitePragmas(dsn string) string {
	// auto_vacuum=INCREMENTAL (2) must precede journal_mode(WAL) so page-1 header freezes mode 2.
	return appendSQLiteParams(dsn, []string{
		"_txlock=immediate",
		"_pragma=busy_timeout(5000)",
		"_pragma=foreign_keys(1)",
		"_pragma=auto_vacuum(2)",
		"_pragma=journal_mode(WAL)",
		"_pragma=journal_size_limit(67108864)",
		"_pragma=wal_autocheckpoint(4000)",
		"_pragma=synchronous(NORMAL)",
		"_pragma=cache_size(-16000)",
		"_pragma=temp_store(MEMORY)",
	})
}

func ensureSQLiteReaderPragmas(dsn string) string {
	return appendSQLiteParams(dsn, []string{
		"_pragma=query_only(1)",
		"_pragma=busy_timeout(5000)",
		"_pragma=cache_size(-6000)",
		"_pragma=temp_store(MEMORY)",
	})
}

func (s *Store) mainDBFilePath(ctx context.Context) string {
	rows, err := s.reader(ctx).QueryContext(ctx, `PRAGMA database_list`)
	if err != nil {
		return ""
	}
	defer rows.Close()
	for rows.Next() {
		var seq int
		var name, file string
		if rows.Scan(&seq, &name, &file) == nil && name == "main" {
			return strings.TrimSpace(file)
		}
	}
	return ""
}

func sqliteBackupURI(dbFile string, params []string) string {
	slashed := filepath.ToSlash(dbFile)
	// Encode path segments safely as a SQLite file: URI so ?, #, and % in paths never break parsing.
	if len(slashed) >= 2 && slashed[1] == ':' {
		// Windows drive letter (e.g. C:/path/db.sqlite -> file:/C:/path/db.sqlite)
		slashed = "/" + slashed
	}
	u := &url.URL{Scheme: "file", Path: slashed}
	return appendSQLiteParams(u.String(), params)
}

func (s *Store) BackupTo(ctx context.Context, destPath string) error {
	if strings.TrimSpace(destPath) == "" || strings.ContainsRune(destPath, 0) {
		return errors.New("backup database: invalid destination path")
	}
	// Run VACUUM INTO on a dedicated short-lived connection when file-backed so we
	// never starve s.db's single-writer MaxOpenConns(1) pool during disk copy.
	var err error
	if dbFile := s.mainDBFilePath(ctx); dbFile != "" && dbFile != ":memory:" {
		backupConn, openErr := sql.Open(SQLiteDriverName, sqliteBackupURI(dbFile, []string{"_pragma=busy_timeout(30000)"}))
		if openErr == nil {
			backupConn.SetMaxOpenConns(1)
			_, err = backupConn.ExecContext(ctx, `VACUUM INTO ?`, destPath)
			_ = backupConn.Close()
		} else {
			_, err = s.db.ExecContext(ctx, `VACUUM INTO ?`, destPath)
		}
	} else {
		_, err = s.db.ExecContext(ctx, `VACUUM INTO ?`, destPath)
	}
	if err != nil {
		return wrapErr("backup database", err)
	}
	_ = os.Chmod(destPath, 0o600)
	return nil
}

func (s *Store) DBPageStats(ctx context.Context) (allocatedBytes, freeBytes int64, err error) {
	exec := s.reader(ctx)
	pageSize, err := queryScalar[int64](ctx, exec, `PRAGMA page_size`)
	if err != nil {
		return 0, 0, fmt.Errorf("read page_size: %w", err)
	}
	pageCount, err := queryScalar[int64](ctx, exec, `PRAGMA page_count`)
	if err != nil {
		return 0, 0, fmt.Errorf("read page_count: %w", err)
	}
	freeCount, err := queryScalar[int64](ctx, exec, `PRAGMA freelist_count`)
	if err != nil {
		return 0, 0, fmt.Errorf("read freelist_count: %w", err)
	}
	return pageSize * pageCount, pageSize * freeCount, nil
}

func (s *Store) IncrementalVacuum(ctx context.Context, pages int) error {
	if pages <= 0 {
		pages = 500
	}
	if mode, err := queryScalar[int](ctx, s.db, `PRAGMA auto_vacuum`); err == nil && mode == 2 {
		if _, err := s.db.ExecContext(ctx, fmt.Sprintf(`PRAGMA incremental_vacuum(%d)`, pages)); err != nil {
			return fmt.Errorf("incremental vacuum: %w", err)
		}
	}
	_, _ = s.db.ExecContext(ctx, `PRAGMA wal_checkpoint(PASSIVE)`)
	_, _ = s.db.ExecContext(ctx, `PRAGMA optimize`)
	return nil
}

func (s *Store) DeleteSystemSetting(ctx context.Context, key string) error {
	_, err := s.executor(ctx).ExecContext(ctx, `DELETE FROM system_settings WHERE key = ?`, key)
	return wrapErr("delete system setting", err)
}

func (s *Store) GetSystemSetting(ctx context.Context, key string) (string, bool, error) {
	value, err := queryScalar[string](ctx, s.reader(ctx), `SELECT value_json FROM system_settings WHERE key = ?`, key)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("get system setting: %w", err)
	}
	return value, true, nil
}

func (s *Store) SetSystemSetting(ctx context.Context, key, valueJSON string) error {
	if !json.Valid([]byte(valueJSON)) {
		return fmt.Errorf("set system setting: invalid JSON")
	}
	now := doctime.Now()
	_, err := s.executor(ctx).ExecContext(ctx,
		`INSERT INTO system_settings (key, value_json, created_at, updated_at) VALUES (?, ?, ?, ?) ON CONFLICT(key) DO UPDATE SET value_json = excluded.value_json, updated_at = excluded.updated_at`,
		key, valueJSON, now, now)
	return wrapErr("set system setting", err)
}
