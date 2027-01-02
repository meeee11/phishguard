// Package campaign provides HTTP handlers for campaign CRUD, sending,
// targets, stats, reports, archives, exports, and war-room telemetry.
package campaign

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"phishguard/internal/api/dto"
	"phishguard/internal/api/handler/crud"
	"phishguard/internal/api/response"
	"phishguard/internal/api/shared"
	domaincampaign "phishguard/internal/domain/campaign"
	"phishguard/internal/geoip"
	"phishguard/internal/logutil"
	campaignservice "phishguard/internal/service/campaign"
	"phishguard/internal/service/events"
	"phishguard/internal/store"
	"phishguard/pkg/apperr"
	"phishguard/pkg/i18n"
	"phishguard/pkg/msg"
)

type precheckErrorResponse struct {
	response.ErrorResponse
	Ready    bool                           `json:"ready"`
	Blockers int                            `json:"blockers"`
	Warnings int                            `json:"warnings"`
	Items    []campaignservice.PrecheckItem `json:"items"`
}

func (p precheckErrorResponse) ProblemStatus() int { return p.Status }

type Handler struct {
	store        store.Store
	svc          *campaignservice.Service
	audit        shared.AuditFn
	wake         func()
	broker       *events.Broker
	geoip        *geoip.Service
	warRoomCache *shared.ReadCache
}

func New(st store.Store, svc *campaignservice.Service, a shared.AuditFn, w func(), b *events.Broker) *Handler {
	h := &Handler{store: st, svc: svc, audit: a, wake: w, broker: b, warRoomCache: shared.NewReadCache(1500*time.Millisecond, 64)}
	if b != nil {
		b.AddPublishHook(func(ev events.Event) {
			if ev.CampaignID == "" || ev.Topic != events.CampaignTopic(ev.CampaignID) {
				return
			}
			switch ev.Type {
			case events.TypeCampaignStatus:
				h.InvalidateWarRoom(ev.CampaignID)
			case events.TypeCampaignActivity:
				// Instant update when quiet; capped to once per 750ms during high-rate drills.
				h.warRoomCache.InvalidateScopeThrottled(ev.CampaignID, 750*time.Millisecond)
			}
		})
	}
	return h
}

