package campaign

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	domaincampaign "phishguard/internal/domain/campaign"
	domainsmtp "phishguard/internal/domain/smtp"
	"phishguard/internal/logutil"
	"phishguard/internal/service/mailer"
	"phishguard/internal/store"
	"phishguard/internal/util"
)

type queuedTarget struct {
	target    store.CampaignTarget
	isRouted  bool
	excludeID string
	attempt   int
	reuse     *EmailSendResult
}

func formatRoutedUnavailableError(sp *senderPool, blockedIDs map[string]int, pendingCount int) error {
	names := make([]string, 0, len(blockedIDs))
	for id := range blockedIDs {
		names = append(names, sp.accountLabel(id))
	}
	slices.Sort(names)
	joined := strings.Join(names, "、")
	if pendingCount > 0 {
		return fmt.Errorf("%w: 路由邮箱 %s 当前已熔断或达上限，对应组织尚有 %d 名收件人保留待发（未跨账号代发）",
			ErrNoHealthySender, joined, pendingCount)
	}
	return fmt.Errorf("%w: 路由邮箱 %s 当前已熔断或达上限，对应组织收件人保留待发（未跨账号代发）",
		ErrNoHealthySender, joined)
}

// loadPoolBatchTargets fetches up to batchSize pending targets for a pooled campaign.
// When org-unit routes exist, it skips org units bound to currently unavailable routed
// accounts (strict isolation: never cross-account fallback) and interleaves across
// sendable org-unit buckets so multiple routed accounts run concurrently in the same batch.
func (s *Service) loadPoolBatchTargets(
	ctx context.Context, campaign store.Campaign, sp *senderPool, batchSize int, scope *sendScope,
) ([]store.CampaignTarget, error) {
	if sp == nil || len(sp.routes) == 0 {
		return s.store.ListPendingTargets(ctx, campaign.ID, batchSize)
	}
	orgUnitIDs, err := s.store.ListPendingOrgUnitIDs(ctx, campaign.ID)
	if err != nil || len(orgUnitIDs) == 0 {
		return nil, err
	}

	now := util.Now()
	hasHealthyPoolMember := false
	for _, m := range sp.pool.Members {
		if av, _ := sp.health.Available(m, now); av {
			hasHealthyPoolMember = true
			break
		}
	}

	bucketOrgs := map[string][]string{}
	blockedRouted := map[string]int{}
	unroutedBlocked := false
	for _, uid := range orgUnitIDs {
		unitPath, uerr := s.resolveUnitPath(ctx, uid, scope)
		if uerr != nil {
			return nil, uerr
		}
		if routedID, matched := sp.matchRoute(unitPath); matched {
			if m, exists := sp.memberOrRouted(routedID); exists {
				if av, _ := sp.health.Available(m, now); av {
					bucketOrgs[routedID] = append(bucketOrgs[routedID], uid)
					continue
				}
			}
			blockedRouted[routedID]++
			continue
		}
		if hasHealthyPoolMember {
			bucketOrgs[""] = append(bucketOrgs[""], uid)
		} else {
			unroutedBlocked = true
		}
	}

	if len(bucketOrgs) == 0 {
		if len(blockedRouted) > 0 && !unroutedBlocked {
			return nil, formatRoutedUnavailableError(sp, blockedRouted, 0)
		}
		if len(blockedRouted) > 0 {
			return nil, fmt.Errorf("%w: 池内全部发件邮箱及组织路由邮箱暂不可用（熔断或达上限），批次已暂停", ErrNoHealthySender)
		}
		return nil, fmt.Errorf("%w: 池内全部发件邮箱暂不可用（熔断或达上限），批次已暂停", ErrNoHealthySender)
	}

	if len(blockedRouted) > 0 {
		names := make([]string, 0, len(blockedRouted))
		for id := range blockedRouted {
			names = append(names, sp.accountLabel(id))
		}
		slices.Sort(names)
		logutil.Warnf("sender_pool: campaign %s skipping org-routed targets for unavailable smtp account(s) [%s]; healthy accounts continue without cross-account fallback",
			campaign.ID, strings.Join(names, ", "))
	}

	keys := make([]string, 0, len(bucketOrgs))
	for k := range bucketOrgs {
		keys = append(keys, k)
	}
	slices.Sort(keys)

	if len(keys) == 1 {
		return s.store.ListPendingTargetsByOrgUnits(ctx, campaign.ID, bucketOrgs[keys[0]], batchSize)
	}

	// Balanced 2-pass fetch across sendable buckets so all healthy routed accounts
	// receive targets in the same batch even when recipients were imported per department.
	fetched := make(map[string][]store.CampaignTarget, len(keys))
	exhausted := make(map[string]bool, len(keys))
	total := 0

	baseQuota := batchSize / len(keys)
	extra := batchSize % len(keys)
	for i, k := range keys {
		want := baseQuota
		if i < extra {
			want++
		}
		if want <= 0 {
			continue
		}
		rows, lerr := s.store.ListPendingTargetsByOrgUnits(ctx, campaign.ID, bucketOrgs[k], want)
		if lerr != nil {
			return nil, lerr
		}
		fetched[k] = rows
		total += len(rows)
		if len(rows) < want {
			exhausted[k] = true
		}
	}

	for total < batchSize {
		activeKeys := make([]string, 0, len(keys))
		for _, k := range keys {
			if !exhausted[k] {
				activeKeys = append(activeKeys, k)
			}
		}
		if len(activeKeys) == 0 {
			break
		}
		rem := batchSize - total
		step := max(1, (rem+len(activeKeys)-1)/len(activeKeys))
		progressed := false
		for _, k := range activeKeys {
			if total >= batchSize {
				break
			}
			curLen := len(fetched[k])
			add := min(step, batchSize-total)
			rows, lerr := s.store.ListPendingTargetsByOrgUnits(ctx, campaign.ID, bucketOrgs[k], curLen+add)
			if lerr != nil {
				return nil, lerr
			}
			if len(rows) > curLen {
				fetched[k] = rows
				total += len(rows) - curLen
				progressed = true
			}
			if len(rows) < curLen+add {
				exhausted[k] = true
			}
		}
		if !progressed {
			break
		}
	}

	out := make([]store.CampaignTarget, 0, total)
	for _, k := range keys {
		out = append(out, fetched[k]...)
	}
	return out, nil
}

