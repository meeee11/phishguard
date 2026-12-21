package notification

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	domainnotification "fishtool/internal/domain/notification"
	"fishtool/internal/logutil"
	"fishtool/internal/service/events"
	"fishtool/internal/store"
	"fishtool/pkg/i18n"
	"fishtool/pkg/safeweb"
)

const (
	TopicNotifications      = events.TopicNotifications
	ChannelFeishu           = "feishu"
	ChannelWeCom            = "wecom"
	ChannelDingTalk         = "dingtalk"
	ChannelWebhook          = "webhook"
	FeishuSettingKey        = "feishu_webhook"
	WebhooksSettingKey      = "notification_webhooks"
	webhookTimeout          = 5 * time.Second
	shutdownDrainTimeout    = 5 * time.Second
	webhookSecretLabel      = "notification.webhook_secret"
	webhookQueueDepth       = 64
	channelCacheTTL         = 10 * time.Second
	LevelInfo               = domainnotification.LevelInfo
	LevelWarning            = domainnotification.LevelWarning
	LevelCritical           = domainnotification.LevelCritical
	TypeCampaignCompleted   = domainnotification.TypeCampaignCompleted
	TypeCampaignAutoPaused  = domainnotification.TypeCampaignAutoPaused
	TypeCredentialSubmitted = domainnotification.TypeCredentialSubmitted
	TypeFileDownloaded      = domainnotification.TypeFileDownloaded
	TypeFormSubmitAbuse     = domainnotification.TypeFormSubmitAbuse
	TypeTest                = domainnotification.TypeTest
)

type StoredWebhookChannel struct {
	Enabled   bool   `json:"enabled"`
	URL       string `json:"url"`
	SecretEnc string `json:"secret_enc,omitempty"`
	Secret    string `json:"secret,omitempty"`
}
type StoredNotificationWebhooks struct {
	Feishu   StoredWebhookChannel `json:"feishu"`
	WeCom    StoredWebhookChannel `json:"wecom"`
	DingTalk StoredWebhookChannel `json:"dingtalk"`
	Webhook  StoredWebhookChannel `json:"webhook"`
}
type StoredFeishuSetting struct {
	URL       string `json:"url"`
	SecretEnc string `json:"secret_enc,omitempty"`
	Secret    string `json:"secret,omitempty"`
}
type Notifier interface {
	Notify(ctx context.Context, in Input)
}
type Input struct{ Level, Type, Title, Body, Link, CampaignID string }
type Store interface {
	CreateNotification(ctx context.Context, n store.Notification) (store.Notification, error)
	GetSystemSetting(ctx context.Context, key string) (string, bool, error)
}
type webhookTarget struct{ Channel, URL, Secret string }

type Service struct {
	store          Store
	broker         *events.Broker
	client         *http.Client
	decryptMu      sync.RWMutex
	decryptFn      func(ciphertext, label string) (string, error)
	cacheMu        sync.RWMutex
	cachedHooks    []webhookTarget
	cacheExpires   time.Time
	queue          chan Input
	wg             sync.WaitGroup
	closeOnce      sync.Once
	shutdownCtx    context.Context
	shutdownCancel context.CancelFunc
	mu             sync.Mutex
	closed         bool
}

func New(st Store, broker *events.Broker) *Service {
	shutdownCtx, shutdownCancel := context.WithCancel(context.Background())
	s := &Service{
		store: st, broker: broker, client: safeweb.NewClientWithTimeout(webhookTimeout),
		queue: make(chan Input, webhookQueueDepth), shutdownCtx: shutdownCtx, shutdownCancel: shutdownCancel,
	}
	const webhookWorkers = 4
	s.wg.Add(webhookWorkers)
	for range webhookWorkers {
		go s.drainWebhooks()
	}
	return s
}

func (s *Service) SetSecretDecryptor(fn func(ciphertext, label string) (string, error)) {
	if s != nil {
		s.decryptMu.Lock()
		s.decryptFn = fn
		s.decryptMu.Unlock()
	}
}

func (s *Service) InvalidateChannelCache() {
	if s != nil {
		s.cacheMu.Lock()
		s.cachedHooks, s.cacheExpires = nil, time.Time{}
		s.cacheMu.Unlock()
	}
}

