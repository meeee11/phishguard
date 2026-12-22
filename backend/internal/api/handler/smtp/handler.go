package smtp

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"fishtool/internal/api/dto"
	"fishtool/internal/api/handler/crud"
	"fishtool/internal/api/response"
	"fishtool/internal/api/shared"
	"fishtool/internal/doctime"
	"fishtool/internal/logutil"
	"fishtool/internal/service/mailer"
	"fishtool/internal/store"
	"fishtool/pkg/apperr"
	"fishtool/pkg/contract"
	"fishtool/pkg/i18n"
	"fishtool/pkg/msg"
)

type Handler struct {
	store         store.Store
	secret        shared.SecretCipher
	audit         shared.AuditFn
	onTestSuccess func(accountID string)
}

func New(st store.Store, sec shared.SecretCipher, a shared.AuditFn) *Handler {
	return &Handler{store: st, secret: sec, audit: a}
}

func (h *Handler) SetBreakerClear(fn func(id string)) { h.onTestSuccess = fn }

var poolErrRules = []crud.ErrRule{
	{Target: store.ErrNotFound, Make: apperr.NewNotFoundKey, Key: "smtp.pool_not_found"},
	{Target: store.ErrSmtpPoolNameExists, Make: apperr.NewConflictKey, Key: "smtp.pool_name_exists"},
	{Target: store.ErrSmtpPoolInUse, Make: apperr.NewConflictKey, Key: "smtp.pool_in_use"},
	{Target: store.ErrSmtpPoolMemberMissing, Make: apperr.NewValidationKey, Key: "smtp.pool_member_missing"},
	{Target: store.ErrSmtpPoolRouteMissing, Make: apperr.NewValidationKey, Key: "smtp.pool_route_missing"},
}

func checkPool(err error, key string) { crud.MustMappedErr(err, key, poolErrRules) }

func (h *Handler) accountResponse(a store.SMTPAccount) dto.SMTPAccountResponse {
	resp := dto.SMTPAccountResponseFromStore(a)
	if a.DKIMPrivateKeyEnc != "" && h.secret != nil {
		if pemStr, err := h.secret.Decrypt(a.DKIMPrivateKeyEnc, shared.LabelSMTPDKIMKey); err == nil && pemStr != "" {
			if txt, err := mailer.DKIMPublicKeyTXTRecord(pemStr); err == nil {
				resp.DKIMDNSRecord = txt
			}
		}
	}
	return resp
}

func (h *Handler) mustEncryptInto(dst *string, plain, label, errMsg string) {
	if plain != "" {
		enc, err := h.secret.Encrypt(plain, label)
		crud.CheckInt(err, errMsg)
		*dst = enc
	}
}

func (h *Handler) Get(w http.ResponseWriter, r *http.Request) {
	if acct, ok := crud.GetByID(w, r, r.PathValue("id"), h.store.GetSMTPAccount, "smtp.not_found", "smtp.query_failed"); ok {
		response.WriteJSON(w, http.StatusOK, h.accountResponse(acct))
	}
}

func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	page, pageSize, q := 0, 0, r.URL.Query()
	page, pageSize = shared.PageParams(r)
	list, total, err := h.store.ListSMTPAccounts(r.Context(), strings.TrimSpace(q.Get("q")), strings.TrimSpace(q.Get("health")), page, pageSize)
	crud.WriteListResponse(w, r, dto.SMTPAccountResponsesFromStore(list), total, page, pageSize, err, "smtp.query_failed")
}

func (h *Handler) Create(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		req := crud.MustDecodeValid[dto.CreateSMTPAccountRequest](r)
		acct := req.SMTPAccount()
		h.mustEncryptInto(&acct.PasswordEncrypted, req.Password, shared.LabelSMTPPassword, "encrypt failed")
		h.mustEncryptInto(&acct.DKIMPrivateKeyEnc, strings.TrimSpace(req.DKIMPrivateKey), shared.LabelSMTPDKIMKey, "encrypt dkim key failed")
		created, err := h.store.CreateSMTPAccount(r.Context(), acct)
		crud.CheckInt(err, "create failed")
		crud.Audit(h.audit, r, "smtp_account_created", "smtp_account", created.ID, "{}")
		response.WriteJSON(w, http.StatusCreated, h.accountResponse(created))
	})
}

