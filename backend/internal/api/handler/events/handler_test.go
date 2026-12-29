package events

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	eventssvc "phishguard/internal/service/events"
)

type syncStreamRecorder struct {
	mu      sync.Mutex
	header  http.Header
	code    int
	buf     bytes.Buffer
	flushes int
}

func newSyncStreamRecorder() *syncStreamRecorder {
	return &syncStreamRecorder{header: make(http.Header)}
}

func (r *syncStreamRecorder) Header() http.Header { return r.header }
func (r *syncStreamRecorder) WriteHeader(code int) {
	r.mu.Lock()
	if r.code == 0 {
		r.code = code
	}
	r.mu.Unlock()
}
func (r *syncStreamRecorder) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.code == 0 {
		r.code = http.StatusOK
	}
	return r.buf.Write(p)
}
func (r *syncStreamRecorder) Flush() {
	r.mu.Lock()
	r.flushes++
	r.mu.Unlock()
}
func (r *syncStreamRecorder) snapshot() (string, int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.buf.String(), r.flushes
}

func TestHandleStreamCoalescesActivityAndFlushesLifecycleImmediately(t *testing.T) {
	broker := eventssvc.New()
	defer broker.Close()
	h := New(broker)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req := httptest.NewRequest(http.MethodGet, "/api/events/stream?topics=dashboard", nil).WithContext(ctx)
	rec := newSyncStreamRecorder()

	done := make(chan struct{})
	go func() {
		defer close(done)
		h.HandleStream(rec, req)
	}()

	// Wait for stream registration & initial ": connected" frame.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		body, _ := rec.snapshot()
		if strings.Contains(body, ": connected") {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}

	// Publish 30 rapid activity events -> should coalesce into 1 single SSE frame + 1 flush after 200ms.
	for i := 0; i < 30; i++ {
		broker.Publish(eventssvc.Event{
			Topic:      eventssvc.TopicDashboard,
			Type:       eventssvc.TypeCampaignActivity,
			CampaignID: "cmp-burst",
		})
	}
	time.Sleep(320 * time.Millisecond)
	body1, flushes1 := rec.snapshot()
	if cnt := strings.Count(body1, `"type":"campaign.activity"`); cnt != 1 {
		t.Fatalf("expected 30 burst activity events to coalesce to 1 frame, got %d (flushes=%d)\n%s", cnt, flushes1, body1)
	}

	// Lifecycle status event must flush immediately (<100ms, well below 200ms coalesce window).
	start := time.Now()
	broker.Publish(eventssvc.Event{
		Topic:      eventssvc.TopicDashboard,
		Type:       eventssvc.TypeCampaignStatus,
		CampaignID: "cmp-burst",
	})
	seenStatus := false
	for time.Since(start) < 120*time.Millisecond {
		body, _ := rec.snapshot()
		if strings.Contains(body, `"type":"campaign.status"`) {
			seenStatus = true
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !seenStatus {
		t.Fatalf("expected lifecycle campaign.status event to flush immediately")
	}

	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatalf("HandleStream did not exit after context cancel")
	}
}
