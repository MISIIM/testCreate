package panel

import (
	"context"
	"database/sql"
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

func TestGroupMembersPaginationSearchSortAndBulk(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	d, e := db.Open(dsn, 8, 2, "exam_app")
	if e != nil {
		t.Fatal(e)
	}
	defer d.Close()
	var xid, tenant, gid, otherGroup, otherTenant, foreignID int64
	if e = d.SQL().QueryRow(`SELECT txid_current()`).Scan(&xid); e != nil {
		t.Fatal(e)
	}
	if e = d.SQL().QueryRow(`INSERT INTO tenants(name,slug,plan_id,plan_expires_at) VALUES ('member tests',$1,(SELECT id FROM plans WHERE code='basic'),now()+interval '1 day') RETURNING id`, fmt.Sprintf("group-members-%d", xid)).Scan(&tenant); e != nil {
		t.Fatal(e)
	}
	defer d.SQL().Exec(`DELETE FROM tenants WHERE id=$1`, tenant)
	if e = d.SQL().QueryRow(`INSERT INTO tenants(name,slug,plan_id) VALUES ('other tenant',$1,(SELECT id FROM plans WHERE code='free')) RETURNING id`, fmt.Sprintf("group-other-%d", xid)).Scan(&otherTenant); e != nil {
		t.Fatal(e)
	}
	defer d.SQL().Exec(`DELETE FROM tenants WHERE id=$1`, otherTenant)
	if e = d.SQL().QueryRow(`INSERT INTO participant_groups(tenant_id,name) VALUES($1,'A group') RETURNING id`, tenant).Scan(&gid); e != nil {
		t.Fatal(e)
	}
	if e = d.SQL().QueryRow(`INSERT INTO participant_groups(tenant_id,name) VALUES($1,'Shared group') RETURNING id`, tenant).Scan(&otherGroup); e != nil {
		t.Fatal(e)
	}
	var ids []int64
	for i := 0; i < 32; i++ {
		var id int64
		if e = d.SQL().QueryRow(`INSERT INTO participant_profiles(tenant_id,full_name,mobile,identifier,password_hash) VALUES($1,$2,$3,$4,'saved-hash') RETURNING id`, tenant, fmt.Sprintf("Member %02d", i), fmt.Sprintf("0912%07d", i), fmt.Sprintf("user%02d", i)).Scan(&id); e != nil {
			t.Fatal(e)
		}
		ids = append(ids, id)
		if _, e = d.SQL().Exec(`INSERT INTO participant_group_members(tenant_id,group_id,participant_id,created_at) VALUES($1,$2,$3,now()+$4*interval '1 second')`, tenant, gid, id, i); e != nil {
			t.Fatal(e)
		}
	}
	if _, e = d.SQL().Exec(`INSERT INTO participant_group_members(tenant_id,group_id,participant_id) VALUES($1,$2,$3)`, tenant, otherGroup, ids[0]); e != nil {
		t.Fatal(e)
	}
	if e = d.SQL().QueryRow(`INSERT INTO participant_profiles(tenant_id,full_name,mobile,identifier,password_hash) VALUES($1,'Foreign','09123456789','foreign','hash') RETURNING id`, otherTenant).Scan(&foreignID); e != nil {
		t.Fatal(e)
	}
	app := &App{DB: d, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), R: web.NewRenderer()}
	u := &auth.User{TenantID: tenant, ID: 1, WorkspaceRole: "owner"}
	get := func(query string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "/app/participants?group="+strconv.FormatInt(gid, 10)+query, nil)
		r = r.WithContext(auth.WithUser(r.Context(), u))
		w := httptest.NewRecorder()
		app.Groups(w, r)
		return w
	}
	post := func(v url.Values) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "/app/participants/groups/people/bulk", strings.NewReader(v.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r = r.WithContext(auth.WithUser(r.Context(), u))
		w := httptest.NewRecorder()
		app.BulkGroupPeople(w, r)
		return w
	}
	checkPage := func(q string, contains, absent string, count int) {
		t.Helper()
		w := get(q)
		body := w.Body.String()
		if w.Code != 200 || !strings.Contains(body, contains) || (absent != "" && strings.Contains(body, absent)) || strings.Count(body, "data-participant-row") != count {
			t.Fatalf("page %q: %d count %d includes %q: %v absent %q: %v; body %s", q, w.Code, strings.Count(body, "data-participant-row"), contains, strings.Contains(body, contains), absent, strings.Contains(body, absent), body)
		}
	}
	checkPage("&sort=name", "Member 00", "Member 15", 15)
	checkPage("&sort=name&page=2", "Member 15", "Member 00", 15)
	checkPage("&sort=newest", "Member 31", "Member 00", 15)
	checkPage("&sort=oldest", "Member 00", "Member 31", 15)
	checkPage("&sort=oldest&page=999", "Member 31", "Member 00", 2)
	checkPage("&q="+url.QueryEscape("۰۹۱۲۰۰۰۰۰۳۱"), "Member 31", "Member 00", 1)
	checkPage("&q=%25", "نتیجه‌ای پیدا نشد", "Member 00", 0)
	filtered := get("&q=Member&sort=newest")
	if !strings.Contains(filtered.Body.String(), "page=2&amp;q=Member&amp;sort=newest") {
		t.Fatal("pagination must preserve search and sorting")
	}
	// The same authorization gate applies to the bulk route.
	badReq := httptest.NewRequest("POST", "/app/participants/groups/people/bulk", strings.NewReader("group=1&person=1&operation=remove"))
	badReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	badReq = badReq.WithContext(auth.WithUser(badReq.Context(), &auth.User{TenantID: tenant, ID: 1, WorkspaceRole: "viewer"}))
	denied := httptest.NewRecorder()
	app.BulkGroupPeople(denied, badReq)
	if denied.Code != http.StatusForbidden {
		t.Fatalf("viewer allowed: %d", denied.Code)
	}
	id := strconv.FormatInt(gid, 10)
	p0 := strconv.FormatInt(ids[0], 10)
	p1 := strconv.FormatInt(ids[1], 10)
	review := url.Values{"group": {id}, "person": {p0, p1}, "operation": {"edit"}}
	w := post(review)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Shared group") || !strings.Contains(w.Body.String(), `name="stage" value="commit"`) {
		t.Fatalf("review failed: %d %s", w.Code, w.Body.String())
	}
	commit := url.Values{"group": {id}, "person": {p0, p1}, "operation": {"edit"}, "stage": {"commit"}, "confirm": {"on"}}
	for i, p := range []string{p0, p1} {
		commit.Set("old_name_"+p, fmt.Sprintf("Member %02d", i))
		commit.Set("old_mobile_"+p, fmt.Sprintf("0912%07d", i))
		commit.Set("groups_version_"+p, id+",")
		commit.Set("name_"+p, fmt.Sprintf("Changed %d", i))
		commit.Set("mobile_"+p, fmt.Sprintf("0913%07d", i))
	}
	commit.Set("groups_version_"+p0, fmt.Sprintf("%d,%d,", gid, otherGroup))
	commit.Set("mobile_"+p1, "09120000002") // duplicate mobile causes complete rollback
	w = post(commit)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "هیچ تغییری ذخیره نشد") || !strings.Contains(w.Body.String(), "Changed 0") {
		t.Fatalf("edit error should preserve inputs: %d %s", w.Code, w.Body.String())
	}
	var name, hash string
	if e = d.SQL().QueryRow(`SELECT full_name,password_hash FROM participant_profiles WHERE id=$1`, ids[0]).Scan(&name, &hash); e != nil || name != "Member 00" || hash != "saved-hash" {
		t.Fatalf("atomic rollback %q %q %v", name, hash, e)
	}
	commit.Set("return_q", "Member")
	commit.Set("return_sort", "newest")
	commit.Set("return_page", "2")
	commit.Set("mobile_"+p1, "09130000001")
	commit.Set("groups_version_"+p0, id+",")
	w = post(commit)
	if !strings.Contains(w.Header().Get("Location"), "err=") {
		t.Fatal("stale context accepted")
	}
	commit.Set("groups_version_"+p0, fmt.Sprintf("%d,%d,", gid, otherGroup))
	w = post(commit)
	if !strings.Contains(w.Header().Get("Location"), "ok=") {
		t.Fatalf("commit failed %s %s", w.Header().Get("Location"), w.Body.String())
	}
	if !strings.Contains(w.Header().Get("Location"), "page=2") || !strings.Contains(w.Header().Get("Location"), "sort=newest") || !strings.Contains(w.Header().Get("Location"), "q=Member") {
		t.Fatal("edit lost filter context", w.Header().Get("Location"))
	}

	if e = d.SQL().QueryRow(`SELECT full_name,password_hash FROM participant_profiles WHERE id=$1`, ids[0]).Scan(&name, &hash); e != nil || name != "Changed 0" || hash != "saved-hash" {
		t.Fatalf("edit result %q %q %v", name, hash, e)
	}
	// Future rosters sync with group changes; started exam records remain frozen.
	var future, started int64
	for i, target := range []*int64{&future, &started} {
		when := "1 day"
		if i == 1 {
			when = "-1 day"
		}
		if e = d.SQL().QueryRow(`INSERT INTO exams(tenant_id,unique_code,title,duration_minutes,starts_at,ends_at) VALUES($1,$2,'bulk test',60,now()+$3::interval,now()+interval '3 days') RETURNING id`, tenant, fmt.Sprintf("%06d%02d", xid%1000000, i), when).Scan(target); e != nil {
			t.Fatal(e)
		}
		if _, e = d.SQL().Exec(`INSERT INTO exam_participant_groups(tenant_id,exam_id,group_id) VALUES($1,$2,$3)`, tenant, *target, gid); e != nil {
			t.Fatal(e)
		}
	}
	e = app.groupTx(context.Background(), u, func(ctx context.Context, tx *sql.Tx) error {
		if e := syncGroupExam(ctx, tx, tenant, future, false); e != nil {
			return e
		}
		return syncGroupExam(ctx, tx, tenant, started, true)
	})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = d.SQL().Exec(`INSERT INTO attempts(exam_id,tenant_id,participant_name,participant_identifier,participant_identifier_norm,participant_identifier_hash,session_token_hash,question_order,expires_at) VALUES($1,$2,'Changed 0','user00','user00',decode(repeat('01',32),'hex'),decode(repeat('02',32),'hex'),'[]'::jsonb,now()+interval '1 hour')`, future, tenant); e != nil {
		t.Fatal(e)
	}
	removal := url.Values{"group": {id}, "person": {p0, p1}, "operation": {"remove"}, "stage": {"commit"}, "confirm": {"on"}}
	for i, p := range []string{p0, p1} {
		removal.Set("old_name_"+p, fmt.Sprintf("Changed %d", i))
		removal.Set("old_mobile_"+p, fmt.Sprintf("0913%07d", i))
		removal.Set("groups_version_"+p, id+",")
	}
	removal.Set("groups_version_"+p0, fmt.Sprintf("%d,%d,", gid, otherGroup))
	removal.Del("confirm")
	w = post(removal)
	if !strings.Contains(w.Header().Get("Location"), "err=") {
		t.Fatal("remove without confirmation")
	}
	removal.Set("confirm", "on")
	removal.Set("person", strconv.FormatInt(foreignID, 10))
	w = post(removal)
	if !strings.Contains(w.Header().Get("Location"), "err=") {
		t.Fatal("foreign member accepted")
	}
	removal["person"] = []string{p0, p1}
	w = post(removal)
	if !strings.Contains(w.Header().Get("Location"), "err=") {
		t.Fatal("removal with attempt must fail")
	}
	var intact int
	if e = d.SQL().QueryRow(`SELECT count(*) FROM participant_group_members WHERE group_id=$1 AND participant_id IN ($2,$3)`, gid, ids[0], ids[1]).Scan(&intact); e != nil || intact != 2 {
		t.Fatal("partial bulk removal", intact, e)
	}
	if _, e = d.SQL().Exec(`DELETE FROM attempts WHERE exam_id=$1 AND tenant_id=$2`, future, tenant); e != nil {
		t.Fatal(e)
	}
	w = post(removal)
	if !strings.Contains(w.Header().Get("Location"), "ok=") {
		t.Fatalf("remove failed %s", w.Header().Get("Location"))
	}
	var count int
	if e = d.SQL().QueryRow(`SELECT count(*) FROM exam_roster WHERE exam_id=$1 AND group_participant_id IN ($2,$3)`, future, ids[0], ids[1]).Scan(&count); e != nil || count != 0 {
		t.Fatal("future roster not synced", count, e)
	}
	if e = d.SQL().QueryRow(`SELECT count(*) FROM exam_roster WHERE exam_id=$1 AND group_participant_id IN ($2,$3)`, started, ids[0], ids[1]).Scan(&count); e != nil || count != 2 {
		t.Fatal("started roster changed", count, e)
	}
	if e = d.SQL().QueryRow(`SELECT count(*) FROM participant_profiles WHERE id IN ($1,$2)`, ids[0], ids[1]).Scan(&count); e != nil || count != 2 {
		t.Fatal("profiles removed", count, e)
	}
	if e = d.SQL().QueryRow(`SELECT count(*) FROM participant_group_members WHERE group_id=$1 AND participant_id=$2`, otherGroup, ids[0]).Scan(&count); e != nil || count != 1 {
		t.Fatal("shared membership removed", count, e)
	}
}
