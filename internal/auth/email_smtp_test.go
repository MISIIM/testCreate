package auth

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Exercise real TLS and SMTP with a private test CA. The subprocess isolates
// Go's cached system root pool so no process-wide trust is changed.
func TestSMTPTLSEndToEnd(t *testing.T) {
	if port := os.Getenv("OMEGAFORM_TEST_SMTP_PORT"); port != "" {
		sender, err := NewSMTPSender(SMTPConfig{Host: "localhost", Port: port, From: "no-reply@example.com", Mode: "tls"})
		if err != nil {
			t.Fatal(err)
		}
		if err = sender.SendCode(context.Background(), "person@example.com", "123456"); err != nil {
			t.Fatal(err)
		}
		return
	}
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	cert := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "localhost"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), DNSNames: []string{"localhost"}, IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, cert, cert, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	pair, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		t.Fatal(err)
	}
	caFile := filepath.Join(t.TempDir(), "ca.pem")
	if err = os.WriteFile(caFile, certPEM, 0600); err != nil {
		t.Fatal(err)
	}
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{pair}, MinVersion: tls.VersionTLS12})
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	result := make(chan error, 1)
	go func() {
		conn, e := ln.Accept()
		if e != nil {
			result <- e
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(15 * time.Second))
		rd := bufio.NewReader(conn)
		wr := bufio.NewWriter(conn)
		reply := func(v string) error {
			if _, e := fmt.Fprint(wr, v+"\r\n"); e != nil {
				return e
			}
			return wr.Flush()
		}
		if e = reply("220 localhost ESMTP"); e != nil {
			result <- e
			return
		}
		data := false
		message := ""
		for {
			line, e := rd.ReadString('\n')
			if e != nil {
				result <- e
				return
			}
			line = strings.TrimRight(line, "\r\n")
			if data {
				if line == "." {
					if !strings.Contains(message, "123456") || !strings.Contains(message, "To: person@example.com") {
						result <- fmt.Errorf("missing message content")
						return
					}
					data = false
					e = reply("250 queued")
				} else {
					message += line + "\n"
				}
				if e != nil {
					result <- e
					return
				}
				continue
			}
			switch {
			case strings.HasPrefix(line, "EHLO "):
				e = reply("250 localhost")
			case strings.HasPrefix(line, "MAIL FROM:"):
				e = reply("250 ok")
			case strings.HasPrefix(line, "RCPT TO:"):
				e = reply("250 ok")
			case line == "DATA":
				data = true
				e = reply("354 continue")
			case line == "QUIT":
				e = reply("221 bye")
				result <- e
				return
			default:
				result <- fmt.Errorf("unexpected SMTP command %q", line)
				return
			}
			if e != nil {
				result <- e
				return
			}
		}
	}()
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	cmd := exec.Command(os.Args[0], "-test.run=^TestSMTPTLSEndToEnd$", "-test.timeout=20s")
	cmd.Env = append(os.Environ(), "OMEGAFORM_TEST_SMTP_PORT="+port, "SSL_CERT_FILE="+caFile)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("SMTP client: %v: %s", err, output)
	}
	if err = <-result; err != nil {
		t.Fatal(err)
	}
}

func TestSMTPRequiresTLSAndValidAddresses(t *testing.T) {
	for _, cfg := range []SMTPConfig{{Host: "smtp.example.com", From: "a@example.com", Mode: "plain"}, {Host: "smtp.example.com", From: "a@example.com\r\nBcc: x@example.com"}, {Host: "bad host", From: "a@example.com"}, {Host: "smtp.example.com", From: "a@example.com", Username: "only"}} {
		if _, err := NewSMTPSender(cfg); err == nil {
			t.Fatalf("accepted invalid config %+v", cfg)
		}
	}
}
