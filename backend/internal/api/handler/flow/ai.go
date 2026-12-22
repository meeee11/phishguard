package flow

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"fishtool/internal/api/dto"
	"fishtool/internal/api/handler/crud"
	"fishtool/internal/api/response"
	domainflow "fishtool/internal/domain/flow"
	llmsvc "fishtool/internal/service/llm"
	"fishtool/internal/service/sitehost"
	"fishtool/internal/store"
	"fishtool/pkg/apperr"
	"fishtool/pkg/i18n"
	"fishtool/pkg/msg"
)

type LLMProviderResolver func(ctx context.Context, configID, modelOverride string) (llmsvc.Provider, store.LLMConfig, *apperr.AppError)

func (h *Handler) SetLLMResolver(fn LLMProviderResolver) { h.llmResolver = fn }

func (h *Handler) resolveLLM(ctx context.Context, configID, modelOverride string) (llmsvc.Provider, store.LLMConfig) {
	if h.llmResolver == nil {
		crud.Fail(apperr.NewPreconditionKey(msg.M("llm.none_configured_short", nil)))
	}
	provider, cfg, aerr := h.llmResolver(ctx, configID, modelOverride)
	if aerr != nil {
		crud.Fail(aerr)
	}
	return provider, cfg
}

func stylePresetGuidance(preset, themePreset string) string {
	return formatDesignSystemDirective(resolveDesignSystem(preset, themePreset))
}

func pageTypeGuidance(pageType, submitPolicy string) string {
	switch pageType {
	case string(domainflow.PageStatic):
		return `Page type is "static":
- Present clear structured information or interactive call-to-action cards.
- For interactive continuation buttons, use <button type="button" data-flow-action="confirm"> (or semantic action slug) or data-flow-navigate="/next-path" directly — NEVER wrap static action buttons inside <form> and NEVER use dead href="#" links.`
	case string(domainflow.PageDelay):
		return `Page type is "delay":
- Render a clean centered processing/verification state card with a pure-CSS @keyframes spinner.
- MUST include a visible countdown holder using <span data-flow-countdown>5</span> so PHISHGUARD's timer script updates it live.`
	default:
		retryNote := ""
		if submitPolicy == string(domainflow.SubmitAllowRetry) {
			retryNote = "\n- This page uses allow_retry: MUST include an empty styled <div data-flow-error class=\"flow-error\" role=\"alert\" style=\"display:none\"></div> inside <form> (PHISHGUARD sets its textContent and display:block dynamically)."
		}
		return `Page type is "form":
- MUST include <form method="POST"> with NO external action attribute (do NOT set action="http://..." or action="/login") and NO novalidate attribute.
- Do NOT write custom JavaScript submit listeners (no onsubmit, no e.preventDefault() on submit, no fetch()). PHISHGUARD automatically injects the runtime submission script.
- Every visible <input>, <select>, and <textarea> MUST have a concise lowercase name="..." attribute (e.g., email, confirm_code, employee_id, department, verify_code) paired with a <label for="...">.
- Pre-fill work email inputs with value="{{.target.Email}}" (NEVER use {{.flow.email}} on an entry form because {{.flow.*}} is only populated AFTER an earlier step submits; keep inputs editable instead of readonly).
- Include an EMPTY <div data-flow-error class="flow-error" role="alert" style="display:none"></div> inside <form> with refined error banner styling (soft red background #fef2f2, border #fecaca, text #b91c1c, border-radius 10px, padding 10px 12px).
- Include a clear full-width <button type="submit"> with hover, active, and disabled states.` + retryNote
	}
}

const antiSlopDiscipline = `ANTI-AI-SLOP & CRAFT DISCIPLINE (NON-NEGOTIABLE):
- Purpose over template: build ONLY what the task genuinely requires. Do NOT pad forms with unsolicited dashed metadata rows, fake stats, fake audit notices, or grey reminder boxes below the submit button unless explicitly requested.
- Ban AI visual tells:
  * NEVER use purple/violet-to-blue gradients, decorative gradient top stripes (e.g. 4px rainbow/blue bars), or blurred ambient glow blobs (filter: blur).
  * NEVER place decorative rounded pill eyebrow badges (e.g. "● 步骤 1" or uppercase status pills) above headlines — if indicating steps, use plain understated text ("步骤 1 / 2").
  * NEVER use raw emojis (🔒, ⚠️, ✅, 🛡️, 📧, etc.) as UI icons or list markers. Use crisp typography or at most 1 small geometric inline <svg> mark.
  * NEVER use cookie-cutter 3-column icon-in-rounded-square feature cards.
  * NEVER write cliché marketing fluff ("赋能", "安全护航", "无缝体验", "Elevate", "Seamless"). Write concise, plain, authentic internal IT/HR/InfoSec prose.
- Hard CSS craft floor:
  * Declare ALL colors in :root custom properties and reference var(--...) consistently.
  * NEVER write "transition: all" — transition only explicit properties (e.g. border-color, background-color, box-shadow).
  * ALWAYS include clear :focus-visible keyboard focus styles, and wrap animations in @media (prefers-reduced-motion: reduce) when using @keyframes.`

