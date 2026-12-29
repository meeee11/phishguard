package mcp

import (
	"cmp"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"unicode"

	domainmcp "phishguard/internal/domain/mcp"
)

const (
	metaSearchToolName = "mcp_search_tools"
	metaInvokeToolName = "mcp_invoke_tool"
)

func isCompactMode(r *http.Request) bool {
	if r == nil || r.URL == nil {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(r.URL.Query().Get("mode")), "compact")
}

type compactPinnedTool struct {
	name           string
	requiredGroups []string
	requiresWrite  bool
}

var compactPinnedTools = []compactPinnedTool{
	{name: "drill_overview", requiredGroups: []string{"dashboard"}},
	{name: "campaign_summary", requiredGroups: []string{"campaigns"}},
	{name: "campaign_debrief", requiredGroups: []string{"campaigns"}},
	{name: "audience_prepare_roster", requiredGroups: []string{"rosters", "persons"}, requiresWrite: true},
}

func (s *Server) compactToolsList(settings Settings, tok domainmcp.Token) []toolInfo {
	out := make([]toolInfo, 0, 2+len(compactPinnedTools))
	out = append(out, toolInfo{
		Name: metaSearchToolName,
		Description: "Discover available PHISHGUARD MCP tools by English/Chinese keyword(s) or group (ranked by relevance; auto-includes full inputSchema when <=5 matches). " +
			"Use this in compact mode before calling mcp_invoke_tool.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"query":          map[string]any{"type": "string", "description": "English or Chinese keyword(s) matched with synonym expansion against tool name, group, and description (space-separated AND terms; omit to browse by group)."},
				"group":          map[string]any{"type": "string", "description": "Optional tool group filter (e.g. campaigns, sites, scenarios, templates, smtp, rosters, settings)."},
				"read_only":      map[string]any{"type": "boolean", "description": "If true, return only read-only tools."},
				"include_schema": map[string]any{"type": "boolean", "description": "Include full JSON inputSchema for each match (omit for smart default: true when <=5 matches, false when >5 matches)."},
				"limit":          map[string]any{"type": "integer", "description": "Max matches to return (default 15, max 40)."},
			},
		},
		Annotations: map[string]any{"readOnlyHint": true, "destructiveHint": false, "idempotentHint": true},
	})
	invokeDesc := "Invoke any enabled PHISHGUARD tool discovered via mcp_search_tools. Enforces the same read-only, AllowSending, confirm=true, and command_id idempotency gates as direct calls."
	if tok.ReadOnly {
		invokeDesc += " (Read-only token: only read-only tools are allowed.)"
	}
	out = append(out, toolInfo{
		Name:        metaInvokeToolName,
		Description: invokeDesc,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"tool":       map[string]any{"type": "string", "description": "Exact tool name returned by mcp_search_tools."},
				"arguments":  map[string]any{"type": "object", "description": "JSON object of arguments for the target tool (pass confirm=true or command_id inside arguments when needed)."},
				"confirm":    map[string]any{"type": "boolean", "description": "Convenience alias forwarded into arguments.confirm for destructive tools."},
				"command_id": map[string]any{"type": "string", "description": "Convenience alias forwarded into arguments.command_id for idempotent mutating calls."},
			},
			"required": []string{"tool"},
		},
		Annotations: map[string]any{"readOnlyHint": tok.ReadOnly, "destructiveHint": !tok.ReadOnly},
	})
	// Expose high-signal composite entry points directly in compact mode when their required groups (and write scope) are enabled.
	for _, spec := range compactPinnedTools {
		if spec.requiresWrite && tok.ReadOnly {
			continue
		}
		t, ok := s.byName[spec.name]
		if !ok {
			continue
		}
		allowed := true
		for _, g := range spec.requiredGroups {
			if !settings.GroupAllowed(g) {
				allowed = false
				break
			}
		}
		if !allowed {
			continue
		}
		out = append(out, toolInfo{
			Name: t.Name, Description: t.Description, InputSchema: t.inputSchema(),
			Annotations: t.cachedAnn,
		})
	}
	return out
}

var searchStopWords = map[string]bool{
	"a": true, "an": true, "the": true, "to": true, "for": true, "of": true, "in": true, "on": true, "with": true, "and": true,
	"how": true, "find": true, "show": true,
	"的": true, "了": true, "查看": true, "查询": true, "获取": true, "帮我": true, "怎么": true, "如何": true,
}

