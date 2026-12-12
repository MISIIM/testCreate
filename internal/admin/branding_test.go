package admin

import "testing"

func TestHasWhiteTextContrast(t *testing.T) {
	for _, tc := range []struct {
		color string
		want  bool
	}{
		{"#2563eb", true},
		{"#1d4ed8", true},
		{"#00ffff", false},
		{"#ffffff", false},
	} {
		if got := hasWhiteTextContrast(tc.color); got != tc.want {
			t.Errorf("hasWhiteTextContrast(%q) = %v, want %v", tc.color, got, tc.want)
		}
	}
}
