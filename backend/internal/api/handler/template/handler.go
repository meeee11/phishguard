package template

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"strings"
	"time"

	"fishtool/internal/api/dto"
	"fishtool/internal/api/handler/crud"
	"fishtool/internal/api/response"
	"fishtool/internal/api/shared"
	"fishtool/internal/logutil"
	"fishtool/internal/store"
	"fishtool/pkg/apperr"
	"fishtool/pkg/contract"
	"fishtool/pkg/i18n"
	"fishtool/pkg/msg"
	"fishtool/pkg/qrcode"
)

type Handler struct {
	store store.Store
	audit shared.AuditFn
}

func New(st store.Store, a shared.AuditFn) *Handler { return &Handler{store: st, audit: a} }

func mustTemplateLookup(r *http.Request, t store.EmailTemplate, err error) store.EmailTemplate {
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			crud.Fail(apperr.NewNotFound(i18n.RenderCtx(r.Context(), msg.M(contract.TemplateNotFoundNamed,
				msg.Params{"resource": i18n.T(r.Context(), "resource.email_template")}))).WithCause(err))
		}
		crud.Fail(apperr.NewInternal(string(contract.ErrorQueryFailedFor)+" resource.email_template", err))
	}
	return t
}

func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	page, pageSize, q := 0, 0, r.URL.Query()
	page, pageSize = shared.PageParams(r)
	list, total, err := h.store.ListEmailTemplates(shared.SortContext(r), q.Get("type"), strings.TrimSpace(q.Get("status")), strings.TrimSpace(q.Get("q")), page, pageSize)
	crud.WriteListResponse(w, r, list, total, page, pageSize, err, "query failed")
}

func (h *Handler) Create(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		req := crud.MustDecodeValid[dto.CreateEmailTemplateRequest](r)
		h.mustCheckAttachmentIDs(r.Context(), req.AttachmentIDs)
		t, err := h.store.CreateEmailTemplate(r.Context(), req.EmailTemplate())
		crud.CheckInt(err, "create failed")
		crud.Audit(h.audit, r, "email_template_created", "email_template", t.ID, "{}")
		response.WriteJSON(w, http.StatusCreated, t)
	})
}

func (h *Handler) Get(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		t, err := h.store.GetEmailTemplate(r.Context(), r.PathValue("id"))
		response.WriteJSON(w, http.StatusOK, mustTemplateLookup(r, t, err))
	})
}

func templateSnap(t store.EmailTemplate) map[string]any {
	return map[string]any{
		"name": t.Name, "type": t.Type, "status": t.Status, "subject": t.Subject,
		"body_html_bytes": len(t.HTMLBody), "body_text_bytes": len(t.TextBody),
	}
}

func (h *Handler) Update(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		existing, err := h.store.GetEmailTemplate(r.Context(), r.PathValue("id"))
		existing = mustTemplateLookup(r, existing, err)
		req := crud.MustDecode[dto.UpdateEmailTemplateRequest](r)
		if !crud.EnsureRevision(w, r, req.ExpectedRevision, existing.UpdatedAt.UnixMilli()) {
			return
		}
		crud.MustValid(req.Validate(r.Context()))
		before := existing
		req.ApplyTo(&existing)
		crud.MustValid(dto.ValidateEmailTemplate(r.Context(), existing))
		h.mustCheckAttachmentIDs(r.Context(), existing.AttachmentIDs)
		updated, err := h.store.UpdateEmailTemplate(r.Context(), existing)
		updated = mustTemplateLookup(r, updated, err)
		crud.Audit(h.audit, r, "email_template_updated", "email_template", updated.ID, shared.AuditChangeDiff(updated.Name, templateSnap(before), templateSnap(updated)))
		response.WriteJSON(w, http.StatusOK, updated)
	})
}

func (h *Handler) Delete(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		id := r.PathValue("id")
		if err := h.store.DeleteEmailTemplate(r.Context(), id); err != nil {
			switch {
			case errors.Is(err, store.ErrNotFound):
				crud.Fail(apperr.NewNotFound(i18n.RenderCtx(r.Context(), msg.M("template.not_found", nil))))
			case errors.Is(err, store.ErrEmailTemplateInUse):
				count, _ := h.store.CountCampaignsUsingEmailTemplate(r.Context(), id)
				crud.Fail(apperr.NewConflict(i18n.RenderCtx(r.Context(), msg.M(contract.TemplateInUseCampaigns, msg.Params{"count": count}))))
			default:
				crud.CheckInt(err, "delete failed")
			}
		}
		crud.Audit(h.audit, r, "email_template_deleted", "email_template", id, "{}")
		w.WriteHeader(http.StatusNoContent)
	})
}

