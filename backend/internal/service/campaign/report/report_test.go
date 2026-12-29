package report

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"phishguard/internal/doctime"
	"phishguard/internal/store"
	"phishguard/pkg/i18n"
)

func TestMain(m *testing.M) {
	if err := i18n.Load(); err != nil {
		panic(err)
	}
	os.Exit(m.Run())
}

func mustInstant(s string) doctime.Instant {
	parsed, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return doctime.New(parsed)
}

func sampleDrill() Data {
	return Data{
		Campaign: store.Campaign{
			ID: "0f5a1c2e-9b7d-4c31-8a6e-2d4f6b8a0c1e", Name: "2026 年第一季度钓鱼邮件演练",
			OrgName: "总部", Status: "completed", EmailTemplateName: "财务报销通知",
			SiteServiceName: "报销单据确认页", CreatedAt: mustInstant("2026-03-01T10:00:00+08:00"),
		},
		Funnel: store.CampaignFunnel{TargetTotal: 6, Sent: 6, Opened: 5, Clicked: 4, QRScanned: 1, Downloaded: 2, Interacted: 4, Submitted: 3},
		OrgUnits: []store.OrgUnitStat{
			{OrgUnitID: "u1", Path: "总部 / 财务部", Department: "财务部", Targets: 2, Sent: 2, Opened: 2, Clicked: 2, Submitted: 2},
			{OrgUnitID: "u2", Path: "总部 / 技术部", Department: "技术部", Targets: 2, Sent: 2, Opened: 1, Clicked: 1, Submitted: 1},
		},
		LinkStats: []store.PageLinkStat{
			{EventType: "file_downloaded", LinkKind: "download", Label: "Handbook", Href: "/assets/handbook.pdf", Goal: true, UniqueTargets: 2, ClickCount: 3},
			{EventType: "page_link_clicked", LinkKind: "external", Label: "Help", Href: "https://help.example.test", UniqueTargets: 4, ClickCount: 5},
		},
		Labels: map[string]map[string]int{"t1": {"查看报销单": 2}, "t3": {"系统登录入口": 1}},
		Extents: map[string]store.EventExtent{
			"email_sent":      {First: mustInstant("2026-03-02T09:00:00+08:00"), Last: mustInstant("2026-03-02T11:30:00+08:00"), Count: 6},
			"link_clicked":    {First: mustInstant("2026-03-02T09:04:00+08:00"), Last: mustInstant("2026-03-03T10:12:00+08:00"), Count: 3},
			"file_downloaded": {First: mustInstant("2026-03-02T09:15:00+08:00"), Last: mustInstant("2026-03-02T09:20:00+08:00"), Count: 3},
			"form_submitted":  {First: mustInstant("2026-03-02T09:37:00+08:00"), Last: mustInstant("2026-03-02T11:08:00+08:00"), Count: 3},
		},
		Daily: []store.StageDayCount{
			{Day: "2026-03-02", Stage: "email_opened", Count: 4}, {Day: "2026-03-02", Stage: "link_clicked", Count: 2},
			{Day: "2026-03-02", Stage: "qr_scanned", Count: 1}, {Day: "2026-03-02", Stage: "form_submitted", Count: 3},
			{Day: "2026-03-03", Stage: "email_opened", Count: 1}, {Day: "2026-03-03", Stage: "link_clicked", Count: 1},
		},
		Submissions: []Submission{
			{Email: "zhang.wei@example.com", Department: "财务部", SubmittedAt: "2026-03-02T09:37:00+08:00", Fields: map[string]string{"username": "zhang.wei", "password": "hunter2"}},
			{Email: "li.na@example.com", Department: "财务部", SubmittedAt: "2026-03-02T09:52:00+08:00", Fields: map[string]string{"username": "li.na", "password": "P@ssw0rd!"}},
		},
		Drops: map[string]int{store.DropScanner: 14}, Previous: &Comparison{Label: "Q4", OpenRate: 0.71, ClickRate: 0.18, SubmitRate: 0.04},
		GeneratedAt: time.Date(2026, 3, 9, 10, 12, 0, 0, time.Local), GeneratedBy: "admin", DataCutoff: "2026-03-03 10:12", MaxAppendixRows: 100,
	}
}

