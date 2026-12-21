package flow

import (
	"regexp"
	"slices"
	"strings"
)

type PageQualityIssue struct {
	Severity string            `json:"severity"` // error | warning | info
	Code     string            `json:"code"`
	Message  string            `json:"message"`
	Params   map[string]string `json:"params,omitempty"`
	Hint     string            `json:"hint,omitempty"`
}

type PageQualityInput struct {
	Path              string
	Title             string
	PageType          string
	HTMLContent       string
	ConfigJSON        string
	HasInlineFeedback bool
	ExpectedActions   []string
}

type PageQualityReport struct {
	Path         string             `json:"path"`
	Title        string             `json:"title"`
	Score        int                `json:"score"`
	ErrorCount   int                `json:"error_count"`
	WarningCount int                `json:"warning_count"`
	InfoCount    int                `json:"info_count"`
	Issues       []PageQualityIssue `json:"issues"`
}

var (
	reCodeFenceWrap   = regexp.MustCompile("(?is)^```(?:html|htm|xml|json)?\\s*\\r?\\n([\\s\\S]*?)\\r?\\n```\\s*$")
	reCodeFenceInner  = regexp.MustCompile("(?is)```(?:html|htm|xml|json)?\\s*\\r?\\n([\\s\\S]*?)\\r?\\n```")
	reStyleBlock      = regexp.MustCompile(`(?is)<style\b[^>]*>[\s\S]*?</style>`)
	reScriptBlock     = regexp.MustCompile(`(?is)<script\b[^>]*>([\s\S]*?)</script>`)
	reHeadOpen        = regexp.MustCompile(`(?i)<head\b[^>]*>`)
	reCharsetMeta     = regexp.MustCompile(`(?i)<meta\b[^>]*charset[^>]*>`)
	reViewportMeta    = regexp.MustCompile(`(?i)<meta\b[^>]*\bname\s*=\s*(?:"viewport"|'viewport'|viewport\b)`)
	reExtAsset        = regexp.MustCompile(`(?i)<(?:script|img)\b[^>]*\bsrc\s*=\s*(?:"((?:https?:)?//[^"]+)"|'((?:https?:)?//[^']+)')|<link\b[^>]*\bhref\s*=\s*(?:"((?:https?:)?//[^"]+)"|'((?:https?:)?//[^']+)')`)
	reFormBlock       = regexp.MustCompile(`(?is)<form\b[^>]*>([\s\S]*?)</form>`)
	reFormOpen        = regexp.MustCompile(`(?i)<form\b[^>]*>`)
	reFormExtAction   = regexp.MustCompile(`(?i)\baction\s*=\s*(?:"(?:https?:)?//[^"]+"|'(?:https?:)?//[^']+'|(?:https?:)?//[^\s>]+)`)
	reFormOnSubmit    = regexp.MustCompile(`(?i)\bonsubmit\s*=`)
	reFormControl     = regexp.MustCompile(`(?i)<(input|select|textarea)\b[^>]*>`)
	reInputTypeAttr   = regexp.MustCompile(`(?i)\btype\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s>]+))`)
	reNameAttr        = regexp.MustCompile(`(?i)\bname\s*=\s*(?:"([^"]+)"|'([^']+)'|([^\s>"']+))`)
	reButtonOpen      = regexp.MustCompile(`(?i)<button\b[^>]*>`)
	reSubmitInput     = regexp.MustCompile(`(?i)<input\b[^>]*\btype\s*=\s*(?:"submit"|'submit'|submit\b)`)
	reFlowErrorSlot   = regexp.MustCompile(`(?i)\bdata-flow-error\b|\bid\s*=\s*(?:"flow-error"|'flow-error'|flow-error\b)`)
	reFlowCountdown   = regexp.MustCompile(`(?i)\bdata-flow-countdown\b|\bid\s*=\s*(?:"flow-countdown"|'flow-countdown'|flow-countdown\b)`)
	reFlowActionAttr  = regexp.MustCompile(`(?i)\bdata-flow-action\s*=\s*(?:"([^"]+)"|'([^']+)'|([^\s>]+))`)
	reTemplateMarker  = regexp.MustCompile(`\{\{([^{}\r\n]{1,80})\}\}`)
	reThemeCSSMarker  = regexp.MustCompile(`\{\{\s*\.theme_css\s*\}\}`)
	reSubmitListener  = regexp.MustCompile(`(?is)addEventListener\s*\(\s*['"]submit['"][\s\S]{0,400}preventDefault\s*\(`)
	reTransitionAll   = regexp.MustCompile(`(?i)\btransition\s*:\s*all\b`)
	reSlopEmoji       = regexp.MustCompile(`[🔒🔓🛡⚠✅❌📧📩🔑🚨📢📌✨🚀💡]`)
	reSlopGradOrBlur  = regexp.MustCompile(`(?i)\bfilter\s*:\s*blur\s*\(|(?:linear|radial)-gradient\s*\([^)]*(?:#(?:6366f1|667eea|764ba2|7c3aed|8b5cf6|9333ea|a855f7|c084fc)\b|\b(?:purple|violet|fuchsia)\b)`)
	reInteractiveCtrl = regexp.MustCompile(`(?i)<(?:input|select|textarea|button)\b`)
	validFixedFlowVar = map[string]bool{
		".page.Title": true, ".page.Path": true,
		".target.DisplayName": true, ".target.Email": true, ".target.OrgPath": true, ".target.Tags": true,
		".campaign.OrgName": true, ".campaign.Name": true,
		".content": true, ".Content": true,
	}
	reDynamicFlowVar = regexp.MustCompile(`^\.(?:flow|var)\.[A-Za-z0-9_]+$`)
)

