package events

import (
	"cmp"
	"context"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"phishguard/internal/api/handler/auth"
	"phishguard/internal/api/response"
	"phishguard/internal/api/shared"
	"phishguard/internal/secret"
	eventssvc "phishguard/internal/service/events"
	"phishguard/pkg/apperr"
)

const (
	sseWriteTimeout  = 10 * time.Second
	sseCoalesceDelay = 200 * time.Millisecond
)

type coalesceKey struct {
	topic  string
	evType string
}

func isCoalesceableSSEType(evType string) bool {
	switch evType {
	case eventssvc.TypeCampaignActivity, eventssvc.TypeCampaignProgress, eventssvc.TypeSiteVisit:
		return true
	default:
		return false
	}
}

var (
	topicPattern      = regexp.MustCompile(`^(dashboard|notifications|beacon|exetools|audit|security|campaign:[\w-]+|site:[\w-]+)$`)
	sseConnectedFrame = []byte(": connected\n\n")
	ssePingFrame      = []byte(": ping\n\n")
)

type streamHandle struct {
	userID    string
	tokenHash string
	cancel    context.CancelFunc
}

type Handler struct {
	broker        *eventssvc.Broker
	maxStreams    int64
	activeStreams atomic.Int64
	mu            sync.Mutex
	streams       map[*streamHandle]struct{}
	verifySession func(ctx context.Context, rawToken string) bool
}

func New(b *eventssvc.Broker) *Handler {
	return &Handler{broker: b, maxStreams: 64, streams: map[*streamHandle]struct{}{}}
}

func (h *Handler) SetSessionVerifier(fn func(ctx context.Context, rawToken string) bool) {
	if h != nil {
		h.verifySession = fn
	}
}

func (h *Handler) RevokeStreams(userID, rawToken string) {
	if h == nil {
		return
	}
	tokHash := ""
	if rawToken != "" {
		tokHash = secret.SHA256Hex(rawToken)
	}
	h.mu.Lock()
	var cancels []context.CancelFunc
	for sh := range h.streams {
		if (userID != "" && sh.userID == userID) || (tokHash != "" && sh.tokenHash == tokHash) {
			cancels = append(cancels, sh.cancel)
		}
	}
	h.mu.Unlock()
	for _, fn := range cancels {
		fn()
	}
}

func (h *Handler) HandleStream(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		response.WriteAppError(w, r, apperr.NewInternal("streaming not supported", nil))
		return
	}
	limit := cmp.Or(h.maxStreams, int64(64))
	for {
		if cur := h.activeStreams.Load(); cur >= limit {
			response.WriteAppError(w, r, apperr.NewServiceUnavailable("too many active event streams"))
			return
		} else if h.activeStreams.CompareAndSwap(cur, cur+1) {
			break
		}
	}
	defer h.activeStreams.Add(-1)

	var streamCtx context.Context
	var cancelStream context.CancelFunc
	if exp, ok := shared.SessionExpiryFromContext(r.Context()); ok {
		streamCtx, cancelStream = context.WithDeadline(r.Context(), exp)
	} else {
		streamCtx, cancelStream = context.WithCancel(r.Context())
	}
	defer cancelStream()
	var uid, rawTok, tokHash string
	if actor, ok := shared.ActorFromContext(r.Context()); ok {
		uid = actor.ID
	}
	if tok, ok := auth.SessionToken(r); ok && tok != "" {
		rawTok = tok
		tokHash = secret.SHA256Hex(tok)
	}
	handle := &streamHandle{userID: uid, tokenHash: tokHash, cancel: cancelStream}
	h.mu.Lock()
	h.streams[handle] = struct{}{}
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		delete(h.streams, handle)
		h.mu.Unlock()
	}()
	// Re-check session activity AFTER registering in h.streams so any concurrent
	// Logout/ChangePassword either saw handle in h.streams or already revoked the DB session.
	if h.verifySession != nil && rawTok != "" && !h.verifySession(streamCtx, rawTok) {
		response.WriteAppError(w, r, apperr.New(apperr.ErrUnauthorized, "session revoked"))
		return
	}

	topics := make([]string, 0, 10)
	for _, part := range strings.Split(r.URL.Query().Get("topics"), ",") {
		if t := strings.TrimSpace(part); topicPattern.MatchString(t) && !slices.Contains(topics, t) {
			if topics = append(topics, t); len(topics) >= 10 {
				break
			}
		}
	}
	if len(topics) == 0 {
		topics = []string{eventssvc.TopicDashboard}
	}
	ch, unsub := h.broker.SubscribeAfterID(topics, r.Header.Get("Last-Event-ID"))
	defer unsub()
	for k, v := range map[string]string{"Content-Type": "text/event-stream", "Cache-Control": "no-cache", "Connection": "keep-alive", "X-Accel-Buffering": "no"} {
		w.Header().Set(k, v)
	}
	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Time{})
	w.WriteHeader(http.StatusOK)
	send := func(b []byte) bool {
		_ = rc.SetWriteDeadline(time.Now().Add(sseWriteTimeout))
		if _, err := w.Write(b); err != nil {
			return false
		}
		flusher.Flush()
		_ = rc.SetWriteDeadline(time.Time{})
		return true
	}
	if !send(sseConnectedFrame) {
		return
	}
	hb := time.NewTicker(25 * time.Second)
	defer hb.Stop()

	pending := make(map[coalesceKey]eventssvc.Event, 8)
	pendingOrder := make([]coalesceKey, 0, 8)
	var batchBuf []byte
	flushTimer := time.NewTimer(sseCoalesceDelay)
	if !flushTimer.Stop() {
		select {
		case <-flushTimer.C:
		default:
		}
	}
	defer flushTimer.Stop()
	var flushC <-chan time.Time

	flushPending := func(extra *eventssvc.Event) bool {
		if len(pendingOrder) == 0 && extra == nil {
			return true
		}
		batchBuf = batchBuf[:0]
		for _, k := range pendingOrder {
			if ev, ok := pending[k]; ok {
				batchBuf = append(batchBuf, ev.SSEFrame()...)
			}
			delete(pending, k)
		}
		pendingOrder = pendingOrder[:0]
		if extra != nil {
			batchBuf = append(batchBuf, extra.SSEFrame()...)
		}
		if flushC != nil {
			if !flushTimer.Stop() {
				select {
				case <-flushTimer.C:
				default:
				}
			}
			flushC = nil
		}
		return send(batchBuf)
	}

	for {
		select {
		case <-streamCtx.Done():
			return
		case ev, ok := <-ch:
			if !ok {
				return
			}
			if isCoalesceableSSEType(ev.Type) {
				k := coalesceKey{topic: ev.Topic, evType: ev.Type}
				if _, exists := pending[k]; !exists {
					pendingOrder = append(pendingOrder, k)
				}
				pending[k] = ev
				if flushC == nil {
					flushTimer.Reset(sseCoalesceDelay)
					flushC = flushTimer.C
				}
				continue
			}
			if !flushPending(&ev) {
				return
			}
		case <-flushC:
			flushC = nil
			if !flushPending(nil) {
				return
			}
		case <-hb.C:
			if !send(ssePingFrame) {
				return
			}
		}
	}
}
