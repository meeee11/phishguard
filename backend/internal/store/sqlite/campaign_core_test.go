package sqlite

import (
	"context"
	"errors"
	"testing"
	"time"

	"phishguard/internal/doctime"
	domaincampaign "phishguard/internal/domain/campaign"
	domaintracking "phishguard/internal/domain/tracking"
	"phishguard/internal/logutil"
	"phishguard/internal/store"
)

func TestCampaignDeliveryStateMachine(t *testing.T) {
	ctx, st := context.Background(), openTestStore(t)

	camp, err := st.CreateCampaign(ctx, Campaign{Name: "state machine", Status: string(domaincampaign.StatusRunning)})
	mustOK(t, err)
	n, err := st.AddTargets(ctx, camp.ID, []string{"Alice <alice@ex.test>", "bob@ex.test", "ALICE@ex.test"})
	mustOK(t, err)
	if n != 2 {
		t.Fatalf("AddTargets deduped = %d, want 2", n)
	}
	targets, total, err := st.ListTargetsFiltered(ctx, camp.ID, "alice", "pending", 1, 20)
	mustOK(t, err)
	if total != 1 || len(targets) != 1 || targets[0].Email != "alice@ex.test" {
		t.Fatalf("ListTargetsFiltered = %+v (total %d)", targets, total)
	}
	target := targets[0]

	// Claim removes target from pending pool and blocks duplicate claims.
	ok, err := st.ClaimTargetSend(ctx, target.ID, "job-1")
	mustOK(t, err)
	if !ok {
		t.Fatal("first ClaimTargetSend failed")
	}
	if ok2, err := st.ClaimTargetSend(ctx, target.ID, "job-2"); err != nil || ok2 {
		t.Fatalf("duplicate claim = %v, err=%v", ok2, err)
	}
	if pending, err := st.CountPendingTargets(ctx, camp.ID); err != nil || pending != 1 {
		t.Fatalf("CountPendingTargets after claim = %d, err=%v", pending, err)
	}

	// Wrong claim_job_id is rejected with ErrTargetClaimLost; matching claim records outcome atomically.
	_, err = st.RecordTargetOutcome(ctx, CampaignTargetOutcome{
		CampaignID: camp.ID, TargetID: target.ID, Email: target.Email,
		Action: "send", ClaimJobID: "wrong-job", Status: domaincampaign.SendSent, EventType: string(domaintracking.EventEmailSent),
	})
	if !errors.Is(err, store.ErrTargetClaimLost) {
		t.Fatalf("mismatched job outcome err = %v, want ErrTargetClaimLost", err)
	}
	recorded, err := st.RecordTargetOutcome(ctx, CampaignTargetOutcome{
		CampaignID: camp.ID, TargetID: target.ID, Email: target.Email,
		Action: "send", ClaimJobID: "job-1", Status: domaincampaign.SendSent, EventType: string(domaintracking.EventEmailSent),
	})
	mustOK(t, err)
	if !recorded {
		t.Fatal("expected RecordTargetOutcome to record")
	}
	got, err := st.GetTarget(ctx, camp.ID, target.ID)
	mustOK(t, err)
	if got.SendStatus != string(domaincampaign.SendSent) || !got.FirstSentAt.Valid() || got.ClaimJobID != "" {
		t.Fatalf("target after sent outcome = %+v", got)
	}

	// Manual resend claims a sent target and records a second delivery outcome.
	ok, err = st.ClaimManualResend(ctx, target.ID, "resend-1")
	mustOK(t, err)
	if !ok {
		t.Fatal("ClaimManualResend failed")
	}
	recorded, err = st.RecordTargetOutcome(ctx, CampaignTargetOutcome{
		CampaignID: camp.ID, TargetID: target.ID, Email: target.Email,
		Action: "resend", ClaimJobID: "resend-1", Status: domaincampaign.SendSent, EventType: string(domaintracking.EventEmailSent),
	})
	mustOK(t, err)
	if !recorded {
		t.Fatal("resend RecordTargetOutcome failed")
	}
	got, err = st.GetTarget(ctx, camp.ID, target.ID)
	mustOK(t, err)
	if got.SendStatus != string(domaincampaign.SendSent) || got.ClaimJobID != "" {
		t.Fatalf("target after resend = %+v", got)
	}

	// Claim + ReleaseTargetClaim returns a pending target back to pending; ReapAbandoned recovers stuck claims.
	allTargets, _, err := st.ListTargets(ctx, camp.ID, 0, 0)
	mustOK(t, err)
	bob := allTargets[1]
	ok, err = st.ClaimTargetSend(ctx, bob.ID, "job-rel")
	mustOK(t, err)
	if !ok {
		t.Fatal("claim bob for release failed")
	}
	mustOK(t, st.ReleaseTargetClaim(ctx, bob.ID, "job-rel"))
	if bobRel, err := st.GetTarget(ctx, camp.ID, bob.ID); err != nil || bobRel.SendStatus != string(domaincampaign.SendPending) {
		t.Fatalf("bob after release = %+v, err=%v", bobRel, err)
	}
	ok, err = st.ClaimTargetSend(ctx, bob.ID, "job-stuck")
	mustOK(t, err)
	if !ok {
		t.Fatal("claim bob failed")
	}
	// Age claim_at to test ReapAbandonedTargetClaims.
	oldAt := doctime.New(time.Now().Add(-2 * time.Hour))
	_, err = st.db.Exec(`UPDATE campaign_targets SET claim_at = ? WHERE id = ?`, oldAt, bob.ID)
	mustOK(t, err)
	reaped, err := st.ReapAbandonedTargetClaims(ctx, 30*time.Minute, store.InterruptedSendMessage)
	mustOK(t, err)
	if reaped != 1 {
		t.Fatalf("ReapAbandonedTargetClaims = %d, want 1", reaped)
	}
	bobAfter, err := st.GetTarget(ctx, camp.ID, bob.ID)
	mustOK(t, err)
	if bobAfter.SendStatus != string(domaincampaign.SendFailed) || bobAfter.SendError != store.InterruptedSendMessage {
		t.Fatalf("reaped bob = %+v", bobAfter)
	}

	// ResetFailedTargets returns failed target to pending; RemoveTargets revokes active tokens atomically.
	resetN, err := st.ResetFailedTargets(ctx, camp.ID)
	mustOK(t, err)
	if resetN != 1 {
		t.Fatalf("ResetFailedTargets = %d, want 1", resetN)
	}
	_, err = st.CreateTrackingToken(ctx, TrackingToken{
		CampaignID: camp.ID, TargetID: bob.ID, TokenHash: "hash-bob", TokenType: string(domaintracking.TokenClick),
		ExpiresAt: doctime.New(time.Now().Add(time.Hour)),
	})
	mustOK(t, err)
	removed, err := st.RemoveTargets(ctx, camp.ID, []string{bob.ID})
	mustOK(t, err)
	if removed != 1 {
		t.Fatalf("RemoveTargets = %d, want 1", removed)
	}
	tok, err := st.GetTrackingTokenByHash(ctx, "hash-bob")
	mustOK(t, err)
	if tok.Status != "revoked" {
		t.Fatalf("token status after RemoveTargets = %q, want revoked", tok.Status)
	}
}

