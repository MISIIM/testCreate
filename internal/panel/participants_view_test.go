package panel

import (
	"bytes"
	"github.com/misiim/omegaform/web"
	"strings"
	"testing"
)

func TestGroupsViewPreservesContextAndForms(t *testing.T) {
	var b bytes.Buffer
	data := groupsPageData{Selected: 42, SelectedName: "گروه نمونه", Groups: []groupItem{{ID: 42, Name: "گروه نمونه", Count: 1}}, People: []groupPerson{{ID: 5, Name: "سارا", Mobile: "09123456789", Identifier: "sara", Review: true}}, Exams: []groupExam{{ID: 9, Title: "آزمون نمونه", Status: "published", Attached: true}}}
	if err := web.NewRenderer().RenderLayout(&b, "panel", "groups", web.Page{Title: "گروه", Path: "/app/participants", CSRF: "test-csrf-token", Data: data}); err != nil {
		t.Fatal(err)
	}
	html := b.String()
	for _, want := range []string{"گروه نمونه", "سارا", "نیازمند بررسی", `action="/app/participants/groups/import"`, `action="/app/participants/groups/person"`, `action="/app/participants/groups/rename"`, `action="/app/participants/groups/delete"`, `action="/app/participants/groups/person/edit"`, `name="group" value="42"`, `name="_csrf" value="test-csrf-token"`, `data-participants-actions`, `data-participant-row`} {
		if !strings.Contains(html, want) {
			t.Errorf("missing %q", want)
		}
	}
	if strings.Contains(html, `data-participants-actions hidden`) || strings.Contains(html, `data-participants-panel="manual" hidden`) {
		t.Error("forms must remain available without JavaScript")
	}
}
func TestParticipantsExamViewReadOnly(t *testing.T) {
	var b bytes.Buffer
	if err := web.NewRenderer().RenderLayout(&b, "panel", "participants", web.Page{Data: participantsPageData{SelectedExam: 7, Exams: []participantExamOption{{ID: 7, Title: "آزمون"}}}}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(b.String(), `action="/app/participants/upload"`) || strings.Contains(b.String(), `action="/app/participants/manual"`) {
		t.Fatal("legacy destructive forms must not be shown")
	}
}

func TestExamGroupsViewProvidesConnectionAndManualSync(t *testing.T) {
	var b bytes.Buffer
	data := participantsPageData{SelectedExam: 7, ExamStarted: true, Exams: []participantExamOption{{ID: 7, Title: "نمونه"}}, Groups: []examGroupOption{{ID: 2, Name: "گروه تست", Attached: true}}}
	if err := web.NewRenderer().RenderLayout(&b, "panel", "participants", web.Page{CSRF: "token", Data: data}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"گروه تست", `action="/app/participants/groups/exam"`, `name="force"`, `name="return_to" value="exam"`} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("missing %q", want)
		}
	}
}

func TestGroupManagementShowsConnectedExamsAndAccessibleFallback(t *testing.T) {
	render := func(data groupsPageData) string {
		t.Helper()
		var b bytes.Buffer
		if err := web.NewRenderer().RenderLayout(&b, "panel", "groups", web.Page{CSRF: "test-csrf-token", Data: data}); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}
	data := groupsPageData{Selected: 42, SelectedName: "گروه نمونه", Groups: []groupItem{{ID: 42, Name: "گروه نمونه"}}, Exams: []groupExam{{ID: 7, Title: "آزمون متصل", Attached: true, Started: true}, {ID: 8, Title: "آزمون دیگر", Attached: false}}, ExamsVersion: "7,"}
	html := render(data)
	for _, want := range []string{`data-group-management-tabs hidden`, `aria-controls="group-panel-rename"`, `aria-controls="group-panel-delete"`, `name="group-management" data-group-action="rename"`, `name="group-management" data-group-action="delete"`, `name="exams_version" value="7,"`, `name="_csrf" value="test-csrf-token"`, `آزمون متصل (شروع‌شده)`, `name="confirm" required`} {
		if !strings.Contains(html, want) {
			t.Errorf("missing %q", want)
		}
	}
	if strings.Contains(html, "آزمون دیگر") || strings.Contains(html, "آزمونی متصل نیست") {
		t.Fatal("unattached or empty exam indicator rendered")
	}
	data.Exams = nil
	if html = render(data); !strings.Contains(html, "آزمونی متصل نیست") {
		t.Fatal("empty exam list is not explained")
	}
}
