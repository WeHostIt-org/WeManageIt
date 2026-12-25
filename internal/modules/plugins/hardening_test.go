package plugins

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"wemanageit/internal/modules/containers"
	"wemanageit/internal/platform"
	"wemanageit/internal/pluginkit"
)

// Security workstream 9 (docs/security/09-plugin-runtime.md): hooks, host
// functions by mode and caller, containers, egress, the OS sandbox, plugin
// identity and sensitive operations.

func TestHostFunctionsByModeAndCaller(t *testing.T) {
	viewer := &Caller{ID: "v", Username: "val", Role: "viewer"}
	boss := &Caller{ID: "a", Username: "ada", Role: "admin"}
	hook := &pluginkit.Hook{ID: "events", Host: []string{"secrets"}}
	for _, c := range []struct {
		name string
		inv  invocation
		fn   string
		ok   bool
	}{
		{"viewer reads", invocation{Mode: "read", Caller: viewer}, "store.get", true},
		{"viewer's read handler writes the store", invocation{Mode: "read", Caller: viewer}, "store.put", false},
		{"admin's read handler writes the store", invocation{Mode: "read", Caller: boss}, "store.put", false},
		{"admin's read handler grants a role", invocation{Mode: "read", Caller: boss}, "identity.grant", false},
		{"viewer's write handler", invocation{Mode: "write", Caller: viewer}, "secrets.put", false},
		{"viewer's write handler deploys", invocation{Mode: "write", Caller: viewer}, "containers.deploy", false},
		{"admin's write handler", invocation{Mode: "write", Caller: boss}, "containers.deploy", true},
		{"a schedule keeps its state", invocation{Mode: "read"}, "store.put", true},
		{"a read schedule deploys", invocation{Mode: "read"}, "containers.deploy", false},
		{"a read schedule recreates connections", invocation{Mode: "read"}, "legacy.connection", false},
		{"a job", invocation{Mode: "job"}, "backups.restore", true},
		{"a hook stores", invocation{Mode: "write", Hook: &pluginkit.Hook{ID: "x"}}, "store.put", true},
		{"a hook reads secrets unasked", invocation{Mode: "write", Hook: &pluginkit.Hook{ID: "x"}}, "secrets.get", false},
		{"a hook reads people unasked", invocation{Mode: "write", Hook: &pluginkit.Hook{ID: "x"}}, "identity.users", false},
		{"a hook deploys unasked", invocation{Mode: "write", Hook: &pluginkit.Hook{ID: "x"}}, "containers.deploy", false},
		{"a hook restores unasked", invocation{Mode: "write", Hook: &pluginkit.Hook{ID: "x"}}, "backups.plan", false},
		{"a hook that asked for secrets", invocation{Mode: "write", Hook: hook}, "secrets.get", true},
		{"that hook still cannot deploy", invocation{Mode: "write", Hook: hook}, "containers.deploy", false},
	} {
		if err := c.inv.allowed(c.fn); (err == nil) != c.ok {
			t.Errorf("%s: %s: %v", c.name, c.fn, err)
		}
	}
}

