package campaign

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"phishguard/internal/api/dto"
	"phishguard/internal/api/handler/crud"
	"phishguard/internal/api/response"
	"phishguard/internal/api/shared"
	"phishguard/internal/doctime"
	domaincampaign "phishguard/internal/domain/campaign"
	domaintracking "phishguard/internal/domain/tracking"
	campaignservice "phishguard/internal/service/campaign"
	"phishguard/internal/store"
	"phishguard/internal/util"
	"phishguard/pkg/apperr"
	"phishguard/pkg/contract"
	"phishguard/pkg/i18n"
	"phishguard/pkg/msg"
)

const (
	maxJobTargetsReturn = 500
	maxPoolPreviewScan  = 5000
	resendLogWindow     = 15 * time.Second
)

func roundPct(n, d int) float64 {
	return util.Pick(d <= 0 || n <= 0, 0.0, math.Round(float64(n)*1000/float64(d))/10)
}

func (h *Handler) ListTargets(w http.ResponseWriter, r *http.Request) {
	page, pageSize := shared.PageParams(r)
	q := r.URL.Query()
	list, total, err := h.store.ListTargetsFiltered(r.Context(), r.PathValue("id"), strings.TrimSpace(q.Get("q")), q.Get("send_status"), page, pageSize)
	crud.WriteListResponse(w, r, list, total, page, pageSize, err, "campaign.targets_failed")
}

func (h *Handler) AddTargets(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		c := h.mustMutableCampaign(r.Context(), r.PathValue("id"))
		if shared.MCPDisallowSending(r.Context()) && (c.Status == string(store.StatusRunning) || c.Status == string(store.StatusScheduled)) {
			crud.Fail(apperr.New(apperr.ErrForbidden, "MCP sending is disabled: cannot add targets to a running or scheduled campaign"))
		}
		cid := c.ID
		req := crud.MustDecodeValid[dto.AddCampaignTargetsRequest](r)
		ctx, rid, ou := r.Context(), strings.TrimSpace(req.RosterID), strings.TrimSpace(req.OrgUnitID)
		var count, skipped int
		var source string
		var err error
		switch {
		case rid != "":
			source = "roster"
			count, skipped, err = h.store.AddTargetsFromRoster(ctx, cid, rid)
		case ou != "":
			source = "org_unit"
			count, skipped, err = h.store.AddTargetsFromOrgUnit(ctx, cid, ou, req.IncludeDescendants)
		case len(req.PersonIDs) > 0:
			source = "person_ids"
			count, skipped, err = h.store.AddTargetsByPersonIDs(ctx, cid, req.PersonIDs)
		default:
			source = "addresses"
			count, err = h.store.AddTargets(ctx, cid, req.AddressesList())
		}
		if errors.Is(err, store.ErrTooManyTargets) {
			crud.Fail(apperr.NewValidationKey(msg.M(contract.CampaignEnrollLimit, msg.Params{"max": 20000})))
		}
		crud.MustMappedErr(err, "add targets failed", []crud.ErrRule{{Target: store.ErrNotFound, Make: apperr.NewNotFoundKey, Key: "campaign.targets_source_not_found"}})
		h.afterChange(r, "campaign_targets_added", cid, fmt.Sprintf(`{"count":%d,"skipped":%d,"source":%q}`, count, skipped, source), false, true)
		response.WriteJSON(w, http.StatusCreated, dto.AddTargetsResponse{Added: count, Skipped: skipped})
	})
}

func (h *Handler) RemoveTarget(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		cid := h.mustMutableID(r)
		tid := r.PathValue("targetId")
		removed, err := h.svc.RemoveTargets(r.Context(), cid, []string{tid})
		crud.CheckInt(err, "remove target failed")
		crud.ReqNF(removed > 0, "campaign.target_not_found")
		h.afterChange(r, "campaign_target_removed", cid, fmt.Sprintf(`{"target":%q}`, tid), false, false)
		w.WriteHeader(http.StatusNoContent)
	})
}

