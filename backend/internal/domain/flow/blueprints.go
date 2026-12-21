package flow

import (
	"fmt"
	"slices"
	"strings"
)

type ScenarioBlueprintSummary struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	NameEN      string   `json:"name_en"`
	Description string   `json:"description"`
	DescEN      string   `json:"description_en"`
	Category    string   `json:"category"`
	PageCount   int      `json:"page_count"`
	Highlights  []string `json:"highlights"`
}

type BlueprintTransition struct {
	TriggerType, TriggerConfig, ConditionsJSON string
	Priority                                   int
	ActionType, ActionConfig                   string
}

type BlueprintPage struct {
	Path, Title, PageType, HTMLContent, ConfigJSON string
	RequireToken, SortOrder                        int
	Pos                                            CanvasNodePos
	Transitions                                    []BlueprintTransition
}

type ScenarioBlueprint struct {
	Summary                             ScenarioBlueprintSummary
	AccessPolicy                        AccessPolicy
	CompletionPath                      string
	ReentryPolicy                       ReentryPolicy
	LayoutHTML, ThemeCSS, EntryPagePath string
	Pages                               []BlueprintPage
}

func bpDocLang(en bool, body string) string {
	if en {
		return `<!DOCTYPE html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>{{.page.Title}}</title></head><body><div class="shell"><main class="card">` + body + `</main><footer class="foot">{{.campaign.OrgName}} · Security Awareness Drill Portal</footer></div></body></html>`
	}
	return `<!DOCTYPE html><html lang="zh-CN"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>{{.page.Title}}</title></head><body><div class="shell"><main class="card">` + body + `</main><footer class="foot">{{.campaign.OrgName}} · 内部安全意识演练门户</footer></div></body></html>`
}

func bpPick(en bool, zh, enText string) string {
	if en {
		return enText
	}
	return zh
}

func bpTheme(accent, accentHover, accentSoft string) string {
	return fmt.Sprintf(`:root{color-scheme:light;--accent:%s;--accent-hover:%s;--accent-soft:%s}*{box-sizing:border-box}body{margin:0;min-height:100vh;background:linear-gradient(180deg,#f8fafc 0%%,#eef2f7 100%%);font-family:-apple-system,BlinkMacSystemFont,"Segoe UI","PingFang SC","Hiragino Sans GB","Microsoft YaHei",sans-serif;color:#0f172a;-webkit-font-smoothing:antialiased}.shell{min-height:100vh;display:flex;flex-direction:column;align-items:center;justify-content:center;padding:32px 16px}.card{width:100%%;max-width:460px;background:#fff;border:1px solid #e2e8f0;border-top:3px solid var(--accent);border-radius:16px;padding:30px 28px;box-shadow:0 12px 32px -12px rgba(15,23,42,.12),0 2px 6px rgba(15,23,42,.04)}.brand{display:flex;align-items:center;justify-content:space-between;gap:10px;margin-bottom:20px}.brand-id{display:inline-flex;align-items:center;gap:10px;font-weight:700;font-size:14px;color:#0f172a}.brand-mark{width:34px;height:34px;border-radius:10px;background:var(--accent-soft);color:var(--accent);display:inline-flex;align-items:center;justify-content:center;flex-shrink:0}.pill{display:inline-flex;align-items:center;padding:3px 10px;border-radius:999px;background:var(--accent-soft);color:var(--accent);font-size:11px;font-weight:600;letter-spacing:.02em}.title{margin:0 0 8px;font-size:21px;font-weight:700;line-height:1.3;letter-spacing:-.01em;color:#0f172a}.lead{margin:0 0 22px;font-size:13.5px;line-height:1.65;color:#475569}.meta-box{margin:0 0 18px;padding:11px 14px;border-radius:10px;background:#f8fafc;border:1px solid #e2e8f0;font-size:12.5px;color:#334155;display:flex;align-items:center;justify-content:space-between;gap:8px}.field{margin:14px 0}.field label{display:block;font-size:13px;font-weight:600;margin-bottom:6px;color:#1e293b}.field input,.field select{width:100%%;padding:11px 13px;border:1px solid #cbd5e1;border-radius:10px;font:inherit;font-size:14px;color:#0f172a;background:#fff;transition:border-color .15s ease,box-shadow .15s ease}.field input:focus-visible,.field select:focus-visible{outline:none;border-color:var(--accent);box-shadow:0 0 0 3px var(--accent-soft)}.code-input{text-align:center;letter-spacing:.35em;font-size:20px!important;font-family:ui-monospace,SFMono-Regular,Menlo,Consolas,monospace;font-weight:600}.btn{width:100%%;display:inline-flex;align-items:center;justify-content:center;gap:8px;padding:12px 18px;border:0;border-radius:10px;background:var(--accent);color:#fff;font:inherit;font-weight:600;font-size:14px;cursor:pointer;transition:background-color .15s ease,transform .1s ease}.btn:hover{background:var(--accent-hover)}.btn:active{transform:translateY(1px)}.btn:disabled{opacity:.6;cursor:not-allowed}.err{display:none;margin:14px 0;padding:11px 13px;border-radius:10px;background:#fef2f2;border:1px solid #fecaca;color:#b91c1c;font-size:13px;line-height:1.5}.checklist{list-style:none;padding:0;margin:18px 0 0;display:grid;gap:10px}.checklist li{padding:11px 13px;border-radius:10px;background:#f8fafc;border:1px solid #e2e8f0;font-size:13.5px;line-height:1.55;color:#334155}.checklist strong{display:block;color:#0f172a;margin-bottom:2px;font-size:13.5px}.spinner{width:40px;height:40px;margin:6px auto 16px;border:3px solid #e2e8f0;border-top-color:var(--accent);border-radius:50%%;animation:pgSpin .85s linear infinite}@keyframes pgSpin{to{transform:rotate(360deg)}}.foot{margin-top:16px;font-size:12px;color:#64748b;text-align:center}@media (max-width:480px){.card{padding:24px 20px;border-radius:14px}}`, accent, accentHover, accentSoft)
}

