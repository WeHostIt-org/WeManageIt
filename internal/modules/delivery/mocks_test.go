package delivery

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"wemanageit/internal/definitions"
)

func TestMockedStepsGate(t *testing.T) {
	var def any
	_ = json.Unmarshal([]byte(`{"value":{"modules":[
		{"id":"build","value":{"type":"rawscript"},"mock":{"enabled":true,"return_value":{"digest":"x"}}},
		{"id":"checks","value":{"type":"branchall","branches":[{"modules":[
			{"id":"scan","value":{"type":"rawscript"},"mock":{"enabled":false}},
			{"id":"backup","value":{"type":"rawscript"},"mock":{"enabled":true}}]}]}},
		{"id":"rollout","value":{"type":"rawscript"}}]}}`), &def)
	if got := MockedSteps(def); !reflect.DeepEqual(got, []string{"backup", "build"}) {
		t.Fatalf("mocked %v", got)
	}
	flow := definitions.Item{Kind: "flow", Name: "release", Spec: map[string]any{"definition": def}}
	p := Promotion{Changes: []Change{{Kind: "flow", Name: "release", Op: "update", After: &flow}}}
	g := gates(p, 0, false)
	if len(g) != 1 || !strings.Contains(g[0], "Flow release has steps mocked in tests (backup, build)") {
		t.Fatalf("gates %v", g)
	}
	// An unchanged Flow is not promoted, so its mocks do not block.
	p.Changes[0].Op = "unchanged"
	if g := gates(p, 0, false); len(g) != 0 {
		t.Fatalf("unchanged gates %v", g)
	}
}
