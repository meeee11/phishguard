package flow

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	domainflow "fishtool/internal/domain/flow"
	"fishtool/internal/store"
)

// ValidationIssue describes a single graph or configuration diagnostic produced
// by ValidateScenarioGraph.
type ValidationIssue struct {
	Level   string
	Code    string
	Message string
	Params  map[string]string
}

// ValidationReport summarizes graph validation across all pages and transitions
// of a scenario (reusable across HTTP handlers, MCP tools, and publish gates).
type ValidationReport struct {
	ScenarioID string
	Valid      bool
	ErrorCount int
	Issues     []ValidationIssue
	PageCount  int
	TransCount int
}

func isNavActionType(at string) bool {
	return at == string(domainflow.ActionNavigate) || at == string(domainflow.ActionLanding) || at == string(domainflow.ActionEndFlow)
}

func isExitActionType(at string) bool {
	return at == string(domainflow.ActionLanding) || at == string(domainflow.ActionEndFlow) || at == string(domainflow.ActionRedirect)
}

// ValidateScenarioGraph inspects a scenario's page graph and transition rules
// for structural errors (missing entry, dead-end entry, dangling transition targets,
// disallowed decision hosts) and warnings (orphan pages, closed loops, retry policy).
func ValidateScenarioGraph(sc store.Scenario, pages []store.ScenarioPage, allTrans []store.ScenarioTransition, lang ...string) ValidationReport {
	en := len(lang) > 0 && strings.HasPrefix(strings.ToLower(strings.TrimSpace(lang[0])), "en")
	pick := func(zh, enText string) string {
		if en {
			return enText
		}
		return zh
	}
	var errs, warns []ValidationIssue
	add := func(isErr bool, code, message string, params map[string]string) {
		lvl := "warning"
		dst := &warns
		if isErr {
			lvl = "error"
			dst = &errs
		}
		*dst = append(*dst, ValidationIssue{Level: lvl, Code: code, Message: message, Params: params})
	}
	if len(pages) == 0 {
		add(true, "no_pages", pick("场景还没有任何页面", "Scenario has no pages yet"), nil)
	} else if sc.EntryPageID == "" {
		add(true, "no_entry", pick("场景未设置入口页面", "Scenario has no entry page configured"), nil)
	}
	transByPage := make(map[string][]store.ScenarioTransition)
	toPagePaths := make(map[string]bool)
	pagePaths := make(map[string]bool, len(pages))
	pageByID := make(map[string]store.ScenarioPage, len(pages))
	for _, p := range pages {
		pageByID[p.ID] = p
		pagePaths[domainflow.CanonicalPagePath(p.Path)] = true
	}
	resolveRef := func(ref domainflow.TargetPageRef) string {
		if p, ok := pageByID[ref.TargetPageID]; ok && ref.TargetPageID != "" {
			return domainflow.CanonicalPagePath(p.Path)
		}
		return domainflow.CanonicalPagePath(ref.Path)
	}
	hasExit := false
	for _, t := range allTrans {
		transByPage[t.FromPageID] = append(transByPage[t.FromPageID], t)
		hasExit = hasExit || isExitActionType(t.ActionType)
		refs, _ := domainflow.ExtractTransitionTargetRefs(t.ActionType, t.ActionConfig)
		for _, ref := range refs {
			if p := resolveRef(ref); p != "" {
				toPagePaths[p] = true
			}
			hasExit = hasExit || ref.Action == string(domainflow.ActionLanding) || ref.Action == string(domainflow.ActionEndFlow)
		}
		if t.ActionType == string(domainflow.ActionPipeline) {
			var cfg domainflow.ActionConfig
			if json.Unmarshal([]byte(t.ActionConfig), &cfg) == nil {
				for _, st := range cfg.Steps {
					hasExit = hasExit || isExitActionType(st.Type)
					if st.Type == "decision_http" && st.URL != "" && !sc.Config.DecisionHostAllowed(st.URL) {
						add(true, "decision_host_not_allowed",
							pick("动作链中的内部决策接口 "+st.URL+" 未加入场景的决策域名白名单", "Pipeline decision endpoint "+st.URL+" is not in the scenario's allowed decision hosts"),
							map[string]string{"url": st.URL})
					}
				}
			}
		}
		if (t.ActionType == "landing" || t.ActionType == "end_flow") && len(refs) == 0 {
			add(true, "completion_target_missing",
				pick("动作 "+t.ActionType+" 未配置完成目标页，请为它选择完成后的落地页", "Action "+t.ActionType+" has no target landing page configured"),
				map[string]string{"action": t.ActionType})
		} else if t.ActionType == string(domainflow.ActionNavigate) && len(refs) == 0 {
			add(true, "missing_terminal_page",
				pick("动作 navigate 未配置跳转目标页", "Action navigate has no target page configured"),
				map[string]string{"action": t.ActionType, "path": ""})
		} else if isNavActionType(t.ActionType) || t.ActionType == "pipeline" || t.ActionType == string(domainflow.ActionWebhook) {
			for _, ref := range refs {
				if want := resolveRef(ref); want == "" || !pagePaths[want] {
					act := ref.Action
					if t.ActionType == "landing" || t.ActionType == "end_flow" {
						act = t.ActionType
					}
					add(true, "missing_terminal_page",
						pick("动作 "+act+" 跳转到 /"+want+"，但场景没有路径为 \""+want+"\" 的页面", "Action "+act+" targets /"+want+", but no page with path \""+want+"\" exists"),
						map[string]string{"action": act, "path": want})
				}
			}
		}
		if p, ok := pageByID[t.FromPageID]; ok {
			if t.TriggerType == string(domainflow.TriggerFormSubmit) && p.PageType == string(domainflow.PageForm) && (t.ActionType == string(domainflow.ActionAlert) || t.ActionType == string(domainflow.ActionFeedback)) && domainflow.ParsePageConfig(p.ConfigJSON).EffectiveSubmitPolicy() == domainflow.SubmitOnce {
				add(false, "retry_feedback_on_once_page",
					pick("页面 \""+p.Path+"\" 配置了提示反馈规则，但提交策略仍为单次提交（建议改为允许重试）", "Page \""+p.Path+"\" has an inline feedback rule, but its submit policy is still once (recommend switching to allow_retry)"),
					map[string]string{"path": p.Path})
			}
			if t.TriggerType == string(domainflow.TriggerAutoTimer) && p.PageType != string(domainflow.PageDelay) && domainflow.ParseTriggerConfig(t.TriggerConfig).Seconds <= 0 {
				add(false, "auto_timer_missing_seconds",
					pick("页面 \""+p.Path+"\" 的定时触发规则未设置有效等待秒数", "Auto-timer transition on page \""+p.Path+"\" has no valid wait duration configured"),
					map[string]string{"path": p.Path})
			}
		}
	}
	if sc.EntryPageID != "" {
		for _, p := range pages {
			if p.ID != sc.EntryPageID && !toPagePaths[domainflow.CanonicalPagePath(p.Path)] {
				add(false, "orphan",
					pick("页面 \""+p.Path+"\" 可能无法从入口页到达", "Page \""+p.Path+"\" may not be reachable from the entry page"),
					map[string]string{"path": p.Path})
			}
		}
		if _, exists := pageByID[sc.EntryPageID]; !exists {
			add(true, "entry_missing", pick("入口页面已被删除，请重新设置入口", "Entry page was deleted; please select a new entry page"), nil)
		} else if len(pages) > 1 && len(transByPage[sc.EntryPageID]) == 0 {
			cnt := fmt.Sprintf("%d", len(pages)-1)
			add(true, "entry_dead_end",
				pick("入口页面没有任何跳转规则，其余 "+cnt+" 个页面无法到达", "Entry page has no outgoing transitions; the other "+cnt+" page(s) cannot be reached"),
				map[string]string{"count": cnt})
		}
	}
	if len(pages) > 1 && !hasExit && !slices.ContainsFunc(pages, func(p store.ScenarioPage) bool { return len(transByPage[p.ID]) == 0 }) {
		add(false, "no_exit", pick("所有页面都有后续跳转且缺少 landing/end_flow，场景可能形成闭环、没有终点", "All pages have outgoing transitions without a landing/end_flow exit; the flow may loop indefinitely"), nil)
	}
	if sc.CompletionPath != "" && !pagePaths[domainflow.CanonicalPagePath(sc.CompletionPath)] {
		add(true, "completion_path_missing",
			pick("完成路径 /"+sc.CompletionPath+" 在场景中不存在", "Completion path /"+sc.CompletionPath+" does not exist in this scenario"),
			map[string]string{"path": sc.CompletionPath})
	}
	issues := make([]ValidationIssue, 0, len(errs)+len(warns))
	issues = append(issues, errs...)
	issues = append(issues, warns...)
	return ValidationReport{
		ScenarioID: sc.ID,
		Valid:      len(errs) == 0,
		ErrorCount: len(errs),
		Issues:     issues,
		PageCount:  len(pages),
		TransCount: len(allTrans),
	}
}
