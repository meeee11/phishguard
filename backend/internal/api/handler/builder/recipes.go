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
	"phishguard/internal/api/dto"
	"phishguard/internal/api/response"
	"phishguard/internal/api/shared"
	"phishguard/internal/payload/build"
	"phishguard/internal/payload/model"
	"phishguard/internal/payload/proto"
	"phishguard/internal/store"
	"phishguard/internal/util"
	"sort"
	"strconv"
	"strings"
	"time"
)

// ---- recipes ----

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
	var req dto.SaveRecipeRequest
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
	id := r.PathValue("id")
	if rev, perr := strconv.Atoi(strings.TrimSpace(r.URL.Query().Get("revision"))); perr == nil && rev > 0 {
		hist, herr := h.Store.GetRecipeRevision(r.Context(), id, rev)
		if herr != nil {
			writeErr(w, r, http.StatusNotFound, "recipe revision not found")
			return
		}
		response.WriteJSON(w, http.StatusOK, hist)
		return
	}
	b, err := h.Store.GetRecipe(r.Context(), id)
	if err != nil {
		writeErr(w, r, http.StatusNotFound, "recipe not found")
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
	var req dto.SaveRecipeRequest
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

func (h *Handler) Build(w http.ResponseWriter, r *http.Request) {
	var req dto.BuilderBuildRequest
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
	w.Header().Set("Content-Disposition", response.AttachmentFilename(res.Filename))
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

func (h *Handler) Check(w http.ResponseWriter, r *http.Request) {
	var req dto.BuilderBuildRequest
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
		"cache_tier":         tier, "cache_warm": tier != "none",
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

func (h *Handler) ListPayloads(w http.ResponseWriter, r *http.Request) {
	page, pageSize := shared.PageParams(r)
	items, total, err := h.Store.ListIssuedPayloads(r.Context(), r.URL.Query().Get("campaign_id"), page, pageSize)
	if err != nil {
		writeErr(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	response.WriteJSON(w, http.StatusOK, map[string]any{"data": items, "total": total, "page": page, "page_size": pageSize})
}

func (h *Handler) persistArtifact(payloadID string, data []byte) bool {
	if strings.TrimSpace(h.ArtifactDir) == "" || len(data) == 0 || !proto.ValidPayloadID(payloadID) {
		return false
	}
	if err := util.WriteFileAtomic(h.ArtifactDir, payloadID, ".artifact-*", data); err != nil {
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
	h.artifactMu.Lock()
	defer h.artifactMu.Unlock()
	util.PruneDirLRU(h.ArtifactDir, maxArtifactFiles, maxArtifactBytes, func(ent os.DirEntry) bool {
		return !strings.HasPrefix(ent.Name(), ".")
	})
}

func (h *Handler) DownloadPayloadArtifact(w http.ResponseWriter, r *http.Request) {
	pid := r.PathValue("payloadId")
	if !proto.ValidPayloadID(pid) {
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
	w.Header().Set("Content-Disposition", response.AttachmentFilename(name))
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, name, info.ModTime(), f)
}
