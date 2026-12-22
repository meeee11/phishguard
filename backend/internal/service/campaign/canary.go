package campaign

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/mail"
	"strings"
	"time"

	"fishtool/internal/doctime"
	domaincampaign "fishtool/internal/domain/campaign"
	domainsite "fishtool/internal/domain/site"
	domaintracking "fishtool/internal/domain/tracking"
	"fishtool/internal/secret"
	"fishtool/internal/service/events"
	"fishtool/internal/service/mailer"
	"fishtool/internal/store"
)

const (
	CanaryMaxRecipients = 10
	CanaryTokenTTL      = 72 * time.Hour
	CanarySendWindow    = 2 * time.Minute
	canaryPerSMTPWindow = 25 * time.Second
)

var (
	ErrCanaryUnsupported       = errors.New("canary store capability unavailable")
	ErrCanaryInvalidRecipients = errors.New("at least one valid test email address is required")
	ErrCanaryTooManyRecipients = errors.New("too many canary recipients")
	ErrCanarySiteMissing       = errors.New("campaign has no landing site configured")
	ErrCanarySiteNotRunning    = errors.New("campaign landing site is not running")
)

type CanaryRepository interface {
	CreateCanaryTarget(ctx context.Context, t store.CanaryTarget) (store.CanaryTarget, error)
	GetCanaryTarget(ctx context.Context, campaignID, canaryTargetID string) (store.CanaryTarget, error)
	ListCanaryTargets(ctx context.Context, campaignID string) ([]store.CanaryTarget, error)
	UpdateCanaryTargetSendResult(ctx context.Context, id, smtpAccountID, smtpAccountName, sendStatus, sendError string, sentAt doctime.Instant) error
	CreateCanaryToken(ctx context.Context, tok store.CanaryToken) (store.CanaryToken, error)
	GetCanaryTokenByHash(ctx context.Context, hash string) (store.CanaryToken, error)
	MarkCanaryTokenSeen(ctx context.Context, id string) (first bool, err error)
	RecordCanaryEvent(ctx context.Context, ev store.CanaryEvent) (store.CanaryEvent, error)
	ListCanaryEvents(ctx context.Context, campaignID string, limit int) ([]store.CanaryEvent, error)
	ClearCanaryData(ctx context.Context, campaignID string) (deletedTargets int64, sessionHashes []string, err error)
}

type canaryScenarioPagesCap interface {
	ListScenarioPages(ctx context.Context, scenarioID string) ([]store.ScenarioPage, int, error)
}

type CanaryRecipientInput struct {
	Email       string `json:"email"`
	DisplayName string `json:"display_name,omitempty"`
}

type CanarySummary struct {
	Total            int `json:"total"`
	Sent             int `json:"sent"`
	Failed           int `json:"failed"`
	Opened           int `json:"opened"`
	Clicked          int `json:"clicked"`
	QRScanned        int `json:"qr_scanned"`
	Visited          int `json:"visited"`
	Downloaded       int `json:"downloaded"`
	Submitted        int `json:"submitted"`
	CallbackCaptured int `json:"callback_captured"`
}

type CanaryStages struct {
	Delivered bool `json:"delivered"`
	Opened    bool `json:"opened"`
	Clicked   bool `json:"clicked"`
	Visited   bool `json:"visited"`
	Completed bool `json:"completed"`
}

type CanaryStatus struct {
	CampaignID        string               `json:"campaign_id"`
	SiteRunning       bool                 `json:"site_running"`
	TrackingBaseURL   string               `json:"tracking_base_url"`
	TrackPixelEnabled bool                 `json:"track_pixel_enabled"`
	HasFormPages      bool                 `json:"has_form_pages"`
	HasCallbackRules  bool                 `json:"has_callback_rules"`
	LinkVerified      bool                 `json:"link_verified"`
	FullChainVerified bool                 `json:"full_chain_verified"`
	Summary           CanarySummary        `json:"summary"`
	Stages            CanaryStages         `json:"stages"`
	Targets           []store.CanaryTarget `json:"targets"`
	Events            []store.CanaryEvent  `json:"events"`
}

