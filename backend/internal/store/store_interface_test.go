package store

import (
	"reflect"
	"sort"
	"testing"
)

func interfaceMethodNames(t *testing.T, example any) []string {
	t.Helper()
	typ := reflect.TypeOf(example)
	if typ == nil {
		t.Fatal("expected interface type, got untyped nil")
	}
	if typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	if typ.Kind() != reflect.Interface {
		t.Fatalf("expected interface type, got %v", typ)
	}
	names := make([]string, 0, typ.NumMethod())
	for i := 0; i < typ.NumMethod(); i++ {
		names = append(names, typ.Method(i).Name)
	}
	sort.Strings(names)
	return names
}

func TestStoreCompositionHasNoOverlap(t *testing.T) {
	aggregates := []struct {
		name    string
		example any
	}{
		{"UserStore", (*UserStore)(nil)}, {"AuditStore", (*AuditStore)(nil)}, {"AttachmentStore", (*AttachmentStore)(nil)},
		{"CampaignStore", (*CampaignStore)(nil)}, {"CampaignArchiveStore", (*CampaignArchiveStore)(nil)}, {"CampaignCanaryStore", (*CampaignCanaryStore)(nil)}, {"TemplateStore", (*TemplateStore)(nil)},
		{"SMTPStore", (*SMTPStore)(nil)}, {"LLMStore", (*LLMStore)(nil)}, {"MCPTokenStore", (*MCPTokenStore)(nil)},
		{"SiteStore", (*SiteStore)(nil)}, {"SiteAssetStore", (*SiteAssetStore)(nil)}, {"TrackingStore", (*TrackingStore)(nil)},
		{"DashboardStore", (*DashboardStore)(nil)}, {"PersonStore", (*PersonStore)(nil)}, {"OrgStore", (*OrgStore)(nil)},
		{"MembershipStore", (*MembershipStore)(nil)}, {"RosterStore", (*RosterStore)(nil)}, {"SettingsStore", (*SettingsStore)(nil)},
		{"TrackingStatsStore", (*TrackingStatsStore)(nil)}, {"BeaconStore", (*BeaconStore)(nil)}, {"NotificationStore", (*NotificationStore)(nil)},
		{"CodeTemplateStore", (*CodeTemplateStore)(nil)}, {"PostProcessProfileStore", (*PostProcessProfileStore)(nil)}, {"BuildAuditStore", (*BuildAuditStore)(nil)},
		{"ScenarioStore", (*ScenarioStore)(nil)}, {"FlowSessionStore", (*FlowSessionStore)(nil)}, {"FlowStatsStore", (*FlowStatsStore)(nil)},
		{"OperationalStatsStore", (*OperationalStatsStore)(nil)}, {"MaintenanceStore", (*MaintenanceStore)(nil)}, {"BounceStore", (*BounceStore)(nil)},
		{"DrillKitStore", (*DrillKitStore)(nil)}, {"Pingable", (*Pingable)(nil)}, {"TxRunner", (*TxRunner)(nil)}, {"ReadTxRunner", (*ReadTxRunner)(nil)},
	}
	seen := map[string]string{}
	for _, agg := range aggregates {
		for _, name := range interfaceMethodNames(t, agg.example) {
			if prev, dup := seen[name]; dup {
				t.Errorf("%s declared by both %s and %s", name, prev, agg.name)
			}
			seen[name] = agg.name
		}
	}
	if storeMethods := interfaceMethodNames(t, (*Store)(nil)); len(storeMethods) != len(seen) {
		t.Fatalf("Store has %d methods, aggregates declare %d", len(storeMethods), len(seen))
	}
}

func TestNotificationCentreIsNotPartOfBeaconStore(t *testing.T) {
	notification := interfaceMethodNames(t, (*NotificationStore)(nil))
	if len(notification) == 0 {
		t.Fatal("NotificationStore declares no methods")
	}
	beaconSet := map[string]bool{}
	for _, n := range interfaceMethodNames(t, (*BeaconStore)(nil)) {
		beaconSet[n] = true
	}
	storeSet := map[string]bool{}
	for _, n := range interfaceMethodNames(t, (*Store)(nil)) {
		storeSet[n] = true
	}
	for _, name := range notification {
		if beaconSet[name] {
			t.Errorf("%s leaked back into BeaconStore", name)
		}
		if !storeSet[name] {
			t.Errorf("Store no longer exposes %s", name)
		}
	}
}

func TestCampaignAggregateIsComposedOfItsParts(t *testing.T) {
	parts := []struct {
		name    string
		example any
	}{
		{"CampaignLifecycleStore", (*CampaignLifecycleStore)(nil)},
		{"CampaignJobStore", (*CampaignJobStore)(nil)},
		{"CampaignTargetStore", (*CampaignTargetStore)(nil)},
		{"CampaignSendStore", (*CampaignSendStore)(nil)},
	}
	union := map[string]string{}
	total := 0
	for _, part := range parts {
		names := interfaceMethodNames(t, part.example)
		if len(names) == 0 {
			t.Errorf("%s declares no methods", part.name)
		}
		total += len(names)
		for _, name := range names {
			if prev, dup := union[name]; dup {
				t.Errorf("%s appears in both %s and %s", name, prev, part.name)
			}
			union[name] = part.name
		}
	}
	whole := interfaceMethodNames(t, (*CampaignStore)(nil))
	if len(whole) != total {
		t.Fatalf("CampaignStore has %d methods, parts have %d", len(whole), total)
	}
	for _, name := range whole {
		if _, ok := union[name]; !ok {
			t.Errorf("%s missing from CampaignStore parts", name)
		}
	}
}
