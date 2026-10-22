package sqlsource

import (
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"sort"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/telemetry/model"
)

// MaxRows is the most rows a query reads.
const MaxRows = 50000

// Column is a result column with the frame type its values take.
type Column struct {
	Name string
	Type model.FieldType
}

// Result is what a dialect returns for one query: columns and rows of raw
// driver values (converted by Frames).
type Result struct {
	Columns []Column
	Rows    [][]any
	// Truncated is set when more than MaxRows rows were available.
	Truncated bool
}

// TruncatedNotice is the warning added when rows were cut.
func TruncatedNotice() model.Notice {
	return model.Notice{Severity: "warning", Text: fmt.Sprintf("The result was cut to the first %d rows. Narrow the query or the time range to see everything.", MaxRows)}
}

// Convert turns a raw driver value into a cell of the given type: int64
// milliseconds for time, float64 or nil for numbers, bool, string, or a
// JSON-friendly value for other.
func Convert(t model.FieldType, v any) any {
	v = unwrap(v)
	if v == nil {
		return nil
	}
	switch t {
	case model.FieldTime:
		ms, ok := TimeMillis(v)
		if !ok {
			return nil
		}
		return ms
	case model.FieldNumber:
		f, ok := Float(v)
		if !ok {
			return nil
		}
		return model.Num(f)
	case model.FieldBoolean:
		switch b := v.(type) {
		case bool:
			return b
		case int64:
			return b != 0
		case string:
			p, err := strconv.ParseBool(b)
			if err != nil {
				return nil
			}
			return p
		}
		return nil
	case model.FieldString:
		return Text(v)
	}
	switch x := v.(type) {
	case []byte:
		var j any
		if json.Unmarshal(x, &j) == nil {
			return j
		}
		return string(x)
	case time.Time:
		return x.UTC().Format(time.RFC3339Nano)
	case [16]byte:
		return uuidString(x)
	case fmt.Stringer:
		return x.String()
	}
	if _, err := json.Marshal(v); err != nil {
		return fmt.Sprint(v)
	}
	return v
}

// unwrap resolves driver.Valuer types (such as pgtype.Numeric) to their
// plain value.
func unwrap(v any) any {
	for i := 0; i < 3; i++ {
		switch v.(type) {
		case nil, time.Time, []byte, string:
			return v
		}
		val, ok := v.(driver.Valuer)
		if !ok {
			return v
		}
		x, err := val.Value()
		if err != nil {
			return nil
		}
		v = x
	}
	return v
}

// Float reads a numeric value.
func Float(v any) (float64, bool) {
	switch n := unwrap(v).(type) {
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case int8:
		return float64(n), true
	case int16:
		return float64(n), true
	case int32:
		return float64(n), true
	case int64:
		return float64(n), true
	case uint:
		return float64(n), true
	case uint8:
		return float64(n), true
	case uint16:
		return float64(n), true
	case uint32:
		return float64(n), true
	case uint64:
		return float64(n), true
	case bool:
		if n {
			return 1, true
		}
		return 0, true
	case *big.Int:
		f, _ := new(big.Float).SetInt(n).Float64()
		return f, true
	case *big.Float:
		f, _ := n.Float64()
		return f, true
	case []byte:
		return parseFloat(string(n))
	case string:
		return parseFloat(n)
	case time.Time:
		return float64(n.UnixMilli()), true
	}
	return 0, false
}

func parseFloat(s string) (float64, bool) {
	s = strings.TrimSpace(s)
	switch strings.ToLower(s) {
	case "nan":
		return math.NaN(), true
	case "infinity", "+infinity", "inf":
		return math.Inf(1), true
	case "-infinity", "-inf":
		return math.Inf(-1), true
	}
	f, err := strconv.ParseFloat(s, 64)
	return f, err == nil
}

// TimeMillis reads a time as milliseconds since the epoch: a time value,
// a time string, or a number of epoch seconds, milliseconds or
// nanoseconds (told apart by magnitude).
func TimeMillis(v any) (int64, bool) {
	v = unwrap(v)
	switch x := v.(type) {
	case time.Time:
		return x.UnixMilli(), true
	case []byte:
		return TimeMillis(string(x))
	case string:
		for _, layout := range []string{time.RFC3339Nano, "2006-01-02 15:04:05.999999999Z07:00", "2006-01-02 15:04:05.999999999Z07", "2006-01-02 15:04:05.999999999", "2006-01-02"} {
			if t, err := time.Parse(layout, x); err == nil {
				return t.UnixMilli(), true
			}
		}
	}
	f, ok := Float(v)
	if !ok || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, false
	}
	return EpochMillis(f), true
}

// EpochMillis converts epoch seconds, milliseconds or nanoseconds to
// milliseconds.
func EpochMillis(f float64) int64 {
	a := math.Abs(f)
	switch {
	case a >= 1e17: // nanoseconds
		return int64(f / 1e6)
	case a >= 1e14: // microseconds
		return int64(f / 1e3)
	case a >= 1e11: // milliseconds
		return int64(f)
	}
	return int64(math.Round(f * 1000))
}

// Text renders a value as a string cell.
func Text(v any) string {
	v = unwrap(v)
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case []byte:
		return string(x)
	case time.Time:
		return x.UTC().Format(time.RFC3339Nano)
	case [16]byte:
		return uuidString(x)
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case fmt.Stringer:
		return x.String()
	}
	return fmt.Sprint(v)
}