func (h *Handler) mustCheckAttachmentIDs(ctx context.Context, ids []string) {
	seen := make(map[string]bool, len(ids))
	for _, aid := range ids {
		aid = strings.TrimSpace(aid)
		if aid == "" || seen[aid] {
			continue
		}
		seen[aid] = true
		if _, err := h.store.GetAttachment(ctx, aid); err != nil {
			if errors.Is(err, store.ErrNotFound) {
				crud.Fail(apperr.NewNotFoundKey(msg.M("attachment.not_found", nil)))
			}
			crud.CheckInt(err, "check attachment failed")
		}
	}
}

func (h *Handler) BatchDelete(w http.ResponseWriter, r *http.Request) {
	crud.BatchIDs(w, r, shared.MaxBatchSize, func(ctx context.Context, id string) error {
		err := h.store.DeleteEmailTemplate(ctx, id)
		if errors.Is(err, store.ErrEmailTemplateInUse) {
			count, _ := h.store.CountCampaignsUsingEmailTemplate(ctx, id)
			return apperr.NewConflictKey(msg.M(contract.TemplateInUseCampaigns, msg.Params{"count": count}))
		}
		return err
	}, h.audit, "email_templates_batch_deleted", "email_template")
}

func (h *Handler) HandleQRPreview(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		customText := strings.TrimSpace(r.URL.Query().Get("text"))
		crud.ReqVal(len(customText) <= qrcode.MaxPayloadBytes(qrcode.LevelM), "template.qr_text_too_long")
		payload, cc := "https://phish.example.com/qr/SAMPLE-TOKEN", "private, max-age=86400"
		if customText != "" {
			payload, cc = customText, "no-store"
		}
		png, err := qrcode.EncodePNG(payload, qrcode.LevelM, 8)
		crud.CheckInt(err, "render qr preview")
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", cc)
		w.WriteHeader(http.StatusOK)
		if _, err := w.Write(png); err != nil {
			logutil.Errorf("write qr preview: %v", err)
		}
	})
}

type spamIssue struct {
	Code     string  `json:"code"`
	Severity string  `json:"severity"`
	Points   float64 `json:"points"`
	Message  string  `json:"message"`
	Hint     string  `json:"hint"`
}

var (
	reStyleScriptBlock = regexp.MustCompile(`(?is)<(style|script)\b[^>]*>.*?</(style|script)>`)
	reHTMLTag          = regexp.MustCompile(`<[^>]+>`)
	reImgTag           = regexp.MustCompile(`(?i)<img\b`)
	reLoudPunct  = regexp.MustCompile(`[!?！？]{3,}|\${2,}`)
	spamTriggers = []string{
		"urgent", "act now", "verify immediately", "account suspended", "free money",
		"winner", "congratulations", "click here now", "password expired",
		"立即验证", "账号即将停用", "紧急通知", "中奖", "免费领取", "逾期冻结", "限时点击",
	}
	spamRegexRules = []struct {
		re                  *regexp.Regexp
		htmlOnly            bool
		code, sev, msg, hnt string
		pts                 float64
	}{
		{regexp.MustCompile(`(?i)<(script|iframe|object|embed|form)\b`), true, "active_html_tags", "high", "HTML contains <script>, <iframe>, or <form>", "Most corporate mail gateways block or quarantine active tags in emails.", 2.5},
		{regexp.MustCompile(`(?i)https?://(bit\.ly|tinyurl\.com|t\.cn|goo\.gl|ow\.ly|is\.gd|rb\.gy)/`), false, "url_shortener", "high", "Body references a public URL shortener", "Use your configured tracking domain instead of third-party shorteners.", 2.0},
		{regexp.MustCompile(`(?i)https?://\d{1,3}(?:\.\d{1,3}){3}(?::\d+)?(?:/|["'\s>])`), false, "bare_ip_url", "high", "Body contains a bare IP hyperlink", "Use a domain-mode site hostname to pass URL reputation checks.", 2.0},
		{regexp.MustCompile(`(?i)font-size\s*:\s*(?:0|1|2)px|display\s*:\s*none|opacity\s*:\s*0(?:\.0+)?(?:\s*[;}"']|$)`), true, "hidden_text_css", "medium", "HTML uses hidden or tiny font styling", "Hidden CSS blocks trigger Bayesian spam classifiers.", 1.2},
	}
)

