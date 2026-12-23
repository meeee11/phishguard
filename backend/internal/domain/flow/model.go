package flow

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"fishtool/internal/doctime"
	"fishtool/internal/redact"
	"fishtool/pkg/safeweb"
)

type (
	PageType         string
	TriggerType      string
	ActionType       string
	AccessPolicy     string
	ReentryPolicy    string
	SubmitPolicy     string
	FeedbackMode     string
	PageTrackingMode string
)

const (
	PageForm, PageStatic, PageRedirect                                     PageType         = "form", "static", "redirect"
	PageDelay, PageExternal, PageProxy                                     PageType         = "delay", "external", "proxy"
	TriggerFormSubmit, TriggerButtonClick                                  TriggerType      = "form_submit", "button_click"
	TriggerAutoTimer, TriggerPageLoad                                      TriggerType      = "auto_timer", "page_load"
	ActionNavigate, ActionRedirect, ActionLanding                          ActionType       = "navigate", "redirect", "landing"
	ActionFeedback, ActionWebhook, ActionEndFlow, ActionPipeline           ActionType       = "feedback", "webhook", "end_flow", "pipeline"
	AccessVisitedOrCurrent, AccessCurrentOnly, AccessOpen                  AccessPolicy     = "visited_or_current", "current_only", "open"
	ReentryDefault, ReentryReuseSession                                    ReentryPolicy    = "", "reuse_session"
	ReentryNewSessionOnComplete, ReentryAlwaysFresh                        ReentryPolicy    = "new_session_on_completed", "always_fresh"
	SubmitOnce, SubmitAllowRetry, SubmitUnlimited                          SubmitPolicy     = "once", "allow_retry", "unlimited"
	FeedbackAlert, FeedbackInline, FeedbackToast                           FeedbackMode     = "alert", "inline", "toast"
	PageTrackingAllExcept, PageTrackingOnlySelected                        PageTrackingMode = "all_except", "only_selected"
	MaxPageTrackingRules, MaxPageTrackingExcludeFields                                      = 200, 64
	DefaultRetryMaxSubmits, MaxAllowedSubmitsCap                                            = 5, 50
	MaxPipelineSteps, MaxFeedbackDelayMs                                                    = 16, 5000
	MaxDecisionTimeout, DefaultDecisionMs                                                   = 3000, 2000
	sessionSubmitCountPrefix, sessionTotalSubmitsKey, sessionFlowVarPrefix                  = "__sc:", "__sc_total", "__v:"
)

var (
	ErrActionConfigInvalid      = errors.New("action config is not valid JSON")
	ErrActionConfigEncodeFailed = errors.New("action config could not be encoded")
)

func (t PageType) Valid() bool {
	return slices.Contains([]PageType{PageForm, PageStatic, PageRedirect, PageDelay, PageExternal, PageProxy}, t)
}
func (t TriggerType) Valid() bool {
	return slices.Contains([]TriggerType{TriggerFormSubmit, TriggerButtonClick, TriggerAutoTimer, TriggerPageLoad}, t)
}
func (t ActionType) Valid() bool {
	return slices.Contains([]ActionType{ActionNavigate, ActionRedirect, ActionLanding, ActionFeedback, ActionWebhook, ActionEndFlow, ActionPipeline}, t)
}
func (p AccessPolicy) Valid() bool {
	return slices.Contains([]AccessPolicy{AccessVisitedOrCurrent, AccessCurrentOnly, AccessOpen}, p)
}
func (p ReentryPolicy) Valid() bool {
	return slices.Contains([]ReentryPolicy{ReentryDefault, ReentryReuseSession, ReentryNewSessionOnComplete, ReentryAlwaysFresh}, p)
}
func (p SubmitPolicy) Valid() bool {
	return slices.Contains([]SubmitPolicy{"", SubmitOnce, SubmitAllowRetry, SubmitUnlimited}, p)
}
func (m FeedbackMode) Valid() bool {
	return slices.Contains([]FeedbackMode{"", FeedbackAlert, FeedbackInline, FeedbackToast}, m)
}
func (m PageTrackingMode) Valid() bool {
	return slices.Contains([]PageTrackingMode{"", PageTrackingAllExcept, PageTrackingOnlySelected}, m)
}

type Scenario struct {
	ID             string          `json:"id"`
	Name           string          `json:"name"`
	Description    string          `json:"description"`
	LayoutHTML     string          `json:"layout_html"`
	ThemeCSS       string          `json:"theme_css"`
	EntryPageID    string          `json:"entry_page_id"`
	AccessPolicy   string          `json:"access_policy"`
	CompletionPath string          `json:"completion_path"`
	Status         string          `json:"status"`
	Config         ScenarioConfig  `json:"config,omitempty"`
	CreatedAt      doctime.Instant `json:"created_at"`
	UpdatedAt      doctime.Instant `json:"updated_at"`
}