func (h *Handler) InvalidateWarRoom(cid string) {
	if h != nil && h.warRoomCache != nil {
		h.warRoomCache.InvalidateScope(cid)
	}
}
func (h *Handler) InvalidateAllWarRooms() {
	if h != nil && h.warRoomCache != nil {
		h.warRoomCache.InvalidateAll()
	}
}
func (h *Handler) WarRoom(w http.ResponseWriter, r *http.Request) {
	cid := r.PathValue("id")
	h.warRoomCache.ServeJSON(w, r, cid+"\x00"+string(i18n.Lang(r.Context())), cid, "encode war room failed", func(ctx context.Context) (any, error) {
		return h.svc.BuildWarRoom(ctx, cid)
	})
}
func (h *Handler) SetGeoIP(g *geoip.Service) {
	h.geoip = g
	if h.svc != nil {
		h.svc.SetGeoIP(g)
	}
}
func (h *Handler) SetStatus(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) { h.setCampaignStatus(w, r, r.PathValue("id"), action) }
}
func (h *Handler) publishStatus(id string) {
	h.InvalidateWarRoom(id)
	h.broker.Publish(events.Event{Topic: events.CampaignTopic(id), Type: events.TypeCampaignStatus, CampaignID: id})
	h.broker.Publish(events.Event{Topic: events.TopicDashboard, Type: events.TypeCampaignStatus, CampaignID: id})
}
func (h *Handler) auditLog(r *http.Request, action, id, meta string) {
	crud.Audit(h.audit, r, action, "campaign", id, meta)
}
func (h *Handler) afterChange(r *http.Request, action, id, meta string, publish, wake bool) {
	if publish {
		h.publishStatus(id)
	} else {
		h.InvalidateWarRoom(id)
	}
	h.auditLog(r, action, id, meta)
	if wake && h.wake != nil {
		h.wake()
	}
}
func (h *Handler) mustCampaign(ctx context.Context, id string) store.Campaign {
	c, err := h.store.GetCampaign(ctx, id)
	return crud.Lookup("campaign.not_found", "campaign.query_failed", c, err)
}
func (h *Handler) mustMutableCampaign(ctx context.Context, id string) store.Campaign {
	c := h.mustCampaign(ctx, id)
	if c.ArchivedAt.Valid() {
		crud.Fail(apperr.NewConflictKey(msg.M("campaign.already_archived", nil)))
	}
	return c
}
func (h *Handler) ensureCampaignMutable(ctx context.Context, id string) {
	if h.store != nil {
		h.mustMutableCampaign(ctx, id)
	}
}
func (h *Handler) mustMutableID(r *http.Request) string {
	cid := r.PathValue("id")
	h.ensureCampaignMutable(r.Context(), cid)
	return cid
}
func nonNil[T any](s []T) []T { return crud.NonNil(s) }
func withExport(w http.ResponseWriter, r *http.Request, fn func()) {
	if done, ok := shared.BeginExport(w, r); ok {
		defer done()
		fn()
	}
}
func setDeadline(w http.ResponseWriter, d time.Duration, both bool) error {
	ctrl, t := http.NewResponseController(w), time.Now().Add(d)
	if both {
		_ = ctrl.SetReadDeadline(t)
	}
	return ctrl.SetWriteDeadline(t)
}
func writePrecheckFailed(w http.ResponseWriter, r *http.Request, p campaignservice.PrecheckResult) {
	response.WriteProblemExtended(w, precheckErrorResponse{
		ErrorResponse: response.NewEnvelope(w, http.StatusBadRequest, apperr.ErrPrecondition, "precheck.failed_hint", i18n.T(r.Context(), "precheck.failed_hint")),
		Ready:         p.Ready, Blockers: p.Blockers, Warnings: p.Warnings, Items: p.Items,
	})
}
func normalizeCampaign(ctx context.Context, c *store.Campaign) error {
	switch {
	case c.SendPerEmailIntervalSeconds < 0 || c.SendPerEmailIntervalMaxSeconds < 0:
		return apperr.NewValidation(i18n.T(ctx, "campaign.interval_negative"))
	case c.SendPerEmailIntervalSeconds > 3600 || c.SendPerEmailIntervalMaxSeconds > 3600:
		return apperr.NewValidation(i18n.T(ctx, "campaign.interval_too_large"))
	case c.SendPerEmailIntervalMaxSeconds > 0 && c.SendPerEmailIntervalMaxSeconds < c.SendPerEmailIntervalSeconds:
		return apperr.NewValidation(i18n.T(ctx, "campaign.interval_max_below_min"))
	}
	if c.BatchSchedule != "" {
		norm, err := domaincampaign.NormalizeBatchSchedule(c.BatchSchedule)
		if err != nil {
			return apperr.NewValidation(fmt.Sprintf("%s: %v", i18n.T(ctx, "campaign.batch_schedule_invalid"), err))
		}
		c.BatchSchedule = norm
	}
	return nil
}
func (h *Handler) validateBuildRecipe(ctx context.Context, c *store.Campaign) error {
	id := strings.TrimSpace(c.BuildRecipeID)
	if id == "" {
		c.BuildRecipeID = ""
		return nil
	}
	if h.store == nil {
		return nil
	}
	if _, err := h.store.GetRecipe(ctx, id); err != nil {
		return apperr.NewValidation("build_recipe_id not found")
	}
	c.BuildRecipeID = id
	return nil
}

func (h *Handler) mustOrgUnit(ctx context.Context, rawID string) store.OrgUnit {
	id := strings.TrimSpace(rawID)
	if id == "" {
		return store.OrgUnit{}
	}
	u, err := h.store.GetUnit(ctx, id)
	return crud.Lookup("org.not_found", "org.query_failed", u, err)
}

