package auth

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSiteFlagsDefaultsAndApply(t *testing.T) {
	s := &Service{}
	if !s.SignupOpen() || s.Maintenance() || s.DefaultPlanCode() != "free" {
		t.Fatalf("defaults: open=%v maint=%v plan=%s", s.SignupOpen(), s.Maintenance(), s.DefaultPlanCode())
	}
	s.ApplySiteSetting("signup_open", "false")
	s.ApplySiteSetting("maintenance", "true")
	s.ApplySiteSetting("default_plan", "trial")
	if s.SignupOpen() || !s.Maintenance() || s.DefaultPlanCode() != "trial" {
		t.Fatalf("applied: open=%v maint=%v plan=%s", s.SignupOpen(), s.Maintenance(), s.DefaultPlanCode())
	}
	s.ApplySiteSetting("default_plan", "")
	if s.DefaultPlanCode() != "free" {
		t.Fatalf("empty plan = %s", s.DefaultPlanCode())
	}
}

func TestMaintenanceGate(t *testing.T) {
	s := &Service{}
	s.ApplySiteSetting("maintenance", "true")
	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	h := s.MaintenanceGate(ok)
	for _, path := range []string{"/healthz", "/login", "/admin", "/static/x.css"} {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusNoContent {
			t.Errorf("%s = %d, want 204", path, w.Code)
		}
	}
	r := httptest.NewRequest(http.MethodGet, "/app", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("/app = %d", w.Code)
	}
}