func TestCampaignJobsLifecycleAndTerminalGuards(t *testing.T) {
	ctx, st := context.Background(), openTestStore(t)

	camp, err := st.CreateCampaign(ctx, Campaign{
		Name:                           "jobs drill",
		Status:                         string(domaincampaign.StatusScheduled),
		BatchSchedule:                  `[{"scheduled_at":"2026-06-05T12:00","batch_size":3}]`,
		SendPerEmailIntervalSeconds:    2,
		SendPerEmailIntervalMaxSeconds: 5,
	})
	mustOK(t, err)

	past := doctime.New(time.Now().Add(-time.Minute))
	future := doctime.New(time.Now().Add(time.Hour))
	j1, err := st.CreateCampaignSendJob(ctx, CampaignSendJob{CampaignID: camp.ID, Kind: string(store.JobBatchSchedule), BatchNo: 1, BatchSize: 3, ScheduleVersion: 1, RunAt: past})
	mustOK(t, err)
	j2, err := st.CreateCampaignSendJob(ctx, CampaignSendJob{CampaignID: camp.ID, Kind: string(store.JobBatchSchedule), BatchNo: 2, BatchSize: 3, ScheduleVersion: 1, RunAt: future})
	mustOK(t, err)

	due, err := st.ListDueCampaignSendJobsForCampaign(ctx, camp.ID, doctime.Now(), 10)
	mustOK(t, err)
	if len(due) != 1 || due[0].ID != j1.ID {
		t.Fatalf("due = %+v, want %s", due, j1.ID)
	}
	claimed, err := st.ClaimCampaignSendJob(ctx, j1.ID)
	mustOK(t, err)
	if !claimed {
		t.Fatal("ClaimCampaignSendJob failed")
	}
	if again, err := st.ClaimCampaignSendJob(ctx, j1.ID); err != nil || again {
		t.Fatalf("second ClaimCampaignSendJob = %v, err=%v", again, err)
	}
	mustOK(t, st.TouchCampaignSendJob(ctx, j1.ID))
	completed, err := st.CompleteCampaignSendJob(ctx, j1.ID, 2, 1)
	mustOK(t, err)
	if !completed {
		t.Fatal("CompleteCampaignSendJob did not complete running job")
	}
	done, err := st.GetCampaignSendJob(ctx, j1.ID)
	mustOK(t, err)
	if done.Status != string(store.JobSucceeded) || done.SentCount != 2 || done.FailedCount != 1 {
		t.Fatalf("completed job = %+v", done)
	}
	batches, err := st.ListSucceededBatchNumbers(ctx, camp.ID, 1)
	mustOK(t, err)
	if len(batches) != 1 || batches[0] != 1 {
		t.Fatalf("succeeded batches = %v, want [1]", batches)
	}

	// Cancel pending jobs leaves j2 cancelled and terminal (cannot be overwritten).
	mustOK(t, st.CancelPendingCampaignSendJobs(ctx, camp.ID))
	completedCancelled, err := st.CompleteCampaignSendJob(ctx, j2.ID, 5, 0)
	mustOK(t, err)
	if completedCancelled {
		t.Fatal("CompleteCampaignSendJob should return false for cancelled job")
	}
	j2After, err := st.GetCampaignSendJob(ctx, j2.ID)
	mustOK(t, err)
	if j2After.Status != string(store.JobCancelled) {
		t.Fatalf("cancelled job mutated to %q", j2After.Status)
	}
	_ = logutil.Default()

	// Terminal campaign status refuses transition back to active states with ErrCampaignTerminal.
	swapped, err := st.SetCampaignStatusIfCurrent(ctx, camp.ID, string(domaincampaign.StatusRunning), string(domaincampaign.StatusCompleted))
	mustOK(t, err)
	if swapped {
		t.Fatal("SetCampaignStatusIfCurrent matched wrong expected status")
	}
	mustOK(t, st.SetCampaignStatus(ctx, camp.ID, string(domaincampaign.StatusCompleted)))
	if err := st.SetCampaignStatus(ctx, camp.ID, string(domaincampaign.StatusRunning)); !errors.Is(err, ErrCampaignTerminal) {
		t.Fatalf("SetCampaignStatus out of completed = %v, want ErrCampaignTerminal", err)
	}
}
