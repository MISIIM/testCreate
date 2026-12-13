package db

import (
	"context"
	"database/sql"
	"fmt"
	"testing"
)

// These tests document the data that must survive a future group migration.
// TEST_DATABASE_URL must point to an isolated test database with permission to
// create fixtures and SET ROLE exam_app. Every fixture is rolled back.
func TestLegacyRosterCredentialsAndTenantIsolation(t *testing.T) {
	d := testDB(t)
	ctx := context.Background()
	var roleExists bool
	if err := d.SQL().QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM pg_roles WHERE rolname='exam_app')`).Scan(&roleExists); err != nil {
		t.Fatal(err)
	}
	if !roleExists {
		t.Skip("test database does not have the exam_app role")
	}
	tx, err := d.SQL().BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()

	var txid int64
	if err := tx.QueryRowContext(ctx, `SELECT txid_current()`).Scan(&txid); err != nil {
		t.Fatal(err)
	}
	var tenants [2]int64
	for i := range tenants {
		if err := tx.QueryRowContext(ctx, `INSERT INTO tenants(name,slug) VALUES ($1,$2) RETURNING id`,
			"roster fixture", fmt.Sprintf("roster-fixture-%d-%d", txid, i)).Scan(&tenants[i]); err != nil {
			t.Fatal(err)
		}
	}
	var exams [3]int64
	for i := range exams {
		tenant := tenants[0]
		if i == 2 {
			tenant = tenants[1]
		}
		// No public index collision with real exams; a duplicate code still
		// fails safely and the whole fixture is rolled back.
		code := fmt.Sprintf("%06d%02d", txid%1_000_000, i)
		if err := tx.QueryRowContext(ctx, `
			INSERT INTO exams(tenant_id,unique_code,title,duration_minutes,starts_at,ends_at)
			VALUES($1,$2,'fixture',60,now()+interval '1 day',now()+interval '2 days') RETURNING id`,
			tenant, code).Scan(&exams[i]); err != nil {
			t.Fatal(err)
		}
	}
	for i, exam := range exams {
		tenant := tenants[0]
		if i == 2 {
			tenant = tenants[1]
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO exam_roster(tenant_id,exam_id,full_name,mobile,identifier,password_hash)
			VALUES($1,$2,'نام نمونه','09123456789',$3,$4)`, tenant, exam,
			fmt.Sprintf("user-%d", i), fmt.Sprintf("hash-%d", i)); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := tx.ExecContext(ctx, `SET LOCAL ROLE exam_app`); err != nil {
		t.Fatalf("test database must allow SET ROLE exam_app: %v", err)
	}
	if _, err := tx.ExecContext(ctx, `SELECT set_config('app.current_tenant',$1,true)`, fmt.Sprint(tenants[0])); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM exam_roster WHERE exam_id = ANY($1)`,
		// pq's array representation is accepted by PostgreSQL as bigint[].
		fmt.Sprintf("{%d,%d,%d}", exams[0], exams[1], exams[2])).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 2 {
		t.Fatalf("tenant saw %d roster entries, want 2", count)
	}
	for i := 0; i < 2; i++ {
		var identifier, hash string
		if err := tx.QueryRowContext(ctx, `SELECT identifier,password_hash FROM exam_roster WHERE exam_id=$1`, exams[i]).Scan(&identifier, &hash); err != nil {
			t.Fatal(err)
		}
		if identifier != fmt.Sprintf("user-%d", i) || hash != fmt.Sprintf("hash-%d", i) {
			t.Fatalf("exam %d credentials changed: %q, %q", i, identifier, hash)
		}
	}
	var leaked string
	err = tx.QueryRowContext(ctx, `SELECT identifier FROM exam_roster WHERE exam_id=$1`, exams[2]).Scan(&leaked)
	if err != sql.ErrNoRows {
		t.Fatalf("another tenant's roster must be invisible, got %q and %v", leaked, err)
	}
}