const pageGenSystemBase = `You are a Principal UI/UX Frontend Engineer authoring landing pages for PHISHGUARD, an authorized internal enterprise security awareness training and phishing-drill platform.

NON-NEGOTIABLE OUTPUT & RUNTIME RULES:
1. Output ONLY a single complete, valid HTML5 document starting with <!DOCTYPE html> and ending with </html>. Output ZERO markdown code fences, ZERO backticks, and ZERO explanations before or after the HTML.
2. Concise, complete output budget: keep CSS crisp and compact (~60–110 lines, compact rules rather than verbose multi-line declarations; total HTML ideally 2,800–6,800 characters) so the complete document ALWAYS closes cleanly with </body></html> and streams rapidly.
3. 100% self-contained and offline-reliable: put all styles inside a single <style> tag in <head>. NEVER reference external CDNs, external CSS, external JS, Google Fonts, or external image URLs (zero http:// or https:// in <link>, <script>, or <img>).
4. Responsive & accessible craft:
   - MUST include <meta charset="utf-8"> and <meta name="viewport" content="width=device-width, initial-scale=1">.
   - Use clean system font stack: -apple-system, BlinkMacSystemFont, "Segoe UI", "PingFang SC", "Hiragino Sans GB", "Microsoft YaHei", sans-serif.
   - Maintain WCAG AA contrast (>= 4.5:1), intentional whitespace, optical alignment, and clean responsive stacking down to 360px mobile screens.
5. Exact PHISHGUARD Go-template variables ONLY:
   - Target / Campaign / Page: {{.target.DisplayName}}, {{.target.Email}}, {{.target.OrgPath}}, {{.target.Tags}}, {{.campaign.OrgName}}, {{.campaign.Name}}, {{.page.Title}}, {{.page.Path}}
   - Previously submitted values (Step 2+ ONLY): {{.flow.<field_name>}}, {{.var.<var_name>}}
   - NEVER invent syntax like {{name}}, {{email}}, {{.Name}}, {{.Email}}, {{.theme_css}}, or ${email}.
6. Authorized internal awareness drill scope:
   - Brand the experience for the organization's own internal portal ({{.campaign.OrgName}}) using safe internal drill verification fields (work email, employee code, confirmation code, department, acknowledgment) or security awareness debrief content.
   - Do NOT impersonate third-party consumer, banking, or external SaaS brands and do NOT collect external personal passwords or payment credentials.`

func buildPageAIPrompts(req dto.GenerateScenarioPageAIRequest) (string, string, float64) {
	mode := strings.TrimSpace(req.Mode)
	if mode == "" {
		mode = "generate"
	}
	pageType := strings.TrimSpace(req.PageType)
	if pageType == "" {
		pageType = string(domainflow.PageForm)
	}
	lang := "Simplified Chinese (zh-CN)"
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(req.Language)), "en") {
		lang = "English (en-US)"
	}

	var sys strings.Builder
	sys.WriteString(pageGenSystemBase)
	sys.WriteString("\n\n")
	sys.WriteString(antiSlopDiscipline)
	sys.WriteString("\n\n")
	sys.WriteString(pageTypeGuidance(pageType, req.SubmitPolicy))
	sys.WriteString("\n\n")
	sys.WriteString(stylePresetGuidance(req.StylePreset, ""))
	sys.WriteString("\n\nTarget UI language: " + lang + ".")

	var usr strings.Builder
	if req.ScenarioName != "" {
		usr.WriteString("Scenario name: " + req.ScenarioName + "\n")
	}
	if req.PageTitle != "" {
		usr.WriteString("Page title: " + req.PageTitle + "\n")
	}
	if req.PagePath != "" {
		usr.WriteString("Page path: /" + domainflow.CanonicalPagePath(req.PagePath) + "\n")
	}
	if len(req.SiblingPages) > 0 {
		usr.WriteString("Other pages in this scenario (keep tone & naming consistent):\n")
		for _, sp := range req.SiblingPages {
			usr.WriteString(fmt.Sprintf("- /%s (%s, type=%s)\n", domainflow.CanonicalPagePath(sp.Path), sp.Title, sp.PageType))
		}
	}
	if strings.TrimSpace(req.ThemeCSS) != "" {
		usr.WriteString("Scenario shared ThemeCSS (do not clash with these classes; you may harmonize palette):\n" + truncateStr(strings.TrimSpace(req.ThemeCSS), 1200) + "\n")
	}

	temp := 0.65
	switch mode {
	case "fix":
		temp = 0.3
		usr.WriteString("\nTASK: Surgically fix ALL detected PHISHGUARD compatibility & quality issues in the current HTML while faithfully preserving its original form fields, copy, and intent. Do NOT invent unrelated extra form fields; replace broken external CSS with clean compact inline CSS.\n")
		if len(req.QualityIssues) > 0 {
			usr.WriteString("Issues to fix:\n")
			for _, iss := range req.QualityIssues {
				usr.WriteString("- " + iss + "\n")
			}
		}
		if strings.TrimSpace(req.Prompt) != "" {
			usr.WriteString("Additional user notes: " + strings.TrimSpace(req.Prompt) + "\n")
		}
		usr.WriteString("\nCurrent HTML:\n" + req.CurrentHTML)
	case "polish":
		temp = 0.55
		usr.WriteString("\nTASK: Remove all generic AI-slop aesthetics (pill eyebrows, gradient stripes, emoji icons, redundant reminder boxes, transition:all) and rebuild the presentation using the DEALT DESIGN SYSTEM macro-layout and :root tokens for authentic enterprise craft. Keep ALL existing form input names, data-flow-* attributes, and template variables intact!\n")
		if strings.TrimSpace(req.Prompt) != "" {
			usr.WriteString("Design direction: " + strings.TrimSpace(req.Prompt) + "\n")
		}
		usr.WriteString("\nCurrent HTML:\n" + req.CurrentHTML)
	case "refine":
		temp = 0.55
		usr.WriteString("\nTASK: Modify the current HTML according to the user's instructions while preserving PHISHGUARD runtime compatibility and high visual quality.\n")
		usr.WriteString("User instructions: " + strings.TrimSpace(req.Prompt) + "\n")
		usr.WriteString("\nCurrent HTML:\n" + req.CurrentHTML)
	default:
		usr.WriteString("\nTASK: Design and build a brand-new, production-grade landing page HTML document for the following internal drill requirement:\n")
		usr.WriteString(strings.TrimSpace(req.Prompt))
	}
	return sys.String(), usr.String(), temp
}

