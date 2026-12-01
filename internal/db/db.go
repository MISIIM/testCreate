// Package db لایه دسترسی به PostgreSQL است.
//
// قاعده امنیتی: هیچ کوئری‌ای روی داده‌های مستأجر بدون تنظیم app.current_tenant
// اجرا نمی‌شود. اگر فراموش شود، Row Level Security هیچ ردیفی برنمی‌گرداند
// (fail-closed) — یعنی باگ به «نشت داده» تبدیل نمی‌شود، به «صفحه خالی» تبدیل می‌شود.
package db

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"time"

	_ "github.com/lib/pq"
)

type DB struct {
	sql       *sql.DB
	role      string // فقط توسعه: SET LOCAL ROLE برای اینکه RLS اعمال شود
	adminRole string // نقش BYPASSRLS برای پنل مدیر
}

func Open(dsn string, maxOpen, maxIdle int, role string) (*DB, error) {
	sqlDB, err := sql.Open("postgres", dsn)
	if err != nil {
		return nil, fmt.Errorf("db: باز کردن اتصال: %w", err)
	}
	sqlDB.SetMaxOpenConns(maxOpen)
	sqlDB.SetMaxIdleConns(maxIdle)
	sqlDB.SetConnMaxLifetime(30 * time.Minute)
	sqlDB.SetConnMaxIdleTime(5 * time.Minute)
	return &DB{sql: sqlDB, role: role}, nil
}

func (d *DB) Close() error { return d.sql.Close() }
func (d *DB) SQL() *sql.DB { return d.sql }

func (d *DB) Ping(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	return d.sql.PingContext(ctx)
}

// Tenant یک زمینه اجرای محدود به یک مشتری است.
type Tenant struct {
	TenantID int64
	UserID   int64
}

// Scope زمینه اجرای یک تراکنش است. هر کدام از دو مقدار می‌تواند صفر باشد:
// صفر یعنی «تنظیم نکن». توجه: نبودِ مستأجر + نقش محدود = صفر ردیف (fail-closed).
type Scope struct {
	TenantID int64
	UserID   int64
}

// InTenantTx یک تراکنش می‌سازد، زمینه مستأجر را تنظیم می‌کند و fn را اجرا می‌کند.
// این تنها راه قانونی دسترسی به جداول دامنه است.
func (d *DB) InTenantTx(ctx context.Context, t Tenant, fn func(context.Context, *sql.Tx) error) error {
	return d.inTx(ctx, &Scope{TenantID: t.TenantID, UserID: t.UserID}, "", fn)
}

// InScope مثل InTenantTx است ولی اجازه می‌دهد فقط کاربر تنظیم شود (صفحه‌های مربوط به
// فهرست مستأجرها، مثلاً قبل از انتخاب مشتری) یا فقط مستأجر (موتور آزمون شرکت‌کننده).
func (d *DB) InScope(ctx context.Context, s Scope, fn func(context.Context, *sql.Tx) error) error {
	return d.inTx(ctx, &s, "", fn)
}

// InAdminTx تراکنش با نقش «بدون RLS» اجرا می‌کند. فقط برای مسیرهای /admin.
func (d *DB) InAdminTx(ctx context.Context, fn func(context.Context, *sql.Tx) error) error {
	if d.adminRole == "" {
		return fmt.Errorf("db: نقش مدیر تنظیم نشده است")
	}
	return d.inTx(ctx, nil, d.adminRole, fn)
}

// InPlainTx برای عملیات بدون مستأجر (ورود، ثبت‌نام، سلامت) استفاده می‌شود.
func (d *DB) InPlainTx(ctx context.Context, fn func(context.Context, *sql.Tx) error) error {
	return d.inTx(ctx, nil, "", fn)
}

// SetAdminRole نقش مدیر را تنظیم می‌کند (پیش‌فرض exam_admin).
func (d *DB) SetAdminRole(role string) { d.adminRole = role }

func (d *DB) inTx(ctx context.Context, t *Scope, roleOverride string, fn func(context.Context, *sql.Tx) error) (err error) {
	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("db: شروع تراکنش: %w", err)
	}
	defer func() {
		if p := recover(); p != nil {
			_ = tx.Rollback()
			panic(p)
		}
		if err != nil {
			_ = tx.Rollback()
		}
	}()

	if t != nil && (t.TenantID > 0 || t.UserID > 0) {
		// is_local=true یعنی در پایان تراکنش خودکار ریست می‌شود.
		tenant := ""
		if t.TenantID > 0 {
			tenant = strconv.FormatInt(t.TenantID, 10)
		}
		user := ""
		if t.UserID > 0 {
			user = strconv.FormatInt(t.UserID, 10)
		}
		if _, err = tx.ExecContext(ctx,
			`SELECT set_config('app.current_tenant', $1, true), set_config('app.current_user', $2, true)`,
			tenant, user,
		); err != nil {
			return fmt.Errorf("db: تنظیم زمینه مستأجر: %w", err)
		}
	}

	// در توسعه، اپ با کاربر سوپرکاربر وصل می‌شود که RLS را دور می‌زند؛
	// پس صریحاً به نقش محدود سوییچ می‌کنیم تا رفتار production بازتولید شود.
	role := d.role
	if roleOverride != "" {
		role = roleOverride
	}
	if role != "" {
		if _, err = tx.ExecContext(ctx, "SET LOCAL ROLE "+quoteIdent(role)); err != nil {
			return fmt.Errorf("db: سوییچ نقش: %w", err)
		}
	}

	if err = fn(ctx, tx); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return fmt.Errorf("db: ثبت تراکنش: %w", err)
	}
	return nil
}

func quoteIdent(s string) string {
	out := make([]rune, 0, len(s)+2)
	out = append(out, '"')
	for _, r := range s {
		if r == '"' {
			out = append(out, '"')
		}
		out = append(out, r)
	}
	out = append(out, '"')
	return string(out)
}

// PoolStats برای متریک‌ها استفاده می‌شود.
type PoolStats struct {
	Open    int
	InUse   int
	Idle    int
	MaxOpen int
	WaitN   int64
}

func (d *DB) Stats() PoolStats {
	s := d.sql.Stats()
	return PoolStats{
		Open: s.OpenConnections, InUse: s.InUse, Idle: s.Idle,
		MaxOpen: s.MaxOpenConnections, WaitN: s.WaitCount,
	}
}
