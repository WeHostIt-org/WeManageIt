package errortracking

import (
	"crypto/sha256"
	"net/url"
	"path"
	"regexp"
	"strings"
)

// This file decides which events are the same error.

// Rule groups events a project's own way: those whose field matches get
// Group as their fingerprint, in which {{ default }} stands for the usual
// grouping and {{ type }}, {{ transaction }} and {{ environment }} for the
// event's.
type Rule struct {
	// Field is type, message, file, transaction, logger or release.
	Field string `json:"field"`
	// Match is a text in which * matches anything.
	Match string `json:"match"`
	Group string `json:"group"`
}

var (
	reUUID   = regexp.MustCompile(`(?i)\b[0-9a-f]{8}-?(?:[0-9a-f]{4}-?){3}[0-9a-f]{12}\b`)
	reHex    = regexp.MustCompile(`(?i)\b(?:0x[0-9a-f]+|[0-9a-f]*\d[0-9a-f]*[a-f][0-9a-f]{5,}|[0-9a-f]*[a-f][0-9a-f]*\d[0-9a-f]{5,})\b`)
	reQuoted = regexp.MustCompile("\"[^\"]*\"|'[^']*'|`[^`]*`")
	reNumber = regexp.MustCompile(`\d+`)
	reBuild  = regexp.MustCompile(`(?i)([.\-_])[0-9a-z_]*\d[0-9a-z_]*(\.(?:chunk\.|min\.|bundle\.)*[mc]?js)$`)
	reLambda = regexp.MustCompile(`(?i)(\$\d+|<lambda_?\w*>|\{closure[^}]*\}|\.func\d+(\.\d+)*|__\d+)`)
)

// plain removes from a message what differs between two events of the same
// error: numbers, IDs and quoted values.
func plain(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	s = reUUID.ReplaceAllString(s, "<id>")
	s = reQuoted.ReplaceAllString(s, "<text>")
	s = reHex.ReplaceAllString(s, "<hex>")
	return reNumber.ReplaceAllString(s, "<n>")
}

// place is a frame's file without what changes from build to build and
// from server to server.
func place(f Frame) string {
	if f.Module != "" {
		return reLambda.ReplaceAllString(f.Module, "")
	}
	s := f.File
	if u, err := url.Parse(s); err == nil && u.Host != "" {
		s = u.Path
	}
	s, _, _ = strings.Cut(strings.ReplaceAll(s, `\`, "/"), "?")
	s = reBuild.ReplaceAllString(s, "$1*$2")
	// Two parts of the path tell files apart; what is above them is where
	// the application was installed.
	dir, base := path.Split(s)
	if parent := path.Base(dir); parent != "." && parent != "/" {
		return parent + "/" + base
	}
	return base
}

// usual is the usual grouping: the errors' types with the calls in the
// application's own code, or the message when there is no stack trace.
func usual(e *Event) []string {
	out := []string{}
	for _, x := range e.Exceptions {
		out = append(out, "type", x.Type)
		if x.Type == "" {
			out = append(out, plain(x.Value))
		}
		calls := func(own bool) []string {
			var list []string
			last := ""
			for _, f := range x.Frames {
				if own && !f.InApp {
					continue
				}
				call := place(f) + ":" + reLambda.ReplaceAllString(f.Function, "")
				// Recursion of another depth is the same error.
				if call != last {
					list = append(list, call)
				}
				last = call
			}
			return list
		}
		list := calls(true)
		if len(list) == 0 {
			list = calls(false)
		}
		if len(list) == 0 {
			out = append(out, "message", plain(x.Value))
		}
		out = append(out, list...)
	}
	if len(e.Exceptions) == 0 {
		m := e.template
		if m == "" {
			m = e.Message
		}
		out = append(out, "message", plain(m))
	}
	return out
}

// matches says whether text matches a pattern in which * is anything,
// whatever the case.
func matches(pattern, text string) bool {
	parts := strings.Split(strings.ToLower(pattern), "*")
	text = strings.ToLower(text)
	if len(parts) == 1 {
		return parts[0] == text
	}
	if !strings.HasPrefix(text, parts[0]) {
		return false
	}
	text = text[len(parts[0]):]
	for _, p := range parts[1 : len(parts)-1] {
		i := strings.Index(text, p)
		if i < 0 {
			return false
		}
		text = text[i+len(p):]
	}
	return strings.HasSuffix(text, parts[len(parts)-1])
}

func (r Rule) applies(e *Event) bool {
	switch r.Field {
	case "type":
		for _, x := range e.Exceptions {
			if matches(r.Match, x.Type) {
				return true
			}
		}
	case "message":
		if e.Message != "" && matches(r.Match, e.Message) {
			return true
		}
		for _, x := range e.Exceptions {
			if matches(r.Match, x.Value) {
				return true
			}
		}
	case "file":
		for _, x := range e.Exceptions {
			for _, f := range x.Frames {
				if matches(r.Match, f.File) {
					return true
				}
			}
		}
	case "transaction":
		return matches(r.Match, e.Transaction)
	case "logger":
		return matches(r.Match, e.Logger)
	case "release":
		return matches(r.Match, e.Release)
	}
	return false
}

// groupHash is the same for events of the same error: by the project's
// rules, then by what the application asked for, then the usual way.
func groupHash(e *Event, rules []Rule) []byte {
	parts := e.fingerprint
	for _, r := range rules {
		if r.applies(e) {
			parts = []string{r.Group}
			break
		}
	}
	h := sha256.New()
	write := func(s string) {
		h.Write([]byte(s))
		h.Write([]byte{0})
	}
	if len(parts) == 0 {
		parts = []string{"{{ default }}"}
	}
	kind := ""
	if n := len(e.Exceptions); n > 0 {
		kind = e.Exceptions[n-1].Type
	}
	for _, p := range parts {
		switch compact := strings.ReplaceAll(p, " ", ""); {
		case compact == "{{default}}":
			for _, s := range usual(e) {
				write(s)
			}
		default:
			for from, to := range map[string]string{"type": kind, "transaction": e.Transaction, "environment": e.Environment} {
				p = strings.NewReplacer("{{ "+from+" }}", to, "{{"+from+"}}", to).Replace(p)
			}
			write("custom:" + p)
		}
	}
	return h.Sum(nil)
}

// title is an issue's name, and where it happens.
func title(e *Event) (name, culprit string) {
	if n := len(e.Exceptions); n > 0 {
		x := e.Exceptions[n-1]
		name = x.Type
		if first, _, _ := strings.Cut(x.Value, "\n"); first != "" {
			name = strings.TrimPrefix(name+": "+first, ": ")
		}
		for i := len(x.Frames) - 1; i >= 0 && culprit == ""; i-- {
			if f := x.Frames[i]; f.InApp || i == 0 {
				culprit = place(f)
				if f.Function != "" {
					culprit = f.Function + " in " + culprit
				}
			}
		}
	}
	if name == "" {
		name, _, _ = strings.Cut(strings.TrimSpace(e.Message), "\n")
	}
	if name == "" {
		name = "Unnamed error"
	}
	if culprit == "" {
		culprit = e.Transaction
	}
	return line(name, 300), line(culprit, 300)
}
