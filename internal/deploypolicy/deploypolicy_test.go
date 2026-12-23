package deploypolicy

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

func check(t *testing.T, src Source, rules ...Rule) []Violation {
	t.Helper()
	items, missing, err := FromCompose(src)
	if err != nil {
		t.Fatal(err)
	}
	return Check(rules, items, missing)
}

func ruleOf(id string, values ...string) Rule {
	r := withDefaults(id, Block)
	if len(values) > 0 {
		r.Values = values
	}
	s := Set{Name: "Test", Rules: []Rule{r}}
	if err := s.Normalize(); err != nil {
		panic(err)
	}
	return s.Rules[0]
}

// Every rule against what breaks it and what does not, each a service body.
func TestComposeRules(t *testing.T) {
	limit := ruleOf("published-ports")
	limit.Max = 2
	for _, c := range []struct {
		rule  Rule
		bad   []string
		good  []string
		extra string
	}{
		{rule: ruleOf("privileged"), bad: []string{"privileged: true", `privileged: "yes"`, "privileged: ${P}"}, good: []string{"privileged: false", "privileged: ${P:-false}"}},
		{rule: ruleOf("host-network"), bad: []string{"network_mode: host", `network_mode: "${MODE:-host}"`}, good: []string{"network_mode: bridge", "networks: [front]"}},
		{rule: ruleOf("host-namespaces"), bad: []string{"pid: host", "ipc: host", "uts: host", "userns_mode: host", "cgroup: host"}, good: []string{"ipc: private", "pid: service:db"}},
		{rule: ruleOf("image-tag"), bad: []string{"image: example/app", "image: example/app:latest", "image: registry.example.com:5000/app", "image: example/app:${TAG}"},
			good: []string{"image: example/app:1.2", "image: example/app@sha256:abc", "build: .", "image: example/app:${TAG:-1.2}"}},
		{rule: ruleOf("image-digest"), bad: []string{"image: example/app:1.2"}, good: []string{"image: example/app:1.2@sha256:abc"}},
		{rule: ruleOf("registries", "registry.example.com/team", "docker.io/library"), bad: []string{"image: example/app:1", "image: registry.example.com/teams/app:1", "image: registry.example.com.example.net/team/app"},
			good: []string{"image: registry.example.com/team/app:1", "image: nginx:1", "image: docker.io/library/nginx:1"}},
		{rule: ruleOf("memory-limit"), bad: []string{"image: a", "mem_limit: 0", "deploy: {resources: {reservations: {memory: 1g}}}"}, good: []string{"mem_limit: 1g", "deploy: {resources: {limits: {memory: 512M}}}"}},
		{rule: ruleOf("cpu-limit"), bad: []string{"image: a", "cpus: 0"}, good: []string{"cpus: 0.5", `deploy: {resources: {limits: {cpus: "1"}}}`}},
		{rule: ruleOf("health-check"), bad: []string{"image: a", "healthcheck: {disable: true, test: [CMD, true]}", "healthcheck: {test: [NONE]}", "healthcheck: {interval: 5s}"},
			good: []string{"healthcheck: {test: [CMD, curl, localhost]}", "healthcheck: {test: curl localhost}"}},
		{rule: ruleOf("labels"), bad: []string{"image: a", "labels: [owner=web]", `labels: {owner: web, tier: ""}`}, good: []string{"labels: [owner=web, tier=1]", "labels: {owner: web, tier: 1}"}},
		{rule: ruleOf("mounts"), bad: []string{"volumes: [/var/run/docker.sock:/x]", "volumes: [/run/docker.sock:/x:ro]", "volumes: [/run:/x]", "volumes: [/:/host]", "volumes: [/etc/ssl:/x]",
			"volumes: [/srv/../etc:/x]", "volumes: [../../../../etc:/x]", "volumes: [{type: bind, source: /proc, target: /p}]", "volumes: ['${ROOT}:/x']", "volumes: ['${MOUNT}']", "volumes: [bound:/x]",
			"use_api_socket: true", "volumes: ['${DIR:-/etc}:/x']", "secrets: [shadow]"},
			good:  []string{"volumes: [data:/x]", "volumes: [./etc:/x]", "volumes: [/srv/app:/x]", "volumes: ['/srv/app:/x/${SUB}']", "volumes: [/x]"},
			extra: "volumes: {data: {}, bound: {driver_opts: {type: none, o: bind, device: /etc}}}\nsecrets: {shadow: {file: /etc/shadow}}\n"},
		{rule: ruleOf("devices"), bad: []string{"devices: [/dev/sda]", "gpus: all", "deploy: {resources: {reservations: {devices: [{capabilities: [gpu]}]}}}"}, good: []string{"image: a"}},
		{rule: ruleOf("capabilities"), bad: []string{"cap_add: [SYS_ADMIN]", "cap_add: [cap_net_admin]", "cap_add: [all]"}, good: []string{"cap_add: [CHOWN]"}},
		{rule: ruleOf("restart-policy"), bad: []string{"image: a", `restart: "no"`}, good: []string{"restart: always", "restart: on-failure:3", "deploy: {restart_policy: {condition: any}}"}},
		{rule: limit, bad: []string{"ports: [80, 81, 82]", `ports: ["8000-8010:8000-8010"]`, "ports: [{target: 80, published: 9000-9005}]"}, good: []string{"image: a", `ports: ["127.0.0.1:80:80/tcp", "53:53/udp"]`}},
		{rule: ruleOf("networks", "proxy"), bad: []string{"networks: [shared]", "networks: {fixed: {}}", "network_mode: container:db"}, good: []string{"image: a", "networks: [front, proxy]"},
			extra: "networks: {front: {}, shared: {external: true}, proxy: {external: true}, fixed: {name: common}}\n"},
	} {
		file := func(body string) string { return "services:\n  web:\n    " + body + "\n" + c.extra }
		for _, b := range c.bad {
			if v := check(t, Source{Files: []string{file(b)}}, c.rule); len(v) == 0 || v[0].Item != "web" || v[0].Fix == "" {
				t.Errorf("%s: %s passed: %v", c.rule.Rule, b, v)
			}
		}
		for _, g := range c.good {
			if v := check(t, Source{Files: []string{file(g)}}, c.rule); len(v) != 0 {
				t.Errorf("%s: %s refused: %v", c.rule.Rule, g, v)
			}
		}
	}
}