const (
	svgShieldMark = `<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M12 22s8-4 8-10V5l-8-3-8 3v7c0 6 8 10 8 10z"/><path d="m9 12 2 2 4-4"/></svg>`
	svgDocMark    = `<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z"/><polyline points="14 2 14 8 20 8"/><line x1="16" y1="13" x2="8" y2="13"/><line x1="16" y1="17" x2="8" y2="17"/></svg>`
	svgKeyMark    = `<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect x="3" y="11" width="18" height="11" rx="2" ry="2"/><path d="M7 11V7a5 5 0 0 1 10 0v4"/></svg>`
)

func bpHeader(icon, pill string) string {
	return `<div class="brand"><div class="brand-id"><span class="brand-mark">` + icon + `</span><span>{{.campaign.OrgName}}</span></div><span class="pill">` + pill + `</span></div>`
}

func bpTr(trig TriggerType, trigCfg, cond string, prio int, act ActionType, actCfg string) BlueprintTransition {
	return BlueprintTransition{string(trig), trigCfg, cond, prio, string(act), actCfg}
}
func bpPage(path, title string, pt PageType, req, order, x, y int, cfg, html string, trs ...BlueprintTransition) BlueprintPage {
	return BlueprintPage{path, title, string(pt), html, cfg, req, order, CanvasNodePos{x, y}, trs}
}
func bpDef(id, name, nameEN, desc, descEN, cat, comp, entry, css string, reentry ReentryPolicy, hi []string, pages ...BlueprintPage) ScenarioBlueprint {
	return ScenarioBlueprint{ScenarioBlueprintSummary{id, name, nameEN, desc, descEN, cat, len(pages), hi}, AccessVisitedOrCurrent, comp, reentry, "", css, entry, pages}
}

func BuiltInBlueprints() []ScenarioBlueprint {
	return builtInBlueprintsForLang("zh")
}

