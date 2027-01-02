package llm

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"phishguard/internal/api/shared"
	mcpsvc "phishguard/internal/mcp"
	llmsvc "phishguard/internal/service/llm"
	"phishguard/internal/store"
	"phishguard/pkg/apperr"
)

type stubLLMProvider struct {
	calls []llmsvc.ChatRequest
	fn    func(idx int, req llmsvc.ChatRequest) (*llmsvc.ChatResponse, error)
}

func (p *stubLLMProvider) ChatCompletion(_ context.Context, req llmsvc.ChatRequest) (*llmsvc.ChatResponse, error) {
	idx := len(p.calls)
	p.calls = append(p.calls, req)
	return p.fn(idx, req)
}
func (p *stubLLMProvider) ChatCompletionStream(context.Context, llmsvc.ChatRequest) (<-chan llmsvc.StreamChunk, error) {
	return nil, errors.New("unused")
}
func (p *stubLLMProvider) TestConnection(context.Context) error { return nil }
func (p *stubLLMProvider) Models(context.Context) ([]string, error) {
	return nil, nil
}

type stubCopilotBridge struct {
	specs     []mcpsvc.CopilotToolSpec
	executed  []string
	execFn    func(tool string, raw json.RawMessage) mcpsvc.CopilotExecResult
	classify  func(tool string, raw json.RawMessage) (mcpsvc.CopilotToolPolicy, string, map[string]any, string)
}

func (b *stubCopilotBridge) CopilotTools() []mcpsvc.CopilotToolSpec { return b.specs }
func (b *stubCopilotBridge) ValidateAndClassifyCopilotTool(_ context.Context, tool string, raw json.RawMessage) (mcpsvc.CopilotToolPolicy, string, map[string]any, string) {
	return b.classify(tool, raw)
}
func (b *stubCopilotBridge) ExecuteCopilotTool(_ context.Context, _ *http.Request, _ store.User, tool string, raw json.RawMessage, _ mcpsvc.CopilotToolPolicy) mcpsvc.CopilotExecResult {
	b.executed = append(b.executed, tool)
	return b.execFn(tool, raw)
}

func parseSSEEvents(t *testing.T, body string) []map[string]any {
	t.Helper()
	var events []map[string]any
	sc := bufio.NewScanner(strings.NewReader(body))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "[DONE]" || payload == "" {
			continue
		}
		var evt map[string]any
		if err := json.Unmarshal([]byte(payload), &evt); err != nil {
			t.Fatalf("invalid sse json %q: %v", payload, err)
		}
		events = append(events, evt)
	}
	return events
}

func newTestCopilotHandler(prov llmsvc.Provider, bridge CopilotBridge) (*Handler, *[]string) {
	var audited []string
	h := New(nil, nil, func(_ *http.Request, action, resourceType, resourceID, _ string) {
		audited = append(audited, action+":"+resourceType+":"+resourceID)
	})
	h.SetCopilotBridge(bridge)
	h.resolveProviderFn = func(_ context.Context, _, _ string) (llmsvc.Provider, store.LLMConfig, *apperr.AppError) {
		return prov, store.LLMConfig{Model: "test-model"}, nil
	}
	return h, &audited
}

