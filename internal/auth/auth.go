// Package auth هویت، نشست و محافظت CSRF را انجام می‌دهد.
//
// مدل هویت: شماره موبایل (ورود با کد یک‌بارمصرف).
// نشست: توکن تصادفی در کوکی HttpOnly؛ ردیف آن در جدول sessions است تا
//
//	با ری‌استارت سرور یا چند نمونه هم‌زمان از دست نرود.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/misiim/omegaform/internal/db"
)

// User نمای کاربر واردشده در هر درخواست است.
type User struct {
	ID         int64
	AuthEpoch  int64
	Role       string // customer | super_admin
	FullName   string
	Mobile     string
	TenantID   int64
	TenantName string
	TenantSlug string
	PlanCode   string
	PlanState  string

	// WorkspaceRole نقش کاربر در فضای کاری فعال است: owner | admin | operator | viewer
	WorkspaceRole string
	TenantKind    string // personal | organization
	MaxMembers    int
	UsedMembers   int
}

// IsSuper نشان می‌دهد کاربر مدیر کل است یا نه.
func (u *User) IsSuper() bool { return u != nil && u.Role == "super_admin" }

// Can نشان می‌دهد کاربر یکی از نقش‌های خواسته‌شده در فضای کاری را دارد یا نه.
// مدیر کل همیشه مجاز است؛ کاربر بدون عضویت هیچ‌کاری نمی‌تواند بکند.
func (u *User) Can(roles ...string) bool {
	if u == nil {
		return false
	}
	if u.Role == "super_admin" {
		return true
	}
	for _, r := range roles {
		if u.WorkspaceRole == r {
			return true
		}
	}
	return false
}

// CanManageWorkspace اجازه مدیریت اعضا و پلن را می‌دهد.
func (u *User) CanManageWorkspace() bool { return u.Can("owner", "admin") }

// CanOperate اجازه ساخت و اجرای آزمون را می‌دهد.
func (u *User) CanOperate() bool { return u.Can("owner", "admin", "operator") }

// WorkspaceCookie نام کوکی «فضای کاری فعال» است.
const WorkspaceCookie = "of_ws"

type ctxKey int

const userKey ctxKey = 0

// From کاربر را از زمینه درخواست برمی‌گرداند (nil اگر وارد نشده باشد).
func From(ctx context.Context) *User {
	u, _ := ctx.Value(userKey).(*User)
	return u
}

// WithUser کاربر را در زمینه می‌گذارد (برای تست).
func WithUser(ctx context.Context, u *User) context.Context {
	return context.WithValue(ctx, userKey, u)
}

const (
	sessionCookie = "of_sess"
	csrfCookie    = "of_csrf"
	sessionTTL    = 30 * 24 * time.Hour
)

// Sender sends SMS notifications through a configured provider.
type Sender interface {
	Send(ctx context.Context, mobile, text string) error
}

// Service وابستگی‌های احراز هویت را نگه می‌دارد.
type Service struct {
	DB         *db.DB
	Log        *slog.Logger
	Secret     []byte
	Secure     bool // کوکی‌ها فقط روی HTTPS
	ExposeOTP  bool // کد را در پاسخ برگردان (فقط توسعه)
	OTPEnabled bool // ورود با کد پیامکی اصلاً در دسترس است (نیازمند سرویس پیامک)
	SuperPhone string
	Sender     Sender
	Mailer     EmailSender

	// راه تماس پشتیبانی که در صفحه ورود کنار «رمز را فراموش کردم» نشان
	// داده می‌شود (ایمیل، تلفن یا آیدی پیام‌رسان). قابل تغییر در زمان
	// اجراست (پنل مدیر آن را ذخیره می‌کند)، پس فقط از طریق
	// SetSupportContact/Support خوانده و نوشته می‌شود — خواندن مستقیم فیلد
	// همزمان با ذخیره، data race است.
	supportContact string
	supportURL     string
	supportMu      sync.RWMutex

	flagsOnce sync.Once
	site      *siteFlags

	// RequireAuthForMultipart rejects unauthenticated multipart uploads before
	// CSRF parses the request body onto temporary disk.
	RequireAuthForMultipart func(*http.Request) bool

	trustedProxies []*net.IPNet
	throttleCalls  atomic.Uint64
}

