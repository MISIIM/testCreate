package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"net/http"
	"strconv"
	"strings"
)

// RecoveryData never contains a password or a previously displayed code.
type RecoveryData struct {
	Error          string
	Success        string
	Codes          []string
	Batch          string
	SMS            bool
	SMSSent        bool
	SMSAvailable   bool
	Email          string
	EmailAvailable bool
	CurrentEmail   string
	EmailPending   bool
}

type RecoveryRenderer func(http.ResponseWriter, *http.Request, RecoveryData)

func recoveryNoStore(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store, max-age=0")
	w.Header().Set("Pragma", "no-cache")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Robots-Tag", "noindex, nofollow")
}

func randomRecoveryToken(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func (s *Service) recoveryHash(kind string, uid int64, value string) []byte {
	h := hmac.New(sha256.New, s.Secret)
	for _, part := range []string{"account-recovery", kind, strconv.FormatInt(uid, 10), value} {
		h.Write([]byte{0})
		h.Write([]byte(part))
	}
	return h.Sum(nil)
}

func normalizeRecoveryCode(v string) string {
	return strings.ToLower(strings.ReplaceAll(strings.TrimSpace(v), "-", ""))
}

func (s *Service) RecoverySettings(render RecoveryRenderer) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		recoveryNoStore(w)
		d := RecoveryData{EmailAvailable: s.Mailer != nil}
		if r.URL.Query().Get("email_saved") == "1" {
			d.Success = "ایمیل تأیید و به حساب متصل شد."
		}
		if r.URL.Query().Get("saved") == "1" {
			d.Success = "کدهای جدید فعال شدند؛ کدهای قبلی دیگر معتبر نیستند."
		}
		render(w, r, d)
	}
}

func (s *Service) RecoveryGenerate(render RecoveryRenderer) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		recoveryNoStore(w)
		u := From(r.Context())
		if u == nil {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		if !s.allowPair(r, "recovery-generate", strconv.FormatInt(u.ID, 10), 30, 5) {
			render(w, r, RecoveryData{Error: "تلاش‌های زیاد؛ چند دقیقه بعد دوباره امتحان کن."})
			return
		}
		batch, err := randomRecoveryToken(32)
		if err != nil {
			http.Error(w, "خطای موقت", 500)
			return
		}
		codes := make([]string, 10)
		hashes := make([][]byte, 10)
		for i := range codes {
			raw, e := randomRecoveryToken(16)
			if e != nil {
				http.Error(w, "خطای موقت", 500)
				return
			}
			codes[i] = raw[:8] + "-" + raw[8:16] + "-" + raw[16:24] + "-" + raw[24:]
			hashes[i] = s.recoveryHash("code", u.ID, raw)
		}
		wrong := errors.New("incorrect password or expired session")
		err = s.DB.InPlainTx(r.Context(), func(ctx context.Context, tx *sql.Tx) error {
			var stored sql.NullString
			var epoch int64
			if e := tx.QueryRowContext(ctx, `SELECT password_hash,auth_epoch FROM users WHERE id=$1 AND is_active AND deleted_at IS NULL FOR UPDATE`, u.ID).Scan(&stored, &epoch); e != nil {
				return e
			}
			if epoch != u.AuthEpoch || !stored.Valid || !VerifyPassword(stored.String, r.FormValue("password")) {
				return wrong
			}
			if _, e := tx.ExecContext(ctx, `DELETE FROM account_recovery_codes WHERE user_id=$1 AND NOT active`, u.ID); e != nil {
				return e
			}
			for _, h := range hashes {
				if _, e := tx.ExecContext(ctx, `INSERT INTO account_recovery_codes(user_id,code_hash,batch_hash,expires_at) VALUES($1,$2,$3,now()+interval '30 minutes')`, u.ID, h, s.recoveryHash("batch", u.ID, batch)); e != nil {
					return e
				}
			}
			return nil
		})
		if errors.Is(err, wrong) {
			render(w, r, RecoveryData{Error: "رمز فعلی درست نیست یا نشست منقضی شده است."})
			return
		}
		if err != nil {
			s.Log.Error("Recovery code creation failed", "err", err)
			http.Error(w, "خطای موقت", 500)
			return
		}
		render(w, r, RecoveryData{Codes: codes, Batch: batch})
	}
}

