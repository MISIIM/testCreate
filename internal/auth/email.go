package auth

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"errors"
	"net/http"
	"net/mail"
	"strconv"
	"strings"
	"unicode/utf8"
)

func normalizeEmail(v string) string { return strings.ToLower(strings.TrimSpace(v)) }
func validEmail(v string) bool {
	if len(v) < 3 || len(v) > 254 || strings.ContainsAny(v, "\r\n\t ") {
		return false
	}
	a, err := mail.ParseAddress(v)
	return err == nil && a.Address == v && strings.Contains(v, "@") && !strings.ContainsAny(v, "<>\"(),;:")
}
func (s *Service) emailShow(w http.ResponseWriter, r *http.Request, render Renderer, d LoginData) {
	recoveryNoStore(w)
	d.OTPAvailable = s.OTPAvailable()
	d.EmailAvailable = s.Mailer != nil
	d.SignupOpen = s.SignupOpen()
	d.Support, d.SupportURL = s.Support()
	render(w, r, "layout", "login", d, "ورود به OmegaForm")
}
func (s *Service) EmailLogin(render Renderer) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		email := normalizeEmail(r.FormValue("email"))
		pass := r.FormValue("password")
		next := safeNext(r.FormValue("next"))
		d := LoginData{Step: "email_login", Email: email, Next: next}
		if !validEmail(email) || pass == "" || len(pass) > 512 || !s.allowPair(r, "email-login", email, 40, 12) {
			d.Error = "ایمیل یا رمز نادرست است یا تلاش‌ها بیش از حد مجاز است."
			s.emailShow(w, r, render, d)
			return
		}
		var uid, epoch int64
		var stored sql.NullString
		err := s.DB.InPlainTx(r.Context(), func(ctx context.Context, tx *sql.Tx) error {
			return tx.QueryRowContext(ctx, `SELECT id,password_hash,auth_epoch FROM users WHERE lower(email)=$1 AND email_verified_at IS NOT NULL AND is_active AND deleted_at IS NULL`, email).Scan(&uid, &stored, &epoch)
		})
		if errors.Is(err, sql.ErrNoRows) || (err == nil && (!stored.Valid || stored.String == "")) {
			DummyVerify(pass)
			d.Error = "ایمیل یا رمز عبور نادرست است."
			s.emailShow(w, r, render, d)
			return
		}
		if err != nil {
			d.Error = "خطای موقت؛ دوباره تلاش کن."
			s.emailShow(w, r, render, d)
			return
		}
		if !VerifyPassword(stored.String, pass) {
			d.Error = "ایمیل یا رمز عبور نادرست است."
			s.emailShow(w, r, render, d)
			return
		}
		s.finishLogin(w, r, uid, epoch, next, render)
	}
}

const emailSignupCookie = "of_email_signup"