// partitionUnrouted distributes unrouted targets across healthy members using either
// persistent Smooth Weighted Round-Robin (PoolWeighted) or Round-Robin (PoolRoundRobin),
// respecting each member's currently remaining daily/hourly cap so capped accounts are
// never over-assigned.
func partitionUnrouted(
	sp *senderPool, unrouted []store.CampaignTarget, healthy []domainsmtp.PoolMember, routedCounts map[string]int, now time.Time,
) (map[string][]queuedTarget, []queuedTarget) {
	assigned := make(map[string][]queuedTarget, len(healthy))
	capLeft := make(map[string]int, len(healthy))
	for _, m := range healthy {
		_, rem := sp.health.Available(m, now)
		if rem > 0 && routedCounts != nil {
			rem = max(0, rem-routedCounts[m.SMTPAccountID])
		}
		capLeft[m.SMTPAccountID] = rem // -1 = unlimited
	}

	var overflow []queuedTarget
	eligible := make([]domainsmtp.PoolMember, 0, len(healthy))
	for _, t := range unrouted {
		eligible = eligible[:0]
		for _, m := range healthy {
			if left := capLeft[m.SMTPAccountID]; left < 0 || left > 0 {
				eligible = append(eligible, m)
			}
		}
		if len(eligible) == 0 {
			overflow = append(overflow, queuedTarget{target: t})
			continue
		}
		var pick domainsmtp.PoolMember
		if sp.pool.Strategy == domainsmtp.PoolWeighted {
			pick = sp.health.pickWeighted(sp.rrKey, eligible)
		} else {
			cur := sp.health.nextRR(sp.rrKey)
			pick = eligible[cur%len(eligible)]
		}
		assigned[pick.SMTPAccountID] = append(assigned[pick.SMTPAccountID], queuedTarget{target: t})
		if capLeft[pick.SMTPAccountID] > 0 {
			capLeft[pick.SMTPAccountID]--
		}
	}
	return assigned, overflow
}

type acctPipeline struct {
	member        domainsmtp.PoolMember
	priority      int
	routeOnly     bool
	routed        []queuedTarget
	assigned      []queuedTarget
	alive         bool
	activeWorkers int
}

