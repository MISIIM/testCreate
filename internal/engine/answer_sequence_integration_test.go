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
	"testing"

	"github.com/misiim/omegaform/internal/db"
)

func TestStateAnswerSequenceScopedAndResume(t *testing.T) {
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
	var xid, tenant, exam, q1, q2 int64
	must(d.SQL().QueryRow(`SELECT txid_current()`).Scan(&xid))
	code := fmt.Sprintf("%08d", xid%100000000)
	must(d.SQL().QueryRow(`INSERT INTO tenants(name,slug,plan_id) VALUES('answer sequence',$1,(SELECT id FROM plans WHERE code='free')) RETURNING id`, fmt.Sprintf("answer-seq-%d", xid)).Scan(&tenant))
	defer d.SQL().Exec(`DELETE FROM tenants WHERE id=$1`, tenant)
	must(d.SQL().QueryRow(`INSERT INTO exams(tenant_id,unique_code,title,status,duration_minutes,starts_at,ends_at) VALUES($1,$2,'test','published',60,now()-interval '1 hour',now()+interval '1 hour') RETURNING id`, tenant, code).Scan(&exam))
	for i, p := range []*int64{&q1, &q2} {
		must(d.SQL().QueryRow(`INSERT INTO questions(exam_id,type,body_html,body_html_clean,score,sort_order) VALUES($1,'descriptive','body','body',1,$2) RETURNING id`, exam, i).Scan(p))
	}
	order, _ := json.Marshal([]int64{q1, q2})
	createAttempt := func(token, ident string) int64 {
		t.Helper()
		h := sha256.Sum256([]byte(token))
		var id int64
		must(d.SQL().QueryRow(`INSERT INTO attempts(exam_id,tenant_id,participant_name,participant_identifier,participant_identifier_norm,participant_identifier_hash,session_token_hash,question_order,expires_at) VALUES($1,$2,'Participant',$3,$3,decode(md5($3),'hex'),$4,$5,now()+interval '1 hour') RETURNING id`, exam, tenant, ident, h[:], string(order)).Scan(&id))
		return id
	}
	attempt := createAttempt("token-one", "first")
	other := createAttempt("token-two", "second")
	app := &App{DB: d, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	state := func(token string) map[string]any {
		t.Helper()
		r := httptest.NewRequest("GET", "/e/"+code+"/state", nil)
		r.SetPathValue("code", code)
		if token != "" {
			r.AddCookie(&http.Cookie{Name: attemptCookie(code), Value: token})
		}
		w := httptest.NewRecorder()
		app.State(w, r)
		if token == "" {
			if w.Code != 401 {
				t.Fatalf("anonymous status %d", w.Code)
			}
			return nil
		}
		if w.Code != 200 {
			t.Fatalf("state: %d %s", w.Code, w.Body.String())
		}
		var body map[string]any
		must(json.Unmarshal(w.Body.Bytes(), &body))
		return body
	}
	state("")
	if state("token-one")["last_seq"] != float64(0) {
		t.Fatal("initial sequence not zero")
	}
	for _, x := range []struct{ a, q, seq int64 }{{attempt, q1, 19}, {attempt, q2, 7}, {other, q1, 9000}} {
		_, e := d.SQL().Exec(`INSERT INTO attempt_answers(exam_id,tenant_id,attempt_id,question_id,selected_options,descriptive_text,client_seq) VALUES($1,$2,$3,$4,'[]','server',$5)`, exam, tenant, x.a, x.q, x.seq)
		must(e)
	}
	if got := state("token-one")["last_seq"]; got != float64(19) {
		t.Fatalf("sequence leaked or wrong: %v", got)
	}
	answer := func(seq int) map[string]any {
		t.Helper()
		body := fmt.Sprintf(`{"q":%d,"seq":%d,"text":"updated","options":[]}`, q1, seq)
		r := httptest.NewRequest("POST", "/e/"+code+"/answer", strings.NewReader(body))
		r.SetPathValue("code", code)
		r.AddCookie(&http.Cookie{Name: attemptCookie(code), Value: "token-one"})
		w := httptest.NewRecorder()
		app.Answer(w, r)
		if w.Code != 200 {
			t.Fatalf("answer: %d %s", w.Code, w.Body.String())
		}
		var result map[string]any
		must(json.Unmarshal(w.Body.Bytes(), &result))
		return result
	}
	if result := answer(19); result["stale"] != true {
		t.Fatalf("old sequence not reported stale: %v", result)
	}
	if result := answer(20); result["ok"] != true || result["stale"] == true {
		t.Fatalf("resumed answer not stored: %v", result)
	}
	if got := state("token-one")["last_seq"]; got != float64(20) {
		t.Fatalf("sequence did not advance: %v", got)
	}
}
