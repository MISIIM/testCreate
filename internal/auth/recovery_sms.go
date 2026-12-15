package auth

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strings"
)

const smsRecoverySetting = "sms_recovery_enabled"

// SMS recovery is unavailable unless an actual sender is wired in. Development
// OTP exposure is deliberately not sufficient for password recovery.
func (s *Service) SMSRecoveryAvailable(ctx context.Context) bool {
	if !s.OTPEnabled || s.ExposeOTP || s.Sender == nil || s.DB == nil {
		return false
	}
	value, err := s.DB.Setting(ctx, smsRecoverySetting)
	return err == nil && value == "true"
}

// Check the live setting inside security-sensitive transactions as well. The
// shared lock serializes a concurrent administrator disabling the feature.
func smsRecoveryEnabledTx(ctx context.Context, tx *sql.Tx) (bool, error) {
	var value string
	err := tx.QueryRowContext(ctx, `SELECT value FROM key_value_settings WHERE key=$1 FOR SHARE`, smsRecoverySetting).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return value == "true", err
}

func (s *Service) SMSRecoveryForm(render RecoveryRenderer) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		recoveryNoStore(w)
		if !s.SMSRecoveryAvailable(r.Context()) {
			http.Error(w, "بازیابی پیامکی در دسترس نیست.", http.StatusServiceUnavailable)
			return
		}
		render(w, r, RecoveryData{SMS: true})
	}
}

func (s *Service) SMSRecoverySend(render RecoveryRenderer) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		recoveryNoStore(w)
		if !s.SMSRecoveryAvailable(r.Context()) {
			http.Error(w, "بازیابی پیامکی در دسترس نیست.", http.StatusServiceUnavailable)
			return
		}
		mobile := NormalizeMobile(r.FormValue("mobile"))
		// The same response is used for unknown, unverified and eligible accounts.
		result := RecoveryData{SMS: true, SMSSent: true, Success: "اگر شماره واجد شرایط باشد، کد بازیابی ارسال می‌شود."}
		if !ValidMobile(mobile) || !s.allowPair(r, "sms-recovery-send", mobile, 20, 4) {
			render(w, r, result)
			return
		}
		code, err := numericCode(6)
		if err != nil {
			http.Error(w, "خطای موقت", 500)
			return
		}
		delivery := make([]byte, 16)
		if _, err = rand.Read(delivery); err != nil {
			http.Error(w, "خطای موقت", 500)
			return
		}
		var uid, epoch int64
		err = s.DB.InPlainTx(r.Context(), func(ctx context.Context, tx *sql.Tx) error {
			enabled, e := smsRecoveryEnabledTx(ctx, tx)
			if e != nil {
				return e
			}
			if !enabled {
				return sql.ErrNoRows
			}
			e = tx.QueryRowContext(ctx, `SELECT id,auth_epoch FROM users WHERE mobile=$1 AND is_active AND deleted_at IS NULL AND recovery_verified_mobile=mobile FOR UPDATE`, mobile).Scan(&uid, &epoch)
			if e != nil {
				return e
			}
			_, e = tx.ExecContext(ctx, `INSERT INTO sms_recovery_challenges(user_id,code_hash,delivery_id,auth_epoch,expires_at)
    VALUES($1,$2,$3,$4,now()+interval '3 minutes') ON CONFLICT(user_id) DO UPDATE SET
    code_hash=EXCLUDED.code_hash,delivery_id=EXCLUDED.delivery_id,auth_epoch=EXCLUDED.auth_epoch,
    expires_at=EXCLUDED.expires_at,attempts=0,pending=true`, uid, s.recoveryHash("sms", uid, code), delivery, epoch)
			return e
		})
		if err != nil {
			if !errors.Is(err, sql.ErrNoRows) {
				s.Log.Error("SMS recovery challenge creation failed", "err", err)
			}
			render(w, r, result)
			return
		}
		// Sender errors may contain sensitive provider data and must not be logged.
		err = s.Sender.Send(r.Context(), mobile, fmt.Sprintf("OmegaForm\nکد بازیابی رمز: %s\nاعتبار: ۳ دقیقه", code))
		if err != nil {
			_ = s.DB.InPlainTx(r.Context(), func(ctx context.Context, tx *sql.Tx) error {
				_, e := tx.ExecContext(ctx, `DELETE FROM sms_recovery_challenges WHERE user_id=$1 AND delivery_id=$2`, uid, delivery)
				return e
			})
			render(w, r, result)
			return
		}
		// A reset, a newer request, or disabling the feature invalidates this send.
		err = s.DB.InPlainTx(r.Context(), func(ctx context.Context, tx *sql.Tx) error {
			enabled, e := smsRecoveryEnabledTx(ctx, tx)
			if e != nil {
				return e
			}
			if !enabled {
				return nil
			}
			_, e = tx.ExecContext(ctx, `UPDATE sms_recovery_challenges c SET pending=false FROM users u WHERE c.user_id=$1 AND c.delivery_id=$2 AND u.id=c.user_id AND u.auth_epoch=c.auth_epoch AND u.is_active AND u.deleted_at IS NULL AND u.recovery_verified_mobile=u.mobile`, uid, delivery)
			return e
		})
		if err != nil {
			s.Log.Error("SMS recovery delivery finalization failed", "err", err)
		}
		render(w, r, result)
	}
}

