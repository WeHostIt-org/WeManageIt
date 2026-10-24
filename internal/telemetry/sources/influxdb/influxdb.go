// Package influxdb is the InfluxDB data source: InfluxQL through GET /query
// (InfluxDB 1.x, and 2.x through its v1 compatibility API) and SQL through
// POST /api/v3/query_sql (InfluxDB 3). Flux is not supported: InfluxDB 3
// deprecates it.
package influxdb

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/telemetry/model"
	"wemanageit/internal/telemetry/sources"
	"wemanageit/internal/telemetry/sources/internal/sourceutil"
)

func init() {
	sources.Register(sources.Kind{
		ID:            "influxdb",
		Name:          "InfluxDB",
		Description:   "Query InfluxDB with InfluxQL (versions 1 and 2) or SQL (version 3). Use $timeFilter and $__interval in queries to follow the dashboard's time range and resolution.",
		Caps:          sources.Capabilities{Metrics: true, Tables: true, Logs: true, Annotations: true, Alerting: true},
		QueryLanguage: "influxql",
		SecretFields:  []string{"password", "token"},
		SettingFields: []sources.SettingField{
			{Name: "version", Label: "Version", Type: "select", Options: []string{"1", "2", "3"}, Help: "1 and 2 use InfluxQL (2 through its v1 compatibility API); 3 uses SQL."},
			{Name: "database", Label: "Database or bucket", Type: "string"},
			{Name: "user", Label: "User", Type: "string", Help: "With the password credential (version 1). Versions 2 and 3 use the token credential."},
			{Name: "timeout", Label: "Timeout (seconds)", Type: "number", Help: "At most 30."},
		},
		URLRequired: true,
		New:         New,
	})
}

// Source is an InfluxDB data source.
type Source struct {
	cfg     sources.Config
	c       *sourceutil.Client
	version string
	db      string
}

// New builds an InfluxDB source.
func New(cfg sources.Config, deps sources.Deps) (sources.Source, error) {
	v := cfg.Setting("version")
	if v == "" {
		v = "1"
	}
	if v != "1" && v != "2" && v != "3" {
		return nil, errors.New("the InfluxDB version must be 1, 2 or 3")
	}
	s := &Source{cfg: cfg, version: v, db: cfg.Setting("database")}
	s.c = sourceutil.NewClient(cfg, deps)
	s.c.Timeout = sourceutil.Timeout(cfg)
	s.c.Auth = s.auth
	return s, nil
}

func (s *Source) auth(req *http.Request) {
	tok := s.cfg.Secrets["token"]
	switch {
	case s.cfg.Setting("user") != "" && s.version == "1":
		req.SetBasicAuth(s.cfg.Setting("user"), s.cfg.Secrets["password"])
	case tok != "" && s.version == "3":
		req.Header.Set("Authorization", "Bearer "+tok)
	case tok != "":
		req.Header.Set("Authorization", "Token "+tok)
	case s.cfg.Setting("user") != "":
		req.SetBasicAuth(s.cfg.Setting("user"), s.cfg.Secrets["password"])
	}
}

// Target is an InfluxDB panel target.
type Target struct {
	Query        string `json:"query"`
	RawSQL       string `json:"rawSql"`
	ResultFormat string `json:"resultFormat"` // time_series, table, logs
	Format       string `json:"format"`
	Alias        string `json:"alias"`
}

func (t Target) text() string {
	if strings.TrimSpace(t.Query) != "" {
		return t.Query
	}
	return t.RawSQL
}

func (t Target) format() string {
	if t.ResultFormat != "" {
		return t.ResultFormat
	}
	if t.Format != "" {
		return t.Format
	}
	return "time_series"
}

