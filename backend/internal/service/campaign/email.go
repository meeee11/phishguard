package campaign

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"fishtool/internal/api/shared"
	"fishtool/internal/attachmentfile"
	"fishtool/internal/doctime"
	domaincampaign "fishtool/internal/domain/campaign"
	domainsite "fishtool/internal/domain/site"
	domainsmtp "fishtool/internal/domain/smtp"
	domaintracking "fishtool/internal/domain/tracking"
	"fishtool/internal/logutil"
	"fishtool/internal/secret"
	"fishtool/internal/service/docgen"
	"fishtool/internal/service/exebuild"
	"fishtool/internal/service/mailer"
	"fishtool/internal/store"
	"fishtool/internal/util"
)

const (
	exeAttachmentBuildTimeout = 2 * time.Minute
	qrModulePixels            = 8
	qrDisplayPixels           = 160
	siteBaseCacheTTL          = 5 * time.Second
	qrTokenBits               = 128
	qrTokenHexLen             = (qrTokenBits + 7) / 8 * 2
	PreviewSendWindow         = 45 * time.Second
	previewSMTPTimeout        = 30 * time.Second
	ManualResendWindow        = 12*time.Minute + 30*time.Second
	manualResendFinishWindow  = 30 * time.Second
)

var (
	ErrTargetRemoved          = errors.New("目标已被移除，跳过发送")
	ErrPreviewSenderMissing   = errors.New("campaign has no smtp account or pool configured")
	ErrPreviewTemplateMissing = errors.New("campaign has no email template configured")
	ErrPreviewTemplateEmpty   = errors.New("email template has empty subject or body")
	ErrTargetBusy             = errors.New("target is busy: another delivery holds its claim")
	ErrTargetNotFound         = errors.New("target not found")
)

type EmailSendResult struct {
	OpenTokenID, ClickTokenID, ClickTokenHash string
	retryRaws                                 *tokenRaws
	SMTPAccountID, SenderReason               string
}

type PreviewSendResult struct {
	SMTPAccountName string
	DKIMSigned      bool
	HeadersApplied  int
	InlineQRCount   int
	AttachmentCount int
	SkippedEXEBuild bool
	TrackingBaseURL string
}

type ManualResendOutcome struct {
	Withdrawn          bool
	SendErr, RecordErr error
	Email              string
}

type tokenRaws struct {
	openID, open, clickID, click string
	labels, qrs                  map[string]string
}

func (t *tokenRaws) label(k string) string {
	if t == nil {
		return ""
	}
	return t.labels[k]
}

func (t *tokenRaws) qr(k string) string {
	if t == nil {
		return ""
	}
	return t.qrs[k]
}

func (s *Service) SendOneEmail(ctx context.Context, campaign store.Campaign, target store.CampaignTarget) (EmailSendResult, error) {
	return s.sendOneEmail(ctx, campaign, target, nil, nil)
}

type senderPick struct{ id, reason string }

type accountCache struct {
	account       store.SMTPAccount
	password      string
	dkim          *mailer.DKIMConfig
	fromAddr      string
	mergedHeaders map[string]string
}

type siteBaseCache struct {
	target trackingTarget
	at     time.Time
}

type attachmentCacheEntry struct {
	storageName, sha256 string
	kind, specJSON      string
	data, encoded       []byte
	compiled            *docgen.CompiledAttachment
}

type sendScope struct {
	mu                   sync.RWMutex
	entries              map[string]*attachmentCacheEntry
	senderPool           *senderPool
	senderPoolID         string
	senderByTarget       map[string]senderPick
	retryExcludeByTarget map[string]string
	accounts             map[string]accountCache
	template             *store.EmailTemplate
	templateID           string
	compiled             *compiledEmailTemplate
	siteBase             map[string]siteBaseCache
	relays               map[string]*mailer.RelaySender
	unitPaths            map[string]string
}

func emptySendScope() *sendScope {
	return &sendScope{
		entries: map[string]*attachmentCacheEntry{}, senderByTarget: map[string]senderPick{},
		retryExcludeByTarget: map[string]string{}, accounts: map[string]accountCache{},
		siteBase: map[string]siteBaseCache{}, relays: map[string]*mailer.RelaySender{}, unitPaths: map[string]string{},
	}
}

func (sc *sendScope) relaySender(acc store.SMTPAccount, password string) (*mailer.RelaySender, error) {
	sc.mu.RLock()
	rs, ok := sc.relays[acc.ID]
	sc.mu.RUnlock()
	if ok {
		return rs, nil
	}
	sc.mu.Lock()
	defer sc.mu.Unlock()
	if rs, ok = sc.relays[acc.ID]; ok {
		return rs, nil
	}
	rs, err := mailer.NewRelaySender(acc.Host, acc.Port, acc.Username, password, acc.TLSMode, acc.EHLOName, acc.FromAddress)
	if err == nil {
		sc.relays[acc.ID] = rs
	}
	return rs, err
}

