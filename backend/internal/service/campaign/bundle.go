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
	"slices"
	"strings"
	"time"

	"fishtool/internal/attachmentfile"
	"fishtool/internal/doctime"
	domainatt "fishtool/internal/domain/attachment"
	domainflow "fishtool/internal/domain/flow"
	domainsite "fishtool/internal/domain/site"
	"fishtool/internal/secret"
	campaignreport "fishtool/internal/service/campaign/report"
	"fishtool/internal/store"
	"fishtool/internal/version"
	"fishtool/pkg/apperr"
	"fishtool/pkg/i18n"
	"fishtool/pkg/msg"
	"fishtool/pkg/safeweb"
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
	GetCampaign(ctx context.Context, id string) (store.Campaign, error)
	CreateCampaign(ctx context.Context, c store.Campaign) (store.Campaign, error)
	GetEmailTemplate(ctx context.Context, id string) (store.EmailTemplate, error)
	CreateEmailTemplate(ctx context.Context, t store.EmailTemplate) (store.EmailTemplate, error)
	GetAttachment(ctx context.Context, id string) (store.Attachment, error)
	CreateAttachment(ctx context.Context, a store.Attachment) (store.Attachment, error)
	GetScenario(ctx context.Context, id string) (store.Scenario, error)
	CreateScenario(ctx context.Context, s store.Scenario) (store.Scenario, error)
	UpdateScenario(ctx context.Context, s store.Scenario) (store.Scenario, error)
	SaveScenarioPublishedSnapshot(ctx context.Context, scenarioID string, snap domainflow.ScenarioPublishedSnapshot) error
	ListScenarioPages(ctx context.Context, scenarioID string) ([]store.ScenarioPage, int, error)
	CreateScenarioPage(ctx context.Context, p store.ScenarioPage) (store.ScenarioPage, error)
	ListAllScenarioTransitions(ctx context.Context, scenarioID string) ([]store.ScenarioTransition, error)
	CreateScenarioTransition(ctx context.Context, t store.ScenarioTransition) (store.ScenarioTransition, error)
	GetSiteService(ctx context.Context, id string) (store.SiteService, error)
	ListSiteServices(ctx context.Context, search string, page, pageSize int) ([]store.SiteService, int, error)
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
	Format         string         `json:"format"`
	FormatVersion  int            `json:"format_version"`
	AppVersion     string         `json:"app_version"`
	ExportedAt     int64          `json:"exported_at"`
	Name           string         `json:"name"`
	Notes          string         `json:"notes,omitempty"`
	Sanitized      bool           `json:"sanitized"`
	StrippedFields []string       `json:"stripped_fields"`
	Includes       BundleIncludes `json:"includes"`
	Warnings       []string       `json:"warnings,omitempty"`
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
	Kind        string `json:"kind"`
	SpecJSON    string `json:"spec_json,omitempty"`
	ContentType string `json:"content_type,omitempty"`
	SizeBytes   int64  `json:"size_bytes"`
	SHA256      string `json:"sha256,omitempty"`
	FilePath    string `json:"file_path,omitempty"`
}

type bundleScenarioTransition struct {
	TriggerType    string `json:"trigger_type"`
	TriggerConfig  string `json:"trigger_config,omitempty"`
	ConditionsJSON string `json:"conditions_json,omitempty"`
	Priority       int    `json:"priority"`
	ActionType     string `json:"action_type"`
	ActionConfig   string `json:"action_config,omitempty"`
}

type bundleScenarioPage struct {
	OldID          string                     `json:"old_id,omitempty"`
	Path           string                     `json:"path"`
	Title          string                     `json:"title"`
	PageType       string                     `json:"page_type"`
	HTMLContent    string                     `json:"html_content"`
	ConfigJSON     string                     `json:"config_json,omitempty"`
	TrackBehaviors string                     `json:"track_behaviors,omitempty"`
	RequireToken   int                        `json:"require_token"`
	SortOrder      int                        `json:"sort_order"`
	Transitions    []bundleScenarioTransition `json:"transitions,omitempty"`
}

