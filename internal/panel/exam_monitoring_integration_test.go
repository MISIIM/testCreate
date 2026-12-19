package panel

import (
	"fmt"
	"io"
	"log/slog"
	"net/http"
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

func TestMonitoringSettingsAndIPResults(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	d, err := db.Open(dsn, 12, 4, "exam_app")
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
	var xid, tenant, other, uid, exam, foreign int64
	must(d.SQL().QueryRow(`SELECT txid_current()`).Scan(&xid))
	must(d.SQL().QueryRow(`INSERT INTO users(full_name,mobile) VALUES('test',$1) RETURNING id`, fmt.Sprintf("monitor-user-%d", xid)).Scan(&uid))
	defer d.SQL().Exec(`DELETE FROM users WHERE id=$1`, uid)
	must(d.SQL().QueryRow(`INSERT INTO tenants(name,slug,plan_id) VALUES('monitor',$1,(SELECT id FROM plans WHERE code='free')) RETURNING id`, fmt.Sprintf("monitor-%d", xid)).Scan(&tenant))
	defer d.SQL().Exec(`DELETE FROM tenants WHERE id=$1`, tenant)
	must(d.SQL().QueryRow(`INSERT INTO tenants(name,slug,plan_id) VALUES('foreign',$1,(SELECT id FROM plans WHERE code='free')) RETURNING id`, fmt.Sprintf("monitor-foreign-%d", xid)).Scan(&other))
	defer d.SQL().Exec(`DELETE FROM tenants WHERE id=$1`, other)
	code := fmt.Sprintf("%08d", xid%100000000)
	must(d.SQL().QueryRow(`INSERT INTO exams(tenant_id,unique_code,title,duration_minutes,starts_at,ends_at) VALUES($1,$2,'monitor',60,now()-interval '1 day',now()+interval '1 day') RETURNING id`, tenant, code).Scan(&exam))
	code2 := fmt.Sprintf("%08d", (xid+1)%100000000)
	must(d.SQL().QueryRow(`INSERT INTO exams(tenant_id,unique_code,title,duration_minutes,starts_at,ends_at) VALUES($1,$2,'foreign',60,now()-interval '1 day',now()+interval '1 day') RETURNING id`, other, code2).Scan(&foreign))
	app := &App{DB: d, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), R: web.NewRenderer()}
	owner := &auth.User{ID: uid, TenantID: tenant, WorkspaceRole: "owner"}
	viewer := &auth.User{ID: uid, TenantID: tenant, WorkspaceRole: "viewer"}
	outsider := &auth.User{ID: uid, TenantID: other, WorkspaceRole: "owner"}
	request := func(u *auth.User, method, path string, v url.Values, handler func(http.ResponseWriter, *http.Request)) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(v.Encode()))
		r.SetPathValue("id", strconv.FormatInt(exam, 10))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r = r.WithContext(auth.WithUser(r.Context(), u))
		w := httptest.NewRecorder()
		handler(w, r)
		return w
	}
	values := url.Values{"monitor_mode": {"terminate"}, "monitor_limit": {"0"}}
	if w := request(viewer, "POST", "/app/exams/1/monitoring", values, app.UpdateExamMonitoring); w.Code != 403 {
		t.Fatalf("viewer edit: %d", w.Code)
	}
	if w := request(outsider, "POST", "/app/exams/1/monitoring", values, app.UpdateExamMonitoring); w.Code != 409 {
		t.Fatalf("foreign edit: %d", w.Code)
	}
	if w := request(owner, "POST", "/app/exams/1/monitoring", url.Values{"monitor_mode": {"terminate"}, "monitor_limit": {"-1"}}, app.UpdateExamMonitoring); w.Code != 400 {
		t.Fatalf("invalid limit %d", w.Code)
	}
	if w := request(owner, "POST", "/app/exams/1/monitoring", values, app.UpdateExamMonitoring); w.Code != 303 {
		t.Fatalf("draft edit: %d %s", w.Code, w.Body)
	}
	var mode string
	var limit int
	must(d.SQL().QueryRow(`SELECT settings->>'monitor_mode',(settings->>'monitor_limit')::int FROM exams WHERE id=$1`, exam).Scan(&mode, &limit))
	if mode != "terminate" || limit != 0 {
		t.Fatalf("stored %s %d", mode, limit)
	}
	_, err = d.SQL().Exec(`UPDATE exams SET status='published' WHERE id=$1`, exam)
	must(err)
	if w := request(owner, "POST", "/app/exams/1/monitoring", values, app.UpdateExamMonitoring); w.Code != 409 {
		t.Fatalf("published edit %d", w.Code)
	}
	// Capture IP at start; overlap based on attempt intervals, not proof of shared identity or real-time presence.
	add := func(ex, ten int64, name, ident, ip, start, end string) {
		t.Helper()
		_, e := d.SQL().Exec(`INSERT INTO attempts(exam_id,tenant_id,participant_name,participant_identifier,participant_identifier_norm,participant_identifier_hash,session_token_hash,question_order,started_at,expires_at,submitted_at,status,ip) VALUES($1,$2,$3,$4,$4,decode('aa','hex'),decode(md5($3||$4),'hex'),'[]',now()+$5::interval,now()+$6::interval,now()+$6::interval,'graded',NULLIF($7,'')::inet)`, ex, ten, name, ident, start, end, ip)
		must(e)
	}
	add(exam, tenant, "Alice", "alice", "203.0.113.8", "-50 minutes", "-10 minutes")
	add(exam, tenant, "Bob", "bob", "203.0.113.8", "-40 minutes", "-20 minutes")
	add(exam, tenant, "Sameperson", "alice", "203.0.113.8", "-45 minutes", "-15 minutes")
	add(exam, tenant, "Later", "later", "203.0.113.8", "-9 minutes", "-1 minutes")
	add(exam, tenant, "Unknown", "unknown", "", "-45 minutes", "-15 minutes")
	add(foreign, other, "ForeignLeak", "x", "203.0.113.8", "-45 minutes", "-15 minutes")
	w := request(owner, "GET", "/app/exams/1/results?q=Alice", nil, app.Results)
	h := w.Body.String()
	if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" || !strings.Contains(h, "203.0.113.8") || !strings.Contains(h, "Bob") || !strings.Contains(h, "۱ نفر دیگر") || strings.Contains(h, "ForeignLeak") || strings.Contains(h, "Sameperson") || strings.Contains(h, "Later") {
		t.Fatalf("IP results %d %s", w.Code, h)
	}
	w = request(outsider, "GET", "/app/exams/1/results", nil, app.Results)
	if w.Code != 404 {
		t.Fatalf("foreign results %d", w.Code)
	}
	w = request(owner, "GET", "/app/exams/1/results?q=Later", nil, app.Results)
	if strings.Contains(w.Body.String(), "نفر دیگر") {
		t.Fatalf("non-overlap matched: %s", w.Body)
	}
	// Names are not truncated when more than five participants overlap.
	for i := 0; i < 6; i++ {
		add(exam, tenant, fmt.Sprintf("Person%d", i), fmt.Sprintf("person%d", i), "203.0.113.8", "-40 minutes", "-20 minutes")
	}
	w = request(owner, "GET", "/app/exams/1/results?q=Alice", nil, app.Results)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "۷ نفر دیگر") || !strings.Contains(w.Body.String(), "Person5") {
		t.Fatalf("all overlapping names: %d %s", w.Code, w.Body)
	}
}
