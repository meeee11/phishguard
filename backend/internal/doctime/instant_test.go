package doctime

import (
	"encoding/json"
	"testing"
	"time"
)

func TestInstantCodecsAndDates(t *testing.T) {
	ts := New(time.Date(2026, 3, 2, 17, 37, 4, 512000000, time.FixedZone("CST", 8*3600)))
	if ts.SQLiteDate() != "2026-03-02" || ts.Date() != "2026-03-02" {
		t.Fatalf("unexpected dates: sqlite=%q local=%q", ts.SQLiteDate(), ts.Date())
	}
	txt, err := ts.MarshalText()
	if err != nil {
		t.Fatalf("MarshalText: %v", err)
	}
	var got Instant
	if err := got.UnmarshalText(txt); err != nil || !got.Equal(ts) {
		t.Fatalf("UnmarshalText(%q): got=%v err=%v", txt, got, err)
	}
	raw, err := json.Marshal(ts)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	var fromJSON Instant
	if err := fromJSON.UnmarshalJSON(raw); err != nil || !fromJSON.Equal(ts) {
		t.Fatalf("UnmarshalJSON(%s): got=%v err=%v", raw, fromJSON, err)
	}
}
