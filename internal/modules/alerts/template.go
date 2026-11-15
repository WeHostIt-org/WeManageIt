package alerts

import (
	"bytes"
	"context"
	"embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math/rand/v2"
	"mime/multipart"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"text/template"
	"text/template/parse"
	"time"
	"unicode"
	"unicode/utf8"
)

// Template webhooks render the address, headers and body of an HTTP
// request from a notification with Go text/template. The "template" kind
// takes them from its settings; presets (presets/*.json) are kinds whose
// request is fixed and whose settings are the provider's own, such as an
// API key and a phone number.

//go:embed presets/*.json
var presetFiles embed.FS

// tmplData is everything a template sees: plain values only, so templates
// cannot call methods.
type tmplData struct {
	// ID is the alert's number; Key ("wmi-<ID>") is stable across its open
	// and resolve notifications, for providers that deduplicate.
	ID  int64
	Key string
	// Title and Body are the formatted message; Text is both, on separate
	// lines.
	Title, Body, Text string
	// Event is open, resolve or test.
	Event       string
	Level       string
	Type        string
	Message     string
	Environment string
	Resource    string
	Details     map[string]string
	// StartedAt, ResolvedAt (empty while open) and SentAt are RFC 3339 UTC.
	StartedAt, ResolvedAt, SentAt string
	// Nonce is a random number, for providers that want one per message.
	Nonce string
	// Fields are the destination's own settings.
	Fields map[string]string
}

func newTmplData(now time.Time, f map[string]string, n Notification) *tmplData {
	title, body := n.title(), n.body()
	d := &tmplData{ID: n.Alert.ID, Key: n.key(), Title: title, Body: body, Text: title + "\n" + body,
		Event: n.Event, Level: n.Alert.Level, Type: n.Alert.Type, Message: n.Alert.Message, Environment: n.Alert.Environment,
		Resource: n.Alert.ResourceName, Details: map[string]string{}, StartedAt: n.Alert.StartedAt.UTC().Format(time.RFC3339),
		SentAt: now.UTC().Format(time.RFC3339), Nonce: strconv.Itoa(int(rand.Int32())), Fields: map[string]string{}}
	if n.Alert.ResolvedAt != nil {
		d.ResolvedAt = n.Alert.ResolvedAt.UTC().Format(time.RFC3339)
	}
	for k, v := range n.Alert.Details {
		d.Details[k] = v
	}
	for k, v := range f {
		d.Fields[k] = v
	}
	return d
}

// sampleNotification is what templates are checked against when saved.
func sampleNotification(now time.Time) Notification {
	return Notification{Event: "open", Alert: Alert{ID: 1, Type: ContainerState, Level: "critical", Environment: "production", ResourceKind: "container",
		ResourceID: "env/web", ResourceName: "web", Title: "Container stopped: web", Message: "Exited (137) 1 minute ago",
		Details: map[string]string{"Container": "web", "Stack": "shop"}, StartedAt: now}}
}

const (
	tmplMaxOutput = 64 << 10
	tmplMaxTime   = time.Second
)

var tmplWidth = regexp.MustCompile(`\d{4,}|\*`)

var (
	errTmplTime = errors.New("took longer than a second")
	errTmplSize = errors.New("a value is larger than 64 KiB")
)

// tmplGuard stops one execution: every function fails once the deadline
// has passed, and none returns a string longer than the whole output may
// be, so values cannot grow from call to call.
type tmplGuard struct {
	deadline time.Time
}

func (g *tmplGuard) check(n int) error {
	if g != nil && time.Now().After(g.deadline) {
		return errTmplTime
	}
	if n > tmplMaxOutput {
		return errTmplSize
	}
	return nil
}

func (g *tmplGuard) str(s string) (string, error) {
	if err := g.check(len(s)); err != nil {
		return "", err
	}
	return s, nil
}