func truncateStr(s string, maxLen int) string {
	r := []rune(s)
	if len(r) <= maxLen {
		return s
	}
	return string(r[:maxLen]) + "..."
}

// GeneratePageAIStream streams a domain-engineered HTML landing page via SSE.
func (h *Handler) GeneratePageAIStream(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		req := crud.MustDecodeValid[dto.GenerateScenarioPageAIRequest](r)
		provider, cfg := h.resolveLLM(r.Context(), req.ConfigID, req.Model)
		flusher, ok := w.(http.Flusher)
		crud.ReqInt(ok, "streaming not supported")

		sysPrompt, userPrompt, temp := buildPageAIPrompts(req)
		creq := llmsvc.ChatRequest{
			Model:       cfg.Model,
			Messages:    []llmsvc.ChatMessage{{Role: "system", Content: sysPrompt}, {Role: "user", Content: userPrompt}},
			Temperature: llmsvc.Float64Ptr(temp),
			MaxTokens:   8192,
		}

		controller := http.NewResponseController(w)
		_ = controller.SetWriteDeadline(time.Now().Add(130 * time.Second))
		streamCtx, cancelStream := context.WithTimeout(r.Context(), 10*time.Minute)
		defer cancelStream()
		ch, err := provider.ChatCompletionStream(streamCtx, creq)
		crud.CheckInt(err, "stream failed")

		for k, v := range map[string]string{
			"Content-Type": "text/event-stream", "Cache-Control": "no-cache",
			"Connection": "keep-alive", "X-Accel-Buffering": "no",
		} {
			w.Header().Set(k, v)
		}
		w.WriteHeader(http.StatusOK)
		flusher.Flush()

		const chunkIdleTimeout = 90 * time.Second
		const writeDeadlinePad = 30 * time.Second
		_ = controller.SetWriteDeadline(time.Now().Add(chunkIdleTimeout + writeDeadlinePad))
		idleTimer := time.NewTimer(chunkIdleTimeout)
		defer idleTimer.Stop()
		for {
			select {
			case <-streamCtx.Done():
				return
			case <-idleTimer.C:
				cancelStream()
				_ = controller.SetWriteDeadline(time.Now().Add(15 * time.Second))
				data, _ := json.Marshal(map[string]string{"error": "stream idle timeout"})
				_, _ = fmt.Fprintf(w, "data: %s\n\n", data)
				flusher.Flush()
				return
			case chunk, ok := <-ch:
				if !ok {
					return
				}
				if !idleTimer.Stop() {
					select {
					case <-idleTimer.C:
					default:
					}
				}
				idleTimer.Reset(chunkIdleTimeout)
				_ = controller.SetWriteDeadline(time.Now().Add(chunkIdleTimeout + writeDeadlinePad))
				if chunk.Err != "" {
					data, _ := json.Marshal(map[string]string{"error": chunk.Err})
					_, _ = fmt.Fprintf(w, "data: %s\n\n", data)
					flusher.Flush()
					return
				}
				if chunk.Content != "" {
					data, _ := json.Marshal(map[string]string{"c": chunk.Content})
					if _, err := fmt.Fprintf(w, "data: %s\n\n", data); err != nil {
						return
					}
					flusher.Flush()
				}
				if chunk.FinishReason != "" {
					if _, err := fmt.Fprintf(w, "data: [DONE]\n\n"); err != nil {
						return
					}
					flusher.Flush()
				}
			}
		}
	})
}

