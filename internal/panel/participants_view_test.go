package panel

import (
	"bytes"
	"strings"
	"testing"

	"github.com/misiim/omegaform/web"
)

func renderParticipantsForTest(t *testing.T, data participantsPageData) string {
	t.Helper()
	var b bytes.Buffer
	err := web.NewRenderer().RenderLayout(&b, "panel", "participants", web.Page{
		Title: "شرکت‌کنندگان آزمون — OmegaForm",
		Path:  "/app/participants",
		CSRF:  "test-csrf-token",
		Data:  data,
	})
	if err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func TestParticipantsViewPreservesFormsAndExamContext(t *testing.T) {
	html := renderParticipantsForTest(t, participantsPageData{
		SelectedExam: 42,
		ActiveTab:    "excel",
		Exams:        []participantExamOption{{ID: 42, Title: "آزمون نمونه", Status: "published", Count: 1}},
		Entries:      []participantEntry{{Name: "سارا", Mobile: "09123456789", Username: "sara", Created: "۱۴۰۴/۰۱/۰۱"}},
	})
	for _, want := range []string{
		"آزمون نمونه", "منتشرشده", "سارا", "09123456789",
		`action="/app/participants/upload"`, `action="/app/participants/manual"`,
		`name="exam" value="42"`, `name="_csrf" value="test-csrf-token"`,
		"جایگزین فهرست فعلی", `data-participants-actions`, `data-participant-row`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("participants page missing %q", want)
		}
	}
	if strings.Index(html, `data-participant-row`) > strings.Index(html, `data-participants-actions`) {
		t.Error("the roster should precede the add forms")
	}
	// The add panel and both forms are visible without JavaScript.
	if strings.Contains(html, `data-participants-actions hidden`) || strings.Contains(html, `data-participants-panel="manual" hidden`) {
		t.Error("forms must remain available without JavaScript")
	}
}

func TestParticipantsViewEmptyAndValidationError(t *testing.T) {
	empty := renderParticipantsForTest(t, participantsPageData{})
	if !strings.Contains(empty, "هنوز آزمونی ندارید") || !strings.Contains(empty, `href="/app/exams/new"`) {
		t.Error("empty page should explain how to create an exam")
	}
	if strings.Contains(empty, `action="/app/participants/manual"`) {
		t.Error("cannot add participants without an exam")
	}

	html := renderParticipantsForTest(t, participantsPageData{
		SelectedExam: 7,
		ActiveTab:    "manual",
		Exams:        []participantExamOption{{ID: 7, Title: "آزمون", Status: "draft"}},
		Error:        "نام معتبر نیست",
		Values:       map[string]string{"name": "الف"},
	})
	for _, want := range []string{`data-auto-open="true"`, `aria-selected="true"`, "نام معتبر نیست", `value="الف"`} {
		if !strings.Contains(html, want) {
			t.Errorf("validation error page missing %q", want)
		}
	}
}
