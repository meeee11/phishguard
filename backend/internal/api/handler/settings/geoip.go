package settings

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"phishguard/internal/api/dto"
	"phishguard/internal/api/handler/crud"
	"phishguard/internal/api/response"
	"phishguard/internal/geoip"
	"phishguard/internal/logutil"
	"phishguard/pkg/apperr"
	"phishguard/pkg/msg"
	"strings"
	"time"
)

func (h *Handler) notifyGeoIPChanged() {
	if h != nil && h.onGeoIPChanged != nil {
		h.onGeoIPChanged()
	}
}

func (h *Handler) LoadGeoIPIntranetZones(raw string) {
	if h == nil || h.geoip == nil || strings.TrimSpace(raw) == "" {
		return
	}
	var payload struct {
		Zones []geoip.IntranetZone `json:"zones"`
	}
	if err := json.Unmarshal([]byte(raw), &payload); err != nil {
		logutil.Warnf("geoip intranet zones setting ignored (invalid json): %v", err)
		return
	}
	if _, err := h.geoip.SetIntranetZones(payload.Zones); err != nil {
		logutil.Warnf("geoip intranet zones setting ignored (invalid rules): %v", err)
	}
}

func (h *Handler) requireGeoIP() {
	if h.geoip == nil {
		crud.Fail(apperr.NewInternal("geoip service unavailable", nil))
	}
}

func checkGeoIPErr(err error, phrase string) {
	switch {
	case errors.Is(err, geoip.ErrDownloadInProgress):
		crud.Fail(apperr.NewConflictKey(msg.M("geoip.download_in_progress", nil)))
	case errors.Is(err, geoip.ErrUnknownPreset):
		crud.Fail(apperr.NewValidationKey(msg.M("geoip.unknown_preset", nil)))
	case errors.Is(err, geoip.ErrFileTooLarge):
		crud.Fail(apperr.NewValidationKey(msg.M("geoip.file_too_large", nil)))
	case errors.Is(err, geoip.ErrInvalidDatabase), errors.Is(err, geoip.ErrInvalidIntranetZone):
		crud.Fail(apperr.NewValidation(err.Error()))
	default:
		crud.CheckInt(err, phrase)
	}
}

func (h *Handler) HandleGeoIP(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		switch r.Method {
		case http.MethodGet:
			svc := h.geoip
			if svc == nil {
				svc = &geoip.Service{}
			}
			response.WriteJSON(w, http.StatusOK, svc.Status())
		case http.MethodDelete:
			h.requireGeoIP()
			target := strings.TrimSpace(r.URL.Query().Get("target"))
			checkGeoIPErr(h.geoip.Remove(target), "geoip remove failed")
			h.notifyGeoIPChanged()
			crud.Audit(h.audit, r, "geoip_removed", "system_setting", "geoip", fmt.Sprintf(`{"target":%q}`, target))
			response.WriteJSON(w, http.StatusOK, h.geoip.Status())
		}
	})
}

func (h *Handler) HandleGeoIPZones(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		h.requireGeoIP()
		req := crud.MustDecode[dto.GeoIPZonesSettingsRequest](r)
		norm, err := h.geoip.SetIntranetZones(req.Zones)
		checkGeoIPErr(err, "geoip intranet zones update failed")
		if norm == nil {
			norm = []geoip.IntranetZone{}
		}
		if h.store != nil {
			h.saveJSON(r.Context(), GeoIPIntranetZonesSettingKey, map[string]any{"zones": norm}, "save geoip intranet zones failed")
		}
		h.notifyGeoIPChanged()
		crud.Audit(h.audit, r, "geoip_zones_updated", "system_setting", GeoIPIntranetZonesSettingKey, fmt.Sprintf(`{"count":%d}`, len(norm)))
		response.WriteJSON(w, http.StatusOK, map[string]any{"zones": norm, "status": h.geoip.Status()})
	})
}

func (h *Handler) HandleGeoIPDownload(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		h.requireGeoIP()
		req := crud.MustDecode[struct {
			Preset      string `json:"preset"`
			IncludeIPv6 bool   `json:"include_ipv6"`
		}](r)
		req.Preset = cmp.Or(strings.TrimSpace(req.Preset), geoip.PresetFull)
		checkGeoIPErr(h.geoip.StartDownload(req.Preset, req.IncludeIPv6), "geoip download start failed")
		crud.Audit(h.audit, r, "geoip_download_started", "system_setting", "geoip", fmt.Sprintf(`{"preset":%q,"include_ipv6":%t}`, req.Preset, req.IncludeIPv6))
		response.WriteJSON(w, http.StatusAccepted, h.geoip.Status())
	})
}

func (h *Handler) HandleGeoIPUpload(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		h.requireGeoIP()
		rc := http.NewResponseController(w)
		_ = rc.SetReadDeadline(time.Now().Add(5 * time.Minute))
		_ = rc.SetWriteDeadline(time.Now().Add(5 * time.Minute))
		r.Body = http.MaxBytesReader(w, r.Body, geoip.MaxUploadBytes+2<<20)
		crud.ReqVal(r.ParseMultipartForm(16<<20) == nil, "geoip.upload_invalid_or_too_large")
		if r.MultipartForm != nil {
			defer r.MultipartForm.RemoveAll()
		}
		file, header, err := r.FormFile("file")
		crud.ReqVal(err == nil, "geoip.missing_file")
		defer file.Close()
		info, err := h.geoip.InstallUpload(file)
		checkGeoIPErr(err, "geoip upload failed")
		h.notifyGeoIPChanged()
		crud.Audit(h.audit, r, "geoip_uploaded", "system_setting", "geoip", fmt.Sprintf(`{"filename":%q,"ip_version":%d,"file_size":%d}`, header.Filename, info.IPVersion, info.FileSize))
		response.WriteJSON(w, http.StatusOK, map[string]any{"file": info, "status": h.geoip.Status()})
	})
}

func (h *Handler) HandleGeoIPLookup(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		ip := strings.TrimSpace(r.URL.Query().Get("ip"))
		crud.ReqVal(ip != "", "geoip.ip_required")
		var loc geoip.Location
		installed := false
		if h.geoip != nil {
			loc, installed = h.geoip.Lookup(ip), h.geoip.Status().Installed
		}
		response.WriteJSON(w, http.StatusOK, map[string]any{"ip": ip, "installed": installed, "location": loc})
	})
}