// tmplFuncMap is the functions templates may call, checked by g; nil
// (for parsing) checks sizes only. It also replaces the builtins that make
// strings (print, println, html, js) with checked versions.
func tmplFuncMap(g *tmplGuard) template.FuncMap {
	// String functions also take numbers, booleans and missing values (as
	// ""), which Notifications' source mappings read from JSON payloads.
	str1 := func(f func(string) string) func(any) (string, error) {
		return func(v any) (string, error) { return g.str(f(tmplString(v))) }
	}
	return template.FuncMap{
		// json encodes a value, quotes included: {"text": {{json .Text}}}.
		"json": func(v any) (string, error) {
			var b bytes.Buffer
			e := json.NewEncoder(&b)
			e.SetEscapeHTML(false)
			if err := e.Encode(v); err != nil {
				return "", err
			}
			return g.str(strings.TrimSuffix(b.String(), "\n"))
		},
		"urlquery":   str1(url.QueryEscape),
		"pathescape": str1(url.PathEscape),
		"truncate": func(n int, s string) (string, error) {
			return g.str(tmplTruncate(n, s))
		},
		"upper": str1(strings.ToUpper),
		"lower": str1(strings.ToLower),
		"trim":  str1(strings.TrimSpace),
		// default returns def when v is empty: {{.Fields.from | default "WeManageIt"}}.
		"default": func(def string, v any) (string, error) {
			if s := tmplString(v); strings.TrimSpace(s) != "" {
				return g.str(s)
			}
			return g.str(def)
		},
		// snake lowercases a value and joins its words with underscores:
		// "Pipeline Hook" becomes pipeline_hook.
		"snake": str1(tmplSnake),
		// markdownEscape escapes Markdown's special characters.
		"markdownEscape": str1(func(s string) string {
			var b strings.Builder
			for _, r := range s {
				if strings.ContainsRune("\\`*_{}[]()#+-.!|>~", r) {
					b.WriteByte('\\')
				}
				b.WriteRune(r)
			}
			return b.String()
		}),
		// severityIcon is the icon notifications put before a level.
		"severityIcon": str1(func(s string) string {
			return map[string]string{"info": "ℹ️", "warning": "⚠️", "critical": "🔴"}[strings.ToLower(s)]
		}),
		// ago is how long before now an RFC 3339 time was: 5m, 3h, 2d.
		"ago": func(v any) (string, error) {
			t, err := time.Parse(time.RFC3339, tmplString(v))
			if err != nil {
				return "", err
			}
			d := time.Since(t)
			switch {
			case d < time.Minute:
				return "just now", nil
			case d < time.Hour:
				return fmt.Sprintf("%dm", int(d.Minutes())), nil
			case d < 48*time.Hour:
				return fmt.Sprintf("%dh", int(d.Hours())), nil
			}
			return fmt.Sprintf("%dd", int(d.Hours()/24)), nil
		},
		// list makes a list of its arguments, to range over or join.
		"list": func(items ...any) []any { return items },
		// table writes a map as sorted "key: value" lines.
		"table": func(v any) (string, error) {
			lines := []string{}
			switch m := v.(type) {
			case map[string]string:
				for _, k := range slices.Sorted(maps.Keys(m)) {
					lines = append(lines, k+": "+m[k])
				}
			case map[string]any:
				for _, k := range slices.Sorted(maps.Keys(m)) {
					lines = append(lines, k+": "+tmplString(m[k]))
				}
			}
			return g.str(strings.Join(lines, "\n"))
		},
		// ascii drops characters SMS gateways without Unicode cannot send.
		"ascii": str1(func(s string) string {
			return strings.Map(func(r rune) rune {
				if r > 127 {
					return -1
				}
				return r
			}, s)
		}),
		// replace refuses an empty old, which would insert new between
		// every character, and results larger than the output may be.
		"replace": func(old, new, s string) (string, error) {
			if old == "" {
				return "", errors.New("replace needs something to replace")
			}
			if err := g.check(len(s) + strings.Count(s, old)*(len(new)-len(old))); err != nil {
				return "", err
			}
			return strings.ReplaceAll(s, old, new), nil
		},
		"hasPrefix": strings.HasPrefix,
		// trimSuffix removes every trailing copy of suffix.
		"trimSuffix": func(suffix, s string) (string, error) {
			for suffix != "" && strings.HasSuffix(s, suffix) {
				s = strings.TrimSuffix(s, suffix)
			}
			return g.str(s)
		},
		"b64": func(s string) (string, error) {
			if err := g.check(base64.StdEncoding.EncodedLen(len(s))); err != nil {
				return "", err
			}
			return base64.StdEncoding.EncodeToString([]byte(s)), nil
		},
		// basic is an Authorization header value for HTTP basic auth.
		"basic": func(user, password string) (string, error) {
			if err := g.check(base64.StdEncoding.EncodedLen(len(user) + 1 + len(password))); err != nil {
				return "", err
			}
			return "Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+password)), nil
		},
		// split cuts a list on sep, trimming items and dropping empty ones.
		"split": func(sep, s string) ([]string, error) {
			if err := g.check(len(s)); err != nil {
				return nil, err
			}
			out := []string{}
			for _, x := range strings.Split(s, sep) {
				if x = strings.TrimSpace(x); x != "" {
					out = append(out, x)
				}
			}
			return out, nil
		},
		// submatch returns the first group pattern captures in s, or "".
		"submatch": func(pattern, s string) (string, error) {
			if len(pattern) > 200 {
				return "", errors.New("submatch pattern is too long")
			}
			if err := g.check(len(s)); err != nil {
				return "", err
			}
			re, err := regexp.Compile(pattern)
			if err != nil {
				return "", err
			}
			if m := re.FindStringSubmatch(s); len(m) > 1 {
				return m[1], nil
			}
			return "", nil
		},
		// formatTime formats an RFC 3339 time with a Go layout in a zone: UTC,
		// an offset such as +03:30, or a zone name.
		"formatTime": func(layout, zone, value string) (string, error) {
			if err := g.check(len(layout)); err != nil {
				return "", err
			}
			t, err := time.Parse(time.RFC3339, value)
			if err != nil {
				return "", err
			}
			return g.str(t.In(tmplZone(zone)).Format(layout))
		},
		// unix is an RFC 3339 time in seconds since 1970.
		"unix": func(value string) (string, error) {
			t, err := time.Parse(time.RFC3339, value)
			if err != nil {
				return "", err
			}
			return strconv.FormatInt(t.Unix(), 10), nil
		},
		// printf refuses huge widths, which could fill memory.
		"printf": func(format string, args ...any) (string, error) {
			if tmplWidth.MatchString(format) {
				return "", errors.New("printf widths and precisions must be under 1000")
			}
			return g.str(fmt.Sprintf(format, args...))
		},
		"print":   func(args ...any) (string, error) { return g.str(fmt.Sprint(args...)) },
		"println": func(args ...any) (string, error) { return g.str(fmt.Sprintln(args...)) },
		"html":    func(args ...any) (string, error) { return g.str(template.HTMLEscaper(args...)) },
		"js":      func(args ...any) (string, error) { return g.str(template.JSEscaper(args...)) },
	}
}

