package template

import (
	"reflect"
	"testing"
)

func TestUnknownPlaceholdersAcceptsNamedClickURLFormats(t *testing.T) {
	texts := []string{
		"{{.ClickURL}}",
		`<a href="{{.ClickURL:path}}">x</a>`,
		`<a href="{{.ClickURL:invite}}">y</a>`,
		"{{.TrackingBaseURL}}/sso/{{.ClickToken}}",
	}
	if unknown := UnknownPlaceholders("", texts); len(unknown) != 0 {
		t.Fatalf("UnknownPlaceholders = %v, want none", unknown)
	}
	if unknown := UnknownPlaceholders("", []string{"{{.ClickURL:nope}}", "{{.Nope}}"}); !reflect.DeepEqual(unknown, []string{"Nope"}) {
		t.Fatalf("UnknownPlaceholders = %v, want [Nope]", unknown)
	}
	if got := ReferencedClickURLFormats(texts); !reflect.DeepEqual(got, []string{"invite", "path"}) {
		t.Fatalf("ReferencedClickURLFormats = %v", got)
	}
}