type ScenarioPage struct {
	ID             string               `json:"id"`
	ScenarioID     string               `json:"scenario_id"`
	Path           string               `json:"path"`
	Title          string               `json:"title"`
	PageType       string               `json:"page_type"`
	HTMLContent    string               `json:"html_content"`
	ConfigJSON     string               `json:"config_json"`
	TrackBehaviors string               `json:"track_behaviors"`
	RequireToken   int                  `json:"require_token"`
	SortOrder      int                  `json:"sort_order"`
	Status         string               `json:"status"`
	CreatedAt      doctime.Instant      `json:"created_at"`
	UpdatedAt      doctime.Instant      `json:"updated_at"`
	Transitions    []ScenarioTransition `json:"transitions,omitempty"`
}

type ScenarioTransition struct {
	ID             string          `json:"id"`
	ScenarioID     string          `json:"scenario_id"`
	FromPageID     string          `json:"from_page_id"`
	TriggerType    string          `json:"trigger_type"`
	TriggerConfig  string          `json:"trigger_config"`
	ConditionsJSON string          `json:"conditions_json"`
	Priority       int             `json:"priority"`
	ActionType     string          `json:"action_type"`
	ActionConfig   string          `json:"action_config"`
	Status         string          `json:"status"`
	CreatedAt      doctime.Instant `json:"created_at"`
	UpdatedAt      doctime.Instant `json:"updated_at"`
}

type FlowSession struct {
	ID             string          `json:"id"`
	PageTokenHash  string          `json:"page_token_hash"`
	ScenarioID     string          `json:"scenario_id"`
	CampaignID     string          `json:"campaign_id"`
	TargetID       string          `json:"target_id"`
	CurrentPageID  string          `json:"current_page_id"`
	VariablesJSON  string          `json:"variables_json"`
	VisitedPages   string          `json:"visited_pages"`
	SubmittedPages string          `json:"submitted_pages"`
	StartedAt      doctime.Instant `json:"started_at"`
	LastActiveAt   doctime.Instant `json:"last_active_at"`
	FinishedAt     doctime.Instant `json:"finished_at"`
	Status         string          `json:"status"`
}

type ScenarioListItem struct {
	Scenario
	PageCount       int    `json:"page_count"`
	TransitionCount int    `json:"transition_count"`
	EntryPath       string `json:"entry_path"`
	EntryHTML       string `json:"entry_html,omitempty"`
}

type ScenarioStats struct {
	Total         int             `json:"total"`
	Active        int             `json:"active"`
	Draft         int             `json:"draft"`
	Archived      int             `json:"archived"`
	Pages         int             `json:"pages"`
	Transitions   int             `json:"transitions"`
	LastUpdatedAt doctime.Instant `json:"last_updated_at"`
}

type FlowJourneyEvent struct {
	Time      doctime.Instant `json:"time"`
	EventType string          `json:"event_type"`
	IP        string          `json:"ip"`
	UserAgent string          `json:"user_agent"`
	Metadata  string          `json:"metadata"`
}

type PageFunnelRow struct {
	PagePath    string `json:"page_path"`
	PageTitle   string `json:"page_title"`
	Visits      int    `json:"visits"`
	Submissions int    `json:"submissions"`
}

type BranchRow struct {
	FromPage string `json:"from_page"`
	ToPage   string `json:"to_page"`
	Count    int    `json:"count"`
}

type CanvasNodePos struct {
	X int `json:"x"`
	Y int `json:"y"`
}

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

type ScenarioConfig struct {
	ReentryPolicy    ReentryPolicy            `json:"reentry_policy,omitempty"`
	CanvasLayout     map[string]CanvasNodePos `json:"canvas_layout,omitempty"`
	DecisionHosts    []string                 `json:"decision_hosts,omitempty"`
	PublishedVersion int                      `json:"published_version,omitempty"`
	PublishedAt      string                   `json:"published_at,omitempty"`
	DraftDirty       bool                     `json:"draft_dirty,omitempty"`
}

type ScenarioPublishedSnapshot struct {
	Version     int                  `json:"version"`
	PublishedAt string               `json:"published_at"`
	Scenario    Scenario             `json:"scenario"`
	Pages       []ScenarioPage       `json:"pages"`
	Transitions []ScenarioTransition `json:"transitions"`
}