var tmplFuncs = tmplFuncMap(nil)

// tmplString is a value as text: "" for nil, and JSON numbers without an
// exponent.
func tmplString(v any) string {
	switch v := v.(type) {
	case nil:
		return ""
	case string:
		return v
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case fmt.Stringer:
		return v.String()
	}
	return fmt.Sprint(v)
}

func tmplSnake(s string) string {
	var b strings.Builder
	gap := false
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			if gap && b.Len() > 0 {
				b.WriteByte('_')
			}
			gap = false
			b.WriteRune(r)
		} else {
			gap = true
		}
	}
	return b.String()
}

func tmplZone(zone string) *time.Location {
	if zone == "" || strings.EqualFold(zone, "UTC") {
		return time.UTC
	}
	if t, err := time.Parse("-07:00", zone); err == nil {
		_, offset := t.Zone()
		return time.FixedZone(zone, offset)
	}
	if loc, err := time.LoadLocation(zone); err == nil {
		return loc
	}
	return time.UTC
}

// tmplTruncate cuts s to n characters, ending with an ellipsis.
func tmplTruncate(n int, s string) string {
	if n <= 0 {
		return ""
	}
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	for _, c := range s {
		if c > 127 {
			return string(r[:n-1]) + "…"
		}
	}
	if n <= 3 {
		return string(r[:n])
	}
	return string(r[:n-3]) + "..."
}

// tmplCompile parses a template, refusing what could run away: defined
// templates, ranges over anything but .Details or .Fields, and ranges
// nested more than two deep.
func tmplCompile(name, src string) (*template.Template, error) {
	t, err := template.New(name).Option("missingkey=zero").Funcs(tmplFuncs).Parse(src)
	if err != nil {
		return nil, fmt.Errorf("%s: %s", name, strings.TrimPrefix(err.Error(), "template: "))
	}
	if len(t.Templates()) > 1 {
		return nil, fmt.Errorf("%s: templates cannot define other templates", name)
	}
	if t.Tree != nil {
		if err = tmplCheck(t.Tree.Root, 0); err != nil {
			return nil, fmt.Errorf("%s: %v", name, err)
		}
	}
	return t, nil
}

