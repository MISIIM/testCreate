package auth

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
)

var errSignupClosed = errors.New("signup closed")

const (
	settingSignupOpen  = "signup_open"
	settingDefaultPlan = "default_plan"
	settingMaintenance = "maintenance"
)

type siteFlags struct {
	mu            sync.RWMutex
	signupOpen    bool
	maintenance   bool
	defaultPlan   string
}

func (s *Service) flags() *siteFlags {
	s.flagsOnce.Do(func() {
		s.site = &siteFlags{signupOpen: true, defaultPlan: "free"}
	})
	return s.site
}

// LoadSiteFlags reads operator toggles from key_value_settings.
func (s *Service) LoadSiteFlags(ctx context.Context) {
	f := s.flags()
	open, _ := s.DB.Setting(ctx, settingSignupOpen)
	maint, _ := s.DB.Setting(ctx, settingMaintenance)
	plan, _ := s.DB.Setting(ctx, settingDefaultPlan)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.signupOpen = open != "false"
	f.maintenance = maint == "true"
	if plan == "" {
		plan = "free"
	}
	f.defaultPlan = plan
}

// ApplySiteSetting updates a cached flag after the admin saves it.
func (s *Service) ApplySiteSetting(key, value string) {
	f := s.flags()
	f.mu.Lock()
	defer f.mu.Unlock()
	switch key {
	case settingSignupOpen:
		f.signupOpen = value != "false"
	case settingMaintenance:
		f.maintenance = value == "true"
	case settingDefaultPlan:
		if strings.TrimSpace(value) == "" {
			f.defaultPlan = "free"
		} else {
			f.defaultPlan = strings.TrimSpace(value)
		}
	}
}

func (s *Service) SignupOpen() bool {
	f := s.flags()
	f.mu.RLock()
	defer f.mu.RUnlock()
	return f.signupOpen
}

func (s *Service) Maintenance() bool {
	f := s.flags()
	f.mu.RLock()
	defer f.mu.RUnlock()
	return f.maintenance
}

func (s *Service) DefaultPlanCode() string {
	f := s.flags()
	f.mu.RLock()
	defer f.mu.RUnlock()
	if f.defaultPlan == "" {
		return "free"
	}
	return f.defaultPlan
}

// MaintenanceGate blocks customer and public traffic while the operator
// keeps /admin, login, health, and static assets available.
func (s *Service) MaintenanceGate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.Maintenance() {
			next.ServeHTTP(w, r)
			return
		}
		p := r.URL.Path
		switch {
		case p == "/healthz", p == "/readyz", p == "/logout":
			next.ServeHTTP(w, r)
			return
		case strings.HasPrefix(p, "/static/"), strings.HasPrefix(p, "/site-assets/"),
			strings.HasPrefix(p, "/login"), strings.HasPrefix(p, "/recovery"),
			strings.HasPrefix(p, "/admin"):
			next.ServeHTTP(w, r)
			return
		}
		if u := From(r.Context()); u != nil && u.IsSuper() {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Retry-After", "300")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`<!doctype html><html lang="fa" dir="rtl"><meta charset="utf-8"><title>تعمیرات</title><body style="font-family:sans-serif;padding:3rem;text-align:center"><h1>سامانه موقتاً در حال تعمیر است</h1><p>لطفاً کمی بعد دوباره تلاش کنید.</p><p><a href="/login">ورود مدیر</a></p></body></html>`))
	})
}
