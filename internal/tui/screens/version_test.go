package screens

import "testing"

// A "v" prefix is only added to release numbers; placeholders and dev
// builds are shown as they are.
func TestFormatVersion(t *testing.T) {
	tests := []struct{ in, want string }{
		{"0.8.10", "v0.8.10"},
		{"v0.8.10", "v0.8.10"},
		{"dev", "dev"},
		{"-", "—"},
		{"—", "—"},
		{"", ""},
	}
	for _, tc := range tests {
		if got := FormatVersion(tc.in); got != tc.want {
			t.Errorf("FormatVersion(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
