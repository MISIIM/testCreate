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

func TestExamRosterPaginationSearchSortAndContext(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	d, err := db.Open(dsn, 8, 2, "exam_app")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	var xid, tenant, exam, group, foreignTenant, foreignExam int64
	must(d.SQL().QueryRow(`SELECT txid_current()`).Scan(&xid))
	must(d.SQL().QueryRow(`INSERT INTO tenants(name,slug,plan_id,plan_expires_at) VALUES('roster test',$1,(SELECT id FROM plans WHERE code='basic'),now()+interval '1 day') RETURNING id`, fmt.Sprintf("roster-%d", xid)).Scan(&tenant))
	defer d.SQL().Exec(`DELETE FROM tenants WHERE id=$1`, tenant)
	must(d.SQL().QueryRow(`INSERT INTO tenants(name,slug,plan_id) VALUES('other',$1,(SELECT id FROM plans WHERE code='free')) RETURNING id`, fmt.Sprintf("roster-other-%d", xid)).Scan(&foreignTenant))
	defer d.SQL().Exec(`DELETE FROM tenants WHERE id=$1`, foreignTenant)
	insertExam := func(tenant int64, code string) *int64 {
		var id int64
		must(d.SQL().QueryRow(`INSERT INTO exams(tenant_id,unique_code,title,duration_minutes,starts_at,ends_at) VALUES($1,$2,'Test exam',60,now()+interval '1 day',now()+interval '2 days') RETURNING id`, tenant, code).Scan(&id))
		return &id
	}
	exam = *insertExam(tenant, fmt.Sprintf("%08d", xid%100000000))
	foreignExam = *insertExam(foreignTenant, fmt.Sprintf("%08d", (xid+1)%100000000))
	_, err = d.SQL().Exec(`INSERT INTO participant_group_migrations(tenant_id) VALUES($1)`, tenant)
	must(err)
	must(d.SQL().QueryRow(`INSERT INTO participant_groups(tenant_id,name) VALUES($1,'New group') RETURNING id`, tenant).Scan(&group))
	for i := 0; i < 77; i++ {
		_, err = d.SQL().Exec(`INSERT INTO exam_roster(tenant_id,exam_id,full_name,mobile,identifier,password_hash,created_at) VALUES($1,$2,$3,$4,$5,'hash',now()+$6*interval '1 second')`, tenant, exam, fmt.Sprintf("Member %02d", i), fmt.Sprintf("0912%07d", i), fmt.Sprintf("user%02d", i), i)
		must(err)
	}
	_, err = d.SQL().Exec(`INSERT INTO exam_roster(tenant_id,exam_id,full_name,mobile,identifier,password_hash) VALUES($1,$2,'Foreign Secret','09122222222','foreign','hash')`, foreignTenant, foreignExam)
	must(err)
	app := &App{DB: d, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), R: web.NewRenderer()}
	user := &auth.User{TenantID: tenant, ID: 1, WorkspaceRole: "owner"}
	get := func(examID int64, q string) string {
		t.Helper()
		r := httptest.NewRequest("GET", "/app/participants/exams?exam="+strconv.FormatInt(examID, 10)+q, nil)
		r = r.WithContext(auth.WithUser(r.Context(), user))
		w := httptest.NewRecorder()
		app.Participants(w, r)
		if w.Code != 200 {
			t.Fatalf("GET %d %s", w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	check := func(q, include, exclude string, count int) {
		t.Helper()
		html := get(exam, q)
		if strings.Count(html, `data-participant-row`) != count || !strings.Contains(html, include) || (exclude != "" && strings.Contains(html, exclude)) {
			t.Fatalf("%q: rows=%d has %q=%v has %q=%v", q, strings.Count(html, `data-participant-row`), include, strings.Contains(html, include), exclude, strings.Contains(html, exclude))
		}
	}
	check("", "Member 00", "Member 15", 15)
	check("&page=2", "Member 15", "Member 30", 15)
	check("&page=999", "Member 75", "Member 74", 2)
	check("&sort=newest", "Member 76", "Member 61", 15)
	check("&sort=oldest", "Member 00", "Member 15", 15)
	check("&q="+url.QueryEscape("۰۹۱۲۰۰۰۰۰۷۶"), "Member 76", "Member 00", 1)
	check("&q=user75", "Member 75", "Member 00", 1)
	check("&q=%25", "شرکت‌کننده‌ای با این عبارت پیدا نشد.", "Member 00", 0)
	check("&q=Member&sort=newest&page=2", "Member 61", "Member 76", 15)
	html := get(exam, "&q=Member&sort=newest&page=4")
	for _, want := range []string{`name="sort"`, `name="q"`, `name="exam"`, `data-roster-apply`, `data-roster-results`, `aria-current="page"`, `صفحه ۴ از ۶`, `page=5&amp;q=Member&amp;sort=newest`, `data-roster-context="page"`} {
		if !strings.Contains(html, want) {
			t.Errorf("missing %q", want)
		}
	}
	if strings.Contains(get(foreignExam, ""), "Foreign Secret") {
		t.Fatal("foreign exam roster leaked")
	}
	// Connection changes preserve query, sort and page; page is clamped on next GET.
	vals := url.Values{"exam": {fmt.Sprint(exam)}, "group": {fmt.Sprint(group)}, "action": {"attach"}, "confirm_access": {"on"}, "return_to": {"exam"}, "roster_q": {"Member"}, "roster_sort": {"oldest"}, "roster_page": {"4"}}
	r := httptest.NewRequest("POST", "/app/participants/groups/exam", strings.NewReader(vals.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r = r.WithContext(auth.WithUser(r.Context(), user))
	w := httptest.NewRecorder()
	app.GroupExam(w, r)
	loc, err := url.Parse(w.Header().Get("Location"))
	must(err)
	q := loc.Query()
	if q.Get("exam") != fmt.Sprint(exam) || q.Get("q") != "Member" || q.Get("sort") != "oldest" || q.Get("page") != "4" || q.Get("ok") == "" {
		t.Fatalf("lost return context: %s", loc)
	}
}
