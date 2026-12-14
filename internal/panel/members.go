package panel

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/misiim/omegaform/internal/auth"
	"github.com/misiim/omegaform/internal/db"
)

var mobileRE = regexp.MustCompile(`^09[0-9]{9}$`)

// memberRow یک عضو فضای کاری.
type memberRow struct {
	UserID   int64
	Name     string
	Mobile   string
	Role     string
	RoleText string
	Joined   string
	IsMe     bool
	IsOwner  bool
}

// inviteRow یک دعوت باز.
type inviteRow struct {
	ID       int64
	Mobile   string
	Role     string
	RoleText string
	Created  string
	Expires  string
	Link     string
}

type membersData struct {
	Members   []memberRow
	Invites   []inviteRow
	Max       int
	Used      int
	RoleText  string
	CanManage bool
	OK        string
	Err       string
	IsOwner   bool
	MyID      int64
	// Errors خطاهای متصل به فیلدهای دو فرم «دعوت» و «افزودن مستقیم» است.
	// پیش از این فرم با خطا خالی می‌شد و کاربر نمی‌دانست کدام فیلد اشتباه بوده.
	Errors Errors
	// AddPhone/InvPhone مقدار واردشده را برای بازنمایش نگه می‌دارند.
	InvPhone string
	InvRole  string
	AddName  string
	AddPhone string
	AddRole  string
}

func roleText(role string) string {
	switch role {
	case "owner":
		return "مالک"
	case "admin":
		return "مدیر"
	case "operator":
		return "مجری"
	case "viewer":
		return "بیننده"
	}
	return role
}

// Members صفحه مدیریت اعضای فضای کاری.
func (a *App) Members(w http.ResponseWriter, r *http.Request) {
	u := a.need(w, r)
	if u == nil {
		return
	}
	d := membersData{
		Max:       u.MaxMembers,
		Used:      u.UsedMembers,
		RoleText:  roleText(u.WorkspaceRole),
		CanManage: u.CanManageWorkspace(),
		IsOwner:   u.WorkspaceRole == "owner",
		MyID:      u.ID,
		OK:        r.URL.Query().Get("ok"),
		Err:       r.URL.Query().Get("err"),
	}
	err := a.DB.InScope(r.Context(), db.Scope{TenantID: u.TenantID, UserID: u.ID}, func(ctx context.Context, tx *sql.Tx) error {
		rows, e := tx.QueryContext(ctx, `
			SELECT m.user_id, u.full_name, u.mobile, m.role,
			       to_char(m.created_at, 'YYYY-MM-DD')
			  FROM tenant_members m
			  JOIN users u ON u.id = m.user_id
			 WHERE m.tenant_id = $1
			 ORDER BY CASE m.role WHEN 'owner' THEN 0 WHEN 'admin' THEN 1
			                      WHEN 'operator' THEN 2 ELSE 3 END, m.created_at`,
			u.TenantID)
		if e != nil {
			return e
		}
		defer rows.Close()
		for rows.Next() {
			var m memberRow
			if e := rows.Scan(&m.UserID, &m.Name, &m.Mobile, &m.Role, &m.Joined); e != nil {
				return e
			}
			m.RoleText = roleText(m.Role)
			m.IsMe = m.UserID == u.ID
			m.IsOwner = m.Role == "owner"
			d.Members = append(d.Members, m)
		}

		irows, e := tx.QueryContext(ctx, `
			SELECT id, mobile, role,
			       to_char(created_at, 'YYYY-MM-DD'),
			       to_char(expires_at, 'YYYY-MM-DD'), token
			  FROM tenant_invites
			 WHERE tenant_id = $1 AND accepted_at IS NULL AND expires_at > now()
			 ORDER BY id DESC`, u.TenantID)
		if e != nil {
			return nil
		}
		defer irows.Close()
		for irows.Next() {
			var inv inviteRow
			var token string
			if e := irows.Scan(&inv.ID, &inv.Mobile, &inv.Role, &inv.Created, &inv.Expires, &token); e == nil {
				inv.RoleText = roleText(inv.Role)
				inv.Link = strings.TrimRight(a.BaseURL, "/") + "/join/" + token
				d.Invites = append(d.Invites, inv)
			}
		}
		return nil
	})
	if err != nil {
		a.Log.Error("Failed to list members", "err", err)
		a.fail(w, r, 500, "خواندن فهرست اعضا ناموفق بود.")
		return
	}

	// خطاهای فرم از کوئری‌استرینگ؛ مقدار واردشده هم بازیابی می‌شود تا
	// کاربر مجبور نشود همه فیلدها را دوباره پر کند.
	// کد خطا دقیقاً همان فیلدی را علامت می‌زند که رد شده؛ پیام کلی «ورودی
	// نامعتبر» هیچ‌وقت به کاربر نمی‌گفت کدام فیلد مشکل دارد.
	switch d.Err {
	case "mobile":
		d.Errors.Add("inv_mobile", "شماره موبایل معتبر نیست (۰۹ و ۹ رقم بعد از آن).")
	case "add_name":
		d.Errors.Add("add_name", "نام و نام خانوادگی را کامل بنویس.")
	case "add_mobile":
		d.Errors.Add("add_mobile", "شماره موبایل معتبر نیست (۰۹ و ۹ رقم بعد از آن).")
	case "add_pass":
		d.Errors.Add("add_pass", "رمز موقت باید حداقل ۸ نویسه باشد.")
	case "role":
		d.Errors.Add("role", "این نقش مجاز نیست.")
	case "seats":
		d.Errors.Add("form", "سقف اعضای پلن پر شده است؛ برای عضو جدید پلن را ارتقا بده.")
	case "invite":
		d.Errors.Add("form", "ساخت لینک دعوت ناموفق بود؛ دوباره تلاش کن.")
	}
	d.InvPhone = r.URL.Query().Get("m")
	if d.InvPhone == "" {
		d.InvPhone = r.URL.Query().Get("phone")
	}
	d.AddName = r.URL.Query().Get("name")
	d.AddPhone = r.URL.Query().Get("phone")
	if ro := r.URL.Query().Get("role"); ro != "" {
		d.InvRole = ro
		d.AddRole = ro
	}
	a.render(w, r, "panel", "members", "اعضای فضای کاری — OmegaForm",
		"مدیریت دسترسی افراد و دعوت اعضای جدید.", d)
}

