package campaign

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/netip"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"fishtool/internal/doctime"
	domaincampaign "fishtool/internal/domain/campaign"
	domaintracking "fishtool/internal/domain/tracking"
	"fishtool/internal/geoip"
	"fishtool/internal/logutil"
	"fishtool/internal/redact"
	"fishtool/internal/store"
	"fishtool/internal/util"
	"fishtool/pkg/apperr"
	"fishtool/pkg/i18n"
	"fishtool/pkg/msg"
)

const (
	warRoomStageCap = 5000
	warRoomFeedCap  = 50
)

var warRoomSignalTypes = [...]string{
	string(domaintracking.EventEmailSent), string(domaintracking.EventEmailOpened), string(domaintracking.EventLinkClicked),
	string(domaintracking.EventQRScanned), string(domaintracking.EventPageLinkClicked), string(domaintracking.EventFileDownloaded),
	string(domaintracking.EventFormSubmitted), string(domaintracking.EventFlowCompleted), string(domaintracking.EventPayloadExecuted),
}

func warRoomTern[T any](cond bool, a, b T) T {
	if cond {
		return a
	}
	return b
}

func runWarRoomQuery[T any](wg *sync.WaitGroup, sem chan struct{}, cid, name string, dst *T, fallback T, fn func() (T, error)) {
	wg.Add(1)
	go func() {
		defer wg.Done()
		sem <- struct{}{}
		defer func() { <-sem }()
		if v, err := fn(); err != nil {
			logutil.Warnf("war_room(%s): %s: %v", cid, name, err)
			*dst = fallback
		} else {
			*dst = v
		}
	}()
}

func memoGet[K comparable, V any](cache map[K]V, k K, compute func(K) V) V {
	if v, ok := cache[k]; ok {
		return v
	}
	v := compute(k)
	cache[k] = v
	return v
}

type warRoomRepository interface {
	ReportStore
	ListTargetIdentities(ctx context.Context, campaignID string) (map[string]store.TargetIdentity, error)
	ListCampaignSendJobs(ctx context.Context, campaignID string, page, pageSize int) ([]store.CampaignSendJob, int, error)
}

