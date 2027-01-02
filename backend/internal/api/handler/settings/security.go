package settings

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/mail"
	"phishguard/internal/api/dto"
	"phishguard/internal/api/handler/crud"
	"phishguard/internal/api/response"
	"phishguard/internal/api/shared"
	domainsite "phishguard/internal/domain/site"
	domainsmtp "phishguard/internal/domain/smtp"
	"phishguard/internal/guard"
	"phishguard/internal/logutil"
	"phishguard/internal/secret"
	"phishguard/internal/store"
	"phishguard/pkg/apperr"
	"phishguard/pkg/contract"
	"phishguard/pkg/msg"
	"phishguard/pkg/proxytrust"
	"phishguard/pkg/validator"
	"strconv"
	"strings"
	"time"
)

func (h *Handler) HandleUAFilters(w http.ResponseWriter, r *http.Request) {
	norm := func(s dto.UAFiltersSettingsRequest) dto.UAFiltersSettingsRequest {
		rules, seen := make([]dto.UAFilterRuleRequest, 0, len(s.Rules)), make(map[string]struct{}, len(s.Rules))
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
		return dto.UAFiltersSettingsRequest{Rules: rules}
	}
	serveSetting(h, w, r, settingSpec[dto.UAFiltersSettingsRequest]{
		key: "ua_filter_rules", loadKey: "settings.ua_load_failed", saveKey: "settings.ua_save_failed",
		load: func(raw string, ok bool) (dto.UAFiltersSettingsRequest, error) {
			v := dto.UAFiltersSettingsRequest{Rules: []dto.UAFilterRuleRequest{}}
			if ok {
				crud.CheckInt(json.Unmarshal([]byte(raw), &v), "ua parse failed")
				v = norm(v)
			}
			return v, nil
		},
		validate: func(v *dto.UAFiltersSettingsRequest) error {
			*v = norm(*v)
			crud.ReqVal(len(v.Rules) <= 200, "settings.ua_rule_limit")
			return nil
		},
	})
}

func (h *Handler) HandleAccessGuard(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		switch r.Method {
		case http.MethodGet:
			response.WriteJSON(w, http.StatusOK, map[string]any{
				"config": h.guard.Config(), "events": h.guard.Events(), "stats": h.guard.Stats(), "manual_bans": h.guard.ManualBans(),
			})
		case http.MethodPut:
			cfg := h.guard.Config()
			crud.Check(crud.Decode(r, &cfg))
			prevRaw, _ := json.Marshal(h.guard.Config())
			if err := h.guard.UpdateConfig(cfg); err != nil {
				crud.Fail(apperr.NewValidation(err.Error()))
			}
			saved := h.saveJSON(r.Context(), "access_guard", cfg, "guard save failed")
			crud.Audit(h.audit, r, "settings_updated", "system_setting", "access_guard", shared.AuditJSONDiff("access_guard", string(prevRaw), saved))
			response.WriteJSON(w, http.StatusOK, cfg)
		}
	})
}

func (h *Handler) HandleAccessGuardUnban(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		req := crud.MustDecode[guardReq](r)
		crud.ReqVal(req.Key != "", "settings.guard.ip_required")
		crud.ReqNF(h.guard.Unban(req.Rule, req.Key), "settings.guard.block_not_found")
		crud.Audit(h.audit, r, "access_guard_unban", "system_setting", "access_guard", fmt.Sprintf(`{"rule":%q,"key":%q}`, req.Rule, req.Key))
		writeOK(w)
	})
}