type CanarySendResult struct {
	Status          CanaryStatus `json:"status"`
	Attempted       int          `json:"attempted"`
	Sent            int          `json:"sent"`
	Failed          int          `json:"failed"`
	DKIMSigned      bool         `json:"dkim_signed"`
	InlineQRCount   int          `json:"inline_qr_count"`
	AttachmentCount int          `json:"attachment_count"`
	SkippedEXEBuild bool         `json:"skipped_exe_build"`
	TrackingBaseURL string       `json:"tracking_base_url"`
}

func normalizeCanaryRecipients(in []CanaryRecipientInput) ([]CanaryRecipientInput, error) {
	seen := make(map[string]bool, len(in))
	out := make([]CanaryRecipientInput, 0, len(in))
	for _, r := range in {
		rawEmail := strings.TrimSpace(r.Email)
		if rawEmail == "" {
			continue
		}
		parsed, err := mail.ParseAddress(rawEmail)
		if err != nil || !strings.Contains(parsed.Address, "@") {
			return nil, fmt.Errorf("%w: %s", ErrCanaryInvalidRecipients, rawEmail)
		}
		email := strings.TrimSpace(parsed.Address)
		key := strings.ToLower(email)
		if seen[key] {
			continue
		}
		seen[key] = true
		name := strings.TrimSpace(r.DisplayName)
		if name == "" && parsed.Name != "" {
			name = strings.TrimSpace(parsed.Name)
		}
		if name == "" {
			if at := strings.IndexByte(email, '@'); at > 0 {
				name = email[:at]
			} else {
				name = "Canary Tester"
			}
		}
		out = append(out, CanaryRecipientInput{Email: email, DisplayName: name})
	}
	if len(out) == 0 {
		return nil, ErrCanaryInvalidRecipients
	}
	if len(out) > CanaryMaxRecipients {
		return nil, ErrCanaryTooManyRecipients
	}
	return out, nil
}

func (s *Service) mintCanaryToken(ctx context.Context, campaignID, canaryTargetID, tokenType, parentID, label string) (string, string, error) {
	raw, err := secret.Code(entryTokenChars)
	if err != nil {
		return "", "", fmt.Errorf("generate canary token: %w", err)
	}
	saved, err := s.canaryRepo.CreateCanaryToken(ctx, store.CanaryToken{
		CampaignID:     campaignID,
		CanaryTargetID: canaryTargetID,
		TokenHash:      secret.SHA256Hex(raw),
		TokenType:      tokenType,
		ParentTokenID:  parentID,
		Label:          label,
		ExpiresAt:      doctime.New(time.Now().Add(CanaryTokenTTL)),
	})
	if err != nil {
		return "", "", err
	}
	return saved.ID, raw, nil
}

func (s *Service) mintCanaryTokensForTemplate(ctx context.Context, campaignID, canaryTargetID string, ct *compiledEmailTemplate) (*tokenRaws, error) {
	raws := &tokenRaws{labels: map[string]string{}, qrs: map[string]string{}}
	var err error
	err = s.runInTx(ctx, func(txCtx context.Context) error {
		if raws.openID, raws.open, err = s.mintCanaryToken(txCtx, campaignID, canaryTargetID, string(domaintracking.TokenOpen), "", ""); err != nil {
			return err
		}
		if raws.clickID, raws.click, err = s.mintCanaryToken(txCtx, campaignID, canaryTargetID, string(domaintracking.TokenClick), raws.openID, ""); err != nil {
			return err
		}
		seenLabel := map[string]bool{}
		mintLabel := func(label string) error {
			if label == "" || seenLabel[label] {
				return nil
			}
			seenLabel[label] = true
			_, raw, merr := s.mintCanaryToken(txCtx, campaignID, canaryTargetID, string(domaintracking.TokenClick), raws.openID, label)
			if merr != nil {
				return merr
			}
			raws.labels[label] = raw
			return nil
		}
		for _, spec := range ct.linkSpecs {
			if err := mintLabel(spec.label); err != nil {
				return err
			}
		}
		seenQR := map[string]bool{}
		mintQR := func(label, suffix string) error {
			if seenQR[suffix] {
				return nil
			}
			seenQR[suffix] = true
			_, raw, merr := s.mintCanaryToken(txCtx, campaignID, canaryTargetID, string(domaintracking.TokenQR), raws.openID, label)
			if merr != nil {
				return merr
			}
			raws.qrs[suffix] = raw
			return nil
		}
		if ct.hasAnyQR {
			if ct.hasPlainQR {
				if err := mintQR("", ""); err != nil {
					return err
				}
			}
			for _, spec := range ct.qrSpecs {
				if err := mintQR(spec.label, spec.suffix); err != nil {
					return err
				}
			}
		}
		return nil
	})
	return raws, err
}

