package settings

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"phishguard/internal/api/shared"
	domainsite "phishguard/internal/domain/site"
	"phishguard/internal/geoip"
	"phishguard/internal/guard"
	"phishguard/internal/store"
)

type memStore struct {
	store.Store
	vals   map[string]string
	setErr error
	sites  []store.SiteService
	banned map[string]store.BannedEmail
}

func newMemStore() *memStore {
	return &memStore{vals: map[string]string{}, banned: map[string]store.BannedEmail{}}
}
func (s *memStore) GetSystemSetting(_ context.Context, k string) (string, bool, error) {
	v, ok := s.vals[k]
	return v, ok, nil
}
func (s *memStore) SetSystemSetting(_ context.Context, k, v string) error {
	if s.setErr != nil {
		return s.setErr
	}
	s.vals[k] = v
	return nil
}
func (s *memStore) DeleteSystemSetting(_ context.Context, k string) error {
	delete(s.vals, k)
	return nil
}
func (s *memStore) ListSiteServices(_ context.Context, _, _ string, _, _ int) ([]store.SiteService, int, error) {
	return s.sites, len(s.sites), nil
}
func (s *memStore) ListListeners(_ context.Context, _ string, _, _ int) ([]store.Listener, int, error) {
	return nil, 0, nil
}
func (s *memStore) ListBannedEmails(_ context.Context, _, source string, _, _ int) ([]store.BannedEmail, int, error) {
	out := make([]store.BannedEmail, 0, len(s.banned))
	for _, b := range s.banned {
		if source != "" && b.Source != source {
			continue
		}
		out = append(out, b)
	}
	return out, len(out), nil
}
func (s *memStore) CountBannedEmails(_ context.Context) (store.BannedEmailCounts, error) {
	var c store.BannedEmailCounts
	for _, b := range s.banned {
		c.Total++
		if b.Source == "auto" {
			c.Auto++
		} else {
			c.Manual++
		}
	}
	return c, nil
}
func (s *memStore) UpsertBannedEmail(_ context.Context, b store.BannedEmail) (store.BannedEmail, error) {
	b.Email = strings.ToLower(strings.TrimSpace(b.Email))
	b.HitCount = 1
	s.banned[b.Email] = b
	return b, nil
}
func (s *memStore) DeleteBannedEmail(_ context.Context, email string) error {
	k := strings.ToLower(strings.TrimSpace(email))
	if _, ok := s.banned[k]; !ok {
		return store.ErrNotFound
	}
	delete(s.banned, k)
	return nil
}

type fakeVhostRunner struct {
	httpPort, tlsPort int
	applyErr          error
}

func (f *fakeVhostRunner) VhostPorts() (int, int) { return f.httpPort, f.tlsPort }
func (f *fakeVhostRunner) ApplyVhostPorts(hp, tp int) error {
	if f.applyErr != nil {
		return f.applyErr
	}
	f.httpPort, f.tlsPort = hp, tp
	return nil
}

func doReq(fn http.HandlerFunc, method, target, body string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	fn(rec, httptest.NewRequest(method, target, strings.NewReader(body)))
	return rec
}