func (sc *sendScope) close() {
	if sc == nil {
		return
	}
	sc.mu.Lock()
	relays := sc.relays
	sc.relays = map[string]*mailer.RelaySender{}
	sc.mu.Unlock()
	for _, rs := range relays {
		rs.Close()
	}
}

func (s *Service) newSendScope(ctx context.Context, campaign store.Campaign) *sendScope {
	scope := emptySendScope()
	if campaign.EmailTemplateID == "" {
		return scope
	}
	tmpl, _, err := s.getTemplate(ctx, campaign.EmailTemplateID, scope, false)
	if err != nil {
		return nil
	}
	if len(tmpl.AttachmentIDs) > 0 {
		if _, _, err := s.resolveTemplateAttachments(ctx, tmpl, scope); err != nil {
			return nil
		}
	}
	if campaign.SiteServiceID != "" {
		_ = s.trackingTargetForSend(ctx, campaign.SiteServiceID, scope)
	}
	if campaign.SMTPPoolID == "" && campaign.SMTPAccountID != "" {
		_, _ = s.getAccountCache(ctx, campaign.SMTPAccountID, campaign.CustomHeaders, scope, false)
	}
	return scope
}

func (s *Service) getAccountCache(ctx context.Context, accountID string, campaignHeaders map[string]string, scope *sendScope, skipEmptyPassword bool) (accountCache, error) {
	if scope != nil {
		scope.mu.RLock()
		ac, ok := scope.accounts[accountID]
		scope.mu.RUnlock()
		if ok {
			return ac, nil
		}
	}
	account, err := s.store.GetSMTPAccount(ctx, accountID)
	if err != nil {
		return accountCache{}, fmt.Errorf("获取SMTP配置失败: %w", err)
	}
	if account.Status != "active" {
		return accountCache{}, fmt.Errorf("发件邮箱 %s 已禁用，无法发信", account.Name)
	}
	ac := accountCache{
		account: account, fromAddr: mailer.FormatAddress(account.FromName, account.FromAddress),
		mergedHeaders: mailer.MergeCustomHeaders(account.CustomHeaders, campaignHeaders),
	}
	if account.Mode != domainsmtp.ModeDirectMX && (!skipEmptyPassword || account.PasswordEncrypted != "") {
		if ac.password, err = s.decrypt(account.PasswordEncrypted, shared.LabelSMTPPassword); err != nil {
			return accountCache{}, err
		}
	}
	if account.DKIMEnabled && account.DKIMPrivateKeyEnc != "" {
		pemStr, err := s.decrypt(account.DKIMPrivateKeyEnc, shared.LabelSMTPDKIMKey)
		if err != nil {
			return accountCache{}, fmt.Errorf("解密DKIM私钥失败: %w", err)
		}
		signer, alg, err := mailer.ParseDKIMPrivateKey(pemStr)
		if err != nil {
			return accountCache{}, fmt.Errorf("解析DKIM私钥失败: %w", err)
		}
		ac.dkim = &mailer.DKIMConfig{Domain: account.DKIMDomain, Selector: account.DKIMSelector, Signer: signer, Algorithm: alg}
	}
	if scope != nil {
		scope.mu.Lock()
		scope.accounts[accountID] = ac
		scope.mu.Unlock()
	}
	return ac, nil
}

func (s *Service) getTemplate(ctx context.Context, tmplID string, scope *sendScope, validateEmpty bool) (store.EmailTemplate, *compiledEmailTemplate, error) {
	if scope != nil {
		scope.mu.RLock()
		if scope.template != nil && scope.templateID == tmplID {
			t, c := *scope.template, scope.compiled
			scope.mu.RUnlock()
			return t, c, nil
		}
		scope.mu.RUnlock()
	}
	tmpl, err := s.store.GetEmailTemplate(ctx, tmplID)
	if err != nil {
		return store.EmailTemplate{}, nil, fmt.Errorf("获取邮件模板失败: %w", err)
	}
	if validateEmpty && (strings.TrimSpace(tmpl.Subject) == "" || (strings.TrimSpace(tmpl.HTMLBody) == "" && strings.TrimSpace(tmpl.TextBody) == "")) {
		return store.EmailTemplate{}, nil, ErrPreviewTemplateEmpty
	}
	compiled := compileEmailTemplate(tmpl)
	if scope != nil {
		scope.mu.Lock()
		scope.template, scope.templateID, scope.compiled = &tmpl, tmplID, compiled
		scope.mu.Unlock()
	}
	return tmpl, compiled, nil
}

