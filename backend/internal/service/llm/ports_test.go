package llm

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestAnthropicMarshalChatDefaultMaxTokensAndSystem(t *testing.T) {
	p := NewAnthropic(Config{APIKey: "test-key", Model: "claude-sonnet-4-20250514"})
	raw, err := p.marshalChat(ChatRequest{
		Messages: []ChatMessage{
			{Role: "system", Content: "You are a landing page engineer."},
			{Role: "user", Content: "Generate HTML."},
		},
	}, false)
	if err != nil {
		t.Fatalf("marshalChat failed: %v", err)
	}
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatalf("unmarshal payload: %v", err)
	}
	if got := int(payload["max_tokens"].(float64)); got != 4096 {
		t.Fatalf("default max_tokens = %d, want 4096", got)
	}
	if payload["system"] != "You are a landing page engineer." {
		t.Fatalf("unexpected system field: %v", payload["system"])
	}

	rawCustom, err := p.marshalChat(ChatRequest{
		MaxTokens: 8192,
		Messages:  []ChatMessage{{Role: "user", Content: "Hi"}},
	}, true)
	if err != nil {
		t.Fatalf("marshalChat custom failed: %v", err)
	}
	var customPayload map[string]any
	_ = json.Unmarshal(rawCustom, &customPayload)
	if got := int(customPayload["max_tokens"].(float64)); got != 8192 {
		t.Fatalf("custom max_tokens = %d, want 8192", got)
	}
	if customPayload["stream"] != true {
		t.Fatalf("expected stream=true, got %v", customPayload["stream"])
	}
}

func TestOpenAIToolCallingRoundTrip(t *testing.T) {
	var captured map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&captured)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"choices": [{
				"finish_reason": "tool_calls",
				"message": {
					"role": "assistant",
					"content": "",
					"tool_calls": [{
						"id": "call_abc",
						"type": "function",
						"function": {"name": "templates_list", "arguments": "{\"q\":\"VPN\"}"}
					}]
				}
			}]
		}`))
	}))
	defer srv.Close()

	p := NewOpenAI(Config{APIBase: srv.URL, APIKey: "sk-test", Model: "gpt-4o-mini", HTTPClient: srv.Client()})
	resp, err := p.ChatCompletion(context.Background(), ChatRequest{
		Messages: []ChatMessage{
			{Role: "user", Content: "列出 VPN 模板"},
		},
		Tools: []ToolDefinition{{
			Name:        "templates_list",
			Description: "List email templates",
			Parameters:  map[string]any{"type": "object", "properties": map[string]any{"q": map[string]any{"type": "string"}}},
		}},
	})
	if err != nil {
		t.Fatalf("ChatCompletion error: %v", err)
	}
	if len(resp.ToolCalls) != 1 || resp.ToolCalls[0].Name != "templates_list" || resp.ToolCalls[0].ID != "call_abc" {
		t.Fatalf("unexpected tool calls: %+v", resp.ToolCalls)
	}
	if resp.ToolCalls[0].Arguments != `{"q":"VPN"}` {
		t.Fatalf("unexpected arguments: %s", resp.ToolCalls[0].Arguments)
	}
	if captured["tool_choice"] != "auto" {
		t.Fatalf("expected tool_choice=auto, got %v", captured["tool_choice"])
	}
}

func TestAnthropicToolCallingRoundTrip(t *testing.T) {
	var captured map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&captured)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"model": "claude-sonnet-4-20250514",
			"stop_reason": "tool_use",
			"content": [
				{"type": "text", "text": "先查询模板列表。"},
				{"type": "tool_use", "id": "toolu_1", "name": "templates_list", "input": {"q": "VPN"}}
			]
		}`))
	}))
	defer srv.Close()

	p := NewAnthropic(Config{APIBase: srv.URL, APIKey: "ant-key", Model: "claude-sonnet-4-20250514", HTTPClient: srv.Client()})
	resp, err := p.ChatCompletion(context.Background(), ChatRequest{
		Messages: []ChatMessage{
			{Role: "user", Content: "查模板"},
			{Role: "assistant", Content: "", ToolCalls: []ToolCall{{ID: "toolu_0", Name: "drill_overview", Arguments: "{}"}}},
			{Role: "tool", ToolCallID: "toolu_0", Content: `{"ok":true}`},
			{Role: "tool", ToolCallID: "toolu_0b", Content: `{"ok":true}`},
		},
		Tools: []ToolDefinition{{
			Name:        "templates_list",
			Description: "List email templates",
			Parameters:  map[string]any{"type": "object", "properties": map[string]any{}},
		}},
	})
	if err != nil {
		t.Fatalf("ChatCompletion error: %v", err)
	}
	if resp.Content != "先查询模板列表。" || len(resp.ToolCalls) != 1 || resp.ToolCalls[0].ID != "toolu_1" {
		t.Fatalf("unexpected anthropic response: %+v", resp)
	}
	// Consecutive tool results must be coalesced into a single user message
	msgs := captured["messages"].([]any)
	if len(msgs) != 3 {
		t.Fatalf("expected 3 messages (user, assistant, coalesced user tool_results), got %d", len(msgs))
	}
}
