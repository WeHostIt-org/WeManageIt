package addons

import (
	"strings"
	"testing"

	"wemanageit/internal/modules/templates"
)

func TestStepCA(t *testing.T) {
	c, _ := Load()
	a, ok := find(c, "step-ca")
	if !ok {
		t.Fatal("step-ca is not in the catalog")
	}
	if len(a.Generated) != 1 || a.Generated[0] != "PASSWORD" {
		t.Fatalf("generated %v", a.Generated)
	}
	values, err := a.values(map[string]string{"ADDRESS": "10.0.0.7"})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range a.Template().Parameters {
		if values[p.Name] == "" {
			values[p.Name] = p.Default
		}
	}
	out, err := templates.Render(a.Definition, values)
	if err != nil {
		t.Fatal(err)
	}
	// The password reaches the container only through its environment:
	// never on a command line, and the image's own first-start script,
	// which prints it, does not run.
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, values["PASSWORD"]) && !strings.Contains(line, "STEP_CA_PASSWORD:") {
			t.Fatalf("password on %q", line)
		}
	}
	for _, want := range []string{"smallstep/step-ca:0.30.2@sha256:", `entrypoint: ["/bin/bash", "-c"]`, "unset STEP_CA_PASSWORD", "STEP_CA_DNS: step-ca,10.0.0.7", `"127.0.0.1:9000:9000"`, "--ssh", "$$STEPPATH"} {
		if !strings.Contains(out, want) {
			t.Errorf("rendered definition lacks %q", want)
		}
	}
}