// TestCheckContainer: a plugin's container gets named volumes, the folders
// an administrator chose for the connection and a few harmless files to
// read, and nothing else of the server.
func TestCheckContainer(t *testing.T) {
	spec := func(s string) json.RawMessage { return json.RawMessage(s) }
	chosen := []chosenBind{{"s1", "/srv/newt", false}, {"s1", "/srv/read", true}, {"s1", "/srv/memory/files", false}}
	raw, err := checkContainer(spec(`{"name":"newt","image":"fosrl/newt","network":"bridge","labels":{"io.wemanageit.shared-bindings":"","app":"x"},"mounts":[{"type":"volume","source":"data","target":"/data"},{"source":"more","target":"/more"},{"type":"bind","source":"/srv/newt/","target":"/etc/newt"},{"type":"bind","source":"/srv/read","target":"/r"},{"type":"bind","source":"/etc/localtime","target":"/etc/localtime"}],"args":["--memory","256m","--pid=private"]}`), chosen)
	if err != nil {
		t.Fatalf("an ordinary container: %v", err)
	}
	var in containers.CreateInput
	if err = json.Unmarshal(raw, &in); err != nil || len(in.Mounts) != 5 || in.Mounts[2].Source != "/srv/newt" || in.Mounts[2].ReadOnly || !in.Mounts[3].ReadOnly || !in.Mounts[4].ReadOnly || !bindsChosen(raw) {
		t.Fatalf("%v %s", err, raw)
	}
	folder := func(server, path, write string) pluginkit.Folder {
		return pluginkit.Folder{Label: "Folder", Server: server, Path: path, Write: write, Extensions: []string{".yml"}}
	}
	m := &pluginkit.Manifest{API: 20}
	m.Connection.Folders = []pluginkit.Folder{folder("on", "a", "edit"), folder("on", "b", ""), folder("on", "c", ""), folder("no", "a", "")}
	values := map[string]string{"on": "s1", "a": "/srv/app/", "b": "/srv/read", "c": "/etc"}
	if got := chosenBinds(m, values); !slices.Equal(got, []chosenBind{{"s1", "/srv/app", false}, {"s1", "/srv/read", true}}) || len(chosenOn(got, "s2")) != 0 || len(chosenOn(got, "s1")) != 2 {
		t.Fatalf("%+v", got)
	}
	// One inside another that the plugin may change could become a link; one
	// inside a folder that is only read, or on another server, could not.
	m.Connection.Folders = []pluginkit.Folder{folder("on", "a", "edit"), folder("on", "in", ""), folder("on", "b", ""), folder("on", "inb", "edit"), folder("off", "in", "")}
	values = map[string]string{"on": "s1", "off": "s2", "a": "/srv/app", "in": "/srv/app/data", "b": "/srv/read", "inb": "/srv/read/data"}
	if got := chosenBinds(m, values); !slices.Equal(got, []chosenBind{{"s1", "/srv/app", false}, {"s1", "/srv/read", true}, {"s1", "/srv/read/data", false}, {"s2", "/srv/app/data", true}}) {
		t.Fatalf("%+v", got)
	}
	if err = m.CheckFolders(values); err == nil || !strings.Contains(err.Error(), "is inside") {
		t.Fatal(err)
	}
	if values["in"] = "/srv/application"; m.CheckFolders(values) != nil {
		t.Fatal(m.CheckFolders(values))
	}
	for name, s := range map[string]string{
		"privileged":                   `{"args":["--privileged"]}`,
		"capabilities":                 `{"args":["--cap-add","SYS_ADMIN"]}`,
		"devices":                      `{"args":["--device","/dev/sda"]}`,
		"seccomp off":                  `{"args":["--security-opt","seccomp=unconfined"]}`,
		"host pid":                     `{"args":["--pid=host"]}`,
		"host ipc":                     `{"args":["--ipc","host"]}`,
		"host userns":                  `{"args":["--userns=host"]}`,
		"host network":                 `{"network":"host"}`,
		"container network":            `{"network":"container:db"}`,
		"root bind":                    `{"mounts":[{"type":"bind","source":"/","target":"/host"}]}`,
		"root bind, no type":           `{"mounts":[{"source":"/.","target":"/host"}]}`,
		"docker socket":                `{"mounts":[{"type":"bind","source":"/var/run/docker.sock","target":"/var/run/docker.sock"}]}`,
		"other socket":                 `{"mounts":[{"type":"bind","source":"/run/containerd/containerd.sock","target":"/c.sock"}]}`,
		"etc":                          `{"mounts":[{"type":"bind","source":"/etc/","target":"/x"}]}`,
		"volume flag":                  `{"args":["-v","/:/host"]}`,
		"bindings":                     `{"bindings":{"TOKEN":"LIVE_TOKEN"}}`,
		"bindings label":               `{"labels":{"io.wemanageit.shared-bindings":"{\"TOKEN\":\"LIVE_TOKEN\"}"}}`,
		"secret files":                 `{"mounts":[{"type":"bind","source":"/run/wemanageit-files","target":"/x"}]}`,
		"one folder of them":           `{"mounts":[{"type":"bind","source":"/var/run/../run/wemanageit-files/shop/","target":"/x"}]}`,
		"through /var/run":             `{"mounts":[{"type":"bind","source":"/var/run/wemanageit-files/shop","target":"/x"}]}`,
		"what holds docker":            `{"mounts":[{"type":"bind","source":"/var/lib","target":"/x"}]}`,
		"in etc":                       `{"mounts":[{"type":"bind","source":"/etc/shadow","target":"/x"}]}`,
		"a path as volume":             `{"mounts":[{"type":"volume","source":"/run/wemanageit-files","target":"/x"}]}`,
		"programs":                     `{"mounts":[{"type":"bind","source":"/usr/local/bin","target":"/x"}]}`,
		"units":                        `{"mounts":[{"type":"bind","source":"/lib/systemd","target":"/x"}]}`,
		"jobs":                         `{"mounts":[{"type":"bind","source":"/var/spool","target":"/x"}]}`,
		"homes":                        `{"mounts":[{"type":"bind","source":"/home","target":"/x"}]}`,
		"optional software":            `{"mounts":[{"type":"bind","source":"/opt","target":"/x"}]}`,
		"the kubelet":                  `{"mounts":[{"type":"bind","source":"/var/lib/kubelet","target":"/x"}]}`,
		"inside a chosen one":          `{"mounts":[{"type":"bind","source":"/srv/newt/link","target":"/x"}]}`,
		"what holds a chosen":          `{"mounts":[{"type":"bind","source":"/srv","target":"/x"}]}`,
		"chosen, but it holds secrets": `{"mounts":[{"type":"bind","source":"/srv/memory/files","target":"/x"}]}`,
		"no type":                      `{"mounts":[{"source":"/srv/newt","target":"/x"}]}`,
		"another folder":               `{"mounts":[{"type":"bind","source":"/srv/memory/files/shop","target":"/x"}]}`,
		"what holds it":                `{"mounts":[{"type":"bind","source":"/srv/memory","target":"/x"}]}`,
	} {
		if _, err := checkContainer(spec(s), chosen, "/srv/memory/files/shop"); err == nil {
			t.Errorf("%s must be refused", name)
		}
	}
}

