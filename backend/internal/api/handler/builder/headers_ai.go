package builder

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"phishguard/internal/api/dto"
	"phishguard/internal/api/response"
	domainflow "phishguard/internal/domain/flow"
	"phishguard/internal/payload/build"
	"phishguard/internal/payload/model"
	llmsvc "phishguard/internal/service/llm"
	"phishguard/internal/store"
	"strings"
)

// ---- AI: structured profile drafts & source generation ----

type generateSourceRequest struct {
	Prompt         string   `json:"prompt"`
	ConfigID       string   `json:"config_id"`
	Model          string   `json:"model"`
	WorkspacePaths []string `json:"workspace_paths,omitempty"`
}

const generateSourcePrompt = `Generate a single C++17 source file for the PHISHGUARD exercise runtime (Windows, MinGW-w64, authorized security-awareness exercises only).
The file is compiled with an automatic #include "agent_runtime.h" and #include "agent_workspace.h"; implement int main().
Optional built-in header #include "agent_pdf.h" provides agentpdf::open_workspace(path), agentpdf::open_rcdata(res_name, file_name), agentpdf::open_relative(path) to drop and open decoy PDFs (each returns agentpdf::PdfOpenResult).
Call agentrt::load_config() before using agentrt::config(), which exposes payload_id, target_label, expires_at (unix seconds), host, port, key_id, server_pub, and transport.
Use agentrt::Sink, agentrt::Record, agentrt::str_field/int_field/bool_field, agentrt::records_json(sink.records), agentrt::send_events_frame(cfg.payload_id, body), and agentrt::send_pending_artifacts(cfg.payload_id, sink).
No persistence, privilege escalation, credential access, lateral movement, inline assembly, or external scanning. Return ONLY C++ source.`

func (h *Handler) GenerateSource(w http.ResponseWriter, r *http.Request) {
	var req generateSourceRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.Prompt) == "" {
		writeErr(w, r, http.StatusUnprocessableEntity, "prompt is required")
		return
	}
	if h.LLM == nil {
		writeErr(w, r, http.StatusPreconditionFailed, "LLM resolver not configured")
		return
	}
	provider, cfg, aerr := h.LLM(r.Context(), req.ConfigID, req.Model)
	if aerr != nil {
		writeErr(w, r, http.StatusBadRequest, aerr.Error())
		return
	}
	sysPrompt := generateSourcePrompt
	if h.Store != nil {
		if customHeaders, herr := h.Store.ListRuntimeHeaders(r.Context()); herr == nil && len(customHeaders) > 0 {
			names := make([]string, 0, len(customHeaders))
			for _, hdr := range customHeaders {
				if strings.TrimSpace(hdr.Description) != "" {
					names = append(names, fmt.Sprintf("%s (%s)", hdr.Name, strings.TrimSpace(hdr.Description)))
				} else {
					names = append(names, hdr.Name)
				}
			}
			sysPrompt += "\nAvailable custom headers in the compile directory (optional #include): " + strings.Join(names, ", ") + "."
		}
	}
	if len(req.WorkspacePaths) > 0 {
		paths := make([]string, 0, len(req.WorkspacePaths))
		for _, p := range req.WorkspacePaths {
			p = strings.TrimSpace(p)
			if p != "" && len(p) <= 200 && !strings.ContainsAny(p, "\r\n\x00") && len(paths) < model.MaxWorkspaceFiles {
				paths = append(paths, p)
			}
		}
		if len(paths) > 0 {
			sysPrompt += "\nBehavior workspace files available: " + strings.Join(paths, ", ") +
				". Files outside resources/ are staged into the compiler directory and can be included with #include \"<relative-path>\" or linked if .cpp. " +
				"Files under resources/ are embedded into the EXE as PE RT_RCDATA resources and accessible at runtime via agentws::exists(path), agentws::read(path, out_vector), agentws::drop_temp(path, out_wstring_path) from agent_workspace.h (automatically included), or #include \"agent_pdf.h\" and call agentpdf::open_workspace(path) to drop and open a PDF."
		}
	}
	resp, err := provider.ChatCompletion(r.Context(), llmsvc.ChatRequest{
		Model: cfg.Model, Temperature: llmsvc.Float64Ptr(0.2),
		Messages: []llmsvc.ChatMessage{{Role: "system", Content: sysPrompt}, {Role: "user", Content: req.Prompt}},
	})
	if err != nil {
		writeErr(w, r, http.StatusBadGateway, err.Error())
		return
	}
	source := strings.TrimSpace(resp.Content)
	source = strings.TrimPrefix(source, "```cpp")
	source = strings.TrimPrefix(source, "```c++")
	source = strings.TrimPrefix(source, "```")
	source = strings.TrimSuffix(source, "```")
	source = strings.TrimSpace(source)
	if source == "" || len(source) > 8<<20 {
		writeErr(w, r, http.StatusUnprocessableEntity, "generated source is empty or exceeds 8 MiB")
		return
	}
	if h.Audit != nil {
		h.Audit(r, "generate_source", "artifact_build", cfg.Model, fmt.Sprintf(`{"bytes":%d}`, len(source)))
	}
	response.WriteJSON(w, http.StatusOK, map[string]string{"source": source})
}

