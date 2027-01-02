package llm

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"strings"
	"sync"
	"time"

	"phishguard/internal/api/handler/crud"
	"phishguard/internal/api/response"
	"phishguard/internal/api/shared"
	mcpsvc "phishguard/internal/mcp"
	llmsvc "phishguard/internal/service/llm"
	"phishguard/internal/store"
	"phishguard/pkg/apperr"
)

const (
	maxCopilotMessages   = 60
	maxCopilotRounds     = 6
	copilotPendingTTL    = 15 * time.Minute
	copilotPendingMaxCap = 256
	copilotRoundTimeout  = 110 * time.Second
)

// CopilotBridge abstracts the internal MCP server surface needed by the Copilot agent.
type CopilotBridge interface {
	CopilotTools() []mcpsvc.CopilotToolSpec
	ValidateAndClassifyCopilotTool(ctx context.Context, toolName string, rawArgs json.RawMessage) (mcpsvc.CopilotToolPolicy, string, map[string]any, string)
	ExecuteCopilotTool(ctx context.Context, outer *http.Request, actor store.User, toolName string, rawArgs json.RawMessage, expectedPolicy mcpsvc.CopilotToolPolicy) mcpsvc.CopilotExecResult
}

type CopilotChatRequest struct {
	Messages    []llmsvc.ChatMessage `json:"messages"`
	CurrentPath string               `json:"current_path,omitempty"`
	ConfigID    string               `json:"config_id,omitempty"`
	Model       string               `json:"model,omitempty"`
	Locale      string               `json:"locale,omitempty"`
}

func (r CopilotChatRequest) Validate() *apperr.AppError {
	if len(r.Messages) == 0 {
		return apperr.NewValidation("messages must not be empty")
	}
	if len(r.Messages) > maxCopilotMessages {
		return apperr.NewValidation(fmt.Sprintf("too many messages (max %d)", maxCopilotMessages))
	}
	for _, m := range r.Messages {
		switch m.Role {
		case "user", "assistant", "tool", "system":
		default:
			return apperr.NewValidation("invalid message role: " + m.Role)
		}
	}
	return nil
}

type CopilotExecuteRequest struct {
	ActionID string `json:"action_id"`
	Decision string `json:"decision"`
}

func (r CopilotExecuteRequest) Validate() *apperr.AppError {
	if strings.TrimSpace(r.ActionID) == "" {
		return apperr.NewValidation("action_id is required")
	}
	switch strings.ToLower(strings.TrimSpace(r.Decision)) {
	case "approve", "reject":
		return nil
	default:
		return apperr.NewValidation("decision must be 'approve' or 'reject'")
	}
}

type CopilotExecuteResponse struct {
	OK         bool                        `json:"ok"`
	Rejected   bool                        `json:"rejected,omitempty"`
	Tool       string                      `json:"tool"`
	ToolCallID string                      `json:"tool_call_id"`
	ResultText string                      `json:"result_text"`
	Resource   *mcpsvc.CopilotResourceLink `json:"resource,omitempty"`
}

type pendingCopilotAction struct {
	ID         string
	UserID     string
	Tool       string
	ToolCallID string
	RawArgs    json.RawMessage
	CreatedAt  time.Time
}

var (
	errPendingNotFound  = errors.New("pending action not found or expired")
	errPendingForbidden = errors.New("pending action belongs to another user")
)

type copilotPendingStore struct {
	mu    sync.Mutex
	items map[string]pendingCopilotAction
}

func newCopilotPendingStore() *copilotPendingStore {
	return &copilotPendingStore{items: make(map[string]pendingCopilotAction)}
}

func (s *copilotPendingStore) evictLocked(now time.Time) {
	for id, item := range s.items {
		if now.Sub(item.CreatedAt) > copilotPendingTTL {
			delete(s.items, id)
		}
	}
	for len(s.items) >= copilotPendingMaxCap {
		var oldestID string
		var oldestAt time.Time
		for id, item := range s.items {
			if oldestID == "" || item.CreatedAt.Before(oldestAt) {
				oldestID, oldestAt = id, item.CreatedAt
			}
		}
		if oldestID == "" {
			break
		}
		delete(s.items, oldestID)
	}
}

