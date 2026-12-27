package updatebackup

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConnectionEnv(t *testing.T) {
	env, err := connectionEnv("postgres://owner:p%40ss@localhost:5433/db?sslmode=require")
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(env, "\n")
	for _, want := range []string{"PGUSER=owner", "PGPASSWORD=p@ss", "PGHOST=localhost", "PGPORT=5433", "PGDATABASE=db", "PGSSLMODE=require"} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing %s", want)
		}
	}
	env, err = connectionEnv("postgres://owner@/db?host=%2Ftmp%2Fpostgres&sslmode=disable")
	if err != nil || !strings.Contains(strings.Join(env, "\n"), "PGHOST=/tmp/postgres") {
		t.Fatalf("socket: %v %v", env, err)
	}
	for _, invalid := range []string{"", "postgres://owner@/db", "postgres://owner@localhost/db?options=-cfoo", "postgres://owner@localhost/db?sslmode=disable&sslmode=require", "postgres://owner@localhost/db?host=evil", "postgres://owner@localhost/db?foo=bar", "postgres://owner@localhost/db?sslmode=%zz", "postgres://owner@localhost/db?password=foo", "postgres://owner@localhost/a/b"} {
		if _, err := connectionEnv(invalid); err == nil {
			t.Errorf("accepted %q", invalid)
		}
	}
}
func tool(t *testing.T, dir, name, body string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body+"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	return p
}
func roleOK(ctx context.Context, _, _ string) error { return ctx.Err() }

func TestCreatePublishesOnlyAfterVerification(t *testing.T) {
	dir := t.TempDir()
	backupDir := filepath.Join(dir, "backups")
	if err := os.Mkdir(backupDir, 0700); err != nil {
		t.Fatal(err)
	}
	dump := tool(t, dir, "dump", `printf 'backup-%s' "$PGDATABASE"`)
	restore := tool(t, dir, "restore", `exit 0`)
	opts := Options{DatabaseURL: "postgres://owner:secret@localhost/omega", Role: "exam_admin", Directory: backupDir, PgDump: dump, PgRestore: restore}
	path, err := create(context.Background(), opts, roleOK)
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil || string(b) != "backup-omega" {
		t.Fatalf("content: %q %v", b, err)
	}
	st, err := os.Stat(path)
	if err != nil || st.Mode().Perm() != 0600 {
		t.Fatalf("mode: %v %v", st, err)
	}
	opts.PgRestore = tool(t, dir, "broken-restore", `exit 1`)
	if _, err := create(context.Background(), opts, roleOK); err == nil {
		t.Fatal("accepted failed verification")
	}
	opts.PgDump = tool(t, dir, "broken-dump", `printf partial; exit 1`)
	if _, err := create(context.Background(), opts, roleOK); err == nil {
		t.Fatal("accepted failed dump")
	}
	entries, err := os.ReadDir(backupDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != filepath.Base(path) {
		t.Fatalf("unexpected partial files: %v", entries)
	}
}
func TestCreateRejectsBadConfig(t *testing.T) {
	dir := t.TempDir()
	d := tool(t, dir, "dump", `echo good`)
	r := tool(t, dir, "restore", `exit 0`)
	opts := Options{DatabaseURL: "postgres://owner@localhost/db", Role: "exam_admin", Directory: dir, PgDump: d, PgRestore: r}
	opts.Role = "exam_admin;touch x"
	if _, err := create(context.Background(), opts, roleOK); err == nil {
		t.Fatal("accepted invalid role")
	}
	opts.Role = "exam_admin"
	if err := os.Chmod(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if _, err := create(context.Background(), opts, roleOK); err == nil {
		t.Fatal("accepted public directory")
	}
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := create(ctx, opts, roleOK); err == nil {
		t.Fatal("accepted canceled operation")
	}
}