func TestBuildAllFormatsSafetyAndLocale(t *testing.T) {
	d := sampleDrill()
	doc := &document{data: d, tr: func(k string) string { return i18n.T(context.Background(), k) }}
	doc.compose()
	flat := fmt.Sprintf("%+v\n%+v", doc.spec, doc.blocks)
	for _, secret := range []string{"hunter2", "P@ssw0rd!"} {
		if strings.Contains(flat, secret) {
			t.Fatalf("leaked secret %q into report model", secret)
		}
	}
	for _, want := range []string{"zhang.wei@example.com", "T1204.002", "★ Handbook (/assets/handbook.pdf)"} {
		if !strings.Contains(flat, want) {
			t.Fatalf("report model missing %q", want)
		}
	}
	if strings.Contains(flat, "report.") {
		t.Fatal("unresolved i18n catalog key leaked into report model")
	}

	pdf, err := Build(context.Background(), d, FormatPDF)
	if err != nil || !strings.HasPrefix(string(pdf.Bytes), "%PDF-1.7") || pdf.Pages < 3 || pdf.GlyphGaps != "" {
		t.Fatalf("pdf failed: err=%v pages=%d gaps=%q", err, pdf.Pages, pdf.GlyphGaps)
	}
	svg, err := Build(context.Background(), d, FormatSVG)
	if err != nil || svg.Pages != pdf.Pages || !strings.Contains(string(svg.Bytes), "<svg") {
		t.Fatalf("svg failed: err=%v pages=%d (pdf=%d)", err, svg.Pages, pdf.Pages)
	}

	dXSS := d
	dXSS.Campaign.Name = `2026 Q1 <script>alert(1)</script>`
	htmlRes, err := Build(i18n.WithLang(context.Background(), i18n.EN), dXSS, FormatHTML)
	if err != nil {
		t.Fatalf("html: %v", err)
	}
	body := string(htmlRes.Bytes)
	if !strings.HasPrefix(body, "<!DOCTYPE html>") || !strings.Contains(body, `lang="en-US"`) || strings.Contains(body, "<script>alert(1)</script>") || strings.Contains(body, "hunter2") {
		t.Fatal("HTML output failed structure/XSS/locale/secret check")
	}

	docxRes, err := Build(context.Background(), d, FormatDOCX)
	if err != nil {
		t.Fatalf("docx: %v", err)
	}
	zr, err := zip.NewReader(bytes.NewReader(docxRes.Bytes), int64(len(docxRes.Bytes)))
	if err != nil {
		t.Fatalf("docx zip: %v", err)
	}
	var docXML string
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := io.ReadAll(rc)
		_ = rc.Close()
		if strings.HasSuffix(f.Name, ".xml") || strings.HasSuffix(f.Name, ".rels") {
			dec := xml.NewDecoder(bytes.NewReader(raw))
			for {
				if _, err := dec.Token(); err == io.EOF {
					break
				} else if err != nil {
					t.Fatalf("malformed XML %s: %v", f.Name, err)
				}
			}
			if strings.Contains(string(raw), "hunter2") {
				t.Fatalf("docx leaked secret in %s", f.Name)
			}
		}
		if f.Name == "word/document.xml" {
			docXML = string(raw)
		}
	}
	if !strings.Contains(docXML, "T1566.002") || !strings.Contains(docXML, "zhang.wei@example.com") {
		t.Fatal("docx document.xml missing expected tokens")
	}
	if SafeFilename("a/b:c") != "abc" || SafeFilename("") != "drill" {
		t.Fatal("SafeFilename mismatch")
	}
}
