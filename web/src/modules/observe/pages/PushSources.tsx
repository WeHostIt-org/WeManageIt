// Push Sources (Observe › Ingestion › Push Sources, administrators): the
// addresses for Loki, InfluxDB line protocol, Elasticsearch bulk and HTTP
// endpoints, and the source definitions that bind each protocol to a token
// with its own mapping, relabelling and limits, a preview, copy-ready
// client snippets and Send Test Data. StatsD and Graphite listeners are
// defined here and run in the Alloy Gateway add-on. Logic: push.ts.
import { useMemo, useState } from "react";
import { Plus } from "lucide-react";
import { api, message, type Environment } from "../../../lib/api";
import { Empty, ErrorBox, Field, Modal } from "../../../components/ui";
import { confirmAction } from "../../../components/ConfirmDialog";
import { Ago, Panel, Status } from "../../../components/workspace";
import { HelpTip } from "../../../components/HelpTip";
import { CopyButton, Note, Pairs, splitList, useLoad } from "./common";
import { fromPairs } from "./api";
import { formatDateTime } from "../../../lib/datetime";
import {
  defaultConfig,
  droppedWords,
  protocolLabel,
  protocols,
  sampleFor,
  slugFrom,
  snippets,
  summary,
  type Protocol,
  type PushReport,
} from "./push";

type MetricMap = {
  name?: string;
  namePath?: string;
  value: string;
  counter?: boolean;
};
type Mapping = {
  format: "json" | "ndjson" | "csv" | "form";
  signal: "metrics" | "logs";
  records?: string;
  time?: string;
  timeFormat?: string;
  metrics?: MetricMap[];
  labels?: Record<string, string>;
  body?: string;
  level?: string;
};
type Template = {
  match: string;
  name: string;
  labels?: Record<string, string>;
};
type SourceConfig = {
  counters?: string[];
  boolAsNumber?: boolean;
  mapping?: Mapping;
  templates?: Template[];
  flushSeconds?: number;
  quantiles?: number[];
  index?: string;
};
type PushStats = {
  requests: number;
  accepted: number;
  rejected: number;
  dropped: number;
  lastAt: string | null;
  recent: PushReport["rejections"];
};
type Source = {
  id: string;
  name: string;
  protocol: Protocol;
  signal: string;
  slug?: string;
  tokenId: string;
  tokenName: string;
  tokenPrefix: string;
  tokenActive: boolean;
  environmentId: string;
  enabled: boolean;
  config: SourceConfig;
  relabel: unknown[];
  maxBodyBytes: number;
  bytesPerSecond: number;
  signingSecret: boolean;
  version: number;
  stats: PushStats;
  gateways?: string[];
  lastUsedAt: string | null;
};
type MappingTemplate = {
  id: string;
  name: string;
  mapping: Mapping;
  sample: string;
  header?: string;
};
type SourcesView = {
  core: string;
  sources: Source[];
  templates: MappingTemplate[];
  unbound: Record<string, PushStats>;
};
type Token = {
  id: string;
  name: string;
  prefix: string;
  signals: string[];
  environmentId: string;
  workspaceId: string;
  revokedAt: string | null;
  expiresAt: string | null;
};
type Row = {
  metric?: string;
  labels: Record<string, string>;
  time: string;
  value?: number;
  level?: string;
  body?: string;
};
type MappedLine = {
  line: number;
  input: string;
  metric: string;
  labels: Record<string, string>;
  type: string;
  value: number;
  template?: string;
  stored: string[];
};
type Preview = {
  report: PushReport;
  rows: Row[];
  lines?: MappedLine[];
  written: boolean;
  note?: string;
};

const labelText = (l: Record<string, string>) =>
  Object.entries(l)
    .map(([k, v]) => `${k}="${v}"`)
    .join(", ");

