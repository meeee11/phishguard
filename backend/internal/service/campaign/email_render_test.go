package campaign

import (
	"context"
	"strings"
	"testing"

	domainsite "fishtool/internal/domain/site"
	"fishtool/internal/store"
)

func TestRenderEmailContentPixelInsertionAndContentIDDomain(t *testing.T) {
	target := trackingTarget{
		base:     "https://portal.example.com",
		prefixes: (domainsite.Config{}).EffectivePrefixes(),
	}
	camp := store.Campaign{Name: "Q4 Notice", OrgName: "Acme", TrackPixel: 1}
	qrFor := func(_, _ string) string { return "0123456789abcdef0123456789abcdef" }

	t.Run("full HTML document inserts pixel before closing body", func(t *testing.T) {
		for _, useReplace := range []bool{false, true} {
			tmpl := store.EmailTemplate{
				Subject:  "Hello {{.DisplayName}}",
				HTMLBody: `<!DOCTYPE html><html><head><meta charset="utf-8"></head><body><p>Hi {{.DisplayName}}</p>{{.QRCode}}</body></html>`,
			}
			ct := compileEmailTemplate(tmpl)
			p, err := renderEmailContent(emailRenderInput{
				campaign: camp, tmpl: tmpl, compiled: ct, useReplaceVars: useReplace,
				fromAddress: "notice@acme.example", email: "u@acme.example", displayName: "Alice",
				target: target, openRaw: "openraw123", clickRaw: "clickraw123",
				labelRawFor: func(string) string { return "" }, qrRawFor: qrFor,
			})
			if err != nil {
				t.Fatalf("renderEmailContent(useReplace=%v): %v", useReplace, err)
			}
			pixelIdx := strings.Index(p.htmlBody, "https://portal.example.com/o/openraw123")
			bodyCloseIdx := strings.LastIndex(p.htmlBody, "</body>")
			htmlCloseIdx := strings.LastIndex(p.htmlBody, "</html>")
			if pixelIdx < 0 || bodyCloseIdx < 0 || htmlCloseIdx < 0 {
				t.Fatalf("missing expected tags in %q", p.htmlBody)
			}
			if !(pixelIdx < bodyCloseIdx && bodyCloseIdx < htmlCloseIdx) {
				t.Fatalf("pixel must be inserted before </body>, got: %s", p.htmlBody)
			}
			if len(p.inlineImages) != 1 {
				t.Fatalf("expected 1 inline QR image, got %d", len(p.inlineImages))
			}
			if cid := p.inlineImages[0].ContentID; !strings.HasSuffix(cid, "@acme.example") || strings.Contains(cid, "fishtool") {
				t.Fatalf("unexpected inline Content-ID: %q", cid)
			}
			if strings.Contains(p.htmlBody, "fishtool") {
				t.Fatalf("rendered HTML leaked project name: %s", p.htmlBody)
			}
		}
	})

	t.Run("uppercase closing body tag", func(t *testing.T) {
		tmpl := store.EmailTemplate{
			Subject:  "Sub",
			HTMLBody: "<HTML><BODY><p>Hi</p></BODY></HTML>\r\n",
		}
		ct := compileEmailTemplate(tmpl)
		p, err := renderEmailContent(emailRenderInput{
			campaign: camp, tmpl: tmpl, compiled: ct, email: "u@acme.example", displayName: "Bob",
			target: target, openRaw: "openupper", clickRaw: "clickupper",
			labelRawFor: func(string) string { return "" }, qrRawFor: qrFor,
		})
		if err != nil {
			t.Fatalf("renderEmailContent: %v", err)
		}
		pixelIdx := strings.Index(p.htmlBody, "openupper")
		bodyCloseIdx := strings.LastIndex(p.htmlBody, "</BODY>")
		if pixelIdx < 0 || bodyCloseIdx < 0 || pixelIdx >= bodyCloseIdx {
			t.Fatalf("pixel not inserted before </BODY>: %s", p.htmlBody)
		}
	})

	t.Run("html tag without body tag inserts before closing html", func(t *testing.T) {
		tmpl := store.EmailTemplate{
			Subject:  "Sub",
			HTMLBody: "<html><p>Hi</p></html>",
		}
		ct := compileEmailTemplate(tmpl)
		p, err := renderEmailContent(emailRenderInput{
			campaign: camp, tmpl: tmpl, compiled: ct, email: "u@acme.example", displayName: "Bob",
			target: target, openRaw: "openhtml", clickRaw: "clickhtml",
			labelRawFor: func(string) string { return "" }, qrRawFor: qrFor,
		})
		if err != nil {
			t.Fatalf("renderEmailContent: %v", err)
		}
		pixelIdx := strings.Index(p.htmlBody, "openhtml")
		htmlCloseIdx := strings.LastIndex(p.htmlBody, "</html>")
		if pixelIdx < 0 || htmlCloseIdx < 0 || pixelIdx >= htmlCloseIdx {
			t.Fatalf("pixel not inserted before </html>: %s", p.htmlBody)
		}
	})

	t.Run("fragment HTML appends pixel at end and fallback CID domain avoids project name", func(t *testing.T) {
		tmpl := store.EmailTemplate{
			Subject:  "Sub",
			HTMLBody: `<div><p>Fragment</p>{{.QRCode}}</div>`,
		}
		ct := compileEmailTemplate(tmpl)
		p, err := renderEmailContent(emailRenderInput{
			campaign: camp, tmpl: tmpl, compiled: ct, fromAddress: "bad-from",
			email: "u@acme.example", displayName: "Bob", target: target,
			openRaw: "openfrag", clickRaw: "clickfrag",
			labelRawFor: func(string) string { return "" }, qrRawFor: qrFor,
		})
		if err != nil {
			t.Fatalf("renderEmailContent: %v", err)
		}
		if !strings.HasSuffix(p.htmlBody, `style="display:none" />`) {
			t.Fatalf("expected pixel appended to fragment, got: %s", p.htmlBody)
		}
		if len(p.inlineImages) != 1 || !strings.HasSuffix(p.inlineImages[0].ContentID, "@localhost.localdomain") {
			t.Fatalf("unexpected fallback Content-ID: %+v", p.inlineImages)
		}
	})

	t.Run("explicit TrackingPixel placeholder is not duplicated", func(t *testing.T) {
		tmpl := store.EmailTemplate{
			Subject:  "Sub",
			HTMLBody: `<html><body><div>{{.TrackingPixel}}</div><p>End</p></body></html>`,
		}
		ct := compileEmailTemplate(tmpl)
		p, err := renderEmailContent(emailRenderInput{
			campaign: camp, tmpl: tmpl, compiled: ct, fromAddress: "a@acme.example",
			email: "u@acme.example", displayName: "Bob", target: target,
			openRaw: "openexplicit", clickRaw: "clickexplicit",
			labelRawFor: func(string) string { return "" }, qrRawFor: qrFor,
		})
		if err != nil {
			t.Fatalf("renderEmailContent: %v", err)
		}
		if got := strings.Count(p.htmlBody, "openexplicit"); got != 1 {
			t.Fatalf("expected exactly 1 tracking pixel, got %d in %s", got, p.htmlBody)
		}
	})
}

