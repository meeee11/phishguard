package campaign

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"fishtool/internal/doctime"
	"fishtool/internal/domain/tracking"
	"fishtool/internal/logutil"
	campaignreport "fishtool/internal/service/campaign/report"
	"fishtool/internal/store"
	"fishtool/internal/util"
	"fishtool/pkg/apperr"
	"fishtool/pkg/i18n"
)

const maxReportTargets = 100_000

func spawnOpt[T any](wg *sync.WaitGroup, campaignID, label string, dst *T, fn func() (T, error)) {
	wg.Add(1)
	go func() {
		defer wg.Done()
		v, err := fn()
		if err != nil {
			logutil.Warnf("build report data (%s, campaign=%s): %v", label, campaignID, err)
			return
		}
		*dst = v
	}()
}

func BuildReportData(ctx context.Context, st ReportStore, campaignID, generatedBy string) (campaignreport.Data, error) {
	var (
		campaign          store.Campaign
		targetTotal       int
		campErr, countErr error
		wg                sync.WaitGroup
	)
	spawn := func(fn func()) { wg.Add(1); go func() { defer wg.Done(); fn() }() }
	spawn(func() { campaign, campErr = st.GetCampaign(ctx, campaignID) })
	spawn(func() { _, targetTotal, countErr = st.ListTargets(ctx, campaignID, 1, 1) })
	wg.Wait()
	if campErr != nil {
		return campaignreport.Data{}, campErr
	}
	if countErr != nil {
		return campaignreport.Data{}, fmt.Errorf("count targets: %w", countErr)
	}
	if targetTotal > maxReportTargets {
		return campaignreport.Data{}, apperr.NewValidation(fmt.Sprintf(i18n.T(ctx, "campaign.report_too_many"), targetTotal, maxReportTargets))
	}

	var (
		funnel                      store.CampaignFunnel
		stats                       []store.TargetStats
		units                       []store.OrgUnitStat
		linkStats                   []store.PageLinkStat
		labels                      map[string]map[string]int
		extents                     map[string]store.EventExtent
		daily                       []store.StageDayCount
		drops                       map[string]int
		subEvents                   []store.CampaignEvent
		prev                        *campaignreport.Comparison
		funnelErr, statsErr, subErr error
	)
	spawn(func() { funnel, funnelErr = st.GetCampaignFunnel(ctx, campaignID) })
	spawn(func() { stats, _, statsErr = st.GetCampaignStats(ctx, campaignID, "", "", 0, 0) })
	spawn(func() { subEvents, _, subErr = st.ListCampaignEventsByType(ctx, campaignID, "form_submitted", 0, 0) })
	spawn(func() { prev = reportComparison(ctx, st, campaign) })
	spawnOpt(&wg, campaignID, "org_units", &units, func() ([]store.OrgUnitStat, error) { return st.GetCampaignOrgUnitStats(ctx, campaignID) })
	spawnOpt(&wg, campaignID, "link_stats", &linkStats, func() ([]store.PageLinkStat, error) { return st.GetCampaignLinkStats(ctx, campaignID) })
	spawnOpt(&wg, campaignID, "labels", &labels, func() (map[string]map[string]int, error) { return st.GetLabelClickCounts(ctx, campaignID) })
	spawnOpt(&wg, campaignID, "extents", &extents, func() (map[string]store.EventExtent, error) { return st.CampaignEventExtents(ctx, campaignID) })
	spawnOpt(&wg, campaignID, "daily", &daily, func() ([]store.StageDayCount, error) { return st.CampaignFirstTouchByDay(ctx, campaignID) })
	spawnOpt(&wg, campaignID, "drops", &drops, func() (map[string]int, error) { return st.CountDropEventsByKind(ctx, campaignID) })
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return campaignreport.Data{}, err
	}
	for _, check := range []struct {
		name string
		err  error
	}{{"funnel", funnelErr}, {"stats", statsErr}, {"submissions", subErr}} {
		if check.err != nil {
			return campaignreport.Data{}, fmt.Errorf("%s: %w", check.name, check.err)
		}
	}

	now := util.Now()
	cutoff := now.Format("2006-01-02 15:04")
	if len(extents) > 0 {
		cutoff = latestStamp(extents, now)
	}
	return campaignreport.Data{
		Campaign: campaign, Funnel: funnel, Stats: stats, MaxAppendixRows: 100,
		GeneratedAt: now, GeneratedBy: generatedBy, TemplateName: campaign.EmailTemplateName,
		SiteName: campaign.SiteServiceName, ReportNo: reportNumber(campaign, now),
		OrgUnits: units, LinkStats: linkStats, Labels: labels, Extents: extents,
		Daily: daily, Drops: drops, Submissions: assembleReportSubmissions(subEvents, stats),
		Previous: prev, DataCutoff: cutoff,
	}, nil
}

