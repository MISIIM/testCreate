package panel

import (
	"database/sql"
	"encoding/csv"
	"fmt"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/misiim/omegaform/internal/auth"
	"github.com/misiim/omegaform/internal/db"
	"github.com/misiim/omegaform/web"
)

func TestResultValuesPageStatsAndCSV(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	d, err := db.Open(dsn, 8, 2, "exam_app")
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
	var xid, tenant, exam, emptyExam int64
	must(d.SQL().QueryRow(`SELECT txid_current()`).Scan(&xid))
	must(d.SQL().QueryRow(`INSERT INTO tenants(name,slug,plan_id,plan_expires_at) VALUES('values',$1,(SELECT id FROM plans WHERE code='basic'),now()+interval '1 day') RETURNING id`, fmt.Sprintf("values-%d", xid)).Scan(&tenant))
	defer d.SQL().Exec(`DELETE FROM tenants WHERE id=$1`, tenant)
	makeExam := func(n int) int64 {
		var id int64
		must(d.SQL().QueryRow(`INSERT INTO exams(tenant_id,unique_code,title,duration_minutes,starts_at,ends_at) VALUES($1,$2,'Value test',60,now()-interval '1 day',now()+interval '1 day') RETURNING id`, tenant, fmt.Sprintf("%06d%02d", xid%1000000, n)).Scan(&id))
		return id
	}
	exam, emptyExam = makeExam(1), makeExam(2)
	submitted := time.Date(2025, 2, 3, 11, 12, 13, 0, time.UTC)
	zero, part, real, auto, voidValue := 0.0, 3.5, 12.5, 6.5, 90.0
	type row struct {
		name, status        string
		score               *float64
		submitted           *time.Time
		wantScore, wantDate string
		partial             bool
	}
	entries := []row{
		{"Progress Missing", "in_progress", nil, nil, "هنوز مشخص نیست", "هنوز ارسال نشده", false},
		{"Progress Recorded", "in_progress", &part, &submitted, "هنوز مشخص نیست", fmtLocal(submitted), false},
		{"Submitted Missing", "submitted", nil, nil, "در انتظار نتیجه", "زمان ارسال ثبت نشده", false},
		{"Pending Zero", "pending_manual", &zero, &submitted, "۰.۰۰", fmtLocal(submitted), true},
		{"Pending Missing", "pending_manual", nil, &submitted, "در انتظار تصحیح", fmtLocal(submitted), false},
		{"Final Zero", "graded", &zero, &submitted, "۰.۰۰", fmtLocal(submitted), false},
		{"Final Missing", "graded", nil, nil, "نامشخص", "زمان ارسال ثبت نشده", false},
		{"Final Score", "graded", &real, &submitted, "۱۲.۵۰", fmtLocal(submitted), false},
		{"Auto Score", "auto_graded", &auto, &submitted, "۶.۵۰", fmtLocal(submitted), false},
		{"Void Score", "voided", &voidValue, nil, "باطل‌شده", "زمان ارسال ثبت نشده", false},
	}
	insert := func(ex int64, i int, r row) {
		_, err := d.SQL().Exec(`INSERT INTO attempts(exam_id,tenant_id,participant_name,participant_identifier,participant_identifier_norm,participant_identifier_hash,session_token_hash,question_order,expires_at,status,score,submitted_at) VALUES($1,$2,$3,$4,$4,decode(md5($4),'hex'),decode(md5($5),'hex'),'[]',now()+interval '1 hour',$6,$7,$8)`, ex, tenant, r.name, fmt.Sprintf("id-%d-%d", ex, i), fmt.Sprintf("token-%d-%d", ex, i), r.status, r.score, r.submitted)
		must(err)
	}
	for i, r := range entries {
		insert(exam, i, r)
	}
	insert(emptyExam, 99, row{name: "Null Only", status: "graded"})
	app := &App{DB: d, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), R: web.NewRenderer()}
	user := &auth.User{TenantID: tenant, ID: 1, WorkspaceRole: "owner"}
	get := func(ex int64, export bool) *httptest.ResponseRecorder {
		t.Helper()
		suffix := "results"
		if export {
			suffix = "results.csv"
		}
		req := httptest.NewRequest("GET", fmt.Sprintf("/app/exams/%d/%s", ex, suffix), nil)
		req.SetPathValue("id", strconv.FormatInt(ex, 10))
		req = req.WithContext(auth.WithUser(req.Context(), user))
		w := httptest.NewRecorder()
		if export {
			app.ExportResults(w, req)
		} else {
			app.Results(w, req)
		}
		if w.Code != 200 {
			t.Fatalf("status %d body %s", w.Code, w.Body.String())
		}
		return w
	}
	html := get(exam, false).Body.String()
	for _, entry := range entries {
		idx := strings.Index(html, ">"+entry.name+"</strong>")
		if idx < 0 {
			t.Fatalf("missing row %s", entry.name)
		}
		end := strings.Index(html[idx:], "</tr>")
		if end < 0 {
			t.Fatal("missing row end")
		}
		rowHTML := html[idx : idx+end]
		for _, v := range []string{entry.wantScore, entry.wantDate} {
			if !strings.Contains(rowHTML, v) {
				t.Errorf("%s missing %q: %s", entry.name, v, rowHTML)
			}
		}
		if strings.Contains(rowHTML, ">موقت</span>") != entry.partial {
			t.Errorf("wrong provisional label for %s: %s", entry.name, rowHTML)
		}
	}
	stats := strings.SplitN(strings.SplitN(html, `data-results-stats`, 2)[1], `<form method="get"`, 2)[0]
	for _, v := range []string{"۶.۳۳", "۱۲.۵۰", "۰.۰۰"} {
		if !strings.Contains(stats, v) {
			t.Errorf("stats missing %s", v)
		}
	}
	htmlEmpty := get(emptyExam, false).Body.String()
	statsEmpty := strings.SplitN(strings.SplitN(htmlEmpty, `data-results-stats`, 2)[1], `<form method="get"`, 2)[0]
	if strings.Count(statsEmpty, `<span class="p-stat-value">—</span>`) != 3 {
		t.Error("unknown graded score should not create zero statistics")
	}
	csvData, err := csv.NewReader(strings.NewReader(strings.TrimPrefix(get(exam, true).Body.String(), "\ufeff"))).ReadAll()
	must(err)
	if len(csvData) != len(entries)+1 || strings.Join(csvData[0], ",") != "name,score,status,started_at,submitted_at,tab_switches" {
		t.Fatalf("CSV structure changed: %v", csvData)
	}
	rows := map[string][]string{}
	for _, r := range csvData[1:] {
		rows[r[0]] = r
	}
	for _, entry := range entries {
		r := rows[entry.name]
		if len(r) != 6 {
			t.Fatalf("missing CSV row %s", entry.name)
		}
		want := ""
		if entry.score != nil {
			want = strconv.FormatFloat(*entry.score, 'f', 2, 64)
		}
		if r[1] != want || r[2] != entry.status {
			t.Errorf("%s CSV score/status=%q/%q", entry.name, r[1], r[2])
		}
		if entry.submitted == nil {
			if r[4] != "" {
				t.Errorf("%s unexpected submission: %q", entry.name, r[4])
			}
		} else {
			tm, e := time.Parse(time.RFC3339, r[4])
			must(e)
			if !tm.Equal(*entry.submitted) {
				t.Errorf("%s submitted=%s", entry.name, r[4])
			}
		}
	}
	// Rendering and export must not change source values, including unusual historical states.
	var got sql.NullFloat64
	var sub sql.NullTime
	must(d.SQL().QueryRow(`SELECT score,submitted_at FROM attempts WHERE exam_id=$1 AND participant_name='Void Score'`, exam).Scan(&got, &sub))
	if !got.Valid || got.Float64 != voidValue || sub.Valid {
		t.Fatalf("source changed: %v %v", got, sub)
	}
}
