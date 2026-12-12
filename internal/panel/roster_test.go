package panel

import (
	"testing"
	"time"

	"github.com/misiim/omegaform/internal/auth"
)

func TestNormalizeRosterHeaders(t *testing.T) {
	cases := map[string]string{
		"نام و نام خانوادگی": "name",
		"نام خانوادگی":       "last_name",
		"نام":                "first_name",
		"موبایل":             "mobile",
		"کد ملی":             "identifier",
		"رمز عبور":           "password",
	}
	for input, want := range cases {
		if got := normalizeHeader(input); got != want {
			t.Errorf("normalizeHeader(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestDefaultRosterLoginPrefersUsernameOverMobile(t *testing.T) {
	d, err := makeRosterDraft([][]string{{"name", "mobile", "username", "password"}, {"A Person", "09120000000", "learner-1", "secret"}}, 1, 2, 3)
	if err != nil {
		t.Fatal(err)
	}
	want := 2
	if got := defaultRosterLoginColumn(d); got != want {
		t.Fatalf("default login column = %d, want %d", got, want)
	}
}

func TestRosterPreviewUsesChosenLoginColumnAndDetectsDuplicates(t *testing.T) {
	d, err := makeRosterDraft([][]string{
		{"name", "mobile", "student code", "password"},
		{"Leila Test", "09120000001", "ST-001", "pass-one"},
		{"Sara Test", "09120000002", "ST-001", ""},
	}, 4, 8, 12)
	if err != nil {
		t.Fatal(err)
	}
	loginCol := -1
	for _, h := range d.Headers {
		if h.Label == "student code" {
			loginCol = h.Index
		}
	}
	if loginCol < 0 {
		t.Fatal("login column not available")
	}
	reviewRosterDraft(d, loginCol)
	if d.SelectedCol != loginCol || d.Errors != 1 || len(d.Preview) != 2 {
		t.Fatalf("unexpected preview: reviewed=%v col=%d errors=%d rows=%d", d.Reviewed, d.SelectedCol, d.Errors, len(d.Preview))
	}
	if d.Preview[0].Problem != "" || d.Preview[1].Problem == "" {
		t.Fatalf("duplicate not identified correctly: %+v", d.Preview)
	}
}

func TestRosterPreviewReportsInvalidRowsBeforeCommit(t *testing.T) {
	d, err := makeRosterDraft([][]string{
		{"name", "mobile", "username"},
		{"", "invalid", "x"},
		{"Valid Name", "09120000002", "user-2"},
	}, 1, 2, 3)
	if err != nil {
		t.Fatal(err)
	}
	reviewRosterDraft(d, 2)
	if d.Errors != 1 || d.Preview[0].Problem == "" || d.Preview[1].Problem != "" {
		t.Fatalf("unexpected invalid-row preview: %+v (errors=%d)", d.Preview, d.Errors)
	}
}

func TestCSVFormulaCellsAreEscaped(t *testing.T) {
	for _, input := range []string{"=1+1", "+SUM(A1:A2)", "-1+2", "@SUM(1,2)", "\t=1"} {
		if got := csvSafeCell(input); got[0] != '\'' {
			t.Errorf("csvSafeCell(%q) = %q, expected apostrophe prefix", input, got)
		}
	}
	if got := csvSafeCell("ordinary text"); got != "ordinary text" {
		t.Fatalf("unexpected mutation: %q", got)
	}
}

func TestRosterDraftIsBoundToUserExamAndExpiry(t *testing.T) {
	d := &rosterDraft{UserID: 7, TenantID: 3, ExamID: 11, Expires: time.Now().Add(time.Minute)}
	if !saveRosterDraft(d) {
		t.Fatal("could not save test draft")
	}
	if getRosterDraft(d.Token, &auth.User{ID: 7, TenantID: 3}, 11) == nil {
		t.Fatal("expected bound draft")
	}
	if getRosterDraft(d.Token, &auth.User{ID: 8, TenantID: 3}, 11) != nil {
		t.Fatal("draft leaked across users")
	}
	if getRosterDraft(d.Token, &auth.User{ID: 7, TenantID: 3}, 12) != nil {
		t.Fatal("draft leaked across exams")
	}
	rosterDrafts.Lock()
	delete(rosterDrafts.items, d.Token)
	rosterDrafts.Unlock()
}
