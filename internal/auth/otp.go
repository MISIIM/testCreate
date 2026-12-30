package auth

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"strings"
	"time"

	"github.com/misiim/omegaform/internal/db"
)

const (
	otpPurpose  = "login"
	otpTTL      = 3 * time.Minute
	otpMaxTries = 5
)

// SendOTP کد یک‌بارمصرف می‌سازد، ذخیره می‌کند و می‌فرستد.
func (s *Service) SendOTP(ctx context.Context, mobile string) (string, error) {
	if !s.OTPAvailable() {
		return "", errors.New("OTP unavailable")
	}
	if !ValidMobile(mobile) {
		return "", errors.New("invalid mobile")
	}
	code, err := numericCode(6)
	if err != nil {
		return "", err
	}
	phoneHash := hash32(s.Secret, "phone", mobile)
	codeHash := hash32(s.Secret, "otp", mobile, code)
	deliveryID := make([]byte, 16)
	if _, err = rand.Read(deliveryID); err != nil {
		return "", err
	}

	err = s.DB.InPlainTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
			INSERT INTO otp_codes (phone_hash, code_hash, purpose, attempts, expires_at, created_at, delivery_id, trusted_delivery)
			VALUES ($1, $2, $3, 0, now() + $4::interval, now(), $5, $6)
			ON CONFLICT (phone_hash, purpose) DO UPDATE
			   SET code_hash  = EXCLUDED.code_hash,
			       attempts   = 0,
			       expires_at = EXCLUDED.expires_at,
			       created_at = now(),
                   delivery_pending = true,
                   delivery_id = EXCLUDED.delivery_id,
                   trusted_delivery = EXCLUDED.trusted_delivery`, phoneHash, codeHash, otpPurpose, otpTTL.String(), deliveryID, s.Sender != nil && !s.ExposeOTP)
		return err
	})
	if err != nil {
		return "", fmt.Errorf("auth: ذخیره کد: %w", err)
	}

	if s.Sender != nil {
		text := fmt.Sprintf("OmegaForm\nکد ورود شما: %s\nاعتبار: ۳ دقیقه", code)
		if err := s.Sender.Send(ctx, mobile, text); err != nil {
			// Never remove a newer request's code, and never log provider errors
			// which may contain the message or destination.
			_ = s.DB.InPlainTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
				_, e := tx.ExecContext(ctx, `DELETE FROM otp_codes WHERE phone_hash=$1 AND purpose=$2 AND delivery_id=$3`, phoneHash, otpPurpose, deliveryID)
				return e
			})
			return "", errors.New("OTP delivery failed")
		}
	}

	err = s.DB.InPlainTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		result, e := tx.ExecContext(ctx, `UPDATE otp_codes SET delivery_pending=false WHERE phone_hash=$1 AND purpose=$2 AND delivery_id=$3`, phoneHash, otpPurpose, deliveryID)
		if e != nil {
			return e
		}
		n, e := result.RowsAffected()
		if e != nil {
			return e
		}
		if n != 1 {
			return errors.New("OTP request superseded")
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	return code, nil
}

// VerifyOTP کد را می‌سنجد. در صورت موفقیت کد مصرف می‌شود.
func (s *Service) VerifyOTP(ctx context.Context, mobile, code string) (bool, string, error) {
	ok, _, msg, err := s.verifyOTP(ctx, mobile, code)
	return ok, msg, err
}

// verifyOTP returns whether the consumed challenge had a real, non-exposed sender.
func (s *Service) verifyOTP(ctx context.Context, mobile, code string) (bool, bool, string, error) {
	if !s.OTPAvailable() {
		return false, false, "", errors.New("OTP unavailable")
	}
	if !ValidMobile(mobile) || len(code) != 6 {
		return false, false, "کد واردشده درست نیست.", nil
	}
	for _, digit := range code {
		if digit < '0' || digit > '9' {
			return false, false, "کد واردشده درست نیست.", nil
		}
	}
	phoneHash := hash32(s.Secret, "phone", mobile)
	codeHash := hash32(s.Secret, "otp", mobile, code)
	var ok, trusted bool
	var msg string
	err := s.DB.InPlainTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var stored []byte
		var attempts int
		var expired, pending bool
		err := tx.QueryRowContext(ctx, `SELECT code_hash, attempts, expires_at <= now(), delivery_pending, trusted_delivery FROM otp_codes WHERE phone_hash=$1 AND purpose=$2 FOR UPDATE`, phoneHash, otpPurpose).Scan(&stored, &attempts, &expired, &pending, &trusted)
		if errors.Is(err, sql.ErrNoRows) {
			msg = "کدی برای این شماره صادر نشده است."
			return nil
		}
		if err != nil {
			return err
		}
		if pending {
			msg = "کدی برای این شماره صادر نشده است."
			return nil
		}
		if expired {
			msg = "کد منقضی شده است؛ دوباره درخواست کن."
			return nil
		}
		if attempts >= otpMaxTries {
			msg = "تعداد تلاش بیش از حد مجاز است؛ کد جدید بگیر."
			return nil
		}
		if !equalBytes(stored, codeHash) {
			_, err = tx.ExecContext(ctx, `UPDATE otp_codes SET attempts=attempts+1 WHERE phone_hash=$1 AND purpose=$2`, phoneHash, otpPurpose)
			msg = "کد واردشده درست نیست."
			return err
		}
		result, err := tx.ExecContext(ctx, `DELETE FROM otp_codes WHERE phone_hash=$1 AND purpose=$2`, phoneHash, otpPurpose)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if n != 1 {
			return errors.New("OTP consumption failed")
		}
		ok = true
		return nil
	})
	if err != nil {
		return false, false, "", err
	}
	return ok, ok && trusted, msg, nil
}

// EnsureAccount کاربر و (در صورت نیاز) فضای کار او را می‌سازد و برمی‌گرداند.
func (s *Service) EnsureAccount(ctx context.Context, mobile, fullName string) (*User, error) {
	var uid int64
	var role, name string
	err := s.DB.InPlainTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx,
			`SELECT id, role, full_name FROM users
			  WHERE mobile = $1 AND deleted_at IS NULL`, mobile).Scan(&uid, &role, &name)
	})
	if errors.Is(err, sql.ErrNoRows) {
		if !s.SignupOpen() {
			return nil, errSignupClosed
		}
		if strings.TrimSpace(fullName) == "" {
			fullName = "کاربر " + mobile[len(mobile)-4:]
		}
		err = s.DB.InPlainTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
			return tx.QueryRowContext(ctx, `
				INSERT INTO users (full_name, mobile, mobile_verified_at, role)
				VALUES ($1, $2, now(), 'customer')
				RETURNING id`, fullName, mobile).Scan(&uid)
		})
		if err != nil {
			return nil, fmt.Errorf("auth: ساخت کاربر: %w", err)
		}
	} else if err != nil {
		return nil, fmt.Errorf("auth: خواندن کاربر: %w", err)
	} else {
		_ = s.DB.InPlainTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
			_, e := tx.ExecContext(ctx,
				`UPDATE users SET last_login_at = now(), mobile_verified_at = COALESCE(mobile_verified_at, now())
				  WHERE id = $1`, uid)
			return e
		})
	}

	tenantID, err := s.ensureTenant(ctx, uid, fullName)
	if err != nil {
		return nil, err
	}
	return s.loadByIDs(ctx, uid, tenantID)
}

func (s *Service) ensureTenant(ctx context.Context, uid int64, fullName string) (int64, error) {
	var tid int64
	err := s.DB.InScope(ctx, db.Scope{UserID: uid}, func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx,
			`SELECT tenant_id FROM tenant_members WHERE user_id = $1 ORDER BY created_at LIMIT 1`,
			uid).Scan(&tid)
	})
	if err == nil {
		return tid, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, fmt.Errorf("auth: خواندن عضویت: %w", err)
	}

	tenantName := "فضای کار " + strings.TrimSpace(fullName)
	if strings.TrimSpace(fullName) == "" {
		tenantName = "فضای کار من"
	}
	slug, err := s.uniqueSlug(ctx)
	if err != nil {
		return 0, err
	}

	err = s.DB.InScope(ctx, db.Scope{UserID: uid}, func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `
			INSERT INTO tenants (name, slug, owner_user_id, plan_id)
			VALUES ($1, $2, $3, COALESCE(
				(SELECT id FROM plans WHERE code = $4 AND is_active LIMIT 1),
				(SELECT id FROM plans WHERE code = 'free' LIMIT 1)))
			RETURNING id`, tenantName, slug, uid, s.DefaultPlanCode()).Scan(&tid)
	})
	if err != nil {
		return 0, fmt.Errorf("auth: ساخت فضای کار: %w", err)
	}

	err = s.DB.InScope(ctx, db.Scope{TenantID: tid, UserID: uid}, func(ctx context.Context, tx *sql.Tx) error {
		_, e := tx.ExecContext(ctx,
			`INSERT INTO tenant_members (tenant_id, user_id, role) VALUES ($1, $2, 'owner')
			 ON CONFLICT DO NOTHING`, tid, uid)
		return e
	})
	if err != nil {
		return 0, fmt.Errorf("auth: ثبت عضویت: %w", err)
	}
	return tid, nil
}

func (s *Service) uniqueSlug(ctx context.Context) (string, error) {
	for i := 0; i < 5; i++ {
		b := make([]byte, 5)
		if _, err := rand.Read(b); err != nil {
			return "", err
		}
		slug := "t" + strings.ToLower(fmt.Sprintf("%x", b))
		var exists bool
		err := s.DB.InPlainTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
			return tx.QueryRowContext(ctx,
				`SELECT EXISTS (SELECT 1 FROM tenants WHERE slug = $1)`, slug).Scan(&exists)
		})
		if err != nil {
			return "", err
		}
		if !exists {
			return slug, nil
		}
	}
	return "", errors.New("auth: ساخت شناسه یکتا ناموفق")
}

func (s *Service) loadByIDs(ctx context.Context, uid, tid int64) (*User, error) {
	u := &User{ID: uid, TenantID: tid}
	err := s.DB.InScope(ctx, db.Scope{TenantID: tid, UserID: uid}, func(ctx context.Context, tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx,
			`SELECT id, role, full_name, COALESCE(mobile,''), auth_epoch FROM users WHERE id = $1`, uid).
			Scan(&u.ID, &u.Role, &u.FullName, &u.Mobile, &u.AuthEpoch); err != nil {
			return err
		}
		if tid == 0 {
			return nil
		}
		return tx.QueryRowContext(ctx, `
			SELECT t.name, t.slug, COALESCE(p.code,'free'), COALESCE(v.state,'free')
			  FROM tenants t
			  LEFT JOIN plans p ON p.id = t.plan_id
			  LEFT JOIN v_tenant_effective_plan v ON v.tenant_id = t.id
			 WHERE t.id = $1`, tid).
			Scan(&u.TenantName, &u.TenantSlug, &u.PlanCode, &u.PlanState)
	})
	if err != nil {
		return nil, err
	}
	if s.SuperPhone != "" && u.Mobile == s.SuperPhone {
		u.Role = "super_admin"
	}
	return u, nil
}

func numericCode(n int) (string, error) {
	max := big.NewInt(1)
	for i := 0; i < n; i++ {
		max.Mul(max, big.NewInt(10))
	}
	v, err := rand.Int(rand.Reader, max)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%0*d", n, v.Int64()), nil
}

func equalBytes(a, b []byte) bool {
	if len(a) != len(b) {
		return false
	}
	var v byte
	for i := range a {
		v |= a[i] ^ b[i]
	}
	return v == 0
}

// ---------------------------------------------------------------------
//  مسیرهای HTTP
// ---------------------------------------------------------------------

// LoginData داده قالب ورود است.
type LoginData struct {
	// Step: password | signup | mobile | code
	Step string
	// Tab: password | otp  (تب فعال)
	Tab            string
	Mobile         string
	FullName       string
	DevCode        string
	Error          string
	Next           string
	OTPAvailable   bool
	EmailAvailable bool
	SignupOpen     bool
	Email          string
	Success        string
	// Support راه تماس پشتیبانی برای بازیابی رمز است (خالی = پشتیبانی تنظیم نشده).
	Support    string
	SupportURL string
}

// Renderer یک تابع رندر تزریق‌شده است تا این بسته به لایه نمایش وابسته نشود.
type Renderer func(w http.ResponseWriter, r *http.Request, layout, page string, data any, title string)

// LoginGet فرم ورود را نشان می‌دهد. پیش‌فرض: ورود با رمز عبور.
func (s *Service) LoginGet(render Renderer) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if u := From(r.Context()); u != nil {
			s.redirectAfterLogin(w, r, u)
			return
		}
		support, supportLink := s.Support()
		d := LoginData{
			Step: "email_login", Tab: "email",
			Next: safeNext(r.URL.Query().Get("next")), OTPAvailable: s.OTPAvailable(), EmailAvailable: s.Mailer != nil,
			SignupOpen: s.SignupOpen(),
			Support: support, SupportURL: supportLink,
		}
		q := r.URL.Query()
		switch {
		case q.Get("tab") == "phone" && d.OTPAvailable:
			d.Step, d.Tab = "password", "password"
		case q.Get("tab") == "otp" && d.OTPAvailable:
			d.Step, d.Tab = "mobile", "otp"
		case q.Get("signup") == "1" || q.Get("step") == "signup":
			if !s.SignupOpen() {
				d.Error = "ثبت‌نام جدید فعلاً بسته است."
			} else {
				d.Step = "email_signup"
			}
		}
		// پشتیبانی از تابع کمکی برای ساخت لینک: اگر SUPPORT_URL نبود ولی
		// SUPPORT_CONTACT شماره موبایل بود، پیوند wa.me ساخته می‌شود.
		if d.SupportURL == "" {
			d.SupportURL = supportURLFrom(d.Support)
		}
		title := "ورود به OmegaForm"
		if d.Step == "signup" {
			title = "ساخت حساب — OmegaForm"
		}
		render(w, r, "layout", "login", d, title)
	}
}

// supportURLFrom برای شماره موبایل ایرانی لینک گفت‌وگوی واتساپ می‌سازد تا
// «تماس با پشتیبانی» روی موبایل یک کلیک باشد. آدرس‌های http(s) هم همان‌طور
// پذیرفته می‌شوند؛ برای بقیه ورودی‌ها خالی برمی‌گردد.
func supportURLFrom(contact string) string {
	if strings.HasPrefix(contact, "https://") || strings.HasPrefix(contact, "http://") {
		return contact
	}
	m := NormalizeMobile(contact)
	if !ValidMobile(m) {
		return ""
	}
	return "https://wa.me/98" + m[1:]
}

// LoginSend کد را می‌فرستد.
func (s *Service) LoginSend(render Renderer) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.OTPAvailable() {
			http.Error(w, "ورود پیامکی در دسترس نیست.", http.StatusForbidden)
			return
		}
		mobile := NormalizeMobile(r.FormValue("mobile"))
		next := safeNext(r.FormValue("next"))
		if !ValidMobile(mobile) {
			render(w, r, "layout", "login", LoginData{Step: "mobile", Tab: "otp", Mobile: mobile,
				Error: "شماره موبایل معتبر نیست (مثال: ۰۹۱۲۳۴۵۶۷۸۹).", Next: next, OTPAvailable: true},
				"ورود به OmegaForm")
			return
		}
		if !s.allowPair(r, "otp-send", mobile, 20, 5) {
			render(w, r, "layout", "login", LoginData{Step: "code", Tab: "otp", Mobile: mobile,
				Error: "درخواست‌های زیاد. چند دقیقه بعد دوباره تلاش کن.", Next: next, OTPAvailable: true},
				"ورود به OmegaForm")
			return
		}
		code, err := s.SendOTP(r.Context(), mobile)
		if err != nil {
			s.Log.Error("Failed to send code", "err", err)
			render(w, r, "layout", "login", LoginData{Step: "mobile", Tab: "otp", Mobile: mobile,
				Error: "ارسال کد ناموفق بود. دوباره تلاش کن.", Next: next, OTPAvailable: true},
				"ورود به OmegaForm")
			return
		}
		d := LoginData{Step: "code", Tab: "otp", Mobile: mobile, Next: next, OTPAvailable: true}
		if s.ExposeOTP {
			d.DevCode = code
		}
		render(w, r, "layout", "login", d, "ورود به OmegaForm")
	}
}

// LoginVerify کد را می‌سنجد و نشست می‌سازد.
func (s *Service) LoginVerify(render Renderer) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.OTPAvailable() {
			http.Error(w, "ورود پیامکی در دسترس نیست.", http.StatusForbidden)
			return
		}
		mobile := NormalizeMobile(r.FormValue("mobile"))
		code := strings.TrimSpace(r.FormValue("code"))
		next := safeNext(r.FormValue("next"))
		fullName := r.FormValue("full_name")
		if !ValidMobile(mobile) || !s.allowPair(r, "otp-verify", mobile, 60, 15) {
			render(w, r, "layout", "login", LoginData{Step: "code", Tab: "otp", Mobile: mobile, Next: next, Error: "درخواست نامعتبر یا بیش از حد مجاز است.", OTPAvailable: true}, "ورود به OmegaForm")
			return
		}

		// Capture the account generation before consuming an OTP. A reset racing
		// verification must never permit a session authenticated before the reset.
		var epoch int64
		epochErr := s.DB.InPlainTx(r.Context(), func(ctx context.Context, tx *sql.Tx) error {
			return tx.QueryRowContext(ctx, `SELECT auth_epoch FROM users WHERE mobile=$1 AND deleted_at IS NULL`, mobile).Scan(&epoch)
		})
		if epochErr != nil && !errors.Is(epochErr, sql.ErrNoRows) {
			http.Error(w, "خطای موقت", http.StatusServiceUnavailable)
			return
		}
		ok, trusted, msg, err := s.verifyOTP(r.Context(), mobile, code)
		if err != nil || !ok {
			s.Log.Warn("OTP verification failed")
			if err != nil {
				msg = "خطای موقت؛ دوباره تلاش کن."
			}
			render(w, r, "layout", "login", LoginData{
				Step: "code", Tab: "otp", Mobile: mobile, Next: next, Error: msg, OTPAvailable: true,
			}, "ورود به OmegaForm")
			return
		}

		u, err := s.EnsureAccount(r.Context(), mobile, fullName)
		if err != nil {
			msg := "ساخت حساب ناموفق بود. دوباره تلاش کن."
			if errors.Is(err, errSignupClosed) {
				msg = "ثبت‌نام جدید فعلاً بسته است."
			} else {
				s.Log.Error("Failed to create account", "err", err)
			}
			render(w, r, "layout", "login", LoginData{
				Step: "code", Tab: "otp", Mobile: mobile, Next: next,
				Error: msg, OTPAvailable: true,
			}, "ورود به OmegaForm")
			return
		}
		// Legacy verification flags and development-exposed codes are not
		// evidence of phone ownership. Only a real delivered OTP can authorize
		// later SMS recovery, and the proof is bound to this exact number.
		if trusted {
			err = s.DB.InPlainTx(r.Context(), func(ctx context.Context, tx *sql.Tx) error {
				_, e := tx.ExecContext(ctx, `UPDATE users SET recovery_verified_mobile=$1 WHERE id=$2 AND mobile=$1 AND auth_epoch=$3 AND is_active AND deleted_at IS NULL`, mobile, u.ID, epoch)
				return e
			})
			if err != nil {
				s.Log.Error("Failed to record verified mobile", "err", err)
				http.Error(w, "خطای موقت", 500)
				return
			}
		}
		u.AuthEpoch = epoch
		if err := s.Login(r.Context(), w, u); err != nil {
			s.Log.Error("Failed to create session", "err", err)
			http.Error(w, "خطای داخلی سرور", http.StatusInternalServerError)
			return
		}
		s.Log.Info("Login successful", "user_id", u.ID, "tenant_id", u.TenantID)
		if target := safeNext(next); target != "" {
			http.Redirect(w, r, target, http.StatusSeeOther)
			return
		}
		s.redirectAfterLogin(w, r, u)
	}
}

// LogoutHandler نشست را می‌بندد.
func (s *Service) LogoutHandler(w http.ResponseWriter, r *http.Request) {
	s.Logout(r.Context(), w, r)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s *Service) redirectAfterLogin(w http.ResponseWriter, r *http.Request, u *User) {
	if u.IsSuper() && r.URL.Query().Get("next") == "" {
		http.Redirect(w, r, "/admin", http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, "/app", http.StatusSeeOther)
}
