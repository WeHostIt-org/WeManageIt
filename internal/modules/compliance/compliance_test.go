package compliance

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

func newTestModule() *Module {
	return &Module{cache: map[string]compiled{}, wake: make(chan struct{}, 1)}
}

// TestCatalog loads the embedded catalog: every check's CEL compiles,
// every mapping names a known control and benchmarks name their checks.
func TestCatalog(t *testing.T) {
	c, err := LoadCatalog()
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Checks) < 60 || len(c.Frameworks) < 5 {
		t.Fatalf("catalog has %d checks and %d frameworks", len(c.Checks), len(c.Frameworks))
	}
	for _, id := range []string{"linux-l1", "linux-l2", "docker-host", "docker-containers", "kubernetes-api", "tls-endpoints"} {
		if !slices.ContainsFunc(c.Benchmarks, func(b Benchmark) bool { return b.ID == id && len(b.Checks) > 0 }) {
			t.Errorf("benchmark %s is missing or empty", id)
		}
	}
	l2 := c.Benchmarks[slices.IndexFunc(c.Benchmarks, func(b Benchmark) bool { return b.ID == "linux-l2" })]
	if !slices.Contains(l2.Checks, "linux.ssh.password-auth") || !slices.Contains(l2.Checks, "linux.audit.auditd") {
		t.Errorf("linux-l2 does not extend linux-l1: %v", l2.Checks)
	}
	for _, ch := range c.Checks {
		if ch.Fix.Text == "" {
			t.Errorf("%s has no fix text", ch.ID)
		}
		if strings.HasSuffix(ch.Fix.Text, ",") {
			t.Errorf("%s fix text was cut: %q", ch.ID, ch.Fix.Text)
		}
	}
}

// facts is a Debian 12 server with a few hardening problems.
func facts() map[string]any {
	return integers(map[string]any{
		"os":        map[string]any{"id": "debian", "version": "12"},
		"sshd":      map[string]any{"passwordauthentication": "yes", "permitrootlogin": "prohibit-password", "permitemptypasswords": "no", "maxauthtries": "6", "x11forwarding": "no"},
		"files":     map[string]any{"/etc/shadow": map[string]any{"exists": true, "mode": "0640", "uid": 0, "gid": 42}, "/etc/passwd": map[string]any{"exists": true, "mode": "0646", "uid": 0, "gid": 0}, "/etc/ssh/sshd_config": map[string]any{"exists": true, "mode": "0600", "uid": 0, "gid": 0}},
		"users":     []any{map[string]any{"name": "root", "uid": 0, "shell": "/bin/bash", "passwordState": "locked"}, map[string]any{"name": "toor", "uid": 0, "shell": "/bin/sh", "passwordState": "password"}, map[string]any{"name": "www-data", "uid": 33, "shell": "/usr/sbin/nologin", "passwordState": "locked"}},
		"sudoers":   []any{map[string]any{"who": "deploy", "runas": "ALL", "commands": "ALL", "nopasswd": true}},
		"sysctl":    map[string]any{"net.ipv4.ip_forward": "1", "kernel.randomize_va_space": "2", "net.ipv4.tcp_syncookies": "1"},
		"packages":  map[string]any{"openssh-server": "1:9.2p1-2", "docker-ce": "5:27.3.1"},
		"docker":    map[string]any{"installed": true, "daemon": map[string]any{}, "info": map[string]any{"liveRestore": false, "loggingDriver": "json-file", "securityOptions": []any{"name=seccomp,profile=builtin"}}, "containers": []any{}},
		"mounts":    map[string]any{"/dev/shm": []any{"rw", "nosuid", "nodev"}},
		"firewall":  map[string]any{"backend": "nftables", "chains": []any{map[string]any{"table": "inet filter", "chain": "input", "hook": "input", "policy": "drop"}}, "inputRules": 3},
		"time":      map[string]any{"ntpSynchronized": true},
		"units":     map[string]any{"enabled": []any{"ssh.service", "telnet.socket"}, "active": []any{}},
		"ports":     []any{map[string]any{"proto": "tcp", "address": "0.0.0.0", "port": 5432, "process": "postgres"}, map[string]any{"proto": "tcp", "address": "0.0.0.0", "port": 22, "process": "sshd"}},
		"modules":   map[string]any{"loaded": []any{"overlay"}},
		"logindefs": map[string]any{},
	}).(map[string]any)
}

