package logutil

import "testing"

func TestDefaultLoggerRoundTrip(t *testing.T) {
	prev := Default()
	defer SetDefault(prev)
	w, err := NewRotatingWriter(t.TempDir(), "test", 1)
	if err != nil {
		t.Fatalf("NewRotatingWriter: %v", err)
	}
	defer w.Close()
	l := New(INFO, w)
	SetDefault(l)
	if Default() != l {
		t.Fatal("Default did not return installed logger")
	}
}
