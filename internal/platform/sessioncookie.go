package platform

import "net/http"

// HostCookiePrefix names cookies the browser keeps to this exact origin:
// Secure, Path=/ and no Domain, so a sibling subdomain cannot set or
// shadow them. Core uses it for its cookies whenever they are Secure.
const HostCookiePrefix = "__Host-"

// SessionCookie is the browser session cookie's base name.
const SessionCookie = "wmi_session"

// CookieValue reads a Core cookie by base name: the __Host- name first,
// then the plain name older sessions (and plain-HTTP setups) use. legacy
// says the value came from the plain name.
func CookieValue(r *http.Request, name string) (value string, legacy bool) {
	if c, err := r.Cookie(HostCookiePrefix + name); err == nil && c.Value != "" {
		return c.Value, false
	}
	if c, err := r.Cookie(name); err == nil {
		return c.Value, true
	}
	return "", false
}

// HasSessionCookie reports whether a request carries a session cookie.
func HasSessionCookie(r *http.Request) bool {
	v, _ := CookieValue(r, SessionCookie)
	return v != ""
}
