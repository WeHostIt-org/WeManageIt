package appmanifest

import (
	"crypto/rand"
	"errors"
	"io/fs"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"wemanageit/internal/pluginkit"
	"wemanageit/internal/tenancy/workload"
)

const sample = `schemaVersion: 1
id: notes
name: Notes
version: 1.2.0
summary: Keeps notes
categories: [documents]
licence: MIT
maintainer: Example
variables:
  - {name: HTTP_PORT, label: Web Port, type: port, default: "8080"}
  - {name: DB_PASSWORD, label: Database Password, type: secret, generate: 24}
  - {name: TITLE, label: Title, default: Notes}
web: {service: app, port: 80, portVariable: HTTP_PORT}
backup: {volumes: [data]}
compose: |
  services:
    app:
      image: ghcr.io/example/notes:1.2.0
      ports: ["${HTTP_PORT}:80"]
      environment:
        TITLE: ${TITLE}
        DB_PASSWORD: ${DB_PASSWORD}
        URL: ${APP_URL}
      volumes: ["data:/data"]
  volumes:
    data:
`

func TestOfficialCatalog(t *testing.T) {
	apps, err := Official()
	if err != nil {
		t.Fatal(err)
	}
	if len(apps) != 22 {
		t.Fatalf("%d apps", len(apps))
	}
	ports := map[string]string{}
	for _, a := range apps {
		m := a.Manifest
		in, err := m.Preview()
		if err != nil {
			t.Fatalf("%s: %v", m.ID, err)
		}
		if d := in.Dangers(); len(d) != 0 {
			t.Errorf("%s asks for more than its own containers: %v", m.ID, d)
		}
		for _, i := range in.Images {
			if !i.Pinned {
				t.Errorf("%s: %s is not pinned", m.ID, i.Image)
			}
		}
		if m.Serves != nil {
			if m.Links.Source == "" || len(m.Backup.Dumps) == 0 || len(in.Ports) != 0 {
				t.Errorf("%s: a database server needs a source link, a dump and no port", m.ID)
			}
			continue
		}
		if m.Web == nil || m.Links.Source == "" || (len(m.Backup.Volumes) == 0) {
			t.Errorf("%s: needs a web address, a source link and a backup", m.ID)
			continue
		}
		p := m.variable(m.Web.PortVariable).Default
		if other := ports[p]; other != "" {
			t.Errorf("%s and %s both publish port %s by default", m.ID, other, p)
		}
		ports[p] = m.ID
		// A tenant can install every one within the workload policy.
		s, err := m.Render(m.sample())
		if err != nil {
			t.Fatal(err)
		}
		if s, err = m.Limit(s); err != nil {
			t.Fatal(err)
		}
		prepared, err := workload.PrepareCompose(7, s)
		if err == nil {
			_, err = workload.CheckCompose(7, prepared)
		}
		if err != nil {
			t.Errorf("%s inside a tenant: %v", m.ID, err)
		}
	}
	if _, found, err := Lint(OfficialFS()); err != nil || len(found) != 0 {
		t.Fatalf("lint: %v %v", found, err)
	}
}

