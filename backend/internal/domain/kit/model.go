package kit

import (
	"cmp"
	"regexp"
	"strings"

	"phishguard/internal/doctime"
	domainflow "phishguard/internal/domain/flow"
)

type (
	Kind   string
	Source string
)

const (
	KindBundle, KindEmail, KindScenario Kind   = "bundle", "email", "scenario"
	SourceBuiltin, SourceCustom         Source = "builtin", "custom"
	DefaultAccentColor                         = "#2563eb"
)

var hexColorRe = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

func (k Kind) Valid() bool { return k == KindBundle || k == KindEmail || k == KindScenario }

type EmailSnapshot struct {
	Name       string `json:"name,omitempty"`
	Type       string `json:"type,omitempty"`
	Subject    string `json:"subject"`
	HTMLBody   string `json:"html_body"`
	TextBody   string `json:"text_body"`
	Notes      string `json:"notes,omitempty"`
	LinkLabels string `json:"link_labels,omitempty"`
}

type ScenarioTransitionSnapshot struct {
	TriggerType    string `json:"trigger_type"`
	TriggerConfig  string `json:"trigger_config"`
	ConditionsJSON string `json:"conditions_json"`
	Priority       int    `json:"priority"`
	ActionType     string `json:"action_type"`
	ActionConfig   string `json:"action_config"`
}

type ScenarioPageSnapshot struct {
	Path           string                       `json:"path"`
	Title          string                       `json:"title"`
	PageType       string                       `json:"page_type"`
	HTMLContent    string                       `json:"html_content"`
	ConfigJSON     string                       `json:"config_json"`
	TrackBehaviors string                       `json:"track_behaviors,omitempty"`
	RequireToken   *int                         `json:"require_token,omitempty"`
	SortOrder      int                          `json:"sort_order"`
	Transitions    []ScenarioTransitionSnapshot `json:"transitions"`
}

func (p ScenarioPageSnapshot) EffectiveRequireToken() int {
	if p.RequireToken == nil {
		return 1
	}
	return *p.RequireToken
}

type ScenarioConfigSnapshot struct {
	ReentryPolicy domainflow.ReentryPolicy            `json:"reentry_policy,omitempty"`
	DecisionHosts []string                            `json:"decision_hosts,omitempty"`
	CanvasLayout  map[string]domainflow.CanvasNodePos `json:"canvas_layout,omitempty"`
}

type ScenarioSnapshot struct {
	FormatVersion  string                  `json:"format_version,omitempty"`
	Name           string                  `json:"name,omitempty"`
	Description    string                  `json:"description,omitempty"`
	LayoutHTML     string                  `json:"layout_html,omitempty"`
	ThemeCSS       string                  `json:"theme_css,omitempty"`
	EntryPagePath  string                  `json:"entry_page_path,omitempty"`
	AccessPolicy   string                  `json:"access_policy,omitempty"`
	CompletionPath string                  `json:"completion_path,omitempty"`
	Config         *ScenarioConfigSnapshot `json:"config,omitempty"`
	Pages          []ScenarioPageSnapshot  `json:"pages"`
}

type DrillKit struct {
	ID          string            `json:"id"`
	Source      Source            `json:"source"`
	Kind        Kind              `json:"kind"`
	Name        string            `json:"name"`
	Description string            `json:"description"`
	Category    string            `json:"category"`
	Channel     string            `json:"channel"`
	Difficulty  string            `json:"difficulty"`
	AccentColor string            `json:"accent_color"`
	Tags        []string          `json:"tags"`
	Highlights  []string          `json:"highlights"`
	HasEmail    bool              `json:"has_email"`
	HasScenario bool              `json:"has_scenario"`
	PageCount   int               `json:"page_count"`
	Email       *EmailSnapshot    `json:"email,omitempty"`
	Scenario    *ScenarioSnapshot `json:"scenario,omitempty"`
	CreatedBy   string            `json:"created_by,omitempty"`
	CreatedAt   doctime.Instant   `json:"created_at"`
	UpdatedAt   doctime.Instant   `json:"updated_at"`
}

type Filter struct{ Source, Kind, Category, Channel, Difficulty, Search string }

type PagePreset struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Category    string `json:"category"`
	PageType    string `json:"page_type"`
	DefaultPath string `json:"default_path"`
	ConfigJSON  string `json:"config_json"`
	HTMLContent string `json:"html_content"`
}

func SanitizeAccentColor(color string) string {
	if c := strings.TrimSpace(color); hexColorRe.MatchString(c) {
		return strings.ToLower(c)
	}
	return DefaultAccentColor
}

func (k *DrillKit) Normalize() {
	k.HasEmail = k.Email != nil && cmp.Or(strings.TrimSpace(k.Email.Subject), strings.TrimSpace(k.Email.HTMLBody), strings.TrimSpace(k.Email.TextBody)) != ""
	k.HasScenario, k.PageCount = k.Scenario != nil && len(k.Scenario.Pages) > 0, 0
	if k.HasScenario {
		k.PageCount = len(k.Scenario.Pages)
	}
	if k.Scenario != nil {
		if k.Scenario.Pages == nil {
			k.Scenario.Pages = []ScenarioPageSnapshot{}
		}
		for i := range k.Scenario.Pages {
			if k.Scenario.Pages[i].Transitions == nil {
				k.Scenario.Pages[i].Transitions = []ScenarioTransitionSnapshot{}
			}
		}
	}
	switch {
	case k.HasEmail && k.HasScenario:
		k.Kind = KindBundle
	case k.HasEmail:
		k.Kind = KindEmail
	case k.HasScenario:
		k.Kind = KindScenario
	}
	if k.Tags == nil {
		k.Tags = []string{}
	}
	if k.Highlights == nil {
		k.Highlights = []string{}
	}
	k.AccentColor, k.Category = SanitizeAccentColor(k.AccentColor), cmp.Or(strings.TrimSpace(k.Category), "general")
}

func ApplyAccent(text, accent string) string {
	if text == "" {
		return ""
	}
	return strings.ReplaceAll(text, "{{KIT_ACCENT}}", SanitizeAccentColor(accent))
}
