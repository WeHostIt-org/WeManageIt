package templates

import (
	"regexp"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestRenderKeepsStructure(t *testing.T) {
	definition := `apiVersion: apps/v1
kind: Deployment
metadata:
  name: ${NAME}
  labels: {app: "${NAME}"}
spec:
  replicas: ${REPLICAS}
  template:
    spec:
      containers:
      - name: web
        image: nginx:${TAG}
        env:
        - {name: GREETING, value: "${GREETING}"}
        - {name: RUNTIME, value: "${NOT_A_PARAMETER}"}
`
	values := map[string]string{"NAME": "shop, privileged: true", "REPLICAS": "3", "TAG": "1.29", "GREETING": "hello\nworld: injected"}
	out, err := Render(definition, values)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Metadata struct {
			Name   string
			Labels map[string]any
		}
		Spec struct {
			Replicas any
			Template struct {
				Spec struct {
					Containers []struct {
						Image string
						Env   []map[string]string
					}
				}
			}
		}
	}
	if err = yaml.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if doc.Metadata.Name != "shop, privileged: true" || len(doc.Metadata.Labels) != 1 || doc.Metadata.Labels["app"] != "shop, privileged: true" {
		t.Fatalf("injected keys: %+v\n%s", doc.Metadata, out)
	}
	if doc.Spec.Replicas != 3 {
		t.Fatalf("replicas %T %v", doc.Spec.Replicas, doc.Spec.Replicas)
	}
	c := doc.Spec.Template.Spec.Containers[0]
	if c.Image != "nginx:1.29" || c.Env[0]["value"] != "hello\nworld: injected" || c.Env[1]["value"] != "${NOT_A_PARAMETER}" || len(c.Env) != 2 {
		t.Fatalf("container %+v\n%s", c, out)
	}
	if strings.Count(out, "---") != 0 {
		t.Fatalf("documents %s", out)
	}
	// A value that looks like a document separator or a number stays a
	// string where the template made it one.
	out, err = Render("a: ${X}\nb: \"${Y}\"\n---\nc: 1\n", map[string]string{"X": "---\nd: 2", "Y": "7"})
	if err != nil || strings.Count(out, "\n---\n") != 1 {
		t.Fatalf("multi-document %q %v", out, err)
	}
	var first map[string]any
	yaml.Unmarshal([]byte(strings.SplitN(out, "\n---\n", 2)[0]), &first)
	if first["a"] != "---\nd: 2" || first["b"] != "7" || len(first) != 2 {
		t.Fatalf("first document %+v", first)
	}
	if _, err = Render("a: [", nil); err == nil {
		t.Error("accepted invalid YAML")
	}
}

func TestBuiltinTemplatesRender(t *testing.T) {
	list, err := Builtin()
	if err != nil || len(list) < 10 {
		t.Fatalf("built-in templates %d %v", len(list), err)
	}
	for _, tpl := range list {
		values := map[string]string{}
		for _, p := range tpl.Parameters {
			values[p.Name] = p.Default
			if values[p.Name] == "" {
				values[p.Name] = "x"
			}
		}
		out, err := Render(tpl.Definition, values)
		if err != nil {
			t.Errorf("%s: %v", tpl.Name, err)
			continue
		}
		if strings.Contains(out, "${") {
			t.Errorf("%s: unreplaced parameter\n%s", tpl.Name, out)
		}
		if err = tpl.validate(); err != nil {
			t.Errorf("%s: %v", tpl.Name, err)
		}
	}
}

// TestBuiltinTemplatesArePinned: a template starts exactly the image it was
// checked with, and nothing it starts is open to the network by default.
func TestBuiltinTemplatesArePinned(t *testing.T) {
	list, err := Builtin()
	if err != nil {
		t.Fatal(err)
	}
	image := regexp.MustCompile(`(?m)^\s*image: "?(\S+?)"?$`)
	exact := regexp.MustCompile(`@sha256:[0-9a-f]{64}$|:RELEASE\.[0-9TZ-]+$`)
	for _, tpl := range list {
		// Every choice of a select is one a person can start.
		choices := []map[string]string{{}}
		for _, p := range tpl.Parameters {
			options := []string{p.Default}
			if len(p.Options) > 0 {
				options = nil
				for _, o := range p.Options {
					options = append(options, o.Value)
				}
			}
			if strings.HasPrefix(p.Default, "http://") {
				t.Errorf("%s: %s is plain HTTP by default", tpl.Name, p.Name)
			}
			var next []map[string]string
			for _, c := range choices {
				for _, o := range options {
					n := map[string]string{p.Name: o}
					for k, v := range c {
						n[k] = v
					}
					next = append(next, n)
				}
			}
			choices = next
		}
		for _, values := range choices {
			for k, v := range values {
				if v == "" {
					values[k] = "x"
				}
			}
			out, err := Render(tpl.Definition, values)
			if err != nil {
				t.Fatalf("%s: %v", tpl.Name, err)
			}
			for _, m := range image.FindAllStringSubmatch(out, -1) {
				if !exact.MatchString(m[1]) {
					t.Errorf("%s runs %s, which can change", tpl.Name, m[1])
				}
			}
		}
		if tpl.Kind != "compose" || tpl.Name == "minecraft-java" {
			continue // a game server is there to be reached
		}
		for _, line := range strings.Split(tpl.Definition, "\n") {
			if regexp.MustCompile(`^\s*- "?\$\{\w*PORT\}:`).MatchString(line) && !strings.Contains(line, "SSH_PORT") {
				t.Errorf("%s is open to the network by default: %s", tpl.Name, strings.TrimSpace(line))
			}
		}
	}
	// A value with YAML's own characters stays one value.
	for _, tpl := range list {
		if tpl.Name != "minecraft-java" {
			continue
		}
		if !strings.Contains(tpl.Definition, `MOTD: "${MOTD}"`) {
			t.Error("MOTD is not quoted")
		}
		out, err := Render(tpl.Definition, map[string]string{"EULA": "TRUE", "PORT": "25565", "MEMORY": "4G", "MOTD": "Tom: \"yes\" # ${X}\nEULA: \"FALSE\""})
		if err != nil || strings.Contains(out, "\n      EULA: \"FALSE\"") {
			t.Errorf("%v\n%s", err, out)
		}
	}
}
