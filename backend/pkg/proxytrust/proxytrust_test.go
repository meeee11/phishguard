package proxytrust

import (
	"net/http"
	"testing"
)

func TestClientIPTrimsWhitespaceInXFF(t *testing.T) {
	tr, err := Parse("127.0.0.1, 10.0.0.0/8")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	h := make(http.Header)
	h.Set("X-Forwarded-For", "203.0.113.9, 10.0.0.5")
	if got := tr.ClientIP("127.0.0.1:43210", h); got != "203.0.113.9" {
		t.Fatalf("ClientIP with spaced XFF = %q, want 203.0.113.9", got)
	}
	// Multi-hop with untrusted spoofed leftmost + real external client + trusted edge proxy
	h.Set("X-Forwarded-For", "198.51.100.1,  203.0.113.42 , 10.1.2.3 ")
	if got := tr.ClientIP("127.0.0.1:50000", h); got != "203.0.113.42" {
		t.Fatalf("ClientIP multi-hop spaced XFF = %q, want 203.0.113.42", got)
	}
}
