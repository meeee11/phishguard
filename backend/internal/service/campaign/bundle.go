package campaign

import (
	"archive/zip"
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unicode"

	"fishtool/internal/attachmentfile"
	"fishtool/internal/doctime"
	domainkit "fishtool/internal/domain/kit"
	domainsite "fishtool/internal/domain/site"
	domaintemplate "fishtool/internal/domain/template"
	"fishtool/internal/secret"
	campaignreport "fishtool/internal/service/campaign/report"
	flowsvc "fishtool/internal/service/flow"
	"fishtool/internal/store"
	"fishtool/internal/version"
	"fishtool/pkg/apperr"
	"fishtool/pkg/i18n"
	"fishtool/pkg/msg"
)

const (
	BundleFormatID             = "phishguard.campaign_bundle"
	BundleFormatVersion        = 1
	MaxBundleUploadBytes       = 64 << 20
	maxBundleUncompressedBytes = 128 << 20
	maxBundleEntryBytes        = 25 << 20
	maxBundleJSONBytes         = 16 << 20
	maxBundleEntries           = 128
	bundleImportPortStart      = 18080
	bundleReadmeText           = "PHISHGUARD Campaign Material Bundle (.pgbundle)\nContains sanitized reusable drill materials: email template, attachments, interactive scenario, site blueprint, and static site assets.\nTargets, audiences, SMTP credentials, passwords, TLS private keys, and telemetry events are NEVER included.\nImport via PHISHGUARD -> Campaigns -> Import .pgbundle.\n"
)

type BundleRepository interface {
	store.TxRunner
	flowsvc.ScenarioTransferStore
	GetCampaign(ctx context.Context, id string) (store.Campaign, error)
	CreateCampaign(ctx context.Context, c store.Campaign) (store.Campaign, error)
	GetEmailTemplate(ctx context.Context, id string) (store.EmailTemplate, error)
	CreateEmailTemplate(ctx context.Context, t store.EmailTemplate) (store.EmailTemplate, error)
	GetAttachment(ctx context.Context, id string) (store.Attachment, error)
	CreateAttachment(ctx context.Context, a store.Attachment) (store.Attachment, error)
	GetSiteService(ctx context.Context, id string) (store.SiteService, error)
	ListSiteServices(ctx context.Context, search, scenarioID string, page, pageSize int) ([]store.SiteService, int, error)
	CreateSiteService(ctx context.Context, ss store.SiteService) (store.SiteService, error)
	ListSiteAssets(ctx context.Context, siteID string) ([]store.SiteAsset, error)
	UpsertSiteAsset(ctx context.Context, a store.SiteAsset) (store.SiteAsset, string, error)
	SetSiteFavicon(ctx context.Context, siteID, assetName string) error
}

type BundleIncludes struct {
	EmailTemplate bool `json:"email_template"`
	Attachments   int  `json:"attachments"`
	Scenario      bool `json:"scenario"`
	SiteBlueprint bool `json:"site_blueprint"`
	SiteAssets    int  `json:"site_assets"`
}

type BundleManifest struct {
	Format          string         `json:"format"`
	FormatVersion   int            `json:"format_version"`
	AppVersion      string         `json:"app_version"`
	ExportedAt      int64          `json:"exported_at"`
	Name            string         `json:"name"`
	Notes           string         `json:"notes,omitempty"`
	TrackPixel      *int           `json:"track_pixel,omitempty"`
	RedactPasswords *int           `json:"redact_passwords,omitempty"`
	Sanitized       bool           `json:"sanitized"`
	StrippedFields  []string       `json:"stripped_fields"`
	Includes        BundleIncludes `json:"includes"`
	Warnings        []string       `json:"warnings,omitempty"`
}

type bundleEmailTemplate struct {
	Name            string   `json:"name"`
	Type            string   `json:"type"`
	Subject         string   `json:"subject"`
	HTMLBody        string   `json:"html_body"`
	TextBody        string   `json:"text_body"`
	Notes           string   `json:"notes,omitempty"`
	LinkLabels      string   `json:"link_labels,omitempty"`
	AttachmentRefs  []string `json:"attachment_refs,omitempty"`
	HasCodeTemplate bool     `json:"has_code_template,omitempty"`
}

type bundleAttachmentEntry struct {
	Ref         string `json:"ref"`
	Name        string `json:"name"`
	ContentType string `json:"content_type,omitempty"`
	SizeBytes   int64  `json:"size_bytes"`
	SHA256      string `json:"sha256,omitempty"`
	FilePath    string `json:"file_path,omitempty"`
}

type bundleSiteBlueprint struct {
	Name             string            `json:"name"`
	FaviconAssetName string            `json:"favicon_asset_name,omitempty"`
	Config           domainsite.Config `json:"config,omitempty,omitzero"`
}

type bundleSiteAssetEntry struct {
	Ref         string `json:"ref"`
	Name        string `json:"name"`
	ContentType string `json:"content_type,omitempty"`
	SizeBytes   int64  `json:"size_bytes"`
	SHA256      string `json:"sha256,omitempty"`
	FilePath    string `json:"file_path"`
}

type BundleImportOptions struct {
	NamePrefix     string
	CreateCampaign bool
}

type BundleImportedItem struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type BundleImportResult struct {
	BundleName         string               `json:"bundle_name"`
	CreatedCampaign    *BundleImportedItem  `json:"created_campaign,omitempty"`
	CreatedTemplate    *BundleImportedItem  `json:"created_template,omitempty"`
	CreatedScenario    *BundleImportedItem  `json:"created_scenario,omitempty"`
	ScenarioPublished  bool                 `json:"scenario_published"`
	CreatedSite        *BundleImportedItem  `json:"created_site,omitempty"`
	CreatedAttachments []BundleImportedItem `json:"created_attachments"`
	ImportedSiteAssets int                  `json:"imported_site_assets"`
	Warnings           []string             `json:"warnings"`
}

