package panel

import (
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/misiim/omegaform/internal/auth"
	"github.com/misiim/omegaform/internal/db"
	"github.com/misiim/omegaform/web"
)

func TestValidateSchedule(t *testing.T) {
	cases := []struct {
		sd, st, ed, et   string
		startBad, endBad bool
	}{
		{"۱۴۰۴/۰۹/۱۲", "۰۹:۳۰", "۱۴۰۴/۰۹/۱۳", "۱۰:۰۰", false, false},
		{"invalid", "۰۹:۳۰", "۱۴۰۴/۰۹/۱۳", "۱۰:۰۰", true, false},
		{"۱۴۰۴/۰۹/۱۲", "", "۱۴۰۴/۰۹/۱۳", "۱۰:۰۰", true, false},
		{"۱۴۰۴/۰۹/۱۲", "۰۹:۳۰", "۱۴۰۴/۰۹/۱۲", "۰۹:۳۰", false, true},
		{"invalid", "bad", "invalid", "bad", true, true},
	}
	for _, tc := range cases {
		_, _, errs := validateSchedule(tc.sd, tc.st, "", tc.ed, tc.et, "")
		if errs.Has("starts") != tc.startBad || errs.Has("ends") != tc.endBad {
			t.Errorf("%+v: %+v", tc, errs)
		}
	}
	if _, err := parseWhen("", "", "2026-01-01T12:00"); err != nil {
		t.Fatalf("legacy datetime: %v", err)
	}
}

func inputTag(t *testing.T, html, attr, value string) string {
	t.Helper()
	rx := regexp.MustCompile(`<input\b[^>]*\b` + regexp.QuoteMeta(attr) + `="` + regexp.QuoteMeta(value) + `"[^>]*>`)
	tag := rx.FindString(html)
	if tag == "" {
		t.Fatalf("missing input %s=%s", attr, value)
	}
	return tag
}

