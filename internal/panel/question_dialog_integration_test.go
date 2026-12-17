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
	"time"

	"github.com/misiim/omegaform/internal/auth"
	"github.com/misiim/omegaform/internal/db"
	"github.com/misiim/omegaform/web"
)

func TestQuestionDialogAndPublishedExam(t *testing.T) {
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
	var xid, tenant, user, exam int64
	must(d.SQL().QueryRow(`SELECT txid_current()`).Scan(&xid))
	must(d.SQL().QueryRow(`INSERT INTO users(full_name,mobile) VALUES('test',$1) RETURNING id`, fmt.Sprintf("question-%d", xid)).Scan(&user))
	defer d.SQL().Exec(`DELETE FROM users WHERE id=$1`, user)
	must(d.SQL().QueryRow(`INSERT INTO tenants(name,slug,plan_id) VALUES('Question',$1,(SELECT id FROM plans WHERE code='free')) RETURNING id`, fmt.Sprintf("question-%d", xid)).Scan(&tenant))
	defer d.SQL().Exec(`DELETE FROM tenants WHERE id=$1`, tenant)
	must(d.SQL().QueryRow(`INSERT INTO exams(tenant_id,unique_code,title,status,duration_minutes,starts_at,ends_at) VALUES($1,$2,'Exam','draft',60,now()+interval '1 day',now()+interval '2 days') RETURNING id`, tenant, fmt.Sprintf("%08d", xid%100000000)).Scan(&exam))
	app := &App{DB: d, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), R: web.NewRenderer()}
	owner := &auth.User{ID: user, TenantID: tenant, WorkspaceRole: "owner"}
	post := func(v url.Values, modal bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "/app/exams/1/questions", strings.NewReader(v.Encode()))
		r.SetPathValue("id", strconv.FormatInt(exam, 10))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if modal {
			r.Header.Set("X-Question-Dialog", "1")
		}
		r = r.WithContext(auth.WithUser(r.Context(), owner))
		w := httptest.NewRecorder()
		app.CreateQuestion(w, r)
		return w
	}
	bad := post(url.Values{"type": {"descriptive"}, "score": {"1"}}, true)
	if bad.Code != http.StatusUnprocessableEntity || !strings.Contains(bad.Body.String(), `"Field":"body"`) {
		t.Fatalf("validation: %d %s", bad.Code, bad.Body.String())
	}
	valid := url.Values{"type": {"descriptive"}, "score": {"1"}, "body": {"Example"}}
	// The no-script page must preserve all six submitted option rows on errors.
	badFallback := post(url.Values{"type": {"single_choice"}, "body": {"keep"}, "score": {"1"}, "opt_text": {"one", "two", "three", "four", "five", "six"}}, false)
	if badFallback.Code != http.StatusOK || !strings.Contains(badFallback.Body.String(), `value="five"`) || !strings.Contains(badFallback.Body.String(), `value="six"`) {
		t.Fatalf("fallback lost options: %d", badFallback.Code)
	}
	w := post(valid, true)
	if w.Code != http.StatusCreated || !strings.Contains(w.Body.String(), `"created":true`) {
		t.Fatalf("create: %d %s", w.Code, w.Body.String())
	}
	w = post(valid, false)
	if w.Code != http.StatusSeeOther {
		t.Fatalf("fallback create: %d %s", w.Code, w.Body.String())
	}
	// A concurrent publication holds the same exam row lock. Insertion must
	// wait, re-read the committed state, and refuse the question.
	tx, err := d.SQL().Begin()
	must(err)
	defer tx.Rollback()
	_, err = tx.Exec(`UPDATE exams SET status='published' WHERE id=$1`, exam)
	must(err)
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- post(valid, true) }()
	select {
	case early := <-done:
		t.Fatalf("insert did not wait for publication: %d", early.Code)
	case <-time.After(100 * time.Millisecond):
	}
	must(tx.Commit())
	select {
	case concurrent := <-done:
		if concurrent.Code != http.StatusConflict {
			t.Fatalf("concurrent insert: %d %s", concurrent.Code, concurrent.Body.String())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("insert did not finish after publication")
	}
	w = post(valid, true)
	if w.Code != http.StatusConflict {
		t.Fatalf("published create: %d %s", w.Code, w.Body.String())
	}
	var count int
	must(d.SQL().QueryRow(`SELECT count(*) FROM questions WHERE exam_id=$1`, exam).Scan(&count))
	if count != 2 {
		t.Fatalf("unexpected count %d", count)
	}
}