func assembleReportSubmissions(events []store.CampaignEvent, stats []store.TargetStats) []campaignreport.Submission {
	if len(events) == 0 {
		return nil
	}
	type acc struct {
		fields   map[string]string
		fieldAt  map[string]doctime.Instant
		latestAt doctime.Instant
	}
	byTarget := make(map[string]*acc, min(len(events), len(stats)))
	for i := range events {
		ev := &events[i]
		if ev.TargetID == "" || ev.ScannerSuspected != 0 || ev.InvalidTokenSuspected != 0 {
			continue
		}
		a := byTarget[ev.TargetID]
		if a == nil {
			a = &acc{fields: make(map[string]string, 4), fieldAt: make(map[string]doctime.Instant, 4)}
			byTarget[ev.TargetID] = a
		}
		if ev.CreatedAt.After(a.latestAt) {
			a.latestAt = ev.CreatedAt
		}
		for name, value := range tracking.FormFieldsFromMetadata(ev.MetadataJSON) {
			if at, ok := a.fieldAt[name]; !ok || ev.CreatedAt.After(at) {
				a.fields[name], a.fieldAt[name] = value, ev.CreatedAt
			}
		}
	}
	loc, out := util.Location(), make([]campaignreport.Submission, 0, len(byTarget))
	for i := range stats {
		s := &stats[i]
		if a, ok := byTarget[s.TargetID]; ok {
			ts := ""
			if a.latestAt.Valid() {
				ts = a.latestAt.In(loc).Format("2006-01-02 15:04:05")
			}
			out = append(out, campaignreport.Submission{
				Email: s.Email, DisplayName: s.DisplayName, Company: s.Company,
				Department: s.Department, SubmittedAt: ts, Fields: a.fields,
			})
		}
	}
	return out
}

func reportComparison(ctx context.Context, st ReportStore, campaign store.Campaign) *campaignreport.Comparison {
	if prev, err := st.PreviousCompletedCampaign(ctx, campaign.ID, campaign.CreatedAt); err == nil {
		if f, err := st.GetCampaignFunnel(ctx, prev.ID); err == nil {
			label := prev.Name
			if prev.CreatedAt.Valid() {
				label = fmt.Sprintf("%s（%s）", prev.Name, prev.CreatedAt.In(util.Location()).Format("2006-01-02"))
			}
			return rateComparison(label, f)
		}
	}
	if ws, err := st.GetWorkspaceFunnel(ctx); err == nil && ws.TargetTotal > 0 {
		return rateComparison(i18n.T(ctx, "report.compare_workspace"), ws)
	}
	return nil
}

func rateComparison(label string, f store.CampaignFunnel) *campaignreport.Comparison {
	denom := f.Sent
	if denom <= 0 {
		denom = f.TargetTotal
	}
	if denom <= 0 {
		return nil
	}
	total := float64(denom)
	return &campaignreport.Comparison{
		Label: label, OpenRate: float64(f.Opened) / total,
		ClickRate: float64(f.Clicked) / total, SubmitRate: float64(f.Submitted) / total,
	}
}

func latestStamp(extents map[string]store.EventExtent, fallback time.Time) string {
	var latest doctime.Instant
	for _, e := range extents {
		if e.Last.After(latest) {
			latest = e.Last
		}
	}
	if !latest.Valid() {
		return fallback.In(util.Location()).Format("2006-01-02 15:04")
	}
	return latest.In(util.Location()).Format("2006-01-02 15:04")
}

func reportNumber(c store.Campaign, now time.Time) string {
	loc := util.Location()
	id, date := strings.ReplaceAll(c.ID, "-", ""), now.In(loc).Format("20060102")
	if len(id) > 8 {
		id = id[:8]
	}
	if c.CreatedAt.Valid() {
		date = c.CreatedAt.In(loc).Format("20060102")
	}
	return fmt.Sprintf("PG-%s-%s", date, strings.ToUpper(id))
}