func smtpAuditSnap(a store.SMTPAccount) map[string]any {
	return map[string]any{
		"name": a.Name, "mode": a.Mode, "host": a.Host, "port": a.Port, "username": a.Username,
		"from_name": a.FromName, "from_address": a.FromAddress, "tls_mode": a.TLSMode,
		"ehlo_name": a.EHLOName, "status": a.Status, "dkim_enabled": a.DKIMEnabled,
		"dkim_domain": a.DKIMDomain, "dkim_selector": a.DKIMSelector,
		"warmup_enabled": a.WarmupEnabled, "warmup_start_cap": a.WarmupStartCap, "warmup_daily_step": a.WarmupDailyStep,
		"min_interval_sec": a.MinIntervalSec, "daily_cap": a.DailyCap, "hourly_cap": a.HourlyCap,
	}
}

func setOpt[T any](dst, src *T) {
	if src != nil {
		*dst = *src
	}
}

func (h *Handler) Update(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		existing, err := h.store.GetSMTPAccount(r.Context(), r.PathValue("id"))
		existing = crud.Lookup("smtp.not_found", "smtp.query_failed", existing, err)
		req := crud.MustDecode[dto.UpdateSMTPAccountRequest](r)
		if !crud.EnsureRevision(w, r, req.ExpectedRevision, existing.UpdatedAt.UnixMilli()) {
			return
		}
		crud.MustValid(req.Validate(r.Context()))
		before := existing
		setOpt(&existing.Name, req.Name)
		setOpt(&existing.Host, req.Host)
		setOpt(&existing.Port, req.Port)
		setOpt(&existing.Username, req.Username)
		if req.Password != nil {
			h.mustEncryptInto(&existing.PasswordEncrypted, *req.Password, shared.LabelSMTPPassword, "encrypt failed")
		}
		setOpt(&existing.FromName, req.FromName)
		if req.FromAddress != nil {
			existing.FromAddress = mailer.BareEmailAddress(*req.FromAddress)
		}
		setOpt(&existing.TLSMode, req.TLSMode)
		setOpt(&existing.Mode, req.Mode)
		setOpt(&existing.EHLOName, req.EHLOName)
		setOpt(&existing.Status, req.Status)
		setOpt(&existing.DKIMEnabled, req.DKIMEnabled)
		if req.DKIMDomain != nil {
			existing.DKIMDomain = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(*req.DKIMDomain), "."))
		}
		if req.DKIMSelector != nil {
			existing.DKIMSelector = strings.TrimSpace(*req.DKIMSelector)
		}
		if req.ClearDKIMKey {
			existing.DKIMPrivateKeyEnc = ""
		}
		if req.DKIMPrivateKey != nil {
			h.mustEncryptInto(&existing.DKIMPrivateKeyEnc, strings.TrimSpace(*req.DKIMPrivateKey), shared.LabelSMTPDKIMKey, "encrypt dkim key failed")
		}
		if req.CustomHeaders != nil {
			existing.CustomHeaders = mailer.NormalizeCustomHeaders(*req.CustomHeaders)
		}
		if req.WarmupEnabled != nil {
			was := existing.WarmupEnabled
			existing.WarmupEnabled = *req.WarmupEnabled
			if existing.WarmupEnabled && (!was || !existing.WarmupStartedAt.Valid()) {
				existing.WarmupStartedAt = doctime.Now()
			}
		}
		setOpt(&existing.WarmupStartCap, req.WarmupStartCap)
		setOpt(&existing.WarmupDailyStep, req.WarmupDailyStep)
		setOpt(&existing.MinIntervalSec, req.MinIntervalSec)
		setOpt(&existing.DailyCap, req.DailyCap)
		setOpt(&existing.HourlyCap, req.HourlyCap)
		if req.ResetWarmup && existing.WarmupEnabled {
			existing.WarmupStartedAt = doctime.Now()
		}
		if existing.WarmupEnabled {
			if existing.WarmupStartCap < 1 || existing.WarmupStartCap > 1000000 {
				response.WriteValidationErrors(w, r, map[string][]string{"warmup_start_cap": {i18n.T(r.Context(), "validator.out_of_range")}})
				return
			}
			if existing.WarmupDailyStep < 0 || existing.WarmupDailyStep > 1000000 {
				response.WriteValidationErrors(w, r, map[string][]string{"warmup_daily_step": {i18n.T(r.Context(), "validator.out_of_range")}})
				return
			}
		}
		if existing.DKIMEnabled {
			fe := map[string][]string{}
			if strings.TrimSpace(existing.DKIMDomain) == "" {
				fe["dkim_domain"] = []string{i18n.T(r.Context(), "smtp.dkim_domain_required")}
			}
			if strings.TrimSpace(existing.DKIMSelector) == "" {
				fe["dkim_selector"] = []string{i18n.T(r.Context(), "smtp.dkim_selector_required")}
			}
			if existing.DKIMPrivateKeyEnc == "" {
				fe["dkim_private_key"] = []string{i18n.T(r.Context(), "smtp.dkim_key_required")}
			}
			if len(fe) > 0 {
				response.WriteValidationErrors(w, r, fe)
				return
			}
		}
		if existing.Mode == "direct_mx" {
			existing.Host, existing.Port, existing.Username, existing.PasswordEncrypted = "", 0, "", ""
			if (req.Username != nil && *req.Username != "") || (req.Password != nil && *req.Password != "") {
				response.WriteValidationErrors(w, r, map[string][]string{"username": {i18n.T(r.Context(), "smtp.direct_mx_no_credentials")}})
				return
			}
		} else {
			fe := map[string][]string{}
			if strings.TrimSpace(existing.Host) == "" {
				fe["host"] = []string{i18n.T(r.Context(), "validator.required")}
			}
			if existing.Port < 1 || existing.Port > 65535 {
				fe["port"] = []string{i18n.RenderCtx(r.Context(), msg.M("validator.range", msg.Params{"min": 1, "max": 65535}))}
			}
			if strings.TrimSpace(existing.Username) != "" && existing.PasswordEncrypted != "" && existing.TLSMode != "tls" && existing.TLSMode != "starttls" {
				fe["tls_mode"] = []string{i18n.RenderCtx(r.Context(), msg.M(contract.PrecheckSMTPTLSRequired, msg.Params{"mode": existing.TLSMode}))}
			}
			if len(fe) > 0 {
				response.WriteValidationErrors(w, r, fe)
				return
			}
			if before.PasswordEncrypted != "" && (req.Password == nil || *req.Password == "") &&
				(!strings.EqualFold(strings.TrimSpace(existing.Host), strings.TrimSpace(before.Host)) || existing.Port != before.Port) {
				response.WriteValidationErrors(w, r, map[string][]string{"password": {"re-enter password when changing SMTP host or port"}})
				return
			}
		}
		updated, err := h.store.UpdateSMTPAccount(r.Context(), existing)
		updated = crud.Lookup("smtp.not_found", "smtp.update_failed", updated, err)
		crud.Audit(h.audit, r, "smtp_account_updated", "smtp_account", updated.ID, shared.AuditChangeDiff(updated.Name, smtpAuditSnap(before), smtpAuditSnap(updated)))
		response.WriteJSON(w, http.StatusOK, h.accountResponse(updated))
	})
}