func tmplCheck(n parse.Node, depth int) error {
	switch n := n.(type) {
	case *parse.ListNode:
		if n == nil {
			return nil
		}
		for _, c := range n.Nodes {
			if err := tmplCheck(c, depth); err != nil {
				return err
			}
		}
	case *parse.ActionNode:
		return tmplCheckPipe(n.Pipe)
	case *parse.IfNode:
		return errors.Join(tmplCheckPipe(n.Pipe), tmplCheck(n.List, depth), tmplCheck(n.ElseList, depth))
	case *parse.WithNode:
		return errors.Join(tmplCheckPipe(n.Pipe), tmplCheck(n.List, depth), tmplCheck(n.ElseList, depth))
	case *parse.RangeNode:
		if depth >= 2 {
			return errors.New("ranges can nest at most two deep")
		}
		if !tmplRangeable(n.Pipe) {
			return errors.New("range only over .Details, .Fields or list")
		}
		return errors.Join(tmplCheckPipe(n.Pipe), tmplCheck(n.List, depth+1), tmplCheck(n.ElseList, depth))
	case *parse.TemplateNode:
		return errors.New("templates cannot include other templates")
	}
	return nil
}

// tmplCheckPipe refuses assignments ({{$x = ...}}), which could grow a
// value on every pass of a range; declarations ({{$x := ...}}) are scoped
// to one pass and stay allowed.
func tmplCheckPipe(p *parse.PipeNode) error {
	if p == nil {
		return nil
	}
	if p.IsAssign {
		return errors.New("variables can be declared with := but not assigned with =")
	}
	for _, c := range p.Cmds {
		for _, a := range c.Args {
			switch a := a.(type) {
			case *parse.PipeNode:
				if err := tmplCheckPipe(a); err != nil {
					return err
				}
			case *parse.ChainNode:
				if sub, isPipe := a.Node.(*parse.PipeNode); isPipe {
					if err := tmplCheckPipe(sub); err != nil {
						return err
					}
				}
			}
		}
	}
	return nil
}

func tmplRangeable(p *parse.PipeNode) bool {
	if p == nil || len(p.Cmds) != 1 || len(p.Cmds[0].Args) == 0 {
		return false
	}
	// list's length is fixed by the template itself.
	if id, ok := p.Cmds[0].Args[0].(*parse.IdentifierNode); ok && id.Ident == "list" {
		return true
	}
	if len(p.Cmds[0].Args) != 1 {
		return false
	}
	var ident []string
	switch a := p.Cmds[0].Args[0].(type) {
	case *parse.FieldNode:
		ident = a.Ident
	case *parse.VariableNode:
		if len(a.Ident) < 2 || a.Ident[0] != "$" {
			return false
		}
		ident = a.Ident[1:]
	default:
		return false
	}
	// Notifications templates name them in lower case.
	return len(ident) == 1 && slices.Contains([]string{"Details", "Fields", "details", "fields"}, ident[0])
}

type tmplWriter struct {
	buf bytes.Buffer
	g   *tmplGuard
}

func (w *tmplWriter) Write(p []byte) (int, error) {
	if err := w.g.check(0); err != nil {
		return 0, err
	}
	if w.buf.Len()+len(p) > tmplMaxOutput {
		return 0, errors.New("the output is larger than 64 KiB")
	}
	return w.buf.Write(p)
}

// tmplRun renders a template within the time and size limits. Execution
// runs on its own goroutine so the deadline returns at once; past it every
// write and function call fails, so the goroutine stops soon after.
func tmplRun(t *template.Template, data any) (string, error) {
	g := &tmplGuard{deadline: time.Now().Add(tmplMaxTime)}
	run, err := t.Clone()
	if err != nil {
		return "", err
	}
	run.Funcs(tmplFuncMap(g))
	w := &tmplWriter{g: g}
	done := make(chan error, 1)
	go func() {
		defer func() {
			if p := recover(); p != nil {
				done <- fmt.Errorf("%s: failed: %v", t.Name(), p)
			}
		}()
		done <- run.Execute(w, data)
	}()
	timer := time.NewTimer(tmplMaxTime)
	defer timer.Stop()
	select {
	case err := <-done:
		if err != nil {
			msg := strings.TrimPrefix(err.Error(), "template: ")
			if i := strings.Index(msg, "write: "); i >= 0 {
				msg = t.Name() + ": " + msg[i+len("write: "):]
			}
			return "", errors.New(msg)
		}
		return w.buf.String(), nil
	case <-timer.C:
		return "", fmt.Errorf("%s: took longer than a second", t.Name())
	}
}

