package campaign

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"fishtool/internal/api/handler/crud"
	"fishtool/internal/api/response"
	"fishtool/internal/api/shared"
	"fishtool/internal/logutil"
	"fishtool/internal/report"
	campaignservice "fishtool/internal/service/campaign"
	campaignreport "fishtool/internal/service/campaign/report"
	"fishtool/internal/store"
	"fishtool/internal/util"
)

func (h *Handler) Report(w http.ResponseWriter, r *http.Request) {
	h.serveReport(w, r, strings.ToLower(strings.TrimSpace(r.URL.Query().Get("format"))))
}
func (h *Handler) ReportPreview(w http.ResponseWriter, r *http.Request) { h.serveReport(w, r, "svg") }

type reportSpec struct {
	fmt     campaignreport.Format
	ct, ext string
}

var reportFormatSpec = map[string]reportSpec{
	"svg":  {campaignreport.FormatSVG, "image/svg+xml; charset=utf-8", ""},
	"html": {campaignreport.FormatHTML, "text/html; charset=utf-8", "html"},
	"docx": {campaignreport.FormatDOCX, "application/vnd.openxmlformats-officedocument.wordprocessingml.document", "docx"},
	"word": {campaignreport.FormatDOCX, "application/vnd.openxmlformats-officedocument.wordprocessingml.document", "docx"},
}

type reportLookupError struct{ err error }

func (e *reportLookupError) Error() string { return e.err.Error() }
func (e *reportLookupError) Unwrap() error { return e.err }

func (h *Handler) serveReport(w http.ResponseWriter, r *http.Request, format string) {
	withExport(w, r, func() {
		cid := r.PathValue("id")
		if !h.ensureCampaignMutable(w, r, cid) {
			return
		}
		data, err := campaignservice.BuildReportData(r.Context(), h.store, cid, actorName(r.Context()))
		if errors.Is(err, store.ErrNotFound) {
			err = &reportLookupError{err: err}
		}
		var lookup *reportLookupError
		if errors.As(err, &lookup) {
			crud.WriteLookupError(w, r, lookup.err, "campaign.not_found", "campaign.query_failed")
			return
		}
		if failMapped(w, r, err, "report failed") {
			return
		}
		stamp, hdr := util.Now().Format("20060102"), w.Header()
		hdr.Set("Cache-Control", "no-store")
		attach := func(name, ext string) {
			hdr.Set("Content-Disposition", response.AttachmentFilename(fmt.Sprintf("phishing_report_%s_%s.%s", stamp, name, ext)))
		}
		if format == "json" {
			encoded, err := json.MarshalIndent(map[string]any{
				"report_no": data.ReportNo, "generated_at": data.GeneratedAt, "generated_by": data.GeneratedBy, "data_cutoff": data.DataCutoff,
				"campaign": data.Campaign, "template_name": data.TemplateName, "site_name": data.SiteName, "funnel": data.Funnel,
				"org_units": data.OrgUnits, "link_stats": data.LinkStats, "labels": data.Labels, "daily": data.Daily, "extents": data.Extents,
				"drops": data.Drops, "previous": data.Previous, "submission_count": len(data.Submissions),
			}, "", "  ")
			if failInt(w, r, "json report failed", err) {
				return
			}
			hdr.Set("Content-Type", "application/json; charset=utf-8")
			if r.URL.Query().Get("download") != "0" {
				attach(campaignreport.SafeFilename(data.Campaign.Name), "json")
			}
			h.auditLog(r, "campaign_report_exported", cid, fmt.Sprintf(`{"format":"json","bytes":%d}`, len(encoded)))
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(encoded)
			return
		}
		spec, ok := reportFormatSpec[format]
		if !ok {
			spec = reportSpec{campaignreport.FormatPDF, "application/pdf", "pdf"}
		}
		result, err := campaignreport.Build(r.Context(), data, spec.fmt)
		if failMapped(w, r, err, "report failed") {
			return
		}
		if result.GlyphGaps != "" {
			logutil.Errorf("report for campaign %s is missing glyphs for: %s", cid, result.GlyphGaps)
		}
		hdr.Set("X-Content-Type-Options", "nosniff")
		hdr.Set("Content-Type", spec.ct)
		if spec.fmt == campaignreport.FormatHTML {
			baseCSP := "sandbox allow-scripts allow-modals; default-src 'none'; style-src 'unsafe-inline'; img-src data:; script-src " + report.HTMLPrintScriptCSP() + "; frame-ancestors "
			if r.URL.Query().Get("inline") == "1" {
				hdr.Set("X-Frame-Options", "SAMEORIGIN")
				hdr.Set("Content-Security-Policy", baseCSP+"'self'")
			} else {
				attach(result.Filename, "html")
				hdr.Set("Content-Security-Policy", baseCSP+"'none'")
			}
		} else if spec.ext != "" {
			attach(result.Filename, spec.ext)
		}
		hdr.Set("X-Report-Pages", fmt.Sprintf("%d", result.Pages))
		if spec.fmt != campaignreport.FormatSVG {
			auditFmt := format
			if !ok {
				auditFmt = "pdf"
			}
			h.auditLog(r, "campaign_report_exported", cid, fmt.Sprintf(`{"format":%q,"pages":%d,"bytes":%d}`, auditFmt, result.Pages, len(result.Bytes)))
		}
		_, _ = w.Write(result.Bytes)
	})
}
func actorName(ctx context.Context) string {
	if user, ok := shared.ActorFromContext(ctx); ok {
		return user.Username
	}
	return ""
}
