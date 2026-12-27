package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

const (
	defaultSMSIRBaseURL   = "https://api.sms.ir"
	defaultSMSIRParamName = "CODE"
	defaultSMSIRTimeout   = 8 * time.Second
)

var otpExtractRe = regexp.MustCompile(`\b([0-9]{6})\b`)

// SMSIRConfig holds configuration for the sms.ir REST Verify API.
type SMSIRConfig struct {
	APIKey     string
	TemplateID int
	ParamName  string
	BaseURL    string
	HTTPClient *http.Client
}

// SMSIRSender implements Sender using the sms.ir Verify API
// (POST /v1/send/verify). It never logs API keys or raw OTP codes.
type SMSIRSender struct {
	apiKey     string
	templateID int
	paramName  string
	baseURL    string
	client     *http.Client
}

type smsirParameter struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type smsirVerifyRequest struct {
	Mobile     string           `json:"mobile"`
	TemplateID int              `json:"templateId"`
	Parameters []smsirParameter `json:"parameters"`
}

type smsirVerifyResponse struct {
	Status  int    `json:"status"`
	Message string `json:"message"`
}

// NewSMSIRSender builds a validated sms.ir Verify API client.
func NewSMSIRSender(cfg SMSIRConfig) (*SMSIRSender, error) {
	key := strings.TrimSpace(cfg.APIKey)
	if key == "" {
		return nil, errors.New("smsir: API key is required")
	}
	if cfg.TemplateID <= 0 {
		return nil, errors.New("smsir: template ID must be positive")
	}
	baseURL := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if baseURL == "" {
		baseURL = defaultSMSIRBaseURL
	}
	parsedURL, err := url.Parse(baseURL)
	if err != nil || parsedURL.Scheme != "https" || parsedURL.Host == "" || parsedURL.User != nil || parsedURL.RawQuery != "" || parsedURL.Fragment != "" || (parsedURL.Path != "" && parsedURL.Path != "/") {
		return nil, errors.New("smsir: base URL must be an HTTPS origin")
	}
	paramName := strings.TrimSpace(cfg.ParamName)
	if paramName == "" {
		paramName = defaultSMSIRParamName
	}
	client := &http.Client{}
	if cfg.HTTPClient != nil {
		*client = *cfg.HTTPClient
	}
	if client.Timeout == 0 {
		client.Timeout = defaultSMSIRTimeout
	}
	// Never follow redirects: they can disclose the API key and verification code.
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &SMSIRSender{
		apiKey:     key,
		templateID: cfg.TemplateID,
		paramName:  paramName,
		baseURL:    baseURL,
		client:     client,
	}, nil
}

// Send satisfies auth.Sender by extracting the 6-digit OTP code from text and
// dispatching it through sms.ir's Verify API.
func (s *SMSIRSender) Send(ctx context.Context, mobile, text string) error {
	match := otpExtractRe.FindStringSubmatch(text)
	if len(match) < 2 {
		return errors.New("smsir: OTP code not found in message")
	}
	return s.SendVerifyCode(ctx, mobile, match[1])
}

// SendVerifyCode sends a 6-digit verification code via POST /v1/send/verify.
// It never includes the API key or OTP code in returned errors.
func (s *SMSIRSender) SendVerifyCode(ctx context.Context, mobile, code string) error {
	norm := NormalizeMobile(mobile)
	if !ValidMobile(norm) {
		return errors.New("smsir: invalid mobile number")
	}
	cleanCode := strings.TrimSpace(code)
	if len(cleanCode) != 6 {
		return errors.New("smsir: verification code must be 6 digits")
	}
	for _, r := range cleanCode {
		if r < '0' || r > '9' {
			return errors.New("smsir: verification code must be numeric")
		}
	}

	payload := smsirVerifyRequest{
		Mobile:     norm,
		TemplateID: s.templateID,
		Parameters: []smsirParameter{{Name: s.paramName, Value: cleanCode}},
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return errors.New("smsir: failed to encode request")
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.baseURL+"/v1/send/verify", bytes.NewReader(body))
	if err != nil {
		return errors.New("smsir: failed to build request")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("x-api-key", s.apiKey)

	resp, err := s.client.Do(req)
	if err != nil {
		return errors.New("smsir: network request failed")
	}
	defer resp.Body.Close()

	limited, err := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if err != nil {
		return errors.New("smsir: failed to read response")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("smsir: unexpected HTTP status %d", resp.StatusCode)
	}
	var parsed smsirVerifyResponse
	if err := json.Unmarshal(limited, &parsed); err != nil {
		return errors.New("smsir: invalid JSON response")
	}
	if parsed.Status != 1 {
		return errors.New("smsir: provider rejected request")
	}
	return nil
}