// ExportCampaignBundleFile streams attachments and site assets from disk directly
// into a staged temporary ZIP file without buffering payloads or the ZIP in RAM.
func (s *Service) ExportCampaignBundleFile(ctx context.Context, campaignID string) (string, string, int64, func(), error) {
	noop := func() {}
	if s == nil || s.bundleRepo == nil {
		return "", "", 0, noop, apperr.NewInternal("bundle repository not configured", nil)
	}
	camp, err := s.bundleRepo.GetCampaign(ctx, campaignID)
	if err != nil {
		return "", "", 0, noop, err
	}
	if camp.ArchivedAt.Valid() {
		return "", "", 0, noop, store.ErrCampaignAlreadyArchived
	}

	tmpBase := ""
	if strings.TrimSpace(s.archiveDir) != "" {
		tmpBase = filepath.Join(s.archiveDir, ".bundle-tmp")
		_ = os.MkdirAll(tmpBase, 0o700)
	}
	tmpFile, err := os.CreateTemp(tmpBase, "pgbundle-*.zip")
	if err != nil {
		return "", "", 0, noop, apperr.NewInternal("create bundle temp file", err)
	}
	tmpPath := tmpFile.Name()
	cleanup := func() { _ = os.Remove(tmpPath) }
	zw := zip.NewWriter(tmpFile)
	abort := func(appErr error) (string, string, int64, func(), error) {
		_ = zw.Close()
		_ = tmpFile.Close()
		cleanup()
		return "", "", 0, noop, appErr
	}

	writeEntry := func(name string, data []byte) error {
		w, err := zw.Create(name)
		if err != nil {
			return err
		}
		_, err = w.Write(data)
		return err
	}
	writeFileStream := func(entryName, srcPath string) (int64, string, error) {
		src, err := os.Open(srcPath)
		if err != nil {
			return 0, "", err
		}
		defer src.Close()
		w, err := zw.Create(entryName)
		if err != nil {
			return 0, "", err
		}
		h := sha256.New()
		n, err := io.Copy(io.MultiWriter(w, h), src)
		if err != nil {
			return 0, "", err
		}
		return n, hex.EncodeToString(h.Sum(nil)), nil
	}
	writeJSON := func(name string, v any) error {
		raw, err := json.MarshalIndent(v, "", "  ")
		if err != nil {
			return err
		}
		return writeEntry(name, raw)
	}

	var (
		includes       BundleIncludes
		exportWarnings []string
	)

	// 1. Email Template + Attachments
	var attEntries []bundleAttachmentEntry
	if strings.TrimSpace(camp.EmailTemplateID) != "" {
		tpl, err := s.bundleRepo.GetEmailTemplate(ctx, camp.EmailTemplateID)
		if err == nil {
			var attRefs []string
			for _, attID := range tpl.AttachmentIDs {
				att, aerr := s.bundleRepo.GetAttachment(ctx, attID)
				if aerr != nil {
					exportWarnings = append(exportWarnings, fmt.Sprintf("skipped missing attachment metadata: %s", attID))
					continue
				}
				ref := fmt.Sprintf("att-%d", len(attEntries))
				if s.attachmentDir == "" || strings.TrimSpace(att.StorageName) == "" {
					exportWarnings = append(exportWarnings, fmt.Sprintf("skipped attachment without file storage: %s", att.Name))
					continue
				}
				p, perr := attachmentfile.StoragePath(s.attachmentDir, att.StorageName)
				if perr != nil {
					exportWarnings = append(exportWarnings, fmt.Sprintf("skipped attachment with invalid storage path: %s", att.Name))
					continue
				}
				if _, serr := os.Stat(p); serr != nil {
					exportWarnings = append(exportWarnings, fmt.Sprintf("skipped unreadable attachment file: %s", att.Name))
					continue
				}
				entryPath := path.Join("attachments", ref, "payload.bin")
				sz, shaHex, werr := writeFileStream(entryPath, p)
				if werr != nil {
					return abort(apperr.NewInternal("write bundle attachment", werr))
				}
				entry := bundleAttachmentEntry{
					Ref: ref, Name: att.Name,
					ContentType: att.ContentType,
					SizeBytes:   sz, SHA256: shaHex,
					FilePath: entryPath,
				}
				attEntries = append(attEntries, entry)
				attRefs = append(attRefs, ref)
			}
			btpl := bundleEmailTemplate{
				Name: tpl.Name, Type: tpl.Type, Subject: tpl.Subject,
				HTMLBody: tpl.HTMLBody, TextBody: tpl.TextBody,
				Notes: tpl.Notes, LinkLabels: tpl.LinkLabels,
				AttachmentRefs:  attRefs,
				HasCodeTemplate: strings.TrimSpace(tpl.CodeTemplateID) != "",
			}
			if btpl.HasCodeTemplate {
				exportWarnings = append(exportWarnings, "dynamic EXE code template reference was excluded from the portable bundle; rebind in template settings if needed")
			}
			if err := writeJSON("email_template.json", btpl); err != nil {
				return abort(apperr.NewInternal("write bundle email template", err))
			}
			includes.EmailTemplate = true
			if len(attEntries) > 0 {
				if err := writeJSON("attachments/index.json", attEntries); err != nil {
					return abort(apperr.NewInternal("write bundle attachment index", err))
				}
				includes.Attachments = len(attEntries)
			}
		} else if !errors.Is(err, store.ErrNotFound) {
			return abort(apperr.NewInternal("load campaign template for bundle", err))
		}
	}

	// 2. Site Blueprint + Site Assets + Bound Scenario
	if strings.TrimSpace(camp.SiteServiceID) != "" {
		ss, err := s.bundleRepo.GetSiteService(ctx, camp.SiteServiceID)
		if err == nil {
			// Bound scenario
			if strings.TrimSpace(ss.ScenarioID) != "" {
				snap, _, serr := flowsvc.CaptureScenarioSnapshot(ctx, s.bundleRepo, ss.ScenarioID)
				if serr == nil {
					if err := writeJSON("scenario.json", snap); err != nil {
						return abort(apperr.NewInternal("write bundle scenario", err))
					}
					includes.Scenario = true
				} else if !errors.Is(serr, store.ErrNotFound) {
					return abort(apperr.NewInternal("load scenario for bundle", serr))
				}
			}

			// Sanitized site config (never exports tunnel/ingress secrets, hostnames, ports, certs, logs, or captures).
			sanitizedCfg := domainsite.Config{
				RoutePrefixes:   ss.Config.RoutePrefixes,
				ResponseHeaders: append([]domainsite.HeaderKV(nil), ss.Config.ResponseHeaders...),
				Fallback:        ss.Config.Fallback,
				AccessPolicy:    ss.Config.AccessPolicy,
				CallbackCapture: ss.Config.CallbackCapture,
				EntryLink:       ss.Config.EntryLink,
			}
			for _, m := range ss.Config.Mounts {
				// Keep portable non-scenario mounts (static_text / redirect); drop scenario ID bindings to foreign scenarios.
				if m.Kind != domainsite.MountKindScenario {
					sanitizedCfg.Mounts = append(sanitizedCfg.Mounts, m)
				}
			}

			// Site static assets + favicon mapping
			var assetEntries []bundleSiteAssetEntry
			var faviconName string
			if assets, aerr := s.bundleRepo.ListSiteAssets(ctx, ss.ID); aerr == nil && len(assets) > 0 {
				for _, a := range assets {
					if a.ID == ss.FaviconAssetID {
						faviconName = a.Name
					}
					if s.siteAssetsDir == "" || strings.TrimSpace(a.StorageName) == "" {
						exportWarnings = append(exportWarnings, fmt.Sprintf("skipped site asset without storage: %s", a.Name))
						continue
					}
					p, perr := attachmentfile.StoragePath(s.siteAssetsDir, a.StorageName)
					if perr != nil {
						exportWarnings = append(exportWarnings, fmt.Sprintf("skipped site asset with invalid path: %s", a.Name))
						continue
					}
					if _, serr := os.Stat(p); serr != nil {
						exportWarnings = append(exportWarnings, fmt.Sprintf("skipped unreadable site asset: %s", a.Name))
						continue
					}
					ref := fmt.Sprintf("asset-%d", len(assetEntries))
					fp := path.Join("site_assets", ref, "payload.bin")
					sz, shaHex, werr := writeFileStream(fp, p)
					if werr != nil {
						return abort(apperr.NewInternal("write bundle site asset", werr))
					}
					assetEntries = append(assetEntries, bundleSiteAssetEntry{
						Ref: ref, Name: a.Name, ContentType: a.ContentType,
						SizeBytes: sz, SHA256: shaHex, FilePath: fp,
					})
				}
			}

			bp := bundleSiteBlueprint{
				Name: ss.Name, FaviconAssetName: faviconName, Config: sanitizedCfg,
			}
			if err := writeJSON("site_blueprint.json", bp); err != nil {
				return abort(apperr.NewInternal("write bundle site blueprint", err))
			}
			includes.SiteBlueprint = true
			if len(assetEntries) > 0 {
				if err := writeJSON("site_assets/index.json", assetEntries); err != nil {
					return abort(apperr.NewInternal("write bundle site assets index", err))
				}
				includes.SiteAssets = len(assetEntries)
			}
		} else if !errors.Is(err, store.ErrNotFound) {
			return abort(apperr.NewInternal("load campaign site for bundle", err))
		}
	}

	if !includes.EmailTemplate && !includes.Scenario && !includes.SiteBlueprint {
		return abort(apperr.NewValidationKey(msg.M("campaign.bundle.empty_export", nil)))
	}

	trackPixel := camp.TrackPixel
	redactPw := camp.RedactPasswords
	manifest := BundleManifest{
		Format:          BundleFormatID,
		FormatVersion:   BundleFormatVersion,
		AppVersion:      version.Version,
		ExportedAt:      doctime.Now().UnixMilli(),
		Name:            camp.Name,
		Notes:           camp.Notes,
		TrackPixel:      &trackPixel,
		RedactPasswords: &redactPw,
		Sanitized:       true,
		StrippedFields: []string{
			"targets", "audiences", "smtp_credentials", "passwords",
			"events", "submissions", "tls_private_keys", "tunnel_tokens",
			"visit_logs", "callback_captures",
		},
		Includes: includes,
		Warnings: exportWarnings,
	}
	if err := writeJSON("manifest.json", manifest); err != nil {
		return abort(apperr.NewInternal("write bundle manifest", err))
	}
	if err := writeEntry("README.txt", []byte(bundleReadmeText)); err != nil {
		return abort(apperr.NewInternal("write bundle readme", err))
	}
	if err := zw.Close(); err != nil {
		return abort(apperr.NewInternal("finalize bundle zip", err))
	}
	if err := tmpFile.Close(); err != nil {
		cleanup()
		return "", "", 0, noop, apperr.NewInternal("close bundle temp file", err)
	}
	info, err := os.Stat(tmpPath)
	if err != nil {
		cleanup()
		return "", "", 0, noop, apperr.NewInternal("stat exported bundle", err)
	}
	safe := campaignreport.SafeFilename(camp.Name)
	if safe == "" {
		safe = "campaign"
	}
	return safe + ".pgbundle", tmpPath, info.Size(), cleanup, nil
}