func (h *Handler) BatchRemoveTargets(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		cid := h.mustMutableID(r)
		var req struct {
			IDs []string `json:"ids"`
		}
		crud.Check(crud.Decode(r, &req))
		crud.ReqVal(len(req.IDs) > 0, "campaign.target_ids_required")
		crud.ReqVal(len(req.IDs) <= 1000, "campaign.remove_limit")
		removed, err := h.svc.RemoveTargets(r.Context(), cid, req.IDs)
		crud.CheckInt(err, "remove targets failed")
		h.afterChange(r, "campaign_targets_removed", cid, fmt.Sprintf(`{"count":%d}`, removed), false, false)
		response.WriteJSON(w, http.StatusOK, dto.RemoveTargetsResponse{Removed: removed})
	})
}

func (h *Handler) OrgUnitStats(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		stats, err := h.store.GetCampaignOrgUnitStats(r.Context(), r.PathValue("id"))
		crud.CheckInt(err, "org stats failed")
		unassigned := i18n.T(r.Context(), "stats.unassigned")
		for i := range stats {
			stats[i].Company, stats[i].Department = cmp.Or(stats[i].Company, unassigned), cmp.Or(stats[i].Department, unassigned)
		}
		response.WriteJSON(w, http.StatusOK, dto.OrgUnitStatsResponse{Departments: nonNil(stats)})
	})
}

func (h *Handler) Stats(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		cid, q := r.PathValue("id"), r.URL.Query()
		page, pageSize := shared.PageParams(r)
		search, stage := strings.TrimSpace(q.Get("q")), strings.TrimSpace(q.Get("stage"))
		crud.ReqVal(domaintracking.ValidStatsStage(stage), "campaign.stats_stage_invalid")
		list, total, err := h.store.GetCampaignStats(r.Context(), cid, search, stage, page, pageSize)
		if err == nil && len(list) > 0 {
			if clicks, lerr := h.store.GetLabelClickCounts(r.Context(), cid); lerr == nil {
				for i := range list {
					list[i].LinkLabelClicks = clicks[list[i].TargetID]
				}
			}
		}
		crud.WriteListResponse(w, r, list, total, page, pageSize, err, "campaign.stats_failed")
	})
}

func (h *Handler) LinkStats(w http.ResponseWriter, r *http.Request) {
	cid := r.PathValue("id")
	items, err := h.store.GetCampaignLinkStats(r.Context(), cid)
	if err != nil {
		crud.Internal(w, r, "campaign.link_stats_failed", err)
		return
	}
	items = nonNil(items)
	summary, dlItems, singleDL := dto.CampaignLinkStatsSummary{DistinctLinks: len(items)}, 0, 0
	for _, it := range items {
		summary.TotalClicks += it.ClickCount
		if it.EventType == string(domaintracking.EventFileDownloaded) {
			summary.DownloadClicks, dlItems, singleDL = summary.DownloadClicks+it.ClickCount, dlItems+1, it.UniqueTargets
		} else {
			summary.LinkClicks += it.ClickCount
		}
		if it.Goal {
			summary.GoalClicks += it.ClickCount
		}
	}
	if dlItems == 1 {
		summary.DownloadedCount = singleDL
	} else if dlItems > 1 {
		if funnel, ferr := h.store.GetCampaignFunnel(r.Context(), cid); ferr == nil {
			summary.DownloadedCount = funnel.Downloaded
		}
	}
	response.WriteJSON(w, http.StatusOK, dto.CampaignLinkStatsResponse{Items: items, Summary: summary})
}

func (h *Handler) TargetEvents(w http.ResponseWriter, r *http.Request) {
	cid, tid := r.PathValue("id"), r.PathValue("targetId")
	page, pageSize := shared.PageParams(r)
	list, total, err := func() ([]store.CampaignEvent, int, error) {
		if ua := r.URL.Query().Get("ua_filter"); ua != "" {
			return h.store.ListTargetEventsFiltered(r.Context(), cid, tid, page, pageSize, strings.Split(ua, ","))
		}
		return h.store.ListTargetEvents(r.Context(), cid, tid, page, pageSize)
	}()
	crud.WriteListResponse(w, r, list, total, page, pageSize, err, "campaign.target_events_failed")
}

func (h *Handler) Funnel(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		v, err := h.store.GetCampaignFunnel(r.Context(), r.PathValue("id"))
		crud.CheckInt(err, "funnel failed")
		response.WriteJSON(w, http.StatusOK, v)
	})
}

