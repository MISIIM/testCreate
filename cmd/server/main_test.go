package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestAllowLargeRequestBody(t *testing.T) {
	for _, tc := range []struct {
		method, path string
		want         bool
	}{
		{http.MethodPost, "/admin/system/branding", true},
		{http.MethodPost, "/admin/media/upload", true},
		{http.MethodPost, "/app/participants/groups/import", true},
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