// ResolveEntryPage selects the canonical entry page for a scenario: explicit
// EntryPageID match first, otherwise the first page in slice order.
func ResolveEntryPage(sc Scenario, pages []ScenarioPage) (ScenarioPage, bool) {
	if len(pages) == 0 {
		return ScenarioPage{}, false
	}
	if eid := strings.TrimSpace(sc.EntryPageID); eid != "" {
		for _, p := range pages {
			if p.ID == eid {
				return p, true
			}
		}
	}
	return pages[0], true
}

// NormalizeEntryPath turns a scenario page path into a canonical leading-slash
// path, returning "" only when the input is blank.
func NormalizeEntryPath(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	return "/" + strings.Trim(trimmed, "/")
}

type PageTrackingRule struct {
	Kind  string `json:"kind"`
	Match string `json:"match"`
	Value string `json:"value"`
	Track bool   `json:"track"`
	Label string `json:"label,omitempty"`
	Goal  bool   `json:"goal,omitempty"`
}

type PageTrackingConfig struct {
	Mode                    PageTrackingMode   `json:"mode,omitempty"`
	Rules                   []PageTrackingRule `json:"rules,omitempty"`
	ExcludeFields           []string           `json:"exclude_fields,omitempty"`
	PreserveTokenOnExcluded *bool              `json:"preserve_token_on_excluded,omitempty"`
}

type PageConfig struct {
	URL              string              `json:"url,omitempty"`
	Sandbox          string              `json:"sandbox,omitempty"`
	TargetURL        string              `json:"target_url,omitempty"`
	DelaySeconds     int                 `json:"delay_seconds,omitempty"`
	Message          string              `json:"message,omitempty"`
	SubmitPolicy     SubmitPolicy        `json:"submit_policy,omitempty"`
	MaxSubmits       int                 `json:"max_submits,omitempty"`
	MaxSubmitMessage string              `json:"max_submit_message,omitempty"`
	RedactPasswords  bool                `json:"redact_passwords,omitempty"`
	Tracking         *PageTrackingConfig `json:"tracking,omitempty"`
}

type TriggerConfig struct {
	Seconds int    `json:"seconds,omitempty"`
	Silent  bool   `json:"silent,omitempty"`
	FormID  string `json:"form_id,omitempty"`
	Action  string `json:"action,omitempty"`
}

type PipelineStep struct {
	Type          string            `json:"type"`
	When          json.RawMessage   `json:"when,omitempty"`
	Key           string            `json:"key,omitempty"`
	Value         string            `json:"value,omitempty"`
	TargetPageID  string            `json:"target_page_id,omitempty"`
	Path          string            `json:"path,omitempty"`
	URL           string            `json:"url,omitempty"`
	Fallback      string            `json:"fallback,omitempty"`
	Method        string            `json:"method,omitempty"`
	FieldMap      map[string]string `json:"field_map,omitempty"`
	Extract       map[string]string `json:"extract,omitempty"`
	TimeoutMs     int               `json:"timeout_ms,omitempty"`
	OnError       string            `json:"on_error,omitempty"`
	Message       string            `json:"message,omitempty"`
	FeedbackMode  FeedbackMode      `json:"feedback_mode,omitempty"`
	ErrorSelector string            `json:"error_selector,omitempty"`
	ClearFields   []string          `json:"clear_fields,omitempty"`
	FocusField    string            `json:"focus_field,omitempty"`
	DelayMs       int               `json:"delay_ms,omitempty"`
	CustomEvent   string            `json:"custom_event,omitempty"`
	LockPage      *bool             `json:"lock_page,omitempty"`
}

type ActionConfig struct {
	TargetPageID  string         `json:"target_page_id,omitempty"`
	Path          string         `json:"path,omitempty"`
	URL           string         `json:"url,omitempty"`
	Fallback      string         `json:"fallback,omitempty"`
	Message       string         `json:"message,omitempty"`
	FeedbackMode  FeedbackMode   `json:"feedback_mode,omitempty"`
	ErrorSelector string         `json:"error_selector,omitempty"`
	ClearFields   []string       `json:"clear_fields,omitempty"`
	FocusField    string         `json:"focus_field,omitempty"`
	DelayMs       int            `json:"delay_ms,omitempty"`
	CustomEvent   string         `json:"custom_event,omitempty"`
	LockPage      *bool          `json:"lock_page,omitempty"`
	Steps         []PipelineStep `json:"steps,omitempty"`
}

type TargetPageRef struct{ Action, TargetPageID, Path string }

