package exetools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"fishtool/internal/service/exebuild"
	"fishtool/internal/service/exebuild/steps/zip"
	"fishtool/internal/store/sqlite"
)

func openTestStore(t *testing.T) *sqlite.Store {
	t.Helper()
	db, err := sqlite.OpenSQLiteAndMigrate(context.Background(), ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return sqlite.New(db)
}

func TestHandleCheckConnectivityPolicyAndSSRF(t *testing.T) {
	st := openTestStore(t)
	h := NewWithOptions(nil, Options{LLMStore: st})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port
	call := func(p int) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.HandleCheckConnectivity(rec, httptest.NewRequest(http.MethodPost, "/api/exetools/check-connectivity",
			strings.NewReader(fmt.Sprintf(`{"host":"127.0.0.1","port":%d}`, p))))
		return rec
	}
	if r := call(port); r.Code != 200 || !strings.Contains(r.Body.String(), `"reachable":true`) {
		t.Fatalf("default allow private failed: %d %s", r.Code, r.Body.String())
	}
	_ = st.SetSystemSetting(context.Background(), "connectivity", `{"allow_private_targets":false}`)
	if r := call(port); r.Code != 422 {
		t.Fatalf("private targets disabled should block loopback with 422, got %d %s", r.Code, r.Body.String())
	}
	_ = st.SetSystemSetting(context.Background(), "connectivity", `{"allow_private_targets":true}`)
	if r := call(port); r.Code != 200 || !strings.Contains(r.Body.String(), `"reachable":true`) {
		t.Fatalf("re-enabled private targets failed: %d %s", r.Code, r.Body.String())
	}
	_ = ln.Close()
	if r := call(port); r.Code != 200 || !strings.Contains(r.Body.String(), `"reachable":false`) {
		t.Fatalf("closed port should return reachable=false: %d %s", r.Code, r.Body.String())
	}
}

func TestPEUnavailableAndForbiddenCapabilities(t *testing.T) {
	h := NewWithOptions(nil, Options{})
	for _, fn := range []http.HandlerFunc{h.HandleExtractSignature, h.HandleAddSignature, h.HandleReplaceIcon, h.HandleCheckSignature, h.HandleFullProcess} {
		rec := httptest.NewRecorder()
		fn(rec, httptest.NewRequest(http.MethodPost, "/pe", nil))
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("nil PE service status = %d, want 503", rec.Code)
		}
	}
	if got := findForbiddenCapabilities(`#include <windows.h>\nint main() { return 0; }`); len(got) != 0 {
		t.Fatalf("clean code flagged: %v", got)
	}
	if got := findForbiddenCapabilities(`RegSetValueEx(h); CreateRemoteThread(p);`); len(got) != 2 {
		t.Fatalf("forbidden code flagged = %v, want 2 families", got)
	}
}

func TestCodeTemplateProfileAndStepsSmoke(t *testing.T) {
	st := openTestStore(t)
	buildSvc := exebuild.New(nil)
	zip.RegisterInto(buildSvc)
	h := NewWithOptions(nil, Options{TemplateStore: st, ProfileStore: st})
	h.SetBuildService(buildSvc)

	rec := httptest.NewRecorder()
	h.HandlePostProcessSteps(rec, httptest.NewRequest(http.MethodGet, "/api/exetools/post-process-steps", nil))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"zip"`) {
		t.Fatalf("steps = %d %s", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	h.CreateCodeTemplate(rec, httptest.NewRequest(http.MethodPost, "/api/exetools/templates",
		strings.NewReader(`{"name":"T1","server_ip":"127.0.0.1","server_port":8443,"code":"int main(){return 0;}"}`)))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create template = %d %s", rec.Code, rec.Body.String())
	}
	var tpl struct{ ID string }
	_ = json.Unmarshal(rec.Body.Bytes(), &tpl)
	req := httptest.NewRequest(http.MethodGet, "/api/exetools/templates/"+tpl.ID, nil)
	req.SetPathValue("id", tpl.ID)
	rec = httptest.NewRecorder()
	h.GetCodeTemplate(rec, req)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"T1"`) {
		t.Fatalf("get template = %d %s", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	h.HandlePostProcessProfiles(rec, httptest.NewRequest(http.MethodPost, "/api/exetools/profiles",
		strings.NewReader(`{"name":"P1","config":"[]"}`)))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create profile = %d %s", rec.Code, rec.Body.String())
	}
	var prof struct{ ID string }
	_ = json.Unmarshal(rec.Body.Bytes(), &prof)
	delReq := httptest.NewRequest(http.MethodDelete, "/api/exetools/profiles/"+prof.ID, nil)
	delReq.SetPathValue("id", prof.ID)
	rec = httptest.NewRecorder()
	h.HandlePostProcessProfileByID(rec, delReq)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete profile = %d", rec.Code)
	}

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("post_process_profile_id", "")
	_ = mw.Close()
	mreq := httptest.NewRequest(http.MethodPost, "/gen", &buf)
	mreq.Header.Set("Content-Type", mw.FormDataContentType())
	_ = mreq.ParseMultipartForm(1 << 20)
	if v, ok := formValuePresent(mreq, "post_process_profile_id"); !ok || v != "" {
		t.Fatalf("formValuePresent empty override = (%q, %v)", v, ok)
	}
}