func uuidString(b [16]byte) string {
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// Format is a target's result format.
const (
	FormatTimeSeries = "time_series"
	FormatTable      = "table"
)

// TableFrame converts a result to a table frame.
func TableFrame(refID string, res *Result) model.Frame {
	names := make([]string, len(res.Columns))
	types := make([]model.FieldType, len(res.Columns))
	for i, c := range res.Columns {
		names[i], types[i] = c.Name, c.Type
	}
	rows := make([][]any, len(res.Rows))
	for r, row := range res.Rows {
		out := make([]any, len(res.Columns))
		for i := range res.Columns {
			if i < len(row) {
				out[i] = Convert(types[i], row[i])
			}
		}
		rows[r] = out
	}
	return model.TableFrame(refID, names, types, rows)
}

// ErrNoTimeColumn is returned by a time series query without a time column.
var ErrNoTimeColumn = errors.New(`a time series query needs a column named "time" (use $__timeGroupAlias, or switch the format to Table)`)

type point struct {
	t int64
	v any
}

// TimeSeriesFrames converts a result to one timeseries-multi frame per
// (metric, value column): a column named "time" (a time or epoch seconds
// or milliseconds), numeric value columns and an optional string column
// named "metric". fill fills missing buckets over [from, to].
func TimeSeriesFrames(refID string, res *Result, fill Fill, from, to time.Time) ([]model.Frame, error) {
	timeIdx, metricIdx := -1, -1
	for i, c := range res.Columns {
		switch strings.ToLower(c.Name) {
		case "time":
			if timeIdx < 0 {
				timeIdx = i
			}
		case "metric":
			if metricIdx < 0 {
				metricIdx = i
			}
		}
	}
	if timeIdx < 0 {
		return nil, ErrNoTimeColumn
	}
	var values []int
	for i, c := range res.Columns {
		if i != timeIdx && i != metricIdx && c.Type == model.FieldNumber {
			values = append(values, i)
		}
	}
	if len(values) == 0 {
		return nil, errors.New("a time series query needs at least one numeric value column besides time")
	}
	type key struct {
		metric string
		col    int
	}
	series := map[key][]point{}
	var order []key
	for _, row := range res.Rows {
		ms, ok := TimeMillis(row[timeIdx])
		if !ok {
			continue
		}
		metric := ""
		if metricIdx >= 0 {
			metric = Text(row[metricIdx])
		}
		for _, vi := range values {
			k := key{metric, vi}
			if _, seen := series[k]; !seen {
				order = append(order, k)
			}
			series[k] = append(series[k], point{ms, Convert(model.FieldNumber, row[vi])})
		}
	}
	sort.SliceStable(order, func(i, j int) bool {
		if order[i].metric != order[j].metric {
			return order[i].metric < order[j].metric
		}
		return order[i].col < order[j].col
	})
	frames := make([]model.Frame, 0, len(order))
	for _, k := range order {
		pts := series[k]
		sort.SliceStable(pts, func(i, j int) bool { return pts[i].t < pts[j].t })
		if fill.Mode != FillNone && fill.Interval > 0 {
			pts = fillPoints(pts, fill, from, to)
		}
		ts := make([]any, len(pts))
		vs := make([]any, len(pts))
		for i, p := range pts {
			ts[i], vs[i] = p.t, p.v
		}
		col := res.Columns[k.col].Name
		name := col
		vf := model.Field{Name: col, Type: model.FieldNumber, Values: vs}
		if metricIdx >= 0 {
			name = k.metric
			if len(values) > 1 {
				name = k.metric + " " + col
			}
			vf.Labels = map[string]string{"metric": k.metric}
			vf.Config = map[string]any{"displayNameFromDS": name}
		}
		frames = append(frames, model.Frame{Name: name, RefID: refID, Meta: model.FrameMeta{Type: "timeseries-multi"},
			Fields: []model.Field{{Name: "time", Type: model.FieldTime, Values: ts}, vf}})
	}
	return frames, nil
}

// fillPoints adds the missing buckets of the [from, to] grid.
func fillPoints(pts []point, fill Fill, from, to time.Time) []point {
	step := fill.Interval.Milliseconds()
	if step <= 0 {
		return pts
	}
	start := from.UnixMilli() / step * step
	if from.UnixMilli() < 0 && from.UnixMilli()%step != 0 {
		start -= step
	}
	end := to.UnixMilli()
	if n := (end - start) / step; n > 2*MaxRows {
		return pts
	}
	have := make(map[int64]bool, len(pts))
	for _, p := range pts {
		have[p.t] = true
	}
	out := make([]point, 0, len(pts)+int((end-start)/step)+1)
	var prev any
	j := 0
	for t := start; t <= end; t += step {
		for j < len(pts) && pts[j].t <= t {
			out = append(out, pts[j])
			prev = pts[j].v
			j++
		}
		if have[t] {
			continue
		}
		var v any
		switch fill.Mode {
		case FillPrevious:
			v = prev
		case FillValue:
			v = fill.Value
		}
		out = append(out, point{t, v})
	}
	return append(out, pts[j:]...)
}
