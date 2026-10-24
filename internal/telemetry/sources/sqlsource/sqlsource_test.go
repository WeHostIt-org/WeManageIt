package sqlsource

import (
	"errors"
	"testing"
	"time"

	"wemanageit/internal/telemetry/model"
)

var (
	tFrom = time.Date(2026, 10, 1, 11, 0, 0, 0, time.UTC)
	tTo   = time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
)

func expand(t *testing.T, d Dialect, sql string) Expansion {
	t.Helper()
	e, err := Expand(sql, MacroContext{Dialect: d, From: tFrom, To: tTo, Interval: 5 * time.Minute})
	if err != nil {
		t.Fatalf("expand %q: %v", sql, err)
	}
	return e
}

func TestMacrosPostgres(t *testing.T) {
	cases := map[string]string{
		"WHERE $__timeFilter(ts)":                  "WHERE ts BETWEEN '2026-10-01T11:00:00Z' AND '2026-10-01T12:00:00Z'",
		"$__timeFrom() $__timeTo":                  "'2026-10-01T11:00:00Z' '2026-10-01T12:00:00Z'",
		"$__timeGroup(ts, '5m')":                   "floor(extract(epoch from ts)/300)*300",
		"$__timeGroupAlias(ts, $__interval)":       `floor(extract(epoch from ts)/300)*300 AS "time"`,
		"$__timeGroup(date_trunc('hour', ts), 1h)": "floor(extract(epoch from date_trunc('hour', ts))/3600)*3600",
		"$__interval $__interval_ms":               "5m 300000",
		"$__unixEpochFilter(t)":                    "t >= 1790852400 AND t <= 1790856000",
		"$__unixEpochFrom() $__unixEpochTo()":      "1790852400 1790856000",
		"$__unixEpochGroupAlias(t, 30s)":           `floor(t/30)*30 AS "time"`,
		"$__unixEpochGroup(t, 30)":                 "floor(t/30)*30",
	}
	for in, want := range cases {
		if got := expand(t, Postgres, in).SQL; got != want {
			t.Errorf("%s\n got %s\nwant %s", in, got, want)
		}
	}
}

func TestMacrosMySQL(t *testing.T) {
	cases := map[string]string{
		"WHERE $__timeFilter(ts)":                           "WHERE ts BETWEEN FROM_UNIXTIME(1790852400) AND FROM_UNIXTIME(1790856000)",
		"$__timeFrom()":                                     "FROM_UNIXTIME(1790852400)",
		"$__timeGroup(ts, '5m')":                            "UNIX_TIMESTAMP(ts) DIV 300 * 300",
		"$__timeGroupAlias(ts, 1m)":                         "UNIX_TIMESTAMP(ts) DIV 60 * 60 AS time",
		"$__unixEpochGroupAlias(t, 10s)":                    "t DIV 10 * 10 AS time",
		"$__unixEpochFilter(t)":                             "t >= 1790852400 AND t <= 1790856000",
		"$__timeGroup(CONVERT_TZ(a,'+00:00','+01:00'), 5m)": "UNIX_TIMESTAMP(CONVERT_TZ(a,'+00:00','+01:00')) DIV 300 * 300",
	}
	for in, want := range cases {
		if got := expand(t, MySQL, in).SQL; got != want {
			t.Errorf("%s\n got %s\nwant %s", in, got, want)
		}
	}
}

func TestMacroFillAndErrors(t *testing.T) {
	e := expand(t, Postgres, "$__timeGroup(ts, 1m, previous)")
	if e.Fill.Mode != FillPrevious || e.Fill.Interval != time.Minute {
		t.Fatalf("fill %+v", e.Fill)
	}
	if e := expand(t, Postgres, "$__timeGroup(ts, 1m, NULL)"); e.Fill.Mode != FillNull {
		t.Fatalf("fill %+v", e.Fill)
	}
	if e := expand(t, MySQL, "$__timeGroup(ts, 1m, 0)"); e.Fill.Mode != FillValue || e.Fill.Value != 0 {
		t.Fatalf("fill %+v", e.Fill)
	}
	for _, bad := range []string{"$__nope(x)", "$__timeFilter()", "$__timeGroup(ts)", "$__timeGroup(ts, xyz)", "$__timeFilter(ts", "$__timeGroup(ts, 1m, maybe)"} {
		if _, err := Expand(bad, MacroContext{From: tFrom, To: tTo}); err == nil {
			t.Errorf("%s: want an error", bad)
		}
	}
}

