package config

import "testing"

// R3-27: ValidateAdminPath must reject dot-segment paths /. and /.. alongside /.
func TestValidateAdminPathRejectsDotSegments(t *testing.T) {
	for _, bad := range []string{"/", "/.", "/.."} {
		if err := ValidateAdminPath(bad); err == nil {
			t.Errorf("ValidateAdminPath(%q) = nil, want error", bad)
		}
	}
	if err := ValidateAdminPath("/manage-a1b2"); err != nil {
		t.Errorf("ValidateAdminPath valid path failed: %v", err)
	}
}
