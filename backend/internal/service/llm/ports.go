package llm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"fishtool/internal/logutil"
	"fishtool/pkg/safeweb"
)

const (
	APIFormatAnthropic = "anthropic"
	anthropicVersion   = "2023-06-01"
)

type ChatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}
type ChatRequest struct {
	Model       string        `json:"model"`
	Messages    []ChatMessage `json:"messages"`
	Temperature *float64      `json:"temperature,omitempty"`
	MaxTokens   int           `json:"max_tokens,omitempty"`
}
type ChatResponse struct {
	Content string `json:"content"`
	Model   string `json:"model"`
}
type StreamChunk struct {
	Content      string `json:"content"`
	FinishReason string `json:"finish_reason"`
	Err          string `json:"error,omitempty"`
}
type Provider interface {
	Models(ctx context.Context) ([]string, error)
	TestConnection(ctx context.Context) error
	ChatCompletion(ctx context.Context, req ChatRequest) (*ChatResponse, error)
	ChatCompletionStream(ctx context.Context, req ChatRequest) (<-chan StreamChunk, error)
}
type Config struct {
	Provider, APIFormat, APIBase, APIKey, Model string
	HTTPClient                                  *http.Client
	AllowPrivateEndpoints                       bool
}

func Float64Ptr(v float64) *float64 { return &v }
func New(cfg Config) (Provider, error) {
	if cfg.APIFormat == APIFormatAnthropic {
		return NewAnthropic(cfg), nil
	}
	return NewOpenAI(cfg), nil
}

type baseClient struct {
	apiBase, apiKey, model string
	client, streamClient   *http.Client
}
type apiErrorObj struct {
	Type    string `json:"type"`
	Message string `json:"message"`
}

func newBaseClient(cfg Config, defaultBase, defaultModel string) baseClient {
	if cfg.APIBase == "" {
		cfg.APIBase = defaultBase
	}
	if cfg.Model == "" {
		cfg.Model = defaultModel
	}
	client, streamClient := cfg.HTTPClient, cfg.HTTPClient
	if client == nil {
		client = safeweb.NewOutboundClient(safeweb.OutboundPolicy{
			AllowPrivate: cfg.AllowPrivateEndpoints,
			Timeout:      120 * time.Second,
		})
		streamClient = safeweb.NewOutboundClient(safeweb.OutboundPolicy{
			AllowPrivate:          cfg.AllowPrivateEndpoints,
			ResponseHeaderTimeout: 120 * time.Second,
		})
	}
	return baseClient{strings.TrimRight(cfg.APIBase, "/"), cfg.APIKey, cfg.Model, client, streamClient}
}

func joinAPIURL(base, path string) string {
	base = strings.TrimRight(base, "/")
	if path == "" {
		return base
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	if i := strings.Index(path[1:], "/"); i >= 0 && strings.HasSuffix(base, "/"+path[1:1+i]) {
		path = path[1+i:]
	}
	return base + path
}

func snippet(b []byte) string {
	if len(b) > 200 {
		b = b[:200]
	}
	return string(b)
}

func (b *baseClient) pickModel(m string) string {
	if m == "" {
		return b.model
	}
	return m
}

func (b *baseClient) doRequest(ctx context.Context, method, path string, body []byte, stream bool, setAuth func(*http.Request)) (*http.Response, error) {
	var rdr io.Reader
	if body != nil {
		rdr = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, joinAPIURL(b.apiBase, path), rdr)
	if err != nil {
		return nil, fmt.Errorf("build request: %w", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	setAuth(req)
	c := b.client
	if stream && b.streamClient != nil {
		c = b.streamClient
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request failed: %w", err)
	}
	return resp, nil
}

func (b *baseClient) doRead(ctx context.Context, method, path string, reqBody []byte, maxBytes int64, setAuth func(*http.Request), statusErr func(int, []byte) error) ([]byte, error) {
	resp, err := b.doRequest(ctx, method, path, reqBody, false, setAuth)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes))
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}
	if resp.StatusCode == http.StatusOK {
		return body, nil
	}
	if statusErr != nil {
		return nil, statusErr(resp.StatusCode, body)
	}
	return nil, fmt.Errorf("API error (%d): %s", resp.StatusCode, snippet(body))
}

func (b *baseClient) fetchModels(ctx context.Context, path string, maxBytes int64, setAuth func(*http.Request), statusErr func(int, []byte) error) ([]string, error) {
	body, err := b.doRead(ctx, http.MethodGet, path, nil, maxBytes, setAuth, statusErr)
	if err != nil {
		return nil, err
	}
	var raw struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("parse model list: %w", err)
	}
	models := make([]string, 0, len(raw.Data))
	for _, m := range raw.Data {
		if m.ID != "" {
			models = append(models, m.ID)
		}
	}
	return models, nil
}

