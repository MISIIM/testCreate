package engine

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/misiim/omegaform/internal/db"
)

func TestExamStartSerializesWithRosterChanges(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	d, err := db.Open(dsn, 5, 2, "exam_app")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	var xid, tenant, exam int64
	if err = d.SQL().QueryRow(`SELECT txid_current()`).Scan(&xid); err != nil {
		t.Fatal(err)
	}
	if err = d.SQL().QueryRow(`INSERT INTO tenants(name,slug,plan_id) VALUES('lock test',$1,(SELECT id FROM plans WHERE code='free')) RETURNING id`, fmt.Sprintf("lock-test-%d", xid)).Scan(&tenant); err != nil {
		t.Fatal(err)
	}
	defer d.SQL().Exec(`DELETE FROM tenants WHERE id=$1`, tenant)
	if err = d.SQL().QueryRow(`INSERT INTO exams(tenant_id,unique_code,title,status,duration_minutes,starts_at,ends_at,settings) VALUES($1,$2,'test','published',60,now()-interval '1 hour',now()+interval '1 hour','{"access_mode":"password"}') RETURNING id`, tenant, fmt.Sprintf("%08d", xid%100000000)).Scan(&exam); err != nil {
		t.Fatal(err)
	}
	if _, err = d.SQL().Exec(`INSERT INTO exam_roster(tenant_id,exam_id,full_name,mobile,identifier,password_hash) VALUES($1,$2,'Test Person','09120000000','tester','old-hash')`, tenant, exam); err != nil {
		t.Fatal(err)
	}
	tx, err := d.SQL().Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err = tx.Exec(`SELECT id FROM exams WHERE id=$1 FOR UPDATE`, exam); err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(`UPDATE exam_roster SET password_hash='new-hash' WHERE exam_id=$1`, exam); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		done <- d.InScope(context.Background(), db.Scope{TenantID: tenant}, func(ctx context.Context, inner *sql.Tx) error {
			return lockAndValidateExamStart(ctx, inner, &Exam{ID: exam, TenantID: tenant, AccessMode: "password"}, "tester", "Test Person", "old-hash")
		})
	}()
	select {
	case err := <-done:
		t.Fatalf("start did not wait for roster lock: %v", err)
	case <-time.After(150 * time.Millisecond):
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if !errors.Is(err, errRosterChanged) {
			t.Fatalf("stale password accepted: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("start remained blocked")
	}
	if err = d.InScope(context.Background(), db.Scope{TenantID: tenant}, func(ctx context.Context, inner *sql.Tx) error {
		return lockAndValidateExamStart(ctx, inner, &Exam{ID: exam, TenantID: tenant, AccessMode: "password"}, "tester", "Test Person", "new-hash")
	}); err != nil {
		t.Fatalf("current credential rejected: %v", err)
	}
}
