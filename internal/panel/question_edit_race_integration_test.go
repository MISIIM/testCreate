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
	"sync"
	"testing"

	"github.com/misiim/omegaform/internal/auth"
	"github.com/misiim/omegaform/internal/db"
	"github.com/misiim/omegaform/internal/engine"
	"github.com/misiim/omegaform/web"
)

func TestQuestionEditRacesExamStart(t *testing.T) {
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
	var xid, tenant, uid int64
	must(d.SQL().QueryRow(`SELECT txid_current()`).Scan(&xid))
	must(d.SQL().QueryRow(`INSERT INTO users(full_name,mobile) VALUES('test',$1) RETURNING id`, fmt.Sprintf("edit-race-%d", xid)).Scan(&uid))
	defer d.SQL().Exec(`DELETE FROM users WHERE id=$1`, uid)
	must(d.SQL().QueryRow(`INSERT INTO tenants(name,slug,plan_id) VALUES('race',$1,(SELECT id FROM plans WHERE code='free')) RETURNING id`, fmt.Sprintf("edit-race-%d", xid)).Scan(&tenant))
	defer d.SQL().Exec(`DELETE FROM tenants WHERE id=$1`, tenant)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	panel := &App{DB: d, Log: log, R: web.NewRenderer()}
	eng := &engine.App{DB: d, Log: log, R: web.NewRenderer()}
	user := &auth.User{ID: uid, TenantID: tenant, WorkspaceRole: "owner"}
	for i := 0; i < 20; i++ {
		var exam, q int64
		code := fmt.Sprintf("%08d", (xid*31+int64(i))%100000000)
		must(d.SQL().QueryRow(`INSERT INTO exams(tenant_id,unique_code,title,status,duration_minutes,starts_at,ends_at,settings) VALUES($1,$2,'race','published',60,now()-interval '1 hour',now()+interval '1 hour','{"access_mode":"open"}') RETURNING id`, tenant, code).Scan(&exam))
		must(d.SQL().QueryRow(`INSERT INTO questions(exam_id,type,body_html,body_html_clean,score,sort_order) VALUES($1,'descriptive','old','old',1,1) RETURNING id`, exam).Scan(&q))
		var revision string
		must(d.SQL().QueryRow(`SELECT xmin::text FROM questions WHERE id=$1`, q).Scan(&revision))
		begin := make(chan struct{})
		var wg sync.WaitGroup
		wg.Add(2)
		var editResult, startResult *httptest.ResponseRecorder
		go func() {
			defer wg.Done()
			<-begin
			v := url.Values{"revision": {revision}, "type": {"descriptive"}, "body": {"new"}, "score": {"1"}, "opt_text": {"", "", "", "", "", ""}}
			r := httptest.NewRequest("POST", "/edit", strings.NewReader(v.Encode()))
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			r.SetPathValue("id", strconv.FormatInt(exam, 10))
			r.SetPathValue("question", strconv.FormatInt(q, 10))
			r = r.WithContext(auth.WithUser(r.Context(), user))
			editResult = httptest.NewRecorder()
			panel.UpdateQuestion(editResult, r)
		}()
		go func() {
			defer wg.Done()
			<-begin
			v := url.Values{"name": {"Participant"}, "identifier": {"participant"}}
			r := httptest.NewRequest("POST", "/e/"+code+"/start", strings.NewReader(v.Encode()))
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			r.SetPathValue("code", code)
			startResult = httptest.NewRecorder()
			eng.Start(startResult, r)
		}()
		close(begin)
		wg.Wait()
		if startResult.Code != http.StatusSeeOther || !strings.HasSuffix(startResult.Header().Get("Location"), "/take") {
			t.Fatalf("start %d: %d %s", i, startResult.Code, startResult.Header().Get("Location"))
		}
		if editResult.Code != http.StatusSeeOther && editResult.Code != http.StatusConflict {
			t.Fatalf("edit %d: %d %s", i, editResult.Code, editResult.Body)
		}
		var body string
		must(d.SQL().QueryRow(`SELECT body_html_clean FROM questions WHERE id=$1`, q).Scan(&body))
		if (editResult.Code == http.StatusSeeOther && body != "new") || (editResult.Code == http.StatusConflict && body != "old") {
			t.Fatalf("inconsistent result %d: %d %q", i, editResult.Code, body)
		}
		if _, e := d.SQL().Exec(`UPDATE questions SET body_html='bad' WHERE id=$1`, q); e == nil {
			t.Fatal("post-start direct content edit succeeded")
		}
	}
}