export function PushSourcesTab({
  environments,
}: {
  environments: Environment[];
}) {
  const view = useLoad(() => api<SourcesView>("/observe/ingest-sources"), [], {
    keys: ["api:/observe/ingest-sources", "api:/observe/ingest-tokens"],
  });
  const [editing, setEditing] = useState<Source | "new" | null>(null);
  const [shown, setShown] = useState("");
  const [testing, setTesting] = useState<Source | null>(null);
  const [result, setResult] = useState<{ name: string; p: Preview } | null>(
    null,
  );
  const [error, setError] = useState("");
  const core = view.data?.core || location.origin;
  const remove = async (s: Source) => {
    if (
      !(await confirmAction({
        title: `Remove Source “${s.name}”?`,
        body:
          s.protocol === "statsd" || s.protocol === "graphite"
            ? "Gateways that run this listener stop sending its data."
            : "Its token stays; pushes with it use the protocol's defaults again.",
        confirmLabel: "Remove Source",
        danger: true,
      }))
    )
      return;
    api(`/observe/ingest-sources/${s.id}`, "DELETE")
      .then(() => view.reload())
      .catch((e) => setError(message(e)));
  };
  const sendTest = (s: Source) => {
    if (s.protocol === "http") {
      setTesting(s);
      return;
    }
    setError("");
    api<Preview>(`/observe/ingest-sources/${s.id}/test`, "POST", {})
      .then((p) => {
        setResult({ name: s.name, p });
        void view.reload();
      })
      .catch((e) => setError(message(e)));
  };
  const endpoints: [string, string][] = [
    ["Loki push", `${core}/loki/api/v1/push`],
    ["InfluxDB 2 write", `${core}/ingest/influx/api/v2/write`],
    ["InfluxDB 1 write", `${core}/ingest/influx/write`],
    ["Elasticsearch bulk", `${core}/ingest/elastic/_bulk`],
    ["Datadog agent", `${core}/ingest/datadog`],
    ...(view.data?.sources ?? [])
      .filter((s) => s.protocol === "http")
      .map(
        (s) =>
          [`HTTP: ${s.name}`, `${core}/ingest/v1/http/${s.slug}`] as [
            string,
            string,
          ],
      ),
  ];
  const unbound = Object.entries(view.data?.unbound ?? {});
  return (
    <>
      <div className="button-row">
        <button
          type="button"
          className="primary"
          onClick={() => setEditing("new")}
        >
          <Plus size={16} aria-hidden="true" /> New Source
        </button>
      </div>
      <Note help>
        Senders that speak Loki, InfluxDB line protocol, Elasticsearch bulk, the
        Datadog agent&apos;s API or plain HTTP push here with an ingest token. A
        source adds a mapping, relabelling and limits for one token and
        protocol. StatsD and Graphite arrive at the Alloy Gateway; define their
        listeners here.
      </Note>
      <ErrorBox error={error || view.error} />
      {shown && (
        <div className="ox-once" role="status">
          <p>
            <Status tone="warn">
              Copy this token now; it is shown only once.
            </Status>
          </p>
          <code>{shown}</code>
          <div className="button-row">
            <CopyButton text={shown} label="Copy the token" />
            <button type="button" onClick={() => setShown("")}>
              I Have Stored It
            </button>
          </div>
        </div>
      )}
      {result && (
        <div className="ox-once" role="status">
          <p>
            <Status
              tone={
                result.p.report.rejected
                  ? "warn"
                  : result.p.written
                    ? "good"
                    : "neutral"
              }
            >
              {result.name}: {summary(result.p.report)}
              {result.p.written ? ", stored" : ""}
            </Status>
          </p>
          {result.p.note && <p>{result.p.note}</p>}
          <Rejections report={result.p.report} />
          <div className="button-row">
            <button type="button" onClick={() => setResult(null)}>
              Dismiss
            </button>
          </div>
        </div>
      )}
      <div
        className="table-scroll"
        tabIndex={0}
        role="region"
        aria-label="Push addresses"
      >
        <table className="ox-table">
          <caption className="ox-caption">Push addresses</caption>
          <thead>
            <tr>
              <th scope="col">Protocol</th>
              <th scope="col">Address (POST)</th>
              <th scope="col">
                <span className="sr-only">Copy</span>
              </th>
            </tr>
          </thead>
          <tbody>
            {endpoints.map(([k, v]) => (
              <tr key={k}>
                <th scope="row">{k}</th>
                <td>
                  <code>{v}</code>
                </td>
                <td>
                  <CopyButton text={v} label={`Copy the ${k} address`} />
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      {view.data && view.data.sources.length === 0 && (
        <Empty
          title="No Push Sources Yet"
          action={
            <button
              type="button"
              className="primary"
              onClick={() => setEditing("new")}
            >
              <Plus size={16} aria-hidden="true" /> New Source
            </button>
          }
        >
          Any ingest token can push to the addresses above with each protocol's
          defaults. Add a source for an HTTP endpoint, a StatsD or Graphite
          listener, or your own mapping and limits.
        </Empty>
      )}
      {view.data && view.data.sources.length > 0 && (
        <div
          className="table-scroll"
          tabIndex={0}
          role="region"
          aria-label="Push sources"
        >
          <table className="ox-table">
            <caption className="ox-caption">
              Push sources · counts since Core started
            </caption>
            <thead>
              <tr>
                <th scope="col">Name</th>
                <th scope="col">Token</th>
                <th scope="col">State</th>
                <th scope="col">Last Data</th>
                <th scope="col" className="num">
                  Accepted
                </th>
                <th scope="col" className="num">
                  Rejected
                </th>
                <th scope="col">
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {view.data.sources.map((s) => {
                const last = s.stats.lastAt ?? s.lastUsedAt;
                return (
                  <tr key={s.id}>
                    <th scope="row">
                      {s.name}
                      <span className="ox-detail">
                        {protocolLabel(s.protocol)}
                        {s.slug ? ` · /ingest/v1/http/${s.slug}` : ""}
                        {s.gateways?.length
                          ? ` · runs in ${s.gateways.join(", ")}`
                          : s.protocol === "statsd" || s.protocol === "graphite"
                            ? " · no gateway runs it yet"
                            : ""}
                      </span>
                      {s.stats.recent.length > 0 && (
                        <details className="ox-detail">
                          <summary>
                            {s.stats.recent.length} recent{" "}
                            {s.stats.recent.length === 1
                              ? "rejection"
                              : "rejections"}
                          </summary>
                          <Rejections
                            report={{
                              accepted: 0,
                              rejected: s.stats.recent.length,
                              rejections: s.stats.recent,
                            }}
                          />
                        </details>
                      )}
                    </th>
                    <td>
                      {s.tokenName}
                      <span className="ox-detail">{s.tokenPrefix}…</span>
                      {!s.tokenActive && (
                        <Status tone="bad">Token revoked or expired</Status>
                      )}
                    </td>
                    <td>
                      {s.enabled ? (
                        <Status tone="good">On</Status>
                      ) : (
                        <Status tone="neutral">Off</Status>
                      )}
                    </td>
                    <td>{last ? <Ago at={last} /> : "Never"}</td>
                    <td className="num">{s.stats.accepted.toLocaleString()}</td>
                    <td className="num">
                      {s.stats.rejected.toLocaleString()}
                      {s.stats.dropped > 0 && (
                        <span className="ox-detail">
                          {s.stats.dropped.toLocaleString()} dropped
                        </span>
                      )}
                    </td>
                    <td>
                      <div className="button-row">
                        <button type="button" onClick={() => setEditing(s)}>
                          Edit
                        </button>
                        <button type="button" onClick={() => sendTest(s)}>
                          {s.protocol === "http"
                            ? "Send or Upload"
                            : "Send Test Data"}
                        </button>
                        <button type="button" onClick={() => void remove(s)}>
                          Remove
                        </button>
                      </div>
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      )}
      {unbound.length > 0 && (
        <div
          className="table-scroll"
          tabIndex={0}
          role="region"
          aria-label="Pushes without a source"
        >
          <table className="ox-table">
            <caption className="ox-caption">
              Pushes without a source (protocol defaults)
            </caption>
            <thead>
              <tr>
                <th scope="col">Protocol</th>
                <th scope="col">Last Data</th>
                <th scope="col" className="num">
                  Accepted
                </th>
                <th scope="col" className="num">
                  Rejected
                </th>
              </tr>
            </thead>
            <tbody>
              {unbound.map(([p, st]) => (
                <tr key={p}>
                  <th scope="row">
                    {p === "automation" ? "Automation" : protocolLabel(p)}
                  </th>
                  <td>{st.lastAt ? <Ago at={st.lastAt} /> : "Never"}</td>
                  <td className="num">{st.accepted.toLocaleString()}</td>
                  <td className="num">{st.rejected.toLocaleString()}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {editing && view.data && (
        <SourceForm
          source={editing === "new" ? null : editing}
          view={view.data}
          environments={environments}
          onClose={() => setEditing(null)}
          onSaved={(token) => {
            setEditing(null);
            if (token) setShown(token);
            void view.reload();
          }}
        />
      )}
      {testing && (
        <TestDialog
          source={testing}
          onClose={() => setTesting(null)}
          onDone={(p) => {
            setResult({ name: testing.name, p });
            setTesting(null);
            void view.reload();
          }}
        />
      )}
    </>
  );
}

function Rejections({ report }: { report: PushReport }) {
  if (!report.rejections.length && !report.dropped) return null;
  return (
    <>
      {report.rejections.length > 0 && (
        <ul className="ox-list">
          {report.rejections.map((r, i) => (
            <li key={i}>
              {r.line > 0 ? `Line ${r.line}: ` : ""}
              {r.reason}
              {r.text && (
                <>
                  {" "}
                  <code>{r.text}</code>
                </>
              )}
            </li>
          ))}
        </ul>
      )}
      {report.dropped && Object.keys(report.dropped).length > 0 && (
        <p className="ox-detail">Left out: {droppedWords(report.dropped)}</p>
      )}
    </>
  );
}

// TestDialog sends an HTTP endpoint a sample, or a CSV file once.
function TestDialog({
  source,
  onClose,
  onDone,
}: {
  source: Source;
  onClose: () => void;
  onDone: (p: Preview) => void;
}) {
  const [body, setBody] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const send = () => {
    setBusy(true);
    setError("");
    api<Preview>(`/observe/ingest-sources/${source.id}/test`, "POST", {
      body,
      contentType: source.config.mapping?.format === "csv" ? "text/csv" : "",
    })
      .then(onDone)
      .catch((e) => setError(message(e)))
      .finally(() => setBusy(false));
  };
  return (
    <Modal title={`Send Data to “${source.name}”`} onClose={onClose}>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          send();
        }}
      >
        <Field label="Body">
          <textarea
            rows={8}
            value={body}
            onChange={(e) => setBody(e.target.value)}
            required
            spellCheck={false}
          />
        </Field>
        <Field label="Or Upload a File">
          <input
            type="file"
            accept=".csv,.json,.ndjson,.txt,text/csv,application/json"
            onChange={(e) => {
              const f = e.target.files?.[0];
              if (!f) return;
              if (f.size > 16 << 20) {
                setError("The file is larger than 16 MiB.");
                return;
              }
              void f.text().then(setBody);
            }}
          />
        </Field>
        <HelpTip doc="observe" className="muted ox-small">
          The body is mapped with this endpoint's mapping and stored with its
          token, as if the sender had pushed it.
        </HelpTip>
        <ErrorBox error={error} />
        <div className="button-row">
          <button type="submit" className="primary" disabled={busy || !body}>
            Send
          </button>
          <button type="button" onClick={onClose}>
            Cancel
          </button>
        </div>
      </form>
    </Modal>
  );
}

const templatesText = (ts: Template[] | undefined) =>
  (ts ?? [])
    .map(
      (t) =>
        `${t.match} ${t.name}${Object.entries(t.labels ?? {})
          .map(([k, v]) => ` ${k}=${v}`)
          .join("")}`,
    )
    .join("\n");

// parseTemplates reads one template per line: match name label=$1 ….
export function parseTemplates(s: string): Template[] {
  return s
    .split("\n")
    .map((l) => l.trim())
    .filter(Boolean)
    .map((l) => {
      const [match, name, ...rest] = l.split(/\s+/);
      const labels: Record<string, string> = {};
      for (const r of rest) {
        const i = r.indexOf("=");
        if (i > 0) labels[r.slice(0, i)] = r.slice(i + 1);
      }
      return { match, name: name ?? "", labels };
    });
}

function SourceForm({
  source,
  view,
  environments,
  onClose,
  onSaved,
}: {
  source: Source | null;
  view: SourcesView;
  environments: Environment[];
  onClose: () => void;
  onSaved: (token: string) => void;
}) {
  const tokens = useLoad(() => api<Token[]>("/observe/ingest-tokens"), []);
  const [protocol, setProtocol] = useState<Protocol>(
    source?.protocol ?? "loki",
  );
  const [name, setName] = useState(source?.name ?? "");
  const [slug, setSlug] = useState(source?.slug ?? "");
  const [tokenId, setTokenId] = useState(source?.tokenId ?? "");
  const [newToken, setNewToken] = useState(!source);
  const [server, setServer] = useState("");
  const [enabled, setEnabled] = useState(
    source?.enabled ?? !(protocol === "statsd" || protocol === "graphite"),
  );
  const [config, setConfig] = useState<SourceConfig>(
    source?.config ?? (defaultConfig("loki") as SourceConfig),
  );
  const [templates, setTemplates] = useState(
    templatesText(source?.config.templates),
  );
  const [relabel, setRelabel] = useState(
    source?.relabel?.length ? JSON.stringify(source.relabel, null, 2) : "",
  );
  const [maxBody, setMaxBody] = useState(source?.maxBodyBytes ?? 0);
  const [bytesPS, setBytesPS] = useState(source?.bytesPerSecond ?? 0);
  const [secret, setSecret] = useState("");
  const [clearSecret, setClearSecret] = useState(false);
  const [sample, setSample] = useState(sampleFor(source?.protocol ?? "loki"));
  const [preview, setPreview] = useState<Preview | null>(null);
  const [client, setClient] = useState(0);
  const [error, setError] = useState("");
  const listener = protocol === "statsd" || protocol === "graphite";
  const mapping: Mapping = config.mapping ?? {
    format: "json",
    signal: "logs",
    body: "message",
  };
  const setMapping = (m: Partial<Mapping>) =>
    setConfig({ ...config, mapping: { ...mapping, ...m } });
  const chooseProtocol = (p: Protocol) => {
    setProtocol(p);
    setConfig(
      (p === "http"
        ? { mapping: view.templates[0]?.mapping }
        : defaultConfig(p)) as SourceConfig,
    );
    setSample(p === "http" ? (view.templates[0]?.sample ?? "") : sampleFor(p));
    setTemplates("");
    setEnabled(!(p === "statsd" || p === "graphite"));
    setPreview(null);
    setClient(0);
  };
  const liveTokens = (tokens.data ?? []).filter(
    (t) =>
      !t.revokedAt &&
      !(t.expiresAt && new Date(t.expiresAt).getTime() < Date.now()),
  );
  const fullConfig = (): SourceConfig => {
    const c = { ...config };
    if (listener) c.templates = parseTemplates(templates);
    return c;
  };
  const relabelValue = (): unknown[] | null => {
    if (!relabel.trim()) return [];
    try {
      const v = JSON.parse(relabel);
      return Array.isArray(v) ? v : null;
    } catch {
      return null;
    }
  };
  const runPreview = () => {
    const rl = relabelValue();
    if (rl === null) {
      setError("Relabelling must be a JSON list of rules.");
      return;
    }
    setError("");
    api<Preview>("/observe/ingest-sources/preview", "POST", {
      protocol,
      config: fullConfig(),
      relabel: rl,
      body: sample,
    })
      .then(setPreview)
      .catch((e) => setError(message(e)));
  };
  const save = () => {
    const rl = relabelValue();
    if (rl === null) {
      setError("Relabelling must be a JSON list of rules.");
      return;
    }
    const body = {
      name,
      protocol,
      slug: protocol === "http" ? slug || slugFrom(name) : "",
      tokenId: newToken ? "" : tokenId,
      newToken: !source && newToken ? { environmentId: server } : undefined,
      enabled,
      config: fullConfig(),
      relabel: rl,
      maxBodyBytes: maxBody,
      bytesPerSecond: bytesPS,
      signingSecret: secret,
      clearSigningSecret: clearSecret,
      version: source?.version ?? 0,
    };
    const req = source
      ? api(`/observe/ingest-sources/${source.id}`, "PUT", body).then(() => "")
      : api<{ token: string }>("/observe/ingest-sources", "POST", body).then(
          (r) => r.token,
        );
    req.then(onSaved).catch((e) => setError(message(e)));
  };
  const gatewayHost = useMemo(() => {
    try {
      return new URL(view.core || location.origin).hostname;
    } catch {
      return "";
    }
  }, [view.core]);
  const snips = snippets(protocol, view.core || location.origin, {
    slug: slug || slugFrom(name),
    gatewayHost: listener ? undefined : gatewayHost,
  });
  const snip = snips[Math.min(client, snips.length - 1)];
  return (
    <Modal
      title={source ? `Edit Source “${source.name}”` : "New Push Source"}
      onClose={onClose}
      wide
    >
      <form
        onSubmit={(e) => {
          e.preventDefault();
          save();
        }}
      >
        <div className="ox-grid">
          <Field label="Protocol">
            <select
              value={protocol}
              disabled={!!source}
              onChange={(e) => chooseProtocol(e.target.value as Protocol)}
            >
              {protocols.map((p) => (
                <option key={p.id} value={p.id}>
                  {p.label}
                </option>
              ))}
            </select>
          </Field>
          <Field label="Name">
            <input
              value={name}
              onChange={(e) => setName(e.target.value)}
              required
              maxLength={80}
            />
          </Field>
          {protocol === "http" && (
            <Field
              label="Path"
              hint="The endpoint's address ends with /ingest/v1/http/ and this path."
            >
              <input
                value={slug}
                placeholder={slugFrom(name) || "builds"}
                pattern="[a-z0-9][a-z0-9\-]{1,62}"
                onChange={(e) => setSlug(e.target.value)}
              />
            </Field>
          )}
        </div>
        <fieldset className="ox-checks">
          <legend>Token</legend>
          {!source && (
            <label className="check">
              <input
                type="radio"
                name="token-kind"
                checked={newToken}
                onChange={() => setNewToken(true)}
              />
              New Token for This Source
            </label>
          )}
          <label className="check">
            <input
              type="radio"
              name="token-kind"
              checked={!newToken}
              onChange={() => setNewToken(false)}
            />
            Existing Token
          </label>
        </fieldset>
        {newToken && !source ? (
          <Field
            label="Server"
            hint={
              listener
                ? "Listeners have no authentication of their own, so their data must belong to a Server."
                : "Data is labelled with this Server, so only people who may read it see it."
            }
          >
            <select
              value={server}
              onChange={(e) => setServer(e.target.value)}
              required={listener}
            >
              {!listener && (
                <option value="">None (instance level, administrators)</option>
              )}
              {listener && <option value="">Choose a Server</option>}
              {environments.map((e) => (
                <option key={e.id} value={e.id}>
                  {e.name}
                </option>
              ))}
            </select>
          </Field>
        ) : (
          <Field label="Existing Token">
            <select
              value={tokenId}
              onChange={(e) => setTokenId(e.target.value)}
              required
            >
              <option value="">Choose a token</option>
              {liveTokens.map((t) => (
                <option key={t.id} value={t.id}>
                  {t.name} ({t.prefix}…, {t.signals.join(", ")})
                </option>
              ))}
            </select>
          </Field>
        )}
        <label className="check">
          <input
            type="checkbox"
            checked={enabled}
            onChange={(e) => setEnabled(e.target.checked)}
          />
          On
        </label>
        {listener && !enabled && (
          <p className="ox-detail">
            Off: the gateway may run it, but Core refuses its data.
          </p>
        )}

        {protocol === "influx" && (
          <div className="ox-grid">
            <Field
              label="Counters"
              hint="Metric name patterns stored as counters, such as net_bytes_*; others are gauges."
            >
              <input
                value={(config.counters ?? []).join(", ")}
                onChange={(e) =>
                  setConfig({ ...config, counters: splitList(e.target.value) })
                }
              />
            </Field>
            <label className="check">
              <input
                type="checkbox"
                checked={!!config.boolAsNumber}
                onChange={(e) =>
                  setConfig({ ...config, boolAsNumber: e.target.checked })
                }
              />
              Store Booleans as 1 and 0
            </label>
          </div>
        )}
        {protocol === "elastic" && (
          <Field
            label="Default Index Label"
            hint="The index label for actions that name no index."
          >
            <input
              value={config.index ?? ""}
              onChange={(e) => setConfig({ ...config, index: e.target.value })}
            />
          </Field>
        )}
        {protocol === "http" && (
          <MappingEditor
            mapping={mapping}
            templates={view.templates}
            onChange={setMapping}
            onTemplate={(t) => {
              setConfig({ ...config, mapping: t.mapping });
              setSample(t.sample);
              setPreview(null);
            }}
          />
        )}
        {protocol === "http" && (
          <div className="ox-grid">
            <Field
              label="Signing Secret"
              hint="For senders that sign the body (X-Hub-Signature-256) instead of sending the token."
            >
              <input
                type="password"
                autoComplete="new-password"
                value={secret}
                placeholder={
                  source?.signingSecret ? "Set; type to replace" : ""
                }
                onChange={(e) => setSecret(e.target.value)}
              />
            </Field>
            {source?.signingSecret && (
              <label className="check">
                <input
                  type="checkbox"
                  checked={clearSecret}
                  onChange={(e) => setClearSecret(e.target.checked)}
                />
                Remove the Signing Secret
              </label>
            )}
          </div>
        )}
        {listener && (
          <>
            <Field
              label="Templates"
              hint="One per line: pattern, metric name, then labels. servers.*.cpu.* cpu server=$1 core=$2"
            >
              <textarea
                rows={4}
                value={templates}
                spellCheck={false}
                onChange={(e) => setTemplates(e.target.value)}
              />
            </Field>
            <div className="ox-grid">
              <Field label="Flush Interval (seconds)">
                <input
                  type="number"
                  min={5}
                  max={300}
                  value={config.flushSeconds ?? 15}
                  onChange={(e) =>
                    setConfig({
                      ...config,
                      flushSeconds: Number(e.target.value),
                    })
                  }
                />
              </Field>
              {protocol === "statsd" && (
                <Field
                  label="Timer Percentiles"
                  hint="Between 0 and 1, such as 0.5, 0.9, 0.99."
                >
                  <input
                    value={(config.quantiles ?? []).join(", ")}
                    onChange={(e) =>
                      setConfig({
                        ...config,
                        quantiles: splitList(e.target.value)
                          .map(Number)
                          .filter((n) => !Number.isNaN(n)),
                      })
                    }
                  />
                </Field>
              )}
            </div>
            <p className="ox-detail">
              Changing templates or the flush interval takes effect when the
              Alloy Gateway is installed again.
            </p>
          </>
        )}
        {!listener && (
          <details>
            <summary>Relabelling and Limits</summary>
            <Field
              label="Relabelling Rules (JSON)"
              hint='Prometheus relabel rules, such as [{"source_labels":["__name__"],"regex":"debug_.*","action":"drop"}].'
            >
              <textarea
                rows={4}
                value={relabel}
                spellCheck={false}
                onChange={(e) => setRelabel(e.target.value)}
              />
            </Field>
            <div className="ox-grid">
              <Field label="Largest Body (bytes, 0 for 16 MiB)">
                <input
                  type="number"
                  min={0}
                  max={16 << 20}
                  value={maxBody}
                  onChange={(e) => setMaxBody(Number(e.target.value))}
                />
              </Field>
              <Field label="Bytes per Second (0 for no limit)">
                <input
                  type="number"
                  min={0}
                  value={bytesPS}
                  onChange={(e) => setBytesPS(Number(e.target.value))}
                />
              </Field>
            </div>
          </details>
        )}

        <Panel
          title="Preview"
          action={
            <button type="button" onClick={runPreview}>
              Preview
            </button>
          }
        >
          <Field label="Sample">
            <textarea
              rows={5}
              value={sample}
              spellCheck={false}
              onChange={(e) => setSample(e.target.value)}
            />
          </Field>
          {preview && <PreviewView preview={preview} />}
        </Panel>

        <Panel
          title="Client Snippet"
          action={
            snip && <CopyButton text={snip.text} label="Copy the snippet" />
          }
        >
          <Field label="Client">
            <select
              value={client}
              onChange={(e) => setClient(Number(e.target.value))}
            >
              {snips.map((s, i) => (
                <option key={s.client} value={i}>
                  {s.client}
                </option>
              ))}
            </select>
          </Field>
          {snip && <pre className="ox-pre">{snip.text}</pre>}
          {listener && (
            <p className="ox-detail">
              Send to the Server that runs the Alloy Gateway, on the port set
              there. Install or reinstall the gateway with this listener's name
              in its {protocol === "statsd" ? "StatsD" : "Graphite"} Listener
              setting.
            </p>
          )}
        </Panel>

        {!source && newToken && (
          <HelpTip doc="observe" className="muted ox-small">
            Creating a token asks you to confirm your sign-in.
          </HelpTip>
        )}
        <ErrorBox error={error} />
        <div className="button-row">
          <button type="submit" className="primary">
            {source ? "Save Source" : "Add Source"}
          </button>
          <button type="button" onClick={onClose}>
            Cancel
          </button>
        </div>
      </form>
    </Modal>
  );
}

function PreviewView({ preview }: { preview: Preview }) {
  const r = preview.report;
  return (
    <div role="status">
      <p>
        <Status tone={r.rejected ? "warn" : r.accepted ? "good" : "neutral"}>
          {summary(r)}
        </Status>
      </p>
      <Rejections report={r} />
      {preview.lines && preview.lines.length > 0 && (
        <div
          className="table-scroll"
          tabIndex={0}
          role="region"
          aria-label="Mapped lines"
        >
          <table className="ox-table">
            <caption className="ox-caption">What the gateway stores</caption>
            <thead>
              <tr>
                <th scope="col">Line</th>
                <th scope="col">Metric</th>
                <th scope="col">Labels</th>
                <th scope="col">Type</th>
                <th scope="col">Template</th>
              </tr>
            </thead>
            <tbody>
              {preview.lines.map((l) => (
                <tr key={l.line}>
                  <th scope="row">
                    <code>{l.input}</code>
                  </th>
                  <td>
                    {l.metric}
                    {l.stored.length > 1 && (
                      <span className="ox-detail">{l.stored.join(", ")}</span>
                    )}
                  </td>
                  <td>{labelText(l.labels) || "None"}</td>
                  <td>{l.type}</td>
                  <td>{l.template || "None (dots become _)"}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {preview.rows.length > 0 && (
        <div
          className="table-scroll"
          tabIndex={0}
          role="region"
          aria-label="Rows that would be stored"
        >
          <table className="ox-table">
            <caption className="ox-caption">
              What would be stored
              {preview.rows.length >= 100 ? ", the first 100" : ""}
            </caption>
            <thead>
              <tr>
                <th scope="col">Time</th>
                {preview.rows[0].metric !== undefined ? (
                  <>
                    <th scope="col">Metric</th>
                    <th scope="col">Labels</th>
                    <th scope="col" className="num">
                      Value
                    </th>
                  </>
                ) : (
                  <>
                    <th scope="col">Level</th>
                    <th scope="col">Labels</th>
                    <th scope="col">Line</th>
                  </>
                )}
              </tr>
            </thead>
            <tbody>
              {preview.rows.map((row, i) => (
                <tr key={i}>
                  <td>
                    <time dateTime={row.time}>
                      {formatDateTime(new Date(row.time))}
                    </time>
                  </td>
                  {row.metric !== undefined ? (
                    <>
                      <th scope="row">{row.metric}</th>
                      <td>{labelText(row.labels) || "None"}</td>
                      <td className="num">{row.value}</td>
                    </>
                  ) : (
                    <>
                      <td>{row.level}</td>
                      <td>{labelText(row.labels) || "None"}</td>
                      <th scope="row">{row.body}</th>
                    </>
                  )}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </div>
  );
}

function MappingEditor({
  mapping,
  templates,
  onChange,
  onTemplate,
}: {
  mapping: Mapping;
  templates: MappingTemplate[];
  onChange: (m: Partial<Mapping>) => void;
  onTemplate: (t: MappingTemplate) => void;
}) {
  const metrics = mapping.metrics ?? [];
  const setMetric = (i: number, m: Partial<MetricMap>) =>
    onChange({
      metrics: metrics.map((x, j) => (j === i ? { ...x, ...m } : x)),
    });
  return (
    <fieldset className="ox-mapping">
      <legend>Mapping</legend>
      <div className="ox-grid">
        <Field label="Start From">
          <select
            value=""
            onChange={(e) => {
              const t = templates.find((x) => x.id === e.target.value);
              if (t) onTemplate(t);
            }}
          >
            <option value="">Choose a template</option>
            {templates.map((t) => (
              <option key={t.id} value={t.id}>
                {t.name}
              </option>
            ))}
          </select>
        </Field>
        <Field label="Format">
          <select
            value={mapping.format}
            onChange={(e) =>
              onChange({ format: e.target.value as Mapping["format"] })
            }
          >
            <option value="json">JSON</option>
            <option value="ndjson">NDJSON</option>
            <option value="csv">CSV</option>
            <option value="form">Form</option>
          </select>
        </Field>
        <Field label="Signal">
          <select
            value={mapping.signal}
            onChange={(e) =>
              onChange({
                signal: e.target.value as Mapping["signal"],
                metrics:
                  e.target.value === "metrics" && !metrics.length
                    ? [{ name: "", value: "" }]
                    : metrics,
              })
            }
          >
            <option value="metrics">Metrics</option>
            <option value="logs">Logs</option>
          </select>
        </Field>
        {mapping.format === "json" && (
          <Field
            label="Records Path"
            hint="Such as $.items[*]; empty reads the body."
          >
            <input
              value={mapping.records ?? ""}
              onChange={(e) => onChange({ records: e.target.value })}
            />
          </Field>
        )}
        <Field label="Time Path" hint="Empty uses the time of arrival.">
          <input
            value={mapping.time ?? ""}
            onChange={(e) => onChange({ time: e.target.value })}
          />
        </Field>
        <Field label="Time Format">
          <select
            value={mapping.timeFormat || "auto"}
            onChange={(e) => onChange({ timeFormat: e.target.value })}
          >
            <option value="auto">Automatic</option>
            <option value="rfc3339">RFC 3339</option>
            <option value="unix">Unix Seconds</option>
            <option value="unix_ms">Unix Milliseconds</option>
            <option value="unix_us">Unix Microseconds</option>
            <option value="unix_ns">Unix Nanoseconds</option>
          </select>
        </Field>
      </div>
      {mapping.signal === "logs" ? (
        <div className="ox-grid">
          <Field
            label="Log Line"
            hint="A path such as $.message, or text with {{path}} placeholders."
          >
            <input
              value={mapping.body ?? ""}
              onChange={(e) => onChange({ body: e.target.value })}
              required
            />
          </Field>
          <Field label="Level Path" hint="Empty finds the level in the line.">
            <input
              value={mapping.level ?? ""}
              onChange={(e) => onChange({ level: e.target.value })}
            />
          </Field>
        </div>
      ) : (
        <fieldset className="ox-pairs">
          <legend>Metrics</legend>
          {metrics.map((m, i) => (
            <div className="ox-pair" key={i}>
              <input
                aria-label={`Metric ${i + 1}: name`}
                placeholder="name"
                value={m.name ?? ""}
                onChange={(e) =>
                  setMetric(i, { name: e.target.value, namePath: undefined })
                }
              />
              <input
                aria-label={`Metric ${i + 1}: value path`}
                placeholder="value path"
                value={m.value}
                onChange={(e) => setMetric(i, { value: e.target.value })}
                required
              />
              <label className="check">
                <input
                  type="checkbox"
                  checked={!!m.counter}
                  onChange={(e) => setMetric(i, { counter: e.target.checked })}
                />
                Counter
              </label>
              <button
                type="button"
                aria-label={`Remove metric ${m.name || i + 1}`}
                onClick={() =>
                  onChange({ metrics: metrics.filter((_, j) => j !== i) })
                }
              >
                Remove
              </button>
            </div>
          ))}
          <button
            type="button"
            onClick={() =>
              onChange({ metrics: [...metrics, { name: "", value: "" }] })
            }
          >
            <Plus size={16} aria-hidden="true" /> Add Metric
          </button>
        </fieldset>
      )}
      <Pairs
        label="Labels"
        placeholder={["label", "path"]}
        value={Object.entries(mapping.labels ?? {})}
        onChange={(v) => onChange({ labels: fromPairs(v) })}
      />
    </fieldset>
  );
}