// Interval renders a step as an InfluxQL duration literal in its largest
// exact unit.
func Interval(d time.Duration) string {
	switch {
	case d <= 0:
		return "1ms"
	case d%time.Hour == 0:
		return strconv.FormatInt(int64(d/time.Hour), 10) + "h"
	case d%time.Minute == 0:
		return strconv.FormatInt(int64(d/time.Minute), 10) + "m"
	case d%time.Second == 0:
		return strconv.FormatInt(int64(d/time.Second), 10) + "s"
	}
	return strconv.FormatInt(d.Milliseconds(), 10) + "ms"
}

// Macros substitutes $timeFilter, $__timeFilter, $__interval,
// $__interval_ms, $__timeFrom and $__timeTo. InfluxQL gets epoch
// milliseconds; SQL (version 3) gets RFC 3339 timestamps and intervals
// such as "30 seconds" for INTERVAL '$__interval'.
func Macros(q string, sql bool, from, to time.Time, step time.Duration) string {
	if sql {
		f, t := "'"+from.UTC().Format(time.RFC3339Nano)+"'", "'"+to.UTC().Format(time.RFC3339Nano)+"'"
		filter := "time >= " + f + " AND time <= " + t
		iv := strconv.FormatInt(step.Milliseconds(), 10) + " milliseconds"
		if step%time.Second == 0 {
			iv = strconv.FormatInt(int64(step/time.Second), 10) + " seconds"
		}
		return strings.NewReplacer("$__timeFilter", filter, "$timeFilter", filter, "$__interval_ms", strconv.FormatInt(step.Milliseconds(), 10),
			"$__interval", iv, "$__timeFrom", f, "$__timeTo", t).Replace(q)
	}
	fm, tm := strconv.FormatInt(from.UnixMilli(), 10)+"ms", strconv.FormatInt(to.UnixMilli(), 10)+"ms"
	filter := "time >= " + fm + " and time <= " + tm
	return strings.NewReplacer("$__timeFilter", filter, "$timeFilter", filter, "$__interval_ms", strconv.FormatInt(step.Milliseconds(), 10),
		"$__interval", Interval(step), "$interval", Interval(step), "$__timeFrom", fm, "$__timeTo", tm).Replace(q)
}

var intoClause = regexp.MustCompile(`(?i)\binto\b`)

// readOnly refuses InfluxQL that writes: SELECT … INTO and statements other
// than SELECT and SHOW.
func readOnly(q string) error {
	plain := stripQuoted(q)
	if intoClause.MatchString(plain) {
		return errors.New("SELECT … INTO writes data and is not allowed")
	}
	for _, st := range strings.Split(plain, ";") {
		st = strings.TrimSpace(st)
		if st == "" {
			continue
		}
		w := strings.ToUpper(strings.Fields(st)[0])
		if w != "SELECT" && w != "SHOW" && w != "EXPLAIN" {
			return fmt.Errorf("only SELECT and SHOW statements are allowed, not %s", w)
		}
	}
	return nil
}

// stripQuoted blanks quoted strings and identifiers.
func stripQuoted(q string) string {
	b := []byte(q)
	for i := 0; i < len(b); i++ {
		if b[i] != '\'' && b[i] != '"' {
			continue
		}
		quote := b[i]
		for j := i + 1; j < len(b); j++ {
			if b[j] == '\\' {
				b[j] = ' '
				if j+1 < len(b) {
					b[j+1] = ' '
				}
				j++
				continue
			}
			if b[j] == quote {
				i = j
				break
			}
			b[j] = ' '
			i = j
		}
	}
	return string(b)
}

// Query runs every visible target.
func (s *Source) Query(ctx context.Context, req sources.Request) ([]model.Frame, error) {
	var frames []model.Frame
	for _, q := range sourceutil.Visible(req.Queries) {
		fs, err := s.query(ctx, req, q)
		if err != nil {
			return nil, s.c.Scrub(fmt.Errorf("query %s: %w", sourceutil.RefID(q), err))
		}
		frames = append(frames, fs...)
	}
	return frames, nil
}

