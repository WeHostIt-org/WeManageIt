package integrations

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// The provider and the collection match the API contract.
func TestContract(t *testing.T) {
	doc, err := os.ReadFile("../../docs/openapi.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range Drift(doc) {
		t.Error(p)
	}
	// What a later change to the API would do.
	for _, x := range []struct {
		name, problem string
		change        func(schemas, paths map[string]any)
	}{
		{"a new setting", "AlerterInput has quietHours", func(s, _ map[string]any) {
			properties(s, "AlerterInput")["quietHours"] = map[string]any{"type": "string"}
		}},
		{"a removed setting", "UptimeMonitorInput has no maxRetries", func(s, _ map[string]any) { delete(properties(s, "UptimeMonitorInput"), "maxRetries") }},
		{"another type", "is string, not int", func(s, _ map[string]any) {
			properties(s, "AgentKeyInput")["maxUses"] = map[string]any{"type": "string"}
		}},
		{"a setting that is not answered", "StatusPage has no slug", func(s, _ map[string]any) { delete(properties(s, "StatusPage"), "slug") }},
		{"a moved address", "PUT /api/flows/{id} is not in the contract", func(_, p map[string]any) { delete(p["/api/flows/{id}"].(map[string]any), "put") }},
	} {
		var c map[string]any
		if err := json.Unmarshal(doc, &c); err != nil {
			t.Fatal(err)
		}
		x.change(c["components"].(map[string]any)["schemas"].(map[string]any), c["paths"].(map[string]any))
		changed, _ := json.Marshal(c)
		if got := strings.Join(Drift(changed), "\n"); !strings.Contains(got, x.problem) {
			t.Errorf("%s goes unnoticed: %q", x.name, got)
		}
	}
}

func properties(schemas map[string]any, name string) map[string]any {
	return schemas[name].(map[string]any)["properties"].(map[string]any)
}

// The generated files in the repository are the ones generated now.
func TestFresh(t *testing.T) {
	for path, want := range Files() {
		got, err := os.ReadFile(filepath.Join("../..", filepath.FromSlash(path)))
		if err != nil || string(got) != want {
			t.Errorf("%s is stale; run go run ./cmd/clients", path)
		}
	}
}

// The modules' documentation is YAML that agrees with the table, and the
// versions agree everywhere.
func TestAnsible(t *testing.T) {
	for _, r := range Resources() {
		_, doc, _ := strings.Cut(ansibleModule(r), "DOCUMENTATION = r\"\"\"\n")
		doc, _, _ = strings.Cut(doc, "\"\"\"")
		var d struct {
			Module  string `yaml:"module"`
			Options map[string]struct {
				Type     string `yaml:"type"`
				Required bool   `yaml:"required"`
				Default  any    `yaml:"default"`
			} `yaml:"options"`
		}
		if err := yaml.Unmarshal([]byte(doc), &d); err != nil {
			t.Fatalf("%s: %v\n%s", r.Name, err, doc)
		}
		if d.Module != r.Name {
			t.Errorf("module %q", d.Module)
		}
		for _, f := range r.Fields {
			o := d.Options[f.Name]
			if o.Type == "" || (f.Default == nil) != (o.Default == nil) {
				t.Errorf("%s.%s is documented as %+v", r.Name, f.Name, o)
			}
			if f.Kind == "json" && f.Shape != "dict" && f.Shape != "list" {
				t.Errorf("%s.%s has no shape", r.Name, f.Name)
			}
		}
	}
	for path, want := range map[string]string{
		"../../" + ansibleDir + "galaxy.yml": "version: " + Version + "\n",
		"../../docs/MANAGE-FROM-CODE.md":     "| " + Version + " |",
	} {
		b, err := os.ReadFile(path)
		if err != nil || !strings.Contains(strings.ReplaceAll(string(b), "\r\n", "\n"), want) {
			t.Errorf("%s does not name version %s", path, Version)
		}
	}
}

// The GitLab CI components are valid, take their inputs through variables
// so that no input is run as shell, and document every input.
func TestComponents(t *testing.T) {
	list, err := filepath.Glob("../../integrations/gitlab/templates/*.yml")
	if err != nil || len(list) < 6 {
		t.Fatalf("%d components, %v", len(list), err)
	}
	readme, err := os.ReadFile("../../integrations/gitlab/README.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range list {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		name := strings.TrimSuffix(filepath.Base(path), ".yml")
		head, body, found := strings.Cut(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n---\n")
		if !found {
			t.Fatalf("%s has no inputs", name)
		}
		var spec struct {
			Spec struct {
				Inputs map[string]struct {
					Description string `yaml:"description"`
				} `yaml:"inputs"`
			} `yaml:"spec"`
		}
		if err := yaml.Unmarshal([]byte(head), &spec); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !strings.Contains(string(readme), "### "+name+"\n") {
			t.Errorf("the README does not explain %s", name)
		}
		for in, about := range spec.Spec.Inputs {
			if about.Description == "" || !strings.Contains(string(readme), "`"+in+"`") {
				t.Errorf("%s: the input %s is not documented", name, in)
			}
			if !strings.Contains(body, "$[[ inputs."+in+" ]]") {
				t.Errorf("%s: the input %s is not used", name, in)
			}
		}
		var jobs map[string]struct {
			Script   []string          `yaml:"script"`
			IDTokens map[string]any    `yaml:"id_tokens"`
			Before   []string          `yaml:"before_script"`
			Vars     map[string]string `yaml:"variables"`
		}
		if err := yaml.Unmarshal([]byte(body), &jobs); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(jobs) != 1 {
			t.Fatalf("%s has %d jobs", name, len(jobs))
		}
		for _, j := range jobs {
			script := strings.Join(append(j.Before, j.Script...), "\n")
			if strings.Contains(script, "$[[") {
				t.Errorf("%s puts an input into its script; hand it over as a variable", name)
			}
			if len(j.IDTokens) != 1 || !strings.Contains(script, "wmi ci-token") || strings.Contains(script, "set -x") {
				t.Errorf("%s does not sign in with the job's own token", name)
			}
		}
	}
}
