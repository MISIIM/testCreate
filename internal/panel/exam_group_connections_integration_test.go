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

	"github.com/misiim/omegaform/internal/auth"
	"github.com/misiim/omegaform/internal/db"
	"github.com/misiim/omegaform/web"
)

func TestExamGroupConnectionsAndStartedRosterDifferences(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	d, err := db.Open(dsn, 8, 2, "exam_app")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	var xid, tenant, exam, g1, g2, p1, p2 int64
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(d.SQL().QueryRow(`SELECT txid_current()`).Scan(&xid))
	must(d.SQL().QueryRow(`INSERT INTO tenants(name,slug,plan_id) VALUES('exam groups',$1,(SELECT id FROM plans WHERE code='free')) RETURNING id`, fmt.Sprintf("exam-groups-%d", xid)).Scan(&tenant))
	defer d.SQL().Exec(`DELETE FROM tenants WHERE id=$1`, tenant)
	must(d.SQL().QueryRow(`INSERT INTO exams(tenant_id,unique_code,title,duration_minutes,starts_at,ends_at) VALUES($1,$2,'Example',60,now()+interval '1 day',now()+interval '2 days') RETURNING id`, tenant, fmt.Sprintf("%08d", xid%100000000)).Scan(&exam))
	must(d.SQL().QueryRow(`INSERT INTO participant_groups(tenant_id,name) VALUES($1,'Alpha') RETURNING id`, tenant).Scan(&g1))
	must(d.SQL().QueryRow(`INSERT INTO participant_groups(tenant_id,name) VALUES($1,'Zulu') RETURNING id`, tenant).Scan(&g2))
	must(d.SQL().QueryRow(`INSERT INTO participant_profiles(tenant_id,full_name,mobile,identifier,password_hash) VALUES($1,'Shared','09120000001','shared','hash') RETURNING id`, tenant).Scan(&p1))
	must(d.SQL().QueryRow(`INSERT INTO participant_profiles(tenant_id,full_name,mobile,identifier,password_hash) VALUES($1,'Only Alpha','09120000002','onlyalpha','hash') RETURNING id`, tenant).Scan(&p2))
	for _, pair := range [][2]int64{{g1, p1}, {g1, p2}, {g2, p1}} {
		_, err = d.SQL().Exec(`INSERT INTO participant_group_members(tenant_id,group_id,participant_id) VALUES($1,$2,$3)`, tenant, pair[0], pair[1])
		must(err)
	}
	_, err = d.SQL().Exec(`INSERT INTO exam_roster(tenant_id,exam_id,full_name,mobile,identifier,password_hash) VALUES($1,$2,'Independent','09120000003','independent','hash')`, tenant, exam)
	must(err)
	_, err = d.SQL().Exec(`INSERT INTO participant_group_migrations(tenant_id) VALUES($1)`, tenant)
	must(err)
	app := &App{DB: d, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), R: web.NewRenderer()}
	user := &auth.User{TenantID: tenant, ID: 1, WorkspaceRole: "owner"}
	get := func() string {
		t.Helper()
		r := httptest.NewRequest("GET", "/app/participants/exams?exam="+strconv.FormatInt(exam, 10), nil)
		r = r.WithContext(auth.WithUser(r.Context(), user))
		w := httptest.NewRecorder()
		app.Participants(w, r)
		if w.Code != 200 {
			t.Fatalf("GET %d %s", w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	post := func(action string, group int64, extras url.Values) string {
		t.Helper()
		v := url.Values{"exam": {fmt.Sprint(exam)}, "group": {fmt.Sprint(group)}, "action": {action}, "return_to": {"exam"}}
		for k, values := range extras {
			v[k] = values
		}
		r := httptest.NewRequest("POST", "/app/participants/groups/exam", strings.NewReader(v.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r = r.WithContext(auth.WithUser(r.Context(), user))
		w := httptest.NewRecorder()
		app.GroupExam(w, r)
		if w.Code != http.StatusSeeOther {
			t.Fatalf("POST %d %s", w.Code, w.Body.String())
		}
		loc := w.Header().Get("Location")
		parsed, e := url.Parse(loc)
		must(e)
		return parsed.Query().Get("ok") + parsed.Query().Get("err")
	}
	rosterCount := func() int {
		var count int
		must(d.SQL().QueryRow(`SELECT count(*) FROM exam_roster WHERE tenant_id=$1 AND exam_id=$2`, tenant, exam).Scan(&count))
		return count
	}
	if msg := post("attach", g2, url.Values{"confirm_access": {"on"}}); !strings.Contains(msg, "Zulu") {
		t.Fatalf("missing group in message: %s", msg)
	}
	html := get()
	if strings.Index(html, ">Zulu</strong>") > strings.Index(html, ">Alpha</strong>") {
		t.Fatal("connected groups must appear first")
	}
	if msg := post("attach", g1, nil); !strings.Contains(msg, "Alpha") {
		t.Fatalf("attach alpha: %s", msg)
	}
	if rosterCount() != 3 {
		t.Fatalf("shared member duplicated: %d", rosterCount())
	}
	html = get()
	for _, text := range []string{"اعضای یکتای گروه‌ها</span><strong>۲ نفر", "فهرست ثبت‌شده آزمون</span><strong>۳ نفر", `name="confirm_detach" required`, `name="group_q"`, `قطع آخرین گروه آزمون را عمومی نمی‌کند`} {
		if !strings.Contains(html, text) {
			t.Errorf("missing %q", text)
		}
	}
	msg := post("detach", g1, nil)
	if !strings.Contains(msg, "تأیید") {
		t.Fatalf("unconfirmed detach: %q", msg)
	}
	var connections int
	must(d.SQL().QueryRow(`SELECT count(*) FROM exam_participant_groups WHERE tenant_id=$1 AND exam_id=$2`, tenant, exam).Scan(&connections))
	if connections != 2 {
		t.Fatalf("unconfirmed detach changed connections: %d", connections)
	}
	_, err = d.SQL().Exec(`UPDATE exams SET starts_at=now()-interval '1 hour' WHERE id=$1`, exam)
	must(err)
	// Even a forged force flag on detach must never synchronize a started exam.
	post("detach", g1, url.Values{"confirm_detach": {"on"}, "force": {"on"}})
	if rosterCount() != 3 {
		t.Fatal("detach unexpectedly synchronized a started exam")
	}
	if html = get(); !strings.Contains(html, `data-roster-differs`) {
		t.Fatal("roster differences not shown after started detach")
	}
	msg = post("sync", 0, nil)
	if !strings.Contains(msg, "تأیید") {
		t.Fatal("unconfirmed sync accepted")
	}
	if rosterCount() != 3 {
		t.Fatal("unconfirmed sync changed roster")
	}
	post("sync", 0, url.Values{"force": {"on"}})
	if rosterCount() != 2 {
		t.Fatalf("sync did not preserve shared and independent entries: %d", rosterCount())
	}
	if html = get(); strings.Contains(html, `data-roster-differs`) {
		t.Fatal("synced roster still flagged")
	}
	_, err = d.SQL().Exec(`UPDATE participant_profiles SET full_name='Updated' WHERE id=$1`, p1)
	must(err)
	if !strings.Contains(get(), `data-roster-differs`) {
		t.Fatal("profile changes not detected")
	}
	post("sync", 0, url.Values{"force": {"on"}})
	if strings.Contains(get(), `data-roster-differs`) {
		t.Fatal("profile synchronization did not clear differences")
	}
	var mode string
	must(d.SQL().QueryRow(`SELECT settings->>'access_mode' FROM exams WHERE id=$1`, exam).Scan(&mode))
	if mode != "password" {
		t.Fatalf("unexpected access mode: %s", mode)
	}
	post("detach", g2, url.Values{"confirm_detach": {"on"}})
	if !strings.Contains(get(), `data-roster-differs`) || rosterCount() != 2 {
		t.Fatal("last detach must leave a started roster untouched until sync")
	}
	post("sync", 0, url.Values{"force": {"on"}})
	if rosterCount() != 1 || strings.Contains(get(), `data-roster-differs`) {
		t.Fatal("sync must retain the independent roster entry")
	}
	must(d.SQL().QueryRow(`SELECT settings->>'access_mode' FROM exams WHERE id=$1`, exam).Scan(&mode))
	if mode != "password" {
		t.Fatal("detaching the last group must not make the exam public")
	}
	var profiles int
	must(d.SQL().QueryRow(`SELECT count(*) FROM participant_profiles WHERE tenant_id=$1`, tenant).Scan(&profiles))
	if profiles != 2 {
		t.Fatal("detaching groups must preserve member accounts")
	}
}