func safeBundleZipPath(raw string) (string, bool) {
	cleaned := path.Clean(strings.ReplaceAll(raw, "\\", "/"))
	if cleaned == "." || cleaned == "" || strings.HasPrefix(cleaned, "/") || strings.HasPrefix(cleaned, "../") || strings.Contains(cleaned, "/../") {
		return "", false
	}
	return cleaned, true
}

func readZipFileBudget(f *zip.File, limit int64, remaining *int64) ([]byte, error) {
	if remaining != nil && *remaining <= 0 {
		return nil, apperr.NewValidationKey(msg.M("campaign.bundle.too_large", nil))
	}
	effLimit := limit
	budgetCapped := false
	if remaining != nil && *remaining < effLimit {
		effLimit = *remaining
		budgetCapped = true
	}
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	data, err := io.ReadAll(io.LimitReader(rc, effLimit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > effLimit {
		if budgetCapped {
			return nil, apperr.NewValidationKey(msg.M("campaign.bundle.too_large", nil))
		}
		return nil, apperr.NewValidationKey(msg.M("campaign.bundle.entry_too_large", nil))
	}
	if remaining != nil {
		*remaining -= int64(len(data))
	}
	return data, nil
}

func sanitizeBundleAttachmentName(raw string) string {
	cleaned := strings.TrimSpace(raw)
	if cleaned == "" {
		return "attachment"
	}
	var b strings.Builder
	for _, r := range cleaned {
		if unicode.IsControl(r) || r == '/' || r == '\\' || r == ':' {
			b.WriteByte('_')
			continue
		}
		b.WriteRune(r)
	}
	out := strings.Trim(b.String(), " .")
	if out == "" {
		return "attachment"
	}
	if runes := []rune(out); len(runes) > 128 {
		out = strings.TrimSpace(string(runes[:128]))
	}
	return cmp.Or(out, "attachment")
}

func validateImportedBundleEmailTemplate(btpl *bundleEmailTemplate) error {
	if strings.TrimSpace(btpl.Subject) == "" {
		return apperr.NewValidationKey(msg.M("kit.email_subject_required", nil))
	}
	if strings.TrimSpace(btpl.HTMLBody) == "" && strings.TrimSpace(btpl.TextBody) == "" {
		return apperr.NewValidationKey(msg.M("validator.body_required", nil))
	}
	if unknown := domaintemplate.UnknownPlaceholders(btpl.LinkLabels, []string{btpl.Subject, btpl.HTMLBody, btpl.TextBody}); len(unknown) > 0 {
		return apperr.NewValidationKey(msg.M("validator.template_unknown_vars", msg.Params{"vars": strings.Join(unknown, ", ")}))
	}
	return nil
}

var (
	textSafeExtMIME = map[string]string{
		".css":         "text/css; charset=utf-8",
		".js":          "application/javascript; charset=utf-8",
		".mjs":         "application/javascript; charset=utf-8",
		".json":        "application/json; charset=utf-8",
		".svg":         "image/svg+xml",
		".txt":         "text/plain; charset=utf-8",
		".csv":         "text/csv; charset=utf-8",
		".xml":         "application/xml; charset=utf-8",
		".html":        "text/html; charset=utf-8",
		".htm":         "text/html; charset=utf-8",
		".webmanifest": "application/manifest+json",
	}
	zipSafeExtMIME = map[string]string{
		".docx": "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
		".xlsx": "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
		".pptx": "application/vnd.openxmlformats-officedocument.presentationml.presentation",
		".odt":  "application/vnd.oasis.opendocument.text",
		".ods":  "application/vnd.oasis.opendocument.spreadsheet",
		".odp":  "application/vnd.oasis.opendocument.presentation",
	}
	binarySafeExtMIME = map[string]string{
		".woff":  "font/woff",
		".woff2": "font/woff2",
		".ttf":   "font/ttf",
		".otf":   "font/otf",
		".eot":   "application/vnd.ms-fontobject",
		".ico":   "image/x-icon",
		".webp":  "image/webp",
		".avif":  "image/avif",
		".wasm":  "application/wasm",
		".pdf":   "application/pdf",
	}
)

func detectImportedContentType(raw []byte, filename, fallback string) string {
	ext := strings.ToLower(path.Ext(strings.TrimSpace(filename)))
	detected := ""
	if len(raw) > 0 {
		detected = strings.TrimSpace(http.DetectContentType(raw))
	}
	base, _, _ := strings.Cut(detected, ";")
	base = strings.ToLower(strings.TrimSpace(base))
	switch base {
	case "", "text/plain", "text/xml", "application/xml":
		if ct, ok := textSafeExtMIME[ext]; ok {
			return ct
		}
		if base == "" {
			if ct, ok := binarySafeExtMIME[ext]; ok {
				return ct
			}
			if ct, ok := zipSafeExtMIME[ext]; ok {
				return ct
			}
		}
	case "text/html":
		if ext == ".svg" {
			return "image/svg+xml"
		}
	case "application/zip":
		if ct, ok := zipSafeExtMIME[ext]; ok {
			return ct
		}
	case "application/octet-stream":
		if ct, ok := binarySafeExtMIME[ext]; ok {
			return ct
		}
		if ct, ok := textSafeExtMIME[ext]; ok {
			return ct
		}
	}
	if detected != "" {
		return detected
	}
	return fallback
}

func applyBundlePrefix(prefix, base string) string {
	p, b := strings.TrimSpace(prefix), strings.TrimSpace(base)
	if p == "" {
		return b
	}
	if b == "" {
		return p
	}
	return p + " - " + b
}

func pickFreeSitePort(existing []store.SiteService) int {
	used := map[int]bool{80: true, 443: true, 8080: true, 8443: true}
	for _, s := range existing {
		if s.Port > 0 {
			used[s.Port] = true
		}
	}
	for p := bundleImportPortStart; p <= 65000; p++ {
		if !used[p] {
			return p
		}
	}
	return bundleImportPortStart
}

func streamZipFileToDisk(f *zip.File, dstPath string, limit int64, remaining *int64, expectedSHA string) (int64, string, []byte, error) {
	if remaining != nil && *remaining <= 0 {
		return 0, "", nil, apperr.NewValidationKey(msg.M("campaign.bundle.too_large", nil))
	}
	effLimit := limit
	budgetCapped := false
	if remaining != nil && *remaining < effLimit {
		effLimit = *remaining
		budgetCapped = true
	}
	rc, err := f.Open()
	if err != nil {
		return 0, "", nil, err
	}
	defer rc.Close()
	out, err := os.OpenFile(dstPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return 0, "", nil, err
	}
	h := sha256.New()
	var headBuf bytes.Buffer
	var written int64
	buf := make([]byte, 32<<10)
	lr := io.LimitReader(rc, effLimit+1)
	for {
		n, rerr := lr.Read(buf)
		if n > 0 {
			written += int64(n)
			if written > effLimit {
				_ = out.Close()
				_ = os.Remove(dstPath)
				if budgetCapped {
					return 0, "", nil, apperr.NewValidationKey(msg.M("campaign.bundle.too_large", nil))
				}
				return 0, "", nil, apperr.NewValidationKey(msg.M("campaign.bundle.entry_too_large", nil))
			}
			if headBuf.Len() < 512 {
				take := min(n, 512-headBuf.Len())
				_, _ = headBuf.Write(buf[:take])
			}
			_, _ = h.Write(buf[:n])
			if _, werr := out.Write(buf[:n]); werr != nil {
				_ = out.Close()
				_ = os.Remove(dstPath)
				return 0, "", nil, werr
			}
		}
		if errors.Is(rerr, io.EOF) {
			break
		}
		if rerr != nil {
			_ = out.Close()
			_ = os.Remove(dstPath)
			return 0, "", nil, rerr
		}
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(dstPath)
		return 0, "", nil, err
	}
	shaHex := hex.EncodeToString(h.Sum(nil))
	if expectedSHA != "" && !strings.EqualFold(shaHex, expectedSHA) {
		_ = os.Remove(dstPath)
		return 0, "", nil, apperr.NewValidationKey(msg.M("campaign.bundle.checksum_mismatch", nil))
	}
	if remaining != nil {
		*remaining -= written
	}
	return written, shaHex, headBuf.Bytes(), nil
}

func (s *Service) ImportCampaignBundleFromFile(ctx context.Context, zipPath string, opts BundleImportOptions) (BundleImportResult, error) {
	if s == nil || s.bundleRepo == nil {
		return BundleImportResult{}, apperr.NewInternal("bundle repository not configured", nil)
	}
	info, err := os.Stat(zipPath)
	if err != nil || info.Size() == 0 {
		return BundleImportResult{}, apperr.NewValidationKey(msg.M("campaign.bundle.invalid_archive", nil))
	}
	if info.Size() > MaxBundleUploadBytes {
		return BundleImportResult{}, apperr.NewValidationKey(msg.M("campaign.bundle.too_large", nil))
	}
	rc, err := zip.OpenReader(zipPath)
	if err != nil {
		return BundleImportResult{}, apperr.NewValidationKey(msg.M("campaign.bundle.invalid_archive", nil)).WithCause(err)
	}
	defer rc.Close()
	return s.importCampaignBundleFromZip(ctx, &rc.Reader, opts)
}

func (s *Service) importCampaignBundleFromZip(ctx context.Context, zr *zip.Reader, opts BundleImportOptions) (BundleImportResult, error) {
	if len(zr.File) > maxBundleEntries {
		return BundleImportResult{}, apperr.NewValidationKey(msg.M("campaign.bundle.invalid_archive", nil))
	}

	files := make(map[string]*zip.File, len(zr.File))
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		clean, ok := safeBundleZipPath(f.Name)
		if !ok {
			return BundleImportResult{}, apperr.NewValidationKey(msg.M("campaign.bundle.invalid_archive", nil))
		}
		if _, dup := files[clean]; dup {
			return BundleImportResult{}, apperr.NewValidationKey(msg.M("campaign.bundle.invalid_archive", nil))
		}
		files[clean] = f
	}

	remainingBudget := int64(maxBundleUncompressedBytes)
	manifestFile, ok := files["manifest.json"]
	if !ok {
		return BundleImportResult{}, apperr.NewValidationKey(msg.M("campaign.bundle.invalid_manifest", nil))
	}
	manifestBytes, err := readZipFileBudget(manifestFile, maxBundleJSONBytes, &remainingBudget)
	if err != nil {
		return BundleImportResult{}, err
	}
	var manifest BundleManifest
	if err := json.Unmarshal(manifestBytes, &manifest); err != nil || manifest.Format != BundleFormatID || manifest.FormatVersion != BundleFormatVersion {
		return BundleImportResult{}, apperr.NewValidationKey(msg.M("campaign.bundle.invalid_manifest", nil))
	}

	var (
		writtenFiles []string
		cleanupFiles = func() {
			for _, p := range writtenFiles {
				_ = os.Remove(p)
			}
		}
		res = BundleImportResult{
			BundleName:         cmp.Or(strings.TrimSpace(manifest.Name), "Imported Bundle"),
			CreatedAttachments: []BundleImportedItem{},
			Warnings:           append([]string{}, manifest.Warnings...),
		}
	)
	prefix := strings.TrimSpace(opts.NamePrefix)

	// 1. Parse optional sections up front so validation errors fail before any DB writes.
	var (
		btpl         *bundleEmailTemplate
		attEntries   []bundleAttachmentEntry
		bsc          *domainkit.ScenarioSnapshot
		siteBP       *bundleSiteBlueprint
		assetEntries []bundleSiteAssetEntry
	)
	if f, ok := files["email_template.json"]; ok {
		b, err := readZipFileBudget(f, maxBundleJSONBytes, &remainingBudget)
		if err != nil {
			return BundleImportResult{}, err
		}
		var v bundleEmailTemplate
		if err := json.Unmarshal(b, &v); err != nil {
			return BundleImportResult{}, apperr.NewValidationKey(msg.M("campaign.bundle.invalid_archive", nil)).WithCause(err)
		}
		btpl = &v
	}
	if f, ok := files["attachments/index.json"]; ok {
		b, err := readZipFileBudget(f, maxBundleJSONBytes, &remainingBudget)
		if err != nil {
			return BundleImportResult{}, err
		}
		if err := json.Unmarshal(b, &attEntries); err != nil {
			return BundleImportResult{}, apperr.NewValidationKey(msg.M("campaign.bundle.invalid_archive", nil)).WithCause(err)
		}
		if len(attEntries) > maxBundleEntries {
			return BundleImportResult{}, apperr.NewValidationKey(msg.M("campaign.bundle.invalid_archive", nil))
		}
	}
	if f, ok := files["scenario.json"]; ok {
		b, err := readZipFileBudget(f, maxBundleJSONBytes, &remainingBudget)
		if err != nil {
			return BundleImportResult{}, err
		}
		var v domainkit.ScenarioSnapshot
		if err := json.Unmarshal(b, &v); err != nil {
			return BundleImportResult{}, apperr.NewValidationKey(msg.M("campaign.bundle.invalid_archive", nil)).WithCause(err)
		}
		bsc = &v
	}
	if f, ok := files["site_blueprint.json"]; ok {
		b, err := readZipFileBudget(f, maxBundleJSONBytes, &remainingBudget)
		if err != nil {
			return BundleImportResult{}, err
		}
		var v bundleSiteBlueprint
		if err := json.Unmarshal(b, &v); err != nil {
			return BundleImportResult{}, apperr.NewValidationKey(msg.M("campaign.bundle.invalid_archive", nil)).WithCause(err)
		}
		siteBP = &v
	}
	if f, ok := files["site_assets/index.json"]; ok {
		b, err := readZipFileBudget(f, maxBundleJSONBytes, &remainingBudget)
		if err != nil {
			return BundleImportResult{}, err
		}
		if err := json.Unmarshal(b, &assetEntries); err != nil {
			return BundleImportResult{}, apperr.NewValidationKey(msg.M("campaign.bundle.invalid_archive", nil)).WithCause(err)
		}
		if len(assetEntries) > maxBundleEntries {
			return BundleImportResult{}, apperr.NewValidationKey(msg.M("campaign.bundle.invalid_archive", nil))
		}
	}
	if btpl == nil && bsc == nil && siteBP == nil {
		return BundleImportResult{}, apperr.NewValidationKey(msg.M("campaign.bundle.invalid_archive", nil))
	}

	// Validate email template, scenario & site config before decompressing payloads or touching disk/DB.
	if manifest.TrackPixel != nil && *manifest.TrackPixel != 0 && *manifest.TrackPixel != 1 {
		return BundleImportResult{}, apperr.NewValidationKey(msg.M("campaign.bundle.invalid_manifest", nil))
	}
	if manifest.RedactPasswords != nil && *manifest.RedactPasswords != 0 && *manifest.RedactPasswords != 1 {
		return BundleImportResult{}, apperr.NewValidationKey(msg.M("campaign.bundle.invalid_manifest", nil))
	}
	if btpl != nil {
		if err := validateImportedBundleEmailTemplate(btpl); err != nil {
			return BundleImportResult{}, err
		}
	}
	if bsc != nil && len(bsc.Pages) > 0 {
		if _, aerr := flowsvc.ValidateScenarioSnapshot(bsc, maxBundleEntries, maxBundleEntries*16, 0, true); aerr != nil {
			return BundleImportResult{}, aerr
		}
	}
	var validatedSiteCfg domainsite.Config
	if siteBP != nil {
		validatedSiteCfg = siteBP.Config
		validatedSiteCfg.Ingress = domainsite.IngressConfig{}
		if len(validatedSiteCfg.Mounts) > 0 {
			filtered := make([]domainsite.RouteMount, 0, len(validatedSiteCfg.Mounts))
			for _, m := range validatedSiteCfg.Mounts {
				if m.Kind != domainsite.MountKindScenario {
					filtered = append(filtered, m)
				}
			}
			validatedSiteCfg.Mounts = filtered
		}
		validatedSiteCfg.Normalize()
		if err := validatedSiteCfg.Validate(); err != nil {
			return BundleImportResult{}, apperr.NewValidation(err.Error())
		}
	}

	// Stream binary payloads directly from ZIP entries to staged disk files while enforcing
	// unique file_path references, checksums, and a single shared decompressed-bytes budget.
	isEN := i18n.Lang(ctx) == i18n.EN
	warnText := func(zhFmt, enFmt string, args ...any) string {
		if isEN {
			return fmt.Sprintf(enFmt, args...)
		}
		return fmt.Sprintf(zhFmt, args...)
	}
	usedPayloadPaths := make(map[string]bool, len(attEntries)+len(assetEntries))
	seenAttRefs := make(map[string]bool, len(attEntries))
	type stagedAttachment struct {
		entry       bundleAttachmentEntry
		storageName string
		contentType string
		size        int64
		sha         string
	}
	stagedAtts := make([]stagedAttachment, 0, len(attEntries))
	for _, ae := range attEntries {
		ref := strings.TrimSpace(ae.Ref)
		if ref == "" || seenAttRefs[ref] {
			cleanupFiles()
			return BundleImportResult{}, apperr.NewValidationKey(msg.M("campaign.bundle.invalid_archive", nil))
		}
		seenAttRefs[ref] = true
		cleanPath, ok := safeBundleZipPath(ae.FilePath)
		zf, exists := files[cleanPath]
		if !ok || !exists {
			res.Warnings = append(res.Warnings, warnText("缺少附件实体文件，已跳过：%s", "missing attachment payload: %s", ae.Name))
			continue
		}
		if usedPayloadPaths[cleanPath] {
			cleanupFiles()
			return BundleImportResult{}, apperr.NewValidationKey(msg.M("campaign.bundle.invalid_archive", nil))
		}
		usedPayloadPaths[cleanPath] = true
		if s.attachmentDir == "" {
			res.Warnings = append(res.Warnings, warnText("附件存储目录未配置，已跳过：%s", "attachment storage unavailable: %s", ae.Name))
			continue
		}
		if err := os.MkdirAll(s.attachmentDir, 0o700); err != nil {
			cleanupFiles()
			return BundleImportResult{}, apperr.NewInternal("prepare attachment dir", err)
		}
		storageName, err := secret.Token(128)
		if err != nil {
			cleanupFiles()
			return BundleImportResult{}, apperr.NewInternal("generate attachment token", err)
		}
		dstPath, err := attachmentfile.StoragePath(s.attachmentDir, storageName)
		if err != nil {
			cleanupFiles()
			return BundleImportResult{}, apperr.NewInternal("attachment storage path", err)
		}
		size, shaHex, head, err := streamZipFileToDisk(zf, dstPath, maxBundleEntryBytes, &remainingBudget, ae.SHA256)
		if err != nil {
			cleanupFiles()
			return BundleImportResult{}, err
		}
		writtenFiles = append(writtenFiles, dstPath)
		stagedAtts = append(stagedAtts, stagedAttachment{
			entry:       ae,
			storageName: storageName,
			contentType: detectImportedContentType(head, ae.Name, "application/octet-stream"),
			size:        size,
			sha:         shaHex,
		})
	}

	seenAssetRefs := make(map[string]bool, len(assetEntries))
	type stagedSiteAsset struct {
		entry       bundleSiteAssetEntry
		storageName string
		contentType string
		size        int64
		sha         string
	}
	stagedAssets := make([]stagedSiteAsset, 0, len(assetEntries))
	for _, sa := range assetEntries {
		ref := strings.TrimSpace(sa.Ref)
		if ref == "" || seenAssetRefs[ref] {
			cleanupFiles()
			return BundleImportResult{}, apperr.NewValidationKey(msg.M("campaign.bundle.invalid_archive", nil))
		}
		seenAssetRefs[ref] = true
		if !domainsite.ValidAssetName(sa.Name) {
			res.Warnings = append(res.Warnings, warnText("已跳过非法站点静态资源文件名：%s", "skipped invalid site asset name: %s", sa.Name))
			continue
		}
		cleanPath, ok := safeBundleZipPath(sa.FilePath)
		zf, exists := files[cleanPath]
		if !ok || !exists {
			continue
		}
		if usedPayloadPaths[cleanPath] {
			cleanupFiles()
			return BundleImportResult{}, apperr.NewValidationKey(msg.M("campaign.bundle.invalid_archive", nil))
		}
		usedPayloadPaths[cleanPath] = true
		if s.siteAssetsDir == "" {
			continue
		}
		if err := os.MkdirAll(s.siteAssetsDir, 0o700); err != nil {
			cleanupFiles()
			return BundleImportResult{}, apperr.NewInternal("prepare site assets dir", err)
		}
		storageName, err := secret.Token(128)
		if err != nil {
			cleanupFiles()
			return BundleImportResult{}, apperr.NewInternal("generate site asset token", err)
		}
		dstPath, err := attachmentfile.StoragePath(s.siteAssetsDir, storageName)
		if err != nil {
			cleanupFiles()
			return BundleImportResult{}, apperr.NewInternal("site asset storage path", err)
		}
		size, shaHex, head, err := streamZipFileToDisk(zf, dstPath, domainsite.MaxAssetBytes, &remainingBudget, sa.SHA256)
		if err != nil {
			cleanupFiles()
			return BundleImportResult{}, err
		}
		writtenFiles = append(writtenFiles, dstPath)
		assetFilename := sa.Name
		if assetFilename == "" {
			assetFilename = sa.FilePath
		}
		stagedAssets = append(stagedAssets, stagedSiteAsset{
			entry: sa, storageName: storageName, contentType: detectImportedContentType(head, assetFilename, "application/octet-stream"),
			size: size, sha: shaHex,
		})
	}

	existingSites, _, _ := s.bundleRepo.ListSiteServices(ctx, "", "", 0, 0)
	freePort := pickFreeSitePort(existingSites)

	// Execute all DB creations inside one transaction.
	err = s.bundleRepo.RunInTx(ctx, func(tx context.Context) error {
		// 1. Attachments
		attRefToID := make(map[string]string, len(stagedAtts))
		for _, sa := range stagedAtts {
			created, err := s.bundleRepo.CreateAttachment(tx, store.Attachment{
				Name:        sanitizeBundleAttachmentName(sa.entry.Name),
				ContentType: sa.contentType,
				StorageName: sa.storageName,
				SizeBytes:   sa.size,
				SHA256:      sa.sha,
			})
			if err != nil {
				return fmt.Errorf("create imported attachment %s: %w", sa.entry.Name, err)
			}
			attRefToID[sa.entry.Ref] = created.ID
			res.CreatedAttachments = append(res.CreatedAttachments, BundleImportedItem{
				ID: created.ID, Name: created.Name,
			})
		}

		// 2. Email Template
		if btpl != nil {
			attIDs := make([]string, 0, len(btpl.AttachmentRefs))
			for _, ref := range btpl.AttachmentRefs {
				if nid, ok := attRefToID[ref]; ok {
					attIDs = append(attIDs, nid)
				}
			}
			tplName := applyBundlePrefix(prefix, cmp.Or(btpl.Name, res.BundleName))
			createdTpl, err := s.bundleRepo.CreateEmailTemplate(tx, store.EmailTemplate{
				Name:          tplName,
				Type:          cmp.Or(strings.TrimSpace(btpl.Type), "html"),
				Subject:       btpl.Subject,
				HTMLBody:      btpl.HTMLBody,
				TextBody:      btpl.TextBody,
				Notes:         btpl.Notes,
				Status:        "active",
				AttachmentIDs: attIDs,
				LinkLabels:    btpl.LinkLabels,
			})
			if err != nil {
				return fmt.Errorf("create imported email template: %w", err)
			}
			res.CreatedTemplate = &BundleImportedItem{ID: createdTpl.ID, Name: createdTpl.Name}
		}

		// 3. Scenario + Pages + Transitions + Snapshot
		if bsc != nil && len(bsc.Pages) > 0 {
			scName := applyBundlePrefix(prefix, cmp.Or(bsc.Name, res.BundleName))
			createdSc, err := flowsvc.InstantiateScenarioTx(tx, s.bundleRepo, *bsc, flowsvc.InstantiateOptions{
				NameOverride:       scName,
				FallbackFirstEntry: true,
			})
			if err != nil {
				return fmt.Errorf("create imported scenario: %w", err)
			}
			res.ScenarioPublished = true
			res.CreatedScenario = &BundleImportedItem{ID: createdSc.ID, Name: createdSc.Name}
		}

		// 4. Site Blueprint + Static Assets
		if siteBP != nil || res.CreatedScenario != nil {
			siteName := applyBundlePrefix(prefix, cmp.Or(func() string {
				if siteBP != nil {
					return siteBP.Name
				}
				return ""
			}(), res.BundleName))
			var (
				siteCfg     domainsite.Config
				faviconName string
			)
			if siteBP != nil {
				siteCfg = validatedSiteCfg
				faviconName = strings.TrimSpace(siteBP.FaviconAssetName)
			}
			var scenarioID string
			if res.CreatedScenario != nil {
				scenarioID = res.CreatedScenario.ID
			}
			createdSite, err := s.bundleRepo.CreateSiteService(tx, store.SiteService{
				Name:        siteName,
				BindAddr:    "127.0.0.1",
				Port:        freePort,
				ServingMode: string(domainsite.ServingModePort),
				Scheme:      string(domainsite.SchemeHTTP),
				ScenarioID:  scenarioID,
				Status:      string(domainsite.ServiceStatusStopped),
				Config:      siteCfg,
			})
			if err != nil {
				return fmt.Errorf("create imported site service: %w", err)
			}
			res.CreatedSite = &BundleImportedItem{ID: createdSite.ID, Name: createdSite.Name}

			importedAssetNames := make(map[string]bool, len(stagedAssets))
			for _, sa := range stagedAssets {
				if _, _, err := s.bundleRepo.UpsertSiteAsset(tx, store.SiteAsset{
					SiteID:      createdSite.ID,
					Name:        sa.entry.Name,
					ContentType: sa.contentType,
					SizeBytes:   sa.size,
					SHA256:      sa.sha,
					StorageName: sa.storageName,
				}); err != nil {
					return fmt.Errorf("create imported site asset %s: %w", sa.entry.Name, err)
				}
				importedAssetNames[sa.entry.Name] = true
				res.ImportedSiteAssets++
			}
			if faviconName != "" && importedAssetNames[faviconName] {
				if err := s.bundleRepo.SetSiteFavicon(tx, createdSite.ID, faviconName); err != nil {
					res.Warnings = append(res.Warnings, warnText("恢复站点图标 (Favicon) 失败：%v", "restore favicon failed: %v", err))
				}
			}
		}

		// 5. Optional Draft Campaign (0 targets, no SMTP credentials; preserve track_pixel & redact_passwords)
		if opts.CreateCampaign {
			campName := applyBundlePrefix(prefix, res.BundleName)
			var tplID, siteID string
			if res.CreatedTemplate != nil {
				tplID = res.CreatedTemplate.ID
			}
			if res.CreatedSite != nil {
				siteID = res.CreatedSite.ID
			}
			trackPixel, redactPw := 1, 0
			if manifest.TrackPixel != nil {
				trackPixel = *manifest.TrackPixel
			}
			if manifest.RedactPasswords != nil {
				redactPw = *manifest.RedactPasswords
			}
			createdCamp, err := s.bundleRepo.CreateCampaign(tx, store.Campaign{
				Name:                campName,
				Notes:               manifest.Notes,
				Status:              string(store.StatusDraft),
				EmailTemplateID:     tplID,
				SiteServiceID:       siteID,
				TrackPixel:          trackPixel,
				RedactPasswords:     redactPw,
				SendBatchSize:       defaultSendBatchSize,
				SendIntervalSeconds: defaultSendIntervalSeconds,
			})
			if err != nil {
				return fmt.Errorf("create imported draft campaign: %w", err)
			}
			res.CreatedCampaign = &BundleImportedItem{ID: createdCamp.ID, Name: createdCamp.Name}
		}
		return nil
	})
	if err != nil {
		cleanupFiles()
		return BundleImportResult{}, apperr.NewInternal("import campaign bundle failed", err)
	}
	return res, nil
}
