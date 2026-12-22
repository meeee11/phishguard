package secret

import (
	"regexp"
	"testing"
)

func TestCodeBase62(t *testing.T) {
	re := regexp.MustCompile(`^[0-9A-Za-z]{20}$`)
	seen := map[string]bool{}
	for i := 0; i < 64; i++ {
		code, err := Code(20)
		if err != nil {
			t.Fatal(err)
		}
		if !re.MatchString(code) {
			t.Fatalf("Code(20) = %q, want 20 base62 chars", code)
		}
		if seen[code] {
			t.Fatalf("duplicate code %q", code)
		}
		seen[code] = true
	}
	if _, err := Code(4); err == nil {
		t.Fatal("Code(4) should fail")
	}
	if _, err := Code(129); err == nil {
		t.Fatal("Code(129) should fail")
	}
	if long, err := Code(128); err != nil || len(long) != 128 {
		t.Fatalf("Code(128) = (%d, %v)", len(long), err)
	}
}

func BenchmarkCode20(b *testing.B) {
	for i := 0; i < b.N; i++ {
		if _, err := Code(20); err != nil {
			b.Fatal(err)
		}
	}
}