func (h *Handler) Delete(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		id := r.PathValue("id")
		if err := h.store.DeleteSMTPAccount(r.Context(), id); err != nil {
			switch {
			case errors.Is(err, store.ErrNotFound):
				crud.Fail(apperr.NewNotFoundKey(msg.M("smtp.not_found", nil)))
			case errors.Is(err, store.ErrSMTPAccountInUse):
				count, _ := h.store.CountCampaignsUsingSMTPAccount(r.Context(), id)
				crud.Fail(apperr.NewConflictKey(msg.M(contract.SMTPInUseCampaigns, msg.Params{"count": count})))
			case errors.Is(err, store.ErrSmtpPoolInUse):
				crud.Fail(apperr.NewConflictKey(msg.M("smtp.pool_member_in_use", nil)))
			default:
				crud.CheckInt(err, "delete failed")
			}
		}
		crud.Audit(h.audit, r, "smtp_account_deleted", "smtp_account", id, "{}")
		w.WriteHeader(http.StatusNoContent)
	})
}

func (h *Handler) BatchDelete(w http.ResponseWriter, r *http.Request) {
	crud.BatchIDs(w, r, shared.MaxBatchSize, func(ctx context.Context, id string) error {
		err := h.store.DeleteSMTPAccount(ctx, id)
		switch {
		case errors.Is(err, store.ErrSMTPAccountInUse):
			count, _ := h.store.CountCampaignsUsingSMTPAccount(ctx, id)
			return apperr.NewConflictKey(msg.M(contract.SMTPInUseCampaigns, msg.Params{"count": count}))
		case errors.Is(err, store.ErrSmtpPoolInUse):
			return apperr.NewConflictKey(msg.M("smtp.pool_member_in_use", nil))
		default:
			return err
		}
	}, h.audit, "smtp_accounts_batch_deleted", "smtp_account")
}

