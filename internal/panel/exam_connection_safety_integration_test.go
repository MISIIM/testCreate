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
	"time"

	"github.com/misiim/omegaform/internal/auth"
	"github.com/misiim/omegaform/internal/db"
	"github.com/misiim/omegaform/web"
)

func TestExamGroupAccessConfirmationAndStaleState(t *testing.T) {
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
	var xid, tenant, other, upcoming, started, g1, g2 int64
	must(d.SQL().QueryRow(`SELECT txid_current()`).Scan(&xid))
	must(d.SQL().QueryRow(`INSERT INTO tenants(name,slug,plan_id) VALUES('access',$1,(SELECT id FROM plans WHERE code='free')) RETURNING id`, fmt.Sprintf("access-%d", xid)).Scan(&tenant))
	defer d.SQL().Exec(`DELETE FROM tenants WHERE id=$1`, tenant)
	must(d.SQL().QueryRow(`INSERT INTO tenants(name,slug,plan_id) VALUES('other',$1,(SELECT id FROM plans WHERE code='free')) RETURNING id`, fmt.Sprintf("access-other-%d", xid)).Scan(&other))
	defer d.SQL().Exec(`DELETE FROM tenants WHERE id=$1`, other)
	for i, target := range []*int64{&upcoming, &started} {
		start := `1 day`
		if i == 1 {
			start = `-1 hour`
		}
		must(d.SQL().QueryRow(`INSERT INTO exams(tenant_id,unique_code,title,status,duration_minutes,starts_at,ends_at,settings) VALUES($1,$2,'Access Test','published',60,now()+$3::interval,now()+interval '2 days','{"access_mode":"open"}') RETURNING id`, tenant, fmt.Sprintf("%06d%02d", xid%1000000, i), start).Scan(target))
	}
	must(d.SQL().QueryRow(`INSERT INTO participant_groups(tenant_id,name) VALUES($1,'Alpha') RETURNING id`, tenant).Scan(&g1))
	must(d.SQL().QueryRow(`INSERT INTO participant_groups(tenant_id,name) VALUES($1,'Beta') RETURNING id`, tenant).Scan(&g2))
	_, err = d.SQL().Exec(`INSERT INTO participant_group_migrations(tenant_id) VALUES($1),($2)`, tenant, other)
	must(err)
	app := &App{DB: d, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), R: web.NewRenderer()}
	owner := &auth.User{TenantID: tenant, ID: 1, WorkspaceRole: "owner"}
	get := func(exam int64) string {
		t.Helper()
		r := httptest.NewRequest("GET", "/app/participants/exams?exam="+strconv.FormatInt(exam, 10), nil)
		r = r.WithContext(auth.WithUser(r.Context(), owner))
		w := httptest.NewRecorder()
		app.Participants(w, r)
		if w.Code != 200 {
			t.Fatalf("page %d", w.Code)
		}
		return w.Body.String()
	}
	post := func(user *auth.User, exam, group int64, action string, opts url.Values) string {
		t.Helper()
		v := url.Values{"exam": {fmt.Sprint(exam)}, "group": {fmt.Sprint(group)}, "action": {action}, "return_to": {"exam"}, "roster_q": {"Member"}, "roster_sort": {"oldest"}, "roster_page": {"2"}, "group_q": {"Alpha"}, "group_page": {"2"}}
		for k, val := range opts {
			v[k] = val
		}
		r := httptest.NewRequest("POST", "/app/participants/groups/exam", strings.NewReader(v.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r = r.WithContext(auth.WithUser(r.Context(), user))
		w := httptest.NewRecorder()
		app.GroupExam(w, r)
		if w.Code != http.StatusSeeOther {
			t.Fatalf("status %d", w.Code)
		}
		loc, e := url.Parse(w.Header().Get("Location"))
		must(e)
		q := loc.Query()
		if q.Get("q") != "Member" || q.Get("group_q") != "Alpha" || q.Get("sort") != "oldest" {
			t.Fatal("lost context")
		}
		return q.Get("ok") + q.Get("err")
	}
	status := func(exam int64) (string, int, int) {
		t.Helper()
		var access string
		var groups, roster int
		must(d.SQL().QueryRow(`SELECT COALESCE(settings->>'access_mode',''),(SELECT count(*) FROM exam_participant_groups WHERE exam_id=$1),(SELECT count(*) FROM exam_roster WHERE exam_id=$1) FROM exams WHERE id=$1`, exam).Scan(&access, &groups, &roster))
		return access, groups, roster
	}
	page := get(upcoming)
	for _, s := range []string{`دسترسی فعلی</span><strong>آزاد`, `name="confirm_access" required`, `اتصال گروه Alpha به آزمون Access Test`, `name="seen_started" value="0"`, `data-roster-results`} {
		if !strings.Contains(page, s) {
			t.Errorf("missing %q", s)
		}
	}
	if msg := post(owner, upcoming, g1, "attach", nil); !strings.Contains(msg, "تأیید") {
		t.Fatalf("consent not enforced: %s", msg)
	}
	mode, groups, _ := status(upcoming)
	if mode != "open" || groups != 0 {
		t.Fatal("unconfirmed attach changed data")
	}
	if msg := post(owner, upcoming, g1, "attach", url.Values{"confirm_access": {"on"}, "seen_started": {"0"}}); !strings.Contains(msg, "متصل شد") {
		t.Fatalf("confirmed attach: %s", msg)
	}
	mode, groups, _ = status(upcoming)
	if mode != "password" || groups != 1 {
		t.Fatal("confirmed empty group did not restrict access")
	}
	if msg := post(owner, upcoming, g1, "detach", url.Values{"confirm_detach": {"on"}, "seen_started": {"0"}}); !strings.Contains(msg, "قطع شد") {
		t.Fatalf("detach: %s", msg)
	}
	mode, groups, _ = status(upcoming)
	if mode != "password" || groups != 0 {
		t.Fatal("last detach opened exam")
	}
	// A manual sync with no connected groups does not restrict open access.
	if msg := post(owner, started, 0, "sync", url.Values{"force": {"on"}, "seen_started": {"1"}}); !strings.Contains(msg, "همگام شد") {
		t.Fatalf("empty sync: %s", msg)
	}
	mode, groups, _ = status(started)
	if mode != "open" || groups != 0 {
		t.Fatal("empty sync changed access")
	}
	// Started and open: attachment alone changes neither roster nor access.
	if msg := post(owner, started, g1, "attach", url.Values{"seen_started": {"1"}}); !strings.Contains(msg, "خودکار تغییر نکرده") {
		t.Fatalf("started attach: %s", msg)
	}
	mode, groups, roster := status(started)
	if mode != "open" || groups != 1 || roster != 0 {
		t.Fatal("started attachment changed access/roster")
	}
	page = get(started)
	for _, s := range []string{`دسترسی فعلی آزاد است و صرف اتصال گروه آن را محدود نمی‌کند`, `همگام‌سازی با گروه متصل`, `name="confirm_access" required`, `name="force" required`} {
		if !strings.Contains(page, s) {
			t.Errorf("missing started message %q", s)
		}
	}
	if msg := post(owner, started, 0, "sync", url.Values{"force": {"on"}, "seen_started": {"1"}}); !strings.Contains(msg, "تأیید") {
		t.Fatalf("sync access confirmation: %s", msg)
	}
	mode, groups, _ = status(started)
	if mode != "open" || groups != 1 {
		t.Fatal("unconfirmed sync changed data")
	}
	// A failing sync rolls back its own changes, not the earlier attachment.
	var person int64
	must(d.SQL().QueryRow(`INSERT INTO participant_profiles(tenant_id,full_name,mobile,needs_review) VALUES($1,'Invalid','09123333333',true) RETURNING id`, tenant).Scan(&person))
	_, err = d.SQL().Exec(`INSERT INTO participant_group_members(tenant_id,group_id,participant_id) VALUES($1,$2,$3)`, tenant, g1, person)
	must(err)
	if msg := post(owner, started, 0, "sync", url.Values{"force": {"on"}, "confirm_access": {"on"}, "seen_started": {"1"}}); !strings.Contains(msg, "تغییرات قبلی اتصال گروه‌ها حفظ شده‌اند") {
		t.Fatalf("failed sync feedback: %s", msg)
	}
	mode, groups, roster = status(started)
	if mode != "open" || groups != 1 || roster != 0 {
		t.Fatal("failed sync was not atomic")
	}
	_, err = d.SQL().Exec(`UPDATE participant_profiles SET needs_review=false,identifier='participant',password_hash='hash' WHERE id=$1`, person)
	must(err)
	if msg := post(owner, started, 0, "sync", url.Values{"force": {"on"}, "confirm_access": {"on"}, "seen_started": {"1"}}); !strings.Contains(msg, "همگام شد") {
		t.Fatalf("confirmed sync: %s", msg)
	}
	mode, groups, roster = status(started)
	if mode != "password" || groups != 1 || roster != 1 {
		t.Fatal("sync did not restrict and update")
	}
	if msg := post(owner, started, g2, "attach", url.Values{"seen_started": {"0"}, "confirm_access": {"on"}}); !strings.Contains(msg, "وضعیت زمان شروع تغییر کرده") {
		t.Fatalf("stale time accepted: %s", msg)
	}
	_, groups, _ = status(started)
	if groups != 1 {
		t.Fatal("stale attach changed state")
	}
	outsider := &auth.User{TenantID: other, ID: 1, WorkspaceRole: "owner"}
	post(outsider, started, g2, "attach", url.Values{"confirm_access": {"on"}})
	_, groups, _ = status(started)
	if groups != 1 {
		t.Fatal("foreign tenant changed state")
	}
	// Recheck access under the row lock after another manager changes it.
	tx, e := d.SQL().Begin()
	must(e)
	defer tx.Rollback()
	_, e = tx.Exec(`SELECT id FROM exams WHERE id=$1 FOR UPDATE`, upcoming)
	must(e)
	ch := make(chan string, 1)
	go func() { ch <- post(owner, upcoming, g2, "attach", url.Values{"seen_started": {"0"}}) }()
	select {
	case <-ch:
		t.Fatal("concurrent request did not wait for lock")
	case <-time.After(150 * time.Millisecond):
	}
	_, e = tx.Exec(`UPDATE exams SET settings=jsonb_set(settings,'{access_mode}','"open"') WHERE id=$1`, upcoming)
	must(e)
	must(tx.Commit())
	select {
	case msg := <-ch:
		if !strings.Contains(msg, "تأیید") {
			t.Fatalf("stale access accepted: %s", msg)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("request blocked")
	}
	mode, groups, _ = status(upcoming)
	if mode != "open" || groups != 0 {
		t.Fatal("stale access request changed data")
	}
	// Crossing the start boundary while a request is waiting invalidates
	// the earlier explanation, even if the access change was confirmed.
	tx2, e := d.SQL().Begin()
	must(e)
	defer tx2.Rollback()
	_, e = tx2.Exec(`SELECT id FROM exams WHERE id=$1 FOR UPDATE`, upcoming)
	must(e)
	ch2 := make(chan string, 1)
	go func() {
		ch2 <- post(owner, upcoming, g2, "attach", url.Values{"seen_started": {"0"}, "confirm_access": {"on"}})
	}()
	select {
	case <-ch2:
		t.Fatal("start-boundary request did not wait")
	case <-time.After(150 * time.Millisecond):
	}
	_, e = tx2.Exec(`UPDATE exams SET starts_at=now()-interval '1 hour' WHERE id=$1`, upcoming)
	must(e)
	must(tx2.Commit())
	select {
	case msg := <-ch2:
		if !strings.Contains(msg, "وضعیت زمان شروع تغییر کرده") {
			t.Fatalf("start boundary accepted: %s", msg)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("start-boundary request blocked")
	}
	mode, groups, _ = status(upcoming)
	if mode != "open" || groups != 0 {
		t.Fatal("stale start request changed state")
	}
	// Time can pass while another transaction holds the exam lock even if it
	// makes no update. The clock must be read after the waiting lock is acquired.
	_, e = d.SQL().Exec(`UPDATE exams SET starts_at=clock_timestamp()+interval '0.7 seconds' WHERE id=$1`, upcoming)
	must(e)
	tx3, e := d.SQL().Begin()
	must(e)
	defer tx3.Rollback()
	_, e = tx3.Exec(`SELECT id FROM exams WHERE id=$1 FOR UPDATE`, upcoming)
	must(e)
	ch3 := make(chan string, 1)
	go func() {
		ch3 <- post(owner, upcoming, g2, "attach", url.Values{"seen_started": {"0"}, "confirm_access": {"on"}})
	}()
	select {
	case <-ch3:
		t.Fatal("time-crossing request did not wait")
	case <-time.After(1100 * time.Millisecond):
	}
	must(tx3.Commit())
	select {
	case msg := <-ch3:
		if !strings.Contains(msg, "وضعیت زمان شروع تغییر کرده") {
			t.Fatalf("natural time crossing accepted: %s", msg)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("time-crossing request blocked")
	}
	mode, groups, _ = status(upcoming)
	if mode != "open" || groups != 0 {
		t.Fatal("time-crossing request changed state")
	}
	// Concurrent managers are serialized: the explicitly confirmed request
	// can restrict access; an unconfirmed request can only succeed afterward.
	_, e = d.SQL().Exec(`UPDATE exams SET starts_at=now()+interval '1 day' WHERE id=$1`, upcoming)
	must(e)
	gate := make(chan struct{})
	confirmed := make(chan string, 1)
	otherResult := make(chan string, 1)
	go func() {
		<-gate
		confirmed <- post(owner, upcoming, g1, "attach", url.Values{"seen_started": {"0"}, "confirm_access": {"on"}})
	}()
	go func() { <-gate; otherResult <- post(owner, upcoming, g2, "attach", url.Values{"seen_started": {"0"}}) }()
	close(gate)
	msg1, msg2 := <-confirmed, <-otherResult
	if !strings.Contains(msg1, "متصل شد") {
		t.Fatalf("confirmed concurrent request: %s", msg1)
	}
	if !strings.Contains(msg2, "متصل شد") && !strings.Contains(msg2, "تأیید") {
		t.Fatalf("unexpected concurrent response: %s", msg2)
	}
	mode, groups, _ = status(upcoming)
	if mode != "password" || groups < 1 || groups > 2 {
		t.Fatal("concurrent state is inconsistent")
	}
	// A future open exam can already have connected groups after an external
	// configuration change. Detaching one can also trigger access restriction.
	post(owner, upcoming, g2, "attach", url.Values{"seen_started": {"0"}})
	_, e = d.SQL().Exec(`UPDATE exams SET settings=jsonb_set(settings,'{access_mode}','"open"') WHERE id=$1`, upcoming)
	must(e)
	page = get(upcoming)
	if !strings.Contains(page, "اگر گروه‌های دیگری متصل بمانند") {
		t.Fatal("detach access warning missing")
	}
	if msg := post(owner, upcoming, g1, "detach", url.Values{"seen_started": {"0"}, "confirm_detach": {"on"}}); !strings.Contains(msg, "تأیید") {
		t.Fatalf("detach changed access without consent: %s", msg)
	}
	mode, groups, _ = status(upcoming)
	if mode != "open" || groups != 2 {
		t.Fatal("unconfirmed detach changed state")
	}
	if msg := post(owner, upcoming, g1, "detach", url.Values{"seen_started": {"0"}, "confirm_detach": {"on"}, "confirm_access": {"on"}}); !strings.Contains(msg, "قطع شد") {
		t.Fatalf("confirmed detach: %s", msg)
	}
	mode, groups, _ = status(upcoming)
	if mode != "password" || groups != 1 {
		t.Fatal("confirmed detach did not restrict")
	}
}
