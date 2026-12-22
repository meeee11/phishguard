package settings

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/mail"
	neturl "net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"fishtool/internal/api/dto"
	"fishtool/internal/api/handler/crud"
	"fishtool/internal/api/response"
	"fishtool/internal/api/shared"
	domainsite "fishtool/internal/domain/site"
	"fishtool/internal/geoip"
	"fishtool/internal/guard"
	"fishtool/internal/logutil"
	mcpsvc "fishtool/internal/mcp"
	"fishtool/internal/secret"
	beaconservice "fishtool/internal/service/beacon"
	"fishtool/internal/service/notification"
	"fishtool/internal/store"
	"fishtool/internal/updater"
	"fishtool/internal/util"
	"fishtool/pkg/apperr"
	"fishtool/pkg/contract"
	"fishtool/pkg/i18n"
	"fishtool/pkg/msg"
	"fishtool/pkg/proxytrust"
	"fishtool/pkg/safeweb"
	"fishtool/pkg/validator"
)

const (
	VhostPortsSettingKey         = "site_vhost_ports"
	GeoIPIntranetZonesSettingKey = "geoip_intranet_zones"
)

type VhostPortRunner interface {
	VhostPorts() (int, int)
	ApplyVhostPorts(int, int) error
}
type Handler struct {
	store, maintenance, sitePortStore store.Store
	bounces                           store.BounceStore
	audit                             shared.AuditFn
	applyACME                         func(bool, string)
	applyNotification                 func(bool)
	applyConnectivity                 func(bool)
	applyMinGW                        func(string, string)
	applyRetention                    func(dto.RetentionPolicy)
	runRetention                      func(context.Context) dto.RetentionRunResult
	onWebhooksChanged                 func()
	onGeoIPChanged                    func()
	guard                             *guard.Guard
	secret                            *shared.SecretService
	geoip                             *geoip.Service
	updater                           *updater.Service
	verifyPassword                    func(r *http.Request, password string) (string, error)
	vhostPorts                        VhostPortRunner
	adminListenAddr                   string
	dataDir                           string
}