func TestExamScheduleAndOptionsIntegration(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	d, err := db.Open(dsn, 8, 4, "exam_app")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	var xid, tenant, other, userID int64
	must(d.SQL().QueryRow(`SELECT txid_current()`).Scan(&xid))
	must(d.SQL().QueryRow(`INSERT INTO users(full_name,mobile) VALUES('test',$1) RETURNING id`, fmt.Sprintf("schedule-user-%d", xid)).Scan(&userID))
	defer d.SQL().Exec(`DELETE FROM users WHERE id=$1`, userID)
	must(d.SQL().QueryRow(`INSERT INTO tenants(name,slug,plan_id) VALUES('schedule',$1,(SELECT id FROM plans WHERE code='free')) RETURNING id`, fmt.Sprintf("schedule-%d", xid)).Scan(&tenant))
	defer d.SQL().Exec(`DELETE FROM tenants WHERE id=$1`, tenant)
	must(d.SQL().QueryRow(`INSERT INTO tenants(name,slug,plan_id) VALUES('other',$1,(SELECT id FROM plans WHERE code='free')) RETURNING id`, fmt.Sprintf("schedule-other-%d", xid)).Scan(&other))
	defer d.SQL().Exec(`DELETE FROM tenants WHERE id=$1`, other)
	app := &App{DB: d, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), R: web.NewRenderer()}
	owner := &auth.User{ID: userID, TenantID: tenant, WorkspaceRole: "owner"}
	request := func(u *auth.User, method, path string, v url.Values, id int64, handler func(http.ResponseWriter, *http.Request)) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(v.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if id != 0 {
			r.SetPathValue("id", strconv.FormatInt(id, 10))
		}
		r = r.WithContext(auth.WithUser(r.Context(), u))
		w := httptest.NewRecorder()
		handler(w, r)
		return w
	}
	get := request(owner, "GET", "/app/exams/new", nil, 0, app.NewExamForm)
	if get.Code != 200 {
		t.Fatalf("new form: %d", get.Code)
	}
	for _, section := range []string{"access", "questions", "monitor"} {
		if !strings.Contains(get.Body.String(), `data-setting="`+section+`"`) || !strings.Contains(get.Body.String(), `data-summary="`+section+`"`) {
			t.Fatalf("missing collapsed section or summary: %s", section)
		}
	}
	if !strings.Contains(get.Body.String(), `data-exam-review hidden`) || !strings.Contains(get.Body.String(), `<noscript>`) {
		t.Fatal("review must progressively enhance the usable server form")
	}
	for _, name := range []string{"show_result", "shuffle"} {
		if !strings.Contains(inputTag(t, get.Body.String(), "name", name), "checked") {
			t.Fatalf("%s not enabled by default", name)
		}
	}
	for _, id := range []string{"starts_date", "starts_time", "ends_date", "ends_time"} {
		h := get.Body.String()
		if !strings.Contains(h, `<label for="`+id+`">`) || !strings.Contains(inputTag(t, h, "id", id), `aria-describedby="exam-schedule-hint"`) {
			t.Errorf("missing label or hint: %s", id)
		}
	}
	v := url.Values{"title": {"Example exam"}, "description": {"keep text"}, "duration_minutes": {"45"}, "negative_ratio": {"0.5"}, "access_mode": {"password"}, "starts_date": {"invalid"}, "starts_time": {"09:30"}, "ends_date": {"1404/09/12"}, "ends_time": {"bad"}, "exam_options_present": {"1"}, "one_attempt_only": {"on"}}
	failed := request(owner, "POST", "/app/exams", v, 0, app.CreateExam)
	if failed.Code != 200 {
		t.Fatalf("invalid create %d", failed.Code)
	}
	h := failed.Body.String()
	for _, pair := range [][2]string{{"starts_date", "starts"}, {"starts_time", "starts"}, {"ends_date", "ends"}, {"ends_time", "ends"}} {
		tag := inputTag(t, h, "id", pair[0])
		if !strings.Contains(tag, `aria-invalid="true"`) || !strings.Contains(tag, `aria-describedby="exam-schedule-hint `+pair[1]+`-err"`) || !strings.Contains(h, `id="`+pair[1]+`-err"`) {
			t.Errorf("missing error relation %s: %s", pair[0], tag)
		}
	}
	for _, name := range []string{"show_result", "shuffle"} {
		if strings.Contains(inputTag(t, h, "name", name), "checked") {
			t.Errorf("%s checked on failed form", name)
		}
	}
	if !strings.Contains(inputTag(t, h, "name", "one_attempt_only"), "checked") || !strings.Contains(h, `value="invalid"`) || !strings.Contains(h, "keep text") || !strings.Contains(h, `value="password" selected`) {
		t.Fatal("submitted values not retained")
	}
	// Server validation opens the affected collapsed sections and retains the
	// submitted choices, even when client-side validation is unavailable.
	v.Set("allow_back", "invalid")
	v.Set("monitor_mode", "terminate")
	v.Set("monitor_limit", "-1")
	invalidSettings := request(owner, "POST", "/app/exams", v, 0, app.CreateExam)
	settingsHTML := invalidSettings.Body.String()
	for _, section := range []string{"questions", "monitor"} {
		if !strings.Contains(settingsHTML, `data-setting="`+section+`" open`) {
			t.Errorf("section %s was not opened after server validation", section)
		}
	}
	if !strings.Contains(inputTag(t, settingsHTML, "id", "monitor-limit"), `value="-1"`) || !strings.Contains(settingsHTML, `id="monitor-err"`) || !strings.Contains(settingsHTML, `id="allow-back-err"`) || !strings.Contains(settingsHTML, "keep text") {
		t.Fatal("settings error messages or submitted data were lost")
	}
	v.Set("allow_back", "no")
	v.Set("monitor_mode", "terminate")
	v.Set("monitor_limit", "0")
	v.Set("starts_date", "1404/09/12")
	v.Set("ends_date", "1404/09/13")
	v.Set("ends_time", "10:00")
	created := request(owner, "POST", "/app/exams", v, 0, app.CreateExam)
	if created.Code != 303 {
		t.Fatalf("create %d: %s", created.Code, created.Body.String())
	}
	var exam int64
	var show, shuffle, one bool
	must(d.SQL().QueryRow(`SELECT id,(settings->>'show_result')::boolean,(settings->>'shuffle')::boolean,(settings->>'one_attempt_only')::boolean FROM exams WHERE tenant_id=$1`, tenant).Scan(&exam, &show, &shuffle, &one))
	if show || shuffle || !one {
		t.Fatalf("wrong settings: %v %v %v", show, shuffle, one)
	}
	var mode string
	var limit int
	must(d.SQL().QueryRow(`SELECT settings->>'monitor_mode',(settings->>'monitor_limit')::int FROM exams WHERE id=$1`, exam).Scan(&mode, &limit))
	if mode != "terminate" || limit != 0 {
		t.Fatalf("monitor creation: %s %d", mode, limit)
	}
	var back bool
	must(d.SQL().QueryRow(`SELECT (settings->>'allow_back')::boolean FROM exams WHERE id=$1`, exam).Scan(&back))
	if back {
		t.Fatal("forward-only creation was not saved")
	}
	nav := url.Values{"allow_back": {"yes"}}
	navResponse := request(owner, "POST", "/app/exams/1/navigation", nav, exam, app.UpdateExamNavigation)
	if navResponse.Code != 303 {
		t.Fatalf("draft navigation: %d %s", navResponse.Code, navResponse.Body.String())
	}
	must(d.SQL().QueryRow(`SELECT (settings->>'allow_back')::boolean FROM exams WHERE id=$1`, exam).Scan(&back))
	if !back {
		t.Fatal("draft edit not saved")
	}
	viewer := &auth.User{ID: userID, TenantID: tenant, WorkspaceRole: "viewer"}
	if resp := request(viewer, "POST", "/app/exams/1/navigation", url.Values{"allow_back": {"no"}}, exam, app.UpdateExamNavigation); resp.Code != 403 {
		t.Fatalf("viewer updated navigation: %d", resp.Code)
	}
	// Invalid edit remains on the form with all submitted values and does not update the database.
	before := request(owner, "GET", "/app/exams/1", nil, exam, app.ExamDetail)
	if before.Code != 200 {
		t.Fatalf("detail %d", before.Code)
	}
	for _, id := range []string{"schedule_starts_date", "schedule_starts_time", "schedule_ends_date", "schedule_ends_time"} {
		if !strings.Contains(before.Body.String(), `<label for="`+id+`">`) || !strings.Contains(inputTag(t, before.Body.String(), "id", id), `aria-describedby="schedule-hint"`) {
			t.Errorf("detail label/hint %s", id)
		}
	}
	edit := url.Values{"starts_date": {"1404/09/12"}, "starts_time": {"11:30"}, "ends_date": {"1404/09/12"}, "ends_time": {"10:00"}}
	w := request(owner, "POST", "/app/exams/1/schedule", edit, exam, app.UpdateSchedule)
	if w.Code != 200 {
		t.Fatalf("edit invalid: %d %s", w.Code, w.Body.String())
	}
	h = w.Body.String()
	for _, id := range []string{"schedule_ends_date", "schedule_ends_time"} {
		tag := inputTag(t, h, "id", id)
		if !strings.Contains(tag, `aria-invalid="true"`) || !strings.Contains(tag, `aria-describedby="schedule-hint schedule-ends-err"`) {
			t.Errorf("edit error %s: %s", id, tag)
		}
	}
	if !strings.Contains(inputTag(t, h, "id", "schedule_starts_time"), `value="11:30"`) || !strings.Contains(h, `id="schedule-ends-err"`) || !strings.Contains(h, `p-schedule-edit" open`) {
		t.Fatal("edit values, error or open panel not preserved")
	}
	edit.Set("ends_time", "12:30")
	w = request(owner, "POST", "/app/exams/1/schedule", edit, exam, app.UpdateSchedule)
	if w.Code != 303 || !strings.Contains(w.Header().Get("Location"), "schedule=saved") {
		t.Fatalf("edit valid %d %s", w.Code, w.Body.String())
	}
	outsider := &auth.User{ID: userID, TenantID: other, WorkspaceRole: "owner"}
	w = request(outsider, "POST", "/app/exams/1/schedule", edit, exam, app.UpdateSchedule)
	if w.Code != 303 || !strings.Contains(w.Header().Get("Location"), "locked") {
		t.Fatalf("foreign schedule write %d", w.Code)
	}
	// Invalid submissions cannot use the detail re-render to read a different tenant's exam.
	edit.Set("starts_time", "bad")
	w = request(outsider, "POST", "/app/exams/1/schedule", edit, exam, app.UpdateSchedule)
	if w.Code != http.StatusNotFound {
		t.Fatalf("foreign invalid edit revealed detail: %d", w.Code)
	}
	// Published exam scheduling remains editable; invalid submissions preserve errors.
	_, err = d.SQL().Exec(`UPDATE exams SET status='published' WHERE id=$1`, exam)
	must(err)
	w = request(owner, "POST", "/app/exams/1/schedule", edit, exam, app.UpdateSchedule)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `id="schedule_starts_date"`) || !strings.Contains(w.Body.String(), `id="schedule-starts-err"`) {
		t.Fatal("published exam did not show editable form and validation")
	}
	edit.Set("starts_time", "11:30")
	w = request(owner, "POST", "/app/exams/1/schedule", edit, exam, app.UpdateSchedule)
	if w.Code != 303 || !strings.Contains(w.Header().Get("Location"), "saved") {
		t.Fatal("published exam rejected schedule change")
	}
	// Closed exams can be rescheduled to permit a later explicit reopening.
	_, err = d.SQL().Exec(`UPDATE exams SET status='closed' WHERE id=$1`, exam)
	must(err)
	w = request(owner, "POST", "/app/exams/1/schedule", edit, exam, app.UpdateSchedule)
	if w.Code != 303 || !strings.Contains(w.Header().Get("Location"), "saved") {
		t.Fatalf("closed schedule %d", w.Code)
	}
	var status string
	must(d.SQL().QueryRow(`SELECT status FROM exams WHERE id=$1`, exam).Scan(&status))
	if status != "closed" {
		t.Fatal("rescheduling reopened closed exam")
	}
	_, err = d.SQL().Exec(`UPDATE exams SET status='published' WHERE id=$1`, exam)
	must(err)
	if resp := request(owner, "POST", "/app/exams/1/navigation", url.Values{"allow_back": {"no"}}, exam, app.UpdateExamNavigation); resp.Code != 409 {
		t.Fatalf("published navigation was changed: %d", resp.Code)
	}
	// A pre-marker integration still receives the original default settings.
	v.Del("exam_options_present")
	v.Del("one_attempt_only")
	created = request(owner, "POST", "/app/exams", v, 0, app.CreateExam)
	if created.Code != 303 {
		t.Fatalf("legacy create %d", created.Code)
	}
	must(d.SQL().QueryRow(`SELECT (settings->>'show_result')::boolean,(settings->>'shuffle')::boolean FROM exams WHERE tenant_id=$1 AND id<>$2`, tenant, exam).Scan(&show, &shuffle))
	if !show || !shuffle {
		t.Fatal("legacy defaults changed")
	}
	// Explicitly checked browser options are also persisted as enabled.
	v.Set("exam_options_present", "1")
	v.Set("show_result", "on")
	v.Set("shuffle", "on")
	v.Set("title", "Explicit options")
	created = request(owner, "POST", "/app/exams", v, 0, app.CreateExam)
	if created.Code != 303 {
		t.Fatalf("explicit options create %d", created.Code)
	}
	must(d.SQL().QueryRow(`SELECT (settings->>'show_result')::boolean,(settings->>'shuffle')::boolean FROM exams WHERE tenant_id=$1 AND title='Explicit options'`, tenant).Scan(&show, &shuffle))
	if !show || !shuffle {
		t.Fatal("explicit checked options not enabled")
	}
}
