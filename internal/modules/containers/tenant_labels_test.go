package containers

import (
	"testing"
)

// TestTenantLabelsIgnored: a tenant's container may carry any label from
// its image, so its shared bindings, run options and build link are never
// read, and are dropped when it is recreated.
func TestTenantLabelsIgnored(t *testing.T) {
	labels := map[string]any{
		bindingsLabel:          `{"DB_PASSWORD":"platform-secret"}`,
		argsLabel:              `["--privileged"]`,
		buildLabel:             "platform-build",
		"io.wemanageit.tenant": "7",
	}
	for _, name := range []string{"/t7-web", "/web"} {
		in := &inspection{Name: name, Config: map[string]any{"Labels": labels}}
		out := CreateInput{Labels: map[string]string{bindingsLabel: "x", argsLabel: "y", buildLabel: "z", "keep": "1"}}
		if readBindings(in, &out); in.unconfirmed() != nil {
			t.Fatal("shown to a person as Core's")
		}
		if err := readRunArgs(in, &out); err != nil {
			t.Fatal(err)
		}
		if len(out.Bindings) != 0 || len(out.Args) != 0 || out.Build != "" {
			t.Errorf("%s: read %+v %+v %q", name, out.Bindings, out.Args, out.Build)
		}
		if len(out.Labels) != 1 || out.Labels["keep"] != "1" {
			t.Errorf("%s: kept labels %v", name, out.Labels)
		}
	}
	// A name in a tenant's form without the label is untrusted too.
	in := &inspection{Name: "/t7-web", Config: map[string]any{"Labels": map[string]any{bindingsLabel: `{"A":"b"}`}}}
	out := CreateInput{Labels: map[string]string{}}
	if readBindings(in, &out); len(out.Bindings) != 0 || in.unconfirmed() != nil {
		t.Errorf("a tenant-named container's bindings were read: %v", out.Bindings)
	}
}