func TestCopilotReadAutoThenPendingApprovalAndExecute(t *testing.T) {
	prov := &stubLLMProvider{
		fn: func(idx int, req llmsvc.ChatRequest) (*llmsvc.ChatResponse, error) {
			if idx == 0 {
				return &llmsvc.ChatResponse{
					ToolCalls: []llmsvc.ToolCall{{
						ID:        "call_read_1",
						Name:      "drill_overview",
						Arguments: `{}`,
					}},
				}, nil
			}
			// Round 2: after seeing overview result, propose creating a template.
			return &llmsvc.ChatResponse{
				Content: "已查看平台概况，请确认创建邮件模板：",
				ToolCalls: []llmsvc.ToolCall{{
					ID:        "call_write_1",
					Name:      "templates_create",
					Arguments: `{"name":"VPN Upgrade","subject":"VPN Maintenance","html_body":"<p>Hi</p>"}`,
				}},
			}, nil
		},
	}

	bridge := &stubCopilotBridge{
		specs: []mcpsvc.CopilotToolSpec{
			{Name: "drill_overview", Policy: mcpsvc.CopilotPolicyAuto, Parameters: map[string]any{"type": "object"}},
			{Name: "templates_create", Policy: mcpsvc.CopilotPolicyConfirm, Parameters: map[string]any{"type": "object"}},
		},
		classify: func(tool string, raw json.RawMessage) (mcpsvc.CopilotToolPolicy, string, map[string]any, string) {
			var m map[string]any
			_ = json.Unmarshal(raw, &m)
			if tool == "drill_overview" {
				return mcpsvc.CopilotPolicyAuto, "", m, ""
			}
			return mcpsvc.CopilotPolicyConfirm, "", map[string]any{"body": m}, ""
		},
		execFn: func(tool string, _ json.RawMessage) mcpsvc.CopilotExecResult {
			if tool == "drill_overview" {
				return mcpsvc.CopilotExecResult{Text: `{"assets":{"templates":{"total":0}}}`}
			}
			return mcpsvc.CopilotExecResult{
				Text:     `{"id":"tpl-42","name":"VPN Upgrade"}`,
				Resource: &mcpsvc.CopilotResourceLink{Kind: "template", ID: "tpl-42", Name: "VPN Upgrade", Route: "/templates"},
			}
		},
	}

	h, audited := newTestCopilotHandler(prov, bridge)
	admin := store.User{ID: "u-admin", Username: "admin"}

	req := httptest.NewRequest(http.MethodPost, "/api/llm/copilot/chat", strings.NewReader(`{
		"messages":[{"role":"user","content":"新建一封 VPN 升级邮件模板"}],
		"current_path":"/templates",
		"locale":"zh-CN"
	}`))
	req = req.WithContext(shared.WithActor(req.Context(), admin))
	rec := httptest.NewRecorder()
	h.HandleCopilotChat(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("chat status = %d, body = %s", rec.Code, rec.Body.String())
	}
	events := parseSSEEvents(t, rec.Body.String())

	var pendingActionID string
	var sawAutoResult bool
	for _, ev := range events {
		if ev["type"] == "tool_result" && ev["tool"] == "drill_overview" && ev["ok"] == true {
			sawAutoResult = true
		}
		if ev["type"] == "pending_action" && ev["tool"] == "templates_create" {
			pendingActionID, _ = ev["action_id"].(string)
		}
	}
	if !sawAutoResult {
		t.Fatalf("expected drill_overview auto execution result, events=%v", events)
	}
	if pendingActionID == "" {
		t.Fatalf("expected pending_action for templates_create, events=%v", events)
	}
	// Mutation must NOT have run yet!
	if len(bridge.executed) != 1 || bridge.executed[0] != "drill_overview" {
		t.Fatalf("unexpected executed tools before approval: %v", bridge.executed)
	}

	// Wrong user must be forbidden and must NOT consume the pending action.
	otherUser := store.User{ID: "u-other", Username: "other"}
	badExec := httptest.NewRequest(http.MethodPost, "/api/llm/copilot/execute", strings.NewReader(`{"action_id":"`+pendingActionID+`","decision":"approve"}`))
	badExec = badExec.WithContext(shared.WithActor(badExec.Context(), otherUser))
	badRec := httptest.NewRecorder()
	h.HandleCopilotExecute(badRec, badExec)
	if badRec.Code != http.StatusForbidden {
		t.Fatalf("wrong user execute status = %d, want 403", badRec.Code)
	}

	// Correct admin approves.
	okExec := httptest.NewRequest(http.MethodPost, "/api/llm/copilot/execute", strings.NewReader(`{"action_id":"`+pendingActionID+`","decision":"approve"}`))
	okExec = okExec.WithContext(shared.WithActor(okExec.Context(), admin))
	okRec := httptest.NewRecorder()
	h.HandleCopilotExecute(okRec, okExec)
	if okRec.Code != http.StatusOK {
		t.Fatalf("approve execute status = %d, body = %s", okRec.Code, okRec.Body.String())
	}
	var execResp CopilotExecuteResponse
	if err := json.Unmarshal(okRec.Body.Bytes(), &execResp); err != nil {
		t.Fatalf("unmarshal execute response: %v", err)
	}
	if !execResp.OK || execResp.Tool != "templates_create" || execResp.Resource == nil || execResp.Resource.Route != "/templates" {
		t.Fatalf("unexpected execute response: %+v", execResp)
	}
	if len(*audited) == 0 || !strings.HasPrefix((*audited)[0], "copilot_action_executed:templates_create:tpl-42") {
		t.Fatalf("expected audit log, got %v", *audited)
	}

	// Replaying the same action_id must return 404 (single-use).
	replayReq := httptest.NewRequest(http.MethodPost, "/api/llm/copilot/execute", strings.NewReader(`{"action_id":"`+pendingActionID+`","decision":"approve"}`))
	replayReq = replayReq.WithContext(shared.WithActor(replayReq.Context(), admin))
	replayRec := httptest.NewRecorder()
	h.HandleCopilotExecute(replayRec, replayReq)
	if replayRec.Code != http.StatusNotFound {
		t.Fatalf("replay status = %d, want 404", replayRec.Code)
	}
}

