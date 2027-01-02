package builder

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"phishguard/internal/api/handler/crud"
	"phishguard/internal/api/response"
	"phishguard/internal/api/shared"
	"phishguard/internal/crypto"
	"phishguard/internal/payload/build"
	"phishguard/internal/payload/model"
	"phishguard/internal/payload/proto"
	llmsvc "phishguard/internal/service/llm"
	"phishguard/internal/store"
	"phishguard/pkg/apperr"
	"sync"
)

type LLMResolver func(ctx context.Context, configID, modelOverride string) (llmsvc.Provider, store.LLMConfig, *apperr.AppError)

type Options struct {
	Store       store.Store
	BuildSvc    *build.Service
	Audit       shared.AuditFn
	LLM         LLMResolver
	ArtifactDir string
}

type Handler struct {
	Options
	Keyring    *crypto.BeaconKeyring
	artifactMu sync.Mutex
}

func New(opts Options) *Handler { return &Handler{Options: opts} }

func (h *Handler) SetKeyring(kr *crypto.BeaconKeyring) { h.Keyring = kr }

func writeErr(w http.ResponseWriter, r *http.Request, status int, msg string) {
	var ae *apperr.AppError
	switch status {
	case http.StatusNotFound:
		ae = apperr.NewNotFound(msg)
	case http.StatusConflict:
		ae = apperr.NewConflict(msg)
	case http.StatusPreconditionFailed:
		ae = apperr.NewPrecondition(msg)
	case http.StatusUnprocessableEntity:
		ae = apperr.NewValidation(msg)
	case http.StatusBadRequest:
		ae = apperr.NewValidation(msg)
		ae.HTTP = http.StatusBadRequest
	case http.StatusServiceUnavailable:
		ae = apperr.NewServiceUnavailable(msg)
	case http.StatusBadGateway:
		ae = apperr.NewServiceUnavailable(msg)
		ae.HTTP = http.StatusBadGateway
	default:
		ae = apperr.NewInternal("builder handler error", errors.New(msg))
	}
	response.WriteAppError(w, r, ae)
}

func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	return decodeJSONLimit(w, r, dst, 4<<20)
}

func decodeJSONLimit(w http.ResponseWriter, r *http.Request, dst any, maxBytes int64) bool {
	if r.Body != nil {
		r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
	}
	if err := crud.Decode(r, dst); err != nil {
		response.WriteAppError(w, r, err)
		return false
	}
	return true
}

func decodeProfileRequest(w http.ResponseWriter, r *http.Request, kind string, dst any) bool {
	limit := int64(4 << 20)
	if kind == model.KindBehavior {
		// Inline workspace files are base64-encoded in JSON; allow up to 24 MiB
		// (still below the global 32 MiB body middleware limit).
		limit = 24 << 20
	}
	return decodeJSONLimit(w, r, dst, limit)
}

func auditActor(r *http.Request) string { return shared.ActorName(r.Context(), "") }

// ---- catalog / schema / toolchain ----

func (h *Handler) Catalog(w http.ResponseWriter, r *http.Request) {
	response.WriteJSON(w, http.StatusOK, map[string]any{
		"runtime_version":     build.RuntimeVersion,
		"codecs":              proto.CodecIDs(),
		"transports":          []string{"https_post"},
		"delivery_node_types": []string{"executable", "document", "text", "shortcut"},
		"delivery_containers": []string{"none", "zip"},
		"zip_encryptions":     []string{"none", "aes256"},
		"builtin_transports":  model.BuiltinTransportProfiles(),
	})
}

func (h *Handler) Schema(w http.ResponseWriter, r *http.Request) {
	kind := r.PathValue("kind")
	schema, err := model.SchemaForKind(kind)
	if err != nil {
		writeErr(w, r, http.StatusNotFound, err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(schema)
}

func (h *Handler) Toolchain(w http.ResponseWriter, r *http.Request) {
	response.WriteJSON(w, http.StatusOK, map[string]any{
		"architectures": h.BuildSvc.Compiler().CheckToolchain(),
	})
}

func (h *Handler) Defaults(w http.ResponseWriter, r *http.Request) {
	behavior, packaging := model.DefaultProfiles()
	transport := model.BuiltinTransportProfiles()[0]
	recipe := model.BuildRecipe{
		Name: "默认配方", Arch: model.ArchX64,
		Refs:       model.RecipeRefs{Behavior: model.ResourceRef{Pin: "latest"}, Packaging: model.ResourceRef{Pin: "latest"}},
		OutputName: "report.exe",
	}
	ab, _ := json.MarshalIndent(behavior, "", "  ")
	tb, _ := json.MarshalIndent(transport, "", "  ")
	pb, _ := json.MarshalIndent(packaging, "", "  ")
	rb, _ := json.MarshalIndent(recipe, "", "  ")
	response.WriteJSON(w, http.StatusOK, map[string]any{
		"behavior_profile":   json.RawMessage(ab),
		"transport_profile":  json.RawMessage(tb),
		"packaging_profile":  json.RawMessage(pb),
		"recipe":             json.RawMessage(rb),
		"builtin_transports": model.BuiltinTransportProfiles(),
	})
}