type poolBatchCoord struct {
	mu            sync.Mutex
	strategy      string
	pipelines     []*acctPipeline
	byID          map[string]*acctPipeline
	failoverQueue []queuedTarget
	recycleQueue  []queuedTarget
	skippedRouted map[string]int
	remaining     int
	inProgress    int
	fatalErr      error
	wakeCh        chan struct{}
}

func newPoolBatchCoord(strategy string, healthy []domainsmtp.PoolMember, extraRouted []domainsmtp.PoolMember) *poolBatchCoord {
	total := len(healthy) + len(extraRouted)
	c := &poolBatchCoord{
		strategy:      strategy,
		pipelines:     make([]*acctPipeline, 0, total),
		byID:          make(map[string]*acctPipeline, total),
		skippedRouted: map[string]int{},
		wakeCh:        make(chan struct{}),
	}
	for i, m := range healthy {
		p := &acctPipeline{member: m, priority: i, alive: true}
		c.pipelines = append(c.pipelines, p)
		c.byID[m.SMTPAccountID] = p
	}
	for i, m := range extraRouted {
		p := &acctPipeline{member: m, priority: len(healthy) + i, routeOnly: true, alive: true}
		c.pipelines = append(c.pipelines, p)
		c.byID[m.SMTPAccountID] = p
	}
	return c
}

func (c *poolBatchCoord) broadcastLocked() {
	close(c.wakeCh)
	c.wakeCh = make(chan struct{})
}

func (c *poolBatchCoord) recordFatal(err error, cancel context.CancelFunc) {
	c.mu.Lock()
	if c.fatalErr == nil {
		c.fatalErr = err
	}
	c.broadcastLocked()
	c.mu.Unlock()
	cancel()
}

func (c *poolBatchCoord) aliveCountLocked() int {
	n := 0
	for _, p := range c.pipelines {
		if p.alive && !p.routeOnly {
			n++
		}
	}
	return n
}

func (c *poolBatchCoord) otherAliveCountLocked(accountID string) int {
	n := 0
	for _, p := range c.pipelines {
		if p.alive && !p.routeOnly && p.member.SMTPAccountID != accountID {
			n++
		}
	}
	return n
}

func (c *poolBatchCoord) isHighestAliveLocked(p *acctPipeline) bool {
	if p.routeOnly {
		return false
	}
	for _, other := range c.pipelines {
		if other.alive && !other.routeOnly {
			return other == p
		}
	}
	return false
}

func (c *poolBatchCoord) anyAlivePeerHasWorkLocked(self *acctPipeline) bool {
	for _, other := range c.pipelines {
		if !other.alive || other == self || other.routeOnly {
			continue
		}
		if len(other.routed) > 0 || len(other.assigned) > 0 {
			return true
		}
	}
	if len(c.recycleQueue) > 0 && c.otherAliveCountLocked(self.member.SMTPAccountID) > 0 {
		return true
	}
	if c.strategy == domainsmtp.PoolFailover && len(c.failoverQueue) > 0 {
		for _, other := range c.pipelines {
			if other.alive && !other.routeOnly && other != self {
				return true
			}
		}
	}
	return false
}

func (c *poolBatchCoord) popRecycleLocked(p *acctPipeline) (queuedTarget, bool) {
	if len(c.recycleQueue) == 0 {
		return queuedTarget{}, false
	}
	allowSame := c.aliveCountLocked() == 1
	isTop := c.strategy != domainsmtp.PoolFailover || c.isHighestAliveLocked(p)
	for i, qt := range c.recycleQueue {
		if qt.excludeID == p.member.SMTPAccountID && !allowSame {
			continue
		}
		if !isTop && qt.excludeID == "" {
			continue
		}
		c.recycleQueue = append(c.recycleQueue[:i], c.recycleQueue[i+1:]...)
		return qt, true
	}
	return queuedTarget{}, false
}

func (c *poolBatchCoord) stealRoundRobinLocked(self *acctPipeline) (queuedTarget, bool) {
	if c.strategy != domainsmtp.PoolRoundRobin {
		return queuedTarget{}, false
	}
	var victim *acctPipeline
	for _, peer := range c.pipelines {
		if peer == self || !peer.alive || len(peer.assigned) == 0 {
			continue
		}
		if victim == nil || len(peer.assigned) > len(victim.assigned) {
			victim = peer
		}
	}
	if victim == nil {
		return queuedTarget{}, false
	}
	last := len(victim.assigned) - 1
	qt := victim.assigned[last]
	victim.assigned = victim.assigned[:last]
	return qt, true
}

