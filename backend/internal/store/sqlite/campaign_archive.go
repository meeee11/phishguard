package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"

	"phishguard/internal/doctime"
	"phishguard/internal/logutil"
	"phishguard/internal/store"
)

const (
	incrementalVacuumChunkPages = 256
	maxIncrementalVacuumPasses  = 32
)

var (
	campaignArchiveTables = []string{
		"campaign_targets", "campaign_tracking_tokens", "campaign_events",
		"campaign_send_logs", "campaign_send_jobs", "flow_sessions", "build_records", "issued_payloads",
		"host_payload_links", "payload_runs", "payload_observations", "evidence_links", "evidence_blobs", "payload_seq_windows",
		"drop_events", "site_callback_captures", "campaign_canary_targets", "campaign_canary_tokens", "campaign_canary_events",
	}
	campaignPruneTables = []string{
		"campaign_events", "campaign_send_logs", "campaign_send_jobs",
		"flow_sessions", "payload_runs", "payload_observations", "evidence_links", "payload_seq_windows",
		"host_payload_links", "build_records", "issued_payloads", "drop_events", "campaign_tracking_tokens",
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
			return a, r.Scan(&a.ArchivedAt, &a.File, &a.Size, &a.Summary)
		})
	return a, wrapErr("get campaign archive", err)
}

