package plugins

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/pluginkit"
	"wemanageit/internal/secretscan"
)

// wrapper runs one handler: it reads the call from stdin's first line,
// keeps stdout for JSON lines (console output goes to stderr) and reports
// errors as data. With a token (core), it gives the handler ctx.wmi and
// sends requests to relayed hosts through Core. For API 3 the rest of
// stdin and stdout carry host function calls (host.go); the last stdout
// line is the outcome.
const wrapper = `// The call is the first line on stdin.
const readLine = async () => {
  const reader = Deno.stdin.readable.getReader();
  const parts = [];
  let size = 0;
  for (;;) {
    const { value, done } = await reader.read();
    if (done) break;
    const end = value.indexOf(10);
    parts.push(end < 0 ? value : value.subarray(0, end));
    size += parts[parts.length - 1].length;
    if (end >= 0) break;
  }
  reader.releaseLock();
  const all = new Uint8Array(size);
  let at = 0;
  for (const p of parts) { all.set(p, at); at += p.length; }
  return new TextDecoder().decode(all);
};
const call = JSON.parse(await readLine());
for (const k of ["log", "info", "debug", "table"]) console[k] = (...a) => console.error(...a);
const core = call.core ?? null;
const directFetch = globalThis.fetch;
const toBase64 = (bytes) => {
  let s = "";
  for (let i = 0; i < bytes.length; i += 0x8000) s += String.fromCharCode(...bytes.subarray(i, i + 0x8000));
  return btoa(s);
};
const fromBase64 = (text) => Uint8Array.from(atob(text), (c) => c.charCodeAt(0));
// Requests to hosts relayed through an agent go to Core's relay; others
// leave directly, limited to the plugin's declared hosts.
if (core && core.relay.length > 0) {
  globalThis.fetch = async (input, init) => {
    const req = new Request(input, init);
    const u = new URL(req.url);
    if (!core.relay.includes(u.host) && !core.relay.includes(u.hostname)) return directFetch(req);
    const body = req.method === "GET" || req.method === "HEAD" ? "" : toBase64(new Uint8Array(await req.arrayBuffer()));
    const res = await directFetch(core.base + "/api/plugin-runtime/relay", {
      method: "POST",
      headers: { "Authorization": "Bearer " + core.token, "Content-Type": "application/json", "X-WMI-Request": "1" },
      body: JSON.stringify({ method: req.method, url: req.url, headers: [...req.headers], body }),
      signal: req.signal,
    });
    const out = await res.json().catch(() => ({}));
    if (!res.ok) throw new TypeError(out.error ?? ("The relay answered " + res.status));
    const empty = req.method === "HEAD" || [101, 204, 205, 304].includes(out.status);
    return new Response(empty ? null : fromBase64(out.body), { status: out.status, headers: out.headers });
  };
}
// WebSockets to pinned or credentialed hosts go through Core's socket
// relay (API 6), which trusts only the pinned certificate and adds the
// credential it holds; the call's token is the sub-protocol.
if (core && (core.sockets ?? []).length > 0 && globalThis.WebSocket) {
  const Native = globalThis.WebSocket;
  globalThis.WebSocket = class extends Native {
    constructor(address, protocols) {
      const u = new URL(String(address));
      if (!core.sockets.includes(u.host) && !core.sockets.includes(u.hostname)) {
        super(address, protocols);
        return;
      }
      const relay = new URL(core.base);
      relay.protocol = relay.protocol === "https:" ? "wss:" : "ws:";
      relay.pathname = "/hooks/plugin-runtime/socket";
      relay.search = "";
      relay.searchParams.set("url", u.toString());
      const asked = protocols === undefined ? [] : [].concat(protocols);
      if (asked.length) relay.searchParams.set("protocols", asked.join(","));
      super(relay.toString(), [core.token]);
    }
  };
}
// ctx.wmi.<operation>(params, body) calls a declared WeManageIt operation
// as the administrator using the plugin: params fill the path, the rest
// become the query, and body is sent as JSON.
const wmiClient = () => {
  const wmi = {};
  for (const [name, op] of Object.entries(core?.operations ?? {})) {
    wmi[name] = async (params = {}, body) => {
      const rest = { ...params };
      const path = op.path.replace(/\{(\w+)(\.\.\.)?\}/g, (_, key, many) => {
        if (rest[key] === undefined || rest[key] === null || rest[key] === "") throw new Error(name + ": " + key + " is required");
        const v = String(rest[key]);
        delete rest[key];
        return many ? v.split("/").map(encodeURIComponent).join("/") : encodeURIComponent(v);
      });
      const query = new URLSearchParams();
      for (const [k, v] of Object.entries(rest)) {
        if (v === undefined || v === null) continue;
        for (const one of Array.isArray(v) ? v : [v]) query.append(k, String(one));
      }
      // X-WMI-Request: Core refuses other methods than GET without it
      // (server.Security), bearer token or not.
      const headers = { "Authorization": "Bearer " + core.token, "X-WMI-Request": "1" };
      if (body !== undefined) headers["Content-Type"] = "application/json";
      const qs = query.toString();
      const res = await directFetch(core.base + path + (qs ? "?" + qs : ""), { method: op.method, headers, body: body === undefined ? undefined : JSON.stringify(body) });
      const text = await res.text();
      let data = null;
      try { data = text ? JSON.parse(text) : null; } catch { data = text; }
      if (!res.ok) throw new Error(name + ": " + (data?.error ?? data?.message ?? ("HTTP " + res.status)));
      return data;
    };
  }
  return wmi;
};
// The rest of stdin answers host function calls.
let reader = null, buffered = "";
async function line() {
  for (;;) {
    const i = buffered.indexOf("\n");
    if (i >= 0) {
      const l = buffered.slice(0, i);
      buffered = buffered.slice(i + 1);
      return l;
    }
    reader ??= Deno.stdin.readable.pipeThrough(new TextDecoderStream()).getReader();
    const { value, done } = await reader.read();
    if (done) {
      const l = buffered;
      buffered = "";
      return l || null;
    }
    buffered += value;
  }
}
const out = Deno.stdout.writable.getWriter();
const encoder = new TextEncoder();
let sending = Promise.resolve();
const send = (v) => (sending = sending.then(() => out.write(encoder.encode(JSON.stringify(v) + "\n"))));
let sequence = 0, pumping = false;
const pending = new Map();
async function pump() {
  if (pumping) return;
  pumping = true;
  while (pending.size) {
    const l = await line();
    if (l === null) {
      for (const p of pending.values()) p.reject(new Error("Core stopped answering"));
      pending.clear();
      break;
    }
    const answer = JSON.parse(l);
    const p = pending.get(answer.id);
    if (!p) continue;
    pending.delete(answer.id);
    if (answer.error !== undefined) p.reject(new Error(answer.error));
    else p.resolve(answer.result ?? null);
  }
  pumping = false;
}
function host(fn, ...args) {
  const id = ++sequence;
  const answer = new Promise((resolve, reject) => pending.set(id, { resolve, reject }));
  send({ rpc: id, fn, args });
  pump();
  return answer;
}
// makeContext builds the handler's second argument.
function makeContext(call) {
  const ctx = { connection: call.connection, handler: call.handler, wmi: wmiClient() };
  if (!call.host) return ctx;
  Object.assign(ctx, {
    connectionId: call.host.connectionId ?? "",
    caller: call.host.caller ?? null,
    store: {
      get: (key) => host("store.get", key),
      put: (key, value, o = {}) => host("store.put", key, value, o.version ?? null),
      delete: (key, o = {}) => host("store.delete", key, o.version ?? null),
      list: (prefix = "", o = {}) => host("store.list", prefix, o.after ?? "", o.limit ?? 1000),
    },
    secrets: {
      get: (name) => host("secrets.get", name),
      put: (name, value) => host("secrets.put", name, value),
      delete: (name) => host("secrets.delete", name),
    },
    log: (...a) => void send({ rpc: 0, fn: "log", args: [a.map((x) => typeof x === "string" ? x : JSON.stringify(x)).join(" ")] }),
    hookUrl: (id) => call.host.hooks?.[id] ?? "",
    webhookUrl: (id) => call.host.webhooks?.[id] ?? "",
    alerts: {
      raise: (a) => host("alerts.raise", a), resolve: (key, message = "") => host("alerts.resolve", key, message),
      acknowledge: (key, o = {}) => host("alerts.acknowledge", key, o), unacknowledge: (key, o = {}) => host("alerts.unacknowledge", key, o),
    },
    scope: call.host.scope ?? null,
    connectionMeta: call.host.connectionMeta ?? {},
    workspace: call.host.workspace ?? null,
    tenant: call.host.tenant ?? null,
    logs: { write: (lines) => host("logs.write", lines) },
    session: { baseUrl: (forHost) => host("session.baseUrl", forHost) },
    metrics: { write: (samples) => host("metrics.write", samples) },
    search: { upsert: (type, docs) => host("search.upsert", type, docs), remove: (type, ids = null) => host("search.remove", type, ids) },
    audit: (e) => host("audit", e),
    exposureChanged: () => host("exposure.changed"),
    rights: { holds: (id) => host("rights.holds", id) },
    identity: {
      users: () => host("identity.users"),
      providers: () => host("identity.providers"),
      grant: (user, role, owner) => host("identity.grant", user, role, owner),
      revoke: (user, owner) => host("identity.revoke", user, owner),
    },
    containers: {
      deploy: (environmentId, spec) => host("containers.deploy", environmentId, spec),
      remove: (environmentId, name) => host("containers.remove", environmentId, name),
    },
    backups: {
      plan: (id) => host("backups.plan", id),
      restore: (id, digest, confirm) => host("backups.restore", id, digest, confirm),
      state: (servers) => host("backupState.read", servers ?? []),
      apps: () => host("backupState.apps"),
    },
    servers: {
      state: () => host("servers.state"),
    },
    files: {
      list: (folder) => host("files.list", folder),
      read: (folder, name = "") => host("files.read", folder, name),
      write: (folder, name, content, o = {}) => host("files.write", folder, name, content, o),
    },
    legacy: {
      tables: () => host("legacy.tables"),
      rows: (table, offset = 0) => host("legacy.rows", table, offset),
      unseal: (value) => host("legacy.unseal", value),
      connection: (id, name, values) => host("legacy.connection", id, name, values),
    },
  });
  // ctx.wmi.logs and ctx.wmi.metrics name the same writers (API 6).
  for (const k of ["logs", "metrics"]) if (!(k in ctx.wmi)) Object.defineProperty(ctx.wmi, k, { value: ctx[k], enumerable: false });
  return ctx;
}
let outcome;
try {
  const mod = await import("./" + call.file);
  const fn = mod[call.export];
  if (typeof fn !== "function") throw new Error(call.file + " does not export " + call.export);
  const result = await fn(call.args ?? {}, makeContext(call));
  // A file's bytes travel as base64 (API 4).
  const file = result?.file;
  if (file && file.bytes instanceof Uint8Array) {
    file.base64 = toBase64(file.bytes);
    delete file.bytes;
  }
  outcome = { ok: true, result: result === undefined ? null : result };
} catch (e) {
  outcome = { ok: false, error: String(e?.message ?? e) };
}
await send(outcome);
await out.close();
Deno.exit(0);
`

