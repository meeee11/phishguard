package llm

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"fishtool/internal/api/dto"
	"fishtool/internal/api/handler/crud"
	"fishtool/internal/api/response"
	"fishtool/internal/api/shared"
	llmsvc "fishtool/internal/service/llm"
	"fishtool/internal/store"
	"fishtool/pkg/apperr"
	"fishtool/pkg/i18n"
	"fishtool/pkg/msg"
	"fishtool/pkg/safeweb"
)

type Handler struct {
	store  store.Store
	secret shared.SecretCipher
	audit  shared.AuditFn
}

func New(st store.Store, sec shared.SecretCipher, a shared.AuditFn) *Handler {
	return &Handler{store: st, secret: sec, audit: a}
}

func (h *Handler) allowPrivateEndpoints(ctx context.Context) bool {
	if raw, ok, err := h.store.GetSystemSetting(ctx, "llm"); err == nil && ok {
		var stored struct {
			AllowPrivateEndpoints *bool `json:"allow_private_endpoints"`
		}
		if json.Unmarshal([]byte(raw), &stored) == nil && stored.AllowPrivateEndpoints != nil {
			return *stored.AllowPrivateEndpoints
		}
	}
	return true
}

func checkEndpointPolicy(allowPrivate bool, apiBase string) *apperr.AppError {
	if allowPrivate || strings.TrimSpace(apiBase) == "" {
		return nil
	}
	if _, err := safeweb.ValidateURL(apiBase); err != nil {
		if errors.Is(err, safeweb.ErrBlockedURL) {
			return apperr.NewValidationKey(msg.M("llm.endpoint_must_be_public", nil))
		}
		return apperr.NewValidationKey(msg.M("llm.endpoint_unresolvable", nil))
	}
	return nil
}

func (h *Handler) Get(w http.ResponseWriter, r *http.Request) {
	if c, ok := crud.GetByID(w, r, r.PathValue("id"), h.store.GetLLMConfig, "llm.not_found", "llm.query_failed"); ok {
		response.WriteJSON(w, http.StatusOK, dto.LLMConfigResponseFromStore(c))
	}
}

func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	page, pageSize := shared.PageParams(r)
	configs, total, err := h.store.ListLLMConfigs(r.Context(), strings.TrimSpace(r.URL.Query().Get("q")), page, pageSize)
	crud.WriteListResponse(w, r, dto.LLMConfigResponsesFromStore(configs), total, page, pageSize, err, "llm.query_failed")
}

func (h *Handler) mustCheckEncrypt(ctx context.Context, apiBase, plainKey string, dst *string) {
	if aerr := checkEndpointPolicy(h.allowPrivateEndpoints(ctx), apiBase); aerr != nil {
		crud.Fail(aerr)
	}
	if plainKey != "" {
		enc, err := h.secret.Encrypt(plainKey, shared.LabelLLMAPIKey)
		crud.CheckInt(err, "encrypt failed")
		*dst = enc
	}
}

func (h *Handler) Create(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		req := crud.MustDecodeValid[dto.CreateLLMConfigRequest](r)
		cfg := req.LLMConfig()
		h.mustCheckEncrypt(r.Context(), req.APIBase, req.APIKey, &cfg.APIKeyEncrypted)
		created, err := h.store.CreateLLMConfig(r.Context(), cfg)
		crud.CheckInt(err, "create failed")
		crud.Audit(h.audit, r, "llm_config_created", "llm_config", created.ID, "{}")
		response.WriteJSON(w, http.StatusCreated, dto.LLMConfigResponseFromStore(created))
	})
}

func (h *Handler) Update(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		existing, err := h.store.GetLLMConfig(r.Context(), r.PathValue("id"))
		existing = crud.Lookup("llm.not_found", "llm.query_failed", existing, err)
		req := crud.MustDecodeValid[dto.UpdateLLMConfigRequest](r)
		beforeBase := strings.TrimRight(strings.TrimSpace(existing.APIBase), "/")
		hadKey := existing.APIKeyEncrypted != ""
		req.ApplyTo(&existing)
		plainKey := ""
		if req.APIKey != nil {
			plainKey = *req.APIKey
		}
		if hadKey && strings.TrimSpace(plainKey) == "" && strings.TrimRight(strings.TrimSpace(existing.APIBase), "/") != beforeBase {
			crud.Fail(apperr.NewValidation("re-enter api_key when changing api_base"))
		}
		h.mustCheckEncrypt(r.Context(), existing.APIBase, plainKey, &existing.APIKeyEncrypted)
		updated, err := h.store.UpdateLLMConfig(r.Context(), existing)
		crud.CheckInt(err, "update failed")
		crud.Audit(h.audit, r, "llm_config_updated", "llm_config", updated.ID, "{}")
		response.WriteJSON(w, http.StatusOK, dto.LLMConfigResponseFromStore(updated))
	})
}