func (s *Source) query(ctx context.Context, req sources.Request, q sources.Query) ([]model.Frame, error) {
	var t Target
	if err := sourceutil.Decode(q, &t); err != nil {
		return nil, err
	}
	text := strings.TrimSpace(t.text())
	if text == "" {
		return nil, nil
	}
	refID := sourceutil.RefID(q)
	sql := s.version == "3"
	text = Macros(text, sql, req.From, req.To, req.Step(q))
	var (
		frames []model.Frame
		err    error
	)
	if sql {
		cols, rows, qerr := s.sql(ctx, text)
		if qerr != nil {
			return nil, qerr
		}
		frames = SQLFrames(refID, cols, rows, t.format())
	} else {
		if err := readOnly(text); err != nil {
			return nil, err
		}
		res, qerr := s.influxql(ctx, text)
		if qerr != nil {
			return nil, qerr
		}
		frames, err = InfluxQLFrames(refID, res, t.format(), t.Alias)
		if err != nil {
			return nil, err
		}
	}
	if len(frames) == 0 {
		frames = []model.Frame{{RefID: refID, Meta: model.FrameMeta{Type: "table"}}}
	}
	for i := range frames {
		frames[i].Meta.ExecutedQuery = text
	}
	return frames, nil
}

// Series is one InfluxQL result series.
type Series struct {
	Name    string            `json:"name"`
	Tags    map[string]string `json:"tags"`
	Columns []string          `json:"columns"`
	Values  [][]any           `json:"values"`
}

// Result is one InfluxQL statement result.
type Result struct {
	StatementID int      `json:"statement_id"`
	Series      []Series `json:"series"`
	Error       string   `json:"error"`
}

func (s *Source) influxql(ctx context.Context, text string) ([]Result, error) {
	p := url.Values{"q": {text}, "epoch": {"ms"}}
	if s.db != "" {
		p.Set("db", s.db)
	}
	var out struct {
		Results []Result `json:"results"`
		Error   string   `json:"error"`
	}
	err := s.c.JSON(ctx, http.MethodGet, "query", p, nil, &out)
	if err != nil {
		return nil, err
	}
	if out.Error != "" {
		return nil, errors.New(s.c.Redact(out.Error))
	}
	for _, r := range out.Results {
		if r.Error != "" {
			return nil, errors.New(s.c.Redact(r.Error))
		}
	}
	return out.Results, nil
}

// InfluxQLFrames converts InfluxQL results: time series (one frame per
// series and value column), a table, or logs.
func InfluxQLFrames(refID string, results []Result, format, alias string) ([]model.Frame, error) {
	var frames []model.Frame
	for _, r := range results {
		switch format {
		case "table":
			frames = append(frames, influxTable(refID, r.Series)...)
		case "logs":
			frames = append(frames, influxLogs(refID, r.Series))
		default:
			for _, se := range r.Series {
				ti := indexOf(se.Columns, "time")
				if ti < 0 {
					frames = append(frames, influxTable(refID, []Series{se})...)
					continue
				}
				for ci, col := range se.Columns {
					if ci == ti {
						continue
					}
					f := model.Frame{RefID: refID, Name: se.Name, Meta: model.FrameMeta{Type: "timeseries-multi"}}
					ts := make([]any, len(se.Values))
					vs := make([]any, len(se.Values))
					for i, row := range se.Values {
						ts[i] = timeMs(cell(row, ti))
						vs[i] = sourceutil.Number(cell(row, ci))
					}
					vf := model.Field{Name: "Value", Type: model.FieldNumber, Labels: se.Tags, Values: vs}
					vf.Config = map[string]any{"displayNameFromDS": seriesName(se, col, alias)}
					f.Fields = []model.Field{{Name: "Time", Type: model.FieldTime, Values: ts}, vf}
					frames = append(frames, f)
				}
			}
		}
	}
	return frames, nil
}

var aliasRef = regexp.MustCompile(`\$(\w+)|\[\[([\w.]+)\]\]`)

