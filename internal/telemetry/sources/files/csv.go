package files

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"wemanageit/internal/telemetry/model"
	"wemanageit/internal/telemetry/sources"
	"wemanageit/internal/telemetry/sources/internal/sourceutil"
)

// MaxRows is the most CSV rows a query returns.
const MaxRows = 50000

func init() {
	sources.Register(sources.Kind{
		ID:            "csv",
		Name:          "CSV File",
		Description:   "Show a CSV file from an address or a File Sharing share as a table, or as a time series when a column holds times.",
		Caps:          sources.Capabilities{Metrics: true, Tables: true, Annotations: true, Alerting: true},
		QueryLanguage: "csv",
		SecretFields:  sourceutil.AuthSecrets(),
		SettingFields: append(append(locationFields("CSV file"),
			sources.SettingField{Name: "delimiter", Label: "Delimiter", Type: "string", Help: "One character; a comma by default. Write \\t for a tab."},
			sources.SettingField{Name: "timeout", Label: "Timeout (seconds)", Type: "number", Help: "At most 30."},
		), sourceutil.AuthSettings()...),
		URLRequired: false,
		New: func(cfg sources.Config, deps sources.Deps) (sources.Source, error) {
			f, err := newFile(cfg, deps)
			if err != nil {
				return nil, err
			}
			return &CSV{f: f}, nil
		},
	})
}

// CSV is a CSV file data source.
type CSV struct{ f *file }

// SchemaField sets a column's type ("number", "string", "time" or
// "boolean").
type SchemaField struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

// CSVTarget is a CSV panel target.
type CSVTarget struct {
	Delimiter        string        `json:"delimiter"`
	Header           *bool         `json:"header"`
	SkipRows         int           `json:"skipRows"`
	DecimalSeparator string        `json:"decimalSeparator"`
	Schema           []SchemaField `json:"schema"`
	IgnoreUnknown    bool          `json:"ignoreUnknown"`
	UseTimeFilter    bool          `json:"useTimeFilter"`
	Format           string        `json:"format"`
}

// Query reads the file and answers every visible target.
func (s *CSV) Query(ctx context.Context, req sources.Request) ([]model.Frame, error) {
	var frames []model.Frame
	for _, q := range sourceutil.Visible(req.Queries) {
		var t CSVTarget
		if err := sourceutil.Decode(q, &t); err != nil {
			return nil, err
		}
		b, err := s.f.read(ctx)
		if err != nil {
			return nil, sources.Error(fmt.Errorf("query %s: %w", sourceutil.RefID(q), err))
		}
		if t.Delimiter == "" {
			t.Delimiter = s.f.cfg.Setting("delimiter")
		}
		f, err := ParseCSV(sourceutil.RefID(q), b, t)
		if err != nil {
			return nil, fmt.Errorf("query %s: %w", sourceutil.RefID(q), err)
		}
		if t.UseTimeFilter {
			f = timeFilter(f, req.From, req.To)
		}
		if t.Format == "time_series" {
			frames = append(frames, sourceutil.TableToSeries(f)...)
			continue
		}
		frames = append(frames, f)
	}
	return frames, nil
}

func delimiter(s string) (rune, error) {
	switch s {
	case "":
		return ',', nil
	case `\t`, "tab":
		return '\t', nil
	}
	r, n := utf8.DecodeRuneInString(s)
	if n != len(s) || r == '"' || r == '\r' || r == '\n' || r == utf8.RuneError {
		return 0, fmt.Errorf("%q is not a delimiter: use one character", s)
	}
	return r, nil
}

