package campaign

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"strings"
	"sync"
	"time"

	"fishtool/internal/doctime"
	domainsmtp "fishtool/internal/domain/smtp"
	"fishtool/internal/logutil"
	"fishtool/internal/store"
	"fishtool/internal/util"
)

var ErrNoHealthySender = errors.New("no healthy sender available in the pool")

const (
	breakerThreshold          = 3
	breakerCooldown           = 5 * time.Minute
	senderReasonRoute         = "route"
	senderReasonRouteFallback = "route_fallback"
	senderReasonStrategy      = "strategy"
	senderFallbackNote        = "（路由邮箱不可用，已由池策略代发）"
)

type breakerEntry struct {
	consecutive int64
	blockedTill time.Time
	sentToday   int
	sentDay     string
}

type SenderHealth struct {
	mu       sync.Mutex
	entries  map[string]*breakerEntry
	rr       map[string]int
	lastSent map[string]time.Time
}

func NewSenderHealth() *SenderHealth {
	return &SenderHealth{entries: map[string]*breakerEntry{}, rr: map[string]int{}, lastSent: map[string]time.Time{}}
}

func (h *SenderHealth) AcquireSlotWithTick(ctx context.Context, accountID string, interval time.Duration, onTick func() error) error {
	if interval <= 0 || accountID == "" {
		return nil
	}
	const maxSleepChunk = 4 * time.Minute
	for {
		h.mu.Lock()
		wait := time.Until(h.lastSent[accountID].Add(interval))
		if wait <= 0 {
			h.lastSent[accountID] = time.Now()
			h.mu.Unlock()
			return nil
		}
		h.mu.Unlock()
		chunk := wait
		if chunk > maxSleepChunk {
			chunk = maxSleepChunk
		}
		if err := sleepCtx(ctx, chunk); err != nil {
			return err
		}
		if onTick != nil {
			if err := onTick(); err != nil {
				return err
			}
		}
	}
}

func (h *SenderHealth) entryForDay(accountID, day string) *breakerEntry {
	e := h.entries[accountID]
	if e == nil {
		e = &breakerEntry{}
		h.entries[accountID] = e
	}
	if day != "" && e.sentDay != day {
		e.sentDay, e.sentToday = day, 0
	}
	return e
}

func (h *SenderHealth) entry(accountID string, now time.Time) *breakerEntry {
	return h.entryForDay(accountID, now.In(util.Location()).Format("2006-01-02"))
}

func (h *SenderHealth) Available(m domainsmtp.PoolMember, now time.Time) (bool, int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	e := h.entry(m.SMTPAccountID, now)
	if now.Before(e.blockedTill) || (m.DailyCap > 0 && e.sentToday >= m.DailyCap) {
		return false, 0
	}
	if m.DailyCap > 0 {
		return true, m.DailyCap - e.sentToday
	}
	return true, -1
}

func (h *SenderHealth) RecordSuccess(accountID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	e := h.entry(accountID, util.Now())
	e.consecutive, e.blockedTill, e.sentToday = 0, time.Time{}, e.sentToday+1
}

func (h *SenderHealth) RecordAccountFailure(accountID string, now time.Time) {
	h.mu.Lock()
	defer h.mu.Unlock()
	e := h.entry(accountID, now)
	if e.consecutive++; e.consecutive >= breakerThreshold {
		e.blockedTill, e.consecutive = now.Add(breakerCooldown), 0
	}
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
			if e := h.entryForDay(id, day); count > e.sentToday {
				e.sentToday = count
			}
		}
	}
}

type dailySendCounter interface {
	CountSentTodayBySMTPAccount(ctx context.Context, since doctime.Instant) (map[string]int, error)
}

func (s *Service) WarmupSenderDailyCaps(ctx context.Context) error {
	if s == nil || s.senderHealth == nil || s.store == nil {
		return nil
	}
	counter, ok := s.store.(dailySendCounter)
	if !ok {
		return nil
	}
	loc, ln := util.Location(), util.Now().In(util.Location())
	startOfDay := time.Date(ln.Year(), ln.Month(), ln.Day(), 0, 0, 0, 0, loc)
	counts, err := counter.CountSentTodayBySMTPAccount(ctx, doctime.New(startOfDay))
	if err != nil {
		return fmt.Errorf("warmup sender daily caps: %w", err)
	}
	if len(counts) > 0 {
		day := startOfDay.Format("2006-01-02")
		s.senderHealth.WarmupDailyCounts(day, counts)
		logutil.Infof("sender_pool: warmed up daily_cap counters for %d SMTP account(s) (%s)", len(counts), day)
	}
	return nil
}

type senderPool struct {
	pool   store.SmtpPool
	routes []routeEntry
	health *SenderHealth
	rrKey  string
}

type routeEntry struct {
	orgPath, accountID string
	accountIDPath      int
}

type SenderResolution struct {
	Account store.SMTPAccount
	Reason  string
}