func (b *baseClient) postStream(ctx context.Context, path string, reqBody []byte, setAuth func(*http.Request), handle func(string, func(StreamChunk) bool) bool) (<-chan StreamChunk, error) {
	resp, err := b.doRequest(ctx, http.MethodPost, path, reqBody, true, setAuth)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()
		errBody, readErr := io.ReadAll(io.LimitReader(resp.Body, 4096))
		if readErr != nil {
			errBody = []byte("(failed to read error body)")
		}
		return nil, fmt.Errorf("API error (%d): %s", resp.StatusCode, snippet(errBody))
	}
	ch := make(chan StreamChunk, 64)
	emit := func(c StreamChunk) bool {
		select {
		case ch <- c:
			return true
		case <-ctx.Done():
			return false
		}
	}
	go func() {
		defer resp.Body.Close()
		defer close(ch)
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(make([]byte, 0, 65536), 262144)
		for sc.Scan() {
			if payload, ok := strings.CutPrefix(sc.Text(), "data:"); ok {
				if payload = strings.TrimSpace(payload); payload != "" && !handle(payload, emit) {
					return
				}
			}
		}
		if err := sc.Err(); err != nil {
			logutil.Warnf("llm stream scanner error: %v", err)
			emit(StreamChunk{Err: fmt.Sprintf("上游流式响应中断: %v", err)})
		}
	}()
	return ch, nil
}

func (b *baseClient) ping(ctx context.Context, chat func(context.Context, ChatRequest) (*ChatResponse, error)) error {
	_, err := chat(ctx, ChatRequest{Model: b.model, Messages: []ChatMessage{{Role: "user", Content: "ping"}}, MaxTokens: 1})
	return err
}

type OpenAIProvider struct{ baseClient }

func NewOpenAI(cfg Config) *OpenAIProvider {
	return &OpenAIProvider{newBaseClient(cfg, "https://api.deepseek.com", "deepseek-chat")}
}
func (p *OpenAIProvider) setAuth(req *http.Request) {
	req.Header.Set("Authorization", "Bearer "+p.apiKey)
}
func (p *OpenAIProvider) TestConnection(ctx context.Context) error {
	return p.ping(ctx, p.ChatCompletion)
}

func (b *baseClient) marshalPayload(req ChatRequest, stream bool, base map[string]any) ([]byte, error) {
	if stream {
		base["stream"] = true
	}
	if req.Temperature != nil {
		base["temperature"] = *req.Temperature
	}
	return json.Marshal(base)
}

func (p *OpenAIProvider) marshalChat(req ChatRequest, stream bool) ([]byte, string, error) {
	model := p.pickModel(req.Model)
	payload := map[string]any{"model": model, "messages": req.Messages}
	if req.MaxTokens > 0 {
		payload["max_tokens"] = req.MaxTokens
	}
	b, err := p.marshalPayload(req, stream, payload)
	return b, model, err
}

func (p *OpenAIProvider) Models(ctx context.Context) ([]string, error) {
	models, err := p.fetchModels(ctx, "/v1/models", 2<<20, p.setAuth, func(code int, body []byte) error {
		return fmt.Errorf("API error (%d): %s", code, strings.TrimSpace(snippet(body)))
	})
	if err == nil {
		sort.Strings(models)
	}
	return models, err
}

type oaiEnvelope struct {
	Error   apiErrorObj `json:"error"`
	Choices []struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
		Delta struct {
			Content string `json:"content"`
		} `json:"delta"`
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
}

func (p *OpenAIProvider) ChatCompletion(ctx context.Context, req ChatRequest) (*ChatResponse, error) {
	reqBody, model, err := p.marshalChat(req, false)
	if err != nil {
		return nil, fmt.Errorf("marshal chat request: %w", err)
	}
	body, err := p.doRead(ctx, http.MethodPost, "/v1/chat/completions", reqBody, 1<<20, p.setAuth, func(code int, b []byte) error {
		var er oaiEnvelope
		if json.Unmarshal(b, &er) == nil && er.Error.Message != "" {
			return fmt.Errorf("API error (%d): %s", code, er.Error.Message)
		}
		return fmt.Errorf("API error (%d): %s", code, snippet(b))
	})
	if err != nil {
		return nil, err
	}
	var raw oaiEnvelope
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("parse response: %w", err)
	}
	if len(raw.Choices) == 0 {
		return nil, fmt.Errorf("empty response content")
	}
	return &ChatResponse{Content: raw.Choices[0].Message.Content, Model: model}, nil
}

func (p *OpenAIProvider) ChatCompletionStream(ctx context.Context, req ChatRequest) (<-chan StreamChunk, error) {
	reqBody, _, err := p.marshalChat(req, true)
	if err != nil {
		return nil, fmt.Errorf("marshal stream request: %w", err)
	}
	return p.postStream(ctx, "/v1/chat/completions", reqBody, p.setAuth, func(payload string, emit func(StreamChunk) bool) bool {
		if payload == "[DONE]" {
			return false
		}
		var raw oaiEnvelope
		if json.Unmarshal([]byte(payload), &raw) != nil {
			return true
		}
		if raw.Error.Message != "" {
			emit(StreamChunk{Err: raw.Error.Message})
			return false
		}
		if len(raw.Choices) == 0 {
			return true
		}
		c := StreamChunk{Content: raw.Choices[0].Delta.Content}
		if raw.Choices[0].FinishReason != nil {
			c.FinishReason = *raw.Choices[0].FinishReason
		}
		return emit(c)
	})
}

