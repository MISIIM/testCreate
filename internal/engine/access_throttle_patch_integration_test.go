package engine

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"testing"

	"github.com/misiim/omegaform/internal/db"
)

func TestExamAccessThrottleResetsAfterLockExpires(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	d, err := db.Open(dsn, 8, 4, "exam_app")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	var xid, tenant, exam int64
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(d.SQL().QueryRow(`SELECT txid_current()`).Scan(&xid))
	must(d.SQL().QueryRow(`INSERT INTO tenants(name,slug,plan_id) VALUES('throttle',$1,(SELECT id FROM plans WHERE code='free')) RETURNING id`, fmt.Sprintf("throttle-%d", xid)).Scan(&tenant))
	defer d.SQL().Exec(`DELETE FROM tenants WHERE id=$1`, tenant)
	must(d.SQL().QueryRow(`INSERT INTO exams(tenant_id,unique_code,title,status,duration_minutes,starts_at,ends_at) VALUES($1,$2,'test','published',60,now()-interval '1 hour',now()+interval '1 hour') RETURNING id`, tenant, fmt.Sprintf("%08d", xid%100000000)).Scan(&exam))
	a := &App{DB: d}
	e := &Exam{ID: exam, TenantID: tenant}
	key := []byte("address-bucket")
	ctx := context.Background()
	for i := 0; i < 3; i++ {
		must(a.recordAccessFailureLimit(ctx, e, key, 3))
		locked, err := a.accessLocked(ctx, e, key)
		must(err)
		if locked != (i == 2) {
			t.Fatalf("failure %d locked=%v", i+1, locked)
		}
	}
	_, err = d.SQL().Exec(`UPDATE exam_access_throttle SET locked_until=now()-interval '1 second' WHERE exam_id=$1`, exam)
	must(err)
	must(a.recordAccessFailureLimit(ctx, e, key, 3))
	var count int
	var until sql.NullTime
	must(d.SQL().QueryRow(`SELECT failures,locked_until FROM exam_access_throttle WHERE exam_id=$1`, exam).Scan(&count, &until))
	if count != 1 || until.Valid {
		t.Fatalf("expired lock not reset: %d %v", count, until)
	}
	_, err = d.SQL().Exec(`UPDATE exam_access_throttle SET failures=2,updated_at=now()-interval '16 minutes' WHERE exam_id=$1`, exam)
	must(err)
	must(a.recordAccessFailureLimit(ctx, e, key, 3))
	must(d.SQL().QueryRow(`SELECT failures,locked_until FROM exam_access_throttle WHERE exam_id=$1`, exam).Scan(&count, &until))
	if count != 1 || until.Valid {
		t.Fatalf("stale failures not reset: %d %v", count, until)
	}
}
