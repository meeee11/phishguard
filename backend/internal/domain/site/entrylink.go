package site

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

const (
	EntryLinkSessionURL    = "url"
	EntryLinkSessionCookie = "cookie"
	EntryLinkDefaultParam  = "t"

	maxEntryLinkFormats     = 32
	maxEntryLinkTemplateLen = 512
)

// EntryLinkConfig controls how e-mail click links look and how the resulting
// page session is carried once the recipient lands on the configured site.
//
// Formats are relative URL templates (for example "{entry}?state={token}" or
// "/sso/{token}") rendered with two placeholders: {entry} is the scenario
// entry-page path and {token} is the per-target click token. They are an
// appearance concern only: the server does not parse a request according to
// these templates, it simply looks for a valid click token in path/query.
type EntryLinkConfig struct {
	Enabled     bool              `json:"enabled,omitempty"`
	SessionMode string            `json:"session_mode,omitempty"`
	URLParam    string            `json:"url_param,omitempty"`
	Formats     map[string]string `json:"formats,omitempty"`
}

func (c *EntryLinkConfig) Normalize() {
	if c == nil {
		return
	}
	c.SessionMode = lowerTrim(c.SessionMode)
	c.URLParam = strings.TrimSpace(c.URLParam)
	if c.Enabled {
		if c.SessionMode == "" {
			c.SessionMode = EntryLinkSessionURL
		}
		if c.URLParam == "" {
			c.URLParam = EntryLinkDefaultParam
		}
	}
	for name, tpl := range c.Formats {
		c.Formats[name] = strings.TrimSpace(tpl)
	}
	if len(c.Formats) == 0 {
		c.Formats = nil
	}
}

func (c EntryLinkConfig) EffectiveSessionMode() string {
	if c.SessionMode == "" {
		return EntryLinkSessionURL
	}
	return c.SessionMode
}

func (c EntryLinkConfig) EffectiveURLParam() string {
	if c.URLParam == "" {
		return EntryLinkDefaultParam
	}
	return c.URLParam
}

