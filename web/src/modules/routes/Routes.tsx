import { LoadingPlaceholder } from "../../components/Skeleton";
import { useEffect, useState, type FormEvent } from "react";
import { Copy, KeyRound, Plus, Route as RouteIcon, Upload } from "lucide-react";
import { api, message } from "../../lib/api";
import { useLive } from "../../lib/live";
import {
  Badge,
  Empty,
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
} from "../../components/ui";
import { formatDateTime } from "../../lib/datetime";
import { HelpTip } from "../../components/HelpTip";

type Named = { id: string; name: string };
type Route = {
  id: string;
  workspaceId: string;
  name: string;
  description: string;
  method: string;
  path: string;
  kind: "run" | "static";
  actionId: string;
  flowId: string;
  mode: "async" | "sync" | "stream";
  auth: "none" | "token" | "signature" | "user";
  hasSecret: boolean;
  preprocessorId: string;
  requestArg: string;
  rawResponse: boolean;
  timeoutSeconds: number;
  legacySignature: boolean;
  rateLimit: number;
  maxConcurrent: number;
  enabled: boolean;
  version: number;
  owner: string;
  files: number;
  // nodeId: the Flow node (Webhook or Form) that owns the route.
  nodeId?: string;
  surface: "r" | "form";
};
type Token = {
  id: string;
  name: string;
  scopes: string[];
  expiresAt: string | null;
  lastUsed: string | null;
  createdBy: string;
  createdAt: string;
  token?: string;
};
type RouteFile = { path: string; contentType: string; size: number };

const modes = {
  async: "Start and return the run",
  sync: "Wait and return the result",
  stream: "Stream output and result (server-sent events)",
};
const auths = {
  none: "No authentication",
  token: "Webhook token",
  signature: "HMAC signature",
  user: "Signed-in user or API key",
};

function Copyable({ label, text }: { label: string; text: string }) {
  return (
    <div className="copy-row">
      <span>{label}</span>
      <code>{text}</code>
      <button
        type="button"
        className="icon-button"
        aria-label={"Copy " + label}
        onClick={() => void navigator.clipboard?.writeText(text)}
      >
        <Copy size={15} />
      </button>
    </div>
  );
}

// example is a curl command that calls a route.
function example(r: Route) {
  const url =
    location.origin +
    (r.surface === "form" ? "/form" : "/r") +
    r.path.replace(/:([A-Za-z_]\w*)/g, "<$1>");
  const method = r.method === "ANY" ? "POST" : r.method;
  const auth =
    r.auth === "token"
      ? ` -H "Authorization: Bearer <webhook token>"`
      : r.auth === "signature"
        ? ` -H "X-WMI-Timestamp: <unix seconds>" -H "X-WMI-Delivery: <unique ID>" -H "X-WMI-Signature: sha256=<hex HMAC-SHA256 of timestamp.delivery.METHOD.path?query.body>"`
        : r.auth === "user"
          ? ` -H "Authorization: Bearer <API key>"`
          : "";
  const body =
    method === "GET" || r.kind === "static"
      ? ""
      : ` -H "Content-Type: application/json" -d '{}'`;
  return `curl${r.mode === "stream" ? " -N" : ""} -X ${method}${auth}${body} ${url}`;
}

