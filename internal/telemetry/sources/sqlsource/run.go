package sqlsource

import (
	"context"
	"fmt"
	"strings"
	"time"

	"wemanageit/internal/telemetry/model"
	"wemanageit/internal/telemetry/sources"
	"wemanageit/internal/telemetry/sources/internal/sourceutil"
)

// QueryTimeout bounds every SQL query.
const QueryTimeout = 30 * time.Second

// Target is a SQL panel target.
type Target struct {
	RawSQL string `json:"rawSql"`
	Format string `json:"format"`
}

// Exec runs one checked statement and returns its rows (at most MaxRows).
type Exec func(ctx context.Context, sql string) (*Result, error)

// Prepare expands the macros of a target's SQL and checks it is a single
// statement. It returns the statement to run and the fill option.
func Prepare(raw string, d Dialect, req sources.Request, q sources.Query) (string, Fill, error) {
	exp, err := Expand(raw, MacroContext{Dialect: d, From: req.From, To: req.To, Interval: req.Step(q)})
	if err != nil {
		return "", Fill{}, err
	}
	stmt, err := SingleStatement(exp.SQL, d)
	if err != nil {
		return "", Fill{}, err
	}
	return stmt, exp.Fill, nil
}

// Run answers every visible query of req with exec. Errors are returned
// as is; the caller scrubs them.
func Run(ctx context.Context, d Dialect, req sources.Request, exec Exec) ([]model.Frame, error) {
	var frames []model.Frame
	for _, q := range sourceutil.Visible(req.Queries) {
		fs, err := runOne(ctx, d, req, q, exec)
		if err != nil {
			return nil, fmt.Errorf("query %s: %w", sourceutil.RefID(q), err)
		}
		frames = append(frames, fs...)
	}
	return frames, nil
}

func runOne(ctx context.Context, d Dialect, req sources.Request, q sources.Query, exec Exec) ([]model.Frame, error) {
	var t Target
	if err := sourceutil.Decode(q, &t); err != nil {
		return nil, err
	}
	refID := sourceutil.RefID(q)
	if strings.TrimSpace(t.RawSQL) == "" {
		return nil, nil
	}
	format := t.Format
	if format == "" {
		format = FormatTimeSeries
	}
	if format != FormatTimeSeries && format != FormatTable {
		return nil, fmt.Errorf("format must be time_series or table, not %q", format)
	}
	stmt, fill, err := Prepare(t.RawSQL, d, req, q)
	if err != nil {
		return nil, err
	}
	qctx, cancel := context.WithTimeout(ctx, QueryTimeout)
	defer cancel()
	res, err := exec(qctx, stmt)
	if err != nil {
		return nil, err
	}
	var frames []model.Frame
	if format == FormatTable {
		frames = []model.Frame{TableFrame(refID, res)}
	} else {
		frames, err = TimeSeriesFrames(refID, res, fill, req.From, req.To)
		if err != nil {
			return nil, err
		}
		if len(frames) == 0 {
			frames = []model.Frame{{RefID: refID, Meta: model.FrameMeta{Type: "timeseries-multi"}, Fields: []model.Field{}}}
		}
	}
	for i := range frames {
		frames[i].Meta.ExecutedQuery = stmt
	}
	frames[0].Meta.Stats = append(frames[0].Meta.Stats, model.Stat{DisplayName: "Rows", Value: float64(len(res.Rows))})
	if res.Truncated {
		frames[0].Meta.Notices = append(frames[0].Meta.Notices, TruncatedNotice())
	}
	return frames, nil
}

// Settings documents the connection settings of a SQL kind; tls is its
// TLS setting.
func Settings(defaultPort string, tls sources.SettingField) []sources.SettingField {
	return []sources.SettingField{
		{Name: "host", Label: "Host", Type: "string", Help: "Name or address of the database server."},
		{Name: "port", Label: "Port", Type: "number", Help: "Default " + defaultPort + "."},
		{Name: "database", Label: "Database", Type: "string"},
		{Name: "user", Label: "User", Type: "string", Help: "Use an account that can only read. The data source warns when the account can change data."},
		tls,
	}
}

// Filter keeps the names containing search (case-insensitive), at most
// 1000.
func Filter(names []string, search string) []string {
	search = strings.ToLower(strings.TrimSpace(search))
	out := make([]string, 0, len(names))
	for _, n := range names {
		if search == "" || strings.Contains(strings.ToLower(n), search) {
			out = append(out, n)
			if len(out) == 1000 {
				break
			}
		}
	}
	return out
}

// Port reads the port setting (a number or a string), or fallback.
func Port(cfg sources.Config, fallback int) int {
	switch v := cfg.Settings["port"].(type) {
	case float64:
		if v > 0 && v < 65536 {
			return int(v)
		}
	case int:
		if v > 0 && v < 65536 {
			return v
		}
	case string:
		var p int
		if _, err := fmt.Sscanf(strings.TrimSpace(v), "%d", &p); err == nil && p > 0 && p < 65536 {
			return p
		}
	}
	return fallback
}