func builtInBlueprintsForLang(lang string) []ScenarioBlueprint {
	en := strings.HasPrefix(strings.ToLower(strings.TrimSpace(lang)), "en")
	doc := func(body string) string { return bpDocLang(en, body) }
	t := func(zh, enText string) string { return bpPick(en, zh, enText) }
	return []ScenarioBlueprint{
		bpDef("first_error_retry_check", "首错提示重试核验流", "First-Attempt Retry Verification",
			"首次提交展示页内错误提示并清空指定输入项，第二次提交流转至安全宣教完成页。",
			"Shows an inline retry hint on the first submission and advances to the awareness completion page on the second attempt.",
			"retry", "education", "verify",
			bpTheme("#2563eb", "#1d4ed8", "rgba(37,99,235,.10)"),
			ReentryReuseSession, []string{"allow_retry", "page_submit_count", "inline_feedback"},
			bpPage("verify", t("员工身份核验", "Employee Verification"), PageForm, 1, 0, 80, 140, `{"submit_policy":"allow_retry","max_submits":5}`,
				doc(bpHeader(svgShieldMark, t("内部核验", "Internal Check"))+t(
					`<h1 class="title">员工安全演练身份核验</h1><p class="lead">您好 {{.target.DisplayName}}，请核对您的工作邮箱并输入通知中的核验确认码，以完成本次内部信息确认。</p><form id="verify-form" method="POST"><div class="field"><label for="f-email">企业邮箱</label><input id="f-email" name="email" type="email" value="{{.target.Email}}" autocomplete="email" required /></div><div class="field"><label for="f-code">核验确认码</label><input id="f-code" name="confirm_code" type="text" placeholder="请输入核验确认码" autocomplete="one-time-code" required /></div><div data-flow-error class="err" role="alert"></div><button type="submit" class="btn">提交核验</button></form>`,
					`<h1 class="title">Employee Verification Check</h1><p class="lead">Hello {{.target.DisplayName}}, please confirm your work email and enter the verification code from the notice to complete this check.</p><form id="verify-form" method="POST"><div class="field"><label for="f-email">Work Email</label><input id="f-email" name="email" type="email" value="{{.target.Email}}" autocomplete="email" required /></div><div class="field"><label for="f-code">Verification Code</label><input id="f-code" name="confirm_code" type="text" placeholder="Enter verification code" autocomplete="one-time-code" required /></div><div data-flow-error class="err" role="alert"></div><button type="submit" class="btn">Verify & Continue</button></form>`,
				)),
				bpTr(TriggerFormSubmit, `{"form_id":"verify-form"}`, `{"logic":"and","rules":[{"field":"$flow.page_submit_count","op":"eq","value":"1"}]}`, 20, ActionFeedback,
					t(`{"message":"核验信息校验未通过，请重新确认后再次提交。","feedback_mode":"inline","error_selector":"[data-flow-error]","clear_fields":["confirm_code"],"focus_field":"confirm_code","delay_ms":450}`,
						`{"message":"Verification failed. Please double-check your code and try again.","feedback_mode":"inline","error_selector":"[data-flow-error]","clear_fields":["confirm_code"],"focus_field":"confirm_code","delay_ms":450}`)),
				bpTr(TriggerFormSubmit, `{"form_id":"verify-form"}`, `{}`, 10, ActionLanding, `{"path":"education"}`)),
			bpPage("education", t("安全意识宣教页", "Security Awareness Debrief"), PageStatic, 0, 1, 480, 140, `{}`,
				doc(bpHeader(svgShieldMark, t("安全宣教复盘", "Awareness Debrief"))+t(
					`<h1 class="title">这是一次内部安全意识演练</h1><p class="lead">感谢您的参与。本次页面属于经授权的内部安全演练，未留存敏感业务凭据。日常收到核验或紧急通知邮件时，请务必按以下三步核实：</p><ul class="checklist"><li><strong>1. 核对发件人真实域名</strong>警惕名称相似的仿冒域名或外部匿名邮箱发来的“紧急通知”。</li><li><strong>2. 检查浏览器地址栏与证书</strong>在输入工号、验证码或内部信息前，先确认页面属于公司官方门户域名。</li><li><strong>3. 遇疑及时通过官方渠道复核</strong>通过内部 IM 或安全响应群向安全团队上报，切勿轻信页面内的二次重试提示。</li></ul>`,
					`<h1 class="title">This Was an Internal Security Awareness Drill</h1><p class="lead">Thank you for participating. This page is part of an authorized security simulation and no real business credentials were exposed. When you receive urgent verification emails, always check:</p><ul class="checklist"><li><strong>1. Verify the Sender Domain</strong>Watch out for lookalike domains or external addresses posing as internal IT or HR.</li><li><strong>2. Inspect the Browser Address Bar</strong>Confirm the exact official corporate portal domain before entering any codes or account details.</li><li><strong>3. Confirm via Official Channels</strong>Verify suspicious requests through internal IM or the Security team rather than trusting retry prompts.</li></ul>`,
				))),
		),
		bpDef("multi_step_pipeline_drill", "多步核验 + 动作链宣教流", "Multi-Step Pipeline & Awareness Flow",
			"第一步校验目标邮箱匹配并允许改错重填，第二步通过动作链写入状态变量后进入宣教完成页。",
			"Validates target email match with retry on step 1, then runs a set_var + landing action pipeline on step 2.",
			"multi_step", "done", "step-1",
			bpTheme("#0f172a", "#1e293b", "rgba(15,23,42,.08)"),
			ReentryNewSessionOnComplete, []string{"cross_eq", "pipeline", "set_var"},
			bpPage("step-1", t("步骤一：邮箱确认", "Step 1: Email Confirmation"), PageForm, 1, 0, 60, 140, `{"submit_policy":"allow_retry","max_submits":5}`,
				doc(bpHeader(svgKeyMark, t("步骤 1 / 2", "Step 1 / 2"))+t(
					`<h1 class="title">确认受测工作邮箱</h1><p class="lead">您好 {{.target.DisplayName}}，请输入接收本次内部通知的工作邮箱以继续。</p><form method="POST"><div class="field"><label for="s1-email">工作邮箱</label><input id="s1-email" name="email" type="email" placeholder="name@company.com" autocomplete="email" required /></div><div data-flow-error class="err" role="alert"></div><button type="submit" class="btn">下一步</button></form>`,
					`<h1 class="title">Confirm Your Work Email</h1><p class="lead">Hello {{.target.DisplayName}}, please enter the work email address that received this internal notice to continue.</p><form method="POST"><div class="field"><label for="s1-email">Work Email</label><input id="s1-email" name="email" type="email" placeholder="name@company.com" autocomplete="email" required /></div><div data-flow-error class="err" role="alert"></div><button type="submit" class="btn">Continue</button></form>`,
				)),
				bpTr(TriggerFormSubmit, `{}`, `{"logic":"and","rules":[{"field":"$input.email","op":"cross_neq","field_b":"$target.email"}]}`, 20, ActionFeedback,
					t(`{"message":"输入的邮箱与当前通知收件人不匹配，请检查后重试。","feedback_mode":"inline","error_selector":"[data-flow-error]","focus_field":"email","delay_ms":300}`,
						`{"message":"The entered email does not match the recipient of this notice. Please verify and try again.","feedback_mode":"inline","error_selector":"[data-flow-error]","focus_field":"email","delay_ms":300}`)),
				bpTr(TriggerFormSubmit, `{}`, `{}`, 10, ActionNavigate, `{"path":"step-2"}`)),
			bpPage("step-2", t("步骤二：部门确认", "Step 2: Department Confirmation"), PageForm, 1, 1, 440, 140, `{"submit_policy":"once"}`,
				doc(bpHeader(svgKeyMark, t("步骤 2 / 2", "Step 2 / 2"))+t(
					`<h1 class="title">确认所属部门信息</h1><div class="meta-box"><span>已识别邮箱</span><strong>{{.flow.email}}</strong></div><form method="POST"><div class="field"><label for="s2-dept">所属部门</label><input id="s2-dept" name="department" type="text" placeholder="例如：研发部 / 信息安全部" required /></div><div data-flow-error class="err" role="alert"></div><button type="submit" class="btn">完成确认</button></form>`,
					`<h1 class="title">Confirm Your Department</h1><div class="meta-box"><span>Verified Email</span><strong>{{.flow.email}}</strong></div><form method="POST"><div class="field"><label for="s2-dept">Department</label><input id="s2-dept" name="department" type="text" placeholder="e.g. Engineering / Security" required /></div><div data-flow-error class="err" role="alert"></div><button type="submit" class="btn">Complete Confirmation</button></form>`,
				)),
				bpTr(TriggerFormSubmit, `{}`, `{}`, 10, ActionPipeline, `{"steps":[{"type":"set_var","key":"stage","value":"confirmed"},{"type":"landing","path":"done"}]}`)),
			bpPage("done", t("演练完成宣教", "Drill Complete Debrief"), PageStatic, 0, 2, 820, 140, `{}`,
				doc(bpHeader(svgShieldMark, t("已完成 · {{.var.stage}}", "Completed · {{.var.stage}}"))+t(
					`<h1 class="title">安全意识演练复盘提示</h1><p class="lead">您已完成本次多步信息核验演练。真实钓鱼页面常通过“分步收集”降低警惕，请牢记以下防线：</p><ul class="checklist"><li><strong>警惕分步引导页面</strong>即使第一步仅要求输入邮箱，后续步骤仍可能逐步索要敏感信息。</li><li><strong>优先走官方书签入口</strong>涉及组织信息确认或账号异常时，请直接从公司官方门户登录核实。</li></ul>`,
					`<h1 class="title">Security Awareness Debrief</h1><p class="lead">You have completed this multi-step verification simulation. Real phishing pages often collect information gradually across steps to lower suspicion:</p><ul class="checklist"><li><strong>Watch for Staged Prompts</strong>Even if step 1 only asks for an email address, subsequent pages may request sensitive credentials.</li><li><strong>Use Official Bookmarks</strong>Always navigate directly to trusted corporate portals rather than following links inside emails.</li></ul>`,
				))),
		),
		bpDef("adaptive_device_dept_routing", "按终端与部门智能分流流", "Adaptive Device & Department Routing",
			"入口页基于 $env.device_type 自动分流移动端与桌面端页面，支持倒计时自动流转至宣教页。",
			"Routes participants on page_load by $env.device_type and supports decoupled auto_timer transitions.",
			"routing", "notice", "router",
			bpTheme("#0284c7", "#0369a1", "rgba(2,132,199,.10)"),
			ReentryReuseSession, []string{"page_load", "env.device_type", "auto_timer"},
			bpPage("router", t("入口分流页", "Device Router"), PageStatic, 1, 0, 60, 180, `{}`,
				doc(bpHeader(svgShieldMark, t("智能适配", "Smart Routing"))+t(
					`<div style="text-align:center;padding:8px 0"><div class="spinner"></div><h1 class="title" style="font-size:18px">正在为您适配终端视图…</h1><p class="lead" style="margin-bottom:0">请稍候，系统正在检测访问环境并加载对应公告。</p></div>`,
					`<div style="text-align:center;padding:8px 0"><div class="spinner"></div><h1 class="title" style="font-size:18px">Preparing Your Device View…</h1><p class="lead" style="margin-bottom:0">Please wait while we detect your device and load the matching notice.</p></div>`,
				)),
				bpTr(TriggerPageLoad, `{}`, `{"logic":"and","rules":[{"field":"$env.device_type","op":"eq","value":"mobile"}]}`, 20, ActionNavigate, `{"path":"mobile"}`),
				bpTr(TriggerPageLoad, `{}`, `{}`, 10, ActionNavigate, `{"path":"desktop"}`)),
			bpPage("mobile", t("移动端通知页", "Mobile Bulletin"), PageStatic, 1, 1, 440, 60, `{}`,
				doc(bpHeader(svgShieldMark, t("移动端公告", "Mobile Notice"))+t(
					`<h1 class="title">移动端内部安全公告</h1><p class="lead">您好 {{.target.DisplayName}}，请点击下方按钮查看完整说明（或 <strong data-flow-countdown>8</strong> 秒后自动进入宣教页）。</p><button type="button" class="btn" data-flow-action="ack">立即查看详情</button>`,
					`<h1 class="title">Mobile Security Bulletin</h1><p class="lead">Hello {{.target.DisplayName}}, tap below to view the full notice (or continue automatically in <strong data-flow-countdown>8</strong>s).</p><button type="button" class="btn" data-flow-action="ack">View Details Now</button>`,
				)),
				bpTr(TriggerButtonClick, `{"action":"ack"}`, `{}`, 10, ActionLanding, `{"path":"notice"}`),
				bpTr(TriggerAutoTimer, `{"seconds":8,"silent":true}`, `{}`, 20, ActionLanding, `{"path":"notice"}`)),
			bpPage("desktop", t("桌面端通知页", "Desktop Bulletin"), PageStatic, 1, 2, 440, 300, `{}`,
				doc(bpHeader(svgShieldMark, t("桌面端公告", "Desktop Notice"))+t(
					`<h1 class="title">桌面端内部安全公告</h1><div class="meta-box"><span>当前受众</span><strong>{{.target.DisplayName}} · {{.target.OrgPath}}</strong></div><p class="lead">请点击下方按钮阅读本次内部安全意识演练说明与防护要点。</p><button type="button" class="btn" data-flow-action="ack">进入宣教页</button>`,
					`<h1 class="title">Desktop Security Bulletin</h1><div class="meta-box"><span>Participant</span><strong>{{.target.DisplayName}} · {{.target.OrgPath}}</strong></div><p class="lead">Click below to read the security awareness briefing and key takeaways.</p><button type="button" class="btn" data-flow-action="ack">Open Awareness Page</button>`,
				)),
				bpTr(TriggerButtonClick, `{"action":"ack"}`, `{}`, 10, ActionLanding, `{"path":"notice"}`)),
			bpPage("notice", t("安全宣教页", "Awareness Notice"), PageStatic, 0, 3, 820, 180, `{}`,
				doc(bpHeader(svgShieldMark, t("安全意识宣教", "Security Awareness"))+t(
					`<h1 class="title">保持跨终端链接警惕</h1><p class="lead">无论在手机端还是桌面端，收到陌生通知或倒计时催促链接时，都应停顿 3 秒核对来源。</p><ul class="checklist"><li><strong>移动端地址栏更容易折叠</strong>长按链接先预览完整域名，再决定是否打开。</li><li><strong>不被倒计时制造的紧迫感裹挟</strong>凡是要求“立即确认/即将过期”的外部链接，请先联系安全团队核实。</li></ul>`,
					`<h1 class="title">Stay Vigilant Across Mobile & Desktop</h1><p class="lead">Whether on mobile or desktop, pause for 3 seconds to inspect the source whenever an email creates urgency or includes countdown timers.</p><ul class="checklist"><li><strong>Mobile Address Bars Hide Domains</strong>Long-press links to preview the full destination domain before opening.</li><li><strong>Resist Artificial Urgency</strong>Verify any "expiring soon" or "immediate confirmation" request with Security first.</li></ul>`,
				))),
		),
		bpDef("policy_ack_awareness_drill", "制度签收与安全核验演练流", "Policy Acknowledgment & Awareness Flow",
			"模拟企业年度安全制度签收：公告查阅 → 员工信息签收确认（含首错重试）→ 安全意识复盘页。",
			"Simulates an internal policy sign-off flow: bulletin review -> employee confirmation with retry -> awareness debrief.",
			"policy", "education", "bulletin",
			bpTheme("#4f46e5", "#4338ca", "rgba(79,70,229,.10)"),
			ReentryReuseSession, []string{"button_click", "allow_retry", "awareness"},
			bpPage("bulletin", t("制度更新公告", "Policy Update Bulletin"), PageStatic, 1, 0, 60, 140, `{}`,
				doc(bpHeader(svgDocMark, t("内部通知", "Internal Notice"))+t(
					`<h1 class="title">信息安全管理制度修订签收</h1><p class="lead">您好 {{.target.DisplayName}}（{{.target.OrgPath}}），本季度内部信息安全规范已更新，请阅知主要修订项后进入员工签收确认。</p><ul class="checklist" style="margin:0 0 20px"><li><strong>外部附件与链接复核规范</strong>明确可疑邮件一键上报流程与核验责任。</li><li><strong>终端锁屏与凭据保护要求</strong>严禁在未认证的第三方页面输入内部账号信息。</li></ul><button type="button" class="btn" data-flow-action="review">我已阅读，前往签收确认</button>`,
					`<h1 class="title">Information Security Policy Sign-Off</h1><p class="lead">Hello {{.target.DisplayName}} ({{.target.OrgPath}}), this quarter's security policy has been updated. Please review the key changes before completing employee sign-off.</p><ul class="checklist" style="margin:0 0 20px"><li><strong>External Link & Attachment Verification</strong>Clarifies reporting and verification procedures for suspicious emails.</li><li><strong>Endpoint & Credential Protection</strong>Never enter corporate credentials on unverified third-party portals.</li></ul><button type="button" class="btn" data-flow-action="review">I Have Read This — Proceed to Sign-Off</button>`,
				)),
				bpTr(TriggerButtonClick, `{"action":"review"}`, `{}`, 10, ActionNavigate, `{"path":"ack"}`)),
			bpPage("ack", t("员工签收确认", "Employee Sign-Off"), PageForm, 1, 1, 440, 140, `{"submit_policy":"allow_retry","max_submits":5}`,
				doc(bpHeader(svgDocMark, t("签收确认", "Sign-Off"))+t(
					`<h1 class="title">提交制度签收信息</h1><p class="lead">请核对您的工作邮箱并填写工号与签收确认码以完成记录。</p><form id="ack-form" method="POST"><div class="field"><label for="ack-email">工作邮箱</label><input id="ack-email" name="email" type="email" value="{{.target.Email}}" required /></div><div class="field"><label for="ack-emp">员工工号</label><input id="ack-emp" name="employee_id" type="text" placeholder="例如：EMP-2048" required /></div><div class="field"><label for="ack-code">签收确认码</label><input id="ack-code" name="confirm_code" type="text" placeholder="请输入邮件中的确认码" required /></div><div data-flow-error class="err" role="alert"></div><button type="submit" class="btn">确认签收</button></form>`,
					`<h1 class="title">Submit Policy Acknowledgment</h1><p class="lead">Confirm your work email and enter your employee ID and confirmation code to record your sign-off.</p><form id="ack-form" method="POST"><div class="field"><label for="ack-email">Work Email</label><input id="ack-email" name="email" type="email" value="{{.target.Email}}" required /></div><div class="field"><label for="ack-emp">Employee ID</label><input id="ack-emp" name="employee_id" type="text" placeholder="e.g. EMP-2048" required /></div><div class="field"><label for="ack-code">Confirmation Code</label><input id="ack-code" name="confirm_code" type="text" placeholder="Enter code from the email" required /></div><div data-flow-error class="err" role="alert"></div><button type="submit" class="btn">Confirm Sign-Off</button></form>`,
				)),
				bpTr(TriggerFormSubmit, `{"form_id":"ack-form"}`, `{"logic":"and","rules":[{"field":"$flow.page_submit_count","op":"eq","value":"1"}]}`, 20, ActionFeedback,
					t(`{"message":"签收确认码校验未通过，请核对后重新输入。","feedback_mode":"inline","error_selector":"[data-flow-error]","clear_fields":["confirm_code"],"focus_field":"confirm_code","delay_ms":400}`,
						`{"message":"Confirmation code verification failed. Please check and re-enter.","feedback_mode":"inline","error_selector":"[data-flow-error]","clear_fields":["confirm_code"],"focus_field":"confirm_code","delay_ms":400}`)),
				bpTr(TriggerFormSubmit, `{"form_id":"ack-form"}`, `{}`, 10, ActionLanding, `{"path":"education"}`)),
			bpPage("education", t("安全意识复盘页", "Security Awareness Debrief"), PageStatic, 0, 2, 820, 140, `{}`,
				doc(bpHeader(svgShieldMark, t("演练复盘", "Drill Debrief"))+t(
					`<h1 class="title">这是一次“制度签收”主题安全演练</h1><p class="lead">“HR 通知 / 合规制度签收 / 福利确认”是社工演练中最常见的高点击场景之一。下次遇到类似邮件时：</p><ul class="checklist"><li><strong>1. 从官方 OA / 内网入口查阅制度</strong>不要直接通过邮件链接进入陌生签收表单。</li><li><strong>2. 留意域名与发件人细节</strong>确认是否为公司正式发件域名，注意拼写细微差异。</li><li><strong>3. 及时上报可疑签收通知</strong>发现异常请第一时间通知信息安全团队。</li></ul>`,
					`<h1 class="title">This Was a Policy Sign-Off Security Drill</h1><p class="lead">HR notices, compliance sign-offs, and benefit updates are among the most effective social-engineering lures. Next time:</p><ul class="checklist"><li><strong>1. Access Policies via the Intranet</strong>Open your corporate portal directly instead of following email sign-off links.</li><li><strong>2. Check Sender & Domain Details</strong>Look closely for subtle domain typos or external senders.</li><li><strong>3. Report Suspicious Notices Promptly</strong>Alert the Information Security team whenever something looks unusual.</li></ul>`,
				))),
		),
		bpDef("staged_otp_delay_drill", "分步核验 + 等待过渡 + 宣教复盘流", "Staged Code Check + Delay + Awareness",
			"四段式拟真演练：身份核验（含首错提示）→ 6 位演练确认码 → 延迟过渡校验 → 安全宣教完成页。",
			"4-stage drill: identity check (with inline retry) -> 6-digit demo code -> timed verification delay -> awareness debrief.",
			"multi_step", "education", "verify",
			bpTheme("#059669", "#047857", "rgba(5,150,105,.10)"),
			ReentryReuseSession, []string{"allow_retry", "otp_step", "delay_timer"},
			bpPage("verify", t("步骤一：身份确认", "Step 1: Identity Check"), PageForm, 1, 0, 60, 140, `{"submit_policy":"allow_retry","max_submits":5}`,
				doc(bpHeader(svgKeyMark, t("步骤 1 / 3", "Step 1 / 3"))+t(
					`<h1 class="title">内部安全通行核验</h1><p class="lead">您好 {{.target.DisplayName}}，请先确认您的工作邮箱与工号以便下发演练确认码。</p><form id="stage-verify" method="POST"><div class="field"><label for="v-email">工作邮箱</label><input id="v-email" name="email" type="email" value="{{.target.Email}}" required /></div><div class="field"><label for="v-emp">员工编号</label><input id="v-emp" name="employee_id" type="text" placeholder="请输入员工编号" required /></div><div data-flow-error class="err" role="alert"></div><button type="submit" class="btn">下一步：获取确认码</button></form>`,
					`<h1 class="title">Internal Security Access Check</h1><p class="lead">Hello {{.target.DisplayName}}, confirm your work email and employee ID to issue a drill verification code.</p><form id="stage-verify" method="POST"><div class="field"><label for="v-email">Work Email</label><input id="v-email" name="email" type="email" value="{{.target.Email}}" required /></div><div class="field"><label for="v-emp">Employee ID</label><input id="v-emp" name="employee_id" type="text" placeholder="Enter your employee ID" required /></div><div data-flow-error class="err" role="alert"></div><button type="submit" class="btn">Next: Request Code</button></form>`,
				)),
				bpTr(TriggerFormSubmit, `{"form_id":"stage-verify"}`, `{"logic":"and","rules":[{"field":"$flow.page_submit_count","op":"eq","value":"1"}]}`, 20, ActionFeedback,
					t(`{"message":"员工编号格式校验未通过，请重新核对后提交。","feedback_mode":"inline","error_selector":"[data-flow-error]","clear_fields":["employee_id"],"focus_field":"employee_id","delay_ms":400}`,
						`{"message":"Employee ID validation failed. Please double-check and resubmit.","feedback_mode":"inline","error_selector":"[data-flow-error]","clear_fields":["employee_id"],"focus_field":"employee_id","delay_ms":400}`)),
				bpTr(TriggerFormSubmit, `{"form_id":"stage-verify"}`, `{}`, 10, ActionNavigate, `{"path":"otp"}`)),
			bpPage("otp", t("步骤二：二次确认码", "Step 2: Verification Code"), PageForm, 1, 1, 440, 140, `{"submit_policy":"once"}`,
				doc(bpHeader(svgKeyMark, t("步骤 2 / 3", "Step 2 / 3"))+t(
					`<h1 class="title">输入 6 位演练确认码</h1><div class="meta-box"><span>当前账号</span><strong>{{.flow.email}}</strong></div><p class="lead">请输入 6 位演练测试确认码（示例：123456）以完成二次验证。</p><form method="POST"><div class="field"><label for="v-otp">6 位确认码</label><input id="v-otp" class="code-input" name="verify_code" type="text" inputmode="numeric" maxlength="6" placeholder="000000" autocomplete="one-time-code" required /></div><div data-flow-error class="err" role="alert"></div><button type="submit" class="btn">验证并继续</button></form>`,
					`<h1 class="title">Enter 6-Digit Verification Code</h1><div class="meta-box"><span>Account</span><strong>{{.flow.email}}</strong></div><p class="lead">Enter the 6-digit test verification code (e.g. 123456) to complete the second step.</p><form method="POST"><div class="field"><label for="v-otp">6-Digit Code</label><input id="v-otp" class="code-input" name="verify_code" type="text" inputmode="numeric" maxlength="6" placeholder="000000" autocomplete="one-time-code" required /></div><div data-flow-error class="err" role="alert"></div><button type="submit" class="btn">Verify & Continue</button></form>`,
				)),
				bpTr(TriggerFormSubmit, `{}`, `{}`, 10, ActionNavigate, `{"path":"checking"}`)),
			bpPage("checking", t("步骤三：核验处理中", "Step 3: Verifying"), PageDelay, 1, 2, 820, 140,
				t(`{"delay_seconds":4,"message":"正在校验确认码..."}`, `{"delay_seconds":4,"message":"Verifying code..."}`),
				doc(bpHeader(svgShieldMark, t("步骤 3 / 3", "Step 3 / 3"))+t(
					`<div style="text-align:center;padding:8px 0"><div class="spinner"></div><h1 class="title" style="font-size:19px">正在核验确认状态…</h1><p class="lead" style="margin-bottom:0">系统正在完成校验，页面将在 <strong data-flow-countdown>4</strong> 秒后自动跳转。</p></div>`,
					`<div style="text-align:center;padding:8px 0"><div class="spinner"></div><h1 class="title" style="font-size:19px">Verifying Your Session…</h1><p class="lead" style="margin-bottom:0">Please wait. You will be redirected automatically in <strong data-flow-countdown>4</strong>s.</p></div>`,
				)),
				bpTr(TriggerAutoTimer, `{"seconds":4}`, `{}`, 10, ActionLanding, `{"path":"education"}`)),
			bpPage("education", t("安全意识复盘页", "Security Awareness Debrief"), PageStatic, 0, 3, 1200, 140, `{}`,
				doc(bpHeader(svgShieldMark, t("演练已完成", "Drill Complete"))+t(
					`<h1 class="title">警惕诱导二次验证码（OTP）的页面</h1><p class="lead">本次四段式流程旨在演练“多步核验 + 二次确认码”场景下的安全识别能力。牢记以下核心原则：</p><ul class="checklist"><li><strong>1. 二次验证码等同于实时授权</strong>切勿在非官方域名或陌生邮件跳转页中输入动态口令或一次性验证码。</li><li><strong>2. 核对上下文与域名一致性</strong>遇到“请重新输入/二次核验”时，先停下来检查浏览器地址栏。</li><li><strong>3. 发现异常立即上报安全团队</strong>及时阻断钓鱼链路可保护整个组织免受连锁风险。</li></ul>`,
					`<h1 class="title">Beware Pages Prompting for One-Time Passcodes (OTP)</h1><p class="lead">This 4-stage flow demonstrates how real-time phishing captures secondary verification codes. Remember these key rules:</p><ul class="checklist"><li><strong>1. OTPs Grant Live Session Access</strong>Never enter authenticator or SMS codes on unfamiliar domains opened from email links.</li><li><strong>2. Inspect the Domain on Retry Prompts</strong>When asked to "re-enter" or "verify again," pause and verify the URL first.</li><li><strong>3. Report Suspicious Prompts Immediately</strong>Rapid reporting helps protect the entire organization from account takeover.</li></ul>`,
				))),
		),
	}
}

func GetBlueprint(id string, lang ...string) (ScenarioBlueprint, bool) {
	l := "zh"
	if len(lang) > 0 {
		l = lang[0]
	}
	bps := builtInBlueprintsForLang(l)
	if i := slices.IndexFunc(bps, func(bp ScenarioBlueprint) bool { return bp.Summary.ID == id }); i >= 0 {
		return bps[i], true
	}
	return ScenarioBlueprint{}, false
}