func (s *Service) GetCanaryStatus(ctx context.Context, campaignID string) (CanaryStatus, error) {
	if s == nil || s.canaryRepo == nil {
		return CanaryStatus{}, ErrCanaryUnsupported
	}
	c, err := s.store.GetCampaign(ctx, campaignID)
	if err != nil {
		return CanaryStatus{}, err
	}
	targets, err := s.canaryRepo.ListCanaryTargets(ctx, campaignID)
	if err != nil {
		return CanaryStatus{}, err
	}
	evList, err := s.canaryRepo.ListCanaryEvents(ctx, campaignID, 40)
	if err != nil {
		return CanaryStatus{}, err
	}
	if targets == nil {
		targets = []store.CanaryTarget{}
	}
	if evList == nil {
		evList = []store.CanaryEvent{}
	}

	out := CanaryStatus{
		CampaignID:        c.ID,
		TrackPixelEnabled: c.TrackPixel != 0,
		Targets:           targets,
		Events:            evList,
	}
	if strings.TrimSpace(c.SiteServiceID) != "" {
		if site, serr := s.store.GetSiteService(ctx, c.SiteServiceID); serr == nil {
			out.SiteRunning = s.siteRunner != nil && s.siteRunner.IsRunning(site.ID)
			out.TrackingBaseURL = trackingTargetForSite(site).base
			out.HasCallbackRules = site.Config.CallbackCapture.Enabled && len(site.Config.CallbackCapture.Rules) > 0
			if pl, ok := s.store.(canaryScenarioPagesCap); ok {
				scenarioIDs := make([]string, 0, 1+len(site.Config.Mounts))
				if site.ScenarioID != "" {
					scenarioIDs = append(scenarioIDs, site.ScenarioID)
				}
				for _, m := range site.Config.Mounts {
					if m.Kind == domainsite.MountKindScenario && m.ScenarioID != "" {
						scenarioIDs = append(scenarioIDs, m.ScenarioID)
					}
				}
				seen := map[string]bool{}
				for _, sid := range scenarioIDs {
					if seen[sid] {
						continue
					}
					seen[sid] = true
					if pages, _, perr := pl.ListScenarioPages(ctx, sid); perr == nil {
						for _, p := range pages {
							if p.PageType == "form" {
								out.HasFormPages = true
								break
							}
						}
					}
					if out.HasFormPages {
						break
					}
				}
			}
		}
	}

	var sum CanarySummary
	sum.Total = len(targets)
	for _, t := range targets {
		switch t.SendStatus {
		case "sent":
			sum.Sent++
		case "failed":
			sum.Failed++
		}
		if t.OpenedAt.Valid() {
			sum.Opened++
		}
		if t.ClickedAt.Valid() {
			sum.Clicked++
		}
		if t.QRScannedAt.Valid() {
			sum.QRScanned++
		}
		if t.VisitedAt.Valid() {
			sum.Visited++
		}
		if t.DownloadedAt.Valid() {
			sum.Downloaded++
		}
		if t.SubmittedAt.Valid() {
			sum.Submitted++
		}
		if t.CallbackAt.Valid() {
			sum.CallbackCaptured++
		}
	}
	out.Summary = sum
	out.Stages = CanaryStages{
		Delivered: sum.Sent > 0,
		Opened:    sum.Opened > 0,
		Clicked:   sum.Clicked > 0 || sum.QRScanned > 0 || sum.Visited > 0,
		Visited:   sum.Visited > 0,
		Completed: sum.Submitted > 0 || sum.CallbackCaptured > 0 || sum.Downloaded > 0,
	}
	out.LinkVerified = sum.Sent > 0 && (sum.Clicked > 0 || sum.QRScanned > 0 || sum.Visited > 0 || sum.Submitted > 0 || sum.CallbackCaptured > 0)
	out.FullChainVerified = sum.Sent > 0 && (sum.Visited > 0 || sum.Clicked > 0) &&
		(out.Stages.Completed || (!out.HasFormPages && !out.HasCallbackRules && sum.Visited > 0))
	return out, nil
}

