package builder

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fishtool/internal/crypto"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"fishtool/internal/api/response"
	"fishtool/internal/api/shared"
	domainagent "fishtool/internal/domain/agent"
	"fishtool/internal/peutil"
	"fishtool/internal/service/artifactbuild"
	llmsvc "fishtool/internal/service/llm"
	"fishtool/internal/store"
	"fishtool/pkg/apperr"
)

type LLMResolver func(ctx context.Context, configID, modelOverride string) (llmsvc.Provider, store.LLMConfig, *apperr.AppError)

type Options struct {
	Store         store.Store
	BuildSvc      *artifactbuild.Service
	PE            *peutil.Service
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
	response.WriteJSON(w, status, map[string]any{"error": msg})
}

func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(dst); err != nil {
		writeErr(w, r, http.StatusUnprocessableEntity, "invalid JSON body: "+err.Error())
		return false
	}
	return true
}

// ---- catalog / toolchain ----

func (h *Handler) Catalog(w http.ResponseWriter, r *http.Request) {
	c := h.BuildSvc.Catalog()
	response.WriteJSON(w, http.StatusOK, map[string]any{
		"modules":             c.StaticModules(),
		"actions":             c.Actions(),
		"runtime_version":     artifactbuild.RuntimeVersion,
		"body_formats":        []string{"json", "form", "ndjson", "multipart"},
		"wire_transports":     []string{"https_post"},
		"wire_artifact_modes": []string{"separate", "multipart"},
		"delivery_node_types": []string{"executable", "document", "text", "shortcut"},
		"delivery_containers": []string{"none", "zip"},
		"zip_encryptions":     []string{"none", "aes256"},
	})
}

func (h *Handler) Toolchain(w http.ResponseWriter, r *http.Request) {
	response.WriteJSON(w, http.StatusOK, map[string]any{
		"architectures": h.BuildSvc.Compiler().CheckToolchain(),
	})
}

func (h *Handler) Defaults(w http.ResponseWriter, r *http.Request) {
	agentExample := domainagent.AgentProfileConfig{
		SchemaVersion: 1, Arch: domainagent.ArchX64,
		Modules: []domainagent.ModuleInstance{
			{ID: "identity", Type: "system.identity", Fields: []string{"hostname", "username", "domain"}},
			{ID: "os", Type: "system.os", Fields: []string{"os_version", "os_major", "os_build", "uptime_seconds"}},
			{ID: "network", Type: "system.network", Fields: []string{"mac_addresses", "internal_ips"}},
			{ID: "screen", Type: "screen.capture", Params: json.RawMessage(`{"format":"jpeg","quality":75,"monitors":"all"}`)},
		},
		Actions: []domainagent.Action{
			{Type: "wait", Params: json.RawMessage(`{"ms":1000}`)},
			{Type: "collect", Params: json.RawMessage(`{"instances":["identity","os","network"]}`)},
			{Type: "collect", Params: json.RawMessage(`{"instances":["screen"]}`)},
			{Type: "send", Params: json.RawMessage(`{"what":"both"}`)},
			{Type: "exit", Params: json.RawMessage(`{"code":0}`)},
		},
		Wire: domainagent.WireProfile{
			Transport: "https_post", Method: "POST", Path: "/",
			ContentType: "application/json", BodyFormat: "json",
			Layout: json.RawMessage(`{"device":{"hostname":"$field(identity.hostname)","username":"$field(identity.username)","os":"$field(os.os_version)"},"network":{"mac":"$field(network.mac_addresses)","ip":"$field(network.internal_ips)"},"records":"$records","timestamp":"$now"}`),
		},
	}
	deliveryExample := domainagent.DeliveryProfileConfig{
		SchemaVersion: 1, Entry: "exe",
		Nodes: []domainagent.DeliveryNode{{ID: "exe", Type: "executable", Filename: "report.exe"}},
	}
	ab, _ := json.MarshalIndent(agentExample, "", "  ")
	db, _ := json.MarshalIndent(deliveryExample, "", "  ")
	response.WriteJSON(w, http.StatusOK, map[string]any{
		"agent_profile":    json.RawMessage(ab),
		"delivery_profile": json.RawMessage(db),
	})
}