func (s *Service) SMSRecoveryReset(render RecoveryRenderer) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		recoveryNoStore(w)
		if !s.SMSRecoveryAvailable(r.Context()) {
			http.Error(w, "بازیابی پیامکی در دسترس نیست.", http.StatusServiceUnavailable)
			return
		}
		mobile := NormalizeMobile(r.FormValue("mobile"))
		code := strings.TrimSpace(r.FormValue("code"))
		password := r.FormValue("password")
		fail := func(msg string) { render(w, r, RecoveryData{SMS: true, SMSSent: true, Error: msg}) }
		if msg := ValidatePassword(password); msg != "" {
			fail(msg)
			return
		}
		if password != r.FormValue("password2") {
			fail("دو رمز یکسان نیستند.")
			return
		}
		if !ValidMobile(mobile) || !s.allowPair(r, "sms-recovery-reset", mobile, 30, 8) {
			fail("اطلاعات نامعتبر است یا تلاش‌ها بیش از حد مجاز است.")
			return
		}
		codeValid := len(code) == 6
		for _, c := range code {
			if c < '0' || c > '9' {
				codeValid = false
			}
		}
		var success bool
		err := s.DB.InPlainTx(r.Context(), func(ctx context.Context, tx *sql.Tx) error {
			enabled, e := smsRecoveryEnabledTx(ctx, tx)
			if e != nil {
				return e
			}
			if !enabled {
				return nil
			}
			var uid, epoch int64
			e = tx.QueryRowContext(ctx, `SELECT id,auth_epoch FROM users WHERE mobile=$1 AND is_active AND deleted_at IS NULL AND recovery_verified_mobile=mobile FOR UPDATE`, mobile).Scan(&uid, &epoch)
			if errors.Is(e, sql.ErrNoRows) {
				return nil
			}
			if e != nil {
				return e
			}
			var hash []byte
			var tries int
			var valid bool
			var challengeEpoch int64
			e = tx.QueryRowContext(ctx, `SELECT code_hash,attempts,NOT pending AND expires_at>now(),auth_epoch FROM sms_recovery_challenges WHERE user_id=$1 FOR UPDATE`, uid).Scan(&hash, &tries, &valid, &challengeEpoch)
			if errors.Is(e, sql.ErrNoRows) {
				return nil
			}
			if e != nil {
				return e
			}
			if !valid || tries >= otpMaxTries || challengeEpoch != epoch {
				return nil
			}
			if !codeValid || !equalBytes(hash, s.recoveryHash("sms", uid, code)) {
				_, e = tx.ExecContext(ctx, `UPDATE sms_recovery_challenges SET attempts=attempts+1 WHERE user_id=$1`, uid)
				return e
			}
			newHash, e := HashPassword(password)
			if e != nil {
				return e
			}
			if e = s.finishRecoveryTx(ctx, tx, uid, mobile, newHash); e != nil {
				return e
			}
			success = true
			return nil
		})
		if err != nil {
			s.Log.Error("SMS recovery failed", "err", err)
			http.Error(w, "خطای موقت", 500)
			return
		}
		if !success {
			fail("شماره یا کد بازیابی نامعتبر است.")
			return
		}
		clearCookie(w, s.Secure, sessionCookie)
		render(w, r, RecoveryData{SMS: true, Success: "رمز تغییر کرد و همه نشست‌ها و کدهای قبلی باطل شدند. وارد شو و کدهای جدید بساز."})
	}
}