func (h *Handler) HandleAccountsStats(w http.ResponseWriter, r *http.Request) {
	crud.ServeMethod(w, r, map[string]func(){
		http.MethodGet: func() {
			stats, err := h.store.GetSMTPStats(r.Context(), time.Now().Format("2006-01"))
			crud.CheckInt(err, "stats failed")
			response.WriteJSON(w, http.StatusOK, stats)
		},
	})
}

func (h *Handler) DefaultFlag(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	run := func(action string, fn func(context.Context, string) error) func() {
		return func() {
			if err := fn(r.Context(), id); err != nil {
				if errors.Is(err, store.ErrNotFound) {
					crud.Fail(apperr.NewNotFoundKey(msg.M("smtp.not_found", nil)))
				}
				crud.CheckInt(err, action+" failed")
			}
			crud.Audit(h.audit, r, action, "smtp_account", id, "{}")
			w.WriteHeader(http.StatusNoContent)
		}
	}
	crud.ServeMethod(w, r, map[string]func(){
		http.MethodPost:   run("smtp_default_set", h.store.SetSMTPDefault),
		http.MethodDelete: run("smtp_default_cleared", h.store.ClearSMTPDefault),
	})
}

type testResult struct {
	Success    bool   `json:"success"`
	Message    string `json:"message"`
	Mode       string `json:"mode,omitempty"`
	DurationMs int64  `json:"duration_ms,omitempty"`
	TLSActive  bool   `json:"tls_active,omitempty"`
	TLSVersion string `json:"tls_version,omitempty"`
}

func (h *Handler) TestConnection(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		id := r.PathValue("id")
		req := crud.MustDecodeValid[dto.TestSMTPConnectionRequest](r)
		acct, err := h.store.GetSMTPAccount(r.Context(), id)
		acct = crud.Lookup("smtp.not_found", "smtp.query_failed", acct, err)
		if req.ValidateOnly {
			crud.ReqVal(acct.Mode != "direct_mx", "smtp.test_validate_direct_mx")
			password, err := h.secret.Decrypt(acct.PasswordEncrypted, shared.LabelSMTPPassword)
			crud.CheckInt(err, "decrypt failed")
			probe, probeErr := mailer.ProbeSMTPContext(r.Context(), acct.Host, acct.Port, acct.Username, password, acct.TLSMode, acct.EHLOName)
			h.recordTestOutcome(r.Context(), id, probeErr == nil)
			res := testResult{Success: probeErr == nil, Mode: "validate_only", DurationMs: probe.DurationMs, TLSActive: probe.TLSActive, TLSVersion: probe.TLSVersion}
			if probeErr != nil {
				res.Message = i18n.RenderCtx(r.Context(), msg.M("smtp.test_failed", msg.Params{"error": probeErr.Error()}))
			} else {
				meta, _ := json.Marshal(map[string]any{"validate_only": true, "duration_ms": probe.DurationMs})
				crud.Audit(h.audit, r, "smtp_test_validate", "smtp_account", id, string(meta))
				res.Message = i18n.RenderCtx(r.Context(), msg.M("smtp.test_validated", msg.Params{"ms": probe.DurationMs}))
			}
			response.WriteJSON(w, http.StatusOK, res)
			return
		}
		if shared.MCPDisallowSending(r.Context()) {
			crud.Fail(apperr.New(apperr.ErrForbidden, "MCP sending is disabled: cannot send SMTP test email"))
		}
		started := time.Now()
		sendErr, internal := h.probeAccountDetailed(r.Context(), acct, req.TestEmail, i18n.T(r.Context(), "smtp.probe_purpose_account"))
		crud.Check(internal)
		h.recordTestOutcome(r.Context(), id, sendErr == nil)
		res := testResult{Success: sendErr == nil, Mode: "send", DurationMs: time.Since(started).Milliseconds()}
		if sendErr != nil {
			res.Message = i18n.RenderCtx(r.Context(), msg.M("smtp.test_failed", msg.Params{"error": sendErr.Error()}))
		} else {
			meta, _ := json.Marshal(map[string]string{"test_email": req.TestEmail})
			crud.Audit(h.audit, r, "smtp_test_send", "smtp_account", id, string(meta))
			res.Message = i18n.RenderCtx(r.Context(), msg.M("smtp.test_sent", msg.Params{"email": req.TestEmail}))
		}
		response.WriteJSON(w, http.StatusOK, res)
	})
}

