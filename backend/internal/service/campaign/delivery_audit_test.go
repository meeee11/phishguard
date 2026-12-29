package campaign

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"phishguard/internal/doctime"
	domaincampaign "phishguard/internal/domain/campaign"
	domainsmtp "phishguard/internal/domain/smtp"
	"phishguard/internal/service/mailer"
	"phishguard/internal/store"
)

func TestBounceClassificationIgnoresRecipientAddressSubstrings(t *testing.T) {
	// Address containing "551" with transient/non-5xx or non-bounce message must not trigger bounce.
	if isPermanentBounceRecipientErr(&mailer.RecipientError{Code: 450, ServerMsg: "Mailbox busy", Err: errors.New("RCPT TO <emp551@corp.com>失败: 450 Mailbox busy")}) {
		t.Fatal("450 error for emp551@corp.com must not be classified as permanent bounce")
	}
	// Address containing "policy" or "dmarc" with genuine 550 5.1.1 must STILL be classified as permanent bounce.
	if !isPermanentBounceRecipientErr(&mailer.RecipientError{Code: 550, ServerMsg: "5.1.1 User unknown", Err: errors.New("RCPT TO <policy@corp.com>失败: 550 5.1.1 User unknown")}) {
		t.Fatal("550 5.1.1 for policy@corp.com must be classified as permanent bounce")
	}
	// Policy rejection in server message must NOT be treated as permanent bounce.
	if isPermanentBounceRecipientErr(&mailer.RecipientError{Code: 550, ServerMsg: "5.7.1 Rejected by DMARC policy", Err: errors.New("RCPT TO <alice@corp.com>失败: 550 5.7.1 Rejected by DMARC policy")}) {
		t.Fatal("5.7.1 DMARC policy rejection must not be classified as permanent bounce")
	}
}

func TestSenderHealthAtomicReservation(t *testing.T) {
	h := NewSenderHealth()
	now := time.Now()
	m := domainsmtp.PoolMember{SMTPAccountID: "acc-1", DailyCap: 2}
	if !h.Reserve(m, now) || !h.Reserve(m, now) {
		t.Fatal("expected first two reservations to succeed")
	}
	if h.Reserve(m, now) {
		t.Fatal("third concurrent reservation must fail against DailyCap=2")
	}
	if ok, rem := h.Available(m, now); ok || rem != 0 {
		t.Fatalf("Available while saturated = (%v, %d), want (false, 0)", ok, rem)
	}
	h.ReleaseReservation("acc-1")
	if ok, rem := h.Available(m, now); !ok || rem != 1 {
		t.Fatalf("Available after release = (%v, %d), want (true, 1)", ok, rem)
	}
	h.CommitReservation("acc-1")
	if ok, rem := h.Available(m, now); !ok || rem != 1 {
		t.Fatalf("Available after commit 1 of 2 = (%v, %d), want (true, 1)", ok, rem)
	}
}