const wrapperFile = "__wmi_plugin_main.js"

// Result is what a handler returned, or the error it reported.
type Result struct {
	Result json.RawMessage `json:"result,omitempty"`
	Error  string          `json:"error,omitempty"`
	// Logs is the end of what the handler printed, kept when it failed.
	Logs string `json:"logs,omitempty"`
	// File is the file in Result, checked (API 4).
	File *File `json:"-"`
	// Secret is the label of a secret in Result, shown once (API 5).
	Secret string `json:"-"`
}

// Run calls a handler of an installed plugin with the plugin's saved
// connection. The handler runs in Deno with no environment, read access to
// the plugin's own files only, and network access to the declared hosts.
func (m *Module) Run(ctx context.Context, id, handler string, args map[string]any) (Result, error) {
	called, _ := invocationFrom(ctx)
	revision := m.revision(ctx, id, called.Connection)
	var packed []byte
	if err := m.DB.QueryRow(ctx, `SELECT bundle FROM plugins WHERE id=$1`, id).Scan(&packed); err != nil {
		return Result{}, errNotInstalled
	}
	p, values, err := m.Plugin(ctx, id)
	if err != nil {
		return Result{}, err
	}
	h, ok := p.Manifest.Handlers[handler]
	if !ok {
		return Result{}, fmt.Errorf("%s has no handler %q", p.Manifest.Name, handler)
	}
	inv, _ := invocationFrom(ctx)
	inv.Tier, inv.Mode = p.Tier, h.Mode
	if h.CallerEmail && p.Manifest.API >= 15 {
		// The person's own address, for this handler only (API 15), and
		// only for a person's own call (or one approved for them, which
		// uses the requester's address): never for a Flow, a schedule, a
		// hook or a run Core makes itself, which have nobody at the
		// keyboard. Core does not record whether an address was verified.
		if inv.Caller == nil || inv.Caller.ID == "" || !inv.Guarded || inv.Purpose != "" || inv.Hook != nil || inv.ForCore || inv.Install {
			return Result{Error: fmt.Sprintf("%s runs only when a person calls it, since it uses their own email address", handler)}, nil
		}
		c := *inv.Caller
		_ = m.DB.QueryRow(ctx, `SELECT COALESCE(email,'') FROM users WHERE id::text=$1`, c.ID).Scan(&c.Email)
		inv.Caller = &c
	}
	forTenant := inv.Tenant > tenant.Platform
	if forTenant {
		if err := m.placeTenant(ctx, &p, &inv); err != nil {
			return Result{}, err
		}
	} else if err := m.placeRun(ctx, &p, &inv); err != nil {
		return Result{}, err
	}
	if inv.Owner != "" && platform.ContextUser(ctx).ID == "" {
		// A workspace's connection never acts as the administrator who
		// installed the plugin: its background runs and hooks act for
		// nobody, so ctx.wmi is empty and relayed hosts use an egress-only
		// token (access.go).
		ctx = platform.WithUser(ctx, platform.User{})
	} else if inv.Nobody {
		ctx = platform.WithUser(ctx, platform.User{})
	} else if inv.Hook != nil && inv.Hook.ActAs != "installer" {
		// A hook acts for nobody unless its manifest asks to act for the
		// administrator who installed the plugin.
		ctx = platform.WithUser(ctx, platform.User{})
	} else if platform.ContextUser(ctx).ID == "" {
		// Jobs, schedules and start-up act for someone too (host.go).
		ctx = platform.WithUser(ctx, m.actingUser(ctx, &p, inv))
	}
	switch {
	case inv.Install && handler == p.Manifest.Install:
		// The install handler runs before there is any connection.
		values, p.Configured = map[string]string{}, true
	case inv.TenantOwned:
		if values, p.Configured, err = m.tenantValues(ctx, &p, inv.Tenant, inv.Connection); err != nil {
			return Result{}, err
		}
	case p.Manifest.Connection.Multiple:
		// A named connection's values (connections.go).
		if values, p.Configured, err = m.connectionValues(ctx, &p, inv.Connection); err != nil {
			return Result{}, err
		}
	}
	if !p.Configured {
		return Result{}, fmt.Errorf("Connect %s first: its setup is incomplete", p.Manifest.Name)
	}
	if !forTenant {
		inv.Environments = m.environments(ctx, &p, inv.Connection, values, inv, args)
		inv.Binds = chosenBinds(&p.Manifest, values)
	}
	ctx = withInvocation(ctx, inv)
	b, err := pluginkit.Read(packed)
	if err != nil {
		return Result{}, err
	}
	timeout := m.ReadTimeout
	switch {
	case h.Mode == "write", h.Mode == "read" && inv.ForCore:
		// Reads Core runs for a contribution may import first, as plans do.
		timeout = m.WriteTimeout
	case h.Mode == "job" && h.Timeout > 0:
		timeout = time.Duration(h.Timeout) * time.Second
	case h.Mode == "job":
		timeout = 10 * time.Minute
	}
	asked := ctx
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	res, err := m.execute(ctx, b, handler, h, args, values)
	// A read nobody waited for says nothing about the connection.
	if inv.counts(h) && asked.Err() == nil {
		problem := res.Error
		if err != nil {
			problem = err.Error()
		}
		m.recordRead(asked, id, inv.Connection, handler, revision, problem)
	}
	if err == nil && res.Error == "" && p.Manifest.API >= 4 {
		// A returned file is checked before it leaves Core (files.go).
		raw, f, ferr := normalizeFile(res.Result)
		if ferr != nil {
			return Result{Error: ferr.Error()}, nil
		}
		res.Result, res.File = raw, f
	}
	if err == nil && res.Error == "" && p.Manifest.API >= 5 {
		// So is a secret, shown once (secrets.go).
		label, serr := checkSecret(res.Result)
		if serr != nil {
			return Result{Error: serr.Error()}, nil
		}
		res.Secret = label
	}
	return res, err
}

