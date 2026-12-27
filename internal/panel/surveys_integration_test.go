package panel

import (
	"database/sql"
	"encoding/csv"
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
	"time"

	"github.com/misiim/omegaform/internal/auth"
	"github.com/misiim/omegaform/internal/db"
	"github.com/misiim/omegaform/web"
)

func TestSurveyLifecycleIntegration(t *testing.T) {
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
	var xid, uid, tenant, other int64
	must(d.SQL().QueryRow(`SELECT txid_current()`).Scan(&xid))
	must(d.SQL().QueryRow(`INSERT INTO users(full_name,mobile) VALUES('Survey test',$1) RETURNING id`, fmt.Sprintf("survey-%d", xid)).Scan(&uid))
	defer d.SQL().Exec(`DELETE FROM users WHERE id=$1`, uid)
	must(d.SQL().QueryRow(`INSERT INTO tenants(name,slug,plan_id) VALUES('Survey',$1,(SELECT id FROM plans WHERE code='free')) RETURNING id`, fmt.Sprintf("survey-%d", xid)).Scan(&tenant))
	defer d.SQL().Exec(`DELETE FROM tenants WHERE id=$1`, tenant)
	must(d.SQL().QueryRow(`INSERT INTO tenants(name,slug,plan_id) VALUES('Other',$1,(SELECT id FROM plans WHERE code='free')) RETURNING id`, fmt.Sprintf("survey-other-%d", xid)).Scan(&other))
	defer d.SQL().Exec(`DELETE FROM tenants WHERE id=$1`, other)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	svc := auth.New(d, log, []byte("testing-secret"), false)
	a := &App{DB: d, Log: log, R: web.NewRenderer(), Auth: svc, BaseURL: "https://example.test"}
	owner := &auth.User{ID: uid, TenantID: tenant, WorkspaceRole: "owner"}
	request := func(u *auth.User, method, path string, values url.Values, id int64, code string, cookie *http.Cookie, handler func(http.ResponseWriter, *http.Request)) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(values.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if id != 0 {
			r.SetPathValue("id", strconv.FormatInt(id, 10))
		}
		if code != "" {
			r.SetPathValue("code", code)
		}
		if cookie != nil {
			r.AddCookie(cookie)
		}
		if u != nil {
			r = r.WithContext(auth.WithUser(r.Context(), u))
		}
		w := httptest.NewRecorder()
		handler(w, r)
		return w
	}
	created := request(owner, "POST", "/app/surveys", url.Values{"title": {"Test"}, "identity": {"anonymous"}}, 0, "", nil, a.CreateSurvey)
	if created.Code != 303 {
		t.Fatalf("create: %d %s", created.Code, created.Body.String())
	}
	var id int64
	var code string
	must(d.SQL().QueryRow(`SELECT id,code FROM surveys WHERE tenant_id=$1`, tenant).Scan(&id, &code))
	detail := request(owner, "GET", "/app/surveys/1", nil, id, "", nil, a.SurveyDetail)
	if detail.Code != 200 || !strings.Contains(detail.Body.String(), "افزودن سؤال") {
		t.Fatalf("detail: %d %s", detail.Code, detail.Body.String())
	}
	question := request(owner, "POST", "/app/surveys/1/questions", url.Values{"body": {"Choose"}, "type": {"single_choice"}, "options": {"First\nSecond"}, "required": {"on"}}, id, "", nil, a.CreateSurveyQuestion)
	if question.Code != 303 {
		t.Fatalf("question: %d %s", question.Code, question.Body.String())
	}
	question = request(owner, "POST", "/app/surveys/1/questions", url.Values{"body": {"Comment"}, "type": {"long_text"}}, id, "", nil, a.CreateSurveyQuestion)
	if question.Code != 303 {
		t.Fatalf("question: %d %s", question.Code, question.Body.String())
	}
	var qid int64
	must(d.SQL().QueryRow(`SELECT id FROM survey_questions WHERE survey_id=$1 AND body='Choose'`, id).Scan(&qid))
	preview := request(owner, "GET", "/app/surveys/1/preview", nil, id, "", nil, a.SurveyPreview)
	if preview.Code != 200 || !strings.Contains(preview.Body.String(), "پیش‌نمایش") {
		t.Fatalf("preview: %d %s", preview.Code, preview.Body.String())
	}
	publish := request(owner, "POST", "/app/surveys/1/status", url.Values{"action": {"publish"}}, id, "", nil, a.SurveyStatus)
	if publish.Code != 303 || strings.Contains(publish.Header().Get("Location"), "limit") {
		t.Fatalf("publish: %d %s", publish.Code, publish.Body.String())
	}
	page := request(nil, "GET", "/s/"+code, nil, 0, code, nil, a.SurveyPublic)
	if page.Code != 200 || !strings.Contains(page.Body.String(), "Choose") {
		t.Fatalf("public page: %d %s", page.Code, page.Body.String())
	}
	if !strings.Contains(page.Body.String(), "اطلاعات شناسایی را در پاسخ ننویسید") || !strings.Contains(page.Body.String(), "کوکی و تقریبی") {
		t.Fatal("anonymous survey privacy information missing")
	}
	if page.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Fatal("referrer policy missing")
	}
	var cookie *http.Cookie
	for _, c := range page.Result().Cookies() {
		if c.Name == surveyCookieName(code) {
			cookie = c
		}
	}
	if cookie == nil || !cookie.HttpOnly {
		t.Fatal("missing browser marker cookie")
	}
	values := url.Values{"q_" + strconv.FormatInt(qid, 10): {"0"}, "name": {"Injected identity"}}
	// Same browser sends two concurrent requests: at most one response is committed.
	var wg sync.WaitGroup
	responses := make([]*httptest.ResponseRecorder, 2)
	for i := range responses {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			responses[i] = request(nil, "POST", "/s/"+code, values, 0, code, cookie, a.SubmitSurvey)
		}(i)
	}
	wg.Wait()
	successes := 0
	for _, w := range responses {
		if w.Code == 303 {
			successes++
		}
	}
	if successes != 1 {
		t.Fatalf("concurrent successes %d", successes)
	}
	var n int
	var name string
	must(d.SQL().QueryRow(`SELECT count(*),coalesce(max(respondent_name),'') FROM survey_responses WHERE survey_id=$1`, id).Scan(&n, &name))
	if n != 1 || name != "" {
		t.Fatalf("response privacy: %d %q", n, name)
	}
	locked := request(owner, "POST", "/app/surveys/1/questions", url.Values{"body": {"Late"}, "type": {"short_text"}}, id, "", nil, a.CreateSurveyQuestion)
	if !strings.Contains(locked.Body.String(), "قابل تغییر نیستند") {
		t.Fatalf("unlocked after response: %d %s", locked.Code, locked.Body.String())
	}
	result := request(owner, "GET", "/app/surveys/1/results", nil, id, "", nil, a.SurveyResults)
	if result.Code != 200 || !strings.Contains(result.Body.String(), "First") || !strings.Contains(result.Body.String(), "۱ انتخاب") {
		t.Fatalf("results %d %s", result.Code, result.Body.String())
	}
	if result.Header().Get("Cache-Control") != "no-store" || !strings.Contains(result.Body.String(), "data-survey-chart") || !strings.Contains(result.Body.String(), "value=\"100.0\"") {
		t.Fatal("ordinary private chart missing or incorrect")
	}
	outsider := &auth.User{ID: uid, TenantID: other, WorkspaceRole: "owner"}
	foreign := request(outsider, "GET", "/app/surveys/1/results", nil, id, "", nil, a.SurveyResults)
	if foreign.Code != 404 {
		t.Fatalf("cross-tenant results: %d", foreign.Code)
	}
	viewer := &auth.User{ID: uid, TenantID: tenant, WorkspaceRole: "viewer"}
	denied := request(viewer, "GET", "/app/surveys/1/results", nil, id, "", nil, a.SurveyResults)
	if denied.Code != 403 {
		t.Fatalf("viewer results: %d", denied.Code)
	}
	export := request(owner, "GET", "/app/surveys/1/results.csv", nil, id, "", nil, a.ExportSurveyResults)
	if export.Code != 200 {
		t.Fatalf("export %d", export.Code)
	}
	reader := csv.NewReader(strings.NewReader(strings.TrimPrefix(export.Body.String(), "\ufeff")))
	records, e := reader.ReadAll()
	must(e)
	if len(records) != 2 || !strings.Contains(strings.Join(records[1], ","), "First") {
		t.Fatalf("CSV: %#v", records)
	}
	// Identified survey: required multi-choice validation, escaped output and CSV formulas.
	created = request(owner, "POST", "/app/surveys", url.Values{"title": {"Identified"}, "identity": {"identified"}}, 0, "", nil, a.CreateSurvey)
	if created.Code != 303 {
		t.Fatalf("identified create %d", created.Code)
	}
	var id2, q2 int64
	var code2 string
	must(d.SQL().QueryRow(`SELECT id,code FROM surveys WHERE tenant_id=$1 AND title='Identified'`, tenant).Scan(&id2, &code2))
	question = request(owner, "POST", "/app/surveys/1/questions", url.Values{"body": {"Multi"}, "type": {"multi_choice"}, "options": {"A\nB"}, "required": {"on"}}, id2, "", nil, a.CreateSurveyQuestion)
	if question.Code != 303 {
		t.Fatalf("multi create %d", question.Code)
	}
	must(d.SQL().QueryRow(`SELECT id FROM survey_questions WHERE survey_id=$1`, id2).Scan(&q2))
	publish = request(owner, "POST", "/app/surveys/1/status", url.Values{"action": {"publish"}}, id2, "", nil, a.SurveyStatus)
	if strings.Contains(publish.Header().Get("Location"), "limit") {
		t.Fatal("identified publish failed")
	}
	page = request(nil, "GET", "/s/"+code2, nil, 0, code2, nil, a.SurveyPublic)
	if !strings.Contains(page.Body.String(), "نام با پاسخ ثبت می‌شود") || !strings.Contains(page.Body.String(), "هویت بررسی نمی‌شود") {
		t.Fatal("identified survey privacy information missing")
	}
	var cookie2 *http.Cookie
	for _, c := range page.Result().Cookies() {
		if c.Name == surveyCookieName(code2) {
			cookie2 = c
		}
	}
	if cookie2 == nil {
		t.Fatal("missing identified cookie")
	}
	invalid := request(nil, "POST", "/s/"+code2, url.Values{"name": {"Alice"}, "q_" + strconv.FormatInt(q2, 10): {"9"}}, 0, code2, cookie2, a.SubmitSurvey)
	if invalid.Code != 200 || !strings.Contains(invalid.Body.String(), "معتبر نیست") {
		t.Fatalf("invalid option %d %s", invalid.Code, invalid.Body.String())
	}
	valid := request(nil, "POST", "/s/"+code2, url.Values{"name": {"=1+1"}, "mobile": {"<b>"}, "q_" + strconv.FormatInt(q2, 10): {"0", "1"}}, 0, code2, cookie2, a.SubmitSurvey)
	if valid.Code != 303 {
		t.Fatalf("identified response %d %s", valid.Code, valid.Body.String())
	}
	result = request(owner, "GET", "/app/surveys/1/results", nil, id2, "", nil, a.SurveyResults)
	if strings.Contains(result.Body.String(), "<b>") || !strings.Contains(result.Body.String(), "&lt;b&gt;") {
		t.Fatal("identified data not escaped")
	}
	export = request(owner, "GET", "/app/surveys/1/results.csv", nil, id2, "", nil, a.ExportSurveyResults)
	reader = csv.NewReader(strings.NewReader(strings.TrimPrefix(export.Body.String(), "\ufeff")))
	records, e = reader.ReadAll()
	must(e)
	if len(records) != 2 || records[1][0] != "'=1+1" {
		t.Fatalf("CSV formula not neutralized: %#v", records)
	}
	// Deletion requires explicit confirmation and removes the public mapping.
	noConfirm := request(owner, "POST", "/app/surveys/1/delete", nil, id2, "", nil, a.DeleteSurvey)
	if noConfirm.Code != 400 {
		t.Fatalf("unconfirmed delete %d", noConfirm.Code)
	}
	deleted := request(owner, "POST", "/app/surveys/1/delete", url.Values{"confirm": {"yes"}}, id2, "", nil, a.DeleteSurvey)
	if deleted.Code != 303 {
		t.Fatalf("delete %d", deleted.Code)
	}
	page = request(nil, "GET", "/s/"+code2, nil, 0, code2, nil, a.SurveyPublic)
	if page.Code != 404 {
		t.Fatalf("deleted public page %d", page.Code)
	}

	// Multi-item survey, individual scale values and stale structure protection.
	created = request(owner, "POST", "/app/surveys", url.Values{"title": {"Evaluation"}, "identity": {"anonymous"}, "item_label": {"Product"}, "items": {"A\nB\nC"}, "selection_limit": {"30"}, "allow_repeat": {"on"}}, 0, "", nil, a.CreateSurvey)
	if created.Code != 303 {
		t.Fatalf("evaluation create: %d %s", created.Code, created.Body.String())
	}
	var eid, eqid, version int64
	var ecode string
	must(d.SQL().QueryRow(`SELECT id,code FROM surveys WHERE tenant_id=$1 AND title='Evaluation'`, tenant).Scan(&eid, &ecode))
	question = request(owner, "POST", "/app/surveys/1/questions", url.Values{"body": {"Role"}, "type": {"single_choice"}, "options": {"Buyer\nSeller"}, "required": {"on"}}, eid, "", nil, a.CreateSurveyQuestion)
	if question.Code != 303 {
		t.Fatal("general question")
	}
	var generalID int64
	must(d.SQL().QueryRow(`SELECT id FROM survey_questions WHERE survey_id=$1 AND body='Role'`, eid).Scan(&generalID))
	question = request(owner, "POST", "/app/surveys/1/questions", url.Values{"body": {"Quality"}, "type": {"scale"}, "options": {"Bad\nGood"}, "required": {"on"}, "scope": {"item"}}, eid, "", nil, a.CreateSurveyQuestion)
	if question.Code != 303 {
		t.Fatalf("evaluation question %d %s", question.Code, question.Body.String())
	}
	must(d.SQL().QueryRow(`SELECT q.id,s.structure_version FROM survey_questions q JOIN surveys s ON s.id=q.survey_id WHERE q.survey_id=$1 AND q.per_item`, eid).Scan(&eqid, &version))
	publish = request(owner, "POST", "/app/surveys/1/status", url.Values{"action": {"publish"}}, eid, "", nil, a.SurveyStatus)
	if strings.Contains(publish.Header().Get("Location"), "limit") {
		t.Fatal("evaluation publish")
	}
	page = request(nil, "GET", "/s/"+ecode, nil, 0, ecode, nil, a.SurveyPublic)
	if !strings.Contains(page.Body.String(), "Product") {
		t.Fatalf("selection page: %d %s", page.Code, page.Body.String())
	}
	var ecookie *http.Cookie
	for _, c := range page.Result().Cookies() {
		if c.Name == surveyCookieName(ecode) {
			ecookie = c
		}
	}
	if ecookie == nil {
		t.Fatal("missing evaluation cookie")
	}
	page = request(nil, "GET", "/s/"+ecode+"?step=items&item=0&item=1", nil, 0, ecode, ecookie, a.SurveyPublic)
	if !strings.Contains(page.Body.String(), "item_0_q_") || !strings.Contains(page.Body.String(), "item_1_q_") {
		t.Fatalf("item form: %d %s", page.Code, page.Body.String())
	}
	if !strings.Contains(page.Body.String(), "پاسخ‌های این صفحه حفظ نمی‌شوند") || strings.Contains(page.Body.String(), "کوکی و تقریبی") {
		t.Fatal("evaluation form warning or repeat information incorrect")
	}
	values = url.Values{"q_" + strconv.FormatInt(generalID, 10): {"0"}, "item": {"0", "1"}, "structure_version": {strconv.FormatInt(version, 10)}, "item_0_q_" + strconv.FormatInt(eqid, 10): {"1"}, "item_1_q_" + strconv.FormatInt(eqid, 10): {"na"}}
	values.Set("structure_version", "1")
	invalid = request(nil, "POST", "/s/"+ecode, values, 0, ecode, ecookie, a.SubmitSurvey)
	if !strings.Contains(invalid.Body.String(), "ساختار نظرسنجی تغییر کرده") {
		t.Fatalf("stale structure: %s", invalid.Body.String())
	}
	values.Set("structure_version", strconv.FormatInt(version, 10))
	valid = request(nil, "POST", "/s/"+ecode, values, 0, ecode, ecookie, a.SubmitSurvey)
	if valid.Code != 303 {
		t.Fatalf("evaluation submit: %d %s", valid.Code, valid.Body.String())
	}
	valid = request(nil, "POST", "/s/"+ecode, values, 0, ecode, ecookie, a.SubmitSurvey)
	if valid.Code != 303 {
		t.Fatalf("repeated evaluation: %d %s", valid.Code, valid.Body.String())
	}
	var rawItems string
	must(d.SQL().QueryRow(`SELECT item_answers::text FROM survey_responses WHERE survey_id=$1 LIMIT 1`, eid).Scan(&rawItems))
	if !strings.Contains(rawItems, "na") {
		t.Fatalf("item answers: %s", rawItems)
	}

	lockedConfig := request(owner, "POST", "/app/surveys/1/configure", url.Values{"item_label": {"Changed"}, "items": {"X"}, "selection_limit": {"30"}}, eid, "", nil, a.SaveSurveyConfiguration)
	if !strings.Contains(lockedConfig.Header().Get("Location"), "locked") {
		t.Fatalf("configuration not locked: %d %s", lockedConfig.Code, lockedConfig.Body.String())
	}
	copied := request(owner, "POST", "/app/surveys/1/copy", nil, eid, "", nil, a.CopySurvey)
	if copied.Code != 303 {
		t.Fatalf("copy failed: %d", copied.Code)
	}
	var copyID int64
	must(d.SQL().QueryRow(`SELECT id FROM surveys WHERE tenant_id=$1 AND title LIKE 'Evaluation %'`, tenant).Scan(&copyID))
	must(d.SQL().QueryRow(`SELECT count(*) FROM survey_questions WHERE survey_id=$1`, copyID).Scan(&n))
	if n != 2 {
		t.Fatalf("copied questions %d", n)
	}
	must(d.SQL().QueryRow(`SELECT count(*) FROM survey_responses WHERE survey_id=$1`, copyID).Scan(&n))
	if n != 0 {
		t.Fatal("copy included responses")
	}
	result = request(owner, "GET", "/app/surveys/1/results?item=0&filter="+url.QueryEscape(strconv.FormatInt(generalID, 10)+":0"), nil, eid, "", nil, a.SurveyResults)
	if result.Code != 200 || !strings.Contains(result.Body.String(), "Good") || !strings.Contains(result.Body.String(), "میانگین") || !strings.Contains(result.Body.String(), "Buyer") {
		t.Fatalf("evaluation results %d %s", result.Code, result.Body.String())
	}
	if !strings.Contains(result.Body.String(), "data-survey-chart") || !strings.Contains(result.Body.String(), "data-chart-filter=\"Role — Buyer\"") || !strings.Contains(result.Body.String(), "۱۰۰.۰ ٪") {
		t.Fatalf("filtered chart data: %s", result.Body.String())
	}
	if strings.Contains(result.Body.String(), "ZgotmplZ") || !strings.Contains(result.Body.String(), "flex-grow: 2") {
		t.Fatalf("scale distribution broken: %s", result.Body.String())
	}
	params := url.Values{"filter": {strconv.FormatInt(generalID, 10) + ":0"}, "compare_apply": {"1"}, "compare": {strconv.FormatInt(eqid, 10) + ":na"}, "compare_item": {"1"}}
	compared := request(owner, "GET", "/app/surveys/1/results?"+params.Encode(), nil, eid, "", nil, a.SurveyResults)
	if compared.Code != 200 || !strings.Contains(compared.Body.String(), "data-chart-filter=\"Role — Buyer\"") || !strings.Contains(compared.Body.String(), "compare_item=1") || !strings.Contains(compared.Body.String(), "تجربه ندارم") {
		t.Fatalf("comparison %d %s", compared.Code, compared.Body.String())
	}
	params.Set("compare", strconv.FormatInt(eqid, 10)+":99")
	compared = request(owner, "GET", "/app/surveys/1/results?"+params.Encode(), nil, eid, "", nil, a.SurveyResults)
	if compared.Code != 400 {
		t.Fatalf("invalid comparison %d", compared.Code)
	}
	summary := request(owner, "GET", "/app/surveys/1/results?format=csv&filter="+url.QueryEscape(strconv.FormatInt(generalID, 10)+":0"), nil, eid, "", nil, a.SurveyResults)
	reader = csv.NewReader(strings.NewReader(strings.TrimPrefix(summary.Body.String(), "\ufeff")))
	records, e = reader.ReadAll()
	must(e)
	if summary.Code != 200 || len(records) < 3 || !strings.Contains(records[0][1], "Buyer") {
		t.Fatalf("filtered summary: %#v", records)
	}
	foreign = request(outsider, "GET", "/app/surveys/1/results", nil, eid, "", nil, a.SurveyResults)
	if foreign.Code != 404 {
		t.Fatalf("evaluation tenant boundary: %d", foreign.Code)
	}
	denied = request(viewer, "GET", "/app/surveys/1/results", nil, eid, "", nil, a.SurveyResults)
	if denied.Code != 403 {
		t.Fatalf("evaluation viewer boundary: %d", denied.Code)
	}
	denied = request(viewer, "GET", "/app/surveys/1/results.csv", nil, eid, "", nil, a.ExportSurveyResults)
	if denied.Code != 403 {
		t.Fatalf("evaluation viewer CSV: %d", denied.Code)
	}
	invalid = request(owner, "GET", "/app/surveys/1/results?filter=999:0", nil, eid, "", nil, a.SurveyResults)
	if invalid.Code != 400 {
		t.Fatalf("invalid filter %d", invalid.Code)
	}
	export = request(owner, "GET", "/app/surveys/1/results.csv", nil, eid, "", nil, a.ExportSurveyResults)
	reader = csv.NewReader(strings.NewReader(strings.TrimPrefix(export.Body.String(), "\ufeff")))
	records, e = reader.ReadAll()
	must(e)
	if len(records) != 5 || !strings.Contains(strings.Join(records[1], ","), "Good") {
		t.Fatalf("evaluation csv %#v", records)
	}

	// Simulate browser-limited mode and verify a duplicate cannot be resubmitted.
	_, e = d.SQL().Exec(`UPDATE surveys SET allow_repeat=false WHERE id=$1`, eid)
	must(e)
	valid = request(nil, "POST", "/s/"+ecode, values, 0, ecode, ecookie, a.SubmitSurvey)
	if valid.Code != 303 {
		t.Fatalf("limited evaluation first: %d", valid.Code)
	}
	invalid = request(nil, "POST", "/s/"+ecode, values, 0, ecode, ecookie, a.SubmitSurvey)
	if !strings.Contains(invalid.Body.String(), "قبلاً پاسخی ثبت") || strings.Contains(invalid.Body.String(), "item_0_q_") {
		t.Fatal("duplicate evaluation form was displayed")
	}

	// Publication and response quotas are separate from exam quotas and atomic.
	var plan int64
	must(d.SQL().QueryRow(`INSERT INTO plans(code,title,kind,duration_days,survey_max_active,survey_max_responses) VALUES($1,'Test','free',1,1,1) RETURNING id`, fmt.Sprintf("survey-quota-%d", xid)).Scan(&plan))
	defer func() {
		_, _ = d.SQL().Exec(`UPDATE tenants SET plan_id=(SELECT id FROM plans WHERE code='free') WHERE id=$1`, tenant)
		_, _ = d.SQL().Exec(`DELETE FROM plans WHERE id=$1`, plan)
	}()
	_, e = d.SQL().Exec(`UPDATE tenants SET plan_id=$1 WHERE id=$2`, plan, tenant)
	must(e)
	_, e = d.SQL().Exec(`UPDATE surveys SET status='closed' WHERE tenant_id=$1`, tenant)
	must(e)
	ids := make([]int64, 2)
	for i := range ids {
		w := request(owner, "POST", "/app/surveys", url.Values{"title": {fmt.Sprintf("Quota %d", i)}, "identity": {"anonymous"}}, 0, "", nil, a.CreateSurvey)
		if w.Code != 303 {
			t.Fatalf("quota create %d", w.Code)
		}
		must(d.SQL().QueryRow(`SELECT id FROM surveys WHERE tenant_id=$1 AND title=$2`, tenant, fmt.Sprintf("Quota %d", i)).Scan(&ids[i]))
		w = request(owner, "POST", "/app/surveys/1/questions", url.Values{"body": {"Question"}, "type": {"short_text"}}, ids[i], "", nil, a.CreateSurveyQuestion)
		if w.Code != 303 {
			t.Fatalf("quota question %d", w.Code)
		}
	}
	statusResults := make([]*httptest.ResponseRecorder, 2)
	for i := range ids {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			statusResults[i] = request(owner, "POST", "/app/surveys/1/status", url.Values{"action": {"publish"}}, ids[i], "", nil, a.SurveyStatus)
		}(i)
	}
	wg.Wait()
	must(d.SQL().QueryRow(`SELECT count(*) FROM surveys WHERE tenant_id=$1 AND status='published'`, tenant).Scan(&n))
	if n != 1 {
		t.Fatalf("active quota race: %d", n)
	}
	var active int64
	var activeCode string
	must(d.SQL().QueryRow(`SELECT id,code FROM surveys WHERE tenant_id=$1 AND status='published'`, tenant).Scan(&active, &activeCode))
	p1 := request(nil, "GET", "/s/"+activeCode, nil, 0, activeCode, nil, a.SurveyPublic)
	p2 := request(nil, "GET", "/s/"+activeCode, nil, 0, activeCode, nil, a.SurveyPublic)
	var c1, c2 *http.Cookie
	for _, c := range p1.Result().Cookies() {
		if c.Name == surveyCookieName(activeCode) {
			c1 = c
		}
	}
	for _, c := range p2.Result().Cookies() {
		if c.Name == surveyCookieName(activeCode) {
			c2 = c
		}
	}
	if c1 == nil || c2 == nil {
		t.Fatal("quota cookies absent")
	}
	var posts [2]*httptest.ResponseRecorder
	for i, c := range []*http.Cookie{c1, c2} {
		wg.Add(1)
		go func(i int, c *http.Cookie) {
			defer wg.Done()
			posts[i] = request(nil, "POST", "/s/"+activeCode, nil, 0, activeCode, c, a.SubmitSurvey)
		}(i, c)
	}
	wg.Wait()
	must(d.SQL().QueryRow(`SELECT count(*) FROM survey_responses WHERE survey_id=$1`, active).Scan(&n))
	if n != 1 {
		t.Fatalf("response quota race: %d", n)
	}
}
func TestSurveyCSVSafe(t *testing.T) {
	for _, s := range []string{"=SUM(1)", " +1", "\t@evil", "-1"} {
		if !strings.HasPrefix(surveyCSVSafe(s), "'") {
			t.Errorf("unsafe %q", s)
		}
	}
}

func TestSurveyOpenSchedule(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	for _, tt := range []struct {
		name string
		s    survey
		open bool
	}{
		{"draft", survey{Status: "draft"}, false},
		{"unbounded", survey{Status: "published"}, true},
		{"future", survey{Status: "published", Starts: sql.NullTime{Time: now.Add(time.Second), Valid: true}}, false},
		{"starts inclusive", survey{Status: "published", Starts: sql.NullTime{Time: now, Valid: true}}, true},
		{"ends exclusive", survey{Status: "published", Ends: sql.NullTime{Time: now, Valid: true}}, false},
		{"closed", survey{Status: "closed"}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := surveyIsOpen(tt.s, now); got != tt.open {
				t.Fatalf("got %v, want %v", got, tt.open)
			}
		})
	}
}