func (s *Service) trackingTargetForSend(ctx context.Context, siteServiceID string, scope *sendScope) trackingTarget {
	if scope != nil {
		scope.mu.RLock()
		cached, ok := scope.siteBase[siteServiceID]
		scope.mu.RUnlock()
		if ok && time.Since(cached.at) < siteBaseCacheTTL {
			return cached.target
		}
	}
	target := s.findTrackingTarget(ctx, siteServiceID)
	if scope != nil && target.base != "" {
		scope.mu.Lock()
		scope.siteBase[siteServiceID] = siteBaseCache{target, time.Now()}
		scope.mu.Unlock()
	}
	return target
}

func (s *Service) resolveTemplateAttachments(ctx context.Context, tmpl store.EmailTemplate, scope *sendScope) ([]mailer.AttachmentData, []*docgen.CompiledAttachment, error) {
	if len(tmpl.AttachmentIDs) == 0 {
		return nil, nil, nil
	}
	staticOut := make([]mailer.AttachmentData, 0, len(tmpl.AttachmentIDs))
	var dynOut []*docgen.CompiledAttachment
	for _, aid := range tmpl.AttachmentIDs {
		att, err := s.store.GetAttachment(ctx, aid)
		if err != nil {
			return nil, nil, fmt.Errorf("读取邮件附件 %s 失败: %w", aid, err)
		}
		if att.IsDynamic() {
			var compiled *docgen.CompiledAttachment
			if scope != nil {
				scope.mu.RLock()
				if e, ok := scope.entries[aid]; ok && e.storageName == att.StorageName && e.sha256 == att.SHA256 &&
					e.kind == att.Kind && e.specJSON == att.SpecJSON && e.compiled != nil {
					compiled = e.compiled
				}
				scope.mu.RUnlock()
			}
			if compiled == nil {
				var raw []byte
				if att.NeedsDiskFile() {
					if strings.TrimSpace(s.attachmentDir) == "" {
						return nil, nil, fmt.Errorf("邮件模板配置了附件，但附件存储目录未配置")
					}
					path, err := attachmentfile.StoragePath(s.attachmentDir, att.StorageName)
					if err != nil {
						return nil, nil, fmt.Errorf("附件 %s 存储路径无效: %w", att.Name, err)
					}
					if raw, err = os.ReadFile(path); err != nil {
						return nil, nil, fmt.Errorf("读取邮件附件文件 %s 失败: %w", att.Name, err)
					}
				}
				compiled, err = docgen.Compile(att, raw)
				if err != nil {
					return nil, nil, fmt.Errorf("编译动态附件 %s 失败: %w", att.Name, err)
				}
				if scope != nil {
					scope.mu.Lock()
					scope.entries[aid] = &attachmentCacheEntry{
						storageName: att.StorageName, sha256: att.SHA256,
						kind: att.Kind, specJSON: att.SpecJSON, compiled: compiled,
					}
					scope.mu.Unlock()
				}
			}
			dynOut = append(dynOut, compiled)
			continue
		}

		var data, encoded []byte
		if scope != nil {
			scope.mu.RLock()
			if e, ok := scope.entries[aid]; ok && e.storageName == att.StorageName && e.sha256 == att.SHA256 && e.data != nil {
				data, encoded = e.data, e.encoded
			}
			scope.mu.RUnlock()
		}
		if data == nil {
			if strings.TrimSpace(s.attachmentDir) == "" {
				return nil, nil, fmt.Errorf("邮件模板配置了附件，但附件存储目录未配置")
			}
			path, err := attachmentfile.StoragePath(s.attachmentDir, att.StorageName)
			if err != nil {
				return nil, nil, fmt.Errorf("附件 %s 存储路径无效: %w", att.Name, err)
			}
			if data, err = os.ReadFile(path); err != nil {
				return nil, nil, fmt.Errorf("读取邮件附件文件 %s 失败: %w", att.Name, err)
			}
			encoded = mailer.EncodeAttachmentBody(data)
			if scope != nil {
				scope.mu.Lock()
				scope.entries[aid] = &attachmentCacheEntry{
					storageName: att.StorageName, sha256: att.SHA256,
					kind: att.Kind, specJSON: att.SpecJSON, data: data, encoded: encoded,
				}
				scope.mu.Unlock()
			}
		}
		staticOut = append(staticOut, mailer.AttachmentData{Name: att.Name, ContentType: att.ContentType, Data: data, EncodedBody: encoded})
	}
	return staticOut, dynOut, nil
}

func (s *Service) findTrackingTarget(ctx context.Context, siteServiceID string) trackingTarget {
	if siteServiceID == "" || s.siteRunner == nil {
		return trackingTarget{}
	}
	if ss, err := s.store.GetSiteService(ctx, siteServiceID); err == nil && s.siteRunner.IsRunning(ss.ID) {
		return trackingTargetForSite(ss)
	}
	return trackingTarget{}
}

