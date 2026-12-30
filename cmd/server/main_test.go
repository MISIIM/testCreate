package main

import (
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/misiim/omegaform/internal/auth"
	"github.com/misiim/omegaform/internal/config"
	"github.com/misiim/omegaform/internal/httpx"
)

func TestAllowLargeRequestBody(t *testing.T) {
	for _, tc := range []struct {
		method, path string
		want         bool
	}{
		{http.MethodPost, "/admin/settings/branding", true},
		{http.MethodPost, "/admin/system/branding", true},
		{http.MethodPost, "/admin/media/upload", true},
		{http.MethodPost, "/app/participants/groups/import", true},
		{http.MethodPost, "/app/participants/groups/import/review", true},
		{http.MethodPost, "/app/participants/groups/import/commit", true},
		{http.MethodGet, "/app/participants/groups/import/review", false},
		{http.MethodPost, "/app/exams/42/questions", true},
		{http.MethodGet, "/admin/system/branding", false},
		{http.MethodPost, "/admin/system/support", false},
	} {
		r := httptest.NewRequest(tc.method, tc.path, nil)
		if got := allowLargeRequestBody(r); got != tc.want {
			t.Errorf("allowLargeRequestBody(%s %s) = %v, want %v", tc.method, tc.path, got, tc.want)
		}
	}
}

