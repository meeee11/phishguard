package mailer

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"net"
	"strings"
	"sync/atomic"
	"testing"
)

func TestSMTPDataPrecheckAbortAndRCPTClassification(t *testing.T) {
	// 1. DKIM signing error must happen BEFORE client.Data() so DATA is never opened (and returns PreDataError).
	var dataSeen atomic.Bool
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				r := bufio.NewReader(conn)
				write := func(s string) { _, _ = conn.Write([]byte(s + "\r\n")) }
				write("220 test.local ESMTP")
				for {
					line, err := r.ReadString('\n')
					if err != nil {
						return
					}
					upper := strings.ToUpper(strings.TrimSpace(line))
					switch {
					case strings.HasPrefix(upper, "EHLO"), strings.HasPrefix(upper, "HELO"):
						write("250-test.local")
						write("250 OK")
					case strings.HasPrefix(upper, "MAIL FROM"):
						write("250 OK")
					case strings.HasPrefix(upper, "RCPT TO"):
						if strings.Contains(line, "temp450") {
							write("450 4.2.1 Mailbox busy")
						} else if strings.Contains(line, "bad550") {
							write("550 5.1.1 User unknown")
						} else {
							write("250 OK")
						}
					case upper == "DATA":
						dataSeen.Store(true)
						write("354 End data with <CR><LF>.<CR><LF>")
						for {
							l, err := r.ReadString('\n')
							if err != nil || l == ".\r\n" || l == ".\n" {
								break
							}
						}
						write("250 OK")
					case upper == "RSET":
						write("250 OK")
					case upper == "QUIT":
						write("221 Bye")
						return
					default:
						write("250 OK")
					}
				}
			}(c)
		}
	}()

	host, portStr, _ := net.SplitHostPort(ln.Addr().String())
	var port int
	for _, ch := range portStr {
		port = port*10 + int(ch-'0')
	}

	// Bad DKIM config -> PreDataError and DATA must NEVER be sent.
	err = SendSMTPContext(context.Background(), host, port, "", "", "none", "test.local", "sender@example.com", []string{"ok@example.com"}, Message{
		From: "sender@example.com", To: "ok@example.com", Subject: "hi", TextBody: "hello",
		DKIM: &DKIMConfig{Domain: "invalid", Selector: "s1", PrivateKeyPEM: "not-a-key"},
	})
	var pre *PreDataError
	if err == nil || !errors.As(err, &pre) {
		t.Fatalf("expected PreDataError on DKIM failure, got %v", err)
	}
	if dataSeen.Load() {
		t.Fatal("SMTP DATA was initiated despite DKIM preparation error")
	}

	// Transient 450 on RCPT TO -> PreDataError (NOT RecipientError).
	err = SendSMTPContext(context.Background(), host, port, "", "", "none", "test.local", "sender@example.com", []string{"temp450-551@example.com"}, Message{
		From: "sender@example.com", To: "temp450-551@example.com", Subject: "hi", TextBody: "hello",
	})
	var rcpt *RecipientError
	if err == nil || errors.As(err, &rcpt) || !errors.As(err, &pre) {
		t.Fatalf("expected PreDataError (not RecipientError) on 450 RCPT, got %v", err)
	}

	// Permanent 550 on RCPT TO -> RecipientError with Code=550 and ServerMsg separated from email.
	err = SendSMTPContext(context.Background(), host, port, "", "", "none", "test.local", "sender@example.com", []string{"policy-bad550@example.com"}, Message{
		From: "sender@example.com", To: "policy-bad550@example.com", Subject: "hi", TextBody: "hello",
	})
	if err == nil || !errors.As(err, &rcpt) {
		t.Fatalf("expected RecipientError on 550 RCPT, got %v", err)
	}
	if rcpt.Code != 550 || strings.Contains(rcpt.ServerMsg, "policy-bad550") || !strings.Contains(rcpt.ServerMsg, "User unknown") {
		t.Fatalf("unexpected RecipientError fields: code=%d msg=%q", rcpt.Code, rcpt.ServerMsg)
	}
}

func TestSinglePartMIMESkipsAlternativeWrapper(t *testing.T) {
	var buf bytes.Buffer
	if err := writeMIMEMessage(&buf, Message{
		From: "a@example.com", To: "b@example.com", Subject: "Only HTML", HTMLBody: "<p>Hello</p>",
	}); err != nil {
		t.Fatal(err)
	}
	raw := buf.String()
	hdrs := strings.Split(raw, "\r\n\r\n")[0]
	if strings.Contains(hdrs, "multipart/alternative") || !strings.Contains(hdrs, `Content-Type: text/html; charset="UTF-8"`) {
		t.Fatalf("expected single-part text/html headers, got:\n%s", hdrs)
	}
}

func TestReplaceVarsWhitespaceAndDotless(t *testing.T) {
	got := ReplaceVars("{{ .ClickURL }} {{ClickURL}} {{.Missing}}", map[string]string{"ClickURL": "https://x.test"})
	if got != "https://x.test https://x.test {{.Missing}}" {
		t.Fatalf("ReplaceVars = %q", got)
	}
}
