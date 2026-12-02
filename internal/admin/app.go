// Package admin پنل مدیر کل است. تنها بسته‌ای که با نقش BYPASSRLS اجرا می‌شود.
package admin

import (
	"context"
	"database/sql"
	"fmt"
	"html"
	"log/slog"
	"net/http"
	"runtime"
	"strconv"
	"strings"

	"github.com/misiim/omegaform/internal/auth"
	"github.com/misiim/omegaform/internal/db"
	"github.com/misiim/omegaform/web"
)

// App وابستگی‌های پنل مدیر.
type App struct {
	DB   *db.DB
	Log  *slog.Logger
	R    *web.Renderer
	Env  string
	Addr string
}

func (a *App) render(w http.ResponseWriter, r *http.Request, page, title, desc string, data any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	var b strings.Builder
	if err := a.R.RenderLayout(&b, "admin", page, web.Page{
		Theme: web.ThemeFor(r),
		Title: title, Desc: desc, Path: r.URL.Path,
		User: auth.From(r.Context()), CSRF: auth.CSRFFor(r), Data: data,
	}); err != nil {
		a.Log.Error("رندر پنل مدیر ناموفق", "page", page, "err", err)
		http.Error(w, "خطای داخلی سرور", 500)
		return
	}
	_, _ = w.Write([]byte(b.String()))
}

// Stats آمار کل سامانه.
type Stats struct {
	Tenants     int
	Users       int
	Exams       int
	Published   int
	Attempts    int
	Attempts24h int
	ActiveSubs  int
	Revenue     string
	PlanFree    int
	PlanTrial   int
	PlanBasic   int
	PlanPro     int
}

type dashData struct {
	Stats   Stats
	Recent  []TenantRow
	Version string
}

// TenantRow یک ردیف مشتری.
type TenantRow struct {
	ID        int64
	Name      string
	Slug      string
	Owner     string
	Mobile    string
	PlanCode  string
	State     string
	Status    string
	Exams     int
	Attempts  int
	Members   int
	Seats     int
	Extra     int
	CreatedAt string
}

// Home میزکار مدیر.
func (a *App) Home(w http.ResponseWriter, r *http.Request) {
	d := dashData{}
	err := a.DB.InAdminTx(r.Context(), func(ctx context.Context, tx *sql.Tx) error {
		s := &d.Stats
		if e := tx.QueryRowContext(ctx, `SELECT count(*) FROM tenants WHERE deleted_at IS NULL`).Scan(&s.Tenants); e != nil {
			return e
		}
		_ = tx.QueryRowContext(ctx, `SELECT count(*) FROM users WHERE deleted_at IS NULL`).Scan(&s.Users)
		_ = tx.QueryRowContext(ctx, `SELECT count(*), count(*) FILTER (WHERE status='published')
			FROM exams WHERE deleted_at IS NULL`).Scan(&s.Exams, &s.Published)
		_ = tx.QueryRowContext(ctx, `SELECT count(*), count(*) FILTER (WHERE created_at > now() - interval '24 hours')
			FROM attempts WHERE deleted_at IS NULL`).Scan(&s.Attempts, &s.Attempts24h)
		_ = tx.QueryRowContext(ctx, `SELECT count(*) FROM subscriptions WHERE status='active'`).Scan(&s.ActiveSubs)
		var rev int64
		_ = tx.QueryRowContext(ctx, `SELECT COALESCE(SUM(amount),0) FROM transactions
			WHERE status='paid' AND created_at > now() - interval '30 days'`).Scan(&rev)
		s.Revenue = formatToman(rev)
		_ = tx.QueryRowContext(ctx, `
			SELECT count(*) FILTER (WHERE p.code='free'),
			       count(*) FILTER (WHERE p.code='trial'),
			       count(*) FILTER (WHERE p.code='basic'),
			       count(*) FILTER (WHERE p.code='pro')
			  FROM tenants t LEFT JOIN plans p ON p.id=t.plan_id
			 WHERE t.deleted_at IS NULL`).Scan(&s.PlanFree, &s.PlanTrial, &s.PlanBasic, &s.PlanPro)
		d.Recent = queryTenants(ctx, tx, 8)
		return nil
	})
	if err != nil {
		a.Log.Error("آمار مدیر ناموفق", "err", err)
		a.fail(w, err)
		return
	}
	a.render(w, r, "admin_home", "پنل مدیر — OmegaForm", "آمار کل سامانه.", d)
}

