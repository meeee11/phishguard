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
	"time"

	"phishguard/internal/doctime"
	"phishguard/internal/store"
)

// R3-07: RetryFailedTargets with 0 failed targets on a paused scheduled campaign
// must be a no-op and must never flip the campaign to running or blast pending targets.
func TestRetryFailedTargetsZeroFailedDoesNotBlastScheduledCampaign(t *testing.T) {
	ctx := context.Background()
	svc, st := openAuditRound2CampaignEnv(t)

	acc, err := st.CreateSMTPAccount(ctx, store.SMTPAccount{Name: "a1", Host: "127.0.0.1", Port: 2525, TLSMode: "none", FromAddress: "a1@test.local", Status: "active"})
	if err != nil {
		t.Fatal(err)
	}
	tpl, err := st.CreateEmailTemplate(ctx, store.EmailTemplate{Name: "tpl", Subject: "Hi", HTMLBody: "<p>Hello</p>", Status: "active"})
	if err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(4 * time.Hour).UTC()
	camp, err := st.CreateCampaign(ctx, store.Campaign{
		Name: "paused-sched", SMTPAccountID: acc.ID, EmailTemplateID: tpl.ID,
		Status: string(store.StatusPaused), ScheduledAt: doctime.New(future),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddTargets(ctx, camp.ID, []string{"u1@test.local", "u2@test.local"}); err != nil {
		t.Fatal(err)
	}

	count, job, err := svc.RetryFailedTargets(ctx, camp.ID)
	if err != nil {
		t.Fatalf("RetryFailedTargets: %v", err)
	}
	if count != 0 || job.ID != "" {
		t.Fatalf("expected no-op (count=0, job.ID=''), got count=%d job=%+v", count, job)
	}
	after, err := st.GetCampaign(ctx, camp.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Status != string(store.StatusPaused) {
		t.Fatalf("campaign status changed to %q, want paused", after.Status)
	}
	armed, err := st.CountCampaignSendJobs(ctx, camp.ID)
	if err != nil {
		t.Fatal(err)
	}
	if armed != 0 {
		t.Fatalf("expected 0 armed send jobs after 0-failed retry, got %d", armed)
	}
}

// R3-09: RestoreCampaign must reject an empty v2 archive (TableFiles: {}) without
// unarchiving the campaign or deleting the server's valid archive ZIP.
func TestRestoreCampaignRejectsEmptyV2ArchiveAndPreservesServerZip(t *testing.T) {
	ctx := context.Background()
	svc, st := openAuditRound2CampaignEnv(t)
	archiveDir := t.TempDir()
	svc.SetArchiveDirs(archiveDir, t.TempDir())

	acc, err := st.CreateSMTPAccount(ctx, store.SMTPAccount{Name: "a1", Host: "127.0.0.1", Port: 2525, TLSMode: "none", FromAddress: "a1@test.local", Status: "active"})
	if err != nil {
		t.Fatal(err)
	}
	tpl, err := st.CreateEmailTemplate(ctx, store.EmailTemplate{Name: "tpl", Subject: "Hi", HTMLBody: "<p>Hello</p>", Status: "active"})
	if err != nil {
		t.Fatal(err)
	}
	camp, err := st.CreateCampaign(ctx, store.Campaign{Name: "arch-v2", SMTPAccountID: acc.ID, EmailTemplateID: tpl.ID, Status: string(store.StatusCompleted)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddTargets(ctx, camp.ID, []string{"t1@test.local"}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ArchiveCampaign(ctx, camp.ID, "tester"); err != nil {
		t.Fatalf("ArchiveCampaign: %v", err)
	}
	archMeta, err := st.GetCampaignArchive(ctx, camp.ID)
	if err != nil {
		t.Fatal(err)
	}
	serverZipPath := filepath.Join(archiveDir, archMeta.File)

	// Craft a corrupt v2 ZIP with valid manifest.json but empty TableFiles.
	badZipPath := filepath.Join(t.TempDir(), "empty-v2.zip")
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	readme := []byte("stub")
	sum := sha256.Sum256(readme)
	fw, _ := zw.Create("README.txt")
	_, _ = fw.Write(readme)
	mBytes, _ := json.Marshal(archiveManifest{
		FormatVersion: 2,
		CampaignID:    camp.ID,
		Files:         []archiveManifestFile{{Path: "README.txt", Size: int64(len(readme)), SHA256: hex.EncodeToString(sum[:])}},
		TableFiles:    map[string]string{},
	})
	mw, _ := zw.Create("manifest.json")
	_, _ = mw.Write(mBytes)
	_ = zw.Close()
	if err := os.WriteFile(badZipPath, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := svc.RestoreCampaign(ctx, camp.ID, badZipPath); err == nil {
		t.Fatal("expected RestoreCampaign to reject empty v2 archive")
	}
	if _, err := os.Stat(serverZipPath); err != nil {
		t.Fatalf("server archive ZIP was deleted after rejected restore: %v", err)
	}
	stillArchived, err := st.GetCampaignArchive(ctx, camp.ID)
	if err != nil || !stillArchived.ArchivedAt.Valid() {
		t.Fatalf("campaign should remain archived after rejected restore: %+v err=%v", stillArchived, err)
	}
}

// R3-10: detectImportedContentType preserves real MIME types for web assets & Office docs.
func TestDetectImportedContentTypePreservesWebAndOfficeMIME(t *testing.T) {
	cases := []struct {
		name     string
		raw      []byte
		filename string
		want     string
	}{
		{"css", []byte("body { color: red; }"), "styles/main.css", "text/css"},
		{"js", []byte("console.log('hi');"), "app.js", "application/javascript"},
		{"json", []byte(`{"ok":true}`), "data.json", "application/json"},
		{"svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg"></svg>`), "logo.svg", "image/svg+xml"},
		{"woff2", []byte("wOF2\x00\x01\x00\x00"), "font.woff2", "font/woff2"},
		{"docx", []byte("PK\x03\x04\x14\x00\x00\x00"), "report.docx", "application/vnd.openxmlformats-officedocument.wordprocessingml.document"},
	}
	for _, tc := range cases {
		got := detectImportedContentType(tc.raw, tc.filename, "application/octet-stream")
		if !strings.HasPrefix(got, tc.want) {
			t.Errorf("%s: detectImportedContentType = %q, want prefix %q", tc.name, got, tc.want)
		}
	}
}

// R3-29: ArchiveCampaign and DeleteCampaign must invoke canaryClearHook.
func TestArchiveAndDeleteCampaignInvokeCanaryClearHook(t *testing.T) {
	ctx := context.Background()
	svc, st := openAuditRound2CampaignEnv(t)
	svc.SetArchiveDirs(t.TempDir(), t.TempDir())

	var cleared []string
	svc.SetCanaryClearHook(func(cid string, _ []string) {
		cleared = append(cleared, cid)
	})

	acc, _ := st.CreateSMTPAccount(ctx, store.SMTPAccount{Name: "a1", Host: "127.0.0.1", Port: 2525, TLSMode: "none", FromAddress: "a1@test.local", Status: "active"})
	tpl, _ := st.CreateEmailTemplate(ctx, store.EmailTemplate{Name: "tpl", Subject: "Hi", HTMLBody: "<p>Hello</p>", Status: "active"})
	c1, _ := st.CreateCampaign(ctx, store.Campaign{Name: "arch-canary", SMTPAccountID: acc.ID, EmailTemplateID: tpl.ID, Status: string(store.StatusCompleted)})
	c2, _ := st.CreateCampaign(ctx, store.Campaign{Name: "del-canary", SMTPAccountID: acc.ID, EmailTemplateID: tpl.ID, Status: string(store.StatusDraft)})

	if _, err := svc.ArchiveCampaign(ctx, c1.ID, "tester"); err != nil {
		t.Fatalf("ArchiveCampaign: %v", err)
	}
	if _, err := svc.DeleteCampaign(ctx, c2.ID); err != nil {
		t.Fatalf("DeleteCampaign: %v", err)
	}
	if len(cleared) != 2 || cleared[0] != c1.ID || cleared[1] != c2.ID {
		t.Fatalf("canaryClearHook calls = %v, want [%s %s]", cleared, c1.ID, c2.ID)
	}
}
