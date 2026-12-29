package flow

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"phishguard/internal/api/dto"
	llmsvc "phishguard/internal/service/llm"
	"phishguard/internal/store"
	"phishguard/pkg/apperr"
)

type stubLLMProvider struct {
	reply       string
	streamParts []string
	lastReq     llmsvc.ChatRequest
}

func (s *stubLLMProvider) Models(context.Context) ([]string, error) { return []string{"stub-1"}, nil }
func (s *stubLLMProvider) TestConnection(context.Context) error     { return nil }
func (s *stubLLMProvider) ChatCompletion(_ context.Context, req llmsvc.ChatRequest) (*llmsvc.ChatResponse, error) {
	s.lastReq = req
	return &llmsvc.ChatResponse{Content: s.reply, Model: "stub-1"}, nil
}
func (s *stubLLMProvider) ChatCompletionStream(_ context.Context, req llmsvc.ChatRequest) (<-chan llmsvc.StreamChunk, error) {
	s.lastReq = req
	ch := make(chan llmsvc.StreamChunk, len(s.streamParts)+1)
	for _, p := range s.streamParts {
		ch <- llmsvc.StreamChunk{Content: p}
	}
	ch <- llmsvc.StreamChunk{FinishReason: "stop"}
	close(ch)
	return ch, nil
}

