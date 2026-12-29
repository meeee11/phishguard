package validator

import (
	"context"
	"testing"

	"phishguard/pkg/i18n"
	"phishguard/pkg/msg"
)

func TestValidatorRulesAndChaining(t *testing.T) {
	var nilV *Validator
	if nilV.Errors() != nil {
		t.Fatal("nil validator must be safe")
	}

	v := NewCtx(nil)
	v.Required("name", "Alice").MaxLength("name", "Alice", 10).
		RequiredSlice("items", 2).Range("port", 8080, 1, 65535).Range("opt", 0, 0, 10).
		NonNegative("n", 0).MaxValue("m", 5, 5).NoSeparatorInItem("tags", []string{"a", "b"}).
		Email("email", "alice@example.com").Email("opt_email", "").
		OneOf("mode", "a", "a", "b").
		Custom("c", func() string { return "" }).CustomKey("ck", "", nil).NoGarbledText("txt", "ok")
	if !v.Valid() {
		t.Fatalf("expected valid, got %#v", v.Errors())
	}

	bad := NewCtx(i18n.WithLang(context.Background(), i18n.EN))
	bad.Required("req", "   ").RequiredSlice("slice", 0).
		MaxLength("pw", "abcdef", 3).
		Range("port", 0, 1, 65535).NonNegative("neg", -1).MaxValue("cap", 11, 10).
		NoSeparatorInItem("tags", []string{"a,b"}).Email("email", "bad@").
		OneOf("mode", "x", "a", "b").
		Custom("c", func() string { return "err" }).
		CustomKey("ck", "validator.max_length", msg.Params{"max": 3}).
		NoGarbledText("garb", "bad\uFFFDtext")

	if bad.Valid() {
		t.Fatal("expected errors")
	}
	for _, f := range []string{"req", "slice", "pw", "port", "neg", "cap", "tags", "email", "mode", "c", "ck", "garb"} {
		if len(bad.Errors()[f]) == 0 {
			t.Errorf("missing expected error for field %q", f)
		}
	}
}
