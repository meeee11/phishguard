package flow

import (
	"encoding/json"
	"fmt"
	"slices"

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
func ValidateScenarioGraph(sc store.Scenario, pages []store.ScenarioPage, allTrans []store.ScenarioTransition) ValidationReport {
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
		add(true, "no_pages", "场景还没有任何页面", nil)
	} else if sc.EntryPageID == "" {
		add(true, "no_entry", "场景未设置入口页面", nil)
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
						add(true, "decision_host_not_allowed", "动作链中的内部决策接口 "+st.URL+" 未加入场景的决策域名白名单", map[string]string{"url": st.URL})
					}
				}
			}
		}
		if (t.ActionType == "landing" || t.ActionType == "end_flow") && len(refs) == 0 {
			add(true, "completion_target_missing", "动作 "+t.ActionType+" 未配置完成目标页，请为它选择完成后的落地页", map[string]string{"action": t.ActionType})
		} else if isNavActionType(t.ActionType) || t.ActionType == "pipeline" {
			for _, ref := range refs {
				if want := resolveRef(ref); want == "" || !pagePaths[want] {
					act := ref.Action
					if t.ActionType == "landing" || t.ActionType == "end_flow" {
						act = t.ActionType
					}
					add(true, "missing_terminal_page", "动作 "+act+" 跳转到 /"+want+"，但场景没有路径为 \""+want+"\" 的页面", map[string]string{"action": act, "path": want})
				}
			}
		}
		if p, ok := pageByID[t.FromPageID]; ok {
			if t.TriggerType == string(domainflow.TriggerFormSubmit) && p.PageType == string(domainflow.PageForm) && (t.ActionType == string(domainflow.ActionAlert) || t.ActionType == string(domainflow.ActionFeedback)) && domainflow.ParsePageConfig(p.ConfigJSON).EffectiveSubmitPolicy() == domainflow.SubmitOnce {
				add(false, "retry_feedback_on_once_page", "页面 \""+p.Path+"\" 配置了提示反馈规则，但提交策略仍为单次提交（建议改为允许重试）", map[string]string{"path": p.Path})
			}
			if t.TriggerType == string(domainflow.TriggerAutoTimer) && p.PageType != string(domainflow.PageDelay) && domainflow.ParseTriggerConfig(t.TriggerConfig).Seconds <= 0 {
				add(false, "auto_timer_missing_seconds", "页面 \""+p.Path+"\" 的定时触发规则未设置有效等待秒数", map[string]string{"path": p.Path})
			}
		}
	}
	if sc.EntryPageID != "" {
		for _, p := range pages {
			if p.ID != sc.EntryPageID && !toPagePaths[domainflow.CanonicalPagePath(p.Path)] {
				add(false, "orphan", "页面 \""+p.Path+"\" 可能无法从入口页到达", map[string]string{"path": p.Path})
			}
		}
		if _, exists := pageByID[sc.EntryPageID]; !exists {
			add(true, "entry_missing", "入口页面已被删除，请重新设置入口", nil)
		} else if len(pages) > 1 && len(transByPage[sc.EntryPageID]) == 0 {
			cnt := fmt.Sprintf("%d", len(pages)-1)
			add(true, "entry_dead_end", "入口页面没有任何跳转规则，其余 "+cnt+" 个页面无法到达", map[string]string{"count": cnt})
		}
	}
	if len(pages) > 1 && !hasExit && !slices.ContainsFunc(pages, func(p store.ScenarioPage) bool { return len(transByPage[p.ID]) == 0 }) {
		add(false, "no_exit", "所有页面都有后续跳转且缺少 landing/end_flow，场景可能形成闭环、没有终点", nil)
	}
	if sc.CompletionPath != "" && !pagePaths[domainflow.CanonicalPagePath(sc.CompletionPath)] {
		add(true, "completion_path_missing", "完成路径 /"+sc.CompletionPath+" 在场景中不存在", map[string]string{"path": sc.CompletionPath})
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
