// Package sourceutil holds the helpers the external data source kinds share:
// building requests against the configured base URL, applying the
// configured authentication, sending through the guarded client and turning
// failures into errors that are safe to show.
package sourceutil

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/telemetry/guard"
	"wemanageit/internal/telemetry/model"
	"wemanageit/internal/telemetry/sources"
)

// DefaultTimeout is the per-request timeout of every external source.
const DefaultTimeout = 30 * time.Second

// MaxCustomHeaders is how many custom header pairs a source may carry.
const MaxCustomHeaders = 8

// AuthSettings documents the shared HTTP authentication settings.
func AuthSettings() []sources.SettingField {
	return []sources.SettingField{
		{Name: "basicAuthUser", Label: "Basic authentication user", Type: "string", Help: "With the basicAuthPassword credential."},
		{Name: "httpHeaderName1", Label: "Custom header name", Type: "string", Help: "The value is the httpHeaderValue1 credential. Up to 8 headers (httpHeaderName1…8)."},
	}
}

// AuthSecrets are the shared HTTP credential fields.
func AuthSecrets() []string {
	out := []string{"basicAuthPassword", "token"}
	for i := 1; i <= MaxCustomHeaders; i++ {
		out = append(out, "httpHeaderValue"+strconv.Itoa(i))
	}
	return out
}

// ApplyAuth sets basic, bearer and custom header authentication from cfg.
func ApplyAuth(req *http.Request, cfg sources.Config) {
	if u := cfg.Setting("basicAuthUser"); u != "" {
		req.SetBasicAuth(u, cfg.Secrets["basicAuthPassword"])
	} else if t := cfg.Secrets["token"]; t != "" {
		req.Header.Set("Authorization", "Bearer "+t)
	}
	for i := 1; i <= MaxCustomHeaders; i++ {
		name := strings.TrimSpace(cfg.Setting("httpHeaderName" + strconv.Itoa(i)))
		if name == "" {
			continue
		}
		req.Header.Set(name, cfg.Secrets["httpHeaderValue"+strconv.Itoa(i)])
	}
}

// Client sends requests for one configured source.
type Client struct {
	Cfg     sources.Config
	Deps    sources.Deps
	Timeout time.Duration
	// Auth applies authentication; ApplyAuth when nil.
	Auth func(req *http.Request)
	// Headers are added to every request.
	Headers map[string]string
}

// NewClient returns a client with the default timeout and auth.
func NewClient(cfg sources.Config, deps sources.Deps) *Client {
	return &Client{Cfg: cfg, Deps: deps, Timeout: DefaultTimeout}
}

// URL joins the configured base URL and an API path.
func (c *Client) URL(path string, q url.Values) (*url.URL, error) {
	base, err := url.Parse(strings.TrimSpace(c.Cfg.URL))
	if err != nil || base.Host == "" {
		return nil, errors.New("the data source URL is not valid")
	}
	u := *base
	u.Path = strings.TrimSuffix(base.Path, "/") + "/" + strings.TrimPrefix(path, "/")
	u.RawPath = ""
	u.RawQuery = ""
	if len(base.Query()) > 0 || len(q) > 0 {
		all := base.Query()
		for k, vs := range q {
			all[k] = vs
		}
		u.RawQuery = all.Encode()
	}
	u.Fragment = ""
	return &u, nil
}

// NewRequest builds a request against the base URL.
func (c *Client) NewRequest(ctx context.Context, method, path string, q url.Values, body io.Reader) (*http.Request, error) {
	u, err := c.URL(path, q)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), body)
	if err != nil {
		return nil, sources.Error(err)
	}
	return req, nil
}

