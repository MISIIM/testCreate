package auth

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func recoveryFixture(t *testing.T) (*Service, *User) {
	t.Helper()
	s := testService(t)
	var xid int64
	if err := s.DB.SQL().QueryRow(`SELECT txid_current()`).Scan(&xid); err != nil {
		t.Fatal(err)
	}
	mobile := fmt.Sprintf("09%09d", xid%1000000000)
	password, err := HashPassword("original-password")
	if err != nil {
		t.Fatal(err)
	}
	var uid int64
	if err = s.DB.SQL().QueryRow(`INSERT INTO users(full_name,mobile,password_hash) VALUES('Recovery test',$1,$2) RETURNING id`, mobile, password).Scan(&uid); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.DB.SQL().Exec(`DELETE FROM users WHERE id=$1`, uid) })
	return s, &User{ID: uid, Mobile: mobile}
}

func recoveryPost(h http.HandlerFunc, u *User, form url.Values) (*httptest.ResponseRecorder, RecoveryData) {
	r := httptest.NewRequest("POST", "/test", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if u != nil {
		r = r.WithContext(WithUser(r.Context(), u))
	}
	w := httptest.NewRecorder()
	var d RecoveryData
	_ = d
	h(w, r)
	return w, d
}

func captureRecovery(run func(RecoveryRenderer) http.HandlerFunc, u *User, form url.Values) (*httptest.ResponseRecorder, RecoveryData) {
	var data RecoveryData
	render := func(_ http.ResponseWriter, _ *http.Request, d RecoveryData) { data = d }
	w, _ := recoveryPost(run(render), u, form)
	return w, data
}

func TestRecoveryGenerationConfirmationResetAndSessions(t *testing.T) {
	s, u := recoveryFixture(t)
	ctx := context.Background()
	_, bad := captureRecovery(s.RecoveryGenerate, u, url.Values{"password": {"wrong"}})
	if bad.Error == "" || len(bad.Codes) != 0 {
		t.Fatal("wrong password generated codes")
	}
	w, first := captureRecovery(s.RecoveryGenerate, u, url.Values{"password": {"original-password"}})
	if len(first.Codes) != 10 || first.Batch == "" || w.Header().Get("Cache-Control") == "" {
		t.Fatalf("generation failed: %d %q", len(first.Codes), first.Error)
	}
	var count int
	if err := s.DB.SQL().QueryRow(`SELECT count(*) FROM account_recovery_codes WHERE user_id=$1 AND active`, u.ID).Scan(&count); err != nil || count != 0 {
		t.Fatalf("pending codes active: %d %v", count, err)
	}
	_, pending := captureRecovery(s.RecoveryReset, nil, url.Values{"mobile": {u.Mobile}, "code": {first.Codes[0]}, "password": {"new-password"}, "password2": {"new-password"}})
	if pending.Error == "" {
		t.Fatal("unconfirmed code accepted")
	}
	w, _ = captureRecovery(s.RecoveryConfirm, u, url.Values{"batch": {first.Batch}, "saved": {"yes"}})
	if w.Code != http.StatusSeeOther {
		t.Fatalf("confirmation failed: %d", w.Code)
	}
	_, second := captureRecovery(s.RecoveryGenerate, u, url.Values{"password": {"original-password"}})
	if len(second.Codes) != 10 {
		t.Fatal("second generation failed")
	}
	if err := s.DB.SQL().QueryRow(`SELECT count(*) FROM account_recovery_codes WHERE user_id=$1 AND active`, u.ID).Scan(&count); err != nil || count != 10 {
		t.Fatalf("old codes lost before confirm: %d %v", count, err)
	}
	// A second confirmation replaces the entire previous set.
	w, _ = captureRecovery(s.RecoveryConfirm, u, url.Values{"batch": {second.Batch}, "saved": {"yes"}})
	if w.Code != http.StatusSeeOther {
		t.Fatal("replacement confirmation failed")
	}
	_, old := captureRecovery(s.RecoveryReset, nil, url.Values{"mobile": {u.Mobile}, "code": {first.Codes[0]}, "password": {"new-password"}, "password2": {"new-password"}})
	if old.Error == "" {
		t.Fatal("replaced code accepted")
	}
	sw := httptest.NewRecorder()
	if err := s.Login(ctx, sw, u); err != nil {
		t.Fatal(err)
	}
	var token string
	for _, c := range sw.Result().Cookies() {
		if c.Name == sessionCookie {
			token = c.Value
		}
	}
	if token == "" {
		t.Fatal("session missing")
	}
	t.Cleanup(func() { s.DB.SQL().Exec(`DELETE FROM sessions WHERE token=$1`, sessionTokenHash(token)) })
	if loaded, err := s.load(ctx, token); err != nil || loaded == nil {
		t.Fatalf("session invalid before reset: %v", err)
	}
	// Sessions created before the upgrade have no epoch and remain valid
	// until a reset increments it.
	legacyToken := fmt.Sprintf("legacy-recovery-test-%d", u.ID)
	legacyPayload := fmt.Sprintf(`{"uid":%d,"tid":0}`, u.ID)
	if _, err := s.DB.SQL().Exec(`INSERT INTO sessions(token,data,expiry) VALUES($1,$2,now()+interval '1 day')`, legacyToken, []byte(legacyPayload)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.DB.SQL().Exec(`DELETE FROM sessions WHERE token=$1`, legacyToken) })
	if loaded, err := s.load(ctx, legacyToken); err != nil || loaded == nil {
		t.Fatalf("legacy session invalid before reset: %v", err)
	}
	// Two concurrent uses of the same recovery code must have one winner.
	var wins atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, d := captureRecovery(s.RecoveryReset, nil, url.Values{"mobile": {u.Mobile}, "code": {second.Codes[0]}, "password": {"new-password"}, "password2": {"new-password"}})
			if d.Success != "" {
				wins.Add(1)
			}
		}()
	}
	wg.Wait()
	if wins.Load() != 1 {
		t.Fatalf("concurrent resets won %d times", wins.Load())
	}
	if loaded, err := s.load(ctx, token); err != nil || loaded != nil {
		t.Fatalf("old session valid after reset: %v %v", loaded, err)
	}
	if loaded, err := s.load(ctx, legacyToken); err != nil || loaded != nil {
		t.Fatalf("legacy session valid after reset: %v %v", loaded, err)
	}
	if err := s.Login(ctx, httptest.NewRecorder(), u); err == nil {
		t.Fatal("stale authentication created session")
	}
	var password string
	if err := s.DB.SQL().QueryRow(`SELECT password_hash FROM users WHERE id=$1`, u.ID).Scan(&password); err != nil || !VerifyPassword(password, "new-password") {
		t.Fatal("new password not stored")
	}
	if err := s.DB.SQL().QueryRow(`SELECT count(*) FROM account_recovery_codes WHERE user_id=$1`, u.ID).Scan(&count); err != nil || count != 0 {
		t.Fatal("recovery codes survived reset")
	}
}

