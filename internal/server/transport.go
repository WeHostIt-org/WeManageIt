package server

import (
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"

	"wemanageit/internal/platform"
)

// Transport wraps Core's HTTPS handler. hsts reports whether a request may
// carry Strict-Transport-Security (for a year): only over HTTPS, and only
// with a certificate browsers trust for the requested name.
func Transport(next http.Handler, hsts func(*http.Request) bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS != nil && hsts != nil && hsts(r) {
			w.Header().Set("Strict-Transport-Security", "max-age=31536000")
		}
		next.ServeHTTP(w, r)
	})
}

// StatusProofPath is where status domains answer their routing proof.
const StatusProofPath = "/.well-known/wemanageit-status/"

// Plain says how a plain HTTP request reached Core's HTTPS port.
type Plain string

const (
	// PlainLoopback came from this machine (health checks, Actions).
	PlainLoopback Plain = "loopback"
	// PlainProxy came from a reverse proxy that terminated HTTPS.
	PlainProxy Plain = "proxy"
	// PlainRedirected was sent to HTTPS.
	PlainRedirected Plain = "redirected"
)

// PlainHTTP handles requests that arrive without TLS on Core's HTTPS port.
// Loopback requests and requests a reverse proxy forwarded after
// terminating HTTPS (X-Forwarded-Proto or Forwarded proto=https) are served;
// everything else is redirected to HTTPS at the address the client used
// (the same host and port, which differ from Core's own behind port
// mapping), so nothing but the redirect itself travels unencrypted.
// challenge, when set, answers ACME http-01 challenges first; status
// domains' routing proofs (StatusProofPath) are served without a redirect
// too. observe, when set, counts each kind.
func PlainHTTP(next http.Handler, challenge func(http.Handler) http.Handler, observe func(Plain)) http.Handler {
	var redirect http.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host == "" || strings.ContainsAny(r.Host, "/\\@ ") {
			http.Error(w, "Use HTTPS", http.StatusBadRequest)
			return
		}
		code := http.StatusMovedPermanently
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			code = http.StatusPermanentRedirect
		}
		http.Redirect(w, r, "https://"+r.Host+r.URL.RequestURI(), code)
	})
	if challenge != nil {
		redirect = challenge(redirect)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS != nil {
			next.ServeHTTP(w, r)
			return
		}
		kind := PlainRedirected
		switch {
		case platform.Loopback(r):
			kind = PlainLoopback
		case platform.ForwardedHTTPS(r):
			kind = PlainProxy
		}
		if observe != nil {
			observe(kind)
		}
		// A status domain's routing proof is answered on any host without
		// redirecting, like ACME's http-01 challenge: it is public and
		// proves only that the name reaches this Core.
		if kind == PlainRedirected && !strings.HasPrefix(r.URL.Path, StatusProofPath) {
			redirect.ServeHTTP(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// LoopbackOnly serves only connections from this machine: the plain HTTP
// listener beside HTTPS, used by health checks and Actions.
func LoopbackOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !platform.Loopback(r) {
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
		host = strings.Trim(host, "[]")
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

// CheckCallback refuses a callback address (ACTIONS_API_URL) whose scheme
// does not match the listener it names on this machine: https:// to a plain
// HTTP listener fails in clients with errors such as rustls'
// InvalidContentType, far from the cause. listen is Core's address, local
// its loopback plain listener ("" when there is none), and tlsOn whether
// listen serves HTTPS (it then also redirects plain HTTP, and serves it from
// loopback, so http:// to it works too).
func CheckCallback(raw, listen, local string, tlsOn bool) error {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("%q is not an http:// or https:// address", raw)
	}
	ip := net.ParseIP(u.Hostname())
	if u.Hostname() != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return nil
	}
	port := u.Port()
	if port == "" {
		port = map[string]string{"http": "80", "https": "443"}[u.Scheme]
	}
	_, listenPort, _ := net.SplitHostPort(listen)
	_, localPort, _ := net.SplitHostPort(local)
	switch {
	case u.Scheme == "https" && local != "" && port == localPort:
		return fmt.Errorf("%s serves plain HTTP on this machine (LOCAL_ADDR); use http://%s", local, u.Host)
	case u.Scheme == "https" && !tlsOn && port == listenPort:
		return fmt.Errorf("Core serves plain HTTP on port %s (TLS=off); use http://%s", port, u.Host)
	}
	return nil
}

// PlainDirect is plain HTTP that Core served with TLS off, neither from
// this machine nor from a proxy that says it terminated HTTPS.
const PlainDirect Plain = "direct"

// ObservePlain counts how requests reach Core when it serves plain HTTP
// (TLS=off), so the encryption status can tell a proxy setup from clients
// talking to Core in the clear.
func ObservePlain(next http.Handler, observe func(Plain)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case platform.Loopback(r):
			observe(PlainLoopback)
		case platform.ForwardedHTTPS(r):
			observe(PlainProxy)
		default:
			observe(PlainDirect)
		}
		next.ServeHTTP(w, r)
	})
}