// BuildWarRoom aggregates real-time campaign telemetry (funnel, risk metrics,
// timeline, department breakdown, geo regions, device OS mix, send waves, shield
// drops, and masked live feed) in parallel.
func (s *Service) BuildWarRoom(ctx context.Context, cid string) (domaincampaign.CampaignWarRoomResponse, error) {
	repo, ok := s.store.(warRoomRepository)
	if !ok {
		return domaincampaign.CampaignWarRoomResponse{}, apperr.NewInternal("war room repository unavailable", errors.New("store does not implement warRoomRepository"))
	}
	c, err := repo.GetCampaign(ctx, cid)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return domaincampaign.CampaignWarRoomResponse{}, apperr.NewKey(apperr.ErrNotFound, msg.M("campaign.not_found", nil))
		}
		return domaincampaign.CampaignWarRoomResponse{}, apperr.NewInternal("war room get campaign", err)
	}
	type jobsSnap struct {
		list  []store.CampaignSendJob
		total int
	}
	var (
		orgStats    []store.OrgUnitStat
		batches     [len(warRoomSignalTypes)][]store.CampaignEvent
		identities  map[string]store.TargetIdentity
		jobsRes     jobsSnap
		jobSummary  store.CampaignSendJobSummary
		hasJobSum   bool
		sqlAgg      store.WarRoomSQLAggregates
		hasSQLAgg   bool
		dayCounts   []store.StageDayCount
		dropCounts  map[string]int
		extents     map[string]store.EventExtent
		wg          sync.WaitGroup
	)
	sem := make(chan struct{}, 4)
	runWarRoomQuery(&wg, sem, cid, "GetCampaignOrgUnitStats", &orgStats, nil, func() ([]store.OrgUnitStat, error) { return repo.GetCampaignOrgUnitStats(ctx, cid) })
	runWarRoomQuery(&wg, sem, cid, "ListTargetIdentities", &identities, map[string]store.TargetIdentity{}, func() (map[string]store.TargetIdentity, error) { return repo.ListTargetIdentities(ctx, cid) })
	runWarRoomQuery(&wg, sem, cid, "CampaignFirstTouchByDay", &dayCounts, nil, func() ([]store.StageDayCount, error) { return repo.CampaignFirstTouchByDay(ctx, cid) })
	runWarRoomQuery(&wg, sem, cid, "CountDropEventsByKind", &dropCounts, map[string]int{}, func() (map[string]int, error) { return repo.CountDropEventsByKind(ctx, cid) })
	runWarRoomQuery(&wg, sem, cid, "CampaignEventExtents", &extents, map[string]store.EventExtent{}, func() (map[string]store.EventExtent, error) { return repo.CampaignEventExtents(ctx, cid) })
	jobSumRepo, canJobSum := repo.(interface {
		GetCampaignSendJobSummary(ctx context.Context, campaignID string) (store.CampaignSendJobSummary, error)
	})
	if canJobSum {
		runWarRoomQuery(&wg, sem, cid, "GetCampaignSendJobSummary", &jobSummary, store.CampaignSendJobSummary{}, func() (store.CampaignSendJobSummary, error) {
			sum, err := jobSumRepo.GetCampaignSendJobSummary(ctx, cid)
			if err == nil {
				hasJobSum = true
			}
			return sum, err
		})
	}
	jobPageSize := 50
	if canJobSum {
		jobPageSize = 8
	}
	runWarRoomQuery(&wg, sem, cid, "ListCampaignSendJobs", &jobsRes, jobsSnap{}, func() (jobsSnap, error) {
		l, n, e := repo.ListCampaignSendJobs(ctx, cid, 1, jobPageSize)
		return jobsSnap{l, n}, e
	})
	if aggRepo, ok := repo.(interface {
		GetCampaignWarRoomAggregates(ctx context.Context, campaignID string) (store.WarRoomSQLAggregates, error)
	}); ok {
		runWarRoomQuery(&wg, sem, cid, "GetCampaignWarRoomAggregates", &sqlAgg, store.WarRoomSQLAggregates{}, func() (store.WarRoomSQLAggregates, error) {
			agg, err := aggRepo.GetCampaignWarRoomAggregates(ctx, cid)
			if err == nil {
				hasSQLAgg = true
			}
			return agg, err
		})
	}
	fastRecent, hasFastRecent := repo.(interface {
		ListRecentCampaignEventsByType(ctx context.Context, campaignID, eventType string, limit int) ([]store.CampaignEvent, error)
	})
	for idx, evType := range warRoomSignalTypes {
		i, et := idx, evType
		runWarRoomQuery(&wg, sem, cid, "ListCampaignEventsByType("+et+")", &batches[i], nil, func() ([]store.CampaignEvent, error) {
			if hasFastRecent {
				return fastRecent.ListRecentCampaignEventsByType(ctx, cid, et, warRoomStageCap)
			}
			b, _, e := repo.ListCampaignEventsByType(ctx, cid, et, 1, warRoomStageCap)
			return b, e
		})
	}
	funnel, funnelErr := repo.GetCampaignFunnel(ctx, cid)
	wg.Wait()
	if funnelErr != nil {
		return domaincampaign.CampaignWarRoomResponse{}, apperr.NewInternal("war room funnel", funnelErr)
	}
	events := slices.Concat(batches[:]...)
	slices.SortFunc(events, func(a, b store.CampaignEvent) int {
		return cmp.Or(b.CreatedAt.Time.Compare(a.CreatedAt.Time), cmp.Compare(b.ID, a.ID))
	})
	isEN, loc, now, startedAt := i18n.Lang(ctx) == i18n.EN, util.Location(), util.Now(), extents[string(domaintracking.EventEmailSent)].First
	if hasJobSum && jobSummary.EarliestStartedAt.Valid() && (!startedAt.Valid() || jobSummary.EarliestStartedAt.Before(startedAt)) {
		startedAt = jobSummary.EarliestStartedAt
	}
	for _, j := range jobsRes.list {
		if j.StartedAt.Valid() && (!startedAt.Valid() || j.StartedAt.Before(startedAt)) {
			startedAt = j.StartedAt
		}
	}
	if !startedAt.Valid() && c.Status != string(domaincampaign.StatusDraft) {
		startedAt = c.CreatedAt
	}
	denom := warRoomTern(funnel.Sent > 0, funnel.Sent, funnel.TargetTotal)
	openRate, clickRate, downloadRate, submitRate, qrRate := wrPct1(funnel.Opened, denom), wrPct1(funnel.Clicked, denom), wrPct1(funnel.Downloaded, denom), wrPct1(funnel.Submitted, denom), wrPct1(funnel.QRScanned, denom)
	firstSent, firstClick, firstSubmit := make(map[string]time.Time, max(funnel.Sent, len(identities))), make(map[string]time.Time, max(funnel.Clicked, 16)), make(map[string]time.Time, max(funnel.Submitted, 16))
	payloadTargets, osCounts, osSeen, geoAgg := map[string]bool{}, make(map[string]int, 8), make(map[string]bool, max(funnel.Clicked, 16)), make(map[string]*domaincampaign.WarRoomGeoRegion, 16)
	type uaPair struct{ os, browser string }
	uaCache, geoCache, scannerInEvents := make(map[string]uaPair, 32), make(map[string]geoip.Location, 64), 0
	parseUA := func(raw string) uaPair { o, b := parseWarRoomUA(raw); return uaPair{o, b} }
	lookupGeo := func(ip string) geoip.Location {
		if s.geoIP == nil {
			return geoip.Location{}
		}
		return s.geoIP.Lookup(ip)
	}
	setEarliest := func(m map[string]time.Time, tid string, ts time.Time) {
		if prev, ok := m[tid]; !ok || ts.Before(prev) {
			m[tid] = ts
		}
	}
	liveFeed := make([]domaincampaign.WarRoomFeedItem, 0, warRoomFeedCap)
	for i := range events {
		ev := &events[i]
		if ev.InvalidTokenSuspected != 0 {
			continue
		}
		if !hasSQLAgg {
			if ev.ScannerSuspected == 1 {
				scannerInEvents++
			}
			if ev.CreatedAt.Valid() {
				ts := ev.CreatedAt.Time
				switch {
				case ev.EventType == string(domaintracking.EventEmailSent):
					setEarliest(firstSent, ev.TargetID, ts)
				case ev.ScannerSuspected == 0 && (ev.EventType == string(domaintracking.EventLinkClicked) || ev.EventType == string(domaintracking.EventQRScanned)):
					setEarliest(firstClick, ev.TargetID, ts)
				case ev.ScannerSuspected == 0 && ev.EventType == string(domaintracking.EventFormSubmitted):
					setEarliest(firstSubmit, ev.TargetID, ts)
				}
			}
			if ev.ScannerSuspected == 0 && ev.EventType == string(domaintracking.EventPayloadExecuted) && ev.TargetID != "" {
				payloadTargets[ev.TargetID] = true
			}
		}
		if ev.EventType == string(domaintracking.EventEmailSent) {
			continue
		}
		needFeed, nonOpenHuman := len(liveFeed) < warRoomFeedCap, !hasSQLAgg && ev.ScannerSuspected == 0 && ev.EventType != string(domaintracking.EventEmailOpened)
		countOS, ua, locationLabel := nonOpenHuman && ev.UserAgent != "" && ev.TargetID != "" && !osSeen[ev.TargetID], uaPair{}, ""
		if countOS || needFeed {
			ua = memoGet(uaCache, ev.UserAgent, parseUA)
		}
		if countOS {
			osSeen[ev.TargetID], osCounts[ua.os] = true, osCounts[ua.os]+1
		}
		if ev.IP != "" && (needFeed || nonOpenHuman) {
			gl := memoGet(geoCache, ev.IP, lookupGeo)
			if needFeed {
				locationLabel = formatCompactGeo(gl.Country, gl.Province, gl.City, gl.District, gl.Zone, gl.Display, gl.Private, isEN)
			}
			if nonOpenHuman {
				rk, rl := classifyGeoBucket(gl.Country, gl.Province, gl.City, gl.Zone, gl.Display, gl.Private, isEN)
				agg, ok := geoAgg[rk]
				if !ok {
					agg = &domaincampaign.WarRoomGeoRegion{Region: rl, Country: gl.Country, Province: gl.Province, City: gl.City, IsPrivate: gl.Private, IsZone: gl.Zone != ""}
					geoAgg[rk] = agg
				}
				agg.Hits++
				if ev.EventType == string(domaintracking.EventLinkClicked) || ev.EventType == string(domaintracking.EventQRScanned) {
					agg.Clicks++
				} else if ev.EventType == string(domaintracking.EventFormSubmitted) {
					agg.Submits++
				}
			}
		}
		if needFeed {
			ident := identities[ev.TargetID]
			liveFeed = append(liveFeed, domaincampaign.WarRoomFeedItem{
				ID: ev.ID, EventType: ev.EventType, Detail: extractFeedDetail(ev.EventType, ev.MetadataJSON),
				TargetMasked: maskTargetIdentity(ident.DisplayName, ident.Email, ev.TargetID),
				TargetLabel:  cmp.Or(strings.TrimSpace(ident.DisplayName), strings.TrimSpace(ident.Email), wrShortID(ev.TargetID)),
				Department:   cmp.Or(strings.TrimSpace(ident.Department), strings.TrimSpace(ident.Company)),
				IPMasked:     maskIPAddress(ev.IP), IP: ev.IP, Location: locationLabel, OS: ua.os, Browser: ua.browser, ScannerSuspected: ev.ScannerSuspected == 1, CreatedAt: ev.CreatedAt,
			})
		}
		if hasSQLAgg && len(liveFeed) >= warRoomFeedCap {
			break
		}
	}
	payloadExecuted := len(payloadTargets)
	var medianClickSec, medianSubmitSec int
	if hasSQLAgg {
		payloadExecuted = sqlAgg.PayloadExecuted
		scannerInEvents = sqlAgg.ScannerInEvents
		medianClickSec, medianSubmitSec = medianTimingDeltas(sqlAgg.TargetTimings)
		uaList := sqlAgg.NonOpenUAs
		if len(uaList) == 0 {
			uaList = sqlAgg.OpenFallbackUAs
		}
		for _, rawUA := range uaList {
			os := memoGet(uaCache, rawUA, parseUA).os
			osCounts[os]++
		}
		for _, ipRow := range sqlAgg.IPStats {
			gl := memoGet(geoCache, ipRow.IP, lookupGeo)
			rk, rl := classifyGeoBucket(gl.Country, gl.Province, gl.City, gl.Zone, gl.Display, gl.Private, isEN)
			agg, ok := geoAgg[rk]
			if !ok {
				agg = &domaincampaign.WarRoomGeoRegion{Region: rl, Country: gl.Country, Province: gl.Province, City: gl.City, IsPrivate: gl.Private, IsZone: gl.Zone != ""}
				geoAgg[rk] = agg
			}
			agg.Hits += ipRow.Hits
			agg.Clicks += ipRow.Clicks
			agg.Submits += ipRow.Submits
		}
	} else {
		if len(osCounts) == 0 {
			for i := range events {
				if ev := &events[i]; ev.ScannerSuspected == 0 && ev.InvalidTokenSuspected == 0 && ev.EventType == string(domaintracking.EventEmailOpened) && ev.UserAgent != "" && ev.TargetID != "" && !osSeen[ev.TargetID] {
					os := memoGet(uaCache, ev.UserAgent, parseUA).os
					osSeen[ev.TargetID], osCounts[os] = true, osCounts[os]+1
				}
			}
		}
		medianClickSec = medianPositiveDeltaSeconds(firstSent, firstClick)
		medianSubmitSec = medianPositiveDeltaSeconds(firstSent, firstSubmit)
	}
	tlMode, timeline := buildWarRoomTimeline(events, dayCounts, now, loc)
	var geoStatus geoip.Status
	if s.geoIP != nil {
		geoStatus = s.geoIP.Status()
	}
	var waves domaincampaign.WarRoomWaves
	if hasJobSum {
		waves = buildWarRoomWavesFromSummary(jobSummary, jobsRes.list)
	} else {
		waves = buildWarRoomWaves(jobsRes.list, jobsRes.total)
	}
	return domaincampaign.CampaignWarRoomResponse{
		Campaign: domaincampaign.WarRoomCampaignMeta{
			ID: c.ID, Name: c.Name, OrgName: c.OrgName, Status: c.Status,
			SiteName: c.SiteServiceName, TemplateName: c.EmailTemplateName, TargetCount: c.TargetCount,
			CreatedAt: c.CreatedAt, StartedAt: startedAt, ScheduledAt: c.ScheduledAt, ServerNow: doctime.New(now),
		},
		Funnel: funnel,
		Metrics: domaincampaign.WarRoomMetrics{
			RiskIndex: clampRisk(submitRate, clickRate, openRate), DeliveryPct: wrPct1(funnel.Sent, funnel.TargetTotal),
			OpenRate: openRate, ClickRate: clickRate, DownloadRate: downloadRate, SubmitRate: submitRate, QRRate: qrRate,
			Downloaded: funnel.Downloaded, PayloadExecuted: payloadExecuted,
			MedianTimeToClick:  medianClickSec,
			MedianTimeToSubmit: medianSubmitSec,
		},
		TimelineMode: tlMode, Timeline: timeline, Departments: buildWarRoomDepartments(ctx, orgStats),
		GeoIPInstalled: geoStatus.Installed, IntranetZoneCount: len(geoStatus.IntranetZones), GeoRegions: buildWarRoomGeoRegions(geoAgg),
		Devices: buildWarRoomDevices(osCounts), Waves: waves,
		Shield: buildWarRoomShield(dropCounts, scannerInEvents), LiveFeed: liveFeed,
	}, nil
}

