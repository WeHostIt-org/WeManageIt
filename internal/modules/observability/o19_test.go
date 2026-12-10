package observability

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"wemanageit/internal/telemetry/promql"
)

func TestStripPanelActions(t *testing.T) {
	in := json.RawMessage(`{"widgets":[{"type":"obs.stat","config":{"actions":[{"title":"Restart","action":"a1"}],"options":{"actions":"keep"}}}],"panels":[{"actions":[{"action":"x"}]}]}`)
	out := string(StripPanelActions(in))
	if strings.Contains(out, `"a1"`) || strings.Contains(out, `"action":"x"`) {
		t.Fatalf("actions kept: %s", out)
	}
	if !strings.Contains(out, `"actions":"keep"`) {
		t.Fatalf("an unrelated actions key was removed: %s", out)
	}
	if got := string(StripPanelActions(json.RawMessage(`not json`))); got != "not json" {
		t.Fatalf("bad JSON changed: %s", got)
	}
}

func TestAnnotationFilterDefaults(t *testing.T) {
	f := AnnotationFilter{Tags: []string{"a", "b"}}
	if f.MatchAny {
		t.Fatal("tags must all match unless matchAny, as in Grafana")
	}
}

// TestAnnotationTagsAndScope checks Grafana's tag rules (all tags unless
// matchAny), panel filtering, regions overlapping the range, and that the
// viewer's environments are applied in the query, before the limit.
func TestAnnotationTagsAndScope(t *testing.T) {
	m, db := testModule(t)
	ctx := context.Background()
	envA, envB := "11111111-1111-1111-1111-111111111111", "22222222-2222-2222-2222-222222222222"
	for _, q := range []string{
		`INSERT INTO obs_annotations(panel_id,time_ms,time_end_ms,tags,text,environment_id) VALUES('',1000,NULL,'{a,b}','both',NULL)`,
		`INSERT INTO obs_annotations(panel_id,time_ms,time_end_ms,tags,text,environment_id) VALUES('',1100,NULL,'{a}','only a',NULL)`,
		`INSERT INTO obs_annotations(panel_id,time_ms,time_end_ms,tags,text,environment_id) VALUES('p2',500,1500,'{c}','region',NULL)`,
		`INSERT INTO obs_annotations(panel_id,time_ms,time_end_ms,tags,text,environment_id) VALUES('',1200,NULL,'{e}','env b','` + envB + `')`,
		`INSERT INTO obs_annotations(panel_id,time_ms,time_end_ms,tags,text,environment_id) VALUES('',1300,NULL,'{e}','env a','` + envA + `')`,
	} {
		if _, err := db.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	all := promql.Scope{All: true}
	texts := func(f AnnotationFilter, sc promql.Scope) []string {
		list, err := m.annotationsFiltered(ctx, 900, 2000, "", f, sc)
		if err != nil {
			t.Fatal(err)
		}
		out := []string{}
		for _, a := range list {
			out = append(out, a.Text)
		}
		return out
	}
	if got := texts(AnnotationFilter{Tags: []string{"a", "b"}}, all); strings.Join(got, ",") != "both" {
		t.Fatalf("all tags: %v", got)
	}
	if got := texts(AnnotationFilter{Tags: []string{"a", "b"}, MatchAny: true}, all); len(got) != 2 {
		t.Fatalf("any tag: %v", got)
	}
	if got := texts(AnnotationFilter{Tags: []string{"c"}}, all); strings.Join(got, ",") != "region" {
		t.Fatalf("a region overlapping the range is shown: %v", got)
	}
	if got := texts(AnnotationFilter{Tags: []string{"c"}, PanelID: "p1"}, all); len(got) != 0 {
		t.Fatalf("another panel's annotation shown: %v", got)
	}
	// Limit 1 with environment A only: the newer env B row is dropped in
	// the query, so env A's row still fills the limit.
	if got := texts(AnnotationFilter{Tags: []string{"e"}, Limit: 1}, promql.Scope{Environments: []string{envA}}); strings.Join(got, ",") != "env a" {
		t.Fatalf("scope applied after the limit: %v", got)
	}
}
