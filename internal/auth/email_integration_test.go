package auth

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

type emailTestSender struct {
	mu   sync.Mutex
	code string
	fail bool
}

func (m *emailTestSender) SendCode(_ context.Context, _, code string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.code = code
	if m.fail {
		return fmt.Errorf("delivery failed")
	}
	return nil
}
func (m *emailTestSender) last() string { m.mu.Lock(); defer m.mu.Unlock(); return m.code }
func emailPost(h http.HandlerFunc, v url.Values, c *http.Cookie, u *User) (*httptest.ResponseRecorder, LoginData) {
	r := httptest.NewRequest("POST", "/login/email/test", strings.NewReader(v.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if c != nil {
		r.AddCookie(c)
	}
	if u != nil {
		r = r.WithContext(WithUser(r.Context(), u))
	}
	w := httptest.NewRecorder()
	h(w, r)
	return w, LoginData{}
}
func TestEmailSignupAndLogin(t *testing.T) {
	s := testService(t)
	mailer := &emailTestSender{}
	s.Mailer = mailer
	var xid int64
	if err := s.DB.SQL().QueryRow(`SELECT txid_current()`).Scan(&xid); err != nil {
		t.Fatal(err)
	}
	email := fmt.Sprintf("signup-%d@example.com", xid)
	t.Cleanup(func() {
		s.DB.SQL().Exec(`DELETE FROM tenants WHERE owner_user_id IN (SELECT id FROM users WHERE email=$1)`, email)
		s.DB.SQL().Exec(`DELETE FROM users WHERE email=$1`, email)
		s.DB.SQL().Exec(`DELETE FROM email_auth_challenges WHERE email=$1`, email)
	})
	var d LoginData
	render := func(_ http.ResponseWriter, _ *http.Request, _, _ string, data any, _ string) { d = data.(LoginData) }
	signup := url.Values{"email": {email}, "full_name": {"Tester"}, "password": {"correct-password"}, "password2": {"correct-password"}}
	w, _ := emailPost(s.EmailSignup(render), signup, nil, nil)
	if d.Step != "email_verify" || d.Error != "" {
		t.Fatalf("signup: %+v", d)
	}
	var cookie *http.Cookie
	for _, c := range w.Result().Cookies() {
		if c.Name == emailSignupCookie {
			cookie = c
		}
	}
	if cookie == nil || !cookie.HttpOnly {
		t.Fatal("no binding cookie")
	}
	var count int
	if err := s.DB.SQL().QueryRow(`SELECT count(*) FROM users WHERE email=$1`, email).Scan(&count); err != nil || count != 0 {
		t.Fatalf("premature account: %d %v", count, err)
	}
	verify := url.Values{"email": {email}, "code": {mailer.last()}}
	_, _ = emailPost(s.EmailSignupVerify(render), verify, nil, nil)
	if d.Error == "" {
		t.Fatal("accepted without browser cookie")
	}
	bad := url.Values{"email": {email}, "code": {"000000"}}
	if bad.Get("code") == mailer.last() {
		bad.Set("code", "111111")
	}
	_, _ = emailPost(s.EmailSignupVerify(render), bad, cookie, nil)
	if d.Error == "" {
		t.Fatal("wrong code accepted")
	}
	w, _ = emailPost(s.EmailSignupVerify(render), verify, cookie, nil)
	if w.Code != http.StatusSeeOther {
		t.Fatalf("verification failed status %d data %+v", w.Code, d)
	}
	var uid int64
	var verified bool
	var mobile *string
	if err := s.DB.SQL().QueryRow(`SELECT id,email_verified_at IS NOT NULL,mobile FROM users WHERE email=$1`, email).Scan(&uid, &verified, &mobile); err != nil || !verified || mobile != nil {
		t.Fatalf("account: %d %v %v %v", uid, verified, mobile, err)
	}
	_, _ = emailPost(s.EmailSignupVerify(render), verify, cookie, nil)
	if d.Error == "" {
		t.Fatal("code reused")
	}
	s.Mailer = nil
	w, _ = emailPost(s.EmailLogin(render), url.Values{"email": {strings.ToUpper(email)}, "password": {"correct-password"}}, nil, nil)
	if w.Code != http.StatusSeeOther {
		t.Fatalf("email login without smtp: %d %+v", w.Code, d)
	}
}
func TestEmailLinkExistingPasswordlessAccountAndRecover(t *testing.T) {
	s := testService(t)
	m := &emailTestSender{}
	s.Mailer = m
	var xid int64
	s.DB.SQL().QueryRow(`SELECT txid_current()`).Scan(&xid)
	phone := fmt.Sprintf("09%09d", xid%1000000000)
	email := fmt.Sprintf("link-%d@example.com", xid)
	var uid int64
	if e := s.DB.SQL().QueryRow(`INSERT INTO users(full_name,mobile) VALUES('Person',$1) RETURNING id`, phone).Scan(&uid); e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() {
		s.DB.SQL().Exec(`DELETE FROM tenants WHERE owner_user_id=$1`, uid)
		s.DB.SQL().Exec(`DELETE FROM users WHERE id=$1`, uid)
		s.DB.SQL().Exec(`DELETE FROM email_auth_challenges WHERE email=$1`, email)
	})
	u := &User{ID: uid, Mobile: phone}
	var d RecoveryData
	render := func(_ http.ResponseWriter, _ *http.Request, data RecoveryData) { d = data }
	emailPost(s.EmailLinkSend(render), url.Values{"email": {email}}, nil, u)
	if !d.EmailPending {
		t.Fatalf("link send %+v", d)
	}
	verify := url.Values{"email": {email}, "code": {m.last()}}
	emailPost(s.EmailLinkVerify(render), verify, nil, u)
	if d.Error == "" {
		t.Fatal("passwordless link accepted without password")
	}
	verify.Set("password", "new-password")
	verify.Set("password2", "new-password")
	w, _ := emailPost(s.EmailLinkVerify(render), verify, nil, u)
	if w.Code != http.StatusSeeOther {
		t.Fatalf("link %d %+v", w.Code, d)
	}
	var gotID int64
	var hash string
	if err := s.DB.SQL().QueryRow(`SELECT id,password_hash FROM users WHERE email=$1 AND email_verified_at IS NOT NULL`, email).Scan(&gotID, &hash); err != nil || gotID != uid || !VerifyPassword(hash, "new-password") {
		t.Fatalf("link failed: %d %v", gotID, err)
	}
	var login LoginData
	lr := func(_ http.ResponseWriter, _ *http.Request, _, _ string, data any, _ string) {
		login = data.(LoginData)
	}
	w, _ = emailPost(s.EmailLogin(lr), url.Values{"email": {email}, "password": {"new-password"}}, nil, nil)
	if w.Code != http.StatusSeeOther {
		t.Fatalf("login: %d %+v", w.Code, login)
	}
	_, generated := captureRecovery(s.RecoveryGenerate, u, url.Values{"password": {"new-password"}})
	if len(generated.Codes) != 10 {
		t.Fatalf("codes: %+v", generated)
	}
	captureRecovery(s.RecoveryConfirm, u, url.Values{"batch": {generated.Batch}, "saved": {"yes"}})
	_, reset := captureRecovery(s.RecoveryReset, nil, url.Values{"mobile": {email}, "code": {generated.Codes[0]}, "password": {"reset-password"}, "password2": {"reset-password"}})
	if reset.Success == "" {
		t.Fatalf("reset: %+v", reset)
	}
}
func TestEmailChallengeConcurrentConsumption(t *testing.T) {
	s := testService(t)
	m := &emailTestSender{}
	s.Mailer = m
	var xid int64
	s.DB.SQL().QueryRow(`SELECT txid_current()`).Scan(&xid)
	email := fmt.Sprintf("race-%d@example.com", xid)
	t.Cleanup(func() { s.DB.SQL().Exec(`DELETE FROM email_auth_challenges WHERE email=$1`, email) })
	if err := s.sendEmailChallenge(context.Background(), "signup", email, 0, 0, "name", "hash", "browser"); err != nil {
		t.Fatal(err)
	}
	var wins atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ok, err := s.consumeEmailChallenge(context.Background(), "signup", email, m.last(), "browser", 0, 0, func(context.Context, *sql.Tx, string, string) error { return nil })
			if err != nil {
				t.Error(err)
			}
			if ok {
				wins.Add(1)
			}
		}()
	}
	wg.Wait()
	if wins.Load() != 1 {
		t.Fatalf("wins %d", wins.Load())
	}
}