func wrRoundPct(n, d int) float64 {
	return warRoomTern(d <= 0 || n <= 0, 0.0, math.Round(float64(n)*1000/float64(d))/10)
}
func wrPct1(n, d int) float64 { return min(wrRoundPct(n, d), 100) }
func clampRisk(sr, cr, or float64) int {
	return min(max(int(math.Round(sr*1.45+cr*0.45+or*0.10)), 0), 100)
}
func wrShortID(id string) string { return id[:min(len(id), 8)] }

func buildWarRoomDepartments(ctx context.Context, orgStats []store.OrgUnitStat) []domaincampaign.WarRoomDepartmentRow {
	out, unassigned := make([]domaincampaign.WarRoomDepartmentRow, 0, len(orgStats)), i18n.T(ctx, "report.unassigned")
	for _, s := range orgStats {
		d := warRoomTern(s.Sent > 0, s.Sent, s.Targets)
		cr, sr, or := wrPct1(s.Clicked, d), wrPct1(s.Submitted, d), wrPct1(s.Opened, d)
		name := cmp.Or(strings.TrimSpace(s.Department), strings.TrimSpace(s.Path), strings.TrimSpace(s.Company), unassigned)
		out = append(out, domaincampaign.WarRoomDepartmentRow{OrgUnitID: s.OrgUnitID, Name: name, Path: s.Path, Targets: s.Targets, Sent: s.Sent, Opened: s.Opened, Clicked: s.Clicked, Submitted: s.Submitted, ClickRate: cr, SubmitRate: sr, RiskScore: clampRisk(sr, cr, or)})
	}
	slices.SortFunc(out, func(a, b domaincampaign.WarRoomDepartmentRow) int {
		return cmp.Or(cmp.Compare(b.SubmitRate, a.SubmitRate), cmp.Compare(b.ClickRate, a.ClickRate), cmp.Compare(b.Submitted, a.Submitted), cmp.Compare(b.Targets, a.Targets))
	})
	return out[:min(len(out), 10)]
}