func (s *Service) SendCanaryTest(ctx context.Context, campaignID string, rawRecipients []CanaryRecipientInput, resetPrevious bool) (CanarySendResult, error) {
	var res CanarySendResult
	if s == nil || s.canaryRepo == nil {
		return res, ErrCanaryUnsupported
	}
	recipients, err := normalizeCanaryRecipients(rawRecipients)
	if err != nil {
		return res, err
	}
	c, err := s.store.GetCampaign(ctx, campaignID)
	if err != nil {
		return res, err
	}
	if c.ArchivedAt.Valid() {
		return res, store.ErrCampaignAlreadyArchived
	}
	if c.Status == string(domaincampaign.StatusCompleted) || c.Status == string(domaincampaign.StatusCancelled) {
		return res, ErrCampaignEnded
	}
	if strings.TrimSpace(c.SMTPAccountID) == "" && strings.TrimSpace(c.SMTPPoolID) == "" {
		return res, ErrPreviewSenderMissing
	}
	if strings.TrimSpace(c.EmailTemplateID) == "" {
		return res, ErrPreviewTemplateMissing
	}
	if strings.TrimSpace(c.SiteServiceID) == "" {
		return res, ErrCanarySiteMissing
	}
	if s.siteRunner == nil || !s.siteRunner.IsRunning(c.SiteServiceID) {
		return res, ErrCanarySiteNotRunning
	}
	site, err := s.store.GetSiteService(ctx, c.SiteServiceID)
	if err != nil {
		return res, ErrCanarySiteMissing
	}
	trackTarget := s.trackingTargetWithEntry(ctx, site)
	if trackTarget.base == "" {
		return res, ErrCanarySiteNotRunning
	}
	res.TrackingBaseURL = trackTarget.base

	scope := emptySendScope()
	defer scope.close()

	tmpl, ct, err := s.getTemplate(ctx, c.EmailTemplateID, scope, true)
	if err != nil {
		return res, err
	}
	attachments, err := s.resolveTemplateAttachments(ctx, tmpl, scope)
	if err != nil {
		return res, err
	}
	res.SkippedEXEBuild = strings.TrimSpace(tmpl.CodeTemplateID) != ""

	var sp *senderPool
	if strings.TrimSpace(c.SMTPPoolID) != "" {
		if sp, err = s.loadSenderPool(ctx, c); err != nil {
			return res, err
		}
		if sp == nil || len(sp.pool.Members) == 0 {
			return res, ErrPreviewSenderMissing
		}
	}

	if resetPrevious {
		if _, err := s.ClearCanary(ctx, campaignID); err != nil {
			return res, err
		}
	}

	res.Attempted = len(recipients)
	for _, rcpt := range recipients {
		accountID := strings.TrimSpace(c.SMTPAccountID)
		if sp != nil {
			if picked, rerr := sp.resolve("", time.Now()); rerr == nil {
				accountID = picked.Account.ID
			} else {
				accountID = sp.pool.Members[0].SMTPAccountID
			}
		}
		ac, aerr := s.getAccountCache(ctx, accountID, c.CustomHeaders, scope, true)
		if aerr != nil {
			res.Failed++
			ctRow, cerr := s.canaryRepo.CreateCanaryTarget(ctx, store.CanaryTarget{
				CampaignID: c.ID, Email: rcpt.Email, DisplayName: rcpt.DisplayName,
				SMTPAccountID: accountID, SendStatus: "failed", SendError: aerr.Error(),
			})
			if cerr == nil {
				meta, _ := json.Marshal(map[string]any{"smtp_account_id": accountID, "error": aerr.Error()})
				_, _ = s.canaryRepo.RecordCanaryEvent(ctx, store.CanaryEvent{
					CampaignID: c.ID, CanaryTargetID: ctRow.ID, EventType: "email_failed", MetadataJSON: string(meta),
				})
			}
			continue
		}
		if ac.dkim != nil {
			res.DKIMSigned = true
		}

		ctRow, cerr := s.canaryRepo.CreateCanaryTarget(ctx, store.CanaryTarget{
			CampaignID:      c.ID,
			Email:           rcpt.Email,
			DisplayName:     rcpt.DisplayName,
			SMTPAccountID:   ac.account.ID,
			SMTPAccountName: ac.account.Name,
			SendStatus:      "pending",
		})
		if cerr != nil {
			return res, cerr
		}

		raws, merr := s.mintCanaryTokensForTemplate(ctx, c.ID, ctRow.ID, ct)
		if merr != nil {
			_ = s.canaryRepo.UpdateCanaryTargetSendResult(ctx, ctRow.ID, ac.account.ID, ac.account.Name, "failed", merr.Error(), doctime.Instant{})
			res.Failed++
			continue
		}

		rendered, rerr := renderEmailContent(emailRenderInput{
			campaign: c, tmpl: tmpl, compiled: ct,
			fromAddress: ac.account.FromAddress, email: rcpt.Email, displayName: rcpt.DisplayName,
			target: trackTarget, openRaw: raws.open, clickRaw: raws.click,
			labelRawFor: raws.label, qrRawFor: func(_, suffix string) string { return raws.qr(suffix) },
		})
		if rerr != nil {
			_ = s.canaryRepo.UpdateCanaryTargetSendResult(ctx, ctRow.ID, ac.account.ID, ac.account.Name, "failed", rerr.Error(), doctime.Instant{})
			res.Failed++
			continue
		}

		res.AttachmentCount = len(attachments)
		res.InlineQRCount = len(rendered.inlineImages)

		headers := maps.Clone(ac.mergedHeaders)
		if headers == nil {
			headers = map[string]string{}
		}
		headers["X-PhishGuard-Canary"] = "1"

		sendCtx, cancel := context.WithTimeout(ctx, canaryPerSMTPWindow)
		sendErr := sendSMTPWire(sendCtx, ac, rcpt.Email, mailer.Message{
			From: ac.fromAddr, To: rcpt.Email, Subject: rendered.subject,
			HTMLBody: rendered.htmlBody, TextBody: rendered.textBody,
			Attachments: attachments, InlineImages: rendered.inlineImages, Headers: headers, DKIM: ac.dkim,
		}, scope)
		cancel()

		if sendErr != nil {
			res.Failed++
			_ = s.canaryRepo.UpdateCanaryTargetSendResult(ctx, ctRow.ID, ac.account.ID, ac.account.Name, "failed", sendErr.Error(), doctime.Instant{})
			meta, _ := json.Marshal(map[string]any{"smtp_account": ac.account.Name, "error": sendErr.Error()})
			_, _ = s.canaryRepo.RecordCanaryEvent(ctx, store.CanaryEvent{
				CampaignID: c.ID, CanaryTargetID: ctRow.ID, EventType: "email_failed", MetadataJSON: string(meta),
			})
		} else {
			res.Sent++
			now := doctime.Now()
			_ = s.canaryRepo.UpdateCanaryTargetSendResult(ctx, ctRow.ID, ac.account.ID, ac.account.Name, "sent", "", now)
			meta, _ := json.Marshal(map[string]any{
				"smtp_account": ac.account.Name,
				"dkim_signed":  ac.dkim != nil,
				"site_url":     trackTarget.base,
			})
			_, _ = s.canaryRepo.RecordCanaryEvent(ctx, store.CanaryEvent{
				CampaignID: c.ID, CanaryTargetID: ctRow.ID, TokenID: raws.openID,
				EventType: "email_sent", MetadataJSON: string(meta), CreatedAt: now,
			})
		}
	}

	if s.broker != nil {
		s.broker.Publish(events.Event{Topic: events.CampaignTopic(c.ID), Type: events.TypeCampaignCanary, CampaignID: c.ID})
	}
	status, serr := s.GetCanaryStatus(ctx, c.ID)
	if serr == nil {
		res.Status = status
	}
	return res, nil
}

func (s *Service) ClearCanary(ctx context.Context, campaignID string) (int64, error) {
	if s == nil || s.canaryRepo == nil {
		return 0, ErrCanaryUnsupported
	}
	if _, err := s.store.GetCampaign(ctx, campaignID); err != nil {
		return 0, err
	}
	deleted, sessionHashes, err := s.canaryRepo.ClearCanaryData(ctx, campaignID)
	if err != nil {
		return 0, err
	}
	if s.canaryClearHook != nil {
		s.canaryClearHook(campaignID, sessionHashes)
	}
	if s.broker != nil {
		s.broker.Publish(events.Event{Topic: events.CampaignTopic(campaignID), Type: events.TypeCampaignCanary, CampaignID: campaignID})
	}
	return deleted, nil
}
