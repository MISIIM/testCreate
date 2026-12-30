package auth

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/misiim/omegaform/internal/db"
)

func testService(t *testing.T) *Service {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	d, err := db.Open(dsn, 20, 4, "exam_app")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	secret := []byte(fmt.Sprintf("test-secret-%s-%d", t.Name(), time.Now().UnixNano()))
	return New(d, slog.New(slog.NewTextHandler(io.Discard, nil)), secret, false)
}

type testSender struct {
	err  error
	code string
}

func (s *testSender) Send(_ context.Context, _ string, text string) error {
	s.code = text
	return s.err
}

func TestOTPDisabledEndpointsAndTrustedProxies(t *testing.T) {
	s := New(nil, slog.New(slog.NewTextHandler(io.Discard, nil)), []byte("secret"), false)
	renderer := func(http.ResponseWriter, *http.Request, string, string, any, string) {
		t.Error("disabled endpoint rendered OTP form")
	}
	for _, h := range []http.HandlerFunc{s.LoginSend(renderer), s.LoginVerify(renderer)} {
		w := httptest.NewRecorder()
		h(w, httptest.NewRequest("POST", "/login/code", nil))
		if w.Code != http.StatusForbidden {
			t.Fatalf("disabled endpoint: %d", w.Code)
		}
	}
	if err := s.SetTrustedProxyCIDRs("127.0.0.1/32, 10.0.0.0/8,::1/128"); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ peer, xff, want string }{
		{"198.51.100.4:123", "203.0.113.7", "198.51.100.4"},
		{"127.0.0.1:1", "203.0.113.9, 198.51.100.5, 10.0.0.3", "198.51.100.5"},
		{"127.0.0.1:1", "invalid, 10.0.0.3", "127.0.0.1"},
		{"[::1]:1", "203.0.113.8", "203.0.113.8"},
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = tc.peer
		r.Header.Set("X-Forwarded-For", tc.xff)
		if got := s.clientIP(r); got != tc.want {
			t.Errorf("%s %s: %s != %s", tc.peer, tc.xff, got, tc.want)
		}
	}
	if err := s.SetTrustedProxyCIDRs("bad"); err == nil {
		t.Fatal("invalid proxy accepted")
	}
}

func TestOTPAtomicConsumptionFailureAndExpiry(t *testing.T) {
	s := testService(t)
	s.OTPEnabled = true
	s.ExposeOTP = true
	ctx := context.Background()
	phone := "09111111111"
	hash := hash32(s.Secret, "phone", phone)
	t.Cleanup(func() { s.DB.SQL().Exec(`DELETE FROM otp_codes WHERE phone_hash=$1`, hash) })
	code, err := s.SendOTP(ctx, phone)
	if err != nil {
		t.Fatal(err)
	}
	var won atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 15; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ok, _, e := s.VerifyOTP(ctx, phone, code)
			if e != nil {
				t.Error(e)
			}
			if ok {
				won.Add(1)
			}
		}()
	}
	wg.Wait()
	if won.Load() != 1 {
		t.Fatalf("OTP accepted %d times", won.Load())
	}
	code, err = s.SendOTP(ctx, phone)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		wrong := "000000"
		if code == wrong {
			wrong = "111111"
		}
		if ok, _, e := s.VerifyOTP(ctx, phone, wrong); ok || e != nil {
			t.Fatalf("wrong code: %v %v", ok, e)
		}
	}
	if ok, _, e := s.VerifyOTP(ctx, phone, code); ok || e != nil {
		t.Fatalf("attempt limit: %v %v", ok, e)
	}
	code, err = s.SendOTP(ctx, phone)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.DB.SQL().Exec(`UPDATE otp_codes SET expires_at=now()-interval '1 second' WHERE phone_hash=$1`, hash); err != nil {
		t.Fatal(err)
	}
	if ok, _, e := s.VerifyOTP(ctx, phone, code); ok || e != nil {
		t.Fatalf("expired: %v %v", ok, e)
	}
	sender := &testSender{err: errors.New("sensitive provider error")}
	s.Sender = sender
	s.ExposeOTP = false
	if code, err = s.SendOTP(ctx, phone); err == nil || code != "" {
		t.Fatal("failed SMS reported success")
	}
	var active int
	if err = s.DB.SQL().QueryRow(`SELECT count(*) FROM otp_codes WHERE phone_hash=$1 AND NOT delivery_pending`, hash).Scan(&active); err != nil || active != 0 {
		t.Fatalf("active failed OTP: %d %v", active, err)
	}
	if strings.Contains(fmt.Sprint(err), "sensitive") {
		t.Fatal("provider error leaked")
	}
}

