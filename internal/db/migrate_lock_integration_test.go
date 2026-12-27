package db

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

func TestMigrateUsesAndReleasesSameConnectionLock(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	d, err := Open(dsn, 8, 4, "")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	conn, err := d.SQL().Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err = conn.ExecContext(ctx, `SELECT pg_advisory_lock(884422)`); err != nil {
		t.Fatal(err)
	}
	if err = d.Migrate(ctx, testLogger(t)); err == nil || !strings.Contains(err.Error(), "another instance") {
		t.Fatalf("expected migration lock failure: %v", err)
	}
	if _, err = conn.ExecContext(ctx, `SELECT pg_advisory_unlock(884422)`); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		if err = d.Migrate(ctx, testLogger(t)); err != nil {
			t.Fatal(err)
		}
	}
	var acquired bool
	if err = conn.QueryRowContext(ctx, `SELECT pg_try_advisory_lock(884422)`).Scan(&acquired); err != nil || !acquired {
		t.Fatalf("lock leaked: %v %v", acquired, err)
	}
	if _, err = conn.ExecContext(ctx, `SELECT pg_advisory_unlock(884422)`); err != nil {
		t.Fatal(err)
	}
}