func (s *Store) CampaignEvidencePayloadIDs(ctx context.Context, id string) ([]string, error) {
	raw, err := queryStrings(ctx, s.reader(ctx), `SELECT DISTINCT payload_id FROM issued_payloads WHERE campaign_id = ? AND payload_id != ''`, id)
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
			`SELECT DISTINCT payload_id FROM issued_payloads WHERE payload_id IN (`+placeholders(len(chunk))+`)`,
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
	switch table {
	case "flow_sessions":
		return `campaign_id = ? AND target_id NOT LIKE 'canary\_%' ESCAPE '\'`
	case "payload_runs", "payload_observations", "payload_seq_windows":
		return `payload_id IN (SELECT payload_id FROM issued_payloads WHERE campaign_id = ?)`
	case "evidence_links":
		return `campaign_id = ?`
	case "evidence_blobs":
		return `sha256 IN (SELECT DISTINCT blob_sha256 FROM evidence_links WHERE campaign_id = ?)`
	default:
		return `campaign_id = ?`
	}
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
			WHERE id=? AND archived_at IS NULL AND status IN ('completed','cancelled')`, at, file, size, summary, doctime.Now(), id)
		if err != nil {
			return wrapErr("stamp archive", err)
		}
		if n == 0 {
			var status string
			var archivedAt doctime.Instant
			err := exec.QueryRowContext(ctx, `SELECT status, archived_at FROM campaigns WHERE id = ?`, id).Scan(&status, &archivedAt)
			if errors.Is(err, sql.ErrNoRows) {
				return store.ErrNotFound
			}
			if err != nil {
				return wrapErr("archive refusal", err)
			}
			if archivedAt.Valid() {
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
			if table == "evidence_links" {
				type linkRef struct {
					sha   string
					count int
				}
				refs, qerr := queryAll(ctx, exec, `SELECT blob_sha256, COUNT(*) FROM evidence_links WHERE campaign_id = ? GROUP BY blob_sha256`, []any{id}, func(r rowScanner) (linkRef, error) {
					var lr linkRef
					return lr, r.Scan(&lr.sha, &lr.count)
				})
				if qerr != nil {
					return qerr
				}
				cnt, err := execAffected(ctx, exec, `DELETE FROM evidence_links WHERE campaign_id = ?`, id)
				if err != nil {
					return fmt.Errorf("prune %s: %w", table, err)
				}
				deleted[table] = int(cnt)
				for _, lr := range refs {
					if _, uerr := exec.ExecContext(ctx, `UPDATE evidence_blobs SET ref_count = MAX(0, ref_count - ?) WHERE sha256 = ?`, lr.count, lr.sha); uerr != nil {
						return uerr
					}
				}
				continue
			}
			if table == "flow_sessions" {
				// Prune all flow sessions for the archived campaign including canary sessions
				// (which are excluded from the archive export but must not linger orphaned).
				cnt, err := execAffected(ctx, exec, `DELETE FROM flow_sessions WHERE campaign_id = ?`, id)
				if err != nil {
					return fmt.Errorf("prune %s: %w", table, err)
				}
				deleted[table] = int(cnt)
				continue
			}
			cnt, err := execAffected(ctx, exec, `DELETE FROM `+table+` WHERE `+archiveTableFilter(table), id)
			if err != nil {
				return fmt.Errorf("prune %s: %w", table, err)
			}
			deleted[table] = int(cnt)
		}
		if siteID, serr := queryScalar[string](ctx, exec, `SELECT COALESCE(site_service_id, '') FROM campaigns WHERE id = ?`, id); serr == nil && siteID != "" {
			s.resyncSiteSubmissionCount(ctx, siteID)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return deleted, nil
}

func (s *Store) RestoreCampaignDataStream(ctx context.Context, id string, fn func(restore func(table string, columns []string, next store.ArchiveRowIter) error) error) error {
	return RunInTx(ctx, s.db, func(ctx context.Context) error {
		exec := s.executor(ctx)
		n, err := execAffected(ctx, exec, `UPDATE campaigns SET archived_at=NULL, archive_file='', archive_size=0, archive_summary='', updated_at=? WHERE id=? AND archived_at IS NOT NULL`, doctime.Now(), id)
		if err != nil {
			return wrapErr("clear archive stamp", err)
		}
		if n == 0 {
			var archivedAt doctime.Instant
			if err := exec.QueryRowContext(ctx, `SELECT archived_at FROM campaigns WHERE id=?`, id).Scan(&archivedAt); err != nil {
				if errors.Is(err, sql.ErrNoRows) {
					return store.ErrNotFound
				}
				return wrapErr("restore refusal", err)
			}
			return store.ErrCampaignNotArchived
		}
		if err := fn(func(table string, columns []string, next store.ArchiveRowIter) error {
			return restoreTableStream(ctx, exec, table, id, columns, next)
		}); err != nil {
			return err
		}
		if siteID, serr := queryScalar[string](ctx, exec, `SELECT COALESCE(site_service_id, '') FROM campaigns WHERE id = ?`, id); serr == nil && siteID != "" {
			s.resyncSiteSubmissionCount(ctx, siteID)
		}
		return nil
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
	if table == "evidence_blobs" {
		return restoreEvidenceBlobsStream(ctx, exec, expectedCampaignID, columns, allowed, next)
	}
	quoted := make([]string, 0, len(columns))
	campaignColIdx, targetColIdx, payloadColIdx, ownerPayloadIdx := -1, -1, -1, -1
	payloadOwned := table == "payload_runs" || table == "payload_observations" || table == "evidence_links" || table == "payload_seq_windows"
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
		if col == "payload_id" {
			if table == "build_records" || table == "issued_payloads" {
				payloadColIdx = i
			}
			if payloadOwned {
				ownerPayloadIdx = i
			}
		}
		quoted = append(quoted, `"`+col+`"`)
	}
	if payloadOwned {
		if ownerPayloadIdx < 0 {
			return fmt.Errorf("restore %s: manifest missing required payload_id column", table)
		}
	} else if campaignColIdx < 0 {
		return fmt.Errorf("restore %s: manifest missing required campaign_id column", table)
	}
	blobIdx, nameIdx := -1, -1
	if table == "evidence_links" {
		for i, col := range columns {
			if col == "blob_sha256" {
				blobIdx = i
			} else if col == "name" {
				nameIdx = i
			}
		}
	}
	verb := "INSERT INTO "
	if table == "campaign_targets" || table == "campaign_events" || table == "evidence_links" {
		verb = "INSERT OR IGNORE INTO "
	}
	stmt, err := exec.PrepareContext(ctx, verb+table+` (`+strings.Join(quoted, ",")+`) VALUES (`+placeholders(len(quoted))+`)`)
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
		if campaignColIdx >= 0 {
			cidCell := row[campaignColIdx]
			if cidCell.Kind != 's' || cidCell.S != expectedCampaignID {
				return fmt.Errorf("restore %s: row campaign_id mismatch (expected %q)", table, expectedCampaignID)
			}
		}
		if payloadColIdx >= 0 && row[payloadColIdx].Kind == 's' && row[payloadColIdx].S != "" && !validArchivePayloadID(row[payloadColIdx].S) {
			return fmt.Errorf("restore %s: invalid payload_id %q", table, row[payloadColIdx].S)
		}
		if payloadOwned {
			pidCell := row[ownerPayloadIdx]
			if pidCell.Kind != 's' || !validArchivePayloadID(pidCell.S) {
				return fmt.Errorf("restore %s: invalid or missing payload_id", table)
			}
			var exists int
			if err := exec.QueryRowContext(ctx, `SELECT COUNT(*) FROM issued_payloads WHERE payload_id=? AND campaign_id=?`, pidCell.S, expectedCampaignID).Scan(&exists); err != nil {
				return fmt.Errorf("restore %s: verify payload ownership: %w", table, err)
			}
			if exists == 0 {
				return fmt.Errorf("restore %s: payload %q does not belong to campaign %q", table, pidCell.S, expectedCampaignID)
			}
		}
		if table == "flow_sessions" && targetColIdx >= 0 && row[targetColIdx].Kind == 's' && strings.HasPrefix(row[targetColIdx].S, "canary_") {
			continue
		}
		for i, cell := range row {
			args[i] = cell.Value()
		}
		if table == "evidence_links" && blobIdx >= 0 && blobIdx < len(row) && row[blobIdx].Kind == 's' && row[blobIdx].S != "" {
			sha := row[blobIdx].S
			rel := "blobs/" + sha[:min(2, len(sha))] + "/" + sha[min(2, len(sha)):min(4, len(sha))] + "/" + sha
			mimeType := "application/octet-stream"
			if nameIdx >= 0 && nameIdx < len(row) && row[nameIdx].Kind == 's' {
				mimeType = inferArchiveEvidenceMIME(row[nameIdx].S)
			}
			if _, berr := exec.ExecContext(ctx, `INSERT OR IGNORE INTO evidence_blobs (sha256, size_bytes, mime_type, rel_path, ref_count, created_at) VALUES (?, 0, ?, ?, 0, ?)`, sha, mimeType, rel, doctime.Now()); berr != nil {
				return fmt.Errorf("restore %s: ensure blob: %w", table, berr)
			}
		}
		res, err := stmt.ExecContext(ctx, args...)
		if err != nil {
			return fmt.Errorf("restore %s: %w", table, err)
		}
		if table == "evidence_links" && blobIdx >= 0 && blobIdx < len(row) && row[blobIdx].Kind == 's' && row[blobIdx].S != "" {
			if n, _ := res.RowsAffected(); n > 0 {
				if _, berr := exec.ExecContext(ctx, `UPDATE evidence_blobs SET ref_count = ref_count + 1 WHERE sha256 = ?`, row[blobIdx].S); berr != nil {
					return fmt.Errorf("restore %s: bump blob ref: %w", table, berr)
				}
			}
		}
	}
	return nil
}

func inferArchiveEvidenceMIME(name string) string {
	lower := strings.ToLower(strings.TrimSpace(name))
	switch {
	case strings.HasSuffix(lower, ".jpg"), strings.HasSuffix(lower, ".jpeg"):
		return "image/jpeg"
	case strings.HasSuffix(lower, ".png"):
		return "image/png"
	case strings.HasSuffix(lower, ".gif"):
		return "image/gif"
	case strings.HasSuffix(lower, ".webp"):
		return "image/webp"
	case strings.HasSuffix(lower, ".bmp"):
		return "image/bmp"
	case strings.HasSuffix(lower, ".txt"), strings.HasSuffix(lower, ".log"):
		return "text/plain; charset=utf-8"
	case strings.HasSuffix(lower, ".json"):
		return "application/json"
	case strings.HasSuffix(lower, ".csv"):
		return "text/csv; charset=utf-8"
	case strings.HasSuffix(lower, ".pdf"):
		return "application/pdf"
	case strings.HasSuffix(lower, ".zip"):
		return "application/zip"
	default:
		return "application/octet-stream"
	}
}

// restoreEvidenceBlobsStream restores archived blob size/mime metadata for
// blobs owned by the restored campaign's evidence_links without touching
// ref_count or rel_path.
func restoreEvidenceBlobsStream(ctx context.Context, exec sqlExecutor, expectedCampaignID string, columns []string, allowed map[string]bool, next store.ArchiveRowIter) error {
	shaIdx, sizeIdx, mimeIdx := -1, -1, -1
	for i, col := range columns {
		if !allowed[col] {
			return fmt.Errorf("restore evidence_blobs: unknown column %q", col)
		}
		switch col {
		case "sha256":
			shaIdx = i
		case "size_bytes":
			sizeIdx = i
		case "mime_type":
			mimeIdx = i
		}
	}
	if shaIdx < 0 || sizeIdx < 0 || mimeIdx < 0 {
		return fmt.Errorf("restore evidence_blobs: manifest missing required sha256/size_bytes/mime_type columns")
	}
	for {
		row, ok, err := next()
		if err != nil {
			return fmt.Errorf("restore evidence_blobs read: %w", err)
		}
		if !ok {
			break
		}
		if len(row) != len(columns) {
			return fmt.Errorf("restore evidence_blobs: row has %d cells for %d columns", len(row), len(columns))
		}
		if row[shaIdx].Kind != 's' || row[shaIdx].S == "" {
			return fmt.Errorf("restore evidence_blobs: invalid sha256")
		}
		sha := row[shaIdx].S
		if row[sizeIdx].Kind != 'i' || row[sizeIdx].I < 0 {
			return fmt.Errorf("restore evidence_blobs: invalid size_bytes for %q", sha)
		}
		mimeType := "application/octet-stream"
		if row[mimeIdx].Kind == 's' && strings.TrimSpace(row[mimeIdx].S) != "" {
			mimeType = strings.TrimSpace(row[mimeIdx].S)
		}
		var owned int
		if err := exec.QueryRowContext(ctx, `SELECT COUNT(*) FROM evidence_links WHERE campaign_id = ? AND blob_sha256 = ?`, expectedCampaignID, sha).Scan(&owned); err != nil {
			return fmt.Errorf("restore evidence_blobs: verify ownership: %w", err)
		}
		if owned == 0 {
			return fmt.Errorf("restore evidence_blobs: blob %q does not belong to campaign %q", sha, expectedCampaignID)
		}
		if _, err := exec.ExecContext(ctx, `UPDATE evidence_blobs SET
			size_bytes = CASE WHEN size_bytes = 0 THEN ? ELSE size_bytes END,
			mime_type = CASE WHEN mime_type = '' OR mime_type = 'application/octet-stream' THEN ? ELSE mime_type END
			WHERE sha256 = ?`, row[sizeIdx].I, mimeType, sha); err != nil {
			return fmt.Errorf("restore evidence_blobs: update metadata: %w", err)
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
	// Use PASSIVE so archive maintenance never stalls live readers/writers on exclusive WAL locks.
	_, err = s.db.ExecContext(ctx, `PRAGMA wal_checkpoint(PASSIVE)`)
	_, _ = s.db.ExecContext(ctx, `PRAGMA optimize`)
	return wrapErr("wal checkpoint", err)
}


// CampaignEvidenceRelPaths returns distinct CAS relative paths referenced by a campaign.
func (s *Store) CampaignEvidenceRelPaths(ctx context.Context, campaignID string) ([]string, error) {
	return queryStrings(ctx, s.reader(ctx), `SELECT DISTINCT b.rel_path FROM evidence_links l JOIN evidence_blobs b ON b.sha256 = l.blob_sha256 WHERE l.campaign_id = ? ORDER BY b.rel_path`, campaignID)
}

// EmptyOrphanEvidenceBlobs deletes zero-reference blob rows and returns their rel paths.
func (s *Store) EmptyOrphanEvidenceBlobs(ctx context.Context) ([]string, error) {
	var rels []string
	err := s.RunInTx(ctx, func(txCtx context.Context) error {
		exec := s.executor(txCtx)
		var err error
		rels, err = queryStrings(txCtx, exec, `SELECT rel_path FROM evidence_blobs WHERE ref_count <= 0`)
		if err != nil {
			return err
		}
		if len(rels) == 0 {
			return nil
		}
		_, err = exec.ExecContext(txCtx, `DELETE FROM evidence_blobs WHERE ref_count <= 0`)
		return err
	})
	return rels, err
}
