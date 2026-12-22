package campaign

import (
	"context"
	"fmt"
	"net"
	"net/mail"
	"net/url"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"fishtool/internal/api/shared"
	"fishtool/internal/attachmentfile"
	domainsite "fishtool/internal/domain/site"
	domainsmtp "fishtool/internal/domain/smtp"
	"fishtool/internal/domain/template"
	"fishtool/internal/service/exebuild"
	"fishtool/internal/service/mailer"
	"fishtool/internal/store"
	"fishtool/internal/util"
	"fishtool/pkg/contract"
	"fishtool/pkg/i18n"
	"fishtool/pkg/msg"
	"fishtool/pkg/qrcode"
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
	mxCacheTTL                   = 30 * time.Minute
	mxCacheMaxEntries            = 2048
	mxLookupTimeout              = 3 * time.Second
	mxLookupBudget               = 12 * time.Second
)

var (
	lookupMXHosts  = defaultLookupMXHosts
	mxCacheMu      sync.RWMutex
	mxCache        = map[string]mxCacheEntry{}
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

func BuildPrecheck(ctx context.Context, st PrecheckStore, runner SiteStatusChecker, campaignID string) (PrecheckResult, error) {
	campaign, err := st.GetCampaign(ctx, campaignID)
	if err != nil {
		return PrecheckResult{}, err
	}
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

	type dmCheck struct {
		key string
		acc store.SMTPAccount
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
			activeValid := 0
			for i, m := range pool.Members {
				acc, aerr := st.GetSMTPAccount(ctx, m.SMTPAccountID)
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
		checkOneSMTP("smtp", t("precheck.label.smtp"), acc, aerr != nil, false)
		if aerr == nil && acc.Mode == "direct_mx" {
			directMX = append(directMX, dmCheck{"smtp_direct_mx", acc})
		}
	}
	if len(directMX) > 0 {
		if domains, derr := st.ListTargetDomains(ctx, campaign.ID); derr == nil {
			for _, dm := range directMX {
				precheckDirectMX(ctx, dm.key, dm.acc, domains, add)
			}
		}
	}

	var tmpl store.EmailTemplate
	tmplLoaded := false
	if campaign.EmailTemplateID != "" {
		if fetched, err := st.GetEmailTemplate(ctx, campaign.EmailTemplateID); err == nil {
			tmpl, tmplLoaded = fetched, true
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
		return PrecheckResult{}, err
	}
	pendingTargets, err := st.CountPendingTargets(ctx, campaign.ID)
	if err != nil {
		return PrecheckResult{}, err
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
	} else if runner == nil || !runner.IsRunning(site.ID) {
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
		if _, err := store.ParseBatchSchedule(campaign.BatchSchedule); err != nil {
			addK("schedule", "failed", t("precheck.schedule.invalid_batch"), true)
		} else {
			addK("schedule", "passed", t("precheck.schedule.batch_set"), false)
		}
	default:
		addK("schedule", "passed", t("precheck.schedule.immediate"), false)
	}

	result.RefreshError(ctx)
	return result, nil
}

func (s *Service) extendDeliveryPrecheck(ctx context.Context, campaignID string, result *PrecheckResult) {
	if s == nil || s.store == nil || result == nil {
		return
	}
	t := func(k string) string { return i18n.T(ctx, k) }
	tf := func(k msg.Key, p msg.Params) string { return i18n.RenderCtx(ctx, msg.M(k, p)) }
	campaign, err := s.store.GetCampaign(ctx, campaignID)
	if err != nil {
		result.AddItem("delivery_check", t("precheck.label.delivery"), "failed", t("precheck.delivery_unverified"), true)
		return
	}
	if s.geoIP != nil && campaign.SiteServiceID != "" {
		if site, err := s.store.GetSiteService(ctx, campaign.SiteServiceID); err == nil {
			geoSt := s.geoIP.Status()
			if ap := site.Config.AccessPolicy; (len(ap.AllowRegions) > 0 || len(ap.DenyRegions) > 0) && !geoSt.Installed && len(geoSt.IntranetZones) == 0 {
				result.AddItem("site_geoip", t("precheck.label.site_geoip"), "warning", t("precheck.site_geoip.db_missing"), false)
			}
		}
	}
	s.precheckSenderSecretsAndHealth(ctx, campaign, result, t)
	if campaign.EmailTemplateID == "" {
		return
	}
	tmpl, err := s.store.GetEmailTemplate(ctx, campaign.EmailTemplateID)
	if err != nil {
		result.AddItem("delivery_check", t("precheck.label.delivery"), "failed", t("precheck.delivery_unverified"), true)
		return
	}
	// Verify referenced {{.ClickURL:<format>}} against resolved runtime entryFormats (e.g. {entry} requires a scenario entry page).
	if campaign.SiteServiceID != "" {
		if refFormats := template.ReferencedClickURLFormats([]string{tmpl.Subject, tmpl.HTMLBody, tmpl.TextBody}); len(refFormats) > 0 {
			if site, serr := s.store.GetSiteService(ctx, campaign.SiteServiceID); serr == nil && site.Config.EntryLink.Enabled {
				resolved := s.trackingTargetWithEntry(ctx, site)
				var unresolvable []string
				for _, name := range refFormats {
					if _, defined := site.Config.EntryLink.Formats[name]; defined {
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
	}
	if len(tmpl.AttachmentIDs) > 0 {
		s.precheckTemplateAttachments(ctx, tmpl, result, t, tf)
	}
	if strings.TrimSpace(tmpl.CodeTemplateID) != "" {
		lbl := t("precheck.label.code_attachment")
		if s.exeBuildSvc == nil {
			result.AddItem("code_attachment", lbl, "failed", t("precheck.exe.no_service"), true)
		} else {
			checkCtx, cancel := context.WithTimeout(ctx, exeAttachmentPrecheckTimeout)
			err := s.exeBuildSvc.CheckCampaignAttachment(checkCtx, exebuild.CampaignAttachmentRequest{
				CodeTemplateID: tmpl.CodeTemplateID, CampaignID: campaign.ID, TargetID: "precheck", TargetLabel: "precheck@example.invalid", TrackingToken: "precheck",
			})
			cancel()
			if err != nil {
				result.AddItem("code_attachment", lbl, "failed", tf(contract.PrecheckExeFailed, msg.Params{"reason": err}), true)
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

func (s *Service) precheckSenderSecretsAndHealth(ctx context.Context, campaign store.Campaign, result *PrecheckResult, t func(string) string) {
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
	if campaign.SMTPPoolID != "" {
		pool, err := s.store.GetSmtpPool(ctx, campaign.SMTPPoolID)
		if err != nil || len(pool.Members) == 0 {
			return
		}
		healthyCount := 0
		activeCount := 0
		for i, m := range pool.Members {
			acc, aerr := s.store.GetSMTPAccount(ctx, m.SMTPAccountID)
			if aerr != nil || acc.Status != "active" {
				continue
			}
			activeCount++
			checkAccountSecrets(fmt.Sprintf("smtp_pool_member_%d", i+1), fmt.Sprintf("%s · %s", t("precheck.label.smtp_pool"), acc.Name), acc)
			effCap := domainsmtp.MinPositiveCap(m.DailyCap, acc.DailyCap, acc.EffectiveWarmupCap(now))
			effHourlyCap := domainsmtp.MinPositiveCap(m.HourlyCap, acc.HourlyCap)
			if s.senderHealth == nil {
				healthyCount++
			} else if ok, _ := s.senderHealth.Available(domainsmtp.PoolMember{SMTPAccountID: acc.ID, DailyCap: effCap, HourlyCap: effHourlyCap}, now); ok {
				healthyCount++
			}
		}
		if activeCount > 0 && healthyCount == 0 {
			result.AddItem("smtp_health", t("precheck.label.smtp_pool"), "failed", "发件池内所有活跃账号当前均已熔断或达到发送上限，无法开始发信", true)
		}
		return
	}
	if campaign.SMTPAccountID != "" {
		acc, err := s.store.GetSMTPAccount(ctx, campaign.SMTPAccountID)
		if err != nil || acc.Status != "active" {
			return
		}
		checkAccountSecrets("smtp", t("precheck.label.smtp"), acc)
		if s.senderHealth != nil {
			dcap := acc.EffectiveDailyCap(now)
			if ok, _ := s.senderHealth.Available(domainsmtp.PoolMember{SMTPAccountID: acc.ID, DailyCap: dcap, HourlyCap: acc.HourlyCap}, now); !ok {
				result.AddItem("smtp_health", t("precheck.label.smtp"), "failed", fmt.Sprintf("发件邮箱 %s 当前已熔断或达到发送上限", acc.Name), true)
			}
		}
	}
}

type mxCacheEntry struct {
	hosts []string
	at    time.Time
}

func defaultLookupMXHosts(ctx context.Context, domain string) ([]string, error) {
	now := time.Now()
	mxCacheMu.RLock()
	if entry, ok := mxCache[domain]; ok && now.Sub(entry.at) < mxCacheTTL {
		mxCacheMu.RUnlock()
		return entry.hosts, nil
	}
	mxCacheMu.RUnlock()
	records, err := net.DefaultResolver.LookupMX(ctx, domain)
	if err != nil || len(records) == 0 {
		return nil, err
	}
	sort.Slice(records, func(i, j int) bool { return records[i].Pref < records[j].Pref })
	hosts := make([]string, len(records))
	for i, r := range records {
		hosts[i] = strings.TrimSuffix(strings.ToLower(r.Host), ".")
	}
	mxCacheMu.Lock()
	if len(mxCache) >= mxCacheMaxEntries {
		for k, v := range mxCache {
			if now.Sub(v.at) >= mxCacheTTL {
				delete(mxCache, k)
			}
		}
		if len(mxCache) >= mxCacheMaxEntries {
			clear(mxCache)
		}
	}
	mxCache[domain] = mxCacheEntry{hosts, now}
	mxCacheMu.Unlock()
	return hosts, nil
}

func precheckDirectMX(ctx context.Context, key string, account store.SMTPAccount, domains []string, add func(string, string, string, string, bool)) {
	fromDomain := domainOfAddress(account.FromAddress)
	if fromDomain == "" || len(domains) == 0 {
		return
	}
	budgetCtx, cancel := context.WithTimeout(ctx, mxLookupBudget)
	defer cancel()
	lookup := func(domain string) ([]string, error) {
		lctx, lcancel := context.WithTimeout(budgetCtx, mxLookupTimeout)
		defer lcancel()
		return lookupMXHosts(lctx, domain)
	}
	fromHosts, err := lookup(fromDomain)
	if err != nil || len(fromHosts) == 0 {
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
		if seen[d] = true; len(seen) > 25 || budgetCtx.Err() != nil {
			break
		}
		if d == fromDomain {
			shared = append(shared, d)
			continue
		}
		if hosts, err := lookup(d); err == nil {
			for _, h := range hosts {
				if fromSet[h] {
					shared = append(shared, d)
					break
				}
			}
		}
	}
	if len(shared) > 0 {
		add(key, i18n.T(ctx, "precheck.label.direct_mx"), "warning",
			i18n.RenderCtx(ctx, msg.M(contract.PrecheckDirectMXSharedProvider, msg.Params{"from_domain": account.FromAddress, "domains": strings.Join(shared, "、")})), false)
	}
}

func domainOfAddress(address string) string {
	trimmed := strings.TrimSpace(address)
	if parsed, err := mail.ParseAddress(trimmed); err == nil && parsed.Address != "" {
		trimmed = parsed.Address
	}
	if at := strings.LastIndex(trimmed, "@"); at >= 0 && at+1 < len(trimmed) {
		return strings.ToLower(strings.TrimSpace(trimmed[at+1:]))
	}
	return ""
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
	if ip := net.ParseIP(host); ip != nil {
		return !(ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified())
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
