package sitehost

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"phishguard/internal/doctime"
	domainflow "phishguard/internal/domain/flow"
	domainsite "phishguard/internal/domain/site"
	domaintracking "phishguard/internal/domain/tracking"
	"phishguard/internal/secret"
	flowengine "phishguard/internal/service/flow"
	"phishguard/internal/store"
	"phishguard/internal/store/sqlite"
	"phishguard/pkg/i18n"
)

func openSitehostTestStore(t *testing.T) *sqlite.Store {
	t.Helper()
	_ = i18n.Load()
	db, err := sqlite.OpenSQLiteAndMigrate(context.Background(), filepath.Join(t.TempDir(), "sitehost.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return sqlite.New(db)
}

func TestPasswordRedactionPageAndCampaignLevels(t *testing.T) {
	ctx := context.Background()
	st := openSitehostTestStore(t)
	fe := flowengine.NewFlowEngine(st)
	t.Cleanup(fe.Close)
	runner := NewRunner(st, nil)
	runner.SetFlowEngine(fe)
	t.Cleanup(runner.Close)

	var notifiedFields map[string]string
	fe.SetFormSubmitNotifier(func(_ context.Context, _, _ string, fields map[string]string) {
		notifiedFields = fields
	})

	runCase := func(name string, pageRedact bool, campRedact int) {
		t.Helper()
		notifiedFields = nil
		sc, err := st.CreateScenario(ctx, store.Scenario{Name: "Scen-" + name, AccessPolicy: "open"})
		if err != nil {
			t.Fatalf("create scenario: %v", err)
		}
		cfgJSON := "{}"
		if pageRedact {
			cfgJSON = `{"redact_passwords":true}`
		}
		p1, err := st.CreateScenarioPage(ctx, store.ScenarioPage{
			ScenarioID: sc.ID, Path: "login", Title: "Login", PageType: "form",
			HTMLContent: `<form><input name="username"><input type="password" name="secret_box"><input type="password" name="password"></form>`,
			ConfigJSON:  cfgJSON,
		})
		if err != nil {
			t.Fatalf("create p1: %v", err)
		}
		p2, err := st.CreateScenarioPage(ctx, store.ScenarioPage{
			ScenarioID: sc.ID, Path: "done", Title: "Done", PageType: "static", HTMLContent: "<p>OK</p>",
		})
		if err != nil {
			t.Fatalf("create p2: %v", err)
		}
		_, err = st.CreateScenarioTransition(ctx, store.ScenarioTransition{
			ScenarioID: sc.ID, FromPageID: p1.ID, TriggerType: "form_submit",
			ActionType: "navigate", ActionConfig: `{"path":"done"}`,
		})
		if err != nil {
			t.Fatalf("create transition: %v", err)
		}
		_ = p2
		ss, err := st.CreateSiteService(ctx, store.SiteService{
			Name: "Site-" + name, BindAddr: "127.0.0.1", Port: 19100, ScenarioID: sc.ID,
		})
		if err != nil {
			t.Fatalf("create site: %v", err)
		}
		camp, err := st.CreateCampaign(ctx, store.Campaign{
			Name: "Camp-" + name, SiteServiceID: ss.ID, RedactPasswords: campRedact,
		})
		if err != nil {
			t.Fatalf("create campaign: %v", err)
		}
		if _, err := st.AddTargets(ctx, camp.ID, []string{"alice@corp.example"}); err != nil {
			t.Fatalf("add target: %v", err)
		}
		targets, _, _ := st.ListTargets(ctx, camp.ID, 1, 10)
		rawPageTok := "tok-page-" + name
		_, err = st.CreateTrackingToken(ctx, store.TrackingToken{
			CampaignID: camp.ID, TargetID: targets[0].ID, TokenHash: secret.SHA256Hex(rawPageTok),
			TokenType: string(domaintracking.TokenPage),
		})
		if err != nil {
			t.Fatalf("create token: %v", err)
		}

		h := runner.buildSiteHandler(ss.ID, ss)

		// 1. Render page -> verify HTML passes rpw:true and loads immutable external runtime containing password redactor hooks.
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/login?t="+rawPageTok, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: GET /login status=%d", name, rec.Code)
		}
		rtFile, _, _, _ := flowengine.ExternalRuntimeAsset()
		if !strings.Contains(rec.Body.String(), `"rpw":true`) || !strings.Contains(rec.Body.String(), "/assets/"+rtFile) {
			t.Fatalf("%s: rendered HTML missing rpw config or external runtime script", name)
		}
		rtRec := httptest.NewRecorder()
		h.ServeHTTP(rtRec, httptest.NewRequest(http.MethodGet, "/assets/"+rtFile, nil))
		if rtRec.Code != http.StatusOK || !strings.Contains(rtRec.Header().Get("Cache-Control"), "immutable") ||
			!strings.Contains(rtRec.Body.String(), "password_fields: pwFields") || !strings.Contains(rtRec.Body.String(), "function safeFieldValue(el)") {
			t.Fatalf("%s: external runtime script missing password redaction hooks (status=%d)", name, rtRec.Code)
		}

		// 2. Send input_typed event with cleartext password directly -> verify server-side defense-in-depth redacts it!
		evBody := `{"event_type":"input_typed","page_id":"` + p1.ID + `","metadata_json":"{\"field\":\"password\",\"type\":\"password\",\"value\":\"TypedRawPw99\"}"}`
		evRec := httptest.NewRecorder()
		h.ServeHTTP(evRec, httptest.NewRequest(http.MethodPost, "/event/"+rawPageTok, strings.NewReader(evBody)))
		if evRec.Code != http.StatusNoContent {
			t.Fatalf("%s: POST /event status=%d", name, evRec.Code)
		}

		// 3. Submit form with both standard "password" and custom-named <input type="password" name="secret_box">.
		subPayload, _ := json.Marshal(map[string]any{
			"event_type":      "form_submitted",
			"page_id":         p1.ID,
			"fields":          map[string]string{"username": "alice", "password": "SuperSecret!2026", "secret_box": "CustomPw1234"},
			"password_fields": []string{"password", "secret_box"},
		})
		subRec := httptest.NewRecorder()
		h.ServeHTTP(subRec, httptest.NewRequest(http.MethodPost, "/flow/"+rawPageTok+"/submit", bytes.NewReader(subPayload)))
		if subRec.Code != http.StatusOK {
			t.Fatalf("%s: POST submit status=%d body=%s", name, subRec.Code, subRec.Body.String())
		}
		if !strings.Contains(subRec.Body.String(), `"/done"`) {
			t.Fatalf("%s: expected redirect to /done, got %s", name, subRec.Body.String())
		}

		// Flush async events so input_typed is persisted before assertions.
		runner.writerPtr.Load().flush()

		// 4. Verify flow_sessions has NO cleartext passwords.
		sess, err := st.GetFlowSessionByToken(ctx, secret.SHA256Hex(rawPageTok))
		if err != nil {
			t.Fatalf("%s: load session: %v", name, err)
		}
		if strings.Contains(sess.VariablesJSON, "SuperSecret!2026") || strings.Contains(sess.VariablesJSON, "CustomPw1234") {
			t.Fatalf("%s: cleartext password leaked into flow_sessions: %s", name, sess.VariablesJSON)
		}
		vars := sess.GetPublicVariables()
		if vars["username"] != "alice" || vars["password"] != "[REDACTED:len=16]" || vars["secret_box"] != "[REDACTED:len=12]" {
			t.Fatalf("%s: unexpected session vars: %+v", name, vars)
		}

		// 5. Verify formSubmitNotifier received redacted fields only.
		if notifiedFields["password"] != "[REDACTED:len=16]" || notifiedFields["secret_box"] != "[REDACTED:len=12]" {
			t.Fatalf("%s: notifier received non-redacted fields: %+v", name, notifiedFields)
		}

		// 6. Verify campaign_events (both form_submitted and input_typed) have ZERO cleartext passwords!
		evs, _, err := st.ListCampaignEvents(ctx, camp.ID, 1, 50)
		if err != nil {
			t.Fatalf("%s: list events: %v", name, err)
		}
		var sawForm, sawTyped bool
		for _, ev := range evs {
			for _, secretVal := range []string{"SuperSecret!2026", "CustomPw1234", "TypedRawPw99"} {
				if strings.Contains(ev.MetadataJSON, secretVal) {
					t.Fatalf("%s: cleartext %q leaked into event %s: %s", name, secretVal, ev.EventType, ev.MetadataJSON)
				}
			}
			if ev.EventType == "form_submitted" {
				sawForm = true
				fields := domaintracking.FormFieldsFromMetadata(ev.MetadataJSON)
				if _, hasInternal := fields["_passwords_redacted"]; hasInternal {
					t.Fatalf("%s: internal _passwords_redacted leaked into FormFieldsFromMetadata", name)
				}
				if fields["password"] != "[REDACTED:len=16]" || fields["username"] != "alice" {
					t.Fatalf("%s: unexpected form_submitted fields: %+v", name, fields)
				}
			}
			if ev.EventType == "input_typed" {
				sawTyped = true
				if !strings.Contains(ev.MetadataJSON, "[REDACTED:len=12]") {
					t.Fatalf("%s: input_typed was not redacted: %s", name, ev.MetadataJSON)
				}
			}
		}
		if !sawForm || !sawTyped {
			t.Fatalf("%s: expected form_submitted & input_typed events (form=%v typed=%v)", name, sawForm, sawTyped)
		}
	}

	runCase("page-level", true, 0)
	runCase("campaign-level", false, 1)
}