func TestCopilotBlockedHighRiskToolAndFallbackOnToolsUnsupported(t *testing.T) {
	// 1. Blocked high-risk tool test.
	prov := &stubLLMProvider{
		fn: func(idx int, _ llmsvc.ChatRequest) (*llmsvc.ChatResponse, error) {
			if idx == 0 {
				return &llmsvc.ChatResponse{
					ToolCalls: []llmsvc.ToolCall{{ID: "call_send", Name: "campaigns_start", Arguments: `{"campaign_id":"c-1"}`}},
				}, nil
			}
			return &llmsvc.ChatResponse{Content: "高危操作已拦截，请前往演练活动页面手动启动。"}, nil
		},
	}
	bridge := &stubCopilotBridge{
		specs: []mcpsvc.CopilotToolSpec{{Name: "drill_overview", Policy: mcpsvc.CopilotPolicyAuto, Parameters: map[string]any{"type": "object"}}},
		classify: func(_ string, _ json.RawMessage) (mcpsvc.CopilotToolPolicy, string, map[string]any, string) {
			return mcpsvc.CopilotPolicyBlocked, "Starting campaigns is blocked in Copilot.", nil, ""
		},
		execFn: func(string, json.RawMessage) mcpsvc.CopilotExecResult {
			t.Fatal("blocked tool must never execute")
			return mcpsvc.CopilotExecResult{}
		},
	}
	h, _ := newTestCopilotHandler(prov, bridge)
	req := httptest.NewRequest(http.MethodPost, "/api/llm/copilot/chat", strings.NewReader(`{"messages":[{"role":"user","content":"立刻启动演练 c-1"}]}`))
	req = req.WithContext(shared.WithActor(req.Context(), store.User{ID: "u1", Username: "admin"}))
	rec := httptest.NewRecorder()
	h.HandleCopilotChat(rec, req)
	events := parseSSEEvents(t, rec.Body.String())
	sawBlocked := false
	for _, ev := range events {
		if ev["type"] == "blocked_action" && ev["tool"] == "campaigns_start" {
			sawBlocked = true
		}
	}
	if !sawBlocked {
		t.Fatalf("expected blocked_action event, got %v", events)
	}

	// 2. Fallback when LLM rejects `tools`.
	fbProv := &stubLLMProvider{
		fn: func(_ int, creq llmsvc.ChatRequest) (*llmsvc.ChatResponse, error) {
			if len(creq.Tools) > 0 {
				return nil, errors.New("LLM API returned status 400: model does not support tools")
			}
			return &llmsvc.ChatResponse{Content: "降级为普通对话模式回答。"}, nil
		},
	}
	h2, _ := newTestCopilotHandler(fbProv, bridge)
	req2 := httptest.NewRequest(http.MethodPost, "/api/llm/copilot/chat", strings.NewReader(`{"messages":[{"role":"user","content":"你好"}]}`))
	req2 = req2.WithContext(shared.WithActor(req2.Context(), store.User{ID: "u1", Username: "admin"}))
	rec2 := httptest.NewRecorder()
	h2.HandleCopilotChat(rec2, req2)
	events2 := parseSSEEvents(t, rec2.Body.String())
	sawNotice, sawAssistant := false, false
	for _, ev := range events2 {
		if ev["type"] == "notice" && ev["code"] == "tools_unsupported" {
			sawNotice = true
		}
		if ev["type"] == "assistant" && ev["content"] == "降级为普通对话模式回答。" {
			sawAssistant = true
		}
	}
	if !sawNotice || !sawAssistant {
		t.Fatalf("expected fallback notice + assistant reply, got %v", events2)
	}
}
