package addons

import (
	"encoding/hex"
	"slices"
	"strings"
	"testing"

	"wemanageit/internal/modules/stacks"
	"wemanageit/internal/modules/templates"
)

func TestCatalog(t *testing.T) {
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"victoriametrics", "victorialogs", "victoriatraces", "jaeger", "ntfy", "garage", "pgbouncer", "guacd", "ollama", "crowdsec", "meilisearch", "openbao"}
	got := []string{}
	for _, a := range c.Addons {
		got = append(got, a.ID)
		// Every image is pinned by tag and digest, and the definition
		// renders with its defaults and generated secrets.
		for _, img := range a.Images {
			if !strings.Contains(img, "@sha256:") || !strings.Contains(a.Definition, img) {
				t.Errorf("%s: image %s", a.ID, img)
			}
		}
		values, err := a.values(map[string]string{"BASE_URL": "https://ntfy.example.com", "DATABASE_URL": "postgres://u:p@db:5432/wmi"})
		if err != nil {
			t.Fatalf("%s: %v", a.ID, err)
		}
		tpl := a.Template()
		if tpl.ID != "addon:"+a.ID || tpl.Kind != "compose" {
			t.Errorf("%s: template %s %s", a.ID, tpl.ID, tpl.Kind)
		}
		for _, p := range tpl.Parameters {
			if values[p.Name] == "" {
				values[p.Name] = p.Default
			}
		}
		out, err := templates.Render(a.Definition, values)
		if err != nil {
			t.Fatalf("%s: %v", a.ID, err)
		}
		for _, p := range tpl.Parameters {
			if strings.Contains(out, "${"+p.Name+"}") {
				t.Errorf("%s: %s not substituted", a.ID, p.Name)
			}
		}
		// Planned integrations name their design or the features that
		// will use them; every add-on says what it improves.
		if a.Integration.State == "planned" && a.Integration.Design == "" && len(a.Integration.UsedBy) == 0 {
			t.Errorf("%s: planned without a design", a.ID)
		}
		// Published ports default to loopback: nothing is exposed until an
		// administrator chooses an address.
		for _, p := range a.Parameters {
			if p.Name == "BIND_ADDRESS" && p.Default != "127.0.0.1" {
				t.Errorf("%s: binds %s by default", a.ID, p.Default)
			}
		}
		for _, line := range append([]string{a.Note}, a.Connect...) {
			if strings.Contains(a.display(line), "${") {
				t.Errorf("%s: %q", a.ID, a.display(line))
			}
		}
	}
	if !slices.Equal(got, want) {
		t.Fatalf("add-ons %v", got)
	}
	ollama, _ := find(c, "ollama")
	if !ollama.Heavy || !ollama.OptIn {
		t.Fatal("Ollama must be heavy and opt-in")
	}
	meili, _ := find(c, "meilisearch")
	if meili.Integration.State != "none" || !meili.OptIn {
		t.Fatalf("Meilisearch integration %s", meili.Integration.State)
	}
}

func find(c Catalog, id string) (Addon, bool) {
	for _, a := range c.Addons {
		if a.ID == id {
			return a, true
		}
	}
	return Addon{}, false
}

func TestGeneratedSecrets(t *testing.T) {
	c, _ := Load()
	garage, _ := find(c, "garage")
	if !slices.Equal(garage.Generated, []string{"ADMIN_TOKEN", "RPC_SECRET"}) {
		t.Fatalf("generated %v", garage.Generated)
	}
	a, err := garage.values(nil)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := garage.values(nil)
	if raw, err := hex.DecodeString(a["RPC_SECRET"]); err != nil || len(raw) != 32 || a["RPC_SECRET"] == b["RPC_SECRET"] {
		t.Fatalf("rpc secret %q", a["RPC_SECRET"])
	}
	for _, bad := range []string{"short", "has$dollar-0123456789", "quote\"0123456789abcdef"} {
		if _, err := garage.values(map[string]string{"ADMIN_TOKEN": bad}); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	if v, err := garage.values(map[string]string{"ADMIN_TOKEN": "my-own-admin-token-123"}); err != nil || v["ADMIN_TOKEN"] != "my-own-admin-token-123" {
		t.Fatalf("own token %v %v", v, err)
	}
}

func TestCheckRefusesUnpinnedImages(t *testing.T) {
	c, _ := Load()
	a, _ := find(c, "guacd")
	for definition, want := range map[string]string{
		"services:\n  guacd:\n    image: guacamole/guacd:1.6.0\n":                                  "pinned",
		"services:\n  guacd:\n    image: guacamole/guacd@sha256:" + strings.Repeat("a", 64) + "\n": "pinned",
		"services:\n  guacd:\n    build: .\n":                                                      "published image",
		"services: {}\n":                                                                           "no services",
	} {
		b := a
		b.Definition = definition
		if err := b.check("guacd"); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v", definition, err)
		}
	}
	b := a
	b.Integration.State = "someday"
	if err := b.check("guacd"); err == nil {
		t.Error("accepted an unknown integration state")
	}
	b = a
	b.Upstream = "http://guacamole.apache.org/"
	if err := b.check("guacd"); err == nil {
		t.Error("accepted an http upstream")
	}
	b = a
	b.Connect = []string{"uses ${SECRET}"}
	if err := b.check("guacd"); err == nil {
		t.Error("accepted a reference to an unknown parameter")
	}
}

func TestStatus(t *testing.T) {
	h := serverHealth{stacks: map[string]stacks.StackHealth{
		"ok":   {Name: "ok", Health: "healthy", Running: 2, Containers: 2},
		"bad":  {Name: "bad", Health: "unhealthy", Running: 1, Containers: 2},
		"boot": {Name: "boot", Health: "starting", Containers: 1},
	}}
	for project, want := range map[string]string{"ok": "running", "bad": "unhealthy", "boot": "installing", "gone": "installed"} {
		if got, _, _, _ := h.status(project); got != want {
			t.Errorf("%s: %s, want %s", project, got, want)
		}
	}
	if got, detail, _, _ := (serverHealth{err: errUnavailable}).status("ok"); got != "installed" || detail == "" {
		t.Errorf("unreadable server: %s %q", got, detail)
	}
	if overall(nil) != "not-installed" || overall([]Installation{{Status: "running"}, {Status: "unhealthy"}}) != "unhealthy" || overall([]Installation{{Status: "running"}, {Status: "installed"}}) != "installed" {
		t.Error("overall status")
	}
}