func unmarshalJSON[T any](raw string) (v T) { _ = json.Unmarshal([]byte(raw), &v); return v }
func marshalToString(dst *string, v any)    { b, _ := json.Marshal(v); *dst = string(b) }
func parseNonNegInt(s string) int           { n, _ := strconv.Atoi(s); return max(n, 0) }
func CanonicalPagePath(path string) string  { return strings.Trim(strings.TrimSpace(path), "/") }
func IsInternalSessionVarKey(key string) bool {
	return key == "_page_load_chain" || strings.HasPrefix(key, "__")
}
func (fs *FlowSession) HasSubmittedPage(pageID string) bool {
	return slices.Contains(unmarshalJSON[[]string](fs.SubmittedPages), pageID)
}
func (fs *FlowSession) PageSubmitCount(pageID string) int {
	return parseNonNegInt(fs.GetVariables()[sessionSubmitCountPrefix+pageID])
}
func (fs *FlowSession) TotalSubmitCount() int {
	return parseNonNegInt(fs.GetVariables()[sessionTotalSubmitsKey])
}
func (tc *PageTrackingConfig) EffectivePreserveTokenOnExcluded() bool {
	return tc == nil || tc.PreserveTokenOnExcluded == nil || *tc.PreserveTokenOnExcluded
}
func (c PageConfig) EffectiveSubmitPolicy() SubmitPolicy { return cmp.Or(c.SubmitPolicy, SubmitOnce) }
func isEmptyJSON(raw string) bool                        { return strings.TrimSpace(raw) == "" || raw == "{}" }
func isPageTargetAction(t string) bool {
	return t == string(ActionNavigate) || t == string(ActionLanding) || t == string(ActionEndFlow)
}

func (fs *FlowSession) SetVariable(key, value string) {
	data := fs.GetVariables()
	data[key] = value
	marshalToString(&fs.VariablesJSON, data)
}

// ApplySubmitVars updates submitted fields, increments per-page and total submit
// counters, and clears specified internal keys in a single JSON round-trip.
func (fs *FlowSession) ApplySubmitVars(fields map[string]string, pageID string, clearKeys ...string) (int, int) {
	data := fs.GetVariables()
	for k, v := range fields {
		data[k] = v
	}
	for _, k := range clearKeys {
		if k != "" {
			data[k] = ""
		}
	}
	pageKey := sessionSubmitCountPrefix + pageID
	pageCount := parseNonNegInt(data[pageKey]) + 1
	totalCount := parseNonNegInt(data[sessionTotalSubmitsKey]) + 1
	data[pageKey] = strconv.Itoa(pageCount)
	data[sessionTotalSubmitsKey] = strconv.Itoa(totalCount)
	marshalToString(&fs.VariablesJSON, data)
	return pageCount, totalCount
}

func (fs *FlowSession) GetVariables() map[string]string {
	if data := unmarshalJSON[map[string]string](fs.VariablesJSON); data != nil {
		return data
	}
	return map[string]string{}
}

func (fs *FlowSession) AppendVisitedPage(path, arrivedAt string) {
	pages := unmarshalJSON[[]map[string]any](fs.VisitedPages)
	if len(pages) > 0 {
		if last := pages[len(pages)-1]; last["path"] == path {
			if _, ok := last["left_at"]; !ok {
				return
			}
		}
	}
	marshalToString(&fs.VisitedPages, append(pages, map[string]any{"path": path, "arrived_at": arrivedAt}))
}

func (fs *FlowSession) MarkPageLeft(leftAt, trigger string) {
	if pages := unmarshalJSON[[]map[string]any](fs.VisitedPages); len(pages) > 0 {
		last := pages[len(pages)-1]
		last["left_at"], last["trigger"] = leftAt, trigger
		marshalToString(&fs.VisitedPages, pages)
	}
}

func (fs *FlowSession) MarkPageSubmitted(pageID string) {
	if s := unmarshalJSON[[]string](fs.SubmittedPages); !slices.Contains(s, pageID) {
		marshalToString(&fs.SubmittedPages, append(s, pageID))
	}
}

func (fs *FlowSession) SetFlowVar(key, value string) {
	if key = strings.TrimSpace(key); key != "" {
		fs.SetVariable(sessionFlowVarPrefix+key, value)
	}
}

func (fs *FlowSession) GetFlowVars() map[string]string {
	out := map[string]string{}
	for k, v := range fs.GetVariables() {
		if name, ok := strings.CutPrefix(k, sessionFlowVarPrefix); ok {
			out[name] = v
		}
	}
	return out
}

func (fs *FlowSession) GetPublicVariables() map[string]string {
	vars := fs.GetVariables()
	out := make(map[string]string, len(vars))
	for k, v := range vars {
		if !IsInternalSessionVarKey(k) {
			out[k] = v
		}
	}
	return out
}

func (fs *FlowSession) VisitedCount() int {
	if fs.VisitedPages == "" || fs.VisitedPages == "[]" {
		return 0
	}
	return len(unmarshalJSON[[]json.RawMessage](fs.VisitedPages))
}