func TestSharedThrottlePersistsAcrossServices(t *testing.T) {
	s := testService(t)
	other := New(s.DB, s.Log, s.Secret, false)
	ctx := context.Background()
	identity := fmt.Sprintf("fixture-%d", time.Now().UnixNano())
	for i := 0; i < 3; i++ {
		ok, e := s.allowDB(ctx, "test", identity, 3, time.Minute)
		if e != nil || !ok {
			t.Fatalf("allowed %d: %v %v", i, ok, e)
		}
	}
	if ok, e := other.allowDB(ctx, "test", identity, 3, time.Minute); e != nil || ok {
		t.Fatalf("shared limit: %v %v", ok, e)
	}
	// Multiple concurrent workers cannot all pass the same shared window.
	var wins atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ok, e := other.allowDB(ctx, "concurrent", identity, 5, time.Minute)
			if e != nil {
				t.Error(e)
			}
			if ok {
				wins.Add(1)
			}
		}()
	}
	wg.Wait()
	if wins.Load() != 5 {
		t.Fatalf("concurrent limit allowed %d", wins.Load())
	}
}

func TestSignupCannotClaimExistingOrSuperPhone(t *testing.T) {
	s := testService(t)
	var xid int64
	if e := s.DB.SQL().QueryRow(`SELECT txid_current()`).Scan(&xid); e != nil {
		t.Fatal(e)
	}
	phone := fmt.Sprintf("09%09d", xid%1000000000)
	reserved := fmt.Sprintf("09%09d", (xid+1)%1000000000)
	var uid int64
	if e := s.DB.SQL().QueryRow(`INSERT INTO users(full_name,mobile,password_hash) VALUES ('fixture',$1,NULL) RETURNING id`, phone).Scan(&uid); e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { s.DB.SQL().Exec(`DELETE FROM users WHERE id=$1`, uid) })
	s.SuperPhone = reserved
	renderer := func(w http.ResponseWriter, _ *http.Request, _, _ string, data any, _ string) {
		d := data.(LoginData)
		fmt.Fprint(w, d.Error)
	}
	post := func(number string) *httptest.ResponseRecorder {
		v := url.Values{"mobile": {number}, "password": {"secure-password"}, "password2": {"secure-password"}, "full_name": {"Person"}}
		r := httptest.NewRequest("POST", "/login/new", strings.NewReader(v.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		s.PasswordCreate(renderer)(w, r)
		return w
	}
	if w := post(phone); !strings.Contains(w.Body.String(), "از قبل حساب دارد") {
		t.Fatalf("existing account accepted: %s", w.Body.String())
	}
	var stored sql.NullString
	if e := s.DB.SQL().QueryRow(`SELECT password_hash FROM users WHERE id=$1`, uid).Scan(&stored); e != nil || stored.Valid {
		t.Fatalf("existing password overwritten: %v %v", stored, e)
	}
	if w := post(reserved); !strings.Contains(w.Body.String(), "مدیر سامانه") {
		t.Fatalf("reserved phone accepted: %s", w.Body.String())
	}
}

func TestConcurrentSignupCreatesOneAccountAndPreservesPassword(t *testing.T) {
	s := testService(t)
	s.OTPEnabled, s.ExposeOTP = true, true
	var xid int64
	if e := s.DB.SQL().QueryRow(`SELECT txid_current()`).Scan(&xid); e != nil {
		t.Fatal(e)
	}
	phone := fmt.Sprintf("08%09d", xid%1000000000)
	phone = "09" + phone[2:]
	t.Cleanup(func() {
		s.DB.SQL().Exec(`DELETE FROM tenants WHERE owner_user_id IN (SELECT id FROM users WHERE mobile=$1)`, phone)
		s.DB.SQL().Exec(`DELETE FROM users WHERE mobile=$1`, phone)
	})
	renderer := func(w http.ResponseWriter, _ *http.Request, _, _ string, data any, _ string) {
		fmt.Fprint(w, data.(LoginData).Error)
	}
	var wins atomic.Int32
	var wg sync.WaitGroup
	for _, pw := range []string{"first-password", "second-password"} {
		wg.Add(1)
		go func(pw string) {
			defer wg.Done()
			v := url.Values{"mobile": {phone}, "password": {pw}, "password2": {pw}, "full_name": {"Person"}}
			r := httptest.NewRequest("POST", "/login/new", strings.NewReader(v.Encode()))
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			w := httptest.NewRecorder()
			s.PasswordCreate(renderer)(w, r)
			if w.Code == http.StatusSeeOther {
				wins.Add(1)
			}
		}(pw)
	}
	wg.Wait()
	if wins.Load() != 1 {
		t.Fatalf("concurrent signups succeeded %d times", wins.Load())
	}
	var hash string
	var verified sql.NullTime
	if e := s.DB.SQL().QueryRow(`SELECT password_hash,mobile_verified_at FROM users WHERE mobile=$1`, phone).Scan(&hash, &verified); e != nil {
		t.Fatal(e)
	}
	if verified.Valid {
		t.Fatal("unverified signup marked verified")
	}
	first := VerifyPassword(hash, "first-password")
	if first == VerifyPassword(hash, "second-password") {
		t.Fatal("unexpected resulting password")
	}
	password := "second-password"
	if first {
		password = "first-password"
	}
	v := url.Values{"mobile": {phone}, "password": {password}}
	r := httptest.NewRequest("POST", "/login", strings.NewReader(v.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	s.PasswordLogin(renderer)(w, r)
	if w.Code != http.StatusSeeOther {
		t.Fatalf("existing password login failed: %d %s", w.Code, w.Body.String())
	}
	if e := s.DB.SQL().QueryRow(`SELECT mobile_verified_at FROM users WHERE mobile=$1`, phone).Scan(&verified); e != nil || verified.Valid {
		t.Fatalf("password login marked phone verified: %v %v", verified, e)
	}
}

func TestDevelopmentOTPLoginVerifiesNumberAndConsumesCode(t *testing.T) {
	s := testService(t)
	s.OTPEnabled = true
	s.ExposeOTP = true
	var xid int64
	if err := s.DB.SQL().QueryRow(`SELECT txid_current()`).Scan(&xid); err != nil {
		t.Fatal(err)
	}
	phone := fmt.Sprintf("09%09d", xid%1000000000)
	t.Cleanup(func() {
		s.DB.SQL().Exec(`DELETE FROM tenants WHERE owner_user_id IN (SELECT id FROM users WHERE mobile=$1)`, phone)
		s.DB.SQL().Exec(`DELETE FROM users WHERE mobile=$1`, phone)
		s.DB.SQL().Exec(`DELETE FROM otp_codes WHERE phone_hash=$1`, hash32(s.Secret, "phone", phone))
	})
	code, err := s.SendOTP(context.Background(), phone)
	if err != nil {
		t.Fatal(err)
	}
	renderer := func(w http.ResponseWriter, _ *http.Request, _, _ string, data any, _ string) {
		fmt.Fprint(w, data.(LoginData).Error)
	}
	v := url.Values{"mobile": {phone}, "code": {code}}
	req := httptest.NewRequest("POST", "/login/verify", strings.NewReader(v.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	s.LoginVerify(renderer)(w, req)
	if w.Code != http.StatusSeeOther {
		t.Fatalf("OTP login failed: %d %s", w.Code, w.Body.String())
	}
	for _, cookie := range w.Result().Cookies() {
		if cookie.Name == sessionCookie {
			defer s.DB.SQL().Exec(`DELETE FROM sessions WHERE token=$1`, sessionTokenHash(cookie.Value))
		}
	}
	var verified sql.NullTime
	if err = s.DB.SQL().QueryRow(`SELECT mobile_verified_at FROM users WHERE mobile=$1`, phone).Scan(&verified); err != nil || !verified.Valid {
		t.Fatalf("verified mobile missing: %v %v", verified, err)
	}
	var recoveryVerified sql.NullString
	if err = s.DB.SQL().QueryRow(`SELECT recovery_verified_mobile FROM users WHERE mobile=$1`, phone).Scan(&recoveryVerified); err != nil || recoveryVerified.Valid {
		t.Fatalf("development OTP authorized recovery: %v %v", recoveryVerified, err)
	}
	if ok, _, err := s.VerifyOTP(context.Background(), phone, code); ok || err != nil {
		t.Fatalf("OTP replay accepted: %v %v", ok, err)
	}
}