// CompileTemplate parses a template with the same functions and limits as
// Alerter templates, for other modules (Notifications' source mappings).
func CompileTemplate(name, src string) (*template.Template, error) {
	return tmplCompile(name, src)
}

// RunTemplate renders a template from CompileTemplate within a second and
// 64 KiB of output.
func RunTemplate(t *template.Template, data any) (string, error) {
	return tmplRun(t, data)
}

// tmplCache keeps parsed templates of saved destinations by source.
var tmplCache = struct {
	sync.Mutex
	m map[string]*template.Template
}{m: map[string]*template.Template{}}

func tmplCached(name, src string) (*template.Template, error) {
	key := name + "\x00" + src
	tmplCache.Lock()
	t := tmplCache.m[key]
	tmplCache.Unlock()
	if t != nil {
		return t, nil
	}
	t, err := tmplCompile(name, src)
	if err != nil {
		return nil, err
	}
	tmplCache.Lock()
	if len(tmplCache.m) > 512 {
		clear(tmplCache.m)
	}
	tmplCache.m[key] = t
	tmplCache.Unlock()
	return t, nil
}

// tmplRequest is a request made from rendered templates.
type tmplRequest struct {
	method, url, contentType string
	headers                  map[string]string
	body                     []byte
}

// tmplDo sends a request and returns the response status and up to 64 KiB
// of its body. Like post, errors never include the address.
func tmplDo(ctx context.Context, m *Module, r tmplRequest) (int, []byte, error) {
	var body io.Reader
	if r.method != "GET" {
		body = bytes.NewReader(r.body)
	}
	req, err := http.NewRequestWithContext(ctx, r.method, r.url, body)
	if err != nil {
		return 0, nil, errors.New("the address is not valid")
	}
	if r.method != "GET" && r.contentType != "" {
		req.Header.Set("Content-Type", r.contentType)
	}
	req.Header.Set("User-Agent", "WeManageIt")
	for k, v := range r.headers {
		req.Header.Set(k, v)
	}
	res, err := m.client().Do(req)
	if err != nil {
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			err = urlErr.Err
		}
		return 0, nil, err
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	return res.StatusCode, b, nil
}

func httpFailure(status int, body []byte) error {
	detail := strings.TrimSpace(string(body))
	if len(detail) > 300 {
		detail = detail[:300]
	}
	return fmt.Errorf("HTTP %d %s", status, detail)
}

// tmplHeaderLines parses "Name: value" lines; values are templates.
func tmplHeaderLines(src string) ([][2]string, error) {
	out := [][2]string{}
	for _, line := range strings.Split(src, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		name, value, ok := strings.Cut(line, ":")
		name = strings.TrimSpace(name)
		if !ok || !headerName.MatchString(name) {
			return nil, fmt.Errorf("Headers use Name: value, one per line (%q)", tmplClip(line, 40))
		}
		out = append(out, [2]string{name, strings.TrimSpace(value)})
	}
	if len(out) > 20 {
		return nil, errors.New("Use at most 20 headers")
	}
	return out, nil
}

func tmplClip(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n]) + "…"
}

// tmplHeader renders a header value; an empty value leaves the header out.
func tmplHeader(t *template.Template, data *tmplData) (string, error) {
	v, err := tmplRun(t, data)
	if err != nil {
		return "", err
	}
	if strings.ContainsAny(v, "\r\n") {
		return "", fmt.Errorf("%s: header values must be one line", t.Name())
	}
	return strings.TrimSpace(v), nil
}

var templateMethods = []string{"GET", "POST", "PUT", "PATCH"}

// templateParts parses a template destination's settings.
type templateParts struct {
	url, body *template.Template
	headers   []presetPart
}

func parseTemplateFields(f map[string]string) (*templateParts, error) {
	p := &templateParts{}
	var err error
	if p.url, err = tmplCached("URL", f["url"]); err != nil {
		return nil, err
	}
	if p.body, err = tmplCached("Body", f["body"]); err != nil {
		return nil, err
	}
	lines, err := tmplHeaderLines(f["headers"])
	if err != nil {
		return nil, err
	}
	for _, l := range lines {
		t, err := tmplCached("Header "+l[0], l[1])
		if err != nil {
			return nil, err
		}
		p.headers = append(p.headers, presetPart{l[0], t})
	}
	return p, nil
}

