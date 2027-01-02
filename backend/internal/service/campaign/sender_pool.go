package campaign

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"phishguard/internal/doctime"
	domainsmtp "phishguard/internal/domain/smtp"
	"phishguard/internal/logutil"
	"phishguard/internal/store"
	"phishguard/internal/util"
)

var (
	ErrNoHealthySender         = errors.New("no healthy sender available in the pool")
	ErrRoutedSenderUnavailable = errors.New("routed sender is unavailable")
)

const (
	breakerThreshold     = 3
	breakerCooldown      = 5 * time.Minute
	senderReasonRoute    = "route"
	senderReasonStrategy = "strategy"
)

type breakerEntry struct {
	consecutive int64
	blockedTill time.Time
	sentToday   int
	sentHour    int
	inFlight    int
	sentDay     string
	sentHourKey string
}

type SenderHealth struct {
	mu       sync.Mutex
	entries  map[string]*breakerEntry
	rr       map[string]int
	swrr     map[string]map[string]int
	lastSent map[string]time.Time
}

func NewSenderHealth() *SenderHealth {
	return &SenderHealth{
		entries:  map[string]*breakerEntry{},
		rr:       map[string]int{},
		swrr:     map[string]map[string]int{},
		lastSent: map[string]time.Time{},
	}
}

type slotLease struct {
	health    *SenderHealth
	accountID string
	prev      time.Time
	stamp     time.Time
}

// Release rolls back an unused slot stamp (e.g. when a queued target was already claimed or removed)
// so the account does not wait a phantom interval on the next send.
func (l slotLease) Release() {
	if l.health == nil || l.accountID == "" || l.stamp.IsZero() {
		return
	}
	l.health.mu.Lock()
	if cur, ok := l.health.lastSent[l.accountID]; ok && cur.Equal(l.stamp) {
		if l.prev.IsZero() {
			delete(l.health.lastSent, l.accountID)
		} else {
			l.health.lastSent[l.accountID] = l.prev
		}
	}
	l.health.mu.Unlock()
}

func (h *SenderHealth) acquireSlotLeaseWithTick(ctx context.Context, accountID string, interval time.Duration, onTick func() error) (slotLease, error) {
	if h == nil || interval <= 0 || accountID == "" {
		return slotLease{}, nil
	}
	const maxSleepChunk = 2 * time.Second
	for {
		h.mu.Lock()
		prev := h.lastSent[accountID]
		wait := time.Until(prev.Add(interval))
		if wait <= 0 {
			stamp := time.Now()
			h.lastSent[accountID] = stamp
			h.mu.Unlock()
			return slotLease{health: h, accountID: accountID, prev: prev, stamp: stamp}, nil
		}
		h.mu.Unlock()
		chunk := wait
		if chunk > maxSleepChunk {
			chunk = maxSleepChunk
		}
		if err := sleepCtx(ctx, chunk); err != nil {
			return slotLease{}, err
		}
		if onTick != nil {
			if err := onTick(); err != nil {
				return slotLease{}, err
			}
		}
	}
}

const senderHealthMaxKeys = 2048

func (h *SenderHealth) ForgetAccount(accountID string) {
	if h == nil || accountID == "" {
		return
	}
	h.mu.Lock()
	delete(h.entries, accountID)
	delete(h.lastSent, accountID)
	for _, m := range h.swrr {
		delete(m, accountID)
	}
	h.mu.Unlock()
}

func (h *SenderHealth) ForgetCampaign(campaignID string) {
	if h == nil || campaignID == "" {
		return
	}
	prefix := campaignID + ":"
	h.mu.Lock()
	for k := range h.rr {
		if strings.HasPrefix(k, prefix) {
			delete(h.rr, k)
		}
	}
	for k := range h.swrr {
		if strings.HasPrefix(k, prefix) {
			delete(h.swrr, k)
		}
	}
	h.mu.Unlock()
}

