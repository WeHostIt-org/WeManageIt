// Package googlesheets is the Google Sheets data source: a range of a
// spreadsheet as a table (or time series, when a column holds times),
// read through the Sheets API with an API key (for spreadsheets shared
// with anyone who has the link) or a service account key. Answers are
// kept for a while (five minutes by default) to stay within Google's
// quota.
package googlesheets

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/telemetry/model"
	"wemanageit/internal/telemetry/sources"
	"wemanageit/internal/telemetry/sources/internal/googleauth"
	"wemanageit/internal/telemetry/sources/internal/sourceutil"
)

// Scope is the read-only Sheets scope.
const Scope = "https://www.googleapis.com/auth/spreadsheets.readonly"

// sheetsURL is the API's base; tests point it at a local server.
var sheetsURL = "https://sheets.googleapis.com"

// Limits.
const (
	MaxRows         = 50000
	DefaultCacheTTL = 5 * time.Minute
	MaxCacheTTL     = 24 * time.Hour
)

func init() {
	sources.Register(sources.Kind{
		ID:            "googlesheets",
		Name:          "Google Sheets",
		Description:   "Show a range of a Google Sheets spreadsheet as a table, or as a time series when a column holds times. Signs in with an API key (link-shared spreadsheets) or a service account key.",
		Caps:          sources.Capabilities{Metrics: true, Tables: true, Annotations: true, Alerting: true},
		QueryLanguage: "googlesheets",
		SecretFields:  []string{"apiKey", "serviceAccountKey", "privateKey"},
		SettingFields: append([]sources.SettingField{
			{Name: "authenticationType", Label: "Authentication", Type: "select", Options: []string{"key", "jwt"}, Help: "key uses an API key and reads spreadsheets shared with anyone who has the link; jwt uses a service account key and reads spreadsheets shared with the service account."},
			{Name: "defaultSpreadsheet", Label: "Default spreadsheet", Type: "string", Help: "The ID in the spreadsheet's address. Test reads it; queries that name none use it."},
			{Name: "timeout", Label: "Timeout (seconds)", Type: "number", Help: "At most 30."},
		}, googleauth.Settings()...),
		URLRequired: false,
		New: func(cfg sources.Config, deps sources.Deps) (sources.Source, error) {
			return New(cfg, deps)
		},
	})
}

// Source is a Google Sheets data source.
type Source struct {
	cfg     sources.Config
	deps    sources.Deps
	jwt     bool
	tokens  *googleauth.Tokens
	timeout time.Duration

	mu    sync.Mutex
	cache map[string]cached
}

type cached struct {
	at     time.Time
	values [][]any
}

// New checks the authentication settings and builds a source.
func New(cfg sources.Config, deps sources.Deps) (*Source, error) {
	s := &Source{cfg: cfg, deps: deps, timeout: sourceutil.Timeout(cfg), cache: map[string]cached{}}
	switch cfg.Setting("authenticationType") {
	case "", "key":
		if strings.TrimSpace(cfg.Secrets["apiKey"]) == "" && (cfg.Secrets["serviceAccountKey"] != "" || cfg.Secrets["privateKey"] != "") {
			return nil, errors.New("authentication is key but only a service account key is set: choose jwt")
		}
	case "jwt":
		if _, err := googleauth.ParseKey(cfg); err != nil {
			return nil, err
		}
		s.jwt = true
		s.tokens = &googleauth.Tokens{Cfg: cfg, Deps: deps}
	default:
		return nil, fmt.Errorf("authentication must be key or jwt, not %q", cfg.Setting("authenticationType"))
	}
	return s, nil
}

func (s *Source) client(ctx context.Context) (*sourceutil.Client, error) {
	cfg := s.cfg
	cfg.URL = sheetsURL
	c := sourceutil.NewClient(cfg, s.deps)
	c.Timeout = s.timeout
	if s.jwt {
		tok, err := s.tokens.Token(ctx, Scope)
		if err != nil {
			return nil, err
		}
		c.Auth = func(req *http.Request) { req.Header.Set("Authorization", "Bearer "+tok) }
		return c, nil
	}
	key := strings.TrimSpace(s.cfg.Secrets["apiKey"])
	if key == "" {
		return nil, errors.New("an API key is needed")
	}
	// The key travels in a header rather than the address, so it never
	// reaches a log line with the URL.
	c.Auth = func(req *http.Request) { req.Header.Set("X-Goog-Api-Key", key) }
	return c, nil
}

func (s *Source) scrub(err error) error { return sourceutil.NewClient(s.cfg, s.deps).Scrub(err) }

var idPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{10,200}$`)

// Target is a Google Sheets panel target.
type Target struct {
	Spreadsheet          string `json:"spreadsheet"`
	Range                string `json:"range"`
	CacheDurationSeconds *int   `json:"cacheDurationSeconds"`
	UseTimeFilter        bool   `json:"useTimeFilter"`
}

// spreadsheetID accepts an ID or a spreadsheet's address.
func spreadsheetID(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.Index(s, "/spreadsheets/d/"); i >= 0 {
		s = s[i+len("/spreadsheets/d/"):]
		if j := strings.IndexAny(s, "/?#"); j >= 0 {
			s = s[:j]
		}
	}
	return s
}

// Query runs every visible target.
func (s *Source) Query(ctx context.Context, req sources.Request) ([]model.Frame, error) {
	var frames []model.Frame
	for _, q := range sourceutil.Visible(req.Queries) {
		f, err := s.query(ctx, req, q)
		if err != nil {
			return nil, s.scrub(fmt.Errorf("query %s: %w", sourceutil.RefID(q), err))
		}
		frames = append(frames, f...)
	}
	return frames, nil
}

func (s *Source) query(ctx context.Context, req sources.Request, q sources.Query) ([]model.Frame, error) {
	var t Target
	if err := sourceutil.Decode(q, &t); err != nil {
		return nil, err
	}
	id := spreadsheetID(t.Spreadsheet)
	if id == "" {
		id = spreadsheetID(s.cfg.Setting("defaultSpreadsheet"))
	}
	if id == "" {
		return nil, nil
	}
	if !idPattern.MatchString(id) {
		return nil, errors.New("the spreadsheet is not a spreadsheet ID or address")
	}
	ttl := DefaultCacheTTL
	if t.CacheDurationSeconds != nil {
		ttl = time.Duration(*t.CacheDurationSeconds) * time.Second
		if ttl > MaxCacheTTL {
			ttl = MaxCacheTTL
		}
	}
	values, err := s.values(ctx, id, strings.TrimSpace(t.Range), ttl)
	if err != nil {
		return nil, err
	}
	f := Frame(sourceutil.RefID(q), values)
	f.Meta.ExecutedQuery = id + " " + t.Range
	if t.UseTimeFilter {
		f = timeFilter(f, req.From, req.To)
	}
	if f.Len() >= MaxRows {
		f.Meta.Notices = append(f.Meta.Notices, model.Notice{Severity: "warning", Text: fmt.Sprintf("Only the first %d rows are shown.", MaxRows)})
	}
	return []model.Frame{f}, nil
}

// values reads a range (the first sheet when empty), from the cache when
// it is younger than ttl.
func (s *Source) values(ctx context.Context, id, rng string, ttl time.Duration) ([][]any, error) {
	key := id + "\x00" + rng
	s.mu.Lock()
	if c, ok := s.cache[key]; ok && ttl > 0 && time.Since(c.at) < ttl {
		s.mu.Unlock()
		return c.values, nil
	}
	s.mu.Unlock()
	c, err := s.client(ctx)
	if err != nil {
		return nil, err
	}
	if rng == "" {
		sheets, err := s.sheets(ctx, c, id)
		if err != nil {
			return nil, err
		}
		if len(sheets) == 0 {
			return nil, errors.New("the spreadsheet has no sheets")
		}
		rng = "'" + strings.ReplaceAll(sheets[0], "'", "''") + "'"
	}
	p := url.Values{"valueRenderOption": {"UNFORMATTED_VALUE"}, "dateTimeRenderOption": {"FORMATTED_STRING"}, "majorDimension": {"ROWS"}}
	var res struct {
		Values [][]any `json:"values"`
	}
	if err := c.JSON(ctx, http.MethodGet, "v4/spreadsheets/"+id+"/values/"+rng, p, nil, &res); err != nil {
		return nil, err
	}
	if len(res.Values) > MaxRows+1 {
		res.Values = res.Values[:MaxRows+1]
	}
	s.mu.Lock()
	if len(s.cache) > 200 {
		s.cache = map[string]cached{}
	}
	s.cache[key] = cached{time.Now(), res.Values}
	s.mu.Unlock()
	return res.Values, nil
}

func (s *Source) sheets(ctx context.Context, c *sourceutil.Client, id string) ([]string, error) {
	var res struct {
		Sheets []struct {
			Properties struct {
				Title string `json:"title"`
			} `json:"properties"`
		} `json:"sheets"`
	}
	if err := c.JSON(ctx, http.MethodGet, "v4/spreadsheets/"+id, url.Values{"fields": {"sheets.properties.title"}}, nil, &res); err != nil {
		return nil, err
	}
	out := make([]string, 0, len(res.Sheets))
	for _, sh := range res.Sheets {
		out = append(out, sh.Properties.Title)
	}
	return out, nil
}

// Frame turns rows (the first one the header) into a table frame. A
// column whose filled cells are all numbers is a number column, all
// booleans a boolean column, all times a time column; anything else is
// text.
func Frame(refID string, values [][]any) model.Frame {
	if len(values) == 0 {
		return model.TableFrame(refID, nil, nil, nil)
	}
	header := values[0]
	rows := values[1:]
	n := len(header)
	for _, r := range rows {
		if len(r) > n {
			n = len(r)
		}
	}
	names := make([]string, n)
	seen := map[string]int{}
	for i := range names {
		name := ""
		if i < len(header) {
			name = strings.TrimSpace(sourceutil.Text(header[i]))
		}
		if name == "" {
			name = fmt.Sprintf("Field %d", i+1)
		}
		if c := seen[name]; c > 0 {
			name = fmt.Sprintf("%s %d", name, c+1)
		}
		seen[name]++
		names[i] = name
	}
	cell := func(r []any, i int) any {
		if i >= len(r) {
			return nil
		}
		if s, ok := r[i].(string); ok && strings.TrimSpace(s) == "" {
			return nil
		}
		return r[i]
	}
	types := make([]model.FieldType, n)
	for i := range types {
		num, boolean, tm, filled := true, true, true, false
		for _, r := range rows {
			v := cell(r, i)
			if v == nil {
				continue
			}
			filled = true
			_, isNum := v.(float64)
			_, isBool := v.(bool)
			s, isStr := v.(string)
			num = num && isNum
			boolean = boolean && isBool
			tm = tm && isStr && sourceutil.ParseTime(s) != nil && !numeric(s)
		}
		switch {
		case !filled:
			types[i] = model.FieldString
		case num:
			types[i] = model.FieldNumber
		case boolean:
			types[i] = model.FieldBoolean
		case tm:
			types[i] = model.FieldTime
		default:
			types[i] = model.FieldString
		}
	}
	out := make([][]any, 0, len(rows))
	for _, r := range rows {
		row := make([]any, n)
		for i := range row {
			v := cell(r, i)
			switch {
			case v == nil:
			case types[i] == model.FieldTime:
				row[i] = sourceutil.ParseTime(v)
			case types[i] == model.FieldString:
				row[i] = sourceutil.Text(v)
			default:
				row[i] = v
			}
		}
		out = append(out, row)
	}
	return model.TableFrame(refID, names, types, out)
}

func numeric(s string) bool {
	_, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	return err == nil
}

// timeFilter keeps the rows whose first time column is in [from, to].
func timeFilter(f model.Frame, from, to time.Time) model.Frame {
	ti := -1
	for i, fd := range f.Fields {
		if fd.Type == model.FieldTime {
			ti = i
			break
		}
	}
	if ti < 0 {
		return f
	}
	keep := []int{}
	for r, v := range f.Fields[ti].Values {
		if ms, ok := v.(int64); ok && ms >= from.UnixMilli() && ms <= to.UnixMilli() {
			keep = append(keep, r)
		}
	}
	for i := range f.Fields {
		vals := make([]any, len(keep))
		for j, r := range keep {
			vals[j] = f.Fields[i].Values[r]
		}
		f.Fields[i].Values = vals
	}
	return f
}

// Metadata lists the sheets of Params["spreadsheet"] (or the default).
func (s *Source) Metadata(ctx context.Context, req sources.MetaRequest) ([]string, error) {
	if req.What != "sheets" {
		return nil, fmt.Errorf("Google Sheets has no %q metadata; ask for sheets", req.What)
	}
	id := spreadsheetID(req.Params["spreadsheet"])
	if id == "" {
		id = spreadsheetID(s.cfg.Setting("defaultSpreadsheet"))
	}
	if !idPattern.MatchString(id) {
		return nil, errors.New("name a spreadsheet")
	}
	c, err := s.client(ctx)
	if err != nil {
		return nil, s.scrub(err)
	}
	out, err := s.sheets(ctx, c, id)
	return out, s.scrub(err)
}

// Health reads the default spreadsheet's sheet names (with a service
// account, signing in is enough when there is none).
func (s *Source) Health(ctx context.Context) error {
	id := spreadsheetID(s.cfg.Setting("defaultSpreadsheet"))
	if id == "" {
		if !s.jwt {
			return errors.New("set a default spreadsheet so the API key can be tested")
		}
		_, err := s.client(ctx)
		return s.scrub(err)
	}
	if !idPattern.MatchString(id) {
		return errors.New("the default spreadsheet is not a spreadsheet ID or address")
	}
	c, err := s.client(ctx)
	if err != nil {
		return s.scrub(err)
	}
	var out json.RawMessage
	return s.scrub(c.JSON(ctx, http.MethodGet, "v4/spreadsheets/"+id, url.Values{"fields": {"spreadsheetId"}}, nil, &out))
}