// ParseCSV reads a CSV file into a table frame. Without a schema, a
// column whose filled cells are all numbers is a number column, all true
// or false a boolean column, all times a time column; anything else is
// text.
func ParseCSV(refID string, b []byte, t CSVTarget) (model.Frame, error) {
	d, err := delimiter(t.Delimiter)
	if err != nil {
		return model.Frame{}, err
	}
	b = bytes.TrimPrefix(b, []byte("\xef\xbb\xbf"))
	r := csv.NewReader(bytes.NewReader(b))
	r.Comma = d
	r.FieldsPerRecord = -1
	r.LazyQuotes = true
	r.ReuseRecord = false
	var records [][]string
	truncated := false
	for skipped := 0; ; {
		rec, err := r.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return model.Frame{}, fmt.Errorf("the file is not valid CSV: %v", err)
		}
		if skipped < t.SkipRows {
			skipped++
			continue
		}
		if len(records) > MaxRows {
			truncated = true
			break
		}
		records = append(records, rec)
	}
	header := t.Header == nil || *t.Header
	var names []string
	if header && len(records) > 0 {
		names, records = records[0], records[1:]
	}
	n := len(names)
	for _, rec := range records {
		if len(rec) > n {
			n = len(rec)
		}
	}
	seen := map[string]int{}
	cols := make([]string, n)
	for i := range cols {
		name := ""
		if i < len(names) {
			name = strings.TrimSpace(names[i])
		}
		if name == "" {
			name = fmt.Sprintf("Field %d", i+1)
		}
		if c := seen[name]; c > 0 {
			name = fmt.Sprintf("%s %d", name, c+1)
		}
		seen[name]++
		cols[i] = name
	}
	schema := map[string]string{}
	for _, s := range t.Schema {
		schema[s.Name] = s.Type
	}
	keep := make([]bool, n)
	types := make([]model.FieldType, n)
	num := func(s string) (float64, bool) {
		s = strings.TrimSpace(s)
		if t.DecimalSeparator != "" && t.DecimalSeparator != "." {
			s = strings.ReplaceAll(strings.ReplaceAll(s, ".", ""), t.DecimalSeparator, ".")
		}
		f, err := strconv.ParseFloat(s, 64)
		return f, err == nil
	}
	for i := range cols {
		keep[i] = !t.IgnoreUnknown || schema[cols[i]] != ""
		switch schema[cols[i]] {
		case "number":
			types[i] = model.FieldNumber
			continue
		case "string":
			types[i] = model.FieldString
			continue
		case "time":
			types[i] = model.FieldTime
			continue
		case "boolean":
			types[i] = model.FieldBoolean
			continue
		}
		isNum, isBool, isTime, filled := true, true, true, false
		for _, rec := range records {
			if i >= len(rec) || strings.TrimSpace(rec[i]) == "" {
				continue
			}
			v := strings.TrimSpace(rec[i])
			filled = true
			_, ok := num(v)
			isNum = isNum && ok
			isBool = isBool && (strings.EqualFold(v, "true") || strings.EqualFold(v, "false"))
			isTime = isTime && !ok && sourceutil.ParseTime(v) != nil
			if !isNum && !isBool && !isTime {
				break
			}
		}
		switch {
		case !filled:
			types[i] = model.FieldString
		case isNum:
			types[i] = model.FieldNumber
		case isBool:
			types[i] = model.FieldBoolean
		case isTime:
			types[i] = model.FieldTime
		default:
			types[i] = model.FieldString
		}
	}
	var outNames []string
	var outTypes []model.FieldType
	for i := range cols {
		if keep[i] {
			outNames = append(outNames, cols[i])
			outTypes = append(outTypes, types[i])
		}
	}
	rows := make([][]any, 0, len(records))
	for _, rec := range records {
		row := make([]any, 0, len(outNames))
		for i := range cols {
			if !keep[i] {
				continue
			}
			if i >= len(rec) || strings.TrimSpace(rec[i]) == "" {
				row = append(row, nil)
				continue
			}
			v := strings.TrimSpace(rec[i])
			switch types[i] {
			case model.FieldNumber:
				if f, ok := num(v); ok {
					row = append(row, model.Num(f))
				} else {
					row = append(row, nil)
				}
			case model.FieldBoolean:
				row = append(row, strings.EqualFold(v, "true"))
			case model.FieldTime:
				row = append(row, sourceutil.ParseTime(v))
			default:
				row = append(row, rec[i])
			}
		}
		rows = append(rows, row)
	}
	f := model.TableFrame(refID, outNames, outTypes, rows)
	if truncated {
		f.Meta.Notices = append(f.Meta.Notices, model.Notice{Severity: "warning", Text: fmt.Sprintf("Only the first %d rows are shown.", MaxRows)})
	}
	return f, nil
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
	var keep []int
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

// Metadata lists the file's columns (What "columns").
func (s *CSV) Metadata(ctx context.Context, req sources.MetaRequest) ([]string, error) {
	if req.What != "columns" {
		return nil, fmt.Errorf("a CSV file has no %q metadata; ask for columns", req.What)
	}
	b, err := s.f.read(ctx)
	if err != nil {
		return nil, sources.Error(err)
	}
	f, err := ParseCSV("A", b, CSVTarget{Delimiter: s.f.cfg.Setting("delimiter")})
	if err != nil {
		return nil, err
	}
	out := make([]string, len(f.Fields))
	for i, fd := range f.Fields {
		out[i] = fd.Name
	}
	return out, nil
}

// Health reads the file and checks it parses.
func (s *CSV) Health(ctx context.Context) error {
	s.f.mu.Lock()
	s.f.data = nil
	s.f.mu.Unlock()
	b, err := s.f.read(ctx)
	if err != nil {
		return sources.Error(err)
	}
	_, err = ParseCSV("A", b, CSVTarget{Delimiter: s.f.cfg.Setting("delimiter")})
	return err
}
