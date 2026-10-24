// Package jsonhttp is the JSON/HTTP data source (kind "json"): it fetches
// a URL under the configured base URL with GET or POST and turns a JSON,
// CSV or XML response into a table, choosing rows with a small path
// language and columns with types. Variables may appear in the path and
// query only; the host is fixed by the configuration.
package jsonhttp

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"wemanageit/internal/telemetry/model"
	"wemanageit/internal/telemetry/sources"
	"wemanageit/internal/telemetry/sources/internal/sourceutil"
)

// MaxQueryParams is how many sealed query parameters a source may carry.
const MaxQueryParams = 4

// MaxRows is the most rows a response yields.
const MaxRows = 50000

func init() {
	secrets := sourceutil.AuthSecrets()
	for i := 1; i <= MaxQueryParams; i++ {
		secrets = append(secrets, "queryParamValue"+strconv.Itoa(i))
	}
	sources.Register(sources.Kind{
		ID:            "json",
		Name:          "JSON / HTTP",
		Description:   "Read any HTTP API that returns JSON, CSV or XML and show it as a table or time series. Pick the rows with a path such as data.items[*] and name the columns and their types. Requests stay on the configured host.",
		Caps:          sources.Capabilities{Tables: true, Metrics: true, Annotations: true},
		QueryLanguage: "json",
		SecretFields:  secrets,
		SettingFields: append([]sources.SettingField{
			{Name: "queryParamName1", Label: "Sealed query parameter name", Type: "string", Help: "Its value is the queryParamValue1 credential, for APIs that take a key in the URL. Up to 4 (queryParamName1…4)."},
			{Name: "healthPath", Label: "Health check path", Type: "string", Help: "Fetched to test the connection; the base URL when empty."},
			{Name: "timeout", Label: "Timeout (seconds)", Type: "number", Help: "At most 30."},
		}, sourceutil.AuthSettings()...),
		URLRequired: true,
		New:         New,
	})
}

// Source is a JSON/HTTP data source.
type Source struct {
	cfg  sources.Config
	c    *sourceutil.Client
	base *url.URL
}

// New builds a JSON/HTTP source.
func New(cfg sources.Config, deps sources.Deps) (sources.Source, error) {
	base, err := url.Parse(cfg.URL)
	if err != nil || base.Host == "" {
		return nil, errors.New("the data source URL is not valid")
	}
	c := sourceutil.NewClient(cfg, deps)
	c.Timeout = sourceutil.Timeout(cfg)
	return &Source{cfg: cfg, c: c, base: base}, nil
}

// Column picks one value per row.
type Column struct {
	Selector string `json:"selector"`
	Name     string `json:"name"`
	Type     string `json:"type"` // string, number, time, boolean
}

// Target is a JSON/HTTP panel target.
type Target struct {
	Method string `json:"method"`
	// URL is a path (relative to the base URL) with an optional query, or
	// an absolute URL on the base URL's host.
	URL      string            `json:"url"`
	Path     string            `json:"path"`
	Params   map[string]string `json:"params"`
	Body     string            `json:"body"`
	BodyType string            `json:"bodyType"` // json, form, text
	Parser   string            `json:"parser"`   // json, csv, xml
	Root     string            `json:"root"`
	Columns  []Column          `json:"columns"`
	Format   string            `json:"format"` // table, timeseries
	// Delimiter is the CSV field separator (default comma).
	Delimiter string `json:"delimiter"`
}

