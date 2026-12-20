package docgen

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"strings"
	"testing"

	domainatt "fishtool/internal/domain/attachment"
)

func buildTestDocx(t *testing.T, docXML, relsXML string, qrBytes []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	write := func(name string, data []byte) {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
		_, _ = w.Write(data)
	}
	write("word/document.xml", []byte(docXML))
	write("word/_rels/document.xml.rels", []byte(relsXML))
	if qrBytes != nil {
		write("word/media/qr_placeholder.png", qrBytes)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close docx: %v", err)
	}
	return buf.Bytes()
}

func TestRenderICSInvite(t *testing.T) {
	specRaw, _ := json.Marshal(domainatt.ICSInviteSpec{
		Summary:     "季度合规沟通会 - {{.OrgName}}",
		Description: "{{.DisplayName}} 您好，请通过链接查看材料：\n{{.ClickURL}}",
		Location:    "{{.ClickURL}}",
		StartTime:   "2026-12-20T10:00:00+08:00",
		DurationMin: 45,
		ReminderMin: 15,
	})
	ca, err := Compile(domainatt.Attachment{ID: "a1", Name: "会议邀请", Kind: domainatt.KindICSInvite, SpecJSON: string(specRaw)}, nil)
	if err != nil {
		t.Fatalf("Compile ICS: %v", err)
	}
	res, err := ca.Render(SampleVars("alice@corp.test", "张敏", "星河集团", "https://drill.test/r/tok123", ""))
	if err != nil {
		t.Fatalf("Render ICS: %v", err)
	}
	if res.Filename != "会议邀请.ics" || res.CalendarBody == "" {
		t.Fatalf("unexpected filename=%q calLen=%d", res.Filename, len(res.CalendarBody))
	}
	for _, want := range []string{"BEGIN:VCALENDAR", "METHOD:REQUEST", "SUMMARY:季度合规沟通会 - 星河集团", "https://drill.test/r/tok123", "ATTENDEE;", "mailto:alice@corp.test", "BEGIN:VALARM"} {
		if !strings.Contains(res.CalendarBody, want) {
			t.Fatalf("ICS missing %q:\n%s", want, res.CalendarBody)
		}
	}
}

func TestRenderDocxCoalesceRelsAndQR(t *testing.T) {
	// Simulate Word splitting "{{.DisplayName}}" across 3 runs and URL-encoding "{{.ClickURL}}" in .rels.
	docXML := `<?xml version="1.0" encoding="UTF-8"?><w:document><w:body><w:p><w:r><w:t>{{</w:t></w:r><w:r><w:t>.Display</w:t></w:r><w:r><w:t>Name}}</w:t></w:r><w:r><w:t> 您好 &amp; 欢迎</w:t></w:r></w:p></w:body></w:document>`
	relsXML := `<?xml version="1.0" encoding="UTF-8"?><Relationships><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/hyperlink" Target="http://%7B%7B.ClickURL%7D%7D" TargetMode="External"/></Relationships>`
	raw := buildTestDocx(t, docXML, relsXML, []byte("OLD-QR-PLACEHOLDER"))

	spec, err := InspectDocx(raw)
	if err != nil {
		t.Fatalf("InspectDocx: %v", err)
	}
	if !spec.HasClickLink || !spec.HasQRSlot {
		t.Fatalf("expected HasClickLink=true & HasQRSlot=true, got %+v", spec)
	}
	ca, err := Compile(domainatt.Attachment{ID: "d1", Name: "制度核对.docx", Kind: domainatt.KindDocxTemplate}, raw)
	if err != nil {
		t.Fatalf("Compile DOCX: %v", err)
	}
	res, err := ca.Render(SampleVars("bob@corp.test", "李明 & 团队", "星河", "https://drill.test/r/xyz&a=1", "https://drill.test/qr/q999"))
	if err != nil {
		t.Fatalf("Render DOCX: %v", err)
	}
	zr, err := zip.NewReader(bytes.NewReader(res.Data), int64(len(res.Data)))
	if err != nil {
		t.Fatalf("open rendered docx: %v", err)
	}
	readZip := func(name string) []byte {
		for _, f := range zr.File {
			if f.Name == name {
				rc, _ := f.Open()
				defer rc.Close()
				b, _ := io.ReadAll(rc)
				return b
			}
		}
		t.Fatalf("missing entry %s", name)
		return nil
	}
	gotDoc := string(readZip("word/document.xml"))
	if !strings.Contains(gotDoc, "李明 &amp; 团队") {
		t.Fatalf("doc xml did not substitute/escape DisplayName: %s", gotDoc)
	}
	gotRels := string(readZip("word/_rels/document.xml.rels"))
	if !strings.Contains(gotRels, `Target="https://drill.test/r/xyz&amp;a=1"`) {
		t.Fatalf("rels did not rewrite hyperlink cleanly: %s", gotRels)
	}
	gotQR := readZip("word/media/qr_placeholder.png")
	if !bytes.HasPrefix(gotQR, []byte{0x89, 'P', 'N', 'G'}) {
		t.Fatalf("QR media entry was not replaced with valid PNG (len=%d)", len(gotQR))
	}
}

