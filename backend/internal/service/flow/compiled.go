// Package flow implements the multi-page phishing scenario engine.
package flow

import (
	"cmp"
	"encoding/json"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	domainflow "fishtool/internal/domain/flow"
	"fishtool/internal/logutil"
	"fishtool/internal/redact"
	"fishtool/internal/secret"
	"fishtool/internal/store"
)

const regexPatternLimit, flowScriptCacheCap, anonRenderCacheCap = 1000, 1024, 512

const (
	nsRaw, nsInput, nsTarget, nsCampaign, nsFlow, nsEnv, nsVar, nsCheck varNamespace = 0, 1, 2, 3, 4, 5, 6, 7
	depInput, depTarget, depCampaign, depFlow, depEnv, depVar, depCheck varDepMask   = 1 << 0, 1 << 1, 1 << 2, 1 << 3, 1 << 4, 1 << 5, 1 << 6
	depAll                                                                           = depInput | depTarget | depCampaign | depFlow | depEnv | depVar | depCheck
)

type (
	varNamespace uint8
	varDepMask   uint8
	ruleFunc     func(*varLookup) bool
)

var (
	regexCache      sync.Map
	regexCacheCount atomic.Int64
	invalidRegexVal = new(regexp.Regexp)
	invalidExpr     = &compiledExpr{}
	dateFormats     = [3]string{time.RFC3339Nano, time.RFC3339, "2006-01-02T15:04:05"}
	varPrefixes     = [...]string{"$input.", "$target.", "$campaign.", "$flow.", "$env.", "$var.", "$check."}
	alwaysTrueRule  = func(*varLookup) bool { return true }
	alwaysFalseRule = func(*varLookup) bool { return false }
	stringOps       = map[string]func(string, string) bool{
		"eq": func(a, b string) bool { return a == b }, "neq": func(a, b string) bool { return a != b },
		"contains": strings.Contains, "not_contains": func(a, b string) bool { return !strings.Contains(a, b) },
		"starts_with": strings.HasPrefix, "ends_with": strings.HasSuffix,
	}
	cmpPreds = map[string]func(int) bool{
		"length_eq": func(c int) bool { return c == 0 },
		"length_gt": func(c int) bool { return c > 0 }, "gt": func(c int) bool { return c > 0 }, "date_after": func(c int) bool { return c > 0 },
		"length_gte": func(c int) bool { return c >= 0 }, "gte": func(c int) bool { return c >= 0 },
		"length_lt": func(c int) bool { return c < 0 }, "lt": func(c int) bool { return c < 0 }, "date_before": func(c int) bool { return c < 0 },
		"length_lte": func(c int) bool { return c <= 0 }, "lte": func(c int) bool { return c <= 0 },
	}
)

func TokenHash(publicToken string) string { return secret.SHA256Hex(publicToken) }

func compileRegex(pattern string) *regexp.Regexp {
	if pattern == "" || len(pattern) > regexPatternLimit {
		return nil
	}
	if v, ok := regexCache.Load(pattern); ok {
		if re := v.(*regexp.Regexp); re != invalidRegexVal {
			return re
		}
		return nil
	}
	re, err := regexp.Compile(pattern)
	val := re
	if err != nil {
		val = invalidRegexVal
	}
	if regexCacheCount.Load() >= 512 {
		regexCache.Range(func(k, _ any) bool { regexCache.Delete(k); return true })
		regexCacheCount.Store(0)
	}
	if _, loaded := regexCache.LoadOrStore(pattern, val); !loaded {
		regexCacheCount.Add(1)
	}
	return re
}

type expressionRule struct {
	Field  string           `json:"field,omitempty"`
	Op     string           `json:"op,omitempty"`
	Value  any              `json:"value,omitempty"`
	FieldB string           `json:"field_b,omitempty"`
	Min    any              `json:"min,omitempty"`
	Max    any              `json:"max,omitempty"`
	Start  string           `json:"start,omitempty"`
	End    string           `json:"end,omitempty"`
	Logic  string           `json:"logic,omitempty"`
	Rules  []expressionRule `json:"rules,omitempty"`
}

func compileExpressionJSON(raw string) *compiledExpr {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "{}" || trimmed == "[]" {
		return &compiledExpr{alwaysTrue: true}
	}
	if strings.HasPrefix(trimmed, "[") {
		return invalidExpr
	}
	var root expressionRule
	if err := json.Unmarshal([]byte(trimmed), &root); err != nil {
		return invalidExpr
	}
	return compileExpression(root)
}

func toString(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case bool:
		return strconv.FormatBool(x)
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case json.Number:
		return x.String()
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	}
	return ""
}