func (h *Handler) CompareCampaigns(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		raw := strings.TrimSpace(r.URL.Query().Get("ids"))
		ids := shared.NormalizeBatchIDs(strings.Split(raw, ","), 10)
		crud.ReqVal(raw != "" && len(ids) > 0, "batch.ids_required")
		ctx := r.Context()
		funnels, err := h.store.GetCampaignFunnels(ctx, ids)
		crud.CheckInt(err, "compare funnel failed")
		unassigned := i18n.T(ctx, "stats.unassigned")
		type compareSlot struct {
			item map[string]any
			ok   bool
			err  error
		}
		slots := make([]compareSlot, len(ids))
		var wg sync.WaitGroup
		for i, id := range ids {
			wg.Add(1)
			go func(idx int, cid string) {
				defer wg.Done()
				c, err := h.store.GetCampaign(ctx, cid)
				if err != nil {
					return
				}
				orgStats, err := h.store.GetCampaignOrgUnitStats(ctx, cid)
				if err != nil {
					slots[idx].err = err
					return
				}
				for j := range orgStats {
					orgStats[j].Company, orgStats[j].Department = cmp.Or(orgStats[j].Company, unassigned), cmp.Or(orgStats[j].Department, unassigned)
				}
				funnel := funnels[cid]
				denom := util.Pick(funnel.Sent > 0, funnel.Sent, funnel.TargetTotal)
				slots[idx] = compareSlot{
					ok: true,
					item: map[string]any{
						"id": c.ID, "name": c.Name, "org_name": c.OrgName, "status": c.Status, "archived_at": c.ArchivedAt, "created_at": c.CreatedAt, "target_count": c.TargetCount,
						"funnel": funnel, "open_rate": roundPct(funnel.Opened, denom), "click_rate": roundPct(funnel.Clicked, denom), "submit_rate": roundPct(funnel.Submitted, denom), "org_unit_stats": nonNil(orgStats),
					},
				}
			}(i, id)
		}
		wg.Wait()
		items := make([]map[string]any, 0, len(ids))
		for _, sl := range slots {
			crud.CheckInt(sl.err, "compare org stats failed")
			if sl.ok {
				items = append(items, sl.item)
			}
		}
		response.WriteJSON(w, http.StatusOK, map[string]any{"campaigns": items})
	})
}

func (h *Handler) Jobs(w http.ResponseWriter, r *http.Request) {
	page, pageSize := shared.PageParams(r)
	list, total, err := h.store.ListCampaignSendJobs(r.Context(), r.PathValue("id"), page, pageSize)
	crud.WriteListResponse(w, r, list, total, page, pageSize, err, "campaign.jobs_failed")
}

func (h *Handler) JobTargets(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		ctx, cid, jobID := r.Context(), r.PathValue("id"), r.PathValue("jobId")
		c := h.mustCampaign(ctx, cid)
		job, err := h.store.GetCampaignSendJob(ctx, jobID)
		if err != nil || job.CampaignID != cid {
			if err == nil || errors.Is(err, store.ErrNotFound) {
				crud.Fail(apperr.NewNotFoundKey(msg.M("campaign.send_job_not_found", nil)))
			}
			crud.CheckInt(err, "get send job failed")
		}
		entries, _ := domaincampaign.ParseBatchSchedule(c.BatchSchedule)
		resp := dto.CampaignJobTargetsResponse{JobID: job.ID, Kind: job.Kind, Status: job.Status, BatchNo: job.BatchNo, BatchSize: effectiveJobBatchSize(job, c), AllocationMode: "unassigned", Targets: []dto.CampaignJobTargetItem{}}
		if curatedIDs := curatedTargetIDsForJob(job, c, entries); len(curatedIDs) > 0 {
			resp.Targets, resp.Total, resp.Truncated, err = h.resolveCuratedJobTargets(ctx, cid, job, curatedIDs)
			resp.AllocationMode = "curated"
		} else if job.Status == string(store.JobPending) {
			resp.Targets, resp.Total, resp.Truncated, err = h.resolvePendingPoolJobTargets(ctx, c, job, entries)
			resp.AllocationMode = "pool_preview"
		} else if job.Status == string(store.JobSucceeded) || job.Status == string(store.JobFailed) || job.Status == string(store.JobRunning) {
			resp.Targets, resp.Total, resp.Truncated, err = h.resolveExecutedJobTargets(ctx, cid, job)
			if len(resp.Targets) > 0 || job.Status == string(store.JobRunning) {
				resp.AllocationMode = "executed_logs"
			}
		}
		crud.CheckInt(err, "resolve job targets failed")
		resp.Targets = nonNil(resp.Targets)
		response.WriteJSON(w, http.StatusOK, resp)
	})
}