func (h *Handler) HandleAccessGuardBans(w http.ResponseWriter, r *http.Request) {
	persist := func() error {
		data, err := json.Marshal(h.guard.ManualBans())
		if err != nil {
			return err
		}
		return h.store.SetSystemSetting(r.Context(), "guard_manual_bans", string(data))
	}
	crud.Serve(w, r, func() {
		switch r.Method {
		case http.MethodPost:
			req := crud.MustDecode[guardReq](r)
			ip, ok := guard.NormalizeManualBanTarget(req.IP)
			crud.ReqVal(ok, "settings.guard.ip_invalid")
			var dur time.Duration
			hours := 0
			permanent := req.Permanent || req.Hours <= 0
			if !permanent {
				hours = min(req.Hours, 24*365)
				dur = time.Duration(hours) * time.Hour
			}
			prev := h.guard.ManualBans()
			note := strings.TrimSpace(req.Note)
			h.guard.AddManualBan(ip, note, dur)
			if err := persist(); err != nil {
				h.guard.SetManualBans(prev)
				crud.CheckInt(err, "persist manual bans failed")
			}
			crud.Audit(h.audit, r, "access_guard_ban", "system_setting", "access_guard", fmt.Sprintf(`{"ip":%q,"note":%q,"hours":%d,"permanent":%t}`, ip, note, hours, permanent))
			writeOK(w)
		case http.MethodDelete:
			ip := strings.TrimSpace(crud.MustDecode[guardReq](r).IP)
			prev := h.guard.ManualBans()
			crud.ReqNF(h.guard.RemoveManualBan(ip), "settings.guard.ban_not_found")
			if err := persist(); err != nil {
				h.guard.SetManualBans(prev)
				crud.CheckInt(err, "persist manual bans failed")
			}
			crud.Audit(h.audit, r, "access_guard_unban", "system_setting", "access_guard", fmt.Sprintf(`{"ip":%q,"manual":true}`, ip))
			writeOK(w)
		}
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

func mustValidMailbox(raw string) string {
	addr := strings.TrimSpace(raw)
	if parsed, err := mail.ParseAddress(addr); err == nil {
		addr = parsed.Address
	}
	at := strings.LastIndex(addr, "@")
	crud.ReqVal(addr != "" && len(addr) <= 254 && !strings.ContainsAny(addr, " \t\r\n<>,;\"") && at > 0 && at < len(addr)-1, "settings.banned_email_invalid")
	return addr
}

func (h *Handler) HandleBannedEmails(w http.ResponseWriter, r *http.Request) {
	if h.store == nil {
		response.WriteAppError(w, r, apperr.NewServiceUnavailable("banned email store unavailable"))
		return
	}
	crud.Serve(w, r, func() {
		switch r.Method {
		case http.MethodGet:
			page, pageSize := shared.PageParams(r)
			q := strings.TrimSpace(r.URL.Query().Get("q"))
			source := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("source")))
			items, total, err := h.store.ListBannedEmails(r.Context(), q, source, page, pageSize)
			crud.CheckInt(err, apperr.LogPhrase("settings.banned_emails_query_failed"))
			counts, err := h.store.CountBannedEmails(r.Context())
			crud.CheckInt(err, apperr.LogPhrase("settings.banned_emails_query_failed"))
			if items == nil {
				items = []store.BannedEmail{}
			}
			var dropped int64
			if h.guard != nil {
				dropped = h.guard.Stats()[guard.EntryEmailBlock]
			}
			response.WriteJSON(w, http.StatusOK, dto.BannedEmailsResponse{
				Data: items, Total: total, Page: page, PageSize: pageSize, Counts: counts, Dropped: dropped,
			})
		case http.MethodPost:
			req := crud.MustDecode[mailReq](r)
			addr := mustValidMailbox(req.Email)
			created, err := h.store.UpsertBannedEmail(r.Context(), store.BannedEmail{
				Email:  addr,
				Source: domainsmtp.BanSourceManual,
				Reason: strings.TrimSpace(req.Reason),
			})
			crud.CheckInt(err, "upsert banned email failed")
			if h.guard != nil {
				h.guard.AddBlockedEmail(created.Email)
			}
			crud.Audit(h.audit, r, "banned_email_added", "banned_email", created.Email, fmt.Sprintf(`{"reason":%q}`, created.Reason))
			response.WriteJSON(w, http.StatusCreated, created)
		case http.MethodDelete:
			addr := strings.TrimSpace(r.URL.Query().Get("email"))
			crud.ReqVal(addr != "", "settings.banned_email_invalid")
			if err := h.store.DeleteBannedEmail(r.Context(), addr); err != nil {
				crud.ReqNF(!errors.Is(err, store.ErrNotFound), "settings.banned_email_not_found")
				crud.Fail(apperr.NewInternal("delete banned email failed", err))
			}
			if h.guard != nil {
				h.guard.RemoveBlockedEmail(addr)
			}
			crud.Audit(h.audit, r, "banned_email_removed", "banned_email", strings.ToLower(addr), "{}")
			writeOK(w)
		}
	})
}

type trustedProxiesSettings struct {
	Spec       string `json:"spec"`
	FlagSpec   string `json:"flag_spec"`
	StoredSpec string `json:"stored_spec"`
	Origin     string `json:"origin"`
	Stored     bool   `json:"stored"`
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
			Origin: shared.TrustedProxiesOrigin(), Stored: shared.TrustedProxiesStored(),
		})
	}
	crud.Serve(w, r, func() {
		switch r.Method {
		case http.MethodGet:
			writeState()
		case http.MethodPut:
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
		}
	})
}

func (h *Handler) HandleVhostPorts(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		switch r.Method {
		case http.MethodGet:
			response.WriteJSON(w, http.StatusOK, h.currentVhostPorts(r.Context()))
		case http.MethodPut:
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
			if h.store != nil {
				if sites, _, err := h.store.ListSiteServices(r.Context(), "", "", 0, 0); err == nil {
					for _, ss := range sites {
						if ss.ServingMode == "" || ss.ServingMode == string(domainsite.ServingModePort) {
							checkPort(ss.Port, "site.conflict_port_taken", ss.Name)
						}
					}
				}
				if listeners, _, err := h.store.ListListeners(r.Context(), "", 0, 0); err == nil {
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
		}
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
