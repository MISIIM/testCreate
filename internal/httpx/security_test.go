package httpx

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func TestSecurityAllowsBlobPreviewsOnlyForImages(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "https://example.test/app/exams/1/questions/new", nil)
	w := httptest.NewRecorder()
	Security(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})).ServeHTTP(w, r)
	if w.Code != http.StatusNoContent {
		t.Fatalf("unexpected response status: %d", w.Code)
	}
	directives := make(map[string][]string)
	for _, raw := range strings.Split(w.Header().Get("Content-Security-Policy"), ";") {
		fields := strings.Fields(raw)
		if len(fields) == 0 {
			continue
		}
		if _, exists := directives[fields[0]]; exists {
			t.Fatalf("duplicate CSP directive: %s", fields[0])
		}
		directives[fields[0]] = fields[1:]
	}
	want := map[string][]string{
		"default-src":     {"'self'"},
		"img-src":         {"'self'", "blob:", "data:"},
		"script-src":      {"'self'"},
		"connect-src":     {"'self'"},
		"style-src":       {"'self'", "'unsafe-inline'"},
		"font-src":        {"'self'"},
		"form-action":     {"'self'"},
		"frame-ancestors": {"'none'"},
		"base-uri":        {"'self'"},
	}
	if !reflect.DeepEqual(directives, want) {
		t.Fatalf("unexpected CSP directives: %#v", directives)
	}
	if got := w.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("unexpected nosniff header %q", got)
	}
	if got := w.Header().Get("Strict-Transport-Security"); !strings.Contains(got, "max-age=") {
		t.Fatalf("missing HTTPS transport security: %q", got)
	}
}
