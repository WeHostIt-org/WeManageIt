package addons

import (
	"encoding/hex"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"wemanageit/internal/modules/stacks"
	"wemanageit/internal/modules/templates"
)

func TestCatalog(t *testing.T) {
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"victoriametrics", "victorialogs", "victoriatraces", "jaeger", "alloy-gateway", "alloy-profiler", "pyroscope", "renderer", "ntfy", "apprise", "garage", "pgbouncer", "guacd", "ollama", "crowdsec", "meilisearch", "valkey", "openbao", "step-ca", "suricata", "zeek", "registry"}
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
		// Compose copies configs with content into the container's files,
		// and refuses to when the service is read-only.
		var doc struct {
			Services map[string]struct {
				ReadOnly bool  `yaml:"read_only"`
				Configs  []any `yaml:"configs"`
			} `yaml:"services"`
		}
		if err := yaml.Unmarshal([]byte(out), &doc); err != nil {
			t.Fatalf("%s: %v", a.ID, err)
		}
		for name, s := range doc.Services {
			if s.ReadOnly && len(s.Configs) > 0 {
				t.Errorf("%s: service %s is read-only and has configs, so Compose cannot start it", a.ID, name)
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

// Valkey keeps its data in an append-only file, requires its generated
// password, takes its memory limit from a setting, refuses writes when full
// rather than evicting rate limit keys, and keeps the password out of the
// command line.
func TestValkey(t *testing.T) {
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	v, ok := find(c, "valkey")
	if !ok {
		t.Fatal("Valkey is not in the catalog")
	}
	if !slices.Equal(v.Generated, []string{"PASSWORD"}) || v.secrets["PASSWORD"] < 16 {
		t.Fatalf("generated %v", v.Generated)
	}
	if v.Integration.State != "none" || !v.OptIn || len(v.Images) != 1 || !strings.HasPrefix(v.Images[0], "valkey/valkey:"+v.Version+"-alpine@sha256:") {
		t.Fatalf("valkey %s %v %v", v.Integration.State, v.OptIn, v.Images)
	}
	values, err := v.values(map[string]string{"MAX_MEMORY_MB": "512"})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range v.Parameters {
		if values[p.Name] == "" {
			values[p.Name] = p.Default
		}
	}
	out, err := templates.Render(v.Definition, values)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"--appendonly yes", "--maxmemory 512mb", "--maxmemory-policy noeviction", `--requirepass \"$$VALKEY_PASSWORD\"`, "VALKEY_PASSWORD: " + values["PASSWORD"], "healthcheck", "127.0.0.1:6379:6379"} {
		if !strings.Contains(out, want) {
			t.Errorf("rendered definition lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "--requirepass "+values["PASSWORD"]) {
		t.Error("the password is on the command line")
	}
	if c.Version < 9 {
		t.Errorf("catalog version %d was not raised for the retirement", c.Version)
	}
}

// The Valkey add-on is retired (Core runs its own Valkey): it stays in the
// catalog so installations made before remain manageable, but the catalog
// lists it only while one exists. No other add-on is retired.
func TestRetired(t *testing.T) {
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range c.Addons {
		if (a.Retired != "") != (a.ID == "valkey") {
			t.Errorf("%s: retired %q", a.ID, a.Retired)
		}
	}
	v, _ := find(c, "valkey")
	if v.Retired != "Built into Core" || len(v.Integration.UsedBy) != 0 {
		t.Fatalf("valkey retired %q, used by %v", v.Retired, v.Integration.UsedBy)
	}
	running := []Installation{{ID: "d1", Status: "running"}}
	if listed(v, nil) || !listed(v, running) {
		t.Error("a retired add-on is listed only while installed")
	}
	g, _ := find(c, "garage")
	if !listed(g, nil) || !listed(g, running) {
		t.Error("an add-on that is not retired is always listed")
	}
	// The view keeps the reason, so pages can mark it.
	if view := (&Module{}).view(v, running); view.Retired != v.Retired || view.Status != "running" {
		t.Fatalf("view %q %s", view.Retired, view.Status)
	}
	b := g
	b.Retired = "Built into Core"
	if err := b.check("garage"); err == nil {
		t.Error("accepted a retired add-on that Core still uses")
	}
	b.Integration = Integration{State: "none", Summary: "x"}
	b.Retired = strings.Repeat("x", 41)
	if err := b.check("garage"); err == nil {
		t.Error("accepted a long retirement reason")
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

func TestLimits(t *testing.T) {
	c, _ := Load()
	for _, a := range c.Addons {
		if a.Limits == nil {
			if a.ID != "ollama" {
				t.Errorf("%s has no limits", a.ID)
			}
			continue
		}
		values := map[string]string{"BASE_URL": "https://ntfy.example.com", "DATABASE_URL": "postgres://u:p@db:5432/wmi"}
		for _, p := range a.Parameters {
			if values[p.Name] == "" {
				values[p.Name] = p.Default
			}
		}
		out, err := templates.Render(a.Definition, values)
		if err != nil {
			t.Fatalf("%s: %v", a.ID, err)
		}
		// Every service gets the limits; CPUs stay a number.
		services := strings.Count(a.Definition, "pids_limit:")
		if services == 0 || strings.Count(out, "mem_limit: "+a.Limits.Memory) != services || strings.Count(out, "cpus: "+a.Limits.CPUs+"\n") != services {
			t.Errorf("%s: limits not applied:\n%s", a.ID, out)
		}
	}
	gw, _ := find(c, "alloy-gateway")
	for _, bad := range []map[string]string{{"MEMORY_LIMIT": "lots"}, {"CPU_LIMIT": "0"}, {"CPU_LIMIT": "x"}, {"WMI_INGEST_TOKEN": "wmi_ingest_mine"}, {"ALLOY_CONFIG": "logging {}"}} {
		if _, err := gw.values(bad); err == nil {
			t.Errorf("accepted %v", bad)
		}
	}
	if v, err := gw.values(map[string]string{"MEMORY_LIMIT": "1g", "CPU_LIMIT": "0.5"}); err != nil || v["MEMORY_LIMIT"] != "1g" {
		t.Fatalf("limits %v %v", v, err)
	}
	// Provided parameters are not shown.
	for _, p := range (&Module{}).view(gw, nil).Parameters {
		if slices.Contains(gw.Provided, p.Name) {
			t.Errorf("%s is shown", p.Name)
		}
	}
	if !slices.ContainsFunc(gw.Template().Parameters, func(p templates.Parameter) bool { return p.Name == "ALLOY_CONFIG" }) {
		t.Error("the template lost ALLOY_CONFIG")
	}
	for _, l := range []Limits{{Memory: "512", CPUs: "1", Pids: 64}, {Memory: "1g", CPUs: "100", Pids: 64}, {Memory: "1g", CPUs: "1", Pids: 1}} {
		if _, err := l.apply("services:\n  a:\n    image: x\n"); err == nil {
			t.Errorf("accepted %+v", l)
		}
	}
	own, err := (Limits{Memory: "1g", CPUs: "1", Pids: 64}).apply("services:\n  a:\n    image: x\n    mem_limit: 2g\n")
	if err != nil || !strings.Contains(own, "mem_limit: 2g") || strings.Contains(own, "MEMORY_LIMIT") {
		t.Errorf("a service's own limit: %v\n%s", err, own)
	}
}

func TestStoredValues(t *testing.T) {
	v := storedValues(`{"values":{"BIND_ADDRESS":"10.0.0.5","PORT":"8428"},"rendered":"services: {}"}`)
	if v["BIND_ADDRESS"] != "10.0.0.5" || v["PORT"] != "8428" {
		t.Fatalf("values %v", v)
	}
	urls, _ := address(v, "", Installation{}, "", "PORT")
	if urls[0] != "http://10.0.0.5:8428" {
		t.Fatalf("url %v", urls)
	}
	if len(storedValues("not json")) != 0 {
		t.Fatal("garbage")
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

// Apprise API runs with authentication, keeps its saved configurations in
// a volume and checks its health with the generated admin password.
func TestApprise(t *testing.T) {
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	a, ok := find(c, "apprise")
	if !ok {
		t.Fatal("no apprise add-on")
	}
	if a.Category != "notifications" || a.Integration.State != "available" || len(a.Integration.UsedBy) != 2 {
		t.Fatalf("apprise %s %s %v", a.Category, a.Integration.State, a.Integration.UsedBy)
	}
	if !slices.Equal(a.Generated, []string{"ADMIN_PASSWORD", "SECRET_KEY"}) {
		t.Fatalf("generated %v", a.Generated)
	}
	values, err := a.values(nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range a.Parameters {
		if values[p.Name] == "" {
			values[p.Name] = p.Default
		}
	}
	out, err := templates.Render(a.Definition, values)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Services map[string]struct {
			Environment map[string]any `yaml:"environment"`
			Ports       []string       `yaml:"ports"`
			Volumes     []string       `yaml:"volumes"`
			Healthcheck struct {
				Test []string `yaml:"test"`
			} `yaml:"healthcheck"`
		} `yaml:"services"`
		Volumes map[string]any `yaml:"volumes"`
	}
	if err := yaml.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatal(err)
	}
	s := doc.Services["apprise"]
	if s.Environment["APPRISE_AUTH_REQUIRED"] != "yes" || s.Environment["APPRISE_PASSWORD"] != values["ADMIN_PASSWORD"] || s.Environment["STRICT_MODE"] != "yes" {
		t.Errorf("environment %v", s.Environment)
	}
	if !slices.Equal(s.Ports, []string{"127.0.0.1:8000:8000"}) || !slices.Equal(s.Volumes, []string{"config:/config"}) || doc.Volumes == nil {
		t.Errorf("ports %v volumes %v", s.Ports, s.Volumes)
	}
	health := strings.Join(s.Healthcheck.Test, " ")
	if !strings.Contains(health, "wmi:"+values["ADMIN_PASSWORD"]) || !strings.HasSuffix(health, "http://127.0.0.1:8000/status") {
		t.Errorf("health check %q", health)
	}
	// The password never shows in what the catalog displays.
	for _, line := range append([]string{a.Note}, a.Connect...) {
		if strings.Contains(a.display(line), values["ADMIN_PASSWORD"]) {
			t.Errorf("%q shows the password", line)
		}
	}
}

// TestIDSAddonsConfined: the intrusion detection sensors run with the
// capabilities raw capture needs and no more: not privileged, no published
// ports, no new privileges, and host paths only in WeManageIt's own log
// and rule directories (the rule files read-only).
func TestIDSAddonsConfined(t *testing.T) {
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	allowed := map[string]string{"/var/log/wmi-suricata": "rw", "/etc/wmi-suricata": "ro", "/var/lib/wmi-suricata": "rw", "/var/log/wmi-zeek": "rw"}
	for _, a := range c.Addons {
		if a.ID != "suricata" && a.ID != "zeek" {
			continue
		}
		var doc struct {
			Services map[string]struct {
				Privileged  bool     `yaml:"privileged"`
				Ports       []any    `yaml:"ports"`
				CapAdd      []string `yaml:"cap_add"`
				CapDrop     []string `yaml:"cap_drop"`
				SecurityOpt []string `yaml:"security_opt"`
				Volumes     []string `yaml:"volumes"`
				PID         string   `yaml:"pid"`
				Devices     []any    `yaml:"devices"`
			} `yaml:"services"`
		}
		if err := yaml.Unmarshal([]byte(a.Definition), &doc); err != nil {
			t.Fatalf("%s: %v", a.ID, err)
		}
		for name, s := range doc.Services {
			if s.Privileged || len(s.Ports) > 0 || s.PID != "" || len(s.Devices) > 0 {
				t.Errorf("%s/%s: privileged, ports, pid or devices", a.ID, name)
			}
			if !slices.Equal(s.CapDrop, []string{"ALL"}) || !slices.Contains(s.SecurityOpt, "no-new-privileges:true") {
				t.Errorf("%s/%s: cap_drop %v security_opt %v", a.ID, name, s.CapDrop, s.SecurityOpt)
			}
			for _, cap := range s.CapAdd {
				if cap != "NET_ADMIN" && cap != "NET_RAW" && cap != "SYS_NICE" {
					t.Errorf("%s/%s: capability %s", a.ID, name, cap)
				}
			}
			for _, v := range s.Volumes {
				parts := strings.Split(v, ":")
				mode, ok := allowed[parts[0]]
				if !ok || (mode == "ro") != (len(parts) == 3 && parts[2] == "ro") {
					t.Errorf("%s/%s: host path %s", a.ID, name, v)
				}
			}
		}
	}
}
