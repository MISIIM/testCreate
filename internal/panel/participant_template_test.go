package panel

import (
	"net/http/httptest"
	"testing"

	"github.com/misiim/omegaform/internal/xlsxread"
)

func TestParticipantTemplateIsAUsableRosterWorkbook(t *testing.T) {
	recorder := httptest.NewRecorder()
	(&App{}).ParticipantTemplate(recorder, httptest.NewRequest("GET", "/app/participants/template.xlsx", nil))
	if recorder.Code != 200 {
		t.Fatalf("template status = %d", recorder.Code)
	}
	if got := recorder.Header().Get("Content-Type"); got != "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet" {
		t.Fatalf("unexpected content type %q", got)
	}
	rows, err := xlsxread.Read(recorder.Body.Bytes(), rosterMaxRows+1)
	if err != nil {
		t.Fatalf("sample workbook cannot be read: %v", err)
	}
	if len(rows) != 1 || len(rows[0]) != 4 {
		t.Fatalf("unexpected sample rows: %#v", rows)
	}
	rows = append(rows, []string{"آزمون نمونه", "09123456789", "sample-user", ""})
	draft, err := makeRosterDraft(rows, 1, 1, 1)
	if err != nil {
		t.Fatalf("sample headers are not accepted: %v", err)
	}
	if draft.NameCol != 0 || draft.MobileCol != 1 || draft.PasswordCol != 3 || defaultRosterLoginColumn(draft) != 2 {
		t.Fatalf("sample columns were not recognized: %#v", draft)
	}
}