// ExtractHTMLDocument strips markdown fences and surrounding LLM chatter from generated HTML.
func ExtractHTMLDocument(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if m := reCodeFenceWrap.FindStringSubmatch(s); len(m) > 1 {
		s = strings.TrimSpace(m[1])
	} else if m := reCodeFenceInner.FindStringSubmatch(s); len(m) > 1 && strings.Contains(strings.ToLower(m[1]), "<") {
		s = strings.TrimSpace(m[1])
	}
	lower := strings.ToLower(s)
	start := strings.Index(lower, "<!doctype html")
	if start < 0 {
		start = strings.Index(lower, "<html")
	}
	if start >= 0 {
		if end := strings.LastIndex(lower, "</html>"); end > start {
			return strings.TrimSpace(s[start : end+len("</html>")])
		}
		return strings.TrimSpace(s[start:])
	}
	return s
}

// ExtractJSONObject strips markdown fences and isolates the outermost balanced JSON object.
func ExtractJSONObject(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if m := reCodeFenceWrap.FindStringSubmatch(s); len(m) > 1 {
		s = strings.TrimSpace(m[1])
	} else if m := reCodeFenceInner.FindStringSubmatch(s); len(m) > 1 {
		s = strings.TrimSpace(m[1])
	}
	start := strings.IndexByte(s, '{')
	if start < 0 {
		return s
	}
	depth, inStr, escaped := 0, false, false
	for i := start; i < len(s); i++ {
		ch := s[i]
		if inStr {
			if escaped {
				escaped = false
			} else if ch == '\\' {
				escaped = true
			} else if ch == '"' {
				inStr = false
			}
			continue
		}
		switch ch {
		case '"':
			inStr = true
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return strings.TrimSpace(s[start : i+1])
			}
		}
	}
	return strings.TrimSpace(s[start:])
}

// EnsureViewportMeta injects a mobile-friendly viewport meta tag into full HTML documents if absent.
func EnsureViewportMeta(doc string) string {
	if doc == "" || reViewportMeta.MatchString(doc) {
		return doc
	}
	const metaTag = `<meta name="viewport" content="width=device-width, initial-scale=1">`
	if loc := reCharsetMeta.FindStringIndex(doc); loc != nil {
		return doc[:loc[1]] + metaTag + doc[loc[1]:]
	}
	if loc := reHeadOpen.FindStringIndex(doc); loc != nil {
		return doc[:loc[1]] + metaTag + doc[loc[1]:]
	}
	return doc
}

func isHTMLBackedPageType(pt string) bool {
	return pt == "" || pt == string(PageForm) || pt == string(PageStatic) || pt == string(PageDelay)
}

func attrVal(m []string) string {
	for i := 1; i < len(m); i++ {
		if v := strings.TrimSpace(m[i]); v != "" {
			return v
		}
	}
	return ""
}