func (m *Module) execute(ctx context.Context, b *pluginkit.Bundle, name string, h pluginkit.Handler, args map[string]any, values map[string]string) (Result, error) {
	deno, err := exec.LookPath(m.Deno())
	if err != nil {
		return Result{}, errors.New("Deno is not installed on Core, so plugins cannot run. Install Deno 2 or set DENO_BIN.")
	}
	// The plugin's files are extracted once per bundle (bundles.go), so
	// Deno's cache keeps their compiled code; each call gets its own home
	// directory, which holds a connection's CA certificates. Runs as nobody
	// keep all three under a directory of their own (runtime_sandbox.go).
	denyRanges, bwrap := probeDeno(ctx, deno)
	if ctx.Err() != nil {
		return Result{Error: denoUnsure}, nil
	}
	conf := confinement{Bwrap: bwrap, Nobody: !bwrap && runningAsRoot()}
	denoDir := m.DenoDir
	if denoDir == "" {
		denoDir = filepath.Join(os.TempDir(), "wemanageit-plugin-deno")
	}
	bundles, temp := m.bundleRoot(), ""
	if conf.Nobody {
		root, err := nobodyRoot()
		if err != nil {
			return Result{}, fmt.Errorf("The plugin sandbox could not be prepared: %v", err)
		}
		bundles, temp, denoDir = filepath.Join(root, "bundles"), root, filepath.Join(root, "deno")
		if err = os.MkdirAll(denoDir, 0o700); err == nil {
			err = os.Lchown(denoDir, pluginUID, pluginGID)
		}
		if err != nil {
			return Result{}, fmt.Errorf("The plugin sandbox could not be prepared: %v", err)
		}
	}
	code, err := m.bundleDirIn(bundles, b)
	if err != nil {
		return Result{}, err
	}
	dir, err := os.MkdirTemp(temp, "wmi-plugin-*")
	if err != nil {
		return Result{}, err
	}
	defer os.RemoveAll(dir)
	connection, certificates, err := m.connectionInput(ctx, b.Manifest, values, dir)
	if err != nil {
		return Result{}, err
	}
	if conf.Nobody {
		if err = letNobodyIn(bundles); err == nil {
			err = letNobodyRead(code)
		}
		if err == nil {
			err = giveToNobody(dir)
		}
		if err != nil {
			return Result{}, fmt.Errorf("The plugin sandbox could not be prepared: %v", err)
		}
	}
	inv, _ := invocationFrom(ctx)
	if b.Manifest.API >= 11 && h.NeedsPerson() && !inv.Guarded {
		// A guarded action runs only after Core checked it for the person
		// calling (guard.go), whatever path reached it: a Builder node, a
		// Flow step, a provisioner or a queued job that skipped call().
		return Result{Error: fmt.Sprintf("%s runs only when a person calls it and Core's checks for it pass", name)}, nil
	}
	if b.Manifest.API >= 12 && b.Manifest.IsConsoleOpen(name) && !inv.Console {
		// A console's open handler returns what Core dials with, such as a
		// short-lived token: Core alone runs it (consoles.go), never the
		// page, a Flow or anything else that would hand its answer on.
		return Result{Error: fmt.Sprintf("%s opens a console; only WeManageIt runs it", name)}, nil
	}
	if c := b.Manifest.CoreContribution(name); c != "" && inv.Contribution != c {
		// Publishing, mesh and site route handlers run only when Core runs them for
		// their contribution, after its own checks (publish.go): never from
		// the call route, a Flow, a schedule or a page (review PX7 1).
		return Result{Error: fmt.Sprintf("%s serves contributes.%s; only WeManageIt runs it", name, c)}, nil
	}
	// rights.holds answers only a guarded action's run: one whose own
	// right, switch or Change Calendar Core checked for its person (API 12).
	_, _, node := b.Manifest.GuardedOperation(name)
	inv.Holds = b.Manifest.API >= 12 && inv.Guarded && (h.NeedsPerson() && (h.Mode == "write" || h.Mode == "job") || node)
	var g grant
	if inv.NotifyHosts != nil {
		// A Notifications handler reaches only the hosts its source or
		// Channel names (API 8, notify8.go), which an administrator typed
		// and so may be on a private network; it gets no Core token.
		g = grant{Direct: inv.NotifyHosts, Named: true, revoke: func() {}}
	} else if g, err = m.grantCall(ctx, b.Manifest.ID, b.Manifest, values); err != nil {
		return Result{Error: err.Error()}, nil
	}
	defer g.revoke()
	call := map[string]any{"file": h.File, "export": h.Export, "handler": name, "args": args, "connection": connection, "core": g.Core}
	inv.Plugin = b.Manifest
	if b.Manifest.API >= 3 {
		call["host"] = m.hostInput(ctx, inv)
	}
	input, err := json.Marshal(call)
	if err != nil {
		return Result{}, err
	}
	memory := m.MemoryMB
	if memory <= 0 {
		memory = pluginMemoryMB
	}
	flags := []string{"run", "--quiet", "--no-prompt", "--no-config", "--no-remote", "--no-npm", "--no-lock", "--allow-read=" + code + "," + dir,
		fmt.Sprintf("--v8-flags=--max-old-space-size=%d", memory)}
	hosts := append([]string{}, g.Direct...)
	if g.Host != "" {
		hosts = append(hosts, g.Host)
	}
	if len(hosts) > 0 {
		if len(g.Direct) > 0 && denyRanges == unsure {
			return Result{Error: denoUnsure}, nil
		}
		if len(g.Direct) > 0 && denyRanges != yes {
			return Result{Error: "This Deno cannot keep plugins away from private and metadata addresses (--deny-net with address ranges); update Deno to run plugins that reach hosts directly"}, nil
		}
		flags = append(flags, "--allow-net="+strings.Join(hosts, ","))
		if denyRanges == yes {
			flags = append(flags, "--deny-net="+strings.Join(denyNet(hosts, g.Named), ","))
		}
	}
	argv := conf.command(deno, append(flags, wrapperFile), code, dir, denoDir, len(hosts) > 0)
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Dir = code
	cmd.Env = []string{"DENO_DIR=" + denoDir, "NO_COLOR=1", "DENO_NO_UPDATE_CHECK=1", "HOME=" + dir}
	if runtime.GOOS == "windows" {
		// Windows networking needs the system root.
		cmd.Env = append(cmd.Env, "SystemRoot="+os.Getenv("SystemRoot"), "USERPROFILE="+dir)
	}
	if certificates != "" {
		// Requests trust a connection's CA as well as the public roots.
		cmd.Env = append(cmd.Env, "DENO_CERT="+certificates)
	}
	var stderr limited
	stderr.max = 16 << 10
	cmd.Stderr = &stderr
	cmd.WaitDelay = 5 * time.Second
	platform.IsolateCommand(cmd)
	if conf.Nobody {
		runAsNobody(cmd)
	}
	last, over, runErr := m.converse(ctx, cmd, input, inv, &stderr)
	if ctx.Err() != nil {
		return Result{}, errors.New("The plugin did not answer in time")
	}
	var reply struct {
		OK     bool            `json:"ok"`
		Result json.RawMessage `json:"result"`
		Error  string          `json:"error"`
	}
	if over || json.Unmarshal(last, &reply) != nil {
		msg := "The plugin's handler failed"
		if runErr != nil {
			msg += ": " + runErr.Error()
		}
		if over {
			msg = "The plugin returned more than 8 MiB"
		}
		return Result{Error: msg, Logs: tail(stderr.String())}, nil
	}
	if !reply.OK {
		return Result{Error: reply.Error, Logs: tail(stderr.String())}, nil
	}
	return Result{Result: reply.Result}, nil
}

