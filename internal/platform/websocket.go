package platform

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
)

// ErrWebSocketQuery rejects credentials or options in a WebSocket URL.
var ErrWebSocketQuery = errors.New("WebSocket credentials and options must not appear in query strings")

// WebSocketOrigin applies the origin rules shared by WebSocket endpoints.
// Browser cookies require an exact origin, including scheme. Non-browser
// clients can omit Origin and authenticate with their Authorization header.
// Forwarded headers are not trusted: TLS proxies must preserve the public Host.
func WebSocketOrigin(r *http.Request, secure bool) error {
	if origin := r.Header.Get("Origin"); origin != "" {
		u, err := url.Parse(origin)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || !strings.EqualFold(u.Host, r.Host) || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil || ((r.TLS != nil || secure) && u.Scheme != "https") {
			return errors.New("Cross-origin WebSocket rejected")
		}
	} else if r.Header.Get("Authorization") == "" {
		return errors.New("Browser WebSockets require Origin")
	}
	if r.URL.RawQuery != "" {
		return ErrWebSocketQuery
	}
	return nil
}
