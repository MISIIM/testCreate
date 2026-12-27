package panel

import (
	"database/sql"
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

func TestParseGradeScore(t *testing.T) {
	for _, tc := range []struct {
		raw   string
		value float64
		ok    bool
	}{
		{"۱٫۲۵", 1.25, true}, {"١/٥", 1.5, true}, {"2,25", 2.25, true}, {"", 0, false}, {"NaN", 0, false}, {"+Inf", 0, false}, {"bad", 0, false},
	} {
		v, ok := parseGradeScore(tc.raw)
		if ok != tc.ok || (ok && v != tc.value) {
			t.Errorf("%q: %v %v", tc.raw, v, ok)
		}
	}
}

func TestManualGradingIntegration(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	d, err := db.Open(dsn, 8, 4, "exam_app")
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
	var xid, uid, tenant, other, exam, q1, q2, qobj, attempt int64
	must(d.SQL().QueryRow(`SELECT txid_current()`).Scan(&xid))
	must(d.SQL().QueryRow(`INSERT INTO users(full_name,mobile) VALUES('grader',$1) RETURNING id`, fmt.Sprintf("grade-%d", xid)).Scan(&uid))
	defer d.SQL().Exec(`DELETE FROM users WHERE id=$1`, uid)
	must(d.SQL().QueryRow(`INSERT INTO tenants(name,slug,plan_id) VALUES('grade',$1,(SELECT id FROM plans WHERE code='free')) RETURNING id`, fmt.Sprintf("grade-%d", xid)).Scan(&tenant))
	defer d.SQL().Exec(`DELETE FROM tenants WHERE id=$1`, tenant)
	must(d.SQL().QueryRow(`INSERT INTO tenants(name,slug,plan_id) VALUES('other',$1,(SELECT id FROM plans WHERE code='free')) RETURNING id`, fmt.Sprintf("grade-other-%d", xid)).Scan(&other))
	defer d.SQL().Exec(`DELETE FROM tenants WHERE id=$1`, other)
	must(d.SQL().QueryRow(`INSERT INTO exams(tenant_id,unique_code,title,status,duration_minutes,starts_at,ends_at) VALUES($1,$2,'exam','published',60,now()-interval '1 hour',now()+interval '1 hour') RETURNING id`, tenant, fmt.Sprintf("%08d", xid%100000000)).Scan(&exam))
	for i, p := range []*int64{&q1, &q2} {
		must(d.SQL().QueryRow(`INSERT INTO questions(exam_id,type,body_html,body_html_clean,score,sort_order) VALUES($1,'descriptive','body','body',3,$2) RETURNING id`, exam, i+1).Scan(p))
	}
	must(d.SQL().QueryRow(`INSERT INTO questions(exam_id,type,body_html,body_html_clean,score,sort_order) VALUES($1,'multi_choice','body','body',2,3) RETURNING id`, exam).Scan(&qobj))
	must(d.SQL().QueryRow(`INSERT INTO attempts(exam_id,tenant_id,participant_name,participant_identifier,participant_identifier_norm,participant_identifier_hash,session_token_hash,question_order,expires_at,status,score,submitted_at) VALUES($1,$2,'P','ident','ident',decode('aa','hex'),decode(md5($3),'hex'),'[]',now()+interval '1 hour','pending_manual',0,now()) RETURNING id`, exam, tenant, fmt.Sprintf("grade-%d", xid)).Scan(&attempt))
	for _, q := range []int64{q1, q2} {
		_, err = d.SQL().Exec(`INSERT INTO attempt_answers(exam_id,attempt_id,tenant_id,question_id,descriptive_text) VALUES($1,$2,$3,$4,'answer')`, exam, attempt, tenant, q)
		must(err)
	}
	_, err = d.SQL().Exec(`INSERT INTO attempt_answers(exam_id,attempt_id,tenant_id,question_id,earned_score) VALUES($1,$2,$3,$4,-1)`, exam, attempt, tenant, qobj)
	must(err)
	app := &App{DB: d, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), R: web.NewRenderer()}
	owner := &auth.User{ID: uid, TenantID: tenant, WorkspaceRole: "owner"}
	request := func(u *auth.User, values url.Values) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest("POST", "/grade", strings.NewReader(values.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.SetPathValue("id", strconv.FormatInt(exam, 10))
		r.SetPathValue("attempt", strconv.FormatInt(attempt, 10))
		r = r.WithContext(auth.WithUser(r.Context(), u))
		w := httptest.NewRecorder()
		app.GradeAttempt(w, r)
		return w
	}
	key := func(q int64) string { return fmt.Sprintf("score_%d", q) }
	check := func(w *httptest.ResponseRecorder, want int) {
		t.Helper()
		if w.Code != want {
			t.Fatalf("status %d, want %d: %s", w.Code, want, w.Body.String())
		}
	}
	values := url.Values{key(q1): {"2.50"}, key(q2): {"4"}}
	invalid := request(owner, values)
	check(invalid, http.StatusBadRequest)
	if !strings.Contains(invalid.Body.String(), `value="2.50"`) || invalid.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("validation error lost the submitted values or cache protection")
	}
	var raw sql.NullFloat64
	must(d.SQL().QueryRow(`SELECT manual_score FROM attempt_answers WHERE attempt_id=$1 AND question_id=$2`, attempt, q1).Scan(&raw))
	if raw.Valid {
		t.Fatal("invalid submission did not roll back")
	}
	for _, value := range []string{"-0.001", "3.001", "NaN", "+Inf"} {
		check(request(owner, url.Values{key(q1): {value}}), http.StatusBadRequest)
	}
	check(request(&auth.User{ID: uid, TenantID: tenant, WorkspaceRole: "viewer"}, url.Values{key(q1): {"1"}}), http.StatusForbidden)
	check(request(&auth.User{ID: uid, TenantID: other, WorkspaceRole: "owner"}, url.Values{key(q1): {"1"}}), http.StatusNotFound)
	_, err = d.SQL().Exec(`UPDATE tenants SET status='read_only' WHERE id=$1`, tenant)
	must(err)
	check(request(owner, url.Values{key(q1): {"1"}}), http.StatusForbidden)
	_, err = d.SQL().Exec(`UPDATE tenants SET status='active' WHERE id=$1`, tenant)
	must(err)
	check(request(owner, url.Values{key(q1): {"۲٫۵"}}), http.StatusSeeOther)
	var status string
	var total float64
	must(d.SQL().QueryRow(`SELECT status,score FROM attempts WHERE id=$1`, attempt).Scan(&status, &total))
	if status != "pending_manual" || total != 1.5 {
		t.Fatalf("partial: %s %v", status, total)
	}
	check(request(owner, url.Values{key(q2): {"1"}}), http.StatusSeeOther)
	must(d.SQL().QueryRow(`SELECT status,score FROM attempts WHERE id=$1`, attempt).Scan(&status, &total))
	if status != "graded" || total != 2.5 {
		t.Fatalf("final: %s %v", status, total)
	}
	_, err = d.SQL().Exec(`UPDATE attempts SET status='submitted',score=NULL WHERE id=$1`, attempt)
	must(err)
	check(request(owner, url.Values{key(q2): {"2"}}), http.StatusBadRequest)
	var final sql.NullFloat64
	must(d.SQL().QueryRow(`SELECT score FROM attempts WHERE id=$1`, attempt).Scan(&final))
	if final.Valid {
		t.Fatal("submitted attempt was prematurely graded")
	}
}
