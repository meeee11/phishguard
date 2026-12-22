package campaign

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"fishtool/internal/api/response"
	"fishtool/internal/logutil"
	campaignservice "fishtool/internal/service/campaign"
	"fishtool/internal/service/events"
	"fishtool/internal/store"
	"fishtool/pkg/apperr"
	"fishtool/pkg/msg"
)

func (h *Handler) ExportBundle(w http.ResponseWriter, r *http.Request) {
	withExport(w, r, func() {
		_ = setDeadline(w, 10*time.Minute, false)
		id := r.PathValue("id")
		filename, tmpPath, size, cleanup, err := h.svc.ExportCampaignBundleFile(r.Context(), id)
		if failMapped(w, r, err, "export campaign bundle failed",
			errMap{store.ErrNotFound, apperr.ErrNotFound, "campaign.not_found"},
			errMap{store.ErrCampaignAlreadyArchived, apperr.ErrConflict, "campaign.already_archived"}) {
			return
		}
		defer cleanup()
		f, err := os.Open(tmpPath)
		if failInt(w, r, "open exported bundle failed", err) {
			return
		}
		defer f.Close()
		hdr := w.Header()
		hdr.Set("Cache-Control", "no-store")
		hdr.Set("X-Content-Type-Options", "nosniff")
		hdr.Set("Content-Type", "application/octet-stream")
		hdr.Set("Content-Disposition", response.AttachmentFilename(filename))
		hdr.Set("Content-Length", strconv.FormatInt(size, 10))
		w.WriteHeader(http.StatusOK)
		written, copyErr := io.Copy(w, f)
		if copyErr != nil {
			logutil.Errorf("stream campaign bundle %s failed after %d/%d bytes: %v", id, written, size, copyErr)
			return
		}
		h.auditLog(r, "campaign_bundle_exported", id, fmt.Sprintf(`{"filename":%q,"bytes":%d}`, filename, written))
	})
}

func parseBundleCreateCampaign(raw string) bool {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return true
	}
	return s != "0" && s != "false" && s != "no"
}

func (h *Handler) ImportBundle(w http.ResponseWriter, r *http.Request) {
	_ = setDeadline(w, 10*time.Minute, true)
	r.Body = http.MaxBytesReader(w, r.Body, campaignservice.MaxBundleUploadBytes+(2<<20))
	var (
		rawZip         []byte
		namePrefix     string
		createCampaign = true
	)
	ct := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type")))
	if strings.HasPrefix(ct, "multipart/form-data") {
		if err := r.ParseMultipartForm(4 << 20); err != nil {
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				fail(w, r, apperr.NewValidationKey(msg.M("campaign.bundle.too_large", nil)))
				return
			}
			fail(w, r, apperr.NewValidationKey(msg.M("campaign.bundle.invalid_archive", nil)).WithCause(err))
			return
		}
		if r.MultipartForm != nil {
			defer r.MultipartForm.RemoveAll()
		}
		f, _, err := r.FormFile("file")
		if err != nil {
			fail(w, r, apperr.NewValidationKey(msg.M("campaign.bundle.file_required", nil)).WithCause(err))
			return
		}
		defer f.Close()
		b, err := io.ReadAll(io.LimitReader(f, campaignservice.MaxBundleUploadBytes+1))
		if err != nil {
			failInt(w, r, "read bundle upload failed", err)
			return
		}
		if int64(len(b)) > campaignservice.MaxBundleUploadBytes {
			fail(w, r, apperr.NewValidationKey(msg.M("campaign.bundle.too_large", nil)))
			return
		}
		rawZip = b
		namePrefix = strings.TrimSpace(r.FormValue("name_prefix"))
		if raw := r.FormValue("create_campaign"); raw != "" {
			createCampaign = parseBundleCreateCampaign(raw)
		} else if raw := r.URL.Query().Get("create_campaign"); raw != "" {
			createCampaign = parseBundleCreateCampaign(raw)
		}
	} else {
		b, err := io.ReadAll(io.LimitReader(r.Body, campaignservice.MaxBundleUploadBytes+1))
		if err != nil {
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				fail(w, r, apperr.NewValidationKey(msg.M("campaign.bundle.too_large", nil)))
				return
			}
			failInt(w, r, "read bundle upload failed", err)
			return
		}
		if int64(len(b)) > campaignservice.MaxBundleUploadBytes {
			fail(w, r, apperr.NewValidationKey(msg.M("campaign.bundle.too_large", nil)))
			return
		}
		rawZip = b
		namePrefix = strings.TrimSpace(r.URL.Query().Get("name_prefix"))
		createCampaign = parseBundleCreateCampaign(r.URL.Query().Get("create_campaign"))
	}

	res, err := h.svc.ImportCampaignBundle(r.Context(), rawZip, campaignservice.BundleImportOptions{
		NamePrefix:     namePrefix,
		CreateCampaign: createCampaign,
	})
	if failMapped(w, r, err, "import campaign bundle failed") {
		return
	}
	resID := ""
	if res.CreatedCampaign != nil {
		resID = res.CreatedCampaign.ID
		h.publishStatus(resID)
	} else if h.broker != nil {
		h.broker.Publish(events.Event{Topic: events.TopicDashboard, Type: events.TypeCampaignStatus})
	}
	h.auditLog(r, "campaign_bundle_imported", resID, fmt.Sprintf(`{"bundle_name":%q,"attachments":%d,"site_assets":%d}`, res.BundleName, len(res.CreatedAttachments), res.ImportedSiteAssets))
	response.WriteJSON(w, http.StatusCreated, res)
}
