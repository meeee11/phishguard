package campaign

import (
	"context"
	"strings"

	"fishtool/internal/api/shared"
	domaincampaign "fishtool/internal/domain/campaign"
	"fishtool/internal/service/exebuild"
	"fishtool/internal/store"
	"fishtool/internal/util"
	"fishtool/pkg/apperr"
	"fishtool/pkg/contract"
	"fishtool/pkg/i18n"
	"fishtool/pkg/msg"
)

const MaxExportTargets = 200

type DistributionLink struct {
	TargetID    string `json:"target_id"`
	Email       string `json:"email"`
	DisplayName string `json:"display_name"`
	URL         string `json:"url"`
}

type TargetAttachment struct {
	TargetID    string `json:"target_id"`
	Email       string `json:"email"`
	DisplayName string `json:"display_name"`
	Filename    string `json:"filename"`
	ContentType string `json:"content_type"`
	PayloadID   string `json:"payload_id"`
	Data        []byte `json:"-"`
}

type AttachmentDistributionStatus struct {
	Enabled bool   `json:"enabled"`
	Reason  string `json:"reason"`
}

func (s *Service) loadCampaignForDist(ctx context.Context, campaignID string) (store.Campaign, error) {
	if strings.TrimSpace(campaignID) == "" {
		return store.Campaign{}, apperr.NewValidationKey(msg.M("campaign.id_missing", nil))
	}
	c, err := s.store.GetCampaign(ctx, campaignID)
	if err != nil {
		return store.Campaign{}, apperr.NewNotFoundKey(msg.M("campaign.not_found", nil)).WithCause(err)
	}
	return c, nil
}

func (s *Service) resolveTargets(ctx context.Context, campaignID string, targetIDs []string, allTargets bool, emptyKey msg.Key) ([]store.CampaignTarget, error) {
	var targets []store.CampaignTarget
	if allTargets {
		var err error
		if targets, _, err = s.store.ListTargets(ctx, campaignID, 0, 0); err != nil {
			return nil, apperr.NewInternal("targets failed", err)
		}
	} else {
		if len(targetIDs) == 0 {
			return nil, apperr.NewValidationKey(msg.M("campaign.distribution_selection_required", nil))
		}
		found, err := s.store.ListTargetsByIDs(ctx, campaignID, targetIDs)
		if err != nil {
			return nil, apperr.NewInternal("targets failed", err)
		}
		byID := make(map[string]store.CampaignTarget, len(found))
		for _, t := range found {
			if t.Status != string(domaincampaign.TargetRemoved) {
				byID[t.ID] = t
			}
		}
		targets = make([]store.CampaignTarget, 0, len(targetIDs))
		for _, id := range targetIDs {
			t, ok := byID[id]
			if !ok {
				return nil, apperr.NewNotFoundKey(msg.M("campaign.target_not_found", nil))
			}
			targets = append(targets, t)
		}
	}
	if len(targets) == 0 {
		return nil, apperr.NewValidationKey(msg.M(emptyKey, nil))
	}
	return targets, nil
}

func (s *Service) GenerateDistributionLinks(ctx context.Context, campaignID string, targetIDs []string, allTargets, markSent bool) ([]DistributionLink, error) {
	campaign, err := s.loadCampaignForDist(ctx, campaignID)
	if err != nil {
		return nil, err
	}
	if campaign.Status == string(store.StatusCompleted) || campaign.Status == string(store.StatusCancelled) {
		return nil, apperr.NewPreconditionKey(msg.M("campaign.finished_cannot_send", nil))
	}
	if campaign.SiteServiceID == "" {
		return nil, apperr.NewValidationKey(msg.M("campaign.no_site_for_links", nil))
	}
	target := s.findTrackingTarget(ctx, campaign.SiteServiceID)
	if target.base == "" {
		return nil, apperr.NewPreconditionKey(msg.M("campaign.site_not_running", nil))
	}
	targets, err := s.resolveTargets(ctx, campaignID, targetIDs, allTargets, "campaign.no_link_targets")
	if err != nil {
		return nil, err
	}

	tokens, rawTokens := make([]store.TrackingToken, 0, len(targets)), make([]string, 0, len(targets))
	for _, t := range targets {
		tok, raw, err := s.newToken(campaignID, t.ID, "click", "", "")
		if err != nil {
			return nil, apperr.NewInternal("link generate failed", err)
		}
		tokens, rawTokens = append(tokens, tok), append(rawTokens, raw)
	}
	if err := s.store.CreateDistributionTokens(ctx, tokens, markSent); err != nil {
		return nil, apperr.NewInternal("link generate failed", err)
	}
	links := make([]DistributionLink, len(targets))
	for i, t := range targets {
		links[i] = DistributionLink{TargetID: t.ID, Email: t.Email, DisplayName: t.DisplayName, URL: entryLinkURLForToken(target, rawTokens[i])}
	}
	return links, nil
}