func TestLinuxChecks(t *testing.T) {
	m := newTestModule()
	ctx := context.Background()
	b := builtin.Benchmarks[slices.IndexFunc(builtin.Benchmarks, func(b Benchmark) bool { return b.ID == "linux-l1" })]
	results := m.runBenchmark(ctx, b, facts(), map[string]string{}, nil, AssetInfo{Key: "server:1", Kind: "server"})
	status := map[string]string{}
	for _, r := range results {
		status[r.Check] = r.Status
		if r.Status == "error" {
			t.Errorf("%s: %v", r.Check, r.Evidence)
		}
	}
	want := map[string]string{
		"linux.ssh.password-auth": "fail", "linux.ssh.root-login": "pass", "linux.ssh.empty-passwords": "pass", "linux.ssh.max-auth-tries": "fail",
		"linux.files.shadow": "pass", "linux.files.passwd": "fail", "linux.users.uid0": "fail", "linux.sudo.nopasswd": "fail",
		"linux.sysctl.ip-forward": "na", "linux.sysctl.aslr": "pass", "linux.firewall.active": "pass", "linux.time.sync": "pass",
		"linux.services.legacy": "fail", "linux.ports.listening-wildcard-db": "fail", "linux.mounts.shm": "fail", "linux.sysctl.redirects": "na",
	}
	for id, w := range want {
		if status[id] != w {
			t.Errorf("%s = %s, want %s", id, status[id], w)
		}
	}
	// Evidence names what failed, and secrets never appear.
	for _, r := range results {
		if r.Check == "linux.users.uid0" {
			if !strings.Contains(fmt.Sprint(r.Evidence), "toor") {
				t.Errorf("uid0 evidence %v", r.Evidence)
			}
		}
	}
}

// TestMissingFacts: an agent that sent no sshd facts makes SSH checks not
// applicable; one that reported an error makes them errors.
func TestMissingFacts(t *testing.T) {
	m := newTestModule()
	ch := builtin.Checks["linux.ssh.password-auth"]
	f := facts()
	delete(f, "sshd")
	if r := m.evaluateCheck(context.Background(), ch, f, nil, nil, AssetInfo{}); r.Status != "na" {
		t.Fatalf("missing sshd: %s", r.Status)
	}
	if r := m.evaluateCheck(context.Background(), ch, f, map[string]string{"sshd": "permission denied"}, nil, AssetInfo{}); r.Status != "error" {
		t.Fatalf("sshd error: %s", r.Status)
	}
}

func TestCELLimits(t *testing.T) {
	m := newTestModule()
	ctx := context.Background()
	if _, err := Compile("input.services.exists(s, ", "bool"); err == nil || !strings.Contains(err.Error(), "CEL") {
		t.Fatalf("syntax error not reported: %v", err)
	}
	if _, err := Compile(`"text"`, "bool"); err == nil {
		t.Fatal("a string expression passed as a condition")
	}
	// Quadratic work over a large list goes over the cost limit.
	big := []any{}
	for i := 0; i < 3000; i++ {
		big = append(big, int64(i))
	}
	_, err := m.EvalBool(ctx, `input.list.all(a, input.list.all(b, a + b >= 0))`, Vars{Input: map[string]any{"list": big}})
	if err == nil {
		t.Fatal("an expensive expression ran to the end")
	}
	ok, err := m.EvalBool(ctx, `input.port == 5432 && string(input.port) == "5432"`, Vars{Input: map[string]any{"port": 5432.0}})
	if err != nil || !ok {
		t.Fatalf("whole numbers are not integers: %v %v", ok, err)
	}
}