// Overrides, anchors, merge keys, extends and reset are read as Compose
// reads them, so a rule cannot be walked around with them.
func TestComposeMerging(t *testing.T) {
	r := ruleOf("privileged")
	for name, files := range map[string][]string{
		"override": {"services: {web: {image: a}}", "services: {web: {privileged: true}}"},
		"anchor":   {"x-base: &b {privileged: true}\nservices: {web: {<<: *b, image: a}}"},
		"merges":   {"x-a: &a {privileged: true}\nx-b: &b {image: b}\nservices: {web: {<<: [*b, *a]}}"},
		"extends":  {"services: {base: {privileged: true}, web: {extends: base}}"},
		"extends2": {"services: {base: {privileged: true}, web: {extends: {service: base}}}"},
		"document": {"services: {web: {image: a}}\n---\nservices: {web: {privileged: true}}"},
	} {
		if v := check(t, Source{Files: files, Services: []string{"web"}}, r); len(v) != 1 {
			t.Errorf("%s: %v", name, v)
		}
	}
	if v := check(t, Source{Files: []string{"services: {web: {privileged: true, cap_add: [ALL]}}", "services: {web: {privileged: !reset null, cap_add: !override [CHOWN]}}"}}, r, ruleOf("capabilities")); len(v) != 0 {
		t.Errorf("reset: %v", v)
	}
	if v := check(t, Source{Files: []string{"services: {web: {labels: [owner=a]}}", "services: {web: {labels: {tier: 1}}}"}}, ruleOf("labels")); len(v) != 0 {
		t.Errorf("labels: %v", v)
	}
	if v := check(t, Source{Files: []string{"services: {web: {privileged: true}, db: {image: a}}"}, Services: []string{"db"}}, r); len(v) != 0 {
		t.Errorf("only the chosen service is checked: %v", v)
	}
	c := ruleOf("checkable")
	for _, f := range []string{"include: [other.yaml]\nservices: {}", "services: {web: {extends: {file: x.yaml, service: y}}}"} {
		if v := check(t, Source{Files: []string{f}}, c); len(v) != 1 {
			t.Errorf("%s: %v", f, v)
		}
	}
	if v := check(t, Source{Missing: []string{"its files are kept on the server"}}, c); len(v) != 1 || v[0].Item != "" {
		t.Errorf("host files: %v", v)
	}
	// Services that extend each other end.
	check(t, Source{Files: []string{"services: {a: {extends: b}, b: {extends: a}}"}}, r)
}

// A filled-in variable decides, and never shows.
func TestVariables(t *testing.T) {
	f := []string{"services: {web: {image: '${IMAGE}', volumes: ['${DIR:-/srv}:/x']}}"}
	secret := map[string]string{"IMAGE": "example/hidden-name", "DIR": "/etc/hidden-name"}
	v := check(t, Source{Files: f, Variables: secret}, ruleOf("image-tag"), ruleOf("mounts"))
	if len(v) != 2 || strings.Contains(fmt.Sprint(v), "hidden-name") {
		t.Fatalf("%v", v)
	}
	if v := check(t, Source{Files: f, Partial: true}, ruleOf("mounts")); len(v) != 1 || !v[0].Unknown {
		t.Fatalf("a default was trusted although env files on the server may set it: %v", v)
	}
	if v := check(t, Source{Files: []string{"services: {web: {image: 'example/app:$$x'}}"}}, ruleOf("image-tag")); len(v) != 0 {
		t.Fatalf("escaped dollar: %v", v)
	}
}

