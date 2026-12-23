package events

import (
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestBrokerPubSubReplayAndSSEFrame(t *testing.T) {
	b := New()
	defer b.Close()

	var hookHits atomic.Int32
	b.AddPublishHook(func(Event) { hookHits.Add(1) })

	ch, unsub := b.SubscribeLive(TopicDashboard, CampaignTopic("c1"))
	if b.ActiveSubscribers() != 1 {
		t.Fatalf("ActiveSubscribers = %d, want 1", b.ActiveSubscribers())
	}

	b.Publish(Event{Topic: TopicDashboard, Type: TypeSiteVisit, SiteID: "s1"})
	b.Publish(Event{Topic: CampaignTopic("c1"), Type: TypeCampaignProgress, CampaignID: "c1"})
	b.Publish(Event{Topic: CampaignTopic("other"), Type: TypeCampaignProgress, CampaignID: "other"})

	var firstID string
	for i, wantType := range []string{TypeSiteVisit, TypeCampaignProgress} {
		select {
		case ev := <-ch:
			if ev.Type != wantType || ev.At.IsZero() || ev.Seq == 0 {
				t.Fatalf("event %d mismatch: %+v", i, ev)
			}
			if i == 0 {
				firstID = ev.Epoch + ":" + strconv.FormatUint(ev.Seq, 10)
				frame := string(ev.SSEFrame())
				if !strings.HasPrefix(frame, "id: ") || !strings.Contains(frame, `"type":"site.visit"`) || !strings.HasSuffix(frame, "\n\n") {
					t.Fatalf("unexpected SSEFrame: %q", frame)
				}
			}
		case <-time.After(time.Second):
			t.Fatalf("timed out on event %d", i)
		}
	}
	if hookHits.Load() != 3 {
		t.Fatalf("hookHits = %d, want 3", hookHits.Load())
	}

	// Replay ring delivers events with Seq > firstSeq for subscribed topics only.
	repCh, repUnsub := b.SubscribeAfterID([]string{CampaignTopic("c1")}, firstID)
	defer repUnsub()
	select {
	case ev := <-repCh:
		if ev.Type != TypeCampaignProgress || ev.CampaignID != "c1" {
			t.Fatalf("unexpected replayed event: %+v", ev)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for replayed event")
	}

	// Escaping special JSON chars in SSEFrame.
	esc := string((Event{Topic: "t", Type: `a"<b>`, Seq: 9, At: time.Unix(0, 0)}).SSEFrame())
	if !strings.Contains(esc, `\u003cb\u003e`) {
		t.Fatalf("SSEFrame did not escape HTML/JSON: %q", esc)
	}

	unsub()
	unsub() // idempotent
	if _, ok := <-ch; ok {
		t.Fatal("channel not closed after unsubscribe")
	}
	b.Close()
	b.Close() // idempotent
	if _, ok := <-repCh; ok {
		t.Fatal("channel not closed after Close")
	}
}
