package panel

import (
	"fmt"
	"html"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/misiim/omegaform/internal/auth"
	"github.com/misiim/omegaform/internal/db"
	"github.com/misiim/omegaform/web"
)

func TestResultsRefreshForAllPlans(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	d, err := db.Open(dsn, 16, 4, "exam_app")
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
	var xid int64
	must(d.SQL().QueryRow(`SELECT txid_current()`).Scan(&xid))
	app := &App{DB: d, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), R: web.NewRenderer()}
	var firstTenant, firstExam int64
	dateRE := regexp.MustCompile(`<time datetime="([^"]+)" data-results-updated>`)
	for i, plan := range []string{"free", "trial", "basic", "pro"} {
		var tenant, exam int64
		must(d.SQL().QueryRow(`INSERT INTO tenants(name,slug,plan_id,plan_expires_at) VALUES('refresh',$1,(SELECT id FROM plans WHERE code=$2),now()+interval '1 day') RETURNING id`, fmt.Sprintf("refresh-%d-%d", xid, i), plan).Scan(&tenant))
		defer d.SQL().Exec(`DELETE FROM tenants WHERE id=$1`, tenant)
		must(d.SQL().QueryRow(`INSERT INTO exams(tenant_id,unique_code,title,duration_minutes,starts_at,ends_at) VALUES($1,$2,'Refresh test',60,now()-interval '1 day',now()+interval '1 day') RETURNING id`, tenant, fmt.Sprintf("%06d%02d", xid%1000000, i)).Scan(&exam))
		if i == 0 {
			firstTenant, firstExam = tenant, exam
		}
		user := &auth.User{TenantID: tenant, ID: 1, WorkspaceRole: "owner"}
		get := func(query string) *httptest.ResponseRecorder {
			t.Helper()
			r := httptest.NewRequest("GET", fmt.Sprintf("/app/exams/%d/results%s", exam, query), nil)
			r.SetPathValue("id", strconv.FormatInt(exam, 10))
			r = r.WithContext(auth.WithUser(r.Context(), user))
			w := httptest.NewRecorder()
			app.Results(w, r)
			return w
		}
		start := time.Now().Add(-2 * time.Second)
		w := get("")
		if w.Code != 200 {
			t.Fatalf("%s initial %d", plan, w.Code)
		}
		if w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s missing no-store", plan)
		}
		bodyHTML := w.Body.String()
		for _, v := range []string{`data-results-refresh`, `data-results-refresh-status`, `data-results-auto-note hidden`, `data-results-updated`, "هنوز کسی شرکت نکرده"} {
			if !strings.Contains(bodyHTML, v) {
				t.Errorf("%s missing %s", plan, v)
			}
		}
		match := dateRE.FindStringSubmatch(bodyHTML)
		if len(match) != 2 {
			t.Fatalf("%s invalid time", plan)
		}
		stamp, e := time.Parse(time.RFC3339, html.UnescapeString(match[1]))
		must(e)
		if stamp.Before(start) || stamp.After(time.Now().Add(2*time.Second)) {
			t.Errorf("%s unexpected timestamp %s", plan, stamp)
		}
		if strings.Contains(bodyHTML, "نتایج همین‌جا زنده به‌روز می‌شوند") {
			t.Fatalf("%s misleading claim remains", plan)
		}
		_, err = d.SQL().Exec(`INSERT INTO attempts(exam_id,tenant_id,participant_name,participant_identifier,participant_identifier_norm,participant_identifier_hash,session_token_hash,question_order,expires_at) VALUES($1,$2,'New Participant',$3,$3,decode(md5($3),'hex'),decode(md5($4),'hex'),'[]',now()+interval '1 hour')`, exam, tenant, fmt.Sprintf("identity-%d", exam), fmt.Sprintf("session-%d", exam))
		must(err)
		refreshed := get("?q=New&sort=newest&status=in_progress")
		body := refreshed.Body.String()
		if refreshed.Code != 200 || !strings.Contains(body, "New Participant") || !strings.Contains(body, `data-results-updated`) || !strings.Contains(body, `data-results-url=`) {
			t.Fatalf("%s refresh missed data", plan)
		}
		if !strings.Contains(body, `q=New&amp;sort=newest&amp;status=in_progress`) {
			t.Fatalf("%s lost filter context", plan)
		}
	}
	// Many simultaneous refresh requests share the scoped DB pool safely.
	user := &auth.User{TenantID: firstTenant, ID: 1, WorkspaceRole: "owner"}
	var wg sync.WaitGroup
	failures := make(chan int, 20)
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := httptest.NewRequest("GET", fmt.Sprintf("/app/exams/%d/results", firstExam), nil)
			r.SetPathValue("id", strconv.FormatInt(firstExam, 10))
			r = r.WithContext(auth.WithUser(r.Context(), user))
			w := httptest.NewRecorder()
			app.Results(w, r)
			if w.Code != 200 || !strings.Contains(w.Body.String(), "New Participant") {
				failures <- w.Code
			}
		}()
	}
	wg.Wait()
	close(failures)
	for code := range failures {
		t.Errorf("concurrent refresh returned %d or omitted expected result", code)
	}
}