// searchSynonyms maps normalized EN/ZH terms to additional search stems matched with OR semantics within a clause.
var searchSynonyms = map[string][]string{
	// Campaigns / drills
	"campaign": {"drill"}, "drill": {"campaign"}, "演练": {"campaign", "drill"}, "活动": {"campaign"}, "任务": {"campaign", "job"},
	// Reports / debrief / analytics
	"report": {"debrief", "summary", "stats", "funnel"}, "debrief": {"report", "summary", "submission"},
	"报告": {"report", "debrief"}, "复盘": {"debrief", "report", "summary"}, "总结": {"summary", "debrief", "report"},
	"统计": {"stats", "funnel", "war_room", "report"}, "漏斗": {"funnel", "summary"}, "战情": {"war_room"}, "大屏": {"war_room", "dashboard"},
	"对比": {"compare"},
	// Audience / rosters / persons / org
	"audience": {"roster", "person", "target"}, "roster": {"audience", "version"}, "名单": {"roster", "audience"}, "受众": {"roster", "audience", "target"},
	"person": {"people", "member", "target"}, "people": {"person", "roster"}, "人员": {"person", "people", "member"}, "员工": {"person", "people", "target"},
	"target": {"recipient", "member"}, "目标": {"target", "roster"}, "收件人": {"target", "recipient"},
	"org": {"org_unit", "department", "membership"}, "department": {"org_unit"}, "部门": {"org_unit", "org"}, "组织": {"org_unit", "org"},
	// Sites / tunnels / callbacks / certs
	"site": {"landing", "vhost", "route"}, "landing": {"site", "scenario"}, "站点": {"site", "landing"}, "落地页": {"site", "scenario", "page"},
	"tunnel": {"cloudflare"}, "隧道": {"tunnel"}, "证书": {"certificate"}, "cert": {"certificate"},
	"callback": {"cors", "csrf", "redirect", "oauth", "beacon", "run"}, "回调": {"callback", "beacon", "run"},
	"port": {"check_port", "bind"}, "端口": {"port", "check_port"},
	// Scenarios / flows
	"scenario": {"flow", "page", "transition", "blueprint"}, "flow": {"scenario", "funnel", "branch", "journey"},
	"场景": {"scenario", "flow"}, "页面": {"page", "scenario"}, "流转": {"transition", "flow"}, "蓝图": {"blueprint"},
	"沙箱": {"sandbox"}, "演习": {"campaign", "drill"},
	// Templates / kits / attachments
	"template": {"kit", "email"}, "kit": {"template", "scenario"}, "模板": {"template", "kit"}, "套件": {"kit"},
	"spam": {"deliverability", "spam_check"}, "垃圾邮件": {"spam", "spam_check"},
	"attachment": {"file", "upload"}, "附件": {"attachment", "file"},
	// SMTP / delivery / bounces
	"smtp": {"sender", "mail", "email", "pool"}, "sender": {"smtp", "pool"}, "发信": {"smtp", "send", "test_send"}, "邮件": {"email", "template", "smtp"},
	"邮箱": {"smtp", "email", "person"}, "发件": {"smtp", "sender"},
	"dns": {"mx", "spf", "dmarc", "dkim"}, "退信": {"bounce"}, "bounce": {"bounces"},
	"黑名单": {"blocked", "ban"}, "拦截": {"drop", "guard", "ban", "filter"}, "过滤器": {"ua_filter", "filter"},
	// Credentials / submissions
	"credential": {"submission", "form"}, "password": {"submission", "form"}, "form": {"submission", "page"},
	"凭据": {"submission", "form"}, "密码": {"submission", "form"}, "表单": {"submission", "form"},
	// GeoIP / intranet zones / settings / webhooks / audit
	"geoip": {"cidr", "zone", "ip", "location"}, "cidr": {"geoip", "zone"}, "zone": {"geoip", "cidr"},
	"内网": {"geoip", "zone", "connectivity", "private"}, "网段": {"geoip", "zone", "cidr"}, "归属地": {"geoip", "zone"},
	"webhook": {"feishu", "wecom", "dingtalk", "notification"}, "告警": {"webhook", "notification"}, "通知": {"notification", "webhook"},
	"飞书": {"webhook"}, "企微": {"webhook"}, "钉钉": {"webhook"},
	"audit": {"log"}, "审计": {"audit"}, "日志": {"log", "audit"},
	"设置": {"settings"}, "保留": {"retention"}, "清理": {"retention", "clear", "delete"},
	// Beacon / exetools / LLM
	"beacon": {"listener", "victim", "payload", "run", "host", "evidence"}, "回连": {"beacon", "victim", "listener", "run", "host"}, "反连": {"beacon", "listener", "run", "host"},
	"载荷": {"beacon", "exetools", "payload", "builder"}, "构建": {"builder", "build", "recipe", "exetools"},
	"木马": {"beacon", "exetools"}, "编译": {"exetools", "mingw", "builder", "header"},
	"header": {"headers", "runtime", "builder"}, "头文件": {"header", "headers", "builder"},
	"keyring": {"key", "rotate", "builder"}, "密钥环": {"keyring", "key", "rotate"}, "密钥": {"keyring", "key", "rotate"}, "轮换": {"rotate", "keyring"},
	"llm": {"ai", "model", "generate"}, "ai": {"llm", "generate"}, "模型": {"llm", "model"},
	// Common actions
	"create": {"add", "import", "generate", "prepare", "instantiate"}, "新建": {"create", "add", "prepare"}, "创建": {"create", "add", "prepare"},
	"update": {"set", "edit"}, "修改": {"update", "set"}, "更新": {"update", "set"}, "配置": {"settings", "set", "update"},
	"delete": {"remove", "clear", "revoke"}, "删除": {"delete", "remove"}, "撤销": {"revoke"},
	"start": {"launch", "send", "resume"}, "启动": {"start"}, "发送": {"send", "start", "test_send", "resend"},
	"pause": {"stop"}, "暂停": {"pause"}, "停止": {"stop", "cancel"},
	"validate": {"precheck", "check", "probe", "simulate", "test"}, "检查": {"precheck", "validate", "check", "probe"}, "校验": {"validate", "precheck"},
	"测试": {"test", "probe", "simulate", "sandbox"}, "预检": {"precheck"}, "模拟": {"simulate", "sandbox"},
	"导入": {"import", "prepare"}, "导出": {"export", "report"},
	"归档": {"archive"}, "恢复": {"restore"}, "克隆": {"clone", "duplicate"}, "复制": {"clone", "duplicate"},
	"预览": {"preview", "sandbox"}, "发布": {"publish"},
}

