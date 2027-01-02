package campaign

import (
	"archive/zip"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"phishguard/internal/api/dto"
	"phishguard/internal/api/handler/crud"
	"phishguard/internal/api/response"
	"phishguard/internal/api/shared"
	"phishguard/internal/logutil"
	campaignservice "phishguard/internal/service/campaign"
	"phishguard/internal/store"
	"phishguard/internal/util"
	"phishguard/pkg/apperr"
	"phishguard/pkg/i18n"
	"phishguard/pkg/msg"
)

const (
	maxArchiveUpload         = 2 << 30
	archiveIODeadline        = 30 * time.Minute
	attachmentDownloadWindow = 10 * time.Minute
)

var (
	archiveErrRules = []crud.ErrRule{
		{Target: store.ErrNotFound, Make: apperr.NewNotFoundKey, Key: "campaign.not_found"},
		{Target: store.ErrCampaignAlreadyArchived, Make: apperr.NewConflictKey, Key: "campaign.already_archived"},
		{Target: store.ErrCampaignNotArchivable, Make: apperr.NewConflictKey, Key: "campaign.archive_not_allowed"},
		{Target: store.ErrCampaignNotArchived, Make: apperr.NewConflictKey, Key: "campaign.not_archived"},
	}
	sendEndedRules = []crud.ErrRule{
		{Target: campaignservice.ErrCampaignEnded, Make: apperr.NewPreconditionKey, Key: "campaign.finished_cannot_send"},
	}
	resendErrRules = []crud.ErrRule{
		{Target: campaignservice.ErrCampaignEnded, Make: apperr.NewPreconditionKey, Key: "campaign.finished_cannot_resend"},
		{Target: campaignservice.ErrTargetPending, Make: apperr.NewPreconditionKey, Key: "campaign.target_pending_cannot_resend"},
		{Target: campaignservice.ErrTargetBusy, Make: apperr.NewConflictKey, Key: "campaign.target_busy"},
		{Target: campaignservice.ErrTargetNotFound, Make: apperr.NewNotFoundKey, Key: "campaign.target_not_found"},
	}
	resendSenderRules = []crud.ErrRule{
		{Target: campaignservice.ErrNoHealthySender, Make: apperr.NewServiceUnavailableKey, Key: "campaign.no_healthy_sender"},
		{Target: campaignservice.ErrRoutedSenderUnavailable, Make: apperr.NewServiceUnavailableKey, Key: "campaign.no_healthy_sender"},
	}
	testSendPrecondRules = []crud.ErrRule{
		{Target: store.ErrNotFound, Make: apperr.NewNotFoundKey, Key: "campaign.not_found"},
		{Target: store.ErrCampaignAlreadyArchived, Make: apperr.NewConflictKey, Key: "campaign.archived_read_only"},
		{Target: campaignservice.ErrPreviewSenderMissing, Make: apperr.NewPreconditionKey, Key: "campaign.test_send_sender_missing"},
		{Target: campaignservice.ErrPreviewTemplateMissing, Make: apperr.NewPreconditionKey, Key: "campaign.test_send_template_missing"},
		{Target: campaignservice.ErrPreviewTemplateEmpty, Make: apperr.NewPreconditionKey, Key: "campaign.test_send_template_empty"},
	}
)

func (h *Handler) mustAllowMCPSending(r *http.Request) {
	if shared.MCPDisallowSending(r.Context()) {
		crud.Fail(apperr.New(apperr.ErrForbidden, "MCP sending is disabled by operator policy"))
	}
}

func (h *Handler) SendEmails(w http.ResponseWriter, r *http.Request) {
	if shared.MCPDisallowSending(r.Context()) {
		response.WriteAppError(w, r, apperr.New(apperr.ErrForbidden, "MCP sending is disabled by operator policy"))
		return
	}
	shared.RunCommanded(w, r, "campaign.send", func(w http.ResponseWriter, r *http.Request) {
		crud.Serve(w, r, func() {
			cid := h.mustMutableID(r)
			precheck, err := h.svc.BuildPrecheck(r.Context(), cid)
			crud.MustLookupErr(err, "campaign.not_found", "campaign.query_failed")
			if !precheck.Ready {
				writePrecheckFailed(w, r, precheck)
				return
			}
			job, err := h.svc.EnqueueImmediateSend(r.Context(), cid)
			crud.MustMappedErr(err, "job create failed", sendEndedRules)
			h.afterChange(r, "campaign_send", cid, fmt.Sprintf(`{"job_id":"%s","queued":1}`, job.ID), false, false)
			response.WriteJSON(w, http.StatusAccepted, dto.SendCampaignResponse{Queued: 1, JobID: job.ID})
		})
	})
}

