package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"phishguard/internal/doctime"
	domainmcp "phishguard/internal/domain/mcp"
	"phishguard/internal/secret"
	"phishguard/internal/store"
)

// R3-05: detectDuplicateFoldedKey must catch Unicode SimpleFold collisions (matching encoding/json).
func TestDetectDuplicateFoldedKeyCatchesUnicodeSimpleFold(t *testing.T) {
	// U+017F (Latin Small Letter Long S) folds to 's'/'S' under unicode.SimpleFold.
	body := map[string]any{
		"scheduled_at":      "",
		"\u017fcheduled_at": "2026-12-31T00:00:00Z",
	}
	if bad, found := detectDuplicateFoldedKey(body); !found || bad == "" {
		t.Fatalf("expected Unicode SimpleFold duplicate key to be rejected, got (%q, %v)", bad, found)
	}
	if v, ok := bodyFieldFold(body, "scheduled_at"); !ok || v != "2026-12-31T00:00:00Z" {
		t.Fatalf("bodyFieldFold did not pick last UTF-8 folded key: (%v, %v)", v, ok)
	}
}

func TestIdempotencyOverflowBlocksDuplicateReplay(t *testing.T) {
	reg := newIdemRegistry()
	key := "cmd-overflow-1"
	fp := idemFingerprint("audience_prepare_roster", Args{"roster_name": "Q4"})

	if _, status := reg.begin(key, fp); status != idemProceed {
		t.Fatalf("initial begin status = %v, want idemProceed", status)
	}
	oversized := callToolResult{Content: []textContent{{Type: "text", Text: strings.Repeat("x", idemMaxResultBytes+1024)}}}
	reg.finish(key, fp, oversized)

	// Retrying with the same command_id + fingerprint must return idemOverflowed (never idemProceed).
	if _, status := reg.begin(key, fp); status != idemOverflowed {
		t.Fatalf("retry begin status = %v, want idemOverflowed", status)
	}
	// Retrying with a different fingerprint must still report idemConflict.
	otherFP := idemFingerprint("audience_prepare_roster", Args{"roster_name": "Q1"})
	if _, status := reg.begin(key, otherFP); status != idemConflict {
		t.Fatalf("conflict begin status = %v, want idemConflict", status)
	}
}

func TestMaskSensitiveToolResultMasksDirectSubmissionAndFlowTools(t *testing.T) {
	for _, tc := range []struct {
		tool string
		body map[string]any
	}{
		{
			tool: "campaigns_form_submissions",
			body: map[string]any{
				"submissions": []any{
					map[string]any{
						"fields": map[string]any{"email": "alice@corp.test", "password": "MySecretPassword123"},
					},
				},
			},
		},
		{
			tool: "persons_submissions",
			body: map[string]any{
				"data": []any{
					map[string]any{
						"fields": map[string]any{"username": "alice", "otp_code": "884422"},
					},
				},
			},
		},
		{
			tool: "flow_status",
			body: map[string]any{
				"variables": map[string]any{"email": "alice@corp.test", "passcode": "TopSecretPin"},
			},
		},
		{
			tool: "campaigns_target_events",
			body: map[string]any{
				"data": []any{
					map[string]any{
						"event_type":    "form_submitted",
						"metadata_json": `{"email":"alice@corp.test","password":"MySecretPassword123","fields":{"otp_code":"884422"}}`,
					},
				},
			},
		},
		{
			tool: "flow_journey",
			body: map[string]any{
				"data": []any{
					map[string]any{
						"event_type": "form_submitted",
						"metadata":   `{"email":"alice@corp.test","passcode":"TopSecretPin"}`,
					},
				},
			},
		},
		{
			tool: "sites_timeline",
			body: map[string]any{
				"data": []any{
					map[string]any{
						"event_type":    "form_submitted",
						"metadata_json": `{"email":"alice@corp.test","password":"MySecretPassword123"}`,
					},
				},
			},
		},
	} {
		t.Run(tc.tool, func(t *testing.T) {
			raw, err := json.Marshal(tc.body)
			if err != nil {
				t.Fatal(err)
			}
			masked := maskSensitiveToolResult(tc.tool, callToolResult{
				Content:           []textContent{{Type: "text", Text: string(raw)}},
				StructuredContent: tc.body,
			})
			text := masked.Content[0].Text
			for _, secret := range []string{"MySecretPassword123", "884422", "TopSecretPin"} {
				if strings.Contains(text, secret) {
					t.Fatalf("tool %s leaked plaintext secret %q in %s", tc.tool, secret, text)
				}
			}
			if tc.tool != "persons_submissions" && !strings.Contains(text, "alice@corp.test") {
				t.Fatalf("tool %s unexpectedly redacted non-sensitive email: %s", tc.tool, text)
			}
		})
	}
}