func toInt(v any) (int, bool) {
	switch x := v.(type) {
	case int:
		return x, true
	case int64:
		return int(x), true
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return 0, false
		}
		if i := int(x); float64(i) == x {
			return i, true
		}
		return 0, false
	}
	raw := strings.TrimSpace(toString(v))
	if raw == "" {
		return 0, false
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return 0, false
	}
	return int(n), true
}

func parseFloatStrict(s string) (float64, bool) {
	if s = strings.TrimSpace(s); s == "" {
		return 0, false
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	return v, true
}

func parseFloatAny(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return 0, false
		}
		return x, true
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	}
	return parseFloatStrict(toString(v))
}

func toStringSlice(v any) ([]string, bool) {
	switch arr := v.(type) {
	case []any:
		out := make([]string, len(arr))
		for i, item := range arr {
			out[i] = toString(item)
		}
		return out, true
	case []string:
		return arr, true
	}
	return nil, false
}

func parseDateFast(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	if len(s) == 10 && s[4] == '-' && s[7] == '-' {
		y, okY := parseASCIIUint(s[0:4])
		m, okM := parseASCIIUint(s[5:7])
		d, okD := parseASCIIUint(s[8:10])
		if okY && okM && okD && m >= 1 && m <= 12 && d >= 1 && d <= 31 {
			if t := time.Date(y, time.Month(m), d, 0, 0, 0, 0, time.UTC); t.Year() == y && int(t.Month()) == m && t.Day() == d {
				return t, true
			}
		}
		return time.Time{}, false
	}
	for _, f := range dateFormats {
		if t, err := time.Parse(f, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

func parseASCIIUint(s string) (int, bool) {
	v := 0
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
		v = v*10 + int(s[i]-'0')
	}
	return v, len(s) > 0
}

type fieldRef struct {
	ns        varNamespace
	key, full string
}

func compileFieldRef(field string) (fieldRef, varDepMask) {
	for i, pfx := range varPrefixes {
		if strings.HasPrefix(field, pfx) {
			return fieldRef{varNamespace(i + 1), field[len(pfx):], field}, varDepMask(1 << i)
		}
	}
	return fieldRef{nsRaw, field, field}, depInput | depVar
}

type varLookup struct {
	maps          [8]map[string]string
	currentPageID string
	flat          map[string]string
}

func (vl *varLookup) get(ref fieldRef) string {
	if vl.flat != nil {
		return vl.flat[ref.full]
	}
	if ref.ns == nsRaw {
		if v, ok := vl.maps[nsInput][ref.key]; ok {
			return v
		}
		if v, ok := vl.maps[nsVar][ref.key]; ok {
			return v
		}
		return ""
	}
	if v, ok := vl.maps[ref.ns][ref.key]; ok {
		return v
	}
	if ref.ns == nsFlow && ref.key == "current_page" {
		return vl.currentPageID
	}
	return ""
}

type compiledExpr struct {
	alwaysTrue bool
	fn         ruleFunc
	deps       varDepMask
}

func (ce *compiledExpr) eval(vl *varLookup) bool { return ce == nil || ce.alwaysTrue || ce.fn(vl) }

func compileExpression(root expressionRule) *compiledExpr {
	if len(root.Rules) == 0 {
		if root.Field != "" || root.Op != "" {
			fn, deps := compileRule(root)
			return &compiledExpr{fn: fn, deps: deps}
		}
		if logic := strings.ToLower(strings.TrimSpace(root.Logic)); logic != "" {
			if logic == "and" || logic == "or" {
				return &compiledExpr{alwaysTrue: true}
			}
			return &compiledExpr{fn: alwaysFalseRule}
		}
		return &compiledExpr{alwaysTrue: true}
	}
	fn, deps := compileGroup(root.Logic, root.Rules)
	return &compiledExpr{fn: fn, deps: deps}
}

func compileGroup(logic string, rules []expressionRule) (ruleFunc, varDepMask) {
	normLogic := strings.ToLower(strings.TrimSpace(logic))
	if len(rules) == 0 {
		if normLogic == "" || normLogic == "and" || normLogic == "or" {
			return alwaysTrueRule, 0
		}
		return alwaysFalseRule, 0
	}
	fns := make([]ruleFunc, len(rules))
	var deps varDepMask
	for i, r := range rules {
		var d varDepMask
		fns[i], d = compileRule(r)
		deps |= d
	}
	var shortOn, retOn bool
	switch normLogic {
	case "and", "":
	case "or":
		shortOn, retOn = true, true
	case "not":
		shortOn = true
	default:
		return alwaysFalseRule, deps
	}
	return func(vl *varLookup) bool {
		for _, fn := range fns {
			if fn(vl) == shortOn {
				return retOn
			}
		}
		return !retOn
	}, deps
}

func compileRule(r expressionRule) (ruleFunc, varDepMask) {
	if r.Logic != "" || len(r.Rules) > 0 {
		return compileGroup(r.Logic, r.Rules)
	}
	field, deps := compileFieldRef(r.Field)
	if fn, ok := stringOps[r.Op]; ok {
		s := toString(r.Value)
		return func(vl *varLookup) bool { return fn(vl.get(field), s) }, deps
	}
	switch r.Op {
	case "is_empty", "is_not_empty":
		want := r.Op == "is_empty"
		return func(vl *varLookup) bool { return (strings.TrimSpace(vl.get(field)) == "") == want }, deps
	case "length_eq", "length_gt", "length_gte", "length_lt", "length_lte":
		want, ok := toInt(r.Value)
		if !ok {
			return alwaysFalseRule, deps
		}
		pred := cmpPreds[r.Op]
		return func(vl *varLookup) bool {
			val := vl.get(field)
			if n, ok := redact.ParsePlaceholderLen(val); ok {
				return pred(cmp.Compare(n, want))
			}
			return pred(cmp.Compare(utf8.RuneCountInString(val), want))
		}, deps
	case "gt", "gte", "lt", "lte":
		if rv, ok := parseFloatAny(r.Value); ok {
			pred := cmpPreds[r.Op]
			return func(vl *varLookup) bool {
				lv, lok := parseFloatStrict(vl.get(field))
				return lok && pred(cmp.Compare(lv, rv))
			}, deps
		}
	case "between":
		lo, okLo := parseFloatAny(r.Min)
		hi, okHi := parseFloatAny(r.Max)
		if okLo && okHi {
			return func(vl *varLookup) bool {
				v, ok := parseFloatStrict(vl.get(field))
				return ok && v >= lo && v <= hi
			}, deps
		}
	case "in", "not_in":
		list, ok := toStringSlice(r.Value)
		if !ok {
			return alwaysFalseRule, deps
		}
		want := r.Op == "in"
		if len(list) > 6 {
			set := make(map[string]struct{}, len(list))
			for _, item := range list {
				set[item] = struct{}{}
			}
			return func(vl *varLookup) bool { _, hit := set[vl.get(field)]; return hit == want }, deps
		}
		return func(vl *varLookup) bool { return slices.Contains(list, vl.get(field)) == want }, deps
	case "regex":
		pat := toString(r.Value)
		if pat == "" {
			return alwaysTrueRule, deps
		}
		if re := compileRegex(pat); re != nil {
			return func(vl *varLookup) bool { return re.MatchString(vl.get(field)) }, deps
		}
	case "cross_eq", "cross_neq":
		fieldB, dB := compileFieldRef(r.FieldB)
		want := r.Op == "cross_eq"
		return func(vl *varLookup) bool { return (vl.get(field) == vl.get(fieldB)) == want }, deps | dB
	case "date_before", "date_after":
		raw, pred := toString(r.Value), cmpPreds[r.Op]
		dt, dok := parseDateFast(raw)
		return func(vl *varLookup) bool {
			val := vl.get(field)
			if ta, okA := parseDateFast(val); okA && dok {
				return pred(ta.Compare(dt))
			}
			logutil.Warnf("flow: 日期比较解析失败, 条件判 false: a=%q b=%q(%v)", val, raw, dok)
			return false
		}, deps
	case "date_between":
		ds, okS := parseDateFast(r.Start)
		de, okE := parseDateFast(r.End)
		return func(vl *varLookup) bool {
			val := vl.get(field)
			if ta, okA := parseDateFast(val); okA && okS && okE {
				return !ta.Before(ds) && !ta.After(de)
			}
			logutil.Warnf("flow: 日期比较解析失败, 条件判 false: a=%q start=%q(%v) end=%q(%v)", val, r.Start, okS, r.End, okE)
			return false
		}, deps
	}
	return alwaysFalseRule, deps
}

type compiledPipelineStep struct {
	step domainflow.PipelineStep
	when *compiledExpr
}

type parsedActionConfig struct {
	domainflow.ActionConfig
	err           error
	canonicalPath string
	steps         []compiledPipelineStep
	pipelineDeps  varDepMask
}

func (a *parsedActionConfig) asStep(actionType string) domainflow.PipelineStep {
	return domainflow.PipelineStep{
		Type: actionType, TargetPageID: a.TargetPageID, Path: a.Path, URL: a.URL,
		Message: a.Message, FeedbackMode: a.FeedbackMode, ErrorSelector: a.ErrorSelector,
		ClearFields: a.ClearFields, FocusField: a.FocusField, DelayMs: a.DelayMs,
		CustomEvent: a.CustomEvent, LockPage: a.LockPage,
	}
}

func decodeActionConfig(raw string) parsedActionConfig {
	if raw == "" || raw == "{}" {
		return parsedActionConfig{}
	}
	var cfg domainflow.ActionConfig
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		return parsedActionConfig{err: err}
	}
	cfg.TargetPageID, cfg.ErrorSelector = strings.TrimSpace(cfg.TargetPageID), strings.TrimSpace(cfg.ErrorSelector)
	cfg.FocusField, cfg.CustomEvent = strings.TrimSpace(cfg.FocusField), strings.TrimSpace(cfg.CustomEvent)
	cfg.FeedbackMode = domainflow.FeedbackMode(strings.TrimSpace(string(cfg.FeedbackMode)))
	out := parsedActionConfig{ActionConfig: cfg, canonicalPath: canonicalClickPath(cfg.Path)}
	if len(cfg.Steps) == 0 {
		return out
	}
	out.steps = make([]compiledPipelineStep, len(cfg.Steps))
	addRefDep := func(expr string) {
		if s := strings.TrimSpace(expr); strings.HasPrefix(s, "$") {
			_, d := compileFieldRef(s)
			out.pipelineDeps |= d
		}
	}
	for i, st := range cfg.Steps {
		cs := compiledPipelineStep{step: st}
		if len(st.When) > 0 && string(st.When) != "null" && string(st.When) != "{}" {
			if cs.when = compileExpressionJSON(string(st.When)); cs.when != invalidExpr {
				out.pipelineDeps |= cs.when.deps
			}
		}
		addRefDep(st.Value)
		for _, ref := range st.FieldMap {
			addRefDep(ref)
		}
		out.steps[i] = cs
	}
	return out
}

type compiledTransition struct {
	raw     store.ScenarioTransition
	trigger domainflow.TriggerConfig
	cond    *compiledExpr
	action  parsedActionConfig
}

type compiledTransitionBundle struct {
	compiled                      []compiledTransition
	hasPageLoad                   bool
	pageLoadDeps                  varDepMask
	hasButtonClick, buttonAnyPath bool
	buttonPaths, buttonActions    map[string]struct{}
	hasAutoTimer, autoTimerSilent bool
	autoTimerSeconds              int
}

func addToSet(m *map[string]struct{}, k string) {
	if *m == nil {
		*m = make(map[string]struct{}, 4)
	}
	(*m)[k] = struct{}{}
}

func buildCompiledTransitionBundle(items []store.ScenarioTransition) *compiledTransitionBundle {
	b := &compiledTransitionBundle{compiled: make([]compiledTransition, len(items))}
	for i, tr := range items {
		ct := compiledTransition{tr, domainflow.ParseTriggerConfig(tr.TriggerConfig), compileExpressionJSON(tr.ConditionsJSON), decodeActionConfig(tr.ActionConfig)}
		b.compiled[i] = ct
		switch tr.TriggerType {
		case string(domainflow.TriggerPageLoad):
			b.hasPageLoad = true
			if ct.cond != invalidExpr {
				b.pageLoadDeps |= ct.cond.deps
			}
			b.pageLoadDeps |= ct.action.pipelineDeps
		case string(domainflow.TriggerButtonClick):
			b.hasButtonClick = true
			if ct.trigger.Action != "" {
				addToSet(&b.buttonActions, ct.trigger.Action)
			} else if ct.action.err != nil || ct.action.canonicalPath == "" {
				b.buttonAnyPath = true
			} else {
				addToSet(&b.buttonPaths, ct.action.canonicalPath)
			}
		case string(domainflow.TriggerAutoTimer):
			b.hasAutoTimer = true
			if b.autoTimerSeconds == 0 && ct.trigger.Seconds > 0 {
				b.autoTimerSeconds, b.autoTimerSilent = ct.trigger.Seconds, ct.trigger.Silent
			}
		}
	}
	return b
}

type anonRenderKey struct {
	scenarioID, pageID                                 string
	behaviorMask                                       uint16
	flowPrefix, eventPrefix, mountPrefix, assetsPrefix string
	cookieSession                                      bool
	tokenParam                                         string
}

type anonRenderSrc struct {
	layoutHTML, themeCSS, title, pageType, htmlContent, configJSON string
	autoSec                                                        int
	autoSilent                                                     bool
}

type anonRenderEntry struct {
	src      anonRenderSrc
	rendered string
}

func parseSessionVars(raw string) map[string]string {
	if raw == "" || raw == "{}" {
		return nil
	}
	var data map[string]string
	_ = json.Unmarshal([]byte(raw), &data)
	return data
}