func (p *templateParts) request(f map[string]string, data *tmplData) (tmplRequest, error) {
	r := tmplRequest{method: f["method"], contentType: f["contentType"], headers: map[string]string{}}
	if r.method == "" {
		r.method = "POST"
	}
	var err error
	if r.url, err = tmplRun(p.url, data); err != nil {
		return r, err
	}
	r.url = strings.TrimSpace(r.url)
	if err = checkURL(r.url, "The rendered URL", true); err != nil {
		return r, err
	}
	for _, x := range p.headers {
		v, err := tmplHeader(x.t, data)
		if err != nil {
			return r, err
		}
		if v != "" {
			r.headers[x.key] = v
		}
	}
	if r.method != "GET" {
		body, err := tmplRun(p.body, data)
		if err != nil {
			return r, err
		}
		r.body = []byte(body)
	}
	return r, nil
}

func templateValidate(f map[string]string) error {
	p, err := parseTemplateFields(f)
	if err != nil {
		return err
	}
	data := newTmplData(time.Now(), f, sampleNotification(time.Now()))
	r, err := p.request(f, data)
	if err != nil {
		return err
	}
	if r.method != "GET" && strings.HasPrefix(r.contentType, "application/json") && len(bytes.TrimSpace(r.body)) > 0 && !json.Valid(r.body) {
		return errors.New("The body is not valid JSON for a sample alert; use {{json .Text}} to insert text")
	}
	return nil
}

func templateSend(ctx context.Context, m *Module, f map[string]string, n Notification) error {
	p, err := parseTemplateFields(f)
	if err != nil {
		return err
	}
	r, err := p.request(f, newTmplData(m.now(), f, n))
	if err != nil {
		return err
	}
	status, body, err := tmplDo(ctx, m, r)
	if err != nil {
		return err
	}
	if status < 200 || status > 299 {
		return httpFailure(status, body)
	}
	return nil
}

// presetSpec is a preset file in presets/.
type presetSpec struct {
	Name   string      `json:"name"`
	Label  string      `json:"label"`
	Group  string      `json:"group"`
	Docs   string      `json:"docs"`
	Fields []KindField `json:"fields"`
	// Method is GET, POST (the default), PUT or PATCH.
	Method string `json:"method"`
	// URL, Headers, Query, Form and Body are templates. Headers, Query and
	// Form entries that render empty are left out; Query is added to the
	// URL, and Form is the body, URL-encoded or (with contentType
	// multipart/form-data) multipart.
	URL         string            `json:"url"`
	ContentType string            `json:"contentType"`
	Headers     map[string]string `json:"headers"`
	Query       map[string]string `json:"query"`
	Form        map[string]string `json:"form"`
	Body        string            `json:"body"`
	Success     *presetSuccess    `json:"success"`
	// Patterns are regular expressions non-empty settings must match.
	Patterns map[string]string `json:"patterns"`
}

// presetSuccess checks a provider's answer beyond its HTTP status.
type presetSuccess struct {
	// Field is a dotted path into a JSON answer (array items by index)
	// whose value must be one of Equals, none of NotEquals, or with neither
	// set, not empty.
	Field     string   `json:"field"`
	Equals    []string `json:"equals"`
	NotEquals []string `json:"notEquals"`
	// Contains and NotContains check the raw answer.
	Contains    string `json:"contains"`
	NotContains string `json:"notContains"`
	// Message is the path of the provider's error message.
	Message string `json:"message"`
	// Redirect accepts 3xx answers, for web apps that answer with one.
	Redirect bool `json:"redirect"`
}

type presetPart struct {
	key string
	t   *template.Template
}

type presetKind struct {
	spec                  presetSpec
	patterns              map[string]*regexp.Regexp
	url, body             *template.Template
	headers, query, forms []presetPart
}

func compileParts(what string, m map[string]string) ([]presetPart, error) {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	out := []presetPart{}
	for _, k := range keys {
		t, err := tmplCompile(what+" "+k, m[k])
		if err != nil {
			return nil, err
		}
		out = append(out, presetPart{k, t})
	}
	return out, nil
}

