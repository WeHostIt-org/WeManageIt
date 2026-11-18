package notify

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"text/template"
	"unicode/utf8"

	"wemanageit/internal/modules/alerts"
)

// Mapping turns a source's payload into an event. Every value is a Go
// template with the Alerter template functions, run on:
//
//	.body     the payload: parsed JSON, form fields, or {"text": ...}
//	.headers  request headers, lowercased with - as _ (.headers.x_gitlab_event)
//	.query    query parameters
//	.source   the source's slug and name
//
// Type is required; Title falls back to the type. Severity is info,
// warning or critical (error, high and fatal read as critical; warn and
// medium as warning); empty takes the event type's default. With DedupKey,
// the first event for a key opens it and later ones update it, until one
// resolves it (ResolveWhen renders true). DropWhen rendering true ignores
// the payload. FieldsFrom copies a flat object's values into the fields,
// such as body.fields; Fields add named values from templates.
type Mapping struct {
	Type        string            `json:"type"`
	Title       string            `json:"title,omitempty"`
	Body        string            `json:"body,omitempty"`
	Severity    string            `json:"severity,omitempty"`
	Link        string            `json:"link,omitempty"`
	SubjectKind string            `json:"subjectKind,omitempty"`
	SubjectID   string            `json:"subjectId,omitempty"`
	SubjectName string            `json:"subjectName,omitempty"`
	DedupKey    string            `json:"dedupKey,omitempty"`
	ResolveWhen string            `json:"resolveWhen,omitempty"`
	DropWhen    string            `json:"dropWhen,omitempty"`
	FieldsFrom  string            `json:"fieldsFrom,omitempty"`
	Fields      map[string]string `json:"fields,omitempty"`
}