func TestSiteCallbackCaptureRulesAttributionCORSAndRedaction(t *testing.T) {
	ctx := context.Background()
	st := openSitehostTestStore(t)
	runner := NewRunner(st, nil)
	t.Cleanup(runner.Close)

	siteCfg := domainsite.Config{
		CallbackCapture: domainsite.CallbackCaptureConfig{
			Enabled:      true,
			MaxPerMinute: 60,
			RedactKeys:   []string{"corp_ticket"},
			Rules: []domainsite.CallbackCaptureRule{
				{
					Path:        "/cb/oauth",
					Methods:     []string{"GET"},
					TokenParam:  "t",
					RedirectURL: "https://corp.example/done",
					Note:        "OAuth open-redirect callback",
				},
				{
					Path:            "/cb/cors/*",
					Methods:         []string{"GET", "POST"},
					CaptureBody:     true,
					MaxBodyBytes:    128,
					CaptureHeaders:  []string{"Authorization", "X-Drill-Probe"},
					CORSAllowOrigin: "reflect",
					Note:            "CORS credentialed exfil",
				},
			},
		},
	}
	if err := siteCfg.Validate(); err != nil {
		t.Fatalf("siteCfg.Validate: %v", err)
	}
	ss, err := st.CreateSiteService(ctx, store.SiteService{
		Name: "Callback Collector", BindAddr: "127.0.0.1", Port: 19105, Config: siteCfg,
	})
	if err != nil {
		t.Fatalf("create site: %v", err)
	}
	camp, err := st.CreateCampaign(ctx, store.Campaign{Name: "CORS Drill", SiteServiceID: ss.ID})
	if err != nil {
		t.Fatalf("create campaign: %v", err)
	}
	_, _ = st.AddTargets(ctx, camp.ID, []string{"bob@corp.example"})
	targets, _, _ := st.ListTargets(ctx, camp.ID, 1, 10)
	rawClickTok := "click-tok-callback-123"
	_, err = st.CreateTrackingToken(ctx, store.TrackingToken{
		CampaignID: camp.ID, TargetID: targets[0].ID, TokenHash: secret.SHA256Hex(rawClickTok),
		TokenType: string(domaintracking.TokenClick), ExpiresAt: doctime.Now(),
	})
	// Refresh token with future expiration
	rawClickTok = "click-tok-callback-live"
	_, err = st.CreateTrackingToken(ctx, store.TrackingToken{
		CampaignID: camp.ID, TargetID: targets[0].ID, TokenHash: secret.SHA256Hex(rawClickTok),
		TokenType: string(domaintracking.TokenClick),
	})
	if err != nil {
		t.Fatalf("create click token: %v", err)
	}

	h := runner.buildSiteHandler(ss.ID, ss)

	// 1. Attributed redirect_url / OAuth callback with sensitive query params.
	r1 := httptest.NewRecorder()
	h.ServeHTTP(r1, httptest.NewRequest(http.MethodGet, "/cb/oauth?t="+rawClickTok+"&code=oauth_secret_987654&corp_ticket=TKT-99887766&state=ok", nil))
	if r1.Code != http.StatusFound || r1.Header().Get("Location") != "https://corp.example/done" {
		t.Fatalf("oauth callback status=%d loc=%q", r1.Code, r1.Header().Get("Location"))
	}

	// 2. CORS preflight OPTIONS -> 204 with reflected origin & credentials, NOT recorded as capture.
	preReq := httptest.NewRequest(http.MethodOptions, "/cb/cors/exfil", nil)
	preReq.Header.Set("Origin", "https://intranet.corp.example")
	rPre := httptest.NewRecorder()
	h.ServeHTTP(rPre, preReq)
	if rPre.Code != http.StatusNoContent ||
		rPre.Header().Get("Access-Control-Allow-Origin") != "https://intranet.corp.example" ||
		rPre.Header().Get("Access-Control-Allow-Credentials") != "true" {
		t.Fatalf("preflight mismatch: code=%d hdr=%v", rPre.Code, rPre.Header())
	}

	// 3. Unattributed CORS POST with JSON body + Authorization header -> captured & redacted.
	postReq := httptest.NewRequest(http.MethodPost, "/cb/cors/exfil", strings.NewReader(`{"user":"bob","access_token":"eyJhbGciOiJIUzI1NiJ9.payload.sig123","role":"admin"}`))
	postReq.Header.Set("Content-Type", "application/json")
	postReq.Header.Set("Origin", "https://intranet.corp.example")
	postReq.Header.Set("Authorization", "Bearer top_secret_bearer_token_999")
	postReq.Header.Set("X-Drill-Probe", "cors-chain-1")
	r2 := httptest.NewRecorder()
	h.ServeHTTP(r2, postReq)
	if r2.Code != http.StatusOK || r2.Header().Get("Access-Control-Allow-Origin") != "https://intranet.corp.example" {
		t.Fatalf("cors post mismatch: code=%d hdr=%v", r2.Code, r2.Header())
	}

	// 4. Oversized body (>128B) -> truncated cleanly.
	bigBody := "token=very_long_secret_1234567890&pad=" + strings.Repeat("A", 300)
	r3 := httptest.NewRecorder()
	h.ServeHTTP(r3, httptest.NewRequest(http.MethodPost, "/cb/cors/big", strings.NewReader(bigBody)))
	if r3.Code != http.StatusOK {
		t.Fatalf("big body status=%d", r3.Code)
	}

	// 5. Non-allowlisted path -> 404 and NOT captured.
	r4 := httptest.NewRecorder()
	h.ServeHTTP(r4, httptest.NewRequest(http.MethodGet, "/cb/unlisted?x=1", nil))
	if r4.Code != http.StatusNotFound {
		t.Fatalf("unlisted path status=%d, want 404", r4.Code)
	}

	// Verify stored captures!
	items, total, err := st.ListSiteCallbackCaptures(ctx, ss.ID, "", "all", 1, 20)
	if err != nil || total != 3 || len(items) != 3 {
		t.Fatalf("ListSiteCallbackCaptures = (len=%d total=%d err=%v), want 3", len(items), total, err)
	}
	allTot, attrCnt, err := st.CountSiteCallbackCaptures(ctx, ss.ID)
	if err != nil || allTot != 3 || attrCnt != 1 {
		t.Fatalf("CountSiteCallbackCaptures = (%d, %d, %v), want (3, 1)", allTot, attrCnt, err)
	}

	var sawOAuth, sawCORS, sawBig bool
	for _, it := range items {
		switch it.RequestPath {
		case "/cb/oauth":
			sawOAuth = true
			if !it.Attributed || it.TargetEmail != "bob@corp.example" || it.CampaignID != camp.ID {
				t.Fatalf("oauth capture attribution mismatch: %+v", it)
			}
			for _, raw := range []string{"oauth_secret_987654", "TKT-99887766", rawClickTok} {
				if strings.Contains(it.QueryJSON, raw) {
					t.Fatalf("oauth query leaked raw secret %q: %s", raw, it.QueryJSON)
				}
			}
			if !strings.Contains(it.QueryJSON, `"state":"ok"`) {
				t.Fatalf("oauth query lost safe param state: %s", it.QueryJSON)
			}
		case "/cb/cors/exfil":
			sawCORS = true
			if it.Attributed {
				t.Fatalf("cors capture without token should not be attributed")
			}
			if strings.Contains(it.BodyPreview, "eyJhbGciOiJIUzI1NiJ9.payload.sig123") || strings.Contains(it.HeadersJSON, "top_secret_bearer_token_999") {
				t.Fatalf("cors capture leaked secret: hdr=%s body=%s", it.HeadersJSON, it.BodyPreview)
			}
			if !strings.Contains(it.BodyPreview, `"user":"bob"`) || !strings.Contains(it.HeadersJSON, `"X-Drill-Probe":"cors-chain-1"`) {
				t.Fatalf("cors capture lost safe fields: hdr=%s body=%s", it.HeadersJSON, it.BodyPreview)
			}
		case "/cb/cors/big":
			sawBig = true
			if !it.BodyTruncated || it.BodyBytes <= 128 || strings.Contains(it.BodyPreview, "very_long_secret_1234567890") {
				t.Fatalf("big body capture mismatch: truncated=%v bytes=%d preview=%q", it.BodyTruncated, it.BodyBytes, it.BodyPreview)
			}
		}
	}
	if !sawOAuth || !sawCORS || !sawBig {
		t.Fatalf("missing expected captures: oauth=%v cors=%v big=%v", sawOAuth, sawCORS, sawBig)
	}

	// Verify Simulator supports callback_capture rules!
	sim, err := runner.SimulateRequest(ctx, ss.ID, domainsite.SimulateRequest{IP: "203.0.113.5", Path: "/cb/oauth", Method: "GET"})
	if err != nil || sim.Action != "callback_capture" || sim.StatusCode != http.StatusFound || sim.MatchedRule != "callback:/cb/oauth" {
		t.Fatalf("SimulateRequest callback = (%+v, %v)", sim, err)
	}
	_ = domainflow.PageForm
}