var (
	entryLinkNameRE        = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)
	entryLinkParamRE       = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}$`)
	entryLinkPlaceholderRE = regexp.MustCompile(`\{([a-z][a-z0-9_]*)\}`)
)

// RenderEntryLinkFormat expands a validated format template. Literal parts are
// kept byte-for-byte so that authors can write their own query string and
// fragments of a believable URL.
func RenderEntryLinkFormat(template, entryPath, token string) string {
	entry := "/" + strings.Trim(entryPath, "/")
	if strings.Trim(entryPath, "/") == "" {
		entry = "/"
	}
	s := strings.ReplaceAll(template, "{entry}", entry)
	return strings.ReplaceAll(s, "{token}", token)
}

// ValidateEntryLinkFormat enforces that a user supplied template is a relative
// URL path containing {token} exactly once and that {token} occupies a whole
// path segment or a whole query value (this keeps manual links unambiguous).
func ValidateEntryLinkFormat(tpl string) error {
	if tpl == "" {
		return fmt.Errorf("format template is required")
	}
	if len(tpl) > maxEntryLinkTemplateLen {
		return fmt.Errorf("format template exceeds %d bytes", maxEntryLinkTemplateLen)
	}
	if strings.ContainsAny(tpl, "#\\") {
		return fmt.Errorf("format template must be a relative URL without fragment or backslash")
	}
	for i := 0; i < len(tpl); i++ {
		if c := tpl[i]; c < 0x21 || c > 0x7e {
			return fmt.Errorf("format template contains an invalid character")
		}
	}
	if strings.HasPrefix(tpl, "//") || !(strings.HasPrefix(tpl, "/") || strings.HasPrefix(tpl, "{entry}")) {
		return fmt.Errorf("format template must start with '/' or {entry} (relative URL only)")
	}
	tokenCount := 0
	for _, m := range entryLinkPlaceholderRE.FindAllStringSubmatch(tpl, -1) {
		switch m[1] {
		case "token":
			tokenCount++
		case "entry":
		default:
			return fmt.Errorf("unknown placeholder {%s}", m[1])
		}
	}
	if tokenCount != 1 {
		return fmt.Errorf("format template must contain {token} exactly once")
	}
	// Any braces left after removing valid placeholders are malformed syntax.
	stripped := strings.NewReplacer("{entry}", "", "{token}", "").Replace(tpl)
	if strings.ContainsAny(stripped, "{}") {
		return fmt.Errorf("format template contains malformed placeholder syntax")
	}
	pathPart, queryPart, _ := strings.Cut(tpl, "?")
	if strings.Contains(queryPart, "{entry}") {
		return fmt.Errorf("{entry} may only be used in the path part")
	}
	tokenInQuery := strings.Contains(queryPart, "{token}")
	tokenInPath := strings.Contains(pathPart, "{token}")
	if tokenInQuery {
		found := false
		for _, pair := range strings.Split(queryPart, "&") {
			key, value, _ := strings.Cut(pair, "=")
			if strings.Contains(key, "{token}") {
				return fmt.Errorf("{token} must be a whole query value")
			}
			if strings.Contains(value, "{token}") {
				if value != "{token}" {
					return fmt.Errorf("{token} must be a whole query value")
				}
				found = true
			}
		}
		if !found {
			return fmt.Errorf("{token} must be a whole query value")
		}
	}
	if tokenInPath {
		found := false
		for _, seg := range strings.Split(pathPart, "/") {
			if strings.Contains(seg, "{token}") {
				if seg != "{token}" {
					return fmt.Errorf("{token} must be a whole path segment")
				}
				found = true
			}
		}
		if !found {
			return fmt.Errorf("{token} must be a whole path segment")
		}
	}
	sample := RenderEntryLinkFormat(tpl, "/entry/page", "Ab3dE5fG7hIj9kLmN2pQ")
	u, err := url.Parse(sample)
	if err != nil || u.IsAbs() || u.Host != "" || u.Scheme != "" || !strings.HasPrefix(u.Path, "/") {
		return fmt.Errorf("format template does not render to a valid relative URL")
	}
	if strings.Contains(u.Path, "//") {
		return fmt.Errorf("format template path must not contain empty segments")
	}
	for _, seg := range strings.Split(u.Path, "/") {
		if seg == "." || seg == ".." {
			return fmt.Errorf("format template path must not contain '.' or '..'")
		}
	}
	return nil
}

func (c Config) validateEntryLink() error {
	el := c.EntryLink
	if !el.Enabled && len(el.Formats) == 0 && el.SessionMode == "" && el.URLParam == "" {
		return nil
	}
	if el.Enabled && len(el.Formats) == 0 {
		return newConfigError("config.entry_link", "entry link is enabled but no formats are configured")
	}
	if len(el.Formats) > maxEntryLinkFormats {
		return newConfigError("config.entry_link", "at most %d entry link formats are allowed", maxEntryLinkFormats)
	}
	switch el.SessionMode {
	case "", EntryLinkSessionURL, EntryLinkSessionCookie:
	default:
		return newConfigError("config.entry_link", "invalid session_mode %q", el.SessionMode)
	}
	if el.URLParam != "" {
		if !entryLinkParamRE.MatchString(el.URLParam) || el.URLParam == "preview" {
			return newConfigError("config.entry_link", "invalid url_param %q", el.URLParam)
		}
	}
	for name, tpl := range el.Formats {
		if !entryLinkNameRE.MatchString(name) {
			return newConfigError("config.entry_link", "invalid format name %q", name)
		}
		if err := ValidateEntryLinkFormat(tpl); err != nil {
			return newConfigError("config.entry_link", "invalid format %q: %v", name, err)
		}
		if err := c.validateEntryLinkPrefixCollision(tpl); err != nil {
			return err
		}
	}
	return nil
}

func (c Config) validateEntryLinkPrefixCollision(tpl string) error {
	pathPart, _, _ := strings.Cut(tpl, "?")
	if !strings.HasPrefix(pathPart, "/") {
		return nil // {entry} / {token} leading formats cannot be checked statically
	}
	sample := strings.ReplaceAll(pathPart, "{token}", "token")
	if strings.Contains(sample, "{entry}") {
		return nil
	}
	trimmed := strings.Trim(sample, "/")
	for _, prefix := range c.ReservedPrefixes() {
		p := strings.Trim(prefix, "/")
		if p == "" {
			continue
		}
		if strings.EqualFold(trimmed, p) || strings.HasPrefix(strings.ToLower(trimmed), strings.ToLower(p)+"/") {
			return newConfigError("config.entry_link", "format path collides with reserved route prefix %q", prefix)
		}
	}
	return nil
}
