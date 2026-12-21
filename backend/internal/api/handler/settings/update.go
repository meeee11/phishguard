package settings

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"fishtool/internal/api/handler/crud"
	"fishtool/internal/api/response"
	"fishtool/internal/updater"
	"fishtool/pkg/apperr"
	"fishtool/pkg/msg"
)

const SystemUpdateSettingKey = "system_update"

type SystemUpdateConfig struct {
	PublicKey   string `json:"public_key"`
	ManifestURL string `json:"manifest_url"`
}

func (h *Handler) SetUpdater(u *updater.Service) { h.updater = u }
func (h *Handler) SetPasswordVerifier(fn func(r *http.Request, password string) (string, error)) {
	h.verifyPassword = fn
}

func (h *Handler) requireUpdater() {
	if h.updater == nil {
		crud.Fail(apperr.NewServiceUnavailableKey(msg.M("error.not_configured", nil)))
	}
}

func checkUpdaterErr(err error, fallbackPhrase string) {
	if err == nil {
		return
	}
	var ue *updater.Error
	if !errors.As(err, &ue) {
		crud.CheckInt(err, fallbackPhrase)
		return
	}
	m := msg.M(msg.Key(ue.Code), map[string]any{"detail": ue.Detail})
	switch ue.Code {
	case updater.ErrCodePubKeyNotConfigured:
		crud.Fail(apperr.NewPreconditionKey(m))
	case updater.ErrCodeStageNotFound:
		crud.Fail(apperr.NewNotFoundKey(m))
	case updater.ErrCodeBusy, updater.ErrCodeDowngradeBlocked, updater.ErrCodePubKeyLocked, updater.ErrCodeSelfUpdateDisabled:
		crud.Fail(apperr.NewConflictKey(m))
	case updater.ErrCodeOnlineCheckFailed:
		crud.Fail(apperr.NewServiceUnavailableKey(m))
	default:
		crud.Fail(apperr.NewValidationKey(m))
	}
}

func (h *Handler) LoadSystemUpdateConfig(raw string) {
	if h == nil || h.updater == nil || strings.TrimSpace(raw) == "" {
		return
	}
	var cfg SystemUpdateConfig
	if json.Unmarshal([]byte(raw), &cfg) == nil {
		h.updater.Configure(cfg.PublicKey, cfg.ManifestURL)
	}
}

func (h *Handler) HandleSystemUpdateStatus(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		h.requireUpdater()
		response.WriteJSON(w, http.StatusOK, h.updater.Status())
	})
}

func (h *Handler) HandleSystemUpdateConfig(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		h.requireUpdater()
		req := crud.MustDecode[struct {
			PublicKey       string `json:"public_key"`
			ManifestURL     string `json:"manifest_url"`
			CurrentPassword string `json:"current_password"`
		}](r)
		req.PublicKey = strings.TrimSpace(req.PublicKey)
		req.ManifestURL = strings.TrimSpace(req.ManifestURL)

		cur := h.updater.Status()
		if !cur.PublicKeyEditable && req.PublicKey != "" && req.PublicKey != cur.PublicKey {
			checkUpdaterErr(&updater.Error{Code: updater.ErrCodePubKeyLocked, Detail: "public key is locked by build or environment"}, "")
		}
		if req.PublicKey != "" {
			if _, err := updater.ParsePublicKey(req.PublicKey); err != nil {
				checkUpdaterErr(err, "invalid public key")
			}
		}
		if req.ManifestURL != "" && !strings.HasPrefix(req.ManifestURL, "https://") && !strings.HasPrefix(req.ManifestURL, "http://") {
			crud.Fail(apperr.NewValidationKey(msg.M("updater.invalid_manifest_url", nil)))
		}
		pubkeyChanged := cur.PublicKeyEditable && req.PublicKey != cur.PublicKey
		if pubkeyChanged {
			crud.ReqVal(req.CurrentPassword != "", "updater.password_required")
			if h.verifyPassword != nil {
				if _, err := h.verifyPassword(r, req.CurrentPassword); err != nil {
					crud.Fail(err)
				}
			}
		}

		// Preserve empty public key when locked so embedded/env key remains active.
		saveCfg := SystemUpdateConfig{
			PublicKey:   req.PublicKey,
			ManifestURL: req.ManifestURL,
		}
		if !cur.PublicKeyEditable {
			saveCfg.PublicKey = ""
		}
		if h.store != nil {
			h.saveJSON(r.Context(), SystemUpdateSettingKey, saveCfg, "save system update config failed")
		}
		if pubkeyChanged {
			h.updater.DiscardStage()
		}
		h.updater.Configure(saveCfg.PublicKey, saveCfg.ManifestURL)
		updated := h.updater.Status()
		crud.Audit(h.audit, r, "system_update_config_updated", "system_setting", SystemUpdateSettingKey,
			fmt.Sprintf(`{"pubkey_configured":%t,"manifest_url":%q}`, updated.PublicKeyConfigured, updated.ManifestURL))
		response.WriteJSON(w, http.StatusOK, updated)
	})
}

