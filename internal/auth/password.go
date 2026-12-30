package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"
)

// ---------------------------------------------------------------------
//  درهم‌سازی رمز عبور
// ---------------------------------------------------------------------
// از PBKDF2-HMAC-SHA256 استفاده می‌شود. آرگون۲id ترجیح داده می‌شود، ولی بسته
// golang.org/x/crypto در دسترس نیست و پروژه فقط از کتابخانه استاندارد استفاده
// می‌کند؛ PBKDF2 با ۲۱۰٬۰۰۰ دور استاندارد شناخته‌شده و امن است (NIST SP 800-132).
//
// قالب ذخیره‌سازی:  pbkdf2-sha256$<دور>$<نمک base64>$<هش base64>

const (
	pbkdf2Iter = 210000
	pbkdf2Key  = 32
	pwSaltLen  = 16
	minPassLen = 8
	maxPassLen = 128
)

// HashPassword رمز را با نمک تصادفی درهم می‌کند.
func HashPassword(password string) (string, error) {
	salt := make([]byte, pwSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key := pbkdf2SHA256([]byte(password), salt, pbkdf2Iter, pbkdf2Key)
	return fmt.Sprintf("pbkdf2-sha256$%d$%s$%s",
		pbkdf2Iter,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(key)), nil
}

// VerifyPassword رمز را با مقدار ذخیره‌شده مقایسه می‌کند (زمان‌ثابت).
func VerifyPassword(encoded, password string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 4 || parts[0] != "pbkdf2-sha256" {
		return false
	}
	iter, err := strconv.Atoi(parts[1])
	if err != nil || iter < 1000 || iter > 5_000_000 {
		return false
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[2])
	if err != nil {
		return false
	}
	want, err := base64.RawStdEncoding.DecodeString(parts[3])
	if err != nil || len(want) == 0 {
		return false
	}
	got := pbkdf2SHA256([]byte(password), salt, iter, len(want))
	return subtle.ConstantTimeCompare(got, want) == 1
}

// pbkdf2SHA256 پیاده‌سازی استاندارد PBKDF2 با HMAC-SHA256.
func pbkdf2SHA256(password, salt []byte, iter, keyLen int) []byte {
	prf := hmac.New(sha256.New, password)
	hashLen := prf.Size()
	blocks := (keyLen + hashLen - 1) / hashLen

	out := make([]byte, 0, blocks*hashLen)
	buf := make([]byte, 4)
	u := make([]byte, hashLen)
	t := make([]byte, hashLen)

	for block := 1; block <= blocks; block++ {
		prf.Reset()
		prf.Write(salt)
		buf[0] = byte(block >> 24)
		buf[1] = byte(block >> 16)
		buf[2] = byte(block >> 8)
		buf[3] = byte(block)
		prf.Write(buf)
		u = prf.Sum(u[:0])
		copy(t, u)

		for i := 1; i < iter; i++ {
			prf.Reset()
			prf.Write(u)
			u = prf.Sum(u[:0])
			for j := range t {
				t[j] ^= u[j]
			}
		}
		out = append(out, t...)
	}
	return out[:keyLen]
}

// ValidatePassword رمز را از نظر طول می‌سنجد.
func ValidatePassword(p string) string {
	n := utf8.RuneCountInString(p)
	if n < minPassLen {
		return fmt.Sprintf("رمز عبور باید حداقل ۸ کاراکتر باشد.")
	}
	if n > maxPassLen {
		return "رمز عبور بیش از حد بلند است."
	}
	return ""
}

// ---------------------------------------------------------------------
//  ورود با رمز عبور
// ---------------------------------------------------------------------

// dummyPasswordHash برای یکسان‌کردن زمان پاسخ شماره‌های ناموجود استفاده می‌شود.
var dummyPasswordHash = func() string {
	h, _ := HashPassword("omegaform-timing-equalizer")
	return h
}()

// DummyVerify consumes a password-verification budget when an identifier is not found.
func DummyVerify(password string) {
	_ = VerifyPassword(dummyPasswordHash, password)
}

// PasswordLogin ورود با شماره و رمز.
func (s *Service) PasswordLogin(render Renderer) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.OTPAvailable() {
			http.NotFound(w, r)
			return
		}
		mobile := NormalizeMobile(r.FormValue("mobile"))
		pass := r.FormValue("password")
		next := safeNext(r.FormValue("next"))

		show := func(step, msg string) {
			title := "ورود به OmegaForm"
			if step == "signup" {
				title = "ساخت حساب — OmegaForm"
			}
			support, supportLink := s.Support()
			render(w, r, "layout", "login", LoginData{
				Step: step, Tab: "password", Mobile: mobile, Next: next,
				Error: msg, OTPAvailable: s.OTPAvailable(),
				Support: support, SupportURL: supportLink,
			}, title)
		}

		if !ValidMobile(mobile) {
			show("password", "شماره موبایل معتبر نیست (مثال: ۰۹۱۲۳۴۵۶۷۸۹).")
			return
		}
		if pass == "" {
			show("password", "رمز عبور را وارد کن.")
			return
		}
		if !s.allowPair(r, "password-login", mobile, 40, 12) {
			show("password", "تلاش‌های زیاد. چند دقیقه بعد دوباره امتحان کن.")
			return
		}

		var uid, epoch int64
		var stored sql.NullString
		err := s.DB.InPlainTx(r.Context(), func(ctx context.Context, tx *sql.Tx) error {
			return tx.QueryRowContext(ctx,
				`SELECT id, password_hash, auth_epoch FROM users
				  WHERE mobile = $1 AND deleted_at IS NULL AND is_active`, mobile).
				Scan(&uid, &stored, &epoch)
		})
		if errors.Is(err, sql.ErrNoRows) {
			_ = VerifyPassword(dummyPasswordHash, pass)
			show("password", "شماره یا رمز عبور نادرست است.")
			return
		}
		if err != nil {
			s.Log.Error("Failed to read user", "err", err)
			show("password", "خطای موقت؛ دوباره تلاش کن.")
			return
		}
		if !stored.Valid || stored.String == "" {
			_ = VerifyPassword(dummyPasswordHash, pass)
			show("password", "شماره یا رمز عبور نادرست است.")
			return
		}
		if !VerifyPassword(stored.String, pass) {
			s.Log.Warn("Incorrect password")
			show("password", "شماره یا رمز عبور نادرست است.")
			return
		}

		s.finishLogin(w, r, uid, epoch, next, render)
	}
}