// seriesName follows Grafana: an alias with $m, $measurement, $col and
// $tag_<name>, else measurement.column {tags}.
func seriesName(se Series, col, alias string) string {
	if alias != "" {
		return aliasRef.ReplaceAllStringFunc(alias, func(m string) string {
			sub := aliasRef.FindStringSubmatch(m)
			name := sub[1]
			if name == "" {
				name = sub[2]
			}
			switch {
			case name == "m" || name == "measurement":
				return se.Name
			case name == "col":
				return col
			case strings.HasPrefix(name, "tag_"):
				return se.Tags[strings.TrimPrefix(name, "tag_")]
			}
			return m
		})
	}
	name := se.Name + "." + col
	if len(se.Tags) > 0 {
		keys := make([]string, 0, len(se.Tags))
		for k := range se.Tags {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		parts := make([]string, len(keys))
		for i, k := range keys {
			parts[i] = k + ": " + se.Tags[k]
		}
		name += " {" + strings.Join(parts, ", ") + "}"
	}
	return name
}

func influxTable(refID string, series []Series) []model.Frame {
	var frames []model.Frame
	for _, se := range series {
		tagKeys := make([]string, 0, len(se.Tags))
		for k := range se.Tags {
			tagKeys = append(tagKeys, k)
		}
		sort.Strings(tagKeys)
		cols := append([]string{}, se.Columns...)
		cols = append(cols, tagKeys...)
		types := make([]model.FieldType, len(cols))
		for i, c := range se.Columns {
			types[i] = columnType(c, se.Values, i)
		}
		for i := range tagKeys {
			types[len(se.Columns)+i] = model.FieldString
		}
		rows := make([][]any, len(se.Values))
		for ri, row := range se.Values {
			out := make([]any, len(cols))
			for i := range se.Columns {
				out[i] = convert(types[i], cell(row, i))
			}
			for i, k := range tagKeys {
				out[len(se.Columns)+i] = se.Tags[k]
			}
			rows[ri] = out
		}
		f := model.TableFrame(refID, cols, types, rows)
		f.Name = se.Name
		frames = append(frames, f)
	}
	return frames
}

func influxLogs(refID string, series []Series) model.Frame {
	var lines []model.LogLine
	for _, se := range series {
		ti := indexOf(se.Columns, "time")
		for _, row := range se.Values {
			l := model.LogLine{Labels: model.FromMap(se.Tags), Attrs: map[string]string{}}
			if ti >= 0 {
				l.T = timeMs(cell(row, ti)).(int64) * int64(time.Millisecond)
			}
			for i, c := range se.Columns {
				if i == ti {
					continue
				}
				v := sourceutil.Text(cell(row, i))
				switch strings.ToLower(c) {
				case "message", "msg", "body", "log", "line":
					if l.Body == "" {
						l.Body = v
						continue
					}
				case "level", "severity", "lvl":
					l.Severity = strings.ToLower(v)
					continue
				}
				if v != "" {
					l.Attrs[c] = v
				}
			}
			lines = append(lines, l)
		}
	}
	sort.SliceStable(lines, func(i, j int) bool { return lines[i].T > lines[j].T })
	return model.LogsFrame(refID, lines)
}

func indexOf(cols []string, name string) int {
	for i, c := range cols {
		if c == name {
			return i
		}
	}
	return -1
}

func cell(row []any, i int) any {
	if i < len(row) {
		return row[i]
	}
	return nil
}

// timeMs converts an epoch-millisecond number or an RFC 3339 string.
func timeMs(v any) any {
	switch t := v.(type) {
	case float64:
		return int64(t)
	case json.Number:
		n, _ := t.Int64()
		return n
	case string:
		for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05.999999999", "2006-01-02 15:04:05.999999999"} {
			if p, err := time.Parse(layout, t); err == nil {
				return p.UnixMilli()
			}
		}
	}
	return int64(0)
}