// Resolve builds the request URL for a target: path and query from the
// target, scheme and host always from the configuration.
func (s *Source) Resolve(t Target) (*url.URL, error) {
	raw := t.URL
	if raw == "" {
		raw = t.Path
	}
	ref, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return nil, errors.New("the query URL is not valid")
	}
	if ref.User != nil {
		return nil, errors.New("put credentials in the credential fields, not in the URL")
	}
	var u url.URL
	if ref.IsAbs() || ref.Host != "" {
		if !strings.EqualFold(ref.Host, s.base.Host) || (ref.Scheme != "" && !strings.EqualFold(ref.Scheme, s.base.Scheme)) {
			return nil, errors.New("the query URL must be on the data source's host")
		}
		u = *ref
		u.Scheme, u.Host = s.base.Scheme, s.base.Host
	} else {
		u = *s.base
		u.RawPath = ""
		p := ref.Path
		if p != "" {
			u.Path = strings.TrimSuffix(s.base.Path, "/") + "/" + strings.TrimPrefix(p, "/")
		}
		q := s.base.Query()
		for k, vs := range ref.Query() {
			q[k] = vs
		}
		u.RawQuery = q.Encode()
	}
	// A path must stay under the base path.
	basePath := strings.TrimSuffix(s.base.Path, "/")
	clean := cleanPath(u.Path)
	if basePath != "" && clean != basePath && !strings.HasPrefix(clean, basePath+"/") {
		return nil, errors.New("the query URL must stay under the data source's base path")
	}
	u.Path = clean
	u.Fragment = ""
	q := u.Query()
	for k, v := range t.Params {
		q.Set(k, v)
	}
	for i := 1; i <= MaxQueryParams; i++ {
		if name := strings.TrimSpace(s.cfg.Setting("queryParamName" + strconv.Itoa(i))); name != "" {
			q.Set(name, s.cfg.Secrets["queryParamValue"+strconv.Itoa(i)])
		}
	}
	u.RawQuery = q.Encode()
	return &u, nil
}

// cleanPath resolves . and .. segments.
func cleanPath(p string) string {
	if p == "" {
		return ""
	}
	var out []string
	for _, seg := range strings.Split(p, "/") {
		switch seg {
		case ".":
		case "..":
			if len(out) > 1 {
				out = out[:len(out)-1]
			}
		default:
			out = append(out, seg)
		}
	}
	r := strings.Join(out, "/")
	if !strings.HasPrefix(r, "/") {
		r = "/" + r
	}
	return r
}

// Query runs every visible target.
func (s *Source) Query(ctx context.Context, req sources.Request) ([]model.Frame, error) {
	var frames []model.Frame
	for _, q := range sourceutil.Visible(req.Queries) {
		fs, err := s.query(ctx, q)
		if err != nil {
			return nil, s.c.Scrub(fmt.Errorf("query %s: %w", sourceutil.RefID(q), err))
		}
		frames = append(frames, fs...)
	}
	return frames, nil
}

func (s *Source) query(ctx context.Context, q sources.Query) ([]model.Frame, error) {
	var t Target
	if err := sourceutil.Decode(q, &t); err != nil {
		return nil, err
	}
	refID := sourceutil.RefID(q)
	u, err := s.Resolve(t)
	if err != nil {
		return nil, err
	}
	method := strings.ToUpper(t.Method)
	if method == "" {
		method = http.MethodGet
	}
	if method != http.MethodGet && method != http.MethodPost {
		return nil, errors.New("only GET and POST are supported")
	}
	var body io.Reader
	if method == http.MethodPost && t.Body != "" {
		body = strings.NewReader(t.Body)
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), body)
	if err != nil {
		return nil, errors.New("the query URL is not valid")
	}
	if body != nil {
		switch t.BodyType {
		case "form":
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		case "text":
			req.Header.Set("Content-Type", "text/plain")
		default:
			req.Header.Set("Content-Type", "application/json")
		}
	}
	switch t.Parser {
	case "csv":
		req.Header.Set("Accept", "text/csv, text/plain, */*")
	case "xml":
		req.Header.Set("Accept", "application/xml, text/xml, */*")
	default:
		req.Header.Set("Accept", "application/json, */*")
	}
	b, err := s.c.Do(ctx, req)
	if err != nil {
		return nil, err
	}
	frame, err := Parse(refID, t, b)
	if err != nil {
		return nil, err
	}
	frame.Meta.ExecutedQuery = method + " " + s.c.Redact(u.Path)
	if t.Format == "timeseries" || t.Format == "time_series" {
		return sourceutil.TableToSeries(frame), nil
	}
	return []model.Frame{frame}, nil
}