function Editor({
  route,
  workspace,
  actions,
  flows,
  close,
  saved,
  admin = true,
}: {
  route: Route | null;
  workspace?: string;
  actions: Named[];
  flows: Named[];
  close: () => void;
  saved: (r: Route) => void;
  admin?: boolean;
}) {
  const [v, setV] = useState({
    name: route?.name ?? "",
    description: route?.description ?? "",
    method: route?.method ?? "POST",
    path: route?.path ?? "/",
    kind: route?.kind ?? "run",
    target: route
      ? route.flowId
        ? "flow:" + route.flowId
        : "action:" + route.actionId
      : actions[0]
        ? "action:" + actions[0].id
        : flows[0]
          ? "flow:" + flows[0].id
          : "",
    mode: route?.mode ?? "sync",
    auth: route?.auth ?? "token",
    input: route?.preprocessorId
      ? "preprocessor"
      : route?.requestArg
        ? "request"
        : "merge",
    preprocessorId: route?.preprocessorId ?? "",
    requestArg: route?.requestArg || "request",
    rawResponse: route?.rawResponse ?? false,
    timeoutSeconds: route?.timeoutSeconds ?? 60,
    legacySignature: route?.legacySignature ?? false,
    rateLimit: route?.rateLimit ?? 120,
    maxConcurrent: route?.maxConcurrent ?? 10,
    enabled: route?.enabled ?? true,
  });
  const [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const set = (patch: Partial<typeof v>) => setV({ ...v, ...patch });
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      const out = await api<Route>(
        "/http-routes" + (route ? "/" + route.id : ""),
        route ? "PUT" : "POST",
        {
          workspaceId: route?.workspaceId ?? workspace ?? "",
          name: v.name,
          description: v.description,
          method: v.kind === "static" ? "GET" : v.method,
          path: v.path,
          kind: v.kind,
          actionId:
            v.kind === "run" && v.target.startsWith("action:")
              ? v.target.slice(7)
              : "",
          flowId:
            v.kind === "run" && v.target.startsWith("flow:")
              ? v.target.slice(5)
              : "",
          mode: v.mode,
          auth: v.auth,
          preprocessorId:
            v.kind === "run" && v.input === "preprocessor"
              ? v.preprocessorId
              : "",
          requestArg:
            v.kind === "run" && v.input === "request" ? v.requestArg : "",
          rawResponse: v.rawResponse,
          timeoutSeconds: v.timeoutSeconds,
          legacySignature: v.auth === "signature" && v.legacySignature,
          rateLimit: v.rateLimit,
          maxConcurrent: v.maxConcurrent,
          enabled: v.enabled,
          version: route?.version ?? 0,
        },
      );
      saved(out);
      close();
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal title={route ? "Edit Route" : "New Route"} onClose={close} wide>
      <form onSubmit={save} className="route-editor">
        <ErrorBox error={error} />
        <Field label="Route name">
          <input
            required
            maxLength={80}
            value={v.name}
            onChange={(e) => set({ name: e.target.value })}
            placeholder="Order webhook"
          />
        </Field>
        <Field label="Description">
          <input
            maxLength={500}
            value={v.description}
            onChange={(e) => set({ description: e.target.value })}
          />
        </Field>
        <div className="segmented" role="group" aria-label="Route kind">
          <button
            type="button"
            aria-pressed={v.kind === "run"}
            onClick={() => set({ kind: "run" })}
          >
            Runs an Action or Flow
          </button>
          {/* Static files stay with administrators. */}
          {admin && (
            <button
              type="button"
              aria-pressed={v.kind === "static"}
              onClick={() => set({ kind: "static", method: "GET" })}
            >
              Serves Static Files
            </button>
          )}
        </div>
        <div className="route-path">
          {v.kind === "run" && (
            <Field label="Method">
              <select
                value={v.method}
                onChange={(e) => set({ method: e.target.value })}
              >
                {["GET", "POST", "PUT", "PATCH", "DELETE", "ANY"].map((m) => (
                  <option key={m}>{m}</option>
                ))}
              </select>
            </Field>
          )}
          <Field
            helpDoc="routes"
            label="Path"
            hint={
              v.kind === "static"
                ? "Files are served below /r and this path."
                : "Below /r. Segments like :id are parameters."
            }
          >
            <input
              required
              maxLength={200}
              value={v.path}
              onChange={(e) => set({ path: e.target.value })}
              spellCheck={false}
            />
          </Field>
        </div>
        {v.kind === "run" && (
          <>
            <Field label="Runs">
              <select
                required
                value={v.target}
                onChange={(e) => set({ target: e.target.value })}
              >
                {actions.length > 0 && (
                  <optgroup label="Actions">
                    {actions.map((a) => (
                      <option key={a.id} value={"action:" + a.id}>
                        {a.name}
                      </option>
                    ))}
                  </optgroup>
                )}
                {flows.length > 0 && (
                  <optgroup label="Flows">
                    {flows.map((f) => (
                      <option key={f.id} value={"flow:" + f.id}>
                        {f.name}
                      </option>
                    ))}
                  </optgroup>
                )}
              </select>
            </Field>
            <Field label="Response">
              <select
                value={v.mode}
                onChange={(e) => set({ mode: e.target.value as Route["mode"] })}
              >
                {Object.entries(modes).map(([k, label]) => (
                  <option key={k} value={k}>
                    {label}
                  </option>
                ))}
              </select>
            </Field>
            <Field
              helpDoc="routes"
              label="Arguments"
              hint="Merging passes the query, path parameters and JSON body, checked against the inputs."
            >
              <select
                value={v.input}
                onChange={(e) => set({ input: e.target.value })}
              >
                <option value="merge">Query, path parameters and body</option>
                <option value="request">
                  The whole request, as one argument
                </option>
                <option value="preprocessor">From a preprocessor Action</option>
              </select>
            </Field>
            {v.input === "request" && (
              <Field label="Argument name">
                <input
                  required
                  value={v.requestArg}
                  onChange={(e) => set({ requestArg: e.target.value })}
                  spellCheck={false}
                />
              </Field>
            )}
            {v.input === "preprocessor" && (
              <Field
                helpDoc="routes"
                label="Preprocessor"
                hint="Receives request: {method, path, params, query, headers, body}; returns an object of arguments."
              >
                <select
                  required
                  value={v.preprocessorId}
                  onChange={(e) => set({ preprocessorId: e.target.value })}
                >
                  <option value="">Choose an Action</option>
                  {actions.map((a) => (
                    <option key={a.id} value={a.id}>
                      {a.name}
                    </option>
                  ))}
                </select>
              </Field>
            )}
            {v.mode === "sync" && (
              <>
                <Field
                  label="Wait for the result (seconds)"
                  hint="Longer runs answer 202 with the execution."
                >
                  <input
                    type="number"
                    min={1}
                    max={300}
                    value={v.timeoutSeconds}
                    onChange={(e) =>
                      set({ timeoutSeconds: Number(e.target.value) })
                    }
                  />
                </Field>
                <label className="check">
                  <input
                    type="checkbox"
                    checked={v.rawResponse}
                    onChange={(e) => set({ rawResponse: e.target.checked })}
                  />{" "}
                  The result sets the response: {"{status, headers, body}"}
                </label>
              </>
            )}
          </>
        )}
        <Field label="Authentication">
          <select
            value={v.auth}
            onChange={(e) => set({ auth: e.target.value as Route["auth"] })}
          >
            {Object.entries(auths)
              .filter(([k]) => v.kind === "run" || k !== "signature")
              .map(([k, label]) => (
                <option key={k} value={k}>
                  {label}
                </option>
              ))}
          </select>
        </Field>
        {v.auth === "none" && v.kind === "run" && v.mode !== "async" && (
          <p className="notice" role="alert">
            Anyone on the internet can call this route, run its{" "}
            {v.target.startsWith("flow:") ? "Flow" : "Action"} as you and{" "}
            {v.mode === "stream"
              ? "read its whole output as it streams"
              : "read its result"}
            . Use it only for runs that are safe to expose, and keep the rate
            and concurrency limits low.
          </p>
        )}
        {v.auth === "signature" && (
          <label className="check">
            <input
              type="checkbox"
              checked={v.legacySignature}
              onChange={(e) => set({ legacySignature: e.target.checked })}
            />{" "}
            Legacy body signature (insecure): also accept an HMAC of the body
            alone, which can be replayed and leaves the query and path unsigned
          </label>
        )}
        {v.auth === "signature" && v.legacySignature && (
          <p className="notice" role="alert">
            Captured requests to this route can be replayed. Move senders to
            timestamped signatures, then turn this off.
          </p>
        )}
        <div className="route-path">
          <Field
            label="Requests a minute"
            hint="Per Core replica; 0 is no limit."
          >
            <input
              type="number"
              min={0}
              max={100000}
              value={v.rateLimit}
              onChange={(e) => set({ rateLimit: Number(e.target.value) })}
            />
          </Field>
          <Field
            label="Requests at once"
            hint="Per Core replica; 0 is no limit."
          >
            <input
              type="number"
              min={0}
              max={1000}
              value={v.maxConcurrent}
              onChange={(e) => set({ maxConcurrent: Number(e.target.value) })}
            />
          </Field>
        </div>
        <label className="check">
          <input
            type="checkbox"
            checked={v.enabled}
            onChange={(e) => set({ enabled: e.target.checked })}
          />{" "}
          Enabled
        </label>
        <p className="muted">
          {v.auth === "user"
            ? "Runs go as the signed-in caller, who needs run access to the Action or Flow."
            : "Runs go as you, the route's owner, while you are an administrator."}
        </p>
        <div className="form-actions">
          <button type="button" className="button" onClick={close}>
            Cancel
          </button>
          <button className="button primary" disabled={busy}>
            {busy ? "Saving…" : "Save Route"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

// Files replaces a static route's files from a folder or file selection.
function Files({ route, close }: { route: Route; close: () => void }) {
  const [files, setFiles] = useState<RouteFile[]>([]),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  useEffect(() => {
    api<RouteFile[]>(`/http-routes/${route.id}/files`)
      .then(setFiles)
      .catch((e) => setError(message(e)));
  }, [route.id]);
  async function upload(list: FileList | null) {
    if (!list?.length) return;
    setBusy(true);
    setError("");
    try {
      const out = await Promise.all(
        Array.from(list).map(async (f) => {
          const bytes = new Uint8Array(await f.arrayBuffer());
          let bin = "";
          for (let i = 0; i < bytes.length; i += 0x8000)
            bin += String.fromCharCode(...bytes.subarray(i, i + 0x8000));
          // A folder upload keeps paths below the chosen folder.
          const rel =
            (f as File & { webkitRelativePath?: string }).webkitRelativePath ||
            f.name;
          return {
            path: rel.includes("/") ? rel.slice(rel.indexOf("/") + 1) : rel,
            contentType: f.type,
            content: btoa(bin),
          };
        }),
      );
      setFiles(
        await api<RouteFile[]>(`/http-routes/${route.id}/files`, "PUT", {
          files: out,
        }),
      );
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal title={`${route.name} · Files`} onClose={close}>
      <ErrorBox error={error} />
      <p className="muted">Uploading replaces every file.</p>
      <HelpTip doc="routes" className="muted">
        A folder serves its index.html. Pages are sandboxed: they cannot act as
        signed-in users.
      </HelpTip>
      <div className="form-actions">
        <label className="button">
          <Upload size={16} /> Upload files
          <input
            type="file"
            multiple
            hidden
            disabled={busy}
            aria-label="Upload files"
            onChange={(e) => void upload(e.target.files)}
          />
        </label>
        <label className="button">
          <Upload size={16} /> Upload a folder
          <input
            type="file"
            multiple
            hidden
            disabled={busy}
            aria-label="Upload a folder"
            {...({ webkitdirectory: "" } as Record<string, string>)}
            onChange={(e) => void upload(e.target.files)}
          />
        </label>
      </div>
      {files.length === 0 ? (
        <p>No files yet.</p>
      ) : (
        <ul className="route-files">
          {files.map((f) => (
            <li key={f.path}>
              <a
                href={`/r${route.path}/${f.path}`}
                target="_blank"
                rel="noreferrer"
              >
                {f.path}
              </a>
              <small>
                {f.contentType} · {f.size.toLocaleString()} bytes
              </small>
            </li>
          ))}
        </ul>
      )}
    </Modal>
  );
}

// Tokens manages webhook tokens: each calls the routes and endpoints in
// its scopes.
function Tokens({
  workspace,
  routes,
  actions,
  flows,
}: {
  workspace?: string;
  routes: Route[];
  actions: Named[];
  flows: Named[];
}) {
  const [tokens, setTokens] = useState<Token[]>([]),
    [creating, setCreating] = useState(false),
    [name, setName] = useState(""),
    [scopes, setScopes] = useState<string[]>([]),
    [created, setCreated] = useState<Token | null>(null),
    [error, setError] = useState("");
  const load = () =>
    api<Token[]>(
      "/webhook-tokens" + (workspace ? "?workspace=" + workspace : ""),
    )
      .then(setTokens)
      .catch((e) => setError(message(e)));
  useEffect(() => void load(), [workspace]);
  const choices: [string, string][] = [
    ["*", "Every route and endpoint of the workspace"],
    ...routes
      .filter((r) => r.kind === "run" || r.auth === "token")
      .map(
        (r) =>
          ["route:" + r.id, `Route ${r.method} ${r.path}`] as [string, string],
      ),
    ...actions.map(
      (a) =>
        ["action:" + a.id, `Action ${a.name} endpoint`] as [string, string],
    ),
    ...flows.map(
      (f) => ["flow:" + f.id, `Flow ${f.name} endpoint`] as [string, string],
    ),
  ];
  const label = (s: string) => choices.find(([k]) => k === s)?.[1] ?? s;
  async function create(e: FormEvent) {
    e.preventDefault();
    setError("");
    try {
      const t = await api<Token>("/webhook-tokens", "POST", {
        workspaceId: workspace ?? "",
        name,
        scopes,
      });
      setCreated(t);
      setCreating(false);
      setName("");
      setScopes([]);
      await load();
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <section className="panel route-tokens" aria-label="Webhook tokens">
      <div className="panel-heading">
        <h2>
          <KeyRound size={18} /> Webhook Tokens
        </h2>
        <button type="button" onClick={() => setCreating(true)}>
          <Plus size={16} /> New Token
        </button>
      </div>
      <ErrorBox error={error} />
      <HelpTip doc="routes" className="muted">
        Send a token as Authorization: Bearer or ?token=. Action and Flow
        endpoints: POST /hooks/actions/&lt;id&gt; or /hooks/flows/&lt;id&gt;
        (add /wait for the result); they run as the token's creator.
      </HelpTip>
      {created?.token && (
        <div className="notice" role="status">
          <Copyable
            label={`Token ${created.name} (shown once)`}
            text={created.token}
          />
        </div>
      )}
      {tokens.length === 0 ? (
        <p>No tokens yet.</p>
      ) : (
        <ul className="token-list">
          {tokens.map((t) => (
            <li key={t.id}>
              <strong>{t.name}</strong>
              <span className="muted">{t.scopes.map(label).join(" · ")}</span>
              <small>
                by {t.createdBy} ·{" "}
                {t.lastUsed
                  ? "last used " + formatDateTime(t.lastUsed)
                  : "never used"}
              </small>
              <button
                type="button"
                onClick={() =>
                  void api(`/webhook-tokens/${t.id}`, "DELETE")
                    .then(load)
                    .catch((e) => setError(message(e)))
                }
              >
                Revoke
              </button>
            </li>
          ))}
        </ul>
      )}
      {creating && (
        <Modal title="New Webhook Token" onClose={() => setCreating(false)}>
          <form onSubmit={create}>
            <Field label="Token name">
              <input
                required
                maxLength={80}
                value={name}
                onChange={(e) => setName(e.target.value)}
              />
            </Field>
            <fieldset className="scope-list">
              <legend>Scopes</legend>
              {choices.map(([k, text]) => (
                <label key={k} className="check">
                  <input
                    type="checkbox"
                    checked={scopes.includes(k)}
                    onChange={(e) =>
                      setScopes(
                        e.target.checked
                          ? [...scopes, k]
                          : scopes.filter((s) => s !== k),
                      )
                    }
                  />{" "}
                  {text}
                </label>
              ))}
            </fieldset>
            <div className="form-actions">
              <button
                type="button"
                className="button"
                onClick={() => setCreating(false)}
              >
                Cancel
              </button>
              <button className="button primary" disabled={!scopes.length}>
                Create Token
              </button>
            </div>
          </form>
        </Modal>
      )}
    </section>
  );
}

// Routes lists the HTTP routes of a workspace.
// admin is an instance administrator; canEdit lets workspace Developers
// and admins add routes that run the Flows they can edit. Others read.
export default function Routes({
  workspace,
  admin = true,
  canEdit = true,
}: {
  workspace?: string;
  admin?: boolean;
  canEdit?: boolean;
}) {
  const [routes, setRoutes] = useState<Route[]>([]),
    [actions, setActions] = useState<Named[]>([]),
    [flows, setFlows] = useState<Named[]>([]),
    [ready, setReady] = useState(false),
    [editing, setEditing] = useState<Route | null | undefined>(undefined),
    [files, setFiles] = useState<Route | null>(null),
    [secret, setSecret] = useState<{ route: string; secret: string } | null>(
      null,
    ),
    [error, setError] = useState("");
  const scope = workspace ? "?workspace=" + workspace : "";
  async function load() {
    try {
      const none = () => [] as (Named & { access?: string })[];
      const [r, a, f] = await Promise.all([
        api<Route[]>("/http-routes" + scope),
        admin
          ? api<Named[]>("/actions" + scope).catch(none)
          : Promise.resolve(none()),
        api<(Named & { access?: string })[]>("/flows" + scope).catch(none),
      ]);
      setRoutes(r);
      setActions(a);
      setFlows(admin ? f : f.filter((x) => x.access === "write"));
      setReady(true);
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => void load(), [workspace]);
  useLive(["api:/http-routes*", "api:/flows*"], load);
  const target = (r: Route) =>
    r.kind === "static"
      ? `${r.files} files`
      : r.flowId
        ? "Flow " + (flows.find((f) => f.id === r.flowId)?.name ?? "")
        : "Action " + (actions.find((a) => a.id === r.actionId)?.name ?? "");
  return (
    <>
      <SectionTitle
        helpDoc="routes"
        eyebrow="AUTOMATION"
        title="HTTP Routes"
        description="Your own HTTP endpoints: run Actions and Flows from requests, stream their output, or serve static files."
        action={
          canEdit && (
            <button
              className="button primary"
              disabled={!actions.length && !flows.length}
              onClick={() => setEditing(null)}
            >
              <Plus size={16} /> New Route
            </button>
          )
        }
      />
      <ErrorBox error={error} />
      {!ready ? (
        <LoadingPlaceholder label="Loading routes…" />
      ) : routes.length === 0 ? (
        <Empty
          title="No Routes Yet"
          action={
            canEdit ? (
              <button
                type="button"
                disabled={!actions.length && !flows.length}
                onClick={() => setEditing(null)}
              >
                New Route
              </button>
            ) : undefined
          }
        >
          Give an Action or Flow its own URL.
        </Empty>
      ) : (
        <div className="procedure-list">
          {routes.map((r) => (
            <article key={r.id} className="panel procedure-card route-card">
              <div className="procedure-card-heading">
                <div>
                  <h2>
                    <RouteIcon size={18} /> {r.name}
                  </h2>
                  <p>
                    <code>
                      {r.kind === "static" ? "GET" : r.method} /
                      {r.surface === "form" ? "form" : "r"}
                      {r.path}
                      {r.kind === "static" ? "/…" : ""}
                    </code>{" "}
                    · {target(r)} · Owned by {r.owner}
                  </p>
                </div>
                <Badge tone={r.enabled ? "good" : "neutral"}>
                  {r.enabled ? "Enabled" : "Disabled"}
                </Badge>
              </div>
              <div className="schedule-summary">
                <div>
                  <small>Response</small>
                  <p>{r.kind === "static" ? "Files" : modes[r.mode]}</p>
                </div>
                <div>
                  <small>Authentication</small>
                  <p>
                    {auths[r.auth]}
                    {r.auth === "signature" && !r.hasSecret
                      ? " · no secret yet"
                      : ""}
                  </p>
                  {r.auth === "signature" && r.legacySignature && (
                    <Badge tone="warn">Legacy signature (insecure)</Badge>
                  )}
                  {r.auth === "none" &&
                    r.kind === "run" &&
                    r.mode !== "async" && (
                      <Badge tone="warn">Public, returns results</Badge>
                    )}
                </div>
                <div>
                  <small>Arguments</small>
                  <p>
                    {r.kind === "static"
                      ? "—"
                      : r.preprocessorId
                        ? "Preprocessor"
                        : r.requestArg
                          ? `request as ${r.requestArg}`
                          : "Query, parameters and body"}
                  </p>
                </div>
              </div>
              <Copyable label="Example" text={example(r)} />
              {r.nodeId && (
                <p className="muted">
                  Managed by its Flow: change or remove it in the Flow's{" "}
                  {r.surface === "form" ? "Form" : "Webhook"} node.
                </p>
              )}
              <div className="form-actions">
                {!r.nodeId && canEdit && (admin || r.kind !== "static") && (
                  <button className="button" onClick={() => setEditing(r)}>
                    Edit
                  </button>
                )}
                {r.kind === "static" && admin && (
                  <button className="button" onClick={() => setFiles(r)}>
                    Files
                  </button>
                )}
                {r.auth === "signature" && canEdit && (
                  <button
                    className="button"
                    onClick={() =>
                      void api<{ secret: string }>(
                        `/http-routes/${r.id}/secret`,
                        "POST",
                      )
                        .then((s) =>
                          setSecret({ route: r.name, secret: s.secret }),
                        )
                        .then(load)
                        .catch((e) => setError(message(e)))
                    }
                  >
                    {r.hasSecret ? "Rotate Secret" : "Create Secret"}
                  </button>
                )}
                {!r.nodeId && canEdit && (admin || r.kind !== "static") && (
                  <button
                    className="button danger"
                    onClick={() =>
                      void api(`/http-routes/${r.id}`, "DELETE", {
                        version: r.version,
                      })
                        .then(load)
                        .catch((e) => setError(message(e)))
                    }
                  >
                    Delete
                  </button>
                )}
              </div>
            </article>
          ))}
        </div>
      )}
      {admin && (
        <Tokens
          workspace={workspace}
          routes={routes}
          actions={actions}
          flows={flows}
        />
      )}
      {editing !== undefined && (
        <Editor
          route={editing}
          workspace={workspace}
          admin={admin}
          actions={actions}
          flows={flows}
          close={() => setEditing(undefined)}
          saved={() => void load()}
        />
      )}
      {files && (
        <Files
          route={files}
          close={() => {
            setFiles(null);
            void load();
          }}
        />
      )}
      {secret && (
        <Modal
          closeOnBackdrop={false}
          title={`${secret.route} · Signing Secret`}
          onClose={() => setSecret(null)}
        >
          <p>Shown once.</p>
          <HelpTip doc="routes">
            Send X-WMI-Timestamp (unix seconds, within 5 minutes),
            X-WMI-Delivery (an ID unique to each delivery) and X-WMI-Signature:
            sha256= and the hex HMAC-SHA256 of timestamp.delivery.METHOD.
            path?query.body, where path?query is the request URI, such as
            /r/orders/7?page=2. Each delivery is accepted once.
          </HelpTip>
          <Copyable label="Secret" text={secret.secret} />
        </Modal>
      )}
    </>
  );
}