func NavigateActionPath(raw string) (string, error) {
	if strings.TrimSpace(raw) == "" {
		return "", nil
	}
	var cfg struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		return "", fmt.Errorf("%w: %v", ErrActionConfigInvalid, err)
	}
	return CanonicalPagePath(cfg.Path), nil
}

func (c *ScenarioConfig) Normalize() {
	if c == nil {
		return
	}
	c.ReentryPolicy = ReentryPolicy(strings.TrimSpace(string(c.ReentryPolicy)))
	if len(c.DecisionHosts) > 0 {
		c.DecisionHosts = dedupeStrings(c.DecisionHosts, normalizeDecisionHost, nil)
	}
	if len(c.CanvasLayout) == 0 {
		c.CanvasLayout = nil
	}
}

func normalizeDecisionHost(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if strings.Contains(s, "://") {
		if u, err := url.Parse(s); err == nil && u.Host != "" {
			s = strings.ToLower(u.Host)
		}
	}
	if s = strings.TrimSuffix(s, "/"); s == "" || strings.ContainsAny(s, " \t\r\n/@?\\") {
		return ""
	}
	return s
}

func (c ScenarioConfig) IsDefault() bool {
	return c.ReentryPolicy == "" && len(c.CanvasLayout) == 0 && len(c.DecisionHosts) == 0 && c.PublishedVersion == 0 && c.PublishedAt == "" && !c.DraftDirty
}

func (c ScenarioConfig) Validate() error {
	switch {
	case !c.ReentryPolicy.Valid():
		return fmt.Errorf("invalid reentry_policy: %q", c.ReentryPolicy)
	case len(c.DecisionHosts) > 32:
		return errors.New("decision_hosts exceeds maximum of 32 entries")
	case len(c.CanvasLayout) > 400:
		return errors.New("canvas_layout exceeds maximum of 400 nodes")
	}
	for _, raw := range c.DecisionHosts {
		if normalizeDecisionHost(raw) == "" {
			return fmt.Errorf("invalid decision host: %q", raw)
		}
	}
	return nil
}

func (c ScenarioConfig) DecisionHostAllowed(rawURL string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if len(c.DecisionHosts) == 0 || err != nil || u.Host == "" {
		return false
	}
	hostPort, hostname := strings.ToLower(u.Host), strings.ToLower(u.Hostname())
	return slices.ContainsFunc(c.DecisionHosts, func(allowed string) bool {
		norm := normalizeDecisionHost(allowed)
		return norm != "" && (norm == hostPort || norm == hostname)
	})
}

func (tc *PageTrackingConfig) Normalize() {
	if tc == nil {
		return
	}
	if tc.Mode = PageTrackingMode(strings.TrimSpace(string(tc.Mode))); tc.Mode == PageTrackingAllExcept {
		tc.Mode = ""
	}
	if len(tc.Rules) > 0 {
		clean := make([]PageTrackingRule, 0, len(tc.Rules))
		for _, r := range tc.Rules {
			r.Kind, r.Match = strings.ToLower(strings.TrimSpace(r.Kind)), strings.ToLower(strings.TrimSpace(r.Match))
			r.Value, r.Label = strings.TrimSpace(r.Value), strings.TrimSpace(r.Label)
			if r.Value != "" {
				if len(r.Label) > 128 {
					r.Label = r.Label[:128]
				}
				clean = append(clean, r)
			}
		}
		tc.Rules = clean
	}
	if len(tc.ExcludeFields) > 0 {
		tc.ExcludeFields = dedupeStrings(tc.ExcludeFields, strings.TrimSpace, strings.ToLower)
	}
}

func (tc *PageTrackingConfig) Validate() error {
	if tc == nil {
		return nil
	}
	switch {
	case !tc.Mode.Valid():
		return fmt.Errorf("invalid tracking.mode: %q", tc.Mode)
	case len(tc.Rules) > MaxPageTrackingRules:
		return fmt.Errorf("tracking.rules exceeds maximum of %d entries", MaxPageTrackingRules)
	case len(tc.ExcludeFields) > MaxPageTrackingExcludeFields:
		return fmt.Errorf("tracking.exclude_fields exceeds maximum of %d entries", MaxPageTrackingExcludeFields)
	}
	for i, r := range tc.Rules {
		switch {
		case !slices.Contains([]string{"link", "download", "button", "selector", "url"}, strings.ToLower(strings.TrimSpace(r.Kind))):
			return fmt.Errorf("tracking.rules[%d]: invalid kind %q", i, r.Kind)
		case !slices.Contains([]string{"href", "id", "text", "selector", "url_contains", "url_prefix"}, strings.ToLower(strings.TrimSpace(r.Match))):
			return fmt.Errorf("tracking.rules[%d]: invalid match %q", i, r.Match)
		case strings.TrimSpace(r.Value) == "":
			return fmt.Errorf("tracking.rules[%d]: value is required", i)
		case len(r.Value) > 512:
			return fmt.Errorf("tracking.rules[%d]: value exceeds 512 chars", i)
		}
	}
	for i, f := range tc.ExcludeFields {
		if len(strings.TrimSpace(f)) > 128 {
			return fmt.Errorf("tracking.exclude_fields[%d]: exceeds 128 chars", i)
		}
	}
	return nil
}