// Parse turns a response body into a table frame.
func Parse(refID string, t Target, b []byte) (model.Frame, error) {
	var (
		cols  []Column
		rows  [][]any
		names []string
		err   error
	)
	switch t.Parser {
	case "", "json":
		var v any
		dec := json.NewDecoder(bytes.NewReader(b))
		dec.UseNumber()
		if err := dec.Decode(&v); err != nil {
			return model.Frame{}, errors.New("the response is not valid JSON")
		}
		items := Select(v, t.Root)
		if len(items) == 1 {
			if arr, ok := items[0].([]any); ok {
				items = arr
			}
		}
		cols = t.Columns
		if len(cols) == 0 {
			cols = inferJSON(items)
		}
		for _, it := range items {
			row := make([]any, len(cols))
			for i, c := range cols {
				if c.Selector == "" || c.Selector == "." {
					row[i] = it
				} else if vals := Select(it, c.Selector); len(vals) > 0 {
					row[i] = vals[0]
				}
			}
			rows = append(rows, row)
		}
	case "csv":
		cols, rows, err = parseCSV(t, b)
	case "xml":
		cols, rows, err = parseXML(t, b)
	default:
		return model.Frame{}, fmt.Errorf("unknown parser %q", t.Parser)
	}
	if err != nil {
		return model.Frame{}, err
	}
	if len(rows) > MaxRows {
		rows = rows[:MaxRows]
	}
	types := make([]model.FieldType, len(cols))
	for i, c := range cols {
		names = append(names, columnName(c))
		types[i] = fieldType(c.Type)
		if c.Type == "" {
			types[i] = guessType(rows, i)
		}
	}
	for _, r := range rows {
		for i := range r {
			r[i] = convert(types[i], r[i])
		}
	}
	return model.TableFrame(refID, names, types, rows), nil
}

func columnName(c Column) string {
	if c.Name != "" {
		return c.Name
	}
	if c.Selector == "" || c.Selector == "." {
		return "value"
	}
	return c.Selector
}

func fieldType(t string) model.FieldType {
	switch t {
	case "number":
		return model.FieldNumber
	case "time", "timestamp":
		return model.FieldTime
	case "boolean", "bool":
		return model.FieldBoolean
	case "string":
		return model.FieldString
	}
	return model.FieldString
}

func guessType(rows [][]any, i int) model.FieldType {
	for _, r := range rows {
		switch r[i].(type) {
		case nil:
			continue
		case json.Number, float64:
			return model.FieldNumber
		case bool:
			return model.FieldBoolean
		case map[string]any, []any:
			return model.FieldOther
		}
		return model.FieldString
	}
	return model.FieldString
}

func convert(t model.FieldType, v any) any {
	if v == nil {
		return nil
	}
	switch t {
	case model.FieldNumber:
		return sourceutil.Number(v)
	case model.FieldTime:
		return sourceutil.ParseTime(v)
	case model.FieldBoolean:
		switch b := v.(type) {
		case bool:
			return b
		case string:
			p, err := strconv.ParseBool(strings.TrimSpace(b))
			if err != nil {
				return nil
			}
			return p
		}
		if n, ok := sourceutil.Number(v).(float64); ok {
			return n != 0
		}
		return nil
	case model.FieldString:
		return sourceutil.Text(v)
	}
	return v
}

func inferJSON(items []any) []Column {
	keys := map[string]bool{}
	for i, it := range items {
		if i >= 100 {
			break
		}
		m, ok := it.(map[string]any)
		if !ok {
			return []Column{{Selector: ".", Name: "value"}}
		}
		for k := range m {
			keys[k] = true
		}
	}
	names := make([]string, 0, len(keys))
	for k := range keys {
		names = append(names, k)
	}
	sort.Strings(names)
	cols := make([]Column, len(names))
	for i, n := range names {
		cols[i] = Column{Selector: n, Name: n}
	}
	return cols
}