var senderRouteErrRules = []crud.ErrRule{
	{Target: store.ErrCampaignSenderRouteMissing, Make: apperr.NewValidationKey, Key: "smtp.pool_route_missing"},
}

// --- CRUD, Lifecycle, Targets & Stats ---

func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		page, pageSize := shared.PageParams(r)
		q := r.URL.Query()
		search, status, drillType := strings.TrimSpace(q.Get("q")), strings.TrimSpace(q.Get("status")), strings.ToLower(strings.TrimSpace(q.Get("type")))
		crud.ReqVal(status == "" || status == "archived" || store.CampaignStatus(status).Valid(), "campaign.invalid_status_filter")
		crud.ReqVal(drillType == "" || domaincampaign.ValidDrillType(drillType), "campaign.invalid_status_filter")
		list, total, err := h.store.ListCampaigns(store.WithCampaignType(shared.SortContext(r), drillType), search, status, page, pageSize)
		crud.WriteListResponse(w, r, list, total, page, pageSize, err, "campaign.query_failed")
	})
}
func (h *Handler) Get(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		response.WriteJSON(w, http.StatusOK, h.mustCampaign(r.Context(), r.PathValue("id")))
	})
}
func (h *Handler) Create(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		req := crud.MustDecodeValid[dto.CreateCampaignRequest](r)
		ctx := r.Context()
		c, rosterID, targetUnitID := req.Campaign(), strings.TrimSpace(req.RosterID), strings.TrimSpace(req.OrgUnitTargetID)
		if shared.MCPDisallowSending(ctx) && (c.Status == string(store.StatusScheduled) || c.Status == string(store.StatusRunning)) {
			crud.Fail(apperr.New(apperr.ErrForbidden, "MCP sending is disabled: cannot create a scheduled or running campaign"))
		}
		crud.Check(normalizeCampaign(ctx, &c))
		crud.Check(h.validateBuildRecipe(ctx, &c))
		orgUnit := h.mustOrgUnit(ctx, req.OrgUnitID)
		if strings.TrimSpace(c.OrgName) == "" && orgUnit.Name != "" {
			c.OrgName = orgUnit.Name
		}
		if targetUnitID != "" && targetUnitID != strings.TrimSpace(req.OrgUnitID) {
			h.mustOrgUnit(ctx, targetUnitID)
		}
		if rosterID != "" {
			_, err := h.store.GetRoster(ctx, rosterID)
			crud.MustLookupErr(err, "roster.not_found", "roster.query_failed")
		}
		emails, created := req.TargetsList(), store.Campaign{}
		createErr := func() error {
			if len(emails) == 0 && rosterID == "" && targetUnitID == "" && len(req.PersonIDs) == 0 {
				var e error
				created, e = h.svc.CreateCampaign(ctx, c)
				return e
			}
			return h.store.RunInTx(ctx, func(tx context.Context) error {
				var terr error
				if created, terr = h.svc.CreateCampaign(tx, c); terr != nil {
					return terr
				}
				add := func(n, _ int, e error) error { created.TargetCount += n; return e }
				if len(emails) > 0 {
					n, e := h.store.AddTargetsWithRoster(tx, created.ID, emails, rosterID)
					terr = add(n, 0, e)
				} else if rosterID != "" {
					terr = add(h.store.AddTargetsFromRoster(tx, created.ID, rosterID))
				}
				if terr == nil && targetUnitID != "" {
					terr = add(h.store.AddTargetsFromOrgUnit(tx, created.ID, targetUnitID, req.IncludeDescendants == nil || *req.IncludeDescendants))
				}
				if terr == nil && len(req.PersonIDs) > 0 {
					terr = add(h.store.AddTargetsByPersonIDs(tx, created.ID, req.PersonIDs))
				}
				return terr
			})
		}()
		crud.MustMappedErr(createErr, "create failed", senderRouteErrRules)
		h.afterChange(r, "campaign_created", created.ID, "{}", true, true)
		response.WriteJSON(w, http.StatusCreated, created)
	})
}
func (h *Handler) Update(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		ctx := r.Context()
		existing := h.mustMutableCampaign(ctx, r.PathValue("id"))
		req := crud.MustDecode[dto.UpdateCampaignRequest](r)
		if !crud.EnsureRevision(w, r, req.ExpectedRevision, existing.UpdatedAt.UnixMilli()) {
			return
		}
		crud.MustValid(req.Validate(ctx))
		var resolvedOrg store.OrgUnit
		if req.OrgUnitID != nil {
			resolvedOrg = h.mustOrgUnit(ctx, *req.OrgUnitID)
		}
		before := existing
		req.ApplyTo(&existing)
		if req.OrgUnitID != nil {
			trimmedOrgID := strings.TrimSpace(*req.OrgUnitID)
			if trimmedOrgID == "" && req.OrgName == nil {
				existing.OrgName = ""
			} else if trimmedOrgID != "" &&
				(req.OrgName == nil || strings.TrimSpace(*req.OrgName) == "") &&
				(trimmedOrgID != before.OrgUnitID || strings.TrimSpace(existing.OrgName) == "") &&
				resolvedOrg.Name != "" {
				existing.OrgName = resolvedOrg.Name
			}
		}
		crud.Check(normalizeCampaign(ctx, &existing))
		crud.Check(h.validateBuildRecipe(ctx, &existing))
		scheduleChanged := !existing.ScheduledAt.Equal(before.ScheduledAt) || existing.BatchSchedule != before.BatchSchedule
		cadenceChanged := (existing.SendBatchSize != before.SendBatchSize || existing.SendIntervalSeconds != before.SendIntervalSeconds) &&
			existing.ScheduledAt.Valid() && existing.BatchSchedule == ""
		replaceJobs := scheduleChanged || cadenceChanged
		if shared.MCPDisallowSending(ctx) {
			becomesActive := existing.Status == string(store.StatusScheduled) || existing.Status == string(store.StatusRunning)
			wasNonDraft := before.Status != string(store.StatusDraft)
			if (becomesActive && before.Status == string(store.StatusDraft)) || (wasNonDraft && replaceJobs) {
				crud.Fail(apperr.New(apperr.ErrForbidden, "MCP sending is disabled: cannot arm or reschedule an active campaign"))
			}
		}
		c, err := h.svc.UpdateCampaign(ctx, existing, replaceJobs)
		crud.MustLookupMappedErr(err, "campaign.not_found", "campaign.update_failed", senderRouteErrRules)
		auditFields := func(x store.Campaign) map[string]any {
			return map[string]any{"name": x.Name, "org_name": x.OrgName, "org_unit_id": x.OrgUnitID, "smtp_account_id": x.SMTPAccountID, "smtp_pool_id": x.SMTPPoolID, "email_template_id": x.EmailTemplateID, "build_recipe_id": x.BuildRecipeID, "site_service_id": x.SiteServiceID, "send_batch_size": x.SendBatchSize, "send_interval_seconds": x.SendIntervalSeconds, "scheduled_at": x.ScheduledAt.UnixMilli(), "batch_schedule": x.BatchSchedule, "track_pixel": x.TrackPixel, "redact_passwords": x.RedactPasswords}
		}
		h.afterChange(r, "campaign_updated", c.ID, shared.AuditChangeDiff(c.Name, auditFields(before), auditFields(c)), true, true)
		response.WriteJSON(w, http.StatusOK, c)
	})
}
func removeArchiveFile(label, id, path string) {
	if path != "" {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			logutil.Warnf("%s campaign %s: remove archive: %v", label, id, err)
		}
	}
}
func (h *Handler) Delete(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		id := r.PathValue("id")
		archivePath, err := h.svc.DeleteCampaign(r.Context(), id)
		crud.CheckInt(err, "delete failed")
		removeArchiveFile("delete", id, archivePath)
		h.afterChange(r, "campaign_deleted", id, "{}", true, false)
		w.WriteHeader(http.StatusNoContent)
	})
}
func (h *Handler) BatchDelete(w http.ResponseWriter, r *http.Request) {
	crud.BatchIDs(w, r, shared.MaxBatchSize, func(ctx context.Context, id string) error {
		archivePath, err := h.svc.DeleteCampaign(ctx, id)
		if err != nil {
			return err
		}
		removeArchiveFile("batch delete", id, archivePath)
		h.publishStatus(id)
		return nil
	}, h.audit, "campaigns_batch_deleted", "campaign")
}

