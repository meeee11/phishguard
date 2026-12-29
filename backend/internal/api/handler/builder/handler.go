package builder

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"phishguard/internal/api/response"
	"phishguard/internal/api/shared"
	"phishguard/internal/crypto"
	"phishguard/internal/payload/build"
	"phishguard/internal/payload/model"
	"phishguard/internal/payload/proto"
	llmsvc "phishguard/internal/service/llm"
	"phishguard/internal/store"
	"phishguard/pkg/apperr"
)

type LLMResolver func(ctx context.Context, configID, modelOverride string) (llmsvc.Provider, store.LLMConfig, *apperr.AppError)

type Options struct {
	Store         store.Store
	BuildSvc      *build.Service
	Audit         shared.AuditFn
	LLM           LLMResolver
	AttachmentDir string
	ArtifactDir   string
}

type Handler struct {
	Options
	Keyring *crypto.BeaconKeyring
}

func New(opts Options) *Handler { return &Handler{Options: opts} }

func (h *Handler) SetKeyring(kr *crypto.BeaconKeyring) { h.Keyring = kr }

func writeErr(w http.ResponseWriter, r *http.Request, status int, msg string) {
	response.WriteJSON(w, status, map[string]any{"detail": msg, "error": msg})
}

func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	return decodeJSONLimit(w, r, dst, 4<<20)
}

