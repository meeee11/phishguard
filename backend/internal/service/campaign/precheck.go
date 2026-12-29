package campaign

import (
	"context"
	"fmt"
	"net/netip"
	"net/url"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"phishguard/internal/api/shared"
	"phishguard/internal/attachmentfile"
	domaincampaign "phishguard/internal/domain/campaign"
	domainsite "phishguard/internal/domain/site"
	domainsmtp "phishguard/internal/domain/smtp"
	"phishguard/internal/domain/template"
	"phishguard/internal/payload/build"
	"phishguard/internal/service/mailer"
	"phishguard/internal/store"
	"phishguard/internal/util"
	"phishguard/pkg/contract"
	"phishguard/pkg/i18n"
	"phishguard/pkg/msg"
	"phishguard/pkg/qrcode"
	"phishguard/pkg/safeweb"
)

type PrecheckItem struct {
	Key      string `json:"key"`
	Label    string `json:"label"`
	Status   string `json:"status"`
	Message  string `json:"message"`
	Blocking bool   `json:"blocking"`
	Owner    string `json:"owner,omitempty"`
}

const (
	PrecheckOwnerSMTP            = "smtp"
	PrecheckOwnerTemplates       = "templates"
	PrecheckOwnerSites           = "sites"
	PrecheckOwnerTargets         = "targets"
	PrecheckOwnerSchedule        = "schedule"
	exeAttachmentPrecheckTimeout = 30 * time.Second
	mxLookupTimeout              = 3 * time.Second
	mxLookupBudget               = 12 * time.Second
)

var (
	lookupMXHosts  = mailer.LookupMXHosts
	precheckOwners = map[string]string{
		"smtp": PrecheckOwnerSMTP, "smtp_direct_mx": PrecheckOwnerSMTP, "smtp_health": PrecheckOwnerSMTP,
		"email_template": PrecheckOwnerTemplates, "attachments": PrecheckOwnerTemplates, "code_attachment": PrecheckOwnerTemplates, "site_prefix_mismatch": PrecheckOwnerTemplates,
		"entry_link": PrecheckOwnerSites,
		"site":       PrecheckOwnerSites, "site_url": PrecheckOwnerSites, "site_url_reachability": PrecheckOwnerSites,
		"site_access_window": PrecheckOwnerSites, "site_geoip": PrecheckOwnerSites, "scenario": PrecheckOwnerSites,
		"qr_reachability": PrecheckOwnerSites, "qr_payload": PrecheckOwnerSites, "tracking": PrecheckOwnerSites,
		"targets": PrecheckOwnerTargets, "schedule": PrecheckOwnerSchedule,
	}
)

type PrecheckResult struct {
	Error            string         `json:"error,omitempty"`
	Ready            bool           `json:"ready"`
	Blockers         int            `json:"blockers"`
	Warnings         int            `json:"warnings"`
	Items            []PrecheckItem `json:"items"`
	NoPendingTargets bool           `json:"-"`
}

func (r *PrecheckResult) AddItem(key, label, status, message string, blocking bool) {
	if blocking && status == "failed" {
		r.Ready = false
		r.Blockers++
	}
	if status == "warning" {
		r.Warnings++
	}
	owner := precheckOwners[key]
	if owner == "" && strings.HasPrefix(key, "smtp_pool_member_") {
		owner = PrecheckOwnerSMTP
	}
	r.Items = append(r.Items, PrecheckItem{Key: key, Label: label, Status: status, Message: message, Blocking: blocking, Owner: owner})
}

func (r *PrecheckResult) RefreshError(ctx context.Context) {
	if r.Ready {
		r.Error = ""
		return
	}
	var blockers []string
	for _, item := range r.Items {
		if item.Blocking && item.Status == "failed" {
			blockers = append(blockers, item.Label)
		}
	}
	r.Error = i18n.RenderCtx(ctx, msg.M(contract.PrecheckErrorSummary, msg.Params{"reasons": strings.Join(blockers, i18n.T(ctx, "precheck.error.sep"))}))
}

type precheckLoaded struct {
	campaign   store.Campaign
	tmpl       store.EmailTemplate
	tmplLoaded bool
	site       store.SiteService
	siteLoaded bool
	pool       store.SmtpPool
	poolLoaded bool
	accounts   map[string]store.SMTPAccount
}

type dmCheck struct {
	key string
	acc store.SMTPAccount
}