type bundleScenario struct {
	Name           string                              `json:"name"`
	Description    string                              `json:"description,omitempty"`
	LayoutHTML     string                              `json:"layout_html,omitempty"`
	ThemeCSS       string                              `json:"theme_css,omitempty"`
	EntryPagePath  string                              `json:"entry_page_path,omitempty"`
	AccessPolicy   string                              `json:"access_policy,omitempty"`
	CompletionPath string                              `json:"completion_path,omitempty"`
	ReentryPolicy  domainflow.ReentryPolicy            `json:"reentry_policy,omitempty"`
	DecisionHosts  []string                            `json:"decision_hosts,omitempty"`
	CanvasLayout   map[string]domainflow.CanvasNodePos `json:"canvas_layout,omitempty"`
	Pages          []bundleScenarioPage                `json:"pages"`
}

type bundleSiteBlueprint struct {
	Name             string            `json:"name"`
	TrackBehaviors   string            `json:"track_behaviors,omitempty"`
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
	Kind string `json:"kind,omitempty"`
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

func (s *Service) ExportCampaignBundle(ctx context.Context, campaignID string) (string, []byte, error) {
	if s == nil || s.bundleRepo == nil {
		return "", nil, apperr.NewInternal("bundle repository not configured", nil)
	}
	camp, err := s.bundleRepo.GetCampaign(ctx, campaignID)
	if err != nil {
		return "", nil, err
	}
	if camp.ArchivedAt.Valid() {
		return "", nil, store.ErrCampaignAlreadyArchived
	}

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	writeEntry := func(name string, data []byte) error {
		w, err := zw.Create(name)
		if err != nil {
			return err
		}
		_, err = w.Write(data)
		return err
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
				entry := bundleAttachmentEntry{
					Ref: ref, Name: att.Name, Kind: att.EffectiveKind(),
					SpecJSON: att.SpecJSON, ContentType: att.ContentType,
					SizeBytes: att.SizeBytes, SHA256: att.SHA256,
				}
				if att.NeedsDiskFile() {
					if s.attachmentDir == "" || strings.TrimSpace(att.StorageName) == "" {
						exportWarnings = append(exportWarnings, fmt.Sprintf("skipped attachment without file storage: %s", att.Name))
						continue
					}
					p, perr := attachmentfile.StoragePath(s.attachmentDir, att.StorageName)
					if perr != nil {
						exportWarnings = append(exportWarnings, fmt.Sprintf("skipped attachment with invalid storage path: %s", att.Name))
						continue
					}
					raw, rerr := os.ReadFile(p)
					if rerr != nil {
						exportWarnings = append(exportWarnings, fmt.Sprintf("skipped unreadable attachment file: %s", att.Name))
						continue
					}
					sum := sha256.Sum256(raw)
					entry.SizeBytes = int64(len(raw))
					entry.SHA256 = hex.EncodeToString(sum[:])
					entry.FilePath = path.Join("attachments", ref, "payload.bin")
					if err := writeEntry(entry.FilePath, raw); err != nil {
						_ = zw.Close()
						return "", nil, apperr.NewInternal("write bundle attachment", err)
					}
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
				_ = zw.Close()
				return "", nil, apperr.NewInternal("write bundle email template", err)
			}
			includes.EmailTemplate = true
			if len(attEntries) > 0 {
				if err := writeJSON("attachments/index.json", attEntries); err != nil {
					_ = zw.Close()
					return "", nil, apperr.NewInternal("write bundle attachment index", err)
				}
				includes.Attachments = len(attEntries)
			}
		} else if !errors.Is(err, store.ErrNotFound) {
			_ = zw.Close()
			return "", nil, apperr.NewInternal("load campaign template for bundle", err)
		}
	}

	// 2. Site Blueprint + Site Assets + Bound Scenario
	if strings.TrimSpace(camp.SiteServiceID) != "" {
		ss, err := s.bundleRepo.GetSiteService(ctx, camp.SiteServiceID)
		if err == nil {
			// Bound scenario
			if strings.TrimSpace(ss.ScenarioID) != "" {
				if sc, serr := s.bundleRepo.GetScenario(ctx, ss.ScenarioID); serr == nil {
					pages, _, perr := s.bundleRepo.ListScenarioPages(ctx, sc.ID)
					if perr != nil {
						_ = zw.Close()
						return "", nil, apperr.NewInternal("load scenario pages for bundle", perr)
					}
					transitions, terr := s.bundleRepo.ListAllScenarioTransitions(ctx, sc.ID)
					if terr != nil {
						_ = zw.Close()
						return "", nil, apperr.NewInternal("load scenario transitions for bundle", terr)
					}
					transByPage := make(map[string][]bundleScenarioTransition, len(pages))
					for _, tr := range transitions {
						transByPage[tr.FromPageID] = append(transByPage[tr.FromPageID], bundleScenarioTransition{
							TriggerType: tr.TriggerType, TriggerConfig: tr.TriggerConfig,
							ConditionsJSON: tr.ConditionsJSON, Priority: tr.Priority,
							ActionType: tr.ActionType, ActionConfig: tr.ActionConfig,
						})
					}
					idToPath := make(map[string]string, len(pages))
					var entryPath string
					bPages := make([]bundleScenarioPage, 0, len(pages))
					for _, p := range pages {
						cp := domainflow.CanonicalPagePath(p.Path)
						idToPath[p.ID] = cp
						if p.ID == sc.EntryPageID {
							entryPath = cp
						}
						bPages = append(bPages, bundleScenarioPage{
							OldID: p.ID, Path: cp, Title: p.Title, PageType: p.PageType,
							HTMLContent: p.HTMLContent, ConfigJSON: p.ConfigJSON,
							TrackBehaviors: p.TrackBehaviors, RequireToken: p.RequireToken,
							SortOrder: p.SortOrder, Transitions: transByPage[p.ID],
						})
					}
					var layoutByPath map[string]domainflow.CanvasNodePos
					if len(sc.Config.CanvasLayout) > 0 {
						layoutByPath = make(map[string]domainflow.CanvasNodePos, len(sc.Config.CanvasLayout))
						for pid, pos := range sc.Config.CanvasLayout {
							if cp, ok := idToPath[pid]; ok {
								layoutByPath[cp] = pos
							}
						}
					}
					bsc := bundleScenario{
						Name: sc.Name, Description: sc.Description,
						LayoutHTML: sc.LayoutHTML, ThemeCSS: sc.ThemeCSS,
						EntryPagePath: entryPath, AccessPolicy: sc.AccessPolicy,
						CompletionPath: sc.CompletionPath, ReentryPolicy: sc.Config.ReentryPolicy,
						DecisionHosts: append([]string(nil), sc.Config.DecisionHosts...),
						CanvasLayout:  layoutByPath, Pages: bPages,
					}
					if err := writeJSON("scenario.json", bsc); err != nil {
						_ = zw.Close()
						return "", nil, apperr.NewInternal("write bundle scenario", err)
					}
					includes.Scenario = true
				}
			}

			// Sanitized site config (never exports tunnel/ingress secrets, hostnames, ports, certs, logs, or captures).
			sanitizedCfg := domainsite.Config{
				RoutePrefixes:   ss.Config.RoutePrefixes,
				ResponseHeaders: append([]domainsite.HeaderKV(nil), ss.Config.ResponseHeaders...),
				Fallback:        ss.Config.Fallback,
				AccessPolicy:    ss.Config.AccessPolicy,
				CallbackCapture: ss.Config.CallbackCapture,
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
					raw, rerr := os.ReadFile(p)
					if rerr != nil {
						exportWarnings = append(exportWarnings, fmt.Sprintf("skipped unreadable site asset: %s", a.Name))
						continue
					}
					sum := sha256.Sum256(raw)
					ref := fmt.Sprintf("asset-%d", len(assetEntries))
					fp := path.Join("site_assets", ref, "payload.bin")
					if err := writeEntry(fp, raw); err != nil {
						_ = zw.Close()
						return "", nil, apperr.NewInternal("write bundle site asset", err)
					}
					assetEntries = append(assetEntries, bundleSiteAssetEntry{
						Ref: ref, Name: a.Name, ContentType: a.ContentType,
						SizeBytes: int64(len(raw)), SHA256: hex.EncodeToString(sum[:]), FilePath: fp,
					})
				}
			}

			bp := bundleSiteBlueprint{
				Name: ss.Name, TrackBehaviors: ss.TrackBehaviors,
				FaviconAssetName: faviconName, Config: sanitizedCfg,
			}
			if err := writeJSON("site_blueprint.json", bp); err != nil {
				_ = zw.Close()
				return "", nil, apperr.NewInternal("write bundle site blueprint", err)
			}
			includes.SiteBlueprint = true
			if len(assetEntries) > 0 {
				if err := writeJSON("site_assets/index.json", assetEntries); err != nil {
					_ = zw.Close()
					return "", nil, apperr.NewInternal("write bundle site assets index", err)
				}
				includes.SiteAssets = len(assetEntries)
			}
		} else if !errors.Is(err, store.ErrNotFound) {
			_ = zw.Close()
			return "", nil, apperr.NewInternal("load campaign site for bundle", err)
		}
	}

	if !includes.EmailTemplate && !includes.Scenario && !includes.SiteBlueprint {
		_ = zw.Close()
		return "", nil, apperr.NewValidationKey(msg.M("campaign.bundle.empty_export", nil))
	}

	manifest := BundleManifest{
		Format:        BundleFormatID,
		FormatVersion: BundleFormatVersion,
		AppVersion:    version.Version,
		ExportedAt:    doctime.Now().UnixMilli(),
		Name:          camp.Name,
		Notes:         camp.Notes,
		Sanitized:     true,
		StrippedFields: []string{
			"targets", "audiences", "smtp_credentials", "passwords",
			"events", "submissions", "tls_private_keys", "tunnel_tokens",
			"visit_logs", "callback_captures",
		},
		Includes: includes,
		Warnings: exportWarnings,
	}
	if err := writeJSON("manifest.json", manifest); err != nil {
		_ = zw.Close()
		return "", nil, apperr.NewInternal("write bundle manifest", err)
	}
	if err := writeEntry("README.txt", []byte(bundleReadmeText)); err != nil {
		_ = zw.Close()
		return "", nil, apperr.NewInternal("write bundle readme", err)
	}
	if err := zw.Close(); err != nil {
		return "", nil, apperr.NewInternal("finalize bundle zip", err)
	}
	safe := campaignreport.SafeFilename(camp.Name)
	if safe == "" {
		safe = "campaign"
	}
	return safe + ".pgbundle", buf.Bytes(), nil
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

