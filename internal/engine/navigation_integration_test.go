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

func TestForwardOnlyNavigationIntegration(t *testing.T) {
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
	var xid, tenant, exam, attempt int64
	must(d.SQL().QueryRow(`SELECT txid_current()`).Scan(&xid))
	code := fmt.Sprintf("%08d", xid%100000000)
	must(d.SQL().QueryRow(`INSERT INTO tenants(name,slug,plan_id) VALUES('nav',$1,(SELECT id FROM plans WHERE code='free')) RETURNING id`, fmt.Sprintf("nav-%d", xid)).Scan(&tenant))
	defer d.SQL().Exec(`DELETE FROM tenants WHERE id=$1`, tenant)
	must(d.SQL().QueryRow(`INSERT INTO exams(tenant_id,unique_code,title,status,duration_minutes,starts_at,ends_at,settings) VALUES($1,$2,'nav','published',60,now()-interval '1 hour',now()+interval '1 hour','{"allow_back":false}') RETURNING id`, tenant, code).Scan(&exam))
	var qs [3]int64
	for i := range qs {
		must(d.SQL().QueryRow(`INSERT INTO questions(exam_id,type,body_html,body_html_clean,score,sort_order) VALUES($1,'descriptive','body','body',1,$2) RETURNING id`, exam, i).Scan(&qs[i]))
	}
	token := sha256.Sum256([]byte("navigation-token"))
	order, _ := json.Marshal(qs)
	must(d.SQL().QueryRow(`INSERT INTO attempts(exam_id,tenant_id,participant_name,participant_identifier,participant_identifier_norm,participant_identifier_hash,session_token_hash,question_order,expires_at,allow_back) VALUES($1,$2,'P','id','id',decode('aa','hex'),$3,$4,now()+interval '1 hour',false) RETURNING id`, exam, tenant, token[:], string(order)).Scan(&attempt))
	app := &App{DB: d, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), R: web.NewRenderer()}
	req := func(path, body string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest("POST", "/e/"+code+path, strings.NewReader(body))
		r.SetPathValue("code", code)
		r.AddCookie(&http.Cookie{Name: attemptCookie(code), Value: "navigation-token"})
		w := httptest.NewRecorder()
		switch path {
		case "/advance":
			app.Advance(w, r)
		case "/answer":
			app.Answer(w, r)
		case "/state":
			app.State(w, r)
		}
		return w
	}
	payload := func(q int64, seq, pos int, text string) string {
		return fmt.Sprintf(`{"q":%d,"seq":%d,"position":%d,"options":[],"text":%q}`, q, seq, pos, text)
	}
	if w := req("/answer", payload(qs[1], 1, 0, "future")); w.Code != 409 {
		t.Fatalf("future answer: %d %s", w.Code, w.Body)
	}
	if w := req("/answer", payload(qs[0], 1, 0, "first")); w.Code != 200 {
		t.Fatalf("first answer: %d %s", w.Code, w.Body)
	}
	// Concurrent duplicate retries may race; both receive success but cursor advances once.
	input := payload(qs[0], 2, 0, "final first")
	var wg sync.WaitGroup
	out := make([]*httptest.ResponseRecorder, 2)
	for i := range out {
		wg.Add(1)
		go func(i int) { defer wg.Done(); out[i] = req("/advance", input) }(i)
	}
	wg.Wait()
	for _, w := range out {
		if w.Code != 200 {
			t.Fatalf("duplicate advance: %d %s", w.Code, w.Body)
		}
	}
	var pos int
	var text string
	must(d.SQL().QueryRow(`SELECT current_position FROM attempts WHERE id=$1`, attempt).Scan(&pos))
	must(d.SQL().QueryRow(`SELECT descriptive_text FROM attempt_answers WHERE attempt_id=$1 AND question_id=$2`, attempt, qs[0]).Scan(&text))
	if pos != 1 || text != "final first" {
		t.Fatalf("atomic advance: %d %s", pos, text)
	}
	if w := req("/answer", payload(qs[0], 100, 0, "tamper")); w.Code != 409 {
		t.Fatalf("edited locked answer: %d %s", w.Code, w.Body)
	}
	if w := req("/advance", payload(qs[0], 2, 0, "different")); w.Code != 409 {
		t.Fatalf("wrong retry: %d %s", w.Code, w.Body)
	}
	if w := req("/advance", payload(qs[2], 3, 2, "skip")); w.Code != 400 && w.Code != 409 {
		t.Fatalf("jump: %d %s", w.Code, w.Body)
	}
	w := req("/state", "")
	var state struct {
		AllowBack bool  `json:"allow_back"`
		Position  int   `json:"position"`
		LastSeq   int64 `json:"last_seq"`
	}
	must(json.Unmarshal(w.Body.Bytes(), &state))
	if state.AllowBack || state.Position != 1 || state.LastSeq != 2 {
		t.Fatalf("resume: %#v %s", state, w.Body)
	}
	// A cursor cannot advance after the deadline, but the same answer can
	// still be saved during the pre-existing grace period.
	_, err = d.SQL().Exec(`UPDATE attempts SET started_at=clock_timestamp()-interval '1 minute', expires_at=clock_timestamp()-interval '5 seconds' WHERE id=$1`, attempt)
	must(err)
	if w := req("/advance", payload(qs[1], 3, 1, "grace")); w.Code != 409 {
		t.Fatalf("grace advance: %d %s", w.Code, w.Body)
	}
	if w := req("/answer", payload(qs[1], 3, 1, "grace")); w.Code != 200 {
		t.Fatalf("grace answer: %d %s", w.Code, w.Body)
	}
	_, err = d.SQL().Exec(`UPDATE attempts SET expires_at=clock_timestamp()+interval '1 hour' WHERE id=$1`, attempt)
	must(err)
	// A save which won the race with advance is accepted if the payload is identical.
	if w := req("/advance", payload(qs[1], 3, 1, "grace")); w.Code != 200 {
		t.Fatalf("saved-then-advance: %d %s", w.Code, w.Body)
	}

	if w := req("/answer", payload(qs[1], 4, 1, "late")); w.Code != 409 {
		t.Fatalf("skip locked: %d %s", w.Code, w.Body)
	}
	// An intentionally blank response advances once and is still blank.
	_, err = d.SQL().Exec(`UPDATE attempts SET current_position=0 WHERE id=$1`, attempt)
	must(err)
	_, err = d.SQL().Exec(`DELETE FROM attempt_answers WHERE attempt_id=$1`, attempt)
	must(err)
	if w := req("/advance", payload(qs[0], 7, 0, "")); w.Code != 200 {
		t.Fatalf("blank skip: %d %s", w.Code, w.Body)
	}
	must(d.SQL().QueryRow(`SELECT descriptive_text FROM attempt_answers WHERE attempt_id=$1 AND question_id=$2`, attempt, qs[0]).Scan(&text))
	if text != "" {
		t.Fatal("skip was not blank")
	}
	// Existing attempts retain unrestricted review.
	_, err = d.SQL().Exec(`UPDATE attempts SET allow_back=true WHERE id=$1`, attempt)
	must(err)
	if w := req("/answer", payload(qs[0], 8, 0, "revised")); w.Code != 200 {
		t.Fatalf("back allowed: %d %s", w.Code, w.Body)
	}
	if w := req("/advance", payload(qs[1], 6, 1, "")); w.Code != 409 {
		t.Fatalf("unnecessary advance: %d", w.Code)
	}
}
