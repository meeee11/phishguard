package events

import (
	"encoding/json"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"fishtool/internal/logutil"
)

const (
	TopicDashboard     = "dashboard"
	TopicNotifications = "notifications"
	TopicBeacon        = "beacon"
	TopicExeTools      = "exetools"
	TopicAudit         = "audit"
	TopicSecurity      = "security"

	TypeCampaignStatus   = "campaign.status"
	TypeCampaignActivity = "campaign.activity"
	TypeCampaignProgress = "campaign.progress"
	TypeCampaignCanary   = "campaign.canary"
	TypeSiteVisit        = "site.visit"
	TypeSiteStatus       = "site.status"
	TypeNotificationNew  = "notification.new"
	TypeBeaconListener   = "beacon.listener"
	TypeBeaconCheckin    = "beacon.checkin"
	TypeBeaconPayload    = "beacon.payload"
	TypeExeToolsBuild    = "exetools.build"
	TypeAuditNew         = "audit.new"
	TypeDropNew          = "drop.new"
	TypeSecurityGuard    = "security.guard"

	subscriberBuffer = 512
	replayRingSize   = 512
)

func CampaignTopic(id string) string { return "campaign:" + id }
func SiteTopic(id string) string     { return "site:" + id }

type Event struct {
	Topic      string
	Type       string
	CampaignID string
	SiteID     string
	At         time.Time
	Seq        uint64
	Epoch      string
	sseFrame   []byte
}

func (e Event) SSEFrame() []byte {
	if len(e.sseFrame) > 0 {
		return e.sseFrame
	}
	return formatSSEFrame(e)
}

func formatSSEBodyPrefix(e Event) []byte {
	buf := make([]byte, 0, 128+len(e.Topic)+len(e.Type)+len(e.CampaignID)+len(e.SiteID))
	buf = append(buf, "\ndata: {\"topic\":"...)
	buf = appendJSONString(buf, e.Topic)
	buf = append(buf, ",\"type\":"...)
	buf = appendJSONString(buf, e.Type)
	buf = append(buf, ",\"campaign_id\":"...)
	buf = appendJSONString(buf, e.CampaignID)
	buf = append(buf, ",\"site_id\":"...)
	buf = appendJSONString(buf, e.SiteID)
	buf = append(buf, ",\"at\":\""...)
	buf = e.At.UTC().AppendFormat(buf, time.RFC3339)
	return append(buf, "\",\"seq\":"...)
}

func assembleSSEFrame(epoch string, seq uint64, bodyPrefix []byte) []byte {
	buf := make([]byte, 0, len(bodyPrefix)+len(epoch)+48)
	buf = append(buf, "id: "...)
	if epoch != "" {
		buf = append(buf, epoch...)
		buf = append(buf, ':')
	}
	buf = strconv.AppendUint(buf, seq, 10)
	buf = append(buf, bodyPrefix...)
	buf = strconv.AppendUint(buf, seq, 10)
	return append(buf, "}\n\n"...)
}

func formatSSEFrame(e Event) []byte {
	return assembleSSEFrame(e.Epoch, e.Seq, formatSSEBodyPrefix(e))
}

func appendJSONString(buf []byte, s string) []byte {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < 0x20 || c >= 0x80 || c == '"' || c == '\\' || c == '<' || c == '>' || c == '&' {
			quoted, err := json.Marshal(s)
			if err != nil {
				return append(buf, "\"\""...)
			}
			return append(buf, quoted...)
		}
	}
	buf = append(buf, '"')
	buf = append(buf, s...)
	return append(buf, '"')
}

type subscription struct {
	topics map[string]struct{}
	ch     chan Event
}

type Broker struct {
	mu              sync.Mutex
	subs            map[*subscription]struct{}
	byTopic         map[string][]*subscription
	subCount        atomic.Int64
	dropped         atomic.Int64
	lastDropLogNano atomic.Int64
	hooks           []func(Event)
	ring            [replayRingSize]Event
	ringHead        int
	ringCount       int
	seq             uint64
	epoch           string
	closed          bool
}

func New() *Broker {
	return &Broker{
		subs:    make(map[*subscription]struct{}),
		byTopic: make(map[string][]*subscription),
		epoch:   strconv.FormatInt(time.Now().UnixNano(), 36),
	}
}

func (b *Broker) AddPublishHook(fn func(Event)) {
	if b == nil || fn == nil {
		return
	}
	b.mu.Lock()
	next := make([]func(Event), len(b.hooks)+1)
	copy(next, b.hooks)
	next[len(b.hooks)] = fn
	b.hooks = next
	b.mu.Unlock()
}

func (b *Broker) ActiveSubscribers() int {
	if b == nil {
		return 0
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.subs)
}

