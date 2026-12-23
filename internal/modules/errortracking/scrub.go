package errortracking

import (
	"net/url"
	"regexp"
	"strings"
)

// This file removes secrets and personal data from an event before anything
// of it is stored, alerted on or logged. It cannot know every secret, so it
// leaves out what is rarely needed (cookies, most headers, request bodies
// and variables) and masks the rest by name and by shape.

const removed = "[removed]"

// Privacy is what a project keeps of an event.
type Privacy struct {
	// KeepEmails, KeepAddresses and KeepBodies turn a default off:
	// email addresses, IP addresses and request bodies are removed unless
	// chosen. KeepVariables keeps the local variables of stack frames.
	KeepEmails    bool `json:"keepEmails"`
	KeepAddresses bool `json:"keepAddresses"`
	KeepBodies    bool `json:"keepBodies"`
	KeepVariables bool `json:"keepVariables"`
	// Names are further names whose values are removed, and Patterns
	// further texts (regular expressions).
	Names    []string `json:"names"`
	Patterns []string `json:"patterns"`
}

var (
	// secretName matches names whose value is a secret.
	secretName = regexp.MustCompile(`(?i)(passw|pwd|passphrase|secret|token|api[_.\-]?key|access[_.\-]?key|private[_.\-]?key|authorization|\bauth\b|credential|cookie|session|csrf|xsrf|signature|jwt|otp|card[_.\-]?n|cvv|cvc|\bpin\b|\bssn\b|\biban\b|\bdsn\b|connection[_.\-]?string)`)
	// secretText matches secrets by their shape.
	secretText = []*regexp.Regexp{
		regexp.MustCompile(`(?s)-----BEGIN [A-Z ]*PRIVATE KEY-----.*?(-----END [A-Z ]*PRIVATE KEY-----|$)`),
		regexp.MustCompile(`\beyJ[A-Za-z0-9_\-]{8,}\.[A-Za-z0-9_\-]{8,}(\.[A-Za-z0-9_\-]*)?`),
		regexp.MustCompile(`(?i)\b(bearer|basic|digest|token)\s+[A-Za-z0-9._~+/=\-]{12,}`),
		regexp.MustCompile(`\b(gh[pousr]_|github_pat_|gl[a-z]{2,8}-|xox[abeoprs]-|sk-|sk_(live|test)_|rk_(live|test)_|whsec_|npm_|pypi-|dop_v1_|hvs\.|AIza|ya29\.|wmi[a-z]*_)[A-Za-z0-9_\-.]{12,}`),
		regexp.MustCompile(`\b(AKIA|ASIA)[A-Z0-9]{16}\b`),
	}
	// assigned matches a secret written as name=value or "name": "value".
	assigned = regexp.MustCompile(`(?i)([\w.\-]*(?:passw|pwd|passphrase|secret|token|api[_\-]?key|access[_\-]?key|private[_\-]?key|credential|cookie|session|csrf|signature)[\w.\-]*["']?\s*[:=]\s*)("[^"]*"|'[^']*'|[^\s,;&"'})\]]+)`)
	// userinfo is a name and password in an address.
	userinfo = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.\-]*://)[^\s/@:]*(?::[^\s/@]*)?@`)
	email    = regexp.MustCompile(`(?i)[a-z0-9._%+\-]{1,64}(@|%40)([a-z0-9\-]+\.)+[a-z][a-z0-9\-]+`)
	// A dotted number after a word and a slash is a version (Chrome/140.0.0.0).
	ipv4   = regexp.MustCompile(`(^|[^\w./]|(?:^|\W)/)(?:(?:25[0-5]|2[0-4]\d|1?\d?\d)\.){3}(?:25[0-5]|2[0-4]\d|1?\d?\d)\b`)
	ipv6   = regexp.MustCompile(`(?i)(?:[0-9a-f]{1,4}:){7}[0-9a-f]{1,4}|(?:[0-9a-f]{1,4}:){1,7}:(?:[0-9a-f]{1,4}(?::[0-9a-f]{1,4}){0,6})?|::(?:[0-9a-f]{1,4}:){1,6}[0-9a-f]{1,4}`)
	digits = regexp.MustCompile(`\b\d(?:[ \-]?\d){12,18}\b`)
	// headerKept are the request headers worth keeping; no other is.
	headerKept = map[string]bool{"accept": true, "accept-language": true, "content-length": true, "content-type": true, "host": true, "origin": true, "referer": true, "user-agent": true, "x-request-id": true}
)

// scrubber removes what a project does not keep.
type scrubber struct {
	Privacy
	names    []string
	patterns []*regexp.Regexp
}

func newScrubber(p Privacy) scrubber {
	s := scrubber{Privacy: p}
	for _, n := range p.Names {
		s.names = append(s.names, strings.ToLower(n))
	}
	for _, x := range p.Patterns {
		if re, err := regexp.Compile(x); err == nil {
			s.patterns = append(s.patterns, re)
		}
	}
	return s
}

func (s scrubber) secretName(name string) bool {
	if secretName.MatchString(name) {
		return true
	}
	name = strings.ToLower(name)
	for _, n := range s.names {
		if strings.Contains(name, n) {
			return true
		}
	}
	return false
}

// luhn says whether digits could be a payment card's number.
func luhn(s string) bool {
	sum, n := 0, 0
	for i := len(s) - 1; i >= 0; i-- {
		if s[i] < '0' || s[i] > '9' {
			continue
		}
		d := int(s[i] - '0')
		if n%2 == 1 {
			if d *= 2; d > 9 {
				d -= 9
			}
		}
		sum += d
		n++
	}
	return n >= 13 && sum%10 == 0
}