func bundleReservedPagePath(canonPath string) bool {
	if canonPath == "" {
		return true
	}
	first, _, _ := strings.Cut(strings.ToLower(canonPath), "/")
	return slices.Contains([]string{"assets", "event", "favicon.ico", "flow", "healthz", "o", "qr", "r", ".well-known"}, first)
}

func validateImportedBundleScenario(bsc *bundleScenario) (domainflow.ScenarioConfig, error) {
	scCfg := domainflow.ScenarioConfig{
		ReentryPolicy: bsc.ReentryPolicy,
		DecisionHosts: append([]string(nil), bsc.DecisionHosts...),
	}
	if err := scCfg.Validate(); err != nil {
		return scCfg, apperr.NewValidation(err.Error())
	}
	if len(bsc.Pages) > maxBundleEntries {
		return scCfg, apperr.NewValidationKey(msg.M("campaign.bundle.invalid_archive", nil))
	}
	seenPaths := make(map[string]bool, len(bsc.Pages))
	for _, bp := range bsc.Pages {
		cp := domainflow.CanonicalPagePath(bp.Path)
		if cp == "" || bundleReservedPagePath(cp) || seenPaths[cp] {
			return scCfg, apperr.NewValidation(fmt.Sprintf("invalid or duplicate imported page path: %q", bp.Path))
		}
		seenPaths[cp] = true
		pt := cmp.Or(strings.TrimSpace(bp.PageType), string(domainflow.PageStatic))
		if !domainflow.PageType(pt).Valid() {
			return scCfg, apperr.NewValidation(fmt.Sprintf("invalid imported page_type: %q", bp.PageType))
		}
		if strings.TrimSpace(bp.ConfigJSON) != "" {
			if !json.Valid([]byte(bp.ConfigJSON)) {
				return scCfg, apperr.NewValidation(fmt.Sprintf("invalid page config_json on %q", cp))
			}
			pc := domainflow.ParsePageConfig(bp.ConfigJSON)
			if err := pc.Validate(); err != nil {
				return scCfg, apperr.NewValidation(err.Error())
			}
			if pc.URL != "" && !safeweb.ValidRedirectTarget(pc.URL) {
				return scCfg, apperr.NewValidation(fmt.Sprintf("invalid page redirect url on %q", cp))
			}
		}
		for _, tr := range bp.Transitions {
			if !domainflow.TriggerType(strings.TrimSpace(tr.TriggerType)).Valid() {
				return scCfg, apperr.NewValidation(fmt.Sprintf("invalid imported trigger_type: %q", tr.TriggerType))
			}
			if !domainflow.ActionType(strings.TrimSpace(tr.ActionType)).Valid() {
				return scCfg, apperr.NewValidation(fmt.Sprintf("invalid imported action_type: %q", tr.ActionType))
			}
			if strings.TrimSpace(tr.ConditionsJSON) != "" && !json.Valid([]byte(tr.ConditionsJSON)) {
				return scCfg, apperr.NewValidation("invalid imported transition conditions_json")
			}
			if strings.TrimSpace(tr.ActionConfig) != "" {
				var ac domainflow.ActionConfig
				if err := json.Unmarshal([]byte(tr.ActionConfig), &ac); err != nil {
					return scCfg, apperr.NewValidation("invalid imported transition action_config")
				}
				if (tr.ActionType == string(domainflow.ActionRedirect) || tr.ActionType == string(domainflow.ActionWebhook)) &&
					ac.URL != "" && !safeweb.ValidRedirectTarget(ac.URL) {
					return scCfg, apperr.NewValidation("invalid imported transition url")
				}
				if tr.ActionType == string(domainflow.ActionPipeline) {
					if len(ac.Steps) > domainflow.MaxPipelineSteps {
						return scCfg, apperr.NewValidation("imported pipeline exceeds max steps")
					}
					for _, step := range ac.Steps {
						if err := domainflow.ValidatePipelineStep(step); err != nil {
							return scCfg, apperr.NewValidation(err.Error())
						}
					}
				}
			}
		}
	}
	return scCfg, nil
}

