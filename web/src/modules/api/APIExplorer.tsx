import { useEffect, useRef, useState } from "react";
import { Download, Play, Radio, Search, X } from "lucide-react";
import { api, message } from "../../lib/api";
import { cachedRead, pageCache } from "../../lib/pagecache";
import { Badge, ErrorBox, Field, SectionTitle } from "../../components/ui";
import { HelpTip } from "../../components/HelpTip";

type Schema = {
  $ref?: string;
  type?: string;
  properties?: Record<string, Schema>;
  items?: Schema;
  anyOf?: Schema[];
  enum?: string[];
  const?: string;
  required?: string[];
  [key: string]: unknown;
};
type Parameter = {
  name: string;
  in: string;
  required?: boolean;
  schema: Schema;
};
type Operation = {
  summary: string;
  description: string;
  operationId: string;
  tags: string[];
  "x-access": string;
  parameters: Parameter[];
  requestBody?: {
    required: boolean;
    content: Record<string, { schema: Schema }>;
  };
  responses: Record<string, unknown>;
};
type Spec = {
  info: { version: string };
  paths: Record<string, Record<string, Operation>>;
  components: { schemas: Record<string, Schema> };
};
type Endpoint = Operation & { method: string; path: string };
function resolve(s: Schema, spec: Spec): Schema {
  return s.$ref ? spec.components.schemas[s.$ref.split("/").pop()!] : s;
}
function sample(s: Schema, spec: Spec, depth = 0): unknown {
  if (depth > 8) return null;
  s = resolve(s, spec);
  if (s.anyOf) return sample(s.anyOf[0], spec, depth + 1);
  if (s.const) return s.const;
  if (s.enum) return s.enum[0];
  if (s.type === "array") return [];
  if (s.type === "boolean") return false;
  if (s.type === "integer" || s.type === "number") return 0;
  if (s.type === "object")
    return Object.fromEntries(
      Object.entries(s.properties || {}).map(([key, value]) => [
        key,
        sample(value, spec, depth + 1),
      ]),
    );
  return "";
}
export default function APIExplorer() {
  // The catalogue only changes with Core, so the page cache keeps it for an
  // hour and the page opens with it at once (lib/pagecache.ts).
  const [spec, setSpec] = useState<Spec | undefined>(
    () => pageCache().snapshot<Spec>("/openapi.json").data,
  );
  const [error, setError] = useState("");
  const [search, setSearch] = useState("");
  const [group, setGroup] = useState("");
  const [selected, setSelected] = useState("get_api_me");
  const [values, setValues] = useState<Record<string, string>>({});
  const [body, setBody] = useState("");
  const [key, setKey] = useState("");
  const [authMode, setAuthMode] = useState("session");
  const [confirm, setConfirm] = useState(false);
  const [busy, setBusy] = useState(false);
  const [result, setResult] = useState<{
    status: number;
    text: string;
    location: string;
  }>();
  const [job, setJob] = useState("");
  const [stream, setStream] = useState("Disconnected");
  const [snapshot, setSnapshot] = useState("");
  const socket = useRef<WebSocket | null>(null);
  const request = useRef<AbortController | null>(null);
  useEffect(() => {
    cachedRead<Spec>("/openapi.json", 3_600_000)
      .then(setSpec)
      .catch((e) => setError(message(e)));
    return () => {
      socket.current?.close();
      request.current?.abort();
    };
  }, []);
  const endpoints: Endpoint[] = spec
    ? Object.entries(spec.paths).flatMap(([path, methods]) =>
        Object.entries(methods).map(([method, op]) => ({
          ...op,
          method: method.toUpperCase(),
          path,
        })),
      )
    : [];
  const endpoint =
    endpoints.find((e) => e.operationId === selected) || endpoints[0];
  const groups = [...new Set(endpoints.map((e) => e.tags[0]))].sort();
  const visible = endpoints.filter(
    (e) =>
      (!group || e.tags[0] === group) &&
      `${e.method} ${e.path} ${e.summary}`
        .toLowerCase()
        .includes(search.toLowerCase()),
  );
  function choose(e: Endpoint) {
    socket.current?.close();
    socket.current = null;
    setStream("Disconnected");
    setSnapshot("");
    request.current?.abort();
    request.current = null;
    setBusy(false);
    setSelected(e.operationId);
    setValues({});
    setConfirm(false);
    setResult(undefined);
    setError("");
    const schema = e.requestBody?.content["application/json"].schema;
    setBody(
      schema && spec ? JSON.stringify(sample(schema, spec), null, 2) : "",
    );
  }
  function pathFor(e: Endpoint) {
    let path = e.path;
    const query = new URLSearchParams();
    for (const p of e.parameters) {
      const value = values[p.name] || "";
      if (p.in === "path") {
        if (!value.trim()) throw new Error(`Enter ${p.name}.`);
        path = path.replace(`{${p.name}}`, encodeURIComponent(value));
      }
      if (p.in === "query" && value) query.set(p.name, value);
    }
    return path + (query.size ? `?${query}` : "");
  }
  async function execute() {
    if (!endpoint) return;
    const controller = new AbortController();
    request.current = controller;
    setError("");
    setResult(undefined);
    setBusy(true);
    const timeout = setTimeout(() => controller.abort(), 30000);
    try {
      if (endpoint.method !== "GET" && !confirm)
        throw new Error("Confirm the request before sending it.");
      if (authMode === "key" && !key.trim())
        throw new Error("Enter an API key or use your browser session.");
      if (endpoint.requestBody && body) JSON.parse(body);
      if (endpoint.requestBody?.required && !body.trim())
        throw new Error("Enter the required JSON body.");
      const headers: Record<string, string> = {
        "X-WMI-Request": "1",
        "Content-Type": "application/json",
      };
      for (const p of endpoint.parameters)
        if (p.in === "header" && p.name !== "X-WMI-Request" && values[p.name])
          headers[p.name] = values[p.name];
      if (authMode === "key") headers.Authorization = `Bearer ${key.trim()}`;
      const response = await fetch(pathFor(endpoint), {
        method: endpoint.method,
        headers,
        body: endpoint.requestBody && body ? body : undefined,
        credentials: authMode === "session" ? "same-origin" : "omit",
        signal: controller.signal,
        redirect: "error",
      });
      const text = await response.text();
      let pretty = text;
      try {
        pretty = JSON.stringify(JSON.parse(text), null, 2);
      } catch {
        /* Non-JSON errors remain readable. */
      }
      if (request.current !== controller) return;
      setResult({
        status: response.status,
        text: pretty.slice(0, 100000),
        location: response.headers.get("Location") || "",
      });
    } catch (e) {
      if (request.current === controller)
        setError(
          controller.signal.aborted
            ? "Request stopped. Check execution history before retrying a mutation; stopping the request does not cancel accepted work."
            : message(e),
        );
    } finally {
      clearTimeout(timeout);
      if (request.current === controller) {
        setBusy(false);
        setConfirm(false);
        request.current = null;
      }
    }
  }
  function watch() {
    if (!/^[a-f0-9-]{36}$/i.test(job)) {
      setError("Enter a valid execution ID.");
      return;
    }
    socket.current?.close();
    setSnapshot("");
    setError("");
    setStream("Connecting");
    const ws = new WebSocket(
      `${location.protocol === "https:" ? "wss:" : "ws:"}//${location.host}/api/ws`,
      "wmi.v1",
    );
    socket.current = ws;
    ws.onopen = () => {
      if (socket.current !== ws) return;
      setStream("Watching");
      ws.send(
        JSON.stringify({
          id: "watch",
          type: "subscribe",
          method: "GET",
          path: `/api/jobs/${job}`,
        }),
      );
    };
    ws.onmessage = (event) => {
      if (socket.current !== ws) return;
      const data = JSON.parse(event.data);
      setSnapshot(JSON.stringify(data, null, 2).slice(0, 100000));
      if (data.status !== 200) {
        setStream("Subscription ended");
        ws.close();
      }
    };
    ws.onerror = () => {
      if (socket.current === ws) {
        setStream("Connection failed");
        setError(
          "WebSocket connection failed. Check your session and proxy upgrade configuration.",
        );
      }
    };
    ws.onclose = () => {
      if (socket.current === ws) {
        setStream("Disconnected");
        socket.current = null;
      }
    };
  }
  if (!spec || !endpoint)
    return (
      <>
        <SectionTitle
          helpDoc="api"
          eyebrow=""
          title="API Explorer"
          description="HTTP reference and live execution updates."
        />
        <ErrorBox error={error} />
        <p>
          {error ? "Reload this page to try again." : "Loading API reference…"}
        </p>
      </>
    );
  const isSocket = endpoint.path === "/api/ws";
  const bodySchema = endpoint.requestBody?.content["application/json"].schema;
  return (
    <>
      <SectionTitle
        helpDoc="api"
        eyebrow=""
        title="API Explorer"
        description="Find an endpoint, inspect its contract, and send a request to this workspace."
        action={
          <a
            className="api-download"
            href="/api/openapi.json"
            download="wemanageit-openapi.json"
          >
            <Download size={16} /> OpenAPI 3.1
          </a>
        }
      />
      <ErrorBox error={error} />
      <HelpTip as="div" doc="api" className="api-guide">
        <strong>Use the same permissions everywhere.</strong>
        <p>
          Requests use your browser session by default. A <code>202</code>{" "}
          response means work was queued; follow its execution before retrying.
        </p>
      </HelpTip>
      <div className="api-explorer">
        <aside className="api-catalog" aria-label="API endpoints">
          <Field label="Search endpoints">
            <div className="api-search">
              <Search size={16} />
              <input
                aria-label="Search endpoints"
                value={search}
                onChange={(e) => setSearch(e.target.value)}
                placeholder="Path, action, or method"
              />
            </div>
          </Field>
          <Field label="Module">
            <select value={group} onChange={(e) => setGroup(e.target.value)}>
              <option value="">All modules</option>
              {groups.map((g) => (
                <option key={g}>{g}</option>
              ))}
            </select>
          </Field>
          <p className="api-count">
            {visible.length} {visible.length === 1 ? "endpoint" : "endpoints"}
          </p>
          <div className="api-endpoints">
            {visible.map((e) => (
              <button
                key={e.operationId}
                className={
                  e.operationId === endpoint.operationId ? "selected" : ""
                }
                onClick={() => choose(e)}
                aria-pressed={e.operationId === endpoint.operationId}
              >
                <span className={`api-method ${e.method.toLowerCase()}`}>
                  {e.method}
                </span>
                <span>
                  <code>{e.path.replace("/api", "")}</code>
                  <small>{e.summary}</small>
                </span>
              </button>
            ))}
            {!visible.length && (
              <p>No matching endpoints. Try another search or module.</p>
            )}
          </div>
        </aside>
        <section className="api-detail" aria-label="Endpoint detail">
          <div className="api-operation">
            <span className={`api-method ${endpoint.method.toLowerCase()}`}>
              {endpoint.method}
            </span>
            <code>{endpoint.path}</code>
          </div>
          <h2>{endpoint.summary}</h2>
          <Badge>{endpoint["x-access"]}</Badge>
          <HelpTip doc="api" keep={!!endpoint.description}>
            {endpoint.description ||
              "Uses the workspace's standard authentication, validation and error responses."}
          </HelpTip>
          {!isSocket && (
            <>
              <div className="api-auth">
                <Field label="Authenticate with">
                  <select
                    value={authMode}
                    onChange={(e) => {
                      setAuthMode(e.target.value);
                      setKey("");
                      setConfirm(false);
                    }}
                  >
                    <option value="session">Current browser session</option>
                    <option value="key">Bearer API key</option>
                  </select>
                </Field>
                {authMode === "key" && (
                  <Field
                    helpDoc="api"
                    label="API key"
                    hint="Kept in this page's memory only; cleared when you leave."
                  >
                    <input
                      type="password"
                      autoComplete="off"
                      value={key}
                      onChange={(e) => setKey(e.target.value)}
                    />
                  </Field>
                )}
              </div>
              {endpoint.parameters
                .filter((p) => p.in !== "header" || p.name !== "X-WMI-Request")
                .map((p) => (
                  <Field
                    key={p.name}
                    label={`${p.name} (${p.in}${p.required ? ", required" : ", optional"})`}
                  >
                    <input
                      value={values[p.name] || ""}
                      placeholder={p.schema.enum?.join(" · ")}
                      onChange={(e) => {
                        setValues({ ...values, [p.name]: e.target.value });
                        setConfirm(false);
                      }}
                    />
                  </Field>
                ))}
              {bodySchema && (
                <>
                  <Field
                    helpDoc="api"
                    label="Request body (JSON)"
                    hint="The template shows field shapes. Replace values and remove optional fields you do not need."
                  >
                    <textarea
                      className="api-json"
                      rows={12}
                      spellCheck={false}
                      value={body}
                      onChange={(e) => {
                        setBody(e.target.value);
                        setConfirm(false);
                      }}
                    />
                  </Field>
                  <details>
                    <summary>Request Schema</summary>
                    <pre>
                      {JSON.stringify(resolve(bodySchema, spec), null, 2)}
                    </pre>
                  </details>
                </>
              )}
              <details>
                <summary>Response Schemas and Status Codes</summary>
                <pre>{JSON.stringify(endpoint.responses, null, 2)}</pre>
              </details>
              {endpoint.method !== "GET" && (
                <label className="api-confirm">
                  <input
                    type="checkbox"
                    checked={confirm}
                    onChange={(e) => setConfirm(e.target.checked)}
                  />{" "}
                  I reviewed this request and want to send it to this workspace.
                </label>
              )}
              <div className="api-actions">
                <button
                  className="primary"
                  onClick={execute}
                  disabled={busy || (endpoint.method !== "GET" && !confirm)}
                >
                  <Play size={16} />
                  {busy ? "Sending…" : "Send Request"}
                </button>
                {busy && (
                  <button onClick={() => request.current?.abort()}>
                    Stop Waiting
                  </button>
                )}
                {result && (
                  <button onClick={() => setResult(undefined)}>
                    Clear Response
                  </button>
                )}
              </div>
              {result && (
                <div className="api-result" aria-live="polite">
                  <h3>
                    Response{" "}
                    <Badge tone={result.status < 400 ? "green" : "red"}>
                      {result.status}
                    </Badge>
                  </h3>
                  {result.location && (
                    <p>
                      Execution: <code>{result.location}</code>
                    </p>
                  )}
                  <pre>{result.text}</pre>
                  <small>
                    Display is limited to 100,000 characters. Responses may
                    contain secrets.
                  </small>
                </div>
              )}
            </>
          )}
          {isSocket && (
            <div className="api-stream">
              <h3>Watch an Execution</h3>
              <HelpTip doc="api">
                Shows the current job, then changed snapshots every two seconds.
                Reconnect to read the latest state after a disconnect.
              </HelpTip>
              <Field label="Execution ID">
                <input
                  disabled={stream === "Connecting" || stream === "Watching"}
                  value={job}
                  onChange={(e) => setJob(e.target.value)}
                  placeholder="Paste a job ID from Executions"
                />
              </Field>
              <div className="api-actions">
                <button
                  className="primary"
                  onClick={watch}
                  disabled={stream === "Connecting" || stream === "Watching"}
                >
                  <Radio size={16} />
                  Watch Execution
                </button>
                <button
                  onClick={() => socket.current?.close()}
                  disabled={!socket.current}
                >
                  <X size={16} />
                  Disconnect
                </button>
                <Badge>{stream}</Badge>
              </div>
              <pre>
                {snapshot ||
                  JSON.stringify(
                    {
                      id: "request-1",
                      type: "request",
                      method: "GET",
                      path: "/api/environments",
                    },
                    null,
                    2,
                  )}
              </pre>
            </div>
          )}
          <details className="api-models">
            <summary>Data Models</summary>
            <pre>{JSON.stringify(spec.components.schemas, null, 2)}</pre>
          </details>
        </section>
      </div>
    </>
  );
}
