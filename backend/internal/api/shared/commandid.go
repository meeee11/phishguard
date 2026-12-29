package shared

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"phishguard/internal/api/response"
	"phishguard/internal/logutil"
	"phishguard/pkg/apperr"
	"phishguard/pkg/msg"
)

const (
	commandMaxEntries = 512
	commandTTL        = 15 * time.Minute
	commandBodyCap    = 64 << 10
	commandIDMaxLen   = 128
)

type commandEntry struct {
	fingerprint, contentType, contentDisposition string
	status                                       int
	body                                         []byte
	overflowed, done                             bool
	expires                                      time.Time
}

var Commands = &commandRegistry{entries: map[string]commandEntry{}, now: time.Now}

type commandRegistry struct {
	mu      sync.Mutex
	entries map[string]commandEntry
	now     func() time.Time
}

func RunCommanded(w http.ResponseWriter, r *http.Request, scope string, exec func(http.ResponseWriter, *http.Request)) {
	runCommandedInternal(w, r, scope, func() (string, error) { return commandFingerprint(r) }, exec)
}

func RunCommandedFingerprint(w http.ResponseWriter, r *http.Request, scope string, fingerprintFn func() string, exec func(http.ResponseWriter, *http.Request)) {
	var fn func() (string, error)
	if fingerprintFn != nil {
		fn = func() (string, error) { return fingerprintFn(), nil }
	}
	runCommandedInternal(w, r, scope, fn, exec)
}

func runCommandedInternal(w http.ResponseWriter, r *http.Request, scope string, fingerprintFn func() (string, error), exec func(http.ResponseWriter, *http.Request)) {
	commandID := strings.TrimSpace(r.URL.Query().Get("command_id"))
	if commandID == "" {
		exec(w, r)
		return
	}
	if len(commandID) > commandIDMaxLen {
		response.WriteAppError(w, r, apperr.NewValidationKey(msg.M("error.command_id_invalid", nil)))
		return
	}
	fingerprint := ""
	if fingerprintFn != nil {
		var err error
		fingerprint, err = fingerprintFn()
		if err != nil {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				ae := apperr.NewValidationKey(msg.M("error.invalid_body", nil)).WithCause(err)
				ae.HTTP = http.StatusRequestEntityTooLarge
				response.WriteAppError(w, r, ae)
			} else {
				response.WriteAppError(w, r, apperr.NewValidationKey(msg.M("error.invalid_body", nil)).WithCause(err))
			}
			return
		}
	}
	key, reg := scope+"\x00"+commandID, Commands
	reg.mu.Lock()
	entry, ok := reg.entries[key]
	if ok && entry.done && reg.now().After(entry.expires) {
		delete(reg.entries, key)
		ok = false
	}
	if ok {
		reg.mu.Unlock()
		switch {
		case !entry.done:
			w.Header().Set("Retry-After", "5")
			response.WriteAppError(w, r, apperr.NewConflictKey(msg.M("error.command_in_progress", nil)))
		case entry.fingerprint != fingerprint:
			response.WriteAppError(w, r, apperr.NewConflictKey(msg.M("error.command_id_conflict", nil)))
		case entry.overflowed:
			w.Header().Set("X-Command-Status", "completed")
			response.WriteAppError(w, r, apperr.NewConflictKey(msg.M("error.command_replay_unavailable", nil)))
		default:
			w.Header().Set("Cache-Control", "no-store")
			if entry.contentType != "" {
				w.Header().Set("Content-Type", entry.contentType)
			}
			if entry.contentDisposition != "" {
				w.Header().Set("Content-Disposition", entry.contentDisposition)
			}
			w.WriteHeader(entry.status)
			_, _ = w.Write(entry.body)
		}
		return
	}
	reg.evictLocked()
	reg.entries[key] = commandEntry{fingerprint: fingerprint, expires: reg.now().Add(commandTTL)}
	reg.mu.Unlock()

	rec := &commandRecorder{ResponseWriter: w, status: http.StatusOK}
	completed := false
	defer func() {
		if !completed {
			reg.mu.Lock()
			delete(reg.entries, key)
			reg.mu.Unlock()
		}
	}()
	exec(rec, r)
	completed = true

	reg.mu.Lock()
	defer reg.mu.Unlock()
	if rec.wrote && rec.status >= http.StatusOK && rec.status < http.StatusMultipleChoices {
		e := commandEntry{
			fingerprint: fingerprint, status: rec.status, contentType: rec.contentType,
			contentDisposition: rec.contentDisposition,
			body:               rec.buf.Bytes(), expires: reg.now().Add(commandTTL), done: true,
		}
		if rec.overflowed || len(e.body) > commandBodyCap {
			e.body, e.contentType, e.contentDisposition, e.overflowed = nil, "", "", true
		}
		reg.entries[key] = e
	} else {
		delete(reg.entries, key)
	}
}

