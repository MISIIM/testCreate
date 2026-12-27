package auth

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSMSIRSenderVerifyRequest(t *testing.T) {
	var gotKey, gotPath, gotContentType string
	var gotBody smsirVerifyRequest

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotKey = r.Header.Get("x-api-key")
		gotPath = r.URL.Path
		gotContentType = r.Header.Get("Content-Type")
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Fatalf("decode body: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":1,"message":"ok"}`))
	}))
	defer srv.Close()

	sender, err := NewSMSIRSender(SMSIRConfig{
		APIKey:     "test-secret-key",
		TemplateID: 123456,
		ParamName:  "CODE",
		BaseURL:    srv.URL,
		HTTPClient: srv.Client(),
	})
	if err != nil {
		t.Fatalf("NewSMSIRSender: %v", err)
	}

	if err := sender.Send(context.Background(), "+98۹۱۲۳۴۵۶۷۸۹", "OmegaForm\nکد ورود شما: 654321\nاعتبار: ۳ دقیقه"); err != nil {
		t.Fatalf("Send: %v", err)
	}

	if gotPath != "/v1/send/verify" {
		t.Fatalf("path = %q, want /v1/send/verify", gotPath)
	}
	if gotKey != "test-secret-key" {
		t.Fatalf("x-api-key = %q, want test-secret-key", gotKey)
	}
	if gotContentType != "application/json" {
		t.Fatalf("Content-Type = %q, want application/json", gotContentType)
	}
	if gotBody.Mobile != "09123456789" {
		t.Fatalf("mobile = %q, want 09123456789", gotBody.Mobile)
	}
	if gotBody.TemplateID != 123456 {
		t.Fatalf("templateId = %d, want 123456", gotBody.TemplateID)
	}
	if len(gotBody.Parameters) != 1 || gotBody.Parameters[0].Name != "CODE" || gotBody.Parameters[0].Value != "654321" {
		t.Fatalf("parameters = %+v", gotBody.Parameters)
	}
}

func TestSMSIRSenderRejectsInvalidInputAndErrorsWithoutLeakingSecrets(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"status":0,"message":"bad key"}`))
	}))
	defer srv.Close()

	sender, err := NewSMSIRSender(SMSIRConfig{
		APIKey:     "super-secret-api-key",
		TemplateID: 99,
		BaseURL:    srv.URL,
		HTTPClient: srv.Client(),
	})
	if err != nil {
		t.Fatalf("NewSMSIRSender: %v", err)
	}

	if err := sender.SendVerifyCode(context.Background(), "12345", "112233"); err == nil {
		t.Fatal("expected error for invalid mobile")
	}
	if err := sender.SendVerifyCode(context.Background(), "09123456789", "abc"); err == nil {
		t.Fatal("expected error for invalid code")
	}

	err = sender.SendVerifyCode(context.Background(), "09123456789", "112233")
	if err == nil {
		t.Fatal("expected error for HTTP 401")
	}
	if strings.Contains(err.Error(), "super-secret-api-key") || strings.Contains(err.Error(), "112233") {
		t.Fatalf("error leaked sensitive data: %v", err)
	}
}

func TestSMSIRRejectsInsecureOriginsAndRedirects(t *testing.T) {
	for _, base := range []string{"http://api.sms.ir", "https://user:pass@api.sms.ir", "https://api.sms.ir/?key=secret", "https://api.sms.ir/path", "not-a-url"} {
		if _, err := NewSMSIRSender(SMSIRConfig{APIKey: "secret", TemplateID: 42, BaseURL: base}); err == nil {
			t.Errorf("accepted invalid origin %q", base)
		}
	}
	received := false
	target := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { received = true }))
	defer target.Close()
	origin := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
	}))
	defer origin.Close()
	sender, err := NewSMSIRSender(SMSIRConfig{APIKey: "secret", TemplateID: 42, BaseURL: origin.URL, HTTPClient: origin.Client()})
	if err != nil {
		t.Fatal(err)
	}
	if err := sender.SendVerifyCode(context.Background(), "09123456789", "112233"); err == nil {
		t.Fatal("redirect should fail")
	}
	if received {
		t.Fatal("redirect leaked credentials")
	}
}

func TestSMSIRSenderWorksWithOTPDelivery(t *testing.T) {
	s := testService(t)
	var got smsirVerifyRequest
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Errorf("decode: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":1}`))
	}))
	defer srv.Close()
	sender, err := NewSMSIRSender(SMSIRConfig{APIKey: "secret", TemplateID: 7, BaseURL: srv.URL, HTTPClient: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	s.OTPEnabled, s.ExposeOTP, s.Sender = true, false, sender
	phone := "09111111114"
	phoneHash := hash32(s.Secret, "phone", phone)
	t.Cleanup(func() { s.DB.SQL().Exec(`DELETE FROM otp_codes WHERE phone_hash=$1`, phoneHash) })
	code, err := s.SendOTP(context.Background(), phone)
	if err != nil {
		t.Fatal(err)
	}
	if got.Mobile != phone || len(got.Parameters) != 1 || got.Parameters[0].Value != code {
		t.Fatal("provider received incorrect OTP request")
	}
	ok, trusted, _, err := s.verifyOTP(context.Background(), phone, code)
	if err != nil || !ok || !trusted {
		t.Fatalf("OTP verification: ok=%v trusted=%v err=%v", ok, trusted, err)
	}
	if err := sender.Send(context.Background(), phone, "OmegaForm\nکد بازیابی رمز: 123456\nاعتبار: ۳ دقیقه"); err != nil || got.Parameters[0].Value != "123456" {
		t.Fatal("recovery message format not supported")
	}
}