// TestTemplates: every template compiles and runs on the sample input of
// each of its subjects, and the four examples decide as expected.
func TestTemplates(t *testing.T) {
	m := newTestModule()
	ctx := context.Background()
	for _, tp := range Templates {
		for _, s := range tp.Subjects {
			if _, err := m.EvalBool(ctx, tp.Expr, Vars{Input: samples[s], Params: tp.Params, Env: map[string]any{"tags": []any{}}}); err != nil {
				t.Errorf("%s on %s: %v", tp.ID, s, err)
			}
		}
	}
	privileged, _ := ComposeInput("shop", "services:\n  web:\n    image: nginx:1.27\n    privileged: true\n  db:\n    image: postgres:16\n")
	tp, _ := templateByID("no-privileged-without-approval")
	ok, err := m.EvalBool(ctx, tp.Expr, Vars{Input: privileged})
	if err != nil || ok {
		t.Fatalf("privileged compose passed: %v %v", ok, err)
	}
	if msg := m.EvalString(ctx, tp.Message, Vars{Input: privileged}); msg != "privileged service(s): web" {
		t.Fatalf("message %q", msg)
	}
	tp, _ = templateByID("approved-registries")
	for ref, want := range map[string]bool{"ghcr.io/team/web:1": true, "nginx:1.27": true, "quay.io/x/y:1": false} {
		ok, err := m.EvalBool(ctx, tp.Expr, Vars{Input: ImageInput(ref, nil), Params: tp.Params})
		if err != nil || ok != want {
			t.Errorf("registry %s: %v %v", ref, ok, err)
		}
	}
	tp, _ = templateByID("backups-for-prod")
	ok, _ = m.EvalBool(ctx, tp.Expr, Vars{Input: map[string]any{"subject": "asset", "kind": "stack", "name": "shop", "tags": []any{"prod"}, "stateless": false, "backup": "unprotected"}})
	if ok {
		t.Fatal("an unprotected prod stack passed")
	}
	tp, _ = templateByID("certificates-14-days")
	for days, want := range map[int64]bool{9: false, 15: true} {
		ok, err := m.EvalBool(ctx, tp.Expr, Vars{Input: map[string]any{"subject": "endpoint", "host": "shop.example.com", "certificate": map[string]any{"daysLeft": days}}, Params: tp.Params})
		if err != nil || ok != want {
			t.Errorf("certificate with %d days: %v %v", days, ok, err)
		}
	}
}

func TestParseImage(t *testing.T) {
	for ref, want := range map[string]ImageRef{
		"nginx":                             {Registry: "docker.io", Repository: "library/nginx"},
		"nginx:1.27":                        {Registry: "docker.io", Repository: "library/nginx", Tag: "1.27"},
		"ghcr.io/team/web:1.2@sha256:abc":   {Registry: "ghcr.io", Repository: "team/web", Tag: "1.2", Digest: "sha256:abc"},
		"localhost:5000/app":                {Registry: "localhost:5000", Repository: "app"},
		"registry.example.org:443/a/b/c:v1": {Registry: "registry.example.org:443", Repository: "a/b/c", Tag: "v1"},
	} {
		got := ParseImage(ref)
		got.Reference = ""
		if got != want {
			t.Errorf("%s: %+v", ref, got)
		}
	}
}

func TestStackDrift(t *testing.T) {
	s := SavedStack{ID: "1", Name: "shop", Environment: "e", Definition: "services:\n  web:\n    image: nginx:1.27\n    restart: unless-stopped\n    ports: [\"8080:80\"]\n    environment:\n      MODE: prod\n  worker:\n    image: shop/worker:2\n"}
	running := []map[string]any{
		{"name": "shop-web-1", "image": "nginx:1.27", "restart": "no", "privileged": false, "envNames": []any{"MODE", "PATH"}, "publishedPorts": []any{"8080/tcp"},
			"labels": map[string]any{"com.docker.compose.project": "shop", "com.docker.compose.service": "web"}},
		{"name": "shop-debug-1", "image": "busybox", "labels": map[string]any{"com.docker.compose.project": "shop", "com.docker.compose.service": "debug"}},
	}
	items, err := StackDrift(s, running)
	if err != nil {
		t.Fatal(err)
	}
	got := []string{}
	for _, it := range items {
		got = append(got, it.Kind+" "+it.Key)
	}
	want := []string{"changed service web: restart", "missing service worker", "extra service debug"}
	if strings.Join(got, ";") != strings.Join(want, ";") {
		t.Fatalf("drift %v, want %v", got, want)
	}
}