func ParsePageConfig(raw string) PageConfig {
	cfg := unmarshalJSON[PageConfig](raw)
	cfg.SubmitPolicy = SubmitPolicy(strings.TrimSpace(string(cfg.SubmitPolicy)))
	cfg.Tracking.Normalize()
	return cfg
}

func (c PageConfig) EffectiveMaxSubmits() int {
	if c.EffectiveSubmitPolicy() != SubmitAllowRetry {
		return 1
	}
	return min(cmp.Or(max(c.MaxSubmits, 0), DefaultRetryMaxSubmits), MaxAllowedSubmitsCap)
}

func (c PageConfig) Validate() error {
	switch {
	case !c.SubmitPolicy.Valid():
		return fmt.Errorf("invalid submit_policy: %q", c.SubmitPolicy)
	case c.MaxSubmits < 0 || c.MaxSubmits > MaxAllowedSubmitsCap:
		return fmt.Errorf("max_submits must be between 0 and %d", MaxAllowedSubmitsCap)
	}
	return c.Tracking.Validate()
}

func ParseTriggerConfig(raw string) TriggerConfig {
	cfg := unmarshalJSON[TriggerConfig](raw)
	cfg.FormID, cfg.Action = strings.TrimSpace(cfg.FormID), strings.TrimSpace(cfg.Action)
	return cfg
}

func IsReservedSubmitFieldKey(k string) bool {
	if IsInternalSessionVarKey(k) || strings.HasPrefix(k, "__") {
		return true
	}
	switch k {
	case "_page_load_chain", "_passwords_redacted", "_redacted_fields", "_attempt", "_form_id":
		return true
	}
	return false
}

func ValidPipelineStepType(t string) bool {
	return slices.Contains([]string{"set_var", "webhook", "decision_http", string(ActionNavigate), string(ActionFeedback), string(ActionRedirect), string(ActionLanding), string(ActionEndFlow)}, strings.TrimSpace(t))
}

func ValidatePipelineStep(step PipelineStep) error {
	st := strings.TrimSpace(step.Type)
	switch {
	case !ValidPipelineStepType(st):
		return fmt.Errorf("invalid pipeline step type: %q", step.Type)
	case len(step.When) > 0 && string(step.When) != "null" && !json.Valid(step.When):
		return errors.New("pipeline step condition is not valid JSON")
	case step.DelayMs < 0 || step.DelayMs > MaxFeedbackDelayMs:
		return fmt.Errorf("delay_ms must be between 0 and %d", MaxFeedbackDelayMs)
	case !step.FeedbackMode.Valid():
		return fmt.Errorf("invalid feedback_mode: %q", step.FeedbackMode)
	case st == "set_var" && (strings.TrimSpace(step.Key) == "" || strings.HasPrefix(strings.TrimSpace(step.Key), "__")):
		return errors.New("set_var requires a non-empty key without __ prefix")
	case st == "set_var" && strings.HasPrefix(strings.TrimSpace(step.Value), "$") && redact.IsSensitiveField(step.Value):
		return errors.New("set_var cannot copy sensitive input fields into flow variables")
	case isPageTargetAction(st) && CanonicalPagePath(step.Path) == "" && strings.TrimSpace(step.TargetPageID) == "":
		return fmt.Errorf("pipeline step %s requires path or target_page_id", st)
	case (st == string(ActionRedirect) || st == string(ActionWebhook)) && (strings.TrimSpace(step.URL) == "" || !safeweb.ValidRedirectTarget(step.URL)):
		return fmt.Errorf("pipeline %s step requires a valid http/https url", st)
	case st == "decision_http":
		switch m := strings.ToUpper(strings.TrimSpace(step.Method)); {
		case strings.TrimSpace(step.URL) == "" || !safeweb.ValidRedirectTarget(step.URL):
			return errors.New("decision_http requires a valid http/https url")
		case m != "" && m != "GET" && m != "POST":
			return fmt.Errorf("decision_http method %q must be GET or POST", step.Method)
		case step.TimeoutMs < 0 || step.TimeoutMs > MaxDecisionTimeout:
			return fmt.Errorf("decision_http timeout_ms must be between 0 and %d", MaxDecisionTimeout)
		case len(step.FieldMap) > 16:
			return errors.New("decision_http field_map exceeds maximum of 16 fields")
		case len(step.Extract) > 16:
			return errors.New("decision_http extract exceeds maximum of 16 entries")
		}
		for outKey, srcRef := range step.FieldMap {
			if redact.IsSensitiveField(outKey) || (strings.HasPrefix(strings.TrimSpace(srcRef), "$") && redact.IsSensitiveField(srcRef)) {
				return fmt.Errorf("decision_http forbids sensitive field mapping (%q -> %q)", outKey, srcRef)
			}
		}
	}
	return nil
}