func TestAudiencePrepareRosterCommandIDScopedPerToken(t *testing.T) {
	var seen []string
	caller := func(_ context.Context, req Request) (int, http.Header, []byte) {
		if req.Path == "/api/persons/import" {
			seen = append(seen, req.Query.Get("command_id"))
		}
		return http.StatusOK, http.Header{}, []byte(`{"roster_id":"r1","version_id":"v1","created":1}`)
	}
	args := Args{
		"command_id":  "same-cmd-1",
		"roster_name": "Q4",
		"people":      []any{map[string]any{"email": "a@corp.test", "display_name": "A"}},
	}
	_ = runAudiencePrepareRoster(withMCPTokenID(context.Background(), "tok-A"), caller, args)
	_ = runAudiencePrepareRoster(withMCPTokenID(context.Background(), "tok-B"), caller, args)
	if len(seen) < 2 || seen[0] == "" || seen[1] == "" {
		t.Fatalf("expected derived command_ids for both tokens, got %v", seen)
	}
	if seen[0] == seen[1] {
		t.Fatalf("distinct MCP tokens collided on Step 1 command_id: %q", seen[0])
	}
}

type liveTestMCPStore struct {
	settingsJSON string
	token        domainmcp.Token
	touched      []string
	recorded     []domainmcp.ToolCallRecord
}

func (s *liveTestMCPStore) GetSystemSetting(_ context.Context, key string) (string, bool, error) {
	if key == SettingsKey && s.settingsJSON != "" {
		return s.settingsJSON, true, nil
	}
	return "", false, nil
}

func (s *liveTestMCPStore) GetMCPTokenByHash(_ context.Context, tokenHash string) (domainmcp.Token, error) {
	if s.token.TokenHash == tokenHash {
		return s.token, nil
	}
	return domainmcp.Token{}, store.ErrNotFound
}

func (s *liveTestMCPStore) TouchMCPTokenLastUsed(_ context.Context, id string, _ doctime.Instant) error {
	s.touched = append(s.touched, id)
	return nil
}

func (s *liveTestMCPStore) RecordMCPToolCall(_ context.Context, rec domainmcp.ToolCallRecord) error {
	s.recorded = append(s.recorded, rec)
	return nil
}

func TestMCPServerReadsLiveSettingsTokensAndRecordsStatsImmediately(t *testing.T) {
	rawToken := "live-token-secret-123"
	st := &liveTestMCPStore{
		settingsJSON: `{"enabled":true,"groups":["dashboard"]}`,
		token: domainmcp.Token{
			ID: "tok-live", Name: "live", TokenHash: secret.SHA256Hex(rawToken),
		},
	}
	srv := New(st, "/admin")
	srv.SetActorResolver(func(context.Context) (store.User, error) {
		return store.User{ID: "admin-1", Username: "admin"}, nil
	})
	srv.SetDispatch(func(*http.Request) (int, http.Header, []byte) {
		return http.StatusOK, http.Header{"Content-Type": []string{"application/json"}}, []byte(`{"ok":true}`)
	})

	call := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/admin/mcp", bytes.NewBufferString(body))
		req.Header.Set("Authorization", "Bearer "+rawToken)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		return rec
	}

	// 1. Call a tool and verify both token touch and tool call stat are written immediately (no flush needed).
	rec := call(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"dashboard_summary","arguments":{}}}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d: %s", rec.Code, rec.Body.String())
	}
	if len(st.touched) != 1 || st.touched[0] != "tok-live" {
		t.Fatalf("expected immediate TouchMCPTokenLastUsed, got %v", st.touched)
	}
	if len(st.recorded) != 1 || st.recorded[0].ToolName != "dashboard_summary" || !st.recorded[0].Success {
		t.Fatalf("expected immediate RecordMCPToolCall, got %+v", st.recorded)
	}

	// 2. Revoking the token in store takes effect immediately on the very next request without cache invalidation.
	st.token.RevokedAt = doctime.Now()
	rec = call(`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("revoked token must be rejected immediately (401), got %d", rec.Code)
	}

	// 3. Re-activating token and disabling MCP in settings takes effect immediately without cache invalidation.
	st.token.RevokedAt = doctime.Instant{}
	st.settingsJSON = `{"enabled":false}`
	rec = call(`{"jsonrpc":"2.0","id":3,"method":"tools/list"}`)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("disabled MCP setting must take effect immediately (404), got %d", rec.Code)
	}
}
