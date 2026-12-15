package auth

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
)

type orderedSender struct {
	entered chan struct{}
	release chan struct{}
	calls   atomic.Int32
}

func (s *orderedSender) Send(ctx context.Context, _, _ string) error {
	if s.calls.Add(1) == 1 {
		close(s.entered)
		select {
		case <-s.release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return errors.New("provider failure")
}

func TestConcurrentOTPSendsCannotActivateAnotherRequest(t *testing.T) {
	s := testService(t)
	s.OTPEnabled = true
	s.ExposeOTP = false
	sender := &orderedSender{entered: make(chan struct{}), release: make(chan struct{})}
	s.Sender = sender
	phone := "09111111112"
	phoneHash := hash32(s.Secret, "phone", phone)
	t.Cleanup(func() { s.DB.SQL().Exec(`DELETE FROM otp_codes WHERE phone_hash=$1`, phoneHash) })
	first := make(chan error, 1)
	go func() { _, err := s.SendOTP(context.Background(), phone); first <- err }()
	<-sender.entered
	if _, err := s.SendOTP(context.Background(), phone); err == nil {
		t.Fatal("second send unexpectedly succeeded")
	}
	close(sender.release)
	if err := <-first; err == nil {
		t.Fatal("superseded first request unexpectedly succeeded")
	}
	var active int
	if err := s.DB.SQL().QueryRow(`SELECT count(*) FROM otp_codes WHERE phone_hash=$1 AND NOT delivery_pending`, phoneHash).Scan(&active); err != nil || active != 0 {
		t.Fatalf("active code after failed send: %d %v", active, err)
	}
}

func TestSendOTPDoesNotLogProviderDetails(t *testing.T) {
	s := testService(t)
	s.OTPEnabled = true
	s.ExposeOTP = false
	s.Sender = &testSender{err: errors.New("sensitive provider detail")}
	var logs bytes.Buffer
	s.Log = slog.New(slog.NewTextHandler(&logs, nil))
	renderer := func(w http.ResponseWriter, _ *http.Request, _, _ string, data any, _ string) {
		fmt.Fprint(w, data.(LoginData).Error)
	}
	form := url.Values{"mobile": {"09111111113"}}
	req := httptest.NewRequest("POST", "/login/code", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	s.LoginSend(renderer)(w, req)
	if !strings.Contains(w.Body.String(), "ارسال کد ناموفق") {
		t.Fatalf("failed delivery not shown: %s", w.Body.String())
	}
	if strings.Contains(logs.String(), "sensitive") || strings.Contains(logs.String(), "09111111113") {
		t.Fatal("provider details leaked in logs")
	}
}