func TestSettingsConnectivityAndCoreCRUD(t *testing.T) {
	st := newMemStore()
	h := New(st, nil)
	if r := doReq(h.HandleConnectivity, http.MethodGet, "/api/settings/connectivity", ""); r.Code != 200 || !strings.Contains(r.Body.String(), `"allow_private_targets":true`) {
		t.Fatalf("connectivity default = %d %s", r.Code, r.Body.String())
	}
	if r := doReq(h.HandleConnectivity, http.MethodPut, "/api/settings/connectivity", `{"allow_private_targets":false}`); r.Code != 200 {
		t.Fatalf("connectivity PUT false = %d %s", r.Code, r.Body.String())
	}
	if r := doReq(h.HandleConnectivity, http.MethodGet, "/api/settings/connectivity", ""); !strings.Contains(r.Body.String(), `"allow_private_targets":false`) {
		t.Fatalf("connectivity GET after false = %s", r.Body.String())
	}
	if r := doReq(h.HandleUAFilters, http.MethodPut, "/api/settings/ua-filters", `{"rules":[{"id":"r1","pattern":" bot "},{"pattern":"  "},{"id":"r1","pattern":"dup"}]}`); r.Code != 200 || strings.Count(r.Body.String(), `"id"`) != 1 {
		t.Fatalf("ua filters norm = %d %s", r.Code, r.Body.String())
	}
	if r := doReq(h.HandleMCP, http.MethodPut, "/api/settings/mcp", `{"enabled":true,"groups":["unknown_group"]}`); r.Code != 422 {
		t.Fatalf("mcp unknown group = %d, want 422", r.Code)
	}
	if r := doReq(h.HandleRetention, http.MethodPut, "/api/settings/retention", `{"audit_log_days":1,"visit_log_days":180,"notification_days":30}`); r.Code != 422 {
		t.Fatalf("retention range = %d, want 422", r.Code)
	}
	if pol := ReadRetentionPolicy(context.Background(), st); pol.AutoCleanup || pol.AuditLogDays != 365 || pol.NotificationDays != 30 {
		t.Fatalf("default retention = %+v (want AutoCleanup=false, Audit=365, Notif=30)", pol)
	}
	st.vals["rollback_k"] = `{"x":1}`
	rec := httptest.NewRecorder()
	serveSetting(h, rec, httptest.NewRequest(http.MethodPut, "/x", strings.NewReader(`{"x":2}`)), settingSpec[map[string]int]{
		key: "rollback_k", loadKey: "l", saveKey: "s", load: lenientLoad[map[string]int],
		apply: func(map[string]int) error { return errors.New("boom") },
	})
	if rec.Code != 500 || st.vals["rollback_k"] != `{"x":1}` {
		t.Fatalf("rollback failed: code=%d val=%s", rec.Code, st.vals["rollback_k"])
	}
}

func TestSettingsWebhooksSSRFAndEncryption(t *testing.T) {
	st, invalidated := newMemStore(), 0
	h := New(st, nil)
	h.Configure(Options{
		SecretService:     shared.NewSecretService(make([]byte, 32)),
		OnWebhooksChanged: func() { invalidated++ },
	})
	if r := doReq(h.HandleWebhooks, http.MethodPut, "/api/settings/webhooks", `{"webhook":{"enabled":true,"url":"http://example.com/hook"}}`); r.Code != 422 {
		t.Fatalf("http webhook = %d, want 422", r.Code)
	}
	if r := doReq(h.HandleWebhooks, http.MethodPut, "/api/settings/webhooks", `{"feishu":{"enabled":true,"url":"https://open.feishu.cn/hook/abc","secret":"s3cr3t"}}`); r.Code != 200 || !strings.Contains(r.Body.String(), `"secret_set":true`) || !strings.Contains(r.Body.String(), `"credential_submitted"`) || invalidated != 1 {
		t.Fatalf("webhook save = %d %s inv=%d", r.Code, r.Body.String(), invalidated)
	}
	if r := doReq(h.HandleWebhooks, http.MethodPut, "/api/settings/webhooks", `{"feishu":{"enabled":true,"url":"https://open.feishu.cn/hook/abc","events":["link_clicked","credential_submitted"]}}`); r.Code != 200 || !strings.Contains(r.Body.String(), `"link_clicked"`) {
		t.Fatalf("webhook custom events save = %d %s", r.Code, r.Body.String())
	}
	if r := doReq(h.HandleWebhooks, http.MethodPut, "/api/settings/webhooks", `{"feishu":{"enabled":true,"url":"https://open.feishu.cn/hook/abc","events":["unknown_evt"]}}`); r.Code != 422 {
		t.Fatalf("webhook unknown event = %d, want 422", r.Code)
	}
	if r := doReq(h.HandleWebhooks, http.MethodPut, "/api/settings/webhooks", `{"feishu":{"enabled":true,"url":"https://open.feishu.cn/hook/abc","events":[]}}`); r.Code != 422 {
		t.Fatalf("webhook empty events when enabled = %d, want 422", r.Code)
	}
	for _, bad := range []string{"http://127.0.0.1:8080/x", "http://169.254.169.254/latest"} {
		r := doReq(h.HandleWebhookTest, http.MethodPost, "/api/settings/webhooks/test", `{"channel":"webhook","url":"`+bad+`"}`)
		var out map[string]any
		_ = json.Unmarshal(r.Body.Bytes(), &out)
		if r.Code != 200 || out["ok"] != false {
			t.Fatalf("SSRF target %s not blocked: %d %s", bad, r.Code, r.Body.String())
		}
	}
}

