package platform

import (
	"net"
	"net/http"
	"strings"
)

// Loopback reports whether a request came from this machine.
func Loopback(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	ip := net.ParseIP(host)
	return err == nil && ip != nil && ip.IsLoopback()
}

// ForwardedHTTPS reports whether a reverse proxy says the client used HTTPS
// (X-Forwarded-Proto or Forwarded proto=https, first hop). Clients can set
// these headers themselves, so use it only to describe a connection or to
// choose not to redirect, never to grant anything.
func ForwardedHTTPS(r *http.Request) bool {
	if strings.EqualFold(strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Proto"), ",")[0]), "https") {
		return true
	}
	for _, part := range strings.Split(strings.Split(r.Header.Get("Forwarded"), ",")[0], ";") {
		k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
		if ok && strings.EqualFold(k, "proto") && strings.EqualFold(strings.Trim(v, `"`), "https") {
			return true
		}
	}
	return false
}

// RequestTransport says how a request reached Core: "tls" (HTTPS to Core),
// "proxy" (plain HTTP from a reverse proxy that says it terminated HTTPS),
// "local" (plain HTTP from this machine) or "plain" (plain HTTP over a
// network).
func RequestTransport(r *http.Request) string {
	switch {
	case r.TLS != nil:
		return "tls"
	case ForwardedHTTPS(r):
		return "proxy"
	case Loopback(r):
		return "local"
	}
	return "plain"
}