func buildPrecheckCore(ctx context.Context, st PrecheckStore, runner SiteStatusChecker, campaignID string) (PrecheckResult, precheckLoaded, error) {
	campaign, err := st.GetCampaign(ctx, campaignID)
	if err != nil {
		return PrecheckResult{}, precheckLoaded{}, err
	}
	loaded := precheckLoaded{campaign: campaign, accounts: map[string]store.SMTPAccount{}}
	t := func(k string) string { return i18n.T(ctx, k) }
	tf := func(k msg.Key, p msg.Params) string { return i18n.RenderCtx(ctx, msg.M(k, p)) }
	result := PrecheckResult{Ready: true}
	add := result.AddItem
	addK := func(key, status, message string, blocking bool) {
		add(key, t("precheck.label."+key), status, message, blocking)
	}

	if campaign.Status == string(store.StatusCompleted) || campaign.Status == string(store.StatusCancelled) {
		addK("status", "failed", t("precheck.status.ended_failed"), true)
	} else {
		addK("status", "passed", t("precheck.status.passed"), false)
	}

	checkOneSMTP := func(key, label string, acc store.SMTPAccount, missing, poolMember bool) bool {
		switch {
		case missing:
			add(key, label, "failed", t("precheck.smtp.missing_account"), !poolMember)
			return false
		case acc.Status != "active":
			if poolMember {
				add(key, label, "warning", t("precheck.smtp.inactive"), false)
			} else {
				add(key, label, "failed", t("precheck.smtp.inactive"), true)
			}
			return false
		case strings.TrimSpace(acc.FromAddress) == "":
			add(key, label, "failed", t("precheck.smtp.incomplete"), true)
			return false
		case acc.DKIMEnabled && (!mailer.ValidDKIMDomain(acc.DKIMDomain) || !mailer.ValidDKIMSelector(acc.DKIMSelector) || strings.TrimSpace(acc.DKIMPrivateKeyEnc) == ""):
			add(key, label, "failed", "DKIM 配置不完整或无效（请检查域名、选择器与私钥）", true)
			return false
		case acc.Mode == "direct_mx":
			add(key, label, "passed", tf(contract.PrecheckSMTPDirectMX, msg.Params{"from": acc.FromAddress, "ehlo": acc.EHLOName}), false)
			return true
		case acc.Host == "" || acc.Port <= 0:
			add(key, label, "failed", t("precheck.smtp.incomplete"), true)
			return false
		case acc.Username != "" && acc.PasswordEncrypted != "" && acc.TLSMode != "tls" && acc.TLSMode != "starttls":
			add(key, label, "failed", tf(contract.PrecheckSMTPTLSRequired, msg.Params{"mode": acc.TLSMode}), true)
			return false
		default:
			add(key, label, "passed", fmt.Sprintf("%s:%d / %s", acc.Host, acc.Port, acc.FromAddress), false)
			return true
		}
	}

	var directMX []dmCheck
	if campaign.SMTPPoolID != "" {
		pool, perr := st.GetSmtpPool(ctx, campaign.SMTPPoolID)
		switch {
		case perr != nil:
			addK("smtp", "failed", t("precheck.smtp_pool.missing"), true)
		case len(pool.Members) == 0:
			addK("smtp", "failed", t("precheck.smtp_pool.empty"), true)
		default:
			loaded.pool, loaded.poolLoaded = pool, true
			activeValid := 0
			for i, m := range pool.Members {
				acc, aerr := st.GetSMTPAccount(ctx, m.SMTPAccountID)
				if aerr == nil {
					loaded.accounts[acc.ID] = acc
				}
				name := acc.Name
				if aerr != nil {
					name = m.AccountName
				}
				if checkOneSMTP(fmt.Sprintf("smtp_pool_member_%d", i+1), fmt.Sprintf("%s · %s", t("precheck.label.smtp_pool"), name), acc, aerr != nil, true) {
					activeValid++
				}
				if aerr == nil && acc.Status == "active" && acc.Mode == "direct_mx" {
					directMX = append(directMX, dmCheck{fmt.Sprintf("smtp_pool_member_%d_direct_mx", i+1), acc})
				}
			}
			if activeValid == 0 {
				addK("smtp", "failed", t("precheck.smtp.inactive"), true)
			}
		}
	} else if campaign.SMTPAccountID == "" {
		addK("smtp", "failed", t("precheck.smtp.missing"), true)
	} else {
		acc, aerr := st.GetSMTPAccount(ctx, campaign.SMTPAccountID)
		if aerr == nil {
			loaded.accounts[acc.ID] = acc
		}
		checkOneSMTP("smtp", t("precheck.label.smtp"), acc, aerr != nil, false)
		if aerr == nil && acc.Mode == "direct_mx" {
			directMX = append(directMX, dmCheck{"smtp_direct_mx", acc})
		}
	}
	if len(campaign.SenderRoutes) > 0 {
		checkedRouteAccts := make(map[string]bool, len(campaign.SenderRoutes))
		for i, rt := range campaign.SenderRoutes {
			if rt.SMTPAccountID == "" || checkedRouteAccts[rt.SMTPAccountID] {
				continue
			}
			checkedRouteAccts[rt.SMTPAccountID] = true
			if _, already := loaded.accounts[rt.SMTPAccountID]; already {
				continue
			}
			acc, aerr := st.GetSMTPAccount(ctx, rt.SMTPAccountID)
			if aerr == nil {
				loaded.accounts[acc.ID] = acc
			}
			name := rt.SMTPAccountName
			if aerr == nil && acc.Name != "" {
				name = acc.Name
			}
			checkOneSMTP(fmt.Sprintf("smtp_route_%d", i+1), fmt.Sprintf("%s · %s", t("precheck.label.smtp"), name), acc, aerr != nil, false)
			if aerr == nil && acc.Status == "active" && acc.Mode == "direct_mx" {
				directMX = append(directMX, dmCheck{fmt.Sprintf("smtp_route_%d_direct_mx", i+1), acc})
			}
		}
	}
	if len(directMX) > 0 {
		if domains, derr := st.ListTargetDomains(ctx, campaign.ID); derr == nil && len(domains) > 0 {
			mxCache := prefetchDirectMXHosts(ctx, directMX, domains)
			for _, dm := range directMX {
				precheckDirectMXCached(ctx, dm.key, dm.acc, domains, mxCache, add)
			}
		}
	}

	var tmpl store.EmailTemplate
	tmplLoaded := false
	if campaign.EmailTemplateID != "" {
		if fetched, err := st.GetEmailTemplate(ctx, campaign.EmailTemplateID); err == nil {
			tmpl, tmplLoaded = fetched, true
			loaded.tmpl, loaded.tmplLoaded = fetched, true
		}
	}
	unknown := template.UnknownPlaceholders(tmpl.LinkLabels, []string{tmpl.Subject, tmpl.HTMLBody, tmpl.TextBody})
	switch {
	case campaign.EmailTemplateID == "":
		addK("email_template", "failed", t("precheck.template.missing"), true)
	case !tmplLoaded:
		addK("email_template", "failed", t("precheck.template.missing_template"), true)
	case strings.TrimSpace(tmpl.Subject) == "" || (strings.TrimSpace(tmpl.HTMLBody) == "" && strings.TrimSpace(tmpl.TextBody) == ""):
		addK("email_template", "failed", t("precheck.template.empty"), true)
	case len(unknown) > 0:
		addK("email_template", "failed", tf("precheck.template.unknown_vars", msg.Params{"vars": strings.Join(unknown, ", ")}), true)
	case tmpl.Status != "active":
		addK("email_template", "warning", t("precheck.template.inactive"), false)
	default:
		addK("email_template", "passed", tmpl.Name, false)
	}

	activeTargets, err := st.CountActiveTargets(ctx, campaign.ID)
	if err != nil {
		return PrecheckResult{}, loaded, err
	}
	pendingTargets, err := st.CountPendingTargets(ctx, campaign.ID)
	if err != nil {
		return PrecheckResult{}, loaded, err
	}
	if activeTargets == 0 {
		addK("targets", "failed", t("precheck.targets.none"), true)
	} else if pendingTargets == 0 {
		addK("targets", "failed", t("precheck.targets.no_pending"), true)
		result.NoPendingTargets = true
	} else {
		addK("targets", "passed", tf(contract.PrecheckTargetsPassed, msg.Params{"active": activeTargets, "pending": pendingTargets}), false)
	}

	if campaign.SiteServiceID == "" {
		addK("site", "failed", t("precheck.site.missing"), true)
	} else if site, err := st.GetSiteService(ctx, campaign.SiteServiceID); err != nil {
		addK("site", "failed", t("precheck.site.missing_site"), true)
	} else {
		loaded.site, loaded.siteLoaded = site, true
		if runner == nil || !runner.IsRunning(site.ID) {
			addK("site", "failed", t("precheck.site.not_running"), true)
		} else {
			if strings.TrimSpace(site.PublicURL) == "" {
				if trackingBaseURL(site) == "" {
					addK("site_url", "failed", t("precheck.site_url.wildcard"), true)
				} else {
					addK("site_url", "warning", t("precheck.site_url.fallback"), false)
				}
			}
			prefixes, hasQR := site.Config.EffectivePrefixes(), tmplLoaded && strings.Contains(tmpl.HTMLBody, "{{.QRCode")
			if host := trackingHostOf(site); host != "" && !hostLooksPublic(host) {
				if hasQR {
					addK("qr_reachability", "warning", tf(contract.PrecheckQRPrivateHost, msg.Params{"host": host}), false)
				} else {
					add("site_url_reachability", t("precheck.label.site_url"), "warning", tf(contract.PrecheckSitePrivateHost, msg.Params{"host": host}), false)
				}
			}
			if hasQR {
				if base := trackingBaseURL(site); base != "" && qrPayloadBytes(base, prefixes) > qrcode.MaxPayloadBytes(qrcode.LevelM) {
					addK("qr_payload", "failed", tf(contract.PrecheckQRPayloadTooLong, msg.Params{"length": len(base)}), true)
				}
			}
			if tmplLoaded && prefixes.Click != domainsite.DefaultPrefixClick && templateContainsAny(tmpl, "/r/{{.ClickToken") {
				params := msg.Params{"prefix": "/" + prefixes.Click + "/", "legacy": "/r/{{.ClickToken}}", "click_url": "{{.ClickURL}}"}
				if !templateContainsAny(tmpl, "{{.ClickURL") {
					add("site_prefix_mismatch", t("precheck.label.site_prefix"), "failed", tf("precheck.site_prefix.legacy_template_blocking", params), true)
				} else {
					add("site_prefix_mismatch", t("precheck.label.site_prefix"), "warning", tf("precheck.site_prefix.legacy_template_warning", params), false)
				}
			}
			if tmplLoaded {
				texts := []string{tmpl.Subject, tmpl.HTMLBody, tmpl.TextBody}
				refFormats := template.ReferencedClickURLFormats(texts)
				if site.Config.EntryLink.Enabled {
					if len(refFormats) > 0 {
						missing := make([]string, 0, len(refFormats))
						for _, name := range refFormats {
							tpl, ok := site.Config.EntryLink.Formats[name]
							if !ok || strings.TrimSpace(tpl) == "" || domainsite.ValidateEntryLinkFormat(tpl) != nil {
								missing = append(missing, name)
							}
						}
						if len(missing) > 0 {
							add("entry_link", t("precheck.label.entry_link"), "failed", tf("precheck.entry_link.format_missing", msg.Params{"formats": strings.Join(missing, ", ")}), true)
						}
					}
					if strings.TrimSpace(site.Config.EntryLink.Formats["default"]) == "" && templateContainsAny(tmpl, "{{.ClickURL}}", "{{.ClickURL_") {
						add("entry_link", t("precheck.label.entry_link"), "warning", tf("precheck.entry_link.default_missing", msg.Params{"prefix": "/" + prefixes.Click + "/"}), false)
					}
					if templateContainsAny(tmpl, "/r/{{.ClickToken") {
						add("entry_link", t("precheck.label.entry_link"), "warning", t("precheck.entry_link.legacy_template"), false)
					}
				} else if len(refFormats) > 0 {
					add("entry_link", t("precheck.label.entry_link"), "failed", tf("precheck.entry_link.disabled_but_referenced", msg.Params{"formats": strings.Join(refFormats, ", ")}), true)
				}
			}
			if until := site.Config.AccessPolicy.ActiveUntil; until > 0 && util.Now().UnixMilli() > until {
				addK("site_access_window", "warning", tf("precheck.site_access.window_expired", msg.Params{"until": time.UnixMilli(until).UTC().Format("2006-01-02 15:04:05 UTC")}), false)
			}
			if site.ScenarioID == "" {
				if tmplLoaded && templateContainsAny(tmpl, "{{.ClickToken", "{{.ClickURL", "{{.QRCode") {
					addK("scenario", "failed", t("precheck.scenario.unlinked_blocking"), true)
				} else {
					addK("scenario", "warning", t("precheck.scenario.unlinked"), false)
				}
			}
			addK("site", "passed", tf(contract.PrecheckSitePassed, msg.Params{"host": defaultString(site.BindAddr, "127.0.0.1"), "port": site.Port}), false)
		}
	}

	if campaign.TrackPixel == 0 {
		addK("tracking", "warning", t("precheck.tracking.off"), false)
	} else {
		addK("tracking", "passed", t("precheck.tracking.on"), false)
	}
	switch {
	case campaign.ScheduledAt.Valid() && campaign.ScheduledAt.Time.Before(time.Now().Add(-time.Minute)):
		addK("schedule", "warning", t("precheck.schedule.past"), false)
	case campaign.ScheduledAt.Valid():
		addK("schedule", "passed", t("precheck.schedule.scheduled"), false)
	case campaign.BatchSchedule != "":
		if _, err := domaincampaign.ParseBatchSchedule(campaign.BatchSchedule); err != nil {
			addK("schedule", "failed", t("precheck.schedule.invalid_batch"), true)
		} else {
			addK("schedule", "passed", t("precheck.schedule.batch_set"), false)
		}
	default:
		addK("schedule", "passed", t("precheck.schedule.immediate"), false)
	}

	result.RefreshError(ctx)
	return result, loaded, nil
}

