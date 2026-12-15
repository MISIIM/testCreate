package panel

import (
	"fmt"
	"io"
	"log/slog"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/misiim/omegaform/internal/auth"
	"github.com/misiim/omegaform/internal/db"
	"github.com/misiim/omegaform/web"
)

func TestExamAndGroupListsPaginationIndependentOfRoster(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	d, err := db.Open(dsn, 8, 2, "exam_app")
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
	var xid, tenant, other, exam, foreignExam, attachedGroup int64
	must(d.SQL().QueryRow(`SELECT txid_current()`).Scan(&xid))
	must(d.SQL().QueryRow(`INSERT INTO tenants(name,slug,plan_id,plan_expires_at) VALUES('pagination',$1,(SELECT id FROM plans WHERE code='basic'),now()+interval '1 day') RETURNING id`, fmt.Sprintf("list-%d", xid)).Scan(&tenant))
	defer d.SQL().Exec(`DELETE FROM tenants WHERE id=$1`, tenant)
	must(d.SQL().QueryRow(`INSERT INTO tenants(name,slug,plan_id) VALUES('other',$1,(SELECT id FROM plans WHERE code='free')) RETURNING id`, fmt.Sprintf("list-other-%d", xid)).Scan(&other))
	defer d.SQL().Exec(`DELETE FROM tenants WHERE id=$1`, other)
	_, err = d.SQL().Exec(`INSERT INTO participant_group_migrations(tenant_id) VALUES($1)`, tenant)
	must(err)
	for i := 0; i < 36; i++ {
		var id int64
		must(d.SQL().QueryRow(`INSERT INTO exams(tenant_id,unique_code,title,duration_minutes,starts_at,ends_at,created_at) VALUES($1,$2,$3,60,now()+interval '1 day',now()+interval '2 days',now()+$4*interval '1 second') RETURNING id`, tenant, fmt.Sprintf("%06d%02d", xid%1000000, i), fmt.Sprintf("Exam %02d", i), i).Scan(&id))
		if i == 0 {
			exam = id
		}
	}
	must(d.SQL().QueryRow(`INSERT INTO exams(tenant_id,unique_code,title,duration_minutes,starts_at,ends_at) VALUES($1,$2,'Foreign exam',60,now()+interval '1 day',now()+interval '2 days') RETURNING id`, other, fmt.Sprintf("%06d99", xid%1000000)).Scan(&foreignExam))
	for i := 0; i < 36; i++ {
		var id int64
		must(d.SQL().QueryRow(`INSERT INTO participant_groups(tenant_id,name) VALUES($1,$2) RETURNING id`, tenant, fmt.Sprintf("Group %02d", i)).Scan(&id))
		if i == 35 {
			attachedGroup = id
			_, err = d.SQL().Exec(`INSERT INTO exam_participant_groups(tenant_id,exam_id,group_id) VALUES($1,$2,$3)`, tenant, exam, id)
			must(err)
		}
	}
	_, err = d.SQL().Exec(`INSERT INTO participant_groups(tenant_id,name) VALUES($1,'Foreign group')`, other)
	must(err)
	for i := 0; i < 20; i++ {
		_, err = d.SQL().Exec(`INSERT INTO exam_roster(tenant_id,exam_id,full_name,mobile,identifier,password_hash) VALUES($1,$2,$3,$4,$5,'hash')`, tenant, exam, fmt.Sprintf("Member %02d", i), fmt.Sprintf("0912%07d", i), fmt.Sprintf("user%02d", i))
		must(err)
	}
	app := &App{DB: d, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), R: web.NewRenderer()}
	u := &auth.User{TenantID: tenant, ID: 1, WorkspaceRole: "owner"}
	get := func(query string) string {
		t.Helper()
		r := httptest.NewRequest("GET", "/app/participants/exams?exam="+strconv.FormatInt(exam, 10)+query, nil)
		r = r.WithContext(auth.WithUser(r.Context(), u))
		w := httptest.NewRecorder()
		app.Participants(w, r)
		if w.Code != 200 {
			t.Fatalf("GET %d %s", w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	html := get("")
	if strings.Count(html, `class="exam-picker-item"`) != 15 || strings.Count(html, `data-exam-group-row`) != 15 || strings.Count(html, `data-participant-row`) != 15 {
		t.Fatal("each list must show at most 15 items")
	}
	if !strings.Contains(html, `<strong>Exam 00</strong>`) {
		t.Fatal("selected exam outside page must stay visible")
	}
	if strings.Index(html, ">Group 35</strong>") > strings.Index(html, ">Group 00</strong>") {
		t.Fatal("attached group must come first")
	}
	if !strings.Contains(html, "گروه‌های متصل</span><strong>۱ گروه") {
		t.Fatal("connected count must cover all groups")
	}
	html = get("&exam_page=2&group_page=2&page=2&sort=newest")
	for _, s := range []string{`value="2" data-roster-context="page"`, `name="exam_page" value="2"`, `name="group_page" value="2"`, `صفحه ۲ از ۳`, `Member 04`} {
		if !strings.Contains(html, s) {
			t.Errorf("missing %q", s)
		}
	}
	if strings.Contains(html, "Foreign exam") || strings.Contains(html, "Foreign group") {
		t.Fatal("foreign tenant list leaked")
	}
	html = get("&exam_q=" + url.QueryEscape("۰۱") + "&group_q=" + url.QueryEscape("۳۴"))
	if strings.Count(html, `class="exam-picker-item"`) != 1 || !strings.Contains(html, ">Exam 01</strong>") || strings.Count(html, `data-exam-group-row`) != 1 || !strings.Contains(html, ">Group 34</strong>") {
		t.Fatal("whole-list search or digit normalization failed")
	}
	html = get("&exam_q=%25&group_q=%25")
	if strings.Count(html, `class="exam-picker-item"`) != 0 || strings.Count(html, `data-exam-group-row`) != 0 || !strings.Contains(html, "آزمونی با این نام پیدا نشد") || !strings.Contains(html, "گروهی با این نام پیدا نشد") {
		t.Fatal("wildcards must be literal and empty searches explained")
	}
	html = get("&exam_page=999&group_page=999")
	if strings.Count(html, `class="exam-picker-item"`) != 6 || strings.Count(html, `data-exam-group-row`) != 6 {
		t.Fatal("out-of-range pages must clamp")
	}
	html = get("&exam_page=2&group_page=2&q=Member&sort=oldest&page=2")
	for _, s := range []string{`name="exam_page" value="2"`, `name="group_page" value="2"`, `value="Member" data-roster-context="q"`, `data-preserve-roster`} {
		if !strings.Contains(html, s) {
			t.Errorf("missing preserved context %q", s)
		}
	}
	vals := url.Values{"exam": {fmt.Sprint(exam)}, "group": {fmt.Sprint(attachedGroup)}, "action": {"attach"}, "confirm_access": {"on"}, "return_to": {"exam"}, "roster_q": {"Member"}, "roster_sort": {"oldest"}, "roster_page": {"2"}, "group_q": {"Group"}, "group_page": {"2"}, "exam_q": {"Exam"}, "exam_page": {"2"}}
	r := httptest.NewRequest("POST", "/app/participants/groups/exam", strings.NewReader(vals.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r = r.WithContext(auth.WithUser(r.Context(), u))
	w := httptest.NewRecorder()
	app.GroupExam(w, r)
	loc, e := url.Parse(w.Header().Get("Location"))
	must(e)
	for k, v := range map[string]string{"q": "Member", "sort": "oldest", "page": "2", "group_q": "Group", "group_page": "2", "exam_q": "Exam", "exam_page": "2"} {
		if loc.Query().Get(k) != v {
			t.Errorf("lost %s: %s", k, loc)
		}
	}
	if loc.Query().Get("ok") == "" {
		t.Fatalf("group action failed: %s", loc)
	}
	foreignReq := httptest.NewRequest("GET", "/app/participants/exams?exam="+fmt.Sprint(foreignExam), nil)
	foreignReq = foreignReq.WithContext(auth.WithUser(foreignReq.Context(), u))
	foreignResp := httptest.NewRecorder()
	app.Participants(foreignResp, foreignReq)
	if strings.Contains(foreignResp.Body.String(), "Foreign exam") {
		t.Fatal("foreign selected exam leaked")
	}
}