// Select evaluates a dotted path with [n] and [*] on a decoded JSON value:
// "data.items[*].name", "$.rows[0]". An empty path selects the value.
func Select(v any, path string) []any {
	path = strings.TrimSpace(path)
	path = strings.TrimPrefix(path, "$")
	path = strings.TrimPrefix(path, ".")
	cur := []any{v}
	for _, step := range splitPath(path) {
		var next []any
		for _, c := range cur {
			switch {
			case step == "[*]" || step == "*":
				switch x := c.(type) {
				case []any:
					next = append(next, x...)
				case map[string]any:
					keys := make([]string, 0, len(x))
					for k := range x {
						keys = append(keys, k)
					}
					sort.Strings(keys)
					for _, k := range keys {
						next = append(next, x[k])
					}
				}
			case strings.HasPrefix(step, "["):
				n, err := strconv.Atoi(strings.Trim(step, "[]"))
				if arr, ok := c.([]any); ok && err == nil {
					if n < 0 {
						n += len(arr)
					}
					if n >= 0 && n < len(arr) {
						next = append(next, arr[n])
					}
				}
			default:
				if m, ok := c.(map[string]any); ok {
					if val, ok := m[step]; ok {
						next = append(next, val)
					}
				}
			}
		}
		cur = next
	}
	return cur
}

// splitPath splits "a.b[0][*].c" into a, b, [0], [*], c. Keys may be
// quoted with brackets: ['a.b'].
func splitPath(p string) []string {
	var out []string
	var cur strings.Builder
	flush := func() {
		if cur.Len() > 0 {
			out = append(out, cur.String())
			cur.Reset()
		}
	}
	for i := 0; i < len(p); i++ {
		switch c := p[i]; c {
		case '.':
			flush()
		case '[':
			flush()
			end := strings.IndexByte(p[i:], ']')
			if end < 0 {
				cur.WriteString(p[i:])
				i = len(p)
				continue
			}
			inner := p[i+1 : i+end]
			if len(inner) >= 2 && (inner[0] == '\'' || inner[0] == '"') {
				out = append(out, inner[1:len(inner)-1])
			} else {
				out = append(out, "["+inner+"]")
			}
			i += end
		default:
			cur.WriteByte(c)
		}
	}
	flush()
	return out
}

func parseCSV(t Target, b []byte) ([]Column, [][]any, error) {
	r := csv.NewReader(bytes.NewReader(b))
	r.FieldsPerRecord = -1
	r.LazyQuotes = true
	if t.Delimiter != "" {
		r.Comma = []rune(t.Delimiter)[0]
	}
	records, err := r.ReadAll()
	if err != nil {
		return nil, nil, errors.New("the response is not valid CSV")
	}
	if len(records) == 0 {
		return nil, nil, nil
	}
	header := records[0]
	index := map[string]int{}
	for i, h := range header {
		index[strings.TrimSpace(h)] = i
	}
	cols := t.Columns
	if len(cols) == 0 {
		for _, h := range header {
			h = strings.TrimSpace(h)
			cols = append(cols, Column{Selector: h, Name: h})
		}
	}
	var rows [][]any
	for _, rec := range records[1:] {
		row := make([]any, len(cols))
		for i, c := range cols {
			if j, ok := index[c.Selector]; ok && j < len(rec) {
				row[i] = rec[j]
			}
		}
		rows = append(rows, row)
	}
	// Untyped CSV columns whose every value is numeric become numbers.
	for i, c := range cols {
		if c.Type != "" {
			continue
		}
		numeric, any := true, false
		for _, r := range rows {
			s, _ := r[i].(string)
			if s == "" {
				continue
			}
			any = true
			if _, err := strconv.ParseFloat(strings.TrimSpace(s), 64); err != nil {
				numeric = false
				break
			}
		}
		if numeric && any {
			cols[i].Type = "number"
		} else {
			cols[i].Type = "string"
		}
	}
	return cols, rows, nil
}

// node is a parsed XML element.
type node struct {
	name     string
	attrs    map[string]string
	children []*node
	text     strings.Builder
}

