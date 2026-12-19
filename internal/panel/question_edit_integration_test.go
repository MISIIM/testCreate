package panel

import (
	"context"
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
	"time"

	"github.com/misiim/omegaform/internal/auth"
	"github.com/misiim/omegaform/internal/db"
	"github.com/misiim/omegaform/internal/engine"
	"github.com/misiim/omegaform/web"
)

func TestPublishedExamQuestionAndScheduleEditing(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	d, err := db.Open(dsn, 16, 8, "exam_app")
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
	var xid, tenant, other, uid, exam, question int64
	must(d.SQL().QueryRow(`SELECT txid_current()`).Scan(&xid))
	must(d.SQL().QueryRow(`INSERT INTO users(full_name,mobile) VALUES('test',$1) RETURNING id`, fmt.Sprintf("question-edit-%d", xid)).Scan(&uid))
	defer d.SQL().Exec(`DELETE FROM users WHERE id=$1`, uid)
	must(d.SQL().QueryRow(`INSERT INTO tenants(name,slug,plan_id) VALUES('edit',$1,(SELECT id FROM plans WHERE code='free')) RETURNING id`, fmt.Sprintf("edit-%d", xid)).Scan(&tenant))
	defer d.SQL().Exec(`DELETE FROM tenants WHERE id=$1`, tenant)
	must(d.SQL().QueryRow(`INSERT INTO tenants(name,slug,plan_id) VALUES('foreign',$1,(SELECT id FROM plans WHERE code='free')) RETURNING id`, fmt.Sprintf("edit-other-%d", xid)).Scan(&other))
	defer d.SQL().Exec(`DELETE FROM tenants WHERE id=$1`, other)
	code := fmt.Sprintf("%08d", xid%100000000)
	must(d.SQL().QueryRow(`INSERT INTO exams(tenant_id,unique_code,title,status,duration_minutes,starts_at,ends_at,settings) VALUES($1,$2,'Edit exam','published',60,now()-interval '1 hour',now()+interval '2 hours','{"access_mode":"open","shuffle":false}') RETURNING id`, tenant, code).Scan(&exam))
	must(d.SQL().QueryRow(`INSERT INTO questions(exam_id,type,body_html,body_html_clean,score,sort_order,options,answer_key) VALUES($1,'single_choice','Original','Original',1,1,'[{"id":"a","text":"Old A","extra":"keep"},{"id":"b","text":"Old B"}]','{"a":{"correct":true,"weight":0.5,"extra":"keep"},"b":{"correct":false,"weight":1}}') RETURNING id`, exam).Scan(&question))
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	a := &App{DB: d, Log: log, R: web.NewRenderer()}
	eng := &engine.App{DB: d, Log: log, R: web.NewRenderer()}
	owner := &auth.User{ID: uid, TenantID: tenant, WorkspaceRole: "owner"}
	viewer := &auth.User{ID: uid, TenantID: tenant, WorkspaceRole: "viewer"}
	foreign := &auth.User{ID: uid, TenantID: other, WorkspaceRole: "owner"}
	request := func(u *auth.User, method string, values url.Values, h func(http.ResponseWriter, *http.Request)) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "/app/exams/1/questions/1/edit", strings.NewReader(values.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.SetPathValue("id", strconv.FormatInt(exam, 10))
		r.SetPathValue("question", strconv.FormatInt(question, 10))
		r = r.WithContext(auth.WithUser(r.Context(), u))
		w := httptest.NewRecorder()
		h(w, r)
		return w
	}
	get := request(owner, "GET", nil, a.EditQuestionForm)
	if get.Code != 200 || !strings.Contains(get.Body.String(), "Old A") {
		t.Fatalf("published edit form %d %s", get.Code, get.Body)
	}
	detail := request(owner, "GET", nil, a.ExamDetail)
	if detail.Code != 200 || !strings.Contains(detail.Body.String(), fmt.Sprintf("/questions/%d/edit", question)) || !strings.Contains(detail.Body.String(), `id="schedule_starts_date"`) {
		t.Fatalf("published detail %d", detail.Code)
	}
	var revision string
	must(d.SQL().QueryRow(`SELECT xmin::text FROM questions WHERE id=$1`, question).Scan(&revision))
	values := url.Values{"revision": {revision}, "type": {"single_choice"}, "body": {"Updated"}, "score": {"2"}, "opt_text": {"New A", "New B", "New C", "", "", ""}, "opt_correct": {"1"}}
	if w := request(viewer, "POST", values, a.UpdateQuestion); w.Code != 403 {
		t.Fatalf("viewer: %d", w.Code)
	}
	if w := request(foreign, "POST", values, a.UpdateQuestion); w.Code != 404 {
		t.Fatalf("foreign: %d", w.Code)
	}
	bad := url.Values{}
	for k, v := range values {
		bad[k] = append([]string(nil), v...)
	}
	bad.Set("opt_correct", "0")
	bad.Add("opt_correct", "1")
	if w := request(owner, "POST", bad, a.UpdateQuestion); w.Code != 200 || !strings.Contains(w.Body.String(), "سؤال تک‌گزینه‌ای باید یک پاسخ درست") || !strings.Contains(w.Body.String(), "New A") {
		t.Fatalf("validation: %d %s", w.Code, w.Body)
	}
	if w := request(owner, "POST", values, a.UpdateQuestion); w.Code != 303 {
		t.Fatalf("update: %d %s", w.Code, w.Body)
	}
	var body, opt, key string
	var score float64
	must(d.SQL().QueryRow(`SELECT body_html_clean,options::text,answer_key::text,score FROM questions WHERE id=$1`, question).Scan(&body, &opt, &key, &score))
	if body != "Updated" || score != 2 || !strings.Contains(opt, `"extra": "keep"`) || !strings.Contains(opt, `"text": "New C"`) || !strings.Contains(key, `"weight": 0.5`) {
		t.Fatalf("content/metadata lost: %q %s %s %v", body, opt, key, score)
	}
	if w := request(owner, "POST", values, a.UpdateQuestion); w.Code != 409 {
		t.Fatalf("stale update: %d", w.Code)
	}
	// Start uses the real participant handler and locks the same exam row.
	r := httptest.NewRequest("POST", "/e/"+code+"/start", strings.NewReader(url.Values{"name": {"Participant"}, "identifier": {"participant"}}.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.SetPathValue("code", code)
	w := httptest.NewRecorder()
	eng.Start(w, r)
	if w.Code != 303 || !strings.HasSuffix(w.Header().Get("Location"), "/take") {
		t.Fatalf("start %d %s", w.Code, w.Header().Get("Location"))
	}
	if w = request(owner, "GET", nil, a.EditQuestionForm); w.Code != 409 {
		t.Fatalf("started GET: %d", w.Code)
	}
	if w = request(owner, "POST", values, a.UpdateQuestion); w.Code != 409 {
		t.Fatalf("started POST: %d", w.Code)
	}
	if detail = request(owner, "GET", nil, a.ExamDetail); detail.Code != 200 || strings.Contains(detail.Body.String(), fmt.Sprintf("/questions/%d/edit", question)) {
		t.Fatal("started exam still exposes question editing")
	}
	var before, after time.Time
	must(d.SQL().QueryRow(`SELECT expires_at FROM attempts WHERE exam_id=$1`, exam).Scan(&before))
	start, end := time.Now().Add(-time.Hour), time.Now().Add(5*time.Hour)
	dates := url.Values{"starts_date": {fmtJalaliDate(start)}, "starts_time": {fmtJalaliClock(start)}, "ends_date": {fmtJalaliDate(end)}, "ends_time": {fmtJalaliClock(end)}}
	w = request(owner, "POST", dates, a.UpdateSchedule)
	if w.Code != 303 || !strings.Contains(w.Header().Get("Location"), "schedule=saved") {
		t.Fatalf("published schedule %d %s", w.Code, w.Body)
	}
	must(d.SQL().QueryRow(`SELECT expires_at FROM attempts WHERE exam_id=$1`, exam).Scan(&after))
	if !before.Equal(after) {
		t.Fatal("existing deadline changed")
	}
	// Verify the real engine exposes and grades the changed key, not the old key.
	startRequest := httptest.NewRequest("POST", "/e/"+code+"/start", strings.NewReader(url.Values{"name": {"Second participant"}, "identifier": {"second"}}.Encode()))
	startRequest.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	startRequest.SetPathValue("code", code)
	startReply := httptest.NewRecorder()
	eng.Start(startReply, startRequest)
	if startReply.Code != 303 || !strings.HasSuffix(startReply.Header().Get("Location"), "/take") {
		t.Fatalf("second start %d", startReply.Code)
	}
	cookies := startReply.Result().Cookies()
	if len(cookies) == 0 {
		t.Fatal("missing attempt cookie")
	}
	api := func(path, payload string, handler func(http.ResponseWriter, *http.Request)) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "/e/"+code+path, strings.NewReader(payload))
		r.SetPathValue("code", code)
		for _, c := range cookies {
			r.AddCookie(c)
		}
		w := httptest.NewRecorder()
		handler(w, r)
		return w
	}
	if reply := api("/answer", fmt.Sprintf(`{"q":%d,"seq":1,"options":["b"]}`, question), eng.Answer); reply.Code != 200 {
		t.Fatalf("answer %d %s", reply.Code, reply.Body)
	}
	if reply := api("/submit", `{}`, eng.Submit); reply.Code != 200 {
		t.Fatalf("submit %d %s", reply.Code, reply.Body)
	}
	var grade float64
	must(d.SQL().QueryRow(`SELECT score FROM attempts WHERE exam_id=$1 AND participant_identifier='second'`, exam).Scan(&grade))
	if grade != 2 {
		t.Fatalf("edited answer key grade = %v", grade)
	}
	// Direct scoped writes cannot bypass the lock, even after all attempts are soft-deleted.
	_, err = d.SQL().Exec(`UPDATE attempts SET deleted_at=now() WHERE exam_id=$1`, exam)
	must(err)
	err = d.InScope(context.Background(), db.Scope{TenantID: tenant}, func(ctx context.Context, tx *sql.Tx) error {
		_, e := tx.ExecContext(ctx, `UPDATE questions SET body_html_clean='bad' WHERE id=$1`, question)
		return e
	})
	if err == nil {
		t.Fatal("question trigger allowed edit after soft deleted attempts")
	}

}
