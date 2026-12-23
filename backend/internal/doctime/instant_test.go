package doctime

import (
	"encoding/json"
	"testing"
	"time"
)

func TestInstantCodecsAndDates(t *testing.T) {
	ts := New(time.Date(2026, 3, 2, 17, 37, 4, 512000000, time.FixedZone("CST", 8*3600)))
	if ts.Date() != "2026-03-02" {
		t.Fatalf("unexpected date: %q", ts.Date())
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