type AnthropicProvider struct{ baseClient }

func NewAnthropic(cfg Config) *AnthropicProvider {
	return &AnthropicProvider{newBaseClient(cfg, "https://api.anthropic.com", "claude-sonnet-4-20250514")}
}
func (p *AnthropicProvider) setAuth(req *http.Request) {
	req.Header.Set("x-api-key", p.apiKey)
	req.Header.Set("anthropic-version", anthropicVersion)
}
func (p *AnthropicProvider) TestConnection(ctx context.Context) error {
	return p.ping(ctx, p.ChatCompletion)
}

func (p *AnthropicProvider) Models(ctx context.Context) ([]string, error) {
	return p.fetchModels(ctx, "/v1/models?limit=100", 262144, p.setAuth, func(code int, _ []byte) error {
		return fmt.Errorf("模型列表接口返回 HTTP %d（该端点可能不支持模型列表，请手动添加模型）", code)
	})
}

func (p *AnthropicProvider) marshalChat(req ChatRequest, stream bool) ([]byte, error) {
	maxTokens := req.MaxTokens
	if maxTokens <= 0 {
		maxTokens = 4096
	}
	var sys []string
	var msgs []map[string]any
	for _, m := range req.Messages {
		if m.Role == "system" {
			sys = append(sys, m.Content)
			continue
		}
		role := "user"
		if m.Role == "assistant" {
			role = "assistant"
		}
		msgs = append(msgs, map[string]any{"role": role, "content": []map[string]string{{"type": "text", "text": m.Content}}})
	}
	payload := map[string]any{"model": p.pickModel(req.Model), "messages": msgs, "max_tokens": maxTokens}
	if len(sys) > 0 {
		payload["system"] = strings.Join(sys, "\n")
	}
	return p.marshalPayload(req, stream, payload)
}

func (p *AnthropicProvider) ChatCompletion(ctx context.Context, req ChatRequest) (*ChatResponse, error) {
	reqBody, err := p.marshalChat(req, false)
	if err != nil {
		return nil, err
	}
	respBody, err := p.doRead(ctx, http.MethodPost, "/v1/messages", reqBody, 1<<20, p.setAuth, nil)
	if err != nil {
		return nil, err
	}
	var ar struct {
		Model   string `json:"model"`
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		Error *apiErrorObj `json:"error,omitempty"`
	}
	if err := json.Unmarshal(respBody, &ar); err != nil {
		return nil, fmt.Errorf("parse response: %w", err)
	}
	if ar.Error != nil {
		return nil, fmt.Errorf("API error (%s): %s", ar.Error.Type, ar.Error.Message)
	}
	var text strings.Builder
	for _, c := range ar.Content {
		if c.Type == "text" {
			text.WriteString(c.Text)
		}
	}
	return &ChatResponse{Content: text.String(), Model: ar.Model}, nil
}

func (p *AnthropicProvider) ChatCompletionStream(ctx context.Context, req ChatRequest) (<-chan StreamChunk, error) {
	reqBody, err := p.marshalChat(req, true)
	if err != nil {
		return nil, err
	}
	return p.postStream(ctx, "/v1/messages", reqBody, p.setAuth, func(payload string, emit func(StreamChunk) bool) bool {
		var ev struct {
			Type  string `json:"type"`
			Delta *struct {
				Type       string `json:"type"`
				Text       string `json:"text"`
				StopReason string `json:"stop_reason"`
			} `json:"delta,omitempty"`
			Message *struct {
				StopReason string `json:"stop_reason"`
			} `json:"message,omitempty"`
			Error *apiErrorObj `json:"error,omitempty"`
		}
		if json.Unmarshal([]byte(payload), &ev) != nil {
			return true
		}
		switch ev.Type {
		case "content_block_delta":
			if ev.Delta != nil && ev.Delta.Type == "text_delta" {
				return emit(StreamChunk{Content: ev.Delta.Text})
			}
		case "message_delta":
			if ev.Delta != nil && ev.Delta.StopReason != "" {
				return emit(StreamChunk{FinishReason: ev.Delta.StopReason})
			}
			if ev.Message != nil && ev.Message.StopReason != "" {
				return emit(StreamChunk{FinishReason: ev.Message.StopReason})
			}
		case "error":
			msg := "upstream stream error"
			if ev.Error != nil && ev.Error.Message != "" {
				msg = ev.Error.Message
			}
			emit(StreamChunk{Err: msg})
			return false
		case "message_stop":
			return false
		}
		return true
	})
}
