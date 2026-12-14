// Package panel پنل مشتری (میزکار، آزمون‌ها، سوال‌ها، نتایج، صورتحساب) است.
package panel

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strings"

	"github.com/misiim/omegaform/internal/auth"
	"github.com/misiim/omegaform/internal/db"
	"github.com/misiim/omegaform/web"
)

// App وابستگی‌های پنل را نگه می‌دارد.
type App struct {
	MediaDir string
	DB       *db.DB
	Log      *slog.Logger
	R        *web.Renderer
	Auth     *auth.Service
	BaseURL  string
	Secret   []byte
}

// Render نوشتن صفحه با چیدمان پنل.
func (a *App) Render(w http.ResponseWriter, r *http.Request, layout, page, title, desc string, data any) {
	a.render(w, r, layout, page, title, desc, data)
}

func (a *App) render(w http.ResponseWriter, r *http.Request, layout, page, title, desc string, data any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	var b strings.Builder
	var workspaces []auth.Membership
	if u := auth.From(r.Context()); u != nil && a.Auth != nil {
		workspaces = a.Auth.MembershipsOf(r.Context(), u.ID)
	}
	err := a.R.RenderLayout(&b, layout, page, web.Page{
		Theme:      web.ThemeFor(r),
		Workspaces: workspaces,
		Title:      title,
		Desc:       desc,
		Path:       r.URL.Path,
		User:       auth.From(r.Context()),
		CSRF:       auth.CSRFFor(r),
		Data:       data,
	})
	if err != nil {
		a.Log.Error("Failed to render page", "page", page, "err", err)
		http.Error(w, "خطای داخلی سرور", http.StatusInternalServerError)
		return
	}
	_, _ = w.Write([]byte(b.String()))
}

// Tenant از زمینه برمی‌گردد؛ اگر کاربر وارد نشده باشد nil.
func (a *App) Tenant(r *http.Request) *auth.User { return auth.From(r.Context()) }

// Limits سقف‌های مؤثر پلن است. تنها منبع: v_tenant_effective_plan.
type Limits struct {
	PlanCode        string
	State           string
	MaxActiveExams  int
	MaxParticipants int
	MaxStorageMB    int
	MaxSSE          int
	CanExport       bool
	CanAnalytics    bool
	CanLiveMonitor  bool
	CanWhiteLabel   bool
	CanSMS          bool
	TrialDaysLeft   int
}

// CanWrite نشان می‌دهد کاربر اجازه ساخت/تغییر دارد یا نه.
func (l Limits) CanWrite() bool { return l.State != "suspended" && l.State != "read_only" }

// LimitsOf سقف‌های مؤثر مستأجر را می‌خواند.
func (a *App) LimitsOf(ctx context.Context, tenantID int64) (Limits, error) {
	var l Limits
	err := a.DB.InScope(ctx, db.Scope{TenantID: tenantID}, func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `
			SELECT plan_code, state,
			       max_active_exams, max_participants_per_exam, max_storage_mb, max_sse_connections,
			       can_export_results, can_see_analytics, can_use_live_monitor,
			       can_white_label, can_send_sms,
			       COALESCE(trial_days_left, 0)
			  FROM v_tenant_effective_plan WHERE tenant_id = $1`, tenantID).Scan(
			&l.PlanCode, &l.State, &l.MaxActiveExams, &l.MaxParticipants,
			&l.MaxStorageMB, &l.MaxSSE, &l.CanExport, &l.CanAnalytics,
			&l.CanLiveMonitor, &l.CanWhiteLabel, &l.CanSMS, &l.TrialDaysLeft)
	})
	if err != nil {
		return l, err
	}

	// ظرافت تجاری: پس از پایان تریال، state برابر free می‌شود ولی plan_id روی
	// «trial» می‌ماند. اگر سقف‌ها را از trial بخوانیم، مشتری رایگان ۱۰ آزمون
	// هم‌زمان می‌گیرد. پس سقف‌ها را از پلن رایگان می‌خوانیم.
	if l.State == "free" && l.PlanCode == "trial" {
		err = a.DB.InScope(ctx, db.Scope{TenantID: tenantID}, func(ctx context.Context, tx *sql.Tx) error {
			var code string
			e := tx.QueryRowContext(ctx, `
				SELECT code, max_active_exams, max_participants_per_exam, max_storage_mb,
				       max_sse_connections, can_export_results, can_see_analytics,
				       can_use_live_monitor, can_white_label, can_send_sms
				  FROM plans WHERE code = 'free'`).Scan(
				&code, &l.MaxActiveExams, &l.MaxParticipants, &l.MaxStorageMB,
				&l.MaxSSE, &l.CanExport, &l.CanAnalytics, &l.CanLiveMonitor,
				&l.CanWhiteLabel, &l.CanSMS)
			if e != nil {
				return e
			}
			l.PlanCode = code
			return nil
		})
	}
	return l, err
}

