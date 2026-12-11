package observability

import (
	"encoding/json"
	"strings"
	"testing"

	"wemanageit/internal/telemetry/model"
	"wemanageit/internal/telemetry/query"
)

// A public answer carries data only: the executed query (with the scope's
// matchers), notices, error text and data links stay on Core.
func TestScrubPublicData(t *testing.T) {
	d := PublicData{Panels: map[string]map[string]RefResult{
		"p1": {
			"A": {Status: 200, Frames: []model.Frame{{
				Meta: model.FrameMeta{ExecutedQuery: `node_load1{environment_id=~"env-secret"}`, Notices: []model.Notice{{Severity: "warning", Text: "series limit for tenant acme"}},
					Custom: map[string]string{"unit": "bytes"}},
				Fields: []model.Field{{Name: "Value", Config: map[string]any{"unit": "short", "links": []any{map[string]any{"url": "#observe/explore?q=secret"}},
					"internal": map[string]any{"datasourceUid": "ds-internal"}}}},
			}}},
			"B": {Status: 502, Error: `Post "http://10.1.2.3:9090/api/v1/query": data source "Billing DB" refused`},
		},
	}}
	scrubPublicData(&d)
	b, _ := json.Marshal(d)
	for _, leak := range []string{"env-secret", "node_load1", "acme", "#observe", "ds-internal", "10.1.2.3", "Billing DB"} {
		if strings.Contains(string(b), leak) {
			t.Fatalf("public data leaks %q: %s", leak, b)
		}
	}
	if d.Panels["p1"]["B"].Error != publicDataError || d.Panels["p1"]["B"].Status != 502 {
		t.Fatalf("error kept as %+v", d.Panels["p1"]["B"])
	}
	f := d.Panels["p1"]["A"].Frames[0]
	if f.Fields[0].Config["unit"] != "short" || f.Meta.Custom == nil {
		t.Fatalf("drawing settings were dropped: %+v", f)
	}
}

// Two different variable choices never share a cached answer.
func TestPublicCacheKeyIsUnambiguous(t *testing.T) {
	one := canonicalVars(query.Vars{"inst": {Values: []string{"a,b"}}})
	two := canonicalVars(query.Vars{"inst": {Values: []string{"a", "b"}}})
	three := canonicalVars(query.Vars{"inst": {Values: []string{"a;b=c"}}})
	four := canonicalVars(query.Vars{"inst": {Values: []string{"a"}}, "b=c": {Values: []string{}}})
	seen := map[string]bool{}
	for _, k := range []string{one, two, three, four} {
		if seen[k] {
			t.Fatalf("two choices share the key %s", k)
		}
		seen[k] = true
	}
	if canonicalVars(query.Vars{"x": {Values: []string{"1"}}, "y": {Values: []string{"2"}}}) != canonicalVars(query.Vars{"y": {Values: []string{"2"}}, "x": {Values: []string{"1"}}}) {
		t.Fatal("the key depends on map order")
	}
}
