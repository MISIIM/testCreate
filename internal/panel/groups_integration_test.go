package panel

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"

	"github.com/misiim/omegaform/internal/db"
)

func TestGroupsLegacyAndSynchronization(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	d, err := db.Open(dsn, 2, 1, "")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ctx := context.Background()
	var ready bool
	if err := d.SQL().QueryRowContext(ctx, `SELECT to_regclass('participant_profiles') IS NOT NULL`).Scan(&ready); err != nil {
		t.Fatal(err)
	}
	if !ready {
		t.Skip("draft group migration is not applied to this test database")
	}
	tx, err := d.SQL().BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	var xid, tenant, other int64
	if err = tx.QueryRow(`SELECT txid_current()`).Scan(&xid); err != nil {
		t.Fatal(err)
	}
	for i, p := range []*int64{&tenant, &other} {
		if err = tx.QueryRow(`INSERT INTO tenants(name,slug,plan_id) VALUES ('group test',$1,(SELECT id FROM plans WHERE code='free')) RETURNING id`, fmt.Sprintf("group-test-%d-%d", xid, i)).Scan(p); err != nil {
			t.Fatal(err)
		}
	}
	var old1, old2, future, started int64
	for i, p := range []*int64{&old1, &old2, &future, &started} {
		when := "1 day"
		if i == 3 {
			when = "-1 day"
		}
		err = tx.QueryRow(`INSERT INTO exams(tenant_id,unique_code,title,duration_minutes,starts_at,ends_at) VALUES($1,$2,'test',60,now()+$3::interval,now()+interval '3 days') RETURNING id`, tenant, fmt.Sprintf("%06d%02d", xid%1000000, i), when).Scan(p)
		if err != nil {
			t.Fatal(err)
		}
	}
	for i, e := range []int64{old1, old2} {
		_, err = tx.Exec(`INSERT INTO exam_roster(tenant_id,exam_id,full_name,mobile,identifier,password_hash) VALUES($1,$2,'Old person','09123456789',$3,$4)`, tenant, e, fmt.Sprintf("old%d", i), fmt.Sprintf("hash%d", i))
		if err != nil {
			t.Fatal(err)
		}
	}
	if _, err = tx.Exec(`SET LOCAL ROLE exam_app`); err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(`SELECT set_config('app.current_tenant',$1,true)`, fmt.Sprint(tenant)); err != nil {
		t.Fatal(err)
	}
	if err = migrateLegacyGroups(ctx, tx, tenant); err != nil {
		t.Fatalf("migration: %v", err)
	}
	var groups, count int
	var review bool
	if err = tx.QueryRow(`SELECT count(*) FROM participant_groups WHERE tenant_id=$1`, tenant).Scan(&groups); err != nil {
		t.Fatal(err)
	}
	if groups != 2 {
		t.Fatalf("legacy groups = %d", groups)
	}
	if err = tx.QueryRow(`SELECT needs_review FROM participant_profiles WHERE tenant_id=$1 AND mobile='09123456789'`, tenant).Scan(&review); err != nil || !review {
		t.Fatalf("conflict must be reviewed: %v %v", review, err)
	}
	for i, e := range []int64{old1, old2} {
		var id, hash string
		if err = tx.QueryRow(`SELECT identifier,password_hash FROM exam_roster WHERE exam_id=$1`, e).Scan(&id, &hash); err != nil || id != fmt.Sprintf("old%d", i) || hash != fmt.Sprintf("hash%d", i) {
			t.Fatalf("legacy credential changed: %s %s %v", id, hash, err)
		}
	}
	var g1, g2 int64
	for _, p := range []*int64{&g1, &g2} {
		if err = tx.QueryRow(`INSERT INTO participant_groups(tenant_id,name) VALUES($1,'test') RETURNING id`, tenant).Scan(p); err != nil {
			t.Fatal(err)
		}
	}
	for _, g := range []int64{g1, g2} {
		created, e := addProfile(ctx, tx, tenant, g, "New person", "09120000000", "new-person", "new-hash")
		if e != nil {
			t.Fatal(e)
		}
		if created != (g == g1) {
			t.Fatal("existing profile not reused")
		}
	}
	for _, g := range []int64{g1, g2} {
		for _, exam := range []int64{future, started} {
			if _, err = tx.Exec(`INSERT INTO exam_participant_groups(tenant_id,exam_id,group_id) VALUES($1,$2,$3)`, tenant, exam, g); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err = syncGroupExam(ctx, tx, tenant, future, false); err != nil {
		t.Fatal(err)
	}
	if err = syncGroupExam(ctx, tx, tenant, started, false); err != nil {
		t.Fatal(err)
	}
	if err = tx.QueryRow(`SELECT count(*) FROM exam_roster WHERE exam_id=$1`, future).Scan(&count); err != nil || count != 1 {
		t.Fatalf("shared member should appear once: %d %v", count, err)
	}
	if err = tx.QueryRow(`SELECT count(*) FROM exam_roster WHERE exam_id=$1`, started).Scan(&count); err != nil || count != 0 {
		t.Fatalf("started exam changed without confirmation: %d %v", count, err)
	}
	if err = syncGroupExam(ctx, tx, tenant, started, true); err != nil {
		t.Fatal(err)
	}
	if err = tx.QueryRow(`SELECT count(*) FROM exam_roster WHERE exam_id=$1`, started).Scan(&count); err != nil || count != 1 {
		t.Fatalf("manual sync failed: %d %v", count, err)
	}
	// A real attempt must prevent a later explicit sync from removing or
	// changing its identity, while the attempt itself remains intact.
	if _, err = tx.Exec(`INSERT INTO attempts(exam_id,tenant_id,participant_name,participant_identifier,participant_identifier_norm,participant_identifier_hash,session_token_hash,question_order,expires_at) VALUES($1,$2,'New person','new-person','newperson',decode(repeat('01',32),'hex'),decode(repeat('02',32),'hex'),'[]'::jsonb,now()+interval '1 hour')`, started, tenant); err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(`DELETE FROM participant_group_members WHERE group_id=$1`, g1); err != nil {
		t.Fatal(err)
	}
	if err = syncGroupUpcoming(ctx, tx, tenant, g1); err != nil {
		t.Fatal(err)
	}
	if err = tx.QueryRow(`SELECT count(*) FROM exam_roster WHERE exam_id=$1`, future).Scan(&count); err != nil || count != 1 {
		t.Fatal("member in another group must stay")
	}
	if _, err = tx.Exec(`DELETE FROM participant_group_members WHERE group_id=$1`, g2); err != nil {
		t.Fatal(err)
	}
	if err = syncGroupUpcoming(ctx, tx, tenant, g2); err != nil {
		t.Fatal(err)
	}
	if err = tx.QueryRow(`SELECT count(*) FROM exam_roster WHERE exam_id=$1`, future).Scan(&count); err != nil || count != 0 {
		t.Fatal("removed member should leave future exam")
	}
	if err = tx.QueryRow(`SELECT count(*) FROM exam_roster WHERE exam_id=$1`, started).Scan(&count); err != nil || count != 1 {
		t.Fatal("started exam must remain frozen")
	}
	if err = syncGroupExam(ctx, tx, tenant, started, true); !errors.Is(err, errGroupAttempt) {
		t.Fatalf("attempt must protect roster on manual sync: %v", err)
	}
	if err = tx.QueryRow(`SELECT count(*) FROM attempts WHERE exam_id=$1`, started).Scan(&count); err != nil || count != 1 {
		t.Fatal("attempt lost")
	}
	var mode string
	if err = tx.QueryRow(`SELECT COALESCE(settings->>'access_mode','') FROM exams WHERE id=$1`, future).Scan(&mode); err != nil || mode != "password" {
		t.Fatal("empty group must not leave exam open")
	}
	// Different spellings with the same attempt identity must not be merged.
	if _, err = tx.Exec(`SAVEPOINT identity_test`); err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(`WITH p AS (INSERT INTO participant_profiles(tenant_id,full_name,mobile,identifier,password_hash) VALUES($1,'A','mobile-a','one-user','hash'),($1,'B','mobile-b','oneuser','hash') RETURNING id) INSERT INTO participant_group_members(tenant_id,group_id,participant_id) SELECT $1,$2,id FROM p`, tenant, g1); err != nil {
		t.Fatal(err)
	}
	if err = syncGroupExam(ctx, tx, tenant, future, false); !errors.Is(err, errGroupConflict) {
		t.Fatalf("normalized identity collision: %v", err)
	}
	if _, err = tx.Exec(`ROLLBACK TO SAVEPOINT identity_test`); err != nil {
		t.Fatal(err)
	}
	if err = tx.QueryRow(`SELECT count(*) FROM exam_roster WHERE exam_id=$1`, future).Scan(&count); err != nil || count != 0 {
		t.Fatal("conflicting roster must be rolled back")
	}
	// Expired trial must use the free-plan quota (30), not trial's 500.
	if _, err = tx.Exec(`UPDATE tenants SET plan_id=(SELECT id FROM plans WHERE code='trial'),trial_ends_at=now()-interval '1 day' WHERE id=$1`, tenant); err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(`SAVEPOINT quota_test`); err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(`WITH new_people AS (INSERT INTO participant_profiles(tenant_id,full_name,mobile,identifier,password_hash) SELECT $1,'P', 'mobile-'||n, 'ident-'||n,'hash' FROM generate_series(1,31) n RETURNING id) INSERT INTO participant_group_members(tenant_id,group_id,participant_id) SELECT $1,$2,id FROM new_people`, tenant, g1); err != nil {
		t.Fatal(err)
	}
	if err = syncGroupExam(ctx, tx, tenant, future, false); !errors.Is(err, errGroupFull) {
		t.Fatalf("expired trial quota: %v", err)
	}
	if _, err = tx.Exec(`ROLLBACK TO SAVEPOINT quota_test`); err != nil {
		t.Fatal(err)
	}
	if err = tx.QueryRow(`SELECT count(*) FROM exam_roster WHERE exam_id=$1`, future).Scan(&count); err != nil || count != 0 {
		t.Fatal("failed sync should be rolled back")
	}
	if _, err = tx.Exec(`SELECT set_config('app.current_tenant',$1,true)`, fmt.Sprint(other)); err != nil {
		t.Fatal(err)
	}
	if err = tx.QueryRow(`SELECT count(*) FROM participant_profiles`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("RLS leaked profiles: %d %v", count, err)
	}
}