// Do sends req (applying auth and headers) and returns the body of a 2xx
// response. Other statuses become an *HTTPError.
func (c *Client) Do(ctx context.Context, req *http.Request) ([]byte, error) {
	if c.Auth != nil {
		c.Auth(req)
	} else {
		ApplyAuth(req, c.Cfg)
	}
	for k, v := range c.Headers {
		req.Header.Set(k, v)
	}
	if req.Header.Get("Accept") == "" {
		req.Header.Set("Accept", "application/json")
	}
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	resp, err := c.Deps.Do(ctx, c.Cfg, req, timeout)
	if err != nil {
		return nil, c.Scrub(err)
	}
	defer resp.Body.Close()
	b, err := guard.ReadLimited(resp.Body, sources.ResponseLimit)
	if err != nil {
		return nil, c.Scrub(err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return b, &HTTPError{Status: resp.StatusCode, Message: c.Redact(ErrorMessage(b))}
	}
	return b, nil
}

// JSON sends a request and decodes a JSON response into out (when non-nil).
func (c *Client) JSON(ctx context.Context, method, path string, q url.Values, body any, out any) error {
	var rd io.Reader
	if body != nil {
		switch b := body.(type) {
		case []byte:
			rd = bytes.NewReader(b)
		case string:
			rd = strings.NewReader(b)
		default:
			enc, err := json.Marshal(body)
			if err != nil {
				return err
			}
			rd = bytes.NewReader(enc)
		}
	}
	req, err := c.NewRequest(ctx, method, path, q, rd)
	if err != nil {
		return err
	}
	if body != nil && req.Header.Get("Content-Type") == "" {
		req.Header.Set("Content-Type", "application/json")
	}
	b, err := c.Do(ctx, req)
	if err != nil {
		return err
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(b, out); err != nil {
		return fmt.Errorf("the data source returned a response that is not valid JSON: %s", c.Redact(err.Error()))
	}
	return nil
}

// Redact removes every secret value of the source from s.
func (c *Client) Redact(s string) string { return Redact(c.Cfg, s) }

// Scrub makes err safe to show: secrets and URL credentials removed.
func (c *Client) Scrub(err error) error {
	if err == nil {
		return nil
	}
	return sources.Error(errors.New(c.Redact(err.Error())))
}

// Redact removes every secret value of cfg from s.
func Redact(cfg sources.Config, s string) string {
	vals := make([]string, 0, len(cfg.Secrets))
	for _, v := range cfg.Secrets {
		if len(v) >= 3 {
			vals = append(vals, v)
		}
	}
	// Longest first, so a secret containing another is removed whole.
	sort.Slice(vals, func(i, j int) bool { return len(vals[i]) > len(vals[j]) })
	for _, v := range vals {
		s = strings.ReplaceAll(s, v, "***")
	}
	return guard.Scrub(s)
}

// HTTPError is a non-2xx response.
type HTTPError struct {
	Status  int
	Message string
}

func (e *HTTPError) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("the data source answered %d %s", e.Status, http.StatusText(e.Status))
	}
	return fmt.Sprintf("the data source answered %d %s: %s", e.Status, http.StatusText(e.Status), e.Message)
}

// ErrorMessage extracts a readable message from an error response body:
// the "error" or "message" member of a JSON body, else the start of the
// text.
func ErrorMessage(b []byte) string {
	var m map[string]any
	if json.Unmarshal(b, &m) == nil {
		for _, k := range []string{"error", "message", "Message", "errorMessage", "reason"} {
			switch v := m[k].(type) {
			case string:
				if v != "" {
					return clip(v)
				}
			case map[string]any:
				for _, kk := range []string{"reason", "message", "data"} {
					if s, ok := v[kk].(string); ok && s != "" {
						return clip(s)
					}
				}
			}
		}
	}
	s := strings.TrimSpace(string(b))
	if strings.HasPrefix(s, "<") {
		return ""
	}
	return clip(s)
}

func clip(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 300 {
		s = s[:300] + "…"
	}
	return s
}

// Millis converts a time to milliseconds since the epoch.
func Millis(t time.Time) int64 { return t.UnixMilli() }

// FormatFloatSeconds renders t as seconds with millisecond precision, the
// form the Prometheus and Loki APIs accept.
func FormatFloatSeconds(t time.Time) string {
	return strconv.FormatFloat(float64(t.UnixMilli())/1000, 'f', -1, 64)
}

// ParseFloat parses a sample value as the Prometheus API renders it.
func ParseFloat(s string) float64 {
	switch s {
	case "+Inf", "Inf":
		return posInf
	case "-Inf":
		return negInf
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return nan
	}
	return f
}

// Number converts a decoded JSON value to a number cell (nil when not
// numeric).
func Number(v any) any {
	switch n := v.(type) {
	case float64:
		return n
	case json.Number:
		f, err := n.Float64()
		if err != nil {
			return nil
		}
		return f
	case int:
		return float64(n)
	case int64:
		return float64(n)
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(n), 64)
		if err != nil {
			return nil
		}
		return f
	case bool:
		if n {
			return 1.0
		}
		return 0.0
	}
	return nil
}