func (h *Handler) recordTestOutcome(ctx context.Context, id string, ok bool) {
	if ok && h.onTestSuccess != nil {
		h.onTestSuccess(id)
	}
	if err := h.store.RecordSMTPTestResult(ctx, id, ok); err != nil {
		logutil.Errorf("smtp: record test result (%v) for %s: %v", ok, id, err)
	}
}

func (h *Handler) ListPools(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		pools, err := h.store.ListSmtpPools(r.Context())
		crud.CheckInt(err, "list pools failed")
		if pools == nil {
			pools = []store.SmtpPool{}
		}
		response.WriteJSON(w, http.StatusOK, pools)
	})
}

func (h *Handler) CreatePool(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		created, err := h.store.CreateSmtpPool(r.Context(), crud.MustDecodeValid[dto.SmtpPoolRequest](r).Pool())
		checkPool(err, "smtp.pool_create_failed")
		crud.Audit(h.audit, r, "smtp_pool_created", "smtp_pool", created.ID, "{}")
		response.WriteJSON(w, http.StatusCreated, created)
	})
}

func (h *Handler) GetPool(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		pool, err := h.store.GetSmtpPool(r.Context(), r.PathValue("id"))
		checkPool(err, "smtp.pool_query_failed")
		response.WriteJSON(w, http.StatusOK, pool)
	})
}

func (h *Handler) UpdatePool(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		id := r.PathValue("id")
		_, err := h.store.GetSmtpPool(r.Context(), id)
		checkPool(err, "smtp.pool_query_failed")
		p := crud.MustDecodeValid[dto.SmtpPoolRequest](r).Pool()
		p.ID = id
		updated, err := h.store.UpdateSmtpPool(r.Context(), p)
		checkPool(err, "smtp.pool_update_failed")
		crud.Audit(h.audit, r, "smtp_pool_updated", "smtp_pool", id, "{}")
		response.WriteJSON(w, http.StatusOK, updated)
	})
}

func (h *Handler) DeletePool(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		id := r.PathValue("id")
		checkPool(h.store.DeleteSmtpPool(r.Context(), id), "smtp.pool_delete_failed")
		crud.Audit(h.audit, r, "smtp_pool_deleted", "smtp_pool", id, "{}")
		w.WriteHeader(http.StatusNoContent)
	})
}

const dnsCheckTimeout = 6 * time.Second

func dnsRec(status, query string, recs []string, detail string) dto.DNSRecordCheck {
	if recs == nil {
		recs = []string{}
	}
	return dto.DNSRecordCheck{Status: status, Query: query, Records: recs, Detail: detail}
}