func parseXMLTree(b []byte) (*node, error) {
	dec := xml.NewDecoder(bytes.NewReader(b))
	dec.Strict = false
	root := &node{name: "", attrs: map[string]string{}}
	stack := []*node{root}
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, errors.New("the response is not valid XML")
		}
		switch x := tok.(type) {
		case xml.StartElement:
			n := &node{name: x.Name.Local, attrs: map[string]string{}}
			for _, a := range x.Attr {
				n.attrs[a.Name.Local] = a.Value
			}
			top := stack[len(stack)-1]
			top.children = append(top.children, n)
			stack = append(stack, n)
		case xml.EndElement:
			if len(stack) > 1 {
				stack = stack[:len(stack)-1]
			}
		case xml.CharData:
			stack[len(stack)-1].text.Write(x)
		}
	}
	return root, nil
}

// selectXML follows a dotted path of element names from the document;
// [n] picks one match, [*] (or nothing) keeps every match.
func selectXML(n *node, path string) []*node {
	cur := []*node{n}
	for _, step := range splitPath(strings.TrimPrefix(strings.TrimPrefix(path, "$"), ".")) {
		var next []*node
		if strings.HasPrefix(step, "[") {
			if step == "[*]" {
				continue
			}
			i, err := strconv.Atoi(strings.Trim(step, "[]"))
			if err == nil && i >= 0 && i < len(cur) {
				next = []*node{cur[i]}
			}
			cur = next
			continue
		}
		for _, c := range cur {
			for _, ch := range c.children {
				if ch.name == step || step == "*" {
					next = append(next, ch)
				}
			}
		}
		cur = next
	}
	return cur
}

func xmlValue(n *node, sel string) any {
	if sel == "" || sel == "." {
		return strings.TrimSpace(n.text.String())
	}
	if strings.HasPrefix(sel, "@") {
		if v, ok := n.attrs[sel[1:]]; ok {
			return v
		}
		return nil
	}
	parts := strings.Split(sel, ".")
	last := parts[len(parts)-1]
	target := n
	if len(parts) > 1 || !strings.HasPrefix(last, "@") {
		path := sel
		attr := ""
		if i := strings.LastIndex(sel, ".@"); i >= 0 {
			path, attr = sel[:i], sel[i+2:]
		}
		ms := selectXML(n, path)
		if len(ms) == 0 {
			return nil
		}
		target = ms[0]
		if attr != "" {
			if v, ok := target.attrs[attr]; ok {
				return v
			}
			return nil
		}
	}
	return strings.TrimSpace(target.text.String())
}

func parseXML(t Target, b []byte) ([]Column, [][]any, error) {
	root, err := parseXMLTree(b)
	if err != nil {
		return nil, nil, err
	}
	items := selectXML(root, t.Root)
	cols := t.Columns
	if len(cols) == 0 && len(items) > 0 {
		first := items[0]
		seen := map[string]bool{}
		var attrs []string
		for k := range first.attrs {
			attrs = append(attrs, k)
		}
		sort.Strings(attrs)
		for _, a := range attrs {
			cols = append(cols, Column{Selector: "@" + a, Name: a})
		}
		for _, ch := range first.children {
			if !seen[ch.name] {
				seen[ch.name] = true
				cols = append(cols, Column{Selector: ch.name, Name: ch.name})
			}
		}
		if len(cols) == 0 {
			cols = []Column{{Selector: ".", Name: "value"}}
		}
	}
	rows := make([][]any, 0, len(items))
	for _, it := range items {
		row := make([]any, len(cols))
		for i, c := range cols {
			row[i] = xmlValue(it, c.Selector)
		}
		rows = append(rows, row)
	}
	for i := range cols {
		if cols[i].Type == "" {
			cols[i].Type = "string"
		}
	}
	return cols, rows, nil
}

// Metadata is not offered by JSON/HTTP sources.
func (s *Source) Metadata(ctx context.Context, req sources.MetaRequest) ([]string, error) {
	return nil, errors.New("JSON/HTTP data sources have no metadata to list")
}

// Health fetches the health path (or the base URL) and expects success.
func (s *Source) Health(ctx context.Context) error {
	u, err := s.Resolve(Target{URL: s.cfg.Setting("healthPath")})
	if err != nil {
		return s.c.Scrub(err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return s.c.Scrub(err)
	}
	req.Header.Set("Accept", "*/*")
	_, err = s.c.Do(ctx, req)
	return s.c.Scrub(err)
}