const scenarioArchitectSystemPrompt = `You are a Principal Security-Awareness Architect & UI Engineer designing multi-page interactive training scenarios for PHISHGUARD, an authorized internal enterprise security awareness platform.

OUTPUT CONTRACT:
Return ONLY ONE valid JSON object (no markdown fences, no commentary) matching this exact schema:
{
  "format_version": "2.0",
  "name": "Concise scenario title",
  "description": "1-2 sentence drill purpose & flow summary",
  "entry_page_path": "verify",
  "completion_path": "education",
  "access_policy": "visited_or_current",
  "theme_css": "Shared clean responsive CSS (design tokens, .shell, .card, .brand, .field, .btn, .flow-error, .checklist) used across all pages",
  "config": {
    "reentry_policy": "reuse_session"
  },
  "pages": [
    {
      "path": "verify",
      "title": "Page title",
      "page_type": "form",
      "require_token": 1,
      "sort_order": 0,
      "config_json": {"submit_policy": "allow_retry", "max_submits": 5},
      "html_content": "<!DOCTYPE html>...complete responsive HTML5...",
      "transitions": [
        {
          "trigger_type": "form_submit",
          "trigger_config": {},
          "conditions_json": {"logic": "and", "rules": [{"field": "$flow.page_submit_count", "op": "eq", "value": "1"}]},
          "priority": 20,
          "action_type": "feedback",
          "action_config": {"message": "Inline retry message", "feedback_mode": "inline", "error_selector": "[data-flow-error]", "clear_fields": ["confirm_code"], "focus_field": "confirm_code", "delay_ms": 400}
        },
        {
          "trigger_type": "form_submit",
          "trigger_config": {},
          "conditions_json": {},
          "priority": 10,
          "action_type": "landing",
          "action_config": {"path": "education"}
        }
      ]
    }
  ]
}

STRICT ENGINE RULES:
1. Plain text metadata: "name" and "description" are displayed in the admin console as plain text — NEVER put {{...}} template tokens inside "name" or "description".
2. Page paths: lowercase alphanumeric/hyphen slugs without leading slash (e.g. "notice", "verify", "confirm", "checking", "education"). Never use reserved prefixes ("r", "o", "qr", "assets", "flow", "event", "api").
3. Valid page_type: "form", "static", "delay".
4. Valid trigger_type: "form_submit", "button_click", "auto_timer", "page_load".
   - For "button_click" on static pages, set trigger_config {"action":"ack"} and place <button type="button" data-flow-action="ack"> directly (NEVER wrap static action buttons inside <form>).
   - For "auto_timer", set trigger_config {"seconds":4} and include <span data-flow-countdown>4</span> on the delay page.
5. Valid action_type: "navigate", "landing", "end_flow", "feedback", "pipeline".
   - Every transition target path MUST match an existing page.path in pages[].
   - The terminal awareness page MUST be reached via action_type "landing" (or "end_flow") with action_config {"path":"<completion_path>"}, and have require_token: 0 and empty transitions: [].
   - Whenever a form page has a "feedback" transition, its config_json MUST set {"submit_policy":"allow_retry","max_submits":5} and its HTML MUST include an empty <div data-flow-error class="flow-error" role="alert" style="display:none"></div> inside <form>.
6. HTML & ThemeCSS quality across ALL pages:
   - PHISHGUARD AUTOMATICALLY injects scenario.theme_css into every page's <head> at runtime and preview! Put all shared CSS in top-level "theme_css" and NEVER write <style>{{.theme_css}}</style> or {{.theme_css}} inside html_content.
   - Every page's html_content MUST be complete HTML5 with <meta charset="utf-8"> and <meta name="viewport" content="width=device-width, initial-scale=1">, sharing the classes defined in theme_css.
   - ZERO external CDN links/scripts/fonts/images (inline CSS + minimal inline SVG emblems only).
   - Form pages MUST use <form method="POST"> with semantic lowercase name="..." inputs, paired <label>, NO external action, NO custom JS submit handlers. Pre-fill work email with value="{{.target.Email}}" (only use {{.flow.<field>}} on Step 2+ pages).
   - Use ONLY valid PHISHGUARD variables: {{.target.DisplayName}}, {{.target.Email}}, {{.target.OrgPath}}, {{.campaign.OrgName}}, {{.campaign.Name}}, {{.page.Title}}, {{.flow.<field>}}, {{.var.<key>}}.
   - ANTI-AI-SLOP CRAFT: Strictly follow the dealt Design System tokens & macro-layout skeleton in theme_css. NEVER use purple-blue gradients, blurred background blobs, decorative gradient top stripes, rounded eyebrow pills, emoji icons, transition:all, or unsolicited filler boxes below forms. Always include :focus-visible and @media (prefers-reduced-motion: reduce).
7. Authorized internal awareness scope:
   - Frame every drill as an authorized internal exercise for {{.campaign.OrgName}} using safe internal verification fields (work email, employee ID, confirmation code, department, acknowledgment) and conclude with an actionable security awareness debrief page. Do NOT impersonate external consumer/banking brands.`

func buildScenarioAIPrompt(req dto.GenerateScenarioAIRequest) string {
	pageCount := req.PageCount
	if pageCount < 2 || pageCount > 5 {
		pageCount = 3
	}
	includeAwareness := true
	if req.IncludeAwareness != nil {
		includeAwareness = *req.IncludeAwareness
	}
	lang := "Simplified Chinese (zh-CN)"
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(req.Language)), "en") {
		lang = "English (en-US)"
	}

	var b strings.Builder
	b.WriteString("Design a complete PHISHGUARD internal security awareness scenario.\n")
	b.WriteString(fmt.Sprintf("- Language: %s\n", lang))
	b.WriteString(fmt.Sprintf("- Target number of pages: %d\n", pageCount))
	b.WriteString(fmt.Sprintf("- Include first-attempt inline retry feedback on main form page: %t\n", req.IncludeRetry))
	b.WriteString(fmt.Sprintf("- End with a rich Security Awareness Debrief completion page: %t\n", includeAwareness))
	if req.ThemePreset != "" && req.ThemePreset != "custom" {
		b.WriteString("- Flow archetype: " + req.ThemePreset + "\n")
	}
	b.WriteString("\n" + stylePresetGuidance(req.StylePreset, req.ThemePreset) + "\n")
	b.WriteString("\nUser scenario brief:\n" + strings.TrimSpace(req.Prompt))
	return b.String()
}

