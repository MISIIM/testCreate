// Package admin پنل مدیر کل است. تنها بسته‌ای که با نقش BYPASSRLS اجرا می‌شود.
package admin

import (
	"context"
	"database/sql"
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"net/url"
	"runtime"
	"strconv"
	"strings"

	"github.com/misiim/omegaform/internal/auth"
	"github.com/misiim/omegaform/internal/db"
	"github.com/misiim/omegaform/web"
)

// App وابستگی‌های پنل مدیر.
type App struct {
	DB        *db.DB
	Log       *slog.Logger
	R         *web.Renderer
	Env       string
	Addr      string
	UploadDir string

	// SaveSetting متن تنظیمات سامانه را در key_value_settings می‌نویسد.
	// از main تزریق می‌شود تا بسته admin به بسته auth (و DB) گره نخورد.
	SaveSetting func(ctx context.Context, key, value string) error
	// EnvSupportFn مقدار متغیر محیطی SUPPORT_CONTACT را برمی‌گرداند تا فرم
	// بداند مقدار نمایش‌داده‌شده از env آمده یا از دیتابیس. تست‌پذیر است.
	EnvSupportFn                 func() string
	SMSRecoveryProviderAvailable bool
	EmailProviderAvailable       bool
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
		a.Log.Error("Failed to render admin panel", "page", page, "err", err)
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
		a.Log.Error("Failed to read admin statistics", "err", err)
		a.fail(w, r, err)
		return
	}
	a.render(w, r, "admin_home", "پنل مدیر — OmegaForm", "آمار کل سامانه.", d)
}

// Tenants فهرست مشتریان با جست‌وجو و صفحه‌بندی.
// پیش از این فقط ۲۰۰ مشتری آخر دیده می‌شد و جست‌وجو روی نام/مالک/شماره نبود.
func (a *App) Tenants(w http.ResponseWriter, r *http.Request) {
	type tenantsView struct {
		Rows    []TenantRow
		OK      string
		Q       string
		Page    int
		Pages   int
		Total   int
		PrevURL string
		NextURL string
	}
	v := tenantsView{OK: r.URL.Query().Get("ok"), Q: strings.TrimSpace(r.URL.Query().Get("q")), Page: 1}
	if len([]rune(v.Q)) > 80 {
		v.Q = string([]rune(v.Q)[:80])
	}
	if n, e := strconv.Atoi(r.URL.Query().Get("page")); e == nil && n > 0 {
		v.Page = n
	}
	const perPage = 30
	err := a.DB.InAdminTx(r.Context(), func(ctx context.Context, tx *sql.Tx) error {
		v.Total, v.Rows = queryTenantsPaged(ctx, tx, v.Q, v.Page, perPage)
		return nil
	})
	if err != nil {
		a.Log.Error("Failed to list customers", "err", err)
		a.fail(w, r, err)
		return
	}
	v.Pages = (v.Total + perPage - 1) / perPage
	if v.Pages < 1 {
		v.Pages = 1
	}
	if v.Page > v.Pages {
		v.Page = v.Pages
	}
	link := func(p int) string {
		vs := url.Values{}
		if v.Q != "" {
			vs.Set("q", v.Q)
		}
		if p > 1 {
			vs.Set("page", strconv.Itoa(p))
		}
		if len(vs) == 0 {
			return "/admin/tenants"
		}
		return "/admin/tenants?" + vs.Encode()
	}
	if v.Page > 1 {
		v.PrevURL = link(v.Page - 1)
	}
	if v.Page < v.Pages {
		v.NextURL = link(v.Page + 1)
	}
	a.render(w, r, "admin_tenants", "مشتریان — پنل مدیر", "مدیریت پلن و وضعیت مشتریان.", v)
}

