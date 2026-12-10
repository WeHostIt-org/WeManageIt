// Package clickhouse is the ClickHouse data source: SQL over ClickHouse's
// HTTP interface (port 8123, or 8443 with TLS), with Grafana's time macros
// and those of ClickHouse's own Grafana plugin. Every query is sent with
// readonly=2 (only reading statements run), a 30 second
// max_execution_time and a result row limit, one statement at a time.
// Requests go through the outbound guard like every other HTTP source.
package clickhouse

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"wemanageit/internal/telemetry/model"
	"wemanageit/internal/telemetry/sources"
	"wemanageit/internal/telemetry/sources/internal/sourceutil"
	"wemanageit/internal/telemetry/sources/sqlsource"
)

func init() {
	sources.Register(sources.Kind{
		ID:            "clickhouse",
		Name:          "ClickHouse",
		Description:   "Chart and tabulate data from ClickHouse with SQL over its HTTP interface. Queries run read-only (readonly=2), one statement at a time, with a 30 second limit.",
		Caps:          sources.Capabilities{Metrics: true, Logs: true, Tables: true, Annotations: true, Alerting: true},
		QueryLanguage: "sql",
		SecretFields:  []string{"password"},
		SettingFields: []sources.SettingField{
			{Name: "user", Label: "User", Type: "string", Help: "Default default. Use a user that can only read."},
			{Name: "database", Label: "Default database", Type: "string"},
			{Name: "serverReadOnly", Label: "User is read-only on the server", Type: "boolean", Help: "Turn on when the user's profile has readonly=1: no settings are sent with queries then, and the server enforces the limits."},
			{Name: "timeout", Label: "Timeout (seconds)", Type: "number", Help: "At most 30."},
		},
		URLRequired: true,
		New: func(cfg sources.Config, deps sources.Deps) (sources.Source, error) {
			return New(cfg, deps)
		},
	})
}

// Source is a ClickHouse data source.
type Source struct {
	cfg sources.Config
	c   *sourceutil.Client
}

// New builds a source.
func New(cfg sources.Config, deps sources.Deps) (*Source, error) {
	c := sourceutil.NewClient(cfg, deps)
	c.Timeout = sourceutil.Timeout(cfg)
	user := strings.TrimSpace(cfg.Setting("user"))
	if user == "" {
		user = "default"
	}
	pw := cfg.Secrets["password"]
	c.Auth = func(req *http.Request) {
		req.Header.Set("X-ClickHouse-User", user)
		if pw != "" {
			req.Header.Set("X-ClickHouse-Key", pw)
		}
	}
	return &Source{cfg: cfg, c: c}, nil
}

type response struct {
	Meta []struct {
		Name string `json:"name"`
		Type string `json:"type"`
	} `json:"meta"`
	Data [][]any `json:"data"`
}

// params are the URL parameters of a query.
func (s *Source) params(qp url.Values) url.Values {
	p := url.Values{}
	p.Set("default_format", "JSONCompact")
	if db := strings.TrimSpace(s.cfg.Setting("database")); db != "" {
		p.Set("database", db)
	}
	if !s.cfg.Bool("serverReadOnly") {
		p.Set("readonly", "2")
		p.Set("max_execution_time", strconv.Itoa(int(sqlsource.QueryTimeout.Seconds())))
		p.Set("max_result_rows", strconv.Itoa(sqlsource.MaxRows+1))
		p.Set("result_overflow_mode", "break")
		p.Set("date_time_output_format", "iso")
		p.Set("output_format_json_quote_64bit_integers", "0")
	}
	for k, v := range qp {
		p[k] = v
	}
	return p
}

// exec runs one statement and reads its rows.
func (s *Source) exec(ctx context.Context, query string, qp url.Values) (*sqlsource.Result, error) {
	req, err := s.c.NewRequest(ctx, http.MethodPost, "/", s.params(qp), strings.NewReader(query))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "text/plain; charset=utf-8")
	b, err := s.c.Do(ctx, req)
	if err != nil {
		var he *sourceutil.HTTPError
		if errors.As(err, &he) {
			he.Message = s.c.Redact(clickhouseError(b))
			return nil, he
		}
		return nil, err
	}
	var r response
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, errors.New("ClickHouse did not answer in JSON; remove any FORMAT clause from the query")
	}
	res := &sqlsource.Result{Columns: make([]sqlsource.Column, len(r.Meta))}
	for i, m := range r.Meta {
		res.Columns[i] = sqlsource.Column{Name: m.Name, Type: FieldType(m.Type)}
	}
	rows := r.Data
	if len(rows) > sqlsource.MaxRows {
		rows, res.Truncated = rows[:sqlsource.MaxRows], true
	}
	res.Rows = rows
	return res, nil
}

// clickhouseError keeps the first line of ClickHouse's plain text error.
func clickhouseError(b []byte) string {
	s := strings.TrimSpace(string(b))
	if i := strings.Index(s, "\n"); i > 0 {
		s = s[:i]
	}
	if i := strings.Index(s, ". ("); i > 0 && strings.HasPrefix(s, "Code:") {
		s = s[:i+1]
	}
	if len(s) > 300 {
		s = s[:300] + "…"
	}
	return s
}

