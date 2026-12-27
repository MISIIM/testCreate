package updatebackup

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "github.com/lib/pq"
)

// Requires an explicitly supplied disposable PostgreSQL superuser connection.
// It creates and removes randomly named databases and roles, never using the
// ordinary application database as the restore target.
func TestPostgresForcedRLSBackupAndRestore(t *testing.T) {
	adminURL := os.Getenv("TEST_BACKUP_DATABASE_URL")
	dump := os.Getenv("TEST_PG_DUMP")
	restore := os.Getenv("TEST_PG_RESTORE")
	if adminURL == "" || dump == "" || restore == "" {
		t.Skip("set TEST_BACKUP_DATABASE_URL, TEST_PG_DUMP and TEST_PG_RESTORE")
	}
	var rnd [6]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		t.Fatal(err)
	}
	s := hex.EncodeToString(rnd[:])
	owner := "backup_owner_" + s
	role := "backup_bypass_" + s
	source := "backup_source_" + s
	target := "backup_restore_" + s
	admin, err := sql.Open("postgres", adminURL)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	execSQL := func(db *sql.DB, q string) {
		t.Helper()
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatalf("SQL %q: %v", q, err)
		}
	}
	execSQL(admin, "CREATE ROLE "+owner+" LOGIN")
	defer admin.Exec("DROP ROLE IF EXISTS " + owner)
	execSQL(admin, "CREATE ROLE "+role+" NOLOGIN BYPASSRLS")
	defer admin.Exec("DROP ROLE IF EXISTS " + role)
	execSQL(admin, "GRANT "+role+" TO "+owner)
	execSQL(admin, "CREATE DATABASE "+source+" OWNER "+owner)
	defer admin.Exec("DROP DATABASE IF EXISTS " + source + " WITH (FORCE)")
	execSQL(admin, "CREATE DATABASE "+target+" OWNER "+owner)
	defer admin.Exec("DROP DATABASE IF EXISTS " + target + " WITH (FORCE)")
	mkURL := func(db, user string) string {
		u, err := url.Parse(adminURL)
		if err != nil {
			t.Fatal(err)
		}
		u.Path = "/" + db
		if user != "" {
			u.User = url.User(user)
		}
		return u.String()
	}
	src, err := sql.Open("postgres", mkURL(source, ""))
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	execSQL(src, "CREATE TABLE backup_data (id integer PRIMARY KEY, secret text NOT NULL)")
	execSQL(src, "INSERT INTO backup_data VALUES (1, 'force-rls-secret')")
	execSQL(src, "ALTER TABLE backup_data ENABLE ROW LEVEL SECURITY")
	execSQL(src, "ALTER TABLE backup_data FORCE ROW LEVEL SECURITY")
	execSQL(src, "CREATE POLICY deny_all ON backup_data USING (false)")
	execSQL(src, "GRANT USAGE ON SCHEMA public TO "+role+", "+owner)
	execSQL(src, "GRANT SELECT ON backup_data TO "+role+", "+owner)
	dir := filepath.Join(t.TempDir(), "backups")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	o := Options{DatabaseURL: mkURL(source, owner), Role: owner, Directory: dir, PgDump: dump, PgRestore: restore}
	if _, err := Create(ctx, o); err == nil {
		t.Fatal("accepted role without BYPASSRLS")
	}
	// Defense in depth: pg_dump itself must also reject forced RLS rather than
	// silently produce a filtered backup if a role loses bypass privileges.
	ownerEnv, err := connectionEnv(o.DatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	unprivilegedDump := exec.CommandContext(ctx, dump, "--format=custom", "--no-password", "--role="+owner)
	unprivilegedDump.Env = ownerEnv
	if err := unprivilegedDump.Run(); err == nil {
		t.Fatal("pg_dump unexpectedly bypassed forced RLS")
	}
	o.Role = role
	file, err := Create(ctx, o)
	if err != nil {
		t.Fatalf("backup failed: %v", err)
	}
	env, err := connectionEnv(mkURL(target, ""))
	if err != nil {
		t.Fatal(err)
	}
	command := exec.CommandContext(ctx, restore, "--exit-on-error", "--no-owner", "--no-acl", "--dbname="+target, file)
	command.Env = env
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("restore failed: %v: %s", err, output)
	}
	restored, err := sql.Open("postgres", mkURL(target, ""))
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	var value string
	if err := restored.QueryRowContext(ctx, "SELECT secret FROM backup_data WHERE id=1").Scan(&value); err != nil || value != "force-rls-secret" {
		t.Fatalf("restored data %q: %v", value, err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || !strings.HasSuffix(entries[0].Name(), ".dump") {
		t.Fatalf("unexpected files: %v", entries)
	}
}