func decodeJSONLimit(w http.ResponseWriter, r *http.Request, dst any, maxBytes int64) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBytes)).Decode(dst); err != nil {
		writeErr(w, r, http.StatusUnprocessableEntity, "invalid JSON body: "+err.Error())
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

func auditActor(r *http.Request) string {
	if user, ok := shared.ActorFromContext(r.Context()); ok && strings.TrimSpace(user.Username) != "" {
		return strings.TrimSpace(user.Username)
	}
	if user, ok := shared.InternalActorFromContext(r.Context()); ok && strings.TrimSpace(user.Username) != "" {
		return strings.TrimSpace(user.Username)
	}
	return ""
}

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

// ---- profile normalization / validation ----

func normalizeAndValidateProfile(kind string, raw json.RawMessage) (json.RawMessage, error) {
	if len(strings.TrimSpace(string(raw))) == 0 || string(raw) == "null" {
		return nil, fmt.Errorf("config is required")
	}
	var out json.RawMessage
	switch kind {
	case model.KindBehavior:
		var cfg model.BehaviorProfile
		if err := json.Unmarshal(raw, &cfg); err != nil {
			return nil, fmt.Errorf("decode behavior profile: %w", err)
		}
		model.NormalizeBehaviorProfile(&cfg)
		if err := model.ValidateBehaviorProfile(&cfg); err != nil {
			return nil, err
		}
		b, err := json.Marshal(cfg)
		if err != nil {
			return nil, err
		}
		out = b
	case model.KindTransport:
		var cfg model.TransportProfile
		if err := json.Unmarshal(raw, &cfg); err != nil {
			return nil, fmt.Errorf("decode transport profile: %w", err)
		}
		cfg.Builtin = false
		model.NormalizeTransportProfile(&cfg)
		if err := model.ValidateTransportProfile(&cfg); err != nil {
			return nil, err
		}
		b, err := json.Marshal(cfg)
		if err != nil {
			return nil, err
		}
		out = b
	case model.KindPackaging:
		var cfg model.PackagingProfile
		if err := json.Unmarshal(raw, &cfg); err != nil {
			return nil, fmt.Errorf("decode packaging profile: %w", err)
		}
		model.NormalizePackagingProfile(&cfg)
		if err := model.ValidatePackagingProfile(&cfg); err != nil {
			return nil, err
		}
		b, err := json.Marshal(cfg)
		if err != nil {
			return nil, err
		}
		out = b
	default:
		return nil, fmt.Errorf("unknown profile kind %q", kind)
	}
	if err := model.ValidateAgainstSchema(kind, out); err != nil {
		return nil, err
	}
	return out, nil
}

func validateRecipePayload(rec *model.BuildRecipe) error {
	model.NormalizeRecipe(rec)
	if err := model.ValidateRecipe(rec); err != nil {
		return err
	}
	schemaInput := struct {
		Name        string                `json:"name"`
		Description string                `json:"description,omitempty"`
		Arch        model.Arch            `json:"arch"`
		Refs        model.RecipeRefs      `json:"refs"`
		Endpoint    model.EndpointBinding `json:"endpoint"`
		OutputName  string                `json:"output_name,omitempty"`
	}{rec.Name, rec.Description, rec.Arch, rec.Refs, rec.Endpoint, rec.OutputName}
	raw, err := json.Marshal(schemaInput)
	if err != nil {
		return err
	}
	return model.ValidateAgainstSchema(model.KindRecipe, raw)
}

func profileKindParam(w http.ResponseWriter, r *http.Request) (string, bool) {
	kind := strings.TrimSpace(r.PathValue("kind"))
	if kind == "" {
		p := r.URL.Path
		switch {
		case strings.Contains(p, "/behavior-profiles"):
			kind = model.KindBehavior
		case strings.Contains(p, "/transport-profiles"):
			kind = model.KindTransport
		case strings.Contains(p, "/packaging-profiles"):
			kind = model.KindPackaging
		}
	}
	if kind != model.KindBehavior && kind != model.KindTransport && kind != model.KindPackaging {
		writeErr(w, r, http.StatusNotFound, "unknown profile kind")
		return "", false
	}
	return kind, true
}

type profileRequest struct {
	Name             string          `json:"name"`
	Description      string          `json:"description"`
	Config           json.RawMessage `json:"config"`
	ExpectedRevision int64           `json:"expected_revision"`
	Note             string          `json:"note"`
}

func (h *Handler) ListProfiles(w http.ResponseWriter, r *http.Request) {
	kind, ok := profileKindParam(w, r)
	if !ok {
		return
	}
	page, pageSize := shared.PageParams(r)
	items, total, err := h.Store.ListProfiles(r.Context(), kind, r.URL.Query().Get("q"), page, pageSize)
	if err != nil {
		writeErr(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	if kind == model.KindBehavior {
		for i := range items {
			items[i].Config = stripWorkspaceFileBytes(items[i].Config)
		}
	}
	response.WriteJSON(w, http.StatusOK, map[string]any{"data": items, "total": total, "page": page, "page_size": pageSize})
}

// stripWorkspaceFileBytes replaces inline file bytes in list responses with
// metadata summaries; GetProfile returns the full config for editing.
func stripWorkspaceFileBytes(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return raw
	}
	var bp model.BehaviorProfile
	if err := json.Unmarshal(raw, &bp); err != nil || len(bp.Files) == 0 {
		return raw
	}
	view := struct {
		SchemaVersion int                    `json:"schema_version"`
		CustomSource  string                 `json:"custom_source"`
		Compile       *model.CompileOptions  `json:"compile,omitempty"`
		Files         []workspaceListSummary `json:"files"`
	}{
		SchemaVersion: bp.SchemaVersion, CustomSource: bp.CustomSource, Compile: bp.Compile,
		Files: make([]workspaceListSummary, 0, len(bp.Files)),
	}
	for _, s := range model.WorkspaceFileSummaries(bp.Files) {
		view.Files = append(view.Files, workspaceListSummary{Path: s.Path, Size: s.Size, SHA256: s.SHA256, Role: s.Role})
	}
	b, err := json.Marshal(view)
	if err != nil {
		return raw
	}
	return b
}

type workspaceListSummary struct {
	Path   string `json:"path"`
	Size   int    `json:"size"`
	SHA256 string `json:"sha256"`
	Role   string `json:"role"`
}

func (h *Handler) CreateProfile(w http.ResponseWriter, r *http.Request) {
	kind, ok := profileKindParam(w, r)
	if !ok {
		return
	}
	var req profileRequest
	if !decodeProfileRequest(w, r, kind, &req) {
		return
	}
	if strings.TrimSpace(req.Name) == "" {
		writeErr(w, r, http.StatusUnprocessableEntity, "name is required")
		return
	}
	cfg, err := normalizeAndValidateProfile(kind, req.Config)
	if err != nil {
		writeErr(w, r, http.StatusUnprocessableEntity, err.Error())
		return
	}
	created, err := h.Store.CreateProfile(r.Context(), kind, model.ProfileRecord{
		Name: req.Name, Description: req.Description, ConfigJSON: string(cfg), SchemaVersion: model.SchemaVersion,
	}, req.Note, auditActor(r))
	if err != nil {
		writeErr(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	if h.Audit != nil {
		h.Audit(r, "create", kind+"_profile", created.ID, fmt.Sprintf(`{"name":%q}`, created.Name))
	}
	response.WriteJSON(w, http.StatusCreated, created)
}

func (h *Handler) GetProfile(w http.ResponseWriter, r *http.Request) {
	kind, ok := profileKindParam(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	var (
		p   model.ProfileRecord
		err error
	)
	if rev, perr := strconv.Atoi(strings.TrimSpace(r.URL.Query().Get("revision"))); perr == nil && rev > 0 {
		p, err = h.Store.GetProfileRevision(r.Context(), kind, id, rev)
	} else {
		p, err = h.Store.GetProfile(r.Context(), kind, id)
	}
	if err != nil {
		writeErr(w, r, http.StatusNotFound, kind+" profile not found")
		return
	}
	response.WriteJSON(w, http.StatusOK, p)
}

func (h *Handler) UpdateProfile(w http.ResponseWriter, r *http.Request) {
	kind, ok := profileKindParam(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	cur, err := h.Store.GetProfile(r.Context(), kind, id)
	if err != nil {
		writeErr(w, r, http.StatusNotFound, kind+" profile not found")
		return
	}
	var req profileRequest
	if !decodeProfileRequest(w, r, kind, &req) {
		return
	}
	if req.ExpectedRevision > 0 && req.ExpectedRevision != int64(cur.Revision) {
		writeErr(w, r, http.StatusConflict, fmt.Sprintf("revision conflict: current revision is %d", cur.Revision))
		return
	}
	if strings.TrimSpace(req.Name) == "" {
		writeErr(w, r, http.StatusUnprocessableEntity, "name is required")
		return
	}
	cfg, err := normalizeAndValidateProfile(kind, req.Config)
	if err != nil {
		writeErr(w, r, http.StatusUnprocessableEntity, err.Error())
		return
	}
	cur.Name, cur.Description, cur.ConfigJSON = req.Name, req.Description, string(cfg)
	updated, err := h.Store.UpdateProfile(r.Context(), kind, cur, int(req.ExpectedRevision), req.Note, auditActor(r))
	if err != nil {
		switch {
		case errors.Is(err, store.ErrRevisionConflict):
			writeErr(w, r, http.StatusConflict, fmt.Sprintf("revision conflict: profile was modified concurrently (current revision is %d)", cur.Revision))
		case errors.Is(err, store.ErrNotFound):
			writeErr(w, r, http.StatusNotFound, kind+" profile not found")
		default:
			writeErr(w, r, http.StatusUnprocessableEntity, err.Error())
		}
		return
	}
	if h.Audit != nil {
		h.Audit(r, "update", kind+"_profile", id, fmt.Sprintf(`{"name":%q,"revision":%d}`, updated.Name, updated.Revision))
	}
	response.WriteJSON(w, http.StatusOK, updated)
}

func (h *Handler) DeleteProfile(w http.ResponseWriter, r *http.Request) {
	kind, ok := profileKindParam(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	if err := h.Store.DeleteProfile(r.Context(), kind, id); err != nil {
		switch {
		case errors.Is(err, store.ErrNotFound):
			writeErr(w, r, http.StatusNotFound, kind+" profile not found")
		case errors.Is(err, store.ErrAgentProfileInUse), errors.Is(err, store.ErrDeliveryProfileInUse), errors.Is(err, store.ErrProfileInUse):
			writeErr(w, r, http.StatusConflict, err.Error())
		default:
			if strings.Contains(strings.ToLower(err.Error()), "builtin") {
				writeErr(w, r, http.StatusConflict, err.Error())
				return
			}
			writeErr(w, r, http.StatusInternalServerError, err.Error())
		}
		return
	}
	if h.Audit != nil {
		h.Audit(r, "delete", kind+"_profile", id, "{}")
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---- generic revision endpoints: /builder/{kind}/{id}/... ----

func revisionKindParam(w http.ResponseWriter, r *http.Request) (string, bool) {
	kind := strings.TrimSpace(r.PathValue("kind"))
	if !model.ValidKind(kind) {
		writeErr(w, r, http.StatusNotFound, "unknown resource kind")
		return "", false
	}
	return kind, true
}

func (h *Handler) ListRevisions(w http.ResponseWriter, r *http.Request) {
	kind, ok := revisionKindParam(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	page, pageSize := shared.PageParams(r)
	items, total, err := h.Store.ListRevisions(r.Context(), kind, id, page, pageSize)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, r, http.StatusNotFound, err.Error())
			return
		}
		writeErr(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	response.WriteJSON(w, http.StatusOK, map[string]any{"data": items, "total": total, "page": page, "page_size": pageSize})
}

func (h *Handler) GetRevision(w http.ResponseWriter, r *http.Request) {
	kind, ok := revisionKindParam(w, r)
	if !ok {
		return
	}
	rev, err := strconv.Atoi(strings.TrimSpace(r.PathValue("rev")))
	if err != nil || rev < 1 {
		writeErr(w, r, http.StatusUnprocessableEntity, "invalid revision")
		return
	}
	item, err := h.Store.GetRevision(r.Context(), kind, r.PathValue("id"), rev)
	if err != nil {
		writeErr(w, r, http.StatusNotFound, "revision not found")
		return
	}
	response.WriteJSON(w, http.StatusOK, item)
}

func (h *Handler) DiffRevisions(w http.ResponseWriter, r *http.Request) {
	kind, ok := revisionKindParam(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	fromRev, ferr := strconv.Atoi(strings.TrimSpace(r.URL.Query().Get("from")))
	toRev, terr := strconv.Atoi(strings.TrimSpace(r.URL.Query().Get("to")))
	if ferr != nil || terr != nil || fromRev < 1 || toRev < 1 {
		writeErr(w, r, http.StatusUnprocessableEntity, "from and to revisions are required")
		return
	}
	from, err := h.Store.GetRevision(r.Context(), kind, id, fromRev)
	if err != nil {
		writeErr(w, r, http.StatusNotFound, "from revision not found")
		return
	}
	to, err := h.Store.GetRevision(r.Context(), kind, id, toRev)
	if err != nil {
		writeErr(w, r, http.StatusNotFound, "to revision not found")
		return
	}
	changes, err := model.DiffJSON([]byte(from.ConfigJSON), []byte(to.ConfigJSON))
	if err != nil {
		writeErr(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	if changes == nil {
		changes = []model.JSONChange{}
	}
	response.WriteJSON(w, http.StatusOK, map[string]any{
		"kind": kind, "id": id, "from": fromRev, "to": toRev, "changes": changes,
	})
}

type restoreRequest struct {
	Revision int    `json:"revision"`
	Note     string `json:"note"`
}

func (h *Handler) RestoreRevision(w http.ResponseWriter, r *http.Request) {
	kind, ok := revisionKindParam(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	var req restoreRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Revision < 1 {
		writeErr(w, r, http.StatusUnprocessableEntity, "revision is required")
		return
	}
	note := strings.TrimSpace(req.Note)
	if note == "" {
		note = fmt.Sprintf("restore from r%d", req.Revision)
	}
	if kind == model.KindRecipe {
		hist, err := h.Store.GetRecipeRevision(r.Context(), id, req.Revision)
		if err != nil {
			writeErr(w, r, http.StatusNotFound, "revision not found")
			return
		}
		cur, err := h.Store.GetRecipe(r.Context(), id)
		if err != nil {
			writeErr(w, r, http.StatusNotFound, "recipe not found")
			return
		}
		hist.ID, hist.CreatedAt, hist.Revision = cur.ID, cur.CreatedAt, cur.Revision
		if err := validateRecipePayload(&hist); err != nil {
			writeErr(w, r, http.StatusUnprocessableEntity, err.Error())
			return
		}
		if err := h.BuildSvc.ValidateRecipeForSave(r.Context(), hist); err != nil {
			writeErr(w, r, http.StatusUnprocessableEntity, err.Error())
			return
		}
		updated, err := h.Store.UpdateRecipe(r.Context(), hist, cur.Revision, note, auditActor(r))
		if err != nil {
			if errors.Is(err, store.ErrRevisionConflict) {
				writeErr(w, r, http.StatusConflict, "revision conflict: recipe was modified concurrently")
				return
			}
			writeErr(w, r, http.StatusUnprocessableEntity, err.Error())
			return
		}
		if h.Audit != nil {
			h.Audit(r, "restore", "recipe", id, fmt.Sprintf(`{"revision":%d}`, updated.Revision))
		}
		response.WriteJSON(w, http.StatusOK, updated)
		return
	}
	histRev, err := h.Store.GetRevision(r.Context(), kind, id, req.Revision)
	if err != nil {
		writeErr(w, r, http.StatusNotFound, "revision not found")
		return
	}
	if _, verr := normalizeAndValidateProfile(kind, json.RawMessage(histRev.ConfigJSON)); verr != nil {
		writeErr(w, r, http.StatusUnprocessableEntity, "stored revision is invalid under current schema: "+verr.Error())
		return
	}
	rec, err := h.Store.RestoreProfile(r.Context(), kind, id, req.Revision, note, auditActor(r))
	if err != nil {
		switch {
		case errors.Is(err, store.ErrNotFound):
			writeErr(w, r, http.StatusNotFound, "revision not found")
		case errors.Is(err, store.ErrRevisionConflict):
			writeErr(w, r, http.StatusConflict, "revision conflict: profile was modified concurrently")
		default:
			if strings.Contains(strings.ToLower(err.Error()), "builtin") {
				writeErr(w, r, http.StatusConflict, err.Error())
				return
			}
			writeErr(w, r, http.StatusUnprocessableEntity, err.Error())
		}
		return
	}
	if h.Audit != nil {
		h.Audit(r, "restore", kind+"_profile", id, fmt.Sprintf(`{"revision":%d}`, rec.Revision))
	}
	response.WriteJSON(w, http.StatusOK, rec)
}

// ---- recipes ----

type recipeRequest struct {
	Name             string                `json:"name"`
	Description      string                `json:"description"`
	Revision         int                   `json:"revision,omitempty"`
	Arch             string                `json:"arch"`
	Refs             model.RecipeRefs      `json:"refs"`
	Endpoint         model.EndpointBinding `json:"endpoint"`
	OutputName       string                `json:"output_name"`
	ExpectedRevision int64                 `json:"expected_revision"`
	Note             string                `json:"note"`
}

func (h *Handler) ListRecipes(w http.ResponseWriter, r *http.Request) {
	page, pageSize := shared.PageParams(r)
	items, total, err := h.Store.ListRecipes(r.Context(), r.URL.Query().Get("q"), page, pageSize)
	if err != nil {
		writeErr(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	response.WriteJSON(w, http.StatusOK, map[string]any{"data": items, "total": total, "page": page, "page_size": pageSize})
}

func (h *Handler) CreateRecipe(w http.ResponseWriter, r *http.Request) {
	var req recipeRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	recipe := model.BuildRecipe{
		Name: req.Name, Description: req.Description, Arch: model.Arch(strings.TrimSpace(req.Arch)),
		Refs: req.Refs, Endpoint: req.Endpoint, OutputName: req.OutputName,
	}
	if err := validateRecipePayload(&recipe); err != nil {
		writeErr(w, r, http.StatusUnprocessableEntity, err.Error())
		return
	}
	if err := h.BuildSvc.ValidateRecipeForSave(r.Context(), recipe); err != nil {
		writeErr(w, r, http.StatusUnprocessableEntity, err.Error())
		return
	}
	created, err := h.Store.CreateRecipe(r.Context(), recipe, req.Note, auditActor(r))
	if err != nil {
		writeErr(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	if h.Audit != nil {
		h.Audit(r, "create", "build_recipe", created.ID, fmt.Sprintf(`{"name":%q}`, created.Name))
	}
	response.WriteJSON(w, http.StatusCreated, created)
}

func (h *Handler) GetRecipe(w http.ResponseWriter, r *http.Request) {
	b, err := h.Store.GetRecipe(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, r, http.StatusNotFound, "recipe not found")
		return
	}
	if rev, perr := strconv.Atoi(strings.TrimSpace(r.URL.Query().Get("revision"))); perr == nil && rev > 0 {
		hist, herr := h.Store.GetRecipeRevision(r.Context(), b.ID, rev)
		if herr != nil {
			writeErr(w, r, http.StatusNotFound, "recipe revision not found")
			return
		}
		response.WriteJSON(w, http.StatusOK, hist)
		return
	}
	response.WriteJSON(w, http.StatusOK, b)
}

func (h *Handler) UpdateRecipe(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	cur, err := h.Store.GetRecipe(r.Context(), id)
	if err != nil {
		writeErr(w, r, http.StatusNotFound, "recipe not found")
		return
	}
	var req recipeRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.ExpectedRevision > 0 && req.ExpectedRevision != int64(cur.Revision) {
		writeErr(w, r, http.StatusConflict, fmt.Sprintf("revision conflict: current revision is %d", cur.Revision))
		return
	}
	// Explicitly preserve each omitted ref field; never silently upgrade pins
	// or drop a custom transport when only other refs are provided.
	refs := cur.Refs
	if strings.TrimSpace(req.Refs.Behavior.ID) != "" {
		refs.Behavior = req.Refs.Behavior
	}
	if strings.TrimSpace(req.Refs.Packaging.ID) != "" {
		refs.Packaging = req.Refs.Packaging
	}
	if req.Refs.Transport != nil {
		refs.Transport = req.Refs.Transport
	}
	cur.Name, cur.Description = req.Name, req.Description
	if arch := model.Arch(strings.TrimSpace(req.Arch)); arch != "" {
		cur.Arch = arch
	} else if cur.Arch == "" {
		cur.Arch = model.ArchX64
	}
	cur.Refs = refs
	cur.Endpoint = req.Endpoint
	cur.OutputName = req.OutputName
	if err := validateRecipePayload(&cur); err != nil {
		writeErr(w, r, http.StatusUnprocessableEntity, err.Error())
		return
	}
	if err := h.BuildSvc.ValidateRecipeForSave(r.Context(), cur); err != nil {
		writeErr(w, r, http.StatusUnprocessableEntity, err.Error())
		return
	}
	updated, err := h.Store.UpdateRecipe(r.Context(), cur, int(req.ExpectedRevision), req.Note, auditActor(r))
	if err != nil {
		if errors.Is(err, store.ErrRevisionConflict) {
			writeErr(w, r, http.StatusConflict, "revision conflict: recipe was modified concurrently")
			return
		}
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, r, http.StatusNotFound, "recipe not found")
			return
		}
		writeErr(w, r, http.StatusUnprocessableEntity, err.Error())
		return
	}
	if h.Audit != nil {
		h.Audit(r, "update", "build_recipe", id, fmt.Sprintf(`{"name":%q,"revision":%d}`, updated.Name, updated.Revision))
	}
	response.WriteJSON(w, http.StatusOK, updated)
}

func (h *Handler) DeleteRecipe(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := h.Store.DeleteRecipe(r.Context(), id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, r, http.StatusNotFound, "recipe not found")
			return
		}
		if errors.Is(err, store.ErrBuildRecipeInUse) {
			writeErr(w, r, http.StatusConflict, err.Error())
			return
		}
		writeErr(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	if h.Audit != nil {
		h.Audit(r, "delete", "build_recipe", id, "{}")
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---- build / check ----

type buildRequest struct {
	RecipeID     string `json:"recipe_id"`
	ListenerID   string `json:"listener_id"`
	CallbackHost string `json:"callback_host"`
	CallbackPort int    `json:"callback_port"`
	CampaignID   string `json:"campaign_id"`
	TargetID     string `json:"target_id"`
	TargetLabel  string `json:"target_label"`
	Source       string `json:"source"`
	OutputName   string `json:"output_name"`
	ExpiresInSec int    `json:"expires_in_sec"`
}

func (h *Handler) Build(w http.ResponseWriter, r *http.Request) {
	var req buildRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
	defer cancel()
	res, err := h.BuildSvc.Build(ctx, build.BuildRequest{
		RecipeID: req.RecipeID, ListenerID: req.ListenerID, CallbackHost: req.CallbackHost,
		CallbackPort: req.CallbackPort, CampaignID: req.CampaignID, TargetID: req.TargetID,
		TargetLabel: req.TargetLabel, Source: req.Source, OutputName: req.OutputName,
		ExpiresInSec: req.ExpiresInSec,
	})
	if err != nil {
		writeErr(w, r, http.StatusUnprocessableEntity, err.Error())
		return
	}
	source := strings.TrimSpace(req.Source)
	if source == "" {
		source = "manual"
	}
	artifactStored := false
	if source == "manual" {
		artifactStored = h.persistArtifact(res.PayloadID, res.Data)
	}
	if h.Audit != nil {
		h.Audit(r, "build", "artifact_build", res.BuildID, fmt.Sprintf(`{"recipe":%q,"payload_id":%q,"output":%q,"hit_tier":%q}`, req.RecipeID, res.PayloadID, res.Filename, res.HitTier))
	}
	if r.URL.Query().Get("meta") == "1" {
		manifest := any(json.RawMessage(res.ManifestJSON))
		if !json.Valid([]byte(res.ManifestJSON)) {
			manifest = res.ManifestJSON
		}
		artifactPath := "/api/builder/payloads/" + res.PayloadID + "/artifact"
		if base, ok := strings.CutSuffix(r.URL.Path, "/builder/build"); ok {
			artifactPath = base + "/builder/payloads/" + res.PayloadID + "/artifact"
		}
		response.WriteJSON(w, http.StatusOK, map[string]any{
			"build_id": res.BuildID, "payload_id": res.PayloadID, "recipe_id": res.RecipeID,
			"filename": res.Filename, "output_kind": res.OutputKind, "build_kind": res.BuildKind,
			"sha256": res.SHA256, "duration_ms": res.DurationMs, "manifest": manifest,
			"hit_tier":               res.HitTier,
			"artifact_stored":        artifactStored,
			"artifact_download_path": artifactPath,
		})
		return
	}
	w.Header().Set("Content-Type", contentTypeForKind(res.OutputKind, res.Filename))
	w.Header().Set("Content-Disposition", contentDispositionFilename(res.Filename))
	w.Header().Set("X-Build-Id", res.BuildID)
	w.Header().Set("X-Payload-Id", res.PayloadID)
	w.Header().Set("X-Artifact-Sha256", res.SHA256)
	w.Header().Set("X-Build-Kind", res.BuildKind)
	w.Header().Set("X-Build-Duration-Ms", fmt.Sprintf("%d", res.DurationMs))
	w.Header().Set("X-Build-Hit-Tier", res.HitTier)
	w.Header().Set("X-Artifact-Filename-B64", base64.StdEncoding.EncodeToString([]byte(res.Filename)))
	w.Header().Set("X-Deliverable-Manifest-B64", base64.StdEncoding.EncodeToString([]byte(res.ManifestJSON)))
	if res.Password != "" {
		w.Header().Set("X-Artifact-Password-B64", base64.StdEncoding.EncodeToString([]byte(res.Password)))
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(res.Data)
}

func contentTypeForKind(kind, filename string) string {
	if kind == "zip" {
		return "application/zip"
	}
	if ct := mime.TypeByExtension(filepath.Ext(filename)); ct != "" {
		return ct
	}
	if kind == "exe" {
		return "application/vnd.microsoft.portable-executable"
	}
	return "application/octet-stream"
}

func contentDispositionFilename(name string) string {
	return mime.FormatMediaType("attachment", map[string]string{"filename": name})
}

func (h *Handler) Check(w http.ResponseWriter, r *http.Request) {
	var req buildRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if len(strings.TrimSpace(req.TargetLabel)) > 512 {
		response.WriteJSON(w, http.StatusOK, map[string]any{"ok": false, "error": "target_label exceeds 512-byte limit"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	rb, err := h.BuildSvc.ResolveBuild(ctx, build.BuildRequest{
		RecipeID: req.RecipeID, ListenerID: req.ListenerID, CallbackHost: req.CallbackHost,
		CallbackPort: req.CallbackPort, CampaignID: req.CampaignID, TargetID: req.TargetID,
		TargetLabel: req.TargetLabel, OutputName: req.OutputName,
	})
	if err != nil {
		response.WriteJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	if err := h.BuildSvc.CheckResolved(ctx, rb); err != nil {
		response.WriteJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	tier := h.BuildSvc.PeekCache(rb)
	resp := map[string]any{
		"ok": true, "callback_host": rb.ServerHost, "callback_port": rb.ServerPort,
		"arch": rb.Arch, "key_id": rb.KeyID, "output_name": rb.OutputName,
		"behavior_revision": rb.BehaviorRecord.Revision, "transport_revision": rb.TransportRecord.Revision,
		"packaging_revision": rb.PackagingRecord.Revision,
		"recipe_revision":    rb.Recipe.Revision,
		"cache_tier":         tier, "estimated_hit_tier": tier, "cache_warm": tier != "none",
	}
	p50Stages, p50Total := h.buildStageP50(r.Context(), rb.Recipe.ID)
	resp["p50_stage_ms"] = p50Stages
	resp["p50_total_ms"] = p50Total
	response.WriteJSON(w, http.StatusOK, resp)
}

// buildStageP50 computes median stage durations over recent successful builds
// of the same recipe for the read-only build-plan preview.
func (h *Handler) buildStageP50(ctx context.Context, recipeID string) (map[string]int64, int64) {
	recs, _, err := h.Store.ListBuildRecords(ctx, recipeID, "success", "", 1, 50)
	if err != nil || len(recs) == 0 {
		return map[string]int64{}, 0
	}
	stages := map[string][]int64{}
	var totals []int64
	for _, rec := range recs {
		if rec.DurationMs > 0 {
			totals = append(totals, rec.DurationMs)
		}
		var m map[string]int64
		if json.Unmarshal([]byte(rec.StageTimingsJSON), &m) != nil {
			continue
		}
		for k, v := range m {
			if v >= 0 {
				stages[k] = append(stages[k], v)
			}
		}
	}
	out := map[string]int64{}
	for k, vals := range stages {
		out[k] = medianInt64(vals)
	}
	return out, medianInt64(totals)
}

func medianInt64(vals []int64) int64 {
	if len(vals) == 0 {
		return 0
	}
	sort.Slice(vals, func(i, j int) bool { return vals[i] < vals[j] })
	n := len(vals)
	if n%2 == 1 {
		return vals[n/2]
	}
	return (vals[n/2-1] + vals[n/2]) / 2
}

// ---- builds / payloads ----

func (h *Handler) ListBuilds(w http.ResponseWriter, r *http.Request) {
	page, pageSize := shared.PageParams(r)
	q := r.URL.Query()
	items, total, err := h.Store.ListBuildRecords(r.Context(), q.Get("recipe_id"), q.Get("result"), q.Get("build_kind"), page, pageSize)
	if err != nil {
		writeErr(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	response.WriteJSON(w, http.StatusOK, map[string]any{"data": items, "total": total, "page": page, "page_size": pageSize})
}

func (h *Handler) GetBuild(w http.ResponseWriter, r *http.Request) {
	b, err := h.Store.GetBuildRecord(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, r, http.StatusNotFound, "build record not found")
		return
	}
	response.WriteJSON(w, http.StatusOK, b)
}

func (h *Handler) ListPayloads(w http.ResponseWriter, r *http.Request) {
	page, pageSize := shared.PageParams(r)
	items, total, err := h.Store.ListIssuedPayloads(r.Context(), r.URL.Query().Get("campaign_id"), page, pageSize)
	if err != nil {
		writeErr(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	response.WriteJSON(w, http.StatusOK, map[string]any{"data": items, "total": total, "page": page, "page_size": pageSize})
}

func (h *Handler) GetPayload(w http.ResponseWriter, r *http.Request) {
	p, err := h.Store.GetIssuedPayload(r.Context(), r.PathValue("payloadId"))
	if err != nil {
		writeErr(w, r, http.StatusNotFound, "payload not found")
		return
	}
	response.WriteJSON(w, http.StatusOK, p)
}

func validArtifactPayloadID(id string) bool {
	if len(id) != 32 {
		return false
	}
	allZero := true
	for _, c := range id {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
		if c != '0' {
			allZero = false
		}
	}
	return !allZero
}

func (h *Handler) persistArtifact(payloadID string, data []byte) bool {
	if strings.TrimSpace(h.ArtifactDir) == "" || len(data) == 0 || !validArtifactPayloadID(payloadID) {
		return false
	}
	if err := os.MkdirAll(h.ArtifactDir, 0o700); err != nil {
		return false
	}
	tmp, err := os.CreateTemp(h.ArtifactDir, ".artifact-*")
	if err != nil {
		return false
	}
	tmpPath := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpPath) }
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		cleanup()
		return false
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return false
	}
	finalPath := filepath.Join(h.ArtifactDir, payloadID)
	if err := os.Rename(tmpPath, finalPath); err != nil {
		cleanup()
		return false
	}
	h.pruneArtifacts()
	return true
}

func (h *Handler) pruneArtifacts() {
	const (
		maxArtifactFiles = 256
		maxArtifactBytes = 512 << 20
	)
	if strings.TrimSpace(h.ArtifactDir) == "" {
		return
	}
	entries, err := os.ReadDir(h.ArtifactDir)
	if err != nil {
		return
	}
	type item struct {
		path string
		size int64
		mod  time.Time
	}
	var items []item
	var total int64
	for _, ent := range entries {
		if ent.IsDir() || strings.HasPrefix(ent.Name(), ".") {
			continue
		}
		info, ierr := ent.Info()
		if ierr != nil {
			continue
		}
		items = append(items, item{
			path: filepath.Join(h.ArtifactDir, ent.Name()),
			size: info.Size(),
			mod:  info.ModTime(),
		})
		total += info.Size()
	}
	if len(items) <= maxArtifactFiles && total <= maxArtifactBytes {
		return
	}
	sort.Slice(items, func(i, j int) bool { return items[i].mod.Before(items[j].mod) })
	remaining := len(items)
	for _, it := range items {
		if remaining <= maxArtifactFiles && total <= maxArtifactBytes {
			break
		}
		if os.Remove(it.path) == nil {
			total -= it.size
			remaining--
		}
	}
}

func (h *Handler) DownloadPayloadArtifact(w http.ResponseWriter, r *http.Request) {
	pid := r.PathValue("payloadId")
	if !validArtifactPayloadID(pid) {
		writeErr(w, r, http.StatusBadRequest, "invalid payload_id")
		return
	}
	p, err := h.Store.GetIssuedPayload(r.Context(), pid)
	if err != nil {
		writeErr(w, r, http.StatusNotFound, "payload not found")
		return
	}
	if strings.TrimSpace(h.ArtifactDir) == "" {
		writeErr(w, r, http.StatusNotFound, "artifact is not available for download")
		return
	}
	f, err := os.Open(filepath.Join(h.ArtifactDir, pid))
	if err != nil {
		writeErr(w, r, http.StatusNotFound, "artifact is not stored for this payload")
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.IsDir() {
		writeErr(w, r, http.StatusNotFound, "artifact is not stored for this payload")
		return
	}
	name := p.ArtifactFilename
	if strings.TrimSpace(name) == "" {
		name = "artifact.bin"
	}
	w.Header().Set("Content-Type", contentTypeForKind(p.OutputKind, name))
	w.Header().Set("Content-Disposition", contentDispositionFilename(name))
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, name, info.ModTime(), f)
}

// ---- AI: structured profile drafts + legacy source generation ----

type generateSourceRequest struct {
	Prompt         string   `json:"prompt"`
	ConfigID       string   `json:"config_id"`
	Model          string   `json:"model"`
	WorkspacePaths []string `json:"workspace_paths,omitempty"`
}

const generateSourcePrompt = `Generate a single C++17 source file for the PHISHGUARD v4 exercise runtime (Windows, MinGW-w64, authorized security-awareness exercises only).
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

type aiDraftRequest struct {
	Kind     string          `json:"kind"`
	Prompt   string          `json:"prompt"`
	Current  json.RawMessage `json:"current,omitempty"`
	ConfigID string          `json:"config_id,omitempty"`
	Model    string          `json:"model,omitempty"`
}

func (h *Handler) AIDraft(w http.ResponseWriter, r *http.Request) {
	var req aiDraftRequest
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
	system := fmt.Sprintf("You generate PHISHGUARD v4 configuration JSON for kind=%s. "+
		"Return ONLY a JSON object that validates against the provided JSON Schema. No markdown fences, no prose.\n"+
		"JSON Schema:\n%s\n", req.Kind, string(schema))
	user := req.Prompt
	if len(bytesTrim(req.Current)) > 0 {
		user += "\n\nCurrent draft to modify:\n" + string(req.Current)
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
		raw := extractJSONObject(resp.Content)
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

func bytesTrim(raw json.RawMessage) []byte {
	return []byte(strings.TrimSpace(string(raw)))
}

func extractJSONObject(content string) string {
	s := strings.TrimSpace(content)
	if idx := strings.Index(s, "```"); idx >= 0 {
		// Strip fenced block if present.
		rest := s[idx+3:]
		if nl := strings.IndexByte(rest, '\n'); nl >= 0 {
			rest = rest[nl+1:]
		}
		if end := strings.Index(rest, "```"); end >= 0 {
			s = rest[:end]
		}
	}
	s = strings.TrimSpace(s)
	start := strings.IndexByte(s, '{')
	end := strings.LastIndexByte(s, '}')
	if start >= 0 && end > start {
		return s[start : end+1]
	}
	return s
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