func compilePreset(s presetSpec) (*presetKind, error) {
	p := &presetKind{spec: s}
	if s.Method == "" {
		p.spec.Method = "POST"
	}
	if !slices.Contains(templateMethods, p.spec.Method) {
		return nil, fmt.Errorf("method %q", s.Method)
	}
	var err error
	if p.url, err = tmplCompile("URL", s.URL); err != nil {
		return nil, err
	}
	if p.body, err = tmplCompile("Body", s.Body); err != nil {
		return nil, err
	}
	for name := range s.Headers {
		if !headerName.MatchString(name) {
			return nil, fmt.Errorf("header %q", name)
		}
	}
	if p.headers, err = compileParts("Header", s.Headers); err != nil {
		return nil, err
	}
	if p.query, err = compileParts("Query", s.Query); err != nil {
		return nil, err
	}
	if p.forms, err = compileParts("Form", s.Form); err != nil {
		return nil, err
	}
	if s.Body != "" && len(s.Form) > 0 {
		return nil, errors.New("use body or form, not both")
	}
	p.patterns = map[string]*regexp.Regexp{}
	for key, pattern := range s.Patterns {
		if !slices.ContainsFunc(s.Fields, func(f KindField) bool { return f.Key == key }) {
			return nil, fmt.Errorf("pattern for unknown setting %q", key)
		}
		if p.patterns[key], err = regexp.Compile(pattern); err != nil {
			return nil, err
		}
	}
	return p, nil
}

func (p *presetKind) request(data *tmplData) (tmplRequest, error) {
	r := tmplRequest{method: p.spec.Method, contentType: p.spec.ContentType, headers: map[string]string{}}
	raw, err := tmplRun(p.url, data)
	if err != nil {
		return r, err
	}
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return r, errors.New("The rendered URL must be an http or https URL")
	}
	if len(p.query) > 0 {
		q := u.Query()
		for _, x := range p.query {
			v, err := tmplRun(x.t, data)
			if err != nil {
				return r, err
			}
			if v != "" {
				q.Set(x.key, v)
			}
		}
		u.RawQuery = q.Encode()
	}
	r.url = u.String()
	if err = checkURL(r.url, "The rendered URL", true); err != nil {
		return r, err
	}
	for _, x := range p.headers {
		v, err := tmplHeader(x.t, data)
		if err != nil {
			return r, err
		}
		if v != "" {
			r.headers[x.key] = v
		}
	}
	if r.method == "GET" {
		return r, nil
	}
	if len(p.forms) == 0 {
		body, err := tmplRun(p.body, data)
		r.body = []byte(body)
		return r, err
	}
	var b bytes.Buffer
	var mw *multipart.Writer
	form := url.Values{}
	if r.contentType == "multipart/form-data" {
		mw = multipart.NewWriter(&b)
		r.contentType = mw.FormDataContentType()
	}
	for _, x := range p.forms {
		v, err := tmplRun(x.t, data)
		if err != nil {
			return r, err
		}
		if v == "" {
			continue
		}
		if mw != nil {
			mw.WriteField(x.key, v)
		} else {
			form.Set(x.key, v)
		}
	}
	if mw != nil {
		mw.Close()
		r.body = b.Bytes()
	} else {
		r.body = []byte(form.Encode())
	}
	return r, nil
}

func (p *presetKind) validate(f map[string]string) error {
	for _, x := range p.spec.Fields {
		if re := p.patterns[x.Key]; re != nil && f[x.Key] != "" && !re.MatchString(f[x.Key]) {
			return fmt.Errorf("%s is not in the expected form", x.Label)
		}
	}
	r, err := p.request(newTmplData(time.Now(), f, sampleNotification(time.Now())))
	if err != nil {
		return err
	}
	if r.method != "GET" && strings.HasPrefix(r.contentType, "application/json") && !json.Valid(r.body) {
		return errors.New("These settings do not make a valid request; check for quotes or stray characters")
	}
	return nil
}

func (p *presetKind) send(ctx context.Context, m *Module, f map[string]string, n Notification) error {
	r, err := p.request(newTmplData(m.now(), f, n))
	if err != nil {
		return err
	}
	status, body, err := tmplDo(ctx, m, r)
	if err != nil {
		return err
	}
	s := p.spec.Success
	if status >= 300 && status <= 399 && s != nil && s.Redirect {
		return nil
	}
	if status < 200 || status > 299 {
		return httpFailure(status, body)
	}
	return s.check(body)
}

