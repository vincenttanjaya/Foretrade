package auth

import (
	"net/http"
	"time"
)

// ClientNetwork is the rate-limit key of r's client, as the sign-in limiter
// uses it: its address behind any trusted proxy, or an IPv6 client's /64.
func (s *Service) ClientNetwork(r *http.Request) string {
	return network(clientIP(r, s.TrustedProxies))
}

// NewLimiter is the sign-in limiter for another package: it reports whether
// key may go on, at most max times per window.
func NewLimiter(max int, per time.Duration) func(key string) bool {
	l := &limiter{max: max, window: per, hits: map[string]*window{}}
	return func(key string) bool { return l.allow(key, time.Now()) }
}
