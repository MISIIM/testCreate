package auth

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/mail"
	"net/smtp"
	"strings"
	"time"
)

// EmailSender delivers an email verification code. Implementations must not log codes.
type EmailSender interface {
	SendCode(context.Context, string, string) error
}

type SMTPConfig struct{ Host, Port, Username, Password, From, Mode string }
type SMTPSender struct{ cfg SMTPConfig }

func NewSMTPSender(c SMTPConfig) (*SMTPSender, error) {
	c.Host = strings.TrimSpace(c.Host)
	c.Port = strings.TrimSpace(c.Port)
	c.From = strings.TrimSpace(c.From)
	if c.Host == "" || strings.ContainsAny(c.Host, "\r\n /@") {
		return nil, errors.New("smtp: invalid host")
	}
	if c.Port == "" {
		c.Port = "587"
	}
	if _, err := net.LookupPort("tcp", c.Port); err != nil {
		return nil, errors.New("smtp: invalid port")
	}
	from, err := mail.ParseAddress(c.From)
	if err != nil || from.Address != c.From || strings.ContainsAny(c.From, "\r\n") {
		return nil, errors.New("smtp: invalid sender")
	}
	if c.Mode == "" {
		c.Mode = "starttls"
	}
	if c.Mode != "starttls" && c.Mode != "tls" {
		return nil, errors.New("smtp: TLS mode required")
	}
	if (c.Username == "") != (c.Password == "") {
		return nil, errors.New("smtp: incomplete credentials")
	}
	return &SMTPSender{cfg: c}, nil
}

func (s *SMTPSender) SendCode(ctx context.Context, recipient, code string) error {
	if !validEmail(recipient) || len(code) != 6 {
		return errors.New("smtp: invalid input")
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	addr := net.JoinHostPort(s.cfg.Host, s.cfg.Port)
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", addr)
	if err != nil {
		return errors.New("smtp: connection failed")
	}
	defer conn.Close()
	deadline, _ := ctx.Deadline()
	_ = conn.SetDeadline(deadline)
	tlsCfg := &tls.Config{ServerName: s.cfg.Host, MinVersion: tls.VersionTLS12}
	if s.cfg.Mode == "tls" {
		tc := tls.Client(conn, tlsCfg)
		if err = tc.HandshakeContext(ctx); err != nil {
			return errors.New("smtp: TLS failed")
		}
		conn = tc
	}
	c, err := smtp.NewClient(conn, s.cfg.Host)
	if err != nil {
		return errors.New("smtp: greeting failed")
	}
	defer c.Close()
	if s.cfg.Mode == "starttls" {
		if ok, _ := c.Extension("STARTTLS"); !ok {
			return errors.New("smtp: STARTTLS required")
		}
		if err = c.StartTLS(tlsCfg); err != nil {
			return errors.New("smtp: TLS failed")
		}
	}
	if s.cfg.Username != "" {
		if err = c.Auth(smtp.PlainAuth("", s.cfg.Username, s.cfg.Password, s.cfg.Host)); err != nil {
			return errors.New("smtp: authentication failed")
		}
	}
	if err = c.Mail(s.cfg.From); err != nil {
		return errors.New("smtp: delivery failed")
	}
	if err = c.Rcpt(recipient); err != nil {
		return errors.New("smtp: delivery failed")
	}
	w, err := c.Data()
	if err != nil {
		return errors.New("smtp: delivery failed")
	}
	msg := fmt.Sprintf("From: %s\r\nTo: %s\r\nSubject: OmegaForm verification code\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\n\r\nYour OmegaForm verification code: %s\r\nThis code expires in 10 minutes. If you did not request it, ignore this email.\r\n", s.cfg.From, recipient, code)
	if _, err = w.Write([]byte(msg)); err != nil {
		_ = w.Close()
		return errors.New("smtp: delivery failed")
	}
	if err = w.Close(); err != nil {
		return errors.New("smtp: delivery failed")
	}
	_ = c.Quit()
	return nil
}