func TestRecoveryLoginResetRace(t *testing.T) {
	s, u := recoveryFixture(t)
	ctx := context.Background()
	tx, err := s.DB.SQL().BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	var id int64
	if err = tx.QueryRow(`SELECT id FROM users WHERE id=$1 FOR UPDATE`, u.ID).Scan(&id); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- s.Login(ctx, httptest.NewRecorder(), u) }()
	if _, err = tx.Exec(`UPDATE users SET auth_epoch=auth_epoch+1 WHERE id=$1`, u.ID); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err = <-done; err == nil {
		t.Fatal("login authenticated before reset survived reset")
	}
}

func TestSMSRecoveryRequiresVerifiedPhoneAndRealSender(t *testing.T) {
	s, u := recoveryFixture(t)
	ctx := context.Background()
	var old sql.NullString
	_ = s.DB.SQL().QueryRow(`SELECT value FROM key_value_settings WHERE key='sms_recovery_enabled'`).Scan(&old)
	t.Cleanup(func() {
		if old.Valid {
			s.DB.SQL().Exec(`UPDATE key_value_settings SET value=$1 WHERE key='sms_recovery_enabled'`, old.String)
		} else {
			s.DB.SQL().Exec(`DELETE FROM key_value_settings WHERE key='sms_recovery_enabled'`)
		}
	})
	if _, err := s.DB.SQL().Exec(`INSERT INTO key_value_settings(key,value) VALUES('sms_recovery_enabled','true') ON CONFLICT(key) DO UPDATE SET value='true'`); err != nil {
		t.Fatal(err)
	}
	s.OTPEnabled = true
	s.ExposeOTP = true
	if s.SMSRecoveryAvailable(ctx) {
		t.Fatal("development exposure enabled SMS recovery")
	}
	sender := &testSender{}
	s.Sender = sender
	if s.SMSRecoveryAvailable(ctx) {
		t.Fatal("development code exposure enabled SMS recovery")
	}
	s.ExposeOTP = false
	if !s.SMSRecoveryAvailable(ctx) {
		t.Fatal("configured sender unavailable")
	}
	// Historical flags are untrusted and must not enable recovery.
	if _, err := s.DB.SQL().Exec(`UPDATE users SET mobile_verified_at=now() WHERE id=$1`, u.ID); err != nil {
		t.Fatal(err)
	}
	_, d := captureRecovery(s.SMSRecoverySend, nil, url.Values{"mobile": {u.Mobile}})
	if sender.code != "" || !d.SMSSent {
		t.Fatal("unverified phone received recovery code")
	}
	if _, err := s.DB.SQL().Exec(`UPDATE users SET mobile_verified_at=now(), recovery_verified_mobile=mobile WHERE id=$1`, u.ID); err != nil {
		t.Fatal(err)
	}
	_, d = captureRecovery(s.SMSRecoverySend, nil, url.Values{"mobile": {u.Mobile}})
	code := regexp.MustCompile(`\b[0-9]{6}\b`).FindString(sender.code)
	if code == "" || !d.SMSSent {
		t.Fatal("verified phone did not receive code")
	}
	_, wrong := captureRecovery(s.SMSRecoveryReset, nil, url.Values{"mobile": {u.Mobile}, "code": {"000000x"}, "password": {"new-password"}, "password2": {"new-password"}})
	if wrong.Error == "" {
		t.Fatal("wrong SMS code accepted")
	}
	_, ok := captureRecovery(s.SMSRecoveryReset, nil, url.Values{"mobile": {u.Mobile}, "code": {code}, "password": {"new-password"}, "password2": {"new-password"}})
	if ok.Success == "" {
		t.Fatalf("SMS recovery failed: %s", ok.Error)
	}
	_, again := captureRecovery(s.SMSRecoveryReset, nil, url.Values{"mobile": {u.Mobile}, "code": {code}, "password": {"another-password"}, "password2": {"another-password"}})
	if again.Error == "" {
		t.Fatal("SMS code replayed")
	}
	if _, err := s.DB.SQL().Exec(`UPDATE key_value_settings SET value='false' WHERE key='sms_recovery_enabled'`); err != nil {
		t.Fatal(err)
	}
	if s.SMSRecoveryAvailable(ctx) {
		t.Fatal("disabled SMS recovery available")
	}
}

