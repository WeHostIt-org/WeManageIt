package api

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// Client operations generated for Actions: every catalog route a bearer
// credential may call. Browser-session, public and WebSocket routes are omitted.
type clientRoute struct {
	name, method, path string
	params             []string
	route              route
}

var wordSplit = regexp.MustCompile(`[^A-Za-z0-9]+`)

func methodName(title string) string {
	words := wordSplit.Split(title, -1)
	var b strings.Builder
	for _, w := range words {
		if w == "" || w == "a" || w == "an" || w == "the" {
			continue // "Create an environment" becomes createEnvironment.
		}
		if b.Len() == 0 {
			b.WriteString(strings.ToLower(w[:1]) + w[1:])
		} else {
			b.WriteString(strings.ToUpper(w[:1]) + w[1:])
		}
	}
	return b.String()
}

// templatePath writes a ServeMux wildcard such as {path...} as the plain
// template {path} used by OpenAPI and the clients. The value is still sent
// escaped; ServeMux decodes %2F in the wildcard's PathValue.
func templatePath(path string) string {
	return strings.ReplaceAll(path, "...}", "}")
}

func clientRoutes() []clientRoute {
	out := []clientRoute{}
	seen := map[string]int{}
	for _, r := range catalog {
		// Downloads and binary uploads are files, not JSON; they are sent with
		// curl or the CLI's own commands.
		if r.access == "public" || strings.HasPrefix(r.access, "session") || r.status == 101 || r.output == "File" || r.output == "EventStream" || r.input == "DatabaseArchive" || r.input == "IntelFile" {
			continue
		}
		c := clientRoute{name: methodName(r.title), method: r.method, path: templatePath(r.path), params: []string{}, route: r}
		for _, p := range strings.Split(c.path, "/") {
			if strings.HasPrefix(p, "{") {
				c.params = append(c.params, strings.Trim(p, "{}"))
			}
		}
		seen[c.name]++
		if seen[c.name] > 1 {
			c.name += fmt.Sprint(seen[c.name])
		}
		out = append(out, c)
	}
	return out
}

// Operation is a bearer-callable route under the name used by the Actions
// client and the wmi CLI.
type Operation struct {
	Name, Method, Path, Title, Note, Access, Input, Output string
	Params                                                 []string
	Status                                                 int
}

func Operations() []Operation {
	routes := clientRoutes()
	out := make([]Operation, len(routes))
	for i, c := range routes {
		out[i] = Operation{Name: c.name, Method: c.method, Path: c.path, Title: c.route.title, Note: c.route.note, Access: c.route.access, Input: c.route.input, Output: c.route.output, Params: c.params, Status: c.route.status}
	}
	return out
}

// OperationsJSON is the catalog the wmi CLI embeds, so the CLI does not link
// every server module to list and call operations.
func OperationsJSON() string {
	b, _ := json.MarshalIndent(Operations(), "", "  ")
	return string(b) + "\n"
}