func (s *Service) newToken(campaignID, targetID, tokenType, parentID, label string) (store.TrackingToken, string, error) {
	raw, err := secret.Token(qrTokenBits)
	if err != nil {
		return store.TrackingToken{}, "", fmt.Errorf("生成跟踪令牌失败: %w", err)
	}
	tok := store.TrackingToken{
		CampaignID: campaignID, TargetID: targetID, TokenHash: secret.SHA256Hex(raw),
		TokenType: tokenType, ParentTokenID: parentID, Label: label,
	}
	if s.secretCipher != nil {
		if tok.SecretEnc, err = s.secretCipher(raw, shared.LabelTrackingToken); err != nil {
			return store.TrackingToken{}, "", fmt.Errorf("加密跟踪令牌失败: %w", err)
		}
	}
	return tok, raw, nil
}

func (s *Service) createLabeledToken(ctx context.Context, campaignID, targetID, tokenType, parentID, label string) (string, string, error) {
	tok, raw, err := s.newToken(campaignID, targetID, tokenType, parentID, label)
	if err != nil {
		return "", "", err
	}
	saved, err := s.store.CreateTrackingToken(ctx, tok)
	if err != nil {
		return "", "", fmt.Errorf("保存跟踪令牌失败: %w", err)
	}
	return saved.ID, raw, nil
}