func TestSingleStatement(t *testing.T) {
	ok := []struct {
		d       Dialect
		in, out string
	}{
		{Postgres, "SELECT 1", "SELECT 1"},
		{Postgres, "SELECT 1; ", "SELECT 1"},
		{Postgres, "SELECT 1;; -- done\n/* c */", "SELECT 1"},
		{Postgres, "SELECT 'a;b', \"c;d\" FROM t", "SELECT 'a;b', \"c;d\" FROM t"},
		{Postgres, "SELECT 'it''s; ok'", "SELECT 'it''s; ok'"},
		{Postgres, "SELECT E'\\'; x'", "SELECT E'\\'; x'"},
		{Postgres, "SELECT $$a;b$$, $tag$ ; $tag$", "SELECT $$a;b$$, $tag$ ; $tag$"},
		{Postgres, "SELECT 1 -- trailing; comment", "SELECT 1"},
		{Postgres, "SELECT /* a /* nested; */ ; */ 1", "SELECT /* a /* nested; */ ; */ 1"},
		{Postgres, "SELECT $1::int", "SELECT $1::int"},
		{MySQL, "SELECT 'a\\';b' FROM `x;y`;", "SELECT 'a\\';b' FROM `x;y`"},
		{MySQL, "SELECT \"a;b\" # c;\n", "SELECT \"a;b\""},
		{MySQL, "SELECT 1 -- c;", "SELECT 1"},
	}
	for _, c := range ok {
		got, err := SingleStatement(c.in, c.d)
		if err != nil || got != c.out {
			t.Errorf("%s %q: got %q, %v; want %q", c.d, c.in, got, err, c.out)
		}
	}
	bad := []struct {
		d  Dialect
		in string
	}{
		{Postgres, "SELECT 1; DROP TABLE x"},
		{Postgres, "SELECT 1;\nDELETE FROM t;"},
		{Postgres, "SELECT 1; 'x'"},
		{Postgres, "SELECT $$a$$; SELECT 2"},
		{Postgres, "SELECT 'a\\'; DROP TABLE x; --'"}, // standard strings: no backslash escape
		{MySQL, "SELECT 1; DROP TABLE x"},
		{MySQL, "SELECT 1;/*! DROP TABLE x */"},
		{MySQL, "SELECT 1 --; DROP TABLE x"},
		{MySQL, "SELECT `a`; SELECT 2"},
	}
	for _, c := range bad {
		if _, err := SingleStatement(c.in, c.d); !errors.Is(err, ErrMultipleStatements) {
			t.Errorf("%s %q: want ErrMultipleStatements, got %v", c.d, c.in, err)
		}
	}
	for _, in := range []string{"", " ; ", "-- only a comment", "SELECT 'open"} {
		if _, err := SingleStatement(in, Postgres); err == nil {
			t.Errorf("%q: want an error", in)
		}
	}
}