// SetSupportContact راه تماس پشتیبانی را در زمان اجرا عوض می‌کند (امن برای
// فراخوانی همزمان با درخواست‌های در حال اجرا). اگر link خالی باشد از روی
// contact ساخته می‌شود (تلفن → wa.me، نشانی وب → همان).
func (s *Service) SetSupportContact(contact, link string) {
	if link == "" {
		link = supportURLFrom(contact)
	}
	s.supportMu.Lock()
	s.supportContact = contact
	s.supportURL = link
	s.supportMu.Unlock()
}

// Support مقدار فعلی راه تماس و لینک آن را برمی‌گرداند.
func (s *Service) Support() (contact, link string) {
	s.supportMu.RLock()
	defer s.supportMu.RUnlock()
	return s.supportContact, s.supportURL
}

// New یک سرویس احراز هویت می‌سازد.
func New(database *db.DB, log *slog.Logger, secret []byte, secure bool) *Service {
	return &Service{
		DB:     database,
		Log:    log,
		Secret: secret,
		Secure: secure,
	}
}

// ---------------------------------------------------------------------
//  میان‌افزار
// ---------------------------------------------------------------------

// Middleware نشست را می‌خواند و کاربر را در زمینه می‌گذارد. هرگز مسیر را نمی‌بندد.
func (s *Service) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(sessionCookie)
		if err != nil || c.Value == "" {
			next.ServeHTTP(w, r)
			return
		}
		u, err := s.load(r.Context(), c.Value)
		if err != nil || u == nil {
			clearCookie(w, s.Secure, sessionCookie)
			next.ServeHTTP(w, r)
			return
		}
		// اگر کاربر بین فضاهای کاری سوییچ کرده باشد، نشست را برای همان فضا می‌خوانیم.
		if ws := workspaceCookie(r); ws != 0 && ws != u.TenantID {
			if alt, e := s.loadFor(r.Context(), u.ID, ws); e == nil && alt != nil && alt.WorkspaceRole != "" {
				alt.AuthEpoch = u.AuthEpoch
				u = alt
			}
		}
		next.ServeHTTP(w, r.WithContext(WithUser(r.Context(), u)))
	})
}

