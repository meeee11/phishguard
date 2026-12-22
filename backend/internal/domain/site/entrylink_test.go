package site

import (
	"strings"
	"testing"
)

func TestValidateEntryLinkFormat(t *testing.T) {
	valid := []string{
		"{entry}?state={token}",
		"{entry}?code={token}&from=mail",
		"/sso/{token}",
		"/invite?code={token}",
		"/sso/login?state={token}",
		"{entry}/confirm/{token}",
	}
	for _, tpl := range valid {
		if err := ValidateEntryLinkFormat(tpl); err != nil {
			t.Errorf("ValidateEntryLinkFormat(%q) = %v, want nil", tpl, err)
		}
	}
	invalid := []string{
		"",
		"{entry}?state=abc",
		"{entry}?state={token}&x={token}",
		"{entry}?state=pre{token}",
		"/sso/pre{token}",
		"https://evil.test/{token}",
		"//evil.test/{token}",
		"{entry}?next=http://evil.test",
		"{entry}#x={token}",
		"{entry}?x={unknown}",
		"{entry}?state={token",
		"{entry}?state={token} ",
		"{entry}?={token}",
		"{entry}? ={token}",
	}
	for _, tpl := range invalid {
		if err := ValidateEntryLinkFormat(tpl); err == nil {
			t.Errorf("ValidateEntryLinkFormat(%q) = nil, want error", tpl)
		}
	}
	if got := RenderEntryLinkFormat("{entry}?state={token}", "/sso/login", "AbCdEf1234567890abcd"); got != "/sso/login?state=AbCdEf1234567890abcd" {
		t.Fatalf("RenderEntryLinkFormat = %q", got)
	}
	if got := RenderEntryLinkFormat("/sso/{token}", "/sso/login", "XyZ"); got != "/sso/XyZ" {
		t.Fatalf("RenderEntryLinkFormat path = %q", got)
	}
	if got := RenderEntryLinkFormat("{entry}/confirm/{token}", "/", "XyZ"); got != "/confirm/XyZ" {
		t.Fatalf("RenderEntryLinkFormat root subpath = %q, want /confirm/XyZ", got)
	}
	if got := RenderEntryLinkFormat("{entry}?state={token}", "/", "XyZ"); got != "/?state=XyZ" {
		t.Fatalf("RenderEntryLinkFormat root query = %q, want /?state=XyZ", got)
	}
}

func TestEntryLinkConfigNormalizeAndValidate(t *testing.T) {
	var c Config
	if !c.IsDefault() {
		t.Fatal("zero config must be default")
	}
	c.EntryLink = EntryLinkConfig{Enabled: true, Formats: map[string]string{"default": " {entry}?state={token} "}}
	if c.IsDefault() {
		t.Fatal("enabled entry link must make config non-default")
	}
	c.Normalize()
	if c.EntryLink.SessionMode != EntryLinkSessionURL || c.EntryLink.URLParam != EntryLinkDefaultParam {
		t.Fatalf("defaults not applied: %+v", c.EntryLink)
	}
	if c.EntryLink.Formats["default"] != "{entry}?state={token}" {
		t.Fatalf("template not trimmed: %q", c.EntryLink.Formats["default"])
	}
	if err := c.Validate(); err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}
	c.EntryLink.SessionMode = "bogus"
	if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "session_mode") {
		t.Fatalf("invalid session mode: %v", err)
	}
	c.EntryLink.SessionMode = EntryLinkSessionCookie
	c.EntryLink.URLParam = "preview"
	if err := c.Validate(); err == nil {
		t.Fatal("url_param=preview must be rejected")
	}
	c.EntryLink.URLParam = "state"
	c.EntryLink.Formats["default"] = "{entry}?state={token}"
	if err := c.Validate(); err != nil {
		t.Fatalf("cookie mode valid config rejected: %v", err)
	}
	c.EntryLink.Formats["bad"] = "{entry}?state=pre{token}"
	if err := c.Validate(); err == nil {
		t.Fatal("bad format must be rejected")
	}
	delete(c.EntryLink.Formats, "bad")
	c.EntryLink.Formats["collision"] = "/flow/{token}"
	if err := c.Validate(); err == nil {
		t.Fatal("format colliding with a reserved route prefix must be rejected")
	}
	delete(c.EntryLink.Formats, "collision")
	c.EntryLink.Formats = nil
	if err := c.Validate(); err == nil {
		t.Fatal("enabled with no formats must be rejected")
	}
}