func TestSettingsAccessGuardAndVhostPorts(t *testing.T) {
	st, g := newMemStore(), guard.New()
	st.sites = []store.SiteService{{ID: "s1", Name: "PortSite", ServingMode: string(domainsite.ServingModePort), Port: 8088}}
	runner := &fakeVhostRunner{httpPort: 80, tlsPort: 443}
	h := New(st, nil)
	h.Configure(Options{
		AccessGuard:     g,
		AdminListenAddr: "127.0.0.1:9000",
		VhostPorts:      runner,
	})
	if r := doReq(h.HandleAccessGuardBans, http.MethodPost, "/api/settings/access-guard/bans", `{"ip":"203.0.113.9","note":"abuse","hours":12}`); r.Code != 200 || len(g.ManualBans()) != 1 {
		t.Fatalf("manual ban = %d bans=%d", r.Code, len(g.ManualBans()))
	}
	if r := doReq(h.HandleAccessGuardBans, http.MethodPost, "/api/settings/access-guard/bans", `{"ip":"203.0.113.0/24","note":"subnet","permanent":true}`); r.Code != 200 || len(g.ManualBans()) != 2 {
		t.Fatalf("permanent cidr ban = %d bans=%d", r.Code, len(g.ManualBans()))
	}
	if r := doReq(h.HandleAccessGuardBans, http.MethodDelete, "/api/settings/access-guard/bans", `{"ip":"203.0.113.9"}`); r.Code != 200 || len(g.ManualBans()) != 1 {
		t.Fatalf("manual unban = %d bans=%d", r.Code, len(g.ManualBans()))
	}
	if r := doReq(h.HandleAccessGuardBans, http.MethodDelete, "/api/settings/access-guard/bans", `{"ip":"203.0.113.0/24"}`); r.Code != 200 || len(g.ManualBans()) != 0 {
		t.Fatalf("cidr unban = %d bans=%d", r.Code, len(g.ManualBans()))
	}
	if r := doReq(h.HandleBannedEmails, http.MethodPost, "/api/settings/banned-emails", `{"email":"CEO@Corp.Test","reason":"高管免测"}`); r.Code != 201 || !g.EmailBlocked("ceo@corp.test") {
		t.Fatalf("ban email = %d %s blocked=%v", r.Code, r.Body.String(), g.EmailBlocked("ceo@corp.test"))
	}
	if r := doReq(h.HandleBannedEmails, http.MethodGet, "/api/settings/banned-emails", ""); r.Code != 200 || !strings.Contains(r.Body.String(), `"manual":1`) {
		t.Fatalf("list banned emails = %d %s", r.Code, r.Body.String())
	}
	if r := doReq(h.HandleBannedEmails, http.MethodDelete, "/api/settings/banned-emails?email=ceo@corp.test", ""); r.Code != 200 || g.EmailBlocked("ceo@corp.test") {
		t.Fatalf("unban email = %d blocked=%v", r.Code, g.EmailBlocked("ceo@corp.test"))
	}
	if r := doReq(h.HandleVhostPorts, http.MethodPut, "/api/settings/vhost-ports", `{"http_port":8080,"tls_port":8080}`); r.Code != 422 {
		t.Fatalf("same ports = %d, want 422", r.Code)
	}
	if r := doReq(h.HandleVhostPorts, http.MethodPut, "/api/settings/vhost-ports", `{"http_port":9000,"tls_port":8443}`); r.Code != 422 {
		t.Fatalf("admin conflict = %d, want 422", r.Code)
	}
	if r := doReq(h.HandleVhostPorts, http.MethodPut, "/api/settings/vhost-ports", `{"http_port":8088,"tls_port":8443}`); r.Code != 422 {
		t.Fatalf("site port conflict = %d, want 422", r.Code)
	}
	if r := doReq(h.HandleVhostPorts, http.MethodPut, "/api/settings/vhost-ports", `{"http_port":8080,"tls_port":8443}`); r.Code != 200 || runner.httpPort != 8080 || runner.tlsPort != 8443 {
		t.Fatalf("vhost valid PUT = %d runner=%+v", r.Code, runner)
	}
	st.setErr = errors.New("db fail")
	if r := doReq(h.HandleVhostPorts, http.MethodPut, "/api/settings/vhost-ports", `{"http_port":8081,"tls_port":8444}`); r.Code != 500 || runner.httpPort != 8080 || runner.tlsPort != 8443 {
		t.Fatalf("vhost rollback = %d runner=%+v", r.Code, runner)
	}
}

