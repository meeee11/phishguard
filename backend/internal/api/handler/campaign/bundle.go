package campaign

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"phishguard/internal/api/handler/crud"
	"phishguard/internal/api/response"
	"phishguard/internal/api/shared"
	"phishguard/internal/logutil"
	campaignservice "phishguard/internal/service/campaign"
	"phishguard/internal/service/events"
	"phishguard/internal/store"
	"phishguard/pkg/apperr"
	"phishguard/pkg/msg"
)

var exportBundleErrRules = []crud.ErrRule{
	{Target: store.ErrNotFound, Make: apperr.NewNotFoundKey, Key: "campaign.not_found"},
	{Target: store.ErrCampaignAlreadyArchived, Make: apperr.NewConflictKey, Key: "campaign.already_archived"},
}

func (h *Handler) ExportBundle(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		withExport(w, r, func() {
			_ = setDeadline(w, 10*time.Minute, false)
			id := r.PathValue("id")
			filename, tmpPath, size, cleanup, err := h.svc.ExportCampaignBundleFile(r.Context(), id)
			crud.MustMappedErr(err, "export campaign bundle failed", exportBundleErrRules)
			defer cleanup()
			f, err := os.Open(tmpPath)
			crud.CheckInt(err, "open exported bundle failed")
			defer f.Close()
			response.WriteDownloadHeaders(w, "application/octet-stream", filename, size)
			w.WriteHeader(http.StatusOK)
			written, copyErr := io.Copy(w, f)
			if copyErr != nil {
				logutil.Errorf("stream campaign bundle %s failed after %d/%d bytes: %v", id, written, size, copyErr)
				return
			}
			h.auditLog(r, "campaign_bundle_exported", id, fmt.Sprintf(`{"filename":%q,"bytes":%d}`, filename, written))
		})
	})
}

func (h *Handler) ImportBundle(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		_ = setDeadline(w, 10*time.Minute, true)
		r.Body = http.MaxBytesReader(w, r.Body, campaignservice.MaxBundleUploadBytes+(2<<20))
		var (
			src            io.Reader
			srcCloser      io.Closer
			namePrefix     string
			createCampaign = true
		)
		ct := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type")))
		if strings.HasPrefix(ct, "multipart/form-data") {
			if err := r.ParseMultipartForm(4 << 20); err != nil {
				var tooLarge *http.MaxBytesError
				if errors.As(err, &tooLarge) {
					crud.Fail(apperr.NewValidationKey(msg.M("campaign.bundle.too_large", nil)))
				}
				crud.Fail(apperr.NewValidationKey(msg.M("campaign.bundle.invalid_archive", nil)).WithCause(err))
			}
			if r.MultipartForm != nil {
				defer r.MultipartForm.RemoveAll()
			}
			f, _, err := r.FormFile("file")
			if err != nil {
				crud.Fail(apperr.NewValidationKey(msg.M("campaign.bundle.file_required", nil)).WithCause(err))
			}
			src, srcCloser = f, f
			namePrefix = strings.TrimSpace(r.FormValue("name_prefix"))
			if raw := r.FormValue("create_campaign"); raw != "" {
				createCampaign = shared.ParseBool(raw, true)
			} else if raw := r.URL.Query().Get("create_campaign"); raw != "" {
				createCampaign = shared.ParseBool(raw, true)
			}
		} else {
			src = r.Body
			namePrefix = strings.TrimSpace(r.URL.Query().Get("name_prefix"))
			createCampaign = shared.BoolParam(r, "create_campaign", true)
		}
		if srcCloser != nil {
			defer srcCloser.Close()
		}

		tmpFile, err := os.CreateTemp("", "pgbundle-upload-*.zip")
		crud.CheckInt(err, "create temp bundle upload failed")
		tmpPath := tmpFile.Name()
		defer os.Remove(tmpPath)
		written, err := io.Copy(tmpFile, io.LimitReader(src, campaignservice.MaxBundleUploadBytes+1))
		closeErr := tmpFile.Close()
		if err != nil {
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				crud.Fail(apperr.NewValidationKey(msg.M("campaign.bundle.too_large", nil)))
			}
			crud.CheckInt(err, "read bundle upload failed")
		}
		crud.CheckInt(closeErr, "close temp bundle upload failed")
		crud.ReqVal(written <= campaignservice.MaxBundleUploadBytes, "campaign.bundle.too_large")

		res, err := h.svc.ImportCampaignBundleFromFile(r.Context(), tmpPath, campaignservice.BundleImportOptions{
			NamePrefix:     namePrefix,
			CreateCampaign: createCampaign,
		})
		crud.MustMappedErr(err, "import campaign bundle failed", nil)
		resID := ""
		if res.CreatedCampaign != nil {
			resID = res.CreatedCampaign.ID
			h.publishStatus(resID)
		} else if h.broker != nil {
			h.broker.Publish(events.Event{Topic: events.TopicDashboard, Type: events.TypeCampaignStatus})
		}
		h.auditLog(r, "campaign_bundle_imported", resID, fmt.Sprintf(`{"bundle_name":%q,"attachments":%d,"site_assets":%d}`, res.BundleName, len(res.CreatedAttachments), res.ImportedSiteAssets))
		response.WriteJSON(w, http.StatusCreated, res)
	})
}
