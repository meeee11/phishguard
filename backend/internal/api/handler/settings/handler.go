package settings

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"phishguard/internal/api/dto"
	"phishguard/internal/api/handler/crud"
	"phishguard/internal/api/response"
	"phishguard/internal/api/shared"
	"phishguard/internal/geoip"
	"phishguard/internal/guard"
	"phishguard/internal/logutil"
	mcpsvc "phishguard/internal/mcp"
	payloadbuild "phishguard/internal/payload/build"
	"phishguard/internal/store"
	"phishguard/internal/updater"
	"phishguard/pkg/apperr"
	"phishguard/pkg/contract"
	"phishguard/pkg/msg"
	"strings"
)

const (
	VhostPortsSettingKey         = "site_vhost_ports"
	GeoIPIntranetZonesSettingKey = "geoip_intranet_zones"
)

type VhostPortRunner interface {
	VhostPorts() (int, int)
	ApplyVhostPorts(int, int) error
}

type Options struct {
	AccessGuard       *guard.Guard
	SecretService     *shared.SecretService
	GeoIP             *geoip.Service
	Updater           *updater.Service
	VerifyPassword    func(r *http.Request, password string) (string, error)
	VhostPorts        VhostPortRunner
	ApplyACME         func(bool, string)
	ApplyNotification func(bool)
	ApplyConnectivity func(bool)
	ApplyMinGW        func(string, string)
	ApplyRetention    func(dto.RetentionPolicy)
	RunRetention      func(context.Context) dto.RetentionRunResult
	OnWebhooksChanged func()
	OnGeoIPChanged    func()
	AdminListenAddr   string
	DataDir           string
}

type Handler struct {
	store             store.Store
	audit             shared.AuditFn
	applyACME         func(bool, string)
	applyNotification func(bool)
	applyConnectivity func(bool)
	applyMinGW        func(string, string)
	applyRetention    func(dto.RetentionPolicy)
	runRetention      func(context.Context) dto.RetentionRunResult
	onWebhooksChanged func()
	onGeoIPChanged    func()
	guard             *guard.Guard
	secret            *shared.SecretService
	geoip             *geoip.Service
	updater           *updater.Service
	verifyPassword    func(r *http.Request, password string) (string, error)
	vhostPorts        VhostPortRunner
	adminListenAddr   string
	dataDir           string
}

func New(st store.Store, a shared.AuditFn) *Handler { return &Handler{store: st, audit: a} }

// Configure applies all non-zero dependencies and callbacks onto the settings handler.
func (h *Handler) Configure(opts Options) {
	if h == nil {
		return
	}
	if opts.AccessGuard != nil {
		h.guard = opts.AccessGuard
	}
	if opts.SecretService != nil {
		h.secret = opts.SecretService
	}
	if opts.GeoIP != nil {
		h.geoip = opts.GeoIP
	}
	if opts.Updater != nil {
		h.updater = opts.Updater
	}
	if opts.VerifyPassword != nil {
		h.verifyPassword = opts.VerifyPassword
	}
	if opts.VhostPorts != nil {
		h.vhostPorts = opts.VhostPorts
	}
	if opts.ApplyACME != nil {
		h.applyACME = opts.ApplyACME
	}
	if opts.ApplyNotification != nil {
		h.applyNotification = opts.ApplyNotification
	}
	if opts.ApplyConnectivity != nil {
		h.applyConnectivity = opts.ApplyConnectivity
	}
	if opts.ApplyMinGW != nil {
		h.applyMinGW = opts.ApplyMinGW
	}
	if opts.ApplyRetention != nil {
		h.applyRetention = opts.ApplyRetention
	}
	if opts.RunRetention != nil {
		h.runRetention = opts.RunRetention
	}
	if opts.OnWebhooksChanged != nil {
		h.onWebhooksChanged = opts.OnWebhooksChanged
	}
	if opts.OnGeoIPChanged != nil {
		h.onGeoIPChanged = opts.OnGeoIPChanged
	}
	if opts.AdminListenAddr != "" {
		h.adminListenAddr = opts.AdminListenAddr
	}
	if d := strings.TrimSpace(opts.DataDir); d != "" {
		h.dataDir = d
	}
}

func writeOK(w http.ResponseWriter) {
	response.WriteJSON(w, http.StatusOK, dto.ActionOKResponse{OK: true})
}

func (h *Handler) saveJSON(ctx context.Context, key string, v any, errPhrase string) string {
	data, err := json.Marshal(v)
	crud.CheckInt(err, errPhrase)
	crud.CheckInt(h.store.SetSystemSetting(ctx, key, string(data)), errPhrase)
	return string(data)
}

func (h *Handler) auditJSON(r *http.Request, action, resType, id string, v any) {
	if raw, err := json.Marshal(v); err == nil {
		crud.Audit(h.audit, r, action, resType, id, string(raw))
	}
}