func (c *poolBatchCoord) popNext(p *acctPipeline, ctx context.Context) (qt queuedTarget, waitCh <-chan struct{}, done bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.fatalErr != nil || ctx.Err() != nil || !p.alive {
		return queuedTarget{}, nil, true
	}
	if len(p.routed) > 0 {
		qt = p.routed[0]
		p.routed[0] = queuedTarget{}
		p.routed = p.routed[1:]
		c.inProgress++
		return qt, nil, false
	}
	if p.routeOnly {
		return queuedTarget{}, nil, true
	}
	if len(p.assigned) > 0 {
		qt = p.assigned[0]
		p.assigned[0] = queuedTarget{}
		p.assigned = p.assigned[1:]
		c.inProgress++
		return qt, nil, false
	}
	if c.strategy == domainsmtp.PoolFailover && len(c.failoverQueue) > 0 && c.isHighestAliveLocked(p) {
		qt = c.failoverQueue[0]
		c.failoverQueue[0] = queuedTarget{}
		c.failoverQueue = c.failoverQueue[1:]
		c.inProgress++
		return qt, nil, false
	}
	if rqt, ok := c.popRecycleLocked(p); ok {
		c.inProgress++
		return rqt, nil, false
	}
	if sqt, ok := c.stealRoundRobinLocked(p); ok {
		c.inProgress++
		return sqt, nil, false
	}
	if c.remaining == 0 {
		return queuedTarget{}, nil, true
	}
	if c.inProgress > 0 || c.anyAlivePeerHasWorkLocked(p) {
		return queuedTarget{}, c.wakeCh, false
	}
	return queuedTarget{}, nil, true
}

func (c *poolBatchCoord) markWorkerExited(p *acctPipeline) {
	c.mu.Lock()
	if p.activeWorkers > 0 {
		p.activeWorkers--
	}
	if p.activeWorkers <= 0 && p.alive {
		p.alive = false
		c.broadcastLocked()
	}
	c.mu.Unlock()
}

func (c *poolBatchCoord) finishTarget() {
	c.mu.Lock()
	if c.inProgress > 0 {
		c.inProgress--
	}
	if c.remaining > 0 {
		c.remaining--
	}
	c.broadcastLocked()
	c.mu.Unlock()
}

func (c *poolBatchCoord) requeueUnrouted(qt queuedTarget) {
	c.mu.Lock()
	if c.inProgress > 0 {
		c.inProgress--
	}
	c.recycleQueue = append(c.recycleQueue, qt)
	c.broadcastLocked()
	c.mu.Unlock()
}

func (c *poolBatchCoord) putBackCancelled(p *acctPipeline, qt queuedTarget) {
	c.mu.Lock()
	if c.inProgress > 0 {
		c.inProgress--
	}
	if qt.isRouted {
		p.routed = append([]queuedTarget{qt}, p.routed...)
	} else {
		p.assigned = append([]queuedTarget{qt}, p.assigned...)
	}
	c.broadcastLocked()
	c.mu.Unlock()
}

// retireWorker stops an unavailable account's pipeline:
// - Remaining unrouted targets are recycled to healthy pool peers.
// - Remaining org-routed targets are NEVER cross-account reassigned; they stay pending in DB.
func (c *poolBatchCoord) retireWorker(p *acctPipeline, current *queuedTarget) (droppedRouted int) {
	c.mu.Lock()
	if current != nil {
		if c.inProgress > 0 {
			c.inProgress--
		}
		if current.isRouted {
			c.skippedRouted[p.member.SMTPAccountID]++
			if c.remaining > 0 {
				c.remaining--
			}
			droppedRouted++
		} else {
			c.recycleQueue = append(c.recycleQueue, *current)
		}
	}
	if p.alive {
		p.alive = false
		if len(p.assigned) > 0 {
			c.recycleQueue = append(c.recycleQueue, p.assigned...)
			p.assigned = nil
		}
		if len(p.routed) > 0 {
			dropped := len(p.routed)
			c.skippedRouted[p.member.SMTPAccountID] += dropped
			c.remaining -= dropped
			if c.remaining < 0 {
				c.remaining = 0
			}
			droppedRouted += dropped
			p.routed = nil
		}
	}
	c.broadcastLocked()
	c.mu.Unlock()
	return droppedRouted
}