func (s *Service) cachedActiveWebhooks(ctx context.Context) []webhookTarget {
	s.cacheMu.RLock()
	if !s.cacheExpires.IsZero() && time.Now().Before(s.cacheExpires) {
		out := s.cachedHooks
		s.cacheMu.RUnlock()
		return out
	}
	s.cacheMu.RUnlock()
	targets, ok := s.activeWebhooksChecked(ctx)
	if !ok {
		return nil
	}
	s.cacheMu.Lock()
	s.cachedHooks, s.cacheExpires = targets, time.Now().Add(channelCacheTTL)
	s.cacheMu.Unlock()
	return targets
}

func (s *Service) drainWebhooks() {
	defer s.wg.Done()
	for in := range s.queue {
		if s.shutdownCtx.Err() != nil {
			logutil.Warnf("notification: shutdown drain budget exceeded, dropping remaining queued webhook alerts")
			return
		}
		targets := s.cachedActiveWebhooks(s.shutdownCtx)
		if len(targets) == 0 {
			continue
		}
		var wg sync.WaitGroup
		for _, tgt := range targets {
			wg.Add(1)
			go func(t webhookTarget) {
				defer wg.Done()
				for attempt := 0; attempt < 2 && s.shutdownCtx.Err() == nil; attempt++ {
					reqCtx, cancel := context.WithTimeout(s.shutdownCtx, webhookTimeout)
					_, err := SendChannelMessage(reqCtx, s.client, t.Channel, t.URL, t.Secret, in)
					cancel()
					if err == nil || s.shutdownCtx.Err() != nil {
						return
					}
					if attempt == 0 {
						timer := time.NewTimer(500 * time.Millisecond)
						select {
						case <-timer.C:
						case <-s.shutdownCtx.Done():
							timer.Stop()
							return
						}
						continue
					}
					logutil.Warnf("notification: %s delivery failed: %v", t.Channel, err)
				}
			}(tgt)
		}
		wg.Wait()
	}
}

