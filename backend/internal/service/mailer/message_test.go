package mailer

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"strings"
	"testing"
)

func TestVarsSanitizeAndMIMELayouts(t *testing.T) {
	// Variable substitution: no re-interpretation, no auto-escaping.
	if got := ReplaceVars("{{.A}} {{.B}} {{.Missing}}", map[string]string{"A": "{{.B}}", "B": "<b>&</b>"}); got != "{{.B}} <b>&</b> {{.Missing}}" {
		t.Fatalf("ReplaceVars = %q", got)
	}
	if got := SanitizeHeader("a\r\nb\nc"); strings.ContainsAny(got, "\r\n") {
		t.Fatalf("SanitizeHeader left CRLF: %q", got)
	}
	if FormatAddress("", "a@b.com") != "a@b.com" || !strings.Contains(FormatAddress("Alice", "a@b.com"), "Alice") {
		t.Fatal("FormatAddress mismatch")
	}

	// Alternative + CRLF injection guard.
	var buf bytes.Buffer
	err := WriteMIMEMessage(&buf, Message{
		From: "from@example.com\r\nBcc: evil@example.com", To: "to@example.com",
		Subject: "Hi\r\nBcc: evil@example.com", TextBody: "Plain", HTMLBody: "<p>HTML</p>",
	})
	if err != nil {
		t.Fatalf("WriteMIMEMessage alt: %v", err)
	}
	raw := buf.String()
	hdrs := strings.Split(raw, "\r\n\r\n")[0]
	if strings.Contains(hdrs, "\r\nBcc:") || !strings.Contains(hdrs, "multipart/alternative") {
		t.Fatalf("unexpected headers: %s", hdrs)
	}

	// Mixed + inline image + pre-encoded attachment + DKIM Ed25519 signing.
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("ed25519 keygen: %v", err)
	}
	der, _ := x509.MarshalPKCS8PrivateKey(priv)
	pemStr := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
	txt, err := DKIMPublicKeyTXTRecord(pemStr)
	if err != nil || !strings.HasPrefix(txt, "v=DKIM1; k=ed25519; p=") {
		t.Fatalf("DKIMPublicKeyTXTRecord = (%q, %v)", txt, err)
	}

	attRaw := bytes.Repeat([]byte("hello-attachment-"), 10)
	buf.Reset()
	err = WriteMIMEMessage(&buf, Message{
		From: "sender@example.com", To: "user@example.com", Subject: "Report",
		TextBody: "body", HTMLBody: `<img src="cid:qr1">`,
		InlineImages: []InlineImage{{ContentID: "qr1", Data: []byte("PNGDATA")}},
		Attachments:  []AttachmentData{{Name: "doc.pdf", ContentType: "application/pdf", Data: attRaw, EncodedBody: EncodeAttachmentBody(attRaw)}},
		Headers:      map[string]string{"X-Drill-ID": "d1", "From": "ignored@evil.test"},
		DKIM:         &DKIMConfig{Domain: "example.com", Selector: "s1", PrivateKeyPEM: pemStr},
	})
	if err != nil {
		t.Fatalf("WriteMIMEMessage mixed+dkim: %v", err)
	}
	signed := buf.String()
	for _, want := range []string{"DKIM-Signature:", "a=ed25519-sha256", "multipart/mixed", "multipart/related", "Content-ID: <qr1>", "X-Drill-ID: d1", "doc.pdf"} {
		if !strings.Contains(signed, want) {
			t.Fatalf("missing %q in MIME output", want)
		}
	}

	// Custom header validation & merge.
	if err := ValidateCustomHeaders(map[string]string{"From": "x"}); !errors.Is(err, ErrReservedCustomHeader) {
		t.Fatalf("expected ErrReservedCustomHeader, got %v", err)
	}
	if err := ValidateCustomHeaders(map[string]string{"X-Test": "a\r\nb"}); !errors.Is(err, ErrInvalidCustomHeaderValue) {
		t.Fatalf("expected ErrInvalidCustomHeaderValue, got %v", err)
	}
	merged := MergeCustomHeaders(map[string]string{"X-Tag": "old"}, map[string]string{"x-tag": "new", "X-Env": "drill"})
	if merged["x-tag"] != "new" || merged["X-Env"] != "drill" || len(merged) != 2 {
		t.Fatalf("MergeCustomHeaders = %#v", merged)
	}
	if !ValidDKIMDomain("mail.example.com") || ValidDKIMDomain("localhost") || !ValidDKIMSelector("s_1.k1") {
		t.Fatal("DKIM domain/selector validation mismatch")
	}

	// Calendar invite: text/calendar; method=REQUEST inside multipart/alternative + .ics attachment + DKIM.
	ics := "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nMETHOD:REQUEST\r\nBEGIN:VEVENT\r\nSUMMARY:Security Sync\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"
	buf.Reset()
	calMsg := Message{
		From: "notice@example.com", To: "user@example.com", Subject: "Meeting Invite",
		TextBody: "Please join.", HTMLBody: "<p>Please join.</p>", CalendarBody: ics,
		Attachments: []AttachmentData{{Name: "invite.ics", ContentType: "text/calendar; charset=utf-8; method=REQUEST", Data: []byte(ics)}},
		DKIM:        &DKIMConfig{Domain: "example.com", Selector: "s1", PrivateKeyPEM: pemStr},
	}
	if calMsg.Size() <= len(ics) {
		t.Fatalf("unexpected Message.Size() = %d", calMsg.Size())
	}
	if err := WriteMIMEMessage(&buf, calMsg); err != nil {
		t.Fatalf("WriteMIMEMessage calendar: %v", err)
	}
	calOut := buf.String()
	for _, want := range []string{
		`Content-Type: text/calendar; charset="UTF-8"; method=REQUEST`,
		"BEGIN:VCALENDAR",
		"method=REQUEST",
		`filename=invite.ics`,
		"DKIM-Signature:",
	} {
		if !strings.Contains(calOut, want) {
			t.Fatalf("calendar MIME missing %q", want)
		}
	}
}
