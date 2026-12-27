package engine

import (
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/misiim/omegaform/internal/auth"
	"github.com/misiim/omegaform/internal/db"
	"github.com/misiim/omegaform/web"
)

func TestNormalizeExamIdentifierVariants(t *testing.T) {
	for _, v := range []string{"علي ١٢٣", "علی۱۲۳", "علی\u200c123"} {
		if got := auth.NormalizeExamIdentifier(v); got != "علی123" {
			t.Errorf("%q -> %q", v, got)
		}
	}
}
func TestLegacyAttemptCookieMigratesWithoutShadowing(t *testing.T) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse("https://exam.test/e/12345678/state")
	jar.SetCookies(u, []*http.Cookie{{Name: attemptCookie("12345678"), Value: "legacy", Path: "/e/12345678"}})
	req := httptest.NewRequest("GET", u.String(), nil)
	for _, c := range jar.Cookies(u) {
		req.AddCookie(c)
	}
	w := httptest.NewRecorder()
	(&App{}).refreshAttemptCookie(w, req, "12345678", time.Now().Add(time.Hour))
	jar.SetCookies(u, w.Result().Cookies())
	examCookies := jar.Cookies(u)
	root, _ := url.Parse("https://exam.test/media/some-image")
	mediaCookies := jar.Cookies(root)
	if len(examCookies) != 1 || len(mediaCookies) != 1 || examCookies[0].Value != "legacy" || mediaCookies[0].Value != "legacy" {
		t.Fatalf("exam=%v media=%v", examCookies, mediaCookies)
	}
}
func TestOneAttemptWithLegacyNormalization(t *testing.T) {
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
	var xid, tenant, exam int64
	must(d.SQL().QueryRow(`SELECT txid_current()`).Scan(&xid))
	code := fmt.Sprintf("%08d", xid%100000000)
	must(d.SQL().QueryRow(`INSERT INTO tenants(name,slug,plan_id) VALUES('norm',$1,(SELECT id FROM plans WHERE code='free')) RETURNING id`, fmt.Sprintf("normalization-%d", xid)).Scan(&tenant))
	defer d.SQL().Exec(`DELETE FROM tenants WHERE id=$1`, tenant)
	must(d.SQL().QueryRow(`INSERT INTO exams(tenant_id,unique_code,title,status,duration_minutes,starts_at,ends_at,settings) VALUES($1,$2,'test','published',60,now()-interval '1 hour',now()+interval '1 hour','{"one_attempt_only":true}') RETURNING id`, tenant, code).Scan(&exam))
	_, err = d.SQL().Exec(`INSERT INTO questions(exam_id,type,body_html,body_html_clean,score,sort_order) VALUES($1,'descriptive','body','body',1,1)`, exam)
	must(err)
	_, err = d.SQL().Exec(`INSERT INTO attempts(exam_id,tenant_id,participant_name,participant_identifier,participant_identifier_norm,participant_identifier_hash,session_token_hash,question_order,expires_at,one_attempt_only) VALUES($1,$2,'P','علي١٢٣','علي١٢٣',decode('aa','hex'),decode(md5($3),'hex'),'[]',now()+interval '1 hour',true)`, exam, tenant, fmt.Sprintf("legacy-%d", xid))
	must(err)
	app := &App{DB: d, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), R: web.NewRenderer()}
	request := func(ident string) *httptest.ResponseRecorder {
		v := url.Values{"name": {"Test Person"}, "identifier": {ident}}
		r := httptest.NewRequest("POST", "/e/"+code+"/start", strings.NewReader(v.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.SetPathValue("code", code)
		w := httptest.NewRecorder()
		app.Start(w, r)
		return w
	}
	if w := request("علی۱۲۳"); w.Code != 303 || !strings.Contains(w.Header().Get("Location"), "msg=once") {
		t.Fatalf("legacy duplicate accepted: %d %s", w.Code, w.Header().Get("Location"))
	}
	if w := request("someone-else"); w.Code != 303 || !strings.HasSuffix(w.Header().Get("Location"), "/take") {
		t.Fatalf("different participant denied: %d %s", w.Code, w.Header().Get("Location"))
	}
}