func buildWarRoomGeoRegions(geoAgg map[string]*domaincampaign.WarRoomGeoRegion) []domaincampaign.WarRoomGeoRegion {
	out := make([]domaincampaign.WarRoomGeoRegion, 0, len(geoAgg))
	for _, g := range geoAgg {
		out = append(out, *g)
	}
	slices.SortFunc(out, func(a, b domaincampaign.WarRoomGeoRegion) int {
		return cmp.Or(cmp.Compare(b.Hits, a.Hits), cmp.Compare(b.Submits, a.Submits), cmp.Compare(a.Region, b.Region))
	})
	return out[:min(len(out), 8)]
}

func buildWarRoomDevices(osCounts map[string]int) []domaincampaign.WarRoomDeviceStat {
	total, out := 0, make([]domaincampaign.WarRoomDeviceStat, 0, len(osCounts))
	for _, cnt := range osCounts {
		total += cnt
	}
	for o, cnt := range osCounts {
		out = append(out, domaincampaign.WarRoomDeviceStat{OS: o, Count: cnt, Pct: wrPct1(cnt, total)})
	}
	slices.SortFunc(out, func(a, b domaincampaign.WarRoomDeviceStat) int {
		return cmp.Or(cmp.Compare(b.Count, a.Count), cmp.Compare(a.OS, b.OS))
	})
	return out
}