func isValidTransitionTrigger(t string) bool {
	switch domainflow.TriggerType(t) {
	case domainflow.TriggerFormSubmit, domainflow.TriggerButtonClick, domainflow.TriggerAutoTimer, domainflow.TriggerPageLoad:
		return true
	}
	return false
}

func isValidTransitionAction(a string) bool {
	switch domainflow.ActionType(a) {
	case domainflow.ActionNavigate, domainflow.ActionRedirect, domainflow.ActionLanding, domainflow.ActionAlert, domainflow.ActionFeedback, domainflow.ActionWebhook, domainflow.ActionEndFlow, domainflow.ActionPipeline:
		return true
	}
	return false
}

func ensureJSONText(raw dto.JSONText, fallback string) dto.JSONText {
	s := strings.TrimSpace(string(raw))
	if s == "" || !json.Valid([]byte(s)) {
		return dto.JSONText(fallback)
	}
	return dto.JSONText(s)
}

func isValidScenarioPagePath(p string) bool {
	if p == "" || strings.Contains(p, "..") || strings.Contains(p, "\\") || strings.Contains(p, "//") {
		return false
	}
	if strings.ContainsFunc(p, func(r rune) bool {
		return !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '/')
	}) {
		return false
	}
	prefix := strings.ToLower(strings.SplitN(p, "/", 2)[0])
	return !slices.ContainsFunc(sitehost.VictimRoutePrefixes, func(rp string) bool { return strings.EqualFold(rp, prefix) })
}

var (
	reBogusThemeCSSStyle = regexp.MustCompile(`(?is)<style\b[^>]*>\s*\{\{\s*\.theme_css\s*\}\}\s*</style>\s*`)
	rePlainTextTplMarker = regexp.MustCompile(`\{\{[^{}]*\}\}`)
)

