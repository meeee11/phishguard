package notification

import (
	"context"
	"encoding/json"
	"testing"

	"phishguard/internal/store"
)

type fakeNotifStore struct {
	setting string
	created []store.Notification
}

func (f *fakeNotifStore) CreateNotification(_ context.Context, n store.Notification) (store.Notification, error) {
	f.created = append(f.created, n)
	return n, nil
}
func (f *fakeNotifStore) GetSystemSetting(_ context.Context, key string) (string, bool, error) {
	if key == WebhooksSettingKey && f.setting != "" {
		return f.setting, true, nil
	}
	return "", false, nil
}

func TestWebhookPerChannelEventFiltering(t *testing.T) {
	cfg := StoredNotificationWebhooks{
		Feishu: StoredWebhookChannel{
			Enabled: true,
			URL:     "https://open.feishu.cn/open-apis/bot/v2/hook/test",
			Events:  []string{TypeLinkClicked, TypeCredentialSubmitted},
		},
		WeCom: StoredWebhookChannel{
			Enabled: true,
			URL:     "https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=test",
			Events:  []string{TypeCampaignAutoPaused},
		},
		DingTalk: StoredWebhookChannel{
			Enabled: true,
			URL:     "https://oapi.dingtalk.com/robot/send?access_token=test",
			// Omitted Events => defaults to 5 core events (no link_clicked)
		},
	}
	raw, _ := json.Marshal(cfg)
	st := &fakeNotifStore{setting: string(raw)}
	svc := &Service{store: st}

	ctx := context.Background()
	if !svc.HasWebhookForEvent(ctx, TypeLinkClicked) {
		t.Fatal("expected feishu to match link_clicked")
	}
	clickTargets := svc.filterTargets(ctx, TypeLinkClicked)
	if len(clickTargets) != 1 || clickTargets[0].Channel != ChannelFeishu {
		t.Fatalf("link_clicked targets = %+v, want only feishu", clickTargets)
	}
	credTargets := svc.filterTargets(ctx, TypeCredentialSubmitted)
	if len(credTargets) != 2 {
		t.Fatalf("credential_submitted targets = %d, want 2 (feishu + dingtalk default)", len(credTargets))
	}
	pauseTargets := svc.filterTargets(ctx, TypeCampaignAutoPaused)
	if len(pauseTargets) != 2 {
		t.Fatalf("campaign_auto_paused targets = %d, want 2 (wecom + dingtalk default)", len(pauseTargets))
	}
	testTargets := svc.filterTargets(ctx, TypeTest)
	if len(testTargets) != 3 {
		t.Fatalf("test targets = %d, want all 3 enabled channels", len(testTargets))
	}
}
