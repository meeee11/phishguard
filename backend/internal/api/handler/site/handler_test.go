package site

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"phishguard/internal/api/dto"
	domainsite "phishguard/internal/domain/site"
	"phishguard/internal/service/sitehost"
	"phishguard/internal/store"
	"phishguard/internal/store/sqlite"
)

type fakeRunner struct {
	running   map[string]time.Time
	reloads   int
	stoppedID string
}

func (r *fakeRunner) Start(id string) error              { r.running[id] = time.Now(); return nil }
func (r *fakeRunner) Stop(id string) error               { r.stoppedID = id; delete(r.running, id); return nil }
func (r *fakeRunner) IsRunning(id string) bool           { _, ok := r.running[id]; return ok }
func (r *fakeRunner) RunningSince() map[string]time.Time { return r.running }
func (r *fakeRunner) ReloadSiteConfig(string) error      { r.reloads++; return nil }
func (r *fakeRunner) PreviewLink(string, time.Duration) (string, time.Time, error) {
	return "http://127.0.0.1/p", time.Now().Add(time.Minute), nil
}
func (r *fakeRunner) SetCertificate(store.SiteService, string, string, string) error { return nil }
func (r *fakeRunner) ClearCertificate(store.SiteService, string) error               { return nil }
func (r *fakeRunner) CertificateStatus(store.SiteService) []domainsite.CertStatus    { return nil }
func (r *fakeRunner) SimulateRequest(context.Context, string, domainsite.SimulateRequest) (domainsite.SimulateResult, error) {
	return domainsite.SimulateResult{}, nil
}
func (r *fakeRunner) NormalizePersistedStatuses(context.Context) (int, error) { return 0, nil }