// Tenants فهرست مشتریان.
func (a *App) Tenants(w http.ResponseWriter, r *http.Request) {
	var rows []TenantRow
	err := a.DB.InAdminTx(r.Context(), func(ctx context.Context, tx *sql.Tx) error {
		rows = queryTenants(ctx, tx, 200)
		return nil
	})
	if err != nil {
		a.Log.Error("فهرست مشتریان ناموفق", "err", err)
		a.fail(w, err)
		return
	}
	a.render(w, r, "admin_tenants", "مشتریان — پنل مدیر", "مدیریت پلن و وضعیت مشتریان.",
		struct {
			Rows []TenantRow
			OK   string
		}{Rows: rows, OK: r.URL.Query().Get("ok")})
}

func queryTenants(ctx context.Context, tx *sql.Tx, limit int) []TenantRow {
	rows, err := tx.QueryContext(ctx, `
		SELECT t.id, t.name, t.slug, COALESCE(u.full_name,'—'), COALESCE(u.mobile,'—'),
		       COALESCE(p.code,'—'), COALESCE(v.state,'—'), t.status,
		       (SELECT count(*) FROM exams e WHERE e.tenant_id=t.id AND e.deleted_at IS NULL),
		       (SELECT count(*) FROM attempts a WHERE a.tenant_id=t.id AND a.deleted_at IS NULL),
		       (SELECT count(*) FROM tenant_members m WHERE m.tenant_id=t.id),
		       COALESCE(p.max_members, 1) + COALESCE(t.extra_seats, 0),
		       COALESCE(t.extra_seats, 0),
		       to_char(t.created_at, 'YYYY-MM-DD')
		  FROM tenants t
		  LEFT JOIN users u ON u.id = t.owner_user_id
		  LEFT JOIN plans p ON p.id = t.plan_id
		  LEFT JOIN v_tenant_effective_plan v ON v.tenant_id = t.id
		 WHERE t.deleted_at IS NULL
		 ORDER BY t.created_at DESC
		 LIMIT $1`, limit)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []TenantRow
	for rows.Next() {
		var t TenantRow
		if err := rows.Scan(&t.ID, &t.Name, &t.Slug, &t.Owner, &t.Mobile, &t.PlanCode,
			&t.State, &t.Status, &t.Exams, &t.Attempts, &t.Members, &t.Seats, &t.Extra,
			&t.CreatedAt); err != nil {
			return out
		}
		out = append(out, t)
	}
	return out
}

// SetPlan پلن مشتری را تغییر می‌دهد.
func (a *App) SetPlan(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		http.Error(w, "شناسه نامعتبر", 400)
		return
	}
	code := r.FormValue("plan")
	err = a.DB.InAdminTx(r.Context(), func(ctx context.Context, tx *sql.Tx) error {
		var planID int64
		var days int
		if e := tx.QueryRowContext(ctx,
			`SELECT id, duration_days FROM plans WHERE code = $1 AND is_active`, code).
			Scan(&planID, &days); e != nil {
			return fmt.Errorf("پلن ناموجود: %w", e)
		}
		_, e := tx.ExecContext(ctx, `
			UPDATE tenants
			   SET plan_id = $2,
			       plan_expires_at = CASE
			           WHEN (SELECT kind FROM plans WHERE id = $2) = 'paid'
			           THEN now() + ($3::int || ' days')::interval
			           ELSE NULL END
			 WHERE id = $1`, id, planID, days)
		if e != nil {
			return e
		}
		_, e = tx.ExecContext(ctx, `
			INSERT INTO audit_log (actor_id, actor_role, tenant_id, action, entity, entity_id, after)
			VALUES ($1,'super_admin',$2,'plan.change','tenant',$2, jsonb_build_object('plan',$3::text))`,
			auth.From(r.Context()).ID, id, code)
		return e
	})
	if err != nil {
		a.Log.Error("تغییر پلن ناموفق", "err", err)
		http.Error(w, "تغییر پلن ناموفق: "+err.Error(), 400)
		return
	}
	http.Redirect(w, r, "/admin/tenants?ok=plan", http.StatusSeeOther)
}

// SetSeats صندلی‌های اضافهٔ مشتری را تنظیم می‌کند (بالاتر از سقف پلن).
func (a *App) SetSeats(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		http.Error(w, "شناسه نامعتبر", 400)
		return
	}
	n, _ := strconv.Atoi(strings.TrimSpace(r.FormValue("extra_seats")))
	if n < 0 {
		n = 0
	}
	if n > 500 {
		n = 500
	}
	err = a.DB.InAdminTx(r.Context(), func(ctx context.Context, tx *sql.Tx) error {
		if _, e := tx.ExecContext(ctx,
			`UPDATE tenants SET extra_seats = $2, updated_at = now() WHERE id = $1`, id, n); e != nil {
			return e
		}
		_, e := tx.ExecContext(ctx, `
			INSERT INTO audit_log (actor_id, actor_role, tenant_id, action, entity, entity_id, after)
			VALUES ($1,'super_admin',$2,'seats.change','tenant',$2, jsonb_build_object('extra_seats',$3::int))`,
			auth.From(r.Context()).ID, id, n)
		return e
	})
	if err != nil {
		a.Log.Error("تغییر صندلی ناموفق", "err", err)
		http.Error(w, "تغییر صندلی ناموفق: "+err.Error(), 400)
		return
	}
	http.Redirect(w, r, "/admin/tenants?ok=seats", http.StatusSeeOther)
}