func (s *Service) RecoveryConfirm(render RecoveryRenderer) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		recoveryNoStore(w)
		u := From(r.Context())
		if u == nil {
			http.Error(w, "Unauthorized", 401)
			return
		}
		batch := r.FormValue("batch")
		if len(batch) != 64 || r.FormValue("saved") != "yes" {
			render(w, r, RecoveryData{Error: "ابتدا ذخیره کدها را تأیید کن یا مجموعه جدید بساز."})
			return
		}
		err := s.DB.InPlainTx(r.Context(), func(ctx context.Context, tx *sql.Tx) error {
			var epoch int64
			if e := tx.QueryRowContext(ctx, `SELECT auth_epoch FROM users WHERE id=$1 AND is_active AND deleted_at IS NULL FOR UPDATE`, u.ID).Scan(&epoch); e != nil {
				return e
			}
			if epoch != u.AuthEpoch {
				return sql.ErrNoRows
			}
			h := s.recoveryHash("batch", u.ID, batch)
			var n int
			if e := tx.QueryRowContext(ctx, `SELECT count(*) FROM account_recovery_codes WHERE user_id=$1 AND batch_hash=$2 AND NOT active AND expires_at>now()`, u.ID, h).Scan(&n); e != nil {
				return e
			}
			if n != 10 {
				return sql.ErrNoRows
			}
			if _, e := tx.ExecContext(ctx, `DELETE FROM account_recovery_codes WHERE user_id=$1 AND active`, u.ID); e != nil {
				return e
			}
			_, e := tx.ExecContext(ctx, `UPDATE account_recovery_codes SET active=true,expires_at=NULL WHERE user_id=$1 AND batch_hash=$2 AND NOT active`, u.ID, h)
			return e
		})
		if errors.Is(err, sql.ErrNoRows) {
			render(w, r, RecoveryData{Error: "این مجموعه منقضی یا جایگزین شده است؛ دوباره کد بساز."})
			return
		}
		if err != nil {
			s.Log.Error("Recovery confirmation failed", "err", err)
			http.Error(w, "خطای موقت", 500)
			return
		}
		http.Redirect(w, r, "/app/security?saved=1", http.StatusSeeOther)
	}
}

func (s *Service) RecoveryForm(render RecoveryRenderer) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) { recoveryNoStore(w); render(w, r, RecoveryData{}) }
}

func (s *Service) RecoveryReset(render RecoveryRenderer) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		recoveryNoStore(w)
		identifier := strings.TrimSpace(r.FormValue("mobile"))
		mobile := NormalizeMobile(identifier)
		email := normalizeEmail(identifier)
		// Select exactly one identifier type. Email addresses can contain enough
		// digits to also look like a phone after NormalizeMobile strips text.
		if validEmail(email) {
			mobile = ""
			identifier = email
		} else {
			email = ""
			identifier = mobile
		}
		code := normalizeRecoveryCode(r.FormValue("code"))
		password := r.FormValue("password")
		if msg := ValidatePassword(password); msg != "" {
			render(w, r, RecoveryData{Error: msg})
			return
		}
		if password != r.FormValue("password2") {
			render(w, r, RecoveryData{Error: "دو رمز یکسان نیستند."})
			return
		}
		if (!ValidMobile(mobile) && !validEmail(email)) || !s.allowPair(r, "recovery-reset", identifier, 30, 8) {
			render(w, r, RecoveryData{Error: "اطلاعات نامعتبر است یا تلاش‌ها بیش از حد مجاز است."})
			return
		}
		invalid := errors.New("invalid recovery credentials")
		err := s.DB.InPlainTx(r.Context(), func(ctx context.Context, tx *sql.Tx) error {
			var uid int64
			var actualMobile string
			if e := tx.QueryRowContext(ctx, `SELECT id, COALESCE(mobile,'') FROM users WHERE (mobile=$1 OR (lower(email)=$2 AND email_verified_at IS NOT NULL)) AND is_active AND deleted_at IS NULL FOR UPDATE`, mobile, email).Scan(&uid, &actualMobile); errors.Is(e, sql.ErrNoRows) {
				return invalid
			} else if e != nil {
				return e
			}
			var ok bool
			if e := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM account_recovery_codes WHERE user_id=$1 AND active AND code_hash=$2)`, uid, s.recoveryHash("code", uid, code)).Scan(&ok); e != nil {
				return e
			}
			if !ok {
				return invalid
			}
			hash, e := HashPassword(password)
			if e != nil {
				return e
			}
			return s.finishRecoveryTx(ctx, tx, uid, actualMobile, hash)
		})
		if errors.Is(err, invalid) {
			render(w, r, RecoveryData{Error: "ایمیل، شماره یا کد بازیابی نامعتبر است."})
			return
		}
		if err != nil {
			s.Log.Error("Account recovery failed", "err", err)
			http.Error(w, "خطای موقت", 500)
			return
		}
		clearCookie(w, s.Secure, sessionCookie)
		render(w, r, RecoveryData{Success: "رمز تغییر کرد و همه نشست‌ها و کدهای قبلی باطل شدند. وارد شو و کدهای جدید بساز."})
	}
}

// finishRecoveryTx is called with the user row locked. All recovery methods
// revoke every code, outstanding OTP and session generation atomically.
func (s *Service) finishRecoveryTx(ctx context.Context, tx *sql.Tx, uid int64, mobile, passwordHash string) error {
	if _, err := tx.ExecContext(ctx, `UPDATE users SET password_hash=$1,auth_epoch=auth_epoch+1 WHERE id=$2`, passwordHash, uid); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM account_recovery_codes WHERE user_id=$1`, uid); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM sms_recovery_challenges WHERE user_id=$1`, uid); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `DELETE FROM otp_codes WHERE phone_hash=$1`, hash32(s.Secret, "phone", mobile))
	return err
}