func (s *Service) extendDeliveryPrecheck(ctx context.Context, loaded precheckLoaded, result *PrecheckResult) {
	if s == nil || s.store == nil || result == nil {
		return
	}
	t := func(k string) string { return i18n.T(ctx, k) }
	tf := func(k msg.Key, p msg.Params) string { return i18n.RenderCtx(ctx, msg.M(k, p)) }
	campaign := loaded.campaign
	if s.geoIP != nil && loaded.siteLoaded {
		geoSt := s.geoIP.Status()
		if ap := loaded.site.Config.AccessPolicy; (len(ap.AllowRegions) > 0 || len(ap.DenyRegions) > 0) && !geoSt.Installed && len(geoSt.IntranetZones) == 0 {
			result.AddItem("site_geoip", t("precheck.label.site_geoip"), "warning", t("precheck.site_geoip.db_missing"), false)
		}
	}
	s.precheckSenderSecretsAndHealth(loaded, result, t)
	if !loaded.tmplLoaded {
		return
	}
	tmpl := loaded.tmpl
	// Verify referenced {{.ClickURL:<format>}} against resolved runtime entryFormats (e.g. {entry} requires a scenario entry page).
	if loaded.siteLoaded && loaded.site.Config.EntryLink.Enabled {
		if refFormats := template.ReferencedClickURLFormats([]string{tmpl.Subject, tmpl.HTMLBody, tmpl.TextBody}); len(refFormats) > 0 {
			resolved := s.trackingTargetWithEntry(ctx, loaded.site)
			var unresolvable []string
			for _, name := range refFormats {
				if _, defined := loaded.site.Config.EntryLink.Formats[name]; defined {
					if _, usable := resolved.entryFormats[name]; !usable {
						unresolvable = append(unresolvable, name)
					}
				}
			}
			if len(unresolvable) > 0 {
				result.AddItem("entry_link", t("precheck.label.entry_link"), "failed",
					fmt.Sprintf("入口链接格式 %s 依赖场景入口页，但关联场景暂无可用入口页", strings.Join(unresolvable, ", ")), true)
			}
		}
	}
	if len(tmpl.AttachmentIDs) > 0 {
		s.precheckTemplateAttachments(ctx, tmpl, result, t, tf)
	}
	if strings.TrimSpace(campaign.BuildRecipeID) != "" {
		lbl := t("precheck.label.code_attachment")
		if s.payloadBuildSvc == nil {
			result.AddItem("code_attachment", lbl, "failed", t("precheck.exe.no_service"), true)
		} else {
			checkCtx, cancel := context.WithTimeout(ctx, exeAttachmentPrecheckTimeout)
			rb, rerr := s.payloadBuildSvc.ResolveBuild(checkCtx, build.BuildRequest{
				RecipeID: campaign.BuildRecipeID, CampaignID: campaign.ID, TargetID: "precheck", TargetLabel: "precheck@example.invalid",
			})
			if rerr == nil {
				rerr = s.payloadBuildSvc.CheckResolved(checkCtx, rb)
			}
			cancel()
			if rerr != nil {
				result.AddItem("code_attachment", lbl, "failed", tf(contract.PrecheckExeFailed, msg.Params{"reason": rerr}), true)
			} else {
				result.AddItem("code_attachment", lbl, "passed", t("precheck.exe.passed"), false)
			}
		}
	}
}

