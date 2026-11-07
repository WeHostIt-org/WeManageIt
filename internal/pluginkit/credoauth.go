package pluginkit

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

// Plugin OAuth2 and hosts built from a credential's fields: a tenant's
// own address (HaloPSA's {url}/auth/token, Shopify's {shop}.myshopify.com),
// a data centre (Zoho's accounts.zoho.{dc}), or a scope naming an
// environment (Dataverse's {url}/user_impersonation).

// hostSafe is what a text or select field's value may be when it fills
// in an address or a scope: a host name or a part of one.
var hostSafe = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]{0,251}[A-Za-z0-9])?$`)

// tokenPrefixPattern is an OAuth2 token's prefix (Zoho-oauthtoken).
var tokenPrefixPattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9._-]{0,39}$`)

// ExpandField fills a template from a credential's values: a url field
// at the very start becomes its address without a trailing slash; every
// other field must hold a host name or a part of one, so it cannot
// change which host the template names. urlFields are the type's url
// fields.
func ExpandField(t string, values map[string]string, urlFields []string) (string, error) {
	var bad error
	first := true
	out := templateField.ReplaceAllStringFunc(t, func(s string) string {
		name := strings.Trim(s, "{}")
		v := strings.TrimSpace(values[name])
		atStart := first && strings.HasPrefix(t, s)
		first = false
		if atStart && contains(urlFields, name) {
			u, err := url.Parse(v)
			if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
				bad = fmt.Errorf("%s is not an address", name)
				return ""
			}
			return strings.TrimRight(v, "/")
		}
		if !hostSafe.MatchString(v) {
			bad = fmt.Errorf("%s must be a host name, such as example.com", name)
			return ""
		}
		return v
	})
	return out, bad
}

// OAuth2 templates are checked as addresses whose host is fixed, starts
// with a url field, or is filled in by text and select fields.
func (m *Manifest) oauthTemplateProblems(ow, name, v string, need bool, f map[string]Field, bad func(string, ...any)) {
	if v == "" {
		if need {
			bad("%s: %s is required", ow, name)
		}
		return
	}
	for i, sm := range templateField.FindAllStringSubmatchIndex(v, -1) {
		id := v[sm[2]:sm[3]]
		x, ok := f[id]
		switch {
		case !ok:
			bad("%s: %s names %q, which is not a field of the credential", ow, name, id)
		case x.Type == "secret":
			bad("%s: %s names %q, a secret", ow, name, id)
		case x.Type == "url" && (i > 0 || sm[0] != 0):
			bad("%s: %s names the url field %q; a url field starts an address", ow, name, id)
		case x.Type != "url" && x.Type != "text" && x.Type != "select":
			bad("%s: %s names %q; addresses are filled in by url, text and select fields", ow, name, id)
		}
	}
	if strings.HasPrefix(v, "{") {
		if x := f[strings.Trim(v[:max(strings.Index(v, "}"), 0)+1], "{}")]; x.Type == "url" {
			return
		}
	}
	u, err := url.Parse(templateField.ReplaceAllString(v, "x"))
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.Fragment != "" {
		bad("%s: %s is an absolute https address", ow, name)
	}
}

// scopeProblems checks scopes, which may name fields as addresses do.
func (m *Manifest) scopeProblems(ow string, scopes []string, f map[string]Field, bad func(string, ...any)) {
	for _, s := range scopes {
		for i, sm := range templateField.FindAllStringSubmatchIndex(s, -1) {
			id := s[sm[2]:sm[3]]
			x, ok := f[id]
			switch {
			case !ok:
				bad("%s: scope %q names %q, which is not a field of the credential", ow, s, id)
			case x.Type == "secret":
				bad("%s: scope %q names %q, a secret", ow, s, id)
			case x.Type == "url" && (i > 0 || sm[0] != 0):
				bad("%s: scope %q names the url field %q; a url field starts a scope", ow, s, id)
			}
		}
		if strings.ContainsAny(s, " \t\r\n") {
			bad("%s: scope %q holds a space; give each scope on its own", ow, s)
		}
	}
}

// HostChoices expands a credential host template over select fields:
// www.zohoapis.{dc} for every data centre dc offers. Templates over other
// fields give nil.
func HostChoices(h string, f map[string]Field) []string {
	out := []string{h}
	for _, sm := range templateField.FindAllStringSubmatch(h, -1) {
		x, ok := f[sm[1]]
		if !ok || x.Type != "select" || len(x.Options) == 0 {
			return nil
		}
		next := []string{}
		for _, o := range out {
			for _, opt := range x.Options {
				next = append(next, strings.ReplaceAll(o, sm[0], opt.Value))
			}
		}
		out = next
	}
	return out
}

// credentialHostProblems checks a credential type's host: a host, a
// *.domain, {url field}, or a template over select fields whose every
// choice is a host in egress (Zoho's data centres).
func credentialHostProblems(w, h string, f map[string]Field, egress map[string]bool, bad func(string, ...any)) {
	if strings.HasPrefix(h, "{") && strings.HasSuffix(h, "}") && strings.Count(h, "{") == 1 {
		if x, ok := f[strings.Trim(h, "{}")]; !ok || x.Type != "url" {
			bad("%s: host %q: {field} names a url field of the credential", w, h)
		}
		return
	}
	if strings.Contains(h, "{") {
		choices := HostChoices(h, f)
		if choices == nil {
			bad("%s: host %q: a host built from fields uses select fields, whose choices are known", w, h)
			return
		}
		if len(choices) > 50 {
			bad("%s: host %q: up to 50 choices", w, h)
		}
		for _, c := range choices {
			if !validHost(c) {
				bad("%s: host %q: choice %q is not a host name", w, h, c)
			} else if !egressCovers(egress, c) {
				bad("%s: host %q: choice %q must also be in egress", w, h, c)
			}
		}
		return
	}
	if !validHost(h) && !(strings.HasPrefix(h, "*.") && validHost(h[2:]) && strings.Contains(h[2:], ".")) {
		bad("%s: host %q: a host name, *.domain or host:port", w, h)
	}
	if !egressCovers(egress, h) {
		bad("%s: host %q must also be in egress", w, h)
	}
}
