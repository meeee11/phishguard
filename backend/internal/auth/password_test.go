package auth

import (
	"testing"
	"time"
)

func TestHashPasswordVerifiesOriginalOnly(t *testing.T) {
	hash, err := HashPassword("correct horse battery staple")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	if !VerifyPassword("correct horse battery staple", hash) || VerifyPassword("wrong password", hash) {
		t.Fatal("VerifyPassword mismatch")
	}
}

func TestVerifyDummyPasswordIsFullCost(t *testing.T) {
	hash, err := HashPassword("correct horse battery staple")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	measure := func(fn func()) time.Duration {
		start := time.Now()
		for i := 0; i < 3; i++ {
			fn()
		}
		return time.Since(start) / 3
	}
	real := measure(func() { VerifyPassword("wrong-password", hash) })
	dummy := measure(func() { VerifyDummyPassword("wrong-password") })
	if ratio := float64(dummy) / float64(real); dummy <= 0 || ratio < 0.25 || ratio > 4 {
		t.Fatalf("dummy verify ratio = %.2f (real=%v dummy=%v)", ratio, real, dummy)
	}
	if VerifyDummyPassword("correct horse battery staple") {
		t.Fatal("dummy hash must never verify")
	}
}
