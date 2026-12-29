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
func (h *Handler) getCampaign(w http.ResponseWriter, r *http.Request, id string) (store.Campaign, bool) {
	return crud.GetByID(w, r, id, h.store.GetCampaign, "campaign.not_found", "campaign.query_failed")
}
func (h *Handler) getMutableCampaign(w http.ResponseWriter, r *http.Request, id string) (store.Campaign, bool) {
	c, ok := h.getCampaign(w, r, id)
	if ok && c.ArchivedAt.Valid() {
		return c, !fail(w, r, errKey(apperr.ErrConflict, "campaign.already_archived"))
	}
	return c, ok
}
func (h *Handler) ensureCampaignMutable(w http.ResponseWriter, r *http.Request, id string) bool {
	if h.store == nil {
		return true
	}
	_, ok := h.getMutableCampaign(w, r, id)
	return ok
}
func (h *Handler) mutableID(w http.ResponseWriter, r *http.Request) (string, bool) {
	cid := r.PathValue("id")
	return cid, h.ensureCampaignMutable(w, r, cid)
}

type (
	condKey = crud.CondKey
	errMap  = crud.ErrMap
)

func tern[T any](cond bool, a, b T) T { return crud.Tern(cond, a, b) }
func nonNil[T any](s []T) []T         { return crud.NonNil(s) }
func errKey(code apperr.ErrorCode, key string) error {
	return crud.ErrKey(code, key)
}
func fail(w http.ResponseWriter, r *http.Request, err error) bool {
	return crud.WriteErr(w, r, err)
}
func failInt(w http.ResponseWriter, r *http.Request, phrase string, err error) bool {
	return crud.WriteInternal(w, r, phrase, err)
}
func failCond(w http.ResponseWriter, r *http.Request, checks ...condKey) bool {
	return crud.WriteCond(w, r, checks...)
}
func matchErr(err error, rules ...errMap) error { return crud.MatchErr(err, rules...) }
func failMapped(w http.ResponseWriter, r *http.Request, err error, phrase string, rules ...errMap) bool {
	return crud.WriteMapped(w, r, err, phrase, rules...)
}
func failLookup(w http.ResponseWriter, r *http.Request, err error, notFoundKey, failKey string, rules ...errMap) bool {
	return crud.WriteLookupMapped(w, r, err, notFoundKey, failKey, rules...)
}
func writeOrInternal(w http.ResponseWriter, r *http.Request, status int, v any, err error, phrase string) {
	crud.WriteOrInternal(w, r, status, v, err, phrase)
}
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
	for _, ck := range []condKey{
		{Bad: c.SendPerEmailIntervalSeconds < 0 || c.SendPerEmailIntervalMaxSeconds < 0, Key: "campaign.interval_negative"},
		{Bad: c.SendPerEmailIntervalSeconds > 3600 || c.SendPerEmailIntervalMaxSeconds > 3600, Key: "campaign.interval_too_large"},
		{Bad: c.SendPerEmailIntervalMaxSeconds > 0 && c.SendPerEmailIntervalMaxSeconds < c.SendPerEmailIntervalSeconds, Key: "campaign.interval_max_below_min"},
	} {
		if ck.Bad {
			return apperr.NewValidation(i18n.T(ctx, ck.Key))
		}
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

func (h *Handler) resolveOrgUnit(w http.ResponseWriter, r *http.Request, rawID string) (store.OrgUnit, bool) {
	id := strings.TrimSpace(rawID)
	if id == "" {
		return store.OrgUnit{}, true
	}
	return crud.GetByID(w, r, id, h.store.GetUnit, "org.not_found", "org.query_failed")
}

// --- CRUD, Lifecycle, Targets & Stats ---

func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	page, pageSize := shared.PageParams(r)
	q := r.URL.Query()
	search, status, drillType := strings.TrimSpace(q.Get("q")), strings.TrimSpace(q.Get("status")), strings.ToLower(strings.TrimSpace(q.Get("type")))
	if failCond(w, r,
		condKey{Bad: status != "" && status != "archived" && !store.CampaignStatus(status).Valid(), Key: "campaign.invalid_status_filter"},
		condKey{Bad: drillType != "" && !domaincampaign.ValidDrillType(drillType), Key: "campaign.invalid_status_filter"},
	) {
		return
	}
	list, total, err := h.store.ListCampaigns(store.WithCampaignType(shared.SortContext(r), drillType), search, status, page, pageSize)
	crud.WriteListResponse(w, r, list, total, page, pageSize, err, "campaign.query_failed")
}
func (h *Handler) Get(w http.ResponseWriter, r *http.Request) {
	if c, ok := h.getCampaign(w, r, r.PathValue("id")); ok {
		response.WriteJSON(w, http.StatusOK, c)
	}
}
func (h *Handler) Create(w http.ResponseWriter, r *http.Request) {
	req, ok := crud.DecodeValid[dto.CreateCampaignRequest](w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	c, versionID, targetUnitID := req.Campaign(), strings.TrimSpace(req.RosterVersionID), strings.TrimSpace(req.OrgUnitTargetID)
	if shared.MCPDisallowSending(ctx) && (c.Status == string(store.StatusScheduled) || c.Status == string(store.StatusRunning)) {
		fail(w, r, apperr.New(apperr.ErrForbidden, "MCP sending is disabled: cannot create a scheduled or running campaign"))
		return
	}
	if fail(w, r, normalizeCampaign(ctx, &c)) {
		return
	}
	if fail(w, r, h.validateBuildRecipe(ctx, &c)) {
		return
	}
	orgUnit, ok := h.resolveOrgUnit(w, r, req.OrgUnitID)
	if !ok {
		return
	}
	if strings.TrimSpace(c.OrgName) == "" && orgUnit.Name != "" {
		c.OrgName = orgUnit.Name
	}
	if targetUnitID != "" && targetUnitID != strings.TrimSpace(req.OrgUnitID) {
		if _, ok := h.resolveOrgUnit(w, r, targetUnitID); !ok {
			return
		}
	}
	if versionID != "" {
		if _, ok := crud.GetByID(w, r, versionID, h.store.GetRosterVersion, "roster.not_found", "roster.query_failed"); !ok {
			return
		}
	}
	emails, created := req.TargetsList(), store.Campaign{}
	createErr := func() error {
		if len(emails) == 0 && versionID == "" && targetUnitID == "" && len(req.PersonIDs) == 0 {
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
				n, e := h.store.AddTargetsWithRosterVersion(tx, created.ID, emails, versionID)
				terr = add(n, 0, e)
			} else if versionID != "" {
				terr = add(h.store.AddTargetsFromRosterVersion(tx, created.ID, versionID))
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
	if !failMapped(w, r, createErr, "create failed", errMap{Target: store.ErrCampaignSenderRouteMissing, Code: apperr.ErrValidation, Key: "smtp.pool_route_missing"}) {
		h.afterChange(r, "campaign_created", created.ID, "{}", true, true)
		response.WriteJSON(w, http.StatusCreated, created)
	}
}
func (h *Handler) Update(w http.ResponseWriter, r *http.Request) {
	existing, ok := h.getMutableCampaign(w, r, r.PathValue("id"))
	if !ok {
		return
	}
	req, ok := crud.DecodeJSON[dto.UpdateCampaignRequest](w, r)
	if !ok || !crud.EnsureRevision(w, r, req.ExpectedRevision, existing.UpdatedAt.UnixMilli()) {
		return
	}
	if v := req.Validate(r.Context()); !v.Valid() {
		response.WriteValidationErrors(w, r, v.Errors())
		return
	}
	var resolvedOrg store.OrgUnit
	if req.OrgUnitID != nil {
		u, ok := h.resolveOrgUnit(w, r, *req.OrgUnitID)
		if !ok {
			return
		}
		resolvedOrg = u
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
	if fail(w, r, normalizeCampaign(r.Context(), &existing)) {
		return
	}
	if fail(w, r, h.validateBuildRecipe(r.Context(), &existing)) {
		return
	}
	scheduleChanged := !existing.ScheduledAt.Equal(before.ScheduledAt) || existing.BatchSchedule != before.BatchSchedule
	cadenceChanged := (existing.SendBatchSize != before.SendBatchSize || existing.SendIntervalSeconds != before.SendIntervalSeconds) &&
		existing.ScheduledAt.Valid() && existing.BatchSchedule == ""
	replaceJobs := scheduleChanged || cadenceChanged
	if shared.MCPDisallowSending(r.Context()) {
		becomesActive := existing.Status == string(store.StatusScheduled) || existing.Status == string(store.StatusRunning)
		wasNonDraft := before.Status != string(store.StatusDraft)
		if (becomesActive && before.Status == string(store.StatusDraft)) || (wasNonDraft && replaceJobs) {
			fail(w, r, apperr.New(apperr.ErrForbidden, "MCP sending is disabled: cannot arm or reschedule an active campaign"))
			return
		}
	}
	c, err := h.svc.UpdateCampaign(r.Context(), existing, replaceJobs)
	if failLookup(w, r, err, "campaign.not_found", "campaign.update_failed", errMap{Target: store.ErrCampaignSenderRouteMissing, Code: apperr.ErrValidation, Key: "smtp.pool_route_missing"}) {
		return
	}
	auditFields := func(x store.Campaign) map[string]any {
		return map[string]any{"name": x.Name, "org_name": x.OrgName, "org_unit_id": x.OrgUnitID, "smtp_account_id": x.SMTPAccountID, "smtp_pool_id": x.SMTPPoolID, "email_template_id": x.EmailTemplateID, "build_recipe_id": x.BuildRecipeID, "site_service_id": x.SiteServiceID, "send_batch_size": x.SendBatchSize, "send_interval_seconds": x.SendIntervalSeconds, "scheduled_at": x.ScheduledAt.UnixMilli(), "batch_schedule": x.BatchSchedule, "track_pixel": x.TrackPixel, "redact_passwords": x.RedactPasswords}
	}
	h.afterChange(r, "campaign_updated", c.ID, shared.AuditChangeDiff(c.Name, auditFields(before), auditFields(c)), true, true)
	response.WriteJSON(w, http.StatusOK, c)
}
func removeArchiveFile(label, id, path string) {
	if path != "" {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			logutil.Warnf("%s campaign %s: remove archive: %v", label, id, err)
		}
	}
}
func (h *Handler) Delete(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if archivePath, err := h.svc.DeleteCampaign(r.Context(), id); !failInt(w, r, "delete failed", err) {
		removeArchiveFile("delete", id, archivePath)
		h.afterChange(r, "campaign_deleted", id, "{}", true, false)
		w.WriteHeader(http.StatusNoContent)
	}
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

func (h *Handler) setCampaignStatus(w http.ResponseWriter, r *http.Request, id, action string) {
	if action == "start" && h.rejectIfMCPSendingDisabled(w, r) {
		return
	}
	campaign, ok := h.getMutableCampaign(w, r, id)
	targetStatus := statusActionMap[action]
	if !ok || failCond(w, r, condKey{Bad: (action == "complete" || action == "cancel") && campaign.Status == string(store.StatusDraft), Key: "campaign.draft_cannot_finish"}) {
		return
	}
	if !campaignservice.CanTransitionCampaign(campaign.Status, targetStatus) {
		fail(w, r, errKey(apperr.ErrConflict, "campaign.status_not_allowed"))
		return
	}
	if action == "start" {
		precheck, err := h.svc.BuildPrecheck(r.Context(), id)
		if failInt(w, r, "precheck failed", err) {
			return
		}
		if !precheck.Ready && !canResumePausedActivityWithoutPending(campaign, precheck) {
			writePrecheckFailed(w, r, precheck)
			return
		}
	}
	updated, err := h.svc.SetCampaignStatusAndSyncJobs(r.Context(), id, targetStatus)
	if !failMapped(w, r, err, "status change failed", errMap{Target: campaignservice.ErrInvalidCampaignTransition, Code: apperr.ErrConflict, Key: "campaign.status_not_allowed"}, errMap{Target: campaignservice.ErrResumeUncoveredTargets, Code: apperr.ErrPrecondition, Key: "campaign.resume_has_unplanned"}) {
		h.afterChange(r, "campaign_"+action, id, "{}", true, true)
		response.WriteJSON(w, http.StatusOK, dto.StatusResponse{Status: updated.Status})
	}
}
func canResumePausedActivityWithoutPending(c store.Campaign, p campaignservice.PrecheckResult) bool {
	return c.Status == string(store.StatusPaused) && p.NoPendingTargets &&
		slices.ContainsFunc(p.Items, func(it campaignservice.PrecheckItem) bool { return it.Blocking }) &&
		!slices.ContainsFunc(p.Items, func(it campaignservice.PrecheckItem) bool { return it.Blocking && it.Key != "targets" })
}
func (h *Handler) Precheck(w http.ResponseWriter, r *http.Request) {
	v, err := h.svc.BuildPrecheck(r.Context(), r.PathValue("id"))
	writeOrInternal(w, r, http.StatusOK, v, err, "precheck failed")
}
func (h *Handler) Clone(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if clone, err := h.store.CloneCampaign(r.Context(), id); !failLookup(w, r, err, "campaign.not_found", "campaign.clone_failed") {
		h.afterChange(r, "campaign_cloned", clone.ID, fmt.Sprintf(`{"source":"%s"}`, id), true, true)
		response.WriteJSON(w, http.StatusCreated, clone)
	}
}
func (h *Handler) DeletionImpact(w http.ResponseWriter, r *http.Request) {
	if id := r.PathValue("id"); func() bool { _, ok := h.getCampaign(w, r, id); return ok }() {
		v, err := h.store.CampaignDeletionImpact(r.Context(), id)
		writeOrInternal(w, r, http.StatusOK, v, err, "query failed")
	}
}