// A browser secret binds the signup code and password to the initiating browser.
func (s *Service) sendEmailChallenge(ctx context.Context, purpose, email string, uid, epoch int64, name, passHash, browser string) error {
	if s.throttleCalls.Add(1)%64 == 0 {
		_ = s.DB.InPlainTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
			_, err := tx.ExecContext(ctx, `DELETE FROM email_auth_challenges WHERE (purpose,email) IN (SELECT purpose,email FROM email_auth_challenges WHERE expires_at < now() ORDER BY expires_at LIMIT 256)`)
			return err
		})
	}
	code, err := numericCode(6)
	if err != nil {
		return err
	}
	delivery := make([]byte, 16)
	if _, err = rand.Read(delivery); err != nil {
		return err
	}
	h := hash32(s.Secret, "email-challenge", purpose, email, strconv.FormatInt(uid, 10), browser, code)
	err = s.DB.InPlainTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		_, e := tx.ExecContext(ctx, `INSERT INTO email_auth_challenges(purpose,email,user_id,auth_epoch,full_name,password_hash,code_hash,delivery_id,expires_at) VALUES($1,$2,NULLIF($3,0),$4,$5,$6,$7,$8,now()+interval '10 minutes') ON CONFLICT(purpose,email) DO UPDATE SET user_id=EXCLUDED.user_id,auth_epoch=EXCLUDED.auth_epoch,full_name=EXCLUDED.full_name,password_hash=EXCLUDED.password_hash,code_hash=EXCLUDED.code_hash,delivery_id=EXCLUDED.delivery_id,expires_at=EXCLUDED.expires_at,attempts=0,pending=true`, purpose, email, uid, epoch, name, passHash, h, delivery)
		return e
	})
	if err != nil {
		return err
	}
	if err = s.Mailer.SendCode(ctx, email, code); err != nil {
		_ = s.DB.InPlainTx(context.Background(), func(ctx context.Context, tx *sql.Tx) error {
			_, e := tx.ExecContext(ctx, `DELETE FROM email_auth_challenges WHERE purpose=$1 AND email=$2 AND delivery_id=$3`, purpose, email, delivery)
			return e
		})
		return errors.New("email delivery failed")
	}
	return s.DB.InPlainTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		res, e := tx.ExecContext(ctx, `UPDATE email_auth_challenges SET pending=false WHERE purpose=$1 AND email=$2 AND delivery_id=$3`, purpose, email, delivery)
		if e != nil {
			return e
		}
		n, e := res.RowsAffected()
		if e != nil {
			return e
		}
		if n != 1 {
			return errors.New("superseded")
		}
		return nil
	})
}
func (s *Service) EmailSignup(render Renderer) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		recoveryNoStore(w)
		email := normalizeEmail(r.FormValue("email"))
		name := strings.TrimSpace(r.FormValue("full_name"))
		pass := r.FormValue("password")
		next := safeNext(r.FormValue("next"))
		d := LoginData{Step: "email_signup", Email: email, FullName: name, Next: next}
		if !s.SignupOpen() {
			d.Error = "ثبت‌نام جدید فعلاً بسته است."
			d.Step = "email_login"
		} else if s.Mailer == nil {
			d.Error = "ارسال ایمیل در حال حاضر فعال نیست."
		} else if !validEmail(email) {
			d.Error = "ایمیل معتبر وارد کن."
		} else if name == "" || utf8.RuneCountInString(name) > 100 {
			d.Error = "نام معتبر وارد کن."
		} else if msg := ValidatePassword(pass); msg != "" {
			d.Error = msg
		} else if pass != r.FormValue("password2") {
			d.Error = "دو رمز یکسان نیستند."
		} else if !s.allowPair(r, "email-signup", email, 20, 5) {
			d.Error = "تلاش‌ها بیش از حد مجاز است."
		}
		if d.Error != "" {
			s.emailShow(w, r, render, d)
			return
		}
		hash, err := HashPassword(pass)
		if err != nil {
			http.Error(w, "خطای موقت", 500)
			return
		}
		browserRaw := make([]byte, 32)
		if _, err = rand.Read(browserRaw); err != nil {
			http.Error(w, "خطای موقت", 500)
			return
		}
		browser := hex.EncodeToString(browserRaw)
		if err = s.sendEmailChallenge(r.Context(), "signup", email, 0, 0, name, hash, browser); err != nil {
			d.Error = "ارسال ایمیل ناموفق بود؛ دوباره تلاش کن."
			s.emailShow(w, r, render, d)
			return
		}
		http.SetCookie(w, &http.Cookie{Name: emailSignupCookie, Value: browser, Path: "/login/email", MaxAge: 600, HttpOnly: true, Secure: s.Secure, SameSite: http.SameSiteLaxMode})
		d.Step = "email_verify"
		d.Success = "اگر نشانی قابل دریافت باشد، کد تأیید ارسال شده است."
		s.emailShow(w, r, render, d)
	}
}

