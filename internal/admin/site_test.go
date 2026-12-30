package admin

import "testing"

func TestClampInt(t *testing.T) {
	if got := clampInt(0, 1, 10); got != 1 {
		t.Fatalf("low = %d", got)
	}
	if got := clampInt(99, 1, 10); got != 10 {
		t.Fatalf("high = %d", got)
	}
	if got := clampInt(5, 1, 10); got != 5 {
		t.Fatalf("mid = %d", got)
	}
}