func ExtractTransitionTargetRefs(actionType, rawConfig string) ([]TargetPageRef, error) {
	if isEmptyJSON(rawConfig) {
		return nil, nil
	}
	var cfg ActionConfig
	if err := json.Unmarshal([]byte(rawConfig), &cfg); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrActionConfigInvalid, err)
	}
	var refs []TargetPageRef
	addRef := func(action, id, path string) {
		if p, tid := CanonicalPagePath(path), strings.TrimSpace(id); p != "" || tid != "" {
			refs = append(refs, TargetPageRef{action, tid, p})
		}
	}
	switch {
	case isPageTargetAction(actionType):
		addRef(actionType, cfg.TargetPageID, cfg.Path)
	case actionType == string(ActionWebhook):
		if fb := strings.TrimSpace(cfg.Fallback); fb != "" {
			if ActionType(fb).Valid() && fb != string(ActionWebhook) && fb != string(ActionPipeline) {
				if isPageTargetAction(fb) {
					addRef(fb, cfg.TargetPageID, cfg.Path)
				}
			} else if p := CanonicalPagePath(fb); p != "" {
				addRef(actionType, cfg.TargetPageID, p)
			}
		}
	case actionType == string(ActionPipeline):
		for _, step := range cfg.Steps {
			if isPageTargetAction(step.Type) {
				addRef(step.Type, step.TargetPageID, step.Path)
			}
		}
	}
	return refs, nil
}

func RewriteTransitionPageRefs(actionType, rawConfig, pageID, oldPath, newPath string) (string, bool, error) {
	oldCanon, newCanon := CanonicalPagePath(oldPath), CanonicalPagePath(newPath)
	return editActionJSON(rawConfig, func(rawMap map[string]any) bool {
		changed := false
		if actionType == string(ActionWebhook) {
			fb, _ := rawMap["fallback"].(string)
			fbTrim := strings.TrimSpace(fb)
			if fbTrim == "" {
				return false
			}
			if ActionType(fbTrim).Valid() && fbTrim != string(ActionWebhook) && fbTrim != string(ActionPipeline) {
				if isPageTargetAction(fbTrim) {
					idVal, _ := rawMap["target_page_id"].(string)
					pathVal, _ := rawMap["path"].(string)
					if ((pageID != "" && strings.TrimSpace(idVal) == pageID) || (oldCanon != "" && CanonicalPagePath(pathVal) == oldCanon)) && CanonicalPagePath(pathVal) != newCanon {
						rawMap["path"], changed = newCanon, true
					}
				}
				return changed
			}
			idVal, _ := rawMap["target_page_id"].(string)
			if ((pageID != "" && strings.TrimSpace(idVal) == pageID) || (oldCanon != "" && CanonicalPagePath(fbTrim) == oldCanon)) && CanonicalPagePath(fbTrim) != newCanon {
				if strings.HasPrefix(fbTrim, "/") {
					rawMap["fallback"] = "/" + newCanon
				} else {
					rawMap["fallback"] = newCanon
				}
				changed = true
			}
			return changed
		}
		visitPageTargetMaps(actionType, rawMap, func(m map[string]any) {
			idVal, _ := m["target_page_id"].(string)
			pathVal, _ := m["path"].(string)
			if ((pageID != "" && strings.TrimSpace(idVal) == pageID) || (oldCanon != "" && CanonicalPagePath(pathVal) == oldCanon)) && CanonicalPagePath(pathVal) != newCanon {
				m["path"], changed = newCanon, true
			}
		})
		return changed
	})
}

