package panel

import (
	"bytes"
	"errors"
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
	if err := web.NewRenderer().RenderLayout(&b, "panel", "participants", web.Page{Data: participantsPageData{SelectedExam: 7, SelectedOption: &participantExamOption{ID: 7, Title: "آزمون"}, Exams: []participantExamOption{{ID: 7, Title: "آزمون"}}}}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(b.String(), `action="/app/participants/upload"`) || strings.Contains(b.String(), `action="/app/participants/manual"`) {
		t.Fatal("legacy destructive forms must not be shown")
	}
}

func TestExamGroupsViewProvidesConnectionAndManualSync(t *testing.T) {
	var b bytes.Buffer
	data := participantsPageData{SelectedExam: 7, SelectedOption: &participantExamOption{ID: 7, Title: "نمونه"}, ExamStarted: true, Exams: []participantExamOption{{ID: 7, Title: "نمونه"}}, Groups: []examGroupOption{{ID: 2, Name: "گروه تست", Attached: true}}}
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

func TestExamConnectionViewsExplainActualAccessAndRequireConsent(t *testing.T) {
	render := func(started bool, mode string, count int) string {
		t.Helper()
		var b bytes.Buffer
		data := participantsPageData{SelectedExam: 7, SelectedOption: &participantExamOption{ID: 7, Title: "آزمون الف", AccessMode: mode}, ExamStarted: started, ConnectedCount: count, RosterDiffers: started, Groups: []examGroupOption{{ID: 2, Name: "گروه الف"}, {ID: 3, Name: "گروه ب", Attached: true}}}
		if err := web.NewRenderer().RenderLayout(&b, "panel", "participants", web.Page{CSRF: "token", Data: data}); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}
	openFuture := render(false, "open", 1)
	for _, want := range []string{`دسترسی فعلی</span><strong>آزاد`, `name="confirm_access" required`, `حتی اگر گروه خالی باشد`, `aria-label="اتصال گروه گروه الف به آزمون آزمون الف"`, `aria-label="قطع اتصال گروه گروه ب از آزمون آزمون الف"`, `name="seen_started" value="0"`} {
		if !strings.Contains(openFuture, want) {
			t.Errorf("future open missing %q", want)
		}
	}
	if strings.Contains(openFuture, `name="force"`) {
		t.Fatal("future exam offered manual sync")
	}
	restricted := render(false, "password", 1)
	if !strings.Contains(restricted, `دسترسی فعلی</span><strong>فهرست مجاز با رمز`) || strings.Contains(restricted, `name="confirm_access"`) {
		t.Fatal("restricted future form requested unnecessary access consent")
	}
	started := render(true, "", 1)
	for _, want := range []string{`دسترسی فعلی آزاد است و صرف اتصال گروه آن را محدود نمی‌کند`, `data-roster-differs`, `name="confirm_access" required`, `name="force" required`, `name="seen_started" value="1"`, `اتصال‌های قبلاً تغییرکرده باقی می‌مانند`} {
		if !strings.Contains(started, want) {
			t.Errorf("started open missing %q", want)
		}
	}
	if strings.Contains(render(true, "open", 0), `name="confirm_access"`) {
		t.Fatal("no groups cannot restrict access via sync")
	}
}

func TestConnectionErrorMessagesDistinguishUncertainOutcomes(t *testing.T) {
	unknown := connectionOperationErrorMessage(errors.New("lost commit response"), "sync")
	if !strings.Contains(unknown, "نتیجه عملیات مشخص نیست") || strings.Contains(unknown, "انجام نشد") {
		t.Fatal("unknown commit outcome was described as failure")
	}
	known := connectionOperationErrorMessage(errGroupFull, "sync")
	if !strings.Contains(known, "همگام‌سازی انجام نشد") || !strings.Contains(known, "تغییرات قبلی اتصال گروه‌ها حفظ شده‌اند") {
		t.Fatal("known validation error is unclear")
	}
}

func TestConnectionWarningStages(t *testing.T) {
	render := func(started, differs bool, mode string, count int) string {
		t.Helper()
		var b bytes.Buffer
		data := participantsPageData{SelectedExam: 7, SelectedOption: &participantExamOption{ID: 7, Title: "آزمون", AccessMode: mode}, ExamStarted: started, RosterDiffers: differs, ConnectedCount: count, Groups: []examGroupOption{{ID: 2, Name: "گروه الف"}, {ID: 3, Name: "گروه ب", Attached: true}}}
		if err := web.NewRenderer().RenderLayout(&b, "panel", "participants", web.Page{Data: data}); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}
	form := func(html, class string) string {
		t.Helper()
		start := strings.Index(html, `class="`+class+`"`)
		if start < 0 {
			t.Fatalf("missing form %s", class)
		}
		end := strings.Index(html[start:], "</form>")
		if end < 0 {
			t.Fatalf("missing form end %s", class)
		}
		return html[start : start+end]
	}
	for _, tc := range []struct {
		started, differs     bool
		mode                 string
		count                int
		attach, detach, sync bool
	}{
		{false, false, "open", 2, true, true, false},
		{false, false, "open", 1, true, false, false},
		{false, false, "password", 2, false, false, false},
		{true, true, "open", 1, false, false, true},
		{true, false, "open", 0, false, false, false},
		{true, true, "password", 1, false, false, false},
	} {
		html := render(tc.started, tc.differs, tc.mode, tc.count)
		if strings.Contains(html, `data-roster-differs`) != (tc.started && tc.differs) {
			t.Errorf("difference indicator: %+v", tc)
		}
		for _, check := range []struct {
			class string
			want  bool
		}{{"exam-group-attach-form", tc.attach}, {"p-form exam-group-detach-form", tc.detach}} {
			f := form(html, check.class)
			if strings.Contains(f, `name="confirm_access" required`) != check.want {
				t.Errorf("%s consent: %+v", check.class, tc)
			}
		}
		detach := form(html, "p-form exam-group-detach-form")
		for _, text := range []string{"گروه ب", "حساب‌ها و نتایج", "قطع آخرین گروه آزمون را عمومی نمی‌کند", `name="confirm_detach" required`} {
			if !strings.Contains(detach, text) {
				t.Errorf("detach missing %q: %+v", text, tc)
			}
		}
		if tc.started {
			if !strings.Contains(detach, "فهرست و دسترسی خودکار تغییر نمی‌کنند") {
				t.Error("started detach effect missing")
			}
			sync := form(html, "p-form exam-sync-form")
			if strings.Contains(sync, `name="confirm_access" required`) != tc.sync || !strings.Contains(sync, `name="force" required`) {
				t.Errorf("sync consent: %+v", tc)
			}
		} else if !strings.Contains(detach, "اعضای مشترک باقی می‌مانند") {
			t.Error("future detach shared members warning missing")
		}
	}
}

func TestGroupOperationWarningsKeepConsequences(t *testing.T) {
	var b bytes.Buffer
	data := groupsPageData{Selected: 42, SelectedName: "گروه نمونه", Groups: []groupItem{{ID: 42, Name: "گروه نمونه"}}, People: []groupPerson{{ID: 5, Name: "سارا"}}}
	if err := web.NewRenderer().RenderLayout(&b, "panel", "groups", web.Page{Data: data}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"فهرست آزمون‌های شروع‌شده، حساب‌ها و نتایج حفظ می‌شوند", "قطع آخرین گروه آزمون را عمومی نمی‌کند", "فهرست مجاز با رمز", `id="group-remove-description"`, `name="confirm" required`} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("group page missing %q", want)
		}
	}
}

func TestGroupReviewWarningsExplainAccessChange(t *testing.T) {
	for _, tc := range []struct {
		template string
		data     any
	}{
		{"group_bulk", groupBulkPage{Group: 1, Operation: "edit"}},
		{"group_bulk", groupBulkPage{Group: 1, Operation: "remove"}},
		{"group_preview", groupPreviewData{GroupID: 1}},
	} {
		var b bytes.Buffer
		if err := web.NewRenderer().RenderLayout(&b, "panel", tc.template, web.Page{Data: tc.data}); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(b.String(), "فهرست مجاز با رمز") || !strings.Contains(b.String(), "آزمون‌های آینده") {
			t.Errorf("%s missing access effect", tc.template)
		}
	}
}
