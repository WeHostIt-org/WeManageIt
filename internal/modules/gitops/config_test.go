package gitops

import (
	"encoding/json"
	"reflect"
	"sort"
	"strings"
	"testing"
)

const sample = `
[[repository]]
name = "apps"
url = "https://git.example.org/team/apps.git"
provider = "gitlab"
account = "work"

[[deployment]]
name = "db"
environment = "data"
image = "postgres:18"
env = ["POSTGRES_PASSWORD_FILE=/run/secrets/db"]
ports = [{ host = 5432, container = 5432, bind = "127.0.0.1" }]
mounts = [{ source = "pgdata", target = "/var/lib/postgresql" }]

[[stack]]
name = "web"
environment = "edge"
file = "web/compose.yaml"
repository = "apps"
after = ["db"]

[[stack]]
name = "Monitoring"
project = "monitoring"
environment = "edge"
compose = """
services:
  agent:
    image: busybox
"""
deploy = false
`

func TestParseDefaultsAndOrder(t *testing.T) {
	doc, err := Parse([]File{{"resources.toml", sample}})
	if err != nil {
		t.Fatal(err)
	}
	in := doc.Deployments[0].Input()
	if in.Name != "db" || in.Restart != "unless-stopped" || !in.Start || !in.Pull || in.Ports[0].Protocol != "tcp" || in.Mounts[0].Type != "volume" {
		t.Fatalf("defaults not applied: %+v", in)
	}
	if doc.Stacks[1].ProjectName() != "monitoring" {
		t.Fatal("project override ignored")
	}
	order, err := doc.Order()
	if err != nil {
		t.Fatal(err)
	}
	ids := []string{}
	for _, n := range order {
		ids = append(ids, n.ID())
	}
	if strings.Join(ids, ",") != "repository:apps,deployment:db,stack:web,stack:Monitoring" {
		t.Fatalf("unexpected order %v", ids)
	}
	if strings.Join(order[2].After, ",") != "deployment:db,repository:apps" {
		t.Fatalf("implicit repository dependency missing: %v", order[2].After)
	}
}
func TestAfterControlsCrossServerOrder(t *testing.T) {
	doc, err := Parse([]File{{"a.toml", `
[[stack]]
name = "frontend"
environment = "edge"
compose = "services: {}"
after = ["stack:backend"]
[[stack]]
name = "backend"
environment = "core"
compose = "services: {}"
`}})
	if err != nil {
		t.Fatal(err)
	}
	order, _ := doc.Order()
	if order[0].Name != "backend" || order[1].Name != "frontend" {
		t.Fatalf("after ignored: %+v", order)
	}
}
func TestParseRejectsInvalidDocuments(t *testing.T) {
	cases := map[string]string{
		"unknown key":    "[[stack]]\nname='a'\nenvironment='e'\ncompose='x'\ndeplyo=true",
		"top-level typo": "[[stacks]]\nname='a'",
		"both sources":   "[[stack]]\nname='a'\nenvironment='e'\ncompose='x'\nfile='a.yaml'",
		"no source":      "[[stack]]\nname='a'\nenvironment='e'",
		"bad project":    "[[stack]]\nname='Web'\nenvironment='e'\ncompose='x'",
		"no environment": "[[deployment]]\nname='a'\nimage='nginx'",
		"bad container":  "[[deployment]]\nname='a'\nenvironment='e'\nimage='nginx'\nports=[{host=0,container=80}]",
		"host network":   "[[deployment]]\nname='a'\nenvironment='e'\nimage='nginx'\nnetwork='host'",
		"repo fields":    "[[repository]]\nname='a'",
		"colon name":     "[[stack]]\nname='a:b'\nenvironment='e'\ncompose='x'\nproject='ab'",
		"unknown after":  "[[stack]]\nname='a'\nenvironment='e'\ncompose='x'\nafter=['missing']",
		"self after":     "[[stack]]\nname='a'\nenvironment='e'\ncompose='x'\nafter=['a']",
		"cycle":          "[[stack]]\nname='a'\nenvironment='e'\ncompose='x'\nafter=['b']\n[[stack]]\nname='b'\nenvironment='e'\ncompose='x'\nafter=['a']",
		"ambiguous":      "[[stack]]\nname='x'\nenvironment='e'\ncompose='x'\n[[deployment]]\nname='x'\nenvironment='e'\nimage='nginx'\n[[stack]]\nname='y'\nenvironment='e'\ncompose='x'\nafter=['x']",
		"syntax":         "[[stack]\nname='a'",
	}
	for name, content := range cases {
		if _, err := Parse([]File{{"bad.toml", content}}); err == nil {
			t.Errorf("%s: accepted invalid document", name)
		}
	}
	if _, err := Parse([]File{{"a.toml", "[[stack]]\nname='a'\nenvironment='e'\ncompose='x'"}, {"b.toml", "[[stack]]\nname='a'\nenvironment='f'\ncompose='x'"}}); err == nil || !strings.Contains(err.Error(), "a.toml") {
		t.Fatalf("duplicate across files not reported with its origin: %v", err)
	}
	if _, err := Parse([]File{{"big.toml", strings.Repeat("#", maxTotal+1)}}); err == nil {
		t.Fatal("oversized input accepted")
	}
}

