package web

import (
	"bytes"
	"regexp"
	"strings"
	"testing"

	"github.com/misiim/omegaform/internal/auth"
)

func TestExamsNavigationMarksCurrentSection(t *testing.T) {
	r := NewRenderer()
	examsLink := regexp.MustCompile(`<a href="/app/exams"[^>]*>`)
	for _, tc := range []struct {
		path    string
		active  bool
		current string
	}{
		{"/app/exams", true, "page"},
		{"/app/exams/new", true, "location"},
		{"/app/exams/42", true, "location"},
		{"/app/exams/42/questions/new", true, "location"},
		{"/app/exams/42/questions/7/image-description", true, "location"},
		{"/app/exams/42/results", true, "location"},
		{"/app/exams/42/results.csv", true, "location"},
		{"/app/exams/", true, "location"},
		{"/app/exams-old", false, ""},
		{"/app/exams2", false, ""},
		{"/app/participants/exams", false, ""},
		{"/app", false, ""},
		{"/app/members", false, ""},
		{"/app/security", false, ""},
	} {
		t.Run(tc.path, func(t *testing.T) {
			var b bytes.Buffer
			user := &auth.User{ID: 1, FullName: "Test", WorkspaceRole: "owner"}
			if err := r.RenderLayout(&b, "panel", "account_security", Page{Path: tc.path, User: user, Data: auth.RecoveryData{}}); err != nil {
				t.Fatal(err)
			}
			link := examsLink.FindString(b.String())
			if link == "" {
				t.Fatal("exams navigation link not rendered")
			}
			if got := strings.Contains(link, "is-active"); got != tc.active {
				t.Errorf("active = %v, want %v: %s", got, tc.active, link)
			}
			if tc.current == "" {
				if strings.Contains(link, "aria-current=") {
					t.Errorf("unrelated page has current section: %s", link)
				}
			} else if !strings.Contains(link, `aria-current="`+tc.current+`"`) {
				t.Errorf("expected aria-current=%q: %s", tc.current, link)
			}

			parts := strings.SplitN(b.String(), `<nav class="p-nav"`, 2)
			if len(parts) != 2 {
				t.Fatal("panel navigation not rendered")
			}
			nav := strings.SplitN(parts[1], `</nav>`, 2)[0]
			wantCurrent := 1
			if tc.path == "/app/exams-old" || tc.path == "/app/exams2" {
				wantCurrent = 0
			}
			if got := strings.Count(nav, `aria-current=`); got != wantCurrent {
				t.Errorf("navigation has %d current items, want %d", got, wantCurrent)
			}
		})
	}
}
