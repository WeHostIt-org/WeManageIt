package inventory

import (
	"context"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestNormalize(t *testing.T) {
	cases := []struct{ scheme, in, want string }{
		{"mac", "BC-24-11-AA-BB-CC", "bc:24:11:aa:bb:cc"},
		{"mac", "00:00:00:00:00:00", ""},
		{"smbios-uuid", "4C4C4544-0035-3010-8052-B4C04F4E4C32", "4c4c4544003530108052b4c04f4e4c32"},
		{"smbios-uuid", "00000000-0000-0000-0000-000000000000", ""},
		{"smbios-uuid", "FFFFFFFF-FFFF-FFFF-FFFF-FFFFFFFFFFFF", ""},
		{"fqdn", "Shop.Example.COM.", "shop.example.com"},
		{"ip", "127.0.0.1", ""},
		{"ip", "::ffff:10.0.0.5", "10.0.0.5"},
		{"serial", "To Be Filled By O.E.M.", ""},
		{"serial", "abc123", "ABC123"},
		{"nfs-export", "NAS:/mnt/tank//data/", "nas:/mnt/tank/data"},
		{"s3-bucket", "https://s3.eu-west-1.amazonaws.com:443/backups", "s3.amazonaws.com/backups"},
		{"s3-endpoint", "HTTPS://Minio.lan:443", "minio.lan"},
	}
	for _, c := range cases {
		if got := normalize(c.scheme, c.in); got != c.want {
			t.Errorf("normalize(%s, %q) = %q, want %q", c.scheme, c.in, got, c.want)
		}
	}
	if strengthOf("cloud-instance:aws") != 3 || strengthOf("mac") != 2 || strengthOf("hostname") != 1 || mergeable("vlan") {
		t.Fatal("strengths")
	}
}

func TestFingerprintIgnoresVolatileFacts(t *testing.T) {
	a := Asset{Key: "container:e/web", Kind: "container", Name: "web", Facts: map[string]any{"image": "nginx:1", "status": "Up 2 hours"}}
	b := a
	b.Facts = map[string]any{"image": "nginx:1", "status": "Up 3 hours"}
	if string(fingerprint(a)) != string(fingerprint(b)) {
		t.Fatal("a volatile fact changed the fingerprint")
	}
	b.Facts = map[string]any{"image": "nginx:2", "status": "Up 3 hours"}
	if string(fingerprint(a)) == string(fingerprint(b)) {
		t.Fatal("a tracked fact did not change the fingerprint")
	}
	diff := factDiff(a.Facts, b.Facts)
	if _, ok := diff["status"]; ok || len(diff) != 1 {
		t.Fatalf("diff %v", diff)
	}
	if d := redactDiff(map[string]any{"dbPassword": []any{"a", "b"}, "image": 1}); d["dbPassword"] != "[REDACTED]" || d["image"] != 1 {
		t.Fatalf("redaction %v", d)
	}
}

func TestComposeParsing(t *testing.T) {
	var file composeFile
	src := `services:
  web:
    image: registry.example.com:5000/shop/web:1
    depends_on: [db, cache]
    environment:
      DB_HOST: db
      CACHE_URL: redis://cache:6379/0
      DB_PASSWORD: supersecret
      API_TOKEN_URL: https://token.example.com
      OTHER: db
  db:
    image: postgres:18
    depends_on:
      cache:
        condition: service_started
  cache:
    image: redis
`
	if err := yaml.Unmarshal([]byte(src), &file); err != nil {
		t.Fatal(err)
	}
	if d := dependsOn(file.Services["web"].DependsOn); !slices.Equal(d, []string{"db", "cache"}) {
		t.Fatalf("list depends_on %v", d)
	}
	if d := dependsOn(file.Services["db"].DependsOn); !slices.Equal(d, []string{"cache"}) {
		t.Fatalf("map depends_on %v", d)
	}
	hosts := envHosts(file.Services["web"].Environment)
	if hosts["DB_HOST"] != (address{"db", 0}) || hosts["CACHE_URL"] != (address{"cache", 6379}) {
		t.Fatalf("hosts %v", hosts)
	}
	// Secret-looking names are never read, and names without an address
	// suffix are ignored.
	if _, ok := hosts["DB_PASSWORD"]; ok {
		t.Fatal("read a password")
	}
	if _, ok := hosts["API_TOKEN_URL"]; ok {
		t.Fatal("read a token variable")
	}
	if _, ok := hosts["OTHER"]; ok {
		t.Fatal("read a variable without an address suffix")
	}
	if imageRegistry("registry.example.com:5000/shop/web:1") != "registry.example.com:5000" || imageRegistry("postgres:18") != "" || imageRegistry("library/nginx") != "" {
		t.Fatal("registry")
	}
}

func TestBackupLocations(t *testing.T) {
	for raw, want := range map[string][2]string{
		"s3:https://minio.lan:9000/backups/core": {"minio.lan", "backups"},
		"s3:s3.amazonaws.com/acme-backups":       {"s3.amazonaws.com", "acme-backups"},
		"s3://acme":                              {"s3.amazonaws.com", "acme"},
	} {
		ep, bucket, ok := s3Location(raw)
		if !ok || ep != want[0] || bucket != want[1] {
			t.Errorf("s3Location(%q) = %q %q %v", raw, ep, bucket, ok)
		}
	}
	if _, _, ok := s3Location("sftp:backup@host:/srv"); ok {
		t.Fatal("sftp read as S3")
	}
	if v := policyVolumes([]byte(`{"sources":[{"type":"volume","volume":"shop_data"},{"volumes":["a","/host/path"]}]}`)); !slices.Equal(v, []string{"a", "shop_data"}) {
		t.Fatalf("volumes %v", v)
	}
	if h := connHost([]byte(`{"host":"db.internal","password":"s3cret"}`)); h != "db.internal" {
		t.Fatalf("connHost %q", h)
	}
	if h := connHost([]byte(`{"url":"postgres://user:pw@pg.example.com:5432/app?sslmode=require"}`)); h != "pg.example.com" {
		t.Fatalf("connHost url %q", h)
	}
	if h := connHost([]byte(`{"password":"x"}`)); h != "" {
		t.Fatal("connHost without a host")
	}
	if u := stripURL("https://user:pw@git.example.com/repo.git?token=abc#x"); u != "https://git.example.com/repo.git" {
		t.Fatalf("stripURL %q", u)
	}
}

// graphOf builds a snapshot from edges written as "from type to".
func graphOf(kinds map[string]string, edges ...string) *snapshot {
	s := &snapshot{nodes: map[string]*node{}, byKey: map[string]string{}, out: map[string][]link{}, in: map[string][]link{}, attrs: map[string]attrs{},
		effCrit: map[string]int{}, effCritFrom: map[string]string{}, effOwner: map[string]string{}, effProject: map[string]string{}}
	for id, kind := range kinds {
		s.nodes[id] = &node{id: id, key: kind + ":" + id, kind: kind, name: id, facts: map[string]any{}, permKind: "manual"}
		s.byKey[kind+":"+id] = id
	}
	for i, e := range edges {
		f := strings.Fields(e)
		id := "e" + itoa(i)
		s.out[f[0]] = append(s.out[f[0]], link{id, f[2], f[1], "", Discovered, ""})
		s.in[f[2]] = append(s.in[f[2]], link{id, f[0], f[1], "", Discovered, ""})
	}
	return s
}

func estate() *snapshot {
	return graphOf(map[string]string{"srv": "server", "web": "container", "db": "container", "stack": "stack", "svc": "service", "dom": "domain",
		"mon": "uptime-monitor", "pol": "backup-policy", "vol": "volume", "api": "external", "other": "container"},
		"web runs-on srv", "db runs-on srv", "web part-of stack", "db part-of stack", "stack runs-on srv", "stack part-of svc",
		"dom routes-to web", "web depends-on api", "db stores-on vol", "vol runs-on srv", "srv backed-up-by pol", "web monitored-by mon",
		"other depends-on dom")
}

func TestEffectiveCriticality(t *testing.T) {
	s := estate()
	s.attrs["svc"] = attrs{criticality: 1, owner: "team-shop", project: "p-shop"}
	s.attrs["dom"] = attrs{criticality: 2}
	s.effective()
	// Parts of a critical service are critical, and so is what they run
	// on, store on and depend on.
	for _, id := range []string{"stack", "web", "db", "srv", "vol", "api"} {
		if s.effCrit[id] != 1 {
			t.Errorf("%s effective %d", id, s.effCrit[id])
		}
	}
	if s.effCritFrom["srv"] != "svc" {
		t.Fatalf("criticality of srv comes from %q", s.effCritFrom["srv"])
	}
	if s.effCrit["dom"] != 2 || s.effCrit["other"] != 0 {
		t.Fatalf("dom %d other %d", s.effCrit["dom"], s.effCrit["other"])
	}
	// Owners and projects come down part-of.
	if s.effOwner["web"] != "team-shop" || s.effProject["db"] != "p-shop" || s.effOwner["srv"] != "" {
		t.Fatalf("owner %q project %q server owner %q", s.effOwner["web"], s.effProject["db"], s.effOwner["srv"])
	}
}

func TestImpactWalk(t *testing.T) {
	s := estate()
	s.attrs["svc"] = attrs{criticality: 1}
	s.effective()
	m := &Module{}
	imp, err := m.computeImpact(context.Background(), s, []string{"server:srv"}, "reboot", nil)
	if err != nil {
		t.Fatal(err)
	}
	names := func(items []ImpactItem) []string {
		out := []string{}
		for _, i := range items {
			out = append(out, i.Name)
		}
		slices.Sort(out)
		return out
	}
	if got := names(imp.Down); !slices.Equal(got, []string{"db", "dom", "stack", "vol", "web"}) {
		t.Fatalf("down %v", got)
	}
	// What depends on a down asset is at risk, one level only.
	if got := names(imp.AtRisk); !slices.Equal(got, []string{"other"}) {
		t.Fatalf("at risk %v", got)
	}
	if got := names(imp.WillAlert); !slices.Equal(got, []string{"mon"}) {
		t.Fatalf("will alert %v", got)
	}
	if got := names(imp.Unprotected); !slices.Equal(got, []string{"pol"}) {
		t.Fatalf("unprotected %v", got)
	}
	if imp.Highest != 1 || imp.Hidden != 0 {
		t.Fatalf("highest %d hidden %d", imp.Highest, imp.Hidden)
	}
	// An upgrade interrupts rather than stops.
	imp, _ = m.computeImpact(context.Background(), s, []string{"srv"}, "upgrade", nil)
	if len(imp.Down) != 0 || len(imp.Interrupted) != 5 {
		t.Fatalf("upgrade down %d interrupted %d", len(imp.Down), len(imp.Interrupted))
	}
	// Assets the person may not read are counted, never named.
	vis := &visibility{ids: map[string]bool{"srv": true, "web": true}}
	imp, _ = m.computeImpact(context.Background(), s, []string{"srv"}, "reboot", vis)
	for _, list := range [][]ImpactItem{imp.Down, imp.AtRisk, imp.WillAlert, imp.Unprotected} {
		for _, i := range list {
			if i.Name != "web" {
				t.Fatalf("named a hidden asset: %s", i.Name)
			}
		}
	}
	if imp.Hidden != 7 {
		t.Fatalf("hidden %d", imp.Hidden)
	}
	if _, err := m.computeImpact(context.Background(), s, []string{"srv"}, "explode", nil); err == nil {
		t.Fatal("accepted an unknown operation")
	}
}

// A Stack's service and its containers, and a found database named after
// its container, are one affected thing each.
func TestImpactCountsEachThingOnce(t *testing.T) {
	s := graphOf(map[string]string{"srv": "server", "stack": "stack", "s-web": "stack-service", "s-db": "stack-service", "s-off": "stack-service",
		"web-1": "container", "web-2": "container", "db-1": "container", "found": "database", "ledger": "database"},
		"stack runs-on srv", "s-web part-of stack", "s-db part-of stack", "s-off part-of stack",
		"web-1 part-of stack", "web-2 part-of stack", "db-1 part-of stack", "web-1 part-of s-web", "web-2 part-of s-web", "db-1 part-of s-db",
		"found runs-on db-1", "found part-of stack", "ledger runs-on db-1")
	s.nodes["found"].name = "db-1"
	s.attrs["s-db"] = attrs{criticality: 1}
	s.effective()
	run := func(target string, vis *visibility) (Impact, []string) {
		t.Helper()
		imp, err := (&Module{}).computeImpact(context.Background(), s, []string{target}, "upgrade", vis)
		if err != nil {
			t.Fatal(err)
		}
		ids := []string{}
		for _, i := range imp.Interrupted {
			ids = append(ids, i.ID)
			if i.ID == "db-1" && i.Criticality != 1 {
				t.Fatalf("db-1 lost its criticality: %+v", i)
			}
		}
		slices.Sort(ids)
		return imp, ids
	}
	// A service without containers and a database with a name of its own stay.
	if imp, ids := run("stack", nil); !slices.Equal(ids, []string{"db-1", "ledger", "s-off", "web-1", "web-2"}) || imp.Highest != 1 {
		t.Fatalf("interrupted %v, highest %d", ids, imp.Highest)
	}
	// The database of the container acted on is the target itself.
	if _, ids := run("db-1", nil); !slices.Equal(ids, []string{"ledger"}) {
		t.Fatalf("interrupted %v", ids)
	}
	// Someone who may read the Stack and not the Server's containers sees
	// the services; their containers are not counted again as hidden.
	vis := &visibility{ids: map[string]bool{"stack": true, "s-web": true, "s-db": true, "s-off": true}}
	if imp, ids := run("stack", vis); !slices.Equal(ids, []string{"s-db", "s-off", "s-web"}) || imp.Hidden != 1 {
		t.Fatalf("interrupted %v, hidden %d", ids, imp.Hidden)
	}
	// Nor is a hidden thing counted twice.
	vis = &visibility{ids: map[string]bool{"stack": true}}
	if imp, ids := run("stack", vis); len(ids) != 0 || imp.Hidden != 5 {
		t.Fatalf("interrupted %v, hidden %d", ids, imp.Hidden)
	}
}

func TestImpactRedundancy(t *testing.T) {
	s := graphOf(map[string]string{"node": "k8s-node", "c": "cluster", "ns": "k8s-namespace", "rep": "k8s-object", "single": "k8s-object"},
		"node part-of c", "ns part-of c", "rep part-of ns", "single part-of ns")
	s.nodes["rep"].facts = map[string]any{"replicas": 3, "readyReplicas": 3}
	s.nodes["single"].facts = map[string]any{"replicas": 1, "readyReplicas": 1}
	s.effective()
	imp, err := (&Module{}).computeImpact(context.Background(), s, []string{"node"}, "stop", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(imp.Reduced) != 1 || imp.Reduced[0].Name != "rep" || len(imp.AtRisk) != 1 || imp.AtRisk[0].Name != "single" {
		t.Fatalf("reduced %v at risk %v", imp.Reduced, imp.AtRisk)
	}
}

func TestOperationRegistry(t *testing.T) {
	m := &Module{}
	m.RegisterOperation(Operation{Method: "POST", Path: "/api/environments/{id}/containers/{container}/{action}", OpFrom: "action", Ops: map[string]string{"stop": "stop", "remove": "delete"}, Target: "container:{id}/{container}"})
	keys, op, ok := m.matchRoute("POST", "/api/environments/e1/containers/web/stop")
	if !ok || op != "stop" || keys[0] != "container:e1/web" {
		t.Fatalf("%v %q %v", keys, op, ok)
	}
	if _, _, ok := m.matchRoute("POST", "/api/environments/e1/containers/web/start"); ok {
		t.Fatal("start has no impact")
	}
	if _, _, ok := m.matchRoute("GET", "/api/environments/e1/containers/web/stop"); ok {
		t.Fatal("method ignored")
	}
}

func TestNeighbourhoodAndServices(t *testing.T) {
	s := estate()
	s.effective()
	all := &visibility{all: true}
	got, _ := s.neighbourhood("web", 1, "both", nil, all, 100)
	for _, id := range []string{"web", "srv", "stack", "dom", "api", "mon"} {
		if !got[id] {
			t.Fatalf("neighbourhood lacks %s: %v", id, got)
		}
	}
	got, truncated := s.neighbourhood("srv", 4, "in", map[string]bool{RunsOn: true}, all, 3)
	if !truncated || len(got) != 3 {
		t.Fatalf("cap: %v %v", got, truncated)
	}
	if !s.reaches("web", "srv", RunsOn) || s.reaches("srv", "web", RunsOn) {
		t.Fatal("reaches")
	}
}

func TestStageAndCSV(t *testing.T) {
	if stageFromTags([]string{"team:a", "env:prod"}) != "production" || stageFromTags([]string{"stage:qa"}) != "test" || stageFromTags(nil) != "" {
		t.Fatal("stage")
	}
	if c := csvSafe([]string{"=cmd()", "+1", "ok", ""}); c[0] != "'=cmd()" || c[1] != "'+1" || c[2] != "ok" {
		t.Fatalf("csv %v", c)
	}
}

func TestBackstageEntities(t *testing.T) {
	src := `apiVersion: backstage.io/v1alpha1
kind: Component
metadata:
  name: Checkout
  annotations:
    backstage.io/techdocs-ref: dir:.
spec:
  type: service
  owner: group:default/team-shop
  lifecycle: production
  system: shop
  dependsOn: [resource:payments-db, component:cart]
---
apiVersion: backstage.io/v1alpha1
kind: Resource
metadata:
  name: payments-db
  annotations:
    wemanageit.io/asset: stack:abc
spec:
  type: database
---
apiVersion: other/v1
kind: Thing
metadata:
  name: ignored
`
	list, err := parseEntities([]byte(src))
	if err != nil || len(list) != 2 {
		t.Fatalf("%v %d", err, len(list))
	}
	if k, ns, n := entityRef("group:default/team-shop", "component"); k != "group" || ns != "default" || n != "team-shop" {
		t.Fatal("entity ref")
	}
	if k, ns, n := entityRef("cart", "component"); k != "component" || ns != "default" || n != "cart" {
		t.Fatal("entity ref default")
	}
	if backstageKey("component", "default", "checkout") != "service:backstage:default/checkout" || backstageKey("api", "default", "x") != "" {
		t.Fatal("keys")
	}
	if _, err := parseEntities(make([]byte, backstageMaxFile+1)); err == nil {
		t.Fatal("oversized file accepted")
	}
}

func TestSettingsValidation(t *testing.T) {
	s := defaultSettings()
	if !s.DNSEnrichment || !s.Inference || s.NetworkInference || s.ImpactPolicy.TypedConfirmation != 0 {
		t.Fatal("defaults follow the decisions")
	}
	if err := s.validate(); err != nil {
		t.Fatal(err)
	}
	s.CollectSeconds = 10
	if s.validate() == nil {
		t.Fatal("accepted 10 seconds")
	}
	a := Attributes{Criticality: 5}
	if a.validate() == nil {
		t.Fatal("criticality 5")
	}
	a = Attributes{Stage: "prod"}
	if a.validate() == nil {
		t.Fatal("stage prod")
	}
	a = Attributes{WarrantyEnd: "2027-13-01"}
	if a.validate() == nil {
		t.Fatal("bad date")
	}
	a = Attributes{OwnerGroup: "x"}
	if a.validate() == nil {
		t.Fatal("bad owner")
	}
	a = Attributes{Criticality: 2, Stage: "staging", WarrantyEnd: "2027-01-31", Currency: "EUR", Tags: []string{" a ", "a", "b"}}
	if err := a.validate(); err != nil || !slices.Equal(a.Tags, []string{"a", "b"}) {
		t.Fatalf("%v %v", err, a.Tags)
	}
}

// TestReadinessParts: what Readiness takes a service to be made of.
func TestReadinessParts(t *testing.T) {
	s := graphOf(map[string]string{"srv": "server", "web": "container", "db": "container", "stack": "stack", "unit": "stack-service", "svc": "service", "sub": "service", "subweb": "container",
		"dom": "domain", "ep": "endpoint", "mon": "uptime-monitor", "pol": "backup-policy", "vol": "volume", "cert": "certificate", "reg": "registry", "other": "container"},
		"web runs-on srv", "db runs-on srv", "other runs-on srv", "web part-of stack", "unit part-of stack", "web part-of unit", "stack part-of svc", "svc runs-on db", "sub part-of svc", "subweb part-of sub",
		"dom routes-to web", "ep part-of dom", "ep depends-on cert", "ep monitored-by mon", "dom monitored-by mon", "db stores-on vol", "vol backed-up-by pol", "srv backed-up-by pol", "web depends-on reg")
	s.nodes["cert"].facts = map[string]any{"notAfter": "2027-01-02T00:00:00Z", "valid": false}
	parts, certs := s.readinessParts("svc", nil)
	got := map[string]ReadinessPart{}
	for _, p := range parts {
		got[p.ID] = p
	}
	if parts[0].ID != "svc" || len(got) != 9 {
		t.Fatalf("%d parts: %+v", len(got), got)
	}
	for _, id := range []string{"stack", "unit", "web", "db", "vol", "dom", "ep"} {
		if p, ok := got[id]; !ok || p.Host {
			t.Errorf("%s is not a part", id)
		}
	}
	// The Server only runs it; another service, a registry, and what else
	// runs there have no place in it.
	if !got["srv"].Host {
		t.Error("the Server is not a host")
	}
	if strings.Join(got["dom"].Monitors, ",") != "mon" || strings.Join(got["vol"].Policies, ",") != "pol" || strings.Join(got["db"].Volumes, ",") != "vol" || len(got["web"].In) != 2 {
		t.Errorf("%+v", got)
	}
	if len(certs) != 1 || certs[0].Valid == nil || *certs[0].Valid || certs[0].NotAfter.Year() != 2027 {
		t.Errorf("%+v", certs)
	}
}

// TestRuntimeFacts: limits and health checks from Compose and Kubernetes,
// kept as what is set, never as values.
func TestRuntimeFacts(t *testing.T) {
	var file composeFile
	if err := yaml.Unmarshal([]byte(`services:
  a: {image: x, mem_limit: 512m, healthcheck: {test: [CMD, "true"]}}
  b: {image: x, deploy: {resources: {limits: {memory: 1g, cpus: "0.5"}}}, healthcheck: {disable: true}}
  c: {image: x, cpus: 0.5, healthcheck: {test: [NONE]}}
  d: {image: x, healthcheck: {interval: 5s}, mem_limit: 0}
  e: {image: x}
`), &file); err != nil {
		t.Fatal(err)
	}
	for svc, want := range map[string]string{"a": "on memory", "b": "off memory,cpu", "c": "off cpu", "d": " ", "e": " "} {
		health, limits := file.runtimeFacts(svc)
		if got := health + " " + strings.Join(limits, ","); got != want {
			t.Errorf("%s: %q, want %q", svc, got, want)
		}
	}
	container := func(probe, limit bool) any {
		c := map[string]any{"name": "x"}
		if probe {
			c["livenessProbe"] = map[string]any{}
		}
		if limit {
			c["resources"] = map[string]any{"limits": map[string]any{"memory": "1Gi"}}
		}
		return c
	}
	for want, list := range map[string][]any{"on memory": {container(true, true), container(true, true)}, "off ": {container(true, true), container(false, false)}, " ": nil} {
		health, limits := podFacts(map[string]any{"spec": map[string]any{"containers": list}})
		if got := health + " " + strings.Join(limits, ","); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
}