// queryTenantsPaged نسخه جست‌وجو+صفحه‌بندی‌شده فهرست مشتریان.
func queryTenantsPaged(ctx context.Context, tx *sql.Tx, q string, page, perPage int) (int, []TenantRow) {
	where := `t.deleted_at IS NULL`
	args := []any{}
	if q != "" {
		where += ` AND (t.name ILIKE $1 OR t.slug ILIKE $1 OR u.full_name ILIKE $1 OR u.mobile ILIKE $1)`
		args = append(args, "%"+q+"%")
	}
	base := `
		  FROM tenants t
		  LEFT JOIN users u ON u.id = t.owner_user_id
		  LEFT JOIN plans p ON p.id = t.plan_id
		  LEFT JOIN v_tenant_effective_plan v ON v.tenant_id = t.id
		 WHERE ` + where
	var total int
	if err := tx.QueryRowContext(ctx, `SELECT count(*)`+base, args...).Scan(&total); err != nil {
		return 0, nil
	}
	args = append(args, perPage, (page-1)*perPage)
	rows, err := tx.QueryContext(ctx, `
		SELECT t.id, t.name, t.slug, COALESCE(u.full_name,'—'), COALESCE(u.mobile,'—'),
		       COALESCE(p.code,'—'), COALESCE(v.state,'—'), t.status,
		       (SELECT count(*) FROM exams e WHERE e.tenant_id=t.id AND e.deleted_at IS NULL),
		       (SELECT count(*) FROM attempts a WHERE a.tenant_id=t.id AND a.deleted_at IS NULL),
		       (SELECT count(*) FROM tenant_members m WHERE m.tenant_id=t.id),
		       COALESCE(p.max_members, 1) + COALESCE(t.extra_seats, 0),
		       COALESCE(t.extra_seats, 0),
		       to_char(t.created_at, 'YYYY-MM-DD')`+base+`
		 ORDER BY t.created_at DESC
		 LIMIT $`+strconv.Itoa(len(args)-1)+` OFFSET $`+strconv.Itoa(len(args)), args...)
	if err != nil {
		return total, nil
	}
	defer rows.Close()
	var out []TenantRow
	for rows.Next() {
		var t TenantRow
		if err := rows.Scan(&t.ID, &t.Name, &t.Slug, &t.Owner, &t.Mobile, &t.PlanCode,
			&t.State, &t.Status, &t.Exams, &t.Attempts, &t.Members, &t.Seats, &t.Extra,
			&t.CreatedAt); err != nil {
			return total, out
		}
		out = append(out, t)
	}
	return total, out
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
		a.Log.Error("Failed to change plan", "err", err)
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
		a.Log.Error("Failed to change seats", "err", err)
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
		a.Log.Error("Failed to change status", "err", err)
		http.Error(w, "تغییر وضعیت ناموفق", 500)
		return
	}
	http.Redirect(w, r, "/admin/tenants?ok=status", http.StatusSeeOther)
}

// errorHint برای خطاهای رایج دیتابیس، دستور رفع را برمی‌گرداند.
// خروجی فقط از رشته‌های ثابت داخلی ساخته می‌شود (به HTML خام می‌رود).
func errorHint(msg string) string {
	switch {
	case strings.Contains(msg, "permission denied to set role"):
		return `نقش مدیر به کاربر دیتابیس داده نشده است. روی سرور این را اجرا کن:
<pre>sudo -u postgres psql -d omegaform -c "GRANT exam_admin TO omegaform;"</pre>
یا فقط نصب‌کننده را دوباره اجرا کن: <code>sudo bash install.sh</code>`
	case strings.Contains(msg, "permission denied for table"):
		// مجوز جدول به نقش exam_admin داده نشده (مثلاً جدول تازه اضافه شده و
		// GRANT «ALL TABLES» بعد از آن اجرا نشده است).
		return `مجوز خواندن این جدول به نقش مدیر داده نشده است. روی سرور این را اجرا کن:
<pre>sudo -u postgres psql -d omegaform -c "GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO exam_admin;"</pre>
یا فقط نصب‌کننده را دوباره اجرا کن: <code>sudo bash install.sh</code>`
	case strings.Contains(msg, "does not exist"):
		return `نقش‌های دیتابیس ساخته نشده‌اند. نصب‌کننده را دوباره اجرا کن: <code>sudo bash install.sh</code>`
	case strings.Contains(msg, "نقش مدیر تنظیم نشده"):
		return `متغیر <code>DB_ADMIN_ROLE</code> در <code>/etc/omegaform/env</code> تنظیم نشده است.`
	}
	return ""
}