func (s *Service) precheckTemplateAttachments(ctx context.Context, tmpl store.EmailTemplate, result *PrecheckResult, t func(string) string, tf func(msg.Key, msg.Params) string) {
	lbl := t("precheck.label.attachments")
	fail := func(key msg.Key, name string) {
		result.AddItem("attachments", lbl, "failed", tf(key, msg.Params{"name": name}), true)
	}
	for _, id := range tmpl.AttachmentIDs {
		att, err := s.store.GetAttachment(ctx, id)
		if err != nil {
			fail(contract.PrecheckAttachmentMissing, id)
			return
		}
		if strings.TrimSpace(s.attachmentDir) == "" {
			result.AddItem("attachments", lbl, "failed", t("precheck.attachments.no_dir"), true)
			return
		}
		path, err := attachmentfile.StoragePath(s.attachmentDir, att.StorageName)
		if err != nil {
			fail(contract.PrecheckAttachmentInvalidPath, att.Name)
			return
		}
		if info, err := os.Stat(path); err != nil {
			fail(contract.PrecheckAttachmentUnreadable, att.Name)
			return
		} else if info.IsDir() {
			fail(contract.PrecheckAttachmentIsDir, att.Name)
			return
		}
	}
	result.AddItem("attachments", lbl, "passed", tf(contract.PrecheckAttachmentsPassed, msg.Params{"count": len(tmpl.AttachmentIDs)}), false)
}