func (s *Service) Close() {
	if s == nil || s.queue == nil {
		return
	}
	s.closeOnce.Do(func() {
		s.mu.Lock()
		s.closed = true
		close(s.queue)
		s.mu.Unlock()
		done := make(chan struct{})
		go func() { s.wg.Wait(); close(done) }()
		timer := time.NewTimer(shutdownDrainTimeout)
		defer timer.Stop()
		select {
		case <-done:
		case <-timer.C:
			logutil.Warnf("notification: webhook drain exceeded %s during shutdown, cancelling in-flight requests", shutdownDrainTimeout)
			s.shutdownCancel()
			<-done
		}
		s.shutdownCancel()
	})
	s.wg.Wait()
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func (s *Service) Notify(ctx context.Context, in Input) {
	n, err := s.store.CreateNotification(ctx, store.Notification{
		Level: in.Level, Type: in.Type, Title: in.Title, Body: in.Body, Link: in.Link, CampaignID: in.CampaignID,
	})
	if err != nil {
		logutil.Errorf("notification: persist %q: %v", in.Type, err)
		return
	}
	if s.broker != nil {
		s.broker.Publish(events.Event{Topic: TopicNotifications, Type: events.TypeNotificationNew})
	}
	if len(s.cachedActiveWebhooks(context.WithoutCancel(ctx))) == 0 {
		return
	}
	item := Input{
		firstNonEmpty(n.Level, in.Level), firstNonEmpty(n.Type, in.Type),
		firstNonEmpty(n.Title, in.Title), firstNonEmpty(n.Body, in.Body),
		firstNonEmpty(n.Link, in.Link), firstNonEmpty(n.CampaignID, in.CampaignID),
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		logutil.Warnf("notification: webhook worker closed, dropping %q", item.Type)
		return
	}
	select {
	case s.queue <- item:
	default:
		logutil.Warnf("notification: webhook queue full (depth %d), dropping %q", webhookQueueDepth, item.Type)
	}
}

func (s *Service) decryptSecret(channel, secretEnc, legacyPlain string) (string, bool) {
	enc := strings.TrimSpace(secretEnc)
	if enc == "" {
		return strings.TrimSpace(legacyPlain), true
	}
	s.decryptMu.RLock()
	fn := s.decryptFn
	s.decryptMu.RUnlock()
	if fn == nil {
		logutil.Errorf("notification: %s has encrypted secret but no decryptor is wired", channel)
		return "", false
	}
	plain, err := fn(enc, webhookSecretLabel)
	if err != nil {
		logutil.Errorf("notification: decrypt %s webhook secret: %v", channel, err)
		return "", false
	}
	return strings.TrimSpace(plain), true
}

func (s *Service) activeWebhooksChecked(ctx context.Context) ([]webhookTarget, bool) {
	raw, ok, err := s.store.GetSystemSetting(ctx, WebhooksSettingKey)
	if err != nil {
		logutil.Warnf("notification: read %s failed: %v", WebhooksSettingKey, err)
		return nil, false
	}
	out := make([]webhookTarget, 0)
	addTarget := func(ch, rawURL, secEnc, legacyPlain string) {
		if u := strings.TrimSpace(rawURL); u != "" {
			if sec, decOK := s.decryptSecret(ch, secEnc, legacyPlain); decOK {
				out = append(out, webhookTarget{ch, u, sec})
			}
		}
	}
	if ok {
		var probe map[string]json.RawMessage
		if json.Unmarshal([]byte(raw), &probe) == nil {
			hasAny := false
			for _, ch := range []string{ChannelFeishu, ChannelWeCom, ChannelDingTalk, ChannelWebhook} {
				rawCh, exists := probe[ch]
				if !exists {
					continue
				}
				hasAny = true
				var c StoredWebhookChannel
				if json.Unmarshal(rawCh, &c) == nil && c.Enabled {
					addTarget(ch, c.URL, c.SecretEnc, c.Secret)
				}
			}
			if hasAny {
				return out, true
			}
		}
	}
	if raw, ok, err := s.store.GetSystemSetting(ctx, FeishuSettingKey); err == nil && ok {
		var f StoredFeishuSetting
		if json.Unmarshal([]byte(raw), &f) == nil {
			addTarget(ChannelFeishu, f.URL, f.SecretEnc, f.Secret)
		}
	}
	return out, true
}

func hmacSHA256(key, data []byte) []byte {
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write(data)
	return mac.Sum(nil)
}

func notifText(ctx context.Context, zh, en string) string {
	if i18n.Lang(ctx) == i18n.EN {
		return en
	}
	return zh
}

func validateHTTPSWebhookURL(ctx context.Context, raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "https" || u.Hostname() == "" {
		return nil, errors.New(notifText(ctx, "webhook 地址无效（必须为 https）", "invalid webhook URL (must use https)"))
	}
	return u, nil
}

func formatTextAlert(in Input) string {
	title, body := strings.TrimSpace(in.Title), strings.TrimSpace(in.Body)
	if title == "" || body == "" {
		return title + body
	}
	return title + "\n" + body
}

func sanitizeWebhookErr(err error) error {
	if err == nil {
		return nil
	}
	var ue *url.Error
	if errors.As(err, &ue) && ue != nil {
		host := ""
		if u, perr := url.Parse(ue.URL); perr == nil && u.Host != "" {
			host = u.Scheme + "://" + u.Host + "/..."
		}
		return fmt.Errorf("%s %s: %w", ue.Op, host, ue.Err)
	}
	return err
}

func postWebhookJSON(ctx context.Context, client *http.Client, rawURL string, body any, setHeaders func(*http.Request, []byte)) (int, []byte, error) {
	if client == nil {
		client = safeweb.NewStrictHTTPSClient(webhookTimeout)
	}
	if _, err := validateHTTPSWebhookURL(ctx, rawURL); err != nil {
		return 0, nil, err
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return 0, nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimSpace(rawURL), bytes.NewReader(payload))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if setHeaders != nil {
		setHeaders(req, payload)
	}
	res, err := client.Do(req)
	if err != nil {
		return 0, nil, sanitizeWebhookErr(err)
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 4096))
		res.Body.Close()
	}()
	respBody, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	return res.StatusCode, respBody, nil
}

func postBotJSON(ctx context.Context, client *http.Client, webhookURL, label string, body any, ack any) error {
	status, respBody, err := postWebhookJSON(ctx, client, webhookURL, body, nil)
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return fmt.Errorf(notifText(ctx, "%s返回 HTTP %d", "%s returned HTTP %d"), label, status)
	}
	if err := json.Unmarshal(respBody, ack); err != nil {
		return fmt.Errorf(notifText(ctx, "%s返回非 JSON 响应", "%s returned non-JSON response"), label)
	}
	return nil
}