func TestTimeSeriesFrames(t *testing.T) {
	base := tFrom.Unix()
	res := &Result{
		Columns: []Column{{"time", model.FieldNumber}, {"metric", model.FieldString}, {"v", model.FieldNumber}},
		Rows: [][]any{
			{base + 120, "b", int64(3)},
			{base, "a", 1.5},
			{base + 60, "a", "2"},
			{base, "b", nil},
		},
	}
	frames, err := TimeSeriesFrames("A", res, Fill{}, tFrom, tTo)
	if err != nil {
		t.Fatal(err)
	}
	if len(frames) != 2 || frames[0].Name != "a" || frames[1].Name != "b" {
		t.Fatalf("frames %+v", frames)
	}
	a := frames[0]
	if a.Fields[0].Values[0] != tFrom.UnixMilli() || a.Fields[1].Values[1] != 2.0 {
		t.Fatalf("a %+v", a.Fields)
	}
	if b := frames[1]; b.Fields[0].Values[0] != tFrom.UnixMilli() || b.Fields[1].Values[0] != nil {
		t.Fatalf("b not sorted: %+v", b.Fields)
	}

	// Fill with previous over the range on a 10 minute grid.
	res = &Result{
		Columns: []Column{{"time", model.FieldTime}, {"v", model.FieldNumber}},
		Rows:    [][]any{{tFrom.Add(20 * time.Minute), 7.0}},
	}
	frames, err = TimeSeriesFrames("A", res, Fill{Mode: FillPrevious, Interval: 10 * time.Minute}, tFrom, tTo)
	if err != nil {
		t.Fatal(err)
	}
	vs := frames[0].Fields[1].Values
	if len(vs) != 7 || vs[0] != nil || vs[2] != 7.0 || vs[6] != 7.0 {
		t.Fatalf("fill previous: %v", vs)
	}
	frames, _ = TimeSeriesFrames("A", res, Fill{Mode: FillValue, Value: 0, Interval: 10 * time.Minute}, tFrom, tTo)
	if vs := frames[0].Fields[1].Values; vs[0] != 0.0 || vs[2] != 7.0 {
		t.Fatalf("fill 0: %v", vs)
	}

	if _, err := TimeSeriesFrames("A", &Result{Columns: []Column{{"t", model.FieldTime}}}, Fill{}, tFrom, tTo); !errors.Is(err, ErrNoTimeColumn) {
		t.Fatalf("want ErrNoTimeColumn, got %v", err)
	}
}

func TestTableFrameAndConvert(t *testing.T) {
	res := &Result{
		Columns: []Column{{"t", model.FieldTime}, {"n", model.FieldNumber}, {"s", model.FieldString}, {"b", model.FieldBoolean}, {"j", model.FieldOther}},
		Rows:    [][]any{{tFrom, []byte("1.25"), []byte("x"), true, []byte(`{"a":1}`)}, {nil, nil, nil, nil, nil}},
	}
	f := TableFrame("A", res)
	if f.Meta.Type != "table" || f.Fields[0].Values[0] != tFrom.UnixMilli() || f.Fields[1].Values[0] != 1.25 || f.Fields[2].Values[0] != "x" || f.Fields[3].Values[0] != true {
		t.Fatalf("frame %+v", f.Fields)
	}
	if m, ok := f.Fields[4].Values[0].(map[string]any); !ok || m["a"] != 1.0 {
		t.Fatalf("json %#v", f.Fields[4].Values[0])
	}
	if f.Fields[1].Values[1] != nil || f.Fields[0].Values[1] != nil {
		t.Fatal("nulls")
	}
	for in, want := range map[float64]int64{1790852400: 1790852400000, 1790852400123: 1790852400123, 1790852400123456789: 1790852400123} {
		if got := EpochMillis(in); got != want {
			t.Errorf("EpochMillis(%v) = %d, want %d", in, got, want)
		}
	}
}

func TestIntervals(t *testing.T) {
	for in, want := range map[string]time.Duration{"'5m'": 5 * time.Minute, "30s": 30 * time.Second, "1d": 24 * time.Hour, "90": 90 * time.Second, `"1h"`: time.Hour} {
		if got, err := ParseInterval(in); err != nil || got != want {
			t.Errorf("ParseInterval(%s) = %v, %v", in, got, err)
		}
	}
	for d, want := range map[time.Duration]string{time.Hour: "1h", 90 * time.Second: "90s", 1500 * time.Millisecond: "1500ms", 2 * time.Minute: "2m"} {
		if got := FormatInterval(d); got != want {
			t.Errorf("FormatInterval(%v) = %s", d, got)
		}
	}
}