// SetStatus وضعیت مشتری را تغییر می‌دهد (فعال/فقط‌خواندنی/مسدود).
func (a *App) SetStatus(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		http.Error(w, "شناسه نامعتبر", 400)
		return
	}
	status := r.FormValue("status")
	if status != "active" && status != "read_only" && status != "suspended" {
		http.Error(w, "وضعیت نامعتبر", 400)
		return
	}
	err = a.DB.InAdminTx(r.Context(), func(ctx context.Context, tx *sql.Tx) error {
		if _, e := tx.ExecContext(ctx, `UPDATE tenants SET status = $2 WHERE id = $1`, id, status); e != nil {
			return e
		}
		_, e := tx.ExecContext(ctx, `
			INSERT INTO audit_log (actor_id, actor_role, tenant_id, action, entity, entity_id, after)
			VALUES ($1,'super_admin',$2,'tenant.status','tenant',$2, jsonb_build_object('status',$3::text))`,
			auth.From(r.Context()).ID, id, status)
		return e
	})
	if err != nil {
		a.Log.Error("تغییر وضعیت ناموفق", "err", err)
		http.Error(w, "تغییر وضعیت ناموفق", 500)
		return
	}
	http.Redirect(w, r, "/admin/tenants?ok=status", http.StatusSeeOther)
}

// fail صفحه خطای قابل‌فهم می‌سازد. پیام خام دیتابیس را پنهان نمی‌کند،
// چون بدون آن عیب‌یابی روی سرور تقریباً ناممکن است و این صفحه فقط برای
// مدیر کل نمایش داده می‌شود.
func (a *App) fail(w http.ResponseWriter, err error) {
	msg := err.Error()
	hint := ""
	switch {
	case strings.Contains(msg, "permission denied to set role"):
		hint = `نقش مدیر به کاربر دیتابیس داده نشده است. روی سرور این را اجرا کن:
			<pre dir="ltr" style="text-align:left;background:var(--surface-2);padding:.8rem;border-radius:10px;overflow:auto">sudo -u postgres psql -d omegaform -c "GRANT exam_admin TO omegaform;"</pre>
			یا فقط نصب‌کننده را دوباره اجرا کن: <code>sudo bash install.sh</code>`
	case strings.Contains(msg, "does not exist"):
		hint = `نقش‌های دیتابیس ساخته نشده‌اند. نصب‌کننده را دوباره اجرا کن: <code>sudo bash install.sh</code>`
	case strings.Contains(msg, "نقش مدیر تنظیم نشده"):
		hint = `متغیر <code>DB_ADMIN_ROLE</code> در <code>/etc/omegaform/env</code> تنظیم نشده است.`
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusInternalServerError)
	_, _ = w.Write([]byte(`<!doctype html><html lang="fa" dir="rtl"><head><meta charset="utf-8">
	<meta name="viewport" content="width=device-width,initial-scale=1"><title>خطا در پنل مدیر</title>
	<link rel="stylesheet" href="/static/css/app.css">
	<link rel="stylesheet" href="/static/css/forms.css"></head>
	<body style="display:grid;place-items:center;min-height:100vh;padding:1rem">
	<div style="max-width:560px">
	  <h1 style="font-size:1.2rem;margin-bottom:.5rem">خطا در خواندن آمار</h1>
	  <p style="color:var(--muted);font-size:.88rem;line-height:1.9;margin-bottom:1rem">
	    دسترسی پنل مدیر به دیتابیس برقرار نشد.</p>
	  <div class="p-alert err" style="margin-bottom:1rem;word-break:break-word" dir="auto">` +
		html.EscapeString(msg) + `</div>` + hint + `
	  <p style="margin-top:1.5rem"><a class="p-btn" href="/app">بازگشت به پنل مشتری</a></p>
	</div></body></html>`))
}

func formatToman(v int64) string {
	if v == 0 {
		return "۰ تومان"
	}
	s := strconv.FormatInt(v, 10)
	var out []byte
	for i, c := range []byte(s) {
		if i > 0 && (len(s)-i)%3 == 0 {
			out = append(out, ',')
		}
		out = append(out, c)
	}
	return string(out) + " تومان"
}

// ---------------------------------------------------------------------
//  داشبورد سیستم
// ---------------------------------------------------------------------