func (h *Handler) ResendEmail(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		h.mustAllowMCPSending(r)
		cid := h.mustMutableID(r)
		_ = setDeadline(w, campaignservice.ManualResendWindow, false)
		outcome, err := h.svc.ManualResend(r.Context(), cid, r.PathValue("targetId"))
		crud.MustLookupMappedErr(err, "campaign.not_found", "campaign.query_failed", resendErrRules)
		switch {
		case outcome.SendErr != nil:
			crud.MustMappedErr(outcome.SendErr, "resend failed", resendSenderRules)
		case outcome.RecordErr != nil:
			crud.Fail(apperr.NewKey(apperr.ErrInternal, msg.M("campaign.resend_outcome_unrecorded", nil)))
		case outcome.Withdrawn:
			crud.Fail(apperr.NewConflictKey(msg.M("campaign.target_removed_during_send", nil)))
		default:
			body, _ := json.Marshal(map[string]string{"target": outcome.Email})
			h.afterChange(r, "campaign_resend", cid, string(body), false, false)
			response.WriteJSON(w, http.StatusOK, dto.StatusResponse{Status: "sent"})
		}
	})
}

func (h *Handler) BatchResendTargets(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		h.mustAllowMCPSending(r)
		cid := h.mustMutableID(r)
		req := crud.MustDecode[dto.BatchIDsRequest](r)
		ids := shared.NormalizeBatchIDs(req.IDs, 200)
		crud.ReqVal(len(ids) > 0, "batch.ids_required")
		_ = setDeadline(w, time.Duration(min(len(ids), 20))*campaignservice.ManualResendWindow, false)
		ctx := r.Context()
		rules := append([]crud.ErrRule{{Target: store.ErrNotFound, Make: apperr.NewNotFoundKey, Key: "campaign.not_found"}}, append(resendErrRules, resendSenderRules...)...)
		type itemRes struct {
			id  string
			err error
		}
		results := make([]itemRes, len(ids))
		sem := make(chan struct{}, 4)
		var wg sync.WaitGroup
		for i, tid := range ids {
			wg.Add(1)
			go func(idx int, targetID string) {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				outcome, err := h.svc.ManualResend(ctx, cid, targetID)
				if err == nil {
					switch {
					case outcome.SendErr != nil:
						err = outcome.SendErr
					case outcome.RecordErr != nil:
						err = apperr.NewKey(apperr.ErrInternal, msg.M("campaign.resend_outcome_unrecorded", nil))
					case outcome.Withdrawn:
						err = apperr.NewConflictKey(msg.M("campaign.target_removed_during_send", nil))
					}
				}
				results[idx] = itemRes{id: targetID, err: err}
			}(i, tid)
		}
		wg.Wait()
		resp := dto.BatchResultResponse{Succeeded: []string{}, Failed: []dto.BatchItemError{}}
		for _, rItem := range results {
			if rItem.err != nil {
				resp.Failed = append(resp.Failed, dto.BatchItemError{ID: rItem.id, Error: crud.BatchItemErrorMessage(ctx, rItem.err, rules...)})
			} else {
				resp.Succeeded = append(resp.Succeeded, rItem.id)
			}
		}
		if len(resp.Succeeded) > 0 {
			h.afterChange(r, "campaign_batch_resend", cid, fmt.Sprintf(`{"count":%d,"failed":%d}`, len(resp.Succeeded), len(resp.Failed)), false, false)
		}
		response.WriteJSON(w, http.StatusOK, resp)
	})
}

func (h *Handler) RetryFailedTargets(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		h.mustAllowMCPSending(r)
		cid := h.mustMutableID(r)
		if f, ferr := h.store.GetCampaignFunnel(r.Context(), cid); ferr == nil && f.Failed > 0 {
			precheck, perr := h.svc.BuildPrecheck(r.Context(), cid)
			crud.MustLookupErr(perr, "campaign.not_found", "campaign.query_failed")
			if !precheck.Ready {
				writePrecheckFailed(w, r, precheck)
				return
			}
		}
		count, job, err := h.svc.RetryFailedTargets(r.Context(), cid)
		crud.MustLookupMappedErr(err, "campaign.not_found", "campaign.retry_failed", sendEndedRules)
		if job.ID == "" {
			response.WriteJSON(w, http.StatusOK, dto.RetryFailedResponse{Retried: 0, Message: i18n.T(r.Context(), "campaign.no_failed_targets")})
			return
		}
		h.afterChange(r, "campaign_retry_failed", cid, fmt.Sprintf(`{"retried":%d,"job_id":"%s"}`, count, job.ID), false, false)
		response.WriteJSON(w, http.StatusOK, dto.RetryFailedResponse{Retried: count, JobID: job.ID})
	})
}