func (s *Service) precheckSenderSecretsAndHealth(loaded precheckLoaded, result *PrecheckResult, t func(string) string) {
	campaign := loaded.campaign
	checkAccountSecrets := func(key, label string, acc store.SMTPAccount) {
		if acc.Status != "active" {
			return
		}
		if acc.Mode != domainsmtp.ModeDirectMX && acc.PasswordEncrypted != "" {
			if _, err := s.decrypt(acc.PasswordEncrypted, shared.LabelSMTPPassword); err != nil {
				result.AddItem(key, label, "failed", "SMTP 密码解密失败（主密钥可能已变更）", true)
			}
		}
		if acc.DKIMEnabled && acc.DKIMPrivateKeyEnc != "" {
			pemStr, err := s.decrypt(acc.DKIMPrivateKeyEnc, shared.LabelSMTPDKIMKey)
			if err != nil {
				result.AddItem(key, label, "failed", "DKIM 私钥解密失败", true)
			} else if _, _, perr := mailer.ParseDKIMPrivateKey(pemStr); perr != nil {
				result.AddItem(key, label, "failed", "DKIM 私钥格式无效："+perr.Error(), true)
			}
		}
	}
	now := util.Now()
	if loaded.poolLoaded && len(loaded.pool.Members) > 0 {
		healthyCount := 0
		activeCount := 0
		for i, m := range loaded.pool.Members {
			acc, ok := loaded.accounts[m.SMTPAccountID]
			if !ok || acc.Status != "active" {
				continue
			}
			activeCount++
			checkAccountSecrets(fmt.Sprintf("smtp_pool_member_%d", i+1), fmt.Sprintf("%s · %s", t("precheck.label.smtp_pool"), acc.Name), acc)
			if s.senderHealth == nil {
				healthyCount++
			} else if ok, _ := s.senderHealth.Available(domainsmtp.PoolMember{SMTPAccountID: acc.ID, DailyCap: acc.DailyCap, HourlyCap: acc.HourlyCap}, now); ok {
				healthyCount++
			}
		}
		if activeCount > 0 && healthyCount == 0 {
			result.AddItem("smtp_health", t("precheck.label.smtp_pool"), "failed", "发件池内所有活跃账号当前均已熔断或达到发送上限，无法开始发信", true)
		}
	} else if campaign.SMTPAccountID != "" {
		acc, ok := loaded.accounts[campaign.SMTPAccountID]
		if ok && acc.Status == "active" {
			checkAccountSecrets("smtp", t("precheck.label.smtp"), acc)
			if s.senderHealth != nil {
				dcap := acc.DailyCap
				if ok, _ := s.senderHealth.Available(domainsmtp.PoolMember{SMTPAccountID: acc.ID, DailyCap: dcap, HourlyCap: acc.HourlyCap}, now); !ok {
					result.AddItem("smtp_health", t("precheck.label.smtp"), "failed", fmt.Sprintf("发件邮箱 %s 当前已熔断或达到发送上限", acc.Name), true)
				}
			}
		}
	}
	if len(campaign.SenderRoutes) > 0 {
		seen := make(map[string]bool, len(campaign.SenderRoutes))
		for i, rt := range campaign.SenderRoutes {
			if rt.SMTPAccountID == "" || seen[rt.SMTPAccountID] || rt.SMTPAccountID == campaign.SMTPAccountID {
				continue
			}
			seen[rt.SMTPAccountID] = true
			acc, ok := loaded.accounts[rt.SMTPAccountID]
			if !ok || acc.Status != "active" {
				continue
			}
			checkAccountSecrets(fmt.Sprintf("smtp_route_%d", i+1), fmt.Sprintf("%s · %s", t("precheck.label.smtp"), acc.Name), acc)
			if s.senderHealth != nil {
				if ok, _ := s.senderHealth.Available(domainsmtp.PoolMember{SMTPAccountID: acc.ID, DailyCap: acc.DailyCap, HourlyCap: acc.HourlyCap}, now); !ok {
					result.AddItem(fmt.Sprintf("smtp_route_health_%d", i+1), fmt.Sprintf("%s · %s", t("precheck.label.smtp"), acc.Name), "warning", fmt.Sprintf("部门路由邮箱 %s 当前已熔断或达到发送上限，对应部门收件人将暂留待发", acc.Name), false)
				}
			}
		}
	}
}