func (h *Handler) Delete(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		id := r.PathValue("id")
		crud.CheckInt(h.store.DeleteLLMConfig(r.Context(), id), "delete failed")
		crud.Audit(h.audit, r, "llm_config_deleted", "llm_config", id, "{}")
		w.WriteHeader(http.StatusNoContent)
	})
}

type llmTestResult struct {
	Success bool   `json:"success"`
	Message string `json:"message"`
}

func (h *Handler) TestConnection(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		id := r.PathValue("id")
		c, err := h.store.GetLLMConfig(r.Context(), id)
		c = crud.Lookup("llm.not_found", "llm.query_failed", c, err)
		apiKey, err := h.secret.Decrypt(c.APIKeyEncrypted, shared.LabelLLMAPIKey)
		crud.CheckInt(err, "decrypt failed")
		res := h.testLLMProvider(r.Context(), c.Provider, c.APIFormat, c.APIBase, apiKey, c.Model)
		crud.Audit(h.audit, r, "llm_connection_test", "llm_config", id, fmt.Sprintf(`{"success":%t}`, res.Success))
		response.WriteJSON(w, http.StatusOK, res)
	})
}

func (h *Handler) testLLMProvider(ctx context.Context, providerName, apiFormat, apiBase, apiKey, model string) llmTestResult {
	provider, aerr := h.makeProvider(ctx, providerName, apiFormat, apiBase, apiKey, model)
	if aerr != nil {
		return llmTestResult{Success: false, Message: aerr.ClientMessage(ctx)}
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if err := provider.TestConnection(ctx); err != nil {
		return llmTestResult{Success: false, Message: i18n.RenderCtx(ctx, msg.M("llm.test_failed", msg.Params{"error": err.Error()}))}
	}
	return llmTestResult{Success: true, Message: i18n.RenderCtx(ctx, msg.M("llm.test_ok", msg.Params{"model": cmp.Or(model, "default")}))}
}

func writeModels(w http.ResponseWriter, models []string) {
	if models == nil {
		models = []string{}
	}
	response.WriteJSON(w, http.StatusOK, dto.LLMModelsResponse{Models: models})
}

func (h *Handler) FetchModels(w http.ResponseWriter, r *http.Request) {
	crud.ServeMethod(w, r, map[string]func(){
		http.MethodGet: func() {
			provider, _ := h.mustProviderWithConfig(r, "", "")
			models, err := provider.Models(r.Context())
			if err != nil {
				crud.Fail(apperr.NewKey(apperr.ErrServiceUnavailable, msg.M("llm.models_failed", nil)).WithCause(err))
			}
			writeModels(w, models)
		},
		http.MethodPost: func() {
			req := crud.MustDecodeValid[dto.FetchLLMModelsRequest](r)
			prov, apiFmt, apiBase, apiKey := h.mustProbeConfig(r.Context(), req.ConfigID, req.Provider, req.APIFormat, req.APIBase, req.APIKey)
			provider, aerr := h.makeProvider(r.Context(), prov, apiFmt, apiBase, apiKey, "")
			if aerr != nil {
				crud.Fail(aerr)
			}
			models, err := provider.Models(r.Context())
			crud.CheckInt(err, "llm list models failed")
			crud.Audit(h.audit, r, "llm_models_probed", "llm_config", strings.TrimSpace(req.ConfigID), "{}")
			writeModels(w, models)
		},
	})
}

func (h *Handler) mustProbeConfig(ctx context.Context, configID, provider, apiFormat, apiBase, rawKey string) (string, string, string, string) {
	if key := strings.TrimSpace(rawKey); key != "" {
		return provider, apiFormat, apiBase, key
	}
	id := strings.TrimSpace(configID)
	if id == "" {
		return provider, apiFormat, apiBase, ""
	}
	cfg, err := h.store.GetLLMConfig(ctx, id)
	cfg = crud.Lookup("llm.not_found", "load llm config for probe failed", cfg, err)
	// Never pair a saved write-only API key with a caller-supplied different api_base
	// (prevents API key exfiltration to an arbitrary endpoint).
	reqBase := strings.TrimRight(strings.TrimSpace(apiBase), "/")
	storedBase := strings.TrimRight(strings.TrimSpace(cfg.APIBase), "/")
	if reqBase != "" && !strings.EqualFold(reqBase, storedBase) {
		crud.Fail(apperr.NewValidation("cannot override api_base when probing with a stored config_id API key; supply api_key explicitly"))
	}
	if strings.TrimSpace(provider) == "" {
		provider = cfg.Provider
	}
	if strings.TrimSpace(apiFormat) == "" {
		apiFormat = cfg.APIFormat
	}
	apiBase = cfg.APIBase
	if cfg.APIKeyEncrypted == "" {
		return provider, apiFormat, apiBase, ""
	}
	plain, err := h.secret.Decrypt(cfg.APIKeyEncrypted, shared.LabelLLMAPIKey)
	crud.CheckInt(err, "decrypt failed")
	return provider, apiFormat, apiBase, plain
}

func (h *Handler) HandleTestBody(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		req := crud.MustDecodeValid[dto.TestLLMRequest](r)
		prov, apiFmt, apiBase, apiKey := h.mustProbeConfig(r.Context(), req.ConfigID, req.Provider, req.APIFormat, req.APIBase, req.APIKey)
		res := h.testLLMProvider(r.Context(), prov, apiFmt, apiBase, apiKey, req.Model)
		crud.Audit(h.audit, r, "llm_config_probed", "llm_config", strings.TrimSpace(req.ConfigID), "{}")
		response.WriteJSON(w, http.StatusOK, res)
	})
}

