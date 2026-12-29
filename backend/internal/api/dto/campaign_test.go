package dto

import (
	"testing"

	"phishguard/internal/store"
)

func TestUpdateCampaignRequestApplyToPoolPrecedence(t *testing.T) {
	acct := "acct-1"
	pool := "pool-1"
	req := UpdateCampaignRequest{
		SMTPAccountID: &acct,
		SMTPPoolID:    &pool,
	}
	c := store.Campaign{SMTPAccountID: "old-acct"}
	req.ApplyTo(&c)
	if c.SMTPPoolID != "pool-1" || c.SMTPAccountID != "" {
		t.Fatalf("both pool+account non-empty: got pool=%q acct=%q, want pool=%q acct=\"\"", c.SMTPPoolID, c.SMTPAccountID, "pool-1")
	}

	// Clearing pool while setting account switches back to account cleanly.
	empty := ""
	req2 := UpdateCampaignRequest{
		SMTPAccountID: &acct,
		SMTPPoolID:    &empty,
	}
	req2.ApplyTo(&c)
	if c.SMTPAccountID != "acct-1" || c.SMTPPoolID != "" {
		t.Fatalf("switch back to account: got pool=%q acct=%q, want pool=\"\" acct=%q", c.SMTPPoolID, c.SMTPAccountID, "acct-1")
	}
}