func (h *Handler) TestSend(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		h.mustAllowMCPSending(r)
		cid := h.mustMutableID(r)
		req := crud.MustDecodeValid[dto.CampaignTestSendRequest](r)
		_ = setDeadline(w, campaignservice.PreviewSendWindow, false)
		res, err := h.svc.SendCampaignPreviewEmail(r.Context(), cid, req.Email, req.DisplayName)
		if err != nil {
			for _, rule := range testSendPrecondRules {
				if errors.Is(err, rule.Target) {
					crud.Fail(rule.Make(msg.M(rule.Key, nil)))
				}
			}
		}
		meta := map[string]any{"recipient": req.Email, "smtp_account": res.SMTPAccountName, "success": err == nil}
		out := dto.CampaignTestSendResponse{Success: err == nil, SMTPAccountName: res.SMTPAccountName, DKIMSigned: res.DKIMSigned, HeadersApplied: res.HeadersApplied, InlineQRCount: res.InlineQRCount, AttachmentCount: res.AttachmentCount}
		if err != nil {
			out.Message = i18n.RenderCtx(r.Context(), msg.M("campaign.test_send_failed", msg.Params{"error": err.Error()}))
		} else {
			meta["dkim_signed"] = res.DKIMSigned
			out.Message = i18n.RenderCtx(r.Context(), msg.M("campaign.test_send_success", msg.Params{"email": req.Email}))
		}
		detail, _ := json.Marshal(meta)
		h.auditLog(r, "campaign_test_send", cid, string(detail))
		response.WriteJSON(w, http.StatusOK, out)
	})
}

func (h *Handler) HandleArchive(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		_ = setDeadline(w, archiveIODeadline, true)
		id := r.PathValue("id")
		info, err := h.svc.ArchiveCampaign(r.Context(), id, shared.ActorName(r.Context(), ""))
		crud.MustMappedErr(err, "campaign.archive_failed", archiveErrRules)
		h.afterChange(r, "campaign_archived", id, fmt.Sprintf(`{"archive_size":%d}`, info.Size), true, false)
		response.WriteJSON(w, http.StatusOK, info)
	})
}

func (h *Handler) HandleRestore(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		_ = setDeadline(w, archiveIODeadline, true)
		id := r.PathValue("id")
		uploadPath, cleanup, err := receiveArchiveUpload(w, r)
		crud.Check(err)
		defer cleanup()
		c, err := h.svc.RestoreCampaign(r.Context(), id, uploadPath)
		crud.MustMappedErr(err, "campaign.restore_failed", archiveErrRules)
		h.afterChange(r, "campaign_restored", id, "{}", true, false)
		response.WriteJSON(w, http.StatusOK, c)
	})
}

func (h *Handler) HandleArchiveDownload(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		_ = setDeadline(w, archiveIODeadline, true)
		id := r.PathValue("id")
		path, name, size, err := h.svc.ArchiveFilePath(r.Context(), id)
		crud.MustMappedErr(err, "campaign.archive_failed", archiveErrRules)
		h.auditLog(r, "campaign_archive_downloaded", id, fmt.Sprintf(`{"archive_size":%d}`, size))
		response.WriteDownloadHeaders(w, "application/zip", name, size)
		http.ServeFile(w, r, path)
	})
}

func receiveArchiveUpload(w http.ResponseWriter, r *http.Request) (string, func(), error) {
	noop := func() {}
	if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || !strings.HasPrefix(mt, "multipart/") {
		return "", noop, nil
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxArchiveUpload)
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		return "", noop, apperr.NewValidationKey(msg.M("campaign.archive_upload_invalid", nil))
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	file, _, err := r.FormFile("archive")
	if err != nil {
		return "", noop, apperr.NewValidationKey(msg.M("campaign.archive_upload_missing", nil))
	}
	defer file.Close()
	tmp, err := os.CreateTemp("", "phishguard-restore-*.zip")
	if err != nil {
		return "", noop, apperr.NewInternal("create restore file", err)
	}
	name, clean := tmp.Name(), func() { _ = os.Remove(tmp.Name()) }
	_, cpErr := io.Copy(tmp, file)
	if closeErr := tmp.Close(); cpErr != nil || closeErr != nil {
		clean()
		return "", noop, apperr.NewInternal("store restore file", util.Pick(cpErr != nil, cpErr, closeErr))
	}
	return name, clean, nil
}