// TestStackDriftMeansTheSame checks that a Stack deployed as its files say
// is not drift, however they say it.
func TestStackDriftMeansTheSame(t *testing.T) {
	container := func(service, image, restart string, ports, env []any) map[string]any {
		return map[string]any{"name": "shop-" + service + "-1", "image": image, "restart": restart, "privileged": false, "envNames": append([]any{"PATH"}, env...), "publishedPorts": ports,
			"labels": map[string]any{"com.docker.compose.project": "shop", "com.docker.compose.service": service}}
	}
	keys := func(s SavedStack, list ...map[string]any) string {
		t.Helper()
		s.Name = "shop"
		items, err := StackDrift(s, list)
		if err != nil {
			t.Fatal(err)
		}
		out := []string{}
		for _, it := range items {
			out = append(out, it.Kind+" "+it.Key)
		}
		return strings.Join(out, ";")
	}
	web := container("web", "ghcr.io/shop/web:4", "unless-stopped", []any{"8080/tcp"}, []any{"MODE"})
	variables := "services:\n  web:\n    image: ghcr.io/shop/web:${TAG:-4}\n    restart: ${RESTART:-unless-stopped}\n    ports: [\"${PORT:-8080}:80\"]\n    environment: {MODE: prod, OPTIONAL: }\n"
	run := container("web", "ghcr.io/shop/web:4", "no", []any{}, nil)
	run["labels"].(map[string]any)["com.docker.compose.oneoff"] = "True"
	record := "services:\n  web:\n    image: ghcr.io/shop/web:4\n    restart: unless-stopped\n    ports:\n      - mode: ingress\n        target: 80\n        published: \"8080\"\n        protocol: tcp\n    environment:\n      MODE: " + Masked + "\n"
	for name, c := range map[string]struct {
		s    SavedStack
		list []map[string]any
		want string
	}{
		"defaults":            {SavedStack{Definition: variables}, []map[string]any{web}, ""},
		"values":              {SavedStack{Definition: variables, Env: map[string]string{"TAG": "5"}}, []map[string]any{web}, "changed service web: image"},
		"a hidden value":      {SavedStack{Definition: variables, Env: map[string]string{"TAG": Masked, "PORT": Masked}}, []map[string]any{web}, ""},
		"values not known":    {SavedStack{Definition: strings.ReplaceAll(variables, ":-4", ":-5"), OpenEnv: true}, []map[string]any{web}, ""},
		"a one-off run":       {SavedStack{Definition: variables}, []map[string]any{run, web}, ""},
		"rendered":            {SavedStack{Definition: strings.ReplaceAll(variables, "8080", "9090"), Rendered: record}, []map[string]any{web}, ""},
		"rendered, changed":   {SavedStack{Definition: variables, Rendered: strings.ReplaceAll(record, "8080", "9090")}, []map[string]any{web}, "changed service web: ports"},
		"an override":         {SavedStack{Definition: "services: {web: {image: 'ghcr.io/shop/web:3', restart: unless-stopped, environment: {MODE: dev}}}", Overrides: []string{"services: {web: {image: 'ghcr.io/shop/web:4', ports: ['8080:80']}}"}}, []map[string]any{web}, ""},
		"a profile that runs": {SavedStack{Definition: variables + "  debug: {image: busybox, profiles: [debug]}\n", Rendered: record}, []map[string]any{web, container("debug", "busybox", "no", []any{}, nil)}, ""},
		"an include":          {SavedStack{Definition: "include: [db.yaml]\n" + variables}, []map[string]any{web, container("db", "postgres", "no", []any{}, nil)}, ""},
		"retries":             {SavedStack{Definition: "services: {web: {image: 'ghcr.io/shop/web:4', restart: 'on-failure:3', environment: [MODE=1, UNSET], ports: [{target: 80, published: 8080}]}}"}, []map[string]any{container("web", "ghcr.io/shop/web:4", "on-failure", []any{"8080/tcp", "8080/tcp"}, []any{"MODE"})}, ""},
		"any port":            {SavedStack{Definition: "services: {web: {image: 'ghcr.io/shop/web:4', restart: unless-stopped, ports: ['80', '7000-7001:7000-7001/udp', '127.0.0.1:8000-8010:80']}}"}, []map[string]any{container("web", "ghcr.io/shop/web:4", "unless-stopped", []any{"7001/udp", "8000-8010/tcp", "7000/udp"}, nil)}, ""},
		"a restart condition": {SavedStack{Definition: "services: {web: {image: 'ghcr.io/shop/web:4', deploy: {restart_policy: {condition: any}}}}"}, []map[string]any{container("web", "ghcr.io/shop/web:4", "always", []any{}, nil)}, ""},
	} {
		if got := keys(c.s, c.list...); got != c.want {
			t.Errorf("%s: drift %q, want %q", name, got, c.want)
		}
	}
}