func TestStoreFixes_FailedResendPreservesSentAndClickTokensExcludeLabels(t *testing.T) {
	ctx := context.Background()
	st := openCampaignTestStore(t)

	camp, err := st.CreateCampaign(ctx, store.Campaign{Name: "AuditTest", Status: string(store.StatusRunning)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddTargets(ctx, camp.ID, []string{"alice@example.com"}); err != nil {
		t.Fatal(err)
	}
	targets, _, err := st.ListTargets(ctx, camp.ID, 0, 0)
	if err != nil || len(targets) != 1 {
		t.Fatalf("ListTargets = %v, %v", targets, err)
	}
	tid := targets[0].ID

	// 1. Mark target sent, then manual resend claims it and fails -> send_status must remain 'sent'.
	if claimed, err := st.ClaimTargetSend(ctx, tid, "job-1"); err != nil || !claimed {
		t.Fatalf("ClaimTargetSend: %v %v", claimed, err)
	}
	if rec, err := st.RecordTargetOutcome(ctx, store.CampaignTargetOutcome{
		CampaignID: camp.ID, TargetID: tid, Email: "alice@example.com",
		Action: "send", ClaimJobID: "job-1", Status: domaincampaign.SendSent, Message: "ok", EventType: "email_sent",
	}); err != nil || !rec {
		t.Fatalf("RecordTargetOutcome sent: %v %v", rec, err)
	}
	if claimed, err := st.ClaimManualResend(ctx, tid, ""); err != nil || !claimed {
		t.Fatalf("ClaimManualResend: %v %v", claimed, err)
	}
	if rec, err := st.RecordTargetOutcome(ctx, store.CampaignTargetOutcome{
		CampaignID: camp.ID, TargetID: tid, Email: "alice@example.com",
		Action: "resend", ClaimJobID: "", Status: domaincampaign.SendFailed, Message: "smtp timeout", EventType: "email_failed",
	}); err != nil || !rec {
		t.Fatalf("RecordTargetOutcome failed resend: %v %v", rec, err)
	}
	got, err := st.GetTarget(ctx, camp.ID, tid)
	if err != nil {
		t.Fatal(err)
	}
	if got.SendStatus != string(domaincampaign.SendSent) {
		t.Fatalf("failed resend overwrote previously sent target to %q, want %q", got.SendStatus, domaincampaign.SendSent)
	}

	// 2. TouchTargetClaim on non-claimed target must return ErrTargetClaimLost.
	if err := st.TouchTargetClaim(ctx, tid, "job-1"); !errors.Is(err, store.ErrTargetClaimLost) {
		t.Fatalf("TouchTargetClaim on non-claimed target = %v, want ErrTargetClaimLost", err)
	}

	// 3. GetLatestActiveClickTokens must return primary (label=='') encrypted non-expired token, not labeled email button token.
	future := doctime.New(time.Now().Add(24 * time.Hour))
	_, err = st.CreateTrackingToken(ctx, store.TrackingToken{
		CampaignID: camp.ID, TargetID: tid, TokenHash: "h-primary", TokenType: "click",
		Label: "", SecretEnc: "enc-primary", Status: "active", ExpiresAt: future,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = st.CreateTrackingToken(ctx, store.TrackingToken{
		CampaignID: camp.ID, TargetID: tid, TokenHash: "h-labeled", TokenType: "click",
		Label: "footer_cta", SecretEnc: "enc-labeled", Status: "active", ExpiresAt: future,
	})
	if err != nil {
		t.Fatal(err)
	}
	toks, err := st.GetLatestActiveClickTokens(ctx, camp.ID, []string{tid})
	if err != nil || len(toks) != 1 || toks[0].SecretEnc != "enc-primary" {
		t.Fatalf("GetLatestActiveClickTokens = %+v (%v), want single enc-primary token", toks, err)
	}
}

func TestRenderEmailContentWhitespaceLabeledNamedFormatAndPlainTextQR(t *testing.T) {
	tmpl := store.EmailTemplate{
		Subject:    "Hi {{ .DisplayName }} {{.TrackingPixel}}",
		HTMLBody:   `<a href="{{ .ClickURL }}">A</a> <a href="{{.ClickURL_btn:sso}}">B</a> {{ .QRCode }}`,
		TextBody:   "Link={{ ClickURL }} Label={{.ClickURL_btn:sso}} QR={{.QRCodeURL}} Pix={{.TrackingPixel}}",
		LinkLabels: "btn, btn",
	}
	ct := compileEmailTemplate(tmpl)
	if len(ct.linkSpecs) != 1 {
		t.Fatalf("expected deduplicated linkSpecs=1, got %d", len(ct.linkSpecs))
	}
	target := trackingTarget{
		base:         "https://phish.example",
		entryPath:    "/login",
		entryFormats: map[string]string{"default": "{entry}?s={token}", "sso": "/sso/{token}"},
	}
	rendered, err := renderEmailContent(emailRenderInput{
		campaign: store.Campaign{Name: "C", TrackPixel: 1}, tmpl: tmpl, compiled: ct,
		fromAddress: "a@corp.example", email: "u@corp.example", displayName: "Alice",
		target: target, openRaw: "OPEN1", clickRaw: "CLK1",
		labelRawFor: func(label string) string { return "LBL_" + label },
		qrRawFor:    func(_, _ string) string { return "QR1" },
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(rendered.subject, "<img") || !strings.Contains(rendered.subject, "Alice") {
		t.Fatalf("subject leaked pixel or missed spaced var: %q", rendered.subject)
	}
	if !strings.Contains(rendered.htmlBody, "https://phish.example/login?s=CLK1") || !strings.Contains(rendered.htmlBody, "https://phish.example/sso/LBL_btn") {
		t.Fatalf("htmlBody missing expanded spaced or labeled:format URL: %q", rendered.htmlBody)
	}
	if strings.Contains(rendered.textBody, "<img") || strings.Contains(rendered.textBody, "{{") || !strings.Contains(rendered.textBody, "/qr/QR1") {
		t.Fatalf("textBody invalid: %q", rendered.textBody)
	}
}