func (h *Handler) CheckDNS(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		acct, err := h.store.GetSMTPAccount(r.Context(), r.PathValue("id"))
		acct = crud.Lookup("smtp.not_found", "smtp.query_failed", acct, err)
		addr := strings.TrimSpace(acct.FromAddress)
		at := strings.LastIndex(addr, "@")
		crud.ReqVal(at >= 0 && at+1 < len(addr), "smtp.from_domain_invalid")
		domain := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(addr[at+1:]), "."))
		ctx, cancel := context.WithTimeout(r.Context(), dnsCheckTimeout)
		defer cancel()
		res := &net.Resolver{}
		var mxC, spfC, dmarcC, dkimC dto.DNSRecordCheck
		var wg sync.WaitGroup
		for _, task := range []struct {
			dst *dto.DNSRecordCheck
			fn  func() dto.DNSRecordCheck
		}{
			{&mxC, func() dto.DNSRecordCheck { return checkMX(ctx, res, domain) }},
			{&spfC, func() dto.DNSRecordCheck { return checkSPF(ctx, res, domain) }},
			{&dmarcC, func() dto.DNSRecordCheck { return checkDMARC(ctx, res, domain) }},
			{&dkimC, func() dto.DNSRecordCheck { return checkDKIM(ctx, res, acct, domain) }},
		} {
			wg.Add(1)
			go func() { defer wg.Done(); *task.dst = task.fn() }()
		}
		wg.Wait()
		overall := "pass"
		for _, c := range []dto.DNSRecordCheck{mxC, spfC, dmarcC, dkimC} {
			if c.Status == "fail" {
				overall = "fail"
				break
			}
			if c.Status == "warn" {
				overall = "warn"
			}
		}
		response.WriteJSON(w, http.StatusOK, dto.SMTPDNSCheckResponse{
			Domain: domain, MX: mxC, SPF: spfC, DMARC: dmarcC, DKIM: dkimC,
			OverallStatus: overall, CheckedAt: time.Now().UTC().Format(time.RFC3339),
		})
	})
}

func filterTXTs(txts []string, pred func(string) bool) []string {
	var out []string
	for _, t := range txts {
		if pred(strings.ToLower(strings.TrimSpace(t))) {
			out = append(out, t)
		}
	}
	return out
}

func checkMX(ctx context.Context, r *net.Resolver, domain string) dto.DNSRecordCheck {
	mxs, err := r.LookupMX(ctx, domain)
	if err != nil || len(mxs) == 0 {
		detail := "no MX records found"
		if err != nil {
			detail = err.Error()
		}
		return dnsRec("warn", domain, nil, detail)
	}
	recs := make([]string, 0, len(mxs))
	for _, m := range mxs {
		recs = append(recs, fmt.Sprintf("%d %s", m.Pref, strings.TrimSuffix(m.Host, ".")))
	}
	return dnsRec("pass", domain, recs, fmt.Sprintf("%d MX record(s)", len(recs)))
}

func checkSPF(ctx context.Context, r *net.Resolver, domain string) dto.DNSRecordCheck {
	txts, err := r.LookupTXT(ctx, domain)
	if err != nil {
		return dnsRec("fail", domain, nil, err.Error())
	}
	spf := filterTXTs(txts, func(s string) bool { return strings.HasPrefix(s, "v=spf1") })
	if len(spf) == 0 {
		return dnsRec("fail", domain, nil, "missing v=spf1 TXT record")
	}
	if len(spf) > 1 {
		return dnsRec("warn", domain, spf, "multiple v=spf1 TXT records found (RFC 7208 permerror)")
	}
	rec := strings.ToLower(spf[0])
	switch {
	case strings.Contains(rec, "+all"):
		return dnsRec("fail", domain, spf, "SPF uses +all (allows any sender)")
	case strings.Contains(rec, "?all"):
		return dnsRec("warn", domain, spf, "SPF uses neutral ?all")
	case strings.Contains(rec, "-all") || strings.Contains(rec, "~all"):
		return dnsRec("pass", domain, spf, "valid SPF policy")
	default:
		return dnsRec("warn", domain, spf, "SPF missing explicit -all or ~all terminator")
	}
}

func checkDMARC(ctx context.Context, r *net.Resolver, domain string) dto.DNSRecordCheck {
	host := "_dmarc." + domain
	txts, err := r.LookupTXT(ctx, host)
	if err != nil {
		return dnsRec("warn", host, nil, "no DMARC TXT record found")
	}
	dmarc := filterTXTs(txts, func(s string) bool { return strings.HasPrefix(s, "v=dmarc1") })
	if len(dmarc) == 0 {
		return dnsRec("warn", host, nil, "missing v=DMARC1 record")
	}
	rec := strings.ToLower(dmarc[0])
	switch {
	case strings.Contains(rec, "p=reject") || strings.Contains(rec, "p=quarantine"):
		return dnsRec("pass", host, dmarc, "enforced DMARC policy")
	case strings.Contains(rec, "p=none"):
		return dnsRec("warn", host, dmarc, "DMARC is in monitor mode (p=none)")
	default:
		return dnsRec("warn", host, dmarc, "DMARC record present without explicit p= tag")
	}
}

