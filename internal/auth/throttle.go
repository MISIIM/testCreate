package auth

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"
)

// SetTrustedProxyCIDRs must be called at startup, before serving requests.
// Forwarded headers are trusted only from an explicitly listed immediate peer.
func (s *Service) SetTrustedProxyCIDRs(cidrs string) error {
	var networks []*net.IPNet
	for _, entry := range strings.Split(cidrs, ",") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		_, network, err := net.ParseCIDR(entry)
		if err != nil {
			return fmt.Errorf("invalid trusted proxy CIDR %q", entry)
		}
		networks = append(networks, network)
	}
	s.trustedProxies = networks
	return nil
}

func (s *Service) trustedProxy(ip net.IP) bool {
	for _, network := range s.trustedProxies {
		if network.Contains(ip) {
			return true
		}
	}
	return false
}

func (s *Service) clientIP(r *http.Request) string {
	peer, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		peer = r.RemoteAddr
	}
	ip := net.ParseIP(peer)
	if ip == nil {
		return "unknown"
	}
	if !s.trustedProxy(ip) {
		return ip.String()
	}
	forwarded := strings.Join(r.Header.Values("X-Forwarded-For"), ",")
	if forwarded == "" {
		forwarded = r.Header.Get("X-Real-IP")
	}
	if len(forwarded) == 0 || len(forwarded) > 1024 {
		return ip.String()
	}
	parts := strings.Split(forwarded, ",")
	if len(parts) > 32 {
		return ip.String()
	}
	peerIP := ip.String()
	for i := len(parts) - 1; i >= 0; i-- {
		next := net.ParseIP(strings.TrimSpace(parts[i]))
		if next == nil {
			return peerIP
		}
		ip = next
		if !s.trustedProxy(ip) {
			return ip.String()
		}
	}
	return ip.String()
}

// allowDB is a fixed window shared across server instances and restarts. It
// fails closed when storage fails, and stores neither IPs nor phone numbers.
func (s *Service) allowDB(ctx context.Context, scope, identity string, limit int, window time.Duration) (bool, error) {
	mac := hmac.New(sha256.New, s.Secret)
	_, _ = mac.Write([]byte(scope + "\x00" + identity))
	key := mac.Sum(nil)
	var allowed bool
	err := s.DB.InPlainTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `INSERT INTO auth_rate_limits(key_hash, attempts, expires_at)
		VALUES ($1, 1, now() + $2::interval)
		ON CONFLICT (key_hash) DO UPDATE SET
		 attempts = CASE WHEN auth_rate_limits.expires_at <= now() THEN 1 WHEN auth_rate_limits.attempts > $3 THEN auth_rate_limits.attempts ELSE auth_rate_limits.attempts + 1 END,
		 expires_at = CASE WHEN auth_rate_limits.expires_at <= now() THEN now() + $2::interval ELSE auth_rate_limits.expires_at END
		RETURNING attempts <= $3`, key, window.String(), limit).Scan(&allowed)
	})
	if err != nil {
		return false, err
	}
	// Amortized bounded cleanup, never on the request's critical path for auth.
	if s.throttleCalls.Add(1)%256 == 0 {
		_, _ = s.DB.SQL().ExecContext(ctx, `DELETE FROM auth_rate_limits WHERE expires_at < now() AND key_hash IN
			(SELECT key_hash FROM auth_rate_limits WHERE expires_at < now() ORDER BY expires_at LIMIT 256)`)
	}
	return allowed, nil
}

func (s *Service) allowPair(r *http.Request, kind, mobile string, ipLimit, phoneLimit int) bool {
	for _, spec := range []struct {
		scope, value string
		limit        int
	}{
		{kind + ":ip", s.clientIP(r), ipLimit}, {kind + ":phone", mobile, phoneLimit},
	} {
		ok, err := s.allowDB(r.Context(), spec.scope, spec.value, spec.limit, 10*time.Minute)
		if err != nil {
			s.Log.Error("Authentication throttle unavailable", "error", err)
			return false
		}
		if !ok {
			return false
		}
	}
	return true
}