func (s *copilotPendingStore) Put(action pendingCopilotAction) string {
	now := time.Now()
	var buf [16]byte
	_, _ = rand.Read(buf[:])
	action.ID = "act_" + hex.EncodeToString(buf[:])
	action.CreatedAt = now
	s.mu.Lock()
	defer s.mu.Unlock()
	s.evictLocked(now)
	s.items[action.ID] = action
	return action.ID
}

func (s *copilotPendingStore) Pop(id, userID string) (pendingCopilotAction, error) {
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.evictLocked(now)
	item, ok := s.items[id]
	if !ok {
		return pendingCopilotAction{}, errPendingNotFound
	}
	if item.UserID != userID {
		return pendingCopilotAction{}, errPendingForbidden
	}
	delete(s.items, id)
	return item, nil
}

func (h *Handler) resolveCopilotProvider(ctx context.Context, configID, model string) (llmsvc.Provider, store.LLMConfig, *apperr.AppError) {
	if h.resolveProviderFn != nil {
		return h.resolveProviderFn(ctx, configID, model)
	}
	return h.ResolveProvider(ctx, configID, model)
}

func buildCopilotSystemPrompt(locale, currentPath string) string {
	langHint := "Reply in Simplified Chinese (简体中文) unless the user writes in English."
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(locale)), "en") {
		langHint = "Reply in English unless the user writes in Chinese."
	}
	pathLine := ""
	if p := strings.TrimSpace(currentPath); p != "" {
		pathLine = fmt.Sprintf("\nCurrent console page: %s", p)
	}
	return strings.TrimSpace(`You are PHISHGUARD Copilot, the built-in AI operator assistant for the PHISHGUARD security-awareness phishing drill platform.
` + langHint + pathLine + `

Capabilities & Operating Rules:
1. Read-only inspection tools (such as drill_overview, campaigns_list, templates_list, scenarios_list, sites_list, smtp_accounts_list, org_units_list, persons_list, rosters_list, campaign_summary, campaign_debrief, campaigns_precheck, global_search) run automatically. Call drill_overview first whenever you need an inventory of existing SMTP senders, landing sites, scenarios, templates, rosters, or campaigns. NEVER invent or guess resource IDs.
2. Safe creation/update tools (templates_create, templates_update, templates_clone, kits_instantiate, kits_create, campaigns_create, campaigns_update [draft only], campaigns_clone, campaigns_targets_add [draft only], scenarios_create, scenarios_create_from_blueprint, scenarios_import, sites_create, sites_update, org_units_create, persons_create, audience_prepare_roster) require explicit admin approval in the UI.
   - When calling a mutating tool, pass clean, complete arguments so the approval card is immediately usable.
   - NEVER claim an item has already been created or updated while awaiting approval — wait for the tool execution result first.
   - If creating a campaign draft, leave status as "draft" (or omit status) and first inspect available template_id / smtp_account_id / site_service_id / roster_id via read tools when possible.
3. For email templates, use authoritative placeholders: {{.DisplayName}}, {{.Email}}, {{.ClickURL}}, {{.QRCode}}. Do NOT hand-write tracking pixels (injected automatically at send time).
4. High-risk actions (sending/starting/pausing campaigns, test-sending emails, deleting/cancelling/completing/archiving data, starting/stopping sites or tunnels, changing settings/credentials) are intentionally blocked in Copilot. If asked, explain clearly and guide the admin to the appropriate page in the web console (or offer to prepare a safe draft instead).
5. Keep answers concise, structured, and actionable.`)
}

func flattenDisplayArgs(parsed map[string]any) map[string]any {
	if parsed == nil {
		return map[string]any{}
	}
	out := make(map[string]any, len(parsed))
	for k, v := range parsed {
		if k == "body" {
			if bm, ok := v.(map[string]any); ok {
				for bk, bv := range bm {
					if _, exists := out[bk]; !exists {
						out[bk] = bv
					}
				}
				continue
			}
		}
		out[k] = v
	}
	return out
}

func summarizeToolResult(text string, isErr bool) string {
	t := strings.TrimSpace(text)
	if truncated := response.TruncateRunes(t, 220); len(truncated) < len(t) {
		t = truncated + "…"
	}
	if t == "" {
		if isErr {
			return "tool error"
		}
		return "ok"
	}
	return t
}

