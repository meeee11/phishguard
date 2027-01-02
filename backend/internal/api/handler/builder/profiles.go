package builder

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"phishguard/internal/api/dto"
	"phishguard/internal/api/response"
	"phishguard/internal/api/shared"
	"phishguard/internal/payload/model"
	"phishguard/internal/store"
	"strconv"
	"strings"
)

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
		case errors.Is(err, store.ErrProfileInUse):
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

func (h *Handler) RestoreRevision(w http.ResponseWriter, r *http.Request) {
	kind, ok := revisionKindParam(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	var req dto.BuilderRestoreRequest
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
