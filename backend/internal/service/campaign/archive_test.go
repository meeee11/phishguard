package campaign

import (
	"archive/zip"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"phishguard/internal/doctime"
	"crypto/sha256"
	"encoding/hex"

	"phishguard/internal/payload/model"
	domaincampaign "phishguard/internal/domain/campaign"
	"phishguard/internal/store"
	"phishguard/internal/store/sqlite"
	"phishguard/pkg/i18n"
)

func TestArchiveCampaignRoundtripAndGuards(t *testing.T) {
	ctx := context.Background()
	_ = i18n.Load()
	db, err := sqlite.OpenSQLiteAndMigrate(ctx, filepath.Join(t.TempDir(), "archive.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	st := sqlite.New(db)

	root := t.TempDir()
	archiveDir, evidenceDir := filepath.Join(root, "archives"), filepath.Join(root, "evidence")
	svc := New(st, nil, nil, nil)
	svc.SetArchiveDirs(archiveDir, evidenceDir)

	live, err := st.CreateCampaign(ctx, store.Campaign{Name: "Live", Status: string(domaincampaign.StatusRunning)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ArchiveCampaign(ctx, live.ID, "tester"); !errors.Is(err, store.ErrCampaignNotArchivable) {
		t.Fatalf("live archive err = %v, want ErrCampaignNotArchivable", err)
	}

	c, err := st.CreateCampaign(ctx, store.Campaign{Name: "Q3 演练", OrgName: "Acme", Status: string(domaincampaign.StatusCompleted)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddTargets(ctx, c.ID, []string{"victim@example.test"}); err != nil {
		t.Fatal(err)
	}
	targets, _, _ := st.ListTargets(ctx, c.ID, 0, 0)
	for _, ev := range []string{"email_opened", "link_clicked", "form_submitted"} {
		if err := st.WriteCampaignEvent(ctx, store.CampaignEvent{CampaignID: c.ID, TargetID: targets[0].ID, EventType: ev}); err != nil {
			t.Fatal(err)
		}
	}
	const payloadID = "payload-evidence-1"
	if err := st.IssuePayload(ctx, model.IssuedPayload{CampaignID: c.ID, TargetID: targets[0].ID, PayloadID: payloadID, BuildID: "build-1", Status: model.PayloadActive}, nil); err != nil {
		t.Fatal(err)
	}
	now := doctime.Now()
	if err := st.CreateDistributionTokens(ctx, []store.TrackingToken{{
		CampaignID: c.ID, TargetID: targets[0].ID, TokenHash: "hash-1", TokenType: "click",
		Status: "active", CreatedAt: now, ExpiresAt: doctime.New(now.AddDate(0, 0, 1)),
	}}, false); err != nil {
		t.Fatal(err)
	}
	evData := []byte("png-bytes")
	evSum := sha256.Sum256(evData)
	evSHA := hex.EncodeToString(evSum[:])
	evRel := "blobs/" + evSHA[:2] + "/" + evSHA[2:4] + "/" + evSHA
	evFile := filepath.Join(evidenceDir, filepath.FromSlash(evRel))
	if err := os.MkdirAll(filepath.Dir(evFile), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(evFile, evData, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := st.InsertEvidenceBlobAndLink(ctx, model.EvidenceBlob{SHA256: evSHA, SizeBytes: int64(len(evData)), MimeType: "image/png", RelPath: evRel}, model.EvidenceLink{ID: "ev-1", PayloadID: payloadID, CampaignID: c.ID, Category: "screenshots", Name: "shot.png", BlobSHA256: evSHA}); err != nil {
		t.Fatal(err)
	}

	info, err := svc.ArchiveCampaign(ctx, c.ID, "tester")
	if err != nil || !info.ArchivedAt.Valid() || info.Size <= 0 || info.Counts["campaign_events"] != 3 || info.Counts["pruned_campaign_events"] != 3 {
		t.Fatalf("archive failed: info=%+v err=%v", info, err)
	}
	zipPath, name, size, err := svc.ArchiveFilePath(ctx, c.ID)
	if err != nil || size != info.Size || !strings.HasSuffix(name, ".zip") {
		t.Fatalf("ArchiveFilePath = (%q,%q,%d,%v)", zipPath, name, size, err)
	}
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	entries := map[string]bool{}
	for _, f := range zr.File {
		entries[f.Name] = true
	}
	_ = zr.Close()
	for _, want := range []string{"manifest.json", "campaign.json", "README.txt", "exports/campaign_events.csv", "files/evidence/"+evRel} {
		if !entries[want] {
			t.Fatalf("archive missing %s", want)
		}
	}
	if _, total, _ := st.ListCampaignEvents(ctx, c.ID, 1, 100); total != 0 {
		t.Fatalf("events after prune = %d, want 0", total)
	}
	if _, err := os.Stat(evFile); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("evidence file survived prune: %v", err)
	}

	// Copy ZIP before server-copy restore, then verify upload restore & mismatch guard.
	uploadCopy := filepath.Join(t.TempDir(), "upload.zip")
	rawZip, err := os.ReadFile(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(uploadCopy, rawZip, 0o600); err != nil {
		t.Fatal(err)
	}

	other, _ := st.CreateCampaign(ctx, store.Campaign{Name: "Other", Status: string(domaincampaign.StatusCompleted)})
	if _, err := svc.ArchiveCampaign(ctx, other.ID, "tester"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.RestoreCampaign(ctx, other.ID, uploadCopy); err == nil {
		t.Fatal("expected RestoreCampaign to reject archive belonging to another campaign")
	}

	restored, err := svc.RestoreCampaign(ctx, c.ID, "")
	if err != nil || restored.ArchivedAt.Valid() {
		t.Fatalf("restore failed: archived=%v err=%v", restored.ArchivedAt.Valid(), err)
	}
	if _, total, _ := st.ListCampaignEvents(ctx, c.ID, 1, 100); total != 3 {
		t.Fatalf("events after restore = %d, want 3", total)
	}
	if got, err := os.ReadFile(evFile); err != nil || string(got) != "png-bytes" {
		t.Fatalf("evidence after restore = %q (%v)", got, err)
	}
	// Restored CAS evidence must preserve original size_bytes and mime_type rather than 0 / octet-stream.
	restoredEvs, evTotal, err := st.QueryEvidence(ctx, model.EvidenceQuery{Page: 1, PageSize: 20, CampaignID: c.ID})
	if err != nil || evTotal != 1 || len(restoredEvs) != 1 {
		t.Fatalf("QueryEvidence after restore: total=%d rows=%+v err=%v", evTotal, restoredEvs, err)
	}
	if restoredEvs[0].SizeBytes != int64(len(evData)) || restoredEvs[0].ContentType != "image/png" {
		t.Fatalf("restored evidence blob metadata lost: size=%d (want %d) ct=%q (want image/png)",
			restoredEvs[0].SizeBytes, len(evData), restoredEvs[0].ContentType)
	}
	if err := verifyArchiveFiles(&zip.Reader{}, archiveManifest{Files: []archiveManifestFile{{Path: "bomb", Size: maxArchiveEntryBytes + 1}}}); err == nil {
		t.Fatal("expected oversized archive entry rejection")
	}

	// Regression: extractEvidence must reject forged/unowned/digest-mismatched CAS blob entries.
	writeSingleZip := func(entryName string, content []byte) *zip.ReadCloser {
		t.Helper()
		zp := filepath.Join(t.TempDir(), "cas-check.zip")
		zf, zerr := os.Create(zp)
		if zerr != nil {
			t.Fatal(zerr)
		}
		zw := zip.NewWriter(zf)
		w, werr := zw.Create(entryName)
		if werr != nil {
			t.Fatal(werr)
		}
		_, _ = w.Write(content)
		_ = zw.Close()
		_ = zf.Close()
		zr, oerr := zip.OpenReader(zp)
		if oerr != nil {
			t.Fatal(oerr)
		}
		t.Cleanup(func() { _ = zr.Close() })
		return zr
	}
	casTargetDir := t.TempDir()
	casSvc := New(st, nil, nil, nil)
	casSvc.SetArchiveDirs(archiveDir, casTargetDir)
	unownedSHA := strings.Repeat("a", 64)
	unownedEntry := "files/evidence/blobs/aa/aa/" + unownedSHA
	if _, err := casSvc.extractEvidence(&writeSingleZip(unownedEntry, []byte("x")).Reader,
		archiveManifest{Files: []archiveManifestFile{{Path: unownedEntry, Size: 1}}},
		map[string]bool{payloadID: true}, map[string]bool{evSHA: true}); err == nil {
		t.Fatal("expected extractEvidence to reject unowned CAS blob")
	}
	malformedEntry := "files/evidence/blobs/not/hex/evil.png"
	if _, err := casSvc.extractEvidence(&writeSingleZip(malformedEntry, []byte("x")).Reader,
		archiveManifest{Files: []archiveManifestFile{{Path: malformedEntry, Size: 1}}},
		map[string]bool{payloadID: true}, map[string]bool{evSHA: true}); err == nil {
		t.Fatal("expected extractEvidence to reject malformed CAS blob path")
	}
	tamperedEntry := "files/evidence/" + evRel
	if _, err := casSvc.extractEvidence(&writeSingleZip(tamperedEntry, []byte("tampered!")).Reader,
		archiveManifest{Files: []archiveManifestFile{{Path: tamperedEntry, Size: 9}}},
		map[string]bool{payloadID: true}, map[string]bool{evSHA: true}); err == nil {
		t.Fatal("expected extractEvidence to reject digest-mismatched CAS blob")
	}

	// Regression: extractEvidence must reject path-traversal entries even if prefix matches an allowed payloadID.
	maliciousZip := filepath.Join(t.TempDir(), "traversal.zip")
	f, err := os.Create(maliciousZip)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	w, err := zw.Create("files/evidence/screenshots/" + payloadID + "/../../other/other/evil.png")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write([]byte("evil"))
	_ = zw.Close()
	_ = f.Close()
	mzr, err := zip.OpenReader(maliciousZip)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = mzr.Close() })
	targetDir := t.TempDir()
	evilPath := "files/evidence/screenshots/" + payloadID + "/../../other/other/evil.png"
	testSvc := New(st, nil, nil, nil)
	testSvc.SetArchiveDirs(archiveDir, targetDir)
	manifest := archiveManifest{Files: []archiveManifestFile{{Path: evilPath, Size: 4}}}
	if _, err := testSvc.extractEvidence(&mzr.Reader, manifest, map[string]bool{payloadID: true}, nil); err == nil {
		t.Fatal("expected extractEvidence to reject traversal entry outside allowed payload scope")
	}
	if _, err := os.Stat(filepath.Join(targetDir, "other", "other", "evil.png")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("traversal file was written outside allowed payload scope: %v", err)
	}
}

func TestArchivePayloadTraversalAndManifestAliasingRejected(t *testing.T) {
	ctx := context.Background()
	_ = i18n.Load()
	db, err := sqlite.OpenSQLiteAndMigrate(ctx, filepath.Join(t.TempDir(), "archive-sec.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	st := sqlite.New(db)

	root := t.TempDir()
	archiveDir, evidenceDir := filepath.Join(root, "archives"), filepath.Join(root, "evidence")
	svc := New(st, nil, nil, nil)
	svc.SetArchiveDirs(archiveDir, evidenceDir)

	// Sensitive sibling file outside evidenceDir that a traversal payload_id must NEVER read or delete.
	outsideSecret := filepath.Join(root, "outside-secret.txt")
	if err := os.WriteFile(outsideSecret, []byte("top-secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Evidence owned by another active campaign must NOT be deleted when c1 is archived.
	const sharedPayload = "shared-payload-01"
	const otherPayload = "other-payload-02"
	sharedData := []byte("keep-me")
	sharedSum := sha256.Sum256(sharedData)
	sharedSHA := hex.EncodeToString(sharedSum[:])
	sharedRel := "blobs/" + sharedSHA[:2] + "/" + sharedSHA[2:4] + "/" + sharedSHA
	sharedFile := filepath.Join(evidenceDir, filepath.FromSlash(sharedRel))
	if err := os.MkdirAll(filepath.Dir(sharedFile), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sharedFile, sharedData, 0o600); err != nil {
		t.Fatal(err)
	}

	c1, err := st.CreateCampaign(ctx, store.Campaign{Name: "C1", Status: string(domaincampaign.StatusCompleted)})
	if err != nil {
		t.Fatal(err)
	}
	c2, err := st.CreateCampaign(ctx, store.Campaign{Name: "C2", Status: string(domaincampaign.StatusRunning)})
	if err != nil {
		t.Fatal(err)
	}
	// Inject traversal payload_id and shared payload_id into payload_builds for c1, plus shared payload_id on c2.
	if err := st.IssuePayload(ctx, model.IssuedPayload{CampaignID: c1.ID, PayloadID: "../../", BuildID: "b-bad", Status: model.PayloadActive}, nil); err != nil {
		t.Fatal(err)
	}
	if err := st.IssuePayload(ctx, model.IssuedPayload{CampaignID: c1.ID, PayloadID: sharedPayload, BuildID: "b-s1", Status: model.PayloadActive}, nil); err != nil {
		t.Fatal(err)
	}
	if err := st.IssuePayload(ctx, model.IssuedPayload{CampaignID: c2.ID, PayloadID: otherPayload, BuildID: "b-s2", Status: model.PayloadActive}, nil); err != nil {
		t.Fatal(err)
	}
	if err := st.InsertEvidenceBlobAndLink(ctx, model.EvidenceBlob{SHA256: sharedSHA, SizeBytes: int64(len(sharedData)), MimeType: "image/png", RelPath: sharedRel}, model.EvidenceLink{ID: "ev-shared", PayloadID: otherPayload, CampaignID: c2.ID, Category: "screenshots", Name: "keep.png", BlobSHA256: sharedSHA}); err != nil {
		t.Fatal(err)
	}

	if _, err := svc.ArchiveCampaign(ctx, c1.ID, "tester"); err != nil {
		t.Fatalf("ArchiveCampaign c1: %v", err)
	}
	if _, err := os.Stat(outsideSecret); err != nil {
		t.Fatalf("outside secret was touched/deleted by traversal payload_id: %v", err)
	}
	if _, err := os.Stat(sharedFile); err != nil {
		t.Fatalf("shared evidence file referenced by c2 was wrongly deleted: %v", err)
	}
	zipPath, _, _, err := svc.ArchiveFilePath(ctx, c1.ID)
	if err != nil {
		t.Fatal(err)
	}
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	for _, zf := range zr.File {
		if strings.Contains(zf.Name, "outside-secret") {
			t.Fatalf("traversal payload_id exfiltrated outside file into archive: %s", zf.Name)
		}
	}

	// Duplicate manifest entries aliasing the same ZIP entry must be rejected (P1-9).
	dupManifest := archiveManifest{
		Files: []archiveManifestFile{
			{Path: "README.txt", Size: 1},
			{Path: "README.txt", Size: 1},
		},
	}
	if err := verifyArchiveFiles(&zr.Reader, dupManifest); err == nil {
		t.Fatal("expected verifyArchiveFiles to reject duplicate manifest paths")
	}
}