func (s *Service) LinkURLs(ctx context.Context, campaignID string, targetIDs []string) (map[string]string, error) {
	out := make(map[string]string, len(targetIDs))
	if len(targetIDs) == 0 {
		return out, nil
	}
	campaign, err := s.store.GetCampaign(ctx, campaignID)
	if err != nil {
		return out, apperr.NewNotFoundKey(msg.M("campaign.not_found", nil)).WithCause(err)
	}
	if campaign.SiteServiceID == "" {
		return out, nil
	}
	site, err := s.store.GetSiteService(ctx, campaign.SiteServiceID)
	if err != nil {
		return out, nil
	}
	target := s.trackingTargetWithEntry(ctx, site)
	if target.base == "" {
		return out, nil
	}
	tokens, err := s.store.GetLatestActiveClickTokens(ctx, campaignID, targetIDs)
	if err != nil {
		return out, apperr.NewInternal("tokens failed", err)
	}
	now := util.Now()
	for _, tok := range tokens {
		if tok.SecretEnc != "" && tok.ExpiresAt.Valid() && tok.ExpiresAt.Time.After(now) {
			if raw, err := s.decrypt(tok.SecretEnc, shared.LabelTrackingToken); err == nil && raw != "" {
				out[tok.TargetID] = entryLinkURLForToken(target, raw)
			}
		}
	}
	return out, nil
}

func (s *Service) AttachmentDistributionStatus(ctx context.Context, campaignID string) (AttachmentDistributionStatus, error) {
	campaign, err := s.loadCampaignForDist(ctx, campaignID)
	if err != nil {
		return AttachmentDistributionStatus{}, err
	}
	if s.exeBuildSvc == nil {
		return AttachmentDistributionStatus{Reason: i18n.T(ctx, "campaign.dist_exebuild_not_configured")}, nil
	}
	if campaign.EmailTemplateID == "" {
		return AttachmentDistributionStatus{Reason: i18n.T(ctx, "campaign.dist_no_template")}, nil
	}
	if tmpl, err := s.store.GetEmailTemplate(ctx, campaign.EmailTemplateID); err != nil {
		return AttachmentDistributionStatus{Reason: i18n.T(ctx, "campaign.dist_template_missing")}, nil
	} else if tmpl.CodeTemplateID == "" {
		return AttachmentDistributionStatus{Reason: i18n.T(ctx, "campaign.dist_no_code_template")}, nil
	}
	return AttachmentDistributionStatus{Enabled: true}, nil
}

func (s *Service) StreamTargetAttachments(ctx context.Context, campaignID string, targetIDs []string, allTargets, markSent bool, onAttachment func(TargetAttachment) error) (int, error) {
	campaign, err := s.loadCampaignForDist(ctx, campaignID)
	if err != nil {
		return 0, err
	}
	if campaign.Status == string(store.StatusCompleted) || campaign.Status == string(store.StatusCancelled) {
		return 0, apperr.NewPreconditionKey(msg.M("campaign.finished_cannot_send", nil))
	}
	if s.exeBuildSvc == nil {
		return 0, apperr.NewValidationKey(msg.M("campaign.exebuild_missing", nil))
	}
	if campaign.EmailTemplateID == "" {
		return 0, apperr.NewValidationKey(msg.M("campaign.no_email_template", nil))
	}
	tmpl, err := s.store.GetEmailTemplate(ctx, campaign.EmailTemplateID)
	if err != nil {
		return 0, apperr.NewNotFoundKey(msg.M("template.not_found", nil)).WithCause(err)
	}
	if tmpl.CodeTemplateID == "" {
		return 0, apperr.NewValidationKey(msg.M("campaign.template_without_code", nil))
	}
	targets, err := s.resolveTargets(ctx, campaignID, targetIDs, allTargets, "campaign.no_attachment_targets")
	if err != nil {
		return 0, err
	}
	if len(targets) > MaxExportTargets {
		return 0, apperr.NewValidationKey(msg.M(contract.CampaignExportTooManyTargets, msg.Params{"max": MaxExportTargets, "selected": len(targets)}))
	}
	written := 0
	for _, t := range targets {
		buildCtx, cancel := context.WithTimeout(ctx, exeAttachmentBuildTimeout)
		artifact, berr := s.exeBuildSvc.BuildCampaignAttachment(buildCtx, exebuild.CampaignAttachmentRequest{
			CodeTemplateID: tmpl.CodeTemplateID, CampaignID: campaign.ID, TargetID: t.ID, TargetLabel: t.Email,
		})
		cancel()
		if berr != nil {
			return written, apperr.NewInternal(string(contract.CampaignAttachmentBuildFailed)+" "+t.Email, berr)
		}
		if err := onAttachment(TargetAttachment{
			TargetID: t.ID, Email: t.Email, DisplayName: t.DisplayName,
			Filename: artifact.Filename, ContentType: artifact.ContentType, PayloadID: artifact.Metadata.PayloadID, Data: artifact.Data,
		}); err != nil {
			return written, err
		}
		written++
	}
	if markSent {
		if err := s.store.MarkTargetsDeliveredExternally(ctx, campaignID, targetIDsOf(targets)); err != nil {
			return written, apperr.NewInternal("mark sent failed", err)
		}
	}
	return written, nil
}

func (s *Service) BuildTargetAttachments(ctx context.Context, campaignID string, targetIDs []string, allTargets, markSent bool) ([]TargetAttachment, error) {
	var attachments []TargetAttachment
	_, err := s.StreamTargetAttachments(ctx, campaignID, targetIDs, allTargets, markSent, func(att TargetAttachment) error {
		attachments = append(attachments, att)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return attachments, nil
}