func TestCallbackCaptureSecurityHardening(t *testing.T) {
	ctx := context.Background()
	st := openSitehostTestStore(t)
	runner := NewRunner(st, nil)
	t.Cleanup(runner.Close)

	siteA, err := st.CreateSiteService(ctx, store.SiteService{
		Name: "Site A", BindAddr: "127.0.0.1", Port: 19111,
		Config: domainsite.Config{
			CallbackCapture: domainsite.CallbackCaptureConfig{
				Enabled:      true,
				MaxPerMinute: 60,
				Rules: []domainsite.CallbackCaptureRule{
					{
						Path:         "/cb/hook",
						Methods:      []string{"GET", "POST"},
						CaptureBody:  true,
						MaxBodyBytes: 80,
						TokenParam:   "t",
					},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("create siteA: %v", err)
	}
	siteB, err := st.CreateSiteService(ctx, store.SiteService{Name: "Site B", BindAddr: "127.0.0.1", Port: 19112})
	if err != nil {
		t.Fatalf("create siteB: %v", err)
	}
	campB, err := st.CreateCampaign(ctx, store.Campaign{Name: "Camp B", SiteServiceID: siteB.ID})
	if err != nil {
		t.Fatalf("create campB: %v", err)
	}
	_, _ = st.AddTargets(ctx, campB.ID, []string{"cross@corp.example"})
	tgtsB, _, _ := st.ListTargets(ctx, campB.ID, 1, 10)
	tokB := "site-b-token-only"
	_, err = st.CreateTrackingToken(ctx, store.TrackingToken{
		CampaignID: campB.ID, TargetID: tgtsB[0].ID, TokenHash: secret.SHA256Hex(tokB),
		TokenType: string(domaintracking.TokenClick),
	})
	if err != nil {
		t.Fatalf("create token B: %v", err)
	}

	h := runner.buildSiteHandler(siteA.ID, siteA)

	// 1. Cross-site token must NOT attribute to Site B's campaign + Referer secret must be scrubbed.
	reqCross := httptest.NewRequest(http.MethodGet, "/cb/hook?t="+tokB+"&ok=1", nil)
	reqCross.Header.Set("Referer", "https://sso.corp.example/login?token=ref_secret_999&next=/app")
	recCross := httptest.NewRecorder()
	h.ServeHTTP(recCross, reqCross)
	if recCross.Code != http.StatusOK {
		t.Fatalf("cross-site hook status = %d", recCross.Code)
	}

	// 2. JSON body longer than MaxBodyBytes (80B) with secret AFTER byte 80 must still redact before truncating.
	longJSON := `{"padding":"` + strings.Repeat("x", 90) + `","password":"LateSecretValue123"}`
	reqLong := httptest.NewRequest(http.MethodPost, "/cb/hook", strings.NewReader(longJSON))
	reqLong.Header.Set("Content-Type", "application/json")
	recLong := httptest.NewRecorder()
	h.ServeHTTP(recLong, reqLong)
	if recLong.Code != http.StatusOK {
		t.Fatalf("long json hook status = %d", recLong.Code)
	}

	// 3. Multipart form-data password field must be redacted.
	mpBody := "--bnd\r\nContent-Disposition: form-data; name=\"user\"\r\n\r\nalice\r\n--bnd\r\nContent-Disposition: form-data; name=\"password\"\r\n\r\nMultiPartPw99\r\n--bnd--\r\n"
	reqMP := httptest.NewRequest(http.MethodPost, "/cb/hook", strings.NewReader(mpBody))
	reqMP.Header.Set("Content-Type", "multipart/form-data; boundary=bnd")
	recMP := httptest.NewRecorder()
	h.ServeHTTP(recMP, reqMP)
	if recMP.Code != http.StatusOK {
		t.Fatalf("multipart hook status = %d", recMP.Code)
	}

	items, total, err := st.ListSiteCallbackCaptures(ctx, siteA.ID, "", "all", 1, 20)
	if err != nil || total != 3 {
		t.Fatalf("ListSiteCallbackCaptures = (total=%d err=%v), want 3", total, err)
	}
	for _, it := range items {
		if it.Attributed {
			t.Fatalf("cross-site token was erroneously attributed to %s", it.CampaignID)
		}
		for _, leaked := range []string{"ref_secret_999", "LateSecretValue123", "MultiPartPw99"} {
			if strings.Contains(it.BodyPreview, leaked) || strings.Contains(it.Referer, leaked) || strings.Contains(it.QueryJSON, leaked) {
				t.Fatalf("secret %q leaked in capture: body=%q referer=%q query=%q", leaked, it.BodyPreview, it.Referer, it.QueryJSON)
			}
		}
	}
}