func TestEgressFlags(t *testing.T) {
	for _, c := range []struct {
		host string
		http bool
		want string
	}{
		{"api.example.com", false, "api.example.com:443"},
		{"mail.internal", true, "mail.internal:80"},
		{"api.example.com:8443", false, "api.example.com:8443"},
		{"[::1]", false, "[::1]:443"},
	} {
		if got := hostPort(c.host, c.http); got != c.want {
			t.Errorf("%s: %s", c.host, got)
		}
	}
	has := func(list []string, v string) bool { return slices.Contains(list, v) }
	public := denyNet([]string{"api.example.com:443"}, false)
	for _, v := range []string{"169.254.0.0/16", "127.0.0.0/8", "[::1]", "10.0.0.0/8", "192.168.0.0/16", "[fd00:ec2::254]"} {
		if !has(public, v) {
			t.Errorf("a manifest's public host must not reach %s: %v", v, public)
		}
	}
	named := denyNet([]string{"mail.internal:443", "127.0.0.1:8080"}, true)
	if has(named, "10.0.0.0/8") || has(named, "127.0.0.0/8") || !has(named, "169.254.0.0/16") {
		t.Errorf("a named internal host and Core's loopback API stay reachable, metadata never: %v", named)
	}
	if literal := denyNet([]string{"10.1.2.3:443"}, false); has(literal, "10.0.0.0/8") {
		t.Errorf("a private address the manifest names stays reachable: %v", literal)
	}
}