// RequireUser مسیرهای پنل را می‌بندد.
func (s *Service) RequireUser(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if From(r.Context()) == nil {
			http.Redirect(w, r, "/login?next="+r.URL.RequestURI(), http.StatusSeeOther)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// RequireSuper فقط مدیر کل را می‌پذیرد.
func (s *Service) RequireSuper(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u := From(r.Context())
		if u == nil {
			http.Redirect(w, r, "/login?next="+r.URL.RequestURI(), http.StatusSeeOther)
			return
		}
		if !u.IsSuper() {
			http.Error(w, "دسترسی ندارید", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// CSRF محافظت double-submit را اعمال می‌کند.
// کوکی برای جاوااسکریپت خوانا است تا هدر X-CSRF-Token ساخته شود.
func (s *Service) CSRF(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(csrfCookie)
		if err != nil || len(c.Value) < 16 {
			c = &http.Cookie{Name: csrfCookie, Value: randHex(24)}
			http.SetCookie(w, &http.Cookie{
				Name: c.Name, Value: c.Value, Path: "/",
				HttpOnly: false, Secure: s.Secure, SameSite: http.SameSiteLaxMode,
				MaxAge: 86400 * 30,
			})
		}
		// توکن باید در همین درخواست هم در دسترس قالب باشد؛ در بازدید اول
		// هنوز کوکی روی مرورگر نیست، پس خواندن از r.Cookie خالی برمی‌گشت.
		r = r.WithContext(context.WithValue(r.Context(), csrfCtxKey{}, c.Value))

		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
			next.ServeHTTP(w, r)
			return
		}
		got := r.Header.Get("X-CSRF-Token")
		if got == "" {
			if strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "multipart/form-data") {
				if s.RequireAuthForMultipart != nil && s.RequireAuthForMultipart(r) && From(r.Context()) == nil {
					http.Error(w, "برای بارگذاری فایل ابتدا وارد شوید.", http.StatusUnauthorized)
					return
				}
				// فایل‌ها را روی دیسک موقت نگه‌دار؛ توکن CSRF نباید باعث شود
				// چندین فایل بزرگ یک‌جا در RAM بارگذاری شوند.
				_ = r.ParseMultipartForm(1 << 20)
			}
			got = r.FormValue("_csrf")
		}
		if subtle.ConstantTimeCompare([]byte(got), []byte(c.Value)) != 1 {
			http.Error(w, "توکن امنیتی نامعتبر است؛ صفحه را دوباره بارگذاری کنید.", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// csrfCtxKey کلید نگه‌داشتن توکن در context درخواست است.
type csrfCtxKey struct{}

// CSRFFor توکن CSRF فعلی درخواست را برمی‌گرداند (برای فیلد مخفی فرم‌ها).
// اول از context می‌خواند تا در همان درخواستی که توکن تازه ساخته شده هم درست کار کند.
func CSRFFor(r *http.Request) string {
	if v, ok := r.Context().Value(csrfCtxKey{}).(string); ok && v != "" {
		return v
	}
	if c, err := r.Cookie(csrfCookie); err == nil {
		return c.Value
	}
	return ""
}

// ---------------------------------------------------------------------
//  نشست
// ---------------------------------------------------------------------

// Login نشست می‌سازد و کوکی را روی پاسخ می‌گذارد.
func (s *Service) Login(ctx context.Context, w http.ResponseWriter, u *User) error {
	token := randHex(32)
	payload, _ := json.Marshal(map[string]int64{"uid": u.ID, "tid": u.TenantID, "epoch": u.AuthEpoch})
	expiry := time.Now().Add(sessionTTL)
	if err := s.DB.InPlainTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var epoch int64
		if err := tx.QueryRowContext(ctx, `SELECT auth_epoch FROM users WHERE id=$1 AND is_active AND deleted_at IS NULL FOR UPDATE`, u.ID).Scan(&epoch); err != nil {
			return err
		}
		if epoch != u.AuthEpoch {
			return errors.New("credentials changed during login")
		}
		_, err := tx.ExecContext(ctx,
			`INSERT INTO sessions (token, data, expiry) VALUES ($1, $2, $3)`, sessionTokenHash(token), payload, expiry)
		return err
	}); err != nil {
		return fmt.Errorf("auth: ذخیره نشست: %w", err)
	}
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: token, Path: "/",
		HttpOnly: true, Secure: s.Secure, SameSite: http.SameSiteLaxMode,
		Expires: expiry,
	})
	return nil
}

// Logout نشست را حذف می‌کند.
func (s *Service) Logout(ctx context.Context, w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil && c.Value != "" {
		_ = s.DB.InPlainTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
			_, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE token = $1 OR token = $2`, sessionTokenHash(c.Value), c.Value)
			return err
		})
	}
	clearCookie(w, s.Secure, sessionCookie)
}

// sessionTokenHash فقط هش توکن نشست را برای ذخیره در دیتابیس برمی‌گرداند.
func sessionTokenHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func (s *Service) load(ctx context.Context, token string) (*User, error) {
	var data []byte
	lookup := func(key string) error {
		return s.DB.InPlainTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
			return tx.QueryRowContext(ctx,
				`SELECT data FROM sessions WHERE token = $1 AND expiry > now()`, key).Scan(&data)
		})
	}
	err := lookup(sessionTokenHash(token))
	if errors.Is(err, sql.ErrNoRows) {
		// نشست‌های قدیمی که پیش از هش‌شدن ساخته شده‌اند.
		err = lookup(token)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var p struct {
		UID   int64 `json:"uid"`
		TID   int64 `json:"tid"`
		Epoch int64 `json:"epoch"`
	}
	if err := json.Unmarshal(data, &p); err != nil {
		return nil, err
	}

	u := &User{ID: p.UID, TenantID: p.TID}
	err = s.DB.InScope(ctx, db.Scope{TenantID: p.TID, UserID: p.UID}, func(ctx context.Context, tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, `
			SELECT id, role, full_name, COALESCE(mobile,''), auth_epoch
			  FROM users WHERE id = $1 AND is_active AND deleted_at IS NULL AND auth_epoch = $2`, p.UID, p.Epoch).
			Scan(&u.ID, &u.Role, &u.FullName, &u.Mobile, &u.AuthEpoch); err != nil {
			return err
		}
		if p.TID == 0 {
			return nil
		}
		if err := tx.QueryRowContext(ctx, `
			SELECT t.name, t.slug, COALESCE(p.code,'free'), COALESCE(v.state,'free'), t.kind,
			       COALESCE(p.max_members,1) + COALESCE(t.extra_seats,0)
			  FROM tenants t
			  LEFT JOIN plans p ON p.id = t.plan_id
			  LEFT JOIN v_tenant_effective_plan v ON v.tenant_id = t.id
			 WHERE t.id = $1`, p.TID).
			Scan(&u.TenantName, &u.TenantSlug, &u.PlanCode, &u.PlanState, &u.TenantKind, &u.MaxMembers); err != nil {
			return err
		}
		_ = tx.QueryRowContext(ctx,
			`SELECT role FROM tenant_members WHERE tenant_id = $1 AND user_id = $2`,
			p.TID, p.UID).Scan(&u.WorkspaceRole)
		return tx.QueryRowContext(ctx,
			`SELECT count(*) FROM tenant_members WHERE tenant_id = $1`, p.TID).Scan(&u.UsedMembers)
	})
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if u.Role == "super_admin" || (s.SuperPhone != "" && u.Mobile == s.SuperPhone) {
		u.Role = "super_admin"
	}
	return u, nil
}

// ---------------------------------------------------------------------
//  ابزار
// ---------------------------------------------------------------------

func clearCookie(w http.ResponseWriter, secure bool, name string) {
	http.SetCookie(w, &http.Cookie{
		Name: name, Value: "", Path: "/", MaxAge: -1,
		HttpOnly: name == sessionCookie, Secure: secure, SameSite: http.SameSiteLaxMode,
	})
}

func randHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err) // شکست CSPRNG یعنی ادامه دادن ناامن است
	}
	return hex.EncodeToString(b)
}

// hash32 یک هش SHA-256 با کلید را برمی‌گرداند.
func hash32(secret []byte, parts ...string) []byte {
	h := sha256.New()
	h.Write(secret)
	for _, p := range parts {
		h.Write([]byte{0})
		h.Write([]byte(p))
	}
	return h.Sum(nil)
}

var nonDigits = regexp.MustCompile(`[^0-9]`)

// NormalizeMobile ارقام فارسی را تبدیل و شماره را استاندارد می‌کند.
func NormalizeMobile(in string) string {
	in = strings.NewReplacer(
		"۰", "0", "۱", "1", "۲", "2", "۳", "3", "۴", "4",
		"۵", "5", "۶", "6", "۷", "7", "۸", "8", "۹", "9",
	).Replace(in)
	in = nonDigits.ReplaceAllString(in, "")
	switch {
	case strings.HasPrefix(in, "0098"):
		in = "0" + in[4:]
	case strings.HasPrefix(in, "98") && len(in) == 12:
		in = "0" + in[2:]
	case strings.HasPrefix(in, "9") && len(in) == 10:
		in = "0" + in
	}
	return in
}

// validMobileRe شماره موبایل ایران: ۱۱ رقم که با 09 شروع شود.
var validMobileRe = regexp.MustCompile(`^09[0-9]{9}$`)

// ValidMobile شماره موبایل ایران را می‌سنجد.
func ValidMobile(m string) bool {
	if len(m) != 11 || !strings.HasPrefix(m, "09") {
		return false
	}
	return validMobileRe.MatchString(m)
}

// ClientIP آدرس واقعی کلاینت را با احترام به پروکسی‌های معتمد برمی‌گرداند.
func (s *Service) ClientIP(r *http.Request) string { return s.clientIP(r) }

// ClientIP آدرس همتای مستقیم را برمی‌گرداند و به هدرهای ارسالی کلاینت اعتماد نمی‌کند.
func ClientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// workspaceCookie شناسه فضای کاری انتخاب‌شده را از کوکی می‌خواند.
func workspaceCookie(r *http.Request) int64 {
	c, err := r.Cookie(WorkspaceCookie)
	if err != nil {
		return 0
	}
	var id int64
	for _, ch := range c.Value {
		if ch < '0' || ch > '9' {
			return 0
		}
		id = id*10 + int64(ch-'0')
	}
	return id
}

// loadFor کاربر را در فضای کاری مشخص بار می‌کند (فقط اگر عضو باشد).
func (s *Service) loadFor(ctx context.Context, uid, tid int64) (*User, error) {
	u := &User{ID: uid, TenantID: tid}
	err := s.DB.InScope(ctx, db.Scope{TenantID: tid, UserID: uid}, func(ctx context.Context, tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, `
			SELECT id, role, full_name, COALESCE(mobile,''), auth_epoch FROM users
			 WHERE id = $1 AND is_active AND deleted_at IS NULL`, uid).
			Scan(&u.ID, &u.Role, &u.FullName, &u.Mobile, &u.AuthEpoch); err != nil {
			return err
		}
		if err := tx.QueryRowContext(ctx,
			`SELECT role FROM tenant_members WHERE tenant_id = $1 AND user_id = $2`,
			tid, uid).Scan(&u.WorkspaceRole); err != nil {
			return err
		}
		if err := tx.QueryRowContext(ctx, `
			SELECT t.name, t.slug, COALESCE(p.code,'free'), COALESCE(v.state,'free'), t.kind,
			       COALESCE(p.max_members,1) + COALESCE(t.extra_seats,0)
			  FROM tenants t
			  LEFT JOIN plans p ON p.id = t.plan_id
			  LEFT JOIN v_tenant_effective_plan v ON v.tenant_id = t.id
			 WHERE t.id = $1`, tid).
			Scan(&u.TenantName, &u.TenantSlug, &u.PlanCode, &u.PlanState, &u.TenantKind, &u.MaxMembers); err != nil {
			return err
		}
		return tx.QueryRowContext(ctx,
			`SELECT count(*) FROM tenant_members WHERE tenant_id = $1`, tid).Scan(&u.UsedMembers)
	})
	if err != nil {
		return nil, err
	}
	if u.Role == "super_admin" || (s.SuperPhone != "" && u.Mobile == s.SuperPhone) {
		u.Role = "super_admin"
	}
	return u, nil
}

// Memberships فهرست فضاهای کاری کاربر برای انتخابگر فضا.
type Membership struct {
	TenantID int64
	Name     string
	Slug     string
	Role     string
	Kind     string
	PlanCode string
}

// MembershipsOf همه فضاهای کاری کاربر را برمی‌گرداند.
func (s *Service) MembershipsOf(ctx context.Context, uid int64) []Membership {
	var out []Membership
	_ = s.DB.InScope(ctx, db.Scope{UserID: uid}, func(ctx context.Context, tx *sql.Tx) error {
		rows, e := tx.QueryContext(ctx, `
			SELECT t.id, t.name, t.slug, m.role, t.kind, COALESCE(p.code,'free')
			  FROM tenant_members m
			  JOIN tenants t ON t.id = m.tenant_id AND t.deleted_at IS NULL
			  LEFT JOIN plans p ON p.id = t.plan_id
			 WHERE m.user_id = $1
			 ORDER BY m.created_at`, uid)
		if e != nil {
			return e
		}
		defer rows.Close()
		for rows.Next() {
			var m Membership
			if e := rows.Scan(&m.TenantID, &m.Name, &m.Slug, &m.Role, &m.Kind, &m.PlanCode); e == nil {
				out = append(out, m)
			}
		}
		return nil
	})
	return out
}