func TestRenderTrackedNoticePDF(t *testing.T) {
	for _, theme := range []string{"official_notice", "it_guide", "finance_check", "security_alert"} {
		specRaw, _ := json.Marshal(domainatt.PDFDocSpec{
			Theme:       theme,
			HeaderOrg:   "{{.OrgName}} 信息技术部",
			DocNo:       "IT-2026-08",
			Title:       "统一认证系统安全升级通知",
			Subtitle:    "请在截止日期前完成确认",
			Greeting:    "{{.DisplayName}} 您好：",
			Body:        "为保障办公账号安全，请点击下方按钮或扫描右侧二维码完成核验。\n\n如遇疑问请联系内网服务台。",
			ButtonLabel: "前往统一认证门户核验",
			ShowURLText: true,
			IncludeQR:   true,
			QRCaption:   "微信 / 企微扫码核验",
			FooterNote:  "仅限内部员工阅读",
		})
		ca, err := Compile(domainatt.Attachment{ID: "p1", Name: "安全升级通知", Kind: domainatt.KindPDFDoc, SpecJSON: string(specRaw)}, nil)
		if err != nil {
			t.Fatalf("Compile PDF(%s): %v", theme, err)
		}
		res, err := ca.Render(SampleVars("u@corp.test", "王华", "星河科技", "https://drill.test/r/pdf123", "https://drill.test/qr/pdfqr"))
		if err != nil {
			t.Fatalf("Render PDF(%s): %v", theme, err)
		}
		if res.Filename != "安全升级通知.pdf" || !bytes.HasPrefix(res.Data, []byte("%PDF-1.7")) {
			t.Fatalf("PDF(%s) invalid header or filename=%q", theme, res.Filename)
		}
		if !bytes.Contains(res.Data, []byte("/Subtype /Link")) || !bytes.Contains(res.Data, []byte("https://drill.test/r/pdf123")) {
			t.Fatalf("PDF(%s) missing clickable URI Link annotation", theme)
		}
	}
}

func TestRenderDocxQRCodeURLAndSplitTrailingBrace(t *testing.T) {
	// Run 1 has a complete placeholder followed by a trailing '{' that starts the next placeholder in Run 2.
	docXML := `<?xml version="1.0" encoding="UTF-8"?><w:document><w:body><w:p><w:r><w:t>{{.DisplayName}} {</w:t></w:r><w:r><w:t>{.OrgName}}</w:t></w:r></w:p></w:body></w:document>`
	relsXML := `<?xml version="1.0" encoding="UTF-8"?><Relationships><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/hyperlink" Target="http://{{.QRCodeURL}}/" TargetMode="External"/></Relationships>`
	raw := buildTestDocx(t, docXML, relsXML, nil)

	spec, err := InspectDocx(raw)
	if err != nil {
		t.Fatalf("InspectDocx: %v", err)
	}
	if !spec.HasQRSlot {
		t.Fatalf("expected HasQRSlot=true for text/rels {{.QRCodeURL}}, got %+v", spec)
	}
	ca, err := Compile(domainatt.Attachment{ID: "d2", Name: "qr-link.docx", Kind: domainatt.KindDocxTemplate}, raw)
	if err != nil {
		t.Fatalf("Compile DOCX: %v", err)
	}
	if !ca.Needs.NeedsQR {
		t.Fatal("expected CompiledAttachment.Needs.NeedsQR=true")
	}
	res, err := ca.Render(SampleVars("bob@corp.test", "张三", "星河", "https://drill.test/r/a", "https://drill.test/qr/tok777"))
	if err != nil {
		t.Fatalf("Render DOCX: %v", err)
	}
	zr, err := zip.NewReader(bytes.NewReader(res.Data), int64(len(res.Data)))
	if err != nil {
		t.Fatalf("open rendered docx: %v", err)
	}
	readEntry := func(name string) string {
		for _, f := range zr.File {
			if f.Name == name {
				rc, _ := f.Open()
				defer rc.Close()
				b, _ := io.ReadAll(rc)
				return string(b)
			}
		}
		t.Fatalf("missing %s", name)
		return ""
	}
	if gotDoc := readEntry("word/document.xml"); !strings.Contains(gotDoc, "张三 星河") {
		t.Fatalf("expected coalesced DisplayName + OrgName, got %s", gotDoc)
	}
	if gotRels := readEntry("word/_rels/document.xml.rels"); !strings.Contains(gotRels, `Target="https://drill.test/qr/tok777"`) {
		t.Fatalf("expected clean QRCodeURL target without trailing slash, got %s", gotRels)
	}
}

func TestRenderICSExplicitZeroReminder(t *testing.T) {
	ca, err := Compile(domainatt.Attachment{
		ID: "a2", Name: "silent-invite", Kind: domainatt.KindICSInvite,
		SpecJSON: `{"summary":"Silent Sync","reminder_min":0}`,
	}, nil)
	if err != nil {
		t.Fatalf("Compile ICS: %v", err)
	}
	res, err := ca.Render(SampleVars("a@b.test", "A", "Org", "https://drill.test/r/1", ""))
	if err != nil {
		t.Fatalf("Render ICS: %v", err)
	}
	if strings.Contains(res.CalendarBody, "BEGIN:VALARM") {
		t.Fatalf("expected explicit reminder_min=0 to suppress VALARM:\n%s", res.CalendarBody)
	}
}
