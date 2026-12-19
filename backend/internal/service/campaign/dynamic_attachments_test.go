package campaign

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"mime"
	"mime/multipart"
	"net/mail"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	domainatt "fishtool/internal/domain/attachment"
	domainsite "fishtool/internal/domain/site"
	"fishtool/internal/service/docgen"
	"fishtool/internal/store"
)

func buildTestDocxTemplateBytes(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	files := map[string]string{
		"[Content_Types].xml":          `<?xml version="1.0" encoding="UTF-8"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/></Types>`,
		"_rels/.rels":                  `<?xml version="1.0" encoding="UTF-8"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/></Relationships>`,
		"word/document.xml":            `<?xml version="1.0" encoding="UTF-8"?><w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><w:body><w:p><w:r><w:t>Hello {{.</w:t></w:r><w:r><w:t>DisplayName}}</w:t></w:r></w:p><w:p><w:hyperlink r:id="rIdLink"><w:r><w:t>Verify Now</w:t></w:r></w:hyperlink></w:p></w:body></w:document>`,
		"word/_rels/document.xml.rels": `<?xml version="1.0" encoding="UTF-8"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rIdLink" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/hyperlink" Target="http://%7B%7B.ClickURL%7D%7D" TargetMode="External"/></Relationships>`,
	}
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("zip create %s: %v", name, err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatalf("zip write %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	return buf.Bytes()
}

func extractMIMEParts(t *testing.T, raw string) (calendarParts []string, attachments map[string][]byte) {
	t.Helper()
	attachments = map[string][]byte{}
	msg, err := mail.ReadMessage(strings.NewReader(raw))
	if err != nil {
		t.Fatalf("mail.ReadMessage: %v", err)
	}
	var walk func(ct string, body io.Reader)
	walk = func(ct string, body io.Reader) {
		mt, params, err := mime.ParseMediaType(ct)
		if err != nil {
			return
		}
		if strings.HasPrefix(mt, "multipart/") {
			mr := multipart.NewReader(body, params["boundary"])
			for {
				p, err := mr.NextPart()
				if err == io.EOF {
					break
				}
				if err != nil {
					t.Fatalf("multipart NextPart: %v", err)
				}
				pct := p.Header.Get("Content-Type")
				disp := p.Header.Get("Content-Disposition")
				pmt, pparams, _ := mime.ParseMediaType(pct)
				_, dparams, _ := mime.ParseMediaType(disp)
				if strings.HasPrefix(pmt, "multipart/") {
					walk(pct, p)
					continue
				}
				b, _ := io.ReadAll(p)
				if strings.EqualFold(p.Header.Get("Content-Transfer-Encoding"), "base64") {
					decoded, decErr := base64.StdEncoding.DecodeString(strings.ReplaceAll(strings.ReplaceAll(string(b), "\r", ""), "\n", ""))
					if decErr == nil {
						b = decoded
					}
				}
				filename := dparams["filename"]
				if filename == "" {
					filename = pparams["name"]
				}
				if filename != "" && strings.HasPrefix(strings.ToLower(disp), "attachment") {
					attachments[filename] = b
				} else if pmt == "text/calendar" {
					calendarParts = append(calendarParts, string(b))
				}
			}
		}
	}
	walk(msg.Header.Get("Content-Type"), msg.Body)
	return calendarParts, attachments
}

func TestDynamicAttachmentsPrecheckSendAndPreview(t *testing.T) {
	ctx := context.Background()
	st := openCampaignTestStore(t)

	var mu sync.Mutex
	var captured []string
	host, port := startCaptureSMTP(t, func(_, body string) {
		mu.Lock()
		captured = append(captured, body)
		mu.Unlock()
	})

	acct, err := st.CreateSMTPAccount(ctx, store.SMTPAccount{
		Name: "Relay", Host: host, Port: port, FromName: "HR Center", FromAddress: "hr@corp.example",
		TLSMode: "none", Mode: "relay", Status: "active",
	})
	if err != nil {
		t.Fatalf("create smtp: %v", err)
	}

	// 1. Tracked PDF (virtual - no disk file needed)
	pdfSpec, _ := json.Marshal(domainatt.PDFDocSpec{
		Theme:       "finance_check",
		HeaderOrg:   "{{.OrgName}} 薪酬中心",
		Title:       "2026年Q2薪酬确认单",
		Greeting:    "{{.DisplayName}} 您好：",
		Body:        "请核对您本季度补贴发放明细并完成电子确认。",
		ButtonLabel: "前往核对确认",
		ShowURLText: true,
		IncludeQR:   true,
	})
	pdfAtt, err := st.CreateAttachment(ctx, store.Attachment{
		Name: "salary-notice.pdf", Kind: domainatt.KindPDFDoc, SpecJSON: string(pdfSpec),
		ContentType: "application/pdf",
	})
	if err != nil {
		t.Fatalf("create pdf att: %v", err)
	}

	// 2. Tracked ICS invite (virtual - no disk file needed)
	icsSpec, _ := json.Marshal(domainatt.ICSInviteSpec{
		Summary:     "{{.OrgName}} 全员合规同步会",
		Description: "您好 {{.DisplayName}}，请通过以下专属链接入会：{{.ClickURL}}",
		Location:    "{{.ClickURL}}",
		StartTime:   "2026-06-15T10:00:00+08:00",
		DurationMin: 45,
		ReminderMin: 15,
	})
	icsAtt, err := st.CreateAttachment(ctx, store.Attachment{
		Name: "compliance-sync.ics", Kind: domainatt.KindICSInvite, SpecJSON: string(icsSpec),
		ContentType: "text/calendar; charset=utf-8; method=REQUEST",
	})
	if err != nil {
		t.Fatalf("create ics att: %v", err)
	}

	// 3. Tracked DOCX template (disk file)
	attDir := t.TempDir()
	docxRaw := buildTestDocxTemplateBytes(t)
	if err := os.WriteFile(filepath.Join(attDir, "tpl-1.docx"), docxRaw, 0o600); err != nil {
		t.Fatalf("write docx: %v", err)
	}
	docxSpecStruct, err := docgen.InspectDocx(docxRaw)
	if err != nil {
		t.Fatalf("InspectDocx: %v", err)
	}
	docxSpec, _ := json.Marshal(docxSpecStruct)
	docxAtt, err := st.CreateAttachment(ctx, store.Attachment{
		Name: "onboarding-guide.docx", Kind: domainatt.KindDocxTemplate, SpecJSON: string(docxSpec),
		ContentType: "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
		StorageName: "tpl-1.docx", SizeBytes: int64(len(docxRaw)), SHA256: "testsha",
	})
	if err != nil {
		t.Fatalf("create docx att: %v", err)
	}

	// Template with NO link/QR in body — only dynamic attachments!
	tmplVirtualOnly, err := st.CreateEmailTemplate(ctx, store.EmailTemplate{
		Name: "VirtualOnly", Subject: "Notice for {{.DisplayName}}", HTMLBody: "<p>See attached notice.</p>",
		AttachmentIDs: []string{pdfAtt.ID, icsAtt.ID}, Status: "active",
	})
	if err != nil {
		t.Fatalf("create tmplVirtualOnly: %v", err)
	}

	// Verify virtual attachments pass precheck even WITHOUT attachmentDir configured,
	// AND block when site has no scenario (because pdf_doc/ics_invite require click/QR).
	siteNoScenario, _ := st.CreateSiteService(ctx, store.SiteService{
		Name: "NoScen", BindAddr: "127.0.0.1", Port: 18081, PublicURL: "http://127.0.0.1:18081",
	})
	svcNoDir := New(st, fakeSiteRunner{runningID: siteNoScenario.ID}, func(s, _ string) (string, error) { return s, nil }, nil)
	cNoScen, _ := svcNoDir.CreateCampaign(ctx, store.Campaign{
		Name: "PrecheckTest", OrgName: "Acme Corp", SMTPAccountID: acct.ID, EmailTemplateID: tmplVirtualOnly.ID, SiteServiceID: siteNoScenario.ID,
	})
	_, _ = st.AddTargets(ctx, cNoScen.ID, []string{"alice@corp.example"})

	pre, err := svcNoDir.BuildPrecheck(ctx, cNoScen.ID)
	if err != nil {
		t.Fatalf("BuildPrecheck: %v", err)
	}
	if pre.Ready {
		t.Fatalf("expected precheck blocked when site has no scenario and template has tracked PDF/ICS")
	}
	var sawScenarioFail, sawQRWarn, sawAttPass bool
	for _, it := range pre.Items {
		if it.Key == "scenario" && it.Status == "failed" && it.Blocking {
			sawScenarioFail = true
		}
		if it.Key == "qr_reachability" && it.Status == "warning" {
			sawQRWarn = true
		}
		if it.Key == "attachments" && it.Status == "passed" {
			sawAttPass = true
		}
	}
	if !sawScenarioFail || !sawQRWarn || !sawAttPass {
		t.Fatalf("precheck items unexpected: scenarioFail=%v qrWarn=%v attPass=%v items=%+v", sawScenarioFail, sawQRWarn, sawAttPass, pre.Items)
	}

	// Full template with all 3 dynamic attachments + real site + SendOneEmail + SendCampaignPreviewEmail.
	tmplAll, err := st.CreateEmailTemplate(ctx, store.EmailTemplate{
		Name: "AllDynamic", Subject: "Action Required - {{.DisplayName}}", HTMLBody: "<p>Please review the attached files.</p>",
		AttachmentIDs: []string{pdfAtt.ID, icsAtt.ID, docxAtt.ID}, Status: "active",
	})
	if err != nil {
		t.Fatalf("create tmplAll: %v", err)
	}
	site, _ := st.CreateSiteService(ctx, store.SiteService{
		Name: "Portal", BindAddr: "127.0.0.1", Port: 18082, PublicURL: "https://portal.corp.example", ScenarioID: "sc-1",
		Config: domainsite.Config{RoutePrefixes: domainsite.RoutePrefixes{Open: "op", Click: "go", QR: "scan"}},
	})
	svc := New(st, fakeSiteRunner{runningID: site.ID}, func(s, _ string) (string, error) { return s, nil }, nil)
	svc.SetAttachmentDir(attDir)
	camp, err := svc.CreateCampaign(ctx, store.Campaign{
		Name: "Q2 Drill", OrgName: "Acme Corp", SMTPAccountID: acct.ID, EmailTemplateID: tmplAll.ID, SiteServiceID: site.ID,
	})
	if err != nil {
		t.Fatalf("create camp: %v", err)
	}
	if _, err := st.AddTargets(ctx, camp.ID, []string{"Bob Lin <bob@corp.example>"}); err != nil {
		t.Fatalf("add target: %v", err)
	}
	targets, _, _ := st.ListTargets(ctx, camp.ID, 1, 10)
	if len(targets) != 1 {
		t.Fatalf("expected 1 target, got %d", len(targets))
	}

	preAll, err := svc.BuildPrecheck(ctx, camp.ID)
	if err != nil || !preAll.Ready {
		t.Fatalf("expected ready precheck, got ready=%v err=%v items=%+v", preAll.Ready, err, preAll.Items)
	}

	if _, err := svc.SendOneEmail(ctx, camp, targets[0]); err != nil {
		t.Fatalf("SendOneEmail: %v", err)
	}

	mu.Lock()
	if len(captured) != 1 {
		mu.Unlock()
		t.Fatalf("expected 1 sent email, got %d", len(captured))
	}
	sentRaw := captured[0]
	mu.Unlock()

	cals, atts := extractMIMEParts(t, sentRaw)
	if len(cals) != 1 {
		t.Fatalf("expected 1 inline text/calendar part, got %d", len(cals))
	}
	if !strings.Contains(cals[0], "BEGIN:VCALENDAR") || !strings.Contains(cals[0], "https://portal.corp.example/go/") || !strings.Contains(cals[0], "bob@corp.example") {
		t.Fatalf("unexpected inline calendar body:\n%s", cals[0])
	}
	if len(atts) != 3 {
		t.Fatalf("expected 3 rendered dynamic attachments, got %d: %v", len(atts), atts)
	}
	// Check PDF attachment has %PDF header & clickable /URI pointing to /go/<token>
	pdfBytes := atts["salary-notice.pdf"]
	if !bytes.HasPrefix(pdfBytes, []byte("%PDF-1.")) || !bytes.Contains(pdfBytes, []byte("/Subtype /Link")) || !bytes.Contains(pdfBytes, []byte("https://portal.corp.example/go/")) {
		t.Fatalf("rendered PDF missing header or tracked URI link (len=%d)", len(pdfBytes))
	}
	// Check ICS attachment
	icsBytes := atts["compliance-sync.ics"]
	if !bytes.Contains(icsBytes, []byte("METHOD:REQUEST")) || !bytes.Contains(icsBytes, []byte("https://portal.corp.example/go/")) {
		t.Fatalf("rendered ICS missing METHOD:REQUEST or tracking URL")
	}
	// Check DOCX attachment is valid zip with replaced DisplayName and /go/<token> in .rels
	docxBytes := atts["onboarding-guide.docx"]
	zr, err := zip.NewReader(bytes.NewReader(docxBytes), int64(len(docxBytes)))
	if err != nil {
		t.Fatalf("rendered DOCX is not valid zip: %v", err)
	}
	var docXML, relsXML string
	for _, f := range zr.File {
		rc, _ := f.Open()
		b, _ := io.ReadAll(rc)
		_ = rc.Close()
		if f.Name == "word/document.xml" {
			docXML = string(b)
		}
		if f.Name == "word/_rels/document.xml.rels" {
			relsXML = string(b)
		}
	}
	if !strings.Contains(docXML, "Bob Lin") {
		t.Fatalf("DOCX document.xml did not replace DisplayName: %s", docXML)
	}
	if !strings.Contains(relsXML, `Target="https://portal.corp.example/go/`) {
		t.Fatalf("DOCX .rels did not replace hyperlink ClickURL: %s", relsXML)
	}

	// Verify SendCampaignPreviewEmail also renders all 3 dynamic attachments + inline calendar!
	prevRes, err := svc.SendCampaignPreviewEmail(ctx, camp.ID, "preview@corp.example", "Preview User")
	if err != nil {
		t.Fatalf("SendCampaignPreviewEmail: %v", err)
	}
	if prevRes.AttachmentCount != 3 {
		t.Fatalf("PreviewSendResult.AttachmentCount = %d, want 3", prevRes.AttachmentCount)
	}
	mu.Lock()
	if len(captured) != 2 {
		mu.Unlock()
		t.Fatalf("expected 2 emails total after preview, got %d", len(captured))
	}
	previewRaw := captured[1]
	mu.Unlock()
	prevCals, prevAtts := extractMIMEParts(t, previewRaw)
	if len(prevCals) != 1 || len(prevAtts) != 3 {
		t.Fatalf("preview email parts mismatch: cals=%d atts=%d", len(prevCals), len(prevAtts))
	}
}