func (s *Service) sendPoolBatch(
	ctx context.Context, campaign store.Campaign, targets []store.CampaignTarget,
	jobID string, isCurated bool, scope *sendScope, sp *senderPool,
	checkCanContinue func(context.Context) error, touchJobIfDue func(context.Context),
) (int, int, error) {
	if err := checkCanContinue(ctx); err != nil {
		return 0, 0, err
	}
	noHealthy := fmt.Errorf("%w: 池内全部发件邮箱暂不可用（熔断或达上限），批次已暂停", ErrNoHealthySender)

	// Prefetch bounce suppression once per batch so workers avoid N per-email DB queries.
	if scope != nil && len(targets) > 0 {
		emails := make([]string, len(targets))
		for i, t := range targets {
			emails[i] = t.Email
		}
		if bm, berr := s.store.ListBouncedEmails(ctx, emails); berr == nil {
			scope.bounced = bm
			scope.bouncedLoaded = true
		}
	}

	// Snapshot healthy members ONCE before classifying targets to eliminate TOCTOU divergence
	// between routed classification and pipeline construction under concurrent campaigns.
	now := util.Now()
	healthy := make([]domainsmtp.PoolMember, 0, len(sp.pool.Members))
	healthyByID := make(map[string]bool, len(sp.pool.Members)+len(sp.routedOnly))
	for _, m := range sp.pool.Members {
		if av, _ := sp.health.Available(m, now); av {
			healthy = append(healthy, m)
			healthyByID[m.SMTPAccountID] = true
		}
	}
	healthyRoutedOnly := make(map[string]domainsmtp.PoolMember, len(sp.routedOnly))
	for id, m := range sp.routedOnly {
		if av, _ := sp.health.Available(m, now); av {
			healthyRoutedOnly[id] = m
			healthyByID[id] = true
		}
	}

	routedByAcct := map[string][]queuedTarget{}
	routedCounts := map[string]int{}
	initialSkippedRouted := map[string]int{}
	var unrouted []store.CampaignTarget
	totalRoutedRunnable := 0

	for _, t := range targets {
		if t.SendStatus != "" && t.SendStatus != string(domaincampaign.SendPending) {
			continue
		}
		unitPath := ""
		if t.OrgUnitID != "" && len(sp.routes) > 0 {
			var uerr error
			if unitPath, uerr = s.resolveUnitPath(ctx, t.OrgUnitID, scope); uerr != nil {
				return 0, 0, uerr
			}
		}
		if routedID, matched := sp.matchRoute(unitPath); matched {
			if healthyByID[routedID] {
				routedByAcct[routedID] = append(routedByAcct[routedID], queuedTarget{target: t, isRouted: true})
				routedCounts[routedID]++
				totalRoutedRunnable++
				continue
			}
			initialSkippedRouted[routedID]++
			continue
		}
		unrouted = append(unrouted, t)
	}

	if len(initialSkippedRouted) > 0 {
		parts := make([]string, 0, len(initialSkippedRouted))
		for id, cnt := range initialSkippedRouted {
			parts = append(parts, fmt.Sprintf("%s(%d)", sp.accountLabel(id), cnt))
		}
		slices.Sort(parts)
		logutil.Warnf("sender_pool: campaign %s held back org-routed pending targets for unavailable account(s): %s (strict route isolation, no cross-account fallback)",
			campaign.ID, strings.Join(parts, ", "))
	}

	if len(unrouted) == 0 && totalRoutedRunnable == 0 {
		skippedTotal := 0
		for _, n := range initialSkippedRouted {
			skippedTotal += n
		}
		if skippedTotal > 0 {
			return 0, 0, formatRoutedUnavailableError(sp, initialSkippedRouted, skippedTotal)
		}
		return 0, 0, nil
	}

	if len(unrouted) > 0 && len(healthy) == 0 {
		return 0, 0, noHealthy
	}

	var extraRouted []domainsmtp.PoolMember
	for id := range routedByAcct {
		if m, ok := healthyRoutedOnly[id]; ok {
			extraRouted = append(extraRouted, m)
		}
	}
	slices.SortFunc(extraRouted, func(a, b domainsmtp.PoolMember) int {
		return strings.Compare(a.SMTPAccountID, b.SMTPAccountID)
	})

	coord := newPoolBatchCoord(sp.pool.Strategy, healthy, extraRouted)
	for id, cnt := range initialSkippedRouted {
		coord.skippedRouted[id] = cnt
	}
	for id, q := range routedByAcct {
		if p := coord.byID[id]; p != nil {
			p.routed = q
		}
	}
	if len(unrouted) > 0 {
		if sp.pool.Strategy == domainsmtp.PoolFailover {
			coord.failoverQueue = make([]queuedTarget, len(unrouted))
			for i, t := range unrouted {
				coord.failoverQueue[i] = queuedTarget{target: t}
			}
		} else {
			assigned, overflow := partitionUnrouted(sp, unrouted, healthy, routedCounts, now)
			for id, q := range assigned {
				if p := coord.byID[id]; p != nil {
					p.assigned = q
				}
			}
			coord.recycleQueue = overflow
		}
	}
	coord.remaining = totalRoutedRunnable + len(unrouted)

	batchCtx, cancelBatch := context.WithCancel(ctx)
	defer cancelBatch()

	// Estimate potential concurrent workload per pipeline across assigned, org-routed,
	// and failover targets so PoolFailover and org-routed campaigns are not silently
	// serialized to 1 worker when effective interval is 0.
	pipeWorkEst := func(p *acctPipeline) int {
		if p.routeOnly {
			return len(p.routed)
		}
		n := len(p.assigned) + len(p.routed)
		if sp.pool.Strategy == domainsmtp.PoolFailover {
			n += len(coord.failoverQueue)
		}
		return n
	}

	isZeroInterval := func(m domainsmtp.PoolMember) bool {
		minDelay, maxDelay := PerEmailIntervalRange(campaign)
		return m.MinIntervalSec <= 0 && minDelay <= 0 && maxDelay <= 0
	}

	zeroIntervalPipes := 0
	for _, p := range coord.pipelines {
		if pipeWorkEst(p) > 1 && isZeroInterval(p.member) {
			zeroIntervalPipes++
		}
	}
	perZeroCap := batchSendConcurrency
	if zeroIntervalPipes > 0 {
		perZeroCap = min(batchSendConcurrency, max(1, (batchSendConcurrency*3)/zeroIntervalPipes))
	}

	var sentTotal, failedTotal atomic.Int64
	var wg sync.WaitGroup
	for _, p := range coord.pipelines {
		workers := 1
		if est := pipeWorkEst(p); est > 1 && isZeroInterval(p.member) {
			workers = min(perZeroCap, est)
		}
		p.activeWorkers = workers
		for range workers {
			wg.Add(1)
			go func(pipe *acctPipeline) {
				defer wg.Done()
				defer coord.markWorkerExited(pipe)
				s.runAccountPipeline(batchCtx, ctx, cancelBatch, campaign, jobID, scope, sp, coord, pipe, checkCanContinue, touchJobIfDue, &sentTotal, &failedTotal)
			}(p)
		}
	}
	wg.Wait()

	sent, failed := int(sentTotal.Load()), int(failedTotal.Load())
	coord.mu.Lock()
	fatal := coord.fatalErr
	rem := coord.remaining
	skippedMap := make(map[string]int, len(coord.skippedRouted))
	skippedTotal := 0
	for id, cnt := range coord.skippedRouted {
		skippedMap[id] = cnt
		skippedTotal += cnt
	}
	coord.mu.Unlock()

	if fatal != nil {
		return sent, failed, fatal
	}
	if err := ctx.Err(); err != nil {
		return sent, failed, err
	}
	if rem > 0 {
		return sent, failed, noHealthy
	}
	if skippedTotal > 0 && (isCurated || sent == 0) {
		return sent, failed, formatRoutedUnavailableError(sp, skippedMap, skippedTotal)
	}
	return sent, failed, nil
}