func TestRenderEmailContentEntryLinkFormats(t *testing.T) {
	target := trackingTarget{
		base:      "https://portal.example.com",
		prefixes:  (domainsite.Config{}).EffectivePrefixes(),
		entryPath: "/sso/login",
		entryFormats: map[string]string{
			"default": "{entry}?state={token}",
			"path":    "/sso/{token}",
			"invite":  "/invite?code={token}&from=mail",
		},
	}
	tmpl := store.EmailTemplate{
		Subject:    "Notice",
		HTMLBody:   `<a href="{{.ClickURL}}">a</a><a href="{{.ClickURL:path}}">b</a><a href="{{.ClickURL:invite}}">c</a><a href="{{.TrackingBaseURL}}/sso/manual?code={{.ClickToken}}">d</a><a href="{{.ClickURL_btn}}">e</a>`,
		LinkLabels: "btn",
	}
	camp := store.Campaign{Name: "Q4", OrgName: "Acme"}
	ct := compileEmailTemplate(tmpl)
	p, err := renderEmailContent(emailRenderInput{
		campaign: camp, tmpl: tmpl, compiled: ct, fromAddress: "notice@acme.example",
		email: "alice@acme.example", displayName: "Alice", target: target,
		openRaw: "openraw123", clickRaw: "K7mQ2xR9pL4vT8nW",
		labelRawFor: func(string) string { return "BtnTok9xYz12345678" }, qrRawFor: func(_, _ string) string { return "" },
	})
	if err != nil {
		t.Fatalf("renderEmailContent: %v", err)
	}
	for _, want := range []string{
		`href="https://portal.example.com/sso/login?state=K7mQ2xR9pL4vT8nW"`,
		`href="https://portal.example.com/sso/K7mQ2xR9pL4vT8nW"`,
		`href="https://portal.example.com/invite?code=K7mQ2xR9pL4vT8nW&amp;from=mail"`,
		`href="https://portal.example.com/sso/manual?code=K7mQ2xR9pL4vT8nW"`,
		`href="https://portal.example.com/sso/login?state=BtnTok9xYz12345678"`,
	} {
		if !strings.Contains(p.htmlBody, want) {
			t.Errorf("rendered HTML missing %s\n%s", want, p.htmlBody)
		}
	}

	// Without configured formats the legacy /r/{token} URL is unchanged.
	legacy := target
	legacy.entryPath, legacy.entryFormats = "", nil
	p2, err := renderEmailContent(emailRenderInput{
		campaign: camp, tmpl: tmpl, compiled: compileEmailTemplate(store.EmailTemplate{HTMLBody: `<a href="{{.ClickURL}}">x</a>`}),
		email: "u@acme.example", displayName: "U", target: legacy,
		openRaw: "o", clickRaw: "click1",
		labelRawFor: func(string) string { return "" }, qrRawFor: func(_, _ string) string { return "" },
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(p2.htmlBody, `href="https://portal.example.com/r/click1"`) {
		t.Fatalf("legacy ClickURL not preserved: %s", p2.htmlBody)
	}
}

func TestTrackingTargetWithEntryResolvesScenarioEntryPage(t *testing.T) {
	ctx := context.Background()
	st := openCampaignTestStore(t)
	sc, _ := st.CreateScenario(ctx, store.Scenario{Name: "flow", AccessPolicy: "open"})
	pg, _ := st.CreateScenarioPage(ctx, store.ScenarioPage{
		ScenarioID: sc.ID, Path: "sso/login", Title: "Login", PageType: "static", HTMLContent: "<p>x</p>",
	})
	sc.EntryPageID = pg.ID
	_, _ = st.UpdateScenario(ctx, sc)
	site, err := st.CreateSiteService(ctx, store.SiteService{
		Name: "site", BindAddr: "127.0.0.1", Port: 18080, PublicURL: "https://portal.example.com", ScenarioID: sc.ID,
		Config: domainsite.Config{EntryLink: domainsite.EntryLinkConfig{
			Enabled: true, SessionMode: domainsite.EntryLinkSessionCookie, URLParam: "state",
			Formats: map[string]string{"default": "{entry}?state={token}", "path": "/sso/{token}"},
		}},
	})
	if err != nil {
		t.Fatalf("create site: %v", err)
	}
	svc := New(st, fakeSiteRunner{runningID: site.ID}, nil, nil)
	target := svc.trackingTargetWithEntry(ctx, site)
	if target.entryPath != "/sso/login" || len(target.entryFormats) != 2 {
		t.Fatalf("entry link target = path %q formats %v", target.entryPath, target.entryFormats)
	}
	// Without explicit EntryPageID, trackingTargetWithEntry falls back to first page (matching FlowEngine).
	sc.EntryPageID = ""
	_, _ = st.UpdateScenario(ctx, sc)
	if tp := svc.trackingTargetWithEntry(ctx, site); tp.entryPath != "/sso/login" || len(tp.entryFormats) != 2 {
		t.Fatalf("fallback first page target = path %q formats %v", tp.entryPath, tp.entryFormats)
	}

	// Published snapshot entry path takes precedence over draft edits.
	_ = st.SaveScenarioPublishedSnapshot(ctx, sc.ID, store.ScenarioPublishedSnapshot{
		Version:  1,
		Scenario: store.Scenario{ID: sc.ID, Name: sc.Name, EntryPageID: "pub-p1"},
		Pages:    []store.ScenarioPage{{ID: "pub-p1", ScenarioID: sc.ID, Path: "auth/v1", Title: "V1", PageType: "static"}},
	})
	if tp := svc.trackingTargetWithEntry(ctx, site); tp.entryPath != "/auth/v1" {
		t.Fatalf("published snapshot entry path = %q, want /auth/v1", tp.entryPath)
	}

	// Distribution links & LinkURLs emit the configured entry link format.
	acct, _ := st.CreateSMTPAccount(ctx, store.SMTPAccount{Name: "S", Host: "127.0.0.1", Port: 2525, FromAddress: "a@acme.example", TLSMode: "none", Mode: "relay", Status: "active"})
	tmpl, _ := st.CreateEmailTemplate(ctx, store.EmailTemplate{Name: "T", Subject: "Hi", HTMLBody: `<a href="{{.ClickURL}}">go</a>`, Status: "active"})
	camp, _ := st.CreateCampaign(ctx, store.Campaign{Name: "Dist", SMTPAccountID: acct.ID, EmailTemplateID: tmpl.ID, SiteServiceID: site.ID, Status: "running"})
	_, _ = st.AddTargets(ctx, camp.ID, []string{"u1@acme.example"})
	targets, _, _ := st.ListTargets(ctx, camp.ID, 1, 10)
	svcDist := New(st, fakeSiteRunner{runningID: site.ID}, func(s, _ string) (string, error) { return s, nil }, nil)
	svcDist.SetSecretCipher(func(s, _ string) (string, error) { return s, nil })
	links, err := svcDist.GenerateDistributionLinks(ctx, camp.ID, []string{targets[0].ID}, false, false)
	if err != nil || len(links) != 1 || !strings.HasPrefix(links[0].URL, "https://portal.example.com/auth/v1?state=") {
		t.Fatalf("distribution link did not use entry_link format: %+v (%v)", links, err)
	}
	urls, err := svcDist.LinkURLs(ctx, camp.ID, []string{targets[0].ID})
	if err != nil || urls[targets[0].ID] != links[0].URL {
		t.Fatalf("LinkURLs = %v (%v), want %q", urls, err, links[0].URL)
	}

	// Precheck warns when entry_link is enabled without default format and template uses {{.ClickURL}}.
	siteNoDefault := site
	siteNoDefault.Config.EntryLink.Formats = map[string]string{"path": "/sso/{token}"}
	_, _ = st.UpdateSiteService(ctx, siteNoDefault)
	preNoDef, err := svcDist.BuildPrecheck(ctx, camp.ID)
	if err != nil {
		t.Fatal(err)
	}
	foundEntryWarn := false
	for _, it := range preNoDef.Items {
		if it.Key == "entry_link" && it.Status == "warning" {
			foundEntryWarn = true
		}
	}
	if !foundEntryWarn {
		t.Fatalf("expected entry_link warning when default format is missing: %+v", preNoDef.Items)
	}

	// Disabling entry links must return to the legacy target shape, AND precheck must warn if template still uses {{.ClickURL:path}}.
	site.Config.EntryLink = domainsite.EntryLinkConfig{}
	updated, err := st.UpdateSiteService(ctx, site)
	if err != nil {
		t.Fatal(err)
	}
	if tp := svc.trackingTargetWithEntry(ctx, updated); tp.entryPath != "" || len(tp.entryFormats) != 0 {
		t.Fatalf("disabled entry link still produced entry target: %+v", tp)
	}
	tmplNamed, _ := st.CreateEmailTemplate(ctx, store.EmailTemplate{Name: "TNamed", Subject: "Hi", HTMLBody: `<a href="{{.ClickURL:path}}">go</a>`, Status: "active"})
	campNamed, _ := st.CreateCampaign(ctx, store.Campaign{Name: "Named", SMTPAccountID: acct.ID, EmailTemplateID: tmplNamed.ID, SiteServiceID: updated.ID})
	_, _ = st.AddTargets(ctx, campNamed.ID, []string{"u2@acme.example"})
	preDisabled, err := svcDist.BuildPrecheck(ctx, campNamed.ID)
	if err != nil {
		t.Fatal(err)
	}
	foundDisabledFail := false
	for _, it := range preDisabled.Items {
		if it.Key == "entry_link" && it.Status == "failed" && it.Blocking && strings.Contains(it.Message, "path") {
			foundDisabledFail = true
		}
	}
	if !foundDisabledFail {
		t.Fatalf("expected blocking entry_link failure when disabled but {{.ClickURL:path}} referenced: %+v", preDisabled.Items)
	}
}
