package engine

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/misiim/omegaform/internal/db"
	"github.com/misiim/omegaform/web"
)

func TestDeadlineGraceAtomicityAndWorker(t *testing.T) {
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
	var xid, tenant, exam, q, att int64
	must(d.SQL().QueryRow(`SELECT txid_current()`).Scan(&xid))
	code := fmt.Sprintf("%08d", xid%100000000)
	must(d.SQL().QueryRow(`INSERT INTO tenants(name,slug,plan_id) VALUES('timer',$1,(SELECT id FROM plans WHERE code='free')) RETURNING id`, fmt.Sprintf("timer-%d", xid)).Scan(&tenant))
	defer d.SQL().Exec(`DELETE FROM tenants WHERE id=$1`, tenant)
	must(d.SQL().QueryRow(`INSERT INTO exams(tenant_id,unique_code,title,status,duration_minutes,starts_at,ends_at) VALUES($1,$2,'test','published',600,now()-interval '1 hour',now()+interval '12 hours') RETURNING id`, tenant, code).Scan(&exam))
	must(d.SQL().QueryRow(`INSERT INTO questions(exam_id,type,body_html,body_html_clean,score,sort_order) VALUES($1,'descriptive','body','body',1,1) RETURNING id`, exam).Scan(&q))
	hash := sha256.Sum256([]byte("timer-token"))
	must(d.SQL().QueryRow(`INSERT INTO attempts(exam_id,tenant_id,participant_name,participant_identifier,participant_identifier_norm,participant_identifier_hash,session_token_hash,question_order,started_at,expires_at) VALUES($1,$2,'Participant','id','id',decode('aa','hex'),$3,$4,clock_timestamp()-interval '1 hour',clock_timestamp()+interval '1 hour') RETURNING id`, exam, tenant, hash[:], fmt.Sprintf("[%d]", q)).Scan(&att))
	app := &App{DB: d, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), R: web.NewRenderer()}
	request := func(method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, "/e/"+code+path, strings.NewReader(body))
		r.SetPathValue("code", code)
		r.AddCookie(&http.Cookie{Name: attemptCookie(code), Value: "timer-token"})
		w := httptest.NewRecorder()
		switch path {
		case "/state":
			app.State(w, r)
		case "/clock":
			app.Clock(w, r)
		case "/answer":
			app.Answer(w, r)
		case "/submit":
			app.Submit(w, r)
		case "/done":
			app.Done(w, r)
		}
		return w
	}
	setExpiry := func(expr string) {
		t.Helper()
		_, e := d.SQL().Exec(`UPDATE attempts SET expires_at=clock_timestamp()+`+expr+` WHERE id=$1`, att)
		must(e)
	}
	decode := func(w *httptest.ResponseRecorder) map[string]any {
		t.Helper()
		var m map[string]any
		must(json.Unmarshal(w.Body.Bytes(), &m))
		return m
	}
	answer := func(seq int) *httptest.ResponseRecorder {
		return request("POST", "/answer", fmt.Sprintf(`{"q":%d,"seq":%d,"options":[],"text":"hello"}`, q, seq))
	}
	setExpiry(`interval '0.8 seconds'`)
	state := request("GET", "/state", "")
	if state.Code != 200 || decode(state)["remaining"] != float64(1) {
		t.Fatalf("early expiry: %d %s", state.Code, state.Body.String())
	}
	var status string
	must(d.SQL().QueryRow(`SELECT status FROM attempts WHERE id=$1`, att).Scan(&status))
	if status != "in_progress" {
		t.Fatal("graded early")
	}
	setExpiry(`interval '-5 seconds'`)
	clock := request("GET", "/clock", "")
	if clock.Code != 200 || decode(clock)["phase"] != "grace" {
		t.Fatalf("grace clock: %d %s", clock.Code, clock.Body.String())
	}
	if clock.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("clock is cacheable")
	}
	if w := answer(1); w.Code != 200 {
		t.Fatalf("grace answer %d %s", w.Code, w.Body.String())
	}
	submit := request("POST", "/submit", "{}")
	if submit.Code != 202 || decode(submit)["pending"] != true {
		t.Fatalf("grace submit: %d %s", submit.Code, submit.Body.String())
	}
	done := request("GET", "/done", "")
	if done.Code != 303 || !strings.HasSuffix(done.Header().Get("Location"), "/take") {
		t.Fatalf("grace done: %d %s", done.Code, done.Header().Get("Location"))
	}
	e := &Exam{ID: exam, TenantID: tenant}
	current, err := app.finalize(context.Background(), e, att, false)
	must(err)
	if current.Phase != "grace" {
		t.Fatalf("grace finalized: %s", current.Phase)
	}
	setExpiry(`interval '-11 seconds'`)
	if w := answer(2); w.Code != 409 || decode(w)["error"] != "expired" {
		t.Fatalf("post-grace answer %d %s", w.Code, w.Body.String())
	}
	// The worker uses the public tenant index only for discovery and scoped RLS for grading.
	cursor, count, err := app.expirySweep(context.Background(), 0)
	must(err)
	if cursor == 0 || count < 1 {
		t.Fatalf("worker did not finalize: %d %d", cursor, count)
	}
	must(d.SQL().QueryRow(`SELECT status FROM attempts WHERE id=$1`, att).Scan(&status))
	if status != "pending_manual" {
		t.Fatalf("worker status %s", status)
	}
	if w := answer(3); w.Code != 409 || decode(w)["error"] != "closed" {
		t.Fatalf("after finalization answer %d %s", w.Code, w.Body.String())
	}
	if phase := decode(request("GET", "/clock", ""))["phase"]; phase != "finished" {
		t.Fatalf("clock phase %v", phase)
	}
	// A broken attempt must not prevent another expired attempt in the same tenant from being finalized.
	var bad, good int64
	for i, target := range []*int64{&bad, &good} {
		token := sha256.Sum256([]byte(fmt.Sprintf("worker-token-%d-%d", xid, i)))
		must(d.SQL().QueryRow(`INSERT INTO attempts(exam_id,tenant_id,participant_name,participant_identifier,participant_identifier_norm,participant_identifier_hash,session_token_hash,question_order,started_at,expires_at) VALUES($1,$2,'P',$3,$3,decode('cd','hex'),$4,$5,clock_timestamp()-interval '1 hour',clock_timestamp()-interval '1 minute') RETURNING id`, exam, tenant, fmt.Sprintf("worker-%d", i), token[:], fmt.Sprintf("[%d]", q)).Scan(target))
	}
	fn := fmt.Sprintf("worker_failure_%d", xid)
	_, err = d.SQL().Exec(fmt.Sprintf(`CREATE FUNCTION %s() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'simulated grading failure'; END $$`, fn))
	must(err)
	defer d.SQL().Exec(fmt.Sprintf(`DROP FUNCTION IF EXISTS %s() CASCADE`, fn))
	_, err = d.SQL().Exec(fmt.Sprintf(`CREATE TRIGGER %s BEFORE UPDATE ON attempts FOR EACH ROW WHEN (OLD.id = %d) EXECUTE FUNCTION %s()`, fn, bad, fn))
	must(err)
	failed := make(map[int64]time.Time)
	_, _, err = app.expirySweepWithBackoff(context.Background(), 0, failed)
	must(err)
	if _, exists := failed[bad]; !exists {
		t.Fatal("failed attempt was not deferred")
	}
	must(d.SQL().QueryRow(`SELECT status FROM attempts WHERE id=$1`, good).Scan(&status))
	if status == "in_progress" {
		t.Fatal("failed attempt blocked another attempt")
	}
	_, err = d.SQL().Exec(fmt.Sprintf(`DROP TRIGGER %s ON attempts`, fn))
	must(err)
	failed[bad] = time.Now().Add(-time.Second)
	_, _, err = app.expirySweepWithBackoff(context.Background(), 0, failed)
	must(err)
	must(d.SQL().QueryRow(`SELECT status FROM attempts WHERE id=$1`, bad).Scan(&status))
	if status == "in_progress" {
		t.Fatal("failed attempt was not retried")
	}
	// An answer that checked authentication before a competing finalization must recheck under the row lock.
	var att2 int64
	hash2 := sha256.Sum256([]byte("locked-token"))
	must(d.SQL().QueryRow(`INSERT INTO attempts(exam_id,tenant_id,participant_name,participant_identifier,participant_identifier_norm,participant_identifier_hash,session_token_hash,question_order,started_at,expires_at) VALUES($1,$2,'P','id2','id2',decode('bb','hex'),$3,$4,clock_timestamp()-interval '1 hour',clock_timestamp()+interval '1 hour') RETURNING id`, exam, tenant, hash2[:], fmt.Sprintf("[%d]", q)).Scan(&att2))
	tx, err := d.SQL().Begin()
	must(err)
	defer tx.Rollback()
	_, err = tx.Exec(`SELECT id FROM attempts WHERE id=$1 FOR UPDATE`, att2)
	must(err)
	results := make(chan int, 1)
	go func() {
		r := httptest.NewRequest("POST", "/e/"+code+"/answer", strings.NewReader(fmt.Sprintf(`{"q":%d,"seq":1,"text":"late"}`, q)))
		r.SetPathValue("code", code)
		r.AddCookie(&http.Cookie{Name: attemptCookie(code), Value: "locked-token"})
		w := httptest.NewRecorder()
		app.Answer(w, r)
		results <- w.Code
	}()
	select {
	case c := <-results:
		t.Fatalf("answer did not wait: %d", c)
	case <-time.After(150 * time.Millisecond):
	}
	_, err = tx.Exec(`UPDATE attempts SET status='graded' WHERE id=$1`, att2)
	must(err)
	must(tx.Commit())
	select {
	case c := <-results:
		if c != 409 {
			t.Fatalf("answer after finalization %d", c)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("answer did not unblock")
	}
}