// ---- agent profiles ----

type agentProfileRequest struct {
	Name             string                         `json:"name"`
	Description      string                         `json:"description"`
	Config           domainagent.AgentProfileConfig `json:"config"`
	ExpectedRevision int64                          `json:"expected_revision"`
}

func (h *Handler) ListAgentProfiles(w http.ResponseWriter, r *http.Request) {
	page, pageSize := shared.PageParams(r)
	items, total, err := h.Store.ListAgentProfiles(r.Context(), r.URL.Query().Get("q"), page, pageSize)
	if err != nil {
		writeErr(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	response.WriteJSON(w, http.StatusOK, map[string]any{"data": items, "total": total, "page": page, "page_size": pageSize})
}

func (h *Handler) CreateAgentProfile(w http.ResponseWriter, r *http.Request) {
	var req agentProfileRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.Name) == "" {
		writeErr(w, r, http.StatusUnprocessableEntity, "name is required")
		return
	}
	if err := artifactbuild.ValidateAgentProfile(req.Config); err != nil {
		writeErr(w, r, http.StatusUnprocessableEntity, err.Error())
		return
	}
	arch := string(req.Config.Arch)
	if arch == "" {
		arch = string(domainagent.ArchX64)
	}
	req.Config.Arch = domainagent.Arch(arch)
	cfgJSON, _ := json.Marshal(req.Config)
	created, err := h.Store.CreateAgentProfile(r.Context(), domainagent.AgentProfile{
		Name: req.Name, Description: req.Description, SchemaVersion: 1, Arch: arch, ConfigJSON: string(cfgJSON),
	})
	if err != nil {
		writeErr(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	if h.Audit != nil {
		h.Audit(r, "create", "agent_profile", created.ID, fmt.Sprintf(`{"name":%q}`, created.Name))
	}
	response.WriteJSON(w, http.StatusCreated, created)
}

func (h *Handler) GetAgentProfile(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var (
		p   domainagent.AgentProfile
		err error
	)
	if rev, perr := strconv.Atoi(strings.TrimSpace(r.URL.Query().Get("revision"))); perr == nil && rev > 0 {
		p, err = h.Store.GetAgentProfileRevision(r.Context(), id, rev)
	} else {
		p, err = h.Store.GetAgentProfile(r.Context(), id)
	}
	if err != nil {
		writeErr(w, r, http.StatusNotFound, "agent profile not found")
		return
	}
	response.WriteJSON(w, http.StatusOK, p)
}

func (h *Handler) UpdateAgentProfile(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	cur, err := h.Store.GetAgentProfile(r.Context(), id)
	if err != nil {
		writeErr(w, r, http.StatusNotFound, "agent profile not found")
		return
	}
	var req agentProfileRequest
	if !decodeJSON(w, r, &req) {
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
	if err := artifactbuild.ValidateAgentProfile(req.Config); err != nil {
		writeErr(w, r, http.StatusUnprocessableEntity, err.Error())
		return
	}
	arch := string(req.Config.Arch)
	if arch == "" {
		arch = cur.Arch
	}
	if arch == "" {
		arch = string(domainagent.ArchX64)
	}
	req.Config.Arch = domainagent.Arch(arch)
	cfgJSON, _ := json.Marshal(req.Config)
	cur.Name, cur.Description, cur.Arch, cur.ConfigJSON = req.Name, req.Description, arch, string(cfgJSON)
	updated, err := h.Store.UpdateAgentProfile(r.Context(), cur)
	if err != nil {
		if errors.Is(err, store.ErrRevisionConflict) {
			writeErr(w, r, http.StatusConflict, "revision conflict: profile was modified concurrently")
			return
		}
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, r, http.StatusNotFound, "agent profile not found")
			return
		}
		writeErr(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	if h.Audit != nil {
		h.Audit(r, "update", "agent_profile", id, fmt.Sprintf(`{"name":%q}`, updated.Name))
	}
	response.WriteJSON(w, http.StatusOK, updated)
}

func (h *Handler) DeleteAgentProfile(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := h.Store.DeleteAgentProfile(r.Context(), id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, r, http.StatusNotFound, "agent profile not found")
			return
		}
		if errors.Is(err, store.ErrAgentProfileInUse) {
			writeErr(w, r, http.StatusConflict, err.Error())
			return
		}
		writeErr(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	if h.Audit != nil {
		h.Audit(r, "delete", "agent_profile", id, "{}")
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---- delivery profiles ----

type deliveryProfileRequest struct {
	Name             string                            `json:"name"`
	Description      string                            `json:"description"`
	Config           domainagent.DeliveryProfileConfig `json:"config"`
	ExpectedRevision int64                             `json:"expected_revision"`
}

func (h *Handler) ListDeliveryProfiles(w http.ResponseWriter, r *http.Request) {
	page, pageSize := shared.PageParams(r)
	items, total, err := h.Store.ListDeliveryProfiles(r.Context(), r.URL.Query().Get("q"), page, pageSize)
	if err != nil {
		writeErr(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	response.WriteJSON(w, http.StatusOK, map[string]any{"data": items, "total": total, "page": page, "page_size": pageSize})
}

func (h *Handler) CreateDeliveryProfile(w http.ResponseWriter, r *http.Request) {
	var req deliveryProfileRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.Name) == "" {
		writeErr(w, r, http.StatusUnprocessableEntity, "name is required")
		return
	}
	if err := artifactbuild.ValidateDeliveryProfile(req.Config); err != nil {
		writeErr(w, r, http.StatusUnprocessableEntity, err.Error())
		return
	}
	cfgJSON, _ := json.Marshal(req.Config)
	created, err := h.Store.CreateDeliveryProfile(r.Context(), domainagent.DeliveryProfile{
		Name: req.Name, Description: req.Description, SchemaVersion: 1, ConfigJSON: string(cfgJSON),
	})
	if err != nil {
		writeErr(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	if h.Audit != nil {
		h.Audit(r, "create", "delivery_profile", created.ID, fmt.Sprintf(`{"name":%q}`, created.Name))
	}
	response.WriteJSON(w, http.StatusCreated, created)
}

func (h *Handler) GetDeliveryProfile(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var (
		p   domainagent.DeliveryProfile
		err error
	)
	if rev, perr := strconv.Atoi(strings.TrimSpace(r.URL.Query().Get("revision"))); perr == nil && rev > 0 {
		p, err = h.Store.GetDeliveryProfileRevision(r.Context(), id, rev)
	} else {
		p, err = h.Store.GetDeliveryProfile(r.Context(), id)
	}
	if err != nil {
		writeErr(w, r, http.StatusNotFound, "delivery profile not found")
		return
	}
	response.WriteJSON(w, http.StatusOK, p)
}

func (h *Handler) UpdateDeliveryProfile(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	cur, err := h.Store.GetDeliveryProfile(r.Context(), id)
	if err != nil {
		writeErr(w, r, http.StatusNotFound, "delivery profile not found")
		return
	}
	var req deliveryProfileRequest
	if !decodeJSON(w, r, &req) {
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
	if err := artifactbuild.ValidateDeliveryProfile(req.Config); err != nil {
		writeErr(w, r, http.StatusUnprocessableEntity, err.Error())
		return
	}
	cfgJSON, _ := json.Marshal(req.Config)
	cur.Name, cur.Description, cur.ConfigJSON = req.Name, req.Description, string(cfgJSON)
	updated, err := h.Store.UpdateDeliveryProfile(r.Context(), cur)
	if err != nil {
		if errors.Is(err, store.ErrRevisionConflict) {
			writeErr(w, r, http.StatusConflict, "revision conflict: profile was modified concurrently")
			return
		}
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, r, http.StatusNotFound, "delivery profile not found")
			return
		}
		writeErr(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	if h.Audit != nil {
		h.Audit(r, "update", "delivery_profile", id, fmt.Sprintf(`{"name":%q}`, updated.Name))
	}
	response.WriteJSON(w, http.StatusOK, updated)
}

func (h *Handler) DeleteDeliveryProfile(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := h.Store.DeleteDeliveryProfile(r.Context(), id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, r, http.StatusNotFound, "delivery profile not found")
			return
		}
		if errors.Is(err, store.ErrDeliveryProfileInUse) {
			writeErr(w, r, http.StatusConflict, err.Error())
			return
		}
		writeErr(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	if h.Audit != nil {
		h.Audit(r, "delete", "delivery_profile", id, "{}")
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---- recipes ----

type recipeRequest struct {
	Name              string `json:"name"`
	Description       string `json:"description"`
	ListenerID        string `json:"listener_id"`
	CallbackHost      string `json:"callback_host"`
	CallbackPort      int    `json:"callback_port"`
	Arch              string `json:"arch"`
	AgentProfileID    string `json:"agent_profile_id"`
	DeliveryProfileID string `json:"delivery_profile_id"`
	OutputName        string `json:"output_name"`
	ExpectedRevision  int64  `json:"expected_revision"`
}

func (h *Handler) ListRecipes(w http.ResponseWriter, r *http.Request) {
	page, pageSize := shared.PageParams(r)
	items, total, err := h.Store.ListBuildRecipes(r.Context(), r.URL.Query().Get("q"), page, pageSize)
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
	ap, err := h.Store.GetAgentProfile(r.Context(), req.AgentProfileID)
	if err != nil {
		writeErr(w, r, http.StatusUnprocessableEntity, "agent_profile_id not found")
		return
	}
	dp, err := h.Store.GetDeliveryProfile(r.Context(), req.DeliveryProfileID)
	if err != nil {
		writeErr(w, r, http.StatusUnprocessableEntity, "delivery_profile_id not found")
		return
	}
	arch := req.Arch
	if arch == "" {
		arch = ap.Arch
	}
	recipe := domainagent.BuildRecipe{
		Name: req.Name, Description: req.Description, ListenerID: req.ListenerID,
		CallbackHost: req.CallbackHost, CallbackPort: req.CallbackPort, Arch: arch,
		AgentProfileID: ap.ID, AgentProfileRevision: ap.Revision,
		DeliveryProfileID: dp.ID, DeliveryProfileRevision: dp.Revision,
		OutputName: req.OutputName,
	}
	if err := h.BuildSvc.ValidateRecipeForSave(r.Context(), recipe); err != nil {
		writeErr(w, r, http.StatusUnprocessableEntity, err.Error())
		return
	}
	created, err := h.Store.CreateBuildRecipe(r.Context(), recipe)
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
	b, err := h.Store.GetBuildRecipe(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, r, http.StatusNotFound, "recipe not found")
		return
	}
	response.WriteJSON(w, http.StatusOK, b)
}

func (h *Handler) UpdateRecipe(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	cur, err := h.Store.GetBuildRecipe(r.Context(), id)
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
	ap, err := h.Store.GetAgentProfile(r.Context(), req.AgentProfileID)
	if err != nil {
		writeErr(w, r, http.StatusUnprocessableEntity, "agent_profile_id not found")
		return
	}
	dp, err := h.Store.GetDeliveryProfile(r.Context(), req.DeliveryProfileID)
	if err != nil {
		writeErr(w, r, http.StatusUnprocessableEntity, "delivery_profile_id not found")
		return
	}
	arch := req.Arch
	if arch == "" {
		arch = ap.Arch
	}
	cur.Name, cur.Description, cur.ListenerID, cur.CallbackHost, cur.CallbackPort = req.Name, req.Description, req.ListenerID, req.CallbackHost, req.CallbackPort
	cur.Arch, cur.AgentProfileID, cur.AgentProfileRevision = arch, ap.ID, ap.Revision
	cur.DeliveryProfileID, cur.DeliveryProfileRevision, cur.OutputName = dp.ID, dp.Revision, req.OutputName
	if err := h.BuildSvc.ValidateRecipeForSave(r.Context(), cur); err != nil {
		writeErr(w, r, http.StatusUnprocessableEntity, err.Error())
		return
	}
	updated, err := h.Store.UpdateBuildRecipe(r.Context(), cur)
	if err != nil {
		if errors.Is(err, store.ErrRevisionConflict) {
			writeErr(w, r, http.StatusConflict, "revision conflict: recipe was modified concurrently")
			return
		}
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, r, http.StatusNotFound, "recipe not found")
			return
		}
		writeErr(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	if h.Audit != nil {
		h.Audit(r, "update", "build_recipe", id, fmt.Sprintf(`{"name":%q}`, updated.Name))
	}
	response.WriteJSON(w, http.StatusOK, updated)
}

func (h *Handler) DeleteRecipe(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := h.Store.DeleteBuildRecipe(r.Context(), id); err != nil {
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
	res, err := h.BuildSvc.Build(ctx, artifactbuild.BuildRequest{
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
		h.Audit(r, "build", "artifact_build", res.BuildID, fmt.Sprintf(`{"recipe":%q,"payload_id":%q,"output":%q}`, req.RecipeID, res.PayloadID, res.Filename))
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
	if len(strings.TrimSpace(req.TargetLabel)) >= artifactbuild.SlotTargetLabelLen {
		response.WriteJSON(w, http.StatusOK, map[string]any{"ok": false, "error": fmt.Sprintf("target_label exceeds %d-byte slot limit", artifactbuild.SlotTargetLabelLen-1)})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	rb, err := h.BuildSvc.ResolveBuild(ctx, artifactbuild.BuildRequest{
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
	response.WriteJSON(w, http.StatusOK, map[string]any{
		"ok": true, "callback_host": rb.ServerHost, "callback_port": rb.ServerPort,
		"arch": rb.Arch, "key_id": rb.KeyID, "output_name": rb.OutputName,
	})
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
	return true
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

// ---- PE tools ----

func (h *Handler) PEInspect(w http.ResponseWriter, r *http.Request) {
	if h.PE == nil {
		writeErr(w, r, http.StatusServiceUnavailable, "PE processor unavailable")
		return
	}
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		writeErr(w, r, http.StatusUnprocessableEntity, "invalid multipart body")
		return
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	file, _, err := r.FormFile("file")
	if err != nil {
		writeErr(w, r, http.StatusUnprocessableEntity, "file is required")
		return
	}
	defer file.Close()
	tmp, err := os.CreateTemp("", "fishtool-pe-inspect-*")
	if err != nil {
		writeErr(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := io.Copy(tmp, io.LimitReader(file, 64<<20)); err != nil {
		_ = tmp.Close()
		writeErr(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	_ = tmp.Close()
	info, err := h.PE.InspectSignature(tmpName)
	if err != nil {
		writeErr(w, r, http.StatusUnprocessableEntity, err.Error())
		return
	}
	response.WriteJSON(w, http.StatusOK, info)
}

func (h *Handler) PETransform(w http.ResponseWriter, r *http.Request) {
	if h.PE == nil {
		writeErr(w, r, http.StatusServiceUnavailable, "PE processor unavailable")
		return
	}
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		writeErr(w, r, http.StatusUnprocessableEntity, "invalid multipart body")
		return
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	action := r.FormValue("action")
	readField := func(name string) (string, []byte, error) {
		f, _, err := r.FormFile(name)
		if err != nil {
			return "", nil, err
		}
		defer f.Close()
		data, err := io.ReadAll(io.LimitReader(f, 64<<20))
		if err != nil {
			return "", nil, err
		}
		tmp, err := os.CreateTemp("", "fishtool-pe-*")
		if err != nil {
			return "", nil, err
		}
		nameTmp := tmp.Name()
		if _, err := tmp.Write(data); err != nil {
			_ = tmp.Close()
			_ = os.Remove(nameTmp)
			return "", nil, err
		}
		_ = tmp.Close()
		return nameTmp, data, nil
	}
	filePath, _, err := readField("file")
	if err != nil {
		writeErr(w, r, http.StatusUnprocessableEntity, "file is required")
		return
	}
	defer os.Remove(filePath)
	var out []byte
	outName := "output.bin"
	switch action {
	case "strip_manifest":
		out, err = h.PE.StripManifest(filePath)
		outName = "stripped.exe"
	case "remove_signature":
		out, err = h.PE.RemoveSignature(filePath)
		outName = "unsigned.exe"
	case "extract_signature":
		out, err = h.PE.ExtractSignature(filePath)
		outName = "signature.sig"
	case "replace_icon":
		iconPath, _, ierr := readField("icon")
		if ierr != nil {
			writeErr(w, r, http.StatusUnprocessableEntity, "icon is required")
			return
		}
		defer os.Remove(iconPath)
		out, err = h.PE.ReplaceIcon(filePath, iconPath)
		outName = "iconed.exe"
	case "copy_resources":
		srcPath, _, serr := readField("source")
		if serr != nil {
			writeErr(w, r, http.StatusUnprocessableEntity, "source is required")
			return
		}
		defer os.Remove(srcPath)
		out, err = h.PE.CopyAllResources(srcPath, filePath)
		outName = "resources.exe"
	case "add_signature":
		sigPath, sigData, serr := readField("sig")
		if serr != nil {
			writeErr(w, r, http.StatusUnprocessableEntity, "sig is required")
			return
		}
		defer os.Remove(sigPath)
		out, err = h.PE.AddSignature(filePath, sigData)
		outName = "signed.exe"
	default:
		writeErr(w, r, http.StatusUnprocessableEntity, "unsupported action")
		return
	}
	if err != nil {
		writeErr(w, r, http.StatusUnprocessableEntity, err.Error())
		return
	}
	if h.Audit != nil {
		h.Audit(r, "pe_transform", "pe_tool", action, fmt.Sprintf(`{"output":%q,"size":%d}`, outName, len(out)))
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", contentDispositionFilename(outName))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(out)
}

// ---- LLM source generation ----

type generateSourceRequest struct {
	Prompt   string `json:"prompt"`
	ConfigID string `json:"config_id"`
	Model    string `json:"model"`
}

const generateSourcePrompt = `Generate a single C++17 source file for the PHISHGUARD agent runtime (Windows, MinGW-w64, authorized security-awareness exercises only).
The file is compiled after an automatic #include "agent_runtime.h" and global config definitions; do NOT define g_cfg.
The runtime provides namespace agentrt with: struct Config g_cfg; struct Sink{records,artifacts,emit,attach}; Record/Field; str_field/int_field/bool_field; helpers get_hostname/get_username/get_domain/get_os_version/get_mac_addresses/get_internal_ips/list_processes/capture_screen_jpeg/get_env/stat_path/get_registry_string; slots via agentrt::slot_value("{{PAYLOAD_ID}}"), agentrt::slot_value("{{TARGET_LABEL}}");
framing via agentrt::send_events_frame(PAYLOAD_ID_STRING, body) and agentrt::send_pending_artifacts(PAYLOAD_ID_STRING, sink).
Write a complete int main() implementation. No persistence, privilege escalation, credential access, lateral movement, or external scanning. Return ONLY C++ source.`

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
	resp, err := provider.ChatCompletion(r.Context(), llmsvc.ChatRequest{
		Model: cfg.Model, Temperature: llmsvc.Float64Ptr(0.2),
		Messages: []llmsvc.ChatMessage{{Role: "system", Content: generateSourcePrompt}, {Role: "user", Content: req.Prompt}},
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
	if err := artifactbuild.ValidateSafeIncludes(source); err != nil {
		writeErr(w, r, http.StatusUnprocessableEntity, "generated source rejected: "+err.Error())
		return
	}
	if h.Audit != nil {
		h.Audit(r, "generate_source", "artifact_build", cfg.Model, fmt.Sprintf(`{"bytes":%d}`, len(source)))
	}
	response.WriteJSON(w, http.StatusOK, map[string]string{"source": source})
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
		writeErr(w, r, http.StatusConflict, err.Error())
		return
	}
	if h.Audit != nil {
		h.Audit(r, "delete", "beacon_key", id, `{}`)
	}
	w.WriteHeader(http.StatusNoContent)
}
