package panel

import (
	"context"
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

func TestEditAndDeleteGroupsPreserveSharedAndStartedData(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	d, err := db.Open(dsn, 2, 1, "")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	tx, err := d.SQL().Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	ctx := context.Background()
	var xid, tenant int64
	if err = tx.QueryRow(`SELECT txid_current()`).Scan(&xid); err != nil {
		t.Fatal(err)
	}
	if err = tx.QueryRow(`INSERT INTO tenants(name,slug,plan_id) VALUES('group management test',$1,(SELECT id FROM plans WHERE code='free')) RETURNING id`, fmt.Sprintf("manage-%d", xid)).Scan(&tenant); err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(`SET LOCAL ROLE exam_app`); err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(`SELECT set_config('app.current_tenant',$1,true)`, fmt.Sprint(tenant)); err != nil {
		t.Fatal(err)
	}
	var g1, g2, pid, future, started int64
	for _, gid := range []*int64{&g1, &g2} {
		if err = tx.QueryRow(`INSERT INTO participant_groups(tenant_id,name) VALUES($1,'shared') RETURNING id`, tenant).Scan(gid); err != nil {
			t.Fatal(err)
		}
	}
	for i, e := range []*int64{&future, &started} {
		when := "1 day"
		if i == 1 {
			when = "-1 day"
		}
		if err = tx.QueryRow(`INSERT INTO exams(tenant_id,unique_code,title,duration_minutes,starts_at,ends_at) VALUES($1,$2,'test',60,now()+$3::interval,now()+interval '3 days') RETURNING id`, tenant, fmt.Sprintf("%06d%02d", xid%1000000, i), when).Scan(e); err != nil {
			t.Fatal(err)
		}
	}
	for _, gid := range []int64{g1, g2} {
		if _, err = addProfile(ctx, tx, tenant, gid, "Original Person", "09120000001", "person-one", "hash-original"); err != nil {
			t.Fatal(err)
		}
		for _, eid := range []int64{future, started} {
			if _, err = tx.Exec(`INSERT INTO exam_participant_groups(tenant_id,exam_id,group_id) VALUES($1,$2,$3)`, tenant, eid, gid); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err = tx.QueryRow(`SELECT id FROM participant_profiles WHERE tenant_id=$1 AND mobile='09120000001'`, tenant).Scan(&pid); err != nil {
		t.Fatal(err)
	}
	if err = syncGroupExam(ctx, tx, tenant, future, false); err != nil {
		t.Fatal(err)
	}
	if err = syncGroupExam(ctx, tx, tenant, started, true); err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(`INSERT INTO attempts(exam_id,tenant_id,participant_name,participant_identifier,participant_identifier_norm,participant_identifier_hash,session_token_hash,question_order,expires_at) VALUES($1,$2,'Original Person','person-one','personone',decode(repeat('01',32),'hex'),decode(repeat('02',32),'hex'),'[]'::jsonb,now()+interval '1 hour')`, started, tenant); err != nil {
		t.Fatal(err)
	}
	if _, err = addProfile(ctx, tx, tenant, g1, "Other Person", "09120000002", "person-two", "hash-other"); err != nil {
		t.Fatal(err)
	}
	if err = editGroupPerson(ctx, tx, tenant, g1, pid, "Changed Person", "09120000002"); err == nil {
		t.Fatal("duplicate mobile must not merge accounts")
	}
	if err = editGroupPerson(ctx, tx, tenant, g1, pid, "Changed Person", "09120000003"); err != nil {
		t.Fatal(err)
	}
	var name, mobile, hash string
	if err = tx.QueryRow(`SELECT full_name,mobile,password_hash FROM participant_profiles WHERE id=$1`, pid).Scan(&name, &mobile, &hash); err != nil || name != "Changed Person" || mobile != "09120000003" || hash != "hash-original" {
		t.Fatalf("profile: %s %s %s %v", name, mobile, hash, err)
	}
	if err = tx.QueryRow(`SELECT full_name,mobile FROM exam_roster WHERE exam_id=$1 AND group_participant_id=$2`, future, pid).Scan(&name, &mobile); err != nil || name != "Changed Person" || mobile != "09120000003" {
		t.Fatalf("future: %s %s %v", name, mobile, err)
	}
	if err = tx.QueryRow(`SELECT full_name,mobile FROM exam_roster WHERE exam_id=$1 AND group_participant_id=$2`, started, pid).Scan(&name, &mobile); err != nil || name != "Original Person" || mobile != "09120000001" {
		t.Fatalf("started exam changed: %s %s %v", name, mobile, err)
	}
	if err = deleteGroup(ctx, tx, tenant, g1); err != nil {
		t.Fatal(err)
	}
	var n int
	if err = tx.QueryRow(`SELECT count(*) FROM exam_roster WHERE exam_id=$1 AND group_participant_id=$2`, future, pid).Scan(&n); err != nil || n != 1 {
		t.Fatalf("shared member disappeared: %d %v", n, err)
	}
	if _, err = tx.Exec(`INSERT INTO attempts(exam_id,tenant_id,participant_name,participant_identifier,participant_identifier_norm,participant_identifier_hash,session_token_hash,question_order,expires_at) VALUES($1,$2,'Changed Person','person-one','personone',decode(repeat('03',32),'hex'),decode(repeat('04',32),'hex'),'[]'::jsonb,now()+interval '1 hour')`, future, tenant); err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(`SAVEPOINT before_delete`); err != nil {
		t.Fatal(err)
	}
	if err = deleteGroup(ctx, tx, tenant, g2); err != errGroupAttempt {
		t.Fatalf("delete with attempt must fail: %v", err)
	}
	if _, err = tx.Exec(`ROLLBACK TO SAVEPOINT before_delete`); err != nil {
		t.Fatal(err)
	}
	if err = tx.QueryRow(`SELECT count(*) FROM participant_groups WHERE id=$1`, g2).Scan(&n); err != nil || n != 1 {
		t.Fatal("group deletion did not roll back")
	}
	if _, err = tx.Exec(`DELETE FROM attempts WHERE exam_id=$1`, future); err != nil {
		t.Fatal(err)
	}
	if err = deleteGroup(ctx, tx, tenant, g2); err != nil {
		t.Fatal(err)
	}
	if err = syncGroupExam(ctx, tx, tenant, started, true); err != errGroupAttempt {
		t.Fatalf("attempt must prevent manual sync after delete: %v", err)
	}
	for _, check := range []struct {
		query string
		args  []any
		want  int
	}{
		{`SELECT count(*) FROM exam_roster WHERE exam_id=$1 AND group_participant_id=$2`, []any{future, pid}, 0},
		{`SELECT count(*) FROM exam_roster WHERE exam_id=$1 AND group_participant_id=$2`, []any{started, pid}, 1},
		{`SELECT count(*) FROM attempts WHERE exam_id=$1`, []any{started}, 1},
		{`SELECT count(*) FROM participant_profiles WHERE id=$1`, []any{pid}, 1},
	} {
		if err = tx.QueryRow(check.query, check.args...).Scan(&n); err != nil || n != check.want {
			t.Fatalf("%s: got %d want %d: %v", check.query, n, check.want, err)
		}
	}
}

func TestGroupManagementHTTPConfirmationAndStaleContext(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	d, err := db.Open(dsn, 8, 2, "exam_app")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	var xid, tenant, g1, g2, pid, exam int64
	if err = d.SQL().QueryRow(`SELECT txid_current()`).Scan(&xid); err != nil {
		t.Fatal(err)
	}
	if err = d.SQL().QueryRow(`INSERT INTO tenants(name,slug,plan_id) VALUES ('group HTTP',$1,(SELECT id FROM plans WHERE code='free')) RETURNING id`, fmt.Sprintf("manage-http-%d", xid)).Scan(&tenant); err != nil {
		t.Fatal(err)
	}
	defer d.SQL().Exec(`DELETE FROM tenants WHERE id=$1`, tenant)
	for _, id := range []*int64{&g1, &g2} {
		if err = d.SQL().QueryRow(`INSERT INTO participant_groups(tenant_id,name) VALUES($1,'test group') RETURNING id`, tenant).Scan(id); err != nil {
			t.Fatal(err)
		}
	}
	if err = d.SQL().QueryRow(`INSERT INTO participant_profiles(tenant_id,full_name,mobile,identifier,password_hash) VALUES($1,'Old Person','09120000001','person-one','hash') RETURNING id`, tenant).Scan(&pid); err != nil {
		t.Fatal(err)
	}
	if _, err = d.SQL().Exec(`INSERT INTO participant_group_members(tenant_id,group_id,participant_id) VALUES($1,$2,$3)`, tenant, g1, pid); err != nil {
		t.Fatal(err)
	}
	if err = d.SQL().QueryRow(`INSERT INTO exams(tenant_id,unique_code,title,duration_minutes,starts_at,ends_at) VALUES($1,$2,'future',60,now()+interval '1 day',now()+interval '2 days') RETURNING id`, tenant, fmt.Sprintf("%08d", xid%100000000)).Scan(&exam); err != nil {
		t.Fatal(err)
	}
	app := &App{DB: d, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), R: web.NewRenderer()}
	u := &auth.User{TenantID: tenant, ID: 1, WorkspaceRole: "owner"}
	get := func(handler http.HandlerFunc, path string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", path, nil)
		r = r.WithContext(auth.WithUser(r.Context(), u))
		w := httptest.NewRecorder()
		handler(w, r)
		return w
	}
	post := func(handler http.HandlerFunc, v url.Values) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "/", strings.NewReader(v.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r = r.WithContext(auth.WithUser(r.Context(), u))
		w := httptest.NewRecorder()
		handler(w, r)
		return w
	}
	gid := strconv.FormatInt(g1, 10)
	p := strconv.FormatInt(pid, 10)
	w := get(app.Groups, "/app/participants?group="+gid)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `name="groups_version" value="`+gid+`,"`) {
		t.Fatalf("groups version missing: %d %s", w.Code, w.Body.String())
	}
	w = get(app.Participants, "/app/participants/exams?exam="+strconv.FormatInt(exam, 10))
	if w.Code != 200 || !strings.Contains(w.Body.String(), "test group") {
		t.Fatalf("exam view missing groups: %d", w.Code)
	}
	edit := url.Values{"group": {gid}, "person": {p}, "name": {"New Person"}, "mobile": {"09120000003"}, "old_name": {"Old Person"}, "old_mobile": {"09120000001"}, "groups_version": {gid + ","}}
	post(app.EditGroupPerson, edit) // no confirmation
	var name string
	if err = d.SQL().QueryRow(`SELECT full_name FROM participant_profiles WHERE id=$1`, pid).Scan(&name); err != nil || name != "Old Person" {
		t.Fatal("edit without confirmation succeeded")
	}
	if _, err = d.SQL().Exec(`INSERT INTO participant_group_members(tenant_id,group_id,participant_id) VALUES($1,$2,$3)`, tenant, g2, pid); err != nil {
		t.Fatal(err)
	}
	edit.Set("confirm", "on")
	post(app.EditGroupPerson, edit)
	if err = d.SQL().QueryRow(`SELECT full_name FROM participant_profiles WHERE id=$1`, pid).Scan(&name); err != nil || name != "Old Person" {
		t.Fatal("stale groups were accepted")
	}
	edit.Set("groups_version", fmt.Sprintf("%d,%d,", g1, g2))
	post(app.EditGroupPerson, edit)
	if err = d.SQL().QueryRow(`SELECT full_name FROM participant_profiles WHERE id=$1`, pid).Scan(&name); err != nil || name != "New Person" {
		t.Fatalf("confirmed edit not applied: %s %v", name, err)
	}
	if _, err = d.SQL().Exec(`INSERT INTO exam_participant_groups(tenant_id,exam_id,group_id) VALUES($1,$2,$3)`, tenant, exam, g1); err != nil {
		t.Fatal(err)
	}
	del := url.Values{"group": {gid}, "exams_version": {fmt.Sprintf("%d,", exam)}}
	post(app.DeleteGroup, del)
	var count int
	if err = d.SQL().QueryRow(`SELECT count(*) FROM participant_groups WHERE id=$1`, g1).Scan(&count); err != nil || count != 1 {
		t.Fatal("delete without confirmation succeeded")
	}
	del.Set("confirm", "on")
	del.Set("exams_version", "")
	post(app.DeleteGroup, del)
	if err = d.SQL().QueryRow(`SELECT count(*) FROM participant_groups WHERE id=$1`, g1).Scan(&count); err != nil || count != 1 {
		t.Fatal("delete with stale exams succeeded")
	}
	del.Set("exams_version", fmt.Sprintf("%d,", exam))
	post(app.DeleteGroup, del)
	if err = d.SQL().QueryRow(`SELECT count(*) FROM participant_groups WHERE id=$1`, g1).Scan(&count); err != nil || count != 0 {
		t.Fatal("confirmed delete failed")
	}
	if _, err = d.SQL().Exec(`UPDATE exams SET starts_at=now()-interval '1 hour' WHERE id=$1`, exam); err != nil {
		t.Fatal(err)
	}
	sync := url.Values{"exam": {strconv.FormatInt(exam, 10)}, "action": {"sync"}, "return_to": {"exam"}}
	w = post(app.GroupExam, sync)
	if !strings.Contains(w.Header().Get("Location"), "err=") {
		t.Fatal("manual sync accepted without confirmation")
	}
	sync.Set("force", "on")
	w = post(app.GroupExam, sync)
	if !strings.Contains(w.Header().Get("Location"), "ok=") {
		t.Fatalf("manual sync without connected group failed: %s", w.Header().Get("Location"))
	}
}