func TestGroupPreviewBodyHasOwnBound(t *testing.T) {
	h := limitGroupPreviewForm(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := io.ReadAll(r.Body); err != nil {
			http.Error(w, "too large", http.StatusRequestEntityTooLarge)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	for _, tc := range []struct {
		path string
		size int
		want int
	}{
		{"/app/participants/groups/import/review", 2 << 20, http.StatusNoContent},
		{"/app/participants/groups/import/commit", (12 << 20) + 1, http.StatusRequestEntityTooLarge},
	} {
		r := httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(strings.Repeat("x", tc.size)))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.want {
			t.Errorf("%s length %d: got %d want %d", tc.path, tc.size, w.Code, tc.want)
		}
	}
}

func TestGroupPreviewLimitBeforeCSRF(t *testing.T) {
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			http.Error(w, "invalid", http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	svc := &auth.Service{}
	var h http.Handler = svc.CSRF(next)
	h = limitGroupPreviewForm(h)
	h = httpx.BodyLimitWhen(1<<20, allowLargeRequestBody, 42<<20)(h)
	const token = "0123456789abcdef0123456789abcdef"
	for _, tc := range []struct {
		path, csrf string
		size, want int
	}{
		{"/app/participants/groups/import/review", token, 2 << 20, http.StatusNoContent},
		{"/app/participants/groups/import/review", "wrong", 2 << 20, http.StatusForbidden},
		{"/app/participants/groups/import/commit", token, 12 << 20, http.StatusForbidden},
		{"/app/participants/other", token, 2 << 20, http.StatusForbidden},
	} {
		body := "_csrf=" + tc.csrf + "&field=" + strings.Repeat("x", tc.size)
		r := httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.AddCookie(&http.Cookie{Name: "of_csrf", Value: token})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.want {
			t.Errorf("%s size %d: got %d want %d", tc.path, tc.size, w.Code, tc.want)
		}
	}
}

func TestTerminalAdminErrorsAreEnglish(t *testing.T) {
	t.Setenv("APP_ENV", "development")
	t.Setenv("DATABASE_URL", "postgres://unused")
	t.Setenv("DB_MAX_OPEN", "12")
	t.Setenv("OMEGAFORM_NEW_PASSWORD", "short")
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	if err := setPassword(log, "09121234567"); err == nil || !strings.Contains(err.Error(), "Password must be between 8 and 128 characters") {
		t.Fatalf("unexpected password error: %v", err)
	}
	if _, err := adminMobile("bad"); err == nil || !strings.Contains(err.Error(), "Invalid phone number") {
		t.Fatalf("unexpected phone error: %v", err)
	}
	if !strings.Contains(auth.ValidatePassword("short"), "رمز") {
		t.Fatal("website password validation must stay Persian")
	}
}

func TestOTPConfigurationFailsClosedOutsideDevelopment(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	for _, tc := range []struct {
		env                string
		exposed, sms, want bool
	}{
		{"production", true, true, false}, {"production", true, false, false}, {"production", false, true, false}, {"staging", true, true, false}, {"development", false, false, false},
	} {
		svc := auth.New(nil, logger, []byte("test"), false)
		configureOTP(svc, &config.Config{Env: tc.env, ExposeOTP: tc.exposed, SMSEnabled: tc.sms}, logger)
		if got := svc.OTPAvailable(); got != tc.want {
			t.Errorf("env=%s exposed=%t sms=%t got %t", tc.env, tc.exposed, tc.sms, got)
		}
		if tc.env != "development" && svc.ExposeOTP {
			t.Fatal("production OTP exposure")
		}
	}
}

func TestExamRateKeysSeparateAttemptsBehindSameIP(t *testing.T) {
	clientIP := func(*http.Request) string { return "192.0.2.1" }
	rate := httpx.NewRateLimiter(120, 40).Middleware(func(r *http.Request) string { return examRequestRateKey(r, clientIP) })
	handler := rate(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	request := func(token string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "/e/12345678/state", nil)
		r.SetPathValue("code", "12345678")
		if token != "" {
			r.AddCookie(&http.Cookie{Name: "of_att_12345678", Value: token})
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	for i := 0; i < 60; i++ {
		for n := 0; n < 3; n++ {
			token := fmt.Sprintf("participant-%d", i)
			if w := request(token); w.Code != http.StatusNoContent {
				t.Fatalf("shared IP participant %d rejected: %d", i, w.Code)
			}
		}
	}
	for i := 0; i < 40; i++ {
		if w := request("one-participant"); w.Code != http.StatusNoContent {
			t.Fatalf("unexpected limit at %d", i)
		}
	}
	if w := request("one-participant"); w.Code != http.StatusTooManyRequests {
		t.Fatalf("attempt not limited: %d", w.Code)
	}
	r := httptest.NewRequest("GET", "/e/12345678/state", nil)
	r.SetPathValue("code", "12345678")
	if got := examRequestRateKey(r, clientIP); got != "ip:192.0.2.1" {
		t.Fatalf("no-cookie key: %q", got)
	}
	r.AddCookie(&http.Cookie{Name: "of_att_12345678", Value: "secret-token"})
	if got := examRequestRateKey(r, clientIP); strings.Contains(got, "secret-token") || !strings.HasPrefix(got, "attempt:") {
		t.Fatalf("unsafe attempt key: %q", got)
	}
}

func TestSMSIRConfigurationAndDevelopmentFailClosed(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	for _, tc := range []struct {
		name               string
		cfg                config.Config
		available, exposed bool
	}{
		{"enabled with credentials", config.Config{Env: "production", SMSEnabled: true, SMSIRAPIKey: "key", SMSIRTemplateID: 123}, true, false},
		{"disabled despite credentials", config.Config{Env: "production", SMSIRAPIKey: "key", SMSIRTemplateID: 123}, false, false},
		{"invalid origin", config.Config{Env: "production", SMSEnabled: true, SMSIRAPIKey: "key", SMSIRTemplateID: 123, SMSIRBaseURL: "http://example.test"}, false, false},
		{"development missing credentials", config.Config{Env: "development", SMSEnabled: true}, false, false},
		{"development no SMS", config.Config{Env: "development"}, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := auth.New(nil, logger, []byte("test"), false)
			configureOTP(svc, &tc.cfg, logger)
			if svc.OTPAvailable() != tc.available || svc.ExposeOTP != tc.exposed {
				t.Errorf("available=%v exposed=%v", svc.OTPAvailable(), svc.ExposeOTP)
			}
		})
	}
}
