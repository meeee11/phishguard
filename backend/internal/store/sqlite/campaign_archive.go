package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"

	"fishtool/internal/doctime"
	"fishtool/internal/logutil"
	"fishtool/internal/store"
)

const (
	incrementalVacuumChunkPages = 256
	maxIncrementalVacuumPasses  = 32
)

var (
	campaignArchiveTables = []string{
		"campaign_targets", "campaign_tracking_tokens", "campaign_events", "campaign_events_archive",
		"campaign_send_logs", "campaign_send_jobs", "flow_sessions", "build_audits", "beacon_victims", "drop_events",
		"site_callback_captures", "campaign_canary_targets", "campaign_canary_tokens", "campaign_canary_events",
	}
	campaignPruneTables = []string{
		"campaign_events", "campaign_events_archive", "campaign_send_logs", "campaign_send_jobs",
		"flow_sessions", "build_audits", "beacon_victims", "drop_events", "campaign_tracking_tokens",
		"site_callback_captures", "campaign_canary_events", "campaign_canary_tokens", "campaign_canary_targets",
	}
)

func validArchivePayloadID(s string) bool {
	if s == "" || len(s) > 128 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

func (s *Store) GetCampaignArchive(ctx context.Context, id string) (store.CampaignArchive, error) {
	a, err := getOne(ctx, s.reader(ctx), `SELECT archived_at, archive_file, archive_size, archive_summary FROM campaigns WHERE id = ?`, []any{id},
		func(r rowScanner) (store.CampaignArchive, error) {
			var a store.CampaignArchive
			var archivedMS int64
			err := r.Scan(&archivedMS, &a.File, &a.Size, &a.Summary)
			a.ArchivedAt, _ = doctime.FromMillis(archivedMS)
			return a, err
		})
	return a, wrapErr("get campaign archive", err)
}

func (s *Store) CampaignEvidencePayloadIDs(ctx context.Context, id string) ([]string, error) {
	raw, err := queryStrings(ctx, s.reader(ctx), `SELECT DISTINCT payload_id FROM build_audits WHERE campaign_id = ? AND payload_id != ''`, id)
	if err != nil {
		return nil, wrapErr("campaign payload ids", err)
	}
	out := make([]string, 0, len(raw))
	for _, pid := range raw {
		if validArchivePayloadID(pid) {
			out = append(out, pid)
		}
	}
	return out, nil
}

func (s *Store) FilterUnreferencedPayloadIDs(ctx context.Context, payloadIDs []string) ([]string, error) {
	if len(payloadIDs) == 0 {
		return nil, nil
	}
	referenced := make(map[string]bool)
	err := chunkStrings(payloadIDs, 400, func(chunk []string) error {
		found, qerr := queryStrings(ctx, s.reader(ctx),
			`SELECT DISTINCT payload_id FROM build_audits WHERE payload_id IN (`+placeholders(len(chunk))+`)`,
			toAnySlice(chunk)...)
		if qerr != nil {
			return qerr
		}
		for _, pid := range found {
			referenced[pid] = true
		}
		return nil
	})
	if err != nil {
		return nil, wrapErr("filter unreferenced payload ids", err)
	}
	out := make([]string, 0, len(payloadIDs))
	for _, pid := range payloadIDs {
		if validArchivePayloadID(pid) && !referenced[pid] {
			out = append(out, pid)
		}
	}
	return out, nil
}

func archiveTableFilter(table string) string {
	if table == "flow_sessions" {
		return `campaign_id = ? AND target_id NOT LIKE 'canary\_%' ESCAPE '\'`
	}
	return `campaign_id = ?`
}

func (s *Store) dumpCampaignTables(ctx context.Context, id string) (map[string]store.TableDump, error) {
	out := make(map[string]store.TableDump, len(campaignArchiveTables))
	err := s.RunInReadTx(ctx, func(rctx context.Context) error {
		exec := s.reader(rctx)
		for _, table := range campaignArchiveTables {
			rows, err := exec.QueryContext(rctx, `SELECT * FROM `+table+` WHERE `+archiveTableFilter(table)+` ORDER BY rowid`, id)
			if err != nil {
				return fmt.Errorf("dump %s: %w", table, err)
			}
			dump, err := scanTableDump(rows)
			rows.Close()
			if err != nil {
				return fmt.Errorf("dump %s: %w", table, err)
			}
			out[table] = dump
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (s *Store) StreamCampaignTables(ctx context.Context, id string, fn func(table string, columns []string, next store.ArchiveRowIter) error) error {
	return s.RunInReadTx(ctx, func(rctx context.Context) error {
		exec := s.reader(rctx)
		for _, table := range campaignArchiveTables {
			rows, err := exec.QueryContext(rctx, `SELECT * FROM `+table+` WHERE `+archiveTableFilter(table)+` ORDER BY rowid`, id)
			if err != nil {
				return fmt.Errorf("stream %s: %w", table, err)
			}
			columns, err := rows.Columns()
			if err != nil {
				rows.Close()
				return fmt.Errorf("stream %s columns: %w", table, err)
			}
			values := make([]any, len(columns))
			targets := make([]any, len(columns))
			for i := range values {
				targets[i] = &values[i]
			}
			next := func() ([]store.ArchiveCell, bool, error) {
				if !rows.Next() {
					return nil, false, rows.Err()
				}
				if err := rows.Scan(targets...); err != nil {
					return nil, false, err
				}
				cells := make([]store.ArchiveCell, len(values))
				for i, v := range values {
					cells[i] = archiveCellFromScan(v)
				}
				return cells, true, nil
			}
			cbErr := fn(table, columns, next)
			closeErr := rows.Close()
			if cbErr != nil {
				return fmt.Errorf("stream %s: %w", table, cbErr)
			}
			if closeErr != nil {
				return fmt.Errorf("stream %s close: %w", table, closeErr)
			}
		}
		return nil
	})
}

func scanTableDump(rows *sql.Rows) (store.TableDump, error) {
	columns, err := rows.Columns()
	if err != nil {
		return store.TableDump{}, err
	}
	dump := store.TableDump{Columns: columns, Rows: [][]store.ArchiveCell{}}
	for rows.Next() {
		values, targets := make([]any, len(columns)), make([]any, len(columns))
		for i := range values {
			targets[i] = &values[i]
		}
		if err := rows.Scan(targets...); err != nil {
			return store.TableDump{}, err
		}
		cells := make([]store.ArchiveCell, len(values))
		for i, v := range values {
			cells[i] = archiveCellFromScan(v)
		}
		dump.Rows = append(dump.Rows, cells)
	}
	return dump, rows.Err()
}

func archiveCellFromScan(v any) store.ArchiveCell {
	switch value := v.(type) {
	case nil:
		return store.NullCell()
	case string:
		return store.StringCell(value)
	case []byte:
		return store.BlobCell(append([]byte{}, value...))
	case int64:
		return store.IntCell(value)
	case float64:
		return store.FloatCell(value)
	case bool:
		return store.IntCell(int64(boolToInt(value)))
	default:
		return store.StringCell(fmt.Sprint(value))
	}
}

func (s *Store) CompleteCampaignArchive(ctx context.Context, id string, at doctime.Instant, file string, size int64, summary string, expected map[string]int) (map[string]int, error) {
	deleted := make(map[string]int, len(campaignPruneTables))
	err := RunInTx(ctx, s.db, func(ctx context.Context) error {
		exec := s.executor(ctx)
		n, err := execAffected(ctx, exec, `UPDATE campaigns SET archived_at=?, archive_file=?, archive_size=?, archive_summary=?, updated_at=?
			WHERE id=? AND archived_at=0 AND status IN ('completed','cancelled')`, at.UnixMilli(), file, size, summary, doctime.Now(), id)
		if err != nil {
			return wrapErr("stamp archive", err)
		}
		if n == 0 {
			var status string
			var archivedMS int64
			err := exec.QueryRowContext(ctx, `SELECT status, archived_at FROM campaigns WHERE id = ?`, id).Scan(&status, &archivedMS)
			if errors.Is(err, sql.ErrNoRows) {
				return store.ErrNotFound
			}
			if err != nil {
				return wrapErr("archive refusal", err)
			}
			if archivedMS > 0 {
				return store.ErrCampaignAlreadyArchived
			}
			return store.ErrCampaignNotArchivable
		}
		for table, want := range expected {
			if !slices.Contains(campaignArchiveTables, table) {
				return fmt.Errorf("archive count: table %q is not campaign-owned", table)
			}
			got, err := queryCount(ctx, exec, `SELECT COUNT(*) FROM `+table+` WHERE `+archiveTableFilter(table), id)
			if err != nil {
				return fmt.Errorf("count %s for archive: %w", table, err)
			}
			if got != want {
				return fmt.Errorf("%w: %s has %d rows, the archive packed %d", store.ErrCampaignArchiveChanged, table, got, want)
			}
		}
		for _, table := range campaignPruneTables {
			cnt, err := execAffected(ctx, exec, `DELETE FROM `+table+` WHERE campaign_id = ?`, id)
			if err != nil {
				return fmt.Errorf("prune %s: %w", table, err)
			}
			deleted[table] = int(cnt)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return deleted, nil
}

func (s *Store) RestoreCampaignData(ctx context.Context, id string, tables map[string]store.TableDump) error {
	return s.RestoreCampaignDataStream(ctx, id, func(restore func(table string, columns []string, next store.ArchiveRowIter) error) error {
		for _, table := range campaignArchiveTables {
			if dump, ok := tables[table]; ok && !dump.Empty() {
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

func (s *Store) RestoreCampaignDataStream(ctx context.Context, id string, fn func(restore func(table string, columns []string, next store.ArchiveRowIter) error) error) error {
	return RunInTx(ctx, s.db, func(ctx context.Context) error {
		exec := s.executor(ctx)
		n, err := execAffected(ctx, exec, `UPDATE campaigns SET archived_at=0, archive_file='', archive_size=0, archive_summary='', updated_at=? WHERE id=? AND archived_at>0`, doctime.Now(), id)
		if err != nil {
			return wrapErr("clear archive stamp", err)
		}
		if n == 0 {
			if _, err := queryScalar[int64](ctx, exec, `SELECT archived_at FROM campaigns WHERE id=?`, id); err != nil {
				if errors.Is(err, sql.ErrNoRows) {
					return store.ErrNotFound
				}
				return wrapErr("restore refusal", err)
			}
			return store.ErrCampaignNotArchived
		}
		return fn(func(table string, columns []string, next store.ArchiveRowIter) error {
			return restoreTableStream(ctx, exec, table, id, columns, next)
		})
	})
}

func restoreTableStream(ctx context.Context, exec sqlExecutor, table, expectedCampaignID string, columns []string, next store.ArchiveRowIter) error {
	if !slices.Contains(campaignArchiveTables, table) {
		return fmt.Errorf("restore: table %q is not campaign-owned", table)
	}
	allowed := map[string]bool{}
	if err := forEachRow(ctx, exec, `PRAGMA table_info(`+table+`)`, nil, func(r rowScanner) error {
		var cid, notNull, pk int
		var name, colType string
		var dflt any
		if err := r.Scan(&cid, &name, &colType, &notNull, &dflt, &pk); err != nil {
			return err
		}
		allowed[name] = true
		return nil
	}); err != nil {
		return fmt.Errorf("pragma %s: %w", table, err)
	}
	if len(columns) == 0 {
		return fmt.Errorf("restore %s: manifest has no columns", table)
	}
	quoted := make([]string, len(columns))
	campaignColIdx, targetColIdx, payloadColIdx := -1, -1, -1
	for i, col := range columns {
		if !allowed[col] {
			return fmt.Errorf("restore %s: unknown column %q", table, col)
		}
		if col == "campaign_id" {
			campaignColIdx = i
		}
		if col == "target_id" {
			targetColIdx = i
		}
		if col == "payload_id" && (table == "build_audits" || table == "beacon_victims") {
			payloadColIdx = i
		}
		quoted[i] = `"` + col + `"`
	}
	if campaignColIdx < 0 {
		return fmt.Errorf("restore %s: manifest missing required campaign_id column", table)
	}
	verb := "INSERT INTO "
	if table == "campaign_targets" {
		verb = "INSERT OR IGNORE INTO "
	}
	stmt, err := exec.PrepareContext(ctx, verb+table+` (`+strings.Join(quoted, ",")+`) VALUES (`+placeholders(len(columns))+`)`)
	if err != nil {
		return fmt.Errorf("prepare restore %s: %w", table, err)
	}
	defer stmt.Close()
	args := make([]any, len(columns))
	for {
		row, ok, err := next()
		if err != nil {
			return fmt.Errorf("restore %s read: %w", table, err)
		}
		if !ok {
			break
		}
		if len(row) != len(columns) {
			return fmt.Errorf("restore %s: row has %d cells for %d columns", table, len(row), len(columns))
		}
		cidCell := row[campaignColIdx]
		if cidCell.Kind != 's' || cidCell.S != expectedCampaignID {
			return fmt.Errorf("restore %s: row campaign_id mismatch (expected %q)", table, expectedCampaignID)
		}
		if payloadColIdx >= 0 && row[payloadColIdx].Kind == 's' && row[payloadColIdx].S != "" && !validArchivePayloadID(row[payloadColIdx].S) {
			return fmt.Errorf("restore %s: invalid payload_id %q", table, row[payloadColIdx].S)
		}
		if table == "flow_sessions" && targetColIdx >= 0 && row[targetColIdx].Kind == 's' && strings.HasPrefix(row[targetColIdx].S, "canary_") {
			continue
		}
		for i, cell := range row {
			args[i] = cell.Value()
		}
		if _, err := stmt.ExecContext(ctx, args...); err != nil {
			return fmt.Errorf("restore %s: %w", table, err)
		}
	}
	return nil
}

func (s *Store) Vacuum(ctx context.Context) error {
	mode, err := queryScalar[int](ctx, s.db, `PRAGMA auto_vacuum`)
	if err != nil {
		return wrapErr("read auto_vacuum mode", err)
	}
	if mode == 2 {
		for pass := 0; pass < maxIncrementalVacuumPasses; pass++ {
			if err := ctx.Err(); err != nil {
				return err
			}
			before, err := queryScalar[int](ctx, s.db, `PRAGMA freelist_count`)
			if err != nil {
				return wrapErr("read freelist_count", err)
			}
			if before == 0 {
				break
			}
			if _, err := s.db.ExecContext(ctx, fmt.Sprintf(`PRAGMA incremental_vacuum(%d)`, incrementalVacuumChunkPages)); err != nil {
				return wrapErr("incremental vacuum", err)
			}
			after, err := queryScalar[int](ctx, s.db, `PRAGMA freelist_count`)
			if err != nil {
				return wrapErr("read freelist_count after step", err)
			}
			if after >= before {
				break
			}
		}
	} else {
		logutil.Warnf("sqlite vacuum: auto_vacuum=%d (not INCREMENTAL); skipping blocking full VACUUM during live traffic", mode)
	}
	_, err = s.db.ExecContext(ctx, `PRAGMA wal_checkpoint(PASSIVE)`)
	return wrapErr("wal checkpoint", err)
}