func (s *Service) mintMissingTokens(ctx context.Context, campaignID, targetID string, ct *compiledEmailTemplate, dynAtts []*docgen.CompiledAttachment, raws *tokenRaws) error {
	var missLabels []string
	seenLabels := map[string]bool{}
	addMissingLabel := func(label string) {
		if label == "" || seenLabels[label] || raws.label(label) != "" {
			return
		}
		seenLabels[label] = true
		missLabels = append(missLabels, label)
	}
	for _, spec := range ct.linkSpecs {
		addMissingLabel(spec.label)
	}
	for _, ca := range dynAtts {
		if ca != nil && ca.Needs.NeedsClick {
			addMissingLabel(dynamicAttachmentLabel(ca))
		}
	}
	type qrReq struct{ label, suffix string }
	var missQRs []qrReq
	seenQR := map[string]bool{}
	addMissingQR := func(label, suffix string) {
		if seenQR[suffix] || raws.qr(suffix) != "" {
			return
		}
		seenQR[suffix] = true
		missQRs = append(missQRs, qrReq{label, suffix})
	}
	if ct.hasAnyQR {
		if ct.hasPlainQR {
			addMissingQR("", "")
		}
		for _, spec := range ct.qrSpecs {
			addMissingQR(spec.label, spec.suffix)
		}
	}
	for _, ca := range dynAtts {
		if ca != nil && ca.Needs.NeedsQR {
			addMissingQR(dynamicAttachmentLabel(ca), dynamicAttachmentQRSuffix(ca))
		}
	}
	openTok, openRaw, clickTok, clickRaw := raws.openID, raws.open, raws.clickID, raws.click
	if openRaw != "" && clickRaw != "" && len(missLabels) == 0 && len(missQRs) == 0 {
		return nil
	}
	var mintedLabels, mintedQRs map[string]string
	err := s.runInTx(ctx, func(txCtx context.Context) error {
		var err error
		if openRaw == "" {
			if openTok, openRaw, err = s.createLabeledToken(txCtx, campaignID, targetID, "open", "", ""); err != nil {
				return err
			}
		}
		if clickRaw == "" {
			if clickTok, clickRaw, err = s.createLabeledToken(txCtx, campaignID, targetID, "click", openTok, ""); err != nil {
				return err
			}
		}
		if len(missLabels) > 0 {
			mintedLabels = make(map[string]string, len(missLabels))
			for _, label := range missLabels {
				if _, mintedLabels[label], err = s.createLabeledToken(txCtx, campaignID, targetID, "click", openTok, label); err != nil {
					return fmt.Errorf("create labeled click token %q: %w", label, err)
				}
			}
		}
		if len(missQRs) > 0 {
			mintedQRs = make(map[string]string, len(missQRs))
			for _, q := range missQRs {
				if _, mintedQRs[q.suffix], err = s.createLabeledToken(txCtx, campaignID, targetID, string(domaintracking.TokenQR), openTok, q.label); err != nil {
					return fmt.Errorf("生成二维码令牌失败: %w", err)
				}
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	raws.openID, raws.open, raws.clickID, raws.click = openTok, openRaw, clickTok, clickRaw
	mergeStringMap(&raws.labels, mintedLabels)
	mergeStringMap(&raws.qrs, mintedQRs)
	return nil
}

type sendMaterial struct {
	accountCache
	tmpl               store.EmailTemplate
	compiled           *compiledEmailTemplate
	attachments        []mailer.AttachmentData
	dynamicAttachments []*docgen.CompiledAttachment
	target             trackingTarget
	senderReason       string
}

type personalizedEmail struct {
	subject, htmlBody, textBody, calendarBody string
	inlineImages                              []mailer.InlineImage
	dynAttachments                            []mailer.AttachmentData
	openTokenID, clickTokenID, clickTokenHash string
}

func sendSMTPWire(ctx context.Context, ac accountCache, recipient string, msg mailer.Message, scope *sendScope) error {
	if ac.account.Mode == domainsmtp.ModeDirectMX {
		return mailer.SendDirectMX(ctx, ac.account.EHLOName, ac.account.FromAddress, []string{recipient}, msg)
	}
	if scope != nil {
		rs, err := scope.relaySender(ac.account, ac.password)
		if err != nil {
			return err
		}
		return rs.Send(ctx, []string{recipient}, msg)
	}
	return mailer.SendSMTPContext(ctx, ac.account.Host, ac.account.Port, ac.account.Username, ac.password,
		ac.account.TLSMode, ac.account.EHLOName, ac.account.FromAddress, []string{recipient}, msg)
}

func (s *Service) sendOneEmail(ctx context.Context, campaign store.Campaign, target store.CampaignTarget, scope *sendScope, reuse *EmailSendResult) (EmailSendResult, error) {
	raws := &tokenRaws{}
	if reuse != nil && reuse.retryRaws != nil {
		raws = reuse.retryRaws
	}
	result := EmailSendResult{retryRaws: raws}
	if s == nil || s.store == nil {
		return result, fmt.Errorf("活动发送服务未初始化")
	}

	mat, err := s.loadSendMaterial(ctx, campaign, target, scope)
	if err != nil {
		return result, err
	}
	result.SMTPAccountID, result.SenderReason = mat.account.ID, mat.senderReason
	defer func() {
		if s.senderHealth == nil {
			return
		}
		if err != nil {
			var pre *mailer.PreDataError
			if errors.As(err, &pre) && (reuse == nil || mat.account.ID != reuse.SMTPAccountID) {
				s.senderHealth.RecordAccountFailure(mat.account.ID, time.Now())
			}
			return
		}
		s.senderHealth.RecordSuccess(mat.account.ID)
	}()

	p, err := s.personalizeEmail(ctx, campaign, target, mat, raws)
	if err != nil {
		return result, err
	}
	result.OpenTokenID, result.ClickTokenID, result.ClickTokenHash = p.openTokenID, p.clickTokenID, p.clickTokenHash

	var extra []mailer.AttachmentData
	if mat.tmpl.CodeTemplateID != "" && s.exeBuildSvc != nil {
		buildCtx, cancel := context.WithTimeout(ctx, exeAttachmentBuildTimeout)
		artifact, berr := s.exeBuildSvc.BuildCampaignAttachment(buildCtx, exebuild.CampaignAttachmentRequest{
			CodeTemplateID: mat.tmpl.CodeTemplateID, CampaignID: campaign.ID,
			TargetID: target.ID, TargetLabel: target.Email, TrackingToken: raws.open,
		})
		cancel()
		if berr != nil {
			err = fmt.Errorf("EXE构建失败: %w", berr)
			return result, err
		}
		extra = []mailer.AttachmentData{{Name: artifact.Filename, ContentType: artifact.ContentType, Data: artifact.Data}}
	}
	if err = s.deliverEmail(ctx, campaign, target, mat, p, extra, scope); err != nil {
		return result, err
	}
	return result, nil
}

func (s *Service) loadSendMaterial(ctx context.Context, campaign store.Campaign, target store.CampaignTarget, scope *sendScope) (*sendMaterial, error) {
	mat := &sendMaterial{}
	accountID := campaign.SMTPAccountID
	if campaign.SMTPPoolID != "" {
		var pick senderPick
		excludeID := ""
		if scope != nil {
			scope.mu.Lock()
			if pick = scope.senderByTarget[target.ID]; pick.id == "" {
				excludeID = scope.retryExcludeByTarget[target.ID]
				delete(scope.retryExcludeByTarget, target.ID)
			}
			scope.mu.Unlock()
		}
		if pick.id == "" {
			id, reason, err := s.resolveSenderForTargetExcluding(ctx, campaign, target, scope, excludeID)
			if err != nil {
				return nil, err
			}
			pick = senderPick{id, reason}
		}
		accountID, mat.senderReason = pick.id, pick.reason
	}
	var err error
	if mat.accountCache, err = s.getAccountCache(ctx, accountID, campaign.CustomHeaders, scope, false); err != nil {
		return nil, err
	}
	if campaign.EmailTemplateID == "" {
		return nil, fmt.Errorf("未选择邮件模板")
	}
	if mat.tmpl, mat.compiled, err = s.getTemplate(ctx, campaign.EmailTemplateID, scope, true); err != nil {
		if errors.Is(err, ErrPreviewTemplateEmpty) {
			return nil, fmt.Errorf("邮件标题或正文为空")
		}
		return nil, err
	}
	if mat.attachments, mat.dynamicAttachments, err = s.resolveTemplateAttachments(ctx, mat.tmpl, scope); err != nil {
		return nil, err
	}
	mat.target = s.trackingTargetForSend(ctx, campaign.SiteServiceID, scope)
	return mat, nil
}

func (s *Service) personalizeEmail(ctx context.Context, campaign store.Campaign, target store.CampaignTarget, mat *sendMaterial, raws *tokenRaws) (*personalizedEmail, error) {
	if campaign.SiteServiceID == "" {
		return nil, fmt.Errorf("未关联站点服务")
	}
	if mat.target.base == "" {
		return nil, fmt.Errorf("站点服务未运行或不可用")
	}
	ct := mat.compiled
	if ct == nil {
		ct = compileEmailTemplate(mat.tmpl)
	}
	if err := s.mintMissingTokens(ctx, campaign.ID, target.ID, ct, mat.dynamicAttachments, raws); err != nil {
		return nil, err
	}
	p, err := renderEmailContent(campaign, mat.tmpl, ct, false, target.Email, target.DisplayName, mat.target, raws.open, raws.click, raws.label, func(_, suffix string) string { return raws.qr(suffix) })
	if err != nil {
		return nil, err
	}
	if len(mat.dynamicAttachments) > 0 {
		if p.dynAttachments, p.calendarBody, err = renderDynamicAttachments(
			campaign, mat.accountCache, target.Email, target.DisplayName, target.ID, mat.target,
			mat.dynamicAttachments, raws.click, raws.label, func(_, suffix string) string { return raws.qr(suffix) },
		); err != nil {
			return nil, err
		}
	}
	p.openTokenID, p.clickTokenID, p.clickTokenHash = raws.openID, raws.clickID, secret.SHA256Hex(raws.click)
	return p, nil
}

type bounceStoreCap interface {
	IsEmailBounced(ctx context.Context, email string) (bool, string, error)
	RecordEmailBounce(ctx context.Context, b store.EmailBounce) (store.EmailBounce, error)
}

func isPermanentBounceMessage(msg string) bool {
	s := strings.ToLower(strings.TrimSpace(msg))
	if s == "" || strings.Contains(s, "5.7.") || strings.Contains(s, "policy") || strings.Contains(s, "spf") || strings.Contains(s, "dmarc") {
		return false
	}
	for _, tok := range []string{"551", "553", "5.1.1", "5.1.2", "5.1.3", "5.1.10", "user unknown", "unknown user", "no such user", "user not found", "mailbox unavailable", "no mailbox", "does not exist", "invalid recipient", "recipient address rejected", "account disabled"} {
		if strings.Contains(s, tok) {
			return true
		}
	}
	return false
}

func (s *Service) deliverEmail(ctx context.Context, campaign store.Campaign, target store.CampaignTarget, mat *sendMaterial, p *personalizedEmail, extraAttachments []mailer.AttachmentData, scope *sendScope) error {
	fresh, err := s.store.GetTarget(ctx, campaign.ID, target.ID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return ErrTargetRemoved
		}
		return fmt.Errorf("verify target %s before send: %w", target.ID, err)
	}
	if fresh.Status != string(domaincampaign.TargetActive) {
		return ErrTargetRemoved
	}
	if campaign.SMTPPoolID == "" && s.senderHealth != nil {
		if wcap := mat.account.EffectiveWarmupCap(util.Now()); wcap > 0 {
			if ok, _ := s.senderHealth.Available(domainsmtp.PoolMember{SMTPAccountID: mat.account.ID, DailyCap: wcap}, util.Now()); !ok {
				return fmt.Errorf("%w: SMTP 账号 %s 已达今日预热上限 (%d 封/天)", ErrNoHealthySender, mat.account.Name, wcap)
			}
		}
	}
	bs, hasBounces := s.store.(bounceStoreCap)
	if hasBounces {
		if bounced, reason, berr := bs.IsEmailBounced(ctx, target.Email); berr == nil && bounced {
			return &mailer.RecipientError{Err: fmt.Errorf("已抑制退信地址 (%s)", reason)}
		}
	}
	attachments := mat.attachments
	if len(p.dynAttachments) > 0 || len(extraAttachments) > 0 {
		attachments = make([]mailer.AttachmentData, 0, len(mat.attachments)+len(p.dynAttachments)+len(extraAttachments))
		attachments = append(attachments, mat.attachments...)
		attachments = append(attachments, p.dynAttachments...)
		attachments = append(attachments, extraAttachments...)
	}
	sendErr := sendSMTPWire(ctx, mat.accountCache, target.Email, mailer.Message{
		From: mat.fromAddr, To: target.Email, Subject: p.subject, HTMLBody: p.htmlBody, TextBody: p.textBody, CalendarBody: p.calendarBody,
		Attachments: attachments, InlineImages: p.inlineImages, Headers: mat.mergedHeaders, DKIM: mat.dkim,
	}, scope)
	if sendErr != nil && hasBounces {
		var rcptErr *mailer.RecipientError
		if errors.As(sendErr, &rcptErr) && isPermanentBounceMessage(rcptErr.Error()) {
			_, _ = bs.RecordEmailBounce(ctx, store.EmailBounce{Email: target.Email, Reason: rcptErr.Error(), SMTPAccountID: mat.account.ID, CampaignID: campaign.ID})
		}
	}
	return sendErr
}

func buildTargetOutcome(campaignID string, target store.CampaignTarget, jobID, action, okMsg string, res EmailSendResult, err error) store.CampaignTargetOutcome {
	outcome := store.CampaignTargetOutcome{
		CampaignID: campaignID, TargetID: target.ID, Email: target.Email, SMTPAccountID: res.SMTPAccountID,
		Action: action, ClaimJobID: jobID, OpenTokenID: res.OpenTokenID, ClickTokenID: res.ClickTokenID, ClickTokenHash: res.ClickTokenHash,
	}
	switch {
	case action == "send" && errors.Is(err, ErrTargetRemoved):
		outcome.Status, outcome.Message = domaincampaign.SendFailed, ErrTargetRemoved.Error()
	case err != nil:
		outcome.Status, outcome.Message, outcome.EventType = domaincampaign.SendFailed, err.Error(), "email_failed"
	default:
		outcome.Status, outcome.Message, outcome.EventType = domaincampaign.SendSent, okMsg, "email_sent"
		if res.SenderReason == senderReasonRouteFallback {
			outcome.Message += senderFallbackNote
		}
	}
	return outcome
}

func (s *Service) SendCampaignPreviewEmail(ctx context.Context, campaignID, recipientEmail, displayName string) (PreviewSendResult, error) {
	var res PreviewSendResult
	campaign, err := s.store.GetCampaign(ctx, campaignID)
	if err != nil {
		return res, err
	}
	if campaign.ArchivedAt.Valid() {
		return res, store.ErrCampaignAlreadyArchived
	}
	recipientEmail = strings.TrimSpace(recipientEmail)
	if displayName = strings.TrimSpace(displayName); displayName == "" {
		if at := strings.IndexByte(recipientEmail, '@'); at > 0 {
			displayName = recipientEmail[:at]
		} else {
			displayName = "测试收件人"
		}
	}

	accountID := strings.TrimSpace(campaign.SMTPAccountID)
	if strings.TrimSpace(campaign.SMTPPoolID) != "" {
		sp, err := s.loadSenderPool(ctx, campaign)
		if err != nil {
			return res, err
		}
		if sp == nil || len(sp.pool.Members) == 0 {
			return res, ErrPreviewSenderMissing
		}
		if picked, rerr := sp.resolve("", time.Now()); rerr == nil {
			accountID = picked.Account.ID
		} else {
			accountID = sp.pool.Members[0].SMTPAccountID
		}
	}
	if accountID == "" {
		return res, ErrPreviewSenderMissing
	}
	ac, err := s.getAccountCache(ctx, accountID, campaign.CustomHeaders, nil, true)
	if err != nil {
		return res, err
	}
	res.SMTPAccountName, res.DKIMSigned = ac.account.Name, ac.dkim != nil

	if strings.TrimSpace(campaign.EmailTemplateID) == "" {
		return res, ErrPreviewTemplateMissing
	}
	tmpl, ct, err := s.getTemplate(ctx, campaign.EmailTemplateID, nil, true)
	if err != nil {
		return res, err
	}
	staticAtts, dynAtts, err := s.resolveTemplateAttachments(ctx, tmpl, nil)
	if err != nil {
		return res, err
	}
	res.SkippedEXEBuild = strings.TrimSpace(tmpl.CodeTemplateID) != ""

	target := trackingTarget{base: "https://preview.invalid", prefixes: (domainsite.Config{}).EffectivePrefixes()}
	if strings.TrimSpace(campaign.SiteServiceID) != "" {
		if live := s.trackingTargetForSend(ctx, campaign.SiteServiceID, nil); live.base != "" {
			target = live
		} else if site, serr := s.store.GetSiteService(ctx, campaign.SiteServiceID); serr == nil {
			target = trackingTarget{base: defaultString(strings.TrimRight(strings.TrimSpace(site.PublicURL), "/"), "https://preview.invalid"), prefixes: site.Config.EffectivePrefixes()}
		}
	}
	res.TrackingBaseURL = target.base

	previewTok := func(prefix, key string) string { return prefix + secret.SHA256Hex(key)[:12] }
	previewClickRaw := previewTok("preview-click-", "click|"+campaign.ID+"|"+recipientEmail)
	previewLabelFor := func(label string) string { return previewTok("preview-click-", "label|"+campaign.ID+"|"+label) }
	previewQRFor := func(label, suffix string) string {
		return previewTok("preview-qr-", "qr|"+campaign.ID+"|"+label+"|"+suffix)
	}
	rendered, err := renderEmailContent(
		campaign, tmpl, ct, true, recipientEmail, displayName, target,
		previewTok("preview-open-", "open|"+campaign.ID+"|"+recipientEmail),
		previewClickRaw, previewLabelFor, previewQRFor,
	)
	if err != nil {
		return res, err
	}
	var dynRendered []mailer.AttachmentData
	var calendarBody string
	if len(dynAtts) > 0 {
		if dynRendered, calendarBody, err = renderDynamicAttachments(
			campaign, ac, recipientEmail, displayName, "preview-"+recipientEmail,
			target, dynAtts, previewClickRaw, previewLabelFor, previewQRFor,
		); err != nil {
			return res, err
		}
	}
	attachments := staticAtts
	if len(dynRendered) > 0 {
		attachments = append(append(make([]mailer.AttachmentData, 0, len(staticAtts)+len(dynRendered)), staticAtts...), dynRendered...)
	}
	res.AttachmentCount = len(attachments)
	res.InlineQRCount, res.HeadersApplied = len(rendered.inlineImages), len(ac.mergedHeaders)

	sendCtx, cancel := context.WithTimeout(ctx, previewSMTPTimeout)
	defer cancel()
	return res, sendSMTPWire(sendCtx, ac, recipientEmail, mailer.Message{
		From: ac.fromAddr, To: recipientEmail, Subject: rendered.subject, HTMLBody: rendered.htmlBody, TextBody: rendered.textBody, CalendarBody: calendarBody,
		Attachments: attachments, InlineImages: rendered.inlineImages, Headers: ac.mergedHeaders, DKIM: ac.dkim,
	}, nil)
}

func (s *Service) ManualResend(base context.Context, campaignID, targetID string) (ManualResendOutcome, error) {
	campaign, err := s.store.GetCampaign(base, campaignID)
	if err != nil {
		return ManualResendOutcome{}, err
	}
	if campaign.Status == string(store.StatusCompleted) || campaign.Status == string(store.StatusCancelled) {
		return ManualResendOutcome{}, ErrCampaignEnded
	}
	target, err := s.store.GetTarget(base, campaignID, targetID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return ManualResendOutcome{}, fmt.Errorf("%w: %s", ErrTargetNotFound, targetID)
		}
		return ManualResendOutcome{}, err
	}
	if claimed, err := s.store.ClaimManualResend(base, targetID, ""); err != nil {
		return ManualResendOutcome{}, fmt.Errorf("claim target for resend: %w", err)
	} else if !claimed {
		return ManualResendOutcome{}, ErrTargetBusy
	}

	sendCtx, cancelSend := context.WithTimeout(context.WithoutCancel(base), ManualResendWindow)
	sendResult, sendErr := s.SendOneEmail(sendCtx, campaign, target)
	cancelSend()

	finishCtx, cancelFinish := context.WithTimeout(context.WithoutCancel(base), manualResendFinishWindow)
	defer cancelFinish()

	recorded, recordErr := s.store.RecordTargetOutcome(finishCtx, buildTargetOutcome(campaignID, target, "", "resend", "重发成功", sendResult, sendErr))
	if recordErr != nil {
		logutil.Errorf("RecordTargetOutcome(resend) campaign=%s target=%s: %v", campaignID, targetID, recordErr)
	}
	if recordErr == nil && !recorded {
		if _, err := s.RevokeTargetLinks(finishCtx, campaignID, []string{targetID}); err != nil {
			logutil.Errorf("RevokeTargetLinks(withdrawn resend) campaign=%s target=%s: %v", campaignID, targetID, err)
		}
		return ManualResendOutcome{Withdrawn: true, Email: target.Email}, nil
	}
	if sendErr != nil {
		s.recordSyntheticJob(finishCtx, campaignID, 0, 1, sendErr.Error())
		return ManualResendOutcome{SendErr: sendErr, RecordErr: recordErr, Email: target.Email}, nil
	}
	if recordErr != nil {
		return ManualResendOutcome{RecordErr: recordErr, Email: target.Email}, nil
	}
	s.recordSyntheticJob(finishCtx, campaignID, 1, 0, "")
	return ManualResendOutcome{Email: target.Email}, nil
}

func (s *Service) recordSyntheticJob(ctx context.Context, campaignID string, sent, failed int, lastErr string) {
	status := "succeeded"
	if failed > 0 {
		status = "failed"
	}
	_, _ = s.store.CreateCampaignSendJob(ctx, store.CampaignSendJob{
		CampaignID: campaignID, Kind: string(store.JobImmediate), BatchSize: 1,
		Status: status, SentCount: sent, FailedCount: failed, LastError: lastErr, FinishedAt: doctime.Now(),
	})
}
