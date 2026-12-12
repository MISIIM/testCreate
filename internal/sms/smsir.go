// Package sms provides the SMS.ir transport used by account and exam OTPs.
package sms

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const defaultBaseURL = "https://api.sms.ir"

type SMSIR struct {
	APIKey       string
	LineNumber   int64
	TemplateID   int64
	OTPParameter string
	BaseURL      string
	Client       *http.Client
}

type apiResponse struct {
	Status  int    `json:"status"`
	Message string `json:"message"`
}

func (s *SMSIR) base() string {
	if strings.TrimSpace(s.BaseURL) != "" {
		return strings.TrimRight(s.BaseURL, "/")
	}
	return defaultBaseURL
}

func (s *SMSIR) client() *http.Client {
	if s.Client != nil {
		return s.Client
	}
	return &http.Client{Timeout: 10 * time.Second}
}

func (s *SMSIR) request(ctx context.Context, endpoint string, body any) error {
	if strings.TrimSpace(s.APIKey) == "" {
		return fmt.Errorf("sms.ir api key is not configured")
	}
	b, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.base()+endpoint, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-API-KEY", s.APIKey)
	resp, err := s.client().Do(req)
	if err != nil {
		return fmt.Errorf("sms.ir request failed: %w", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4097))
	if err != nil {
		return err
	}
	if len(data) > 4096 {
		return fmt.Errorf("sms.ir response too large")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("sms.ir returned HTTP %d", resp.StatusCode)
	}
	var result apiResponse
	if err := json.Unmarshal(data, &result); err == nil && result.Status != 0 && result.Status != 1 {
		return fmt.Errorf("sms.ir rejected request: status %d", result.Status)
	}
	return nil
}

// Send implements auth.Sender with SMS.ir's standard send endpoint.
func (s *SMSIR) Send(ctx context.Context, mobile, text string) error {
	if s.LineNumber <= 0 {
		return fmt.Errorf("sms.ir line number is not configured")
	}
	return s.request(ctx, "/v1/send", struct {
		LineNumber  int64    `json:"lineNumber"`
		MessageText string   `json:"messageText"`
		Mobiles     []string `json:"mobiles"`
	}{s.LineNumber, text, []string{mobile}})
}

// SendOTP sends an exam OTP through the SMS.ir verification-pattern API.
func (s *SMSIR) SendOTP(ctx context.Context, mobile, code string) error {
	if s.TemplateID <= 0 {
		return fmt.Errorf("sms.ir verification template id is not configured")
	}
	name := strings.TrimSpace(s.OTPParameter)
	if name == "" {
		name = "Code"
	}
	return s.request(ctx, "/v1/send/verify", struct {
		Mobile     string `json:"mobile"`
		TemplateID int64  `json:"templateId"`
		Parameters []struct {
			Name  string `json:"name"`
			Value string `json:"value"`
		} `json:"parameters"`
	}{
		Mobile: mobile, TemplateID: s.TemplateID,
		Parameters: []struct {
			Name  string `json:"name"`
			Value string `json:"value"`
		}{{Name: name, Value: code}},
	})
}