func (h *Handler) DistributionLinks(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		cid := h.mustMutableID(r)
		var req dto.CampaignLinksRequest
		crud.Check(crud.DecodeOptional(r, &req))
		crud.ReqVal(len(req.Targets) > 0 || req.All, "campaign.distribution_selection_required")
		links, err := h.svc.GenerateDistributionLinks(r.Context(), cid, req.Targets, req.All, req.MarkSent)
		crud.Check(err)
		h.afterChange(r, "campaign_links_generated", cid, fmt.Sprintf(`{"count":%d,"mark_sent":%v}`, len(links), req.MarkSent), false, false)
		items := make([]dto.DistributionLinkItem, len(links))
		for i, l := range links {
			items[i] = dto.DistributionLinkItem{TargetID: l.TargetID, Email: l.Email, DisplayName: l.DisplayName, URL: l.URL}
		}
		response.WriteJSON(w, http.StatusOK, dto.DistributionLinksResponse{Links: items})
	})
}

func (h *Handler) decorateLinkStatuses(ctx context.Context, cid string, statuses []store.TargetLinkStatus, logErr bool) []dto.TargetLinkRow {
	var urls map[string]string
	if len(statuses) > 0 && h.svc != nil {
		ids := make([]string, len(statuses))
		for i, s := range statuses {
			ids[i] = s.TargetID
		}
		if got, err := h.svc.LinkURLs(ctx, cid, ids); err != nil && logErr {
			logutil.Errorf("LinkURLs campaign=%s: %v", cid, err)
		} else if err == nil {
			urls = got
		}
	}
	rows := make([]dto.TargetLinkRow, len(statuses))
	for i, s := range statuses {
		rows[i] = dto.TargetLinkRow{TargetLinkStatus: s, URL: urls[s.TargetID]}
	}
	return rows
}

func (h *Handler) LinkStatuses(w http.ResponseWriter, r *http.Request) {
	cid := r.PathValue("id")
	page, pageSize := shared.PageParams(r)
	statuses, total, err := h.store.GetTargetLinkStatuses(r.Context(), cid, strings.TrimSpace(r.URL.Query().Get("q")), page, pageSize)
	crud.WriteListResponse(w, r, h.decorateLinkStatuses(r.Context(), cid, statuses, true), total, page, pageSize, err, "campaign.link_status_failed")
}

func (h *Handler) ExportLinks(w http.ResponseWriter, r *http.Request) {
	cid, ctx, search := r.PathValue("id"), r.Context(), strings.TrimSpace(r.URL.Query().Get("q"))
	headers := []string{i18n.T(ctx, "export.col_email"), i18n.T(ctx, "export.col_display_name"), i18n.T(ctx, "export.col_status"), "active_links", "revoked_links", i18n.T(ctx, "export.col_time"), "url"}
	crud.ExportPagedCSV(w, r, h.store, fmt.Sprintf("distribution_links_%s.csv", util.Now().Format("20060102_150405")), headers, "",
		func(snapCtx context.Context, page int) ([]store.TargetLinkStatus, int, error) {
			return h.store.GetTargetLinkStatuses(snapCtx, cid, search, page, shared.ExportPageSize)
		},
		func(snapCtx context.Context, batch []store.TargetLinkStatus, write func(...string)) int {
			rows := h.decorateLinkStatuses(snapCtx, cid, batch, false)
			for _, row := range rows {
				write(row.Email, row.DisplayName, row.SendStatus, strconv.Itoa(row.ActiveLinks), strconv.Itoa(row.RevokedLinks), response.CSVTime(row.LastTokenAt), row.URL)
			}
			return len(rows)
		},
		func(exported int) {
			h.auditLog(r, "campaign_links_exported", cid, fmt.Sprintf(`{"count":%d,"q":%q}`, exported, search))
		})
}

func (h *Handler) RevokeLinks(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		cid := h.mustMutableID(r)
		var req dto.CampaignRevokeLinksRequest
		crud.Check(crud.DecodeOptional(r, &req))
		crud.ReqVal(len(req.Targets) > 0, "campaign.link_revoke_selection")
		revoked, err := h.svc.RevokeTargetLinks(r.Context(), cid, req.Targets)
		crud.CheckInt(err, "link revoke failed")
		h.afterChange(r, "campaign_links_revoked", cid, fmt.Sprintf(`{"tokens":%d,"targets":%d}`, revoked, len(req.Targets)), false, false)
		response.WriteJSON(w, http.StatusOK, dto.RevokeLinksResponse{Revoked: revoked})
	})
}

