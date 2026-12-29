package campaign

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"phishguard/internal/attachmentfile"
	domainflow "phishguard/internal/domain/flow"
	domainkit "phishguard/internal/domain/kit"
	domainsite "phishguard/internal/domain/site"
	"phishguard/internal/secret"
	"phishguard/internal/store"
	"phishguard/internal/store/sqlite"
	"phishguard/pkg/i18n"
)

func (s *Service) exportCampaignBundle(ctx context.Context, campaignID string) (string, []byte, error) {
	filename, tmpPath, _, cleanup, err := s.ExportCampaignBundleFile(ctx, campaignID)
	if err != nil {
		return "", nil, err
	}
	defer cleanup()
	raw, err := os.ReadFile(tmpPath)
	if err != nil {
		return "", nil, err
	}
	return filename, raw, nil
}

func (s *Service) importCampaignBundle(ctx context.Context, rawZip []byte, opts BundleImportOptions) (BundleImportResult, error) {
	zr, err := zip.NewReader(bytes.NewReader(rawZip), int64(len(rawZip)))
	if err != nil {
		return BundleImportResult{}, err
	}
	return s.importCampaignBundleFromZip(ctx, zr, opts)
}

func TestCampaignBundleExportImportRoundTripAndSanitization(t *testing.T) {
	_ = i18n.Load()
	ctx := context.Background()
	root := t.TempDir()
	db, err := sqlite.OpenSQLiteAndMigrate(ctx, filepath.Join(root, "bundle.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	st := sqlite.New(db)
	attDir := filepath.Join(root, "attachments")
	assetDir := filepath.Join(root, "site_assets")
	if err := os.MkdirAll(attDir, 0o700); err != nil {
		t.Fatalf("mkdir attDir: %v", err)
	}
	if err := os.MkdirAll(assetDir, 0o700); err != nil {
		t.Fatalf("mkdir assetDir: %v", err)
	}

	svc := New(st, nil, nil, nil)
	svc.SetAttachmentDir(attDir)
	svc.SetSiteAssetsDir(assetDir)

	// 1. Seed static attachment
	staticRaw := []byte("confidential-policy-guide-v1")
	staticSum := sha256.Sum256(staticRaw)
	staticStorage, _ := secret.Token(128)
	staticPath, _ := attachmentfile.StoragePath(attDir, staticStorage)
	if err := os.WriteFile(staticPath, staticRaw, 0o600); err != nil {
		t.Fatalf("write static att: %v", err)
	}
	staticAtt, err := st.CreateAttachment(ctx, store.Attachment{
		Name: "VPN_Guide.txt", ContentType: "text/plain",
		StorageName: staticStorage, SizeBytes: int64(len(staticRaw)), SHA256: hex.EncodeToString(staticSum[:]),
	})
	if err != nil {
		t.Fatalf("create static att: %v", err)
	}

	// 2. Seed email template referencing attachment
	tpl, err := st.CreateEmailTemplate(ctx, store.EmailTemplate{
		Name: "SSO Renewal Mail", Type: "html", Subject: "Action required: {{.DisplayName}}",
		HTMLBody: `<a href="{{.ClickURL}}">Verify Now</a>`, TextBody: `Verify: {{.ClickURL}}`,
		Status: "active", AttachmentIDs: []string{staticAtt.ID}, LinkLabels: "cta",
	})
	if err != nil {
		t.Fatalf("create tpl: %v", err)
	}

	// 3. Seed 2-page scenario with transition & canvas layout
	sc, err := st.CreateScenario(ctx, store.Scenario{
		Name: "SSO Login Flow", Description: "Corp SSO", AccessPolicy: string(domainflow.AccessVisitedOrCurrent),
		CompletionPath: "/done", Status: "active",
	})
	if err != nil {
		t.Fatalf("create scenario: %v", err)
	}
	p1, err := st.CreateScenarioPage(ctx, store.ScenarioPage{
		ScenarioID: sc.ID, Path: "/login", Title: "Sign In", PageType: "form",
		HTMLContent:  `<form method="post"><input name="username"><input name="password"></form>`,
		RequireToken: 1, SortOrder: 0, Status: "active",
	})
	if err != nil {
		t.Fatalf("create p1: %v", err)
	}
	p2, err := st.CreateScenarioPage(ctx, store.ScenarioPage{
		ScenarioID: sc.ID, Path: "/done", Title: "Notice", PageType: "static",
		HTMLContent: `<h1>Drill Complete</h1>`, RequireToken: 1, SortOrder: 1, Status: "active",
	})
	if err != nil {
		t.Fatalf("create p2: %v", err)
	}
	if _, err := st.CreateScenarioTransition(ctx, store.ScenarioTransition{
		ScenarioID: sc.ID, FromPageID: p1.ID, TriggerType: "form_submit", Priority: 10,
		ActionType: "navigate", ActionConfig: `{"target_page_id":"` + p2.ID + `"}`, Status: "active",
	}); err != nil {
		t.Fatalf("create transition: %v", err)
	}
	sc.EntryPageID = p1.ID
	sc.Config.CanvasLayout = map[string]domainflow.CanvasNodePos{p1.ID: {X: 100, Y: 50}, p2.ID: {X: 400, Y: 50}}
	if _, err := st.UpdateScenario(ctx, sc); err != nil {
		t.Fatalf("update scenario: %v", err)
	}

	// 4. Seed site service with static asset, favicon, callback capture rules, and ingress config that must be stripped
	site, err := st.CreateSiteService(ctx, store.SiteService{
		Name: "Corp SSO Portal", BindAddr: "0.0.0.0", Port: 18080, ServingMode: string(domainsite.ServingModeDomain),
		Scheme: string(domainsite.SchemeHTTPS), Hostnames: []string{"sso.corp-secret.invalid"},
		PublicURL: "https://sso.corp-secret.invalid", ScenarioID: sc.ID, Status: "stopped",
		Config: domainsite.Config{
			RoutePrefixes:   domainsite.RoutePrefixes{Open: "px", Click: "go"},
			CallbackCapture: domainsite.CallbackCaptureConfig{Enabled: true, Rules: []domainsite.CallbackCaptureRule{{Path: "/cb/oauth", Methods: []string{"GET"}}}},
			Ingress:         domainsite.IngressConfig{TunnelMode: domainsite.IngressModeNamedTunnel, TunnelAutoStart: true},
			EntryLink: domainsite.EntryLinkConfig{
				Enabled: true, SessionMode: domainsite.EntryLinkSessionCookie, URLParam: "state",
				Formats: map[string]string{"default": "{entry}?state={token}", "path": "/sso/{token}"},
			},
		},
	})
	if err != nil {
		t.Fatalf("create site: %v", err)
	}
	logoRaw := []byte("PNG-FAKE-LOGO-BYTES")
	logoSum := sha256.Sum256(logoRaw)
	logoStorage, _ := secret.Token(128)
	logoPath, _ := attachmentfile.StoragePath(assetDir, logoStorage)
	if err := os.WriteFile(logoPath, logoRaw, 0o600); err != nil {
		t.Fatalf("write site asset: %v", err)
	}
	if _, _, err := st.UpsertSiteAsset(ctx, store.SiteAsset{
		SiteID: site.ID, Name: "logo.png", ContentType: "image/png",
		SizeBytes: int64(len(logoRaw)), SHA256: hex.EncodeToString(logoSum[:]), StorageName: logoStorage,
	}); err != nil {
		t.Fatalf("upsert site asset: %v", err)
	}
	if err := st.SetSiteFavicon(ctx, site.ID, "logo.png"); err != nil {
		t.Fatalf("set favicon: %v", err)
	}

	// 5. Seed campaign with sensitive target + notes
	camp, err := st.CreateCampaign(ctx, store.Campaign{
		Name: "Q4 VPN Drill", Notes: "Reusable quarterly drill", Status: string(store.StatusDraft),
		EmailTemplateID: tpl.ID, SiteServiceID: site.ID, SMTPAccountID: "smtp-secret-id",
	})
	if err != nil {
		t.Fatalf("create campaign: %v", err)
	}
	if _, err := st.AddTargets(ctx, camp.ID, []string{"secret.victim@corp.local"}); err != nil {
		t.Fatalf("add target: %v", err)
	}

	// 6. Export .pgbundle
	filename, zipBytes, err := svc.exportCampaignBundle(ctx, camp.ID)
	if err != nil {
		t.Fatalf("ExportCampaignBundle: %v", err)
	}
	if !strings.HasSuffix(filename, ".pgbundle") {
		t.Fatalf("expected .pgbundle filename, got %q", filename)
	}
	// Ensure no sensitive target or hostname or SMTP ID leaked anywhere inside the archive JSON files.
	zr, err := zip.NewReader(bytes.NewReader(zipBytes), int64(len(zipBytes)))
	if err != nil {
		t.Fatalf("open exported zip: %v", err)
	}
	budget := int64(maxBundleUncompressedBytes)
	for _, f := range zr.File {
		raw, rerr := readZipFileBudget(f, maxBundleEntryBytes, &budget)
		if rerr != nil {
			t.Fatalf("read entry %s: %v", f.Name, rerr)
		}
		text := string(raw)
		for _, forbidden := range []string{"secret.victim@corp.local", "smtp-secret-id", "sso.corp-secret.invalid", "named_tunnel"} {
			if strings.Contains(text, forbidden) {
				t.Fatalf("bundle entry %s leaked sensitive string %q", f.Name, forbidden)
			}
		}
	}

	// 7. Import .pgbundle with prefix + create_campaign=true
	imported, err := svc.importCampaignBundle(ctx, zipBytes, BundleImportOptions{
		NamePrefix: "Offline Lab", CreateCampaign: true,
	})
	if err != nil {
		t.Fatalf("ImportCampaignBundle: %v", err)
	}
	if imported.CreatedCampaign == nil || imported.CreatedTemplate == nil || imported.CreatedScenario == nil || imported.CreatedSite == nil {
		t.Fatalf("expected all 4 entities created, got %+v", imported)
	}
	if !imported.ScenarioPublished || len(imported.CreatedAttachments) != 1 || imported.ImportedSiteAssets != 1 {
		t.Fatalf("unexpected import counts: %+v", imported)
	}

	// Verify imported campaign is draft, 0 targets, no SMTP, redact_passwords = 0
	newCamp, err := st.GetCampaign(ctx, imported.CreatedCampaign.ID)
	if err != nil {
		t.Fatalf("get imported campaign: %v", err)
	}
	if newCamp.Status != string(store.StatusDraft) || newCamp.RedactPasswords != 0 || newCamp.SMTPAccountID != "" {
		t.Fatalf("unexpected imported campaign defaults: %+v", newCamp)
	}
	if newCamp.EmailTemplateID != imported.CreatedTemplate.ID || newCamp.SiteServiceID != imported.CreatedSite.ID {
		t.Fatalf("imported campaign not wired to imported template/site: %+v", newCamp)
	}
	if _, totalTargets, err := st.ListTargets(ctx, newCamp.ID, 1, 10); err != nil || totalTargets != 0 {
		t.Fatalf("expected 0 imported targets, got %d (err=%v)", totalTargets, err)
	}

	// Verify imported site has stopped status, non-conflicting port != 18080, scenario bound, callback rules kept, favicon restored
	newSite, err := st.GetSiteService(ctx, imported.CreatedSite.ID)
	if err != nil {
		t.Fatalf("get imported site: %v", err)
	}
	if newSite.Status != "stopped" || newSite.Port == 18080 || newSite.ScenarioID != imported.CreatedScenario.ID {
		t.Fatalf("unexpected imported site: %+v", newSite)
	}
	if !newSite.Config.CallbackCapture.Enabled || len(newSite.Config.CallbackCapture.Rules) != 1 || newSite.FaviconAssetID == "" {
		t.Fatalf("expected callback capture and favicon restored on imported site: %+v", newSite)
	}
	if !newSite.Config.EntryLink.Enabled || newSite.Config.EntryLink.Formats["default"] != "{entry}?state={token}" ||
		newSite.Config.EntryLink.Formats["path"] != "/sso/{token}" || newSite.Config.EntryLink.SessionMode != domainsite.EntryLinkSessionCookie {
		t.Fatalf("expected entry_link formats to survive bundle round-trip: %+v", newSite.Config.EntryLink)
	}

	// Verify imported scenario transitions remapped cleanly to new page IDs
	newPages, _, err := st.ListScenarioPages(ctx, imported.CreatedScenario.ID)
	if err != nil || len(newPages) != 2 {
		t.Fatalf("expected 2 imported pages, got %d (err=%v)", len(newPages), err)
	}
	newTrans, err := st.ListAllScenarioTransitions(ctx, imported.CreatedScenario.ID)
	if err != nil || len(newTrans) != 1 {
		t.Fatalf("expected 1 imported transition, got %d (err=%v)", len(newTrans), err)
	}
	if strings.Contains(newTrans[0].ActionConfig, p2.ID) {
		t.Fatalf("expected transition target_page_id to be remapped from old %s, got %s", p2.ID, newTrans[0].ActionConfig)
	}

	// Verify tamper detection (checksum mismatch) rejects corrupt archive
	var tampered bytes.Buffer
	tw := zip.NewWriter(&tampered)
	for _, f := range zr.File {
		raw, _ := readZipFileBudget(f, maxBundleEntryBytes, nil)
		if strings.HasSuffix(f.Name, "payload.bin") {
			raw = append(raw, '!')
		}
		w, _ := tw.Create(f.Name)
		_, _ = w.Write(raw)
	}
	_ = tw.Close()
	if _, err := svc.importCampaignBundle(ctx, tampered.Bytes(), BundleImportOptions{}); err == nil {
		t.Fatal("expected tampered bundle checksum mismatch to fail")
	}

	// Verify zip-slip entry path rejected
	var badZip bytes.Buffer
	bw := zip.NewWriter(&badZip)
	mw, _ := bw.Create("manifest.json")
	mRaw, _ := json.Marshal(BundleManifest{Format: BundleFormatID, FormatVersion: BundleFormatVersion, Name: "evil"})
	_, _ = mw.Write(mRaw)
	ew, _ := bw.Create("../escape.txt")
	_, _ = ew.Write([]byte("nope"))
	_ = bw.Close()
	if _, err := svc.importCampaignBundle(ctx, badZip.Bytes(), BundleImportOptions{}); err == nil {
		t.Fatal("expected zip-slip bundle to be rejected")
	}

	// Verify duplicate manifest file_path aliasing (zip bomb vector) is rejected
	var aliasZip bytes.Buffer
	aw := zip.NewWriter(&aliasZip)
	writeAlias := func(name string, body []byte) {
		w, _ := aw.Create(name)
		_, _ = w.Write(body)
	}
	mAlias, _ := json.Marshal(BundleManifest{Format: BundleFormatID, FormatVersion: BundleFormatVersion, Name: "alias-bomb"})
	writeAlias("manifest.json", mAlias)
	payload := []byte("shared-payload")
	writeAlias("attachments/shared.bin", payload)
	idxAlias, _ := json.Marshal([]bundleAttachmentEntry{
		{Ref: "a1", Name: "f1.bin", FilePath: "attachments/shared.bin"},
		{Ref: "a2", Name: "f2.bin", FilePath: "attachments/shared.bin"},
	})
	writeAlias("attachments/index.json", idxAlias)
	_ = aw.Close()
	if _, err := svc.importCampaignBundle(ctx, aliasZip.Bytes(), BundleImportOptions{}); err == nil {
		t.Fatal("expected duplicate attachment file_path alias to be rejected")
	}

	// Verify invalid scenario page_type is rejected instead of being persisted/published
	var badTypeZip bytes.Buffer
	btw := zip.NewWriter(&badTypeZip)
	writeBT := func(name string, body []byte) {
		w, _ := btw.Create(name)
		_, _ = w.Write(body)
	}
	mBT, _ := json.Marshal(BundleManifest{Format: BundleFormatID, FormatVersion: BundleFormatVersion, Name: "bad-page-type"})
	writeBT("manifest.json", mBT)
	scBT, _ := json.Marshal(domainkit.ScenarioSnapshot{
		Name: "bad",
		Pages: []domainkit.ScenarioPageSnapshot{
			{Path: "/entry", Title: "Entry", PageType: "bogus_type"},
		},
	})
	writeBT("scenario.json", scBT)
	_ = btw.Close()
	if _, err := svc.importCampaignBundle(ctx, badTypeZip.Bytes(), BundleImportOptions{}); err == nil {
		t.Fatal("expected invalid scenario page_type in bundle to be rejected")
	}
}
