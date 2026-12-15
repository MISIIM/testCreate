package auth_test

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/misiim/omegaform/internal/admin"
	"github.com/misiim/omegaform/internal/auth"
	"github.com/misiim/omegaform/internal/db"
)

func TestAdminSMSRecoverySettingInvalidatesChallenges(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	d, err := db.Open(dsn, 10, 2, "exam_app")
	if err != nil {
		t.Fatal(err)
	}
	var xid, uid int64
	if err = d.SQL().QueryRow(`SELECT txid_current()`).Scan(&xid); err != nil {
		t.Fatal(err)
	}
	phone := fmt.Sprintf("09%09d", xid%1000000000)
	if err = d.SQL().QueryRow(`INSERT INTO users(full_name,mobile,role) VALUES('SMS settings test',$1,'super_admin') RETURNING id`, phone).Scan(&uid); err != nil {
		t.Fatal(err)
	}
	var oldValue string
	oldErr := d.SQL().QueryRow(`SELECT value FROM key_value_settings WHERE key='sms_recovery_enabled'`).Scan(&oldValue)
	t.Cleanup(func() {
		if oldErr == nil {
			d.SQL().Exec(`UPDATE key_value_settings SET value=$1 WHERE key='sms_recovery_enabled'`, oldValue)
		} else {
			d.SQL().Exec(`DELETE FROM key_value_settings WHERE key='sms_recovery_enabled'`)
		}
		d.SQL().Exec(`DELETE FROM users WHERE id=$1`, uid)
		d.Close()
	})
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	a := &admin.App{DB: d, Log: logger}
	s := auth.New(d, logger, []byte("test-secret"), false)
	handle := s.RequireSuper(http.HandlerFunc(a.SaveSMSRecovery))
	post := func(user *auth.User, values url.Values) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest("POST", "/admin/system/sms-recovery", strings.NewReader(values.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if user != nil {
			r = r.WithContext(auth.WithUser(context.Background(), user))
		}
		w := httptest.NewRecorder()
		handle.ServeHTTP(w, r)
		return w
	}
	if w := post(&auth.User{ID: uid, Role: "customer"}, url.Values{"sms_recovery_enabled": {"true"}}); w.Code != http.StatusForbidden {
		t.Fatalf("non-admin changed setting: %d", w.Code)
	}
	u := &auth.User{ID: uid, Role: "super_admin"}
	if w := post(u, url.Values{"sms_recovery_enabled": {"true"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("enable failed: %d", w.Code)
	}
	value, err := d.Setting(context.Background(), "sms_recovery_enabled")
	if err != nil || value != "true" {
		t.Fatalf("setting not enabled: %q %v", value, err)
	}
	if _, err = d.SQL().Exec(`INSERT INTO sms_recovery_challenges(user_id,code_hash,delivery_id,auth_epoch,expires_at) VALUES($1,$2,$3,0,now()+interval '3 minutes')`, uid, []byte("hash"), []byte("delivery")); err != nil {
		t.Fatal(err)
	}
	if w := post(u, url.Values{}); w.Code != http.StatusSeeOther {
		t.Fatalf("disable failed: %d", w.Code)
	}
	value, err = d.Setting(context.Background(), "sms_recovery_enabled")
	if err != nil || value != "false" {
		t.Fatalf("setting not disabled: %q %v", value, err)
	}
	var count int
	if err = d.SQL().QueryRow(`SELECT count(*) FROM sms_recovery_challenges WHERE user_id=$1`, uid).Scan(&count); err != nil || count != 0 {
		t.Fatalf("challenge survived disable: %d %v", count, err)
	}
}