func prefetchDirectMXHosts(ctx context.Context, directMX []dmCheck, domains []string) map[string][]string {
	todo := make([]string, 0, min(len(domains)+len(directMX), 32))
	seen := make(map[string]bool, 32)
	addDom := func(d string) {
		d = strings.ToLower(strings.TrimSpace(d))
		if d != "" && !seen[d] {
			seen[d] = true
			todo = append(todo, d)
		}
	}
	for _, dm := range directMX {
		addDom(mailer.AddressDomain(dm.acc.FromAddress))
	}
	recipientCount := 0
	for _, d := range domains {
		d = strings.ToLower(strings.TrimSpace(d))
		if d == "" || seen[d] {
			continue
		}
		if recipientCount >= 25 {
			break
		}
		seen[d] = true
		todo = append(todo, d)
		recipientCount++
	}
	if len(todo) == 0 {
		return nil
	}
	budgetCtx, cancel := context.WithTimeout(ctx, mxLookupBudget)
	defer cancel()
	out := make(map[string][]string, len(todo))
	var mu sync.Mutex
	sem := make(chan struct{}, 6)
	var wg sync.WaitGroup
	for _, dom := range todo {
		if budgetCtx.Err() != nil {
			break
		}
		wg.Add(1)
		sem <- struct{}{}
		go func(d string) {
			defer wg.Done()
			defer func() { <-sem }()
			lctx, lcancel := context.WithTimeout(budgetCtx, mxLookupTimeout)
			hosts, err := lookupMXHosts(lctx, d)
			lcancel()
			if err == nil && len(hosts) > 0 {
				mu.Lock()
				out[d] = hosts
				mu.Unlock()
			}
		}(dom)
	}
	wg.Wait()
	return out
}