func TestResolveAndRender(t *testing.T) {
	m, err := Parse([]byte(sample))
	if err != nil {
		t.Fatal(err)
	}
	values, generated, err := m.Resolve(map[string]string{"TITLE": "a\": $HOME ${DB_PASSWORD}"})
	if err != nil || len(values["DB_PASSWORD"]) != 48 || !slices.Equal(generated, []string{"DB_PASSWORD"}) {
		t.Fatalf("%v %v", generated, err)
	}
	again, _, _ := m.Resolve(nil)
	if again["DB_PASSWORD"] == values["DB_PASSWORD"] {
		t.Fatal("two installs share a generated secret")
	}
	values["APP_URL"] = "https://notes.example.com"
	s, err := m.Render(values)
	if err != nil {
		t.Fatal(err)
	}
	// Compose reads the value back as it was entered, naming no variable.
	if !strings.Contains(s, "$$HOME $${DB_PASSWORD}") || !strings.Contains(s, "8080:80") {
		t.Fatalf("rendered:\n%s", s)
	}
	for name, in := range map[string]map[string]string{"unknown": {"NOPE": "1"}, "port": {"HTTP_PORT": "99999"}, "two lines": {"TITLE": "a\nprivileged: true"}} {
		if _, _, err := m.Resolve(in); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

// compose puts a service's extra settings into the sample.
func compose(service, top string) string {
	return "services:\n  app:\n    image: ghcr.io/example/app:1\n" + service + top
}

func TestInspectRefuses(t *testing.T) {
	for name, c := range map[string]string{
		"build":           compose("    build: .\n", ""),
		"env file":        compose("    env_file: /etc/shadow\n", ""),
		"extends":         compose("    extends: {file: /etc/x.yml, service: a}\n", ""),
		"unknown setting": compose("    brand_new: true\n", ""),
		"top level":       compose("", "secrets:\n  a: {file: /etc/shadow}\n"),
		"include":         compose("", "include: [/etc/x.yml]\n"),
		"bind volume":     compose("", "volumes:\n  a: {driver: local, driver_opts: {type: none, o: bind, device: /}}\n"),
		"external volume": compose("", "volumes:\n  a: {external: true}\n"),
		"foreign network": compose("", "networks:\n  a: {external: true}\n"),
		"container net":   compose("    network_mode: container:other\n", ""),
		"relative bind":   compose("    volumes: ['../x:/x']\n", ""),
		"dotted bind":     compose("    volumes: ['/srv/../etc:/x']\n", ""),
		"undeclared":      compose("    volumes: ['x:/x']\n", ""),
		"port range":      compose("    ports: ['8000-8100:80']\n", ""),
		"read from host":  compose("    environment: [HOME]\n", ""),
		"reserved label":  compose("    labels: {wemanageit.web.url: 'https://evil.example.com'}\n", ""),
		"compose label":   compose("    labels: ['com.docker.compose.project=other']\n", ""),
		"anchor":          compose("    labels: &a {x: y}\n", ""),
		"tag":             compose("    ports: !reset []\n", ""),
		"twice":           compose("    user: '1'\n    user: '0'\n", ""),
		"merge":           compose("    <<: {privileged: true}\n", ""),
		"merged service":  compose("    volumes: [{type: tmpfs, target: /x, <<: {type: bind, source: /etc}}]\n", ""),
		"merged devices":  "x-a: {}\nservices:\n  app: {image: a, <<: {devices: [/dev/sda]}}\n",
		"deploy":          compose("    deploy: {placement: {constraints: []}}\n", ""),
	} {
		if _, err := Inspect(c); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

func TestInspectWarns(t *testing.T) {
	for want, c := range map[string]string{
		"privileged/app":                           "    privileged: true\n",
		"host-network/app":                         "    network_mode: host\n",
		"host-namespace/app/pid":                   "    pid: host\n",
		"capability/app/SYS_ADMIN":                 "    cap_add: [SYS_ADMIN]\n",
		"device/app/\u002fdev/kvm":                 "    devices: [/dev/kvm]\n",
		"host-control/app//var/run/docker.sock:ro": "    volumes: ['/var/run/docker.sock:/var/run/docker.sock:ro']\n",
		"host-control/app//:rw":                    "    volumes: [{type: bind, source: /, target: /host}]\n",
		"host-path/app//srv/media:rw":              "    volumes: [{type: volume, source: /srv/media, target: /media}]\n",
		"security-option/app/seccomp:unconfined":   "    security_opt: ['seccomp=unconfined']\n",
		"proxy-labels/app/" + fingerprint([]string{"traefik.enable=true"}): "    labels: {traefik.enable: 'true'}\n",
		"devices/app/" + fingerprint([]string{"[{driver: nvidia}]"}):       "    deploy: {resources: {reservations: {devices: [{driver: nvidia}]}}}\n",
	} {
		in, err := Inspect(compose(c, ""))
		if err != nil {
			t.Errorf("%s: %v", want, err)
			continue
		}
		d := in.Dangers()
		if len(d) != 1 || d[0].ID != want {
			t.Errorf("%s: got %v", want, d)
			continue
		}
		if len(in.Unaccepted(nil)) != 1 || len(in.Unaccepted([]string{want})) != 0 {
			t.Errorf("%s: acceptance", want)
		}
	}
	in, err := Inspect("services:\n  a: {image: example/app}\n  b: {image: 'example/app:2'}\n")
	if err != nil || len(in.Risks) != 2 || in.Risks[0].Code != "image-floating" || in.Risks[1].Code != "image-unpinned" {
		t.Fatalf("%v %v", in.Risks, err)
	}
}

// TestRiskContent: an acceptance covers what was shown and nothing else, so
// another label, another value, or a mount that may now be written to is
// another risk.
func TestRiskContent(t *testing.T) {
	dangers := func(c string) []Risk {
		t.Helper()
		in, err := Inspect(compose(c, ""))
		if err != nil {
			t.Fatal(err)
		}
		return in.Dangers()
	}
	rule := func(host string) string {
		return "    labels: {traefik.enable: 'true', traefik.http.routers.a.rule: 'Host(`" + host + "`)', other: x}\n"
	}
	first := dangers(rule("a.example.com"))
	if len(first) != 1 || !slices.Equal(first[0].Items, []string{"traefik.enable=true", "traefik.http.routers.a.rule=Host(`a.example.com`)"}) || !strings.Contains(first[0].Detail, "a.example.com") {
		t.Fatalf("not every label is listed: %+v", first)
	}
	if in, _ := Inspect(compose(rule("b.example.com"), "")); len(in.Unaccepted(ids(first))) != 1 || !slices.Equal(in.Hosts, []string{"b.example.com"}) {
		t.Fatalf("another host name was already accepted: %+v", in)
	}
	list := dangers("    labels: ['traefik.http.routers.a.rule=Host(`a.example.com`)', 'other=y', 'traefik.enable=true']\n")
	if list[0].ID != first[0].ID {
		t.Fatal("the same labels written as a list are another risk")
	}
	for name, pair := range map[string][2]string{
		"mount mode": {"    volumes: ['/srv/a:/a:ro']\n", "    volumes: ['/srv/a:/a']\n"},
		"long mount": {"    volumes: [{type: bind, source: /etc, target: /a, read_only: true}]\n", "    volumes: [{type: bind, source: /etc, target: /a}]\n"},
		"tool label": {"    labels: {com.centurylinklabs.watchtower.enable: 'false'}\n", "    labels: {com.centurylinklabs.watchtower.enable: 'true'}\n"},
		"sysctl":     {"    sysctls: {net.core.somaxconn: 1024}\n", "    sysctls: {net.core.somaxconn: 1}\n"},
		"devices":    {"    deploy: {resources: {reservations: {devices: [{driver: nvidia, count: 1}]}}}\n", "    deploy: {resources: {reservations: {devices: [{driver: nvidia, count: all}]}}}\n"},
	} {
		if a, b := dangers(pair[0]), dangers(pair[1]); len(a) != 1 || len(b) != 1 || a[0].ID == b[0].ID {
			t.Errorf("%s: %v and %v", name, a, b)
		}
	}
	if _, err := Parse([]byte(strings.Replace(sample, "    app:\n", "    app:\n      labels: {traefik.http.middlewares.a.basicauth.users: \"${DB_PASSWORD}\"}\n", 1))); err == nil || !strings.Contains(err.Error(), "labels are shown") {
		t.Fatalf("a secret in a label: %v", err)
	}
}

func ids(list []Risk) []string {
	out := []string{}
	for _, r := range list {
		out = append(out, r.ID)
	}
	return out
}

func TestProxyHosts(t *testing.T) {
	got := ProxyHosts(map[string]string{"traefik.http.routers.a.rule": "Host(`A.example.com`, `b.example.com.`) || HostRegexp(`^x.+$`) && PathPrefix(`/p`)", "traefik.tcp.routers.b.rule": "HostSNI(`c.example.com`)",
		"caddy": "https://d.example.com:443/x, e.example.com", "caddy_1": "f.example.com", "caddy.reverse_proxy": "{{upstreams 80}}", "pangolin.public-resources.a.full-domain": "g.example.com", "other": "Host(`no.example.com`)"})
	if !slices.Equal(got, []string{"^x.+$", "a.example.com", "b.example.com", "c.example.com", "d.example.com", "e.example.com", "f.example.com", "g.example.com"}) {
		t.Fatal(got)
	}
}

// TestMergeKeys: devices behind a merge key are refused for the merge key
// itself, in a manifest too, so no check depends on seeing through it.
func TestMergeKeys(t *testing.T) {
	hidden := "services:\n  app:\n    image: example/app:1\n    deploy:\n      resources:\n        reservations:\n          <<: {devices: [{driver: nvidia, capabilities: [gpu]}]}\n"
	if _, err := Inspect(hidden); err == nil || !strings.Contains(err.Error(), "merge keys") {
		t.Fatalf("inspect: %v", err)
	}
	if _, err := Parse([]byte(strings.Replace(sample, "    app:\n", "    app:\n      <<: {privileged: true}\n", 1))); err == nil || !strings.Contains(err.Error(), "merge keys") {
		t.Fatalf("parse: %v", err)
	}
}

func TestControlPaths(t *testing.T) {
	for p, want := range map[string]bool{"/": true, "/etc": true, "/etc/cron.d": true, "/root/.ssh": true, "/var": true, "/var/lib": true, "/var/lib/docker/volumes": true, "/var/run/x": true, "/run/user/0": true,
		"/proc/sys": true, "/sys/fs/cgroup": true, "/dev/shm": true, "/boot/efi": true, "/srv/docker.sock": true, "/srv/media": false, "/etcetera": false, "/home/a": false, "/var/lib/app": false} {
		in, err := Inspect(compose("    volumes: ['"+p+":/x:ro']\n", ""))
		if err != nil || len(in.Dangers()) != 1 {
			t.Errorf("%s: %v %v", p, in.Risks, err)
			continue
		}
		if got := in.Dangers()[0].Code == "host-control"; got != want {
			t.Errorf("%s: %s", p, in.Dangers()[0].Code)
		}
	}
}

func TestLimit(t *testing.T) {
	m, err := Parse([]byte(sample))
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		service string
		want    []string
	}{
		"none":         {"", []string{"mem_limit: 512m", "cpus: 1", "pids_limit: 512"}},
		"replicas":     {"    deploy: {replicas: 2}\n", []string{"mem_limit: 512m", "cpus: 1"}},
		"reservations": {"    deploy: {resources: {reservations: {memory: 64M}}}\n", []string{"mem_limit: 512m", "cpus: 1"}},
		"one limit":    {"    deploy: {resources: {limits: {memory: 64M}}}\n", []string{"memory: 64M", "cpus: 1"}},
		"own":          {"    mem_limit: 64m\n    cpus: 0.5\n    pids_limit: 20\n", []string{"mem_limit: 64m", "cpus: 0.5", "pids_limit: 20"}},
		"unlimited":    {"    mem_limit: 0\n    cpus: '0'\n    pids_limit: -1\n", []string{"mem_limit: 512m", "cpus: 1", "pids_limit: 512"}},
		"inner zero":   {"    deploy: {resources: {limits: {memory: '0'}}}\n", []string{"mem_limit: 512m"}},
	} {
		s, err := m.Limit(compose(c.service, ""))
		if err != nil {
			t.Fatal(err)
		}
		for _, w := range c.want {
			if !strings.Contains(s, w) {
				t.Errorf("%s: no %s in\n%s", name, w, s)
			}
		}
		if strings.Contains(s, "limits: {memory: 64M") && strings.Contains(s, "mem_limit") {
			t.Errorf("%s: two memory limits\n%s", name, s)
		}
	}
}

func TestParseRefuses(t *testing.T) {
	change := func(from, to string) string {
		if !strings.Contains(sample, from) {
			t.Fatalf("sample has no %q", from)
		}
		return strings.Replace(sample, from, to, 1)
	}
	for name, c := range map[string]string{
		"unknown field":    sample + "hooks: [rm -rf /]\n",
		"second document":  sample + "---\nid: other\n",
		"later schema":     change("schemaVersion: 1", "schemaVersion: 2"),
		"id":               change("id: notes", "id: ../notes"),
		"secret default":   change("type: secret, generate: 24", "type: secret, default: hunter2"),
		"literal secret":   change("DB_PASSWORD: ${DB_PASSWORD}", "DB_PASSWORD: ${DB_PASSWORD}\n        API_TOKEN: abc123"),
		"script icon":      change("licence: MIT", "licence: MIT\nicon: 'javascript:alert(1)'"),
		"http icon":        change("licence: MIT", "licence: MIT\nicon: http://example.com/i.png"),
		"link credentials": change("licence: MIT", "licence: MIT\nlinks: {website: 'https://a:b@example.com'}"),
		"missing variable": change("URL: ${APP_URL}", "URL: ${NOT_THERE}"),
		"bare dollar":      change("URL: ${APP_URL}", "URL: $HOME"),
		"other service":    change("service: app, port", "service: web, port"),
		"backup volume":    change("volumes: [data]}", "volumes: [other]}"),
		"category":         change("[documents]", "[warez]"),
		"reserved name":    change("name: TITLE", "name: DOCKER_HOST"),
	} {
		if _, err := Parse([]byte(c)); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	if _, err := Parse([]byte(sample + "#" + strings.Repeat("x", MaxManifest))); err == nil {
		t.Error("an oversized manifest was accepted")
	}
}

func TestCatalogSignature(t *testing.T) {
	dir := fstest.MapFS{"apps/notes/app.yaml": {Data: []byte(sample)}, "apps/bad/app.yaml": {Data: []byte("id: bad\n")}}
	entries, found, err := Lint(dir)
	if err != nil || len(entries) != 1 || !slices.ContainsFunc(found, func(f Finding) bool { return f.Level == "error" && strings.Contains(f.Path, "bad") }) {
		t.Fatalf("%v %v %v", entries, found, err)
	}
	index, err := BuildIndex("Example Apps", 3, time.Now(), entries)
	if err != nil {
		t.Fatal(err)
	}
	public, private, _ := pluginkit.GenerateKey(rand.Reader)
	other, _, _ := pluginkit.GenerateKey(rand.Reader)
	signature, err := pluginkit.Sign(index, private)
	if err != nil {
		t.Fatal(err)
	}
	// A signed index without a serial could be an old one served again.
	bare := []byte("schemaVersion: 1\nname: x\napps: [{id: notes, path: apps/notes/app.yaml, sha256: " + Digest([]byte(sample)) + "}]\n")
	bareSignature, _ := pluginkit.Sign(bare, private)
	if _, _, _, err := Load(func(name string, _ int64) ([]byte, error) {
		return map[string][]byte{IndexFile: bare, SignatureFile: []byte(bareSignature), "apps/notes/app.yaml": []byte(sample)}[name], nil
	}, public); err == nil || !strings.Contains(err.Error(), "no serial") {
		t.Fatalf("a signed index without a serial: %v", err)
	}
	if _, err := BuildIndex("x", 4, time.Now().Add(48*time.Hour), entries); err == nil {
		t.Fatal("a date in the future was accepted")
	}
	files := map[string][]byte{IndexFile: index, SignatureFile: []byte(signature), "apps/notes/app.yaml": []byte(sample)}
	get := func(name string, _ int64) ([]byte, error) {
		if b, ok := files[name]; ok {
			return b, nil
		}
		return nil, fs.ErrNotExist
	}
	if _, apps, skipped, err := Load(get, public); err != nil || len(apps) != 1 || len(skipped) != 0 {
		t.Fatalf("%v %v", skipped, err)
	}
	if _, _, _, err := Load(get, other); err == nil {
		t.Fatal("another key's signature was accepted")
	}
	// A manifest changed after signing is left out.
	files["apps/notes/app.yaml"] = []byte(strings.Replace(sample, "1.2.0", "6.6.6", 1))
	if _, apps, skipped, err := Load(get, public); err != nil || len(apps) != 0 || len(skipped) != 1 {
		t.Fatalf("changed manifest: %v %v %v", apps, skipped, err)
	}
	files[IndexFile] = append(index, '\n')
	if _, _, _, err := Load(get, public); err == nil {
		t.Fatal("a changed index was accepted")
	}
	delete(files, SignatureFile)
	if _, _, _, err := Load(get, public); err == nil {
		t.Fatal("an unsigned catalog was accepted for a source with a key")
	}
	if _, err := ParseIndex([]byte("schemaVersion: 1\nname: x\napps: [{id: a, path: ../../etc/passwd, sha256: " + strings.Repeat("0", 64) + "}]\n")); err == nil {
		t.Fatal("a path outside the catalog was accepted")
	}
}

func TestLabelAndJoin(t *testing.T) {
	s, err := Label("services:\n  app: {image: a, labels: [x=y]}\n  db: {image: b}\n", "app", map[string]string{"a": "Host(`$x`)"})
	if err == nil {
		s, err = Join(s, "app", "proxy")
	}
	if err != nil || !strings.Contains(s, "a=Host(`$$x`)") || !strings.Contains(s, "external: true") || strings.Count(s, "wmi-proxy") != 2 {
		t.Fatalf("%v\n%s", err, s)
	}
	if _, err := Join(s, "app", "x: y"); err == nil {
		t.Fatal("a bad network name was accepted")
	}
}

func TestCompare(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want int
	}{{"1.10.0", "1.9.9", 1}, {"v2.0", "2.0.0", 0}, {"1.0.0-rc1", "1.0.0", -1}, {"2026-07-14b", "2026-07-14a", 1}, {"1.0+a", "1.0+b", 0}, {"10", "9.9", 1}} {
		if got := Compare(c.a, c.b); got != c.want {
			t.Errorf("%s and %s: %d", c.a, c.b, got)
		}
	}
	m := Manifest{Version: "3.0", Upgrade: Upgrade{Notes: []UpgradeNote{{Version: "3.0"}, {Version: "2.0"}, {Version: "1.0"}}}}
	if n := m.Passed("1.0"); len(n) != 2 || n[0].Version != "2.0" {
		t.Fatalf("%v", n)
	}
}

func TestImporters(t *testing.T) {
	one := func(format, main, compose string) (Imported, *Manifest) {
		t.Helper()
		list, _, err := Import(format, main, compose)
		if err != nil || len(list) != 1 {
			t.Fatalf("%s: %v %v", format, list, err)
		}
		m, err := Parse([]byte(list[0].Manifest))
		if err != nil {
			t.Fatalf("%s: %v\n%s", format, err, list[0].Manifest)
		}
		return list[0], m
	}
	lost := func(i Imported, state, what string) bool {
		return slices.ContainsFunc(i.Report, func(r ReportItem) bool { return r.State == state && strings.Contains(r.What+" "+r.Detail, what) })
	}

	_, m := one("portainer", `{"version":"3","templates":[{"id":1,"type":1,"title":"Example Notes","description":"Notes","categories":["productivity"],"image":"example/notes:1.0",
 "ports":["8080:80/tcp"],"volumes":[{"container":"/data"},{"container":"/var/run/docker.sock","bind":"/var/run/docker.sock"}],"env":[{"name":"ADMIN_PASSWORD","label":"Password"},{"name":"LANG","default":"en"}]}]}`, "")
	in, _ := m.Preview()
	if m.Web == nil || m.variable("HTTP_PORT").Default != "8080" || m.variable("ADMIN_PASSWORD").Type != "secret" || len(in.Dangers()) != 1 || in.Dangers()[0].Code != "host-control" {
		t.Fatalf("portainer: %+v %v", m, in.Risks)
	}
	if _, skipped, err := Import("portainer", `{"version":"3","templates":[{"type":3,"title":"Stack","repository":{"url":"https://example.com"}}]}`, ""); err != nil || len(skipped) != 1 {
		t.Fatalf("stack template: %v %v", skipped, err)
	}

	i, m := one("casaos", `name: notes
services:
  notes:
    image: example/notes:2.1.0
    container_name: notes
    deploy: {resources: {reservations: {memory: 128M}}}
    environment: {PUID: $PUID, TITLE: Example}
    ports: [{target: 3000, published: "3030", protocol: tcp}, {target: 22, published: "222"}]
    volumes: [{type: bind, source: /DATA/AppData/$AppID/config, target: /config}]
x-casaos:
  main: notes
  port_map: "3030"
  category: Productivity
  title: {en_us: Notes}
  tagline: {en_US: Keeps notes}
`, "")
	if m.Version != "2.1.0" || m.Web == nil || m.Web.Port != 3000 || !slices.Equal(m.Backup.Volumes, []string{"config"}) || !lost(i, "changed", "/config") {
		t.Fatalf("casaos: %+v %v", m, i.Report)
	}

	i, m = one("runtipi", `{"id":"notes","name":"Notes","version":"1.4","port":8200,"short_desc":"Keeps notes","categories":["utilities"],
 "form_fields":[{"type":"random","label":"Key","env_variable":"NOTES_KEY"},{"type":"password","label":"Password","required":true,"env_variable":"NOTES_ADMIN_PASSWORD"}]}`,
		`{"schemaVersion":2,"services":[{"name":"notes","image":"example/notes:1.4","isMain":true,"internalPort":80,"environment":[{"key":"NOTES_KEY","value":"${NOTES_KEY}"},{"key":"PASS","value":"${NOTES_ADMIN_PASSWORD}"},{"key":"HOST","value":"${APP_DOMAIN}"},{"key":"DB_PASSWORD","value":"tipi"}],
 "dependsOn":["notes-db"],"volumes":[{"hostPath":"${APP_DATA_DIR}/data/notes","containerPath":"/data"}]},{"name":"notes-db","image":"postgres:16","environment":[{"key":"POSTGRES_PASSWORD","value":"tipi"}]}]}`)
	if m.Web == nil || m.variable("HTTP_PORT").Default != "8200" || m.variable("NOTES_KEY").Generate != 32 || strings.Contains(m.Compose, "tipi") || !lost(i, "changed", "fixed value") {
		t.Fatalf("runtipi:\n%s\n%v", m.Compose, i.Report)
	}

	i, m = one("umbrel", `{manifestVersion: 1, id: notes, name: Notes, version: "3.0", tagline: Keeps notes, category: files, port: 4000, dependencies: [other]}`,
		`version: "3.7"
services:
  app_proxy:
    environment: {APP_HOST: notes_web_1, APP_PORT: 3000}
  web:
    image: example/notes:3.0
    environment: ["DB=notes_db_1", "ADMIN_PASSWORD=${APP_PASSWORD}"]
    volumes: ["${APP_DATA_DIR}/data/files:/files", "${APP_DATA_DIR}/hooks/start.sh:/start.sh:ro"]
    depends_on: [db]
  db: {image: "example/db:1"}
`)
	if m.Web == nil || m.Web.Service != "web" || m.Web.Port != 3000 || !strings.Contains(m.Compose, "DB: db") || !lost(i, "lost", "start.sh") || !lost(i, "lost", "other") || !lost(i, "changed", "Sign-In") {
		t.Fatalf("umbrel:\n%s\n%v", m.Compose, i.Report)
	}

	for _, f := range []string{"portainer", "casaos", "runtipi", "umbrel", "other"} {
		if _, _, err := Import(f, "services: {}", "a: b"); err == nil {
			t.Errorf("%s accepted another file", f)
		}
	}
	var p Problems
	if _, err := Parse([]byte("schemaVersion: 1\n")); !errors.As(err, &p) || len(p) < 5 {
		t.Fatalf("problems: %v", err)
	}
}