func (h *Handler) mustPrepareGenerate(r *http.Request) (llmsvc.Provider, llmsvc.ChatRequest) {
	req := crud.MustDecodeValid[dto.GenerateLLMRequest](r)
	provider, c := h.mustProviderWithConfig(r, req.ConfigID, req.Model)
	msgs := make([]llmsvc.ChatMessage, 0, 2)
	if sys := strings.TrimSpace(req.SystemPrompt); sys != "" {
		msgs = append(msgs, llmsvc.ChatMessage{Role: "system", Content: sys})
	}
	msgs = append(msgs, llmsvc.ChatMessage{Role: "user", Content: req.Prompt})
	maxTokens := req.MaxTokens
	if maxTokens <= 0 {
		maxTokens = 4096
	}
	temp := 0.7
	if req.Temperature != nil {
		temp = *req.Temperature
	}
	return provider, llmsvc.ChatRequest{
		Model: c.Model, Messages: msgs, Temperature: llmsvc.Float64Ptr(temp), MaxTokens: maxTokens,
	}
}

func (h *Handler) HandleGenerate(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		provider, creq := h.mustPrepareGenerate(r)
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(130 * time.Second))
		ctx, cancel := context.WithTimeout(r.Context(), 125*time.Second)
		defer cancel()
		resp, err := provider.ChatCompletion(ctx, creq)
		crud.CheckInt(err, "generate failed")
		response.WriteJSON(w, http.StatusOK, dto.LLMGenerateResponse{Content: resp.Content})
	})
}

