package mcp

import (
	"context"
	"encoding/json"
	"testing"
)

func TestCopilotAllowlistsExistAndRespectSafetyInvariants(t *testing.T) {
	srv := New(nil, "/manage-test")
	for _, name := range copilotAutoOrder {
		tool, ok := srv.byName[name]
		if !ok {
			t.Fatalf("copilotAutoOrder references unknown tool %q", name)
		}
		if !tool.readOnly {
			t.Errorf("copilotAutoOrder tool %q is not read-only", name)
		}
		if tool.RequiresConfirm {
			t.Errorf("copilotAutoOrder tool %q requires confirm", name)
		}
	}
	for _, name := range copilotConfirmOrder {
		tool, ok := srv.byName[name]
		if !ok {
			t.Fatalf("copilotConfirmOrder references unknown tool %q", name)
		}
		if tool.RequiresConfirm {
			t.Errorf("copilotConfirmOrder tool %q is destructive (RequiresConfirm=true)", name)
		}
		if copilotAutoSet[name] {
			t.Errorf("tool %q appears in both auto and confirm lists", name)
		}
	}
	specs := srv.CopilotTools()
	want := len(copilotAutoOrder) + len(copilotConfirmOrder)
	if len(specs) != want {
		t.Fatalf("CopilotTools() returned %d specs, want %d", len(specs), want)
	}
	for _, sp := range specs {
		if props, ok := sp.Parameters["properties"].(map[string]any); ok {
			if _, hasCmd := props["command_id"]; hasCmd {
				t.Errorf("tool %q leaked command_id into Copilot schema", sp.Name)
			}
		}
	}
}

func TestValidateAndClassifyCopilotToolPolicyTiers(t *testing.T) {
	srv := New(nil, "/manage-test")
	srv.SetCampaignStatusGetter(func(_ context.Context, id string) (string, error) {
		if id == "camp-draft" {
			return "draft", nil
		}
		return "running", nil
	})

	ctx := context.Background()

	// Tier 1: Read-only auto tool.
	pol, reason, _, valErr := srv.ValidateAndClassifyCopilotTool(ctx, "drill_overview", json.RawMessage(`{}`))
	if pol != CopilotPolicyAuto || reason != "" || valErr != "" {
		t.Fatalf("drill_overview = (%s, %q, %q), want auto", pol, reason, valErr)
	}

	// Tier 2: Safe creation with flat body arguments (auto-packed into body).
	pol, reason, parsed, valErr := srv.ValidateAndClassifyCopilotTool(
		ctx,
		"templates_create",
		json.RawMessage(`{"name":"VPN Upgrade","subject":"Action Required","html_body":"<p>Hi</p>"}`),
	)
	if pol != CopilotPolicyConfirm || reason != "" || valErr != "" {
		t.Fatalf("templates_create = (%s, %q, %q), want confirm", pol, reason, valErr)
	}
	if _, hasBody := parsed["body"]; !hasBody {
		t.Fatalf("expected flat fields packed into body, got %#v", parsed)
	}

	// Tier 2: Draft campaign target add is allowed for confirmation.
	pol, reason, _, valErr = srv.ValidateAndClassifyCopilotTool(
		ctx,
		"campaigns_targets_add",
		json.RawMessage(`{"campaign_id":"camp-draft","org_unit_id":"org-1"}`),
	)
	if pol != CopilotPolicyConfirm || reason != "" || valErr != "" {
		t.Fatalf("draft campaigns_targets_add = (%s, %q, %q), want confirm", pol, reason, valErr)
	}

	// Tier 3 dynamic block: Non-draft campaign target add is blocked.
	pol, reason, _, _ = srv.ValidateAndClassifyCopilotTool(
		ctx,
		"campaigns_targets_add",
		json.RawMessage(`{"campaign_id":"camp-running","org_unit_id":"org-1"}`),
	)
	if pol != CopilotPolicyBlocked || reason == "" {
		t.Fatalf("running campaigns_targets_add = (%s, %q), want blocked", pol, reason)
	}

	// Tier 3 dynamic block: Creating campaign with status=running is blocked.
	pol, reason, _, _ = srv.ValidateAndClassifyCopilotTool(
		ctx,
		"campaigns_create",
		json.RawMessage(`{"name":"Live","status":"running"}`),
	)
	if pol != CopilotPolicyBlocked || reason == "" {
		t.Fatalf("campaigns_create(running) = (%s, %q), want blocked", pol, reason)
	}

	// Tier 3 static blocks: sending, destructive, site lifecycle, beacon/builder.
	for _, blocked := range []string{
		"campaigns_start",
		"campaigns_test_send",
		"campaigns_delete",
		"templates_delete",
		"sites_start",
		"sites_stop",
		"smtp_accounts_test",
		"builder_build",
		"beacon_listeners_create",
	} {
		pol, reason, _, _ = srv.ValidateAndClassifyCopilotTool(ctx, blocked, json.RawMessage(`{}`))
		if pol != CopilotPolicyBlocked || reason == "" {
			t.Errorf("%s = (%s, %q), want blocked", blocked, pol, reason)
		}
	}

	// Malformed arguments on a Tier 2 tool return validationErr so the LLM can self-correct.
	pol, _, _, valErr = srv.ValidateAndClassifyCopilotTool(ctx, "campaigns_targets_add", json.RawMessage(`{}`))
	if pol != CopilotPolicyConfirm || valErr == "" {
		t.Fatalf("missing required arg = (%s, %q), want confirm + validationErr", pol, valErr)
	}
}
