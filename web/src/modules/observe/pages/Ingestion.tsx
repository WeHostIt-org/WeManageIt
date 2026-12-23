import { LoadingPlaceholder } from "../../../components/Skeleton";
// Ingestion (#observe/ingestion, administrators): what agents collect,
// the OpenTelemetry and remote-write endpoints with ready-made
// configuration, ingest tokens, scrape jobs and their targets, Profile
// Targets and the profile pipeline's status, and the write counters.
import { useEffect, useState } from "react";
import { Plus } from "lucide-react";
import { api, message, type Environment, type User } from "../../../lib/api";
import { useLive } from "../../../lib/live";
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
  kind: "journald" | "file" | "containers";
  units?: string[];
  paths?: string[];
  labels?: string[];
  mode?: string;
  multilineStart?: string;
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

// IntervalHint says what an interval means: the default it falls back to,
// and the samples per second it writes for the series it collects.
function IntervalHint({
  seconds,
  effective,
  series,
}: {
  seconds: number;
  effective?: number;
  series?: number;
}) {
  const every = seconds > 0 ? seconds : (effective ?? 15);
  return (
    <span className="help-text">
      {seconds > 0 ? "" : `0 uses the default (every ${every} s). `}
      {series
        ? `About ${Math.round(series / every).toLocaleString()} samples per second for ${series.toLocaleString()} series.`
        : "Shorter intervals give fresher data and write more samples."}
    </span>
  );
}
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
type ScrapeJob = {
  id: string;
  name: string;
  scraper: "core" | "agent";
  agentServer: string;
  targets: string[] | null;
  discovery: { containers: boolean; httpSd: string };
  // 0 uses the instance's default collection interval.
  intervalSeconds: number;
  effectiveIntervalSeconds?: number;
  activeSeries?: number;
  timeoutSeconds: number;
  metricsPath: string;
  scheme: string;
  honorLabels: boolean;
  relabel: unknown[] | null;
  metricRelabel: unknown[] | null;
  auth: Record<string, boolean> | null;
  basicUser: string;
  allowPrivate: boolean;
  sampleLimit: number;
  environmentId: string;
  enabled: boolean;
  lastScrape: string | null;
  lastError: string;
  targetsUp: number;
  targetsDown: number;
  version: number;
};
type Target = {
  target: string;
  up: boolean;
  error: string;
  samples: number;
  durationSeconds: number;
  at: string;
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
          { id: "scrape", label: "Scrape Jobs" },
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
        {tab === "scrape" && <ScrapeJobs environments={environments} />}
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
                  Metrics every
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
                    {(a.sources ?? []).map((s) => s.kind).join(", ") ||
                      "Containers and journald"}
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
                  <option value="containers">Containers</option>
                  <option value="journald">journald</option>
                  <option value="file">Files</option>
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
                <th scope="col">Last used</th>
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

function ScrapeJobs({ environments }: { environments: Environment[] }) {
  const list = useLoad(() => api<ScrapeJob[]>("/observe/scrape-jobs"), [], {
    keys: ["api:/observe/scrape-jobs"],
  });
  const [editing, setEditing] = useState<ScrapeJob | "new" | null>(null);
  const [targets, setTargets] = useState<{
    job: ScrapeJob;
    list: Target[] | null;
    error: string;
  } | null>(null);
  const [error, setError] = useState("");
  const showTargets = (job: ScrapeJob, quiet = false) => {
    if (!quiet) setTargets({ job, list: null, error: "" });
    return api<Target[]>(`/observe/scrape-jobs/${job.id}/targets`)
      .then((l) =>
        setTargets((t) =>
          t && t.job.id === job.id ? { job, list: l, error: "" } : t,
        ),
      )
      .catch((e) =>
        setTargets((t) =>
          t && t.job.id === job.id
            ? { job, list: t.list ?? [], error: message(e) }
            : t,
        ),
      );
  };
  // Each scrape that changes a target's health publishes the job.
  useLive(
    targets ? [`api:/observe/scrape-jobs/${targets.job.id}`] : [],
    () => targets && showTargets(targets.job, true),
  );
  return (
    <>
      <div className="button-row">
        <button
          type="button"
          className="primary"
          onClick={() => setEditing("new")}
        >
          <Plus size={16} aria-hidden="true" /> New Scrape Job
        </button>
      </div>
      <ErrorBox error={error || list.error} />
      {list.data && list.data.length === 0 && (
        <p className="muted">
          No scrape jobs.{" "}
          <HelpTip as="span" doc="observe">
            A job reads Prometheus /metrics endpoints on a schedule, from{" "}
            {currentEdition().product} or an agent.
          </HelpTip>
        </p>
      )}
      {list.data && list.data.length > 0 && (
        <div
          className="table-scroll"
          tabIndex={0}
          role="region"
          aria-label="Scrape jobs"
        >
          <table className="ox-table">
            <thead>
              <tr>
                <th scope="col">Job</th>
                <th scope="col">Scraped by</th>
                <th scope="col">Targets</th>
                <th scope="col">Last scrape</th>
                <th scope="col">
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {list.data.map((j) => (
                <tr key={j.id}>
                  <th scope="row">
                    {j.name}
                    <span className="ox-detail">
                      every {j.effectiveIntervalSeconds ?? j.intervalSeconds} s
                      {!j.intervalSeconds ? " (default)" : ""} · {j.scheme}://…
                      {j.metricsPath}
                    </span>
                  </th>
                  <td>
                    {j.scraper === "agent"
                      ? `The agent on ${environments.find((e) => e.id === j.agentServer)?.name ?? j.agentServer}`
                      : currentEdition().product}
                  </td>
                  <td>
                    {!j.enabled ? (
                      <Status tone="neutral">Disabled</Status>
                    ) : j.targetsDown ? (
                      <Status tone="bad">
                        {j.targetsDown} down, {j.targetsUp} up
                      </Status>
                    ) : (
                      <Status tone={j.targetsUp ? "good" : "unknown"}>
                        {j.targetsUp ? `${j.targetsUp} up` : "Not scraped yet"}
                      </Status>
                    )}
                  </td>
                  <td>
                    {j.lastScrape ? <Ago at={j.lastScrape} /> : "Never"}
                    {j.lastError && (
                      <span className="ox-detail">{j.lastError}</span>
                    )}
                  </td>
                  <td>
                    <div className="button-row">
                      <button type="button" onClick={() => showTargets(j)}>
                        Targets
                      </button>
                      <button type="button" onClick={() => setEditing(j)}>
                        Edit
                      </button>
                      <button
                        type="button"
                        onClick={async () => {
                          if (
                            await confirmAction({
                              title: `Delete Scrape Job “${j.name}”?`,
                              confirmLabel: "Delete Scrape Job",
                              danger: true,
                            })
                          )
                            api(`/observe/scrape-jobs/${j.id}`, "DELETE")
                              .then(() => list.reload())
                              .catch((e) => setError(message(e)));
                        }}
                      >
                        Delete
                      </button>
                    </div>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {targets && (
        <Modal
          title={`Targets of ${targets.job.name}`}
          onClose={() => setTargets(null)}
          wide
        >
          <ErrorBox error={targets.error} />
          {!targets.list && <LoadingPlaceholder label="Reading targets…" />}
          {targets.list && (
            <div
              className="table-scroll"
              tabIndex={0}
              role="region"
              aria-label="Targets"
            >
              <table className="ox-table">
                <thead>
                  <tr>
                    <th scope="col">Target</th>
                    <th scope="col">State</th>
                    <th scope="col" className="num">
                      Samples
                    </th>
                    <th scope="col" className="num">
                      Duration
                    </th>
                    <th scope="col">Scraped</th>
                  </tr>
                </thead>
                <tbody>
                  {targets.list.map((t) => (
                    <tr key={t.target}>
                      <th scope="row">{t.target}</th>
                      <td>
                        <Status tone={t.up ? "good" : "bad"}>
                          {t.up ? "Up" : "Down"}
                        </Status>
                        {t.error && (
                          <span className="ox-detail">{t.error}</span>
                        )}
                      </td>
                      <td className="num">{t.samples}</td>
                      <td className="num">
                        {(t.durationSeconds * 1000).toFixed(0)} ms
                      </td>
                      <td>
                        <Ago at={t.at} />
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </Modal>
      )}
      {editing && (
        <ScrapeForm
          job={editing === "new" ? null : editing}
          latest={
            editing === "new"
              ? null
              : list.data?.find((x) => x.id === editing.id)
          }
          environments={environments}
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

function ScrapeForm({
  job,
  latest,
  environments,
  onClose,
  onSaved,
}: {
  job: ScrapeJob | null;
  latest: ScrapeJob | null | undefined;
  environments: Environment[];
  onClose: () => void;
  onSaved: () => void;
}) {
  const [j, setJ] = useState<Partial<ScrapeJob>>(
    job ?? {
      name: "",
      scraper: "core",
      agentServer: "",
      targets: [],
      discovery: { containers: false, httpSd: "" },
      intervalSeconds: 0,
      timeoutSeconds: 10,
      metricsPath: "/metrics",
      scheme: "http",
      honorLabels: false,
      relabel: [],
      metricRelabel: [],
      basicUser: "",
      allowPrivate: false,
      sampleLimit: 0,
      environmentId: "",
      enabled: true,
    },
  );
  const [password, setPassword] = useState<string | undefined>(undefined);
  const [bearer, setBearer] = useState<string | undefined>(undefined);
  const [relabel, setRelabel] = useState(
    JSON.stringify(j.relabel ?? [], null, 2),
  );
  const [error, setError] = useState("");
  const live = useLiveForm(latest, {
    values: { j, relabel, password, bearer },
    init: (x: ScrapeJob) => ({
      j: x as Partial<ScrapeJob>,
      relabel: JSON.stringify(x.relabel ?? [], null, 2),
      password: undefined as string | undefined,
      bearer: undefined as string | undefined,
    }),
    apply: (v) => {
      setJ(v.j);
      setRelabel(v.relabel);
      setPassword(v.password);
      setBearer(v.bearer);
    },
    version: (x) => x.version,
  });
  const save = () => {
    let rl: unknown[] = [];
    try {
      rl = JSON.parse(relabel || "[]");
    } catch {
      setError("Relabel rules are not valid JSON.");
      return;
    }
    const body = {
      ...j,
      relabel: rl,
      basicPassword: password ?? "",
      bearerToken: bearer ?? "",
    };
    (job
      ? api(`/observe/scrape-jobs/${job.id}`, "PUT", body)
      : api("/observe/scrape-jobs", "POST", body)
    )
      .then(onSaved)
      .catch((e) => setError(message(e)));
  };
  return (
    <Modal
      title={job ? `Edit ${job.name}` : "New Scrape Job"}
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
          <Field label="Name">
            <input
              value={j.name ?? ""}
              onChange={(e) => setJ({ ...j, name: e.target.value })}
              required
            />
          </Field>
          <Field label="Scraped by">
            <select
              value={j.scraper}
              onChange={(e) =>
                setJ({ ...j, scraper: e.target.value as "core" | "agent" })
              }
            >
              <option value="core">{currentEdition().product}</option>
              <option value="agent">An agent</option>
            </select>
          </Field>
          {j.scraper === "agent" && (
            <Field label="Agent">
              <select
                value={j.agentServer}
                onChange={(e) => setJ({ ...j, agentServer: e.target.value })}
                required
              >
                <option value="">Choose a Server</option>
                {environments.map((e) => (
                  <option key={e.id} value={e.id}>
                    {e.name}
                  </option>
                ))}
              </select>
            </Field>
          )}
          <Field label="Label data with Server">
            <select
              value={j.environmentId}
              onChange={(e) => setJ({ ...j, environmentId: e.target.value })}
            >
              <option value="">None (instance level)</option>
              {environments.map((e) => (
                <option key={e.id} value={e.id}>
                  {e.name}
                </option>
              ))}
            </select>
          </Field>
          <Field label="Scheme">
            <select
              value={j.scheme}
              onChange={(e) => setJ({ ...j, scheme: e.target.value })}
            >
              <option value="http">http</option>
              <option value="https">https</option>
            </select>
          </Field>
          <Field label="Metrics path">
            <input
              value={j.metricsPath ?? ""}
              onChange={(e) => setJ({ ...j, metricsPath: e.target.value })}
            />
          </Field>
          <Field label="Interval (Seconds)">
            <input
              type="number"
              min={0}
              max={3600}
              value={j.intervalSeconds}
              aria-describedby="scrape-interval-hint"
              onChange={(e) =>
                setJ({ ...j, intervalSeconds: Number(e.target.value) })
              }
            />
            <span id="scrape-interval-hint">
              <IntervalHint
                seconds={j.intervalSeconds ?? 0}
                effective={job?.effectiveIntervalSeconds}
                series={job?.activeSeries}
              />
            </span>
          </Field>
          <Field label="Timeout (seconds)">
            <input
              type="number"
              min={1}
              value={j.timeoutSeconds}
              onChange={(e) =>
                setJ({ ...j, timeoutSeconds: Number(e.target.value) })
              }
            />
          </Field>
          <Field label="Sample limit (0 for none)">
            <input
              type="number"
              min={0}
              value={j.sampleLimit}
              onChange={(e) =>
                setJ({ ...j, sampleLimit: Number(e.target.value) })
              }
            />
          </Field>
        </div>
        <Field label="Targets (host:port, one per line)">
          <textarea
            rows={4}
            value={(j.targets ?? []).join("\n")}
            onChange={(e) => setJ({ ...j, targets: splitList(e.target.value) })}
          />
        </Field>
        <fieldset className="ox-checks">
          <legend>Discovery</legend>
          {/* A Server's containers only where the edition runs them. */}
          {(serves(currentEdition(), "containers") ||
            !!j.discovery?.containers) && (
            <label className="check">
              <input
                type="checkbox"
                checked={!!j.discovery?.containers}
                onChange={(e) =>
                  setJ({
                    ...j,
                    discovery: {
                      httpSd: j.discovery?.httpSd ?? "",
                      containers: e.target.checked,
                    },
                  })
                }
              />
              Containers labelled prometheus.io/scrape=true on{" "}
              {j.scraper === "agent"
                ? "the agent's Server"
                : "the Server the data is labelled with"}
            </label>
          )}
          <Field label="HTTP service discovery address">
            <input
              type="url"
              value={j.discovery?.httpSd ?? ""}
              onChange={(e) =>
                setJ({
                  ...j,
                  discovery: {
                    containers: !!j.discovery?.containers,
                    httpSd: e.target.value,
                  },
                })
              }
            />
          </Field>
        </fieldset>
        <div className="ox-grid">
          <Field label="Basic auth user">
            <input
              value={j.basicUser ?? ""}
              onChange={(e) => setJ({ ...j, basicUser: e.target.value })}
            />
          </Field>
          <Field
            label={
              j.auth?.basicPassword && password === undefined
                ? "Basic auth password: stored"
                : "Basic auth password"
            }
          >
            <input
              type="password"
              autoComplete="new-password"
              placeholder={j.auth?.basicPassword ? "Leave empty to keep" : ""}
              value={password ?? ""}
              onChange={(e) => setPassword(e.target.value)}
            />
          </Field>
          <Field
            label={
              j.auth?.bearerToken && bearer === undefined
                ? "Bearer token: stored"
                : "Bearer token"
            }
          >
            <input
              type="password"
              autoComplete="new-password"
              placeholder={j.auth?.bearerToken ? "Leave empty to keep" : ""}
              value={bearer ?? ""}
              onChange={(e) => setBearer(e.target.value)}
            />
          </Field>
        </div>
        {(j.auth?.basicPassword || j.auth?.bearerToken) && (
          <div className="button-row">
            {j.auth?.basicPassword && (
              <button type="button" onClick={() => setPassword("-")}>
                Remove the Stored Password
              </button>
            )}
            {j.auth?.bearerToken && (
              <button type="button" onClick={() => setBearer("-")}>
                Remove the Stored Token
              </button>
            )}
          </div>
        )}
        <label className="check">
          <input
            type="checkbox"
            checked={!!j.honorLabels}
            onChange={(e) => setJ({ ...j, honorLabels: e.target.checked })}
          />
          Honor labels from the target
        </label>
        <label className="check">
          <input
            type="checkbox"
            checked={!!j.allowPrivate}
            onChange={(e) => setJ({ ...j, allowPrivate: e.target.checked })}
          />
          Allow private network addresses (needed for targets on your own
          network when {currentEdition().product} scrapes)
        </label>
        <label className="check">
          <input
            type="checkbox"
            checked={!!j.enabled}
            onChange={(e) => setJ({ ...j, enabled: e.target.checked })}
          />
          Enabled
        </label>
        <Field label="Relabel rules (Prometheus relabel_configs as JSON)">
          <textarea
            rows={4}
            className="ox-mono"
            value={relabel}
            onChange={(e) => setRelabel(e.target.value)}
          />
        </Field>
        <ErrorBox error={error} />
        <LiveForm form={live} />
        <div className="button-row">
          <button type="submit" className="primary">
            {job ? "Save" : "Create the Job"}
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
                label: "Samples written",
                value: n("samplesWritten"),
                detail: `${n("samplesDropped")} dropped`,
              },
              {
                label: "Series created",
                value: n("seriesCreated"),
                detail: `${n("seriesRefused")} refused by limits`,
              },
              { label: "Log lines", value: n("linesWritten") },
              { label: "Spans", value: n("spansWritten") },
              {
                label: "Flush errors",
                value: n("flushErrors"),
                detail:
                  c.lastFlushMs !== undefined
                    ? `last flush ${c.lastFlushMs} ms`
                    : undefined,
              },
              { label: "Live tails", value: n("liveTails") },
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