func isToolsUnsupportedError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	if !strings.Contains(msg, "status 400") && !strings.Contains(msg, "status 422") && !strings.Contains(msg, "status 404") && !strings.Contains(msg, "status 501") {
		return false
	}
	return strings.Contains(msg, "tool") ||
		strings.Contains(msg, "function") ||
		strings.Contains(msg, "unsupported") ||
		strings.Contains(msg, "not support")
}

func writeCopilotSSE(w http.ResponseWriter, flusher http.Flusher, payload any) bool {
	b, err := json.Marshal(payload)
	if err != nil {
		return false
	}
	if _, err := fmt.Fprintf(w, "data: %s\n\n", b); err != nil {
		return false
	}
	flusher.Flush()
	return true
}

func (h *Handler) HandleCopilotChat(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		actor, ok := shared.ActorFromContext(r.Context())
		if !ok {
			crud.Fail(apperr.New(apperr.ErrUnauthorized, "authentication required"))
		}
		req := crud.MustDecode[CopilotChatRequest](r)
		if aerr := req.Validate(); aerr != nil {
			crud.Fail(aerr)
		}
		provider, cfg, aerr := h.resolveCopilotProvider(r.Context(), req.ConfigID, req.Model)
		if aerr != nil {
			crud.Fail(aerr)
		}
		flusher, ok := w.(http.Flusher)
		crud.ReqInt(ok, "streaming not supported")

		// Strip any caller-injected system messages so safety instructions stay authoritative.
		history := make([]llmsvc.ChatMessage, 0, len(req.Messages)+4)
		for _, m := range req.Messages {
			if m.Role == "system" {
				continue
			}
			history = append(history, m)
		}
		if len(history) == 0 {
			crud.Fail(apperr.NewValidation("at least one non-system message is required"))
		}

		var toolDefs []llmsvc.ToolDefinition
		if h.copilot != nil {
			specs := h.copilot.CopilotTools()
			toolDefs = make([]llmsvc.ToolDefinition, 0, len(specs))
			for _, sp := range specs {
				toolDefs = append(toolDefs, llmsvc.ToolDefinition{
					Name:        sp.Name,
					Description: sp.Description,
					Parameters:  maps.Clone(sp.Parameters),
				})
			}
		}

		controller := http.NewResponseController(w)
		_ = controller.SetWriteDeadline(time.Now().Add(150 * time.Second))
		for k, v := range map[string]string{
			"Content-Type":      "text/event-stream",
			"Cache-Control":     "no-cache",
			"Connection":        "keep-alive",
			"X-Accel-Buffering": "no",
		} {
			w.Header().Set(k, v)
		}
		w.WriteHeader(http.StatusOK)
		flusher.Flush()

		sysMsg := llmsvc.ChatMessage{
			Role:    "system",
			Content: buildCopilotSystemPrompt(req.Locale, req.CurrentPath),
		}

		finish := func() {
			_, _ = fmt.Fprintf(w, "data: [DONE]\n\n")
			flusher.Flush()
		}

		for round := 0; round < maxCopilotRounds; round++ {
			if r.Context().Err() != nil {
				return
			}
			_ = controller.SetWriteDeadline(time.Now().Add(150 * time.Second))
			callMsgs := make([]llmsvc.ChatMessage, 0, len(history)+1)
			callMsgs = append(callMsgs, sysMsg)
			callMsgs = append(callMsgs, history...)

			roundCtx, cancel := context.WithTimeout(r.Context(), copilotRoundTimeout)
			resp, err := provider.ChatCompletion(roundCtx, llmsvc.ChatRequest{
				Model:       cfg.Model,
				Messages:    callMsgs,
				Tools:       toolDefs,
				Temperature: llmsvc.Float64Ptr(0.3),
				MaxTokens:   4096,
			})
			cancel()

			if err != nil && len(toolDefs) > 0 && isToolsUnsupportedError(err) {
				// Graceful fallback when the configured model endpoint does not support function calling.
				toolDefs = nil
				if !writeCopilotSSE(w, flusher, map[string]any{
					"type":    "notice",
					"code":    "tools_unsupported",
					"message": "The active LLM endpoint does not support tool calling; falling back to plain chat.",
				}) {
					return
				}
				fbCtx, fbCancel := context.WithTimeout(r.Context(), copilotRoundTimeout)
				resp, err = provider.ChatCompletion(fbCtx, llmsvc.ChatRequest{
					Model:       cfg.Model,
					Messages:    callMsgs,
					Temperature: llmsvc.Float64Ptr(0.5),
					MaxTokens:   4096,
				})
				fbCancel()
			}
			if err != nil {
				_ = writeCopilotSSE(w, flusher, map[string]any{"type": "error", "error": err.Error()})
				finish()
				return
			}

			if len(resp.ToolCalls) == 0 || h.copilot == nil {
				history = append(history, llmsvc.ChatMessage{Role: "assistant", Content: resp.Content})
				if !writeCopilotSSE(w, flusher, map[string]any{"type": "assistant", "content": resp.Content}) {
					return
				}
				_ = writeCopilotSSE(w, flusher, map[string]any{"type": "history", "messages": history})
				finish()
				return
			}

			normalizedCalls := make([]llmsvc.ToolCall, len(resp.ToolCalls))
			for i, tc := range resp.ToolCalls {
				if strings.TrimSpace(tc.ID) == "" {
					tc.ID = fmt.Sprintf("call_r%d_%d", round, i)
				}
				if strings.TrimSpace(tc.Arguments) == "" {
					tc.Arguments = "{}"
				}
				normalizedCalls[i] = tc
			}
			history = append(history, llmsvc.ChatMessage{
				Role:      "assistant",
				Content:   resp.Content,
				ToolCalls: normalizedCalls,
			})

			hasPending := false
			for _, tc := range normalizedCalls {
				rawArgs := json.RawMessage(tc.Arguments)
				policy, blockReason, parsed, valErr := h.copilot.ValidateAndClassifyCopilotTool(r.Context(), tc.Name, rawArgs)
				displayArgs := flattenDisplayArgs(parsed)
				targetRoute := mcpsvc.CopilotRouteHint(tc.Name, parsed)

				if valErr != "" {
					_ = writeCopilotSSE(w, flusher, map[string]any{
						"type":         "tool_start",
						"tool_call_id": tc.ID,
						"tool":         tc.Name,
					})
					errText := "Invalid arguments: " + valErr
					_ = writeCopilotSSE(w, flusher, map[string]any{
						"type":         "tool_result",
						"tool_call_id": tc.ID,
						"tool":         tc.Name,
						"ok":           false,
						"summary":      summarizeToolResult(errText, true),
					})
					history = append(history, llmsvc.ChatMessage{
						Role:       "tool",
						ToolCallID: tc.ID,
						Name:       tc.Name,
						Content:    errText,
					})
					continue
				}

				switch policy {
				case mcpsvc.CopilotPolicyAuto:
					if !writeCopilotSSE(w, flusher, map[string]any{
						"type":         "tool_start",
						"tool_call_id": tc.ID,
						"tool":         tc.Name,
						"args":         displayArgs,
					}) {
						return
					}
					execRes := h.copilot.ExecuteCopilotTool(r.Context(), r, actor, tc.Name, rawArgs, mcpsvc.CopilotPolicyAuto)
					if !writeCopilotSSE(w, flusher, map[string]any{
						"type":         "tool_result",
						"tool_call_id": tc.ID,
						"tool":         tc.Name,
						"ok":           !execRes.IsError,
						"summary":      summarizeToolResult(execRes.Text, execRes.IsError),
						"resource":     execRes.Resource,
					}) {
						return
					}
					history = append(history, llmsvc.ChatMessage{
						Role:       "tool",
						ToolCallID: tc.ID,
						Name:       tc.Name,
						Content:    execRes.Text,
					})

				case mcpsvc.CopilotPolicyConfirm:
					actionID := h.pending.Put(pendingCopilotAction{
						UserID:     actor.ID,
						Tool:       tc.Name,
						ToolCallID: tc.ID,
						RawArgs:    rawArgs,
					})
					if !writeCopilotSSE(w, flusher, map[string]any{
						"type":         "pending_action",
						"action_id":    actionID,
						"tool_call_id": tc.ID,
						"tool":         tc.Name,
						"args":         displayArgs,
						"target_route": targetRoute,
					}) {
						return
					}
					hasPending = true

				default: // CopilotPolicyBlocked
					if !writeCopilotSSE(w, flusher, map[string]any{
						"type":         "blocked_action",
						"tool_call_id": tc.ID,
						"tool":         tc.Name,
						"reason":       blockReason,
						"target_route": targetRoute,
					}) {
						return
					}
					history = append(history, llmsvc.ChatMessage{
						Role:       "tool",
						ToolCallID: tc.ID,
						Name:       tc.Name,
						Content:    "Blocked by PHISHGUARD Copilot safety policy: " + blockReason,
					})
				}
			}

			if hasPending {
				if strings.TrimSpace(resp.Content) != "" {
					_ = writeCopilotSSE(w, flusher, map[string]any{"type": "assistant", "content": resp.Content})
				}
				_ = writeCopilotSSE(w, flusher, map[string]any{"type": "history", "messages": history})
				finish()
				return
			}
		}

		// Max tool rounds reached: request one final summary reply without tools.
		finalMsgs := make([]llmsvc.ChatMessage, 0, len(history)+2)
		finalMsgs = append(finalMsgs, sysMsg)
		finalMsgs = append(finalMsgs, history...)
		finalMsgs = append(finalMsgs, llmsvc.ChatMessage{
			Role:    "user",
			Content: "Please summarize what you found so far concisely without calling any more tools.",
		})
		finCtx, finCancel := context.WithTimeout(r.Context(), copilotRoundTimeout)
		finResp, err := provider.ChatCompletion(finCtx, llmsvc.ChatRequest{
			Model:       cfg.Model,
			Messages:    finalMsgs,
			Temperature: llmsvc.Float64Ptr(0.3),
			MaxTokens:   2048,
		})
		finCancel()
		if err != nil {
			_ = writeCopilotSSE(w, flusher, map[string]any{"type": "error", "error": err.Error()})
			finish()
			return
		}
		history = append(history, llmsvc.ChatMessage{Role: "assistant", Content: finResp.Content})
		_ = writeCopilotSSE(w, flusher, map[string]any{"type": "assistant", "content": finResp.Content})
		_ = writeCopilotSSE(w, flusher, map[string]any{"type": "history", "messages": history})
		finish()
	})
}

