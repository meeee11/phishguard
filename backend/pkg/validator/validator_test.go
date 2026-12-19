package validator

import (
	"context"
	"testing"

	"fishtool/pkg/i18n"
	"fishtool/pkg/msg"
)

func TestValidatorRulesAndChaining(t *testing.T) {
	var nilV *Validator
	if nilV.Errors() != nil || nilV.Has("x") {
		t.Fatal("nil validator must be safe")
	}

	v := New()
	v.Required("name", "Alice").MinLength("name", "Alice", 3).MaxLength("name", "Alice", 10).
		RequiredSlice("items", 2).Range("port", 8080, 1, 65535).Range("opt", 0, 0, 10).
		NonNegative("n", 0).MaxValue("m", 5, 5).NoSeparatorInItem("tags", []string{"a", "b"}).
		Email("email", "alice@example.com").Email("opt_email", "").
		OneOf("mode", "a", "a", "b").Pattern("digits", "123", `^\d+$`).
		Custom("c", func() string { return "" }).CustomKey("ck", "", nil).NoGarbledText("txt", "ok")
	if !v.Valid() {
		t.Fatalf("expected valid, got %#v", v.Errors())
	}

	bad := NewCtx(i18n.WithLang(context.Background(), i18n.EN))
	bad.Required("req", "   ").RequiredSlice("slice", 0).
		MinLength("pw", "ab", 5).MaxLength("pw", "abcdef", 3).
		Range("port", 0, 1, 65535).NonNegative("neg", -1).MaxValue("cap", 11, 10).
		NoSeparatorInItem("tags", []string{"a,b"}).Email("email", "bad@").
		OneOf("mode", "x", "a", "b").Pattern("pat", "abc", `^\d+$`).Pattern("badre", "a", `[`).
		Custom("c", func() string { return "err" }).
		CustomKey("ck", "validator.min_length", msg.Params{"min": 3}).
		NoGarbledText("garb", "bad\uFFFDtext")

	if bad.Valid() {
		t.Fatal("expected errors")
	}
	for _, f := range []string{"req", "slice", "pw", "port", "neg", "cap", "tags", "email", "mode", "pat", "badre", "c", "ck", "garb"} {
		if !bad.Has(f) {
			t.Errorf("missing expected error for field %q", f)
		}
	}
	if len(bad.Errors()["pw"]) != 2 {
		t.Fatalf("expected 2 errors on pw, got %v", bad.Errors()["pw"])
	}
}
