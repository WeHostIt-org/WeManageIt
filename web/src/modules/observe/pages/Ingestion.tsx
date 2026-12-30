// Ingestion (#observe/ingestion, administrators): what agents collect,
// the OpenTelemetry and remote-write endpoints with ready-made
// configuration, ingest tokens, pull sources (scrape jobs, subscriptions),
// Profile Targets and the profile pipeline's status, and the write counters.
import { useEffect, useState } from "react";
import { Plus } from "lucide-react";
import { api, message, type Environment, type User } from "../../../lib/api";
import { Empty, ErrorBox, Field, Modal } from "../../../components/ui";
import { confirmAction } from "../../../components/ConfirmDialog";
import {
  Ago,
  MetricStrip,
  Panel,
  ResourceHeader,
  Status,
  Tabs,
} from "../../../components/workspace";
import {
  CopyButton,
  IntervalHint,
  LiveForm,
  Note,
  Pairs,
  splitList,
  useLiveForm,
  useLoad,
} from "./common";
import { fromPairs } from "./api";
import { CollectorsTab, OwnCollector } from "./Collectors";
import { ProfilesTab } from "../profiles/ProfilesIngestion";
import { PullSourcesTab } from "./PullSources";
import { PushSourcesTab } from "./PushSources";
import { protocolLabel } from "./push";
import { HostFleet } from "../../hosthealth/HostHealth";
import { poll } from "../../../lib/poll";
import { currentEdition, serves } from "../../../lib/edition";
import { HelpTip } from "../../../components/HelpTip";

// Collectors (the Alloy Gateway) and profiles come with Core add-ons, which
// a standalone app such as WeObserveIt leaves out (docs/WEOBSERVEIT.md).
const withAddons = () => serves(currentEdition(), "addons");

type LogSource = {
  kind: "journald" | "file" | "containers" | "eventlog";
  units?: string[];
  channels?: string[];
  paths?: string[];
  labels?: string[];
  mode?: string;
  multilineStart?: string;
};
const sourceWords: Record<LogSource["kind"], string> = {
  containers: "Containers",
  journald: "journald",
  file: "Files",
  eventlog: "Windows Event Log",
};
type AgentLogs = {
  environmentId: string;
  name: string;
  mode: "all" | "errors" | "off";
  sources: LogSource[] | null;
  allowPaths: string[] | null;
  redact: boolean;
  // 0 uses the instance's default collection interval.
  metricsIntervalSeconds: number;
  effectiveIntervalSeconds?: number;
  activeSeries?: number;
  default: boolean;
  version: number;
};

type Token = {
  id: string;
  name: string;
  prefix: string;
  signals: string[];
  environmentId: string;
  workspaceId: string;
  fixedLabels: Record<string, string> | null;
  seriesLimit: number;
  bytesPerSecond: number;
  createdBy: string;
  createdAt: string;
  lastUsedAt: string | null;
  expiresAt: string | null;
  revokedAt: string | null;
  managedBy?: string;
};
type Stats = {
  counters: Record<string, number>;
  bySource: { source: string; series: number }[] | null;
  // pushes: per push protocol since Core started (Push Sources).
  pushes?: Record<
    string,
    { requests: number; accepted: number; rejected: number; dropped: number }
  >;
};

export default function Ingestion({
  environments,
}: {
  user: User;
  environments: Environment[];
}) {
  const [tab, setTab] = useState("agents");
  return (
    <div className="workspace-page ox-page">
      <ResourceHeader
        crumbs={[{ label: "Observe" }, { label: "Ingestion" }]}
        title="Ingestion"
      />
      <Tabs
        label="Ingestion"
        active={tab}
        onChange={setTab}
        tabs={[
          { id: "agents", label: "Agents" },
          { id: "hosts", label: "Host Health" },
          { id: "collectors", label: "Collectors" },
          { id: "otlp", label: "OTLP and Remote Write" },
          { id: "push", label: "Push Sources" },
          { id: "tokens", label: "Tokens" },
          { id: "pull", label: "Pull Sources" },
          { id: "profiles", label: "Profiles" },
          { id: "stats", label: "Stats" },
        ].filter(
          (t) => withAddons() || (t.id !== "collectors" && t.id !== "profiles"),
        )}
      >
        {tab === "agents" && <Agents />}
        {tab === "hosts" && <HostFleet />}
        {tab === "collectors" && <CollectorsTab />}
        {tab === "otlp" && <Endpoints />}
        {tab === "push" && <PushSourcesTab environments={environments} />}
        {tab === "tokens" && <Tokens environments={environments} />}
        {tab === "pull" && <PullSourcesTab environments={environments} />}
        {tab === "profiles" && <ProfilesTab environments={environments} />}
        {tab === "stats" && <IngestStats />}
      </Tabs>
    </div>
  );
}

