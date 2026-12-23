package dashboard

import (
	"context"
	"errors"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"fishtool/internal/api/dto"
	"fishtool/internal/api/handler/crud"
	"fishtool/internal/api/shared"
	"fishtool/internal/doctime"
	domaindashboard "fishtool/internal/domain/dashboard"
	"fishtool/internal/logutil"
	"fishtool/internal/store"
	"fishtool/internal/util"
	"fishtool/pkg/apperr"
)

type Handler struct {
	store store.Store
	cache *shared.ReadCache
}

func New(st store.Store) *Handler {
	return &Handler{store: st, cache: shared.NewReadCache(1500*time.Millisecond, 32)}
}
func (h *Handler) InvalidateCache() {
	if h != nil && h.cache != nil {
		h.cache.InvalidateAll()
	}
}
func (h *Handler) InvalidateCacheThrottled(minInterval time.Duration) {
	if h != nil && h.cache != nil {
		h.cache.InvalidateAllThrottled(minInterval)
	}
}
func (h *Handler) Summary(w http.ResponseWriter, r *http.Request) {
	h.cache.ServeJSON(w, r, "summary", "", "encode summary failed", func(ctx context.Context) (any, error) {
		var (
			ov                              store.DashboardCampaignOverview
			recentAll                       []store.Campaign
			liveRaw                         []store.Campaign
			topRisk                         []domaindashboard.RiskOrgUnit
			siteSum                         store.SiteDashboardSummary
			latest                          store.Campaign
			bench                           store.CampaignFunnel
			ovErr, recErr, sErr, lErr, bErr error
			wg                              sync.WaitGroup
		)
		wg.Add(6)
		go func() { defer wg.Done(); recentAll, recErr = h.store.ListRecentCampaigns(ctx, 10) }()
		go func() { defer wg.Done(); siteSum, sErr = h.store.GetSiteDashboardSummary(ctx) }()
		go func() { defer wg.Done(); latest, lErr = h.store.GetLatestActiveCampaign(ctx) }()
		go func() { defer wg.Done(); bench, bErr = h.store.GetWorkspaceFunnel(ctx) }()
		go func() {
			defer wg.Done()
			if rows, err := h.store.ListLiveCampaigns(ctx, 3); err != nil {
				logutil.Warnf("dashboard: list live campaigns: %v", err)
			} else {
				liveRaw = rows
			}
		}()
		go func() {
			defer wg.Done()
			if rows, err := h.store.GetTopRiskOrgUnits(ctx, 12, 3); err != nil {
				logutil.Warnf("dashboard: top risk org units: %v", err)
			} else {
				topRisk = rows
			}
		}()
		ov, ovErr = h.store.GetDashboardCampaignOverview(ctx)
		wg.Wait()
		for _, c := range []struct {
			err error
			msg string
		}{{ovErr, "summary failed"}, {recErr, "recent failed"}, {sErr, "service query failed"}, {lErr, "campaign funnel failed"}} {
			if c.err != nil && (c.msg != "campaign funnel failed" || !errors.Is(c.err, store.ErrNotFound)) {
				return nil, apperr.NewInternal(c.msg, c.err)
			}
		}
		var active *store.Campaign
		if lErr == nil && latest.ID != "" {
			active = &latest
		}
		if bErr != nil {
			logutil.Warnf("dashboard: workspace funnel: %v", bErr)
			bench = store.CampaignFunnel{}
		}
		allForFunnels := make([]store.Campaign, 0, len(recentAll)+len(liveRaw))
		allForFunnels = append(allForFunnels, recentAll...)
		allForFunnels = append(allForFunnels, liveRaw...)
		af, allFunnels, err := h.loadFunnels(ctx, active, allForFunnels)
		if err != nil {
			return nil, err
		}
		recent := recentAll
		if len(recent) > 5 {
			recent = recent[:5]
		}
		rf := make(map[string]store.CampaignFunnel, len(recent))
		for _, c := range recent {
			rf[c.ID] = allFunnels[c.ID]
		}

		// Build live running campaigns with their latest 3 hit events.
		liveCampaigns := make([]domaindashboard.LiveCampaign, 0, len(liveRaw))
		if len(liveRaw) > 0 {
			liveIDs := make([]string, len(liveRaw))
			for i, c := range liveRaw {
				liveIDs[i] = c.ID
			}
			var hitsByCampaign map[string][]domaindashboard.LiveHitEvent
			if rows, herr := h.store.ListRecentHitEvents(ctx, liveIDs, 3); herr != nil {
				logutil.Warnf("dashboard: recent hit events: %v", herr)
			} else {
				hitsByCampaign = rows
			}
			for _, c := range liveRaw {
				hits := hitsByCampaign[c.ID]
				if hits == nil {
					hits = []domaindashboard.LiveHitEvent{}
				}
				liveCampaigns = append(liveCampaigns, domaindashboard.LiveCampaign{
					Campaign:   c,
					Funnel:     allFunnels[c.ID],
					RecentHits: hits,
				})
			}
		}

		// Build chronological compromise rate trend across recent non-archived campaigns with sent > 0.
		trend := make([]domaindashboard.CampaignTrendPoint, 0, 8)
		for i := len(recentAll) - 1; i >= 0; i-- {
			c := recentAll[i]
			f := allFunnels[c.ID]
			if f.Sent <= 0 {
				continue
			}
			trend = append(trend, domaindashboard.CampaignTrendPoint{
				CampaignID: c.ID,
				Name:       c.Name,
				Status:     c.Status,
				CreatedAt:  c.CreatedAt,
				Sent:       f.Sent,
				Clicked:    f.Clicked,
				Submitted:  f.Submitted,
				ClickRate:  math.Round((float64(f.Clicked)/float64(f.Sent))*1000) / 10,
				SubmitRate: math.Round((float64(f.Submitted)/float64(f.Sent))*1000) / 10,
			})
		}
		if len(trend) > 8 {
			trend = trend[len(trend)-8:]
		}

		recentSites := append(make([]store.SiteService, 0, len(siteSum.Recent)), siteSum.Recent...)
		sort.SliceStable(recentSites, func(i, j int) bool {
			ri, rj := recentSites[i].Status == string(store.StatusRunning), recentSites[j].Status == string(store.StatusRunning)
			return (ri && !rj) || (ri == rj && recentSites[i].UpdatedAt.After(recentSites[j].UpdatedAt))
		})
		return dto.DashboardSummaryResponse{
			CampaignTotal: ov.CampaignTotal, ArchivedTotal: ov.ArchivedCount, TargetTotal: ov.TargetTotal,
			SiteTotal: siteSum.Total, RunningSiteTotal: siteSum.RunningTotal,
			StatusCounts: map[string]int{
				string(store.StatusDraft): ov.DraftCount, string(store.StatusScheduled): ov.ScheduledCount,
				string(store.StatusRunning): ov.RunningCount, string(store.StatusPaused): ov.PausedCount,
				string(store.StatusCompleted): ov.CompletedCount, string(store.StatusCancelled): ov.CancelledCount,
			},
			RecentCampaigns: crud.NonNil(recent), RunningSites: crud.NonNil(siteSum.Running), RecentFunnels: rf,
			RecentSites: recentSites, ActiveCampaign: active, ActiveFunnel: af, BenchmarkFunnel: bench,
			LiveCampaigns: crud.NonNil(liveCampaigns), TopRiskOrgUnits: crud.NonNil(topRisk), RecentCampaignTrend: crud.NonNil(trend),
		}, nil
	})
}
func (h *Handler) loadFunnels(ctx context.Context, active *store.Campaign, recent []store.Campaign) (af store.CampaignFunnel, rf map[string]store.CampaignFunnel, err error) {
	rf = make(map[string]store.CampaignFunnel, len(recent))
	ids := make([]string, 0, len(recent)+1)
	seen := make(map[string]struct{}, len(recent)+1)
	if active != nil && active.ID != "" {
		ids = append(ids, active.ID)
		seen[active.ID] = struct{}{}
	}
	for _, c := range recent {
		if _, dup := seen[c.ID]; !dup {
			ids = append(ids, c.ID)
			seen[c.ID] = struct{}{}
		}
	}
	if len(ids) == 0 {
		return af, rf, nil
	}
	batched, berr := h.store.GetCampaignFunnels(ctx, ids)
	if berr != nil {
		if active != nil {
			return af, nil, apperr.NewInternal("campaign funnel failed", berr)
		}
		logutil.Warnf("dashboard: batch recent funnels: %v", berr)
		return af, rf, nil
	}
	if active != nil {
		af = batched[active.ID]
	}
	for _, c := range recent {
		rf[c.ID] = batched[c.ID]
	}
	return af, rf, nil
}
func (h *Handler) TimeSeries(w http.ResponseWriter, r *http.Request) {
	days := 30
	for q := r.URL.RawQuery; q != ""; {
		var pair string
		pair, q, _ = strings.Cut(q, "&")
		if k, v, ok := strings.Cut(pair, "="); ok && k == "days" {
			if d, err := strconv.Atoi(v); err == nil {
				days = max(7, min(90, d))
			}
			break
		}
	}
	now := util.Now()
	y, m, d := now.Date()
	var buf [20]byte
	key := string(strconv.AppendInt(append(strconv.AppendInt(append(buf[:0], "ts:"...), int64(days), 10), ':'), int64(y*10000+int(m)*100+d), 10))
	h.cache.ServeJSON(w, r, key, "", "encode trend failed", func(ctx context.Context) (any, error) {
		since := doctime.New(time.Date(y, m, d, 0, 0, 0, 0, now.Location()).AddDate(0, 0, -(days - 1)))
		counts, err := h.store.CountEventsByDay(ctx, since)
		if err != nil {
			return nil, apperr.NewInternal("trend failed", err)
		}
		byDate := make(map[string]store.EventDayCount, len(counts))
		for _, c := range counts {
			byDate[c.Date] = c
		}
		series := make([]store.EventDayCount, days)
		for i := range series {
			date := since.AddDate(0, 0, i).Format("2006-01-02")
			series[i] = byDate[date]
			series[i].Date = date
		}
		return dto.DashboardTimeSeriesResponse{Days: days, Series: series}, nil
	})
}
func (h *Handler) Readiness(w http.ResponseWriter, r *http.Request) {
	h.cache.ServeJSON(w, r, "readiness", "", "encode readiness failed", func(ctx context.Context) (any, error) {
		snap, err := h.store.GetReadinessSnapshot(ctx)
		if err != nil {
			return nil, apperr.NewInternal("summary failed", err)
		}
		type step struct {
			Key  string `json:"key"`
			Done bool   `json:"done"`
			Note string `json:"note,omitempty"`
		}
		return map[string]any{
			"campaigns": snap.Campaigns, "ready": snap.HasOrgUnits && snap.HasPersons && snap.HasSMTP && snap.HasTemplates && snap.HasScenarios && snap.HasRunningSite,
			"steps": []step{{"org", snap.HasOrgUnits, ""}, {"people", snap.HasPersons, ""}, {"smtp", snap.HasSMTP, ""}, {"template", snap.HasTemplates, ""}, {"scenario", snap.HasScenarios, ""}, {"site", snap.HasRunningSite, map[bool]string{true: "site_stopped"}[!snap.HasRunningSite && snap.HasSites]}},
		}, nil
	})
}
