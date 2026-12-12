package web

import "testing"

func TestSetSiteBrandingAllowsUnsetValues(t *testing.T) {
	SetSiteBranding("Test", "Description", "#2563eb")
	SetSiteBranding("", "", "")
	if got := siteName(); got != "Test" {
		t.Fatalf("empty name should retain existing value, got %q", got)
	}
	if got := siteDescription(); got != "" {
		t.Fatalf("empty description should clear, got %q", got)
	}
	if got := siteColor(); got != "#2563eb" {
		t.Fatalf("empty color should retain safe default, got %q", got)
	}
}