var cjkSynonymKeys = func() []string {
	var keys []string
	for k := range searchSynonyms {
		if containsCJK(k) {
			keys = append(keys, k)
		}
	}
	// Longer CJK keys match first so e.g. "垃圾邮件" wins over "邮件".
	slices.SortFunc(keys, func(a, b string) int {
		if c := cmp.Compare(len(b), len(a)); c != 0 {
			return c
		}
		return cmp.Compare(a, b)
	})
	return keys
}()

func containsCJK(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Han, r) {
			return true
		}
	}
	return false
}

func lightStem(w string) string {
	if len(w) <= 3 || containsCJK(w) {
		return w
	}
	if strings.HasSuffix(w, "ies") && len(w) > 4 {
		return w[:len(w)-3] + "y"
	}
	if strings.HasSuffix(w, "es") && len(w) > 4 && (strings.HasSuffix(w, "ses") || strings.HasSuffix(w, "xes") || strings.HasSuffix(w, "ches") || strings.HasSuffix(w, "shes")) {
		return w[:len(w)-2]
	}
	if strings.HasSuffix(w, "s") && !strings.HasSuffix(w, "ss") && !strings.HasSuffix(w, "us") {
		return w[:len(w)-1]
	}
	return w
}

func expandTermVariants(term string) []string {
	seen := map[string]bool{term: true}
	out := []string{term}
	add := func(v string) {
		if v != "" && !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	stem := lightStem(term)
	add(stem)
	for _, s := range searchSynonyms[term] {
		add(s)
	}
	if stem != term {
		for _, s := range searchSynonyms[stem] {
			add(s)
		}
	}
	return out
}

func buildSearchClauses(query string) [][]string {
	rawTokens := strings.FieldsFunc(strings.ToLower(strings.TrimSpace(query)), func(r rune) bool {
		return unicode.IsSpace(r) || r == '_' || r == '-' || r == '/' || r == ',' || r == '，' || r == '、' || r == '.' || r == ':' || r == ';' || r == '(' || r == ')'
	})
	if len(rawTokens) == 0 {
		return nil
	}
	// Expand compound CJK tokens into known domain sub-terms while keeping non-CJK tokens intact.
	var terms []string
	for _, tok := range rawTokens {
		if tok == "" {
			continue
		}
		if containsCJK(tok) {
			if _, direct := searchSynonyms[tok]; direct {
				terms = append(terms, tok)
				continue
			}
			rem := tok
			matchedAny := false
			for _, k := range cjkSynonymKeys {
				if strings.Contains(rem, k) {
					terms = append(terms, k)
					rem = strings.ReplaceAll(rem, k, " ")
					matchedAny = true
				}
			}
			if !matchedAny {
				terms = append(terms, tok)
			}
			continue
		}
		terms = append(terms, tok)
	}
	// Filter stop-words only if meaningful terms remain.
	filtered := make([]string, 0, len(terms))
	for _, t := range terms {
		if !searchStopWords[t] {
			filtered = append(filtered, t)
		}
	}
	if len(filtered) > 0 {
		terms = filtered
	}
	clauses := make([][]string, 0, len(terms))
	for _, t := range terms {
		clauses = append(clauses, expandTermVariants(t))
	}
	return clauses
}

func scoreToolForQuery(t Tool, clauses [][]string, joinedQuery string) (int, bool) {
	if len(clauses) == 0 {
		return 1, true
	}
	nameLower := strings.ToLower(t.Name)
	nameParts := strings.Split(nameLower, "_")
	groupLower := strings.ToLower(t.Group)
	descLower := strings.ToLower(t.Description)

	totalScore := 0
	for _, variants := range clauses {
		best := 0
		for _, v := range variants {
			if nameLower == v {
				best = max(best, 100)
			} else if slices.Contains(nameParts, v) {
				best = max(best, 40)
			} else if strings.Contains(nameLower, v) {
				best = max(best, 25)
			}
			if groupLower == v || strings.Contains(groupLower, v) {
				best = max(best, 18)
			}
			if strings.Contains(descLower, v) {
				best = max(best, 10)
			}
		}
		if best == 0 {
			return 0, false
		}
		totalScore += best
	}
	if joinedQuery != "" && strings.Contains(nameLower, joinedQuery) {
		totalScore += 50
	}
	return totalScore, true
}

func (s *Server) handleMetaSearchTools(reqID json.RawMessage, rawArgs json.RawMessage, settings Settings, tok domainmcp.Token) rpcResponse {
	var p struct {
		Query         string `json:"query"`
		Group         string `json:"group"`
		ReadOnly      bool   `json:"read_only"`
		IncludeSchema *bool  `json:"include_schema"`
		Limit         int    `json:"limit"`
	}
	if len(rawArgs) > 0 && strings.TrimSpace(string(rawArgs)) != "null" {
		if err := json.Unmarshal(rawArgs, &p); err != nil {
			return rpcErr(reqID, errInvalidParams, "arguments is not a valid JSON object")
		}
	}
	limit := p.Limit
	if limit <= 0 {
		limit = 15
	} else if limit > 40 {
		limit = 40
	}
	clauses := buildSearchClauses(p.Query)
	joinedQuery := strings.Join(strings.Fields(strings.ToLower(strings.TrimSpace(p.Query))), "_")
	grpFilter := strings.TrimSpace(p.Group)

	type scoredTool struct {
		tool  Tool
		score int
	}
	var (
		scored         []scoredTool
		groupCounts    = map[string]int{}
		hiddenMutating = 0
	)
	for _, t := range s.tools {
		if !settings.GroupAllowed(t.Group) {
			continue
		}
		if tok.ReadOnly && t.mutates() {
			if (grpFilter == "" || t.Group == grpFilter) && !p.ReadOnly {
				if _, ok := scoreToolForQuery(t, clauses, joinedQuery); ok {
					hiddenMutating++
				}
			}
			continue
		}
		groupCounts[t.Group]++
		if grpFilter != "" && t.Group != grpFilter {
			continue
		}
		if p.ReadOnly && !t.readOnly {
			continue
		}
		if sc, ok := scoreToolForQuery(t, clauses, joinedQuery); ok {
			scored = append(scored, scoredTool{tool: t, score: sc})
		}
	}
	slices.SortFunc(scored, func(a, b scoredTool) int {
		if c := cmp.Compare(b.score, a.score); c != 0 {
			return c
		}
		return cmp.Compare(a.tool.Name, b.tool.Name)
	})

	total := len(scored)
	includeSchema := total <= 5
	if p.IncludeSchema != nil {
		includeSchema = *p.IncludeSchema
	}

	type matchItem struct {
		Name            string         `json:"name"`
		Group           string         `json:"group"`
		Description     string         `json:"description"`
		ReadOnly        bool           `json:"read_only"`
		RequiresConfirm bool           `json:"requires_confirm,omitempty"`
		InputSchema     map[string]any `json:"inputSchema,omitempty"`
	}
	take := min(limit, total)
	matches := make([]matchItem, 0, take)
	for _, st := range scored[:take] {
		t := st.tool
		item := matchItem{
			Name: t.Name, Group: t.Group, Description: t.Description,
			ReadOnly: t.readOnly, RequiresConfirm: t.RequiresConfirm,
		}
		if includeSchema {
			item.InputSchema = t.inputSchema()
		}
		matches = append(matches, item)
	}
	availGroups := make([]string, 0, len(groupCounts))
	for g := range groupCounts {
		availGroups = append(availGroups, g)
	}
	slices.Sort(availGroups)
	out := map[string]any{
		"total_matches":    total,
		"returned":         len(matches),
		"available_groups": availGroups,
		"tools":            matches,
	}
	var hints []string
	if !includeSchema && total > 0 {
		out["schemas_omitted"] = true
		hints = append(hints, "Schemas omitted for compact browsing (>5 matches). Narrow query (<=5 matches) or pass include_schema=true to fetch full inputSchema.")
	}
	if hiddenMutating > 0 {
		out["hidden_mutating"] = hiddenMutating
		hints = append(hints, fmt.Sprintf("This token is read-only; %d matching mutating tool(s) are hidden.", hiddenMutating))
	}
	if len(hints) > 0 {
		out["hint"] = strings.Join(hints, " ")
	}
	b, _ := json.Marshal(out)
	return rpcResponse{JSONRPC: jsonrpcVersion, ID: reqID, Result: callText(string(b), false, out)}
}

func (s *Server) handleMetaInvokeTool(r *http.Request, reqID json.RawMessage, rawArgs json.RawMessage, settings Settings, tok domainmcp.Token) rpcResponse {
	var p struct {
		Tool      string          `json:"tool"`
		Arguments json.RawMessage `json:"arguments"`
		Confirm   *bool           `json:"confirm"`
		CommandID string          `json:"command_id"`
	}
	if err := json.Unmarshal(rawArgs, &p); err != nil || strings.TrimSpace(p.Tool) == "" {
		return rpcErr(reqID, errInvalidParams, "mcp_invoke_tool requires a non-empty 'tool' name")
	}
	target := strings.TrimSpace(p.Tool)
	if target == metaSearchToolName || target == metaInvokeToolName {
		return rpcErr(reqID, errInvalidParams, "meta tools cannot be invoked recursively")
	}
	// Forward top-level convenience confirm / command_id into arguments if not already present.
	argMap := map[string]any{}
	if len(p.Arguments) > 0 && strings.TrimSpace(string(p.Arguments)) != "null" {
		if err := json.Unmarshal(p.Arguments, &argMap); err != nil {
			return rpcErr(reqID, errInvalidParams, "arguments must be a JSON object")
		}
	}
	if p.Confirm != nil {
		if _, exists := argMap["confirm"]; !exists {
			argMap["confirm"] = *p.Confirm
		}
	}
	if strings.TrimSpace(p.CommandID) != "" {
		if _, exists := argMap["command_id"]; !exists {
			argMap["command_id"] = strings.TrimSpace(p.CommandID)
		}
	}
	forwarded, _ := json.Marshal(argMap)
	return s.callNamedTool(r, reqID, target, forwarded, settings, tok)
}