func findUnknownTemplateVars(html string) []string {
	var bad []string
	if reThemeCSSMarker.MatchString(html) {
		bad = append(bad, "{{.theme_css}}")
	}
	stripped := reScriptBlock.ReplaceAllString(reStyleBlock.ReplaceAllString(html, ""), "")
	matches := reTemplateMarker.FindAllStringSubmatch(stripped, -1)
	for _, m := range matches {
		expr := strings.TrimSpace(m[1])
		if expr == "" || expr == "KIT_ACCENT" {
			continue
		}
		if validFixedFlowVar[expr] || reDynamicFlowVar.MatchString(expr) {
			continue
		}
		tok := "{{" + expr + "}}"
		if !slices.Contains(bad, tok) {
			bad = append(bad, tok)
			if len(bad) >= 5 {
				break
			}
		}
	}
	return bad
}

func hasFormSubmitButton(html string) bool {
	if reSubmitInput.MatchString(html) {
		return true
	}
	for _, btn := range reButtonOpen.FindAllString(html, -1) {
		tm := reInputTypeAttr.FindStringSubmatch(btn)
		t := strings.ToLower(attrVal(tm))
		if t == "" || t == "submit" {
			return true
		}
	}
	return false
}

// AnalyzePageQuality evaluates a scenario landing page against PHISHGUARD runtime contracts
// and offline/responsive quality standards, rendering messages in the requested language ("en" or default "zh").
func AnalyzePageQuality(in PageQualityInput, lang ...string) PageQualityReport {
	en := len(lang) > 0 && strings.HasPrefix(strings.ToLower(strings.TrimSpace(lang[0])), "en")
	pick := func(zh, enText string) string {
		if en {
			return enText
		}
		return zh
	}
	report := PageQualityReport{
		Path:   CanonicalPagePath(in.Path),
		Title:  in.Title,
		Score:  100,
		Issues: []PageQualityIssue{},
	}
	if !isHTMLBackedPageType(in.PageType) {
		return report
	}
	add := func(severity, code, message, hint string, params map[string]string) {
		report.Issues = append(report.Issues, PageQualityIssue{
			Severity: severity, Code: code, Message: message, Params: params, Hint: hint,
		})
		switch severity {
		case "error":
			report.ErrorCount++
			report.Score -= 25
		case "warning":
			report.WarningCount++
			report.Score -= 10
		default:
			report.InfoCount++
			report.Score -= 4
		}
		if report.Score < 0 {
			report.Score = 0
		}
	}

	raw := strings.TrimSpace(in.HTMLContent)
	if raw == "" {
		add("error", "empty_html",
			pick("页面 HTML 内容为空", "Page HTML content is empty"),
			pick("请编写页面内容或使用 AI 生成落地页", "Write page markup or generate a landing page with AI"),
			map[string]string{"path": report.Path})
		report.Score = 0
		return report
	}

	lower := strings.ToLower(raw)
	isFullDoc := strings.Contains(lower, "<html") || strings.Contains(lower, "<!doctype")
	if isFullDoc && !strings.Contains(lower, "</html>") {
		add("error", "truncated_html",
			pick("HTML 文档不完整（缺少 </html> 闭合标签），可能因输出过长被截断", "HTML document is incomplete (missing closing </html> tag), possibly truncated"),
			pick("请补全闭合标签或使用「AI 修复」精简 CSS 并重新生成完整文档", "Complete the closing tags or use AI Repair to simplify CSS and regenerate the full document"),
			map[string]string{"path": report.Path})
	}
	if isFullDoc && !reViewportMeta.MatchString(raw) {
		add("warning", "missing_viewport",
			pick("缺少移动端 viewport 元标签，手机端可能出现缩放异常", "Missing mobile viewport meta tag; layout may scale poorly on phones"),
			pick(`在 <head> 中添加 <meta name="viewport" content="width=device-width, initial-scale=1">`, `Add <meta name="viewport" content="width=device-width, initial-scale=1"> inside <head>`),
			map[string]string{"path": report.Path})
	}

	if ext := reExtAsset.FindStringSubmatch(raw); len(ext) > 0 {
		urlVal := attrVal(ext)
		add("warning", "external_asset_dependency",
			pick("检测到外部静态资源链接（"+urlVal+"），内网或离线演练可能加载失败", "External static asset detected ("+urlVal+"); intranet or offline drills may fail to load it"),
			pick("建议改为内联 CSS 与内联 SVG，确保离线演练 100% 稳定渲染", "Prefer inline CSS and inline SVG for reliable offline rendering"),
			map[string]string{"path": report.Path, "url": urlVal})
	}

	if badVars := findUnknownTemplateVars(raw); len(badVars) > 0 {
		joined := strings.Join(badVars, ", ")
		add("warning", "unknown_template_var",
			pick("存在未识别的模板变量："+joined, "Unrecognized template variable(s): "+joined),
			pick("请使用标准变量，例如 {{.target.DisplayName}}、{{.target.Email}}、{{.campaign.OrgName}}、{{.flow.email}}", "Use standard variables such as {{.target.DisplayName}}, {{.target.Email}}, {{.campaign.OrgName}}, or {{.flow.email}}"),
			map[string]string{"path": report.Path, "vars": joined})
	}

	if in.PageType == string(PageForm) {
		forms := reFormOpen.FindAllString(raw, -1)
		if len(forms) == 0 {
			add("error", "form_missing_tag",
				pick("表单页缺少 <form> 元素，提交事件无法被流程引擎捕获", "Form page is missing a <form> element; submissions cannot be captured by the flow engine"),
				pick(`请使用 <form method="POST"> 包裹输入项与提交按钮`, `Wrap inputs and submit button inside <form method="POST">`),
				map[string]string{"path": report.Path})
		} else {
			if slices.ContainsFunc(forms, reFormExtAction.MatchString) {
				add("error", "form_external_action",
					pick("表单设置了外部 action URL，会绕过 PHISHGUARD 流程提交", "Form sets an external action URL, bypassing PHISHGUARD flow submission"),
					pick(`移除 <form> 上的外部 action 属性，仅保留 method="POST"`, `Remove the external action attribute from <form> and keep method="POST"`),
					map[string]string{"path": report.Path})
			}
			hijacked := slices.ContainsFunc(forms, reFormOnSubmit.MatchString)
			if !hijacked {
				for _, m := range reScriptBlock.FindAllStringSubmatch(raw, -1) {
					if reSubmitListener.MatchString(m[1]) {
						hijacked = true
						break
					}
				}
			}
			if hijacked {
				add("warning", "form_submit_hijack",
					pick("页面包含自定义 submit 拦截脚本，可能与内置流程提交脚本冲突", "Page contains a custom submit interceptor script that may conflict with the built-in flow handler"),
					pick("移除手写 onsubmit 或 submit preventDefault 逻辑，交由 PHISHGUARD 运行时自动接管提交与反馈", "Remove custom onsubmit or submit preventDefault handlers so the PHISHGUARD runtime can manage submission and feedback"),
					map[string]string{"path": report.Path})
			}
			formScope := raw
			if blocks := reFormBlock.FindAllStringSubmatch(raw, -1); len(blocks) > 0 {
				var sb strings.Builder
				for _, b := range blocks {
					sb.WriteString(b[1])
				}
				formScope = sb.String()
			}
			unnamedCount := 0
			for _, ctrl := range reFormControl.FindAllString(formScope, -1) {
				tm := reInputTypeAttr.FindStringSubmatch(ctrl)
				t := strings.ToLower(attrVal(tm))
				if t == "hidden" || t == "submit" || t == "button" || t == "reset" || t == "image" {
					continue
				}
				if !reNameAttr.MatchString(ctrl) {
					unnamedCount++
				}
			}
			if unnamedCount > 0 {
				add("error", "form_input_missing_name",
					pick("存在未设置 name 属性的表单输入项，提交数据将无法采集或匹配条件", "One or more form inputs are missing a name attribute and will not be captured or matched by conditions"),
					pick(`为每个输入项补充语义化 name 属性（如 name="email"、name="confirm_code"）`, `Add a semantic name attribute to each input (e.g. name="email", name="confirm_code")`),
					map[string]string{"path": report.Path})
			}
			if !hasFormSubmitButton(formScope) {
				add("warning", "form_missing_submit_btn",
					pick("表单缺少提交按钮（button[type=submit]）", "Form is missing a submit button (button[type=submit])"),
					pick(`在 <form> 内添加 <button type="submit"> 提交按钮`, `Add a <button type="submit"> inside <form>`),
					map[string]string{"path": report.Path})
			}
		}

		cfg := ParsePageConfig(in.ConfigJSON)
		if (cfg.EffectiveSubmitPolicy() == SubmitAllowRetry || in.HasInlineFeedback) && !reFlowErrorSlot.MatchString(raw) {
			add("warning", "retry_missing_error_slot",
				pick("页面启用了重试/页内错误反馈，但缺少 [data-flow-error] 占位容器", "Retry or inline error feedback is enabled, but the page lacks a [data-flow-error] container"),
				pick(`在 <form> 内添加 <div data-flow-error style="display:none"></div> 以展示美观的原生错误提示`, `Add <div data-flow-error style="display:none"></div> inside <form> to display native inline errors`),
				map[string]string{"path": report.Path})
		}
	}

	if in.PageType == string(PageDelay) && !reFlowCountdown.MatchString(raw) {
		add("info", "delay_missing_countdown",
			pick("延迟页缺少 [data-flow-countdown] 倒计时占位元素", "Delay page is missing a [data-flow-countdown] element"),
			pick(`添加 <span data-flow-countdown>5</span> 以在页面卡片内自然显示倒计时`, `Add <span data-flow-countdown>5</span> to display the live countdown cleanly`),
			map[string]string{"path": report.Path})
	}

	if len(in.ExpectedActions) > 0 {
		present := make(map[string]bool)
		for _, m := range reFlowActionAttr.FindAllStringSubmatch(raw, -1) {
			if v := attrVal(m); v != "" {
				present[v] = true
			}
		}
		for _, want := range in.ExpectedActions {
			if want != "" && !present[want] {
				add("warning", "missing_action_trigger",
					pick(`流转规则依赖按钮动作 "`+want+`"`+"，但页面未找到对应 data-flow-action 属性", `A transition depends on button action "`+want+`", but no matching data-flow-action attribute was found`),
					pick(`在触发按钮上添加 data-flow-action="`+want+`"`, `Add data-flow-action="`+want+`" to the triggering button`),
					map[string]string{"path": report.Path, "action": want})
			}
		}
	}

	// Lightweight anti-AI-slop & craft checks (non-blocking info suggestions).
	styleBlocks := reStyleBlock.FindAllString(raw, -1)
	allCSS := strings.Join(styleBlocks, "\n")
	if reTransitionAll.MatchString(raw) {
		add("info", "slop_transition_all",
			pick("检测到粗粒度 transition: all，易引发性能抖动与非预期过渡", "Broad transition: all detected, which can cause layout jank and unintended transitions"),
			pick("改为仅过渡具体属性（如 transition: border-color .15s, background-color .15s）", "Transition explicit properties instead (e.g. transition: border-color .15s, background-color .15s)"),
			map[string]string{"path": report.Path})
	}
	strippedBody := reScriptBlock.ReplaceAllString(reStyleBlock.ReplaceAllString(raw, ""), "")
	if reSlopEmoji.MatchString(strippedBody) {
		add("info", "slop_emoji_ui",
			pick("检测到将 Emoji 用作界面图标或列表标记（典型 AI 模板痕迹）", "Decorative emoji detected as UI icons or bullets"),
			pick("建议移除装饰性 Emoji，改用克制排版或极简内联 SVG 徽标", "Remove decorative emoji and use clean typography or minimal inline SVG icons"),
			map[string]string{"path": report.Path})
	}
	if reSlopGradOrBlur.MatchString(allCSS) {
		add("info", "slop_gradient_blur",
			pick("检测到紫蓝渐变或背景光斑滤镜（易显露 AI 模板感）", "Purple/blue gradient or background blur filter detected"),
			pick("建议改用纯色语义 Token 与清晰边界，呈现真实企业内网质感", "Use solid semantic colors and crisp borders for an authentic corporate intranet feel"),
			map[string]string{"path": report.Path})
	}
	if len(styleBlocks) > 0 && reInteractiveCtrl.MatchString(strippedBody) && !strings.Contains(strings.ToLower(allCSS), ":focus-visible") {
		add("info", "missing_focus_visible",
			pick("内联样式缺少 :focus-visible 键盘焦点态", "Inline stylesheet is missing :focus-visible keyboard focus styles"),
			pick("为输入框与按钮补充清晰的 :focus-visible 轮廓，提升专业度与可访问性", "Add clear :focus-visible outlines on inputs and buttons for polish and accessibility"),
			map[string]string{"path": report.Path})
	}

	return report
}