var statusActionMap = map[string]string{"start": string(store.StatusRunning), "pause": string(store.StatusPaused), "complete": string(store.StatusCompleted), "cancel": string(store.StatusCancelled)}

var statusTransitionRules = []crud.ErrRule{
	{Target: campaignservice.ErrInvalidCampaignTransition, Make: apperr.NewConflictKey, Key: "campaign.status_not_allowed"},
	{Target: campaignservice.ErrResumeUncoveredTargets, Make: apperr.NewPreconditionKey, Key: "campaign.resume_has_unplanned"},
}

func (h *Handler) setCampaignStatus(w http.ResponseWriter, r *http.Request, id, action string) {
	crud.Serve(w, r, func() {
		if action == "start" {
			h.mustAllowMCPSending(r)
		}
		campaign := h.mustMutableCampaign(r.Context(), id)
		targetStatus := statusActionMap[action]
		crud.ReqVal(!((action == "complete" || action == "cancel") && campaign.Status == string(store.StatusDraft)), "campaign.draft_cannot_finish")
		if !campaignservice.CanTransitionCampaign(campaign.Status, targetStatus) {
			crud.Fail(apperr.NewConflictKey(msg.M("campaign.status_not_allowed", nil)))
		}
		if action == "start" {
			precheck, err := h.svc.BuildPrecheck(r.Context(), id)
			crud.CheckInt(err, "precheck failed")
			if !precheck.Ready && !canResumePausedActivityWithoutPending(campaign, precheck) {
				writePrecheckFailed(w, r, precheck)
				return
			}
		}
		updated, err := h.svc.SetCampaignStatusAndSyncJobs(r.Context(), id, targetStatus)
		crud.MustMappedErr(err, "status change failed", statusTransitionRules)
		h.afterChange(r, "campaign_"+action, id, "{}", true, true)
		response.WriteJSON(w, http.StatusOK, dto.StatusResponse{Status: updated.Status})
	})
}
func canResumePausedActivityWithoutPending(c store.Campaign, p campaignservice.PrecheckResult) bool {
	return c.Status == string(store.StatusPaused) && p.NoPendingTargets &&
		slices.ContainsFunc(p.Items, func(it campaignservice.PrecheckItem) bool { return it.Blocking }) &&
		!slices.ContainsFunc(p.Items, func(it campaignservice.PrecheckItem) bool { return it.Blocking && it.Key != "targets" })
}
func (h *Handler) Precheck(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		v, err := h.svc.BuildPrecheck(r.Context(), r.PathValue("id"))
		crud.CheckInt(err, "precheck failed")
		response.WriteJSON(w, http.StatusOK, v)
	})
}
func (h *Handler) Clone(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		id := r.PathValue("id")
		clone, err := h.store.CloneCampaign(r.Context(), id)
		crud.MustLookupErr(err, "campaign.not_found", "campaign.clone_failed")
		h.afterChange(r, "campaign_cloned", clone.ID, fmt.Sprintf(`{"source":"%s"}`, id), true, true)
		response.WriteJSON(w, http.StatusCreated, clone)
	})
}
func (h *Handler) DeletionImpact(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		id := r.PathValue("id")
		h.mustCampaign(r.Context(), id)
		v, err := h.store.CampaignDeletionImpact(r.Context(), id)
		crud.CheckInt(err, "query failed")
		response.WriteJSON(w, http.StatusOK, v)
	})
}
