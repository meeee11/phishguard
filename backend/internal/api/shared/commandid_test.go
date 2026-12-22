package shared

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, errors.New("broken pipe") }
func (failingReader) Close() error             { return nil }

// R3-22: RunCommanded must not cache 4xx errors, must not evict in-flight locks at capacity,
// must distinguish >64 KiB replay from parameter mismatch, and must reject body-read errors.
func TestRunCommandedRound3Invariants(t *testing.T) {
	orig := Commands
	Commands = &commandRegistry{entries: map[string]commandEntry{}, now: time.Now}
	defer func() { Commands = orig }()

	// 1. 4xx error is NOT cached so retries succeed after precondition fix.
	calls := 0
	doReq := func(cmdID, body string, status int, respBody string, cd string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/test?command_id="+cmdID, strings.NewReader(body))
		rec := httptest.NewRecorder()
		RunCommanded(rec, req, "test.scope", func(w http.ResponseWriter, r *http.Request) {
			calls++
			w.Header().Set("Content-Type", "application/json")
			if cd != "" {
				w.Header().Set("Content-Disposition", cd)
			}
			w.WriteHeader(status)
			_, _ = w.Write([]byte(respBody))
		})
		return rec
	}

	r1 := doReq("retry-4xx", `{"x":1}`, http.StatusNotFound, `{"error":"missing"}`, "")
	if r1.Code != http.StatusNotFound {
		t.Fatalf("first call status = %d, want 404", r1.Code)
	}
	r2 := doReq("retry-4xx", `{"x":1}`, http.StatusOK, `{"ok":true}`, `attachment; filename="a.csv"`)
	if r2.Code != http.StatusOK || calls != 2 {
		t.Fatalf("second call after 404 status=%d calls=%d, want 200 and 2", r2.Code, calls)
	}
	// Replay of 2xx preserves Content-Disposition and does not re-execute.
	r3 := doReq("retry-4xx", `{"x":1}`, http.StatusOK, `{"ok":false}`, "")
	if r3.Code != http.StatusOK || calls != 2 || r3.Header().Get("Content-Disposition") != `attachment; filename="a.csv"` {
		t.Fatalf("2xx replay failed: status=%d calls=%d cd=%q", r3.Code, calls, r3.Header().Get("Content-Disposition"))
	}

	// 2. Overflowed (>64 KiB) replay with matching fingerprint sets X-Command-Status: completed.
	big := string(bytes.Repeat([]byte("A"), commandBodyCap+128))
	rb1 := doReq("big-1", `{"b":1}`, http.StatusOK, big, "")
	if rb1.Code != http.StatusOK {
		t.Fatalf("big first status = %d", rb1.Code)
	}
	rb2 := doReq("big-1", `{"b":1}`, http.StatusOK, big, "")
	if rb2.Code != http.StatusConflict || rb2.Header().Get("X-Command-Status") != "completed" {
		t.Fatalf("big replay status=%d header=%q", rb2.Code, rb2.Header().Get("X-Command-Status"))
	}

	// 3. Body read error aborts before invoking exec.
	execRan := false
	errReq := httptest.NewRequest(http.MethodPost, "/api/test?command_id=err-body", io.NopCloser(failingReader{}))
	errRec := httptest.NewRecorder()
	RunCommanded(errRec, errReq, "test.scope", func(w http.ResponseWriter, r *http.Request) { execRan = true })
	if execRan || errRec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("body read error execRan=%v status=%d", execRan, errRec.Code)
	}

	// 4. In-flight entry is never evicted when capacity is reached.
	Commands.mu.Lock()
	now := Commands.now()
	Commands.entries["test.scope\x00inflight"] = commandEntry{fingerprint: "fp", done: false, expires: now.Add(-time.Hour)}
	for i := 0; i < commandMaxEntries+5; i++ {
		Commands.entries["test.scope\x00done-"+string(rune('a'+i%26))+time.Duration(i).String()] = commandEntry{
			fingerprint: "fp", done: true, expires: now.Add(time.Minute),
		}
	}
	Commands.evictLocked()
	_, stillPresent := Commands.entries["test.scope\x00inflight"]
	Commands.mu.Unlock()
	if !stillPresent {
		t.Fatal("evictLocked evicted an in-flight command entry")
	}
}