func (h *Handler) HandleCopilotExecute(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		actor, ok := shared.ActorFromContext(r.Context())
		if !ok {
			crud.Fail(apperr.New(apperr.ErrUnauthorized, "authentication required"))
		}
		if h.copilot == nil {
			crud.Fail(apperr.NewInternal("copilot bridge unavailable", nil))
		}
		req := crud.MustDecode[CopilotExecuteRequest](r)
		if aerr := req.Validate(); aerr != nil {
			crud.Fail(aerr)
		}
		action, err := h.pending.Pop(strings.TrimSpace(req.ActionID), actor.ID)
		if err != nil {
			if errors.Is(err, errPendingForbidden) {
				crud.Fail(apperr.New(apperr.ErrForbidden, "pending action belongs to another operator"))
			}
			crud.Fail(apperr.NewNotFound("pending action expired or already executed"))
		}

		decision := strings.ToLower(strings.TrimSpace(req.Decision))
		if decision == "reject" {
			detail, _ := json.Marshal(map[string]any{"tool": action.Tool, "action_id": action.ID})
			crud.Audit(h.audit, r, "copilot_action_rejected", action.Tool, action.ID, string(detail))
			response.WriteJSON(w, http.StatusOK, CopilotExecuteResponse{
				OK:         true,
				Rejected:   true,
				Tool:       action.Tool,
				ToolCallID: action.ToolCallID,
				ResultText: "Operator declined this action. Do not retry it unless explicitly asked again.",
			})
			return
		}

		execRes := h.copilot.ExecuteCopilotTool(r.Context(), r, actor, action.Tool, action.RawArgs, mcpsvc.CopilotPolicyConfirm)
		resID := action.ID
		if execRes.Resource != nil && execRes.Resource.ID != "" {
			resID = execRes.Resource.ID
		}
		detail, _ := json.Marshal(map[string]any{
			"tool":      action.Tool,
			"action_id": action.ID,
			"ok":        !execRes.IsError,
		})
		crud.Audit(h.audit, r, "copilot_action_executed", action.Tool, resID, string(detail))

		response.WriteJSON(w, http.StatusOK, CopilotExecuteResponse{
			OK:         !execRes.IsError,
			Tool:       action.Tool,
			ToolCallID: action.ToolCallID,
			ResultText: execRes.Text,
			Resource:   execRes.Resource,
		})
	})
}
