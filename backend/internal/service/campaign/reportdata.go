package campaign

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"phishguard/internal/doctime"
	"phishguard/internal/domain/tracking"
	"phishguard/internal/logutil"
	campaignreport "phishguard/internal/service/campaign/report"
	"phishguard/internal/store"
	"phishguard/internal/util"
	"phishguard/pkg/apperr"
	"phishguard/pkg/contract"
	"phishguard/pkg/i18n"
	"phishguard/pkg/msg"
)

const maxReportTargets = 100_000

func spawnOpt[T any](wg *sync.WaitGroup, sem chan struct{}, campaignID, label string, dst *T, fn func() (T, error)) {
	wg.Add(1)
	go func() {
		defer wg.Done()
		sem <- struct{}{}
		defer func() { <-sem }()
		v, err := fn()
		if err != nil {
			logutil.Warnf("build report data (%s, campaign=%s): %v", label, campaignID, err)
			return
		}
		*dst = v
	}()
}

func BuildReportData(ctx context.Context, st ReportStore, campaignID, generatedBy string) (campaignreport.Data, error) {
	campaign, err := st.GetCampaign(ctx, campaignID)
	if err != nil {
		return campaignreport.Data{}, err
	}
	if campaign.TargetCount > maxReportTargets {
		return campaignreport.Data{}, apperr.NewValidation(i18n.RenderCtx(ctx, msg.M(contract.CampaignReportTooMany, msg.Params{
			"total": campaign.TargetCount, "limit": maxReportTargets,
		})))
	}

	var (
		funnel                       store.CampaignFunnel
		directClicks                 int
		units                        []store.OrgUnitStat
		linkStats                    []store.PageLinkStat
		labels                       map[string]map[string]int
		extents                      map[string]store.EventExtent
		daily                        []store.StageDayCount
		drops                        map[string]int
		submissions                  []campaignreport.Submission
		prev                         *campaignreport.Comparison
		funnelErr, directErr, subErr error
		wg                           sync.WaitGroup
	)
	sem := make(chan struct{}, 4)
	spawn := func(fn func()) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			fn()
		}()
	}
	spawn(func() { funnel, funnelErr = st.GetCampaignFunnel(ctx, campaignID) })
	spawn(func() { directClicks, directErr = st.CountDirectLinkTargets(ctx, campaignID) })
	spawn(func() { submissions, subErr = loadReportSubmissionsChunked(ctx, st, campaignID) })
	spawn(func() { prev = reportComparison(ctx, st, campaign) })
	spawnOpt(&wg, sem, campaignID, "org_units", &units, func() ([]store.OrgUnitStat, error) { return st.GetCampaignOrgUnitStats(ctx, campaignID) })
	spawnOpt(&wg, sem, campaignID, "link_stats", &linkStats, func() ([]store.PageLinkStat, error) { return st.GetCampaignLinkStats(ctx, campaignID) })
	spawnOpt(&wg, sem, campaignID, "labels", &labels, func() (map[string]map[string]int, error) { return st.GetLabelClickCounts(ctx, campaignID) })
	spawnOpt(&wg, sem, campaignID, "extents", &extents, func() (map[string]store.EventExtent, error) { return st.CampaignEventExtents(ctx, campaignID) })
	spawnOpt(&wg, sem, campaignID, "daily", &daily, func() ([]store.StageDayCount, error) { return st.CampaignFirstTouchByDay(ctx, campaignID) })
	spawnOpt(&wg, sem, campaignID, "drops", &drops, func() (map[string]int, error) { return st.CountDropEventsByKind(ctx, campaignID) })
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return campaignreport.Data{}, err
	}
	for _, check := range []struct {
		name string
		err  error
	}{{"funnel", funnelErr}, {"direct_clicks", directErr}, {"submissions", subErr}} {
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
		Campaign: campaign, Funnel: funnel, DirectLinkClicks: directClicks, HasDirectLinkClicks: true,
		MaxAppendixRows: 100, GeneratedAt: now, GeneratedBy: generatedBy, TemplateName: campaign.EmailTemplateName,
		SiteName: campaign.SiteServiceName, ReportNo: reportNumber(campaign, now),
		OrgUnits: units, LinkStats: linkStats, Labels: labels, Extents: extents,
		Daily: daily, Drops: drops, Submissions: submissions,
		Previous: prev, DataCutoff: cutoff,
	}, nil
}

func loadReportSubmissionsChunked(ctx context.Context, st ReportStore, campaignID string) ([]campaignreport.Submission, error) {
	const pageSize = 2000
	const maxEvents = 50_000
	type acc struct {
		fields   map[string]string
		fieldAt  map[string]doctime.Instant
		latestAt doctime.Instant
	}
	byTarget := make(map[string]*acc, 64)
	var order []string
	seenEvents := 0
	for page := 1; seenEvents < maxEvents; page++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		events, total, err := st.ListCampaignEventsByType(ctx, campaignID, "form_submitted", page, pageSize)
		if err != nil {
			return nil, err
		}
		if len(events) == 0 {
			break
		}
		for i := range events {
			ev := &events[i]
			if ev.TargetID == "" || ev.ScannerSuspected != 0 || ev.InvalidTokenSuspected != 0 {
				continue
			}
			a := byTarget[ev.TargetID]
			if a == nil {
				a = &acc{fields: make(map[string]string, 4), fieldAt: make(map[string]doctime.Instant, 4)}
				byTarget[ev.TargetID] = a
				order = append(order, ev.TargetID)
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
		seenEvents += len(events)
		if len(events) < pageSize || (total > 0 && seenEvents >= total) {
			break
		}
	}
	if len(order) == 0 {
		return nil, nil
	}
	targets, err := st.ListTargetsByIDs(ctx, campaignID, order)
	if err != nil {
		logutil.Warnf("build report data (submitter targets, campaign=%s): %v", campaignID, err)
		return nil, nil
	}
	byID := make(map[string]store.CampaignTarget, len(targets))
	for _, t := range targets {
		byID[t.ID] = t
	}
	loc, out := util.Location(), make([]campaignreport.Submission, 0, len(targets))
	for _, tid := range order {
		t, ok := byID[tid]
		if !ok {
			continue
		}
		a := byTarget[tid]
		ts := ""
		if a.latestAt.Valid() {
			ts = a.latestAt.In(loc).Format("2006-01-02 15:04:05")
		}
		comp, dept := splitSnapshotOrg(t.OrgPathSnapshot)
		out = append(out, campaignreport.Submission{
			Email: t.Email, DisplayName: t.DisplayName, Company: comp,
			Department: dept, SubmittedAt: ts, Fields: a.fields,
		})
	}
	return out, nil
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