func TestConfinementCommand(t *testing.T) {
	argv := confinement{Bwrap: true}.command("/usr/bin/deno", []string{"run", "main.js"}, "/code", "/tmp/call", "/cache", false)
	line := strings.Join(argv, " ")
	for _, want := range []string{"bwrap --unshare-user --uid 65534 --gid 65534 ", "--unshare-net", "--ro-bind-try /code /code", "--bind-try /cache /cache", "--bind /tmp/call /tmp/call", "-- /usr/bin/deno run main.js"} {
		if !strings.Contains(line, want) {
			t.Errorf("want %q in %s", want, line)
		}
	}
	if line := strings.Join(confinement{Bwrap: true}.command("/usr/bin/deno", []string{"run"}, "/code", "/tmp/call", "/cache", true), " "); strings.Contains(line, "--unshare-net") {
		t.Errorf("a handler with egress keeps the network: %s", line)
	}
	if argv := (confinement{}).command("deno", []string{"run"}, "", "", "", true); strings.Join(argv, " ") != "deno run" {
		t.Errorf("unconfined: %v", argv)
	}
}

func TestHookRateLimit(t *testing.T) {
	l := newRateLimit(3, time.Minute, 4)
	for i := 0; i < 3; i++ {
		if !l.allow("a") {
			t.Fatal("within the limit")
		}
	}
	if l.allow("a") {
		t.Fatal("over the limit")
	}
	// A flood of addresses forgets the oldest, and never refuses a new one.
	for i := 0; i < 50; i++ {
		if !l.allow(fmt.Sprint("ip-", i)) {
			t.Fatalf("a new address was refused at %d", i)
		}
	}
	if len(l.seen) > 4 {
		t.Fatalf("tracks %d addresses", len(l.seen))
	}
}

func TestPanelArgs(t *testing.T) {
	if err := checkPanelArgs(map[string]any{"container": "web-1", "tab": "routes", "page": float64(2)}); err != nil {
		t.Fatal(err)
	}
	for name, args := range map[string]map[string]any{
		"object":        {"container": map[string]any{"$ne": 1}},
		"bad container": {"container": "../../etc"},
		"bad name":      {"__proto__": "x"},
		"long value":    {"note": strings.Repeat("x", 600)},
		"many arguments": func() map[string]any {
			m := map[string]any{}
			for i := 0; i < 21; i++ {
				m[fmt.Sprintf("a%d", i)] = "x"
			}
			return m
		}(),
	} {
		if checkPanelArgs(args) == nil {
			t.Errorf("%s must be refused", name)
		}
	}
}

func TestReservedOperations(t *testing.T) {
	for _, p := range []string{"/api/plugins", "/api/plugins/x/call/y", "/api/marketplace/catalogs", "/api/versions/upgrade/core", "/api/settings",
		"/api/registries/{id}", "/api/actions/isolation", "/api/backups/{name}/download", "/api/backup-snapshots/{id}/download", "/api/backup-downloads/{token}",
		"/api/proxmox-pbs/{id}", "/api/proxmox-pbs/{id}/call/{handler}", "/api/proxmox-pbs/x/call/apiConsole", "/api/proxmox-pbs/{id}/webhook-secret", "/api/proxmox-pbs-migration",
		"/api/proxmox-provisioning/profiles", "/api/proxmox-provisioning/bootstrap", "/api/proxmox/{id}/provision", "/api/proxmox/{id}/guests/{vmid}/break-glass",
		"/api/proxmox/{id}/guests/{vmid}/adopt", "/api/proxmox/{id}/templates"} {
		if !grantsReserved(p) {
			t.Errorf("%s must not be granted to plugins", p)
		}
	}
	for _, p := range []string{"/api/environments", "/api/backup-repositories", "/api/environments/{id}/containers"} {
		if grantsReserved(p) {
			t.Errorf("%s may be granted", p)
		}
	}
}