func SendChannelMessage(ctx context.Context, client *http.Client, channel, webhookURL, secret string, in Input) (bool, error) {
	switch channel {
	case ChannelFeishu:
		return SendFeishuMessage(ctx, client, webhookURL, secret, formatTextAlert(in))
	case ChannelWeCom, ChannelDingTalk:
		targetURL, label := webhookURL, notifText(ctx, "企业微信", "WeCom")
		if channel == ChannelDingTalk {
			label = notifText(ctx, "钉钉", "DingTalk")
			u, err := validateHTTPSWebhookURL(ctx, webhookURL)
			if err != nil {
				return false, err
			}
			if secret = strings.TrimSpace(secret); secret != "" {
				ts := strconv.FormatInt(time.Now().UnixMilli(), 10)
				q := u.Query()
				q.Set("timestamp", ts)
				q.Set("sign", base64.StdEncoding.EncodeToString(hmacSHA256([]byte(secret), []byte(ts+"\n"+secret))))
				u.RawQuery = q.Encode()
			}
			targetURL = u.String()
		}
		var ack struct {
			ErrCode int    `json:"errcode"`
			ErrMsg  string `json:"errmsg"`
		}
		if err := postBotJSON(ctx, client, targetURL, label, map[string]any{"msgtype": "text", "text": map[string]string{"content": formatTextAlert(in)}}, &ack); err != nil {
			return false, err
		}
		if ack.ErrCode != 0 {
			return false, fmt.Errorf(notifText(ctx, "%s拒绝消息: %s", "%s rejected message: %s"), label, ack.ErrMsg)
		}
		return true, nil
	case ChannelWebhook:
		now := time.Now().UTC()
		body := map[string]any{
			"source": "phishguard", "level": firstNonEmpty(in.Level, LevelInfo), "type": in.Type,
			"title": in.Title, "body": in.Body, "link": in.Link, "campaign_id": in.CampaignID, "timestamp": now.Format(time.RFC3339),
		}
		status, _, err := postWebhookJSON(ctx, client, webhookURL, body, func(req *http.Request, payload []byte) {
			req.Header.Set("User-Agent", "PHISHGUARD-Webhook/1.0")
			if s := strings.TrimSpace(secret); s != "" {
				ts := strconv.FormatInt(now.Unix(), 10)
				req.Header.Set("X-PhishGuard-Timestamp", ts)
				req.Header.Set("X-PhishGuard-Signature", "sha256="+hex.EncodeToString(hmacSHA256([]byte(s), append([]byte(ts+"."), payload...))))
			}
		})
		if err != nil {
			return false, err
		}
		if status < 200 || status >= 300 {
			return false, fmt.Errorf(notifText(ctx, "Webhook 返回 HTTP %d", "Webhook returned HTTP %d"), status)
		}
		return true, nil
	default:
		return false, fmt.Errorf(notifText(ctx, "不支持的通知渠道: %s", "unsupported notification channel: %s"), channel)
	}
}

func SendFeishuMessage(ctx context.Context, client *http.Client, webhookURL, secret, text string) (bool, error) {
	body := map[string]any{"msg_type": "text", "content": map[string]string{"text": text}}
	if secret = strings.TrimSpace(secret); secret != "" {
		ts := strconv.FormatInt(time.Now().Unix(), 10)
		body["timestamp"], body["sign"] = ts, base64.StdEncoding.EncodeToString(hmacSHA256([]byte(ts+"\n"+secret), nil))
	}
	var ack struct {
		Code       int    `json:"code"`
		StatusCode int    `json:"StatusCode"`
		Msg        string `json:"msg"`
		StatusMsg  string `json:"StatusMessage"`
	}
	feishuLabel := notifText(ctx, "飞书", "Feishu")
	if err := postBotJSON(ctx, client, webhookURL, feishuLabel, body, &ack); err != nil {
		return false, err
	}
	if ack.Code != 0 || ack.StatusCode != 0 {
		return false, fmt.Errorf(notifText(ctx, "飞书拒绝消息: %s", "Feishu rejected message: %s"), firstNonEmpty(ack.Msg, ack.StatusMsg))
	}
	return true, nil
}