func TestLongAttemptCookieAndLateEntry(t *testing.T) {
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
	var xid, tenant, exam int64
	must(d.SQL().QueryRow(`SELECT txid_current()`).Scan(&xid))
	code := fmt.Sprintf("%08d", xid%100000000)
	must(d.SQL().QueryRow(`INSERT INTO tenants(name,slug,plan_id) VALUES('timer start',$1,(SELECT id FROM plans WHERE code='free')) RETURNING id`, fmt.Sprintf("timer-start-%d", xid)).Scan(&tenant))
	defer d.SQL().Exec(`DELETE FROM tenants WHERE id=$1`, tenant)
	must(d.SQL().QueryRow(`INSERT INTO exams(tenant_id,unique_code,title,status,duration_minutes,starts_at,ends_at) VALUES($1,$2,'test','published',600,now()-interval '1 hour',now()+interval '12 hours') RETURNING id`, tenant, code).Scan(&exam))
	_, err = d.SQL().Exec(`INSERT INTO questions(exam_id,type,body_html,body_html_clean,score,sort_order) VALUES($1,'descriptive','body','body',1,1)`, exam)
	must(err)
	app := &App{DB: d, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), R: web.NewRenderer()}
	form := url.Values{"name": {"Test Person"}, "identifier": {"test123"}}
	r := httptest.NewRequest("POST", "/e/"+code+"/start", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.SetPathValue("code", code)
	w := httptest.NewRecorder()
	app.Start(w, r)
	if w.Code != 303 || !strings.HasSuffix(w.Header().Get("Location"), "/take") {
		t.Fatalf("start %d %s", w.Code, w.Header().Get("Location"))
	}
	cookies := w.Result().Cookies()
	if len(cookies) == 0 || cookies[0].Expires.Before(time.Now().Add(10*time.Hour)) {
		t.Fatal("long attempt cookie expires too early")
	}
	_, err = d.SQL().Exec(`UPDATE exams SET ends_at=clock_timestamp()+interval '3 minutes' WHERE id=$1`, exam)
	must(err)
	join := httptest.NewRequest("GET", "/e/"+code, nil)
	join.SetPathValue("code", code)
	out := httptest.NewRecorder()
	app.Join(out, join)
	if out.Code != 200 || !strings.Contains(out.Body.String(), "فرصت شما از مدت درج‌شده کمتر خواهد بود") {
		t.Fatalf("late entry warning missing: %d", out.Code)
	}
}