func TestBaseline(t *testing.T) {
	f := facts()
	b := Baseline{Snapshot: Snapshot(f), Allow: map[string][]string{"ports": {"tcp/22*"}}}
	now := facts()
	now["ports"] = append(now["ports"].([]any), map[string]any{"proto": "tcp", "address": "0.0.0.0", "port": int64(8080), "process": "nginx"})
	now["users"] = now["users"].([]any)[:2]
	now["packages"].(map[string]any)["openssh-server"] = "1:9.2p1-2+deb12u3"
	items := CompareBaseline(b, Snapshot(now))
	got := []string{}
	for _, it := range items {
		got = append(got, it.Kind+" "+it.Key)
	}
	want := []string{"changed packages openssh-server", "missing users www-data", "extra ports tcp/8080"}
	if strings.Join(got, ";") != strings.Join(want, ";") {
		t.Fatalf("baseline drift %v, want %v", got, want)
	}
	// What a scan did not read is not missing.
	delete(now, "packages")
	delete(now, "groups")
	now["users"] = []any{}
	for _, it := range CompareBaseline(b, readSections(now)) {
		if section, _, _ := strings.Cut(it.Key, " "); section == "packages" || section == "privileged" {
			t.Errorf("%s %s, though it was not read", it.Kind, it.Key)
		} else if section == "users" && it.Kind != "missing" {
			t.Errorf("read users: %s %s", it.Kind, it.Key)
		}
	}
	if items := CompareBaseline(b, readSections(map[string]any{"docker": map[string]any{}})); len(items) != 0 {
		t.Errorf("nothing was read, drift %v", items)
	}
}

func TestScores(t *testing.T) {
	rows := []row{
		{asset: "a", check: "c1", status: "pass", severity: "high"},
		{asset: "a", check: "c2", status: "fail", severity: "high"},
		{asset: "a", check: "c3", status: "fail", severity: "low", waived: true},
		{asset: "a", check: "c4", status: "error", severity: "critical"},
		{asset: "b", check: "c1", status: "pass", severity: "high"},
	}
	s := aggregate(rows)
	// Asset a: effective 5/(5+5)=50, raw 5/(5+5+1)=45.5; asset b 100.
	if s.Effective == nil || *s.Effective != 75 || s.Raw == nil || *s.Raw != 72.8 || s.Errors != 1 || s.Assets != 2 {
		t.Fatalf("score %+v eff %v raw %v", s, *s.Effective, *s.Raw)
	}
	if aggregate(nil).Effective != nil {
		t.Fatal("no rows should have no score")
	}
}

func TestParsers(t *testing.T) {
	lynis := []byte("lynis_version=3.1.1\nhardening_index=62\nwarning[]=SSH-7408|Consider hardening SSH configuration|-|-|\nsuggestion[]=AUTH-9230|Configure password hashing rounds|-|Set SHA_CRYPT_MIN_ROUNDS|\ntests_executed=SSH-7408|AUTH-9230|KRNL-5820|\n")
	results, checks, index, version, err := ParseLynis(lynis)
	if err != nil || index != 62 || version != "3.1.1" || len(results) != 3 || len(checks) != 3 {
		t.Fatalf("lynis %v %d %s %v", results, index, version, err)
	}
	if results[0].Status != "fail" || results[1].Status != "warn" || results[2].Status != "pass" {
		t.Fatalf("lynis statuses %+v", results)
	}
	arf := []byte(`<arf:asset-report-collection><Benchmark><Rule id="xccdf_org.ssgproject.content_rule_sshd_disable_root_login" severity="medium"><title>Disable SSH Root Login</title><fixtext>Set PermitRootLogin no</fixtext></Rule></Benchmark>
<TestResult test-system="cpe:/a:redhat:openscap:1.3.8"><rule-result idref="xccdf_org.ssgproject.content_rule_sshd_disable_root_login" severity="medium"><result>fail</result></rule-result>
<rule-result idref="xccdf_org.ssgproject.content_rule_other" severity="low"><result>notselected</result></rule-result></TestResult></arf:asset-report-collection>`)
	results, checks, _, err = ParseARF(arf)
	if err != nil || len(results) != 1 || results[0].Check != "openscap.sshd_disable_root_login" || results[0].Status != "fail" || checks[0].Title != "Disable SSH Root Login" {
		t.Fatalf("arf %+v %+v %v", results, checks, err)
	}
	kb := []byte(`{"Controls":[{"id":"1","version":"cis-1.9","node_type":"master","tests":[{"section":"1.1","results":[{"test_number":"1.1.1","test_desc":"API server pod spec permissions","status":"PASS","scored":true},{"test_number":"1.2.1","test_desc":"anonymous-auth false","status":"FAIL","scored":true,"remediation":"Set --anonymous-auth=false"}]}]}]}`)
	results, checks, version, err = ParseKubeBench(kb)
	if err != nil || len(results) != 2 || results[1].Status != "fail" || checks[1].Control != "1" || version != "cis-1.9" {
		t.Fatalf("kube-bench %+v %v", results, err)
	}
}

