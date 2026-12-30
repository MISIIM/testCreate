package main

import (
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/misiim/omegaform/internal/auth"
	"github.com/misiim/omegaform/internal/config"
	"github.com/misiim/omegaform/internal/db"
	"github.com/misiim/omegaform/internal/httpx"
	"github.com/misiim/omegaform/web"
)

func TestRecoveryEndToEndWithoutJavaScript(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	d, err := db.Open(dsn, 20, 4, "exam_app")
	if err != nil {
		t.Fatal(err)
	}
	d.SetAdminRole("exam_admin")
	var xid int64
	if err = d.SQL().QueryRow(`SELECT txid_current()`).Scan(&xid); err != nil {
		t.Fatal(err)
	}
	phone := fmt.Sprintf("09%09d", xid%1000000000)
	email := fmt.Sprintf("recovery-%d@example.test", xid)
	hash, err := auth.HashPassword("original-password")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = d.SQL().Exec(`INSERT INTO users(full_name,mobile,email,email_verified_at,password_hash) VALUES('Test User',$1,$2,now(),$3)`, phone, email, hash); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		d.SQL().Exec(`DELETE FROM tenants WHERE owner_user_id IN (SELECT id FROM users WHERE mobile=$1)`, phone)
		d.SQL().Exec(`DELETE FROM users WHERE mobile=$1`, phone)
		d.Close()
	})
	cfg := &config.Config{Env: "production", Secret: []byte("a-unique-integration-secret-with-32-bytes"), BaseURL: "http://example.test"}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	ts := httptest.NewServer(newServer(cfg, logger, d, web.NewRenderer(), httpx.NewMetrics()).Handler)
	defer ts.Close()
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar, CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}
	get := func(path string) (*http.Response, string) {
		t.Helper()
		resp, e := client.Get(ts.URL + path)
		if e != nil {
			t.Fatal(e)
		}
		b, e := io.ReadAll(resp.Body)
		resp.Body.Close()
		if e != nil {
			t.Fatal(e)
		}
		return resp, string(b)
	}
	post := func(path string, v url.Values) (*http.Response, string) {
		t.Helper()
		resp, e := client.PostForm(ts.URL+path, v)
		if e != nil {
			t.Fatal(e)
		}
		b, e := io.ReadAll(resp.Body)
		resp.Body.Close()
		if e != nil {
			t.Fatal(e)
		}
		return resp, string(b)
	}
	tokenFrom := func(html string) string {
		t.Helper()
		match := regexp.MustCompile(`name="_csrf" value="([^"]+)"`).FindStringSubmatch(html)
		if len(match) != 2 {
			t.Fatal("CSRF token missing")
		}
		return match[1]
	}
	_, login := get("/login")
	csrf := tokenFrom(login)
	resp, _ := post("/login/email", url.Values{"_csrf": {csrf}, "email": {email}, "password": {"original-password"}})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("login returned %d", resp.StatusCode)
	}
	resp, security := get("/app/security")
	if resp.StatusCode != 200 || !strings.Contains(security, "/app/security/generate") {
		t.Fatalf("security page returned %d", resp.StatusCode)
	}
	resp, _ = post("/app/security/generate", url.Values{"password": {"original-password"}})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatal("missing CSRF accepted")
	}
	resp, generated := post("/app/security/generate", url.Values{"_csrf": {csrf}, "password": {"original-password"}})
	if resp.StatusCode != 200 || !strings.Contains(resp.Header.Get("Cache-Control"), "no-store") {
		t.Fatalf("generation returned %d or cached", resp.StatusCode)
	}
	codes := regexp.MustCompile(`<code>([a-f0-9-]{35})</code>`).FindAllStringSubmatch(generated, -1)
	if len(codes) != 10 {
		t.Fatalf("expected 10 codes, got %d", len(codes))
	}
	batch := regexp.MustCompile(`name="batch" value="([a-f0-9]{64})"`).FindStringSubmatch(generated)
	if len(batch) != 2 {
		t.Fatal("batch missing")
	}
	resp, _ = post("/app/security/confirm", url.Values{"_csrf": {csrf}, "batch": {batch[1]}, "saved": {"yes"}})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("confirmation returned %d", resp.StatusCode)
	}
	resp, reset := post("/recovery", url.Values{"_csrf": {csrf}, "mobile": {email}, "code": {codes[0][1]}, "password": {"replacement-password"}, "password2": {"replacement-password"}})
	if resp.StatusCode != 200 || !strings.Contains(reset, "/login") || !strings.Contains(resp.Header.Get("Cache-Control"), "no-store") {
		t.Fatalf("reset returned %d", resp.StatusCode)
	}
	resp, _ = get("/app/security")
	if resp.StatusCode != http.StatusSeeOther || !strings.HasPrefix(resp.Header.Get("Location"), "/login") {
		t.Fatalf("old session not revoked: %d", resp.StatusCode)
	}
	resp, _ = post("/login/email", url.Values{"_csrf": {csrf}, "email": {email}, "password": {"replacement-password"}})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("login after reset returned %d", resp.StatusCode)
	}
}