// fail صفحه خطای تم‌دار پنل مدیر را می‌نویسد.
//
// پیام خام دیتابیس را پنهان نمی‌کند، چون بدون آن عیب‌یابی روی سرور تقریباً
// ناممکن است و این صفحه فقط برای مدیر کل نمایش داده می‌شود.
// پیش‌تر HTML دست‌ساز با استایل inline بود؛ حالا همان قالب error_admin.html
// استفاده می‌شود تا تم تاریک، باندل CSS و escape خودکار html/template اعمال شود.
func (a *App) fail(w http.ResponseWriter, r *http.Request, err error) {
	msg := err.Error()
	hint := errorHint(msg)

	if r == nil {
		r = &http.Request{URL: &url.URL{Path: "/admin"}}
	}
	d := web.ErrorData{
		Code:    http.StatusInternalServerError,
		Title:   "دسترسی پنل مدیر به دیتابیس برقرار نشد",
		Message: msg,
		Hint:    template.HTML(hint), // رشته ثابت داخلی است، نه ورودی کاربر
	}
	var b strings.Builder
	if e := a.R.RenderLayout(&b, "admin", "error_admin", web.Page{
		Theme: web.ThemeFor(r),
		Title: "خطا در پنل مدیر — OmegaForm",
		Desc:  d.Title,
		Path:  r.URL.Path,
		User:  auth.From(r.Context()),
		CSRF:  auth.CSRFFor(r),
		Data:  d,
	}); e != nil || b.Len() == 0 {
		if e != nil {
			a.Log.Error("Failed to render admin error page", "err", e)
		}
		http.Error(w, msg, http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusInternalServerError)
	_, _ = w.Write([]byte(b.String()))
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

type settingsData struct {
	Support                      string
	SupportNote                  string
	SupportSaved                 bool
	SupportFromEnv               bool
	SiteName                     string
	SiteDescription              string
	SiteColor                    string
	BrandMedia                   []MediaItem
	BrandSaved                   bool
	SMSRecoveryEnabled           bool
	SMSRecoveryProviderAvailable bool
	SMSRecoverySaved             bool
	EmailProviderAvailable       bool
	SignupOpen                   bool
	Maintenance                  bool
	DefaultPlan                  string
	AccessSaved                  bool
	PlansSaved                   bool
	PlanCatalog                  []PlanEdit
	Audit                        []AuditRow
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
		a.Log.Error("Failed to load system dashboard", "err", err)
		a.fail(w, r, err)
		return
	}
	a.render(w, r, "admin_system", "سلامت سامانه — پنل مدیر", "نسخه، منابع، دیتابیس و توزیع پلن‌ها.", d)
}

// Settings هویت سایت، پشتیبانی و وضعیت اتصال سرویس‌های خارجی را نشان می‌دهد.
func (a *App) Settings(w http.ResponseWriter, r *http.Request) {
	d := settingsData{
		SMSRecoveryProviderAvailable: a.SMSRecoveryProviderAvailable,
		EmailProviderAvailable:       a.EmailProviderAvailable,
		SupportSaved:                 r.URL.Query().Get("ok") == "support",
		BrandSaved:                   r.URL.Query().Get("ok") == "branding",
		SMSRecoverySaved:             r.URL.Query().Get("ok") == "sms-recovery",
		AccessSaved:                  r.URL.Query().Get("ok") == "access",
		PlansSaved:                   r.URL.Query().Get("ok") == "plans",
	}
	for _, field := range []string{"logo", "favicon"} {
		if importErr := a.importLegacyBrandFile(r.Context(), field); importErr != nil {
			a.Log.Warn("Failed to migrate legacy branding image to media library", "field", field, "err", importErr)
		}
	}
	var err error
	d.BrandMedia, err = a.loadBrandMedia(r.Context())
	if err != nil {
		a.Log.Error("Failed to read branding media", "err", err)
		a.fail(w, r, err)
		return
	}
	smsSetting, _ := a.DB.Setting(r.Context(), "sms_recovery_enabled")
	d.SMSRecoveryEnabled = smsSetting == "true"
	d.SiteName, _ = a.DB.Setting(r.Context(), "site_name")
	if d.SiteName == "" {
		d.SiteName = "OmegaForm"
	}
	d.SiteDescription, _ = a.DB.Setting(r.Context(), "site_description")
	d.SiteColor, _ = a.DB.Setting(r.Context(), "site_color")
	if d.SiteColor == "" {
		d.SiteColor = "#2563eb"
	}
	if v, e := a.DB.Setting(r.Context(), "support_contact"); e == nil && v != "" {
		d.Support = v
	} else if envSupport := a.EnvSupport(); envSupport != "" {
		d.Support = envSupport
		d.SupportFromEnv = true
		d.SupportNote = "این مقدار فعلاً از متغیر محیطی SUPPORT_CONTACT می‌آید و در دیتابیس ذخیره نشده است؛ با زدن «ذخیره» دائمی می‌شود."
	} else if e == nil {
		d.SupportNote = "هنوز راه تماسی تنظیم نشده؛ کاربری که رمزش را فراموش کند راه تماسی نمی‌بیند."
	}
	if err := a.fillOperatorSettings(r.Context(), &d); err != nil {
		a.Log.Error("Failed to load operator settings", "err", err)
		a.fail(w, r, err)
		return
	}
	a.render(w, r, "admin_settings", "تنظیمات سایت — پنل مدیر", "هویت سایت، ثبت‌نام، پلن‌ها و وضعیت اتصال.", d)
}

// EnvSupport اگر تابع تزریق نشده باشد رشته خالی می‌دهد (بدون panic).
func (a *App) EnvSupport() string {
	if a.EnvSupportFn == nil {
		return ""
	}
	return a.EnvSupportFn()
}

// SaveSupport تماس پشتیبانی را ذخیره می‌کند تا در صفحه ورود («رمز را فراموش کردم»)
// نمایش داده شود. پیش از این تنها راه تغییر، ویرایش دستی متغیر محیطی بود.
func (a *App) SaveSupport(w http.ResponseWriter, r *http.Request) {
	if a.SaveSetting == nil {
		http.Error(w, "ذخیره تنظیمات در دسترس نیست", http.StatusServiceUnavailable)
		return
	}
	contact := strings.TrimSpace(r.FormValue("support_contact"))
	if len([]rune(contact)) > 120 {
		contact = string([]rune(contact)[:120])
	}
	if err := a.SaveSetting(r.Context(), "support_contact", contact); err != nil {
		a.Log.Error("Failed to save support contact", "err", err)
		a.fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/admin/settings?ok=support", http.StatusSeeOther)
}

// SaveSMSRecovery stores the administrator's preference. It does not create
// an SMS provider; the auth service remains fail-closed without a real sender.
func (a *App) SaveSMSRecovery(w http.ResponseWriter, r *http.Request) {
	value := "false"
	if r.FormValue("sms_recovery_enabled") == "true" {
		value = "true"
	}
	tx, err := a.DB.SQL().BeginTx(r.Context(), nil)
	if err == nil {
		defer tx.Rollback()
		var uid any
		if u := auth.From(r.Context()); u != nil {
			uid = u.ID
		}
		_, err = tx.ExecContext(r.Context(), `INSERT INTO key_value_settings(key,value,updated_by,updated_at) VALUES('sms_recovery_enabled',$1,$2,now()) ON CONFLICT(key) DO UPDATE SET value=EXCLUDED.value,updated_by=EXCLUDED.updated_by,updated_at=now()`, value, uid)
		if err == nil && value == "false" {
			_, err = tx.ExecContext(r.Context(), `DELETE FROM sms_recovery_challenges`)
		}
		if err == nil {
			err = tx.Commit()
		}
	}
	if err != nil {
		a.Log.Error("Failed to save SMS recovery setting", "err", err)
		a.fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/admin/settings?ok=sms-recovery", http.StatusSeeOther)
}
