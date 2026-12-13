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
	for _, want := range []string{"گروه نمونه", "آزمون نمونه", "سارا", "نیازمند بررسی", `action="/app/participants/groups/import"`, `action="/app/participants/groups/person"`, `action="/app/participants/groups/exam"`, `name="group" value="42"`, `name="_csrf" value="test-csrf-token"`, `data-participants-actions`, `data-participant-row`} {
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
