package flows

import (
	"slices"
	"strings"
	"testing"
)

// TestCloudNodes: the nodes that spend money or destroy keep their
// Approval whatever the node's settings, and every node says what it needs
// before it runs.
func TestCloudNodes(t *testing.T) {
	if g := cloudGate; !g.Fixed || !g.StepUp || len(g.Roles) != 1 || g.Roles[0] != "admin" || len(g.Groups) != 0 {
		t.Fatalf("gate %+v", g)
	}
	for _, name := range []string{"wmi.cloud.create", "wmi.cloud.destroy", "wmi.cloud.resize"} {
		s := nodeTypes[name].Spec()
		if p := paramNames(s); s.PerItem || s.Mode != "once" || strings.Contains(p, "approvers") || strings.Contains(p, "approverNotStarter") || !strings.Contains(p, "approvalTimeout") {
			t.Errorf("%s: %+v", name, s)
		}
		if !forcedStepUp[name] || !slices.Contains(infrastructureNodes, name) {
			t.Errorf("%s is not treated as a change to infrastructure", name)
		}
	}
	for name, x := range map[string]struct {
		node   NodeType
		params map[string]any
		want   []string
	}{
		"create":         {cloudCreateNode{}, map[string]any{"connection": "Main", "name": "a", "type": "cx22", "location": "nbg1", "image": "ubuntu-24.04"}, nil},
		"create nothing": {cloudCreateNode{}, map[string]any{}, []string{"connection", "name the server", "size", "location", "image"}},
		"wait":           {cloudWaitNode{}, map[string]any{"server": "a", "minutes": float64(121)}, []string{"1 to 120"}},
		"destroy":        {cloudDestroyNode{}, map[string]any{}, []string{"which cloud server"}},
		"resize":         {cloudResizeNode{}, map[string]any{"server": "a"}, []string{"new size"}},
		"snapshot":       {cloudSnapshotNode{}, map[string]any{}, []string{"which cloud server"}},
		"prices":         {cloudPricesNode{}, map[string]any{"limit": float64(501)}, []string{"1 to 500"}},
	} {
		got := problemsOf(x.node, x.params)
		if len(x.want) == 0 && got != "" {
			t.Errorf("%s: %s", name, got)
		}
		for _, w := range x.want {
			if !strings.Contains(got, w) {
				t.Errorf("%s: %q lacks %q", name, got, w)
			}
		}
	}
	tags, err := cloudTags([]any{"team = ops", "empty="})
	if err != nil || tags["team"] != "ops" || tags["empty"] != "" || len(tags) != 2 {
		t.Fatalf("tags %v %v", tags, err)
	}
	if _, err := cloudTags("plain"); err == nil {
		t.Fatal("a tag without a value was read")
	}
}