type sysData struct {
	Build   web.Build
	Env     string
	Addr    string
	Assets  string
	DB      sysDB
	Counts  sysCounts
	Runtime sysRuntime
	Plans   []planSlice
}

type planSlice struct {
	Code  string
	Title string
	Count int
	Share int // درصد
}

type sysDB struct {
	OK          bool
	SizeMB      int64
	Open        int
	InUse       int
	Idle        int
	MaxOpen     int
	WaitN       int64
	Migrations  int
	LastMigrate string
}

type sysCounts struct {
	Tenants   int
	Users     int
	Exams     int
	Questions int
	Attempts  int
	Files     int
	StorageMB int64
}

type sysRuntime struct {
	Goroutines int
	AllocMB    int64
	SysMB      int64
	NumCPU     int
}

// System نمایی کلی از سلامت و نسخه سامانه.
func (a *App) System(w http.ResponseWriter, r *http.Request) {
	d := sysData{
		Build:   web.BuildInfo(),
		Env:     a.Env,
		Addr:    a.Addr,
		Assets:  web.VersionLabel(),
		Runtime: sysRuntime{Goroutines: runtime.NumGoroutine(), NumCPU: runtime.NumCPU()},
	}
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	d.Runtime.AllocMB = int64(ms.Alloc) / (1024 * 1024)
	d.Runtime.SysMB = int64(ms.Sys) / (1024 * 1024)

	st := a.DB.Stats()
	d.DB.Open, d.DB.InUse, d.DB.Idle = st.Open, st.InUse, st.Idle
	d.DB.MaxOpen, d.DB.WaitN = st.MaxOpen, st.WaitN

	err := a.DB.InAdminTx(r.Context(), func(ctx context.Context, tx *sql.Tx) error {
		if e := tx.QueryRowContext(ctx,
			`SELECT pg_database_size(current_database())/(1024*1024)`).Scan(&d.DB.SizeMB); e != nil {
			return e
		}
		d.DB.OK = true
		_ = tx.QueryRowContext(ctx,
			`SELECT count(*), COALESCE(max(version),'-') FROM schema_migrations`).
			Scan(&d.DB.Migrations, &d.DB.LastMigrate)
		_ = tx.QueryRowContext(ctx, `SELECT count(*) FROM tenants WHERE deleted_at IS NULL`).Scan(&d.Counts.Tenants)
		_ = tx.QueryRowContext(ctx, `SELECT count(*) FROM users WHERE deleted_at IS NULL`).Scan(&d.Counts.Users)
		_ = tx.QueryRowContext(ctx, `SELECT count(*) FROM exams WHERE deleted_at IS NULL`).Scan(&d.Counts.Exams)
		_ = tx.QueryRowContext(ctx, `SELECT count(*) FROM questions`).Scan(&d.Counts.Questions)
		_ = tx.QueryRowContext(ctx, `SELECT count(*) FROM attempts WHERE deleted_at IS NULL`).Scan(&d.Counts.Attempts)
		_ = tx.QueryRowContext(ctx, `SELECT count(*), COALESCE(SUM(size_bytes),0)/1048576 FROM files`).
			Scan(&d.Counts.Files, &d.Counts.StorageMB)

		// شمارش بر اساس پلن «مؤثر»: تریالی که دوره‌اش تمام شده رایگان حساب می‌شود.
		rows, e := tx.QueryContext(ctx, `
			WITH eff AS (
				SELECT t.id AS tenant_id,
				       COALESCE(CASE WHEN v.state = 'free' THEN 'free' ELSE v.plan_code END, 'free') AS code
				  FROM tenants t
				  LEFT JOIN v_tenant_effective_plan v ON v.tenant_id = t.id
				 WHERE t.deleted_at IS NULL
			)
			SELECT p.code, p.title, count(eff.tenant_id)
			  FROM plans p LEFT JOIN eff ON eff.code = p.code
			 GROUP BY p.code, p.title, p.price_toman
			 ORDER BY p.price_toman`)
		if e != nil {
			return nil
		}
		defer rows.Close()
		total := 0
		for rows.Next() {
			var p planSlice
			if e := rows.Scan(&p.Code, &p.Title, &p.Count); e != nil {
				return nil
			}
			d.Plans = append(d.Plans, p)
			total += p.Count
		}
		for i := range d.Plans {
			if total > 0 {
				d.Plans[i].Share = d.Plans[i].Count * 100 / total
			}
		}
		return nil
	})
	if err != nil {
		a.Log.Error("داشبورد سیستم ناموفق", "err", err)
		a.fail(w, err)
		return
	}
	a.render(w, r, "admin_system", "سیستم — پنل مدیر", "نسخه، وضعیت دیتابیس و منابع سرور.", d)
}