func (h *SenderHealth) entryForWindow(accountID, day, hourKey string) *breakerEntry {
	e := h.entries[accountID]
	if e == nil {
		if len(h.entries) >= senderHealthMaxKeys {
			now := time.Now()
			for k, ent := range h.entries {
				if ent.inFlight == 0 && (ent.blockedTill.IsZero() || now.After(ent.blockedTill)) && (day == "" || ent.sentDay != day) {
					delete(h.entries, k)
				}
			}
		}
		e = &breakerEntry{}
		h.entries[accountID] = e
	}
	if day != "" && e.sentDay != day {
		e.sentDay, e.sentToday = day, 0
	}
	if hourKey != "" && e.sentHourKey != hourKey {
		e.sentHourKey, e.sentHour = hourKey, 0
	}
	return e
}

func (h *SenderHealth) entry(accountID string, now time.Time) *breakerEntry {
	local := now.In(util.Location())
	return h.entryForWindow(accountID, local.Format("2006-01-02"), local.Format("2006-01-02T15"))
}

func (h *SenderHealth) Available(m domainsmtp.PoolMember, now time.Time) (bool, int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	e := h.entry(m.SMTPAccountID, now)
	usedDay := e.sentToday + e.inFlight
	usedHour := e.sentHour + e.inFlight
	if now.Before(e.blockedTill) {
		return false, 0
	}
	if m.DailyCap > 0 && usedDay >= m.DailyCap {
		return false, 0
	}
	if m.HourlyCap > 0 && usedHour >= m.HourlyCap {
		return false, 0
	}
	rem := -1
	if m.DailyCap > 0 {
		rem = m.DailyCap - usedDay
	}
	if m.HourlyCap > 0 {
		hRem := m.HourlyCap - usedHour
		if rem < 0 || hRem < rem {
			rem = hRem
		}
	}
	return true, rem
}

