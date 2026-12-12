package sms

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSendOTPUsesVerificationEndpointAndAPIKey(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/send/verify" || r.Header.Get("X-API-KEY") != "secret" {
			t.Fatalf("unexpected request: %s %q", r.URL.Path, r.Header.Get("X-API-KEY"))
		}
		var payload struct {
			Mobile     string `json:"mobile"`
			TemplateID int64  `json:"templateId"`
			Parameters []struct {
				Name  string `json:"name"`
				Value string `json:"value"`
			} `json:"parameters"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Fatal(err)
		}
		if payload.Mobile != "09120000000" || payload.TemplateID != 42 || len(payload.Parameters) != 1 || payload.Parameters[0].Name != "OTP" || payload.Parameters[0].Value != "123456" {
			t.Fatalf("unexpected payload: %+v", payload)
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":1,"message":"ok"}`))
	}))
	defer server.Close()
	s := &SMSIR{APIKey: "secret", TemplateID: 42, OTPParameter: "OTP", BaseURL: server.URL}
	if err := s.SendOTP(context.Background(), "09120000000", "123456"); err != nil {
		t.Fatal(err)
	}
}

func TestSendOTPRejectsMissingTemplate(t *testing.T) {
	if err := (&SMSIR{APIKey: "secret"}).SendOTP(context.Background(), "09120000000", "123456"); err == nil {
		t.Fatal("expected missing template error")
	}
}