func (s *Service) loadSenderPool(ctx context.Context, campaign store.Campaign) (*senderPool, error) {
	if campaign.SMTPPoolID == "" {
		return nil, nil
	}
	pool, err := s.store.GetSmtpPool(ctx, campaign.SMTPPoolID)
	if err != nil {
		return nil, fmt.Errorf("load sender pool: %w", err)
	}
	sp, now := &senderPool{pool: pool, health: s.senderHealth, rrKey: campaign.ID}, util.Now()
	activeMembers := make([]store.SmtpPoolMember, 0, len(sp.pool.Members))
	for _, m := range sp.pool.Members {
		acct, aerr := s.store.GetSMTPAccount(ctx, m.SMTPAccountID)
		if aerr != nil || acct.Status != "active" {
			continue
		}
		if wcap := acct.EffectiveWarmupCap(now); wcap > 0 && (m.DailyCap <= 0 || wcap < m.DailyCap) {
			m.DailyCap = wcap
		}
		activeMembers = append(activeMembers, m)
	}
	sp.pool.Members = activeMembers
	for _, r := range pool.Routes {
		if path, ok, err := s.store.UnitPathByID(ctx, r.OrgUnitID); err != nil {
			return nil, err
		} else if ok {
			sp.routes = append(sp.routes, routeEntry{path, r.SMTPAccountID, strings.Count(strings.Trim(path, "/"), "/") + 1})
		}
	}
	return sp, nil
}

func (sp *senderPool) resolve(targetUnitPath string, now time.Time) (SenderResolution, error) {
	return sp.resolveExcluding(targetUnitPath, now, "")
}

func (sp *senderPool) resolveExcluding(targetUnitPath string, now time.Time, excludeAccountID string) (SenderResolution, error) {
	routeFallback, routedID := false, ""
	if targetUnitPath != "" && len(sp.routes) > 0 {
		best := -1
		for i, r := range sp.routes {
			if coversUnit(targetUnitPath, r.orgPath) && (best < 0 || r.accountIDPath > sp.routes[best].accountIDPath) {
				best = i
			}
		}
		if best >= 0 {
			routedID = sp.routes[best].accountID
			if routedID != excludeAccountID {
				for _, m := range sp.pool.Members {
					if m.SMTPAccountID == routedID {
						if ok, _ := sp.health.Available(m, now); ok {
							return SenderResolution{Account: store.SMTPAccount{ID: routedID}, Reason: senderReasonRoute}, nil
						}
						break
					}
				}
			}
			routeFallback = true
		}
	}

	healthy := make([]domainsmtp.PoolMember, 0, len(sp.pool.Members))
	var excluded *domainsmtp.PoolMember
	for _, m := range sp.pool.Members {
		if ok, _ := sp.health.Available(m, now); !ok {
			continue
		}
		if excludeAccountID != "" && m.SMTPAccountID == excludeAccountID {
			mc := m
			excluded = &mc
		} else {
			healthy = append(healthy, m)
		}
	}
	if len(healthy) == 0 && excluded != nil {
		healthy = append(healthy, *excluded)
	}
	if len(healthy) == 0 {
		return SenderResolution{}, ErrNoHealthySender
	}

	pick := healthy[0]
	switch sp.pool.Strategy {
	case domainsmtp.PoolFailover:
	case domainsmtp.PoolWeighted:
		total := 0
		for _, m := range healthy {
			total += m.Weight
		}
		if total > 0 {
			n := rand.Intn(total)
			for _, m := range healthy {
				if n -= m.Weight; n < 0 {
					pick = m
					break
				}
			}
		}
	default:
		sp.health.mu.Lock()
		cur := sp.health.rr[sp.rrKey]
		sp.health.rr[sp.rrKey] = cur + 1
		sp.health.mu.Unlock()
		pick = healthy[cur%len(healthy)]
	}
	reason := senderReasonStrategy
	if routeFallback {
		reason = senderReasonRouteFallback
		if pick.SMTPAccountID == routedID {
			reason = senderReasonRoute
		}
	}
	return SenderResolution{Account: store.SMTPAccount{ID: pick.SMTPAccountID}, Reason: reason}, nil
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
	if campaign.SMTPPoolID == "" {
		return nil, nil
	}
	if scope != nil {
		scope.mu.RLock()
		sp, same := scope.senderPool, scope.senderPool != nil && scope.senderPoolID == campaign.SMTPPoolID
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
	if scope.senderPool != nil && scope.senderPoolID == campaign.SMTPPoolID {
		return scope.senderPool, nil
	}
	scope.senderPool, scope.senderPoolID = sp, campaign.SMTPPoolID
	return sp, nil
}

func (s *Service) resolveSenderForTarget(ctx context.Context, campaign store.Campaign, target store.CampaignTarget, scope *sendScope) (string, string, error) {
	return s.resolveSenderForTargetExcluding(ctx, campaign, target, scope, "")
}

func (s *Service) resolveSenderForTargetExcluding(ctx context.Context, campaign store.Campaign, target store.CampaignTarget, scope *sendScope, excludeAccountID string) (string, string, error) {
	sp, err := s.cachedSenderPool(ctx, campaign, scope)
	if err != nil || sp == nil {
		return campaign.SMTPAccountID, "", err
	}
	unitPath := ""
	if target.OrgUnitID != "" && len(sp.routes) > 0 {
		var ok bool
		if scope != nil {
			scope.mu.RLock()
			unitPath, ok = scope.unitPaths[target.OrgUnitID]
			scope.mu.RUnlock()
		}
		if !ok {
			if p, exists, perr := s.store.UnitPathByID(ctx, target.OrgUnitID); perr == nil {
				if exists {
					unitPath = p
				}
				if scope != nil {
					scope.mu.Lock()
					scope.unitPaths[target.OrgUnitID] = unitPath
					scope.mu.Unlock()
				}
			}
		}
	}
	res, err := sp.resolveExcluding(unitPath, time.Now(), excludeAccountID)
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