// Every TOML key must be documented in the JSON schema, and the schema must not invent keys.
func TestSchemaMatchesDocumentFormat(t *testing.T) {
	var schema map[string]any
	if err := json.Unmarshal(schemaJSON, &schema); err != nil {
		t.Fatal("schema is not valid JSON: ", err)
	}
	properties := func(v map[string]any) []string {
		out := []string{}
		for k := range v["properties"].(map[string]any) {
			out = append(out, k)
		}
		sort.Strings(out)
		return out
	}
	keys := func(v any) []string {
		out := []string{}
		ty := reflect.TypeOf(v)
		for i := 0; i < ty.NumField(); i++ {
			// Plugin tables are read apart (plugins.go).
			if key := strings.Split(ty.Field(i).Tag.Get("toml"), ",")[0]; key != "-" {
				out = append(out, key)
			}
		}
		sort.Strings(out)
		return out
	}
	defs := schema["$defs"].(map[string]any)
	deployment := defs["deployment"].(map[string]any)
	items := func(name string) map[string]any {
		return deployment["properties"].(map[string]any)[name].(map[string]any)["items"].(map[string]any)
	}
	checks := []struct {
		schema map[string]any
		model  any
	}{
		{schema, Document{}},
		{defs["repository"].(map[string]any), RepositoryResource{}},
		{defs["stack"].(map[string]any), StackResource{}},
		{deployment, DeploymentResource{}},
		{items("ports"), PortResource{}},
		{items("mounts"), MountResource{}},
	}
	for _, c := range checks {
		if got, want := properties(c.schema), keys(c.model); !reflect.DeepEqual(got, want) {
			t.Errorf("%T: schema %v, format %v", c.model, got, want)
		}
		// Other top-level tables are plugin tables; within a resource, unknown
		// keys are refused.
		if _, document := c.model.(Document); !document && c.schema["additionalProperties"] != false {
			t.Errorf("%T: schema allows unknown keys", c.model)
		}
	}
}
func TestLineDiff(t *testing.T) {
	got := lineDiff("a\nb\nc\nd\ne\nf\ng\n", "a\nb\nc\nD\ne\nf\ng\n")
	want := "…\n  b\n  c\n- d\n+ D\n  e\n  f\n…\n"
	if got != want {
		t.Fatalf("diff:\n%s\nwant:\n%s", got, want)
	}
	if lineDiff("", "x\n") != "+ x\n" {
		t.Fatal("creation diff")
	}
	if !strings.Contains(lineDiff(strings.Repeat("a\n", 3000), strings.Repeat("b\n", 3000)), "too large") {
		t.Fatal("large diff not summarized")
	}
}
func TestEncodeRoundTrip(t *testing.T) {
	doc, err := Parse([]File{{"resources.toml", sample}})
	if err != nil {
		t.Fatal(err)
	}
	text, err := Encode(doc)
	if err != nil {
		t.Fatal(err)
	}
	again, err := Parse([]File{{"export.toml", text}})
	if err != nil {
		t.Fatalf("export does not parse: %v\n%s", err, text)
	}
	if !reflect.DeepEqual(doc, again) {
		t.Fatalf("round trip changed the document:\n%s", text)
	}
}

func TestDeploymentSharedBindings(t *testing.T) {
	doc, err := Parse([]File{{"values.toml", `[[deployment]]
name = "app"
environment = "host"
image = "nginx"
bindings = { TOKEN = "PRODUCTION_TOKEN" }
`}})
	if err != nil {
		t.Fatal(err)
	}
	in := doc.Deployments[0].Input()
	if in.Bindings["TOKEN"] != "PRODUCTION_TOKEN" || len(in.Env) != 0 {
		t.Fatal("reference lost")
	}
	rendered := renderDeployment(in)
	if !strings.Contains(rendered, "PRODUCTION_TOKEN") {
		t.Fatal("reference absent from plan")
	}
	if _, err = Parse([]File{{"invalid.toml", strings.ReplaceAll(`[[deployment]]
name="app"
environment="host"
image="nginx"
bindings={ TOKEN="PRODUCTION_TOKEN" }
`, "PRODUCTION_TOKEN", "bad-name")}}); err == nil {
		t.Fatal("invalid binding accepted")
	}
}