func TestSMSSendCannotSurviveConcurrentBackupReset(t *testing.T) {
	s, u := recoveryFixture(t)
	var old sql.NullString
	_ = s.DB.SQL().QueryRow(`SELECT value FROM key_value_settings WHERE key='sms_recovery_enabled'`).Scan(&old)
	t.Cleanup(func() {
		if old.Valid {
			s.DB.SQL().Exec(`UPDATE key_value_settings SET value=$1 WHERE key='sms_recovery_enabled'`, old.String)
		} else {
			s.DB.SQL().Exec(`DELETE FROM key_value_settings WHERE key='sms_recovery_enabled'`)
		}
	})
	if _, err := s.DB.SQL().Exec(`INSERT INTO key_value_settings(key,value) VALUES('sms_recovery_enabled','true') ON CONFLICT(key) DO UPDATE SET value='true'`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.SQL().Exec(`UPDATE users SET mobile_verified_at=now(), recovery_verified_mobile=mobile WHERE id=$1`, u.ID); err != nil {
		t.Fatal(err)
	}
	_, d := captureRecovery(s.RecoveryGenerate, u, url.Values{"password": {"original-password"}})
	w, _ := captureRecovery(s.RecoveryConfirm, u, url.Values{"batch": {d.Batch}, "saved": {"yes"}})
	if w.Code != http.StatusSeeOther {
		t.Fatal("recovery code confirmation failed")
	}
	sender := &orderedSender{entered: make(chan struct{}), release: make(chan struct{})}
	s.OTPEnabled = true
	s.Sender = sender
	done := make(chan struct{})
	go func() { defer close(done); captureRecovery(s.SMSRecoverySend, nil, url.Values{"mobile": {u.Mobile}}) }()
	<-sender.entered
	_, reset := captureRecovery(s.RecoveryReset, nil, url.Values{"mobile": {u.Mobile}, "code": {d.Codes[0]}, "password": {"new-password"}, "password2": {"new-password"}})
	if reset.Success == "" {
		t.Fatalf("reset failed: %s", reset.Error)
	}
	close(sender.release)
	<-done
	var n int
	if err := s.DB.SQL().QueryRow(`SELECT count(*) FROM sms_recovery_challenges WHERE user_id=$1`, u.ID).Scan(&n); err != nil || n != 0 {
		t.Fatalf("stale SMS challenge survived reset: %d %v", n, err)
	}
}

func TestRealDeliveredOTPRecordsRecoveryVerification(t *testing.T) {
	s, u := recoveryFixture(t)
	s.OTPEnabled = true
	s.Sender = &testSender{}
	t.Cleanup(func() { s.DB.SQL().Exec(`DELETE FROM tenants WHERE owner_user_id=$1`, u.ID) })
	code, err := s.SendOTP(context.Background(), u.Mobile)
	if err != nil {
		t.Fatal(err)
	}
	render := func(_ http.ResponseWriter, _ *http.Request, _, _ string, _ any, _ string) {}
	form := url.Values{"mobile": {u.Mobile}, "code": {code}}
	r := httptest.NewRequest("POST", "/login/verify", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	s.LoginVerify(render)(w, r)
	if w.Code != http.StatusSeeOther {
		t.Fatalf("OTP login failed: %d", w.Code)
	}
	for _, c := range w.Result().Cookies() {
		if c.Name == sessionCookie {
			token := c.Value
			t.Cleanup(func() { s.DB.SQL().Exec(`DELETE FROM sessions WHERE token=$1`, sessionTokenHash(token)) })
		}
	}
	var verified sql.NullString
	if err = s.DB.SQL().QueryRow(`SELECT recovery_verified_mobile FROM users WHERE id=$1`, u.ID).Scan(&verified); err != nil || !verified.Valid || verified.String != u.Mobile {
		t.Fatalf("recovery verification not recorded: %v %v", verified, err)
	}
}