func (h *Handler) AIDraft(w http.ResponseWriter, r *http.Request) {
	var req dto.BuilderAIDraftRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	req.Kind = strings.TrimSpace(req.Kind)
	if req.Kind == model.KindBehavior {
		writeErr(w, r, http.StatusUnprocessableEntity, "behavior drafts use POST /api/builder/generate-source")
		return
	}
	if req.Kind != model.KindTransport && req.Kind != model.KindPackaging && req.Kind != model.KindRecipe {
		writeErr(w, r, http.StatusUnprocessableEntity, "kind must be transport, packaging or recipe")
		return
	}
	if strings.TrimSpace(req.Prompt) == "" {
		writeErr(w, r, http.StatusUnprocessableEntity, "prompt is required")
		return
	}
	if h.LLM == nil {
		writeErr(w, r, http.StatusPreconditionFailed, "LLM resolver not configured")
		return
	}
	provider, cfg, aerr := h.LLM(r.Context(), req.ConfigID, req.Model)
	if aerr != nil {
		writeErr(w, r, http.StatusBadRequest, aerr.Error())
		return
	}
	schema, err := model.SchemaForKind(req.Kind)
	if err != nil {
		writeErr(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	system := fmt.Sprintf("You generate PHISHGUARD configuration JSON for kind=%s. "+
		"Return ONLY a JSON object that validates against the provided JSON Schema. No markdown fences, no prose.\n"+
		"JSON Schema:\n%s\n", req.Kind, string(schema))
	user := req.Prompt
	if cur := strings.TrimSpace(string(req.Current)); cur != "" && cur != "null" {
		user += "\n\nCurrent draft to modify:\n" + cur
	}
	messages := []llmsvc.ChatMessage{{Role: "system", Content: system}, {Role: "user", Content: user}}
	repaired := false
	var draft json.RawMessage
	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		resp, cerr := provider.ChatCompletion(r.Context(), llmsvc.ChatRequest{Model: cfg.Model, Temperature: llmsvc.Float64Ptr(0.1), Messages: messages})
		if cerr != nil {
			writeErr(w, r, http.StatusBadGateway, cerr.Error())
			return
		}
		raw := domainflow.ExtractJSONObject(resp.Content)
		draft = json.RawMessage(raw)
		if req.Kind == model.KindRecipe {
			var rec model.BuildRecipe
			if err := json.Unmarshal(draft, &rec); err != nil {
				lastErr = err
			} else if err := validateRecipePayload(&rec); err != nil {
				lastErr = err
			} else {
				lastErr = nil
				draft, _ = json.Marshal(rec)
			}
		} else {
			normalized, verr := normalizeAndValidateProfile(req.Kind, draft)
			if verr != nil {
				lastErr = verr
			} else {
				lastErr = nil
				draft = normalized
			}
		}
		if lastErr == nil {
			break
		}
		if attempt == 0 {
			repaired = true
			messages = append(messages,
				llmsvc.ChatMessage{Role: "assistant", Content: raw},
				llmsvc.ChatMessage{Role: "user", Content: "The JSON failed validation: " + lastErr.Error() + ". Return only the corrected JSON object."},
			)
		}
	}
	if lastErr != nil {
		writeErr(w, r, http.StatusUnprocessableEntity, "draft validation failed: "+lastErr.Error())
		return
	}
	if h.Audit != nil {
		h.Audit(r, "ai_draft", "builder", req.Kind, fmt.Sprintf(`{"model":%q,"repaired":%v}`, cfg.Model, repaired))
	}
	response.WriteJSON(w, http.StatusOK, map[string]any{
		"draft": draft, "validation_warnings": []string{}, "repaired": repaired, "model": cfg.Model,
	})
}

// ---- keyring management ----

func (h *Handler) ListKeyring(w http.ResponseWriter, r *http.Request) {
	if h.Keyring == nil {
		writeErr(w, r, http.StatusServiceUnavailable, "keyring unavailable")
		return
	}
	active, _ := h.Keyring.ActiveKey()
	ids := h.Keyring.KeyIDs()
	keys := make([]map[string]any, 0, len(ids))
	for _, id := range ids {
		keys = append(keys, map[string]any{"key_id": id, "active": id == active})
	}
	response.WriteJSON(w, http.StatusOK, map[string]any{"active_key_id": active, "keys": keys})
}

func (h *Handler) RotateKeyring(w http.ResponseWriter, r *http.Request) {
	if h.Keyring == nil {
		writeErr(w, r, http.StatusServiceUnavailable, "keyring unavailable")
		return
	}
	id, err := h.Keyring.RotateKey()
	if err != nil {
		writeErr(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	if h.Audit != nil {
		h.Audit(r, "rotate", "beacon_key", id, `{}`)
	}
	response.WriteJSON(w, http.StatusOK, map[string]any{"active_key_id": id})
}

func (h *Handler) DeleteKeyringKey(w http.ResponseWriter, r *http.Request) {
	if h.Keyring == nil {
		writeErr(w, r, http.StatusServiceUnavailable, "keyring unavailable")
		return
	}
	id := r.PathValue("keyID")
	if h.Store != nil {
		if n, err := h.Store.CountActiveIssuedPayloadsByKey(r.Context(), id); err != nil {
			writeErr(w, r, http.StatusInternalServerError, err.Error())
			return
		} else if n > 0 {
			writeErr(w, r, http.StatusConflict, fmt.Sprintf("key %s is still referenced by %d active issued payload(s)", id, n))
			return
		}
	}
	if err := h.Keyring.DeleteKey(id); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			writeErr(w, r, http.StatusNotFound, "key not found")
			return
		}
		writeErr(w, r, http.StatusConflict, err.Error())
		return
	}
	if h.Audit != nil {
		h.Audit(r, "delete", "beacon_key", id, `{}`)
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---- runtime headers (built-in read-only + custom user headers) ----

type saveHeaderRequest struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Content     string `json:"content"`
}

func (h *Handler) ListHeaders(w http.ResponseWriter, r *http.Request) {
	custom := []model.RuntimeHeader{}
	if h.Store != nil {
		items, err := h.Store.ListRuntimeHeaders(r.Context())
		if err != nil {
			writeErr(w, r, http.StatusInternalServerError, err.Error())
			return
		}
		custom = items
	}
	response.WriteJSON(w, http.StatusOK, map[string]any{
		"builtin": build.BuiltinHeaders(),
		"custom":  custom,
	})
}

func (h *Handler) CreateHeader(w http.ResponseWriter, r *http.Request) {
	if h.Store == nil {
		writeErr(w, r, http.StatusServiceUnavailable, "store unavailable")
		return
	}
	var req saveHeaderRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if model.IsBuiltinHeaderName(req.Name) {
		writeErr(w, r, http.StatusConflict, fmt.Sprintf("built-in runtime header %q is read-only", req.Name))
		return
	}
	hdr := model.RuntimeHeader{
		Name:        req.Name,
		Description: strings.TrimSpace(req.Description),
		Content:     req.Content,
	}
	if err := model.ValidateCustomHeader(&hdr); err != nil {
		writeErr(w, r, http.StatusUnprocessableEntity, err.Error())
		return
	}
	created, err := h.Store.CreateRuntimeHeader(r.Context(), hdr)
	if err != nil {
		if errors.Is(err, store.ErrHeaderExists) {
			writeErr(w, r, http.StatusConflict, "header already exists: "+hdr.Name)
			return
		}
		writeErr(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	if h.Audit != nil {
		h.Audit(r, "create", "runtime_header", created.Name, fmt.Sprintf(`{"bytes":%d}`, len(created.Content)))
	}
	response.WriteJSON(w, http.StatusCreated, created)
}

func (h *Handler) UpdateHeader(w http.ResponseWriter, r *http.Request) {
	if h.Store == nil {
		writeErr(w, r, http.StatusServiceUnavailable, "store unavailable")
		return
	}
	name := strings.TrimSpace(r.PathValue("name"))
	if model.IsBuiltinHeaderName(name) {
		writeErr(w, r, http.StatusConflict, fmt.Sprintf("built-in runtime header %q is read-only", name))
		return
	}
	var req saveHeaderRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	hdr := model.RuntimeHeader{
		Name:        name,
		Description: strings.TrimSpace(req.Description),
		Content:     req.Content,
	}
	if err := model.ValidateCustomHeader(&hdr); err != nil {
		writeErr(w, r, http.StatusUnprocessableEntity, err.Error())
		return
	}
	updated, err := h.Store.UpdateRuntimeHeader(r.Context(), hdr)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, r, http.StatusNotFound, "header not found")
			return
		}
		writeErr(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	if h.Audit != nil {
		h.Audit(r, "update", "runtime_header", updated.Name, fmt.Sprintf(`{"bytes":%d}`, len(updated.Content)))
	}
	response.WriteJSON(w, http.StatusOK, updated)
}

func (h *Handler) DeleteHeader(w http.ResponseWriter, r *http.Request) {
	if h.Store == nil {
		writeErr(w, r, http.StatusServiceUnavailable, "store unavailable")
		return
	}
	name := strings.TrimSpace(r.PathValue("name"))
	if model.IsBuiltinHeaderName(name) {
		writeErr(w, r, http.StatusConflict, fmt.Sprintf("built-in runtime header %q is read-only", name))
		return
	}
	if err := model.ValidateCustomHeaderName(name); err != nil {
		writeErr(w, r, http.StatusUnprocessableEntity, err.Error())
		return
	}
	if err := h.Store.DeleteRuntimeHeader(r.Context(), name); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, r, http.StatusNotFound, "header not found")
			return
		}
		writeErr(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	if h.Audit != nil {
		h.Audit(r, "delete", "runtime_header", name, `{}`)
	}
	w.WriteHeader(http.StatusNoContent)
}