func TestGenerateScenarioAINormalizeAndImport(t *testing.T) {
	h, _ := newFlowTestHarness(t)
	stub := &stubLLMProvider{
		reply: "Here is your scenario:\n```json\n" + `{
			"name": "年度安全核验演练",
			"description": "首错提示 + 宣教复盘",
			"entry_page_path": "/verify",
			"completion_path": "/education",
			"theme_css": "body{margin:0;font-family:sans-serif}",
			"pages": [
				{
					"path": "/verify",
					"title": "员工核验",
					"page_type": "form",
					"html_content": "<!DOCTYPE html><html><head><meta charset=\"utf-8\"><title>{{.page.Title}}</title></head><body><form method=\"POST\"><input name=\"email\" value=\"{{.target.Email}}\"><div data-flow-error style=\"display:none\"></div><button type=\"submit\">提交</button></form></body></html>",
					"config_json": {},
					"transitions": [
						{"trigger_type":"form_submit","trigger_config":{},"conditions_json":{"logic":"and","rules":[{"field":"$flow.page_submit_count","op":"eq","value":"1"}]},"priority":20,"action_type":"feedback","action_config":{"message":"请重试","feedback_mode":"inline"}},
						{"trigger_type":"form_submit","trigger_config":{},"conditions_json":{},"priority":10,"action_type":"landing","action_config":{"path":"/education"}}
					]
				},
				{
					"path": "education",
					"title": "安全宣教",
					"page_type": "static",
					"require_token": 0,
					"html_content": "<!DOCTYPE html><html><head><meta charset=\"utf-8\"><title>{{.page.Title}}</title></head><body><h1>安全意识提示</h1></body></html>",
					"config_json": {},
					"transitions": []
				}
			]
		}` + "\n```",
	}
	h.SetLLMResolver(func(context.Context, string, string) (llmsvc.Provider, store.LLMConfig, *apperr.AppError) {
		return stub, store.LLMConfig{Name: "TestLLM", Model: "stub-1"}, nil
	})

	rec := doFlowReq(h.GenerateScenarioAI, http.MethodPost, "/", `{"prompt":"企业安全核验","page_count":2,"include_retry":true,"include_awareness":true}`, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GenerateScenarioAI = %d (%s)", rec.Code, rec.Body.String())
	}

	var out struct {
		Scenario     dto.ScenarioImportRequest      `json:"scenario"`
		Validation   dto.ScenarioValidationResponse `json:"validation"`
		AverageScore int                            `json:"average_score"`
		Repairs      []string                       `json:"repairs"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !out.Validation.Valid {
		t.Fatalf("expected valid generated scenario, got %+v", out.Validation)
	}
	if out.AverageScore < 95 {
		t.Fatalf("expected high average score after auto viewport repair, got %d", out.AverageScore)
	}
	if len(out.Repairs) == 0 {
		t.Fatalf("expected auto repairs (viewport + allow_retry), got none")
	}
	if !strings.Contains(string(out.Scenario.Pages[0].ConfigJSON), "allow_retry") {
		t.Fatalf("expected allow_retry auto-repair on form page config_json, got %s", out.Scenario.Pages[0].ConfigJSON)
	}
	if out.Scenario.Config == nil || len(out.Scenario.Config.CanvasLayout) != 2 {
		t.Fatalf("expected auto-computed canvas layout for 2 pages, got %+v", out.Scenario.Config)
	}

	// Generated scenario must round-trip cleanly through HandleScenarioImport!
	scBytes, _ := json.Marshal(out.Scenario)
	impRec := doFlowReq(h.HandleScenarioImport, http.MethodPost, "/", string(scBytes), nil)
	if impRec.Code != http.StatusCreated {
		t.Fatalf("HandleScenarioImport on AI scenario = %d (%s)", impRec.Code, impRec.Body.String())
	}
}

func TestGeneratePageAIStreamAndValidationQualityWarnings(t *testing.T) {
	h, _ := newFlowTestHarness(t)
	stub := &stubLLMProvider{
		streamParts: []string{"<!DOCTYPE html>", "<html><body><main>OK</main></body></html>"},
	}
	h.SetLLMResolver(func(context.Context, string, string) (llmsvc.Provider, store.LLMConfig, *apperr.AppError) {
		return stub, store.LLMConfig{Name: "TestLLM", Model: "stub-1"}, nil
	})

	rec := doFlowReq(h.GeneratePageAIStream, http.MethodPost, "/", `{"prompt":"安全核验页","mode":"generate","page_type":"form","submit_policy":"allow_retry"}`, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GeneratePageAIStream = %d (%s)", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	var assembled strings.Builder
	sawDone := false
	for _, line := range strings.Split(body, "\n") {
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data: "))
		if payload == "[DONE]" {
			sawDone = true
			continue
		}
		var chunk map[string]string
		if err := json.Unmarshal([]byte(payload), &chunk); err == nil {
			assembled.WriteString(chunk["c"])
		}
	}
	if !sawDone || assembled.String() != "<!DOCTYPE html><html><body><main>OK</main></body></html>" {
		t.Fatalf("unexpected SSE stream result: done=%v assembled=%q raw=%s", sawDone, assembled.String(), body)
	}
	if len(stub.lastReq.Messages) != 2 || stub.lastReq.Messages[0].Role != "system" || !strings.Contains(stub.lastReq.Messages[0].Content, "data-flow-error") {
		t.Fatalf("expected system prompt with data-flow-error guidance, got %+v", stub.lastReq.Messages)
	}

	// ValidateScenario surfaces page-level quality warnings without blocking Valid.
	scRec := doFlowReq(h.Create, http.MethodPost, "/", `{"name":"Quality Check"}`, nil)
	var sc store.Scenario
	_ = json.Unmarshal(scRec.Body.Bytes(), &sc)
	pRec := doFlowReq(h.Pages, http.MethodPost, "/", `{"path":"login","title":"Login","page_type":"form","html_content":"<form action=\"https://cdn.example/x\"><input type=\"text\"></form>"}`, map[string]string{"id": sc.ID})
	var p store.ScenarioPage
	_ = json.Unmarshal(pRec.Body.Bytes(), &p)
	_ = doFlowReq(h.UpdateScenario, http.MethodPut, "/", `{"entry_page_id":"`+p.ID+`"}`, map[string]string{"id": sc.ID})

	valRec := doFlowReq(h.ValidateScenario, http.MethodGet, "/", "", map[string]string{"id": sc.ID})
	if valRec.Code != http.StatusOK {
		t.Fatalf("ValidateScenario = %d (%s)", valRec.Code, valRec.Body.String())
	}
	var val dto.ScenarioValidationResponse
	_ = json.Unmarshal(valRec.Body.Bytes(), &val)
	if !val.Valid {
		t.Fatalf("quality issues should be non-blocking warnings, got %+v", val)
	}
	if !strings.Contains(valRec.Body.String(), "page_form_external_action") || !strings.Contains(valRec.Body.String(), "page_form_input_missing_name") {
		t.Fatalf("expected page quality warnings in validation response: %s", valRec.Body.String())
	}
}

func TestDesignSystemDealerStructuralVariety(t *testing.T) {
	p1 := resolveDesignSystem("auto", "policy_ack")
	p2 := resolveDesignSystem("auto", "retry_verify")
	p3 := resolveDesignSystem("auto", "multi_step_confirm")
	p4 := resolveDesignSystem("auto", "device_routing")
	seen := map[string]bool{p1.ID: true, p2.ID: true, p3.ID: true, p4.ID: true}
	if len(seen) != 4 {
		t.Fatalf("expected 4 distinct dealt themes for 4 archetypes, got %v", seen)
	}
}