func (h *Handler) HandleSpamCheck(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		req := crud.MustDecode[struct {
			Subject  string `json:"subject"`
			HTMLBody string `json:"html_body"`
			TextBody string `json:"text_body"`
		}](r)
		issues, score := make([]spamIssue, 0, 8), 0.0
		add := func(code, sev string, pts float64, m, hint string) {
			score += pts
			issues = append(issues, spamIssue{Code: code, Severity: sev, Points: pts, Message: m, Hint: hint})
		}
		subj, htmlBody, textBody := strings.TrimSpace(req.Subject), strings.TrimSpace(req.HTMLBody), strings.TrimSpace(req.TextBody)
		visibleHTML := reStyleScriptBlock.ReplaceAllString(htmlBody, " ")
		plainFromHTML := strings.TrimSpace(reHTMLTag.ReplaceAllString(visibleHTML, " "))
		if subj == "" {
			add("missing_subject", "high", 2.5, "Email subject is empty", "Provide a realistic, concise subject line.")
		} else {
			if reLoudPunct.MatchString(subj) {
				add("loud_punctuation", "medium", 1.2, "Subject contains excessive punctuation (!!! / $$$)", "Avoid repeated exclamation marks or currency symbols.")
			}
			letters, uppers := 0, 0
			for _, ch := range subj {
				if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') {
					letters++
					if ch >= 'A' && ch <= 'Z' {
						uppers++
					}
				}
			}
			if letters >= 8 && float64(uppers)/float64(letters) >= 0.7 {
				add("all_caps_subject", "medium", 1.5, "Subject is predominantly ALL CAPS", "Use natural sentence casing to avoid gateway rules.")
			}
		}
		if htmlBody == "" && textBody == "" {
			add("empty_body", "high", 3.0, "Email body is empty", "Add realistic HTML or plain-text body content.")
		}
		if htmlBody != "" && textBody == "" {
			add("missing_text_part", "low", 1.0, "HTML email has no plain-text alternative", "Supplying text_body improves MIME multipart/alternative reputation.")
		}
		bodyAll := htmlBody + " " + textBody
		for _, rule := range spamRegexRules {
			target := bodyAll
			if rule.htmlOnly {
				target = htmlBody
			}
			if rule.re.MatchString(target) {
				add(rule.code, rule.sev, rule.pts, rule.msg, rule.hnt)
			}
		}
		if reImgTag.MatchString(htmlBody) && len([]rune(plainFromHTML)) < 40 {
			add("image_heavy_ratio", "medium", 1.8, "Email is image-heavy with very little text", "Balance images with natural business copy (at least 60+ characters).")
		}
		combined := strings.ToLower(subj + "\n" + plainFromHTML + "\n" + textBody)
		var matched []string
		for _, trig := range spamTriggers {
			if strings.Contains(combined, strings.ToLower(trig)) {
				matched = append(matched, trig)
			}
		}
		if len(matched) > 0 {
			add("trigger_keywords", "medium", math.Round(math.Min(2.4, float64(len(matched))*0.8)*10)/10,
				fmt.Sprintf("Contains high-frequency spam/phishing trigger terms: %s", strings.Join(matched, ", ")),
				"Rephrase with natural internal corporate wording.")
		}
		score = math.Round(math.Min(10, score)*10) / 10
		level := "low"
		if score >= 5.5 {
			level = "high"
		} else if score >= 2.5 {
			level = "medium"
		}
		response.WriteJSON(w, http.StatusOK, map[string]any{"score": score, "max_score": 10.0, "level": level, "issues": issues})
	})
}