func (h *Handler) AttachmentStatus(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		status, err := h.svc.AttachmentDistributionStatus(r.Context(), r.PathValue("id"))
		crud.Check(err)
		response.WriteJSON(w, http.StatusOK, status)
	})
}

func (h *Handler) AttachmentDownload(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		cid := h.mustMutableID(r)
		tid := strings.TrimSpace(r.URL.Query().Get("target_id"))
		crud.ReqVal(tid != "", "campaign.target_id_missing")
		if err := setDeadline(w, attachmentDownloadWindow, false); err != nil {
			logutil.Errorf("extend write deadline campaign=%s target=%s: %v", cid, tid, err)
		}
		atts, err := h.svc.BuildTargetAttachments(r.Context(), cid, []string{tid}, false, false)
		crud.Check(err)
		att := atts[0]
		h.auditLog(r, "campaign_attachment_downloaded", cid, fmt.Sprintf(`{"target":%q,"email":%q,"payload_id":%q,"output":%q}`, tid, att.Email, att.PayloadID, att.Filename))
		response.WriteDownloadHeaders(w, att.ContentType, att.Filename, int64(len(att.Data)))
		w.WriteHeader(http.StatusOK)
		if _, err := w.Write(att.Data); err != nil {
			logutil.Errorf("write attachment download %s: %v", att.Filename, err)
		}
	})
}

func (h *Handler) AttachmentExport(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		cid := h.mustMutableID(r)
		var req dto.CampaignLinksRequest
		crud.Check(crud.DecodeOptional(r, &req))
		withExport(w, r, func() {
			if err := setDeadline(w, attachmentDownloadWindow, false); err != nil {
				logutil.Errorf("extend write deadline campaign=%s: %v", cid, err)
			}
			crud.ReqVal(len(req.Targets) > 0 || req.All, "campaign.distribution_selection_required")
			var (
				zw          *zip.Writer
				headersSent bool
				used        = make(map[string]bool)
				writeFailed bool
			)
			count, err := h.svc.StreamTargetAttachments(r.Context(), cid, req.Targets, req.All, req.MarkSent, func(att campaignservice.TargetAttachment) error {
				if !headersSent {
					response.WriteDownloadHeaders(w, "application/zip", "campaign-attachments-"+cid+".zip", -1)
					w.WriteHeader(http.StatusOK)
					zw = zip.NewWriter(w)
					headersSent = true
				}
				name := attachmentZipEntryName(att)
				if used[name] {
					name = attachmentZipEntryName(campaignservice.TargetAttachment{TargetID: att.TargetID, Filename: att.Filename, Email: sanitizeAttachmentNamePart(att.Email, 60) + "__" + sanitizeAttachmentNamePart(att.TargetID, 16)})
					for used[name] {
						name = "dup_" + name
					}
				}
				used[name] = true
				entry, err := zw.Create(name)
				if err != nil {
					writeFailed = true
					return err
				}
				if _, err = entry.Write(att.Data); err != nil {
					writeFailed = true
					return err
				}
				return nil
			})
			if err != nil {
				if !headersSent {
					crud.Fail(err)
				}
				if !writeFailed {
					logutil.Errorf("attachment export build failed mid-stream campaign=%s written=%d: %v", cid, count, err)
					if zw != nil {
						if sentinel, serr := zw.Create("_EXPORT_ERROR.txt"); serr == nil {
							_, _ = io.WriteString(sentinel, fmt.Sprintf("Export aborted after %d attachment(s). This archive is INCOMPLETE; check server logs and retry.\n", count))
						}
						_ = zw.Close()
					}
				} else {
					logutil.Errorf("attachment export zip write failed campaign=%s written=%d: %v", cid, count, err)
				}
				return
			}
			if zw != nil {
				if cerr := zw.Close(); cerr != nil {
					logutil.Errorf("attachment export close zip failed campaign=%s written=%d: %v", cid, count, cerr)
					return
				}
			}
			if req.MarkSent {
				h.InvalidateWarRoom(cid)
			}
			h.auditLog(r, "campaign_attachments_exported", cid, fmt.Sprintf(`{"count":%d,"mark_sent":%v}`, count, req.MarkSent))
		})
	})
}

func attachmentZipEntryName(att campaignservice.TargetAttachment) string {
	return cmp.Or(sanitizeAttachmentNamePart(att.Email, 80), att.TargetID) + "__" + cmp.Or(sanitizeAttachmentNamePart(att.Filename, 120), "attachment.bin")
}

func sanitizeAttachmentNamePart(s string, max int) string {
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || strings.ContainsRune("@._-", r) {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
		if b.Len() >= max {
			break
		}
	}
	return b.String()
}