func TestSettingsGeoIPIntranetZonesCRUDAndLookup(t *testing.T) {
	st, invalidated := newMemStore(), 0
	geo := geoip.New(t.TempDir())
	defer geo.Close()
	h := New(st, nil)
	h.Configure(Options{
		GeoIP:          geo,
		OnGeoIPChanged: func() { invalidated++ },
	})

	if r := doReq(h.HandleGeoIP, http.MethodGet, "/api/settings/geoip", ""); r.Code != 200 || !strings.Contains(r.Body.String(), `"intranet_zones":[]`) {
		t.Fatalf("geoip initial GET = %d %s", r.Code, r.Body.String())
	}
	if r := doReq(h.HandleGeoIPZones, http.MethodPut, "/api/settings/geoip/zones", `{"zones":[{"cidr":"bad-cidr","label":"HQ"}]}`); r.Code != 422 {
		t.Fatalf("zones invalid CIDR = %d, want 422", r.Code)
	}
	if r := doReq(h.HandleGeoIPZones, http.MethodPut, "/api/settings/geoip/zones", `{"zones":[{"cidr":"10.20.14.9/24","label":"Beijing HQ"},{"cidr":"10.20.0.0/16","label":"Campus"}]}`); r.Code != 200 || invalidated != 1 {
		t.Fatalf("zones valid PUT = %d %s inv=%d", r.Code, r.Body.String(), invalidated)
	}
	if !strings.Contains(st.vals[GeoIPIntranetZonesSettingKey], `"10.20.14.0/24"`) {
		t.Fatalf("persisted zones missing canonical CIDR: %s", st.vals[GeoIPIntranetZonesSettingKey])
	}
	if r := doReq(h.HandleGeoIPLookup, http.MethodGet, "/api/settings/geoip/lookup?ip=10.20.14.55", ""); r.Code != 200 || !strings.Contains(r.Body.String(), `"zone":"Beijing HQ"`) {
		t.Fatalf("lookup after zones PUT = %d %s", r.Code, r.Body.String())
	}
	// Reload into a fresh GeoIP instance from persisted JSON.
	geo2 := geoip.New(t.TempDir())
	defer geo2.Close()
	h2 := New(st, nil)
	h2.Configure(Options{GeoIP: geo2})
	h2.LoadGeoIPIntranetZones(st.vals[GeoIPIntranetZonesSettingKey])
	if loc := geo2.Lookup("10.20.14.88"); loc.Zone != "Beijing HQ" {
		t.Fatalf("reloaded lookup = %+v, want Beijing HQ", loc)
	}
}
