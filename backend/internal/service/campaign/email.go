package campaign

import (
	"context"
	"errors"
	"fmt"
	"mime"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"phishguard/internal/api/shared"
	"phishguard/internal/attachmentfile"
	"phishguard/internal/doctime"
	domaincampaign "phishguard/internal/domain/campaign"
	domainsite "phishguard/internal/domain/site"
	domainsmtp "phishguard/internal/domain/smtp"
	domaintracking "phishguard/internal/domain/tracking"
	"phishguard/internal/logutil"
	"phishguard/internal/secret"
	"phishguard/internal/payload/build"
	"phishguard/internal/service/mailer"
	"phishguard/internal/store"
	"phishguard/internal/util"
)

const (
	exeAttachmentBuildTimeout = 2 * time.Minute
	qrModulePixels            = 8
	qrDisplayPixels           = 160
	siteBaseCacheTTL          = 5 * time.Second
	entryTokenChars           = 20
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
	ErrTargetPending          = errors.New("target has not been sent yet")
	ErrTargetNotFound         = errors.New("target not found")
)

type EmailSendResult struct {
	OpenTokenID, ClickTokenID, ClickTokenHash string
	retryRaws                                 *tokenRaws
	retryAttachments                          []mailer.AttachmentData
	retryArtifactName, retryArtifactPassword  string
	SMTPAccountID, SenderReason               string
}

type PreviewSendResult struct {
	SMTPAccountName string
	DKIMSigned      bool
	HeadersApplied  int
	InlineQRCount   int
	AttachmentCount int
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
	scope := emptySendScope()
	scope.relayPool = s.relayPool
	return s.sendOneEmail(ctx, campaign, target, scope, nil)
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
	name, contentType string
	encoded           []byte
}

type staticAttachCacheItem struct {
	encoded []byte
}

const (
	staticAttachCacheMaxEntries = 32
	staticAttachCacheMaxBytes   = 64 << 20
)

func (s *Service) getEncodedStaticAttachment(key string) ([]byte, bool) {
	if s == nil || key == "" {
		return nil, false
	}
	s.attachCacheMu.Lock()
	defer s.attachCacheMu.Unlock()
	item, ok := s.attachCache[key]
	if !ok {
		return nil, false
	}
	for i, k := range s.attachCacheOrder {
		if k == key {
			if i > 0 {
				copy(s.attachCacheOrder[1:i+1], s.attachCacheOrder[:i])
				s.attachCacheOrder[0] = key
			}
			break
		}
	}
	return item.encoded, true
}

func (s *Service) putEncodedStaticAttachment(key string, encoded []byte) {
	if s == nil || key == "" || len(encoded) > staticAttachCacheMaxBytes/2 {
		return
	}
	s.attachCacheMu.Lock()
	defer s.attachCacheMu.Unlock()
	if s.attachCache == nil {
		s.attachCache = make(map[string]*staticAttachCacheItem, 8)
	}
	if old, ok := s.attachCache[key]; ok {
		s.attachCacheBytes -= int64(len(old.encoded))
	} else {
		s.attachCacheOrder = append([]string{key}, s.attachCacheOrder...)
	}
	s.attachCache[key] = &staticAttachCacheItem{encoded: encoded}
	s.attachCacheBytes += int64(len(encoded))
	for len(s.attachCacheOrder) > staticAttachCacheMaxEntries || (s.attachCacheBytes > staticAttachCacheMaxBytes && len(s.attachCacheOrder) > 1) {
		victim := s.attachCacheOrder[len(s.attachCacheOrder)-1]
		s.attachCacheOrder = s.attachCacheOrder[:len(s.attachCacheOrder)-1]
		if old, ok := s.attachCache[victim]; ok {
			s.attachCacheBytes -= int64(len(old.encoded))
			delete(s.attachCache, victim)
		}
	}
}