func precheckDirectMXCached(ctx context.Context, key string, account store.SMTPAccount, domains []string, mxCache map[string][]string, add func(string, string, string, string, bool)) {
	fromDomain := strings.ToLower(strings.TrimSpace(mailer.AddressDomain(account.FromAddress)))
	if fromDomain == "" || len(domains) == 0 {
		return
	}
	fromHosts := mxCache[fromDomain]
	if len(fromHosts) == 0 {
		return
	}
	fromSet := make(map[string]bool, len(fromHosts))
	for _, h := range fromHosts {
		fromSet[h] = true
	}
	var shared []string
	seen := map[string]bool{}
	for _, d := range domains {
		d = strings.ToLower(strings.TrimSpace(d))
		if d == "" || seen[d] {
			continue
		}
		if seen[d] = true; len(seen) > 25 {
			break
		}
		if d == fromDomain {
			shared = append(shared, d)
			continue
		}
		for _, h := range mxCache[d] {
			if fromSet[h] {
				shared = append(shared, d)
				break
			}
		}
	}
	if len(shared) > 0 {
		sort.Strings(shared)
		add(key, i18n.T(ctx, "precheck.label.direct_mx"), "warning",
			i18n.RenderCtx(ctx, msg.M(contract.PrecheckDirectMXSharedProvider, msg.Params{"from_domain": account.FromAddress, "domains": strings.Join(shared, "、")})), false)
	}
}