// Text converts a decoded JSON value to a string cell.
func Text(v any) string {
	switch s := v.(type) {
	case nil:
		return ""
	case string:
		return s
	case float64:
		return strconv.FormatFloat(s, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(s)
	case json.Number:
		return s.String()
	}
	b, _ := json.Marshal(v)
	return string(b)
}

// RefID returns the query's refId, "A" when unset.
func RefID(q sources.Query) string {
	if q.RefID == "" {
		return "A"
	}
	return q.RefID
}

var (
	posInf = math.Inf(1)
	negInf = math.Inf(-1)
	nan    = math.NaN()
)

// Decode unmarshals a target into v; an empty target leaves v unchanged.
func Decode(q sources.Query, v any) error {
	if len(bytes.TrimSpace(q.Raw)) == 0 {
		return nil
	}
	if err := json.Unmarshal(q.Raw, v); err != nil {
		return fmt.Errorf("query %s is not valid: %v", RefID(q), err)
	}
	return nil
}

// Timeout returns the source's timeout setting (seconds), at most the
// default.
func Timeout(cfg sources.Config) time.Duration {
	s := cfg.Number("timeout", 0)
	if s <= 0 || time.Duration(s*float64(time.Second)) > DefaultTimeout {
		return DefaultTimeout
	}
	return time.Duration(s * float64(time.Second))
}

// TableToSeries turns a table frame with a time field into time series:
// one timeseries-multi frame per number field and set of string values
// (the string fields become labels), in row order. A frame without a time
// field is returned as is.
func TableToSeries(t model.Frame) []model.Frame {
	ti := -1
	for i, f := range t.Fields {
		if f.Type == model.FieldTime {
			ti = i
			break
		}
	}
	if ti < 0 {
		return []model.Frame{t}
	}
	type series struct {
		labels map[string]string
		name   string
		ts, vs []any
	}
	idx := map[string]*series{}
	var order []*series
	for r := 0; r < t.Len(); r++ {
		labels := map[string]string{}
		for _, f := range t.Fields {
			if f.Type == model.FieldString {
				if s, ok := f.Values[r].(string); ok {
					labels[f.Name] = s
				}
			}
		}
		lk := model.FromMap(labels).Key()
		for _, f := range t.Fields {
			if f.Type != model.FieldNumber {
				continue
			}
			k := lk + "\x00" + f.Name
			se := idx[k]
			if se == nil {
				se = &series{labels: labels, name: f.Name}
				idx[k] = se
				order = append(order, se)
			}
			se.ts = append(se.ts, t.Fields[ti].Values[r])
			se.vs = append(se.vs, f.Values[r])
		}
	}
	out := make([]model.Frame, 0, len(order))
	for _, se := range order {
		out = append(out, model.Frame{RefID: t.RefID, Name: t.Name, Meta: model.FrameMeta{Type: "timeseries-multi", ExecutedQuery: t.Meta.ExecutedQuery},
			Fields: []model.Field{{Name: "Time", Type: model.FieldTime, Values: se.ts}, {Name: se.name, Type: model.FieldNumber, Labels: se.labels, Values: se.vs}}})
	}
	return out
}

// ParseTime reads a time cell: epoch seconds, milliseconds or nanoseconds
// (by magnitude), or a common text layout. It returns milliseconds, or nil.
func ParseTime(v any) any {
	switch t := v.(type) {
	case nil:
		return nil
	case time.Time:
		return t.UnixMilli()
	case string:
		s := strings.TrimSpace(t)
		if n, err := strconv.ParseFloat(s, 64); err == nil {
			return epoch(n)
		}
		for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05.999999999", "2006-01-02 15:04:05.999999999Z07:00", "2006-01-02 15:04:05.999999999", "2006-01-02", time.RFC1123Z, time.RFC1123} {
			if p, err := time.Parse(layout, s); err == nil {
				return p.UnixMilli()
			}
		}
		return nil
	}
	if n, ok := Number(v).(float64); ok {
		return epoch(n)
	}
	return nil
}

func epoch(n float64) int64 {
	switch a := math.Abs(n); {
	case a >= 1e17:
		return int64(n / 1e6)
	case a >= 1e14:
		return int64(n / 1e3)
	case a >= 1e11:
		return int64(n)
	}
	return int64(n * 1000)
}

// Visible returns the queries that are not hidden.
func Visible(qs []sources.Query) []sources.Query {
	out := make([]sources.Query, 0, len(qs))
	for _, q := range qs {
		if !q.Hide {
			out = append(out, q)
		}
	}
	return out
}