// PasswordCreate creates a new account; it never claims an existing account.
func (s *Service) PasswordCreate(render Renderer) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		mobile := NormalizeMobile(r.FormValue("mobile"))
		name := strings.TrimSpace(r.FormValue("full_name"))
		pass := r.FormValue("password")
		pass2 := r.FormValue("password2")
		next := safeNext(r.FormValue("next"))

		show := func(step, msg string) {
			title := "ورود به OmegaForm"
			if step == "signup" {
				title = "ساخت حساب — OmegaForm"
			}
			support, supportLink := s.Support()
			render(w, r, "layout", "login", LoginData{
				Step: step, Tab: "password", Mobile: mobile, Next: next,
				FullName: name, Error: msg, OTPAvailable: s.OTPAvailable(),
				Support: support, SupportURL: supportLink,
			}, title)
		}

		if !s.SignupOpen() {
			show("password", "ثبت‌نام جدید فعلاً بسته است.")
			return
		}
		if !ValidMobile(mobile) {
			show("password", "شماره موبایل معتبر نیست.")
			return
		}
		if msg := ValidatePassword(pass); msg != "" {
			show("signup", msg)
			return
		}
		if pass != pass2 {
			show("signup", "دو رمز یکسان نیستند.")
			return
		}
		if !s.allowPair(r, "password-signup", mobile, 20, 5) {
			show("password", "درخواست‌های زیاد. کمی بعد دوباره تلاش کن.")
			return
		}

		// Existing accounts, including legacy passwordless accounts, cannot be
		// claimed by submitting a phone number alone. The configured super-admin
		// number must be provisioned through the server administration command.
		if s.SuperPhone != "" && mobile == s.SuperPhone {
			show("password", "برای این شماره با مدیر سامانه تماس بگیرید.")
			return
		}
		hash, err := HashPassword(pass)
		if err != nil {
			s.Log.Error("Failed to hash password", "err", err)
			show("signup", "خطای داخلی؛ دوباره تلاش کن.")
			return
		}
		fullName := name
		if fullName == "" {
			fullName = "کاربر " + mobile[len(mobile)-4:]
		}
		var uid int64
		err = s.DB.InPlainTx(r.Context(), func(ctx context.Context, tx *sql.Tx) error {
			return tx.QueryRowContext(ctx, `INSERT INTO users (full_name, mobile, password_hash, role)
               VALUES ($1,$2,$3,'customer') ON CONFLICT DO NOTHING RETURNING id`, fullName, mobile, hash).Scan(&uid)
		})
		if errors.Is(err, sql.ErrNoRows) {
			show("password", "این شماره از قبل حساب دارد؛ وارد شوید یا با پشتیبانی تماس بگیرید.")
			return
		}
		if err != nil {
			s.Log.Error("Failed to create account", "err", err)
			show("signup", "ساخت حساب ناموفق بود؛ دوباره تلاش کن.")
			return
		}
		tid, err := s.ensureTenant(r.Context(), uid, fullName)
		if err != nil {
			s.Log.Error("Failed to create workspace", "err", err)
			show("password", "حساب ساخته شد؛ برای ادامه وارد شوید.")
			return
		}
		u, err := s.loadByIDs(r.Context(), uid, tid)
		if err != nil {
			s.Log.Error("Failed to load account", "err", err)
			show("password", "حساب ساخته شد؛ برای ادامه وارد شوید.")
			return
		}

		if err := s.Login(r.Context(), w, u); err != nil {
			s.Log.Error("Failed to create session", "err", err)
			http.Error(w, "خطای داخلی سرور", http.StatusInternalServerError)
			return
		}
		s.Log.Info("Account created", "user_id", u.ID, "tenant_id", u.TenantID)
		s.redirectAfter(w, r, u, next)
	}
}