func TestEmailDeliveryFailureExpiryAndAttempts(t *testing.T) {
	s := testService(t)
	m := &emailTestSender{fail: true}
	s.Mailer = m
	var xid int64
	s.DB.SQL().QueryRow(`SELECT txid_current()`).Scan(&xid)
	email := fmt.Sprintf("failed-%d@example.com", xid)
	t.Cleanup(func() { s.DB.SQL().Exec(`DELETE FROM email_auth_challenges WHERE email=$1`, email) })
	if err := s.sendEmailChallenge(context.Background(), "signup", email, 0, 0, "name", "hash", "browser"); err == nil {
		t.Fatal("delivery failure ignored")
	}
	var n int
	if err := s.DB.SQL().QueryRow(`SELECT count(*) FROM email_auth_challenges WHERE email=$1`, email).Scan(&n); err != nil || n != 0 {
		t.Fatalf("failed delivery left challenge: %d %v", n, err)
	}
	m.fail = false
	if err := s.sendEmailChallenge(context.Background(), "signup", email, 0, 0, "name", "hash", "browser"); err != nil {
		t.Fatal(err)
	}
	apply := func(context.Context, *sql.Tx, string, string) error { return nil }
	for i := 0; i < 5; i++ {
		ok, err := s.consumeEmailChallenge(context.Background(), "signup", email, "wrong", "browser", 0, 0, apply)
		if err != nil || ok {
			t.Fatalf("invalid code accepted: %v", err)
		}
	}
	ok, err := s.consumeEmailChallenge(context.Background(), "signup", email, m.last(), "browser", 0, 0, apply)
	if err != nil || ok {
		t.Fatal("locked code accepted")
	}
	if err := s.sendEmailChallenge(context.Background(), "signup", email, 0, 0, "name", "hash", "browser"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.SQL().Exec(`UPDATE email_auth_challenges SET expires_at=now()-interval '1 second' WHERE email=$1`, email); err != nil {
		t.Fatal(err)
	}
	ok, err = s.consumeEmailChallenge(context.Background(), "signup", email, m.last(), "browser", 0, 0, apply)
	if err != nil || ok {
		t.Fatal("expired code accepted")
	}
}

func TestUnverifiedEmailAndDisabledPhoneLogin(t *testing.T) {
	s := testService(t)
	var xid int64
	s.DB.SQL().QueryRow(`SELECT txid_current()`).Scan(&xid)
	email := fmt.Sprintf("unverified-%d@example.com", xid)
	mobile := fmt.Sprintf("09%09d", xid%1000000000)
	hash, err := HashPassword("correct-password")
	if err != nil {
		t.Fatal(err)
	}
	var uid int64
	if err = s.DB.SQL().QueryRow(`INSERT INTO users(full_name,mobile,email,password_hash) VALUES('Test',$1,$2,$3) RETURNING id`, mobile, email, hash).Scan(&uid); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.DB.SQL().Exec(`DELETE FROM users WHERE id=$1`, uid) })
	var d LoginData
	render := func(_ http.ResponseWriter, _ *http.Request, _, _ string, v any, _ string) { d = v.(LoginData) }
	w, _ := emailPost(s.EmailLogin(render), url.Values{"email": {email}, "password": {"correct-password"}}, nil, nil)
	if w.Code == http.StatusSeeOther || d.Error == "" {
		t.Fatal("legacy unverified email logged in")
	}
	w, _ = emailPost(s.PasswordLogin(render), url.Values{"mobile": {mobile}, "password": {"correct-password"}}, nil, nil)
	if w.Code != http.StatusNotFound {
		t.Fatalf("disabled phone login returned %d", w.Code)
	}
}