const modeWords: Record<string, string> = {
  errors: "Warnings and errors",
  all: "Everything",
  off: "Off",
};

function Agents() {
  const list = useLoad(() => api<AgentLogs[]>("/observe/agent-logs"), [], {
    keys: ["api:/observe/agent-logs", "api:/environments"],
  });
  const [editing, setEditing] = useState<AgentLogs | null>(null);
  return (
    <>
      <ErrorBox error={list.error} />
      <HelpTip doc="observe" className="muted">
        Agents send Server metrics and, by default, warning and error log lines.
        Choose per Server what they collect.
      </HelpTip>
      {list.data && list.data.length === 0 && (
        <Empty title="No Servers with Agents">
          Add a Server under Infrastructure first.
        </Empty>
      )}
      {list.data && list.data.length > 0 && (
        <div
          className="table-scroll"
          tabIndex={0}
          role="region"
          aria-label="Agent collection"
        >
          <table className="ox-table">
            <thead>
              <tr>
                <th scope="col">Server</th>
                <th scope="col">Logs</th>
                <th scope="col">Sources</th>
                <th scope="col" className="num">
                  Metrics Every
                </th>
                <th scope="col">Redaction</th>
                <th scope="col">
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {list.data.map((a) => (
                <tr key={a.environmentId}>
                  <th scope="row">
                    {a.name}
                    {a.default && (
                      <span className="ox-detail">Using the defaults</span>
                    )}
                  </th>
                  <td>
                    <Status tone={a.mode === "off" ? "neutral" : "good"}>
                      {modeWords[a.mode] ?? a.mode}
                    </Status>
                  </td>
                  <td>
                    {(a.sources ?? [])
                      .map((s) => sourceWords[s.kind] ?? s.kind)
                      .join(", ") || "Containers and journald"}
                  </td>
                  <td className="num">
                    {a.effectiveIntervalSeconds ?? a.metricsIntervalSeconds} s
                    {!a.metricsIntervalSeconds && (
                      <span className="ox-detail">Default</span>
                    )}
                  </td>
                  <td>
                    {a.redact ? (
                      <Status tone="good">On</Status>
                    ) : (
                      <Status tone="warn">Off</Status>
                    )}
                  </td>
                  <td>
                    <button type="button" onClick={() => setEditing(a)}>
                      Edit
                    </button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {editing && (
        <AgentForm
          agent={editing}
          latest={list.data?.find(
            (a) => a.environmentId === editing.environmentId,
          )}
          onClose={() => setEditing(null)}
          onSaved={() => {
            setEditing(null);
            void list.reload();
          }}
        />
      )}
    </>
  );
}

const agentInit = (x: AgentLogs): AgentLogs => ({
  ...x,
  sources: x.sources ?? [],
  allowPaths: x.allowPaths ?? [],
});

function AgentForm({
  agent,
  latest,
  onClose,
  onSaved,
}: {
  agent: AgentLogs;
  latest: AgentLogs | undefined;
  onClose: () => void;
  onSaved: () => void;
}) {
  const [a, setA] = useState<AgentLogs>(agentInit(agent));
  const [error, setError] = useState("");
  // Saving sends a's version, so input kept over a change elsewhere is
  // refused rather than overwriting it.
  const live = useLiveForm(latest, {
    values: a,
    init: agentInit,
    apply: setA,
    version: (x) => x.version,
  });
  const setSource = (i: number, s: LogSource) =>
    setA({ ...a, sources: (a.sources ?? []).map((x, j) => (j === i ? s : x)) });
  const save = () =>
    api(`/observe/agent-logs/${a.environmentId}`, "PUT", a)
      .then(onSaved)
      .catch((e) => setError(message(e)));
  return (
    <Modal title={`Collection on ${a.name}`} onClose={onClose} wide>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          void save();
        }}
      >
        <div className="ox-grid">
          <Field label="Log lines">
            <select
              value={a.mode}
              onChange={(e) =>
                setA({ ...a, mode: e.target.value as AgentLogs["mode"] })
              }
            >
              <option value="errors">Warnings and errors (default)</option>
              <option value="all">Everything</option>
              <option value="off">Off</option>
            </select>
          </Field>
          <Field label="Metrics Interval (Seconds)">
            <input
              type="number"
              min={0}
              max={300}
              value={a.metricsIntervalSeconds}
              aria-describedby="agent-interval-hint"
              onChange={(e) =>
                setA({ ...a, metricsIntervalSeconds: Number(e.target.value) })
              }
            />
            <span id="agent-interval-hint">
              <IntervalHint
                seconds={a.metricsIntervalSeconds}
                effective={agent.effectiveIntervalSeconds}
                series={agent.activeSeries}
              />
            </span>
          </Field>
        </div>
        <label className="check">
          <input
            type="checkbox"
            checked={a.redact}
            onChange={(e) => setA({ ...a, redact: e.target.checked })}
          />
          Redact secrets (tokens, passwords, keys) in lines before sending
        </label>
        <fieldset className="ox-pairs">
          <legend>Sources</legend>
          {(a.sources ?? []).map((s, i) => (
            <div className="ox-source" key={i}>
              <label>
                Kind
                <select
                  value={s.kind}
                  onChange={(e) =>
                    setSource(i, {
                      ...s,
                      kind: e.target.value as LogSource["kind"],
                    })
                  }
                >
                  {Object.entries(sourceWords).map(([k, word]) => (
                    <option key={k} value={k}>
                      {word}
                    </option>
                  ))}
                </select>
              </label>
              {s.kind === "journald" && (
                <label>
                  Units (comma separated, empty for all)
                  <input
                    value={(s.units ?? []).join(", ")}
                    onChange={(e) =>
                      setSource(i, { ...s, units: splitList(e.target.value) })
                    }
                  />
                </label>
              )}
              {s.kind === "eventlog" && (
                <label>
                  Channels (comma separated, empty for System and Application)
                  <input
                    value={(s.channels ?? []).join(", ")}
                    onChange={(e) =>
                      setSource(i, {
                        ...s,
                        channels: splitList(e.target.value),
                      })
                    }
                  />
                </label>
              )}
              {s.kind === "file" && (
                <label>
                  Paths (globs, comma separated)
                  <input
                    value={(s.paths ?? []).join(", ")}
                    onChange={(e) =>
                      setSource(i, { ...s, paths: splitList(e.target.value) })
                    }
                  />
                </label>
              )}
              {s.kind === "containers" && (
                <label>
                  Container labels (k=v, comma separated)
                  <input
                    value={(s.labels ?? []).join(", ")}
                    onChange={(e) =>
                      setSource(i, { ...s, labels: splitList(e.target.value) })
                    }
                  />
                </label>
              )}
              <label>
                Lines
                <select
                  value={s.mode ?? ""}
                  onChange={(e) =>
                    setSource(i, { ...s, mode: e.target.value || undefined })
                  }
                >
                  <option value="">As the Server</option>
                  <option value="errors">Warnings and errors</option>
                  <option value="all">Everything</option>
                  <option value="off">Off</option>
                </select>
              </label>
              <label>
                Multi-line start (pattern)
                <input
                  value={s.multilineStart ?? ""}
                  onChange={(e) =>
                    setSource(i, {
                      ...s,
                      multilineStart: e.target.value || undefined,
                    })
                  }
                />
              </label>
              <button
                type="button"
                onClick={() =>
                  setA({
                    ...a,
                    sources: (a.sources ?? []).filter((_, j) => j !== i),
                  })
                }
              >
                Remove Source
              </button>
            </div>
          ))}
          <button
            type="button"
            onClick={() =>
              setA({
                ...a,
                sources: [...(a.sources ?? []), { kind: "file", paths: [] }],
              })
            }
          >
            <Plus size={16} aria-hidden="true" /> Add a Source
          </button>
        </fieldset>
        <Field
          label="Allowed file paths"
          hint="The agent reads files only under these paths; one per line."
          keepHint
        >
          <textarea
            rows={3}
            value={(a.allowPaths ?? []).join("\n")}
            onChange={(e) =>
              setA({ ...a, allowPaths: splitList(e.target.value) })
            }
          />
        </Field>
        <ErrorBox error={error} />
        <LiveForm form={live} />
        <div className="button-row">
          <button type="submit" className="primary">
            Save
          </button>
          <button type="button" onClick={onClose}>
            Cancel
          </button>
        </div>
      </form>
    </Modal>
  );
}

function Endpoints() {
  const origin = location.origin;
  const prom = `remote_write:
  - url: ${origin}/ingest/v1/write
    authorization:
      type: Bearer
      credentials: <ingest token>`;
  const rows: [string, string][] = [
    ["OTLP metrics", `${origin}/otlp/v1/metrics`],
    ["OTLP logs", `${origin}/otlp/v1/logs`],
    ["OTLP traces", `${origin}/otlp/v1/traces`],
    ["Prometheus remote write", `${origin}/ingest/v1/write`],
    ["Prometheus text import", `${origin}/ingest/v1/import/prometheus`],
    ...(withAddons()
      ? ([["OTLP over gRPC (through the Alloy Gateway)", location.host]] as [
          string,
          string,
        ][])
      : []),
  ];
  return (
    <>
      <Note>
        Every sender authenticates with an ingest token (Tokens tab) as
        Authorization: Bearer wmi_ingest_…. Data is tagged with the token's
        Server and workspace.
      </Note>
      <div
        className="table-scroll"
        tabIndex={0}
        role="region"
        aria-label="Endpoints"
      >
        <table className="ox-table">
          <thead>
            <tr>
              <th scope="col">Signal</th>
              <th scope="col">Address (POST)</th>
              <th scope="col">
                <span className="sr-only">Copy</span>
              </th>
            </tr>
          </thead>
          <tbody>
            {rows.map(([k, v]) => (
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
      <OwnCollector />
      <Panel
        title="Prometheus remote_write"
        action={<CopyButton text={prom} label="Copy the configuration" />}
      >
        <pre className="ox-pre">{prom}</pre>
      </Panel>
    </>
  );
}

function Tokens({ environments }: { environments: Environment[] }) {
  const list = useLoad(() => api<Token[]>("/observe/ingest-tokens"), [], {
    keys: ["api:/observe/ingest-tokens"],
  });
  const [creating, setCreating] = useState(false);
  const [shown, setShown] = useState<string>("");
  const [error, setError] = useState("");
  const revoke = async (t: Token) => {
    const warning = t.managedBy
      ? " The Core add-on that uses it stops sending its own data until it is installed again."
      : "";
    if (
      !(await confirmAction({
        title: `Revoke Token “${t.name}”?`,
        body: `Senders using it are refused within seconds.${warning}`,
        confirmLabel: "Revoke Token",
        danger: true,
      }))
    )
      return;
    api(`/observe/ingest-tokens/${t.id}`, "DELETE")
      .then(() => list.reload())
      .catch((e) => setError(message(e)));
  };
  const envName = (id: string) =>
    environments.find((e) => e.id === id)?.name ?? (id ? id : "Instance level");
  return (
    <>
      <div className="button-row">
        <button
          type="button"
          className="primary"
          onClick={() => setCreating(true)}
        >
          <Plus size={16} aria-hidden="true" /> New Token
        </button>
      </div>
      <ErrorBox error={error || list.error} />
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
      {list.data && list.data.length === 0 && (
        <p className="muted">No ingest tokens yet.</p>
      )}
      {list.data && list.data.length > 0 && (
        <div
          className="table-scroll"
          tabIndex={0}
          role="region"
          aria-label="Ingest tokens"
        >
          <table className="ox-table">
            <thead>
              <tr>
                <th scope="col">Name</th>
                <th scope="col">Signals</th>
                <th scope="col">Server</th>
                <th scope="col">State</th>
                <th scope="col">Last Used</th>
                <th scope="col">
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {list.data.map((t) => {
                const expired =
                  t.expiresAt && new Date(t.expiresAt).getTime() < Date.now();
                return (
                  <tr key={t.id}>
                    <th scope="row">
                      {t.name}
                      <span className="ox-detail">
                        {t.prefix}… ·{" "}
                        {t.managedBy
                          ? `managed by ${currentEdition().product} for a Core add-on`
                          : `by ${t.createdBy}`}
                      </span>
                    </th>
                    <td>{t.signals.join(", ")}</td>
                    <td>{envName(t.environmentId)}</td>
                    <td>
                      {t.revokedAt ? (
                        <Status tone="neutral">Revoked</Status>
                      ) : expired ? (
                        <Status tone="warn">Expired</Status>
                      ) : (
                        <Status tone="good">Active</Status>
                      )}
                      {t.expiresAt && !t.revokedAt && (
                        <span className="ox-detail">
                          <Ago at={t.expiresAt} prefix="Expires " />
                        </span>
                      )}
                    </td>
                    <td>
                      {t.lastUsedAt ? <Ago at={t.lastUsedAt} /> : "Never"}
                    </td>
                    <td>
                      {!t.revokedAt && (
                        <button type="button" onClick={() => revoke(t)}>
                          Revoke
                        </button>
                      )}
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      )}
      {creating && (
        <TokenForm
          environments={environments}
          onClose={() => setCreating(false)}
          onCreated={(token) => {
            setCreating(false);
            setShown(token);
            void list.reload();
          }}
        />
      )}
    </>
  );
}

function TokenForm({
  environments,
  onClose,
  onCreated,
}: {
  environments: Environment[];
  onClose: () => void;
  onCreated: (t: string) => void;
}) {
  const [name, setName] = useState("");
  const [signals, setSignals] = useState<string[]>([
    "metrics",
    "logs",
    "traces",
  ]);
  const [environmentId, setEnv] = useState("");
  const [labels, setLabels] = useState<[string, string][]>([]);
  const [seriesLimit, setSeries] = useState(0);
  const [bytesPerSecond, setBytes] = useState(0);
  const [expiresInDays, setExpires] = useState(365);
  const [error, setError] = useState("");
  const save = () =>
    api<{ id: string; token: string }>("/observe/ingest-tokens", "POST", {
      name,
      signals,
      environmentId,
      workspaceId: "",
      fixedLabels: fromPairs(labels),
      seriesLimit,
      bytesPerSecond,
      expiresInDays,
    })
      .then((r) => onCreated(r.token))
      .catch((e) => setError(message(e)));
  return (
    <Modal title="New Ingest Token" onClose={onClose}>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          void save();
        }}
      >
        <Field label="Name">
          <input
            value={name}
            onChange={(e) => setName(e.target.value)}
            required
          />
        </Field>
        <fieldset className="ox-checks">
          <legend>Signals it may send</legend>
          {["metrics", "logs", "traces"].map((s) => (
            <label className="check" key={s}>
              <input
                type="checkbox"
                checked={signals.includes(s)}
                onChange={(e) =>
                  setSignals(
                    e.target.checked
                      ? [...signals, s]
                      : signals.filter((x) => x !== s),
                  )
                }
              />
              {s[0].toUpperCase() + s.slice(1)}
            </label>
          ))}
        </fieldset>
        <Field
          helpDoc="observe"
          label="Server"
          hint="Data is labelled with this Server, so only people who may read it see it."
        >
          <select
            value={environmentId}
            onChange={(e) => setEnv(e.target.value)}
          >
            <option value="">None (instance level, administrators)</option>
            {environments.map((e) => (
              <option key={e.id} value={e.id}>
                {e.name}
              </option>
            ))}
          </select>
        </Field>
        <Pairs label="Fixed labels" value={labels} onChange={setLabels} />
        <div className="ox-grid">
          <Field label="Series limit (0 for the default)">
            <input
              type="number"
              min={0}
              value={seriesLimit}
              onChange={(e) => setSeries(Number(e.target.value))}
            />
          </Field>
          <Field label="Bytes per second (0 for no limit)">
            <input
              type="number"
              min={0}
              value={bytesPerSecond}
              onChange={(e) => setBytes(Number(e.target.value))}
            />
          </Field>
          <Field label="Expires after (days)">
            <input
              type="number"
              min={1}
              max={3650}
              value={expiresInDays}
              onChange={(e) => setExpires(Number(e.target.value))}
            />
          </Field>
        </div>
        <HelpTip doc="observe" className="muted ox-small">
          Creating a token asks you to confirm your sign-in.
        </HelpTip>
        <ErrorBox error={error} />
        <div className="button-row">
          <button type="submit" className="primary" disabled={!signals.length}>
            Create the Token
          </button>
          <button type="button" onClick={onClose}>
            Cancel
          </button>
        </div>
      </form>
    </Modal>
  );
}

function IngestStats() {
  const s = useLoad(() => api<Stats>("/observe/ingest/stats"));
  // Counters move with every write, so they are read again on a timer.
  useEffect(() => {
    return poll(() => void s.reload(), 15_000);
    // s.reload is stable.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);
  const c = s.data?.counters ?? {};
  const n = (k: string) =>
    c[k] === undefined ? "Unknown" : c[k].toLocaleString();
  return (
    <>
      <ErrorBox error={s.error} />
      <div className="button-row">
        <button type="button" onClick={() => void s.reload()}>
          Refresh
        </button>
      </div>
      {s.data && (
        <>
          <MetricStrip
            label="Writes since start"
            items={[
              {
                label: "Samples Written",
                value: n("samplesWritten"),
                detail: `${n("samplesDropped")} dropped`,
              },
              {
                label: "Series Created",
                value: n("seriesCreated"),
                detail: `${n("seriesRefused")} refused by limits`,
              },
              { label: "Log Lines", value: n("linesWritten") },
              { label: "Spans", value: n("spansWritten") },
              {
                label: "Flush Errors",
                value: n("flushErrors"),
                detail:
                  c.lastFlushMs !== undefined
                    ? `last flush ${c.lastFlushMs} ms`
                    : undefined,
              },
              { label: "Live Tails", value: n("liveTails") },
            ]}
          />
          {(c.flushErrors ?? 0) > 0 && (
            <Status tone="warn">
              Some writes failed to flush; see Service logs.
            </Status>
          )}
          <div
            className="table-scroll"
            tabIndex={0}
            role="region"
            aria-label="Series by source"
          >
            <table className="ox-table">
              <caption className="ox-caption">Active series by source</caption>
              <thead>
                <tr>
                  <th scope="col">Source</th>
                  <th scope="col" className="num">
                    Series
                  </th>
                </tr>
              </thead>
              <tbody>
                {(s.data.bySource ?? []).map((b) => (
                  <tr key={b.source}>
                    <th scope="row">{b.source || "Unlabelled"}</th>
                    <td className="num">{b.series.toLocaleString()}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          {Object.keys(s.data.pushes ?? {}).length > 0 && (
            <div
              className="table-scroll"
              tabIndex={0}
              role="region"
              aria-label="Pushes by protocol"
            >
              <table className="ox-table">
                <caption className="ox-caption">
                  Pushes by protocol since Core started
                </caption>
                <thead>
                  <tr>
                    <th scope="col">Protocol</th>
                    <th scope="col" className="num">
                      Requests
                    </th>
                    <th scope="col" className="num">
                      Accepted
                    </th>
                    <th scope="col" className="num">
                      Rejected
                    </th>
                    <th scope="col" className="num">
                      Dropped
                    </th>
                  </tr>
                </thead>
                <tbody>
                  {Object.entries(s.data.pushes ?? {}).map(([p, v]) => (
                    <tr key={p}>
                      <th scope="row">
                        {p === "automation" ? "Automation" : protocolLabel(p)}
                      </th>
                      <td className="num">{v.requests.toLocaleString()}</td>
                      <td className="num">{v.accepted.toLocaleString()}</td>
                      <td className="num">{v.rejected.toLocaleString()}</td>
                      <td className="num">{v.dropped.toLocaleString()}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </>
      )}
    </>
  );
}
