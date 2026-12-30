package observability

import (
	"encoding/json"
	"testing"
	"time"

	"wemanageit/internal/telemetry/model"
)

func TestPanelCacheWindow(t *testing.T) {
	for _, c := range []struct{ timeout, refresh, want time.Duration }{
		{5 * time.Minute, 0, 5 * time.Minute},
		{5 * time.Minute, 30 * time.Second, 30 * time.Second},
		{3 * time.Hour, 0, time.Hour},
		{3 * time.Hour, 2 * time.Hour, time.Hour},
	} {
		if got := panelCacheWindow(c.timeout, c.refresh); got != c.want {
			t.Errorf("timeout %v refresh %v: %v, want %v", c.timeout, c.refresh, got, c.want)
		}
	}
	p := PanelQuery{CacheTimeout: "10m", CompareTo: "1d"}
	if o := p.opts(); o.cacheTimeout != 10*time.Minute || o.compare != 24*time.Hour || o.compareText != "1d" {
		t.Errorf("opts %+v", o)
	}
	if (PanelQuery{CacheTimeout: "soon"}).opts().cacheTimeout != 0 {
		t.Error("an unreadable cache timeout was used")
	}
}

func TestShiftResult(t *testing.T) {
	rr := RefResult{Status: 200, Frames: []model.Frame{{RefID: "A", Fields: []model.Field{
		{Name: "Time", Type: model.FieldTime, Values: []any{int64(1000), float64(2000)}},
		{Name: "Value", Type: model.FieldNumber, Labels: map[string]string{"job": "x"}, Values: []any{1.0, 2.0}},
		{Name: "Other", Type: model.FieldNumber, Config: map[string]any{"displayNameFromDS": "load"}, Values: []any{1.0, 2.0}},
	}}}}
	out := shiftResult(rr, "A-compare", time.Second, "1d")
	f := out.Frames[0]
	if f.RefID != "A-compare" || f.Fields[0].Values[0] != int64(2000) || f.Fields[0].Values[1] != float64(3000) {
		t.Fatalf("shifted %+v", f)
	}
	if f.Fields[1].Labels["time_shift"] != "1d ago" || f.Fields[1].Labels["job"] != "x" || f.Fields[2].Config["displayNameFromDS"] != "load (1d ago)" {
		t.Fatalf("marks %+v %+v", f.Fields[1], f.Fields[2])
	}
	// The cached original is untouched.
	if rr.Frames[0].Fields[0].Values[0] != int64(1000) || len(rr.Frames[0].Fields[1].Labels) != 1 || rr.Frames[0].Fields[2].Config["displayNameFromDS"] != "load" {
		t.Fatal("the original result changed")
	}
	if same := shiftResult(rr, "A", 0, ""); &same.Frames[0] != &rr.Frames[0] {
		t.Error("an unshifted result was copied")
	}
}

func TestNeededInputs(t *testing.T) {
	parse := func(s string) *exprSpec {
		e, err := parseExpr(json.RawMessage(s))
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	exprs := map[string]*exprSpec{
		"C": parse(`{"type":"math","expression":"$A * 2 + $D"}`),
		"D": parse(`{"type":"reduce","expression":"B","reducer":"last"}`),
		"E": parse(`{"type":"reduce","expression":"F","reducer":"max"}`),
	}
	exprs["D"].hidden = true
	exprs["E"].hidden = true
	need := neededInputs(exprs)
	if !need["A"] || !need["B"] || !need["D"] || need["F"] || need["E"] {
		t.Fatalf("needed %v", need)
	}
}

// TestPanelExpressionsAndShifts runs a panel with a hidden input, a math
// and a reduce expression, a shifted query and a comparison, against
// PostgreSQL.
func TestPanelExpressionsAndShifts(t *testing.T) {
	m, db := testModule(t)
	seed(t, m, db)
	private, _ := mux(m)
	ds := map[string]string{"uid": "wmi-metrics"}
	expr := map[string]string{"uid": "__expr__", "type": "__expr__"}
	body := map[string]any{"from": "now-2m", "to": "now", "panels": []map[string]any{{
		"id": "p", "maxDataPoints": 50, "compareTo": "2m", "cacheTimeout": "1m",
		"queries": []map[string]any{
			{"refId": "A", "datasource": ds, "expr": `sum(node_load1)`, "hide": true},
			{"refId": "B", "datasource": expr, "type": "math", "expression": "$A * 10"},
			{"refId": "C", "datasource": expr, "type": "reduce", "expression": "A", "reducer": "max"},
			{"refId": "D", "datasource": ds, "expr": `sum(node_load1)`, "timeShift": "2m"},
			{"refId": "E", "datasource": expr, "type": "math", "expression": "$Z + 1"},
		},
	}}}
	w := call(t, private, "POST", "/api/observe/query", body, adminUser, nil)
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	var res QueryResult
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	p := res.Panels["p"]
	if _, shown := p.Results["A"]; shown {
		t.Error("the hidden input was returned")
	}
	if _, shown := p.Results["A-compare"]; shown {
		t.Error("a hidden query was compared")
	}
	b := p.Results["B"]
	if b.Error != "" || len(b.Frames) != 1 || len(b.Frames[0].Fields) != 2 || b.Frames[0].Fields[0].Type != model.FieldTime {
		t.Fatalf("math %+v", b)
	}
	c := p.Results["C"]
	if c.Error != "" || len(c.Frames) != 1 {
		t.Fatalf("reduce %+v", c)
	}
	// Both servers' loads reach 19, so the max of the sum is 38.
	if v, _ := toFloat(c.Frames[0].Fields[len(c.Frames[0].Fields)-1].Values[0]); v != 38 {
		t.Errorf("reduce max %v, want 38", v)
	}
	if e := p.Results["E"]; e.Error == "" {
		t.Error("an expression reading a missing query did not fail")
	}
	// A range starts on a whole step, so up to one step before.
	const step = 3_000
	inRange := func(name, mark string, rr RefResult) {
		t.Helper()
		if rr.Error != "" || len(rr.Frames) == 0 {
			t.Fatalf("%s: %+v", name, rr)
		}
		for _, f := range rr.Frames {
			for _, fl := range f.Fields {
				if fl.Type == model.FieldTime {
					for _, v := range fl.Values {
						ms, _ := toMillis(v)
						if ms < p.From-step || ms > p.To+1000 {
							t.Errorf("%s: time %d outside %d..%d", name, ms, p.From, p.To)
						}
					}
				}
				if fl.Type == model.FieldNumber && fl.Labels["time_shift"] != mark {
					t.Errorf("%s: series not marked: %v", name, fl.Labels)
				}
			}
			if f.RefID != name {
				t.Errorf("%s: frame refId %s", name, f.RefID)
			}
		}
	}
	inRange("D", "2m ago", p.Results["D"])
	inRange("D-compare", "4m ago", p.Results["D-compare"])
	if _, ok := p.Results["B-compare"]; ok {
		t.Error("an expression was compared")
	}
	if fmtShift(26*time.Hour+30*time.Minute) != "1d2h30m" || fmtShift(14*24*time.Hour) != "2w" {
		t.Error("shift text")
	}
}
