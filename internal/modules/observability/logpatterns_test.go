package observability

import (
	"encoding/json"
	"testing"
)

// TestLogPatterns groups the seeded kernel lines into one pattern, counting
// only the lines the viewer may read.
func TestLogPatterns(t *testing.T) {
	m, db := testModule(t)
	seed(t, m, db)
	private, _ := mux(m)
	body := map[string]any{"from": "now-15m", "to": "now", "queries": []map[string]any{
		{"refId": "A", "datasource": map[string]string{"uid": "wmi-logs"}, "expr": `{app="kernel"}`, "queryType": "patterns"},
	}}
	count := func(viewer bool) (string, float64) {
		w := call(t, private, "POST", "/api/observe/query", body, adminUser, nil)
		if viewer {
			w = call(t, private, "POST", "/api/observe/query", body, viewerUser, onlyA)
		}
		var res QueryResult
		if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil || w.Code != 200 {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		a := res.Results["A"]
		if a.Error != "" || len(a.Frames) != 1 || a.Frames[0].Len() != 1 {
			t.Fatalf("patterns %+v", a)
		}
		f := a.Frames[0]
		n, _ := toFloat(f.Fields[1].Values[0])
		return f.Fields[0].Values[0].(string), n
	}
	if p, n := count(false); p != "disk failure on <_>" || n != 2 {
		t.Errorf("admin: %q %v", p, n)
	}
	if p, n := count(true); n != 1 {
		t.Errorf("viewer: %q %v", p, n)
	}
}