func setupSiteHandler(t *testing.T) (*Handler, *sqlite.Store, *fakeRunner) {
	t.Helper()
	db, err := sqlite.OpenSQLiteAndMigrate(context.Background(), ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	st := sqlite.New(db)
	runner := &fakeRunner{running: map[string]time.Time{}}
	h := New(st, runner, sitehost.NewConflictChecker(st), nil)
	h.SetAssetsDir(t.TempDir())
	return h, st, runner
}

func callSite(fn http.HandlerFunc, method, path, id, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if id != "" {
		req.SetPathValue("id", id)
	}
	rec := httptest.NewRecorder()
	fn(rec, req)
	return rec
}

func TestSiteCRUDRuntimeOverlayAndConflicts(t *testing.T) {
	h, st, runner := setupSiteHandler(t)
	r := callSite(h.Create, http.MethodPost, "/api/sites", "", `{"name":"S1","serving_mode":"port","bind_addr":"127.0.0.1","port":18080,"scheme":"http"}`)
	if r.Code != http.StatusCreated {
		t.Fatalf("create = %d %s", r.Code, r.Body.String())
	}
	var created store.SiteService
	_ = json.Unmarshal(r.Body.Bytes(), &created)

	if dup := callSite(h.Create, http.MethodPost, "/api/sites", "", `{"name":"S2","serving_mode":"port","bind_addr":"127.0.0.1","port":18080,"scheme":"http"}`); dup.Code != 422 {
		t.Fatalf("port conflict = %d, want 422", dup.Code)
	}

	runner.running[created.ID] = time.Now().UTC()
	if gr := callSite(h.Get, http.MethodGet, "/api/sites/"+created.ID, created.ID, ""); gr.Code != 200 || !strings.Contains(gr.Body.String(), `"status":"running"`) {
		t.Fatalf("runtime overlay running = %d %s", gr.Code, gr.Body.String())
	}
	if ur := callSite(h.Update, http.MethodPut, "/api/sites/"+created.ID, created.ID, `{"port":18081}`); ur.Code != http.StatusConflict {
		t.Fatalf("running binding edit = %d, want 409", ur.Code)
	}
	if ur := callSite(h.Update, http.MethodPut, "/api/sites/"+created.ID, created.ID, `{"name":"S1-Live"}`); ur.Code != 200 || runner.reloads != 1 {
		t.Fatalf("running non-binding edit = %d reloads=%d", ur.Code, runner.reloads)
	}
	_ = st.SetSiteServiceStatus(context.Background(), created.ID, "running")
	if dr := callSite(h.Delete, http.MethodDelete, "/api/sites/"+created.ID, created.ID, ""); dr.Code != http.StatusConflict {
		t.Fatalf("delete running site = %d, want 409", dr.Code)
	}
	delete(runner.running, created.ID)
	if gr := callSite(h.Get, http.MethodGet, "/api/sites/"+created.ID, created.ID, ""); !strings.Contains(gr.Body.String(), `"status":"stopped"`) {
		t.Fatalf("stale running status should overlay to stopped: %s", gr.Body.String())
	}
	_ = st.SetSiteServiceStatus(context.Background(), created.ID, "stopped")
	if dr := callSite(h.Delete, http.MethodDelete, "/api/sites/"+created.ID, created.ID, ""); dr.Code != http.StatusNoContent {
		t.Fatalf("delete stopped site = %d", dr.Code)
	}
	if dr := callSite(h.Create, http.MethodPost, "/api/sites", "", `{"name":"D1","serving_mode":"domain","hostnames":["app.example.com"],"scheme":"https"}`); dr.Code != http.StatusCreated {
		t.Fatalf("create domain site = %d %s", dr.Code, dr.Body.String())
	}
	if dr := callSite(h.Create, http.MethodPost, "/api/sites", "", `{"name":"D2","serving_mode":"domain","hostnames":["app.example.com"],"scheme":"https"}`); dr.Code != 422 {
		t.Fatalf("hostname conflict = %d, want 422", dr.Code)
	}
}

func TestSiteAssetsRoutesAndProbeURLSmoke(t *testing.T) {
	h, st, runner := setupSiteHandler(t)
	phishSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead && r.URL.Path == "/o/probe" {
			w.Header().Set("Content-Type", "image/gif")
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusOK)
			return
		}
		http.NotFound(w, r)
	}))
	defer phishSrv.Close()
	okSite, _ := st.CreateSiteService(context.Background(), store.SiteService{Name: "OK", ServingMode: "port", BindAddr: "127.0.0.1", Port: 18090, Scheme: "http", PublicURL: phishSrv.URL})
	metaSite, _ := st.CreateSiteService(context.Background(), store.SiteService{Name: "Meta", ServingMode: "port", BindAddr: "127.0.0.1", Port: 18091, Scheme: "http", PublicURL: "http://169.254.169.254"})
	runner.running[okSite.ID] = time.Now()

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, _ := mw.CreateFormFile("file", "logo.png")
	_, _ = fw.Write([]byte("\x89PNG\r\n\x1a\nfake"))
	_ = mw.Close()
	upReq := httptest.NewRequest(http.MethodPost, "/api/sites/"+okSite.ID+"/assets", &buf)
	upReq.SetPathValue("id", okSite.ID)
	upReq.Header.Set("Content-Type", mw.FormDataContentType())
	rec := httptest.NewRecorder()
	h.UploadAsset(rec, upReq)
	if rec.Code != http.StatusCreated {
		t.Fatalf("upload asset = %d %s", rec.Code, rec.Body.String())
	}
	var asset store.SiteAsset
	_ = json.Unmarshal(rec.Body.Bytes(), &asset)
	if r := callSite(h.Favicon, http.MethodPut, "/api/sites/"+okSite.ID+"/favicon", okSite.ID, `{"asset_name":"logo.png"}`); r.Code != 200 || !strings.Contains(r.Body.String(), asset.ID) {
		t.Fatalf("favicon put = %d %s", r.Code, r.Body.String())
	}
	if r := callSite(h.Routes, http.MethodGet, "/api/sites/"+okSite.ID+"/routes", okSite.ID, ""); r.Code != 200 || !strings.Contains(r.Body.String(), "logo.png") || !strings.Contains(r.Body.String(), "/event/{token}") {
		t.Fatalf("routes = %d %s", r.Code, r.Body.String())
	}
	cookieSite, _ := st.CreateSiteService(context.Background(), store.SiteService{
		Name: "CookieOnly", ServingMode: "port", BindAddr: "127.0.0.1", Port: 18092, Scheme: "http",
		Config: domainsite.Config{
			EntryLink: domainsite.EntryLinkConfig{
				Enabled: true, SessionMode: domainsite.EntryLinkSessionCookie,
				Formats: map[string]string{"default": "/sso/{token}"},
			},
		},
	})
	if r := callSite(h.Routes, http.MethodGet, "/api/sites/"+cookieSite.ID+"/routes", cookieSite.ID, ""); r.Code != 200 ||
		!strings.Contains(r.Body.String(), `"/event"`) || strings.Contains(r.Body.String(), "/event/{token}") {
		t.Fatalf("cookie-mode routes should expose only /event without /{token}: %d %s", r.Code, r.Body.String())
	}
	if entries, _ := os.ReadDir(h.assetsDir); len(entries) != 1 {
		t.Fatalf("expected 1 asset file on disk, got %d", len(entries))
	}
	delReq := httptest.NewRequest(http.MethodDelete, "/api/sites/"+okSite.ID+"/assets/"+asset.ID, nil)
	delReq.SetPathValue("id", okSite.ID)
	delReq.SetPathValue("aid", asset.ID)
	rec = httptest.NewRecorder()
	h.DeleteAsset(rec, delReq)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete asset = %d", rec.Code)
	}
	if entries, _ := os.ReadDir(h.assetsDir); len(entries) != 0 {
		t.Fatalf("asset file should be removed from disk, remaining=%d", len(entries))
	}

	var okProbe, metaProbe dto.SiteProbeURLResponse
	_ = json.Unmarshal(callSite(h.ProbeURL, http.MethodPost, "/probe", okSite.ID, "").Body.Bytes(), &okProbe)
	if !okProbe.Reachable || !okProbe.MatchedPhishGuard {
		t.Fatalf("ok probe = %+v", okProbe)
	}
	_ = json.Unmarshal(callSite(h.ProbeURL, http.MethodPost, "/probe", metaSite.ID, "").Body.Bytes(), &metaProbe)
	if metaProbe.Reachable || !strings.Contains(metaProbe.Error, "restricted IP") {
		t.Fatalf("metadata IP should be refused: %+v", metaProbe)
	}
}