func buildWarRoomWavesFromSummary(sum store.CampaignSendJobSummary, recent []store.CampaignSendJob) domaincampaign.WarRoomWaves {
	w := domaincampaign.WarRoomWaves{
		TotalJobs:     sum.Total,
		RunningJobs:   sum.Running,
		PendingJobs:   sum.Pending,
		SucceededJobs: sum.Succeeded,
		FailedJobs:    sum.Failed,
		NextRunAt:     sum.NextRunAt,
		RecentJobs:    make([]domaincampaign.WarRoomWaveJob, 0, min(len(recent), 8)),
	}
	for _, j := range recent {
		if len(w.RecentJobs) >= 8 {
			break
		}
		w.RecentJobs = append(w.RecentJobs, domaincampaign.WarRoomWaveJob{ID: j.ID, BatchNo: j.BatchNo, Kind: j.Kind, Status: j.Status, SentCount: j.SentCount, FailedCount: j.FailedCount, RunAt: j.RunAt})
	}
	return w
}

func buildWarRoomWaves(jobs []store.CampaignSendJob, totalJobs int) domaincampaign.WarRoomWaves {
	w := domaincampaign.WarRoomWaves{TotalJobs: totalJobs, RecentJobs: make([]domaincampaign.WarRoomWaveJob, 0, min(len(jobs), 8))}
	for _, j := range jobs {
		switch j.Status {
		case string(domaincampaign.JobRunning):
			w.RunningJobs++
		case string(domaincampaign.JobPending):
			w.PendingJobs++
			if j.RunAt.Valid() && (!w.NextRunAt.Valid() || j.RunAt.Before(w.NextRunAt)) {
				w.NextRunAt = j.RunAt
			}
		case string(domaincampaign.JobSucceeded):
			w.SucceededJobs++
		case string(domaincampaign.JobFailed):
			w.FailedJobs++
		}
		if len(w.RecentJobs) < 8 {
			w.RecentJobs = append(w.RecentJobs, domaincampaign.WarRoomWaveJob{ID: j.ID, BatchNo: j.BatchNo, Kind: j.Kind, Status: j.Status, SentCount: j.SentCount, FailedCount: j.FailedCount, RunAt: j.RunAt})
		}
	}
	return w
}