type sendScope struct {
	mu             sync.RWMutex
	entries        map[string]*attachmentCacheEntry
	senderPool     *senderPool
	senderPoolID   string
	senderByTarget map[string]senderPick
	accounts       map[string]accountCache
	template       *store.EmailTemplate
	templateID     string
	compiled       *compiledEmailTemplate
	siteBase       map[string]siteBaseCache
	relayPool      *mailer.RelayPool
	unitPaths      map[string]string
	banned         map[string]string
	bannedLoaded   bool
	claimedActive  map[string]struct{}
}

func emptySendScope() *sendScope {
	return &sendScope{
		entries: map[string]*attachmentCacheEntry{}, senderByTarget: map[string]senderPick{},
		accounts: map[string]accountCache{},
		siteBase: map[string]siteBaseCache{}, unitPaths: map[string]string{},
		claimedActive: map[string]struct{}{},
	}
}

func (sc *sendScope) markClaimedActive(targetID string) {
	if sc == nil || targetID == "" {
		return
	}
	sc.mu.Lock()
	sc.claimedActive[targetID] = struct{}{}
	sc.mu.Unlock()
}

func (sc *sendScope) clearClaimedActive(targetID string) {
	if sc == nil || targetID == "" {
		return
	}
	sc.mu.Lock()
	delete(sc.claimedActive, targetID)
	sc.mu.Unlock()
}

func (sc *sendScope) isClaimedActive(targetID string) bool {
	if sc == nil || targetID == "" {
		return false
	}
	sc.mu.RLock()
	_, ok := sc.claimedActive[targetID]
	sc.mu.RUnlock()
	return ok
}

func (sc *sendScope) relaySender(acc store.SMTPAccount, password string) (*mailer.RelaySender, error) {
	return sc.relayPool.Get(acc.ID, acc.Host, acc.Port, acc.Username, password, acc.TLSMode, acc.EHLOName, acc.FromAddress)
}

func (s *Service) newSendScope(ctx context.Context, campaign store.Campaign) *sendScope {
	scope := emptySendScope()
	scope.relayPool = s.relayPool
	if campaign.EmailTemplateID == "" {
		return scope
	}
	tmpl, _, err := s.getTemplate(ctx, campaign.EmailTemplateID, scope, false)
	if err != nil {
		return nil
	}
	if len(tmpl.AttachmentIDs) > 0 {
		if _, err := s.resolveTemplateAttachments(ctx, tmpl, scope); err != nil {
			return nil
		}
	}
	if campaign.SiteServiceID != "" {
		_ = s.trackingTargetForSend(ctx, campaign.SiteServiceID, scope)
	}
	if sp, serr := s.cachedSenderPool(ctx, campaign, scope); serr == nil && sp != nil {
		for _, m := range sp.pool.Members {
			_, _ = s.getAccountCache(ctx, m.SMTPAccountID, campaign.CustomHeaders, scope, false)
		}
		for id := range sp.routedOnly {
			_, _ = s.getAccountCache(ctx, id, campaign.CustomHeaders, scope, false)
		}
	}
	return scope
}

