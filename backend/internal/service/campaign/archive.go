package campaign

import (
	"archive/zip"
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"phishguard/internal/csvutil"
	"phishguard/internal/doctime"
	"phishguard/internal/logutil"
	"phishguard/internal/secret"
	campaignreport "phishguard/internal/service/campaign/report"
	"phishguard/internal/store"
	"phishguard/internal/util"
	"phishguard/internal/version"
	"phishguard/pkg/apperr"
	"phishguard/pkg/msg"
)

const (
	archiveFormatVersion    = 2
	maxArchiveManifestBytes = 32 << 20
	maxArchiveEntryBytes    = 512 << 20
	maxArchiveTotalBytes    = 4 << 30
	maxArchiveEntries       = 20_000
	archiveReadme           = "PHISHGUARD campaign archive\nContents: manifest.json, campaign.json, report.pdf (or report-error.txt), tables/*.ndjson, exports/*.csv, files/evidence/.\nRestore from the archived campaign screen using the server copy or by uploading this ZIP.\n"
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

// validArchiveEvidenceCategory allows safe single-segment directory names including
// non-ASCII categories such as "截图" alongside "evidence", "letters", and "screenshots".
func validArchiveEvidenceCategory(s string) bool {
	if s == "" || len(s) > 128 || s == "." || s == ".." || !utf8.ValidString(s) {
		return false
	}
	if strings.ContainsAny(s, `/\:`) {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

func safeEvidencePayloadDir(evidenceDir, catName, pid string) (string, bool) {
	if !validArchiveEvidenceCategory(catName) || !validArchivePayloadID(pid) {
		return "", false
	}
	catDir := filepath.Clean(filepath.Join(evidenceDir, catName))
	target := filepath.Clean(filepath.Join(catDir, pid))
	rel, err := filepath.Rel(catDir, target)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) || filepath.IsAbs(rel) {
		return "", false
	}
	return target, true
}

type countingWriter struct {
	w io.Writer
	n int64
}

var archiveOpLocks util.KeyedLock

func lockCampaignArchiveOp(id string) func() {
	return archiveOpLocks.Lock(id)
}

func (c *countingWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}

type archiveManifest struct {
	FormatVersion  int                   `json:"format_version"`
	AppVersion     string                `json:"app_version"`
	ArchivedAt     int64                 `json:"archived_at"`
	CampaignID     string                `json:"campaign_id"`
	CampaignStatus string                `json:"campaign_status"`
	Counts         map[string]int        `json:"counts"`
	ReportIncluded bool                  `json:"report_included"`
	ReportError    string                `json:"report_error,omitempty"`
	Files          []archiveManifestFile `json:"files"`
	TableOrder     []string              `json:"table_order,omitempty"`
	TableFiles     map[string]string     `json:"table_files,omitempty"`
}

type archiveTableHeader struct {
	Columns []string `json:"columns"`
}

type archiveManifestFile struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

type ArchiveInfo struct {
	ArchivedAt doctime.Instant `json:"archived_at"`
	Size       int64           `json:"archive_size"`
	Counts     map[string]int  `json:"counts"`
}

func firstErr(errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

func copyZipEntryLimited(f *zip.File, dst io.Writer, limit int64) (int64, error) {
	rc, err := f.Open()
	if err != nil {
		return 0, err
	}
	n, copyErr := io.Copy(dst, io.LimitReader(rc, limit))
	return n, firstErr(copyErr, rc.Close())
}

func (s *Service) ArchiveCampaign(ctx context.Context, id, actor string) (ArchiveInfo, error) {
	if s.archiveRepo == nil {
		return ArchiveInfo{}, apperr.NewInternal("archive store not configured", nil)
	}
	campaign, err := s.archiveRepo.GetCampaign(ctx, id)
	if err != nil {
		return ArchiveInfo{}, err
	}
	if campaign.ArchivedAt.Valid() {
		return ArchiveInfo{}, store.ErrCampaignAlreadyArchived
	}
	if campaign.Status != "completed" && campaign.Status != "cancelled" {
		return ArchiveInfo{}, store.ErrCampaignNotArchivable
	}
	unlock := lockCampaignArchiveOp(id)
	defer unlock()

	at := doctime.Now()
	suffix, err := secret.Token(128)
	if err != nil {
		return ArchiveInfo{}, apperr.NewInternal("generate archive name", err)
	}
	fileName := fmt.Sprintf("campaign-%s-%s-%s.zip", id, at.In(util.Location()).Format("20060102-150405"), suffix[:8])
	if err := os.MkdirAll(s.archiveDir, 0o700); err != nil {
		return ArchiveInfo{}, apperr.NewInternal("create archive directory", err)
	}
	finalPath := filepath.Join(s.archiveDir, fileName)

	reportBytes, reportErr := s.buildArchiveReport(ctx, id, actor)
	targets, _, err := s.store.ListTargets(ctx, id, 0, 0)
	if err != nil {
		return ArchiveInfo{}, fmt.Errorf("list targets for archive: %w", err)
	}
	canaryHashes, _ := s.store.ListCanarySessionHashes(ctx, id)

	var (
		size       int64
		counts     map[string]int
		payloadIDs []string
	)
	for attempt := 1; ; attempt++ {
		var expected map[string]int
		err := s.archiveRepo.RunInReadTx(ctx, func(rctx context.Context) error {
			var serr error
			if payloadIDs, serr = s.archiveRepo.CampaignEvidencePayloadIDs(rctx, id); serr != nil {
				return serr
			}
			size, counts, expected, serr = s.writeArchiveStreaming(rctx, finalPath, campaign, at, reportBytes, reportErr, payloadIDs)
			return serr
		})
		if err != nil {
			_ = os.Remove(finalPath)
			return ArchiveInfo{}, err
		}
		if _, _, err := openVerifiedArchive(finalPath, id, false, false); err != nil {
			_ = os.Remove(finalPath)
			return ArchiveInfo{}, apperr.NewInternal("archive verification failed", err)
		}
		summary, _ := json.Marshal(counts)
		pruned, err := s.archiveRepo.CompleteCampaignArchive(ctx, id, at, fileName, size, string(summary), expected)
		if errors.Is(err, store.ErrCampaignArchiveChanged) {
			_ = os.Remove(finalPath)
			if attempt >= 2 {
				return ArchiveInfo{}, apperr.NewConflictKey(msg.M("campaign.archive_busy", nil))
			}
			continue
		}
		if err != nil {
			_ = os.Remove(finalPath)
			return ArchiveInfo{}, err
		}
		for table, n := range pruned {
			counts["pruned_"+table] = n
		}
		break
	}
	// Evict target and canary tokens/sessions from runtime caches AFTER DB archive commits so failed archives don't break live links.
	for start := 0; start < len(targets); start += 500 {
		_, _ = s.RevokeTargetLinks(ctx, id, targetIDsOf(targets[start:min(start+500, len(targets))]))
	}
	if s.canaryClearHook != nil {
		s.canaryClearHook(id, canaryHashes)
	}

	if s.evidenceDir != "" && len(payloadIDs) > 0 {
		removable, err := s.archiveRepo.FilterUnreferencedPayloadIDs(ctx, payloadIDs)
		if err != nil {
			logutil.Warnf("archive %s: filter unreferenced payloads failed: %v", id, err)
		} else if len(removable) > 0 {
			removeEvidencePayloadDirs(s.evidenceDir, removable)
		}
	}
	s.cleanupOrphanEvidenceFiles(ctx)
	if err := s.archiveRepo.Vacuum(ctx); err != nil {
		logutil.Warnf("archive %s: vacuum failed (archive is valid): %v", id, err)
	}
	return ArchiveInfo{ArchivedAt: at, Size: size, Counts: counts}, nil
}

func (s *Service) buildArchiveReport(ctx context.Context, id, actor string) ([]byte, error) {
	if s.archiveRepo == nil {
		return nil, errors.New("archive store not configured")
	}
	data, err := BuildReportData(ctx, s.archiveRepo, id, defaultString(actor, "archive"))
	if err != nil {
		return nil, err
	}
	result, err := campaignreport.Build(ctx, data, campaignreport.FormatPDF)
	return result.Bytes, err
}

func redactArchiveJSONPasswords(raw string) string {
	if strings.TrimSpace(raw) == "" {
		return raw
	}
	var root any
	if err := json.Unmarshal([]byte(raw), &root); err != nil {
		return raw
	}
	var walk func(any)
	walk = func(v any) {
		switch x := v.(type) {
		case map[string]any:
			for k, vv := range x {
				if strings.EqualFold(k, "password") {
					x[k] = "[REDACTED]"
				} else {
					walk(vv)
				}
			}
		case []any:
			for _, vv := range x {
				walk(vv)
			}
		}
	}
	walk(root)
	out, err := json.Marshal(root)
	if err != nil {
		return raw
	}
	return string(out)
}

func redactArchiveRow(table string, columns []string, row []store.ArchiveCell) []store.ArchiveCell {
	out := make([]store.ArchiveCell, len(row))
	copy(out, row)
	for i, col := range columns {
		if i >= len(out) || out[i].Kind != 's' {
			continue
		}
		switch {
		case table == "issued_payloads" && col == "artifact_password":
			out[i] = store.StringCell("")
		case col == "snapshot_json" || col == "delivery_snapshot_json" || col == "agent_snapshot_json" ||
			col == "packaging_snapshot_json" || col == "recipe_snapshot_json" ||
			col == "behavior_snapshot_json" || col == "transport_snapshot_json":
			out[i] = store.StringCell(redactArchiveJSONPasswords(out[i].S))
		}
	}
	return out
}

func removeEvidencePayloadDirs(evidenceDir string, payloadIDs []string) {
	if strings.TrimSpace(evidenceDir) == "" || len(payloadIDs) == 0 {
		return
	}
	cats, err := os.ReadDir(evidenceDir)
	if err != nil {
		return
	}
	for _, cat := range cats {
		if !cat.IsDir() {
			continue
		}
		for _, pid := range payloadIDs {
			if target, ok := safeEvidencePayloadDir(evidenceDir, cat.Name(), pid); ok {
				_ = os.RemoveAll(target)
			}
		}
	}
}

func (s *Service) writeArchiveStreaming(ctx context.Context, dstPath string, campaign store.Campaign, at doctime.Instant, reportBytes []byte, reportErr error, payloadIDs []string) (int64, map[string]int, map[string]int, error) {
	tmp := dstPath + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return 0, nil, nil, apperr.NewInternal("create archive", err)
	}
	zw := zip.NewWriter(f)
	fail := func(step string, err error) (int64, map[string]int, map[string]int, error) {
		_ = zw.Close()
		_ = f.Close()
		_ = os.Remove(tmp)
		return 0, nil, nil, apperr.NewInternal(step, err)
	}

	var files []archiveManifestFile
	writeStream := func(name string, writeFn func(io.Writer) error) error {
		w, err := zw.Create(name)
		if err != nil {
			return err
		}
		h := sha256.New()
		cw := &countingWriter{w: io.MultiWriter(w, h)}
		if err := writeFn(cw); err != nil {
			return err
		}
		files = append(files, archiveManifestFile{Path: name, Size: cw.n, SHA256: hex.EncodeToString(h.Sum(nil))})
		return nil
	}
	writeFile := func(name string, data []byte) error {
		return writeStream(name, func(w io.Writer) error { _, err := w.Write(data); return err })
	}

	campaignJSON, err := json.MarshalIndent(campaign, "", "  ")
	if err == nil {
		err = writeFile("campaign.json", campaignJSON)
	}
	if err == nil {
		if reportBytes != nil {
			err = writeFile("report.pdf", reportBytes)
		} else {
			note := "The PDF report was not generated for this archive.\n"
			if reportErr != nil {
				note += "Reason: " + reportErr.Error() + "\n"
			}
			err = writeFile("report-error.txt", []byte(note+"Restore the drill and export the report from the console.\n"))
		}
	}

	expected := map[string]int{}
	tableOrder := make([]string, 0, 16)
	tableFiles := map[string]string{}
	if err == nil {
		// Single pass over every campaign table: write NDJSON directly into the ZIP
		// while teeing non-empty rows to a temp CSV file, then append exports/<table>.csv.
		err = s.archiveRepo.StreamCampaignTables(ctx, campaign.ID, func(table string, columns []string, next store.ArchiveRowIter) error {
			entryPath := "tables/" + table + ".ndjson"
			rowCount := 0
			var (
				csvTmpPath string
				csvFile    *os.File
				csvBuf     *bufio.Writer
				csvWriter  *csv.Writer
				keepIdx    []int
				rec        []string
			)
			cleanupCSV := func() {
				if csvFile != nil {
					_ = csvFile.Close()
					csvFile = nil
				}
				if csvTmpPath != "" {
					_ = os.Remove(csvTmpPath)
					csvTmpPath = ""
				}
			}
			defer cleanupCSV()

			if werr := writeStream(entryPath, func(w io.Writer) error {
				bw := bufio.NewWriterSize(w, 64<<10)
				enc := json.NewEncoder(bw)
				if err := enc.Encode(archiveTableHeader{Columns: columns}); err != nil {
					return err
				}
				for {
					row, ok, rerr := next()
					if rerr != nil {
						return rerr
					}
					if !ok {
						break
					}
					row = redactArchiveRow(table, columns, row)
					if err := enc.Encode(row); err != nil {
						return err
					}
					if csvWriter == nil {
						tf, terr := os.CreateTemp(s.archiveDir, ".archive-csv-*.tmp")
						if terr != nil {
							return terr
						}
						csvTmpPath, csvFile = tf.Name(), tf
						csvBuf = bufio.NewWriterSize(tf, 64<<10)
						if _, terr := csvBuf.Write([]byte{0xEF, 0xBB, 0xBF}); terr != nil {
							return terr
						}
						keepIdx = make([]int, 0, len(columns))
						outCols := make([]string, 0, len(columns))
						for i, col := range columns {
							if table == "campaign_tracking_tokens" && col == "secret_enc" {
								continue
							}
							if table == "issued_payloads" && col == "artifact_password" {
								continue
							}
							keepIdx = append(keepIdx, i)
							outCols = append(outCols, col)
						}
						rec = make([]string, len(keepIdx))
						csvWriter = csv.NewWriter(csvBuf)
						if terr := csvWriter.Write(outCols); terr != nil {
							return terr
						}
					}
					formatDumpCSVRow(rec, keepIdx, row)
					if terr := csvWriter.Write(rec); terr != nil {
						return terr
					}
					rowCount++
				}
				return bw.Flush()
			}); werr != nil {
				return werr
			}
			expected[table] = rowCount
			tableOrder = append(tableOrder, table)
			tableFiles[table] = entryPath
			if csvWriter != nil {
				csvWriter.Flush()
				if cerr := firstErr(csvWriter.Error(), csvBuf.Flush()); cerr != nil {
					return cerr
				}
				if cerr := csvFile.Close(); cerr != nil {
					return cerr
				}
				csvFile = nil
				if werr := writeStream("exports/"+table+".csv", func(w io.Writer) error {
					src, oerr := os.Open(csvTmpPath)
					if oerr != nil {
						return oerr
					}
					_, copyErr := io.Copy(w, src)
					return firstErr(copyErr, src.Close())
				}); werr != nil {
					return werr
				}
			}
			return nil
		})
	}
	if err == nil {
		err = s.writeEvidenceFiles(ctx, campaign.ID, writeStream)
	}
	if err == nil {
		err = writeFile("README.txt", []byte(archiveReadme))
	}

	counts := map[string]int{"payloads": len(payloadIDs), "tables": len(expected)}
	for table, n := range expected {
		counts[table] = n
	}
	if reportBytes != nil {
		counts["report"] = 1
	}
	manifest := archiveManifest{
		FormatVersion: archiveFormatVersion, AppVersion: version.Version, ArchivedAt: at.UnixMilli(),
		CampaignID: campaign.ID, CampaignStatus: campaign.Status, Counts: counts,
		ReportIncluded: reportBytes != nil, Files: files, TableOrder: tableOrder, TableFiles: tableFiles,
	}
	if reportErr != nil {
		manifest.ReportError = reportErr.Error()
	}
	if err == nil {
		if w, cerr := zw.Create("manifest.json"); cerr != nil {
			err = cerr
		} else {
			err = json.NewEncoder(w).Encode(manifest)
		}
	}
	if err != nil {
		return fail("write archive", err)
	}
	if err := zw.Close(); err != nil {
		return fail("close archive", err)
	}
	if err := firstErr(f.Close(), os.Rename(tmp, dstPath)); err != nil {
		_ = os.Remove(tmp)
		return 0, nil, nil, apperr.NewInternal("finalize archive", err)
	}
	info, err := os.Stat(dstPath)
	if err != nil {
		return 0, nil, nil, apperr.NewInternal("stat archive", err)
	}
	return info.Size(), counts, expected, nil
}

func (s *Service) writeEvidenceFiles(ctx context.Context, campaignID string, writeStream func(string, func(io.Writer) error) error) error {
	if s.evidenceDir == "" || s.archiveRepo == nil {
		return nil
	}
	rels, err := s.archiveRepo.CampaignEvidenceRelPaths(ctx, campaignID)
	if err != nil {
		return err
	}
	cleanRoot := filepath.Clean(s.evidenceDir)
	for _, rel := range rels {
		cleanRel := path.Clean(strings.ReplaceAll(rel, "\\", "/"))
		if cleanRel == "." || strings.HasPrefix(cleanRel, "../") || strings.HasPrefix(cleanRel, "/") || !filepath.IsLocal(filepath.FromSlash(cleanRel)) {
			continue
		}
		srcPath := filepath.Join(cleanRoot, filepath.FromSlash(cleanRel))
		if !strings.HasPrefix(srcPath, cleanRoot+string(os.PathSeparator)) {
			continue
		}
		if _, statErr := os.Stat(srcPath); statErr != nil {
			continue
		}
		entry := "files/evidence/" + cleanRel
		if err := writeStream(entry, func(w io.Writer) error {
			src, err := os.Open(srcPath)
			if err != nil {
				return err
			}
			_, copyErr := io.Copy(w, src)
			return firstErr(copyErr, src.Close())
		}); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) lockEvidenceBlob(rel string) func() {
	if s == nil || s.evidenceBlobLocks == nil {
		return func() {}
	}
	norm := strings.TrimPrefix(strings.ReplaceAll(strings.TrimSpace(rel), "\\", "/"), "/")
	if norm == "" {
		return func() {}
	}
	return s.evidenceBlobLocks.Lock(norm)
}

func (s *Service) cleanupOrphanEvidenceFiles(ctx context.Context) {
	if s.evidenceDir == "" || s.archiveRepo == nil {
		return
	}
	rels, err := s.archiveRepo.EmptyOrphanEvidenceBlobs(ctx)
	if err != nil {
		logutil.Warnf("evidence cleanup: %v", err)
		return
	}
	cleanRoot := filepath.Clean(s.evidenceDir) + string(os.PathSeparator)
	for _, rel := range rels {
		norm := strings.TrimPrefix(strings.ReplaceAll(strings.TrimSpace(rel), "\\", "/"), "/")
		if norm == "" {
			continue
		}
		unlock := s.lockEvidenceBlob(norm)
		referenced, rerr := s.archiveRepo.IsEvidenceBlobReferenced(ctx, norm)
		if rerr == nil && !referenced {
			full := filepath.Join(s.evidenceDir, filepath.FromSlash(norm))
			if strings.HasPrefix(filepath.Clean(full), cleanRoot) {
				_ = os.Remove(full)
			}
		}
		unlock()
	}
}

func openVerifiedArchive(path, campaignID string, userErrors, deferEvidenceHash bool) (*zip.ReadCloser, archiveManifest, error) {
	rc, err := zip.OpenReader(path)
	if err != nil {
		if userErrors {
			return nil, archiveManifest{}, apperr.NewValidationKey(msg.M("campaign.archive_invalid", nil))
		}
		return nil, archiveManifest{}, err
	}
	manifest, err := readArchiveManifest(&rc.Reader, campaignID)
	if err != nil {
		_ = rc.Close()
		if userErrors {
			return nil, archiveManifest{}, apperr.NewValidationKey(msg.M("campaign.archive_invalid", nil))
		}
		return nil, archiveManifest{}, err
	}
	if err := verifyArchiveFilesWithOpts(&rc.Reader, manifest, deferEvidenceHash); err != nil {
		_ = rc.Close()
		if userErrors {
			return nil, archiveManifest{}, apperr.NewValidationKey(msg.M("campaign.archive_corrupt", nil))
		}
		return nil, archiveManifest{}, err
	}
	if !userErrors {
		return nil, manifest, rc.Close()
	}
	return rc, manifest, nil
}

func readArchiveManifest(reader *zip.Reader, campaignID string) (archiveManifest, error) {
	for _, f := range reader.File {
		if f.Name != "manifest.json" {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return archiveManifest{}, err
		}
		limited := &io.LimitedReader{R: rc, N: maxArchiveManifestBytes + 1}
		var m archiveManifest
		decErr := json.NewDecoder(limited).Decode(&m)
		_ = rc.Close()
		if limited.N == 0 {
			return archiveManifest{}, fmt.Errorf("manifest.json exceeds %d bytes", maxArchiveManifestBytes)
		}
		if decErr != nil {
			return archiveManifest{}, fmt.Errorf("parse manifest: %w", decErr)
		}
		if m.FormatVersion != archiveFormatVersion {
			return archiveManifest{}, fmt.Errorf("unsupported archive format %d", m.FormatVersion)
		}
		if m.CampaignID != campaignID {
			return archiveManifest{}, fmt.Errorf("archive belongs to campaign %q", m.CampaignID)
		}
		return m, nil
	}
	return archiveManifest{}, errors.New("archive has no manifest.json")
}

var errArchiveCorrupt = errors.New("archive payload failed integrity check")

func verifyArchiveFiles(reader *zip.Reader, manifest archiveManifest) error {
	return verifyArchiveFilesWithOpts(reader, manifest, false)
}

func verifyArchiveFilesWithOpts(reader *zip.Reader, manifest archiveManifest, skipEvidenceHash bool) error {
	if len(reader.File) > maxArchiveEntries || len(manifest.Files) > maxArchiveEntries {
		return fmt.Errorf("archive entry count exceeds limit %d", maxArchiveEntries)
	}
	byName := make(map[string]*zip.File, len(reader.File))
	for _, f := range reader.File {
		if f.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("archive contains symlink entry %s", f.Name)
		}
		if f.Name == "" || strings.HasPrefix(f.Name, "/") || strings.Contains(f.Name, "\\") || path.Clean(f.Name) != f.Name || !filepath.IsLocal(filepath.FromSlash(f.Name)) {
			return fmt.Errorf("archive contains invalid entry path %s", f.Name)
		}
		if _, dup := byName[f.Name]; dup {
			return fmt.Errorf("archive contains duplicate entry %s", f.Name)
		}
		byName[f.Name] = f
	}
	var totalBytes int64
	seenManifest := make(map[string]bool, len(manifest.Files))
	for _, want := range manifest.Files {
		if seenManifest[want.Path] {
			return fmt.Errorf("archive manifest references duplicate path %s", want.Path)
		}
		seenManifest[want.Path] = true
		if want.Size < 0 || want.Size > maxArchiveEntryBytes {
			return fmt.Errorf("archive payload %s size %d exceeds limit", want.Path, want.Size)
		}
		if totalBytes += want.Size; totalBytes > maxArchiveTotalBytes {
			return fmt.Errorf("archive total uncompressed size exceeds %d bytes", maxArchiveTotalBytes)
		}
		f, ok := byName[want.Path]
		if !ok {
			return fmt.Errorf("archive missing %s", want.Path)
		}
		if skipEvidenceHash && strings.HasPrefix(want.Path, "files/evidence/") {
			continue
		}
		h := sha256.New()
		n, err := copyZipEntryLimited(f, h, want.Size+1)
		if err != nil {
			return err
		}
		if n != want.Size || hex.EncodeToString(h.Sum(nil)) != want.SHA256 {
			return fmt.Errorf("archive payload %s failed integrity check", want.Path)
		}
	}
	return nil
}

func (s *Service) RestoreCampaign(ctx context.Context, id, uploadPath string) (store.Campaign, error) {
	if s.archiveRepo == nil {
		return store.Campaign{}, apperr.NewInternal("archive store not configured", nil)
	}
	unlock := lockCampaignArchiveOp(id)
	defer unlock()
	archive, err := s.archiveRepo.GetCampaignArchive(ctx, id)
	if err != nil {
		return store.Campaign{}, err
	}
	if !archive.ArchivedAt.Valid() {
		return store.Campaign{}, store.ErrCampaignNotArchived
	}
	serverPath := ""
	if archive.File != "" {
		serverPath = filepath.Join(s.archiveDir, archive.File)
	}
	path := uploadPath
	if path == "" {
		if serverPath == "" {
			return store.Campaign{}, apperr.NewInternal("archive file name missing", nil)
		}
		path = serverPath
	}
	deferEvidenceHash := s.evidenceDir != ""
	rc, manifest, err := openVerifiedArchive(path, id, true, deferEvidenceHash)
	if err != nil {
		return store.Campaign{}, err
	}
	allowedPayloads, err := allowedEvidencePayloads(&rc.Reader, manifest, id)
	if err != nil {
		_ = rc.Close()
		return store.Campaign{}, apperr.NewValidationKey(msg.M("campaign.archive_invalid", nil)).WithCause(err)
	}
	allowedBlobs, err := allowedEvidenceBlobs(&rc.Reader, manifest, id, allowedPayloads)
	if err != nil {
		_ = rc.Close()
		return store.Campaign{}, apperr.NewValidationKey(msg.M("campaign.archive_invalid", nil)).WithCause(err)
	}
	// Hold CAS evidence blob locks in deterministic sorted order across both
	// extraction and DB restore so concurrent GC/archive sweeps cannot unlink
	// restored blobs before restoreArchiveTables commits DB references.
	heldBlobLocks := make(map[string]bool, len(allowedBlobs))
	var blobUnlocks []func()
	if s.evidenceDir != "" && len(allowedBlobs) > 0 {
		rels := make([]string, 0, len(allowedBlobs))
		for sha := range allowedBlobs {
			if validArchiveBlobSHA256(sha) {
				rels = append(rels, "blobs/"+sha[:2]+"/"+sha[2:4]+"/"+sha)
			}
		}
		sort.Strings(rels)
		blobUnlocks = make([]func(), 0, len(rels))
		for _, rel := range rels {
			blobUnlocks = append(blobUnlocks, s.lockEvidenceBlob(rel))
			heldBlobLocks[rel] = true
		}
		defer func() {
			for i := len(blobUnlocks) - 1; i >= 0; i-- {
				blobUnlocks[i]()
			}
		}()
	}
	createdEvidence, err := s.extractEvidenceWithLocks(&rc.Reader, manifest, allowedPayloads, allowedBlobs, heldBlobLocks, deferEvidenceHash)
	if err != nil {
		_ = rc.Close()
		if errors.Is(err, errArchiveCorrupt) {
			return store.Campaign{}, apperr.NewValidationKey(msg.M("campaign.archive_corrupt", nil)).WithCause(err)
		}
		return store.Campaign{}, apperr.NewInternal("restore evidence", err)
	}
	if len(manifest.TableFiles) == 0 {
		_ = rc.Close()
		s.cleanupExtractedEvidence(ctx, createdEvidence, heldBlobLocks)
		return store.Campaign{}, apperr.NewValidationKey(msg.M("campaign.archive_corrupt", nil))
	}
	orderSet := make(map[string]bool, len(manifest.TableOrder))
	for _, tbl := range manifest.TableOrder {
		orderSet[tbl] = true
	}
	for _, tbl := range canonicalArchiveTableOrder {
		if manifest.Counts[tbl] > 0 && (strings.TrimSpace(manifest.TableFiles[tbl]) == "" || !orderSet[tbl]) {
			_ = rc.Close()
			s.cleanupExtractedEvidence(ctx, createdEvidence, heldBlobLocks)
			return store.Campaign{}, apperr.NewValidationKey(msg.M("campaign.archive_corrupt", nil))
		}
	}
	restoreErr := s.restoreArchiveTables(ctx, id, &rc.Reader, manifest)
	closeErr := rc.Close()
	if restoreErr != nil {
		s.cleanupExtractedEvidence(ctx, createdEvidence, heldBlobLocks)
		return store.Campaign{}, restoreErr
	}
	if closeErr != nil {
		return store.Campaign{}, apperr.NewInternal("close archive", closeErr)
	}
	_ = os.Remove(path)
	if serverPath != "" && serverPath != path {
		_ = os.Remove(serverPath)
	}
	return s.archiveRepo.GetCampaign(ctx, id)
}

func openNDJSONTableStream(reader *zip.Reader, manifest archiveManifest, entryPath string) ([]string, store.ArchiveRowIter, func() error, error) {
	var wantSize int64 = -1
	for _, mf := range manifest.Files {
		if mf.Path == entryPath {
			wantSize = mf.Size
			break
		}
	}
	if wantSize < 0 {
		return nil, nil, nil, fmt.Errorf("archive table %s is not listed in manifest.files", entryPath)
	}
	var target *zip.File
	for _, f := range reader.File {
		if f.Name == entryPath {
			target = f
			break
		}
	}
	if target == nil {
		return nil, nil, nil, fmt.Errorf("archive missing table entry %s", entryPath)
	}
	rc, err := target.Open()
	if err != nil {
		return nil, nil, nil, err
	}
	limited := &io.LimitedReader{R: rc, N: wantSize + 1}
	dec := json.NewDecoder(bufio.NewReaderSize(limited, 64<<10))
	var hdr archiveTableHeader
	if err := dec.Decode(&hdr); err != nil {
		_ = rc.Close()
		return nil, nil, nil, fmt.Errorf("decode header %s: %w", entryPath, err)
	}
	next := func() ([]store.ArchiveCell, bool, error) {
		var row []store.ArchiveCell
		err := dec.Decode(&row)
		if errors.Is(err, io.EOF) {
			if limited.N == 0 {
				return nil, false, fmt.Errorf("table %s exceeded declared size %d", entryPath, wantSize)
			}
			return nil, false, nil
		}
		if err != nil {
			return nil, false, err
		}
		if limited.N == 0 {
			return nil, false, fmt.Errorf("table %s exceeded declared size %d", entryPath, wantSize)
		}
		return row, true, nil
	}
	return hdr.Columns, next, rc.Close, nil
}

var canonicalArchiveTableOrder = []string{
	"campaign_targets", "campaign_tracking_tokens", "campaign_events",
	"campaign_send_logs", "campaign_send_jobs", "flow_sessions", "build_records", "issued_payloads",
	"host_payload_links", "payload_runs", "payload_observations", "evidence_links", "evidence_blobs", "payload_seq_windows",
	"drop_events", "site_callback_captures", "campaign_canary_targets", "campaign_canary_tokens", "campaign_canary_events",
}

func (s *Service) restoreArchiveTables(ctx context.Context, id string, reader *zip.Reader, manifest archiveManifest) error {
	if len(manifest.TableOrder) == 0 {
		return apperr.NewValidationKey(msg.M("campaign.archive_corrupt", nil))
	}
	order := manifest.TableOrder
	return s.archiveRepo.RestoreCampaignDataStream(ctx, id, func(restore func(table string, columns []string, next store.ArchiveRowIter) error) error {
		seen := make(map[string]bool, len(order))
		for _, table := range order {
			if seen[table] {
				continue
			}
			seen[table] = true
			entryPath, ok := manifest.TableFiles[table]
			if !ok || entryPath == "" {
				continue
			}
			cols, next, closeFn, err := openNDJSONTableStream(reader, manifest, entryPath)
			if err != nil {
				return err
			}
			rerr := restore(table, cols, next)
			cerr := closeFn()
			if rerr != nil {
				return rerr
			}
			if cerr != nil {
				return cerr
			}
		}
		return nil
	})
}

func allowedEvidencePayloads(reader *zip.Reader, manifest archiveManifest, campaignID string) (map[string]bool, error) {
	allowed := map[string]bool{}
	collect := func(columns []string, next store.ArchiveRowIter) error {
		pidIdx, cidIdx := -1, -1
		for i, col := range columns {
			switch col {
			case "payload_id":
				pidIdx = i
			case "campaign_id":
				cidIdx = i
			}
		}
		if pidIdx < 0 || cidIdx < 0 {
			return nil
		}
		for {
			row, ok, err := next()
			if err != nil {
				return err
			}
			if !ok {
				break
			}
			if len(row) <= pidIdx || len(row) <= cidIdx {
				continue
			}
			if row[cidIdx].Kind == 's' && row[cidIdx].S == campaignID && row[pidIdx].Kind == 's' && validArchivePayloadID(row[pidIdx].S) {
				allowed[row[pidIdx].S] = true
			}
		}
		return nil
	}
	entryPath, ok := manifest.TableFiles["issued_payloads"]
	if !ok || entryPath == "" {
		return allowed, nil
	}
	cols, next, closeFn, err := openNDJSONTableStream(reader, manifest, entryPath)
	if err != nil {
		return nil, err
	}
	err = collect(cols, next)
	return allowed, firstErr(err, closeFn())
}

func validArchiveBlobSHA256(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func allowedEvidenceBlobs(reader *zip.Reader, manifest archiveManifest, campaignID string, allowedPayloads map[string]bool) (map[string]bool, error) {
	allowed := map[string]bool{}
	entryPath, ok := manifest.TableFiles["evidence_links"]
	if !ok || entryPath == "" {
		return allowed, nil
	}
	cols, next, closeFn, err := openNDJSONTableStream(reader, manifest, entryPath)
	if err != nil {
		return nil, err
	}
	pidIdx, cidIdx, shaIdx := -1, -1, -1
	for i, col := range cols {
		switch col {
		case "payload_id":
			pidIdx = i
		case "campaign_id":
			cidIdx = i
		case "blob_sha256":
			shaIdx = i
		}
	}
	if pidIdx < 0 || cidIdx < 0 || shaIdx < 0 {
		return allowed, closeFn()
	}
	for {
		row, ok, rerr := next()
		if rerr != nil {
			return nil, firstErr(rerr, closeFn())
		}
		if !ok {
			break
		}
		if len(row) <= pidIdx || len(row) <= cidIdx || len(row) <= shaIdx {
			continue
		}
		if row[cidIdx].Kind == 's' && row[cidIdx].S == campaignID &&
			row[pidIdx].Kind == 's' && allowedPayloads[row[pidIdx].S] &&
			row[shaIdx].Kind == 's' && validArchiveBlobSHA256(row[shaIdx].S) {
			allowed[row[shaIdx].S] = true
		}
	}
	return allowed, closeFn()
}

func fileSHA256Hex(filePath string) (string, error) {
	f, err := os.Open(filePath)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func (s *Service) extractEvidence(reader *zip.Reader, manifest archiveManifest, allowedPayloads map[string]bool, allowedBlobs map[string]bool) ([]string, error) {
	return s.extractEvidenceWithLocks(reader, manifest, allowedPayloads, allowedBlobs, nil, false)
}

func (s *Service) extractEvidenceWithLocks(reader *zip.Reader, manifest archiveManifest, allowedPayloads map[string]bool, allowedBlobs map[string]bool, heldBlobLocks map[string]bool, verifyManifestHash bool) ([]string, error) {
	if s.evidenceDir == "" {
		return nil, nil
	}
	manifestByPath := make(map[string]archiveManifestFile, len(manifest.Files))
	for _, f := range manifest.Files {
		manifestByPath[f.Path] = f
	}
	cleanRoot := filepath.Clean(s.evidenceDir)
	rootPrefix := cleanRoot + string(os.PathSeparator)
	var created []string
	rollback := func(err error) ([]string, error) {
		s.cleanupExtractedEvidence(context.Background(), created, heldBlobLocks)
		return nil, err
	}
	for _, f := range reader.File {
		mf, listed := manifestByPath[f.Name]
		if !listed || !strings.HasPrefix(f.Name, "files/evidence/") {
			continue
		}
		wantSize := mf.Size
		if f.FileInfo().IsDir() || f.Mode()&os.ModeSymlink != 0 {
			return rollback(fmt.Errorf("archive evidence entry %s is not a regular file", f.Name))
		}
		rel := strings.TrimPrefix(f.Name, "files/evidence/")
		if rel == "" || strings.HasPrefix(rel, "/") || strings.Contains(rel, "\\") || path.Clean(rel) != rel || !filepath.IsLocal(filepath.FromSlash(rel)) {
			return rollback(fmt.Errorf("archive path escapes evidence root: %s", f.Name))
		}
		expectedBlobSHA := ""
		if strings.HasPrefix(rel, "blobs/") {
			parts := strings.Split(rel, "/")
			if len(parts) != 4 || !validArchiveBlobSHA256(parts[3]) || parts[1] != parts[3][:2] || parts[2] != parts[3][2:4] {
				return rollback(fmt.Errorf("archive CAS evidence path is malformed: %s", f.Name))
			}
			if !allowedBlobs[parts[3]] {
				return rollback(fmt.Errorf("archive CAS evidence entry %s does not belong to restored campaign links", f.Name))
			}
			expectedBlobSHA = parts[3]
		} else {
			// Legacy layout: expect <category>/<payload_id>/<filename>.
			parts := strings.Split(rel, "/")
			if len(parts) < 3 || !validArchiveEvidenceCategory(parts[0]) || !allowedPayloads[parts[1]] {
				return rollback(fmt.Errorf("archive evidence entry %s does not belong to restored campaign payloads", f.Name))
			}
		}
		target := filepath.Join(cleanRoot, filepath.FromSlash(rel))
		if !strings.HasPrefix(target, rootPrefix) {
			return rollback(fmt.Errorf("archive path escapes evidence root: %s", f.Name))
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			return rollback(err)
		}
		var unlock func()
		if expectedBlobSHA != "" && !heldBlobLocks[rel] {
			unlock = s.lockEvidenceBlob(rel)
		}
		extractOne := func() error {
			if unlock != nil {
				defer unlock()
			}
			if info, statErr := os.Stat(target); statErr == nil && !info.IsDir() {
				// Skip pre-existing identical evidence files (e.g., payload shared with another active campaign)
				// without failing on EEXIST and without tracking them in created so rollback leaves them intact.
				wantExistingHash := mf.SHA256
				if expectedBlobSHA != "" {
					wantExistingHash = expectedBlobSHA
				}
				if wantExistingHash != "" {
					if existingHash, herr := fileSHA256Hex(target); herr == nil && strings.EqualFold(existingHash, wantExistingHash) {
						if verifyManifestHash {
							h := sha256.New()
							n, cerr := copyZipEntryLimited(f, h, wantSize+1)
							if cerr != nil || n != wantSize || (mf.SHA256 != "" && !strings.EqualFold(hex.EncodeToString(h.Sum(nil)), mf.SHA256)) {
								return fmt.Errorf("%w: %s", errArchiveCorrupt, f.Name)
							}
						}
						now := time.Now()
						_ = os.Chtimes(target, now, now)
						return nil
					}
				}
			}
			dst, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
			if err != nil {
				return fmt.Errorf("create evidence file %s: %w", f.Name, err)
			}
			created = append(created, target)
			hasher := sha256.New()
			n, copyErr := copyZipEntryLimited(f, io.MultiWriter(dst, hasher), wantSize+1)
			if err := firstErr(copyErr, dst.Close()); err != nil {
				return err
			}
			if n != wantSize {
				return fmt.Errorf("%w: archive evidence %s size mismatch (%d != %d)", errArchiveCorrupt, f.Name, n, wantSize)
			}
			actualSHA := hex.EncodeToString(hasher.Sum(nil))
			if verifyManifestHash && mf.SHA256 != "" && !strings.EqualFold(actualSHA, mf.SHA256) {
				return fmt.Errorf("%w: archive evidence %s manifest digest mismatch", errArchiveCorrupt, f.Name)
			}
			if expectedBlobSHA != "" && !strings.EqualFold(actualSHA, expectedBlobSHA) {
				return fmt.Errorf("%w: archive CAS evidence %s digest mismatch (%s != %s)", errArchiveCorrupt, f.Name, actualSHA, expectedBlobSHA)
			}
			return nil
		}
		if err := extractOne(); err != nil {
			return rollback(err)
		}
	}
	return created, nil
}

func (s *Service) cleanupExtractedEvidence(ctx context.Context, paths []string, heldBlobLocks map[string]bool) {
	if len(paths) == 0 || s.evidenceDir == "" {
		return
	}
	checkCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	cleanRoot := filepath.Clean(s.evidenceDir)
	prefix := cleanRoot + string(os.PathSeparator)
	for _, p := range paths {
		rel, relErr := filepath.Rel(cleanRoot, p)
		normRel := ""
		if relErr == nil {
			normRel = filepath.ToSlash(rel)
		}
		isCAS := strings.HasPrefix(normRel, "blobs/")
		var unlock func()
		if isCAS && !heldBlobLocks[normRel] {
			unlock = s.lockEvidenceBlob(normRel)
		}
		skip := false
		if isCAS && s.archiveRepo != nil {
			// Fail closed on DB error so live referenced CAS blobs are never unlinked
			// if ctx was cancelled or SQLite is momentarily unavailable.
			if ref, err := s.archiveRepo.IsEvidenceBlobReferenced(checkCtx, normRel); err != nil || ref {
				skip = true
			}
		}
		if !skip {
			_ = os.Remove(p)
			for dir := filepath.Dir(p); dir != cleanRoot && strings.HasPrefix(dir, prefix); dir = filepath.Dir(dir) {
				if os.Remove(dir) != nil {
					break
				}
			}
		}
		if unlock != nil {
			unlock()
		}
	}
}

func (s *Service) ArchiveFilePath(ctx context.Context, id string) (string, string, int64, error) {
	if s.archiveRepo == nil {
		return "", "", 0, apperr.NewInternal("archive store not configured", nil)
	}
	archive, err := s.archiveRepo.GetCampaignArchive(ctx, id)
	if err != nil {
		return "", "", 0, err
	}
	if !archive.ArchivedAt.Valid() || archive.File == "" {
		return "", "", 0, store.ErrCampaignNotArchived
	}
	path := filepath.Join(s.archiveDir, archive.File)
	info, err := os.Stat(path)
	if err != nil {
		return "", "", 0, apperr.NewNotFoundKey(msg.M("campaign.archive_missing", nil))
	}
	return path, archive.File, info.Size(), nil
}

func (s *Service) ArchiveFileForDelete(ctx context.Context, id string) string {
	if s.archiveRepo != nil && s.archiveDir != "" {
		if archive, err := s.archiveRepo.GetCampaignArchive(ctx, id); err == nil && archive.File != "" {
			return filepath.Join(s.archiveDir, archive.File)
		}
	}
	return ""
}

func formatDumpCSVRow(rec []string, keepIdx []int, row []store.ArchiveCell) {
	for j, colIdx := range keepIdx {
		rec[j] = ""
		if colIdx >= len(row) {
			continue
		}
		c := row[colIdx]
		switch c.Kind {
		case 's':
			rec[j] = csvutil.SanitizeSpreadsheetCell(c.S)
		case 'i':
			rec[j] = strconv.FormatInt(c.I, 10)
		case 'f':
			rec[j] = strconv.FormatFloat(c.F, 'g', -1, 64)
		case 'b':
			rec[j] = base64.StdEncoding.EncodeToString(c.B)
		}
	}
}