// Reserve atomically checks circuit-breaker and daily/hourly cap availability and
// reserves an in-flight slot so concurrent workers/campaigns cannot overshoot caps.
func (h *SenderHealth) Reserve(m domainsmtp.PoolMember, now time.Time) bool {
	if h == nil || m.SMTPAccountID == "" {
		return true
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	e := h.entry(m.SMTPAccountID, now)
	if now.Before(e.blockedTill) {
		return false
	}
	if m.DailyCap > 0 && e.sentToday+e.inFlight >= m.DailyCap {
		return false
	}
	if m.HourlyCap > 0 && e.sentHour+e.inFlight >= m.HourlyCap {
		return false
	}
	e.inFlight++
	return true
}

// CommitReservation finalizes a previously reserved slot as a successful send.
func (h *SenderHealth) CommitReservation(accountID string) {
	if h == nil || accountID == "" {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	e := h.entry(accountID, util.Now())
	if e.inFlight > 0 {
		e.inFlight--
	}
	e.consecutive, e.blockedTill = 0, time.Time{}
	e.sentToday++
	e.sentHour++
}

// ReleaseReservation releases an unused or failed in-flight reservation without incrementing sent counters.
func (h *SenderHealth) ReleaseReservation(accountID string) {
	if h == nil || accountID == "" {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if e := h.entries[accountID]; e != nil && e.inFlight > 0 {
		e.inFlight--
	}
}

// RecordAccountFailure increments consecutive pre-DATA failure count and trips the
// circuit breaker after breakerThreshold consecutive failures.
func (h *SenderHealth) RecordAccountFailure(accountID string, now time.Time) (tripped bool, consecutive int64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	e := h.entry(accountID, now)
	e.consecutive++
	if e.consecutive >= breakerThreshold {
		e.blockedTill, e.consecutive = now.Add(breakerCooldown), 0
		return true, breakerThreshold
	}
	return false, e.consecutive
}

func (h *SenderHealth) Clear(accountID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if e := h.entries[accountID]; e != nil {
		e.consecutive, e.blockedTill = 0, time.Time{}
	}
}

func (h *SenderHealth) WarmupDailyCounts(day string, counts map[string]int) {
	if h == nil || day == "" || len(counts) == 0 {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for id, count := range counts {
		if id != "" && count > 0 {
			if e := h.entryForWindow(id, day, ""); count > e.sentToday {
				e.sentToday = count
			}
		}
	}
}

func (h *SenderHealth) WarmupHourlyCounts(hourKey string, counts map[string]int) {
	if h == nil || hourKey == "" || len(counts) == 0 {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for id, count := range counts {
		if id != "" && count > 0 {
			if e := h.entryForWindow(id, "", hourKey); count > e.sentHour {
				e.sentHour = count
			}
		}
	}
}

// pickWeighted implements Nginx Smooth Weighted Round-Robin across the eligible members,
// persisting per-campaign balance state across batches so cumulative counts match weights
// without random drift or starvation.
func (h *SenderHealth) pickWeighted(key string, eligible []domainsmtp.PoolMember) domainsmtp.PoolMember {
	if len(eligible) == 1 || h == nil {
		return eligible[0]
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.swrr) >= senderHealthMaxKeys {
		clear(h.swrr)
	}
	state := h.swrr[key]
	if state == nil {
		state = make(map[string]int, len(eligible))
		h.swrr[key] = state
	}
	total := 0
	bestIdx := 0
	bestVal := 0
	for i, m := range eligible {
		w := max(m.Weight, 1)
		total += w
		cur := state[m.SMTPAccountID] + w
		state[m.SMTPAccountID] = cur
		if i == 0 || cur > bestVal {
			bestIdx, bestVal = i, cur
		}
	}
	state[eligible[bestIdx].SMTPAccountID] -= total
	return eligible[bestIdx]
}

func (h *SenderHealth) nextRR(key string) int {
	if h == nil {
		return 0
	}
	h.mu.Lock()
	if len(h.rr) >= senderHealthMaxKeys {
		clear(h.rr)
	}
	cur := h.rr[key]
	h.rr[key] = cur + 1
	h.mu.Unlock()
	return cur
}

func (s *Service) WarmupSenderDailyCaps(ctx context.Context) error {
	if s == nil || s.senderHealth == nil || s.store == nil {
		return nil
	}
	loc, ln := util.Location(), util.Now().In(util.Location())
	startOfDay := time.Date(ln.Year(), ln.Month(), ln.Day(), 0, 0, 0, 0, loc)
	counts, err := s.store.CountSentTodayBySMTPAccount(ctx, doctime.New(startOfDay))
	if err != nil {
		return fmt.Errorf("warmup sender daily caps: %w", err)
	}
	if len(counts) > 0 {
		day := startOfDay.Format("2006-01-02")
		s.senderHealth.WarmupDailyCounts(day, counts)
		logutil.Infof("sender_pool: warmed up daily_cap counters for %d SMTP account(s) (%s)", len(counts), day)
	}
	startOfHour := time.Date(ln.Year(), ln.Month(), ln.Day(), ln.Hour(), 0, 0, 0, loc)
	hourCounts, err := s.store.CountSentTodayBySMTPAccount(ctx, doctime.New(startOfHour))
	if err != nil {
		return fmt.Errorf("warmup sender hourly caps: %w", err)
	}
	if len(hourCounts) > 0 {
		hourKey := startOfHour.Format("2006-01-02T15")
		s.senderHealth.WarmupHourlyCounts(hourKey, hourCounts)
		logutil.Infof("sender_pool: warmed up hourly_cap counters for %d SMTP account(s) (%s)", len(hourCounts), hourKey)
	}
	return nil
}

type senderPool struct {
	pool         store.SmtpPool
	routedOnly   map[string]domainsmtp.PoolMember
	routes       []routeEntry
	accountNames map[string]string
	accounts     map[string]store.SMTPAccount
	health       *SenderHealth
	rrKey        string
}

type routeEntry struct {
	orgPath, accountID string
	accountIDPath      int
}

type SenderResolution struct {
	Account store.SMTPAccount
	Reason  string
}

func effectiveMemberInterval(m domainsmtp.PoolMember, campaign store.Campaign) time.Duration {
	return PerEmailIntervalWithFloor(campaign, m.MinIntervalSec)
}

func (s *Service) loadSenderPool(ctx context.Context, campaign store.Campaign) (*senderPool, error) {
	var sp *senderPool
	memberSet := map[string]bool{}

	if campaign.SMTPPoolID == "" {
		acctID := strings.TrimSpace(campaign.SMTPAccountID)
		if acctID != "" {
			acct, err := s.store.GetSMTPAccount(ctx, acctID)
			if err != nil {
				return nil, fmt.Errorf("获取SMTP配置失败: %w", err)
			}
			if acct.Status != "active" {
				return nil, fmt.Errorf("发件邮箱 %s 已禁用，无法发信", acct.Name)
			}
			member := store.SmtpPoolMember{
				SMTPAccountID:  acct.ID,
				AccountName:    acct.Name,
				Weight:         1,
				DailyCap:       acct.DailyCap,
				HourlyCap:      acct.HourlyCap,
				MinIntervalSec: acct.MinIntervalSec,
			}
			sp = &senderPool{
				pool: store.SmtpPool{
					ID:       "__single:" + acct.ID,
					Name:     acct.Name,
					Strategy: domainsmtp.PoolRoundRobin,
					Members:  []store.SmtpPoolMember{member},
				},
				routedOnly:   map[string]domainsmtp.PoolMember{},
				accountNames: map[string]string{acct.ID: acct.Name},
				accounts:     map[string]store.SMTPAccount{acct.ID: acct},
				health:       s.senderHealth,
				rrKey:        campaign.ID + ":single:" + acct.ID,
			}
			memberSet[acct.ID] = true
		}
	} else {
		pool, err := s.store.GetSmtpPool(ctx, campaign.SMTPPoolID)
		if err != nil {
			return nil, fmt.Errorf("load sender pool: %w", err)
		}
		sp = &senderPool{
			pool:         pool,
			routedOnly:   map[string]domainsmtp.PoolMember{},
			accountNames: make(map[string]string, len(pool.Members)),
			accounts:     make(map[string]store.SMTPAccount, len(pool.Members)),
			health:       s.senderHealth,
			rrKey:        campaign.ID + ":" + pool.ID,
		}
		activeMembers := make([]store.SmtpPoolMember, 0, len(sp.pool.Members))
		for _, m := range sp.pool.Members {
			if m.AccountName != "" {
				sp.accountNames[m.SMTPAccountID] = m.AccountName
			}
			acct, aerr := s.store.GetSMTPAccount(ctx, m.SMTPAccountID)
			if aerr != nil {
				continue
			}
			if acct.Name != "" {
				sp.accountNames[m.SMTPAccountID] = acct.Name
				m.AccountName = acct.Name
			}
			if acct.Status != "active" {
				continue
			}
			sp.accounts[acct.ID] = acct
			m.DailyCap = acct.DailyCap
			m.HourlyCap = acct.HourlyCap
			m.MinIntervalSec = acct.MinIntervalSec
			activeMembers = append(activeMembers, m)
			memberSet[m.SMTPAccountID] = true
		}
		sp.pool.Members = activeMembers
	}

	routes := campaign.SenderRoutes
	if routes == nil && campaign.ID != "" {
		if loaded, rerr := s.store.ListCampaignSenderRoutes(ctx, campaign.ID); rerr == nil {
			routes = loaded
		}
	}
	if sp == nil {
		if len(routes) == 0 {
			return nil, nil
		}
		sp = &senderPool{
			pool:         store.SmtpPool{ID: "__routes:" + campaign.ID, Strategy: domainsmtp.PoolRoundRobin},
			routedOnly:   map[string]domainsmtp.PoolMember{},
			accountNames: map[string]string{},
			accounts:     map[string]store.SMTPAccount{},
			health:       s.senderHealth,
			rrKey:        campaign.ID + ":routes",
		}
	}

	for _, r := range routes {
		if r.SMTPAccountName != "" && sp.accountNames[r.SMTPAccountID] == "" {
			sp.accountNames[r.SMTPAccountID] = r.SMTPAccountName
		}
		if !memberSet[r.SMTPAccountID] {
			if _, seen := sp.routedOnly[r.SMTPAccountID]; !seen {
				if acct, aerr := s.store.GetSMTPAccount(ctx, r.SMTPAccountID); aerr == nil {
					if acct.Name != "" {
						sp.accountNames[r.SMTPAccountID] = acct.Name
					}
					if acct.Status == "active" {
						sp.accounts[acct.ID] = acct
						sp.routedOnly[r.SMTPAccountID] = domainsmtp.PoolMember{
							SMTPAccountID:  acct.ID,
							AccountName:    acct.Name,
							Weight:         1,
							DailyCap:       acct.DailyCap,
							HourlyCap:      acct.HourlyCap,
							MinIntervalSec: acct.MinIntervalSec,
						}
					}
				}
			}
		}
		if path, ok, err := s.store.UnitPathByID(ctx, r.OrgUnitID); err != nil {
			return nil, err
		} else if ok {
			sp.routes = append(sp.routes, routeEntry{path, r.SMTPAccountID, strings.Count(strings.Trim(path, "/"), "/") + 1})
		}
	}
	return sp, nil
}

// resolvePreviewSenderAccount picks an active SMTP account for preview/test sends.
func (s *Service) resolvePreviewSenderAccount(ctx context.Context, campaign store.Campaign, preloaded *senderPool) (string, error) {
	sp := preloaded
	if sp == nil {
		var err error
		if sp, err = s.loadSenderPool(ctx, campaign); err != nil {
			return "", err
		}
	}
	if sp == nil || len(sp.pool.Members) == 0 {
		return "", ErrPreviewSenderMissing
	}
	if picked, rerr := sp.resolve("", time.Now()); rerr == nil {
		return picked.Account.ID, nil
	}
	return sp.pool.Members[0].SMTPAccountID, nil
}

func (sp *senderPool) accountLabel(accountID string) string {
	if sp != nil {
		if name := sp.accountNames[accountID]; name != "" {
			return name
		}
	}
	return accountID
}

func (sp *senderPool) memberByID(accountID string) (domainsmtp.PoolMember, bool) {
	if sp == nil || accountID == "" {
		return domainsmtp.PoolMember{}, false
	}
	for _, m := range sp.pool.Members {
		if m.SMTPAccountID == accountID {
			return m, true
		}
	}
	return domainsmtp.PoolMember{}, false
}

func (sp *senderPool) memberOrRouted(accountID string) (domainsmtp.PoolMember, bool) {
	if m, ok := sp.memberByID(accountID); ok {
		return m, true
	}
	if sp != nil && sp.routedOnly != nil {
		if m, ok := sp.routedOnly[accountID]; ok {
			return m, true
		}
	}
	return domainsmtp.PoolMember{}, false
}

func (sp *senderPool) matchRoute(targetUnitPath string) (string, bool) {
	if sp == nil || targetUnitPath == "" || len(sp.routes) == 0 {
		return "", false
	}
	best := -1
	for i, r := range sp.routes {
		if coversUnit(targetUnitPath, r.orgPath) && (best < 0 || r.accountIDPath > sp.routes[best].accountIDPath) {
			best = i
		}
	}
	if best < 0 {
		return "", false
	}
	return sp.routes[best].accountID, true
}

// resolve enforces strict org-unit routing: when a target matches a pool route,
// it is ONLY delivered by that routed account and NEVER falls back to another pool member.
func (sp *senderPool) resolve(targetUnitPath string, now time.Time) (SenderResolution, error) {
	if routedID, matched := sp.matchRoute(targetUnitPath); matched {
		if m, ok := sp.memberOrRouted(routedID); ok {
			if av, _ := sp.health.Available(m, now); av {
				return SenderResolution{Account: store.SMTPAccount{ID: routedID}, Reason: senderReasonRoute}, nil
			}
		}
		return SenderResolution{}, fmt.Errorf("%w: %s", ErrRoutedSenderUnavailable, sp.accountLabel(routedID))
	}

	healthy := make([]domainsmtp.PoolMember, 0, len(sp.pool.Members))
	for _, m := range sp.pool.Members {
		if ok, _ := sp.health.Available(m, now); ok {
			healthy = append(healthy, m)
		}
	}
	if len(healthy) == 0 {
		return SenderResolution{}, ErrNoHealthySender
	}

	pick := healthy[0]
	switch sp.pool.Strategy {
	case domainsmtp.PoolFailover:
	case domainsmtp.PoolWeighted:
		pick = sp.health.pickWeighted(sp.rrKey, healthy)
	default:
		cur := sp.health.nextRR(sp.rrKey)
		pick = healthy[cur%len(healthy)]
	}
	return SenderResolution{Account: store.SMTPAccount{ID: pick.SMTPAccountID}, Reason: senderReasonStrategy}, nil
}

func coversUnit(targetPath, routePath string) bool {
	t, r := strings.Trim(targetPath, "/"), strings.Trim(routePath, "/")
	return r != "" && t != "" && (t == r || strings.HasPrefix(t, r+"/"))
}

func (s *Service) ClearSenderBreaker(accountID string) {
	if s.senderHealth != nil {
		s.senderHealth.Clear(accountID)
	}
}

func (s *Service) cachedSenderPool(ctx context.Context, campaign store.Campaign, scope *sendScope) (*senderPool, error) {
	poolKey := campaign.SMTPPoolID
	if poolKey == "" {
		if campaign.SMTPAccountID != "" {
			poolKey = "single:" + campaign.SMTPAccountID
		} else if len(campaign.SenderRoutes) > 0 {
			poolKey = "routes:" + campaign.ID
		} else {
			return nil, nil
		}
	}
	if scope != nil {
		scope.mu.RLock()
		sp, same := scope.senderPool, scope.senderPool != nil && scope.senderPoolID == poolKey
		scope.mu.RUnlock()
		if same {
			return sp, nil
		}
	}
	sp, err := s.loadSenderPool(ctx, campaign)
	if err != nil || scope == nil {
		return sp, err
	}
	scope.mu.Lock()
	defer scope.mu.Unlock()
	if scope.senderPool != nil && scope.senderPoolID == poolKey {
		return scope.senderPool, nil
	}
	scope.senderPool, scope.senderPoolID = sp, poolKey
	return sp, nil
}

func (s *Service) resolveUnitPath(ctx context.Context, orgUnitID string, scope *sendScope) (string, error) {
	if orgUnitID == "" {
		return "", nil
	}
	if scope != nil {
		scope.mu.RLock()
		unitPath, ok := scope.unitPaths[orgUnitID]
		scope.mu.RUnlock()
		if ok {
			return unitPath, nil
		}
	}
	p, exists, perr := s.store.UnitPathByID(ctx, orgUnitID)
	if perr != nil {
		return "", fmt.Errorf("resolve org unit path %s: %w", orgUnitID, perr)
	}
	unitPath := ""
	if exists {
		unitPath = p
	}
	if scope != nil {
		scope.mu.Lock()
		scope.unitPaths[orgUnitID] = unitPath
		scope.mu.Unlock()
	}
	return unitPath, nil
}

func (s *Service) resolveSenderForTarget(ctx context.Context, campaign store.Campaign, target store.CampaignTarget, scope *sendScope) (string, string, error) {
	sp, err := s.cachedSenderPool(ctx, campaign, scope)
	if err != nil || sp == nil {
		return campaign.SMTPAccountID, "", err
	}
	unitPath := ""
	if target.OrgUnitID != "" && len(sp.routes) > 0 {
		if unitPath, err = s.resolveUnitPath(ctx, target.OrgUnitID, scope); err != nil {
			return "", "", err
		}
	}
	res, err := sp.resolve(unitPath, util.Now())
	if err != nil {
		return "", "", err
	}
	if scope != nil {
		scope.mu.Lock()
		scope.senderByTarget[target.ID] = senderPick{res.Account.ID, res.Reason}
		scope.mu.Unlock()
	}
	return res.Account.ID, res.Reason, nil
}