func checkDKIM(ctx context.Context, r *net.Resolver, account store.SMTPAccount, fallbackDomain string) dto.DNSRecordCheck {
	if !account.DKIMEnabled || strings.TrimSpace(account.DKIMSelector) == "" {
		return dnsRec("skipped", "", nil, "DKIM signing not enabled on this account")
	}
	host := fmt.Sprintf("%s._domainkey.%s", strings.TrimSpace(account.DKIMSelector), cmp.Or(strings.TrimSpace(account.DKIMDomain), fallbackDomain))
	txts, err := r.LookupTXT(ctx, host)
	if err != nil || len(txts) == 0 {
		detail := "DKIM TXT record not found"
		if err != nil {
			detail = err.Error()
		}
		return dnsRec("fail", host, nil, detail)
	}
	dkim := filterTXTs(txts, hasNonEmptyDKIMPublicKey)
	if len(dkim) == 0 {
		if len(filterTXTs(txts, func(s string) bool { return strings.Contains(s, "p=") })) > 0 {
			return dnsRec("fail", host, txts, "DKIM public key is revoked (empty p= tag)")
		}
		return dnsRec("fail", host, txts, "TXT record missing DKIM p= public key")
	}
	return dnsRec("pass", host, dkim, "DKIM public key published")
}

func hasNonEmptyDKIMPublicKey(rec string) bool {
	for _, part := range strings.Split(rec, ";") {
		part = strings.TrimSpace(part)
		if len(part) >= 2 && (part[0] == 'p' || part[0] == 'P') {
			rest := strings.TrimSpace(part[1:])
			if strings.HasPrefix(rest, "=") && strings.TrimSpace(rest[1:]) != "" {
				return true
			}
		}
	}
	return false
}

func (h *Handler) TestPool(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		id := r.PathValue("id")
		req := crud.MustDecodeValid[dto.TestSMTPConnectionRequest](r)
		if !req.ValidateOnly && shared.MCPDisallowSending(r.Context()) {
			crud.Fail(apperr.New(apperr.ErrForbidden, "MCP sending is disabled: cannot send SMTP pool test emails"))
		}
		pool, err := h.store.GetSmtpPool(r.Context(), id)
		checkPool(err, "smtp.pool_query_failed")
		results := make([]dto.SMTPPoolTestMemberResult, len(pool.Members))
		sem := make(chan struct{}, 4)
		var wg sync.WaitGroup
		for idx, member := range pool.Members {
			wg.Add(1)
			go func(i int, accountID string) {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				started := time.Now()
				ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
				defer cancel()
				account, aerr := h.store.GetSMTPAccount(ctx, accountID)
				if aerr != nil {
					results[i] = dto.SMTPPoolTestMemberResult{SMTPAccountID: accountID, Message: aerr.Error(), LatencyMs: time.Since(started).Milliseconds()}
					return
				}
				if req.ValidateOnly {
					if account.Mode == "direct_mx" {
						results[i] = dto.SMTPPoolTestMemberResult{
							SMTPAccountID: account.ID, Name: account.Name, Success: false,
							Message:   i18n.RenderCtx(r.Context(), msg.M("smtp.test_validate_direct_mx", nil)),
							LatencyMs: time.Since(started).Milliseconds(),
						}
						return
					}
					password, derr := h.secret.Decrypt(account.PasswordEncrypted, shared.LabelSMTPPassword)
					if derr != nil {
						results[i] = dto.SMTPPoolTestMemberResult{SMTPAccountID: account.ID, Name: account.Name, Message: derr.Error(), LatencyMs: time.Since(started).Milliseconds()}
						return
					}
					probe, probeErr := mailer.ProbeSMTPContext(ctx, account.Host, account.Port, account.Username, password, account.TLSMode, account.EHLOName)
					h.recordTestOutcome(ctx, account.ID, probeErr == nil)
					res := dto.SMTPPoolTestMemberResult{SMTPAccountID: account.ID, Name: account.Name, Success: probeErr == nil, LatencyMs: probe.DurationMs}
					if probeErr != nil {
						res.Message = i18n.RenderCtx(r.Context(), msg.M("smtp.test_failed", msg.Params{"error": probeErr.Error()}))
					} else {
						res.Message = i18n.RenderCtx(r.Context(), msg.M("smtp.test_validated", msg.Params{"ms": probe.DurationMs}))
					}
					results[i] = res
					return
				}
				sendErr, internal := h.probeAccountDetailed(ctx, account, req.TestEmail, i18n.T(r.Context(), "smtp.probe_purpose_pool"))
				if internal != nil {
					sendErr = internal
				}
				h.recordTestOutcome(ctx, account.ID, sendErr == nil)
				res := dto.SMTPPoolTestMemberResult{SMTPAccountID: account.ID, Name: account.Name, Success: sendErr == nil, LatencyMs: time.Since(started).Milliseconds()}
				if sendErr != nil {
					res.Message = i18n.RenderCtx(r.Context(), msg.M("smtp.test_failed", msg.Params{"error": sendErr.Error()}))
				} else {
					res.Message = i18n.RenderCtx(r.Context(), msg.M("smtp.test_sent", msg.Params{"email": req.TestEmail}))
				}
				results[i] = res
			}(idx, member.SMTPAccountID)
		}
		wg.Wait()
		succeeded, failed := 0, 0
		for _, res := range results {
			if res.Success {
				succeeded++
			} else {
				failed++
			}
		}
		crud.Audit(h.audit, r, "smtp_pool_tested", "smtp_pool", id, fmt.Sprintf(`{"total":%d,"succeeded":%d,"failed":%d,"validate_only":%t}`, len(results), succeeded, failed, req.ValidateOnly))
		response.WriteJSON(w, http.StatusOK, dto.SMTPPoolTestResponse{PoolID: id, Total: len(results), Succeeded: succeeded, Failed: failed, Results: results})
	})
}