func (s *presetSuccess) check(body []byte) error {
	if s == nil {
		return nil
	}
	refuse := func(why string) error {
		if s.Message != "" {
			if msg := jsonPath(body, s.Message); msg != "" {
				why = msg
			}
		}
		return fmt.Errorf("The provider refused the message: %s", tmplClip(why, 300))
	}
	if s.Contains != "" && !bytes.Contains(body, []byte(s.Contains)) {
		return refuse(strings.TrimSpace(string(body)))
	}
	if s.NotContains != "" && bytes.Contains(body, []byte(s.NotContains)) {
		return refuse(strings.TrimSpace(string(body)))
	}
	if s.Field == "" {
		return nil
	}
	v := jsonPath(body, s.Field)
	ok := v != ""
	if len(s.Equals) > 0 {
		ok = slices.Contains(s.Equals, v)
	}
	if len(s.NotEquals) > 0 {
		ok = ok && !slices.Contains(s.NotEquals, v)
	}
	if !ok {
		return refuse(s.Field + " is " + strconv.Quote(v))
	}
	return nil
}

// jsonPath reads a dotted path from a JSON document as text; numbers and
// booleans as written, objects and arrays as JSON, missing values as "".
func jsonPath(body []byte, path string) string {
	d := json.NewDecoder(bytes.NewReader(body))
	d.UseNumber()
	var v any
	if d.Decode(&v) != nil {
		return ""
	}
	for _, part := range strings.Split(path, ".") {
		switch x := v.(type) {
		case map[string]any:
			v = x[part]
		case []any:
			i, err := strconv.Atoi(part)
			if err != nil || i < 0 || i >= len(x) {
				return ""
			}
			v = x[i]
		default:
			return ""
		}
	}
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case json.Number:
		return x.String()
	case bool:
		return strconv.FormatBool(x)
	}
	b, _ := json.Marshal(v)
	return string(b)
}

// loadPresets reads every preset file.
func loadPresets() ([]*presetKind, error) {
	files, err := presetFiles.ReadDir("presets")
	if err != nil {
		return nil, err
	}
	out := []*presetKind{}
	for _, e := range files {
		raw, err := presetFiles.ReadFile(path.Join("presets", e.Name()))
		if err != nil {
			return nil, err
		}
		var s presetSpec
		d := json.NewDecoder(bytes.NewReader(raw))
		d.DisallowUnknownFields()
		if err = d.Decode(&s); err != nil {
			return nil, fmt.Errorf("%s: %v", e.Name(), err)
		}
		if s.Name+".json" != e.Name() {
			return nil, fmt.Errorf("%s: name %q does not match the file", e.Name(), s.Name)
		}
		p, err := compilePreset(s)
		if err != nil {
			return nil, fmt.Errorf("%s: %v", e.Name(), err)
		}
		out = append(out, p)
	}
	return out, nil
}

func init() {
	RegisterKind(&Kind{
		Name: "template", Label: "Template webhook", Group: "automation",
		Docs: "https://pkg.go.dev/text/template",
		Fields: []KindField{
			{Key: "method", Label: "Method", Type: "select", Options: templateMethods, Default: "POST", Required: true},
			{Key: "url", Label: "URL", Type: "secret", Required: true, Placeholder: "https://example.org/hooks/{{.Fields.token}}",
				Hint: "A template; insert values with {{urlquery .Title}}. It must render to an http or https URL."},
			{Key: "contentType", Label: "Content type", Type: "select", Options: []string{"application/json", "application/x-www-form-urlencoded", "text/plain"}, Default: "application/json"},
			{Key: "headers", Label: "Headers", Type: "secret", Multiline: true, Placeholder: "Authorization: Bearer {{.Fields.token}}",
				Hint: "Name: value, one per line; values are templates. Write-only, like the URL and the token."},
			{Key: "body", Label: "Body", Type: "textarea", Placeholder: `{"text": {{json .Text}}, "level": {{json .Level}}}`,
				Hint: "A template over .Title .Body .Text .Event (open, resolve, test) .Level .Type .Message .Environment .Resource .Details .StartedAt .ResolvedAt .SentAt .Key and .Fields, with json, urlquery, truncate, upper, lower and default. Not sent with GET."},
			{Key: "token", Label: "Token", Type: "secret", Hint: "Optional key or password, write-only; use it as {{.Fields.token}}."},
		},
		Validate: templateValidate,
		Send:     templateSend,
	})
	presets, err := loadPresets()
	if err != nil {
		panic("alerts: presets: " + err.Error())
	}
	for _, p := range presets {
		RegisterKind(&Kind{Name: p.spec.Name, Label: p.spec.Label, Group: p.spec.Group, Docs: p.spec.Docs, Fields: p.spec.Fields, Preset: true,
			Validate: p.validate, Send: p.send})
	}
}