func columnType(name string, rows [][]any, i int) model.FieldType {
	if name == "time" {
		return model.FieldTime
	}
	for _, r := range rows {
		switch cell(r, i).(type) {
		case nil:
			continue
		case float64, json.Number:
			return model.FieldNumber
		case bool:
			return model.FieldBoolean
		case string:
			return model.FieldString
		default:
			return model.FieldOther
		}
	}
	return model.FieldString
}

func convert(t model.FieldType, v any) any {
	switch t {
	case model.FieldTime:
		if v == nil {
			return nil
		}
		return timeMs(v)
	case model.FieldNumber:
		return sourceutil.Number(v)
	case model.FieldString:
		if v == nil {
			return nil
		}
		return sourceutil.Text(v)
	}
	return v
}

// sql runs an InfluxDB 3 SQL query and returns its columns in order and
// its rows.
func (s *Source) sql(ctx context.Context, text string) ([]string, [][]any, error) {
	body, _ := json.Marshal(map[string]any{"db": s.db, "q": text, "format": "json"})
	req, err := s.c.NewRequest(ctx, http.MethodPost, "api/v3/query_sql", nil, bytes.NewReader(body))
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	b, err := s.c.Do(ctx, req)
	if err != nil {
		return nil, nil, err
	}
	return DecodeRows(b)
}

// DecodeRows reads a JSON array of row objects, keeping the column order
// of the first appearance of each key.
func DecodeRows(b []byte) ([]string, [][]any, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	bad := errors.New("InfluxDB's SQL result could not be read")
	tok, err := dec.Token()
	if err != nil || tok != json.Delim('[') {
		return nil, nil, bad
	}
	index := map[string]int{}
	var cols []string
	var rows []map[string]any
	for dec.More() {
		if t, err := dec.Token(); err != nil || t != json.Delim('{') {
			return nil, nil, bad
		}
		row := map[string]any{}
		for dec.More() {
			kt, err := dec.Token()
			if err != nil {
				return nil, nil, bad
			}
			k, _ := kt.(string)
			var v any
			if err := dec.Decode(&v); err != nil {
				return nil, nil, bad
			}
			if _, ok := index[k]; !ok {
				index[k] = len(cols)
				cols = append(cols, k)
			}
			row[k] = v
		}
		if _, err := dec.Token(); err != nil {
			return nil, nil, bad
		}
		rows = append(rows, row)
	}
	if _, err := dec.Token(); err != nil && err != io.EOF {
		return nil, nil, bad
	}
	out := make([][]any, len(rows))
	for i, r := range rows {
		vals := make([]any, len(cols))
		for k, v := range r {
			vals[index[k]] = v
		}
		out[i] = vals
	}
	return cols, out, nil
}

// SQLFrames converts SQL rows. Time series: a time column, numeric value
// columns and string columns as labels, one frame per label set and value
// column. Otherwise a table.
func SQLFrames(refID string, cols []string, rows [][]any, format string) []model.Frame {
	types := make([]model.FieldType, len(cols))
	for i, c := range cols {
		types[i] = columnType(c, rows, i)
	}
	ti := indexOf(cols, "time")
	if format != "time_series" || ti < 0 {
		conv := make([][]any, len(rows))
		for ri, r := range rows {
			out := make([]any, len(cols))
			for i := range cols {
				out[i] = convert(types[i], r[i])
			}
			conv[ri] = out
		}
		return []model.Frame{model.TableFrame(refID, cols, types, conv)}
	}
	type key struct {
		labels string
		col    int
	}
	type series struct {
		labels map[string]string
		col    int
		ts, vs []any
	}
	idx := map[key]*series{}
	var order []*series
	for _, r := range rows {
		labels := map[string]string{}
		for i, c := range cols {
			if types[i] == model.FieldString && i != ti {
				labels[c] = sourceutil.Text(r[i])
			}
		}
		lk := model.FromMap(labels).Key()
		for i := range cols {
			if types[i] != model.FieldNumber {
				continue
			}
			k := key{lk, i}
			se := idx[k]
			if se == nil {
				se = &series{labels: labels, col: i}
				idx[k] = se
				order = append(order, se)
			}
			se.ts = append(se.ts, timeMs(r[ti]))
			se.vs = append(se.vs, sourceutil.Number(r[i]))
		}
	}
	frames := make([]model.Frame, 0, len(order))
	for _, se := range order {
		vf := model.Field{Name: cols[se.col], Type: model.FieldNumber, Labels: se.labels, Values: se.vs}
		frames = append(frames, model.Frame{RefID: refID, Meta: model.FrameMeta{Type: "timeseries-multi"},
			Fields: []model.Field{{Name: "Time", Type: model.FieldTime, Values: se.ts}, vf}})
	}
	return frames
}