// FieldType maps a ClickHouse type to a frame field type.
func FieldType(t string) model.FieldType {
	t = strings.TrimSpace(t)
	for unwrapped := true; unwrapped; {
		unwrapped = false
		for _, wrap := range []string{"Nullable(", "LowCardinality("} {
			if strings.HasPrefix(t, wrap) && strings.HasSuffix(t, ")") {
				t, unwrapped = t[len(wrap):len(t)-1], true
			}
		}
	}
	switch {
	case strings.HasPrefix(t, "DateTime"), t == "Date", t == "Date32":
		return model.FieldTime
	case strings.HasPrefix(t, "Int"), strings.HasPrefix(t, "UInt"), strings.HasPrefix(t, "Float"), strings.HasPrefix(t, "Decimal"):
		return model.FieldNumber
	case t == "Bool":
		return model.FieldBoolean
	case t == "String", strings.HasPrefix(t, "FixedString"), t == "UUID", strings.HasPrefix(t, "Enum"), t == "IPv4", t == "IPv6":
		return model.FieldString
	}
	return model.FieldOther
}

// normalize turns the ClickHouse plugin's target (format as a number,
// queryType) into the shared SQL target.
func normalize(q sources.Query) (sources.Query, error) {
	var m map[string]any
	if err := sourceutil.Decode(q, &m); err != nil {
		return q, err
	}
	if m == nil {
		return q, nil
	}
	format := ""
	switch f := m["format"].(type) {
	case float64:
		switch f {
		case 0:
			format = sqlsource.FormatTimeSeries
		case 4:
			format = "auto"
		default: // 1 table, 2 logs, 3 traces
			format = sqlsource.FormatTable
		}
	case string:
		format = f
	}
	if format == "" || format == "auto" {
		qt, _ := m["queryType"].(string)
		switch {
		case qt == "timeseries" || qt == "time_series":
			format = sqlsource.FormatTimeSeries
		case qt != "" && qt != "sql":
			format = sqlsource.FormatTable
		case format == "auto":
			// Auto: a time series when the query names a time column.
			format = sqlsource.FormatTable
			if sql, _ := m["rawSql"].(string); strings.Contains(strings.ToLower(sql), " as time") {
				format = sqlsource.FormatTimeSeries
			}
		default:
			format = sqlsource.FormatTimeSeries
		}
	}
	if format == "logs" || format == "traces" {
		format = sqlsource.FormatTable
	}
	m["format"] = format
	if _, ok := m["rawSql"]; !ok {
		if s, ok := m["query"].(string); ok {
			m["rawSql"] = s
		}
	}
	b, err := json.Marshal(m)
	if err != nil {
		return q, err
	}
	q.Raw = b
	return q, nil
}

// Query runs the targets of req.
func (s *Source) Query(ctx context.Context, req sources.Request) ([]model.Frame, error) {
	for i, q := range req.Queries {
		nq, err := normalize(q)
		if err != nil {
			return nil, s.c.Scrub(err)
		}
		req.Queries[i] = nq
	}
	frames, err := sqlsource.Run(ctx, sqlsource.ClickHouse, req, func(ctx context.Context, query string) (*sqlsource.Result, error) {
		return s.exec(ctx, query, nil)
	})
	if err != nil {
		return nil, s.c.Scrub(err)
	}
	return frames, nil
}

// Metadata lists databases, the tables of the default database, or the
// columns of Params["table"].
func (s *Source) Metadata(ctx context.Context, req sources.MetaRequest) ([]string, error) {
	var query string
	qp := url.Values{}
	switch req.What {
	case "databases":
		query = "SELECT name FROM system.databases ORDER BY name"
	case "tables":
		query = "SELECT name FROM system.tables WHERE database = currentDatabase() ORDER BY name"
	case "columns":
		table := strings.Trim(strings.TrimSpace(req.Params["table"]), "`\"")
		if table == "" {
			return nil, errors.New("the table parameter is required")
		}
		db, name, ok := strings.Cut(table, ".")
		if ok {
			query = "SELECT name FROM system.columns WHERE database = {db:String} AND table = {t:String} ORDER BY position"
			qp.Set("param_db", db)
			qp.Set("param_t", name)
		} else {
			query = "SELECT name FROM system.columns WHERE database = currentDatabase() AND table = {t:String} ORDER BY position"
			qp.Set("param_t", table)
		}
	default:
		return nil, fmt.Errorf("ClickHouse has no %q metadata; ask for databases, tables or columns", req.What)
	}
	res, err := s.exec(ctx, query, qp)
	if err != nil {
		return nil, s.c.Scrub(err)
	}
	names := make([]string, 0, len(res.Rows))
	for _, r := range res.Rows {
		if len(r) > 0 {
			names = append(names, sqlsource.Text(r[0]))
		}
	}
	return sqlsource.Filter(names, req.Search), nil
}

// Health runs SELECT 1.
func (s *Source) Health(ctx context.Context) error {
	_, err := s.exec(ctx, "SELECT 1", nil)
	return s.c.Scrub(err)
}
