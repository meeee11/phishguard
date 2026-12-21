package campaign

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"

	"fishtool/internal/csvutil"
	"fishtool/internal/doctime"
	"fishtool/internal/logutil"
	"fishtool/internal/secret"
	campaignreport "fishtool/internal/service/campaign/report"
	"fishtool/internal/store"
	"fishtool/internal/util"
	"fishtool/internal/version"
	"fishtool/pkg/apperr"
	"fishtool/pkg/msg"
)

const (
	archiveFormatVersion    = 1
	maxArchiveManifestBytes = 32 << 20
	maxArchiveEntryBytes    = 512 << 20
	maxArchiveTotalBytes    = 4 << 30
	maxArchiveEntries       = 20_000
	archiveReadme           = "PHISHGUARD campaign archive\nContents: manifest.json, campaign.json, report.pdf (or report-error.txt), exports/*.csv, files/evidence/.\nRestore from the archived campaign screen using the server copy or by uploading this ZIP.\n"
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

func safeEvidencePayloadDir(evidenceDir, catName, pid string) (string, bool) {
	if !validArchivePayloadID(catName) || !validArchivePayloadID(pid) {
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

type archiveOpLockEntry struct {
	mu   sync.Mutex
	refs int
}

var (
	archiveOpMu    sync.Mutex
	archiveOpLocks = map[string]*archiveOpLockEntry{}
)

func lockCampaignArchiveOp(id string) func() {
	archiveOpMu.Lock()
	entry := archiveOpLocks[id]
	if entry == nil {
		entry = &archiveOpLockEntry{}
		archiveOpLocks[id] = entry
	}
	entry.refs++
	archiveOpMu.Unlock()
	entry.mu.Lock()
	return func() {
		entry.mu.Unlock()
		archiveOpMu.Lock()
		entry.refs--
		if entry.refs <= 0 && archiveOpLocks[id] == entry {
			delete(archiveOpLocks, id)
		}
		archiveOpMu.Unlock()
	}
}

func (c *countingWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}

type archiveManifest struct {
	FormatVersion  int                        `json:"format_version"`
	AppVersion     string                     `json:"app_version"`
	ArchivedAt     int64                      `json:"archived_at"`
	CampaignID     string                     `json:"campaign_id"`
	CampaignStatus string                     `json:"campaign_status"`
	Counts         map[string]int             `json:"counts"`
	ReportIncluded bool                       `json:"report_included"`
	ReportError    string                     `json:"report_error,omitempty"`
	Files          []archiveManifestFile      `json:"files"`
	Tables         map[string]store.TableDump `json:"tables"`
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

	var (
		size       int64
		counts     map[string]int
		payloadIDs []string
	)
	for attempt := 1; ; attempt++ {
		dumps, err := s.archiveRepo.DumpCampaignTables(ctx, id)
		if err != nil {
			return ArchiveInfo{}, err
		}
		if payloadIDs, err = s.archiveRepo.CampaignEvidencePayloadIDs(ctx, id); err != nil {
			return ArchiveInfo{}, err
		}
		counts = map[string]int{"payloads": len(payloadIDs), "tables": len(dumps)}
		expected := make(map[string]int, len(dumps))
		for table, dump := range dumps {
			counts[table], expected[table] = len(dump.Rows), len(dump.Rows)
		}
		if reportBytes != nil {
			counts["report"] = 1
		}
		manifest := archiveManifest{
			FormatVersion: archiveFormatVersion, AppVersion: version.Version, ArchivedAt: at.UnixMilli(),
			CampaignID: id, CampaignStatus: campaign.Status, Counts: counts, ReportIncluded: reportBytes != nil, Tables: dumps,
		}
		if reportErr != nil {
			manifest.ReportError = reportErr.Error()
		}
		if size, err = s.writeArchive(finalPath, campaign, manifest, reportBytes, payloadIDs); err != nil {
			_ = os.Remove(finalPath)
			return ArchiveInfo{}, err
		}
		if _, _, err := openVerifiedArchive(finalPath, id, false); err != nil {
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
	// Evict target tokens from runtime caches AFTER DB archive commits so failed archives don't break live links.
	for start := 0; start < len(targets); start += 500 {
		_, _ = s.RevokeTargetLinks(ctx, id, targetIDsOf(targets[start:min(start+500, len(targets))]))
	}

	if s.evidenceDir != "" && len(payloadIDs) > 0 {
		removable, err := s.archiveRepo.FilterUnreferencedPayloadIDs(ctx, payloadIDs)
		if err != nil {
			logutil.Warnf("archive %s: filter unreferenced payloads failed: %v", id, err)
		} else if len(removable) > 0 {
			if cats, err := os.ReadDir(s.evidenceDir); err == nil {
				for _, cat := range cats {
					if cat.IsDir() {
						for _, pid := range removable {
							if target, ok := safeEvidencePayloadDir(s.evidenceDir, cat.Name(), pid); ok {
								_ = os.RemoveAll(target)
							}
						}
					}
				}
			}
		}
	}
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

func (s *Service) writeArchive(path string, campaign store.Campaign, manifest archiveManifest, reportBytes []byte, payloadIDs []string) (int64, error) {
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return 0, apperr.NewInternal("create archive", err)
	}
	zw := zip.NewWriter(f)
	fail := func(step string, err error) (int64, error) {
		_ = zw.Close()
		_ = f.Close()
		_ = os.Remove(tmp)
		return 0, apperr.NewInternal(step, err)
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
			if manifest.ReportError != "" {
				note += "Reason: " + manifest.ReportError + "\n"
			}
			err = writeFile("report-error.txt", []byte(note+"Restore the drill and export the report from the console.\n"))
		}
	}
	if err == nil {
		tableNames := make([]string, 0, len(manifest.Tables))
		for table := range manifest.Tables {
			tableNames = append(tableNames, table)
		}
		sort.Strings(tableNames)
		for _, table := range tableNames {
			if dump := manifest.Tables[table]; !dump.Empty() {
				if err = writeStream("exports/"+table+".csv", func(w io.Writer) error { return writeDumpCSV(w, dump) }); err != nil {
					break
				}
			}
		}
	}
	if err == nil {
		err = s.writeEvidenceFiles(payloadIDs, writeStream)
	}
	if err == nil {
		err = writeFile("README.txt", []byte(archiveReadme))
	}
	if err == nil {
		manifest.Files = files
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
	if err := firstErr(f.Close(), os.Rename(tmp, path)); err != nil {
		_ = os.Remove(tmp)
		return 0, apperr.NewInternal("finalize archive", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		return 0, apperr.NewInternal("stat archive", err)
	}
	return info.Size(), nil
}

func (s *Service) writeEvidenceFiles(payloadIDs []string, writeStream func(string, func(io.Writer) error) error) error {
	if s.evidenceDir == "" || len(payloadIDs) == 0 {
		return nil
	}
	seen, uniqueIDs := make(map[string]bool, len(payloadIDs)), make([]string, 0, len(payloadIDs))
	for _, id := range payloadIDs {
		if validArchivePayloadID(id) && !seen[id] {
			seen[id] = true
			uniqueIDs = append(uniqueIDs, id)
		}
	}
	sort.Strings(uniqueIDs)
	cats, err := os.ReadDir(s.evidenceDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	cleanRoot := filepath.Clean(s.evidenceDir)
	for _, cat := range cats {
		if !cat.IsDir() || cat.Type()&fs.ModeSymlink != 0 {
			continue
		}
		for _, pid := range uniqueIDs {
			pidDir, ok := safeEvidencePayloadDir(cleanRoot, cat.Name(), pid)
			if !ok {
				continue
			}
			err := filepath.WalkDir(pidDir, func(p string, entry fs.DirEntry, walkErr error) error {
				if walkErr != nil {
					if errors.Is(walkErr, os.ErrNotExist) {
						return nil
					}
					return walkErr
				}
				if entry.IsDir() || entry.Type()&fs.ModeSymlink != 0 {
					return nil
				}
				rel, err := filepath.Rel(cleanRoot, p)
				if err != nil || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) || rel == ".." || filepath.IsAbs(rel) {
					return fmt.Errorf("evidence path escapes root: %s", p)
				}
				return writeStream("files/evidence/"+filepath.ToSlash(rel), func(w io.Writer) error {
					src, err := os.Open(p)
					if err != nil {
						return err
					}
					_, copyErr := io.Copy(w, src)
					return firstErr(copyErr, src.Close())
				})
			})
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
	}
	return nil
}

func openVerifiedArchive(path, campaignID string, userErrors bool) (*zip.ReadCloser, archiveManifest, error) {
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
	if err := verifyArchiveFiles(&rc.Reader, manifest); err != nil {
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

func verifyArchiveFiles(reader *zip.Reader, manifest archiveManifest) error {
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
	rc, manifest, err := openVerifiedArchive(path, id, true)
	if err != nil {
		return store.Campaign{}, err
	}
	allowedPayloads := allowedEvidencePayloads(manifest, id)
	createdEvidence, err := s.extractEvidence(&rc.Reader, manifest, allowedPayloads)
	if err != nil {
		_ = rc.Close()
		return store.Campaign{}, apperr.NewInternal("restore evidence", err)
	}
	if err := rc.Close(); err != nil {
		cleanupExtractedEvidence(s.evidenceDir, createdEvidence)
		return store.Campaign{}, apperr.NewInternal("close archive", err)
	}
	if err := s.archiveRepo.RestoreCampaignData(ctx, id, manifest.Tables); err != nil {
		cleanupExtractedEvidence(s.evidenceDir, createdEvidence)
		return store.Campaign{}, err
	}
	_ = os.Remove(path)
	if serverPath != "" && serverPath != path {
		_ = os.Remove(serverPath)
	}
	return s.archiveRepo.GetCampaign(ctx, id)
}

func allowedEvidencePayloads(manifest archiveManifest, campaignID string) map[string]bool {
	allowed := map[string]bool{}
	dump, ok := manifest.Tables["build_audits"]
	if !ok || dump.Empty() {
		return allowed
	}
	pidIdx, cidIdx := -1, -1
	for i, col := range dump.Columns {
		switch col {
		case "payload_id":
			pidIdx = i
		case "campaign_id":
			cidIdx = i
		}
	}
	if pidIdx < 0 || cidIdx < 0 {
		return allowed
	}
	for _, row := range dump.Rows {
		if len(row) <= pidIdx || len(row) <= cidIdx {
			continue
		}
		if row[cidIdx].Kind == 's' && row[cidIdx].S == campaignID && row[pidIdx].Kind == 's' && validArchivePayloadID(row[pidIdx].S) {
			allowed[row[pidIdx].S] = true
		}
	}
	return allowed
}

func (s *Service) extractEvidence(reader *zip.Reader, manifest archiveManifest, allowedPayloads map[string]bool) ([]string, error) {
	if s.evidenceDir == "" {
		return nil, nil
	}
	sizeByPath := make(map[string]int64, len(manifest.Files))
	for _, f := range manifest.Files {
		sizeByPath[f.Path] = f.Size
	}
	cleanRoot := filepath.Clean(s.evidenceDir)
	rootPrefix := cleanRoot + string(os.PathSeparator)
	var created []string
	rollback := func(err error) ([]string, error) { cleanupExtractedEvidence(cleanRoot, created); return nil, err }
	for _, f := range reader.File {
		wantSize, listed := sizeByPath[f.Name]
		if !listed || !strings.HasPrefix(f.Name, "files/evidence/") {
			continue
		}
		if f.FileInfo().IsDir() || f.Mode()&os.ModeSymlink != 0 {
			return rollback(fmt.Errorf("archive evidence entry %s is not a regular file", f.Name))
		}
		rel := strings.TrimPrefix(f.Name, "files/evidence/")
		if rel == "" || strings.HasPrefix(rel, "/") || strings.Contains(rel, "\\") || path.Clean(rel) != rel || !filepath.IsLocal(filepath.FromSlash(rel)) {
			return rollback(fmt.Errorf("archive path escapes evidence root: %s", f.Name))
		}
		// Expect <category>/<payload_id>/<filename> and enforce payload_id belongs to this campaign.
		parts := strings.Split(rel, "/")
		if len(parts) < 3 || !allowedPayloads[parts[1]] {
			return rollback(fmt.Errorf("archive evidence entry %s does not belong to restored campaign payloads", f.Name))
		}
		target := filepath.Join(cleanRoot, filepath.FromSlash(rel))
		if !strings.HasPrefix(target, rootPrefix) {
			return rollback(fmt.Errorf("archive path escapes evidence root: %s", f.Name))
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			return rollback(err)
		}
		dst, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			return rollback(fmt.Errorf("create evidence file %s: %w", f.Name, err))
		}
		created = append(created, target)
		n, copyErr := copyZipEntryLimited(f, dst, wantSize+1)
		if err := firstErr(copyErr, dst.Close()); err != nil {
			return rollback(err)
		}
		if n != wantSize {
			return rollback(fmt.Errorf("archive evidence %s size mismatch (%d != %d)", f.Name, n, wantSize))
		}
	}
	return created, nil
}

func cleanupExtractedEvidence(root string, paths []string) {
	if len(paths) == 0 {
		return
	}
	cleanRoot := filepath.Clean(root)
	prefix := cleanRoot + string(os.PathSeparator)
	for _, p := range paths {
		_ = os.Remove(p)
		for dir := filepath.Dir(p); dir != cleanRoot && strings.HasPrefix(dir, prefix); dir = filepath.Dir(dir) {
			if os.Remove(dir) != nil {
				break
			}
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

func writeDumpCSV(dst io.Writer, dump store.TableDump) error {
	w := csv.NewWriter(dst)
	if err := w.Write(dump.Columns); err != nil {
		return err
	}
	for _, row := range dump.Rows {
		rec := make([]string, len(row))
		for i, c := range row {
			switch c.Kind {
			case 's':
				rec[i] = csvutil.SanitizeSpreadsheetCell(c.S)
			case 'i':
				rec[i] = strconv.FormatInt(c.I, 10)
			case 'f':
				rec[i] = strconv.FormatFloat(c.F, 'g', -1, 64)
			case 'b':
				rec[i] = base64.StdEncoding.EncodeToString(c.B)
			}
		}
		if err := w.Write(rec); err != nil {
			return err
		}
	}
	w.Flush()
	return w.Error()
}