// quoteIdent quotes an InfluxQL or SQL identifier.
func quoteIdent(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

// Metadata answers databases, measurements, fields, tagKeys and tagValues
// (InfluxQL; Params["measurement"], Label for the tag key) or tables and
// columns (SQL; Params["table"]).
func (s *Source) Metadata(ctx context.Context, req sources.MetaRequest) ([]string, error) {
	out, err := s.metadata(ctx, req)
	return out, s.c.Scrub(err)
}

func (s *Source) metadata(ctx context.Context, req sources.MetaRequest) ([]string, error) {
	var out []string
	if s.version == "3" {
		var q string
		switch req.What {
		case "tables", "measurements":
			q = "SELECT table_name FROM information_schema.tables WHERE table_schema = 'iox' ORDER BY table_name"
		case "columns", "fields":
			table := req.Params["table"]
			if table == "" {
				table = req.Params["measurement"]
			}
			q = "SELECT column_name FROM information_schema.columns WHERE table_schema = 'iox' AND table_name = " + quoteSQLString(table) + " ORDER BY column_name"
		default:
			return nil, fmt.Errorf("unknown metadata %q", req.What)
		}
		_, rows, err := s.sql(ctx, q)
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			if len(r) > 0 {
				out = append(out, sourceutil.Text(r[0]))
			}
		}
		return filter(out, req.Search), nil
	}
	m := req.Params["measurement"]
	from := ""
	if m != "" {
		from = " FROM " + quoteIdent(m)
	}
	var q string
	col := 0
	switch req.What {
	case "databases":
		q = "SHOW DATABASES"
	case "measurements":
		q = "SHOW MEASUREMENTS LIMIT 1000"
	case "fields":
		q = "SHOW FIELD KEYS" + from
	case "tagKeys":
		q = "SHOW TAG KEYS" + from
	case "tagValues":
		if req.Label == "" {
			return nil, errors.New("choose a tag key")
		}
		q = "SHOW TAG VALUES" + from + " WITH KEY = " + quoteIdent(req.Label)
		col = 1
	default:
		return nil, fmt.Errorf("unknown metadata %q", req.What)
	}
	res, err := s.influxql(ctx, q)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, r := range res {
		for _, se := range r.Series {
			for _, row := range se.Values {
				v := sourceutil.Text(cell(row, col))
				if !seen[v] {
					seen[v] = true
					out = append(out, v)
				}
			}
		}
	}
	return filter(out, req.Search), nil
}

func quoteSQLString(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

func filter(vals []string, search string) []string {
	if search != "" {
		n := strings.ToLower(search)
		kept := vals[:0]
		for _, v := range vals {
			if strings.Contains(strings.ToLower(v), n) {
				kept = append(kept, v)
			}
		}
		vals = kept
	}
	sort.Strings(vals)
	return vals
}

// Health runs a trivial authenticated query.
func (s *Source) Health(ctx context.Context) error {
	if s.version == "3" {
		_, _, err := s.sql(ctx, "SELECT 1")
		return s.c.Scrub(err)
	}
	q := "SHOW DATABASES"
	if s.db != "" {
		q = "SHOW MEASUREMENTS LIMIT 1"
	}
	_, err := s.influxql(ctx, q)
	return s.c.Scrub(err)
}