func wrapApply[T any](ok bool, fn func(T)) func(T) error {
	if !ok {
		return nil
	}
	return func(v T) error { fn(v); return nil }
}

type settingSpec[T any] struct {
	key, loadKey, saveKey string
	load                  func(string, bool) (T, error)
	validate              func(*T) error
	apply                 func(T) error
	detail                func(T) string
	diffAudit             bool
}

func serveSetting[T any](h *Handler, w http.ResponseWriter, r *http.Request, s settingSpec[T]) {
	crud.Serve(w, r, func() {
		switch r.Method {
		case http.MethodGet:
			raw, ok, err := h.store.GetSystemSetting(r.Context(), s.key)
			crud.CheckInt(err, apperr.LogPhrase(s.loadKey))
			v, err := s.load(raw, ok)
			crud.Check(err)
			response.WriteJSON(w, http.StatusOK, v)
		case http.MethodPut:
			v := crud.MustDecode[T](r)
			if s.validate != nil {
				crud.Check(s.validate(&v))
			}
			data, err := json.Marshal(v)
			crud.CheckInt(err, apperr.LogPhrase(s.saveKey))
			prev, hadPrev, err := h.store.GetSystemSetting(r.Context(), s.key)
			crud.CheckInt(err, apperr.LogPhrase(s.loadKey))
			crud.CheckInt(h.store.SetSystemSetting(r.Context(), s.key, string(data)), apperr.LogPhrase(s.saveKey))
			if s.apply != nil {
				if err := s.apply(v); err != nil {
					rbErr := h.store.DeleteSystemSetting(r.Context(), s.key)
					if hadPrev {
						rbErr = h.store.SetSystemSetting(r.Context(), s.key, prev)
					}
					if rbErr != nil {
						logutil.Errorf("settings %s: apply (%v) & rollback (%v) failed", s.key, err, rbErr)
					}
					crud.Fail(apperr.NewInternal(apperr.LogPhrase(s.saveKey), err))
				}
			}
			detail := "{}"
			if s.diffAudit {
				detail = shared.AuditJSONDiff(s.key, prev, string(data))
			} else if s.detail != nil {
				detail = s.detail(v)
			}
			crud.Audit(h.audit, r, "settings_updated", "system_setting", s.key, detail)
			response.WriteJSON(w, http.StatusOK, v)
		}
	})
}

func lenientLoad[T any](raw string, ok bool) (T, error) {
	var v T
	if ok {
		_ = json.Unmarshal([]byte(raw), &v)
	}
	return v, nil
}

func (h *Handler) serveBoolFlag(w http.ResponseWriter, r *http.Request, key, field, loadKey, saveKey string, apply func(bool)) {
	serveSetting(h, w, r, settingSpec[map[string]bool]{
		key: key, loadKey: loadKey, saveKey: saveKey,
		load: func(raw string, ok bool) (map[string]bool, error) {
			val := true
			var m map[string]*bool
			if ok && json.Unmarshal([]byte(raw), &m) == nil && m[field] != nil {
				val = *m[field]
			}
			return map[string]bool{field: val}, nil
		},
		validate: func(v *map[string]bool) error { *v = map[string]bool{field: (*v)[field]}; return nil },
		apply:    wrapApply(apply != nil, func(v map[string]bool) { apply(v[field]) }),
		detail:   func(v map[string]bool) string { return fmt.Sprintf(`{%q:%t}`, field, v[field]) },
	})
}

type acmeSettings struct {
	Enabled bool   `json:"enabled"`
	Email   string `json:"email"`
}

type mingwSettings struct {
	X64 string `json:"x64"`
	X86 string `json:"x86"`
}

type guardReq struct {
	Rule      string `json:"rule"`
	Key       string `json:"key"`
	IP        string `json:"ip"`
	Note      string `json:"note"`
	Hours     int    `json:"hours"`
	Permanent bool   `json:"permanent"`
}

type mailReq struct {
	Email  string `json:"email"`
	Reason string `json:"reason"`
}

func (h *Handler) HandleACME(w http.ResponseWriter, r *http.Request) {
	serveSetting(h, w, r, settingSpec[acmeSettings]{
		key: "acme", loadKey: "settings.acme_load_failed", saveKey: "settings.acme_save_failed", load: lenientLoad[acmeSettings],
		validate: func(v *acmeSettings) error { v.Email = strings.TrimSpace(v.Email); return nil },
		apply:    wrapApply(h.applyACME != nil, func(v acmeSettings) { h.applyACME(v.Enabled, v.Email) }),
		detail:   func(v acmeSettings) string { return fmt.Sprintf(`{"enabled":%t}`, v.Enabled) },
	})
}

func (h *Handler) HandleNotification(w http.ResponseWriter, r *http.Request) {
	h.serveBoolFlag(w, r, "notification", "credential_alert_once", "settings.notify_load_failed", "settings.notify_save_failed", h.applyNotification)
}