func buildWarRoomShield(drops map[string]int, scannerInEvents int) domaincampaign.WarRoomShield {
	sc, dup, blk, inv, sum := max(drops[domaintracking.DropScanner], scannerInEvents), drops[domaintracking.DropDuplicateSubmit], drops[domaintracking.DropEmailBlocked], drops[domaintracking.DropInvalidToken], 0
	for _, v := range drops {
		sum += v
	}
	other := sum - drops[domaintracking.DropScanner] - dup - blk - inv
	return domaincampaign.WarRoomShield{ScannerFiltered: sc, DuplicateDropped: dup, BlockedEmailDrop: blk, InvalidTokenDrop: inv, OtherDropped: other, TotalShielded: sc + dup + blk + inv + other}
}

func incTimeline(pt *domaincampaign.WarRoomTimelinePoint, kind string, delta int) {
	switch kind {
	case "sent", string(domaintracking.EventEmailSent):
		pt.Sent += delta
	case "opened", string(domaintracking.EventEmailOpened):
		pt.Opened += delta
	case "clicked", string(domaintracking.EventLinkClicked), string(domaintracking.EventQRScanned):
		pt.Clicked += delta
	case "submitted", string(domaintracking.EventFormSubmitted):
		pt.Submitted += delta
	}
}

func buildWarRoomTimeline(events []store.CampaignEvent, dayCounts []store.StageDayCount, now time.Time, loc *time.Location) (string, []domaincampaign.WarRoomTimelinePoint) {
	var minT, maxT time.Time
	for _, ev := range events {
		if ev.CreatedAt.Valid() {
			t := ev.CreatedAt.Time.In(loc)
			if minT.IsZero() || t.Before(minT) {
				minT = t
			}
			if maxT.IsZero() || t.After(maxT) {
				maxT = t
			}
		}
	}
	if !minT.IsZero() && maxT.Sub(minT) > 48*time.Hour && len(dayCounts) > 0 {
		byDay := map[string]*domaincampaign.WarRoomTimelinePoint{}
		for _, dc := range dayCounts {
			pt, ok := byDay[dc.Day]
			if !ok {
				parsed, _ := time.ParseInLocation("2006-01-02", dc.Day, loc)
				pt = &domaincampaign.WarRoomTimelinePoint{Label: warRoomTern(len(dc.Day) == 10, dc.Day[min(5, len(dc.Day)):], dc.Day), At: doctime.New(parsed)}
				byDay[dc.Day] = pt
			}
			incTimeline(pt, dc.Stage, dc.Count)
		}
		out := make([]domaincampaign.WarRoomTimelinePoint, 0, len(byDay))
		for _, pt := range byDay {
			out = append(out, *pt)
		}
		slices.SortFunc(out, func(a, b domaincampaign.WarRoomTimelinePoint) int { return a.At.Time.Compare(b.At.Time) })
		return "1d", out[max(len(out)-30, 0):]
	}
	is5m := minT.IsZero() || maxT.Sub(minT) <= 3*time.Hour
	mode, step, n := warRoomTern(is5m, "5m", "1h"), warRoomTern(is5m, 5*time.Minute, time.Hour), 24
	end := warRoomTern(!maxT.IsZero() && now.Sub(maxT) > time.Duration(n)*step, maxT, now.In(loc)).Truncate(step)
	start, points := end.Add(-time.Duration(n-1)*step), make([]domaincampaign.WarRoomTimelinePoint, n)
	for i := range points {
		bt := start.Add(time.Duration(i) * step)
		points[i] = domaincampaign.WarRoomTimelinePoint{Label: bt.Format("15:04"), At: doctime.New(bt)}
	}
	for _, ev := range events {
		if ev.CreatedAt.Valid() && ev.ScannerSuspected == 0 && ev.InvalidTokenSuspected == 0 {
			if idx := int(ev.CreatedAt.Time.In(loc).Truncate(step).Sub(start) / step); idx >= 0 && idx < n {
				incTimeline(&points[idx], ev.EventType, 1)
			}
		}
	}
	return mode, points
}