// checkIntervalBatchReady performs a fast delivery-readiness check for subsequent
// JobInterval waves of an already-running campaign, skipping redundant 30s EXE test
// compilations and 12s MX DNS lookups while still catching stopped sites or exhausted senders.
func (s *Service) checkIntervalBatchReady(ctx context.Context, campaign store.Campaign) (string, bool) {
	t := func(k string) string { return i18n.T(ctx, k) }
	if campaign.SiteServiceID == "" {
		return t("precheck.site.missing"), false
	}
	if s.siteRunner == nil || !s.siteRunner.IsRunning(campaign.SiteServiceID) {
		return t("precheck.site.not_running"), false
	}
	if campaign.EmailTemplateID == "" {
		return t("precheck.template.missing"), false
	}
	now := util.Now()
	checkAccountAvailable := func(acc store.SMTPAccount, capOverrideDaily, capOverrideHourly int) bool {
		if s.senderHealth == nil {
			return true
		}
		dailyCap := acc.DailyCap
		if capOverrideDaily > 0 && (dailyCap == 0 || capOverrideDaily < dailyCap) {
			dailyCap = capOverrideDaily
		}
		hourlyCap := acc.HourlyCap
		if capOverrideHourly > 0 && (hourlyCap == 0 || capOverrideHourly < hourlyCap) {
			hourlyCap = capOverrideHourly
		}
		ok, _ := s.senderHealth.Available(domainsmtp.PoolMember{SMTPAccountID: acc.ID, DailyCap: dailyCap, HourlyCap: hourlyCap}, now)
		return ok
	}
	hasHealthyRoute := func(seen map[string]bool) bool {
		for _, rt := range campaign.SenderRoutes {
			if rt.SMTPAccountID == "" || seen[rt.SMTPAccountID] {
				continue
			}
			seen[rt.SMTPAccountID] = true
			acc, aerr := s.store.GetSMTPAccount(ctx, rt.SMTPAccountID)
			if aerr == nil && acc.Status == "active" && checkAccountAvailable(acc, 0, 0) {
				return true
			}
		}
		return false
	}
	if campaign.SMTPPoolID != "" {
		pool, err := s.store.GetSmtpPool(ctx, campaign.SMTPPoolID)
		if err != nil {
			return t("precheck.smtp_pool.missing"), false
		}
		if len(pool.Members) == 0 {
			return t("precheck.smtp_pool.empty"), false
		}
		activeCount, healthyCount := 0, 0
		seen := make(map[string]bool, len(pool.Members))
		for _, m := range pool.Members {
			seen[m.SMTPAccountID] = true
			acc, aerr := s.store.GetSMTPAccount(ctx, m.SMTPAccountID)
			if aerr != nil || acc.Status != "active" {
				continue
			}
			activeCount++
			if checkAccountAvailable(acc, m.DailyCap, m.HourlyCap) {
				healthyCount++
			}
		}
		if healthyCount > 0 || hasHealthyRoute(seen) {
			return "", true
		}
		if activeCount == 0 {
			return t("precheck.smtp.inactive"), false
		}
		return "发件池内所有活跃账号当前均已熔断或达到发送上限，无法继续发信", false
	}
	if campaign.SMTPAccountID == "" {
		if hasHealthyRoute(map[string]bool{}) {
			return "", true
		}
		return t("precheck.smtp.missing"), false
	}
	acc, err := s.store.GetSMTPAccount(ctx, campaign.SMTPAccountID)
	if err != nil {
		return t("precheck.smtp.missing_account"), false
	}
	if acc.Status != "active" {
		if hasHealthyRoute(map[string]bool{acc.ID: true}) {
			return "", true
		}
		return t("precheck.smtp.inactive"), false
	}
	if !checkAccountAvailable(acc, 0, 0) {
		if hasHealthyRoute(map[string]bool{acc.ID: true}) {
			return "", true
		}
		return fmt.Sprintf("发件邮箱 %s 当前已熔断或达到发送上限", acc.Name), false
	}
	return "", true
}

func templateContainsAny(tmpl store.EmailTemplate, needles ...string) bool {
	for _, n := range needles {
		if strings.Contains(tmpl.Subject, n) || strings.Contains(tmpl.HTMLBody, n) || strings.Contains(tmpl.TextBody, n) {
			return true
		}
	}
	return false
}

func defaultString(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}

func trackingHostOf(site store.SiteService) string {
	if base := strings.TrimSpace(site.PublicURL); base != "" {
		if u, err := url.Parse(base); err == nil && u.Host != "" {
			return u.Hostname()
		}
		return ""
	}
	if len(site.Hostnames) > 0 {
		return strings.ToLower(strings.TrimSpace(site.Hostnames[0]))
	}
	return strings.TrimSpace(site.BindAddr)
}

func hostLooksPublic(host string) bool {
	host = strings.ToLower(strings.TrimSpace(host))
	if host == "" {
		return true
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		return safeweb.IsAllowedAddr(addr, false)
	}
	if !strings.Contains(host, ".") {
		return false
	}
	for _, suffix := range []string{".local", ".internal", ".intranet", ".lan", ".home", ".corp", ".test", ".localdomain", ".invalid"} {
		if strings.HasSuffix(host, suffix) {
			return false
		}
	}
	return true
}