// hookBundle is a plugin with one connection and a hook.
func hookBundle(t *testing.T, id, version, hooks string) *pluginkit.Bundle {
	t.Helper()
	manifest := `{"id":"` + id + `","name":"Hooked","version":"` + version + `","publisher":"Example","summary":"Hooks","category":"other","license":"MIT","api":3,
	 "connection":{"fields":[{"id":"region","label":"Region","type":"text","required":true}]},"egress":[],"host":["containers"],"permissions":{"operations":["listEnvironments"]},
	 "hooks":` + hooks + `,
	 "handlers":{"ingest":{"file":"main.ts","export":"ingest","mode":"write"},"view":{"file":"main.ts","export":"view","mode":"read"},
	  "deploy":{"file":"main.ts","export":"deploy","mode":"write"}}}`
	b, err := pluginkit.Load(fstest.MapFS{"plugin.json": {Data: []byte(manifest)}, "main.ts": {Data: []byte(`
export async function ingest(args, ctx) {
  const out = { auth: args.headers.authorization ?? null, wmi: Object.keys(ctx.wmi).length };
  try { out.secret = await ctx.secrets.get("x"); } catch (e) { out.secret = e.message; }
  if (args.body === "fail") throw new Error("internal detail: db password is hunter2");
  return out;
}
export async function view(_, ctx) {
  try { await ctx.store.put("k", 1); return "stored"; } catch (e) { return e.message; }
}
export async function deploy(args, ctx) {
  try { await ctx.containers.deploy(args.environmentId, { name: "x", image: "x" }); return "deployed"; } catch (e) { return e.message; }
}
`)}})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// installOfficial installs a bundle as the official catalog would, for
// plugins in the official namespace.
func installOfficial(t *testing.T, m *Module, b *pluginkit.Bundle) Installed {
	t.Helper()
	ctx := context.Background()
	packed, err := b.Pack()
	if err != nil {
		t.Fatal(err)
	}
	manifest, _ := json.Marshal(b.Manifest)
	if _, err := m.DB.Exec(ctx, `INSERT INTO plugins(id,version,tier,source,source_name,manifest,digest,bundle,sha256,installed_by) VALUES($1,$2,'official',$3,'WeManageIt',$4,$5,$6,$7,'admin')`,
		b.Manifest.ID, b.Manifest.Version, OfficialID, manifest, b.Manifest.Digest(), packed, pluginkit.SHA256(packed)); err != nil {
		t.Fatal(err)
	}
	p, _, err := m.Plugin(ctx, b.Manifest.ID)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// TestHookHardening runs hooks end to end: the key is checked before
// Deno starts, unknown connections are refused, the run acts for nobody,
// and errors stay generic.
func TestHookHardening(t *testing.T) {
	m, _ := testModule(t)
	path := deno(t)
	m.Deno = func() string { return path }
	ctx := context.Background()
	m.Operations = func() []Operation {
		return []Operation{{Name: "listEnvironments", Method: "GET", Path: "/api/environments", Title: "List environments", Access: "viewer"}}
	}
	m.APIBase = func() string { return "http://127.0.0.1:1" }
	m.Host.PublicURL = func(context.Context) string { return "https://manage.example.com" }
	p := installBundle(t, m, hookBundle(t, "dev.example.hooked", "1.0.0", `[{"id":"plain","handler":"ingest"},{"id":"trusted","handler":"ingest","authorization":true,"host":["secrets"]}]`))
	hook := func(id, key, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "/", strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer service-token")
		r.Header.Set("Cookie", "wmi_session=x")
		r.SetPathValue("plugin", p.ID)
		r.SetPathValue("hook", id)
		r.SetPathValue("conn", "default")
		r.SetPathValue("key", key)
		r.RemoteAddr = "192.0.2.10:5555"
		w := httptest.NewRecorder()
		m.hook(w, r)
		return w
	}
	// Not set up yet: no hook, whatever the key.
	if w := hook("plain", "x", "{}"); w.Code != 404 {
		t.Fatalf("an unconfigured plugin's hook: %d %s", w.Code, w.Body)
	}
	if w := serve(t, m.saveConnection, "PUT", "/", ConnectionInput{Values: map[string]string{"region": "eu"}, Revision: p.Revision}, map[string]string{"id": p.ID}); w.Code != 200 {
		t.Fatalf("connection: %d %s", w.Code, w.Body)
	}
	key, err := m.hookKey(ctx, p.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", "nope", strings.Repeat("a", len(key))} {
		if w := hook("plain", bad, "{}"); w.Code != 404 {
			t.Fatalf("key %q: %d %s", bad, w.Code, w.Body)
		}
	}
	if w := hook("missing", key, "{}"); w.Code != 404 {
		t.Fatalf("an unknown hook: %d", w.Code)
	}
	// The run acts for nobody: no credentials, no Authorization, no secrets.
	w := hook("plain", key, "{}")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"auth":null`) || !strings.Contains(w.Body.String(), `"wmi":0`) || !strings.Contains(w.Body.String(), "acts for nobody") {
		t.Fatalf("plain hook: %d %s", w.Code, w.Body)
	}
	// A hook that asks gets the service's token and the plugin's secrets.
	if w := hook("trusted", key, "{}"); w.Code != 200 || !strings.Contains(w.Body.String(), `"auth":"Bearer service-token"`) || !strings.Contains(w.Body.String(), `"secret":""`) {
		t.Fatalf("trusted hook: %d %s", w.Code, w.Body)
	}
	// Errors stay in Core.
	if w := hook("plain", key, "fail"); w.Code != 400 || strings.Contains(w.Body.String(), "hunter2") {
		t.Fatalf("a failing hook: %d %s", w.Code, w.Body)
	}
	// The address carries the key.
	res, err := m.Run(platform.WithUser(withInvocation(ctx, invocation{Caller: &Caller{ID: admin.ID, Username: admin.Username, Role: "admin"}}), admin), p.ID, "view", nil)
	if err != nil || !strings.Contains(res.Error+string(res.Result), "read handler may not") {
		t.Fatalf("a read handler must not write: %+v %v", res, err)
	}
	// containers.deploy reaches only servers the connection names or an
	// administrator chose.
	m.Host.DeployContainer = func(context.Context, string, json.RawMessage, io.Writer) (string, error) { return "", nil }
	deploy := func(caller *Caller, env string) string {
		t.Helper()
		res, err := m.Run(withInvocation(platform.WithUser(ctx, admin), invocation{Caller: caller}), p.ID, "deploy", map[string]any{"environmentId": env})
		if err != nil || res.Error != "" {
			t.Fatalf("deploy: %+v %v", res, err)
		}
		return string(res.Result)
	}
	if got := deploy(&Caller{ID: admin.ID, Username: admin.Username, Role: "admin"}, "env-1"); got != `"deployed"` {
		t.Fatalf("an administrator's choice: %s", got)
	}
	if got := deploy(nil, "env-2"); !strings.Contains(got, "may only change servers") {
		t.Fatalf("a server nobody chose: %s", got)
	}
	if got := deploy(nil, "env-1"); got != `"deployed"` {
		t.Fatalf("a server an administrator chose before: %s", got)
	}
}

// TestPluginIdentity covers the official namespace, consent for new grants
// and replacing a plugin from another source.
func TestPluginIdentity(t *testing.T) {
	m, db := testModule(t)
	ctx := context.Background()
	m.Operations = func() []Operation {
		return []Operation{{Name: "listEnvironments", Method: "GET", Path: "/api/environments", Title: "List environments", Access: "viewer"}}
	}
	upload := func(b *pluginkit.Bundle) (*httptest.ResponseRecorder, Upload) {
		packed, _ := b.Pack()
		w := serve(t, m.upload, "POST", "/", packed, nil)
		var up Upload
		json.Unmarshal(w.Body.Bytes(), &up)
		return w, up
	}
	if w, _ := upload(hookBundle(t, "wemanageit.mailcow", "9.9.9", `[]`)); w.Code != 400 || !strings.Contains(w.Body.String(), "reserved for official plugins") {
		t.Fatalf("the official namespace: %d %s", w.Code, w.Body)
	}
	raw, _ := json.Marshal(installPayload{InstallInput: InstallInput{Source: "upload:x", ID: "wemanageit.mailcow"}, Tier: TierLocal})
	if err := m.runInstall(ctx, raw, &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "reserved") {
		t.Fatalf("the install itself must refuse the namespace too: %v", err)
	}

	p := installBundle(t, m, hookBundle(t, "dev.example.hooked", "1.0.0", `[{"id":"plain","handler":"ingest"}]`))
	m.StorePut(ctx, p.ID, "kept", json.RawMessage(`1`), nil)
	// An update asking for more needs consent to exactly that.
	_, up := upload(hookBundle(t, p.ID, "1.1.0", `[{"id":"plain","handler":"ingest","host":["secrets"]}]`))
	in := InstallInput{Source: up.Source, ID: up.Manifest.ID, Version: up.Manifest.Version, Digest: up.Digest}
	w := serve(t, m.install, "POST", "/", in, nil)
	if w.Code != 409 || !strings.Contains(w.Body.String(), `"grants":["hook:plain:host:secrets"]`) {
		t.Fatalf("an update adding a grant: %d %s", w.Code, w.Body)
	}
	in.Grants = up.Grants
	if w := serve(t, m.install, "POST", "/", in, nil); w.Code != 202 {
		t.Fatalf("an update with consent: %d %s", w.Code, w.Body)
	}

	// Another source is another plugin: replacing it needs confirming, and
	// wipes what the old one kept.
	// The queued install is not run here; let the next one queue.
	db.Exec(ctx, `DELETE FROM jobs`)
	db.Exec(ctx, `UPDATE plugins SET source='00000000-0000-4000-8000-0000000000aa',source_name='Example catalog' WHERE id=$1`, p.ID)
	in.Grants = nil
	w = serve(t, m.install, "POST", "/", in, nil)
	if w.Code != 409 || !strings.Contains(w.Body.String(), `"replaceSource":true`) {
		t.Fatalf("an install from another source: %d %s", w.Code, w.Body)
	}
	in.ReplaceSource, in.Grants = true, up.Grants
	if w := serve(t, m.install, "POST", "/", in, nil); w.Code != 202 {
		t.Fatalf("a confirmed replacement: %d %s", w.Code, w.Body)
	}
	raw, _ = json.Marshal(installPayload{InstallInput: InstallInput{Source: up.Source, ID: up.Manifest.ID, Version: up.Manifest.Version, Digest: up.Digest}, Tier: TierLocal, SourceName: "Uploaded file", Actor: "admin"})
	if err := m.runInstall(ctx, raw, &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "not confirmed") {
		t.Fatalf("an unconfirmed replacement must install nothing: %v", err)
	}
	raw, _ = json.Marshal(installPayload{InstallInput: in, Tier: TierLocal, SourceName: "Uploaded file", Actor: "admin"})
	var out bytes.Buffer
	if err := m.runInstall(ctx, raw, &out); err != nil || !strings.Contains(out.String(), "wiped") {
		t.Fatalf("replacement: %v %s", err, out.String())
	}
	if item, _ := m.StoreGet(ctx, p.ID, "kept"); item != nil {
		t.Fatal("a replaced plugin's stored data must be wiped")
	}
}

// TestLegacyUnsealOwnRows: legacy.unseal opens only values the plugin's
// earlier tables hold.
func TestLegacyUnsealOwnRows(t *testing.T) {
	m, db := testModule(t)
	ctx := context.Background()
	db.Exec(ctx, `CREATE TABLE edge_connections(id text PRIMARY KEY,api_key text)`)
	own := m.Vault.Seal("old-key")
	db.Exec(ctx, `INSERT INTO edge_connections VALUES('c1',$1)`, own)
	if held, err := m.legacyHolds(ctx, "edge_", own); err != nil || !held {
		t.Fatalf("its own value: %v %v", held, err)
	}
	if held, _ := m.legacyHolds(ctx, "edge_", m.Vault.Seal("someone else's")); held {
		t.Fatal("a value from elsewhere must not be unsealed")
	}
	if held, _ := m.legacyHolds(ctx, "other_", own); held {
		t.Fatal("another plugin's prefix must not open it")
	}
}
