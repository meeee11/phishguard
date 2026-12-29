package campaign

import (
	"archive/zip"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"phishguard/internal/doctime"
	"phishguard/internal/payload/model"
	"phishguard/internal/store"
)

func TestArchiveCampaignRedactsV4PackagingAndRecipePasswords(t *testing.T) {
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
	camp, err := st.CreateCampaign(ctx, store.Campaign{
		Name: "arch-v4-redact", SMTPAccountID: acc.ID, EmailTemplateID: tpl.ID, Status: string(store.StatusCompleted),
	})
	if err != nil {
		t.Fatal(err)
	}
	const secretZipPW = "SuperSecretZipPW-99182"
	if err := st.IssuePayload(ctx, model.IssuedPayload{
		PayloadID:             "0123456789abcdef0123456789abcdef",
		CampaignID:            camp.ID,
		Source:                "campaign",
		KeyID:                 "k1",
		Status:                "active",
		ArtifactPassword:      secretZipPW,
		PackagingSnapshotJSON: `{"schema_version":4,"delivery":{"container":{"type":"zip","encryption":"aes256","password_mode":"fixed","password":"` + secretZipPW + `"}}}`,
		RecipeSnapshotJSON:    `{"delivery":{"container":{"password":"` + secretZipPW + `"}}}`,
	}, nil); err != nil {
		t.Fatalf("IssuePayload: %v", err)
	}

	if _, err := svc.ArchiveCampaign(ctx, camp.ID, "tester"); err != nil {
		t.Fatalf("ArchiveCampaign: %v", err)
	}
	archMeta, err := st.GetCampaignArchive(ctx, camp.ID)
	if err != nil {
		t.Fatal(err)
	}
	zr, err := zip.OpenReader(filepath.Join(archiveDir, archMeta.File))
	if err != nil {
		t.Fatalf("open archive zip: %v", err)
	}
	defer zr.Close()

	checkedIssued := false
	for _, f := range zr.File {
		if !strings.HasSuffix(f.Name, "issued_payloads.ndjson") && !strings.HasSuffix(f.Name, "issued_payloads.csv") {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		raw, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			t.Fatal(err)
		}
		checkedIssued = true
		if strings.Contains(string(raw), secretZipPW) {
			t.Fatalf("archive %s leaked plaintext password: %s", f.Name, string(raw))
		}
		if !strings.Contains(string(raw), "[REDACTED]") {
			t.Fatalf("expected [REDACTED] marker in archived %s: %s", f.Name, string(raw))
		}
	}
	if !checkedIssued {
		t.Fatal("issued_payloads.ndjson not found in archive zip")
	}
}

func TestCompleteCampaignSendJobStaleScheduleVersionGuard(t *testing.T) {
	ctx := context.Background()
	svc, st := openAuditRound2CampaignEnv(t)

	camp, err := st.CreateCampaign(ctx, store.Campaign{Name: "stale-ver", Status: string(store.StatusRunning), ScheduleVersion: 1})
	if err != nil {
		t.Fatal(err)
	}
	job, err := st.CreateCampaignSendJob(ctx, store.CampaignSendJob{
		CampaignID: camp.ID, Kind: string(store.JobImmediate), BatchNo: 1, BatchSize: 10,
		RunAt: doctime.Now(), Status: string(store.JobRunning), ScheduleVersion: 1,
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Completing a job that was already transitioned out of running returns completed=false.
	if err := st.FailCampaignSendJob(ctx, job.ID, "reconfigured"); err != nil {
		t.Fatal(err)
	}
	completed, err := st.CompleteCampaignSendJob(ctx, job.ID, 1, 0)
	if err != nil {
		t.Fatalf("CompleteCampaignSendJob: %v", err)
	}
	if completed {
		t.Fatal("expected cancelled job completion to return completed=false")
	}

	// 2. RunSendJob on a stale ScheduleVersion job must NOT complete or arm follow-up jobs.
	if _, err := st.BumpCampaignScheduleVersion(ctx, camp.ID); err != nil {
		t.Fatal(err)
	}
	staleJob, err := st.CreateCampaignSendJob(ctx, store.CampaignSendJob{
		CampaignID: camp.ID, Kind: string(store.JobInterval), BatchNo: 1, BatchSize: 10,
		RunAt: doctime.Now(), Status: string(store.JobRunning), ScheduleVersion: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	svc.RunSendJob(ctx, staleJob.ID)
	armed, err := st.CountCampaignSendJobs(ctx, camp.ID)
	if err != nil {
		t.Fatal(err)
	}
	if armed != 0 {
		t.Fatalf("expected 0 armed follow-up jobs after stale ScheduleVersion RunSendJob, got %d", armed)
	}
}

func TestCleanupExtractedEvidencePreservesReferencedCASOnCancelledContext(t *testing.T) {
	ctx := context.Background()
	svc, st := openAuditRound2CampaignEnv(t)
	evDir := t.TempDir()
	svc.SetArchiveDirs(t.TempDir(), evDir)

	sha := strings.Repeat("b", 64)
	rel := "blobs/bb/bb/" + sha
	fullPath := filepath.Join(evDir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(fullPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fullPath, []byte("live-cas-evidence"), 0o600); err != nil {
		t.Fatal(err)
	}
	now := doctime.Now()
	if err := st.InsertEvidenceBlobAndLink(ctx, model.EvidenceBlob{
		SHA256: sha, RelPath: rel, SizeBytes: 17, MimeType: "image/png", CreatedAt: now,
	}, model.EvidenceLink{
		ID: "ev-live-1", PayloadID: "p-live", HostID: "h-live", Category: "screenshots",
		Name: "shot.png", BlobSHA256: sha, ReceivedAt: now, CreatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}

	cancelledCtx, cancel := context.WithCancel(ctx)
	cancel()
	svc.cleanupExtractedEvidence(cancelledCtx, []string{fullPath}, nil)

	if _, err := os.Stat(fullPath); err != nil {
		t.Fatalf("live referenced CAS blob was erroneously deleted on cancelled ctx: %v", err)
	}
}