func (h *Handler) HandleLLM(w http.ResponseWriter, r *http.Request) {
	h.serveBoolFlag(w, r, "llm", "allow_private_endpoints", "settings.llm_load_failed", "settings.llm_save_failed", nil)
}

func (h *Handler) HandleConnectivity(w http.ResponseWriter, r *http.Request) {
	h.serveBoolFlag(w, r, "connectivity", "allow_private_targets", "settings.connectivity_load_failed", "settings.connectivity_save_failed", h.applyConnectivity)
}

func (h *Handler) HandleMinGW(w http.ResponseWriter, r *http.Request) {
	serveSetting(h, w, r, settingSpec[mingwSettings]{
		key: "mingw", loadKey: "settings.mingw_load_failed", saveKey: "settings.mingw_save_failed",
		load: lenientLoad[mingwSettings],
		validate: func(v *mingwSettings) error {
			v.X64, v.X86 = strings.TrimSpace(v.X64), strings.TrimSpace(v.X86)
			for _, p := range [][2]string{{"x64", v.X64}, {"x86", v.X86}} {
				if p[1] != "" && payloadbuild.ValidateCompilerPath(p[1]) != nil {
					return apperr.NewValidationKey(msg.M(contract.CompilerPathInvalid, msg.Params{"arch": p[0], "path": p[1]}))
				}
			}
			return nil
		},
		apply: wrapApply(h.applyMinGW != nil, func(v mingwSettings) { h.applyMinGW(v.X64, v.X86) }),
		detail: func(v mingwSettings) string {
			return fmt.Sprintf(`{"x64_set":%t,"x86_set":%t}`, v.X64 != "", v.X86 != "")
		},
	})
}

func ReadMinGW(ctx context.Context, st store.Store) (string, string) {
	if raw, ok, err := st.GetSystemSetting(ctx, "mingw"); err == nil && ok {
		s, _ := lenientLoad[mingwSettings](raw, ok)
		return s.X64, s.X86
	}
	return "", ""
}

func (h *Handler) HandleMCP(w http.ResponseWriter, r *http.Request) {
	serveSetting(h, w, r, settingSpec[mcpsvc.Settings]{
		key: mcpsvc.SettingsKey, loadKey: "settings.mcp_load_failed", saveKey: "settings.mcp_save_failed",
		load: func(raw string, ok bool) (mcpsvc.Settings, error) {
			v, _ := lenientLoad[mcpsvc.Settings](raw, ok)
			v.Normalize()
			return v, nil
		},
		validate: func(v *mcpsvc.Settings) error {
			for _, g := range v.Groups {
				if trimmed := strings.TrimSpace(g); trimmed != "" && !mcpsvc.GroupKnown(trimmed) {
					return apperr.NewValidationKey(msg.M(contract.SettingsMCPUnknownGroup, msg.Params{"group": trimmed}))
				}
			}
			v.Normalize()
			return nil
		},
		detail: func(v mcpsvc.Settings) string {
			return fmt.Sprintf(`{"enabled":%t,"allow_sending":%t,"groups":%d}`, v.Enabled, v.AllowSending, len(v.Groups))
		},
	})
}

func loadRetentionPolicy(raw string, ok bool) (dto.RetentionPolicy, error) {
	var v dto.RetentionPolicy
	if !ok || json.Unmarshal([]byte(raw), &v) != nil {
		return dto.DefaultRetentionPolicy(), nil
	}
	return v.WithDefaults(), nil
}

func ReadRetentionPolicy(ctx context.Context, st store.Store) dto.RetentionPolicy {
	raw, ok, err := st.GetSystemSetting(ctx, "retention_policy")
	v, _ := loadRetentionPolicy(raw, err == nil && ok)
	return v
}

func (h *Handler) HandleRetention(w http.ResponseWriter, r *http.Request) {
	serveSetting(h, w, r, settingSpec[dto.RetentionPolicy]{
		key: "retention_policy", loadKey: "settings.retention_load_failed", saveKey: "settings.retention_save_failed",
		load: loadRetentionPolicy,
		validate: func(v *dto.RetentionPolicy) error {
			for _, c := range []struct {
				f         string
				v, lo, hi int
			}{
				{"audit_log_days", v.AuditLogDays, 7, 3650}, {"visit_log_days", v.VisitLogDays, 7, 3650},
				{"notification_days", v.NotificationDays, 1, 365},
			} {
				if c.v < c.lo || c.v > c.hi {
					return apperr.NewValidationKey(msg.M("settings.retention_range", msg.Params{"field": c.f, "min": c.lo, "max": c.hi}))
				}
			}
			return nil
		},
		apply:     wrapApply(h.applyRetention != nil, h.applyRetention),
		diffAudit: true,
	})
}
