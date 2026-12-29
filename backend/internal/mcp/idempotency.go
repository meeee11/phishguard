package mcp

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sync"
	"time"
)

const (
	idemTTL            = 15 * time.Minute
	idemInFlightTTL    = 20 * time.Minute
	idemMaxItems       = 512
	idemMaxResultBytes = 128 << 10
)

type idemStatus int

const (
	idemProceed idemStatus = iota
	idemReplay
	idemConflict
	idemInFlight
	idemOverflowed
)

type idemEntry struct {
	fingerprint string
	result      callToolResult
	overflowed  bool
	at          time.Time
}

type inflightEntry struct {
	fingerprint string
	at          time.Time
}

type idemRegistry struct {
	mu       sync.Mutex
	entries  map[string]idemEntry
	inflight map[string]inflightEntry
}

func newIdemRegistry() *idemRegistry {
	return &idemRegistry{entries: map[string]idemEntry{}, inflight: map[string]inflightEntry{}}
}

func idemFingerprint(tool string, args Args) string {
	clone := make(map[string]any, len(args))
	for k, v := range args {
		if k != "command_id" {
			clone[k] = v
		}
	}
	raw, _ := json.Marshal(clone)
	sum := sha256.Sum256(append([]byte(tool+"\x00"), raw...))
	return hex.EncodeToString(sum[:])
}

func resultApproxBytes(res callToolResult) int {
	n := 0
	for _, c := range res.Content {
		n += len(c.Text)
	}
	return n
}

func (r *idemRegistry) begin(key, fp string) (callToolResult, idemStatus) {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := time.Now()
	if e, ok := r.entries[key]; ok {
		switch {
		case now.Sub(e.at) > idemTTL:
			delete(r.entries, key)
		case e.fingerprint != fp:
			return callToolResult{}, idemConflict
		case e.overflowed:
			return callToolResult{}, idemOverflowed
		default:
			return e.result, idemReplay
		}
	}
	if inf, ok := r.inflight[key]; ok {
		if now.Sub(inf.at) <= idemInFlightTTL {
			if inf.fingerprint != fp {
				return callToolResult{}, idemConflict
			}
			return callToolResult{}, idemInFlight
		}
		delete(r.inflight, key)
	}
	if len(r.inflight) >= idemMaxItems {
		for k, inf := range r.inflight {
			if now.Sub(inf.at) > idemInFlightTTL {
				delete(r.inflight, k)
			}
		}
	}
	r.inflight[key] = inflightEntry{fingerprint: fp, at: now}
	return callToolResult{}, idemProceed
}

func (r *idemRegistry) finish(key, fp string, result callToolResult) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.inflight, key)
	if result.IsError {
		return
	}
	if len(r.entries) >= idemMaxItems {
		var oldestKey string
		var oldest time.Time
		for k, e := range r.entries {
			if oldestKey == "" || e.at.Before(oldest) {
				oldestKey, oldest = k, e.at
			}
		}
		delete(r.entries, oldestKey)
	}
	if resultApproxBytes(result) > idemMaxResultBytes {
		r.entries[key] = idemEntry{fingerprint: fp, overflowed: true, at: time.Now()}
		return
	}
	r.entries[key] = idemEntry{fingerprint: fp, result: result, at: time.Now()}
}

func (r *idemRegistry) abort(key string) { r.mu.Lock(); delete(r.inflight, key); r.mu.Unlock() }