func (b *Broker) SubscribeAfterID(topics []string, lastID string) (<-chan Event, func()) {
	s := strings.TrimSpace(lastID)
	if s == "" {
		return b.SubscribeLive(topics...)
	}
	ep, seqStr, hasEpoch := strings.Cut(s, ":")
	if !hasEpoch {
		return b.SubscribeLive(topics...)
	}
	if b != nil && ep != b.epoch {
		// Server restarted since client's last event: replay all buffered events in the new epoch.
		return b.subscribe(topics, 0, true)
	}
	if after, err := strconv.ParseUint(seqStr, 10, 64); err == nil {
		return b.subscribe(topics, after, true)
	}
	return b.SubscribeLive(topics...)
}

func (b *Broker) SubscribeLive(topics ...string) (<-chan Event, func()) {
	return b.subscribe(topics, 0, false)
}

func (b *Broker) subscribe(topics []string, after uint64, replay bool) (<-chan Event, func()) {
	if b == nil {
		ch := make(chan Event)
		close(ch)
		return ch, func() {}
	}
	b.mu.Lock()
	defer b.mu.Unlock()

	sub := &subscription{
		topics: make(map[string]struct{}, len(topics)),
		ch:     make(chan Event, subscriberBuffer),
	}
	for _, t := range topics {
		sub.topics[t] = struct{}{}
	}
	if b.closed {
		close(sub.ch)
		return sub.ch, func() {}
	}
	if replay {
		for i := 0; i < b.ringCount; i++ {
			ev := b.ring[(b.ringHead+i)%replayRingSize]
			if _, ok := sub.topics[ev.Topic]; !ok || ev.Seq <= after {
				continue
			}
			select {
			case sub.ch <- ev:
			default:
			}
		}
	}
	b.subs[sub] = struct{}{}
	b.subCount.Store(int64(len(b.subs)))
	for t := range sub.topics {
		b.byTopic[t] = append(b.byTopic[t], sub)
	}

	var once sync.Once
	return sub.ch, func() {
		once.Do(func() {
			b.mu.Lock()
			defer b.mu.Unlock()
			if _, ok := b.subs[sub]; !ok {
				return
			}
			delete(b.subs, sub)
			b.subCount.Store(int64(len(b.subs)))
			for t := range sub.topics {
				list := b.byTopic[t]
				for i, item := range list {
					if item == sub {
						last := len(list) - 1
						list[i], list[last] = list[last], nil
						list = list[:last]
						break
					}
				}
				if len(list) == 0 {
					delete(b.byTopic, t)
				} else {
					b.byTopic[t] = list
				}
			}
			close(sub.ch)
		})
	}
}

func (b *Broker) Publish(e Event) {
	if b == nil {
		return
	}
	if e.At.IsZero() {
		e.At = time.Now()
	}
	var bodyPrefix []byte
	if b.subCount.Load() > 0 {
		bodyPrefix = formatSSEBodyPrefix(e)
	}
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return
	}
	b.seq++
	e.Seq = b.seq
	e.Epoch = b.epoch
	subs := b.byTopic[e.Topic]
	if len(subs) > 0 {
		if bodyPrefix == nil {
			bodyPrefix = formatSSEBodyPrefix(e)
		}
		e.sseFrame = assembleSSEFrame(e.Epoch, e.Seq, bodyPrefix)
	}
	if b.ringCount < replayRingSize {
		b.ring[(b.ringHead+b.ringCount)%replayRingSize] = e
		b.ringCount++
	} else {
		b.ring[b.ringHead] = e
		b.ringHead = (b.ringHead + 1) % replayRingSize
	}
	var droppedNow int64
	for _, sub := range subs {
		select {
		case sub.ch <- e:
		default:
			droppedNow++
		}
	}
	hooks := b.hooks
	b.mu.Unlock()

	if droppedNow > 0 {
		totalDropped := b.dropped.Add(droppedNow)
		nowNano := time.Now().UnixNano()
		prev := b.lastDropLogNano.Load()
		if nowNano-prev >= int64(30*time.Second) && b.lastDropLogNano.CompareAndSwap(prev, nowNano) {
			logutil.Warnf("events: dropped %d event(s) for slow SSE subscriber(s) on topic=%s (total_dropped=%d)", droppedNow, e.Topic, totalDropped)
		}
	}

	for _, fn := range hooks {
		func(cb func(Event)) {
			defer func() {
				if rec := recover(); rec != nil {
					logutil.Errorf("events: publish hook panic recovered: %v", rec)
				}
			}()
			cb(e)
		}(fn)
	}
}

func (b *Broker) Close() {
	if b == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return
	}
	b.closed = true
	for sub := range b.subs {
		close(sub.ch)
	}
	b.subs = make(map[*subscription]struct{})
	b.byTopic = make(map[string][]*subscription)
}