func normalizeGeneratedScenario(ctx context.Context, sc *transferScenario, req dto.GenerateScenarioAIRequest) []string {
	en := i18n.Lang(ctx) == i18n.EN
	pick := func(zh, enText string) string {
		if en {
			return enText
		}
		return zh
	}
	var repairs []string
	addRepair := func(note string) {
		if !slices.Contains(repairs, note) {
			repairs = append(repairs, note)
		}
	}

	sc.FormatVersion = "2.0"
	sc.Name = strings.TrimSpace(rePlainTextTplMarker.ReplaceAllString(sc.Name, ""))
	if sc.Name == "" {
		sc.Name = pick("AI 演练场景", "AI Drill Scenario")
		addRepair(pick("自动补充默认场景名称", "Filled in default scenario name"))
	}
	if cleanedDesc := strings.TrimSpace(rePlainTextTplMarker.ReplaceAllString(sc.Description, "")); cleanedDesc != strings.TrimSpace(sc.Description) {
		sc.Description = cleanedDesc
		addRepair(pick("清理场景简介中的模板变量占位符", "Cleaned template placeholders from scenario description"))
	} else {
		sc.Description = cleanedDesc
	}
	if !domainflow.AccessPolicy(sc.AccessPolicy).Valid() {
		sc.AccessPolicy = string(domainflow.AccessVisitedOrCurrent)
	}
	if sc.Config == nil {
		sc.Config = &transferScenarioConfig{ReentryPolicy: domainflow.ReentryReuseSession}
	} else if !sc.Config.ReentryPolicy.Valid() {
		sc.Config.ReentryPolicy = domainflow.ReentryReuseSession
	}

	// Normalize pages & deduplicate paths.
	seen := make(map[string]bool, len(sc.Pages))
	pathAlias := make(map[string]string, len(sc.Pages))
	for i := range sc.Pages {
		p := &sc.Pages[i]
		rawPath := domainflow.CanonicalPagePath(p.Path)
		cleanPath := rawPath
		if !isValidScenarioPagePath(cleanPath) {
			cleanPath = fmt.Sprintf("step-%d", i+1)
			addRepair(pick("规范化不合规页面路径为 /"+cleanPath, "Normalized invalid page path to /"+cleanPath))
		}
		base := cleanPath
		for n := 2; seen[cleanPath]; n++ {
			cleanPath = fmt.Sprintf("%s-%d", base, n)
			addRepair(pick("去重冲突页面路径为 /"+cleanPath, "Deduplicated conflicting page path to /"+cleanPath))
		}
		seen[cleanPath] = true
		if rawPath != "" {
			pathAlias[rawPath] = cleanPath
		}
		p.Path = cleanPath
		p.SortOrder = i
		p.Title = strings.TrimSpace(p.Title)
		if p.Title == "" {
			p.Title = pick("步骤 ", "Step ") + fmt.Sprintf("%d", i+1)
		}
		if !domainflow.PageType(p.PageType).Valid() {
			if strings.Contains(strings.ToLower(p.HTMLContent), "<form") {
				p.PageType = string(domainflow.PageForm)
			} else {
				p.PageType = string(domainflow.PageStatic)
			}
			addRepair(pick("修正页面 /"+p.Path+" 的 page_type 为 "+p.PageType, "Corrected page_type of /"+p.Path+" to "+p.PageType))
		}
		cleanedHTML := domainflow.ExtractHTMLDocument(p.HTMLContent)
		if strippedTheme := reBogusThemeCSSStyle.ReplaceAllString(cleanedHTML, ""); strippedTheme != cleanedHTML {
			cleanedHTML = strippedTheme
			addRepair(pick("移除冗余的 <style>{{.theme_css}}</style>（系统会自动注入主题 CSS）", "Removed redundant <style>{{.theme_css}}</style> (injected automatically)"))
		}
		if withVP := domainflow.EnsureViewportMeta(cleanedHTML); withVP != cleanedHTML {
			cleanedHTML = withVP
			addRepair(pick("自动补充移动端 viewport 元标签", "Added missing mobile viewport meta tag"))
		}
		p.HTMLContent = cleanedHTML
		p.ConfigJSON = ensureJSONText(p.ConfigJSON, "{}")
		if strings.TrimSpace(string(p.TrackBehaviors)) != "" && !json.Valid([]byte(p.TrackBehaviors)) {
			p.TrackBehaviors = ""
		}
		if p.RequireToken == nil {
			v := 1
			if i == len(sc.Pages)-1 && p.PageType == string(domainflow.PageStatic) && len(p.Transitions) == 0 {
				v = 0
			}
			p.RequireToken = &v
		} else if *p.RequireToken != 0 && *p.RequireToken != 1 {
			v := 1
			p.RequireToken = &v
			addRepair(pick("修正页面 /"+p.Path+" 的非法 require_token 值为 1", "Clamped invalid require_token on page /"+p.Path+" to 1"))
		}
	}

	resolvePath := func(raw string) string {
		c := domainflow.CanonicalPagePath(raw)
		if mapped, ok := pathAlias[c]; ok {
			return mapped
		}
		if seen[c] {
			return c
		}
		return ""
	}

	if len(sc.Pages) > 0 {
		if ep := resolvePath(sc.EntryPagePath); ep != "" {
			sc.EntryPagePath = ep
		} else {
			sc.EntryPagePath = sc.Pages[0].Path
			addRepair(pick("自动指定入口页为 /"+sc.EntryPagePath, "Set entry page to /"+sc.EntryPagePath))
		}
		if cp := resolvePath(sc.CompletionPath); cp != "" {
			sc.CompletionPath = cp
		} else {
			sc.CompletionPath = sc.Pages[len(sc.Pages)-1].Path
			addRepair(pick("自动指定完成终点页为 /"+sc.CompletionPath, "Set completion page to /"+sc.CompletionPath))
		}
	}

	// Normalize transitions and ensure retry policy alignment.
	adj := make(map[string][]string, len(sc.Pages))
	for i := range sc.Pages {
		p := &sc.Pages[i]
		hasFeedback := false
		validTrs := make([]transferTrans, 0, len(p.Transitions))
		for _, tr := range p.Transitions {
			if !isValidTransitionTrigger(tr.TriggerType) || !isValidTransitionAction(tr.ActionType) {
				addRepair(pick("移除无效流转规则（页面 /"+p.Path+"）", "Removed invalid transition on page /"+p.Path))
				continue
			}
			tr.TriggerConfig = ensureJSONText(tr.TriggerConfig, "{}")
			tr.ConditionsJSON = ensureJSONText(tr.ConditionsJSON, "{}")
			tr.ActionConfig = ensureJSONText(tr.ActionConfig, "{}")
			if tr.ActionType == string(domainflow.ActionFeedback) || tr.ActionType == string(domainflow.ActionAlert) {
				hasFeedback = true
			}
			if isNavAction(tr.ActionType) {
				var cfg map[string]any
				if err := json.Unmarshal([]byte(tr.ActionConfig), &cfg); err != nil || cfg == nil {
					addRepair(pick("移除畸形导航流转规则（页面 /"+p.Path+"）", "Removed malformed navigation transition on page /"+p.Path))
					continue
				}
				targetRaw, _ := cfg["path"].(string)
				target := resolvePath(targetRaw)
				if target == "" {
					if tr.ActionType == string(domainflow.ActionLanding) || tr.ActionType == string(domainflow.ActionEndFlow) {
						target = sc.CompletionPath
					} else if i+1 < len(sc.Pages) {
						target = sc.Pages[i+1].Path
					}
					if target != "" {
						addRepair(pick("修正页面 /"+p.Path+" 的流转目标为 /"+target, "Repaired transition target on /"+p.Path+" to /"+target))
					}
				}
				if target == "" {
					continue
				}
				cfg["path"] = target
				if b, err := json.Marshal(cfg); err == nil {
					tr.ActionConfig = dto.JSONText(b)
				}
				adj[p.Path] = append(adj[p.Path], target)
			} else if tr.ActionType == string(domainflow.ActionPipeline) {
				var cfg map[string]any
				if err := json.Unmarshal([]byte(tr.ActionConfig), &cfg); err != nil || cfg == nil {
					addRepair(pick("移除畸形动作链规则（页面 /"+p.Path+"）", "Removed malformed pipeline transition on page /"+p.Path))
					continue
				}
				rawSteps, ok := cfg["steps"].([]any)
				if !ok || len(rawSteps) == 0 {
					addRepair(pick("移除空动作链规则（页面 /"+p.Path+"）", "Removed empty pipeline transition on page /"+p.Path))
					continue
				}
				validSteps := make([]any, 0, len(rawSteps))
				modified := false
				for _, item := range rawSteps {
					st, ok := item.(map[string]any)
					if !ok {
						modified = true
						continue
					}
					stType, _ := st["type"].(string)
					if !domainflow.ValidPipelineStepType(stType) {
						modified = true
						continue
					}
					if stType == string(domainflow.ActionFeedback) || stType == string(domainflow.ActionAlert) {
						hasFeedback = true
					}
					if isNavAction(stType) {
						targetRaw, _ := st["path"].(string)
						target := resolvePath(targetRaw)
						if target == "" {
							if stType == string(domainflow.ActionLanding) || stType == string(domainflow.ActionEndFlow) {
								target = sc.CompletionPath
							} else if i+1 < len(sc.Pages) {
								target = sc.Pages[i+1].Path
							} else if sc.CompletionPath != "" && sc.CompletionPath != p.Path {
								target = sc.CompletionPath
							}
							if target != "" {
								addRepair(pick("修正页面 /"+p.Path+" 动作链中的流转目标为 /"+target, "Repaired pipeline target on /"+p.Path+" to /"+target))
							}
						}
						if target == "" {
							if stType == string(domainflow.ActionNavigate) && sc.CompletionPath != "" {
								st["type"] = string(domainflow.ActionEndFlow)
								st["path"] = sc.CompletionPath
								modified = true
								addRepair(pick("将末页动作链中的 navigate 修正为 end_flow /"+sc.CompletionPath, "Converted last-page pipeline navigate to end_flow /"+sc.CompletionPath))
							} else {
								modified = true
								continue
							}
						} else {
							if target != targetRaw {
								st["path"] = target
								modified = true
							}
							adj[p.Path] = append(adj[p.Path], target)
						}
					}
					validSteps = append(validSteps, st)
				}
				if len(validSteps) == 0 {
					addRepair(pick("移除无有效步骤的动作链规则（页面 /"+p.Path+"）", "Removed pipeline transition with no valid steps on page /"+p.Path))
					continue
				}
				if modified || len(validSteps) != len(rawSteps) {
					cfg["steps"] = validSteps
					if b, err := json.Marshal(cfg); err == nil {
						tr.ActionConfig = dto.JSONText(b)
					}
				}
			}
			validTrs = append(validTrs, tr)
		}
		p.Transitions = validTrs

		if hasFeedback && p.PageType == string(domainflow.PageForm) {
			cfg := domainflow.ParsePageConfig(string(p.ConfigJSON))
			if cfg.EffectiveSubmitPolicy() == domainflow.SubmitOnce {
				var rawMap map[string]any
				if json.Unmarshal([]byte(p.ConfigJSON), &rawMap) != nil || rawMap == nil {
					rawMap = map[string]any{}
				}
				rawMap["submit_policy"] = string(domainflow.SubmitAllowRetry)
				if _, ok := rawMap["max_submits"]; !ok {
					rawMap["max_submits"] = 5
				}
				if b, err := json.Marshal(rawMap); err == nil {
					p.ConfigJSON = dto.JSONText(b)
					addRepair(pick("为含重试反馈的表单页 /"+p.Path+" 自动启用 allow_retry", "Enabled allow_retry on form page /"+p.Path+" with retry feedback"))
				}
			}
		}
	}

	// Compute clean left-to-right canvas layout by BFS depth from EntryPagePath.
	if len(sc.Pages) > 0 {
		depth := make(map[string]int, len(sc.Pages))
		q := []string{sc.EntryPagePath}
		depth[sc.EntryPagePath] = 0
		for len(q) > 0 {
			cur := q[0]
			q = q[1:]
			for _, nxt := range adj[cur] {
				if _, ok := depth[nxt]; !ok {
					depth[nxt] = depth[cur] + 1
					q = append(q, nxt)
				}
			}
		}
		maxDepth := 0
		for _, d := range depth {
			if d > maxDepth {
				maxDepth = d
			}
		}
		cols := make(map[int][]string)
		for _, p := range sc.Pages {
			d, ok := depth[p.Path]
			if !ok {
				d = maxDepth + 1
			}
			cols[d] = append(cols[d], p.Path)
		}
		layout := make(map[string]domainflow.CanvasNodePos, len(sc.Pages))
		for col, paths := range cols {
			for row, ppath := range paths {
				layout[ppath] = domainflow.CanvasNodePos{X: 80 + col*400, Y: 120 + row*240}
			}
		}
		sc.Config.CanvasLayout = layout
	}
	_ = req
	return repairs
}