func detectImportedContentType(raw []byte, kind, fallback string) string {
	if len(raw) > 0 {
		if detected := strings.TrimSpace(http.DetectContentType(raw)); detected != "" {
			return detected
		}
	}
	switch kind {
	case domainatt.KindPDFDoc:
		return "application/pdf"
	case domainatt.KindICSInvite:
		return "text/calendar; charset=utf-8"
	case domainatt.KindDocxTemplate:
		return "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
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

func (s *Service) ImportCampaignBundle(ctx context.Context, rawZip []byte, opts BundleImportOptions) (BundleImportResult, error) {
	if s == nil || s.bundleRepo == nil {
		return BundleImportResult{}, apperr.NewInternal("bundle repository not configured", nil)
	}
	if len(rawZip) == 0 {
		return BundleImportResult{}, apperr.NewValidationKey(msg.M("campaign.bundle.invalid_archive", nil))
	}
	if int64(len(rawZip)) > MaxBundleUploadBytes {
		return BundleImportResult{}, apperr.NewValidationKey(msg.M("campaign.bundle.too_large", nil))
	}
	zr, err := zip.NewReader(bytes.NewReader(rawZip), int64(len(rawZip)))
	if err != nil {
		return BundleImportResult{}, apperr.NewValidationKey(msg.M("campaign.bundle.invalid_archive", nil)).WithCause(err)
	}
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
		bsc          *bundleScenario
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
		var v bundleScenario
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

	// Validate scenario & site config before decompressing payloads or touching disk/DB.
	var validatedScCfg domainflow.ScenarioConfig
	if bsc != nil && len(bsc.Pages) > 0 {
		validatedScCfg, err = validateImportedBundleScenario(bsc)
		if err != nil {
			return BundleImportResult{}, err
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

	// Pre-read and verify all binary payloads before mutating DB, enforcing unique file_path references
	// and a single shared actual-decompressed-bytes budget.
	isEN := i18n.Lang(ctx) == i18n.EN
	warnText := func(zhFmt, enFmt string, args ...any) string {
		if isEN {
			return fmt.Sprintf(enFmt, args...)
		}
		return fmt.Sprintf(zhFmt, args...)
	}
	usedPayloadPaths := make(map[string]bool, len(attEntries)+len(assetEntries))
	attPayloads := make(map[string][]byte, len(attEntries))
	for _, ae := range attEntries {
		att := domainatt.Attachment{Kind: ae.Kind}
		if !att.NeedsDiskFile() {
			continue
		}
		cleanPath, ok := safeBundleZipPath(ae.FilePath)
		zf, exists := files[cleanPath]
		if !ok || !exists {
			res.Warnings = append(res.Warnings, warnText("缺少附件实体文件，已跳过：%s", "missing attachment payload: %s", ae.Name))
			continue
		}
		if usedPayloadPaths[cleanPath] {
			return BundleImportResult{}, apperr.NewValidationKey(msg.M("campaign.bundle.invalid_archive", nil))
		}
		usedPayloadPaths[cleanPath] = true
		raw, err := readZipFileBudget(zf, maxBundleEntryBytes, &remainingBudget)
		if err != nil {
			return BundleImportResult{}, err
		}
		if ae.SHA256 != "" {
			sum := sha256.Sum256(raw)
			if !strings.EqualFold(hex.EncodeToString(sum[:]), ae.SHA256) {
				return BundleImportResult{}, apperr.NewValidationKey(msg.M("campaign.bundle.checksum_mismatch", nil))
			}
		}
		attPayloads[ae.Ref] = raw
	}

	siteAssetPayloads := make(map[string][]byte, len(assetEntries))
	for _, sa := range assetEntries {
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
			return BundleImportResult{}, apperr.NewValidationKey(msg.M("campaign.bundle.invalid_archive", nil))
		}
		usedPayloadPaths[cleanPath] = true
		raw, err := readZipFileBudget(zf, domainsite.MaxAssetBytes, &remainingBudget)
		if err != nil {
			return BundleImportResult{}, err
		}
		if sa.SHA256 != "" {
			sum := sha256.Sum256(raw)
			if !strings.EqualFold(hex.EncodeToString(sum[:]), sa.SHA256) {
				return BundleImportResult{}, apperr.NewValidationKey(msg.M("campaign.bundle.checksum_mismatch", nil))
			}
		}
		siteAssetPayloads[sa.Ref] = raw
	}

	existingSites, _, _ := s.bundleRepo.ListSiteServices(ctx, "", 0, 0)
	freePort := pickFreeSitePort(existingSites)

	// Stage disk files cleanly before DB transaction so everything commits or rolls back together.
	type stagedAttachment struct {
		entry       bundleAttachmentEntry
		storageName string
		contentType string
		size        int64
		sha         string
	}
	stagedAtts := make([]stagedAttachment, 0, len(attEntries))
	for _, ae := range attEntries {
		kind := (domainatt.Attachment{Kind: ae.Kind}).EffectiveKind()
		sa := stagedAttachment{
			entry:       ae,
			contentType: detectImportedContentType(nil, kind, "application/octet-stream"),
			size:        ae.SizeBytes,
			sha:         ae.SHA256,
		}
		if kind == domainatt.KindStatic || kind == domainatt.KindDocxTemplate {
			raw, has := attPayloads[ae.Ref]
			if !has {
				continue
			}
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
			if err := os.WriteFile(dstPath, raw, 0o600); err != nil {
				cleanupFiles()
				return BundleImportResult{}, apperr.NewInternal("write imported attachment", err)
			}
			writtenFiles = append(writtenFiles, dstPath)
			sum := sha256.Sum256(raw)
			sa.storageName, sa.size, sa.sha = storageName, int64(len(raw)), hex.EncodeToString(sum[:])
			sa.contentType = detectImportedContentType(raw, kind, "application/octet-stream")
		}
		stagedAtts = append(stagedAtts, sa)
	}

	type stagedSiteAsset struct {
		entry       bundleSiteAssetEntry
		storageName string
		contentType string
		size        int64
		sha         string
	}
	stagedAssets := make([]stagedSiteAsset, 0, len(assetEntries))
	for _, ae := range assetEntries {
		raw, has := siteAssetPayloads[ae.Ref]
		if !has || s.siteAssetsDir == "" {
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
		if err := os.WriteFile(dstPath, raw, 0o600); err != nil {
			cleanupFiles()
			return BundleImportResult{}, apperr.NewInternal("write imported site asset", err)
		}
		writtenFiles = append(writtenFiles, dstPath)
		sum := sha256.Sum256(raw)
		stagedAssets = append(stagedAssets, stagedSiteAsset{
			entry: ae, storageName: storageName, contentType: detectImportedContentType(raw, "", "application/octet-stream"),
			size: int64(len(raw)), sha: hex.EncodeToString(sum[:]),
		})
	}

	// Execute all DB creations inside one transaction.
	err = s.bundleRepo.RunInTx(ctx, func(tx context.Context) error {
		// 1. Attachments
		attRefToID := make(map[string]string, len(stagedAtts))
		for _, sa := range stagedAtts {
			created, err := s.bundleRepo.CreateAttachment(tx, store.Attachment{
				Name:        cmp.Or(strings.TrimSpace(sa.entry.Name), "attachment"),
				Kind:        (domainatt.Attachment{Kind: sa.entry.Kind}).EffectiveKind(),
				SpecJSON:    sa.entry.SpecJSON,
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
				ID: created.ID, Name: created.Name, Kind: created.EffectiveKind(),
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
			accessPolicy := strings.TrimSpace(bsc.AccessPolicy)
			if accessPolicy != "" && !domainflow.AccessPolicy(accessPolicy).Valid() {
				accessPolicy = string(domainflow.AccessVisitedOrCurrent)
			}
			scCfg := validatedScCfg
			createdSc, err := s.bundleRepo.CreateScenario(tx, store.Scenario{
				Name:           scName,
				Description:    bsc.Description,
				LayoutHTML:     bsc.LayoutHTML,
				ThemeCSS:       bsc.ThemeCSS,
				AccessPolicy:   accessPolicy,
				CompletionPath: bsc.CompletionPath,
				Status:         "active",
				Config:         scCfg,
			})
			if err != nil {
				return fmt.Errorf("create imported scenario: %w", err)
			}
			entryCanon := domainflow.CanonicalPagePath(bsc.EntryPagePath)
			oldToNew := make(map[string]string, len(bsc.Pages))
			pathToNew := make(map[string]string, len(bsc.Pages))
			createdPages := make([]store.ScenarioPage, 0, len(bsc.Pages))
			for i, bp := range bsc.Pages {
				cp := domainflow.CanonicalPagePath(bp.Path)
				np, err := s.bundleRepo.CreateScenarioPage(tx, store.ScenarioPage{
					ScenarioID:     createdSc.ID,
					Path:           cp,
					Title:          bp.Title,
					PageType:       cmp.Or(strings.TrimSpace(bp.PageType), string(domainflow.PageStatic)),
					HTMLContent:    bp.HTMLContent,
					ConfigJSON:     bp.ConfigJSON,
					TrackBehaviors: bp.TrackBehaviors,
					RequireToken:   bp.RequireToken,
					SortOrder:      bp.SortOrder,
					Status:         "active",
				})
				if err != nil {
					return fmt.Errorf("create imported scenario page %s: %w", cp, err)
				}
				createdPages = append(createdPages, np)
				pathToNew[cp] = np.ID
				if bp.OldID != "" {
					oldToNew[bp.OldID] = np.ID
				}
				if (entryCanon != "" && cp == entryCanon) || (entryCanon == "" && i == 0) {
					createdSc.EntryPageID = np.ID
				}
			}
			if createdSc.EntryPageID == "" && len(createdPages) > 0 {
				createdSc.EntryPageID = createdPages[0].ID
			}
			if len(bsc.CanvasLayout) > 0 {
				layout := make(map[string]domainflow.CanvasNodePos, len(bsc.CanvasLayout))
				for rawPath, pos := range bsc.CanvasLayout {
					if nid, ok := pathToNew[domainflow.CanonicalPagePath(rawPath)]; ok {
						layout[nid] = pos
					}
				}
				createdSc.Config.CanvasLayout = layout
			}
			createdTransitions := make([]store.ScenarioTransition, 0)
			for i, bp := range bsc.Pages {
				for _, tr := range bp.Transitions {
					actionCfg := domainflow.RemapTransitionPageIDs(tr.ActionType, tr.ActionConfig, oldToNew, pathToNew)
					nt, err := s.bundleRepo.CreateScenarioTransition(tx, store.ScenarioTransition{
						ScenarioID:     createdSc.ID,
						FromPageID:     createdPages[i].ID,
						TriggerType:    tr.TriggerType,
						TriggerConfig:  tr.TriggerConfig,
						ConditionsJSON: tr.ConditionsJSON,
						Priority:       tr.Priority,
						ActionType:     tr.ActionType,
						ActionConfig:   actionCfg,
						Status:         "active",
					})
					if err != nil {
						return fmt.Errorf("create imported scenario transition: %w", err)
					}
					createdTransitions = append(createdTransitions, nt)
				}
			}
			// Auto-publish snapshot so imported scenario is immediately runnable.
			nowStr := time.Now().UTC().Format(time.RFC3339)
			createdSc.Config.PublishMode = domainflow.PublishModeSnapshot
			createdSc.Config.PublishedVersion = 1
			createdSc.Config.PublishedAt = nowStr
			createdSc.Config.DraftDirty = false
			if createdSc, err = s.bundleRepo.UpdateScenario(tx, createdSc); err != nil {
				return fmt.Errorf("finalize imported scenario: %w", err)
			}
			snap := domainflow.ScenarioPublishedSnapshot{
				Version: 1, PublishedAt: nowStr, Scenario: createdSc,
				Pages: createdPages, Transitions: createdTransitions,
			}
			if err := s.bundleRepo.SaveScenarioPublishedSnapshot(tx, createdSc.ID, snap); err != nil {
				return fmt.Errorf("publish imported scenario snapshot: %w", err)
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
				trackBehaviors string
				siteCfg        domainsite.Config
				faviconName    string
			)
			if siteBP != nil {
				trackBehaviors = siteBP.TrackBehaviors
				siteCfg = validatedSiteCfg
				faviconName = strings.TrimSpace(siteBP.FaviconAssetName)
			}
			var scenarioID string
			if res.CreatedScenario != nil {
				scenarioID = res.CreatedScenario.ID
			}
			createdSite, err := s.bundleRepo.CreateSiteService(tx, store.SiteService{
				Name:           siteName,
				BindAddr:       "127.0.0.1",
				Port:           freePort,
				ServingMode:    string(domainsite.ServingModePort),
				Scheme:         string(domainsite.SchemeHTTP),
				ScenarioID:     scenarioID,
				TrackBehaviors: trackBehaviors,
				Status:         string(domainsite.ServiceStatusStopped),
				Config:         siteCfg,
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

		// 5. Optional Draft Campaign (0 targets, no SMTP credentials, redact_passwords = 0 per default policy)
		if opts.CreateCampaign {
			campName := applyBundlePrefix(prefix, res.BundleName)
			var tplID, siteID string
			if res.CreatedTemplate != nil {
				tplID = res.CreatedTemplate.ID
			}
			if res.CreatedSite != nil {
				siteID = res.CreatedSite.ID
			}
			createdCamp, err := s.bundleRepo.CreateCampaign(tx, store.Campaign{
				Name:                campName,
				Notes:               manifest.Notes,
				Status:              string(store.StatusDraft),
				EmailTemplateID:     tplID,
				SiteServiceID:       siteID,
				TrackPixel:          1,
				RedactPasswords:     0,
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
