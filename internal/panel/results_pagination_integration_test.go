package panel

import (
	"encoding/csv"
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

func TestResultsPaginationFilteringStatsAndIsolation(t *testing.T) {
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
	var xid, tenant, foreign, exam, otherExam, foreignExam int64
	must(d.SQL().QueryRow(`SELECT txid_current()`).Scan(&xid))
	must(d.SQL().QueryRow(`INSERT INTO tenants(name,slug,plan_id,plan_expires_at) VALUES('results',$1,(SELECT id FROM plans WHERE code='basic'),now()+interval '1 day') RETURNING id`, fmt.Sprintf("results-%d", xid)).Scan(&tenant))
	defer d.SQL().Exec(`DELETE FROM tenants WHERE id=$1`, tenant)
	must(d.SQL().QueryRow(`INSERT INTO tenants(name,slug,plan_id) VALUES('foreign',$1,(SELECT id FROM plans WHERE code='free')) RETURNING id`, fmt.Sprintf("results-foreign-%d", xid)).Scan(&foreign))
	defer d.SQL().Exec(`DELETE FROM tenants WHERE id=$1`, foreign)
	mkExam := func(owner int64, n int) int64 {
		var id int64
		must(d.SQL().QueryRow(`INSERT INTO exams(tenant_id,unique_code,title,duration_minutes,starts_at,ends_at) VALUES($1,$2,'Result test',60,now()-interval '1 day',now()+interval '1 day') RETURNING id`, owner, fmt.Sprintf("%06d%02d", xid%1000000, n)).Scan(&id))
		return id
	}
	exam, otherExam, foreignExam = mkExam(tenant, 1), mkExam(tenant, 2), mkExam(foreign, 3)
	insert := func(owner, ex int64, name string, idx int, status string) {
		_, e := d.SQL().Exec(`INSERT INTO attempts(exam_id,tenant_id,participant_name,participant_identifier,participant_identifier_norm,participant_identifier_hash,session_token_hash,question_order,expires_at,created_at,status,score) VALUES($1,$2,$3,$4,$4,decode(md5($4),'hex'),decode(md5($5),'hex'),'[]',now()+interval '1 hour',now()+$6*interval '1 second',$7,$8)`, ex, owner, name, fmt.Sprintf("id-%d-%d", ex, idx), fmt.Sprintf("token-%d-%d", ex, idx), idx, status, 10+idx)
		must(e)
	}
	statuses := []string{"in_progress", "pending_manual", "graded", "auto_graded", "submitted", "voided"}
	for i := 0; i < 41; i++ {
		insert(tenant, exam, fmt.Sprintf("Person %02d", i), i, statuses[i%len(statuses)])
	}
	insert(tenant, otherExam, "Same tenant other exam", 100, "graded")
	insert(tenant, otherExam, "كيان", 102, "graded")
	insert(tenant, otherExam, "Aaron", 103, "graded")
	insert(foreign, foreignExam, "Foreign Secret", 101, "graded")
	app := &App{DB: d, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), R: web.NewRenderer()}
	user := &auth.User{TenantID: tenant, ID: 1, WorkspaceRole: "owner"}
	get := func(id int64, query string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest("GET", fmt.Sprintf("/app/exams/%d/results%s", id, query), nil)
		r.SetPathValue("id", strconv.FormatInt(id, 10))
		r = r.WithContext(auth.WithUser(r.Context(), user))
		w := httptest.NewRecorder()
		app.Results(w, r)
		return w
	}
	check := func(query, include, exclude string, count int) string {
		t.Helper()
		w := get(exam, query)
		if w.Code != 200 {
			t.Fatalf("%s status %d: %s", query, w.Code, w.Body.String())
		}
		html := w.Body.String()
		if n := strings.Count(html, `data-results-row`); n != count || !strings.Contains(html, include) || (exclude != "" && strings.Contains(html, exclude)) {
			t.Fatalf("%s rows %d, include %q=%v, exclude %q=%v", query, n, include, strings.Contains(html, include), exclude, strings.Contains(html, exclude))
		}
		return html
	}
	check("", "Person 00", "Person 15", 15)
	check("?page=2", "Person 15", "Person 30", 15)
	check("?page=999", "Person 40", "Person 29", 11)
	check("?sort=newest", "Person 40", "Person 25", 15)
	check("?sort=oldest", "Person 00", "Person 15", 15)
	check("?sort=name&q=Person+1", "Person 10", "Person 00", 10)
	check("?q=%25", "نتیجه‌ای پیدا نشد", "Person 00", 0)
	check("?q="+url.QueryEscape("Person 02")+"&status=graded", "Person 02", "Person 03", 1)
	check("?status=graded", "Person 02", "Person 00", 14)
	check("?status=pending_manual", "Person 01", "Person 00", 7)
	html := check("?q=Person&sort=newest&status=graded&page=2", "Person 03", "Person 40", 14)
	canonical := fmt.Sprintf(`data-results-url="/app/exams/%d/results?q=Person&amp;sort=newest&amp;status=graded"`, exam)
	if !strings.Contains(html, canonical) {
		t.Fatalf("missing clamped canonical URL %q", canonical)
	}
	second := check("?page=2", "Person 15", "Person 30", 15)
	if !strings.Contains(second, `aria-current="page">۲`) || !strings.Contains(second, `>۱۶</td>`) {
		t.Fatal("incorrect page indication or row numbering")
	}
	other := get(otherExam, "?q="+url.QueryEscape("کیان"))
	if other.Code != 200 || !strings.Contains(other.Body.String(), "كيان") || strings.Contains(other.Body.String(), "Same tenant other exam") {
		t.Fatal("Persian and Arabic name normalization failed")
	}
	other = get(otherExam, "?sort=name")
	if strings.Index(other.Body.String(), "Aaron") > strings.Index(other.Body.String(), "Same tenant other exam") {
		t.Fatal("name sorting is incorrect")
	}
	if w := get(foreignExam, ""); w.Code != 404 || strings.Contains(w.Body.String(), "Foreign Secret") {
		t.Fatalf("foreign exam leaked: %d", w.Code)
	}
	w := get(exam, "?q=Person+02")
	html = w.Body.String()
	stats := strings.SplitN(strings.SplitN(html, `data-results-stats`, 2)[1], `<form method="get"`, 2)[0]
	for _, text := range []string{"۴۱", "۳۰.۵۰", "۱۲.۰۰", "۴۹.۰۰"} {
		if !strings.Contains(stats, text) {
			t.Errorf("global stats missing %q", text)
		}
	}
	for _, text := range []string{"شرکت‌کنندگان کل آزمون", "۴۱", "میانگین کل آزمون", `data-results-stats`, `data-results-apply`, `data-results-url`, `name="status"`, `role="search"`, `دانلود CSV همه نتایج`} {
		if !strings.Contains(html, text) {
			t.Errorf("missing %q", text)
		}
	}
	req := httptest.NewRequest("GET", fmt.Sprintf("/app/exams/%d/results.csv?q=Person+02", exam), nil)
	req.SetPathValue("id", strconv.FormatInt(exam, 10))
	req = req.WithContext(auth.WithUser(req.Context(), user))
	w = httptest.NewRecorder()
	app.ExportResults(w, req)
	if w.Code != 200 {
		t.Fatalf("export status %d", w.Code)
	}
	csvRows, e := csv.NewReader(strings.NewReader(strings.TrimPrefix(w.Body.String(), "\ufeff"))).ReadAll()
	must(e)
	if len(csvRows) != 42 {
		t.Fatalf("export has %d rows, want 42", len(csvRows))
	}
}