func curatedTargetIDsForJob(job store.CampaignSendJob, c store.Campaign, entries []store.BatchEntry) []string {
	if raw := strings.TrimSpace(job.TargetIDsJSON); raw != "" {
		var ids []string
		if json.Unmarshal([]byte(raw), &ids) == nil && len(ids) > 0 {
			return ids
		}
	}
	if job.Kind == string(store.JobBatchSchedule) && job.ScheduleVersion == c.ScheduleVersion && job.BatchNo >= 1 && job.BatchNo <= len(entries) {
		return entries[job.BatchNo-1].TargetIDs
	}
	return nil
}

func effectiveJobBatchSize(job store.CampaignSendJob, c store.Campaign) int {
	return util.Pick(job.BatchSize > 0, job.BatchSize, campaignservice.BatchSizeForCampaign(c))
}

func targetToJobItem(t store.CampaignTarget) dto.CampaignJobTargetItem {
	return dto.CampaignJobTargetItem{TargetID: t.ID, Email: t.Email, DisplayName: t.DisplayName, OrgPath: t.OrgPathSnapshot, SendStatus: t.SendStatus}
}

func logToJobItem(l store.CampaignSendLog, t store.CampaignTarget) dto.CampaignJobTargetItem {
	return dto.CampaignJobTargetItem{TargetID: l.TargetID, Email: l.Email, DisplayName: t.DisplayName, OrgPath: t.OrgPathSnapshot, SendStatus: cmp.Or(t.SendStatus, l.Status), LogStatus: l.Status, LogMessage: l.Message, SMTPAccountName: l.SMTPAccountName, SentAt: l.CreatedAt}
}

func (h *Handler) resolveCuratedJobTargets(ctx context.Context, cid string, job store.CampaignSendJob, curatedIDs []string) ([]dto.CampaignJobTargetItem, int, bool, error) {
	targets, err := h.store.ListTargetsByIDs(ctx, cid, curatedIDs)
	if err != nil {
		return nil, 0, false, err
	}
	logByTarget, windowLogs := map[string]store.CampaignSendLog{}, []store.CampaignSendLog(nil)
	if job.StartedAt.Valid() {
		if windowLogs, err = h.store.ListSendLogsInWindow(ctx, cid, job.StartedAt, job.FinishedAt, "", maxJobTargetsReturn+1); err != nil {
			return nil, 0, false, err
		}
		for _, l := range windowLogs {
			logByTarget[l.TargetID] = l
		}
	}
	items, seen := make([]dto.CampaignJobTargetItem, 0, len(targets)), make(map[string]bool, len(targets))
	for _, t := range targets {
		seen[t.ID] = true
		item := targetToJobItem(t)
		if l, ok := logByTarget[t.ID]; ok {
			item.LogStatus, item.LogMessage, item.SMTPAccountName, item.SentAt = l.Status, l.Message, l.SMTPAccountName, l.CreatedAt
		} else if t.LastSentAt.Valid() {
			item.SentAt = t.LastSentAt
		}
		items = append(items, item)
	}
	if len(windowLogs) > 0 {
		curatedSet := make(map[string]struct{}, len(curatedIDs))
		for _, id := range curatedIDs {
			curatedSet[id] = struct{}{}
		}
		for _, l := range windowLogs {
			if _, inCurated := curatedSet[l.TargetID]; !seen[l.TargetID] && inCurated {
				seen[l.TargetID] = true
				items = append(items, logToJobItem(l, store.CampaignTarget{}))
			}
		}
	}
	return items[:min(len(items), maxJobTargetsReturn)], len(items), len(items) > maxJobTargetsReturn, nil
}