func commandFingerprint(r *http.Request) (string, error) {
	const maxFingerprintBody = 4 << 20
	h := sha256.New()
	_, _ = io.WriteString(h, r.Method+" "+r.URL.Path+"\x00")
	if r.URL != nil && r.URL.RawQuery != "" {
		q := r.URL.Query()
		q.Del("command_id")
		if encoded := q.Encode(); encoded != "" {
			_, _ = io.WriteString(h, encoded)
		}
	}
	_, _ = io.WriteString(h, "\x00")
	if r.Body != nil {
		origBody := r.Body
		body, err := io.ReadAll(io.LimitReader(origBody, maxFingerprintBody+1))
		if err != nil {
			_ = origBody.Close()
			return "", err
		} else if len(body) > maxFingerprintBody {
			_, _ = h.Write(body[:maxFingerprintBody])
			_, _ = io.WriteString(h, "\x00truncated")
			r.Body = struct {
				io.Reader
				io.Closer
			}{io.MultiReader(bytes.NewReader(body), origBody), origBody}
		} else {
			_, _ = h.Write(body)
			_ = origBody.Close()
			r.Body = io.NopCloser(bytes.NewReader(body))
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func MultipartFingerprint(r *http.Request) string {
	h := sha256.New()
	_, _ = io.WriteString(h, r.Method+" "+r.URL.Path)
	sortedKeys := func(n int, iter func(func(string))) []string {
		ks := make([]string, 0, n)
		iter(func(k string) { ks = append(ks, k) })
		sort.Strings(ks)
		return ks
	}
	for _, k := range sortedKeys(len(r.MultipartForm.Value), func(f func(string)) {
		for k := range r.MultipartForm.Value {
			f(k)
		}
	}) {
		_, _ = io.WriteString(h, "\x00"+k+"=")
		for _, v := range r.MultipartForm.Value[k] {
			_, _ = io.WriteString(h, v+"\x01")
		}
	}
	for _, k := range sortedKeys(len(r.MultipartForm.File), func(f func(string)) {
		for k := range r.MultipartForm.File {
			f(k)
		}
	}) {
		for _, fh := range r.MultipartForm.File[k] {
			_, _ = io.WriteString(h, "\x00file:"+k+":"+fh.Filename+":")
			if f, err := fh.Open(); err == nil {
				_, _ = io.Copy(h, f)
				f.Close()
			}
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

type commandRecorder struct {
	http.ResponseWriter
	status             int
	wrote, overflowed  bool
	contentType        string
	contentDisposition string
	buf                bytes.Buffer
}

func (c *commandRecorder) captureCT() {
	if ct := c.Header().Get("Content-Type"); ct != "" {
		c.contentType = ct
	}
	if cd := c.Header().Get("Content-Disposition"); cd != "" {
		c.contentDisposition = cd
	}
}

func (c *commandRecorder) WriteHeader(status int) {
	if !c.wrote {
		c.status, c.wrote = status, true
		c.captureCT()
	}
	c.ResponseWriter.WriteHeader(status)
}

func (c *commandRecorder) Write(b []byte) (int, error) {
	if !c.wrote {
		c.wrote = true
		c.captureCT()
	}
	if !c.overflowed {
		if c.buf.Len()+len(b) <= commandBodyCap {
			c.buf.Write(b)
		} else {
			c.overflowed = true
			c.buf.Reset()
		}
	}
	return c.ResponseWriter.Write(b)
}

func (c *commandRecorder) Flush() {
	if f, ok := c.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (c *commandRecorder) Unwrap() http.ResponseWriter { return c.ResponseWriter }

func (reg *commandRegistry) evictLocked() {
	now := reg.now()
	for k, e := range reg.entries {
		if e.done && now.After(e.expires) {
			delete(reg.entries, k)
		}
	}
	if len(reg.entries) < commandMaxEntries {
		return
	}
	type kv struct {
		k string
		e time.Time
	}
	all := make([]kv, 0, len(reg.entries))
	for k, e := range reg.entries {
		if !e.done {
			continue
		}
		all = append(all, kv{k, e.expires})
	}
	sort.Slice(all, func(i, j int) bool { return all[i].e.Before(all[j].e) })
	drop := len(reg.entries) - commandMaxEntries + 1
	for i := 0; i < drop && i < len(all); i++ {
		delete(reg.entries, all[i].k)
	}
	if drop > 0 && len(all) > 0 {
		logutil.Debugf("command registry evicted %d entries", min(drop, len(all)))
	}
}
