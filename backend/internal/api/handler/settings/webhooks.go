package settings

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	neturl "net/url"
	"phishguard/internal/api/dto"
	"phishguard/internal/api/handler/crud"
	"phishguard/internal/api/response"
	"phishguard/internal/api/shared"
	domainnotification "phishguard/internal/domain/notification"
	"phishguard/internal/service/notification"
	"phishguard/pkg/apperr"
	"phishguard/pkg/i18n"
	"phishguard/pkg/msg"
	"phishguard/pkg/safeweb"
	"strings"
	"time"
)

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
		var cfg notification.StoredNotificationWebhooks
		crud.CheckInt(json.Unmarshal([]byte(raw), &cfg), "webhook load failed")
		return cfg
	}
	return notification.StoredNotificationWebhooks{}
}

func (h *Handler) saveStoredWebhooks(ctx context.Context, cfg notification.StoredNotificationWebhooks) {
	h.saveJSON(ctx, notification.WebhooksSettingKey, cfg, "webhook save failed")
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
	if upd.Events == nil {
		next.Events = domainnotification.EffectiveWebhookEvents(existing.Events)
	} else {
		norm, bad := domainnotification.NormalizeWebhookEvents(upd.Events)
		if bad != "" {
			crud.Fail(apperr.NewValidationKey(msg.M("settings.webhook_events_invalid", msg.Params{"event": bad})))
		}
		if next.Enabled && len(norm) == 0 {
			crud.Fail(apperr.NewValidationKey(msg.M("settings.webhook_events_required", nil)))
		}
		next.Events = norm
	}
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
	}
	return next
}

func toWebhooksResponse(cfg notification.StoredNotificationWebhooks) dto.NotificationWebhooksResponse {
	view := func(ch notification.StoredWebhookChannel) dto.WebhookChannelView {
		u := strings.TrimSpace(ch.URL)
		return dto.WebhookChannelView{
			Enabled: ch.Enabled && u != "", URL: u, SecretSet: strings.TrimSpace(ch.SecretEnc) != "",
			Events: domainnotification.EffectiveWebhookEvents(ch.Events),
		}
	}
	return dto.NotificationWebhooksResponse{Feishu: view(cfg.Feishu), WeCom: view(cfg.WeCom), DingTalk: view(cfg.DingTalk), Webhook: view(cfg.Webhook)}
}

func (h *Handler) HandleWebhooks(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		switch r.Method {
		case http.MethodGet:
			response.WriteJSON(w, http.StatusOK, toWebhooksResponse(h.loadStoredWebhooks(r.Context())))
		case http.MethodPut:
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
		}
	})
}

func (h *Handler) HandleWebhookTest(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		req := crud.MustDecode[dto.WebhookTestRequest](r)
		ch := strings.ToLower(strings.TrimSpace(req.Channel))
		crud.ReqVal(ch == notification.ChannelFeishu || ch == notification.ChannelWeCom || ch == notification.ChannelDingTalk || ch == notification.ChannelWebhook, "settings.webhook_channel_invalid")
		supportsSecret := ch != notification.ChannelWeCom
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
		crud.ReqVal(target != "", "settings.webhook_missing")
		var sec string
		if supportsSecret && !req.ClearSecret {
			switch {
			case req.Secret != nil && strings.TrimSpace(*req.Secret) != "":
				sec = strings.TrimSpace(*req.Secret)
			case urlOverridden:
				// Never use a stored signing secret against a caller-supplied different URL.
			case strings.TrimSpace(stored.SecretEnc) != "":
				if h.secret == nil {
					crud.Fail(apperr.NewInternal("webhook secret decrypt failed", errors.New("secret service not configured")))
				}
				plain, err := h.secret.Decrypt(strings.TrimSpace(stored.SecretEnc), shared.LabelNotificationWebhook)
				crud.CheckInt(err, "webhook secret decrypt failed")
				sec = strings.TrimSpace(plain)
			}
			crud.ReqVal(len(sec) <= 256, "settings.webhook_secret_invalid")
		}
		if _, err := safeweb.ValidateURL(target); err != nil {
			response.WriteJSON(w, http.StatusOK, dto.ActionOKResponse{OK: false, Message: i18n.RenderCtx(r.Context(), msg.M("settings.webhook_url_blocked", nil))})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
		defer cancel()
		sendErr := notification.SendChannelMessage(ctx, safeweb.NewStrictHTTPSClient(8*time.Second), ch, target, sec, notification.Input{
			Level: notification.LevelInfo, Type: notification.TypeTest,
			Title: i18n.T(ctx, "settings.webhook_test_title"), Body: i18n.T(ctx, "settings.webhook_test_body"),
		})
		res := dto.ActionOKResponse{OK: sendErr == nil}
		if sendErr != nil {
			res.Message = sendErr.Error()
		}
		response.WriteJSON(w, http.StatusOK, res)
	})
}