func (h *Handler) resolveExecutedJobTargets(ctx context.Context, cid string, job store.CampaignSendJob) ([]dto.CampaignJobTargetItem, int, bool, error) {
	var logs []store.CampaignSendLog
	var err error
	if job.StartedAt.Valid() {
		logs, err = h.store.ListSendLogsInWindow(ctx, cid, job.StartedAt, job.FinishedAt, "", maxJobTargetsReturn+1)
	} else if job.FinishedAt.Valid() && job.SentCount+job.FailedCount > 0 {
		if logs, err = h.store.ListSendLogsInWindow(ctx, cid, doctime.New(job.FinishedAt.Time.Add(-resendLogWindow)), job.FinishedAt, "resend", maxJobTargetsReturn+1); err == nil {
			logs = logs[max(len(logs)-(job.SentCount+job.FailedCount), 0):]
		}
	}
	if err != nil {
		return nil, 0, false, err
	}
	truncated := len(logs) > maxJobTargetsReturn
	logs = logs[:min(len(logs), maxJobTargetsReturn)]
	targetIDs, seenIDs := make([]string, 0, len(logs)), make(map[string]bool, len(logs))
	for _, l := range logs {
		if l.TargetID != "" && !seenIDs[l.TargetID] {
			seenIDs[l.TargetID], targetIDs = true, append(targetIDs, l.TargetID)
		}
	}
	targetByID := make(map[string]store.CampaignTarget, len(targetIDs))
	if len(targetIDs) > 0 {
		targets, err := h.store.ListTargetsByIDs(ctx, cid, targetIDs)
		if err != nil {
			return nil, 0, false, err
		}
		for _, t := range targets {
			targetByID[t.ID] = t
		}
	}
	items := make([]dto.CampaignJobTargetItem, len(logs))
	for i, l := range logs {
		items[i] = logToJobItem(l, targetByID[l.TargetID])
	}
	if job.Status == string(store.JobRunning) {
		claimed, _, err := h.store.ListTargetsFiltered(ctx, cid, "", string(domaincampaign.SendClaimed), 1, 100)
		if err != nil {
			return nil, 0, false, err
		}
		for _, t := range claimed {
			if t.ClaimJobID == job.ID && !seenIDs[t.ID] {
				items = append(items, targetToJobItem(t))
			}
		}
	}
	return items, util.Pick(truncated, max(len(items), job.SentCount+job.FailedCount), len(items)), truncated, nil
}

func (h *Handler) resolvePendingPoolJobTargets(ctx context.Context, c store.Campaign, job store.CampaignSendJob, entries []store.BatchEntry) ([]dto.CampaignJobTargetItem, int, bool, error) {
	pendingJobs, err := h.store.ListPendingCampaignSendJobs(ctx, c.ID)
	if err != nil {
		return nil, 0, false, err
	}
	needed, found := 0, false
	for _, j := range pendingJobs {
		cIDs := curatedTargetIDsForJob(j, c, entries)
		needed += util.Pick(len(cIDs) > 0, len(cIDs), effectiveJobBatchSize(j, c))
		if j.ID == job.ID {
			found = true
			break
		}
	}
	if needed = min(util.Pick(found, needed, effectiveJobBatchSize(job, c)), maxPoolPreviewScan); needed <= 0 {
		return []dto.CampaignJobTargetItem{}, 0, false, nil
	}
	remaining, err := h.store.ListPendingTargets(ctx, c.ID, needed)
	if err != nil {
		return nil, 0, false, err
	}
	for _, j := range pendingJobs {
		if !found || j.ID == job.ID {
			break
		}
		if cIDs := curatedTargetIDsForJob(j, c, entries); len(cIDs) > 0 {
			exclude := make(map[string]struct{}, len(cIDs))
			for _, id := range cIDs {
				exclude[id] = struct{}{}
			}
			remaining = slices.DeleteFunc(remaining, func(t store.CampaignTarget) bool { _, ok := exclude[t.ID]; return ok })
		} else {
			remaining = remaining[min(effectiveJobBatchSize(j, c), len(remaining)):]
		}
	}
	selected := remaining[:min(effectiveJobBatchSize(job, c), len(remaining))]
	items := make([]dto.CampaignJobTargetItem, min(len(selected), maxJobTargetsReturn))
	for i := range items {
		items[i] = targetToJobItem(selected[i])
	}
	return items, len(selected), len(selected) > maxJobTargetsReturn, nil
}