func (h *Handler) Clone(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		src, err := h.store.GetEmailTemplate(r.Context(), r.PathValue("id"))
		src = mustTemplateLookup(r, src, err)
		var req struct {
			Name string `json:"name"`
		}
		crud.Check(crud.DecodeOptional(r, &req))
		created, err := h.store.CreateEmailTemplate(r.Context(), store.EmailTemplate{
			Name: cmp.Or(strings.TrimSpace(req.Name), src.Name+i18n.T(r.Context(), "template.copy_suffix")), Type: src.Type, Subject: src.Subject,
			HTMLBody: src.HTMLBody, TextBody: src.TextBody, Notes: src.Notes, Status: src.Status,
			AttachmentIDs: append([]string{}, src.AttachmentIDs...), CodeTemplateID: src.CodeTemplateID, LinkLabels: src.LinkLabels,
		})
		crud.CheckInt(err, "clone template failed")
		crud.Audit(h.audit, r, "email_template_cloned", "email_template", created.ID, fmt.Sprintf(`{"source_id":%q,"name":%q}`, src.ID, created.Name))
		response.WriteJSON(w, http.StatusCreated, created)
	})
}

type portableTemplate struct {
	Name       string `json:"name"`
	Type       string `json:"type"`
	Subject    string `json:"subject"`
	HTMLBody   string `json:"html_body"`
	TextBody   string `json:"text_body"`
	Notes      string `json:"notes"`
	Status     string `json:"status"`
	LinkLabels string `json:"link_labels,omitempty"`
}

func (h *Handler) Export(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		src, err := h.store.GetEmailTemplate(r.Context(), r.PathValue("id"))
		src = mustTemplateLookup(r, src, err)
		data, err := json.MarshalIndent(map[string]any{
			"schema_version": 1, "exported_at": time.Now().UTC().Format(time.RFC3339),
			"template": portableTemplate{Name: src.Name, Type: src.Type, Subject: src.Subject, HTMLBody: src.HTMLBody, TextBody: src.TextBody, Notes: src.Notes, Status: src.Status, LinkLabels: src.LinkLabels},
		}, "", "  ")
		crud.CheckInt(err, "export template failed")
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Content-Disposition", response.AttachmentFilename("email-template-"+response.TruncateRunes(src.ID, 8)+".json"))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(data)
	})
}

func (h *Handler) Import(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		req := crud.MustDecode[struct {
			Template  *portableTemplate  `json:"template,omitempty"`
			Templates []portableTemplate `json:"templates,omitempty"`
			portableTemplate
		}](r)
		var items []portableTemplate
		if req.Template != nil {
			items = append(items, *req.Template)
		}
		items = append(items, req.Templates...)
		if len(items) == 0 && strings.TrimSpace(req.Name) != "" {
			items = append(items, req.portableTemplate)
		}
		crud.ReqVal(len(items) > 0, "template.import_empty")
		crud.ReqVal(len(items) <= 50, "template.import_limit")
		prepared := make([]store.EmailTemplate, 0, len(items))
		for _, it := range items {
			cr := dto.CreateEmailTemplateRequest{
				Name: strings.TrimSpace(it.Name), Type: cmp.Or(strings.TrimSpace(it.Type), "link"), Subject: it.Subject,
				HTMLBody: it.HTMLBody, TextBody: it.TextBody, Notes: it.Notes, Status: cmp.Or(strings.TrimSpace(it.Status), "active"), LinkLabels: it.LinkLabels,
			}
			crud.MustValid(cr.Validate(r.Context()))
			prepared = append(prepared, cr.EmailTemplate())
		}
		created := make([]store.EmailTemplate, 0, len(prepared))
		err := h.store.RunInTx(r.Context(), func(txCtx context.Context) error {
			for _, tpl := range prepared {
				t, cerr := h.store.CreateEmailTemplate(txCtx, tpl)
				if cerr != nil {
					return cerr
				}
				created = append(created, t)
			}
			return nil
		})
		crud.CheckInt(err, "import template failed")
		crud.Audit(h.audit, r, "email_templates_imported", "email_template", "", fmt.Sprintf(`{"count":%d}`, len(created)))
		if len(created) == 1 && len(req.Templates) == 0 {
			response.WriteJSON(w, http.StatusCreated, created[0])
			return
		}
		response.WriteJSON(w, http.StatusCreated, map[string]any{"imported": len(created), "count": len(created), "items": created})
	})
}
