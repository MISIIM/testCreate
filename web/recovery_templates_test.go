package web

import (
	"bytes"
	"strings"
	"testing"

	"github.com/misiim/omegaform/internal/auth"
)

func TestRecoveryTemplatesRenderAccessibleForms(t *testing.T) {
	r := NewRenderer()
	for _, tc := range []struct {
		layout, page string
		data         any
		user         any
		wants        []string
	}{
		{"layout", "account_recovery", auth.RecoveryData{SMSAvailable: true}, nil, []string{"action=\"/recovery\"", "/recovery/sms", "name=\"_csrf\"", "for=\"code\""}},
		{"layout", "account_recovery", auth.RecoveryData{SMS: true}, nil, []string{"/recovery/sms/send", "/recovery/sms/reset", "autocomplete=\"one-time-code\""}},
		{"panel", "account_security", auth.RecoveryData{Codes: []string{"sample-code"}, Batch: "sample-batch"}, &auth.User{ID: 1, FullName: "Test"}, []string{"sample-code", "/app/security/confirm", "name=\"saved\"", "name=\"_csrf\""}},
	} {
		var b bytes.Buffer
		if err := r.RenderLayout(&b, tc.layout, tc.page, Page{Title: "Recovery", Path: "/app/security", Data: tc.data, User: tc.user, CSRF: "csrf-token"}); err != nil {
			t.Fatalf("%s: %v", tc.page, err)
		}
		for _, want := range tc.wants {
			if !strings.Contains(b.String(), want) {
				t.Errorf("%s missing %q", tc.page, want)
			}
		}
	}
}
