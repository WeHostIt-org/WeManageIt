package server

import (
	"net"
	"net/http"

	"wemanageit/internal/platform"
)

// Transport wraps Core's HTTPS handler. hsts asks browsers to use HTTPS only
// for a year; turn it on only with a certificate they trust.
func Transport(next http.Handler, hsts bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hsts {
			w.Header().Set("Strict-Transport-Security", "max-age=31536000")
		}
		next.ServeHTTP(w, r)
	})
}

// LoopbackOnly serves only connections from this machine: the plain HTTP
// listener beside HTTPS, used by health checks and Actions.
func LoopbackOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, _, err := net.SplitHostPort(r.RemoteAddr)
		if ip := net.ParseIP(host); err != nil || ip == nil || !ip.IsLoopback() {
			platform.Error(w, 403, "This listener only accepts connections from this machine")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// RedirectHTTPS sends plain HTTP requests to the same address over HTTPS on
// port (omitted when it is 443).
func RedirectHTTPS(port string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := r.Host
		if h, _, err := net.SplitHostPort(r.Host); err == nil {
			host = h
		}
		if host == "" {
			http.Error(w, "Use HTTPS", http.StatusBadRequest)
			return
		}
		if port != "" && port != "443" {
			host = net.JoinHostPort(host, port)
		} else if net.ParseIP(host) != nil && net.ParseIP(host).To4() == nil {
			host = "[" + host + "]"
		}
		code := http.StatusMovedPermanently
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			code = http.StatusPermanentRedirect
		}
		http.Redirect(w, r, "https://"+host+r.URL.RequestURI(), code)
	})
}