func TestReports(t *testing.T) {
	at := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	r := Report{Kind: "waivers", Title: "Accepted risk", Scope: "assets visible to admin", From: "2026-09-01", To: "2026-10-01", GeneratedAt: at, Instance: "WeManageIt",
		Summary: map[string]string{"Effective score": "75.0%"}, Disclaimer: Disclaimer,
		Tables: []Table{{Name: "waivers", Columns: []string{"Reason", "Owner"}, Rows: [][]string{{"=HYPERLINK(\"x\")", "ann"}, {"compensating firewall ­– ok", "bo"}}}}}
	body, kind, err := r.CSV()
	if err != nil || kind != "text/csv; charset=utf-8" || !strings.Contains(string(body), "'=HYPERLINK") {
		t.Fatalf("csv %s %s %v", kind, body, err)
	}
	r.Tables = append(r.Tables, Table{Name: "findings", Columns: []string{"Check"}, Rows: [][]string{{"x"}}})
	if _, kind, err = r.CSV(); err != nil || kind != "application/zip" {
		t.Fatalf("multi-table csv %s %v", kind, err)
	}
	a, err := r.PDF()
	if err != nil || !bytes.HasPrefix(a, []byte("%PDF")) {
		t.Fatalf("pdf %v", err)
	}
	b, _ := r.PDF()
	if !bytes.Equal(a, b) {
		t.Fatal("the same report renders differently")
	}
}

func TestWaiverCovers(t *testing.T) {
	w := Waiver{Kind: "accept", Scope: WaiverScope{Checks: []string{"drift.host"}, Selector: Selector{Tags: []string{"monitoring"}}, Keys: []string{"ports tcp/9100*"}}}
	a := AssetInfo{Key: "server:1", Kind: "server", Tags: []string{"Monitoring"}}
	if !w.covers("drift.host", a, "ports tcp/9100") || w.covers("drift.host", a, "ports tcp/22") || w.covers("drift.host", AssetInfo{Key: "server:2", Kind: "server"}, "ports tcp/9100") {
		t.Fatal("waiver scope")
	}
}

func TestRedaction(t *testing.T) {
	v := redactValue(map[string]any{"hosts": []any{"tcp://user:hunter2@10.0.0.1:2376"}, "registry-auth": "s3cret", "note": "token=abcdef and api_key: xyz"})
	b, _ := json.Marshal(v)
	for _, secret := range []string{"hunter2", "s3cret", "abcdef", "xyz"} {
		if strings.Contains(string(b), secret) {
			t.Fatalf("%s leaked: %s", secret, b)
		}
	}
}

// TestGitStackDriftSettings checks Git Stack drift categories and their
// settings.
func TestGitStackDriftSettings(t *testing.T) {
	for key, want := range map[string]string{"behind": "behind", "commit": "commit", "file compose.yaml": "files", "file (more)": "files", "env deploy/.env: KEY": "env", "unchecked": "unchecked"} {
		if got := GitStackCategory(key); got != want {
			t.Fatalf("%s: %s, want %s", key, got, want)
		}
	}
	s := defaults()
	if s.GitStacks.GraceMinutes != 10 || s.GitStacks.BehindAlertHours != 0 {
		t.Fatalf("defaults %+v", s.GitStacks)
	}
	s.DriftSeverity = map[string]string{"git-stack.behind": "medium", "git-stack": "high"}
	if err := s.normalize(); err != nil {
		t.Fatal(err)
	}
	s.DriftSeverity = map[string]string{"git-stack.nonsense": "high"}
	if s.normalize() == nil {
		t.Fatal("an unknown category was accepted")
	}
	s.DriftSeverity = nil
	s.GitStacks.GraceMinutes = -1
	if s.normalize() == nil {
		t.Fatal("a negative grace period was accepted")
	}
}