// fieldValue gives handlers numbers and booleans as such.
func fieldValue(f pluginkit.Field, v string) any {
	if x, ok := connectionValue6(f, v); ok {
		return x
	}
	switch f.Type {
	case "number":
		if n, err := strconv.ParseFloat(v, 64); err == nil {
			return n
		}
		return nil
	case "boolean":
		return v == "true"
	}
	return v
}

func tail(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 4000 {
		s = "…" + s[len(s)-4000:]
	}
	return s
}

// limited keeps up to max bytes and notes when more arrived. The buffer is
// a named field, as an embedded one's ReadFrom would let io.Copy go around
// Write and so around the limit.
type limited struct {
	buf  bytes.Buffer
	max  int
	over bool
}

func (l *limited) String() string { return l.buf.String() }

func (l *limited) Write(p []byte) (int, error) {
	if room := l.max - l.buf.Len(); room < len(p) {
		l.over = true
		if room > 0 {
			l.buf.Write(p[:room])
		}
		return len(p), nil
	}
	return l.buf.Write(p)
}

// CallInput is a handler call's input.
type CallInput struct {
	Args map[string]any `json:"args"`
	// Connection names the connection of a plugin with several (API 3).
	Connection string `json:"connection,omitempty"`
	// Scope names the connection's scope the call is for, and Confirmed
	// is the text the person typed for a confirmText (API 6).
	Scope     string `json:"scope,omitempty"`
	Confirmed string `json:"confirmed,omitempty"`
}