// seatsLeft تعداد صندلی آزاد را برمی‌گرداند (فقط اعضای فعال شمرده می‌شوند).
func (a *App) seatsLeft(ctx context.Context, u *auth.User) int {
	left := u.MaxMembers - u.UsedMembers
	if left < 0 {
		return 0
	}
	return left
}

// InviteMember ساخت لینک دعوت با شماره موبایل.
func (a *App) InviteMember(w http.ResponseWriter, r *http.Request) {
	u := a.need(w, r)
	if u == nil {
		return
	}
	if !u.CanManageWorkspace() {
		http.Redirect(w, r, "/app/members?err=role", http.StatusSeeOther)
		return
	}
	mobile := auth.NormalizeMobile(r.FormValue("mobile"))
	role := r.FormValue("role")
	if !mobileRE.MatchString(mobile) {
		http.Redirect(w, r, "/app/members?err=mobile&m="+url.QueryEscape(mobile), http.StatusSeeOther)
		return
	}
	if role != "admin" && role != "operator" && role != "viewer" {
		http.Redirect(w, r, "/app/members?err=role", http.StatusSeeOther)
		return
	}
	if a.seatsLeft(r.Context(), u) <= 0 {
		http.Redirect(w, r, "/app/members?err=seats", http.StatusSeeOther)
		return
	}

	token := randomToken()
	err := a.DB.InScope(r.Context(), db.Scope{TenantID: u.TenantID, UserID: u.ID}, func(ctx context.Context, tx *sql.Tx) error {
		_, e := tx.ExecContext(ctx, `
			INSERT INTO tenant_invites (tenant_id, mobile, role, token, created_by)
			VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT (tenant_id, mobile) WHERE accepted_at IS NULL
			DO UPDATE SET role = EXCLUDED.role, token = EXCLUDED.token,
			              created_at = now(), expires_at = now() + interval '14 days'`,
			u.TenantID, mobile, role, token, u.ID)
		return e
	})
	if err != nil {
		a.Log.Error("Failed to create invitation", "err", err)
		http.Redirect(w, r, "/app/members?err=invite", http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, "/app/members?ok=invited", http.StatusSeeOther)
}

// AddMember افزودن مستقیم عضو با رمز موقت (بدون نیاز به لینک).
func (a *App) AddMember(w http.ResponseWriter, r *http.Request) {
	u := a.need(w, r)
	if u == nil {
		return
	}
	if !u.CanManageWorkspace() {
		http.Redirect(w, r, "/app/members?err=role", http.StatusSeeOther)
		return
	}
	name := strings.TrimSpace(r.FormValue("full_name"))
	mobile := auth.NormalizeMobile(r.FormValue("mobile"))
	password := r.FormValue("password")
	role := r.FormValue("role")
	// هر ایراد با کد خودش برمی‌گردد تا همان فیلد در فرم علامت بخورد.
	redirectErr := func(code string) {
		q := url.Values{}
		q.Set("err", code)
		q.Set("name", name)
		q.Set("phone", mobile)
		http.Redirect(w, r, "/app/members?"+q.Encode(), http.StatusSeeOther)
	}
	switch {
	case strings.TrimSpace(name) == "":
		redirectErr("add_name")
		return
	case !mobileRE.MatchString(mobile):
		redirectErr("add_mobile")
		return
	case len(password) < 8:
		redirectErr("add_pass")
		return
	}
	if role != "admin" && role != "operator" && role != "viewer" {
		http.Redirect(w, r, "/app/members?err=role", http.StatusSeeOther)
		return
	}
	if a.seatsLeft(r.Context(), u) <= 0 {
		http.Redirect(w, r, "/app/members?err=seats", http.StatusSeeOther)
		return
	}

	hash, err := auth.HashPassword(password)
	if err != nil {
		a.fail(w, r, 500, "ساخت رمز ناموفق بود.")
		return
	}

	var userID int64
	var existing bool
	err = a.DB.InPlainTx(r.Context(), func(ctx context.Context, tx *sql.Tx) error {
		e := tx.QueryRowContext(ctx, `SELECT id FROM users WHERE mobile = $1 AND deleted_at IS NULL`, mobile).Scan(&userID)
		if errors.Is(e, sql.ErrNoRows) {
			return tx.QueryRowContext(ctx, `
				INSERT INTO users (full_name, mobile, password_hash, mobile_verified_at)
				VALUES ($1, $2, $3, now()) RETURNING id`, name, mobile, hash).Scan(&userID)
		}
		// حساب از قبل هست: رمزی که مدیر نوشته اعمال نمی‌شود؛ کاربر با رمز
		// خودش وارد می‌شود. این را صریح به مدیر می‌گوییم.
		existing = e == nil
		return e
	})
	if err != nil {
		a.Log.Error("Failed to create member user", "err", err)
		http.Redirect(w, r, "/app/members?err=invite", http.StatusSeeOther)
		return
	}

	err = a.DB.InScope(r.Context(), db.Scope{TenantID: u.TenantID, UserID: u.ID}, func(ctx context.Context, tx *sql.Tx) error {
		_, e := tx.ExecContext(ctx, `
			INSERT INTO tenant_members (tenant_id, user_id, role) VALUES ($1, $2, $3)
			ON CONFLICT (tenant_id, user_id) DO UPDATE SET role = EXCLUDED.role`,
			u.TenantID, userID, role)
		return e
	})
	if err != nil {
		a.Log.Error("Failed to add member", "err", err)
		http.Redirect(w, r, "/app/members?err=invite", http.StatusSeeOther)
		return
	}
	if existing {
		http.Redirect(w, r, "/app/members?ok=linked", http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, "/app/members?ok=added", http.StatusSeeOther)
}

// SetMemberRole تغییر نقش یک عضو.
func (a *App) SetMemberRole(w http.ResponseWriter, r *http.Request) {
	u := a.need(w, r)
	if u == nil {
		return
	}
	if !u.CanManageWorkspace() {
		http.Redirect(w, r, "/app/members?err=role", http.StatusSeeOther)
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	role := r.FormValue("role")
	if role != "admin" && role != "operator" && role != "viewer" {
		http.Redirect(w, r, "/app/members?err=role", http.StatusSeeOther)
		return
	}
	if id == u.ID {
		http.Redirect(w, r, "/app/members?err=self", http.StatusSeeOther)
		return
	}
	err := a.DB.InScope(r.Context(), db.Scope{TenantID: u.TenantID, UserID: u.ID}, func(ctx context.Context, tx *sql.Tx) error {
		res, e := tx.ExecContext(ctx, `
			UPDATE tenant_members SET role = $3
			 WHERE tenant_id = $1 AND user_id = $2 AND role <> 'owner'`,
			u.TenantID, id, role)
		if e != nil {
			return e
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return errors.New("عضو یافت نشد یا مالک است")
		}
		return nil
	})
	if err != nil {
		http.Redirect(w, r, "/app/members?err=owner", http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, "/app/members?ok=role", http.StatusSeeOther)
}

// RemoveMember حذف عضو از فضای کاری.
func (a *App) RemoveMember(w http.ResponseWriter, r *http.Request) {
	u := a.need(w, r)
	if u == nil {
		return
	}
	if !u.CanManageWorkspace() {
		http.Redirect(w, r, "/app/members?err=role", http.StatusSeeOther)
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if id == u.ID {
		http.Redirect(w, r, "/app/members?err=self", http.StatusSeeOther)
		return
	}
	err := a.DB.InScope(r.Context(), db.Scope{TenantID: u.TenantID, UserID: u.ID}, func(ctx context.Context, tx *sql.Tx) error {
		res, e := tx.ExecContext(ctx, `
			DELETE FROM tenant_members
			 WHERE tenant_id = $1 AND user_id = $2 AND role <> 'owner'`,
			u.TenantID, id)
		if e != nil {
			return e
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return errors.New("عضو یافت نشد یا مالک است")
		}
		return nil
	})
	if err != nil {
		http.Redirect(w, r, "/app/members?err=owner", http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, "/app/members?ok=removed", http.StatusSeeOther)
}

// RevokeInvite لغو دعوت باز.
func (a *App) RevokeInvite(w http.ResponseWriter, r *http.Request) {
	u := a.need(w, r)
	if u == nil {
		return
	}
	if !u.CanManageWorkspace() {
		http.Redirect(w, r, "/app/members?err=role", http.StatusSeeOther)
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	_ = a.DB.InScope(r.Context(), db.Scope{TenantID: u.TenantID, UserID: u.ID}, func(ctx context.Context, tx *sql.Tx) error {
		_, e := tx.ExecContext(ctx,
			`DELETE FROM tenant_invites WHERE tenant_id = $1 AND id = $2`, u.TenantID, id)
		return e
	})
	http.Redirect(w, r, "/app/members?ok=revoked", http.StatusSeeOther)
}

// SwitchWorkspace تغییر فضای کاری فعال.
func (a *App) SwitchWorkspace(w http.ResponseWriter, r *http.Request) {
	u := a.need(w, r)
	if u == nil {
		return
	}
	tid, _ := strconv.ParseInt(r.FormValue("tenant"), 10, 64)
	ok := false
	for _, m := range a.Auth.MembershipsOf(r.Context(), u.ID) {
		if m.TenantID == tid {
			ok = true
			break
		}
	}
	if !ok || tid == 0 {
		http.Redirect(w, r, "/app", http.StatusSeeOther)
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     auth.WorkspaceCookie,
		Value:    strconv.FormatInt(tid, 10),
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   30 * 24 * 3600,
		Secure:   strings.HasPrefix(a.BaseURL, "https://"),
	})
	http.Redirect(w, r, "/app", http.StatusSeeOther)
}

// Join پذیرش دعوت با لینک (کاربر باید وارد شده باشد).
func (a *App) Join(w http.ResponseWriter, r *http.Request) {
	token := r.PathValue("token")
	if token == "" {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	u := a.Tenant(r)
	if u == nil {
		http.Redirect(w, r, "/login?next="+r.URL.RequestURI(), http.StatusSeeOther)
		return
	}

	var (
		tenantID int64
		mobile   string
		role     string
		full     bool
		wrong    bool
	)
	// پذیرش دعوت باید از سقف مستأجر خودِ دعوت عبور کند (RLS)؛ پس مثل /admin با
	// نقش BYPASSRLS اجرا می‌شود و محدودسازی به‌صورت صریح در کوئری‌ها انجام می‌گیرد.
	err := a.DB.InAdminTx(r.Context(), func(ctx context.Context, tx *sql.Tx) error {
		if e := tx.QueryRowContext(ctx, `
			SELECT tenant_id, mobile, role FROM tenant_invites
			 WHERE token = $1 AND accepted_at IS NULL AND expires_at > now()
			 FOR UPDATE`, token).Scan(&tenantID, &mobile, &role); e != nil {
			return e
		}
		if u.Mobile != mobile {
			wrong = true
			return errWrongInvitee
		}
		var used, max int
		if e := tx.QueryRowContext(ctx, `
			SELECT (SELECT count(*) FROM tenant_members WHERE tenant_id = $1),
			       (SELECT COALESCE(p.max_members, 1) + COALESCE(t.extra_seats, 0)
			          FROM tenants t LEFT JOIN plans p ON p.id = t.plan_id
			         WHERE t.id = $1)`, tenantID).Scan(&used, &max); e != nil {
			return e
		}
		var already bool
		if e := tx.QueryRowContext(ctx,
			`SELECT EXISTS (SELECT 1 FROM tenant_members WHERE tenant_id = $1 AND user_id = $2)`,
			tenantID, u.ID).Scan(&already); e != nil {
			return e
		}
		if !already && max > 0 && used >= max {
			full = true
			return errSeats
		}
		if _, e := tx.ExecContext(ctx, `
			INSERT INTO tenant_members (tenant_id, user_id, role) VALUES ($1, $2, $3)
			ON CONFLICT (tenant_id, user_id) DO UPDATE SET role = EXCLUDED.role`,
			tenantID, u.ID, role); e != nil {
			return e
		}
		_, e := tx.ExecContext(ctx,
			`UPDATE tenant_invites SET accepted_at = now(), accepted_user_id = $2
			  WHERE token = $1 AND accepted_at IS NULL`, token, u.ID)
		return e
	})
	if err == errWrongInvitee || wrong {
		a.render(w, r, "panel", "join", "دعوت برای شماره دیگر — OmegaForm",
			fmt.Sprintf("این دعوت برای شماره %s است؛ با همان شماره وارد شو.", maskMobile(mobile)), nil)
		return
	}
	if err == errSeats || full {
		a.render(w, r, "panel", "join", "ظرفیت پر است — OmegaForm",
			"سقف اعضای این فضای کاری پر شده است. از مدیر بخواه پلن را ارتقا بدهد.", nil)
		return
	}
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			a.render(w, r, "panel", "join", "دعوت نامعتبر — OmegaForm",
				"این لینک منقضی یا استفاده شده است.", nil)
			return
		}
		a.Log.Error("Failed to accept invitation", "err", err)
		a.fail(w, r, 500, "پذیرش دعوت ناموفق بود.")
		return
	}
	// بلافاصله فضای کاری جدید فعال می‌شود.
	http.SetCookie(w, &http.Cookie{
		Name:     auth.WorkspaceCookie,
		Value:    strconv.FormatInt(tenantID, 10),
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   30 * 24 * 3600,
		Secure:   strings.HasPrefix(a.BaseURL, "https://"),
	})
	http.Redirect(w, r, "/app?joined=1", http.StatusSeeOther)
}

var (
	errSeats        = errors.New("panel: ظرفیت اعضا پر است")
	errWrongInvitee = errors.New("panel: دعوت برای شماره دیگر است")
)

func maskMobile(m string) string {
	if len(m) < 7 {
		return m
	}
	return m[:4] + "***" + m[len(m)-2:]
}

func randomToken() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return hex.EncodeToString([]byte(fmt.Sprint("t", randByte())))
	}
	return hex.EncodeToString(b)
}

func randByte() byte {
	b := make([]byte, 1)
	_, _ = rand.Read(b)
	return b[0]
}