// CountActiveExams تعداد آزمون‌های منتشرشده را می‌شمارد.
func (a *App) CountActiveExams(ctx context.Context, tenantID int64) int {
	var n int
	_ = a.DB.InScope(ctx, db.Scope{TenantID: tenantID}, func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx,
			`SELECT count(*) FROM exams
			  WHERE tenant_id = $1 AND status = 'published' AND deleted_at IS NULL`,
			tenantID).Scan(&n)
	})
	return n
}

// ExamRow یک ردیف فهرست آزمون است.
type ExamRow struct {
	ID        int64
	Title     string
	Code      string
	Status    string
	Duration  int
	Questions int
	Attempts  int
	StartsAt  string
	EndsAt    string
	CreatedAt string
}

// StatusLabel برچسب فارسی وضعیت.
func (e ExamRow) StatusLabel() string {
	switch e.Status {
	case "draft":
		return "پیش‌نویس"
	case "published":
		return "منتشرشده"
	case "closed":
		return "بسته‌شده"
	}
	return e.Status
}

// Badge کلاس رنگ وضعیت.
func (e ExamRow) Badge() string {
	switch e.Status {
	case "draft":
		return "b-gray"
	case "published":
		return "b-green"
	case "closed":
		return "b-amber"
	}
	return "b-gray"
}

// PublicURL لینک شرکت در آزمون.
func (a *App) PublicURL(code string) string {
	base := strings.TrimRight(a.BaseURL, "/")
	return base + "/e/" + code
}

// Flash برای پیام‌های کوتاه پس از تغییر استفاده می‌شود (کوئری‌استرینگ ساده).
func Flash(r *http.Request) string {
	switch r.URL.Query().Get("ok") {
	case "created":
		return "با موفقیت ساخته شد."
	case "updated":
		return "تغییرات ذخیره شد."
	case "published":
		return "آزمون منتشر شد؛ لینک شرکت را برای شرکت‌کنندگان بفرست."
	case "closed":
		return "آزمون بسته شد."
	case "reopened":
		return "آزمون دوباره منتشر شد و امکان شرکت فراهم است."
	case "deleted":
		return "آزمون حذف شد."
	case "graded":
		return "نمرات ثبت شد."
	}
	return ""
}

// ErrNoTenant وقتی رخ می‌دهد که کاربر وارد شده ولی فضای کار ندارد.
var ErrNoTenant = errors.New("panel: فضای کار یافت نشد")

// need redirects to /login if the user is not signed in.
func (a *App) need(w http.ResponseWriter, r *http.Request) *auth.User {
	u := a.Tenant(r)
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return nil
	}
	return u
}

// requireRole اگر نقش کاربر برای این کار کافی نباشد ۴۰۳ می‌دهد و false برمی‌گرداند.
func (a *App) requireRole(w http.ResponseWriter, r *http.Request, what string, ok bool) bool {
	if ok {
		return true
	}
	a.fail(w, r, http.StatusForbidden,
		"برای «"+what+"» نقش بالاتری لازم است؛ با مالک یا مدیر فضای کاری تماس بگیر.")
	return false
}

// fail صفحه خطای تم‌دار با کد وضعیت می‌نویسد.
//
// قبلاً اینجا HTML دست‌ساز با استایل inline نوشته می‌شد: بدون تم تاریک،
// بدون CSS باندل و — مهم‌تر — متن پیام بدون escape داخل رشته چسبانده می‌شد.
// حالا از همان قالب مشترک error.html استفاده می‌شود (html/template خودکار escape می‌کند).
func (a *App) fail(w http.ResponseWriter, r *http.Request, code int, msg string) {
	if r == nil {
		r = &http.Request{URL: &url.URL{Path: "/app"}}
	}
	w.Header().Set("Cache-Control", "no-store")
	d := web.ErrorData{Code: code, Title: web.ErrorTitle(code), Message: msg}
	var b strings.Builder
	if err := a.R.RenderLayout(&b, "layout", "error", web.Page{
		Theme: web.ThemeFor(r),
		Title: web.ErrorTitle(code) + " — OmegaForm",
		Desc:  web.ErrorTitle(code),
		Path:  r.URL.Path,
		User:  auth.From(r.Context()),
		CSRF:  auth.CSRFFor(r),
		Data:  d,
	}); err != nil || b.Len() == 0 {
		// اگر خود قالب خطا هم نشکست، حداقل پاسخ درست HTTP را بده.
		if err != nil {
			a.Log.Error("Failed to render error page", "err", err, "code", code)
		}
		http.Error(w, msg, code)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(code)
	_, _ = w.Write([]byte(b.String()))
}