// call runs a handler for the plugin's page. Write handlers are recorded
// in Activity with their outcome. Instance administrators may call any
// handler; with API 6, members of a connection's workspace may call what
// their own role there allows (workspaces.go).
func (m *Module) call(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin", "operator", "viewer") {
		return
	}
	var in CallInput
	if !platform.Decode(w, r, &in) {
		return
	}
	id, handler := r.PathValue("id"), r.PathValue("handler")
	p, own, err := m.Plugin(r.Context(), id)
	if b, ok := m.Builtins[id]; err != nil && ok && b != nil && b.Handle != nil {
		// A retired plugin built into Core answers its old call route.
		b.Handle(w, r, in.Connection, handler, in.Args, in.Confirmed)
		return
	}
	if err != nil {
		if !ownAdmin(r.Context()) {
			// Others learn nothing about what is installed.
			platform.Error(w, 403, "Only administrators may call plugins")
			return
		}
		platform.Error(w, 404, err.Error())
		return
	}
	h, ok := p.Manifest.Handlers[handler]
	if !ok {
		platform.Error(w, 404, fmt.Sprintf("%s has no handler %q", p.Manifest.Name, handler))
		return
	}
	if p.Manifest.ContributionHandlers()[handler] {
		// The one list of Core-only handlers (pluginkit
		// ContributionHandlers): Work places' sources and validators, and
		// API 14's publish and mesh handlers. Core runs them itself, after
		// its own checks; the run itself refuses publish and mesh handlers
		// outside their contribution too (CoreContribution, below).
		platform.Error(w, 403, fmt.Sprintf("%q runs only where WeManageIt shows it; only WeManageIt runs it", handler))
		return
	}
	g, err := m.authorize(r.Context(), &p, in.Connection, in.Scope, neededRole(h))
	if err != nil {
		writeErr(w, err, "Could not check the connection")
		return
	}
	if p.Manifest.API >= 6 {
		if err := checkCallFields(&p.Manifest, handler, in.Args); err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
		if err := p.Manifest.CheckConfirmed(handler, in.Args, in.Confirmed); err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
	}
	// API 11: the action is on for the connection, the caller holds its
	// right, a list is within its cap and the Change Calendar allows it
	// (guard.go).
	if err := m.guard(r.Context(), &p, handler, h, in.Connection, own, in.Args, platform.CurrentUser(r)); err != nil {
		writeErr(w, err, "Could not check the action")
		return
	}
	if h.StepUp && m.Host.StepUp != nil && !m.Host.StepUp(w, r) {
		return
	}
	inv := invocation{Connection: in.Connection, Caller: callerOf(r), Workspace: g.Workspace, Owner: g.Owner, Private: g.Private, Scope: g.Scope, Guarded: true, Tool: isTool(r.Context())}
	if !g.Admin {
		inv.WorkspaceRole = g.Role
	}
	if h.Approval != nil && p.Manifest.API >= 6 {
		// Item 3: the call waits for someone else's approval (approvals.go).
		if m.requestApproval(w, r, &p, handler, h, in, inv) {
			return
		}
	}
	ctx := withInvocation(r.Context(), inv)
	if h.Mode == "job" {
		// Jobs run as Executions (background.go).
		m.queueJob(w, r, p, handler, in, inv)
		return
	}
	res, err := m.Run(ctx, id, handler, in.Args)
	if err != nil {
		msg := err.Error()
		if inv.Tool {
			msg = secretscan.Mask(msg, true)
		}
		platform.Error(w, 409, msg)
		return
	}
	if inv.Tool {
		res = maskTool(res)
	}
	if !g.Admin {
		// The handler's logs are for administrators.
		res.Logs = ""
	}
	if h.Mode == "write" || res.File != nil || res.Secret != "" {
		// Writes are recorded, and so is every file and secret that
		// leaves Core.
		outcome := "success"
		if res.Error != "" {
			outcome = "failure: " + res.Error
			if len(outcome) > 300 {
				outcome = outcome[:300]
			}
		} else if res.File != nil {
			outcome = fmt.Sprintf("success; file %s (%s, %d bytes)", res.File.Name, res.File.Type, res.File.Size)
		} else if res.Secret != "" {
			outcome = "success; secret shown: " + res.Secret
		}
		platform.Audit(m.DB, r, "plugin.call", auditResource(id, handler, h, in.Args), outcome)
	}
	platform.JSON(w, 200, res)
}