func (h *Handler) HandleGenerateStream(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		provider, creq := h.mustPrepareGenerate(r)
		flusher, ok := w.(http.Flusher)
		crud.ReqInt(ok, "streaming not supported")
		controller := http.NewResponseController(w)
		_ = controller.SetWriteDeadline(time.Now().Add(130 * time.Second))
		streamCtx, cancelStream := context.WithTimeout(r.Context(), 10*time.Minute)
		defer cancelStream()
		ch, err := provider.ChatCompletionStream(streamCtx, creq)
		crud.CheckInt(err, "stream failed")
		for k, v := range map[string]string{"Content-Type": "text/event-stream", "Cache-Control": "no-cache", "Connection": "keep-alive", "X-Accel-Buffering": "no"} {
			w.Header().Set(k, v)
		}
		w.WriteHeader(http.StatusOK)
		flusher.Flush()
		const chunkIdleTimeout = 90 * time.Second
		const writeDeadlinePad = 30 * time.Second
		_ = controller.SetWriteDeadline(time.Now().Add(chunkIdleTimeout + writeDeadlinePad))
		idleTimer := time.NewTimer(chunkIdleTimeout)
		defer idleTimer.Stop()
		for {
			select {
			case <-streamCtx.Done():
				return
			case <-idleTimer.C:
				cancelStream()
				_ = controller.SetWriteDeadline(time.Now().Add(15 * time.Second))
				data, _ := json.Marshal(map[string]string{"error": "stream idle timeout"})
				_, _ = fmt.Fprintf(w, "data: %s\n\n", data)
				flusher.Flush()
				return
			case chunk, ok := <-ch:
				if !ok {
					return
				}
				if !idleTimer.Stop() {
					select {
					case <-idleTimer.C:
					default:
					}
				}
				idleTimer.Reset(chunkIdleTimeout)
				_ = controller.SetWriteDeadline(time.Now().Add(chunkIdleTimeout + writeDeadlinePad))
				if chunk.Err != "" {
					data, _ := json.Marshal(map[string]string{"error": chunk.Err})
					_, _ = fmt.Fprintf(w, "data: %s\n\n", data)
					flusher.Flush()
					return
				}
				if chunk.Content != "" {
					data, _ := json.Marshal(map[string]string{"c": chunk.Content})
					if _, err := fmt.Fprintf(w, "data: %s\n\n", data); err != nil {
						return
					}
					flusher.Flush()
				}
				if chunk.FinishReason != "" {
					if _, err := fmt.Fprintf(w, "data: [DONE]\n\n"); err != nil {
						return
					}
					flusher.Flush()
				}
			}
		}
	})
}

func (h *Handler) makeProvider(ctx context.Context, providerName, apiFormat, apiBase, apiKey, model string) (llmsvc.Provider, *apperr.AppError) {
	allowPrivate := h.allowPrivateEndpoints(ctx)
	if aerr := checkEndpointPolicy(allowPrivate, apiBase); aerr != nil {
		return nil, aerr
	}
	provider, err := llmsvc.New(llmsvc.Config{
		Provider: providerName, APIFormat: apiFormat, APIBase: apiBase, APIKey: apiKey, Model: model, AllowPrivateEndpoints: allowPrivate,
	})
	if err != nil {
		return nil, apperr.NewInternal("provider failed", err)
	}
	return provider, nil
}

// ResolveProvider loads the selected (or default active) LLM configuration,
// decrypts its API key, enforces endpoint policy, and returns an initialized Provider.
func (h *Handler) ResolveProvider(ctx context.Context, configID, modelOverride string) (llmsvc.Provider, store.LLMConfig, *apperr.AppError) {
	var c store.LLMConfig
	if cid := strings.TrimSpace(configID); cid != "" {
		loaded, err := h.store.GetLLMConfig(ctx, cid)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return nil, c, apperr.NewNotFoundKey(msg.M("llm.not_found", nil))
			}
			return nil, c, apperr.NewInternal("query llm config failed", err)
		}
		c = loaded
	} else {
		configs, _, err := h.store.ListLLMConfigs(ctx, "", 0, 0)
		if err != nil || len(configs) == 0 {
			return nil, c, apperr.NewPreconditionKey(msg.M("llm.none_configured_short", nil))
		}
		found := false
		for _, item := range configs {
			if item.Status == "active" {
				c, found = item, true
				break
			}
		}
		if !found {
			return nil, c, apperr.NewPreconditionKey(msg.M("llm.none_active", nil))
		}
	}
	c.Model = cmp.Or(strings.TrimSpace(modelOverride), c.Model)
	apiKey, err := h.secret.Decrypt(c.APIKeyEncrypted, shared.LabelLLMAPIKey)
	if err != nil {
		return nil, c, apperr.NewInternal("decrypt failed", err)
	}
	provider, aerr := h.makeProvider(ctx, c.Provider, c.APIFormat, c.APIBase, apiKey, c.Model)
	if aerr != nil {
		return nil, c, aerr
	}
	return provider, c, nil
}

func (h *Handler) mustProviderWithConfig(r *http.Request, configID, modelOverride string) (llmsvc.Provider, store.LLMConfig) {
	provider, c, aerr := h.ResolveProvider(r.Context(), configID, modelOverride)
	if aerr != nil {
		crud.Fail(aerr)
	}
	return provider, c
}
