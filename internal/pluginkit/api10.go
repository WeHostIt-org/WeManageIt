package pluginkit

import (
	"fmt"
	"net/url"
	"strings"
)

// Plugin API 10 adds two small, generic things to connections:
//
//   - auth[].path: a Core-held credential may apply to one part of a host's
//     API only, such as /api/application/ and /api/client/ on one panel
//     that takes a different key for each. A request gets the entry whose
//     path is the longest prefix of its own; several entries for one host
//     are allowed when each has its own path.
//   - fields[].private on a url field: the address may be on a private
//     network (or this machine) only while the boolean connection field it
//     names is on. Without it, an address an administrator typed may be on
//     a private network, as before. Cloud metadata addresses never are.
//
// Earlier Cores refuse a manifest with a field they do not know, so both
// need api 10.

// AuthForRequest is the auth entry for a request to host and path: among
// the entries for the host whose when holds, the one with the longest path
// that starts the request's path (an entry without a path covers every
// path).
func (m *Manifest) AuthForRequest(host, path string, values map[string]string) (int, *Auth) {
	best, at := -1, -1
	for i := range m.Connection.Auth {
		a := &m.Connection.Auth[i]
		h := a.Host
		if strings.HasPrefix(h, "{") {
			h = URLHost(values[strings.Trim(h, "{}")])
		}
		if h == "" || !strings.EqualFold(h, host) || !WhenHolds(a.When, values) {
			continue
		}
		if a.Path != "" && !strings.HasPrefix(cleanPath(path), a.Path) {
			continue
		}
		if len(a.Path) > at {
			best, at = i, len(a.Path)
		}
	}
	if best < 0 {
		return -1, nil
	}
	return best, &m.Connection.Auth[best]
}

// CredentialPath is the path AuthForRequest matches for a request to u: the
// path as it is sent. A path a server may read differently than Core does
// (an encoded slash or backslash, a dot segment, an empty segment) matches
// no entry with a path, so a credential for one part of an API is never
// added to a request that might reach another part.
func CredentialPath(u *url.URL) string {
	p := u.EscapedPath()
	if p == "" {
		return "/"
	}
	lower := strings.ToLower(p)
	if strings.Contains(lower, "%2f") || strings.Contains(lower, "%5c") || strings.Contains(lower, "%2e") ||
		strings.Contains(p, "\\") || strings.Contains(p, "//") || cleanPath(p) != p {
		return ""
	}
	return p
}

// CheckAuthScheme refuses to add an entry's credential to a request whose
// scheme is not the one the credential is for: the scheme of the address
// an administrator typed for an entry on a url field's host, https for a
// fixed host. So a credential never leaves over plain http unless the
// administrator typed an http address.
func (m *Manifest) CheckAuthScheme(a *Auth, scheme string, values map[string]string) error {
	want := "https"
	if strings.HasPrefix(a.Host, "{") {
		u, err := url.Parse(strings.TrimSpace(values[strings.Trim(a.Host, "{}")]))
		if err != nil {
			return fmt.Errorf("The connection's address is not valid")
		}
		want = strings.ToLower(u.Scheme)
	}
	if !strings.EqualFold(scheme, want) {
		return fmt.Errorf("Core adds this connection's credential only to %s requests", want)
	}
	return nil
}

// cleanPath is a request path with dot segments resolved, so /api/client/../
// application/ cannot pick the client's credential for the application API.
func cleanPath(p string) string {
	if p == "" {
		return "/"
	}
	parts := []string{}
	for _, s := range strings.Split(p, "/") {
		switch s {
		case "", ".":
		case "..":
			if len(parts) > 0 {
				parts = parts[:len(parts)-1]
			}
		default:
			parts = append(parts, s)
		}
	}
	out := "/" + strings.Join(parts, "/")
	if strings.HasSuffix(p, "/") && out != "/" {
		out += "/"
	}
	return out
}

// PrivateURLs are the addresses an administrator typed that may be on a
// private network: NamedURLs, less any url field whose private switch
// (API 10) is off.
func (m *Manifest) PrivateURLs(values map[string]string) []string {
	off := map[string]bool{}
	for _, f := range m.Connection.Fields {
		if f.Type == "url" && f.Private != "" && strings.TrimSpace(values[f.Private]) != "true" {
			if v := strings.TrimSpace(values[f.ID]); v != "" {
				off[v] = true
			}
		}
	}
	out := []string{}
	for _, v := range m.NamedURLs(values) {
		if !off[strings.TrimSpace(v)] {
			out = append(out, v)
		}
	}
	return out
}

// api10Problems checks what API 10 adds.
func (m *Manifest) api10Problems(conn map[string]Field, bad func(string, ...any)) {
	for i, a := range m.Connection.Auth {
		if a.Path == "" {
			continue
		}
		if m.API < 10 {
			bad("connection auth %d: path needs api 10", i+1)
		}
		if !validAuthPath(a.Path) {
			bad("connection auth %d: path starts and ends with /, such as /api/client/, without dot segments, a query or spaces", i+1)
		}
		if a.Type == "session" || a.Type == "form-login" {
			bad("connection auth %d: a session covers its whole host, so it takes no path", i+1)
		}
	}
	for _, f := range m.Connection.Fields {
		if f.Private == "" {
			continue
		}
		if m.API < 10 {
			bad("connection field %q: private needs api 10", f.ID)
		}
		if g, ok := conn[f.Private]; !ok || g.Type != "boolean" {
			bad("connection field %q: private names a boolean field of the connection", f.ID)
		}
	}
}

func validAuthPath(p string) bool {
	if len(p) < 2 || len(p) > 200 || !strings.HasPrefix(p, "/") || !strings.HasSuffix(p, "/") || strings.Contains(p, "//") {
		return false
	}
	for _, s := range strings.Split(strings.Trim(p, "/"), "/") {
		if s == "." || s == ".." {
			return false
		}
	}
	return !strings.ContainsAny(p, "?#% \t\\")
}