// text removes secrets and personal data from any text.
func (s scrubber) text(v string) string {
	if v == "" {
		return v
	}
	for _, re := range secretText {
		v = re.ReplaceAllString(v, removed)
	}
	v = userinfo.ReplaceAllString(v, "${1}"+removed+"@")
	v = assigned.ReplaceAllStringFunc(v, func(a string) string {
		p := assigned.FindStringSubmatch(a)
		// What was removed before stays as it is.
		if strings.HasPrefix(p[2], strings.TrimSuffix(removed, "]")) {
			return a
		}
		return p[1] + removed
	})
	if !s.KeepEmails {
		v = email.ReplaceAllString(v, "[email]")
	}
	v = digits.ReplaceAllStringFunc(v, func(d string) string {
		if luhn(d) {
			return removed
		}
		return d
	})
	if !s.KeepAddresses {
		v = ipv4.ReplaceAllString(v, "${1}[address]")
		v = ipv6.ReplaceAllStringFunc(v, func(a string) string {
			// Without a digit it is more likely a name, such as a::b.
			if strings.ContainsAny(a, "0123456789") {
				return "[address]"
			}
			return a
		})
	}
	for _, re := range s.patterns {
		v = re.ReplaceAllString(v, removed)
	}
	return v
}

// version is text for versions, which can look like addresses: 1.2.3.4 and
// shop@1.4.beta.
func (s scrubber) version(v string) string {
	s.KeepAddresses = true
	if _, after, ok := strings.Cut(v, "@"); ok && after != "" && strings.ContainsAny(after[:1], "0123456789v") {
		s.KeepEmails = true
	}
	return s.text(v)
}

func (s scrubber) lines(l []string) []string {
	for i := range l {
		l[i] = s.text(l[i])
	}
	return l
}

func (s scrubber) table(m map[string]string) map[string]string {
	out := make(map[string]string, len(m))
	for k, v := range m {
		if v != "" && s.secretName(k) {
			v = removed
		}
		if strings.HasSuffix(strings.ToLower(k), "version") {
			out[s.text(k)] = s.version(v)
			continue
		}
		out[s.text(k)] = s.text(v)
	}
	return out
}

// address removes secrets from an address: its query's by their names.
func (s scrubber) address(raw string) string {
	path, query, has := strings.Cut(raw, "?")
	if !has {
		return s.text(raw)
	}
	query, _, _ = strings.Cut(query, "#")
	parts := strings.Split(query, "&")
	for i, p := range parts {
		name, _, valued := strings.Cut(p, "=")
		plain, err := url.QueryUnescape(name)
		if err != nil {
			plain = name
		}
		if valued && s.secretName(plain) {
			parts[i] = name + "=" + removed
		}
	}
	return s.text(path + "?" + strings.Join(parts, "&"))
}

// event scrubs everything of an event that is kept.
func (s scrubber) event(e *Event) {
	for _, t := range []*string{&e.Environment, &e.Logger, &e.Transaction, &e.Server, &e.Message, &e.Platform, &e.template} {
		*t = s.text(*t)
	}
	e.Release, e.Library = s.version(e.Release), s.version(e.Library)
	for i := range e.fingerprint {
		e.fingerprint[i] = s.text(e.fingerprint[i])
	}
	for i := range e.Exceptions {
		x := &e.Exceptions[i]
		x.Type, x.Value, x.Module = s.text(x.Type), s.text(x.Value), s.text(x.Module)
		for j := range x.Frames {
			f := &x.Frames[j]
			f.Function, f.Module, f.File, f.Code = s.text(f.Function), s.text(f.Module), s.address(f.File), s.text(f.Code)
			f.Before, f.After = s.lines(f.Before), s.lines(f.After)
			if s.KeepVariables {
				f.Vars = s.table(f.Vars)
			} else {
				f.Vars = nil
			}
		}
	}
	for i := range e.Crumbs {
		c := &e.Crumbs[i]
		c.Category, c.Message, c.Data = s.text(c.Category), s.text(c.Message), s.addresses(c.Data)
	}
	if r := e.Request; r != nil {
		r.Method, r.URL = s.text(r.Method), s.address(r.URL)
		kept := map[string]string{}
		for k, v := range r.Headers {
			// Some libraries send a header's values as a list.
			name := strings.TrimSuffix(strings.ToLower(k), ".0")
			if headerKept[name] {
				kept[name] = s.address(v)
			}
		}
		r.Headers = kept
		switch {
		case !s.KeepBodies:
			r.Data = ""
		case r.Data != "":
			r.Data = s.text(r.Data)
		}
	}
	person := map[string]string{}
	for k, v := range e.User {
		switch k {
		case "ip_address":
			if s.KeepAddresses && v != "{{auto}}" {
				person[k] = v
			}
		case "email", "username", "name":
			if s.KeepEmails {
				person[k] = s.text(v)
			}
		case "id":
			person[k] = s.text(v)
		}
	}
	if e.User = person; len(person) == 0 {
		e.User = nil
	}
	e.Tags, e.Contexts, e.Extra = s.addresses(e.Tags), s.table(e.Contexts), s.table(e.Extra)
}

// addresses is table for values that are often web addresses.
func (s scrubber) addresses(m map[string]string) map[string]string {
	out := s.table(m)
	for k, v := range out {
		if strings.Contains(v, "?") {
			out[k] = s.address(v)
		}
	}
	return out
}
