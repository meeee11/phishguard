package dto

import "testing"

func TestJSONTextUnmarshal(t *testing.T) {
	var j JSONText
	if err := j.UnmarshalJSON([]byte(`{"a": 1}`)); err != nil || string(j) != `{"a":1}` {
		t.Fatalf("object: err=%v got=%q", err, j)
	}
	if err := j.UnmarshalJSON([]byte(`"[1,2]"`)); err != nil || string(j) != `[1,2]` {
		t.Fatalf("string: err=%v got=%q", err, j)
	}
	if err := j.UnmarshalJSON([]byte(`null`)); err == nil {
		t.Fatal("expected error for null")
	}
}