// ConnectionInput saves a plugin's connection. A blank secret keeps the
// saved one. Revision must be the plugin's current revision.
type ConnectionInput struct {
	Values   map[string]string `json:"values"`
	Revision int               `json:"revision"`
	// Confirmed is the connection's name typed, which a change to a
	// guarded field needs (API 15).
	Confirmed string `json:"confirmed,omitempty"`
}

func (m *Module) saveConnection(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in ConnectionInput
	if !platform.Decode(w, r, &in) {
		return
	}
	id := r.PathValue("id")
	p, old, err := m.Plugin(r.Context(), id)
	if err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	values, err := m.checkConnectionValues(r.Context(), &p, in.Values, old, "", false)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if m.guardFields(w, r, &p, p.Manifest.Name, in.Confirmed, old, heldConnection{Revision: in.Revision, Values: values}) {
		return
	}
	raw, _ := json.Marshal(values)
	tag, err := m.DB.Exec(r.Context(), `UPDATE plugins SET connection=$3,revision=revision+1,tested_at=NULL,test_ok=NULL,test_error='' WHERE id=$1 AND revision=$2`, id, in.Revision, m.Vault.Seal(string(raw)))
	if err != nil {
		platform.Error(w, 500, "Could not save the connection")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 409, "The plugin changed since you opened its settings; reload and try again")
		return
	}
	platform.Audit(m.DB, r, "plugin.connection", id, "success"+switchChanges(p.Manifest.Connection.Fields, old, values))
	platform.JSON(w, 200, map[string]int{"revision": in.Revision + 1})
}