func medianIntSlice(vals []int) int {
	if len(vals) == 0 {
		return 0
	}
	sort.Ints(vals)
	mid := len(vals) / 2
	if len(vals)%2 == 1 {
		return vals[mid]
	}
	return (vals[mid-1] + vals[mid]) / 2
}

func medianTimingDeltas(rows []store.WarRoomTargetTiming) (int, int) {
	clickDeltas := make([]int, 0, len(rows))
	submitDeltas := make([]int, 0, len(rows))
	for _, r := range rows {
		if !r.SentAt.Valid() {
			continue
		}
		if r.FirstClick.Valid() {
			if sec := int(r.FirstClick.Time.Sub(r.SentAt.Time).Seconds()); sec >= 0 {
				clickDeltas = append(clickDeltas, sec)
			}
		}
		if r.FirstSubmit.Valid() {
			if sec := int(r.FirstSubmit.Time.Sub(r.SentAt.Time).Seconds()); sec >= 0 {
				submitDeltas = append(submitDeltas, sec)
			}
		}
	}
	return medianIntSlice(clickDeltas), medianIntSlice(submitDeltas)
}

func medianPositiveDeltaSeconds(sentMap, actionMap map[string]time.Time) int {
	deltas := make([]int, 0, len(actionMap))
	for tid, actAt := range actionMap {
		if sentAt, ok := sentMap[tid]; ok {
			if sec := int(actAt.Sub(sentAt).Seconds()); sec >= 0 {
				deltas = append(deltas, sec)
			}
		}
	}
	return medianIntSlice(deltas)
}

var warRoomDetailRedactOpts = redact.Options{
	ExactKeys:         []string{"t", "preview", "state", "ref"},
	PathTokenPrefixes: []string{"/o/", "/r/", "/qr/", "/flow/", "/c/", "/q/", "/sso/"},
	Strict:            true,
}

func extractFeedDetail(eventType, metadataJSON string) string {
	var meta map[string]any
	if (eventType != string(domaintracking.EventPageLinkClicked) && eventType != string(domaintracking.EventFileDownloaded)) ||
		strings.TrimSpace(metadataJSON) == "" || strings.TrimSpace(metadataJSON) == "{}" || json.Unmarshal([]byte(metadataJSON), &meta) != nil {
		return ""
	}
	for _, k := range []string{"label", "file_name", "text", "href"} {
		if s, _ := meta[k].(string); strings.TrimSpace(s) != "" {
			s = strings.TrimSpace(s)
			if k == "href" || strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://") || strings.HasPrefix(s, "/") {
				s = redact.ScrubReferer(s, warRoomDetailRedactOpts, nil)
			}
			if r := []rune(s); len(r) > 64 {
				return string(r[:64]) + "…"
			}
			return s
		}
	}
	return ""
}