func RemapTransitionPageIDs(actionType, rawConfig string, oldToNewID, pathToID map[string]string) string {
	out, _, err := editActionJSON(rawConfig, func(rawMap map[string]any) bool {
		changed := false
		visitPageTargetMaps(actionType, rawMap, func(m map[string]any) {
			oldID, _ := m["target_page_id"].(string)
			if oldID == "" {
				return
			}
			newID := oldToNewID[oldID]
			if newID == "" || newID == oldID {
				pathVal, _ := m["path"].(string)
				if p := CanonicalPagePath(pathVal); p != "" {
					newID = pathToID[p]
				} else if actionType == string(ActionWebhook) {
					if fb, _ := m["fallback"].(string); !ActionType(strings.TrimSpace(fb)).Valid() {
						if p := CanonicalPagePath(fb); p != "" {
							newID = pathToID[p]
						}
					}
				}
			}
			if newID != "" && newID != oldID {
				m["target_page_id"], changed = newID, true
			}
		})
		return changed
	})
	if err != nil {
		return rawConfig
	}
	return out
}

// ExportTransitionActionConfig rewrites all page references using idToPath and strips
// workspace-specific target_page_id fields in a single JSON pass for O(T) portable export.
func ExportTransitionActionConfig(actionType, rawConfig string, idToPath map[string]string) string {
	out, _, err := editActionJSON(rawConfig, func(rawMap map[string]any) bool {
		changed := false
		if actionType == string(ActionWebhook) {
			fb, _ := rawMap["fallback"].(string)
			fbTrim := strings.TrimSpace(fb)
			if fbTrim != "" {
				idVal, _ := rawMap["target_page_id"].(string)
				if newCanon, ok := idToPath[strings.TrimSpace(idVal)]; ok && newCanon != "" {
					if ActionType(fbTrim).Valid() && fbTrim != string(ActionWebhook) && fbTrim != string(ActionPipeline) {
						if isPageTargetAction(fbTrim) {
							pathVal, _ := rawMap["path"].(string)
							if CanonicalPagePath(pathVal) != newCanon {
								rawMap["path"], changed = newCanon, true
							}
						}
					} else if CanonicalPagePath(fbTrim) != newCanon {
						if strings.HasPrefix(fbTrim, "/") {
							rawMap["fallback"] = "/" + newCanon
						} else {
							rawMap["fallback"] = newCanon
						}
						changed = true
					}
				}
			}
			if _, ok := rawMap["target_page_id"]; ok {
				delete(rawMap, "target_page_id")
				changed = true
			}
			return changed
		}
		visitPageTargetMaps(actionType, rawMap, func(m map[string]any) {
			if idVal, _ := m["target_page_id"].(string); idVal != "" {
				if newCanon, ok := idToPath[strings.TrimSpace(idVal)]; ok && newCanon != "" {
					pathVal, _ := m["path"].(string)
					if CanonicalPagePath(pathVal) != newCanon {
						m["path"], changed = newCanon, true
					}
				}
			}
			if _, ok := m["target_page_id"]; ok {
				delete(m, "target_page_id")
				changed = true
			}
		})
		return changed
	})
	if err != nil {
		return rawConfig
	}
	return out
}

func editActionJSON(raw string, fn func(map[string]any) bool) (string, bool, error) {
	if isEmptyJSON(raw) {
		return raw, false, nil
	}
	var rawMap map[string]any
	if err := json.Unmarshal([]byte(raw), &rawMap); err != nil {
		return "", false, fmt.Errorf("%w: %v", ErrActionConfigInvalid, err)
	}
	if !fn(rawMap) {
		return raw, false, nil
	}
	encoded, err := json.Marshal(rawMap)
	if err != nil {
		return "", false, fmt.Errorf("%w: %v", ErrActionConfigEncodeFailed, err)
	}
	return string(encoded), true, nil
}

func visitPageTargetMaps(actionType string, rawMap map[string]any, fn func(map[string]any)) {
	if isPageTargetAction(actionType) {
		fn(rawMap)
	} else if actionType == string(ActionWebhook) {
		if fb, _ := rawMap["fallback"].(string); strings.TrimSpace(fb) != "" {
			fn(rawMap)
		}
	} else if actionType == string(ActionPipeline) {
		steps, _ := rawMap["steps"].([]any)
		for _, item := range steps {
			if m, ok := item.(map[string]any); ok {
				if st, _ := m["type"].(string); isPageTargetAction(st) {
					fn(m)
				}
			}
		}
	}
}

func dedupeStrings(in []string, norm, keyFn func(string) string) []string {
	seen, out := make(map[string]bool, len(in)), make([]string, 0, len(in))
	for _, raw := range in {
		if s := norm(raw); s != "" {
			key := s
			if keyFn != nil {
				key = keyFn(s)
			}
			if !seen[key] {
				seen[key] = true
				out = append(out, s)
			}
		}
	}
	return out
}
