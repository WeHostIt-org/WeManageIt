package moves

import (
	"context"
	"errors"
	"testing"
)

// TestReadyIsAskedAboutTheSource: a move asks about the workload where it
// runs now, and only when it would create something.
func TestReadyIsAskedAboutTheSource(t *testing.T) {
	held := errors.New("held back")
	asked := ""
	m := &Module{Ready: func(_ context.Context, kind, id string) error { asked = kind + ":" + id; return held }}
	for _, c := range []struct {
		in   Request
		plan Plan
		want string
	}{
		{Request{Kind: "container", EnvironmentID: "e1", Container: "0123abcd", Destination: "e2"}, Plan{Name: "web", Deployed: true}, "container:e1/web"},
		{Request{Kind: "stack", ID: "s1", Destination: "e2"}, Plan{Name: "shop", Deployed: true}, "stack:s1"},
		{Request{Kind: "stack", ID: "s1", Destination: "e2"}, Plan{Name: "shop"}, ""},
	} {
		asked = ""
		if err := m.ready(context.Background(), c.in, c.plan); asked != c.want || (err == nil) != (c.want == "") {
			t.Errorf("%+v: asked %q, %v", c.in, asked, err)
		}
	}
}