func (s *Service) runAccountPipeline(
	batchCtx, sendCtx context.Context, cancelBatch context.CancelFunc,
	campaign store.Campaign, jobID string, scope *sendScope, sp *senderPool,
	coord *poolBatchCoord, pipe *acctPipeline,
	checkCanContinue func(context.Context) error, touchJobIfDue func(context.Context),
	sentTotal, failedTotal *atomic.Int64,
) {
	member := pipe.member
	accountID := member.SMTPAccountID
	accountLabel := sp.accountLabel(accountID)

	for {
		if err := checkCanContinue(batchCtx); err != nil {
			if batchCtx.Err() == nil || sendCtx.Err() != nil {
				coord.recordFatal(err, cancelBatch)
			}
			return
		}
		qt, waitCh, done := coord.popNext(pipe, batchCtx)
		if done {
			return
		}
		if waitCh != nil {
			select {
			case <-batchCtx.Done():
				return
			case <-waitCh:
				continue
			}
		}

		// Re-check health/cap before sleeping for this account's own slot.
		if av, _ := sp.health.Available(member, util.Now()); !av {
			dropped := coord.retireWorker(pipe, &qt)
			if dropped > 0 {
				logutil.Warnf("sender_pool: routed smtp account %q (%s) unavailable; held back %d org-routed target(s) without cross-account fallback (campaign=%s)",
					accountLabel, accountID, dropped, campaign.ID)
			}
			return
		}

		interval := effectiveMemberInterval(member, campaign)
		lease, aerr := sp.health.acquireSlotLeaseWithTick(batchCtx, accountID, interval, func() error {
			touchJobIfDue(sendCtx)
			return checkCanContinue(batchCtx)
		})
		if aerr != nil {
			coord.putBackCancelled(pipe, qt)
			if batchCtx.Err() == nil || sendCtx.Err() != nil {
				coord.recordFatal(aerr, cancelBatch)
			}
			return
		}
		touchJobIfDue(sendCtx)
		if err := checkCanContinue(batchCtx); err != nil {
			lease.Release()
			coord.putBackCancelled(pipe, qt)
			if batchCtx.Err() == nil || sendCtx.Err() != nil {
				coord.recordFatal(err, cancelBatch)
			}
			return
		}

		// Re-check health/cap after waking up from cooldown before claiming DB target.
		if av, _ := sp.health.Available(member, util.Now()); !av {
			lease.Release()
			dropped := coord.retireWorker(pipe, &qt)
			if dropped > 0 {
				logutil.Warnf("sender_pool: routed smtp account %q (%s) became unavailable after cooldown; held back %d org-routed target(s) without cross-account fallback (campaign=%s)",
					accountLabel, accountID, dropped, campaign.ID)
			}
			return
		}

		claimed, claimErr := s.store.ClaimTargetSend(batchCtx, qt.target.ID, jobID)
		if claimErr != nil {
			lease.Release()
			coord.putBackCancelled(pipe, qt)
			if batchCtx.Err() == nil || sendCtx.Err() != nil {
				coord.recordFatal(claimErr, cancelBatch)
			}
			return
		}
		if !claimed {
			lease.Release()
			coord.finishTarget()
			continue
		}
		scope.markClaimedActive(qt.target.ID)

		releaseClaim := func() {
			scope.clearClaimedActive(qt.target.ID)
			_ = s.store.ReleaseTargetClaim(context.WithoutCancel(sendCtx), qt.target.ID, jobID)
		}
		touchClaim := func() error {
			if terr := s.store.TouchTargetClaim(context.WithoutCancel(sendCtx), qt.target.ID, jobID); errors.Is(terr, store.ErrTargetClaimLost) {
				return terr
			}
			return nil
		}

		reason := senderReasonStrategy
		if qt.isRouted {
			reason = senderReasonRoute
		}

		var (
			sendResult EmailSendResult
			err        error
			reuse      = qt.reuse
			attempt    = qt.attempt
			retired    bool
			handedOff  bool
		)
		for {
			scope.mu.Lock()
			scope.senderByTarget[qt.target.ID] = senderPick{id: accountID, reason: reason}
			scope.mu.Unlock()

			deliverCtx, cancelDeliver := context.WithTimeout(context.WithoutCancel(sendCtx), 5*time.Minute)
			sendResult, err = s.sendOneEmail(deliverCtx, campaign, qt.target, scope, reuse)
			cancelDeliver()

			if errors.Is(err, ErrNoHealthySender) {
				releaseClaim()
				lease.Release()
				dropped := coord.retireWorker(pipe, &qt)
				if dropped > 0 {
					logutil.Warnf("sender_pool: routed smtp account %q (%s) saturated/tripped during reserve; held back %d org-routed target(s) without cross-account fallback (campaign=%s)",
						accountLabel, accountID, dropped, campaign.ID)
				}
				retired = true
				break
			}

			var pre *mailer.PreDataError
			if err == nil || errors.Is(err, ErrTargetRemoved) || !errors.As(err, &pre) {
				break
			}

			stillAvailable, _ := sp.health.Available(member, util.Now())
			if qt.isRouted {
				// Strict org-unit routing: NEVER hand off a routed target to another account.
				if !stillAvailable {
					releaseClaim()
					dropped := coord.retireWorker(pipe, &qt)
					logutil.Warnf("sender_pool: routed smtp account %q (%s) tripped/capped after pre-DATA error (%v); held back %d org-routed target(s) without cross-account fallback (campaign=%s)",
						accountLabel, accountID, err, dropped, campaign.ID)
					retired = true
					break
				}
				if attempt > 0 {
					break
				}
				if serr := sleepCtx(batchCtx, preDataRetryBackoff); serr != nil {
					releaseClaim()
					coord.putBackCancelled(pipe, qt)
					if batchCtx.Err() == nil || sendCtx.Err() != nil {
						coord.recordFatal(serr, cancelBatch)
					}
					return
				}
				if terr := touchClaim(); terr != nil {
					releaseClaim()
					coord.finishTarget()
					handedOff = true
					break
				}
				prev := sendResult
				reuse = &prev
				attempt++
				continue
			}

			// Unrouted pool target: fail over to another alive peer on attempt 0 if available.
			if attempt == 0 {
				coord.mu.Lock()
				hasOther := coord.otherAliveCountLocked(accountID) > 0
				coord.mu.Unlock()
				if hasOther {
					releaseClaim()
					prev := sendResult
					logutil.Warnf("sender_pool: campaign %s target %s pre-DATA failover away from smtp account %q (%s): %v",
						campaign.ID, qt.target.Email, accountLabel, accountID, err)
					coord.requeueUnrouted(queuedTarget{
						target:    qt.target,
						isRouted:  false,
						excludeID: accountID,
						attempt:   1,
						reuse:     &prev,
					})
					handedOff = true
					if !stillAvailable {
						dropped := coord.retireWorker(pipe, nil)
						if dropped > 0 {
							logutil.Warnf("sender_pool: smtp account %q (%s) tripped after failover; held back %d org-routed target(s) (campaign=%s)",
								accountLabel, accountID, dropped, campaign.ID)
						}
						retired = true
					}
					break
				}
			}

			if !stillAvailable {
				releaseClaim()
				dropped := coord.retireWorker(pipe, &qt)
				if dropped > 0 {
					logutil.Warnf("sender_pool: smtp account %q (%s) tripped with no peers; held back %d org-routed target(s) (campaign=%s)",
						accountLabel, accountID, dropped, campaign.ID)
				}
				retired = true
				break
			}
			if attempt > 0 {
				break
			}
			if serr := sleepCtx(batchCtx, preDataRetryBackoff); serr != nil {
				releaseClaim()
				coord.putBackCancelled(pipe, qt)
				if batchCtx.Err() == nil || sendCtx.Err() != nil {
					coord.recordFatal(serr, cancelBatch)
				}
				return
			}
			if terr := touchClaim(); terr != nil {
				releaseClaim()
				coord.finishTarget()
				handedOff = true
				break
			}
			prev := sendResult
			reuse = &prev
			attempt++
		}

		if retired {
			return
		}
		if handedOff {
			continue
		}

		outcome := buildTargetOutcome(campaign.ID, qt.target, jobID, "send", "发送成功", sendResult, err)
		persistCtx, cancelPersist := context.WithTimeout(context.WithoutCancel(sendCtx), 10*time.Second)
		recorded, recordErr := s.store.RecordTargetOutcome(persistCtx, outcome)
		if recordErr != nil {
			cancelPersist()
			logutil.Errorf("RecordTargetOutcome campaign=%s target=%s: %v", campaign.ID, qt.target.ID, recordErr)
			failedTotal.Add(1)
			coord.finishTarget()
			continue
		}
		if !recorded {
			if _, rerr := s.RevokeTargetLinks(persistCtx, campaign.ID, []string{qt.target.ID}); rerr != nil {
				logutil.Errorf("RevokeTargetLinks(withdrawn batch) campaign=%s target=%s: %v", campaign.ID, qt.target.ID, rerr)
			}
			cancelPersist()
			coord.finishTarget()
			continue
		}
		cancelPersist()
		if outcome.Status == domaincampaign.SendSent {
			sentTotal.Add(1)
		} else {
			failedTotal.Add(1)
		}
		coord.finishTarget()
	}
}