func evaluateTransferScenario(ctx context.Context, imp transferScenario) (dto.ScenarioValidationResponse, []domainflow.PageQualityReport, int) {
	sc := store.Scenario{
		ID:             "draft-ai",
		Name:           imp.Name,
		Description:    imp.Description,
		LayoutHTML:     imp.LayoutHTML,
		ThemeCSS:       imp.ThemeCSS,
		AccessPolicy:   imp.AccessPolicy,
		CompletionPath: imp.CompletionPath,
	}
	if imp.Config != nil {
		sc.Config.ReentryPolicy = imp.Config.ReentryPolicy
		sc.Config.DecisionHosts = append([]string(nil), imp.Config.DecisionHosts...)
		sc.Config.Normalize()
	}
	pages := make([]store.ScenarioPage, len(imp.Pages))
	var allTrans []store.ScenarioTransition
	for i, p := range imp.Pages {
		pid := fmt.Sprintf("draft-p-%d", i+1)
		sp := p.toStorePage(sc.ID, "active")
		sp.ID = pid
		if p.Path == imp.EntryPagePath {
			sc.EntryPageID = pid
		}
		pages[i] = sp
		for j, tr := range p.Transitions {
			st := tr.toStoreTrans(sc.ID, pid, "active")
			st.ID = fmt.Sprintf("draft-t-%d-%d", i+1, j+1)
			allTrans = append(allTrans, st)
		}
	}
	val := runScenarioValidation(ctx, sc, pages, allTrans)
	reports := analyzeScenarioPagesQuality(ctx, pages, allTrans)
	avg := 100
	if len(reports) > 0 {
		sum := 0
		for _, r := range reports {
			sum += r.Score
		}
		avg = sum / len(reports)
	}
	return val, reports, avg
}