func (h *Handler) HandleSystemUpdateCheck(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		h.requireUpdater()
		var req struct {
			ManifestURL string `json:"manifest_url"`
		}
		if r.Body != nil && r.ContentLength != 0 {
			_ = json.NewDecoder(r.Body).Decode(&req)
		}
		res, err := h.updater.CheckOnline(r.Context(), req.ManifestURL)
		checkUpdaterErr(err, "online update check failed")
		response.WriteJSON(w, http.StatusOK, res)
	})
}

func (h *Handler) HandleSystemUpdateStage(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		h.requireUpdater()
		rc := http.NewResponseController(w)
		_ = rc.SetReadDeadline(time.Now().Add(5 * time.Minute))
		_ = rc.SetWriteDeadline(time.Now().Add(5 * time.Minute))
		r.Body = http.MaxBytesReader(w, r.Body, updater.MaxPackageBytes+4<<20)
		crud.ReqVal(r.ParseMultipartForm(16<<20) == nil, "updater.upload_invalid_or_too_large")
		if r.MultipartForm != nil {
			defer r.MultipartForm.RemoveAll()
		}
		file, header, err := r.FormFile("file")
		crud.ReqVal(err == nil, "updater.missing_file")
		defer file.Close()

		summary, err := h.updater.StagePackage(r.Context(), header.Filename, file)
		checkUpdaterErr(err, "stage update package failed")
		crud.Audit(h.audit, r, "system_update_staged", "system", summary.StageID,
			fmt.Sprintf(`{"filename":%q,"target_version":%q,"relation":%q,"sha256":%q}`,
				summary.Filename, summary.Manifest.Version, summary.VersionRelation, summary.Manifest.BinarySHA256))
		response.WriteJSON(w, http.StatusOK, summary)
	})
}

func (h *Handler) HandleSystemUpdateDiscard(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		h.requireUpdater()
		h.updater.DiscardStage()
		crud.Audit(h.audit, r, "system_update_discarded", "system", "staged", "")
		writeOK(w)
	})
}

func (h *Handler) HandleSystemUpdateApply(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		h.requireUpdater()
		req := crud.MustDecode[struct {
			StageID         string `json:"stage_id"`
			CurrentPassword string `json:"current_password"`
			AllowDowngrade  bool   `json:"allow_downgrade"`
		}](r)
		crud.ReqVal(strings.TrimSpace(req.StageID) != "", "updater.stage_id_required")
		crud.ReqVal(req.CurrentPassword != "", "updater.password_required")
		if !h.updater.HasStage(req.StageID) {
			checkUpdaterErr(&updater.Error{Code: updater.ErrCodeStageNotFound, Detail: "staged update not found or expired; please re-upload the package"}, "")
		}

		actor := "admin"
		if h.verifyPassword != nil {
			username, err := h.verifyPassword(r, req.CurrentPassword)
			if err != nil {
				crud.Fail(err)
			}
			actor = username
		}

		res, err := h.updater.Apply(r.Context(), req.StageID, req.AllowDowngrade, actor)
		checkUpdaterErr(err, "apply system update failed")
		crud.Audit(h.audit, r, "system_update_applied", "system", res.ToVersion,
			fmt.Sprintf(`{"from":%q,"to":%q,"backup":%q,"restarting":%t}`, res.FromVersion, res.ToVersion, res.BackupFile, res.Restarting))
		response.WriteJSON(w, http.StatusAccepted, res)
	})
}