// secretsFollowAddress refuses to keep a saved secret (a blank secret in
// the input) when the input moves one of the connection's addresses to
// another scheme, host or port: whoever may change the address would
// otherwise send the keys someone else saved to a server of their choice.
// Secrets are typed again with the new address.
func secretsFollowAddress(fields []pluginkit.Field, in, old map[string]string) error {
	moved := ""
	for _, f := range fields {
		if f.Type == "url" && old[f.ID] != "" && origin(old[f.ID]) != origin(in[f.ID]) {
			moved = f.Label
			break
		}
	}
	if moved == "" {
		return nil
	}
	for _, f := range fields {
		if f.Type == "secret" && old[f.ID] != "" && strings.TrimSpace(in[f.ID]) == "" {
			return fmt.Errorf("%s changed, so enter %s again: saved secrets are not sent to a new address", moved, f.Label)
		}
	}
	return nil
}

// origin is an address's scheme, host and port, lowercased.
func origin(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return strings.TrimSpace(raw)
	}
	return strings.ToLower(u.Scheme + "://" + u.Host)
}

// checkValues validates connection values against the fields. Blank
// secrets keep old values; unknown fields are refused.
func checkValues(fields []pluginkit.Field, in, old map[string]string) (map[string]string, error) {
	known := map[string]pluginkit.Field{}
	for _, f := range fields {
		known[f.ID] = f
	}
	for k := range in {
		if _, ok := known[k]; !ok {
			return nil, fmt.Errorf("Unknown setting %q", k)
		}
	}
	out := map[string]string{}
	for _, f := range fields {
		v := strings.TrimSpace(in[f.ID])
		if f.Type == "secret" && v == "" {
			v = old[f.ID]
		}
		if !shownByWhen(f, out) {
			// Hidden by its when (API 6): neither required nor saved.
			continue
		}
		if len(v) > 16<<10 {
			return nil, fmt.Errorf("%s is too long", f.Label)
		}
		if v == "" || (f.Type == "list" && v == "[]") {
			if f.Required {
				return nil, fmt.Errorf("%s is required", f.Label)
			}
			continue
		}
		if f.Type == "list" || (f.Type == "select" && f.Multiple) {
			checked, err := checkConnectionValue(f, v)
			if err != nil {
				return nil, err
			}
			out[f.ID] = checked
			continue
		}
		switch f.Type {
		case "url":
			u, err := url.Parse(v)
			if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil {
				return nil, fmt.Errorf("%s must be an http or https address", f.Label)
			}
			v = strings.TrimRight(v, "/")
		case "number":
			if _, err := strconv.ParseFloat(v, 64); err != nil {
				return nil, fmt.Errorf("%s must be a number", f.Label)
			}
		case "boolean":
			if v != "true" && v != "false" {
				return nil, fmt.Errorf("%s must be true or false", f.Label)
			}
		case "fingerprint":
			if v = pluginkit.Fingerprint(v); v == "" {
				return nil, fmt.Errorf("%s must be a SHA-256 certificate fingerprint: 64 hexadecimal digits, colons allowed", f.Label)
			}
		case "select":
			ok := false
			for _, o := range f.Options {
				ok = ok || o.Value == v
			}
			if !ok {
				return nil, fmt.Errorf("Choose one of the options for %s", f.Label)
			}
		}
		out[f.ID] = v
	}
	return out, nil
}

// TestResult is the outcome of a connection test.
type TestResult struct {
	OK     bool            `json:"ok"`
	Error  string          `json:"error,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	At     time.Time       `json:"at"`
}

func (m *Module) testConnection(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	id := r.PathValue("id")
	p, _, err := m.Plugin(r.Context(), id)
	if err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	t := TestResult{At: time.Now()}
	if p.Manifest.Connection.Test == "" {
		t.OK = p.Configured
		if !t.OK {
			t.Error = "Fill in the required settings"
		}
	} else {
		res, err := m.Run(withInvocation(r.Context(), invocation{Uncounted: true}), id, p.Manifest.Connection.Test, nil)
		switch {
		case err != nil:
			t.Error = err.Error()
		case res.Error != "":
			t.Error = res.Error
		default:
			t.OK, t.Result = true, res.Result
		}
	}
	_, _ = m.DB.Exec(r.Context(), `UPDATE plugins SET tested_at=$2,test_ok=$3,test_error=$4 WHERE id=$1`, id, t.At, t.OK, t.Error)
	platform.JSON(w, 200, t)
}