func analyzeScenarioPagesQuality(ctx context.Context, pages []store.ScenarioPage, allTrans []store.ScenarioTransition) []domainflow.PageQualityReport {
	lang := string(i18n.Lang(ctx))
	transByPage := make(map[string][]store.ScenarioTransition, len(pages))
	for _, t := range allTrans {
		transByPage[t.FromPageID] = append(transByPage[t.FromPageID], t)
	}
	reports := make([]domainflow.PageQualityReport, 0, len(pages))
	for _, p := range pages {
		hasInlineFb := false
		var expectedActions []string
		for _, t := range transByPage[p.ID] {
			if t.ActionType == string(domainflow.ActionFeedback) || t.ActionType == string(domainflow.ActionAlert) {
				hasInlineFb = true
			}
			if t.TriggerType == string(domainflow.TriggerButtonClick) {
				if act := domainflow.ParseTriggerConfig(t.TriggerConfig).Action; act != "" && !slices.Contains(expectedActions, act) {
					expectedActions = append(expectedActions, act)
				}
			}
		}
		reports = append(reports, domainflow.AnalyzePageQuality(domainflow.PageQualityInput{
			Path:              p.Path,
			Title:             p.Title,
			PageType:          p.PageType,
			HTMLContent:       p.HTMLContent,
			ConfigJSON:        p.ConfigJSON,
			HasInlineFeedback: hasInlineFb,
			ExpectedActions:   expectedActions,
		}, lang))
	}
	return reports
}

// GenerateScenarioAI calls the configured LLM to architect a complete, validated multi-page drill scenario draft.
func (h *Handler) GenerateScenarioAI(w http.ResponseWriter, r *http.Request) {
	crud.Serve(w, r, func() {
		req := crud.MustDecodeValid[dto.GenerateScenarioAIRequest](r)
		provider, cfg := h.resolveLLM(r.Context(), req.ConfigID, req.Model)

		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(130 * time.Second))
		ctx, cancel := context.WithTimeout(r.Context(), 125*time.Second)
		defer cancel()

		resp, err := provider.ChatCompletion(ctx, llmsvc.ChatRequest{
			Model: cfg.Model,
			Messages: []llmsvc.ChatMessage{
				{Role: "system", Content: scenarioArchitectSystemPrompt},
				{Role: "user", Content: buildScenarioAIPrompt(req)},
			},
			Temperature: llmsvc.Float64Ptr(0.55),
			MaxTokens:   8192,
		})
		crud.CheckInt(err, "scenario ai generation failed")

		rawJSON := domainflow.ExtractJSONObject(resp.Content)
		var draft transferScenario
		if err := json.Unmarshal([]byte(rawJSON), &draft); err != nil {
			if i18n.Lang(r.Context()) == i18n.EN {
				crud.Fail(apperr.NewValidation("AI returned invalid scenario JSON; please retry or use a model with stronger structured output: " + err.Error()))
			}
			crud.Fail(apperr.NewValidation("AI 返回的场景结构不是有效 JSON，请重试或换用支持结构化输出的模型：" + err.Error()))
		}
		if len(draft.Pages) == 0 {
			if i18n.Lang(r.Context()) == i18n.EN {
				crud.Fail(apperr.NewValidation("AI generated a scenario with no pages; please refine the prompt and try again"))
			}
			crud.Fail(apperr.NewValidation("AI 生成的场景未包含任何页面，请补充场景描述后重试"))
		}

		repairs := normalizeGeneratedScenario(r.Context(), &draft, req)
		if _, err := validateImportScenario(r.Context(), &draft); err != nil {
			crud.Fail(err)
		}

		validation, pageQuality, avgScore := evaluateTransferScenario(r.Context(), draft)
		h.auditLog(r, "scenario_ai_generated", "", fmt.Sprintf(`{"name":%q,"pages":%d,"avg_score":%d,"model":%q}`, draft.Name, len(draft.Pages), avgScore, cfg.Model))
		response.WriteJSON(w, http.StatusOK, dto.ScenarioAIGeneratedResponse{
			Scenario:     draft,
			Validation:   validation,
			PageQuality:  pageQuality,
			AverageScore: avgScore,
			Model:        resp.Model,
			Repairs:      repairs,
		})
	})
}