func TestEmailLinkCannotClaimAnotherAccount(t *testing.T) {
	s := testService(t)
	m := &emailTestSender{}
	s.Mailer = m
	var xid int64
	s.DB.SQL().QueryRow(`SELECT txid_current()`).Scan(&xid)
	phone1 := fmt.Sprintf("09%09d", xid%1000000000)
	phone2 := fmt.Sprintf("09%09d", (xid+1)%1000000000)
	email := fmt.Sprintf("occupied-%d@example.com", xid)
	hash, err := HashPassword("existing-password")
	if err != nil {
		t.Fatal(err)
	}
	var one, two int64
	if err = s.DB.SQL().QueryRow(`INSERT INTO users(full_name,mobile,email,email_verified_at,password_hash) VALUES('owner',$1,$2,now(),$3) RETURNING id`, phone1, email, hash).Scan(&one); err != nil {
		t.Fatal(err)
	}
	if err = s.DB.SQL().QueryRow(`INSERT INTO users(full_name,mobile,password_hash) VALUES('other',$1,$2) RETURNING id`, phone2, hash).Scan(&two); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		s.DB.SQL().Exec(`DELETE FROM email_auth_challenges WHERE email=$1`, email)
		s.DB.SQL().Exec(`DELETE FROM users WHERE id IN ($1,$2)`, one, two)
	})
	u := &User{ID: two, Mobile: phone2}
	var d RecoveryData
	render := func(_ http.ResponseWriter, _ *http.Request, v RecoveryData) { d = v }
	emailPost(s.EmailLinkSend(render), url.Values{"email": {email}}, nil, u)
	if !d.EmailPending {
		t.Fatalf("send: %+v", d)
	}
	w, _ := emailPost(s.EmailLinkVerify(render), url.Values{"email": {email}, "code": {m.last()}}, nil, u)
	if w.Code == http.StatusSeeOther || d.Error == "" {
		t.Fatal("claimed another user's email")
	}
	var owner int64
	if err = s.DB.SQL().QueryRow(`SELECT id FROM users WHERE email=$1`, email).Scan(&owner); err != nil || owner != one {
		t.Fatalf("owner changed: %d %v", owner, err)
	}
}