func (s *Service) getAccountCache(ctx context.Context, accountID string, campaignHeaders map[string]string, scope *sendScope, skipEmptyPassword bool) (accountCache, error) {
	var preloaded store.SMTPAccount
	hasPreloaded := false
	if scope != nil {
		scope.mu.RLock()
		ac, ok := scope.accounts[accountID]
		if !ok && scope.senderPool != nil {
			preloaded, hasPreloaded = scope.senderPool.accounts[accountID]
		}
		scope.mu.RUnlock()
		if ok {
			return ac, nil
		}
	}
	var (
		account store.SMTPAccount
		err     error
	)
	if hasPreloaded {
		account = preloaded
	} else {
		account, err = s.store.GetSMTPAccount(ctx, accountID)
		if err != nil {
			return accountCache{}, fmt.Errorf("获取SMTP配置失败: %w", err)
		}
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

func (s *Service) resolveTemplateAttachments(ctx context.Context, tmpl store.EmailTemplate, scope *sendScope) ([]mailer.AttachmentData, error) {
	if len(tmpl.AttachmentIDs) == 0 {
		return nil, nil
	}
	staticOut := make([]mailer.AttachmentData, 0, len(tmpl.AttachmentIDs))
	for _, aid := range tmpl.AttachmentIDs {
		if scope != nil {
			scope.mu.RLock()
			e, ok := scope.entries[aid]
			scope.mu.RUnlock()
			if ok && e != nil {
				staticOut = append(staticOut, mailer.AttachmentData{Name: e.name, ContentType: e.contentType, EncodedBody: e.encoded})
				continue
			}
		}
		att, err := s.store.GetAttachment(ctx, aid)
		if err != nil {
			return nil, fmt.Errorf("读取邮件附件 %s 失败: %w", aid, err)
		}
		if strings.TrimSpace(s.attachmentDir) == "" {
			return nil, fmt.Errorf("邮件模板配置了附件，但附件存储目录未配置")
		}
		cacheKey := ""
		if att.StorageName != "" && att.SHA256 != "" {
			cacheKey = att.StorageName + ":" + att.SHA256
		}
		encoded, hit := s.getEncodedStaticAttachment(cacheKey)
		if !hit {
			path, err := attachmentfile.StoragePath(s.attachmentDir, att.StorageName)
			if err != nil {
				return nil, fmt.Errorf("附件 %s 存储路径无效: %w", att.Name, err)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return nil, fmt.Errorf("读取邮件附件文件 %s 失败: %w", att.Name, err)
			}
			encoded = mailer.EncodeAttachmentBody(data)
			if encoded == nil {
				encoded = []byte{}
			}
			s.putEncodedStaticAttachment(cacheKey, encoded)
		}
		if scope != nil {
			scope.mu.Lock()
			scope.entries[aid] = &attachmentCacheEntry{
				name: att.Name, contentType: att.ContentType,
				encoded: encoded,
			}
			scope.mu.Unlock()
		}
		staticOut = append(staticOut, mailer.AttachmentData{Name: att.Name, ContentType: att.ContentType, EncodedBody: encoded})
	}
	return staticOut, nil
}

func (s *Service) findTrackingTarget(ctx context.Context, siteServiceID string) trackingTarget {
	if siteServiceID == "" || s.siteRunner == nil {
		return trackingTarget{}
	}
	if ss, err := s.store.GetSiteService(ctx, siteServiceID); err == nil && s.siteRunner.IsRunning(ss.ID) {
		return s.trackingTargetWithEntry(ctx, ss)
	}
	return trackingTarget{}
}

func (s *Service) newToken(campaignID, targetID, tokenType, parentID, label string) (store.TrackingToken, string, error) {
	raw, err := secret.Code(entryTokenChars)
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

func (s *Service) mintTemplateTokens(
	ctx context.Context, ct *compiledEmailTemplate, raws *tokenRaws,
	mint func(txCtx context.Context, tokenType, parentID, label string) (string, string, error),
) error {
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
	openTok, openRaw, clickTok, clickRaw := raws.openID, raws.open, raws.clickID, raws.click
	if openRaw != "" && clickRaw != "" && len(missLabels) == 0 && len(missQRs) == 0 {
		return nil
	}
	var mintedLabels, mintedQRs map[string]string
	err := s.runInTx(ctx, func(txCtx context.Context) error {
		var err error
		if openRaw == "" {
			if openTok, openRaw, err = mint(txCtx, string(domaintracking.TokenOpen), "", ""); err != nil {
				return err
			}
		}
		if clickRaw == "" {
			if clickTok, clickRaw, err = mint(txCtx, string(domaintracking.TokenClick), openTok, ""); err != nil {
				return err
			}
		}
		if len(missLabels) > 0 {
			mintedLabels = make(map[string]string, len(missLabels))
			for _, label := range missLabels {
				if _, mintedLabels[label], err = mint(txCtx, string(domaintracking.TokenClick), openTok, label); err != nil {
					return fmt.Errorf("create labeled click token %q: %w", label, err)
				}
			}
		}
		if len(missQRs) > 0 {
			mintedQRs = make(map[string]string, len(missQRs))
			for _, q := range missQRs {
				if _, mintedQRs[q.suffix], err = mint(txCtx, string(domaintracking.TokenQR), openTok, q.label); err != nil {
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

func (s *Service) mintMissingTokens(ctx context.Context, campaignID, targetID string, ct *compiledEmailTemplate, raws *tokenRaws) error {
	return s.mintTemplateTokens(ctx, ct, raws, func(txCtx context.Context, tokenType, parentID, label string) (string, string, error) {
		return s.createLabeledToken(txCtx, campaignID, targetID, tokenType, parentID, label)
	})
}

type sendMaterial struct {
	accountCache
	tmpl               store.EmailTemplate
	compiled           *compiledEmailTemplate
	attachments        []mailer.AttachmentData
	target             trackingTarget
	senderReason       string
	effectiveCap       int
	effectiveHourlyCap int
}

type personalizedEmail struct {
	subject, htmlBody, textBody               string
	inlineImages                              []mailer.InlineImage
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
	var cachedExtra []mailer.AttachmentData
	if reuse != nil {
		if reuse.retryRaws != nil {
			raws = reuse.retryRaws
		}
		cachedExtra = reuse.retryAttachments
	}
	result := EmailSendResult{retryRaws: raws, retryAttachments: cachedExtra}
	if reuse != nil {
		result.retryArtifactName, result.retryArtifactPassword = reuse.retryArtifactName, reuse.retryArtifactPassword
	}
	if s == nil || s.store == nil {
		return result, fmt.Errorf("活动发送服务未初始化")
	}

	// Pre-check target liveness and bounce suppression BEFORE minting tokens or compiling EXE attachments.
	// Skip the redundant GetTarget read when ClaimTargetSend already proved status='active' in this batch.
	if !scope.isClaimedActive(target.ID) {
		fresh, err := s.store.GetTarget(ctx, campaign.ID, target.ID)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return result, ErrTargetRemoved
			}
			return result, fmt.Errorf("verify target %s before send: %w", target.ID, err)
		}
		if fresh.Status != string(domaincampaign.TargetActive) {
			return result, ErrTargetRemoved
		}
	}
	if scope != nil && scope.bannedLoaded {
		if reason, banned := scope.banned[strings.ToLower(strings.TrimSpace(target.Email))]; banned {
			return result, &mailer.RecipientError{Err: formatBannedEmailErr(reason)}
		}
	} else if banned, reason, berr := s.store.IsEmailBanned(ctx, target.Email); berr == nil && banned {
		return result, &mailer.RecipientError{Err: formatBannedEmailErr(reason)}
	}

	mat, err := s.loadSendMaterial(ctx, campaign, target, scope)
	if err != nil {
		return result, err
	}
	result.SMTPAccountID, result.SenderReason = mat.account.ID, mat.senderReason

	if s.senderHealth != nil {
		now := util.Now()
		capToCheck := mat.effectiveCap
		hourlyCapToCheck := mat.effectiveHourlyCap
		if !s.senderHealth.Reserve(domainsmtp.PoolMember{SMTPAccountID: mat.account.ID, DailyCap: capToCheck, HourlyCap: hourlyCapToCheck}, now) {
			if campaign.SMTPPoolID == "" && (capToCheck > 0 || hourlyCapToCheck > 0) {
				return result, fmt.Errorf("%w: SMTP 账号 %s 已达发送上限或已熔断", ErrNoHealthySender, mat.account.Name)
			}
			return result, ErrNoHealthySender
		}
		defer func() {
			if err != nil {
				s.senderHealth.ReleaseReservation(mat.account.ID)
				var pre *mailer.PreDataError
				if errors.As(err, &pre) && (reuse == nil || mat.account.ID != reuse.SMTPAccountID) {
					tripped, consecutive := s.senderHealth.RecordAccountFailure(mat.account.ID, time.Now())
					if tripped {
						logutil.Warnf("sender_pool: smtp account %q (%s) circuit breaker OPEN for %v after %d consecutive pre-DATA failures (campaign=%s target=%s err=%v)",
							mat.account.Name, mat.account.ID, breakerCooldown, breakerThreshold, campaign.ID, target.Email, err)
					} else {
						logutil.Warnf("sender_pool: smtp account %q (%s) pre-DATA failure %d/%d (campaign=%s target=%s err=%v)",
							mat.account.Name, mat.account.ID, consecutive, breakerThreshold, campaign.ID, target.Email, err)
					}
				}
				return
			}
			s.senderHealth.CommitReservation(mat.account.ID)
		}()
	}

	extra := cachedExtra
	artifactName, artifactPassword := result.retryArtifactName, result.retryArtifactPassword
	if len(extra) == 0 && campaign.BuildRecipeID != "" {
		var att mailer.AttachmentData
		att, artifactName, artifactPassword, err = s.buildCampaignArtifact(ctx, campaign, target.ID, target.Email, "campaign")
		if err != nil {
			return result, err
		}
		extra = []mailer.AttachmentData{att}
		result.retryAttachments = extra
		result.retryArtifactName, result.retryArtifactPassword = artifactName, artifactPassword
	}
	p, err := s.personalizeEmail(ctx, campaign, target, mat, raws, artifactName, artifactPassword)
	if err != nil {
		return result, err
	}
	result.OpenTokenID, result.ClickTokenID, result.ClickTokenHash = p.openTokenID, p.clickTokenID, p.clickTokenHash
	if err = s.deliverEmail(ctx, campaign, target, mat, p, extra, scope); err != nil {
		return result, err
	}
	return result, nil
}

func attachmentContentType(kind, filename string) string {
	if kind == "zip" {
		return "application/zip"
	}
	if ct := mime.TypeByExtension(filepath.Ext(filename)); ct != "" {
		return ct
	}
	if kind == "exe" {
		return "application/vnd.microsoft.portable-executable"
	}
	return "application/octet-stream"
}

func (s *Service) buildCampaignArtifact(ctx context.Context, campaign store.Campaign, targetID, targetLabel, source string) (mailer.AttachmentData, string, string, error) {
	if strings.TrimSpace(campaign.BuildRecipeID) == "" {
		return mailer.AttachmentData{}, "", "", nil
	}
	if s.payloadBuildSvc == nil {
		return mailer.AttachmentData{}, "", "", fmt.Errorf("构建服务未就绪，无法生成演练附件")
	}
	buildCtx, cancel := context.WithTimeout(ctx, exeAttachmentBuildTimeout)
	defer cancel()
	res, err := s.payloadBuildSvc.Build(buildCtx, build.BuildRequest{
		RecipeID: campaign.BuildRecipeID, CampaignID: campaign.ID, TargetID: targetID,
		TargetLabel: targetLabel, Source: source,
	})
	if err != nil {
		return mailer.AttachmentData{}, "", "", fmt.Errorf("EXE构建失败: %w", err)
	}
	att := mailer.AttachmentData{
		Name: res.Filename, ContentType: attachmentContentType(res.OutputKind, res.Filename), Data: res.Data,
	}
	return att, res.Filename, res.Password, nil
}

func (s *Service) loadSendMaterial(ctx context.Context, campaign store.Campaign, target store.CampaignTarget, scope *sendScope) (*sendMaterial, error) {
	mat := &sendMaterial{}
	var pick senderPick
	if scope != nil {
		scope.mu.Lock()
		if pick = scope.senderByTarget[target.ID]; pick.id != "" {
			delete(scope.senderByTarget, target.ID)
		}
		scope.mu.Unlock()
	}
	accountID := pick.id
	mat.senderReason = pick.reason
	if accountID == "" {
		if campaign.SMTPPoolID != "" || len(campaign.SenderRoutes) > 0 {
			id, reason, err := s.resolveSenderForTarget(ctx, campaign, target, scope)
			if err != nil {
				return nil, err
			}
			accountID, mat.senderReason = id, reason
		} else {
			accountID = campaign.SMTPAccountID
		}
	}
	if sp, serr := s.cachedSenderPool(ctx, campaign, scope); serr == nil && sp != nil {
		if m, ok := sp.memberOrRouted(accountID); ok {
			mat.effectiveCap = m.DailyCap
			mat.effectiveHourlyCap = m.HourlyCap
		}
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
	if mat.attachments, err = s.resolveTemplateAttachments(ctx, mat.tmpl, scope); err != nil {
		return nil, err
	}
	mat.target = s.trackingTargetForSend(ctx, campaign.SiteServiceID, scope)
	return mat, nil
}

func (s *Service) personalizeEmail(ctx context.Context, campaign store.Campaign, target store.CampaignTarget, mat *sendMaterial, raws *tokenRaws, artifactName, artifactPassword string) (*personalizedEmail, error) {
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
	if err := s.mintMissingTokens(ctx, campaign.ID, target.ID, ct, raws); err != nil {
		return nil, err
	}
	p, err := renderEmailContent(emailRenderInput{
		campaign: campaign, tmpl: mat.tmpl, compiled: ct,
		fromAddress: mat.account.FromAddress, email: target.Email, displayName: target.DisplayName,
		target: mat.target, openRaw: raws.open, clickRaw: raws.click,
		labelRawFor: raws.label, qrRawFor: func(_, suffix string) string { return raws.qr(suffix) },
		artifactName: artifactName, artifactPassword: artifactPassword,
	})
	if err != nil {
		return nil, err
	}
	p.openTokenID, p.clickTokenID, p.clickTokenHash = raws.openID, raws.clickID, secret.SHA256Hex(raws.click)
	return p, nil
}

func isPolicyRejection(lower string) bool {
	return strings.Contains(lower, "5.7.") || strings.Contains(lower, "policy") || strings.Contains(lower, "spf") || strings.Contains(lower, "dmarc")
}

func isPermanentBounceMessage(msg string) bool {
	s := strings.ToLower(strings.TrimSpace(msg))
	if s == "" || isPolicyRejection(s) {
		return false
	}
	for _, tok := range []string{"5.1.1", "5.1.2", "5.1.3", "5.1.10", "user unknown", "unknown user", "no such user", "user not found", "mailbox unavailable", "no mailbox", "does not exist", "invalid recipient", "recipient address rejected", "account disabled"} {
		if strings.Contains(s, tok) {
			return true
		}
	}
	return false
}

func isPermanentBounceRecipientErr(rcptErr *mailer.RecipientError) bool {
	if rcptErr == nil || rcptErr.Code < 500 || rcptErr.Code >= 600 {
		return false
	}
	serverMsg := strings.TrimSpace(rcptErr.ServerMsg)
	if serverMsg != "" {
		if isPolicyRejection(strings.ToLower(serverMsg)) {
			return false
		}
		if rcptErr.Code == 551 || rcptErr.Code == 553 {
			return true
		}
		return isPermanentBounceMessage(serverMsg)
	}
	return rcptErr.Code == 551 || rcptErr.Code == 553
}

func (s *Service) deliverEmail(ctx context.Context, campaign store.Campaign, target store.CampaignTarget, mat *sendMaterial, p *personalizedEmail, extraAttachments []mailer.AttachmentData, scope *sendScope) error {
	attachments := mat.attachments
	if len(extraAttachments) > 0 {
		attachments = make([]mailer.AttachmentData, 0, len(mat.attachments)+len(extraAttachments))
		attachments = append(attachments, mat.attachments...)
		attachments = append(attachments, extraAttachments...)
	}
	sendErr := sendSMTPWire(ctx, mat.accountCache, target.Email, mailer.Message{
		From: mat.fromAddr, To: target.Email, Subject: p.subject, HTMLBody: p.htmlBody, TextBody: p.textBody,
		Attachments: attachments, InlineImages: p.inlineImages, Headers: mat.mergedHeaders, DKIM: mat.dkim,
	}, scope)
	if sendErr != nil {
		var rcptErr *mailer.RecipientError
		if errors.As(sendErr, &rcptErr) && isPermanentBounceRecipientErr(rcptErr) {
			if _, uerr := s.store.UpsertBannedEmail(ctx, store.BannedEmail{
				Email: target.Email, Source: domainsmtp.BanSourceAuto, Reason: rcptErr.Error(),
				SMTPAccountID: mat.account.ID, CampaignID: campaign.ID,
			}); uerr == nil && s.onEmailBanned != nil {
				s.onEmailBanned(target.Email)
			}
		}
	}
	return sendErr
}

func formatBannedEmailErr(reason string) error {
	if r := strings.TrimSpace(reason); r != "" {
		return fmt.Errorf("已封禁邮箱 (%s)", r)
	}
	return fmt.Errorf("已封禁邮箱")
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
	recipientEmail = mailer.BareEmailAddress(recipientEmail)
	if displayName = strings.TrimSpace(displayName); displayName == "" {
		if at := strings.IndexByte(recipientEmail, '@'); at > 0 {
			displayName = recipientEmail[:at]
		} else {
			displayName = "测试收件人"
		}
	}

	accountID, err := s.resolvePreviewSenderAccount(ctx, campaign, nil)
	if err != nil {
		return res, err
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
	attachments, err := s.resolveTemplateAttachments(ctx, tmpl, nil)
	if err != nil {
		return res, err
	}
	artifactName, artifactPassword := "", ""
	if campaign.BuildRecipeID != "" {
		att, name, password, berr := s.buildCampaignArtifact(ctx, campaign, "", recipientEmail, "campaign_preview")
		if berr != nil {
			return res, berr
		}
		attachments = append(attachments, att)
		artifactName, artifactPassword = name, password
	}

	target := trackingTarget{base: "https://preview.invalid", prefixes: (domainsite.Config{}).EffectivePrefixes()}
	if strings.TrimSpace(campaign.SiteServiceID) != "" {
		if live := s.trackingTargetForSend(ctx, campaign.SiteServiceID, nil); live.base != "" {
			target = live
		} else if site, serr := s.store.GetSiteService(ctx, campaign.SiteServiceID); serr == nil {
			target = s.trackingTargetWithEntry(ctx, site)
			if target.base == "" {
				target.base = "https://preview.invalid"
			}
		}
	}

	previewTok := func(prefix, key string) string { return prefix + secret.SHA256Hex(key)[:12] }
	previewClickRaw := previewTok("preview-click-", "click|"+campaign.ID+"|"+recipientEmail)
	previewLabelFor := func(label string) string { return previewTok("preview-click-", "label|"+campaign.ID+"|"+label) }
	previewQRFor := func(label, suffix string) string {
		return previewTok("preview-qr-", "qr|"+campaign.ID+"|"+label+"|"+suffix)
	}
	rendered, err := renderEmailContent(emailRenderInput{
		campaign: campaign, tmpl: tmpl, compiled: ct,
		fromAddress: ac.account.FromAddress, email: recipientEmail, displayName: displayName,
		target: target, openRaw: previewTok("preview-open-", "open|"+campaign.ID+"|"+recipientEmail),
		clickRaw: previewClickRaw, labelRawFor: previewLabelFor, qrRawFor: previewQRFor,
		artifactName: artifactName, artifactPassword: artifactPassword,
	})
	if err != nil {
		return res, err
	}
	res.AttachmentCount = len(attachments)
	res.InlineQRCount, res.HeadersApplied = len(rendered.inlineImages), len(ac.mergedHeaders)

	sendCtx, cancel := context.WithTimeout(ctx, previewSMTPTimeout)
	defer cancel()
	return res, sendSMTPWire(sendCtx, ac, recipientEmail, mailer.Message{
		From: ac.fromAddr, To: recipientEmail, Subject: rendered.subject, HTMLBody: rendered.htmlBody, TextBody: rendered.textBody,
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
	if target.SendStatus == string(domaincampaign.SendPending) {
		return ManualResendOutcome{}, ErrTargetPending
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

	if errors.Is(sendErr, ErrNoHealthySender) || errors.Is(sendErr, ErrRoutedSenderUnavailable) {
		if err := s.store.ReleaseTargetClaim(finishCtx, targetID, ""); err != nil {
			logutil.Errorf("ReleaseTargetClaim(resend unavailable) campaign=%s target=%s: %v", campaignID, targetID, err)
		}
		return ManualResendOutcome{SendErr: sendErr, Email: target.Email}, nil
	}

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