func (h *Handler) probeAccountDetailed(ctx context.Context, account store.SMTPAccount, toEmail, purpose string) (sendErr, internal error) {
	toEmail = mailer.BareEmailAddress(toEmail)
	fromAddr := mailer.BareEmailAddress(account.FromAddress)
	directMX, password := account.Mode == "direct_mx", ""
	if !directMX {
		var err error
		if password, err = h.secret.Decrypt(account.PasswordEncrypted, shared.LabelSMTPPassword); err != nil {
			return nil, apperr.NewInternal("decrypt failed", err)
		}
	}
	var dkimCfg *mailer.DKIMConfig
	if account.DKIMEnabled && account.DKIMPrivateKeyEnc != "" {
		pemStr, err := h.secret.Decrypt(account.DKIMPrivateKeyEnc, shared.LabelSMTPDKIMKey)
		if err != nil {
			return nil, apperr.NewInternal("decrypt dkim key failed", err)
		}
		signer, alg, err := mailer.ParseDKIMPrivateKey(pemStr)
		if err != nil {
			return nil, apperr.NewInternal("parse dkim key failed", err)
		}
		dkimCfg = &mailer.DKIMConfig{Domain: account.DKIMDomain, Selector: account.DKIMSelector, Signer: signer, Algorithm: alg}
	}
	detail := fmt.Sprintf("%s (%s:%d)", account.Name, account.Host, account.Port)
	if directMX {
		detail = i18n.RenderCtx(ctx, msg.M("smtp.probe_direct_mx", msg.Params{"name": account.Name}))
	}
	m := mailer.Message{
		From: mailer.FormatAddress(account.FromName, fromAddr), To: toEmail, Subject: i18n.T(ctx, "smtp.probe_subject"),
		TextBody: i18n.RenderCtx(ctx, msg.M("smtp.probe_body", msg.Params{"purpose": purpose, "detail": detail})),
		Headers:  account.CustomHeaders, DKIM: dkimCfg,
	}
	if directMX {
		return mailer.SendDirectMX(ctx, account.EHLOName, fromAddr, []string{toEmail}, m), nil
	}
	return mailer.SendSMTPContext(ctx, account.Host, account.Port, account.Username, password,
		account.TLSMode, account.EHLOName, fromAddr, []string{toEmail}, m), nil
}