// safeNext فقط مسیر داخلی نسبی را می‌پذیرد و از هدایت به بیرون جلوگیری می‌کند.
func safeNext(next string) string {
	if next == "" || !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") {
		return ""
	}
	if strings.ContainsAny(next, "\\\r\n\t") {
		return ""
	}
	for _, r := range next {
		if r < 0x20 || r == 0x7f {
			return ""
		}
	}
	return next
}

// redirectAfter پس از ورود به مقصد مناسب هدایت می‌کند.
func (s *Service) redirectAfter(w http.ResponseWriter, r *http.Request, u *User, next string) {
	if target := safeNext(next); target != "" {
		http.Redirect(w, r, target, http.StatusSeeOther)
		return
	}
	if u.IsSuper() {
		http.Redirect(w, r, "/admin", http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, "/app", http.StatusSeeOther)
}

// finishLogin opens a session for the account whose password was verified.
func (s *Service) finishLogin(w http.ResponseWriter, r *http.Request, uid, epoch int64, next string,
	render Renderer) {
	_ = s.DB.InPlainTx(r.Context(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE users SET last_login_at=now() WHERE id=$1`, uid)
		return err
	})
	tid, err := s.ensureTenant(r.Context(), uid, "")
	var u *User
	if err == nil {
		u, err = s.loadByIDs(r.Context(), uid, tid)
	}
	if err != nil {
		s.Log.Error("Failed to load account", "err", err)
		support, supportLink := s.Support()
		render(w, r, "layout", "login", LoginData{Step: "email_login", Error: "خطای موقت؛ دوباره تلاش کن.", OTPAvailable: s.OTPAvailable(), EmailAvailable: s.Mailer != nil, Support: support, SupportURL: supportLink}, "ورود به OmegaForm")
		return
	}

	u.AuthEpoch = epoch
	if err := s.Login(r.Context(), w, u); err != nil {
		s.Log.Error("Failed to create session", "err", err)
		http.Error(w, "خطای داخلی سرور", http.StatusInternalServerError)
		return
	}
	s.Log.Info("Login successful", "user_id", u.ID, "tenant_id", u.TenantID, "method", "password")
	s.redirectAfter(w, r, u, next)
}

// OTPAvailable نشان می‌دهد ورود با کد پیامکی در دسترس است یا نه.
// تا وقتی سرویس پیامک وصل نشده، این تب پنهان می‌ماند.
func (s *Service) OTPAvailable() bool { return s.OTPEnabled && (s.ExposeOTP || s.Sender != nil) }
