package engine

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/misiim/omegaform/internal/db"
	"github.com/misiim/omegaform/web"
)

func TestMonitoringDeduplicationAndTermination(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	d, err := db.Open(dsn, 12, 4, "exam_app")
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
	var xid, tenant, exam, q int64
	must(d.SQL().QueryRow(`SELECT txid_current()`).Scan(&xid))
	code := fmt.Sprintf("%08d", xid%100000000)
	must(d.SQL().QueryRow(`INSERT INTO tenants(name,slug,plan_id) VALUES('monitor',$1,(SELECT id FROM plans WHERE code='free')) RETURNING id`, fmt.Sprintf("monitor-%d", xid)).Scan(&tenant))
	defer d.SQL().Exec(`DELETE FROM tenants WHERE id=$1`, tenant)
	must(d.SQL().QueryRow(`INSERT INTO exams(tenant_id,unique_code,title,status,duration_minutes,starts_at,ends_at,settings) VALUES($1,$2,'monitor','published',60,now()-interval '1 hour',now()+interval '1 hour','{"monitor_mode":"terminate","monitor_limit":1}') RETURNING id`, tenant, code).Scan(&exam))
	must(d.SQL().QueryRow(`INSERT INTO questions(exam_id,type,body_html,body_html_clean,score,sort_order) VALUES($1,'descriptive','q','q',2,1) RETURNING id`, exam).Scan(&q))
	app := &App{DB: d, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), R: web.NewRenderer()}
	makeAttempt := func(token, mode string, limit int) int64 {
		t.Helper()
		h := sha256.Sum256([]byte(token))
		var id int64
		must(d.SQL().QueryRow(`INSERT INTO attempts(exam_id,tenant_id,participant_name,participant_identifier,participant_identifier_norm,participant_identifier_hash,session_token_hash,question_order,expires_at,monitor_mode,monitor_limit) VALUES($1,$2,'P',$3,$3,decode('aa','hex'),$4,$5,now()+interval '1 hour',$6,$7) RETURNING id`, exam, tenant, token, h[:], fmt.Sprintf("[%d]", q), mode, limit).Scan(&id))
		return id
	}
	request := func(token, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest("POST", "/e/"+code+path, strings.NewReader(body))
		r.SetPathValue("code", code)
		r.AddCookie(&http.Cookie{Name: attemptCookie(code), Value: token})
		w := httptest.NewRecorder()
		switch path {
		case "/event":
			app.Event(w, r)
		case "/answer":
			app.Answer(w, r)
		case "/state":
			app.State(w, r)
		}
		return w
	}
	decoded := func(w *httptest.ResponseRecorder) map[string]any {
		t.Helper()
		var m map[string]any
		must(json.Unmarshal(w.Body.Bytes(), &m))
		return m
	}
	a := makeAttempt("strict", "terminate", 1)
	if w := request("strict", "/answer", fmt.Sprintf(`{"q":%d,"seq":1,"text":"answer","options":[]}`, q)); w.Code != 200 {
		t.Fatalf("answer %d %s", w.Code, w.Body)
	}
	if w := request("strict", "/event", `{"type":"tab_hidden"}`); w.Code != 400 {
		t.Fatalf("missing ID: %d", w.Code)
	}
	var wg sync.WaitGroup
	out := make([]*httptest.ResponseRecorder, 2)
	for i := range out {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			out[i] = request("strict", "/event", `{"type":"tab_hidden","id":"same-event"}`)
		}(i)
	}
	wg.Wait()
	for _, w := range out {
		m := decoded(w)
		if w.Code != 200 || m["count"] != float64(1) || m["terminated"] != false {
			t.Fatalf("dedup %d %s", w.Code, w.Body)
		}
	}
	state := decoded(request("strict", "/state", ""))
	if state["monitor_mode"] != "terminate" || state["exit_count"] != float64(1) || state["monitor_limit"] != float64(1) {
		t.Fatalf("state: %#v", state)
	}
	w := request("strict", "/event", `{"type":"tab_hidden","id":"second-event"}`)
	m := decoded(w)
	if w.Code != 200 || m["count"] != float64(2) || m["terminated"] != true || m["status"] != "pending_manual" {
		t.Fatalf("threshold %d %s", w.Code, w.Body)
	}
	var status, reason, text string
	var count int
	must(d.SQL().QueryRow(`SELECT status,COALESCE(termination_reason,''),tab_switch_count FROM attempts WHERE id=$1`, a).Scan(&status, &reason, &count))
	must(d.SQL().QueryRow(`SELECT descriptive_text FROM attempt_answers WHERE attempt_id=$1`, a).Scan(&text))
	if status != "pending_manual" || reason != "exit_limit" || count != 2 || text != "answer" {
		t.Fatalf("final state %s %s %d %s", status, reason, count, text)
	}
	if w := request("strict", "/answer", fmt.Sprintf(`{"q":%d,"seq":2,"text":"late"}`, q)); w.Code != 409 {
		t.Fatalf("late answer %d", w.Code)
	}
	if w := request("strict", "/event", `{"type":"tab_hidden","id":"second-event"}`); decoded(w)["count"] != float64(2) {
		t.Fatalf("terminated retry %s", w.Body)
	}
	zero := makeAttempt("zero", "terminate", 0)
	w = request("zero", "/event", `{"type":"tab_hidden","id":"first"}`)
	if decoded(w)["terminated"] != true {
		t.Fatalf("zero limit %d %s", w.Code, w.Body)
	}
	must(d.SQL().QueryRow(`SELECT tab_switch_count FROM attempts WHERE id=$1`, zero).Scan(&count))
	if count != 1 {
		t.Fatal(count)
	}
	countID := makeAttempt("count", "count", 0)
	for i := 0; i < 3; i++ {
		w = request("count", "/event", fmt.Sprintf(`{"type":"tab_hidden","id":"c%d"}`, i))
		if decoded(w)["terminated"] != false {
			t.Fatal(w.Body)
		}
	}
	must(d.SQL().QueryRow(`SELECT status,tab_switch_count FROM attempts WHERE id=$1`, countID).Scan(&status, &count))
	if status != "in_progress" || count != 3 {
		t.Fatalf("count-only %s %d", status, count)
	}
	off := makeAttempt("off", "off", 0)
	request("off", "/event", `{"type":"tab_hidden","id":"off"}`)
	must(d.SQL().QueryRow(`SELECT tab_switch_count FROM attempts WHERE id=$1`, off).Scan(&count))
	if count != 0 {
		t.Fatal("off counted")
	}
	grace := makeAttempt("grace", "terminate", 0)
	_, err = d.SQL().Exec(`UPDATE attempts SET started_at=clock_timestamp()-interval '1 hour',expires_at=clock_timestamp()-interval '5 seconds' WHERE id=$1`, grace)
	must(err)
	w = request("grace", "/event", `{"type":"tab_hidden","id":"grace"}`)
	if decoded(w)["terminated"] != false || decoded(w)["count"] != float64(0) {
		t.Fatalf("grace caused penalty: %s", w.Body)
	}
}