// typeExpr makes unlisted properties optional for request bodies (input) only.
func typeExpr(s any, input bool) string {
	m, ok := s.(schema)
	if !ok {
		return "unknown"
	}
	if r, ok := m["$ref"].(string); ok {
		return strings.TrimPrefix(r, "#/components/schemas/")
	}
	if c, ok := m["const"]; ok {
		b, _ := json.Marshal(c)
		return string(b)
	}
	if e, ok := m["enum"].([]string); ok {
		parts := make([]string, len(e))
		for i, v := range e {
			b, _ := json.Marshal(v)
			parts[i] = string(b)
		}
		return strings.Join(parts, " | ")
	}
	if any, ok := m["anyOf"].([]any); ok {
		parts := []string{}
		for _, a := range any {
			parts = append(parts, typeExpr(a, input))
		}
		return strings.Join(parts, " | ")
	}
	switch m["type"] {
	case "string":
		return "string"
	case "integer", "number":
		return "number"
	case "boolean":
		return "boolean"
	case "null":
		return "null"
	case "array":
		inner := typeExpr(m["items"], input)
		if strings.ContainsAny(inner, " |") {
			inner = "(" + inner + ")"
		}
		return inner + "[]"
	case "object":
		props, _ := m["properties"].(schema)
		if len(props) == 0 {
			if extra, ok := m["additionalProperties"].(schema); ok {
				return "Record<string, " + typeExpr(extra, input) + ">"
			}
			return "Record<string, unknown>"
		}
		required := map[string]bool{}
		names, _ := m["required"].([]string)
		for _, n := range names {
			required[n] = true
		}
		keys := make([]string, 0, len(props))
		for k := range props {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		var b strings.Builder
		b.WriteString("{ ")
		for _, k := range keys {
			optional := "?"
			if (len(names) == 0 && !input) || required[k] {
				optional = ""
			}
			fmt.Fprintf(&b, "%s%s: %s; ", quoteKey(k), optional, typeExpr(props[k], input))
		}
		b.WriteString("}")
		return b.String()
	}
	return "unknown"
}

var identifier = regexp.MustCompile(`^[A-Za-z_$][A-Za-z0-9_$]*$`)

func quoteKey(k string) string {
	if identifier.MatchString(k) {
		return k
	}
	b, _ := json.Marshal(k)
	return string(b)
}

func outputType(r route) string {
	if r.status == 202 {
		return "Job"
	}
	if strings.HasSuffix(r.output, "[]") {
		return strings.TrimSuffix(r.output, "[]") + "[]"
	}
	if r.output == "" {
		return "unknown"
	}
	return r.output
}

func comment(lines ...string) string {
	var b strings.Builder
	b.WriteString("  /**\n")
	for _, l := range lines {
		if l != "" {
			b.WriteString("   * " + strings.ReplaceAll(l, "*/", "* /") + "\n")
		}
	}
	b.WriteString("   */\n")
	return b.String()
}

// TypeScript returns editor declarations and the Deno runtime module for the
// Actions client. Both derive from the same catalog as the OpenAPI document.
func TypeScript() (declarations, runtime string) {
	s := schemas()
	routes := clientRoutes()
	inputs := map[string]bool{}
	for _, r := range catalog {
		inputs[r.input] = true
	}
	var d strings.Builder
	d.WriteString("// Generated from the WeManageIt API catalog. Do not edit.\n\n")
	names := make([]string, 0, len(s))
	for name := range s {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		fmt.Fprintf(&d, "type %s = %s;\n", name, typeExpr(s[name], inputs[name]))
	}
	d.WriteString(`
/** Result of a command started with wmi.run(). */
interface RunResult {
  /** Process exit code; -1 when the process ended by signal. */
  code: number;
  success: boolean;
  stdout: string;
  stderr: string;
}
interface RunOptions {
  /** Working directory; defaults to the Action's temporary directory. */
  cwd?: string;
  /** Extra environment variables for the command. */
  env?: Record<string, string>;
  /** Text written to the command's standard input. */
  stdin?: string;
  /** Throw an error when the command exits unsuccessfully. Defaults to true. */
  check?: boolean;
  /** Do not echo command output into the execution log. */
  quiet?: boolean;
}
/** An API request rejected by WeManageIt. */
interface WmiError extends Error {
  status: number;
  method: string;
  path: string;
  body: unknown;
}

/**
 * WeManageIt API client, already authenticated as the user who started this run.
 * Credentials are issued per run and expire when it ends; never embed API keys.
 */
interface Wmi {
`)
	for _, c := range routes {
		args := []string{}
		for _, p := range c.params {
			args = append(args, p+": string")
		}
		if c.route.input != "" {
			optional := ""
			if c.route.input == "StackRun" {
				optional = "?"
			}
			args = append(args, "body"+optional+": "+c.route.input)
		}
		if c.method == "GET" {
			args = append(args, "query?: Record<string, string | number | boolean>")
		}
		access := map[string]string{"user": "any role", "operator": "operator or administrator", "admin": "administrator"}[c.route.access]
		d.WriteString(comment(c.route.title+".", c.route.note, "", fmt.Sprintf("`%s %s` · requires %s.", c.method, c.path, access)))
		fmt.Fprintf(&d, "  %s(%s): Promise<%s>;\n", c.name, strings.Join(args, ", "), outputType(c.route))
	}
	d.WriteString(comment("Send any request to the WeManageIt API.", "Mutations automatically include the X-WMI-Request header. Paths start with /api/.") +
		"  request<T = unknown>(method: string, path: string, body?: unknown): Promise<T>;\n" +
		comment("Run a command on Core and capture its output.", "Output is echoed to the execution log unless quiet is set. Cancelling the run stops the command.") +
		"  run(command: string, args?: string[], options?: RunOptions): Promise<RunResult>;\n" +
		comment("Wait for a queued execution to finish and return its final state.", "Waiting needs a second execution worker: with concurrency 1 the queued job cannot start while this Action runs.") +
		"  waitForJob(id: string, options?: { timeoutSeconds?: number }): Promise<Job>;\n" +
		comment("Read a connection resource of this run's workspace by name, with its secrets.", "The run's user needs use access to it. Its secret values are hidden in this run's output.") +
		"  getResource<T = Record<string, unknown>>(name: string): Promise<T>;\n" +
		comment("Query the workspace's data tables with parameterized SQL ($1, $2 …).", "query returns rows as objects (at most 1000); exec returns the rows affected. One statement per call, 30-second timeout.") +
		"  datatable: { query<T = Record<string, unknown>>(sql: string, ...params: unknown[]): Promise<T[]>; exec(sql: string, ...params: unknown[]): Promise<number> };\n" +
		comment("Read and write files in the workspace's object storage, referenced as { s3: key }.", "Files written here can be passed to other steps and runs; the workspace's storage is set under Data & connections.") +
		"  storage: { write(key: string, data: string | Uint8Array, contentType?: string): Promise<{ s3: string; size: number; contentType: string }>; read(key: string | { s3: string }): Promise<Uint8Array>; readText(key: string | { s3: string }): Promise<string>; list(prefix?: string): Promise<{ objects: { key: string; size: number }[]; next: string }> };\n" +
		"}\n\n/** Authenticated WeManageIt API client for this run. */\ndeclare const wmi: Wmi;\n" +
		"/** Arguments for this run: the Action's defaults merged with values supplied when it was started. */\ndeclare const args: Record<string, unknown>;\n")

	table := map[string][]any{}
	for _, c := range routes {
		table[c.name] = []any{c.method, c.path, c.params, c.route.input != ""}
	}
	encoded, _ := json.Marshal(table)
	runtime = `// Generated WeManageIt Actions runtime. Credentials live only in this module.
const base = Deno.env.get("WMI_API_URL") ?? "";
const token = Deno.env.get("WMI_TOKEN") ?? "";
const parsedArgs = JSON.parse(Deno.env.get("WMI_ARGS") ?? "{}");
const workspace = Deno.env.get("WMI_WORKSPACE_ID") ?? "";
for (const name of ["WMI_TOKEN", "WMI_ARGS", "WMI_API_URL"]) Deno.env.delete(name);
const routes = ` + string(encoded) + `;
class WmiError extends Error {
  constructor(status, message, method, path, body) {
    super(message);
    this.name = "WmiError";
    Object.assign(this, { status, method, path, body });
  }
}
async function request(method, path, body) {
  const response = await fetch(base + path, {
    method,
    headers: { Authorization: "Bearer " + token, "X-WMI-Request": "1", "Content-Type": "application/json" },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  const text = await response.text();
  let data = text;
  try { data = text ? JSON.parse(text) : undefined; } catch { /* plain text */ }
  if (!response.ok) {
    throw new WmiError(response.status, (data && data.error) || response.statusText, method, path, data);
  }
  return data;
}
async function pump(stream, sink, echo) {
  const decoder = new TextDecoder();
  let text = "";
  for await (const chunk of stream) {
    if (echo) await sink.write(chunk);
    text += decoder.decode(chunk, { stream: true });
  }
  return text + decoder.decode();
}
async function run(command, args = [], options = {}) {
  const child = new Deno.Command(command, {
    args,
    cwd: options.cwd,
    env: options.env,
    stdin: options.stdin === undefined ? "null" : "piped",
    stdout: "piped",
    stderr: "piped",
  }).spawn();
  if (options.stdin !== undefined) {
    const writer = child.stdin.getWriter();
    await writer.write(new TextEncoder().encode(options.stdin));
    await writer.close();
  }
  const [stdout, stderr, status] = await Promise.all([
    pump(child.stdout, Deno.stdout, !options.quiet),
    pump(child.stderr, Deno.stderr, !options.quiet),
    child.status,
  ]);
  const result = { code: status.signal ? -1 : status.code, success: status.success, stdout, stderr };
  if (!status.success && options.check !== false) {
    const error = new Error(command + " exited with status " + result.code);
    error.result = result;
    throw error;
  }
  return result;
}
async function waitForJob(id, options = {}) {
  const deadline = Date.now() + (options.timeoutSeconds ?? 1800) * 1000;
  for (;;) {
    const job = await request("GET", "/api/jobs/" + encodeURIComponent(id));
    if (!["pending", "running"].includes(job.state)) return job;
    if (Date.now() > deadline) throw new Error("Timed out waiting for execution " + id);
    await new Promise((resolve) => setTimeout(resolve, 1000));
  }
}
async function getResource(name) {
  const resolved = await request("GET", "/api/connection-resources/value?name=" + encodeURIComponent(name));
  return resolved.value;
}
// Workspace storage: files are referenced as { s3: key }.
const storagePath = (key) => "/api/workspaces/" + encodeURIComponent(workspace) + "/storage/file?key=" + encodeURIComponent(typeof key === "string" ? key : key.s3);
const storage = {
  async write(key, data, contentType = "application/octet-stream") {
    const body = typeof data === "string" ? new TextEncoder().encode(data) : data;
    const response = await fetch(base + storagePath(key), { method: "PUT", headers: { Authorization: "Bearer " + token, "X-WMI-Request": "1", "Content-Type": contentType }, body });
    const out = await response.json().catch(() => ({}));
    if (!response.ok) throw new WmiError(response.status, out.error || response.statusText, "PUT", storagePath(key), out);
    return out;
  },
  async read(key) {
    const response = await fetch(base + storagePath(key), { headers: { Authorization: "Bearer " + token, "X-WMI-Request": "1" } });
    if (!response.ok) {
      const out = await response.json().catch(() => ({}));
      throw new WmiError(response.status, out.error || response.statusText, "GET", storagePath(key), out);
    }
    return new Uint8Array(await response.arrayBuffer());
  },
  async readText(key) { return new TextDecoder().decode(await storage.read(key)); },
  async list(prefix = "") { return request("GET", "/api/workspaces/" + encodeURIComponent(workspace) + "/storage/objects?prefix=" + encodeURIComponent(prefix)); },
};
// Data tables: parameterized SQL against the workspace's database.
const datatable = {
  async query(sql, ...params) {
    const out = await request("POST", "/api/workspaces/" + encodeURIComponent(workspace) + "/datatables/query", { sql, params });
    return out.rows.map((row) => Object.fromEntries(out.columns.map((c, i) => [c.name, row[i]])));
  },
  async exec(sql, ...params) {
    const out = await request("POST", "/api/workspaces/" + encodeURIComponent(workspace) + "/datatables/query", { sql, params });
    return out.affected;
  },
};
const wmi = { request, run, waitForJob, getResource, storage, datatable };
for (const [name, [method, path, params, hasBody]] of Object.entries(routes)) {
  wmi[name] = (...values) => {
    let target = path;
    for (const param of params ?? []) target = target.replace("{" + param + "}", encodeURIComponent(String(values.shift())));
    const body = hasBody ? values.shift() : undefined;
    const query = method === "GET" ? values.shift() : undefined;
    if (query) target += "?" + new URLSearchParams(Object.entries(query).map(([k, v]) => [k, String(v)]));
    return request(method, target, body);
  };
}
globalThis.wmi = Object.freeze(wmi);
globalThis.args = Object.freeze(parsedArgs);
`
	return d.String(), runtime
}
