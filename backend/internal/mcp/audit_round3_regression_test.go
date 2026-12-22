package mcp

import "testing"

// R3-05: detectDuplicateFoldedKey must catch Unicode SimpleFold collisions (matching encoding/json).
func TestDetectDuplicateFoldedKeyCatchesUnicodeSimpleFold(t *testing.T) {
	// U+017F (Latin Small Letter Long S) folds to 's'/'S' under unicode.SimpleFold.
	body := map[string]any{
		"scheduled_at":  "",
		"\u017fcheduled_at": "2026-12-31T00:00:00Z",
	}
	if bad, found := detectDuplicateFoldedKey(body); !found || bad == "" {
		t.Fatalf("expected Unicode SimpleFold duplicate key to be rejected, got (%q, %v)", bad, found)
	}
	if v, ok := bodyFieldFold(body, "scheduled_at"); !ok || v != "2026-12-31T00:00:00Z" {
		t.Fatalf("bodyFieldFold did not pick last UTF-8 folded key: (%v, %v)", v, ok)
	}
}