var (
	fieldName    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,63}$`)
	fieldsPath   = regexp.MustCompile(`^(body|headers|query)(\.[A-Za-z0-9_-]{1,64}){0,8}$`)
	eventTypeKey = regexp.MustCompile(`^[a-z0-9][a-z0-9._:-]{0,199}$`)
)

// compiled is a mapping ready to run.
type compiled struct {
	m      Mapping
	t      map[string]*template.Template
	fields []string
}

// compile checks and parses a mapping; errors name the setting.
func (m Mapping) compile() (*compiled, error) {
	if strings.TrimSpace(m.Type) == "" {
		return nil, errors.New("mapping.type is required: an event type such as website.order.created, or a template")
	}
	if len(m.Fields) > 30 {
		return nil, errors.New("mapping.fields can name at most 30 values")
	}
	if m.FieldsFrom != "" && !fieldsPath.MatchString(m.FieldsFrom) {
		return nil, errors.New("mapping.fieldsFrom must be a path such as body.fields")
	}
	c := &compiled{m: m, t: map[string]*template.Template{}}
	add := func(name, src string) error {
		if src == "" {
			return nil
		}
		if len(src) > 4000 {
			return fmt.Errorf("mapping.%s must be under 4000 characters", name)
		}
		t, err := alerts.CompileTemplate("mapping."+name, src)
		if err != nil {
			return err
		}
		c.t[name] = t
		return nil
	}
	for name, src := range map[string]string{"type": m.Type, "title": m.Title, "body": m.Body, "severity": m.Severity, "link": m.Link,
		"subjectKind": m.SubjectKind, "subjectId": m.SubjectID, "subjectName": m.SubjectName, "dedupKey": m.DedupKey,
		"resolveWhen": m.ResolveWhen, "dropWhen": m.DropWhen} {
		if err := add(name, src); err != nil {
			return nil, err
		}
	}
	for _, k := range slices.Sorted(maps.Keys(m.Fields)) {
		if !fieldName.MatchString(k) {
			return nil, fmt.Errorf("mapping.fields: %q is not a field name (letters, digits and _, up to 64)", k)
		}
		if err := add("fields."+k, m.Fields[k]); err != nil {
			return nil, err
		}
		c.fields = append(c.fields, k)
	}
	return c, nil
}

// Mapped is the event a payload maps to.
type Mapped struct {
	Type     string            `json:"type"`
	Severity string            `json:"severity"`
	Title    string            `json:"title"`
	Body     string            `json:"body"`
	Link     string            `json:"link"`
	Subject  Subject           `json:"subject"`
	Fields   map[string]string `json:"fields"`
	DedupKey string            `json:"dedupKey"`
	// Resolve is true when ResolveWhen matched.
	Resolve bool `json:"resolve"`
}

func (c *compiled) render(name string, data any) (string, error) {
	t := c.t[name]
	if t == nil {
		return "", nil
	}
	s, err := alerts.RunTemplate(t, data)
	if err != nil {
		return "", fmt.Errorf("mapping.%s: %v", name, err)
	}
	// Missing keys of a JSON payload print as <no value>.
	return strings.TrimSpace(strings.ReplaceAll(s, "<no value>", "")), nil
}

func truthy(s string) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "false", "0", "no", "off", "null":
		return false
	}
	return true
}

// run maps data. dropped is true when DropWhen matched.
func (c *compiled) run(data map[string]any) (e Mapped, dropped bool, err error) {
	drop, err := c.render("dropWhen", data)
	if err != nil || truthy(drop) {
		return e, err == nil, err
	}
	if e.Type, err = c.render("type", data); err != nil {
		return e, false, err
	}
	e.Type = strings.ToLower(e.Type)
	if !eventTypeKey.MatchString(e.Type) {
		return e, false, fmt.Errorf("mapping.type gave %q, which is not an event type (lowercase letters, digits and . _ : -, up to 200)", clip(e.Type, 80))
	}
	values := map[string]*string{"title": &e.Title, "body": &e.Body, "severity": &e.Severity, "link": &e.Link,
		"subjectKind": &e.Subject.Kind, "subjectId": &e.Subject.ID, "subjectName": &e.Subject.Name, "dedupKey": &e.DedupKey}
	for name, dst := range values {
		if *dst, err = c.render(name, data); err != nil {
			return e, false, err
		}
	}
	resolve, err := c.render("resolveWhen", data)
	if err != nil {
		return e, false, err
	}
	e.Resolve = truthy(resolve)
	e.Fields = map[string]string{}
	if c.m.FieldsFrom != "" {
		var v any = data
		for _, part := range strings.Split(c.m.FieldsFrom, ".") {
			obj, _ := v.(map[string]any)
			v = obj[part]
		}
		if obj, ok := v.(map[string]any); ok {
			for _, k := range slices.Sorted(maps.Keys(obj)) {
				if len(e.Fields) >= 50 || !fieldName.MatchString(k) || secretKey.MatchString(k) {
					continue
				}
				switch val := obj[k].(type) {
				case string, float64, bool:
					e.Fields[k] = clip(fmt.Sprint(val), 2000)
				}
			}
		}
	}
	for _, k := range c.fields {
		v, err := c.render("fields."+k, data)
		if err != nil {
			return e, false, err
		}
		e.Fields[k] = clip(v, 2000)
	}
	e.Severity = severityOf(e.Severity)
	if e.Title == "" {
		e.Title = e.Type
	}
	e.Title = clip(strings.Join(strings.Fields(e.Title), " "), 200)
	e.Body = clip(e.Body, 10000)
	if u, err := url.Parse(e.Link); e.Link != "" && (err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "") {
		e.Link = ""
	}
	e.Link = clip(e.Link, 2000)
	e.Subject.Kind, e.Subject.ID, e.Subject.Name = clip(e.Subject.Kind, 64), clip(e.Subject.ID, 200), clip(e.Subject.Name, 200)
	e.DedupKey = clip(e.DedupKey, 400)
	return e, false, nil
}

// severityOf reads common severity words; "" stays "" for the type's default.
func severityOf(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "":
		return ""
	case "critical", "crit", "error", "err", "high", "fatal", "emergency", "alert", "p1", "sev1":
		return "critical"
	case "warning", "warn", "medium", "p2", "sev2":
		return "warning"
	}
	return "info"
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	s = s[:n]
	for !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s
}

// ---- payloads -----------------------------------------------------------------

// parseBody reads a payload as JSON, form fields or text.
func parseBody(contentType string, raw []byte) any {
	mt, _, _ := mime.ParseMediaType(contentType)
	if mt == "application/x-www-form-urlencoded" {
		if q, err := url.ParseQuery(string(raw)); err == nil {
			return flatten(q)
		}
	}
	var v any
	if len(raw) > 0 && json.Unmarshal(raw, &v) == nil {
		return v
	}
	if utf8.Valid(raw) {
		return map[string]any{"text": string(raw)}
	}
	return map[string]any{"text": ""}
}

func flatten(q url.Values) map[string]any {
	out := map[string]any{}
	for k, v := range q {
		if len(v) > 0 {
			out[k] = v[0]
		}
	}
	return out
}

// headerMap is a request's headers as template data, lowercased with - as _.
func headerMap(h http.Header) map[string]any {
	out := map[string]any{}
	for k, v := range h {
		if len(v) > 0 {
			out[strings.ReplaceAll(strings.ToLower(k), "-", "_")] = v[0]
		}
	}
	return out
}

// templateData is what a mapping runs on.
func templateData(body any, headers, query map[string]any, slug, name string) map[string]any {
	return map[string]any{"body": body, "headers": headers, "query": query, "source": map[string]any{"slug": slug, "name": name}}
}

// ---- redaction ----------------------------------------------------------------

var secretKey = regexp.MustCompile(`(?i)(pass(word|wd|phrase)?$|secret|token|api[_-]?key|private[_-]?key|access[_-]?key|authorization|signature|cookie|credential|session)`)

const redacted = "[redacted]"

// redact masks values whose keys look secret, for stored samples.
func redact(v any) any {
	switch v := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(v))
		for k, val := range v {
			if secretKey.MatchString(k) {
				if _, nested := val.(map[string]any); !nested {
					out[k] = redacted
					continue
				}
			}
			out[k] = redact(val)
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, val := range v {
			out[i] = redact(val)
		}
		return out
	}
	return v
}

// redactHeaders masks secret-looking headers and the source's own proof
// headers.
func redactHeaders(h map[string]any, v Verification) map[string]any {
	out := map[string]any{}
	own := strings.ReplaceAll(strings.ToLower(v.Header), "-", "_")
	for k, val := range h {
		if (own != "" && k == own) || secretKey.MatchString(k) {
			out[k] = redacted
			continue
		}
		out[k] = val
	}
	return out
}