func TestLimits(t *testing.T) {
	bomb := "a: &a [x,x,x,x,x,x,x,x,x,x]\n"
	for i := 'b'; i < 'k'; i++ {
		p := string(i - 1)
		bomb += fmt.Sprintf("%c: &%c [*%s,*%s,*%s,*%s,*%s,*%s,*%s,*%s,*%s,*%s]\n", i, i, p, p, p, p, p, p, p, p, p, p)
	}
	if _, _, err := FromCompose(Source{Files: []string{bomb}}); err == nil {
		t.Fatal("a file that grows without end was read")
	}
	var b strings.Builder
	b.WriteString("services:\n")
	for i := range 1000 {
		fmt.Fprintf(&b, "  s%d:\n    image: example/app:1\n    ports: ['%d:80']\n    volumes: ['/srv/%d:/data']\n    labels: [owner=a, tier=1]\n", i, 10000+i, i)
	}
	rules := []Rule{}
	for _, r := range Rules {
		if r.ID != "registries" {
			rules = append(rules, withDefaults(r.ID, Warn))
		}
	}
	start := time.Now()
	check(t, Source{Files: []string{b.String()}}, rules...)
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("a thousand services took %s", d)
	}
}

func TestCreateAndFacts(t *testing.T) {
	rules := []Rule{}
	for _, id := range []string{"privileged", "host-network", "host-namespaces", "image-tag", "memory-limit", "cpu-limit", "health-check", "labels", "mounts", "devices", "capabilities", "restart-policy", "networks"} {
		rules = append(rules, ruleOf(id))
	}
	bad := FromCreate("web", Plain(map[string]any{"Image": "example/app", "HostConfig": map[string]any{"Privileged": true, "NetworkMode": "host", "PidMode": "host", "Binds": []string{"/var/run/docker.sock:/x"},
		"CapAdd": []string{"ALL"}, "Devices": []any{map[string]any{"PathOnHost": "/dev/sda"}}}, "NetworkingConfig": map[string]any{"EndpointsConfig": map[string]any{"shared": map[string]any{}}}}))
	got := []string{}
	for _, v := range Check(rules, []Item{bad}, nil) {
		got = append(got, v.Rule)
	}
	if len(got) != len(rules) {
		t.Fatalf("create: %v", got)
	}
	good := FromCreate("web", Plain(map[string]any{"Image": "example/app:1", "Labels": map[string]string{"owner": "a", "tier": "1"}, "Healthcheck": map[string]any{"Test": []string{"CMD", "true"}},
		"HostConfig": map[string]any{"Memory": 1 << 20, "NanoCpus": 1e9, "RestartPolicy": map[string]any{"Name": "always"}, "NetworkMode": "bridge", "Binds": []string{"data:/data"}}}))
	if v := Check(rules, []Item{good}, nil); len(v) != 0 {
		t.Fatalf("create: %v", v)
	}
	// An older agent does not say what it does not know.
	old := FromFacts(map[string]any{"name": "web", "image": "example/app:1", "restart": "always", "memory": int64(5), "healthcheck": true, "labels": map[string]any{"owner": "a", "tier": "1"}})
	if v := Check(rules, []Item{old}, nil); len(v) != 0 {
		t.Fatalf("facts: %v", v)
	}
	own := FromFacts(map[string]any{"name": "web", "networks": []any{"shop_default", "shared"}, "labels": map[string]any{"com.docker.compose.project": "shop"}})
	if v := Check([]Rule{ruleOf("networks")}, []Item{own}, nil); len(v) != 1 || !strings.Contains(v[0].Message, "shared") {
		t.Fatalf("networks: %v", v)
	}
}

func TestSets(t *testing.T) {
	for _, p := range Packs() {
		s := p.Set
		b, err := s.YAML()
		if err != nil {
			t.Fatal(err)
		}
		back, err := ParseSet(b)
		if err != nil || len(back.Rules) != len(s.Rules) {
			t.Fatalf("%s: %v", p.ID, err)
		}
		if slices.ContainsFunc(s.Rules, func(r Rule) bool { return r.Mode != Warn }) {
			t.Fatalf("%s starts with more than warnings", p.ID)
		}
	}
	for _, bad := range []string{"rules: []", "rules: [{rule: nope, mode: warn}]", "rules: [{rule: privileged, mode: nope}]", "rules: [{rule: privileged, mode: warn, valuse: [a]}]",
		"rules: [{rule: registries, mode: block}]", "rules: [{rule: privileged, mode: warn}, {rule: privileged, mode: off}]", "rules: [{rule: mounts, mode: warn, values: [etc]}]", "rules: [{rule: published-ports, mode: warn, max: -1}]"} {
		if _, err := ParseSet([]byte(bad)); err == nil {
			t.Errorf("%s was accepted", bad)
		}
	}
	if !Stricter(Block, Approve) || Worst([]Violation{{Mode: Warn}, {Mode: Approve}}) != Approve {
		t.Fatal("order of modes")
	}
}
