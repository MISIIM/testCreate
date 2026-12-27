package db

import (
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"fmt"
	"io/fs"
	"log/slog"
	"sort"
	"strings"
	"time"
)

//go:embed migrations/*.sql
var migrationFS embed.FS

// Migrate مهاجرت‌ها را به ترتیب نام فایل اجرا می‌کند.
// هر مهاجرت یک‌بار اجرا می‌شود و اثر انگشتش ذخیره می‌شود تا تغییر پنهان فایل کشف شود.
func (d *DB) Migrate(ctx context.Context, log *slog.Logger) error {
	conn, err := d.sql.Conn(ctx)
	if err != nil {
		return fmt.Errorf("migrate: acquire dedicated connection: %w", err)
	}
	defer conn.Close()

	// قفل مشاوره‌ای روی اتصال اختصاصی: اگر چند نمونه هم‌زمان بالا بیایند،
	// فقط یکی مهاجرت می‌کند و آزادسازی حتماً روی همان اتصال انجام می‌شود.
	var locked bool
	if err := conn.QueryRowContext(ctx, `SELECT pg_try_advisory_lock(884422)`).Scan(&locked); err != nil {
		return fmt.Errorf("migrate: acquire lock: %w", err)
	}
	if !locked {
		return fmt.Errorf("migrate: another instance is running migrations")
	}
	defer func() {
		unlockCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = conn.ExecContext(unlockCtx, `SELECT pg_advisory_unlock(884422)`)
	}()

	if _, err := conn.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS schema_migrations (
			version    TEXT PRIMARY KEY,
			checksum   TEXT NOT NULL,
			applied_at TIMESTAMPTZ NOT NULL DEFAULT now()
		)`); err != nil {
		return fmt.Errorf("migrate: create schema versions table: %w", err)
	}

	files, err := fs.Glob(migrationFS, "migrations/*.sql")
	if err != nil {
		return err
	}
	sort.Strings(files)

	applied := map[string]string{}
	rows, err := conn.QueryContext(ctx, `SELECT version, checksum FROM schema_migrations`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var v, c string
		if err := rows.Scan(&v, &c); err != nil {
			rows.Close()
			return err
		}
		applied[v] = c
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()

	for _, f := range files {
		version := strings.TrimSuffix(strings.TrimPrefix(f, "migrations/"), ".sql")
		body, err := migrationFS.ReadFile(f)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(body)
		checksum := hex.EncodeToString(sum[:])

		if prev, ok := applied[version]; ok {
			if prev != checksum {
				return fmt.Errorf("migrate: file %s changed after it was applied", version)
			}
			continue
		}

		start := time.Now()
		tx, err := conn.BeginTx(ctx, nil)
		if err != nil {
			return fmt.Errorf("migrate: begin tx %s: %w", version, err)
		}
		if _, err := tx.ExecContext(ctx, string(body)); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("migrate: apply %s: %w", version, err)
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO schema_migrations (version, checksum) VALUES ($1, $2)`,
			version, checksum); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("migrate: record %s: %w", version, err)
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("migrate: commit %s: %w", version, err)
		}
		log.Info("migration applied", "version", version, "duration", time.Since(start).String())
	}
	return nil
}

// EnsureRoles نقش‌های دیتابیس را می‌سازد (بی‌اثر اگر وجود داشته باشند).
// در production معمولاً DBA این کار را انجام داده است؛ برای نصب ساده اینجا هم تکرار می‌شود.
func (d *DB) EnsureRoles(ctx context.Context) error {
	stmts := []string{
		`DO $$ BEGIN
			IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'exam_owner') THEN
				CREATE ROLE exam_owner NOLOGIN;
			END IF;
			IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'exam_app') THEN
				CREATE ROLE exam_app LOGIN NOBYPASSRLS;
			END IF;
			IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'exam_admin') THEN
				CREATE ROLE exam_admin LOGIN BYPASSRLS;
			END IF;
		END $$`,
		// کاربرِ لاگین‌شده باید بتواند به نقش اپ سوییچ کند تا RLS در همه محیط‌ها
		// (از جمله توسعه با کاربر سوپرکاربر) یکسان اعمال شود.
		// توجه: exam_app عمداً عضو exam_owner نیست، وگرنه مالک جدول‌ها می‌شد
		// و از سیاست‌های RLS جداول غیر-FORCE (tenants/tenant_members) عبور می‌کرد.
		`GRANT exam_app TO CURRENT_USER`,
		// پنل مدیر با SET LOCAL ROLE exam_admin کار می‌کند؛ بدون این مجوز،
		// /admin با «permission denied to set role» شکست می‌خورد.
		`GRANT exam_admin TO CURRENT_USER`,
		`GRANT USAGE ON SCHEMA public TO exam_app, exam_admin`,
		`GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO exam_app`,
		`GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA public TO exam_app`,
		`GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO exam_admin`,
		`GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA public TO exam_admin`,
	}
	for _, s := range stmts {
		if _, err := d.sql.ExecContext(ctx, s); err != nil {
			return fmt.Errorf("roles: %w", err)
		}
	}
	return nil
}
