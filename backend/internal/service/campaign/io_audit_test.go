package campaign

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"phishguard/internal/doctime"
	"phishguard/internal/payload/model"
	domaincampaign "phishguard/internal/domain/campaign"
	domainsite "phishguard/internal/domain/site"
	campaignreport "phishguard/internal/service/campaign/report"
	"phishguard/internal/store"
	"phishguard/internal/store/sqlite"
	"phishguard/pkg/i18n"
)

func TestArchiveCJKEvidenceStreamingAndCallbackRestoreAfterSiteDelete(t *testing.T) {
	ctx := context.Background()
	_ = i18n.Load()
	db, err := sqlite.OpenSQLiteAndMigrate(ctx, filepath.Join(t.TempDir(), "archive-audit.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	st := sqlite.New(db)

	root := t.TempDir()
	archiveDir, evidenceDir := filepath.Join(root, "archives"), filepath.Join(root, "evidence")
	svc := New(st, nil, nil, nil)
	svc.SetArchiveDirs(archiveDir, evidenceDir)

	site, err := st.CreateSiteService(ctx, store.SiteService{Name: "Temp Site", BindAddr: "127.0.0.1", Port: 19191, Status: "stopped"})
	if err != nil {
		t.Fatal(err)
	}
	c, err := st.CreateCampaign(ctx, store.Campaign{Name: "Archive Audit", SiteServiceID: site.ID, Status: string(domaincampaign.StatusCompleted)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddTargets(ctx, c.ID, []string{"alice@example.test"}); err != nil {
		t.Fatal(err)
	}
	targets, _, _ := st.ListTargets(ctx, c.ID, 0, 0)
	const pid = "payload-cjk-1"
	if err := st.IssuePayload(ctx, model.IssuedPayload{CampaignID: c.ID, TargetID: targets[0].ID, PayloadID: pid, BuildID: "build-1", Status: model.PayloadActive}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateSiteCallbackCapture(ctx, domainsite.CallbackCapture{
		SiteServiceID: site.ID, RulePath: "/cb", Method: "GET", RequestPath: "/cb",
		CampaignID: c.ID, TargetID: targets[0].ID, TargetEmail: "alice@example.test", Attributed: true,
	}); err != nil {
		t.Fatal(err)
	}
	now := doctime.Now()
	if err := st.CreateDistributionTokens(ctx, []store.TrackingToken{{
		CampaignID: c.ID, TargetID: targets[0].ID, TokenHash: "hash-sec", TokenType: "click",
		Status: "active", SecretEnc: "v1:cipher-secret-value", CreatedAt: now, ExpiresAt: doctime.New(now.AddDate(0, 0, 1)),
	}}, false); err != nil {
		t.Fatal(err)
	}

	// Store a CJK-category screenshot in the evidence CAS.
	cjkData := []byte("cjk-screenshot-bytes")
	cjkSum := sha256.Sum256(cjkData)
	cjkSHA := hex.EncodeToString(cjkSum[:])
	cjkRel := "blobs/" + cjkSHA[:2] + "/" + cjkSHA[2:4] + "/" + cjkSHA
	cjkShot := filepath.Join(evidenceDir, filepath.FromSlash(cjkRel))
	if err := os.MkdirAll(filepath.Dir(cjkShot), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cjkShot, cjkData, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := st.InsertEvidenceBlobAndLink(ctx, model.EvidenceBlob{SHA256: cjkSHA, SizeBytes: int64(len(cjkData)), MimeType: "image/png", RelPath: cjkRel}, model.EvidenceLink{ID: "ev-cjk", PayloadID: pid, CampaignID: c.ID, Category: "截图", Name: "screen.png", BlobSHA256: cjkSHA}); err != nil {
		t.Fatal(err)
	}

	if _, err := svc.ArchiveCampaign(ctx, c.ID, "auditor"); err != nil {
		t.Fatalf("ArchiveCampaign: %v", err)
	}
	// Verify CJK screenshot was pruned after archive.
	if _, err := os.Stat(cjkShot); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected CJK screenshot to be pruned, stat err=%v", err)
	}

	zipPath, _, _, err := svc.ArchiveFilePath(ctx, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	var hasCJK, hasNDJSON, hasTokenCSV bool
	for _, f := range zr.File {
		switch f.Name {
		case "files/evidence/" + cjkRel:
			hasCJK = true
		case "tables/site_callback_captures.ndjson":
			hasNDJSON = true
		case "exports/campaign_tracking_tokens.csv":
			hasTokenCSV = true
			rc, _ := f.Open()
			raw, _ := io.ReadAll(rc)
			_ = rc.Close()
			if !bytes.HasPrefix(raw, []byte{0xEF, 0xBB, 0xBF}) {
				t.Fatalf("exports CSV missing UTF-8 BOM")
			}
			if strings.Contains(string(raw), "secret_enc") || strings.Contains(string(raw), "cipher-secret-value") {
				t.Fatalf("tracking token CSV leaked secret_enc: %s", string(raw))
			}
		case "manifest.json":
			rc, _ := f.Open()
			var m archiveManifest
			_ = json.NewDecoder(rc).Decode(&m)
			_ = rc.Close()
			if m.FormatVersion != archiveFormatVersion || len(m.TableFiles) == 0 {
				t.Fatalf("expected v%d streaming manifest, got v=%d table_files=%d", archiveFormatVersion, m.FormatVersion, len(m.TableFiles))
			}
		}
	}
	_ = zr.Close()
	if !hasCJK || !hasNDJSON || !hasTokenCSV {
		t.Fatalf("archive entries missing: cjk=%v ndjson=%v tokenCSV=%v", hasCJK, hasNDJSON, hasTokenCSV)
	}

	// Delete the site service BEFORE restoring (P1-20) AND pre-populate an identical evidence file (P2-19).
	if err := st.DeleteSiteService(ctx, site.ID); err != nil {
		t.Fatalf("DeleteSiteService: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(cjkShot), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cjkShot, []byte("cjk-screenshot-bytes"), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := svc.RestoreCampaign(ctx, c.ID, ""); err != nil {
		t.Fatalf("RestoreCampaign after site delete + existing evidence failed: %v", err)
	}
	if got, err := os.ReadFile(cjkShot); err != nil || string(got) != "cjk-screenshot-bytes" {
		t.Fatalf("restored screenshot mismatch: %q err=%v", got, err)
	}
	caps, total, err := st.ListSiteCallbackCaptures(ctx, site.ID, "", "", 1, 10)
	if err != nil || total != 1 || len(caps) != 1 {
		t.Fatalf("restored callback captures = %d (total=%d) err=%v", len(caps), total, err)
	}
}

func TestBundlePreservesPolicyAndDefaultsRequireToken(t *testing.T) {
	ctx := context.Background()
	_ = i18n.Load()
	db, err := sqlite.OpenSQLiteAndMigrate(ctx, filepath.Join(t.TempDir(), "bundle-audit.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	st := sqlite.New(db)
	svc := New(st, nil, nil, nil)

	tpl, err := st.CreateEmailTemplate(ctx, store.EmailTemplate{
		Name: "T", Type: "html", Subject: "Hi", HTMLBody: "<p>Hello</p>", Status: "active",
	})
	if err != nil {
		t.Fatal(err)
	}
	camp, err := st.CreateCampaign(ctx, store.Campaign{
		Name: "Compliance Drill", Status: string(store.StatusDraft),
		EmailTemplateID: tpl.ID, TrackPixel: 0, RedactPasswords: 1,
	})
	if err != nil {
		t.Fatal(err)
	}

	_, zipBytes, err := svc.exportCampaignBundle(ctx, camp.ID)
	if err != nil {
		t.Fatalf("ExportCampaignBundle: %v", err)
	}
	res, err := svc.importCampaignBundle(ctx, zipBytes, BundleImportOptions{CreateCampaign: true})
	if err != nil {
		t.Fatalf("ImportCampaignBundle: %v", err)
	}
	importedCamp, err := st.GetCampaign(ctx, res.CreatedCampaign.ID)
	if err != nil {
		t.Fatal(err)
	}
	if importedCamp.RedactPasswords != 1 || importedCamp.TrackPixel != 0 {
		t.Fatalf("expected RedactPasswords=1 TrackPixel=0 preserved, got redact=%d pixel=%d", importedCamp.RedactPasswords, importedCamp.TrackPixel)
	}

	// Crafted bundle omitting require_token on a page must default to 1 (P1-25).
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	writeZ := func(name, body string) {
		w, _ := zw.Create(name)
		_, _ = w.Write([]byte(body))
	}
	mRaw, _ := json.Marshal(BundleManifest{Format: BundleFormatID, FormatVersion: BundleFormatVersion, Name: "OmittedReqTok"})
	writeZ("manifest.json", string(mRaw))
	writeZ("scenario.json", `{"name":"Sc","pages":[{"path":"/login","title":"Login","page_type":"form","html_content":"<form></form>"}]}`)
	_ = zw.Close()

	res2, err := svc.importCampaignBundle(ctx, buf.Bytes(), BundleImportOptions{CreateCampaign: false})
	if err != nil {
		t.Fatalf("import omitted require_token bundle: %v", err)
	}
	pages, _, _ := st.ListScenarioPages(ctx, res2.CreatedScenario.ID)
	if len(pages) != 1 || pages[0].RequireToken != 1 {
		t.Fatalf("omitted require_token = %+v, want 1", pages)
	}
}

func TestReportManualDistributionRatesAndRedactedSecretClassification(t *testing.T) {
	ctx := context.Background()
	_ = i18n.Load()
	d := campaignreport.Data{
		Campaign: store.Campaign{ID: "c-manual", Name: "Link Drill", Status: "completed"},
		Funnel:   store.CampaignFunnel{TargetTotal: 10, Sent: 0, Opened: 0, Clicked: 6, Submitted: 4},
		Submissions: []campaignreport.Submission{
			{Email: "u1@example.test", SubmittedAt: "2026-01-02 10:00:00", Fields: map[string]string{"f1": "[REDACTED:len=10]"}},
			{Email: "u2@example.test", SubmittedAt: "2026-01-02 10:01:00", Fields: map[string]string{"mima": "hunter2"}},
		},
		LinkStats: []store.PageLinkStat{{EventType: "file_downloaded", LinkKind: "download", Label: "vpn.exe", UniqueTargets: 3, ClickCount: 4}},
	}
	res, err := campaignreport.Build(ctx, d, campaignreport.FormatHTML)
	if err != nil {
		t.Fatalf("Build HTML report: %v", err)
	}
	html := string(res.Bytes)
	// Sent == 0 falls back to TargetTotal (10): submit rate = 40% -> High Risk (not 0% / Low Risk).
	if !strings.Contains(html, "40%") || !strings.Contains(html, i18n.T(ctx, "report.verdict_high")) {
		t.Fatalf("expected 40%% rate and high-risk verdict for manual distribution campaign (Sent=0, TargetTotal=10)")
	}
	// Both [REDACTED:len=10] on arbitrary key f1 and key mima must count as secret submissions (2 / 100%).
	if !strings.Contains(html, "100%") || strings.Contains(html, i18n.T(ctx, "report.appendix_no_secret")) {
		t.Fatalf("expected 100%% secret-field classification for redacted/mima submissions")
	}
	// Link hotspots heading must render even when uncapped (P2-17).
	if !strings.Contains(html, i18n.T(ctx, "report.page_links_heading")) {
		t.Fatalf("expected link hotspots heading %q in HTML report", i18n.T(ctx, "report.page_links_heading"))
	}
}

func TestPersonReimportPreservesMembershipAndDedupesCounts(t *testing.T) {
	ctx := context.Background()
	st := openCampaignTestStore(t)
	unitID, err := st.ResolveOrgPath(ctx, "Acme/Engineering")
	if err != nil {
		t.Fatal(err)
	}
	// First import with title and tags.
	res1, err := st.ImportPersons(ctx, []store.PersonImportRow{
		{DisplayName: "Alice", Addresses: []store.PersonAddress{{Address: "alice@acme.test", IsPrimary: true}}, OrgUnitID: unitID, Title: "Lead", Tags: "vip,sec"},
		{DisplayName: "Alice Dup", Addresses: []store.PersonAddress{{Address: "alice@acme.test", IsPrimary: true}}, OrgUnitID: unitID},
	}, "", "", "", "import", "replace")
	if err != nil {
		t.Fatal(err)
	}
	if res1.Created != 1 || res1.Updated != 0 {
		t.Fatalf("in-file duplicate inflated counts: created=%d updated=%d (want 1, 0)", res1.Created, res1.Updated)
	}
	// Second import omitting title & tags into same org unit must preserve Lead & vip,sec (P2-11).
	res2, err := st.ImportPersons(ctx, []store.PersonImportRow{
		{DisplayName: "Alice", Addresses: []store.PersonAddress{{Address: "alice@acme.test", IsPrimary: true}}, OrgUnitID: unitID},
	}, "", "", "", "import", "replace")
	if err != nil {
		t.Fatal(err)
	}
	if res2.Updated != 1 {
		t.Fatalf("expected Updated=1 on second import, got %+v", res2)
	}
	mems, err := st.ListPersonMemberships(ctx, res1.PersonIDs[0], false)
	if err != nil || len(mems) != 1 {
		t.Fatalf("ListPersonMemberships: %+v err=%v", mems, err)
	}
	if mems[0].Title != "Lead" || mems[0].Tags != "sec,vip" && mems[0].Tags != "vip,sec" {
		t.Fatalf("membership title/tags wiped on re-import: title=%q tags=%q", mems[0].Title, mems[0].Tags)
	}
	// Org segment >120 chars must be rejected.
	if _, err := st.ResolveOrgPath(ctx, "Acme/"+strings.Repeat("x", 121)); err == nil {
		t.Fatal("expected ResolveOrgPath to reject >120-char segment")
	}
}