func maskTargetIdentity(displayName, email, fallbackID string) string {
	if name := strings.TrimSpace(displayName); name != "" {
		r := []rune(name)
		return warRoomTern(len(r) <= 2, string(r[0])+"*", string(r[0])+strings.Repeat("*", min(max(len(r)-2, 0), 3))+string(r[len(r)-1]))
	}
	if addr := strings.TrimSpace(email); addr != "" {
		if at := strings.IndexByte(addr, '@'); at > 0 {
			local := []rune(addr[:at])
			return string(local[:warRoomTern(len(local) <= 2, 1, 2)]) + "***" + addr[at:]
		}
		return "***"
	}
	return wrShortID(fallbackID)
}

func maskIPAddress(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	addr, err := netip.ParseAddr(s)
	if err != nil {
		return "***"
	}
	if addr = addr.Unmap(); addr.Is4() {
		b := addr.As4()
		return fmt.Sprintf("%d.%d.*.*", b[0], b[1])
	}
	if parts := strings.Split(addr.String(), ":"); len(parts) >= 2 {
		return parts[0] + ":" + parts[1] + ":*:*"
	}
	return "*:*"
}

type uaRule struct {
	label  string
	tokens []string
}

var (
	uaOSRules      = []uaRule{{"iOS", []string{"iphone", "ipad", "cpu os"}}, {"Android", []string{"android"}}, {"Windows", []string{"windows"}}, {"macOS", []string{"mac os x", "macintosh"}}, {"Linux", []string{"linux"}}}
	uaBrowserRules = []uaRule{{"WeCom", []string{"wxwork"}}, {"WeChat", []string{"micromessenger"}}, {"DingTalk", []string{"dingtalk"}}, {"Feishu", []string{"lark", "feishu"}}, {"Edge", []string{"edg/", "edge/"}}, {"Firefox", []string{"firefox/"}}, {"Chrome", []string{"chrome/", "crios/"}}, {"Safari", []string{"safari/"}}, {"Outlook", []string{"outlook", "msoffice"}}}
)

func matchUARule(ua string, rules []uaRule, fallback string) string {
	for _, r := range rules {
		if slices.ContainsFunc(r.tokens, func(tok string) bool { return strings.Contains(ua, tok) }) {
			return r.label
		}
	}
	return fallback
}

func parseWarRoomUA(raw string) (string, string) {
	ua := strings.ToLower(strings.TrimSpace(raw))
	if ua == "" {
		return "Unknown", "Unknown"
	}
	return matchUARule(ua, uaOSRules, "Other"), matchUARule(ua, uaBrowserRules, "Browser")
}

func formatCompactGeo(country, province, city, district, zone, display string, isPrivate, isEN bool) string {
	if z := strings.TrimSpace(zone); z != "" {
		return z
	}
	if isPrivate {
		return warRoomTern(display != "" && !isEN, display, warRoomTern(isEN, "Private / LAN", "内网 / LAN"))
	}
	parts := make([]string, 0, 3)
	for _, v := range warRoomTern(province != "" || city != "", []string{province, city, district}, []string{country}) {
		if v = strings.TrimSpace(v); v != "" && v != "0" && !slices.Contains(parts, v) && len(parts) < 3 {
			parts = append(parts, v)
		}
	}
	return warRoomTern(len(parts) > 0, strings.Join(parts, " · "), strings.TrimSpace(display))
}

func classifyGeoBucket(country, province, city, zone, display string, isPrivate, isEN bool) (string, string) {
	if z := strings.TrimSpace(zone); z != "" {
		return "zone:" + z, z
	}
	if isPrivate {
		return "private", warRoomTern(isEN, "Private / LAN", "内网 / LAN")
	}
	p, c := strings.TrimSpace(province), strings.TrimSpace(city)
	if p != "" && c != "" && p != c {
		return p + "|" + c, p + " · " + c
	}
	if v := cmp.Or(p, c, strings.TrimSpace(country), strings.TrimSpace(display)); v != "" {
		return v, v
	}
	return "unknown", warRoomTern(isEN, "Unknown Region", "未知地区")
}