// consumeEmailChallenge locks the challenge, persists wrong-attempt counts and consumes success atomically.
func (s *Service) consumeEmailChallenge(ctx context.Context, purpose, email, code, browser string, uid, epoch int64, apply func(context.Context, *sql.Tx, string, string) error) (bool, error) {
	var ok bool
	err := s.DB.InPlainTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var stored []byte
		var attempts int
		var pending, expired bool
		var owner sql.NullInt64
		var savedEpoch int64
		var name, pass string
		e := tx.QueryRowContext(ctx, `SELECT code_hash,attempts,pending,expires_at<=now(),user_id,auth_epoch,full_name,password_hash FROM email_auth_challenges WHERE purpose=$1 AND email=$2 FOR UPDATE`, purpose, email).Scan(&stored, &attempts, &pending, &expired, &owner, &savedEpoch, &name, &pass)
		if errors.Is(e, sql.ErrNoRows) {
			return nil
		}
		if e != nil {
			return e
		}
		if pending || expired || attempts >= 5 || owner.Int64 != uid || savedEpoch != epoch {
			return nil
		}
		expected := hash32(s.Secret, "email-challenge", purpose, email, strconv.FormatInt(uid, 10), browser, code)
		if subtle.ConstantTimeCompare(stored, expected) != 1 {
			_, e = tx.ExecContext(ctx, `UPDATE email_auth_challenges SET attempts=attempts+1 WHERE purpose=$1 AND email=$2`, purpose, email)
			return e
		}
		if e = apply(ctx, tx, name, pass); e != nil {
			return e
		}
		_, e = tx.ExecContext(ctx, `DELETE FROM email_auth_challenges WHERE purpose=$1 AND email=$2`, purpose, email)
		if e == nil {
			ok = true
		}
		return e
	})
	return ok, err
}
func (s *Service) EmailSignupVerify(render Renderer) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		recoveryNoStore(w)
		email := normalizeEmail(r.FormValue("email"))
		next := safeNext(r.FormValue("next"))
		d := LoginData{Step: "email_verify", Email: email, Next: next}
		c, e := r.Cookie(emailSignupCookie)
		if !s.SignupOpen() {
			d.Error = "ثبت‌نام جدید فعلاً بسته است."
			d.Step = "email_login"
			s.emailShow(w, r, render, d)
			return
		}
		if e != nil || len(c.Value) != 64 || !validEmail(email) || !s.allowPair(r, "email-verify", email, 40, 10) {
			d.Error = "کد نامعتبر یا منقضی است؛ دوباره ثبت‌نام کن."
			s.emailShow(w, r, render, d)
			return
		}
		var uid int64
		ok, err := s.consumeEmailChallenge(r.Context(), "signup", email, r.FormValue("code"), c.Value, 0, 0, func(ctx context.Context, tx *sql.Tx, name, pass string) error {
			e := tx.QueryRowContext(ctx, `INSERT INTO users(full_name,email,email_verified_at,password_hash,role) VALUES($1,$2,now(),$3,'customer') ON CONFLICT DO NOTHING RETURNING id`, name, email, pass).Scan(&uid)
			if errors.Is(e, sql.ErrNoRows) {
				return nil
			}
			return e
		})
		if err != nil {
			s.Log.Error("Email verification failed", "err", err)
			d.Error = "خطای موقت؛ دوباره تلاش کن."
			s.emailShow(w, r, render, d)
			return
		}
		if !ok {
			d.Error = "کد نامعتبر یا منقضی است."
			s.emailShow(w, r, render, d)
			return
		}
		http.SetCookie(w, &http.Cookie{Name: emailSignupCookie, Value: "", Path: "/login/email", MaxAge: -1, HttpOnly: true, Secure: s.Secure, SameSite: http.SameSiteLaxMode})
		if uid == 0 {
			d.Step = "email_login"
			d.Success = "اگر حسابی با این ایمیل وجود دارد، با رمز آن وارد شو."
			s.emailShow(w, r, render, d)
			return
		}
		s.finishLogin(w, r, uid, 0, next, render)
	}
}
func (s *Service) EmailLinkSend(render RecoveryRenderer) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		recoveryNoStore(w)
		u := From(r.Context())
		if u == nil {
			http.Error(w, "Unauthorized", 401)
			return
		}
		email := normalizeEmail(r.FormValue("email"))
		d := RecoveryData{Email: email, EmailAvailable: s.Mailer != nil}
		if s.Mailer == nil || !validEmail(email) || !s.allowPair(r, "email-link", email, 20, 5) {
			d.Error = "ایمیل نامعتبر است یا ارسال در حال حاضر ممکن نیست."
			render(w, r, d)
			return
		}
		if err := s.sendEmailChallenge(r.Context(), "link", email, u.ID, u.AuthEpoch, "", "", ""); err != nil {
			d.Error = "ارسال ایمیل ناموفق بود؛ دوباره تلاش کن."
			render(w, r, d)
			return
		}
		d.EmailPending = true
		d.Success = "کد تأیید به ایمیل ارسال شد."
		render(w, r, d)
	}
}
func (s *Service) EmailLinkVerify(render RecoveryRenderer) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		recoveryNoStore(w)
		u := From(r.Context())
		if u == nil {
			http.Error(w, "Unauthorized", 401)
			return
		}
		email := normalizeEmail(r.FormValue("email"))
		d := RecoveryData{Email: email, EmailPending: true, EmailAvailable: s.Mailer != nil}
		if !validEmail(email) || !s.allowPair(r, "email-link-verify", email, 40, 10) {
			d.Error = "کد نامعتبر یا منقضی است."
			render(w, r, d)
			return
		}
		conflict := errors.New("email occupied")
		missingPassword := errors.New("password required")
		password := r.FormValue("password")
		var newHash string
		if password != "" {
			if msg := ValidatePassword(password); msg != "" {
				d.Error = msg
				render(w, r, d)
				return
			}
			if password != r.FormValue("password2") {
				d.Error = "دو رمز یکسان نیستند."
				render(w, r, d)
				return
			}
			var e error
			newHash, e = HashPassword(password)
			if e != nil {
				http.Error(w, "خطای موقت", 500)
				return
			}
		}
		ok, err := s.consumeEmailChallenge(r.Context(), "link", email, r.FormValue("code"), "", u.ID, u.AuthEpoch, func(ctx context.Context, tx *sql.Tx, _, _ string) error {
			var epoch int64
			var stored sql.NullString
			if e := tx.QueryRowContext(ctx, `SELECT auth_epoch,password_hash FROM users WHERE id=$1 AND is_active AND deleted_at IS NULL FOR UPDATE`, u.ID).Scan(&epoch, &stored); e != nil {
				return e
			}
			if epoch != u.AuthEpoch {
				return conflict
			}
			if (!stored.Valid || stored.String == "") && newHash == "" {
				return missingPassword
			}
			res, e := tx.ExecContext(ctx, `UPDATE users SET email=$1,email_verified_at=now(),password_hash=CASE WHEN COALESCE(password_hash,'')='' THEN $3 ELSE password_hash END WHERE id=$2 AND NOT EXISTS (SELECT 1 FROM users WHERE lower(email)=$1 AND id<>$2 AND deleted_at IS NULL)`, email, u.ID, newHash)
			if e != nil {
				return e
			}
			n, e := res.RowsAffected()
			if e != nil {
				return e
			}
			if n != 1 {
				return conflict
			}
			return nil
		})
		if err != nil || !ok {
			d.Error = "کد نامعتبر یا منقضی است، یا این ایمیل به حساب دیگری تعلق دارد."
			if errors.Is(err, missingPassword) {
				d.Error = "این حساب رمز ندارد؛ برای ورود ایمیلی رمز جدید وارد کن."
			}
			render(w, r, d)
			return
		}
		http.Redirect(w, r, "/app/security?email_saved=1", http.StatusSeeOther)
	}
}
