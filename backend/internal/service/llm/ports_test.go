package llm

import (
	"encoding/json"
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