func TestRecoveryEmailWithPhoneDigitsDoesNotMatchPhone(t *testing.T) {
	s := testService(t)
	var xid int64
	s.DB.SQL().QueryRow(`SELECT txid_current()`).Scan(&xid)
	phone := fmt.Sprintf("09%09d", xid%1000000000)
	email := phone + "@example.com"
	hash, err := HashPassword("original-password")
	if err != nil {
		t.Fatal(err)
	}
	var mobileUID, emailUID int64
	if err = s.DB.SQL().QueryRow(`INSERT INTO users(full_name,mobile,password_hash) VALUES('phone',$1,$2) RETURNING id`, phone, hash).Scan(&mobileUID); err != nil {
		t.Fatal(err)
	}
	if err = s.DB.SQL().QueryRow(`INSERT INTO users(full_name,email,email_verified_at,password_hash) VALUES('email',$1,now(),$2) RETURNING id`, email, hash).Scan(&emailUID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.DB.SQL().Exec(`DELETE FROM users WHERE id IN ($1,$2)`, mobileUID, emailUID) })
	u := &User{ID: emailUID}
	_, generated := captureRecovery(s.RecoveryGenerate, u, url.Values{"password": {"original-password"}})
	if len(generated.Codes) != 10 {
		t.Fatalf("generate: %+v", generated)
	}
	captureRecovery(s.RecoveryConfirm, u, url.Values{"batch": {generated.Batch}, "saved": {"yes"}})
	_, reset := captureRecovery(s.RecoveryReset, nil, url.Values{"mobile": {email}, "code": {generated.Codes[0]}, "password": {"changed-password"}, "password2": {"changed-password"}})
	if reset.Success == "" {
		t.Fatalf("email recovery failed: %+v", reset)
	}
	var p1, p2 string
	s.DB.SQL().QueryRow(`SELECT password_hash FROM users WHERE id=$1`, mobileUID).Scan(&p1)
	s.DB.SQL().QueryRow(`SELECT password_hash FROM users WHERE id=$1`, emailUID).Scan(&p2)
	if !VerifyPassword(p1, "original-password") || !VerifyPassword(p2, "changed-password") {
		t.Fatal("wrong account changed")
	}
}