func New(st store.Store, a shared.AuditFn) *Handler               { return &Handler{store: st, audit: a} }
func (h *Handler) SetAccessGuard(g *guard.Guard)                  { h.guard = g }
func (h *Handler) SetSecretService(s *shared.SecretService)       { h.secret = s }
func (h *Handler) SetGeoIP(g *geoip.Service)                      { h.geoip = g }
func (h *Handler) SetApplyACME(fn func(bool, string))             { h.applyACME = fn }
func (h *Handler) SetApplyNotification(fn func(bool))             { h.applyNotification = fn }
func (h *Handler) SetApplyConnectivity(fn func(bool))             { h.applyConnectivity = fn }
func (h *Handler) SetApplyMinGW(fn func(string, string))          { h.applyMinGW = fn }
func (h *Handler) SetMaintenanceStore(st store.Store)             { h.maintenance = st }
func (h *Handler) SetBounceStore(st store.BounceStore)            { h.bounces = st }
func (h *Handler) SetApplyRetention(fn func(dto.RetentionPolicy)) { h.applyRetention = fn }
func (h *Handler) SetRunRetention(fn func(context.Context) dto.RetentionRunResult) {
	h.runRetention = fn
}
func (h *Handler) SetAdminListenAddr(addr string) { h.adminListenAddr = addr }
func (h *Handler) SetDataDir(dir string)          { h.dataDir = strings.TrimSpace(dir) }
func (h *Handler) SetVhostPorts(r VhostPortRunner, s store.Store) {
	h.vhostPorts, h.sitePortStore = r, s
}
func (h *Handler) SetOnWebhooksChanged(fn func()) {
	if h != nil {
		h.onWebhooksChanged = fn
	}
}
func (h *Handler) SetOnGeoIPChanged(fn func()) {
	if h != nil {
		h.onGeoIPChanged = fn
	}
}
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
	crud.ServeMethod(w, r, map[string]func(){
		http.MethodGet: func() {
			raw, ok, err := h.store.GetSystemSetting(r.Context(), s.key)
			crud.CheckInt(err, apperr.LogPhrase(s.loadKey))
			v, err := s.load(raw, ok)
			crud.Check(err)
			response.WriteJSON(w, http.StatusOK, v)
		},
		http.MethodPut: func() {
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
		},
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

type uaFilterRule struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Pattern string `json:"pattern"`
	Enabled bool   `json:"enabled"`
}
type uaFilterSettings struct {
	Rules []uaFilterRule `json:"rules"`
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
	Rule, Key, IP, Note string
	Hours               int
}
type mailReq struct{ Email, Note, Reason string }

func (h *Handler) HandleUAFilters(w http.ResponseWriter, r *http.Request) {
	norm := func(s uaFilterSettings) uaFilterSettings {
		rules, seen := make([]uaFilterRule, 0, len(s.Rules)), make(map[string]struct{}, len(s.Rules))
		for _, rule := range s.Rules {
			rule.ID, rule.Name, rule.Pattern = strings.TrimSpace(rule.ID), strings.TrimSpace(rule.Name), strings.TrimSpace(rule.Pattern)
			if rule.Pattern == "" {
				continue
			}
			if rule.ID == "" {
				id, _ := secret.Token(128)
				if len(id) > 16 {
					id = id[:16]
				}
				rule.ID = cmp.Or(id, rule.Pattern)
			}
			if _, dup := seen[rule.ID]; !dup {
				seen[rule.ID] = struct{}{}
				rules = append(rules, rule)
			}
		}
		return uaFilterSettings{Rules: rules}
	}
	serveSetting(h, w, r, settingSpec[uaFilterSettings]{
		key: "ua_filter_rules", loadKey: "settings.ua_load_failed", saveKey: "settings.ua_save_failed",
		load: func(raw string, ok bool) (uaFilterSettings, error) {
			v := uaFilterSettings{Rules: []uaFilterRule{}}
			if ok {
				crud.CheckInt(json.Unmarshal([]byte(raw), &v), "ua parse failed")
				v = norm(v)
			}
			return v, nil
		},
		validate: func(v *uaFilterSettings) error {
			*v = norm(*v)
			crud.ReqVal(len(v.Rules) <= 200, "settings.ua_rule_limit")
			for _, rule := range v.Rules {
				crud.ReqVal(rule.Pattern != "", "settings.ua_rule_empty")
			}
			return nil
		},
	})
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
				if p[1] != "" && beaconservice.ValidateCompilerPath(p[1]) != nil {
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
	def := dto.RetentionPolicy{AutoCleanup: false, AuditLogDays: 365, VisitLogDays: 180, EventArchiveDays: 90, NotificationDays: 30}
	var v dto.RetentionPolicy
	if !ok || json.Unmarshal([]byte(raw), &v) != nil {
		return def, nil
	}
	for _, p := range [][2]*int{{&v.AuditLogDays, &def.AuditLogDays}, {&v.VisitLogDays, &def.VisitLogDays}, {&v.EventArchiveDays, &def.EventArchiveDays}, {&v.NotificationDays, &def.NotificationDays}} {
		if *p[0] <= 0 {
			*p[0] = *p[1]
		}
	}
	return v, nil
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
				{"event_archive_days", v.EventArchiveDays, 7, 3650}, {"notification_days", v.NotificationDays, 1, 365},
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
func channelHasSecret(ch notification.StoredWebhookChannel) bool {
	return strings.TrimSpace(ch.SecretEnc) != "" || strings.TrimSpace(ch.Secret) != ""
}
func (h *Handler) sealSecret(plain string) string {
	if plain = strings.TrimSpace(plain); plain == "" {
		return ""
	}
	if h.secret == nil {
		crud.Fail(apperr.NewInternal("webhook secret seal failed", errors.New("secret service not configured")))
	}
	enc, err := h.secret.Encrypt(plain, shared.LabelNotificationWebhook)
	crud.CheckInt(err, "webhook secret seal failed")
	return enc
}
func (h *Handler) loadStoredWebhooks(ctx context.Context) notification.StoredNotificationWebhooks {
	if raw, ok, err := h.store.GetSystemSetting(ctx, notification.WebhooksSettingKey); err != nil {
		crud.Fail(apperr.NewInternal("webhook load failed", err))
	} else if ok {
		var probe map[string]json.RawMessage
		crud.CheckInt(json.Unmarshal([]byte(raw), &probe), "webhook load failed")
		if len(probe) == 0 || probe["feishu"] != nil || probe["wecom"] != nil || probe["dingtalk"] != nil || probe["webhook"] != nil {
			var cfg notification.StoredNotificationWebhooks
			crud.CheckInt(json.Unmarshal([]byte(raw), &cfg), "webhook load failed")
			return cfg
		}
	}
	if fRaw, fOK, err := h.store.GetSystemSetting(ctx, notification.FeishuSettingKey); err != nil {
		crud.Fail(apperr.NewInternal("feishu load failed", err))
	} else if fOK {
		var legacy notification.StoredFeishuSetting
		crud.CheckInt(json.Unmarshal([]byte(fRaw), &legacy), "feishu load failed")
		u := strings.TrimSpace(legacy.URL)
		return notification.StoredNotificationWebhooks{
			Feishu: notification.StoredWebhookChannel{Enabled: u != "", URL: u, SecretEnc: strings.TrimSpace(legacy.SecretEnc), Secret: strings.TrimSpace(legacy.Secret)},
		}
	}
	return notification.StoredNotificationWebhooks{}
}
func (h *Handler) saveStoredWebhooks(ctx context.Context, cfg notification.StoredNotificationWebhooks) {
	h.saveJSON(ctx, notification.WebhooksSettingKey, cfg, "webhook save failed")
	var mirror notification.StoredFeishuSetting
	if cfg.Feishu.Enabled && strings.TrimSpace(cfg.Feishu.URL) != "" {
		mirror.URL, mirror.SecretEnc = strings.TrimSpace(cfg.Feishu.URL), cfg.Feishu.SecretEnc
	}
	if b, err := json.Marshal(mirror); err == nil {
		_ = h.store.SetSystemSetting(ctx, notification.FeishuSettingKey, string(b))
	}
	if h.onWebhooksChanged != nil {
		h.onWebhooksChanged()
	}
}
func (h *Handler) mergeWebhookChannel(existing notification.StoredWebhookChannel, upd dto.WebhookChannelUpdate, supportsSecret bool, urlErrKey, secretErrKey msg.Key) notification.StoredWebhookChannel {
	u, sec := strings.TrimSpace(upd.URL), strings.TrimSpace(upd.Secret)
	crud.ReqVal(!supportsSecret || len(sec) <= 256, secretErrKey)
	if u != "" {
		parsed, err := neturl.Parse(u)
		crud.ReqVal(err == nil && parsed.Scheme == "https" && parsed.Hostname() != "", urlErrKey)
	} else {
		crud.ReqVal(!upd.Enabled, urlErrKey)
	}
	next := notification.StoredWebhookChannel{Enabled: upd.Enabled && u != "", URL: u}
	if !supportsSecret || upd.ClearSecret {
		return next
	}
	urlChanged := u != strings.TrimSpace(existing.URL)
	switch {
	case sec != "":
		next.SecretEnc = h.sealSecret(sec)
	case urlChanged:
		// Never carry over a stored write-only secret to a different webhook endpoint URL.
		next.SecretEnc = ""
	case strings.TrimSpace(existing.SecretEnc) != "":
		next.SecretEnc = strings.TrimSpace(existing.SecretEnc)
	case strings.TrimSpace(existing.Secret) != "":
		next.SecretEnc = h.sealSecret(existing.Secret)
	}
	return next
}
func toWebhooksResponse(cfg notification.StoredNotificationWebhooks) dto.NotificationWebhooksResponse {
	view := func(ch notification.StoredWebhookChannel) dto.WebhookChannelView {
		u := strings.TrimSpace(ch.URL)
		return dto.WebhookChannelView{Enabled: ch.Enabled && u != "", URL: u, SecretSet: channelHasSecret(ch)}
	}
	return dto.NotificationWebhooksResponse{Feishu: view(cfg.Feishu), WeCom: view(cfg.WeCom), DingTalk: view(cfg.DingTalk), Webhook: view(cfg.Webhook)}
}
func (h *Handler) HandleWebhooks(w http.ResponseWriter, r *http.Request) {
	crud.ServeMethod(w, r, map[string]func(){
		http.MethodGet: func() { response.WriteJSON(w, http.StatusOK, toWebhooksResponse(h.loadStoredWebhooks(r.Context()))) },
		http.MethodPut: func() {
			req, existing := crud.MustDecode[dto.UpdateNotificationWebhooksRequest](r), h.loadStoredWebhooks(r.Context())
			var enabled []string
			merge := func(name string, cur notification.StoredWebhookChannel, upd dto.WebhookChannelUpdate, sec bool) notification.StoredWebhookChannel {
				ch := h.mergeWebhookChannel(cur, upd, sec, "settings.webhook_invalid", "settings.webhook_secret_invalid")
				if ch.Enabled {
					enabled = append(enabled, name)
				}
				return ch
			}
			next := notification.StoredNotificationWebhooks{
				Feishu:   merge(notification.ChannelFeishu, existing.Feishu, req.Feishu, true),
				WeCom:    merge(notification.ChannelWeCom, existing.WeCom, req.WeCom, false),
				DingTalk: merge(notification.ChannelDingTalk, existing.DingTalk, req.DingTalk, true),
				Webhook:  merge(notification.ChannelWebhook, existing.Webhook, req.Webhook, true),
			}
			h.saveStoredWebhooks(r.Context(), next)
			detail, _ := json.Marshal(map[string]any{"enabled_channels": enabled})
			crud.Audit(h.audit, r, "settings_updated", "system_setting", notification.WebhooksSettingKey, string(detail))
			response.WriteJSON(w, http.StatusOK, toWebhooksResponse(next))
		},
	})
}
func (h *Handler) runWebhookProbe(w http.ResponseWriter, r *http.Request, ch string, req dto.WebhookTestRequest, supportsSecret, checkLen bool, missingKey, blockedKey msg.Key, decryptLog string, send func(context.Context, *http.Client, string, string) (bool, error)) {
	var stored notification.StoredWebhookChannel
	needSec := supportsSecret && !req.ClearSecret && (req.Secret == nil || strings.TrimSpace(*req.Secret) == "")
	if req.URL == nil || needSec {
		all := h.loadStoredWebhooks(r.Context())
		stored = map[string]notification.StoredWebhookChannel{
			notification.ChannelFeishu: all.Feishu, notification.ChannelWeCom: all.WeCom,
			notification.ChannelDingTalk: all.DingTalk, notification.ChannelWebhook: all.Webhook,
		}[ch]
	}
	target := strings.TrimSpace(stored.URL)
	urlOverridden := false
	if req.URL != nil && strings.TrimSpace(*req.URL) != "" {
		cand := strings.TrimSpace(*req.URL)
		if target == "" || cand != target {
			urlOverridden = true
		}
		target = cand
	}
	crud.ReqVal(target != "", missingKey)
	var sec string
	if supportsSecret && !req.ClearSecret {
		switch {
		case req.Secret != nil && strings.TrimSpace(*req.Secret) != "":
			sec = strings.TrimSpace(*req.Secret)
		case urlOverridden:
			// Never use a stored signing secret against a caller-supplied different URL.
		case strings.TrimSpace(stored.SecretEnc) != "":
			if h.secret == nil {
				crud.Fail(apperr.NewInternal(decryptLog, errors.New("secret service not configured")))
			}
			plain, err := h.secret.Decrypt(strings.TrimSpace(stored.SecretEnc), shared.LabelNotificationWebhook)
			crud.CheckInt(err, decryptLog)
			sec = strings.TrimSpace(plain)
		default:
			sec = strings.TrimSpace(stored.Secret)
		}
		crud.ReqVal(!checkLen || len(sec) <= 256, "settings.webhook_secret_invalid")
	}
	if _, err := safeweb.ValidateURL(target); err != nil {
		response.WriteJSON(w, http.StatusOK, dto.ActionOKResponse{OK: false, Message: i18n.RenderCtx(r.Context(), msg.M(blockedKey, nil))})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	sentOK, sendErr := send(ctx, safeweb.NewStrictHTTPSClient(8*time.Second), target, sec)
	res := dto.ActionOKResponse{OK: sentOK}
	if sendErr != nil {
		res.Message = sendErr.Error()
	}
	response.WriteJSON(w, http.StatusOK, res)
}
func (h *Handler) HandleWebhookTest(w http.ResponseWriter, r *http.Request) {
	crud.ServeMethod(w, r, map[string]func(){http.MethodPost: func() {
		req := crud.MustDecode[dto.WebhookTestRequest](r)
		ch := strings.ToLower(strings.TrimSpace(req.Channel))
		crud.ReqVal(ch == notification.ChannelFeishu || ch == notification.ChannelWeCom || ch == notification.ChannelDingTalk || ch == notification.ChannelWebhook, "settings.webhook_channel_invalid")
		h.runWebhookProbe(w, r, ch, req, ch != notification.ChannelWeCom, true,
			"settings.webhook_missing", "settings.webhook_url_blocked", "webhook secret decrypt failed",
			func(ctx context.Context, cli *http.Client, target, sec string) (bool, error) {
				return notification.SendChannelMessage(ctx, cli, ch, target, sec, notification.Input{
					Level: notification.LevelInfo, Type: notification.TypeTest,
					Title: i18n.T(ctx, "settings.webhook_test_title"), Body: i18n.T(ctx, "settings.webhook_test_body"),
				})
			})
	}})
}
func (h *Handler) HandleFeishu(w http.ResponseWriter, r *http.Request) {
	crud.ServeMethod(w, r, map[string]func(){
		http.MethodGet: func() {
			cfg := h.loadStoredWebhooks(r.Context())
			response.WriteJSON(w, http.StatusOK, dto.FeishuSettingsResponse{URL: strings.TrimSpace(cfg.Feishu.URL), SecretSet: channelHasSecret(cfg.Feishu)})
		},
		http.MethodPut: func() {
			req, existing := crud.MustDecode[dto.UpdateFeishuSettingsRequest](r), h.loadStoredWebhooks(r.Context())
			u := strings.TrimSpace(req.URL)
			existing.Feishu = h.mergeWebhookChannel(existing.Feishu, dto.WebhookChannelUpdate{Enabled: u != "", URL: u, Secret: req.Secret, ClearSecret: req.ClearSecret}, true, "settings.feishu_invalid", "settings.feishu_secret_invalid")
			h.saveStoredWebhooks(r.Context(), existing)
			crud.Audit(h.audit, r, "settings_updated", "system_setting", notification.FeishuSettingKey, "{}")
			response.WriteJSON(w, http.StatusOK, dto.FeishuSettingsResponse{URL: existing.Feishu.URL, SecretSet: channelHasSecret(existing.Feishu)})
		},
	})
}
func (h *Handler) HandleFeishuTest(w http.ResponseWriter, r *http.Request) {
	crud.ServeMethod(w, r, map[string]func(){http.MethodPost: func() {
		var req dto.WebhookTestRequest
		if body, err := io.ReadAll(r.Body); err == nil && len(bytes.TrimSpace(body)) > 0 {
			r.Body = io.NopCloser(bytes.NewReader(body))
			crud.Check(crud.Decode(r, &req))
		}
		h.runWebhookProbe(w, r, notification.ChannelFeishu, req, true, false,
			"settings.feishu_missing", "settings.feishu_url_blocked", "feishu secret decrypt failed",
			func(ctx context.Context, cli *http.Client, target, sec string) (bool, error) {
				return notification.SendFeishuMessage(ctx, cli, target, sec, i18n.T(ctx, "settings.feishu_test_message"))
			})
	}})
}
func (h *Handler) HandleAccessGuard(w http.ResponseWriter, r *http.Request) {
	crud.ServeMethod(w, r, map[string]func(){
		http.MethodGet: func() {
			response.WriteJSON(w, http.StatusOK, map[string]any{
				"config": h.guard.Config(), "events": h.guard.Events(), "stats": h.guard.Stats(), "manual_bans": h.guard.ManualBans(),
			})
		},
		http.MethodPut: func() {
			cfg := h.guard.Config()
			crud.Check(crud.Decode(r, &cfg))
			prevRaw, _ := json.Marshal(h.guard.Config())
			if err := h.guard.UpdateConfig(cfg); err != nil {
				crud.Fail(apperr.NewValidation(err.Error()))
			}
			saved := h.saveJSON(r.Context(), "access_guard", cfg, "guard save failed")
			crud.Audit(h.audit, r, "settings_updated", "system_setting", "access_guard", shared.AuditJSONDiff("access_guard", string(prevRaw), saved))
			response.WriteJSON(w, http.StatusOK, cfg)
		},
	})
}
func (h *Handler) HandleAccessGuardUnban(w http.ResponseWriter, r *http.Request) {
	crud.ServeMethod(w, r, map[string]func(){http.MethodPost: func() {
		req := crud.MustDecode[guardReq](r)
		crud.ReqVal(req.Key != "", "settings.guard.ip_required")
		crud.ReqNF(h.guard.Unban(req.Rule, req.Key), "settings.guard.block_not_found")
		crud.Audit(h.audit, r, "access_guard_unban", "system_setting", "access_guard", fmt.Sprintf(`{"rule":%q,"key":%q}`, req.Rule, req.Key))
		writeOK(w)
	}})
}
func (h *Handler) HandleAccessGuardBans(w http.ResponseWriter, r *http.Request) {
	persist := func() {
		data, err := json.Marshal(h.guard.ManualBans())
		if err == nil {
			err = h.store.SetSystemSetting(r.Context(), "guard_manual_bans", string(data))
		}
		if err != nil {
			logutil.Errorf("persist manual bans: %v", err)
		}
	}
	crud.ServeMethod(w, r, map[string]func(){
		http.MethodPost: func() {
			req := crud.MustDecode[guardReq](r)
			ip := strings.TrimSpace(req.IP)
			if host, _, err := net.SplitHostPort(ip); err == nil && host != "" {
				ip = host
			}
			crud.ReqVal(net.ParseIP(ip) != nil, "settings.guard.ip_invalid")
			hours := req.Hours
			if hours <= 0 || hours > 24*30 {
				hours = 24
			}
			h.guard.AddManualBan(ip, strings.TrimSpace(req.Note), time.Duration(hours)*time.Hour)
			persist()
			crud.Audit(h.audit, r, "access_guard_ban", "system_setting", "access_guard", fmt.Sprintf(`{"ip":%q,"note":%q,"hours":%d}`, ip, req.Note, hours))
			writeOK(w)
		},
		http.MethodDelete: func() {
			ip := crud.MustDecode[guardReq](r).IP
			crud.ReqNF(h.guard.RemoveManualBan(strings.TrimSpace(ip)), "settings.guard.ban_not_found")
			persist()
			crud.Audit(h.audit, r, "access_guard_unban", "system_setting", "access_guard", fmt.Sprintf(`{"ip":%q,"manual":true}`, ip))
			writeOK(w)
		},
	})
}
func (h *Handler) LoadManualBans(raw string) {
	var bans []guard.ManualBan
	if err := json.Unmarshal([]byte(raw), &bans); err != nil {
		logutil.Errorf("load manual bans: %v", err)
		return
	}
	h.guard.SetManualBans(bans)
}

type blockedEmailsSetting struct {
	Emails []guard.BlockedEmail `json:"emails"`
}

func (h *Handler) HandleBlockedEmails(w http.ResponseWriter, r *http.Request) {
	writeState := func() {
		response.WriteJSON(w, http.StatusOK, map[string]any{"emails": h.guard.BlockedEmails(), "dropped": h.guard.Stats()[guard.EntryEmailBlock]})
	}
	commit := func(action, email string) {
		h.saveJSON(r.Context(), "blocked_emails", blockedEmailsSetting{Emails: h.guard.BlockedEmails()}, "blocked email save failed")
		crud.Audit(h.audit, r, action, "system_setting", "blocked_emails", fmt.Sprintf(`{"email":%q}`, email))
		writeState()
	}
	crud.ServeMethod(w, r, map[string]func(){
		http.MethodGet: writeState,
		http.MethodPost: func() {
			req := crud.MustDecode[mailReq](r)
			addr := mustValidMailbox(req.Email)
			h.guard.AddBlockedEmail(guard.BlockedEmail{Email: addr, Note: strings.TrimSpace(req.Note), CreatedAt: util.Now().Format(time.RFC3339)})
			commit("blocked_email_added", addr)
		},
		http.MethodDelete: func() {
			want := strings.TrimSpace(crud.MustDecode[mailReq](r).Email)
			crud.ReqNF(h.guard.RemoveBlockedEmail(want), "settings.blocked_email_not_found")
			commit("blocked_email_removed", want)
		},
	})
}
func (h *Handler) LoadBlockedEmails(raw string) {
	var s blockedEmailsSetting
	if json.Unmarshal([]byte(raw), &s) == nil {
		h.guard.SetBlockedEmails(s.Emails)
	}
}
func mustValidMailbox(raw string) string {
	addr := strings.TrimSpace(raw)
	if parsed, err := mail.ParseAddress(addr); err == nil {
		addr = parsed.Address
	}
	at := strings.LastIndex(addr, "@")
	crud.ReqVal(addr != "" && len(addr) <= 254 && !strings.ContainsAny(addr, " \t\r\n<>,;\"") && at > 0 && at < len(addr)-1, "settings.blocked_email_invalid")
	return addr
}
func (h *Handler) HandleBounces(w http.ResponseWriter, r *http.Request) {
	if h.bounces == nil {
		response.WriteAppError(w, r, apperr.NewServiceUnavailable("bounce suppression store unavailable"))
		return
	}
	crud.ServeMethod(w, r, map[string]func(){
		http.MethodGet: func() {
			page, pageSize := shared.PageParams(r)
			items, total, err := h.bounces.ListEmailBounces(r.Context(), strings.TrimSpace(r.URL.Query().Get("q")), page, pageSize)
			crud.WriteListResponse(w, r, items, total, page, pageSize, err, "settings.bounces_query_failed")
		},
		http.MethodPost: func() {
			req := crud.MustDecode[mailReq](r)
			created, err := h.bounces.RecordEmailBounce(r.Context(), store.EmailBounce{Email: mustValidMailbox(req.Email), Reason: cmp.Or(strings.TrimSpace(req.Reason), "manual suppression")})
			crud.CheckInt(err, "record bounce failed")
			crud.Audit(h.audit, r, "email_bounce_added", "email_bounce", created.Email, fmt.Sprintf(`{"reason":%q}`, created.Reason))
			response.WriteJSON(w, http.StatusCreated, created)
		},
		http.MethodDelete: func() {
			addr := strings.TrimSpace(r.URL.Query().Get("email"))
			if addr == "" {
				addr = strings.TrimSpace(crud.MustDecode[mailReq](r).Email)
			}
			crud.ReqVal(addr != "", "settings.blocked_email_invalid")
			if err := h.bounces.DeleteEmailBounce(r.Context(), addr); err != nil {
				crud.ReqNF(!errors.Is(err, store.ErrNotFound), "settings.bounce_not_found")
				crud.Fail(apperr.NewInternal("delete bounce failed", err))
			}
			crud.Audit(h.audit, r, "email_bounce_removed", "email_bounce", strings.ToLower(addr), "{}")
			writeOK(w)
		},
	})
}

type trustedProxiesSettings struct {
	Spec          string `json:"spec"`
	FlagSpec      string `json:"flag_spec"`
	StoredSpec    string `json:"stored_spec"`
	EffectiveSpec string `json:"effective_spec"`
	Origin        string `json:"origin"`
	Stored        bool   `json:"stored"`
}

func (h *Handler) HandleTrustedProxies(w http.ResponseWriter, r *http.Request) {
	writeState := func() {
		stored := ""
		if raw, ok, err := h.store.GetSystemSetting(r.Context(), "trusted_proxies"); err == nil && ok {
			s, _ := lenientLoad[trustedProxiesSettings](raw, ok)
			stored = s.Spec
		}
		response.WriteJSON(w, http.StatusOK, trustedProxiesSettings{
			Spec: shared.TrustedProxiesSpec(), FlagSpec: shared.TrustedProxiesFlag(), StoredSpec: stored,
			EffectiveSpec: shared.TrustedProxiesSpec(), Origin: shared.TrustedProxiesOrigin(), Stored: shared.TrustedProxiesStored(),
		})
	}
	crud.ServeMethod(w, r, map[string]func(){
		http.MethodGet: writeState,
		http.MethodPut: func() {
			spec := strings.Join(strings.Fields(strings.ReplaceAll(crud.MustDecode[trustedProxiesSettings](r).Spec, ",", " ")), ",")
			if spec == "" {
				crud.CheckInt(h.store.DeleteSystemSetting(r.Context(), "trusted_proxies"), "proxies clear failed")
				if flag := shared.TrustedProxiesFlag(); flag != "" {
					crud.CheckInt(shared.SetTrustedProxies(flag), "proxies apply failed")
				} else {
					shared.ResetTrustedProxiesToDefault()
				}
				shared.MarkTrustedProxiesStored(false)
				crud.Audit(h.audit, r, "settings_cleared", "system_setting", "trusted_proxies", "{}")
				writeState()
				return
			}
			if err := proxytrust.ValidateSpec(spec); err != nil {
				crud.Fail(apperr.NewValidationKey(msg.M(contract.SettingsInvalidTrustedProxies, msg.Params{"detail": err.Error()})))
			}
			saved := h.saveJSON(r.Context(), "trusted_proxies", trustedProxiesSettings{Spec: spec}, "proxies save failed")
			crud.CheckInt(shared.SetTrustedProxiesFromSettings(spec), "proxies apply failed")
			crud.Audit(h.audit, r, "settings_updated", "system_setting", "trusted_proxies", saved)
			writeState()
		},
	})
}
func (h *Handler) HandleVhostPorts(w http.ResponseWriter, r *http.Request) {
	crud.ServeMethod(w, r, map[string]func(){
		http.MethodGet: func() { response.WriteJSON(w, http.StatusOK, h.currentVhostPorts(r.Context())) },
		http.MethodPut: func() {
			req, v := crud.MustDecode[dto.VhostPortsConfig](r), validator.NewCtx(r.Context())
			v.Range("http_port", req.HTTPPort, 1, 65535)
			v.Range("tls_port", req.TLSPort, 1, 65535)
			if v.Valid() && req.HTTPPort == req.TLSPort {
				v.CustomKey("tls_port", "settings.vhost_ports_same", nil)
			}
			crud.MustValid(v)
			checkPort := func(p int, key, holder string) {
				for _, pf := range [2]struct {
					f string
					p int
				}{{"http_port", req.HTTPPort}, {"tls_port", req.TLSPort}} {
					if pf.p == p {
						v.CustomKey(pf.f, key, msg.Params{"port": pf.p, "holder": holder})
					}
				}
			}
			if _, ps, err := net.SplitHostPort(h.adminListenAddr); err == nil {
				if ap, err := strconv.Atoi(ps); err == nil && ap >= 1 && ap <= 65535 {
					checkPort(ap, "site.conflict_port_admin", "")
				}
			}
			if h.sitePortStore != nil {
				if sites, _, err := h.sitePortStore.ListSiteServices(r.Context(), "", 0, 0); err == nil {
					for _, ss := range sites {
						if ss.ServingMode == "" || ss.ServingMode == string(domainsite.ServingModePort) {
							checkPort(ss.Port, "site.conflict_port_taken", ss.Name)
						}
					}
				}
				if listeners, _, err := h.sitePortStore.ListListeners(r.Context(), "", 0, 0); err == nil {
					for _, l := range listeners {
						checkPort(l.Port, "site.conflict_port_taken", l.Name)
					}
				}
			}
			crud.MustValid(v)
			prev, data, prevRaw := h.currentVhostPorts(r.Context()), crud.Must(json.Marshal(req)), ""
			if h.store != nil {
				if raw, ok, err := h.store.GetSystemSetting(r.Context(), VhostPortsSettingKey); err == nil && ok {
					prevRaw = raw
				}
			}
			if h.vhostPorts != nil {
				if err := h.vhostPorts.ApplyVhostPorts(req.HTTPPort, req.TLSPort); err != nil {
					crud.Fail(apperr.NewConflict(err.Error()))
				}
			}
			if h.store != nil {
				if err := h.store.SetSystemSetting(r.Context(), VhostPortsSettingKey, string(data)); err != nil {
					if h.vhostPorts != nil && prev != req {
						if rbErr := h.vhostPorts.ApplyVhostPorts(prev.HTTPPort, prev.TLSPort); rbErr != nil {
							logutil.Errorf("settings %s: save (%v) & rollback (%v) failed", VhostPortsSettingKey, err, rbErr)
						}
					}
					crud.Fail(apperr.NewInternal("save vhost ports failed", err))
				}
			}
			crud.Audit(h.audit, r, "settings_updated", "system_setting", VhostPortsSettingKey, shared.AuditJSONDiff(VhostPortsSettingKey, prevRaw, string(data)))
			response.WriteJSON(w, http.StatusOK, req)
		},
	})
}
func (h *Handler) currentVhostPorts(ctx context.Context) dto.VhostPortsConfig {
	if h.vhostPorts != nil {
		hp, tp := h.vhostPorts.VhostPorts()
		return dto.VhostPortsConfig{HTTPPort: cmp.Or(hp, 80), TLSPort: cmp.Or(tp, 443)}
	}
	if h.store != nil {
		if raw, ok, err := h.store.GetSystemSetting(ctx, VhostPortsSettingKey); err == nil && ok {
			var cfg dto.VhostPortsConfig
			if json.Unmarshal([]byte(raw), &cfg) == nil && cfg.HTTPPort >= 1 && cfg.HTTPPort <= 65535 && cfg.TLSPort >= 1 && cfg.TLSPort <= 65535 && cfg.HTTPPort != cfg.TLSPort {
				return cfg
			}
		}
	}
	return dto.VhostPortsConfig{HTTPPort: 80, TLSPort: 443}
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
	crud.ServeMethod(w, r, map[string]func(){
		http.MethodGet: func() {
			svc := h.geoip
			if svc == nil {
				svc = &geoip.Service{}
			}
			response.WriteJSON(w, http.StatusOK, svc.Status())
		},
		http.MethodDelete: func() {
			h.requireGeoIP()
			target := strings.TrimSpace(r.URL.Query().Get("target"))
			checkGeoIPErr(h.geoip.Remove(target), "geoip remove failed")
			h.notifyGeoIPChanged()
			crud.Audit(h.audit, r, "geoip_removed", "system_setting", "geoip", fmt.Sprintf(`{"target":%q}`, target))
			response.WriteJSON(w, http.StatusOK, h.geoip.Status())
		},
	})
}
func (h *Handler) HandleGeoIPZones(w http.ResponseWriter, r *http.Request) {
	crud.ServeMethod(w, r, map[string]func(){
		http.MethodGet: func() {
			zones := []geoip.IntranetZone{}
			if h.geoip != nil {
				zones = h.geoip.IntranetZones()
			}
			response.WriteJSON(w, http.StatusOK, map[string]any{"zones": zones})
		},
		http.MethodPut: func() {
			h.requireGeoIP()
			req := crud.MustDecode[struct {
				Zones []geoip.IntranetZone `json:"zones"`
			}](r)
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
		},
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
func (h *Handler) serveMaintenance(w http.ResponseWriter, r *http.Request, ready bool, fn func()) {
	crud.Serve(w, r, func() {
		if !ready {
			crud.Fail(apperr.NewServiceUnavailableKey(msg.M("error.not_configured", nil)))
		}
		_ = http.NewResponseController(w).SetWriteDeadline(time.Time{})
		fn()
	})
}
func (h *Handler) HandleRetentionRun(w http.ResponseWriter, r *http.Request) {
	h.serveMaintenance(w, r, h.runRetention != nil, func() {
		res := h.runRetention(r.Context())
		h.auditJSON(r, "retention_executed", "system_setting", "retention_policy", res)
		response.WriteJSON(w, http.StatusOK, res)
	})
}
func (h *Handler) HandleDBBackup(w http.ResponseWriter, r *http.Request) {
	h.serveMaintenance(w, r, h.maintenance != nil, func() {
		release, ok := shared.BeginExport(w, r)
		if !ok {
			return
		}
		defer release()
		stageBase := ""
		if h.dataDir != "" {
			stageBase = filepath.Join(h.dataDir, "backups")
			crud.CheckInt(os.MkdirAll(stageBase, 0o700), "prepare backup directory")
		}
		tmpDir := crud.Must(os.MkdirTemp(stageBase, "fishtool-backup-*"))
		defer os.RemoveAll(tmpDir)
		tmpPath := filepath.Join(tmpDir, "snapshot.db")
		crud.CheckInt(h.maintenance.BackupTo(r.Context(), tmpPath), "backup database")
		f := crud.Must(os.Open(tmpPath))
		defer f.Close()
		stat := crud.Must(f.Stat())
		filename := fmt.Sprintf("fishtool-backup-%s.db", util.Now().Format("20060102-150405"))
		for k, v := range map[string]string{
			"Content-Type": "application/octet-stream", "Content-Disposition": response.AttachmentFilename(filename),
			"Content-Length": strconv.FormatInt(stat.Size(), 10), "Cache-Control": "no-store",
			"X-Content-Type-Options": "nosniff",
		} {
			w.Header().Set(k, v)
		}
		w.WriteHeader(http.StatusOK)
		written, copyErr := io.Copy(w, f)
		if copyErr != nil {
			logutil.Errorf("stream db backup %s failed after %d/%d bytes: %v", filename, written, stat.Size(), copyErr)
		}
		crud.Audit(h.audit, r, "db_backup_downloaded", "database", "sqlite", fmt.Sprintf(`{"filename":%q,"bytes":%d,"bytes_sent":%d,"complete":%v}`, filename, stat.Size(), written, copyErr == nil && written == stat.Size()))
	})
}
func (h *Handler) HandleDBVacuum(w http.ResponseWriter, r *http.Request) {
	h.serveMaintenance(w, r, h.maintenance != nil, func() {
		bAlloc, bFree, err := h.maintenance.DBPageStats(r.Context())
		crud.CheckInt(err, "read db stats before vacuum")
		crud.CheckInt(h.maintenance.Vacuum(r.Context()), "vacuum database")
		aAlloc, aFree, err := h.maintenance.DBPageStats(r.Context())
		crud.CheckInt(err, "read db stats after vacuum")
		res := dto.DBVacuumResponse{
			AllocatedBytesBefore: bAlloc, AllocatedBytesAfter: aAlloc,
			FreeBytesBefore: bFree, FreeBytesAfter: aFree, ReclaimedBytes: max(int64(0), bAlloc-aAlloc),
		}
		h.auditJSON(r, "db_vacuumed", "database", "sqlite", res)
		response.WriteJSON(w, http.StatusOK, res)
	})
}
