// Databases: PostgreSQL and Valkey (or Redis) servers, live. Core's own,
// those found in managed servers' containers, and those added by address.
// Read-only: nothing here changes a database (docs/DATABASES.md).
import { useEffect, useState, type FormEvent } from "react";
import { Pause, Pencil, Play, Plus, Settings2, Trash2 } from "lucide-react";
import { api, message } from "../../lib/api";
import {
  Empty,
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
  TableWrap,
} from "../../components/ui";
import { confirmAction } from "../../components/ConfirmDialog";
import {
  Ago,
  Facts,
  MetricStrip,
  Panel,
  ResourceHeader,
  Status,
  Tabs,
  bytes,
  type Metric,
} from "../../components/workspace";
import CopyRow from "./CopyRow";
import { ConnectionPanels } from "./Connection";
import { DatabaseHistory } from "./History";
import {
  PostgresActivity,
  PostgresOverview,
  PostgresStatements,
} from "./PostgresLive";
import {
  ValkeyClients,
  ValkeyCommands,
  ValkeyOverview,
  ValkeySlowLog,
} from "./ValkeyLive";
import {
  address,
  alertRuleList,
  connectionUse,
  count,
  engineLabel,
  filterDatabases,
  formError,
  freshness,
  hostOf,
  lastGood,
  liveIntervals,
  memoryUse,
  noFilter,
  percent,
  rate,
  readInstance,
  readLiveOpen,
  readSample,
  remember,
  databaseHash,
  routeFromHash,
  statusText,
  uptime,
  type AlertRules,
  type Engine,
  type Freshness,
  type Instance,
  type LiveOpen,
  type Sample,
  type Settings,
} from "./model";
import { serves, useEdition } from "../../lib/edition";
import { UsedBy } from "../inventory/UsedBy";
import { OpenView } from "../../lib/pagewidth";
import SetupChecklist, {
  NothingFound,
  NotSetUp,
} from "../../components/SetupChecklist";
import { databaseSteps, pageLink } from "../../lib/setupsteps";

import "./databases-filter.css";
import { SettingScope } from "../../components/SettingsSection";

type Server = { id: string; name: string; endpoint: string; kind?: string };

// The tabs that list what runs on a database now, statement by statement.
const liveTabs = ["activity", "statements", "commands", "clients", "slowlog"];

export default function Databases({ admin }: { admin: boolean }) {
  const [items, setItems] = useState<Instance[] | null>(null),
    [error, setError] = useState(""),
    // A link such as #Databases?db=<id>&tab=activity opens a database.
    [selected, setSelected_] = useState(() => routeFromHash().db),
    [editing, setEditing] = useState<Instance | null | undefined>(undefined),
    [settingsOpen, setSettingsOpen] = useState(false),
    [filter, setFilter] = useState(noFilter),
    // How many Servers were searched, read only while none was found.
    [searched, setSearched] = useState<number | null>(null);
  const none = admin && !error && items?.length === 0;
  useEffect(() => {
    if (!none) return;
    api<Server[]>("/environments")
      .then((e) => setSearched(e.filter((x) => x.kind !== "kubernetes").length))
      .catch(() => undefined);
  }, [none]);
  async function load() {
    try {
      setItems((await api<Instance[]>("/databases")).map(readInstance));
      setError("");
    } catch (e) {
      // People who are not administrators and hold no permission on a
      // database get a refusal: they simply have none to see.
      if (admin) setError(message(e));
      setItems([]);
    }
  }
  useEffect(() => {
    void load();
    const on = () => setSelected_(routeFromHash().db);
    window.addEventListener("hashchange", on);
    window.addEventListener("popstate", on);
    return () => {
      window.removeEventListener("hashchange", on);
      window.removeEventListener("popstate", on);
    };
  }, []);
  const setSelected = (id: string) => {
    const hash = databaseHash(id);
    if (location.hash !== hash) history.pushState(null, "", hash);
    setSelected_(id);
  };
  const current = items?.find((i) => i.id === selected);
  const shown = filterDatabases(items ?? [], filter);
  const form =
    editing !== undefined ? (
      <LoginForm
        instance={editing}
        onClose={() => setEditing(undefined)}
        onSaved={(id) => {
          setEditing(undefined);
          if (id) setSelected(id);
          void load();
        }}
      />
    ) : null;
  if (current)
    return (
      <>
        <InstancePage
          instance={current}
          admin={admin}
          onBack={() => setSelected("")}
          onEdit={() => setEditing(current)}
          onRemoved={() => {
            setSelected("");
            void load();
          }}
        />
        {form}
      </>
    );
  return (
    <>
      <SectionTitle
        helpDoc="databases"
        eyebrow="INFRASTRUCTURE"
        title="Databases"
        description="PostgreSQL and Valkey servers, sampled live while you watch and in the background otherwise. Nothing here changes a database."
        action={
          admin ? (
            <div className="toolbar">
              <button type="button" onClick={() => setSettingsOpen(true)}>
                <Settings2 size={16} aria-hidden="true" />
                Settings
              </button>
              <button
                type="button"
                className="primary"
                onClick={() => setEditing(null)}
              >
                <Plus size={17} aria-hidden="true" />
                Add Database
              </button>
            </div>
          ) : undefined
        }
      />
      <ErrorBox error={error} />
      {none && searched === 0 && (
        <NotSetUp
          title="No Databases Yet"
          steps={[
            {
              id: "environment",
              label: "Connect a Docker Environment",
              state: "missing",
              detail: "Databases in its containers appear here on their own.",
              go: pageLink("Environments"),
            },
            {
              id: "address",
              label: "Add a Database by Address",
              state: "missing",
              optional: true,
              detail: "For one that runs anywhere else.",
              go: () => setEditing(null),
            },
          ]}
        >
          Databases come from your Servers&rsquo; containers, or are added by
          address.
        </NotSetUp>
      )}
      {none && searched !== null && searched > 0 && (
        <NothingFound
          title="No Databases Found"
          go={() => setEditing(null)}
          goLabel="Add a Database by Address"
        >
          WeManageIt looked at the containers of {searched} connected
          environment{searched === 1 ? "" : "s"} and found no PostgreSQL or
          Valkey.
        </NothingFound>
      )}
      {!admin && items?.length === 0 && (
        <Empty title="No Databases Yet">
          No databases are shared with you. Ask an administrator for access.
        </Empty>
      )}
      {items && items.length > 0 && (
        <DatabaseFilters
          items={items}
          shown={shown.length}
          filter={filter}
          onChange={setFilter}
        />
      )}
      {items && items.length > 0 && shown.length === 0 && (
        <p className="panel-note">No database matches these filters.</p>
      )}
      {shown.length > 0 && (
        <TableWrap label="Databases">
          <table>
            <thead>
              <tr>
                <th scope="col">Name</th>
                <th scope="col">Engine</th>
                <th scope="col">Where</th>
                <th scope="col">Status</th>
                <th scope="col">Version</th>
                <th scope="col">Last Sample</th>
              </tr>
            </thead>
            <tbody>
              {shown.map((i) => {
                const [text, tone] = statusText(i);
                return (
                  <tr key={i.id}>
                    <td>
                      <button
                        type="button"
                        className="link-button"
                        onClick={() => setSelected(i.id)}
                      >
                        {i.name}
                      </button>
                    </td>
                    <td>{engineLabel(i.engine)}</td>
                    <td>
                      {i.source === "core"
                        ? "Core"
                        : i.container
                          ? `${i.container} on ${i.environmentName || "a server"}`
                          : address(i)}
                    </td>
                    <td>
                      <Status tone={tone}>{text}</Status>
                      {i.lastError &&
                        (i.status === "monitored" || i.status === "core") && (
                          <small className="muted"> Last sample failed</small>
                        )}
                    </td>
                    <td>{i.version || "—"}</td>
                    <td>
                      {i.lastSampleAt ? <Ago at={i.lastSampleAt} /> : "Never"}
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </TableWrap>
      )}
      {form}
      {settingsOpen && <SettingsForm onClose={() => setSettingsOpen(false)} />}
    </>
  );
}

// DatabaseFilters is the search and the choices the list offers: only the
// hosts, engines and states that are in it.
function DatabaseFilters({
  items,
  shown,
  filter,
  onChange,
}: {
  items: Instance[];
  shown: number;
  filter: typeof noFilter;
  onChange: (f: typeof noFilter) => void;
}) {
  const choice = (
    label: string,
    key: "host" | "engine" | "status",
    every: string,
    options: [string, string][],
  ) => (
    <Field label={label}>
      <select
        value={filter[key]}
        onChange={(e) => onChange({ ...filter, [key]: e.target.value })}
      >
        <option value="">{every}</option>
        {options.map(([value, text]) => (
          <option key={value} value={value}>
            {text}
          </option>
        ))}
      </select>
    </Field>
  );
  const distinct = (pairs: [string, string][]) =>
    [...new Map(pairs)].sort((a, b) => a[1].localeCompare(b[1]));
  const filtered = Object.values(filter).some((v) => v.trim());
  return (
    <div className="database-filters" role="search">
      <Field label="Search">
        <input
          type="search"
          value={filter.query}
          placeholder="Name, container or image"
          onChange={(e) => onChange({ ...filter, query: e.target.value })}
        />
      </Field>
      {choice(
        "Host",
        "host",
        "Every Host",
        distinct(items.map((i) => [hostOf(i), hostOf(i)])),
      )}
      {choice(
        "Engine",
        "engine",
        "Every Engine",
        distinct(items.map((i) => [i.engine, engineLabel(i.engine)])),
      )}
      {choice(
        "Monitoring",
        "status",
        "Every State",
        distinct(items.map((i) => [i.status, statusText(i)[0]])),
      )}
      <span role="status" className="muted">
        {filtered && `${shown} of ${items.length}`}
      </span>
      {filtered && (
        <button type="button" onClick={() => onChange(noFilter)}>
          Clear Filters
        </button>
      )}
    </div>
  );
}

// useLive follows an instance's samples at the chosen interval; mask asks
// for query text and client addresses masked.
function useLiveSamples(
  id: string,
  interval: number,
  enabled: boolean,
  mask: boolean,
) {
  const [samples, setSamples] = useState<Sample[]>([]),
    [open, setOpen] = useState<Omit<LiveOpen, "history"> | null>(null),
    [connection, setConnection] = useState<"open" | "connecting">("connecting");
  useEffect(() => {
    if (!enabled) return;
    setConnection("connecting");
    const es = new EventSource(
      `/api/databases/${encodeURIComponent(id)}/live?interval=${interval}${mask ? "&mask=1" : ""}`,
      { withCredentials: true },
    );
    es.addEventListener("open", (e) => {
      // EventSource's own open event (the connection) shares the name of
      // Core's first event and carries no data.
      const data = (e as MessageEvent).data;
      if (typeof data !== "string") return;
      const { history, ...rest } = readLiveOpen(JSON.parse(data) as LiveOpen);
      setSamples(history);
      setOpen(rest);
      setConnection("open");
    });
    es.addEventListener("sample", (e) => {
      const s = readSample(JSON.parse((e as MessageEvent).data) as Sample);
      setSamples((list) => remember(list, s));
    });
    es.onerror = () => setConnection("connecting");
    return () => es.close();
  }, [id, interval, enabled, mask]);
  return { samples, open, connection };
}

function InstancePage({
  instance: i,
  admin,
  onBack,
  onEdit,
  onRemoved,
}: {
  instance: Instance;
  admin: boolean;
  onBack: () => void;
  onEdit: () => void;
  onRemoved: () => void;
}) {
  const [interval, setInterval_] = useState(5),
    [detail, setDetail] = useState<Instance | null>(null),
    [error, setError] = useState(""),
    [mask, setMask] = useState(false),
    [tab, setTab] = useState(() => routeFromHash().tab || "overview"),
    // Paused keeps what was on screen when Pause was pressed; samples
    // keep arriving underneath.
    [paused, setPaused] = useState<Sample[] | null>(null),
    [, tick] = useState(0);
  const monitored = i.status === "core" || i.status === "monitored";
  const live = useLiveSamples(i.id, interval, monitored, mask);
  const { open, connection } = live;
  const samples = paused ?? live.samples;
  useEffect(() => {
    void api<Instance>(`/databases/${i.id}`)
      .then((d) => setDetail(readInstance(d)))
      .catch((e) => setError(message(e)));
  }, [i.id, i.revision]);
  // Freshness is judged against the clock, so it is re-read every second.
  useEffect(() => {
    const t = window.setInterval(() => tick((n) => n + 1), 1000);
    return () => window.clearInterval(t);
  }, []);
  const last = samples[samples.length - 1];
  const good = lastGood(samples);
  const fresh: Freshness = paused
    ? { tone: "neutral", label: "Paused" }
    : freshness(last, interval);
  const missing = (last ?? good)?.missing ?? [];
  const postgres = i.engine === "postgres";
  const removable =
    admin &&
    (i.source === "manual" ||
      (i.source === "discovered" && i.status === "gone"));
  const [statusWords, statusTone] = statusText(i);
  async function remove() {
    if (
      !(await confirmAction({
        title: `Remove “${i.name}” From WeManageIt?`,
        body: "Its saved login goes too. Nothing changes on the database itself.",
        confirmLabel: "Remove Database",
        danger: true,
      }))
    )
      return;
    try {
      await api(`/databases/${i.id}`, "DELETE");
      onRemoved();
    } catch (e) {
      setError(message(e));
    }
  }
  const edition = useEdition();
  const connectionPanels = (
    <>
      <ConnectionPanels instance={i} detail={detail} admin={admin} />
      {serves(edition, "inventory") && <UsedBy database={i.id} />}
    </>
  );
  return (
    <div className="workspace-page db-page">
      <ResourceHeader
        crumbs={[
          { label: "Infrastructure" },
          { label: "Databases", onClick: onBack },
          { label: i.name },
        ]}
        title={i.name}
        kind={engineLabel(i.engine)}
        meta={<Status tone={statusTone}>{statusWords}</Status>}
        actions={
          admin ? (
            <>
              <button type="button" onClick={onEdit}>
                <Pencil size={16} aria-hidden="true" />
                {i.hasLogin || i.source === "core" ? "Edit" : "Add Login"}
              </button>
              {removable && (
                <button
                  type="button"
                  className="icon-button"
                  aria-label={"Remove " + i.name}
                  onClick={() => void remove()}
                >
                  <Trash2 size={16} aria-hidden="true" />
                </button>
              )}
            </>
          ) : undefined
        }
      />
      <ErrorBox error={error} />
      {admin && (
        <SetupChecklist
          id={"database." + i.id}
          steps={databaseSteps(
            i,
            {
              sampled: monitored ? !!good || !!i.lastSampleAt : false,
              missing: good ? missing.length : null,
            },
            {
              login: onEdit,
              grants: () =>
                document
                  .getElementById("db-grants")
                  ?.scrollIntoView({ block: "start" }),
            },
          )}
        />
      )}
      {monitored ? (
        <Panel
          title="Live"
          meta={
            <span className="db-freshness">
              {/* Only the state is announced, when it changes; the age
                  below it ticks quietly. */}
              <span role="status" aria-live="polite">
                <Status tone={fresh.tone}>{fresh.label}</Status>
              </span>
              {good && (
                <span className="muted">
                  {fresh.label === "Live"
                    ? "Updated "
                    : paused
                      ? "Showing the sample from "
                      : "Last good sample "}
                  <Ago at={good.at} />
                </span>
              )}
              {connection === "connecting" && !paused && (
                <span className="muted">Reconnecting</span>
              )}
            </span>
          }
          action={
            <div className="db-live-actions">
              <label className="db-interval">
                <span>Refresh Every</span>
                <select
                  value={interval}
                  onChange={(e) => setInterval_(Number(e.target.value))}
                >
                  {liveIntervals.map((n) => (
                    <option key={n} value={n}>
                      {n} s
                    </option>
                  ))}
                </select>
              </label>
              <button
                type="button"
                aria-pressed={paused !== null}
                onClick={() => setPaused(paused ? null : live.samples)}
              >
                {paused ? (
                  <Play size={16} aria-hidden="true" />
                ) : (
                  <Pause size={16} aria-hidden="true" />
                )}
                {paused ? "Resume" : "Pause"}
              </button>
            </div>
          }
        >
          {fresh.tone === "bad" && (
            <p className="notice" role="alert">
              The last sample failed: {fresh.detail?.replace(/\.$/, "")}.
              {good ? " The values below are from the last good sample." : ""}
            </p>
          )}
          {good ? (
            <div
              className={
                fresh.label === "Live" || paused
                  ? "db-live"
                  : "db-live db-stale"
              }
            >
              <MetricStrip
                label={`${i.name} live summary`}
                items={postgres ? postgresMetrics(good) : valkeyMetrics(good)}
              />
            </div>
          ) : (
            fresh.tone !== "bad" && (
              <p className="muted">Waiting for the first sample.</p>
            )
          )}
        </Panel>
      ) : (
        <p className="notice" role="note">
          {i.status === "gone"
            ? "Its container is no longer on the server."
            : "Not monitored: add a monitoring login to start sampling."}
        </p>
      )}
      <span id="db-grants" />
      {missing.length > 0 && (
        <Panel title="Missing Permissions">
          {missing.map((m) => (
            <div key={m.what}>
              <p className="notice" role="note">
                The login cannot read: {m.what}. Run this on the database:
              </p>
              <CopyRow label="Grant" text={m.grant} />
            </div>
          ))}
        </Panel>
      )}
      {postgres && monitored ? (
        <Tabs
          label={`${i.name} views`}
          active={tab}
          onChange={setTab}
          tabs={[
            { id: "overview", label: "Overview" },
            {
              id: "activity",
              label: "Activity",
              badge: good?.postgres
                ? String(good.postgres.sessionsTotal)
                : undefined,
            },
            { id: "statements", label: "Statements" },
            { id: "history", label: "History" },
            { id: "connection", label: "Connection" },
          ]}
        >
          {liveTabs.includes(tab) && <OpenView name="Databases/Live Queries" />}
          {tab === "connection" ? (
            connectionPanels
          ) : tab === "history" ? (
            <DatabaseHistory id={i.id} engine={i.engine} />
          ) : !good ? (
            <p className="muted">Waiting for the first sample.</p>
          ) : (
            <div
              className={
                fresh.label === "Live" || paused
                  ? "db-live"
                  : "db-live db-stale"
              }
            >
              {tab === "overview" && (
                <PostgresOverview sample={good} samples={samples} />
              )}
              {tab === "activity" && (
                <PostgresActivity
                  sample={good}
                  sensitive={!!open?.sensitive}
                  masked={mask}
                  onMask={(m) => {
                    setPaused(null);
                    setMask(m);
                  }}
                  longQuerySeconds={open?.longQuerySeconds ?? 60}
                  idleTransactionSeconds={open?.idleTransactionSeconds ?? 60}
                />
              )}
              {tab === "statements" && <PostgresStatements sample={good} />}
            </div>
          )}
        </Tabs>
      ) : monitored ? (
        <Tabs
          label={`${i.name} views`}
          active={tab}
          onChange={setTab}
          tabs={[
            { id: "overview", label: "Overview" },
            { id: "commands", label: "Commands" },
            {
              id: "clients",
              label: "Clients",
              badge: good?.valkey
                ? String(good.valkey.clientsTotal)
                : undefined,
            },
            {
              id: "slowlog",
              label: "Slow Log",
              badge: good?.valkey?.slowLog.length
                ? String(good.valkey.slowLog.length)
                : undefined,
            },
            { id: "history", label: "History" },
            { id: "connection", label: "Connection" },
          ]}
        >
          {liveTabs.includes(tab) && <OpenView name="Databases/Live Queries" />}
          {tab === "connection" ? (
            connectionPanels
          ) : tab === "history" ? (
            <DatabaseHistory id={i.id} engine={i.engine} />
          ) : !good ? (
            <p className="muted">Waiting for the first sample.</p>
          ) : (
            <div
              className={
                fresh.label === "Live" || paused
                  ? "db-live"
                  : "db-live db-stale"
              }
            >
              {tab === "commands" ? (
                <ValkeyCommands sample={good} />
              ) : tab === "clients" ? (
                <ValkeyClients
                  sample={good}
                  sensitive={!!open?.sensitive}
                  masked={mask}
                  onMask={(m) => {
                    setPaused(null);
                    setMask(m);
                  }}
                />
              ) : tab === "slowlog" ? (
                <ValkeySlowLog
                  sample={good}
                  sensitive={!!open?.sensitive && !mask}
                />
              ) : (
                <ValkeyOverview sample={good} samples={samples} />
              )}
            </div>
          )}
        </Tabs>
      ) : (
        connectionPanels
      )}
    </div>
  );
}
function postgresMetrics(s: Sample): Metric[] {
  const g = s.gauges ?? {},
    r = s.rates ?? {};
  const use = connectionUse(g.connections, g.max_connections);
  return [
    {
      label: "Connections",
      value: use.text,
      detail: use.state ? (
        <Status tone={use.tone}>{use.state}</Status>
      ) : undefined,
    },
    { label: "Active", value: count(g.active) },
    {
      label: "Idle in Transaction",
      value: count(g.idle_in_transaction),
      detail: g.state_hidden
        ? `${count(g.state_hidden)} not readable`
        : undefined,
    },
    { label: "Transactions", value: rate(r.transactions) },
    { label: "Cache Hit Ratio", value: percent(r.cache_hit_ratio) },
    { label: "Role", value: s.role === "standby" ? "Standby" : "Primary" },
    { label: "Uptime", value: uptime(s.uptimeSeconds), detail: s.version },
  ];
}

function valkeyMetrics(s: Sample): Metric[] {
  const g = s.gauges ?? {},
    r = s.rates ?? {};
  const mem = memoryUse(g.used_memory, g.maxmemory);
  const policy = s.info?.maxmemory_policy;
  return [
    {
      label: "Memory",
      value:
        g.used_memory === undefined
          ? "Unknown"
          : g.maxmemory
            ? `${bytes(g.used_memory)} of ${bytes(g.maxmemory)}`
            : bytes(g.used_memory),
      detail: (
        <>
          {mem.state && <Status tone={mem.tone}>{mem.state}</Status>}
          {policy && <span> Policy {policy}</span>}
        </>
      ),
    },
    { label: "Operations", value: count(g.instantaneous_ops_per_sec) + " /s" },
    {
      label: "Network",
      value: `${count(g.instantaneous_input_kbps)} in, ${count(g.instantaneous_output_kbps)} out`,
      detail: "KB/s",
    },
    {
      label: "Clients",
      value: count(g.connected_clients),
      detail: g.blocked_clients
        ? `${count(g.blocked_clients)} blocked`
        : undefined,
    },
    { label: "Keys", value: count(g.keys) },
    { label: "Hit Ratio", value: percent(r.hit_ratio) },
    {
      label: "Evicted Keys",
      value: rate(r.evicted_keys),
      detail: r.rejected_connections
        ? `Rejected ${rate(r.rejected_connections)}`
        : undefined,
    },
    { label: "Uptime", value: uptime(s.uptimeSeconds), detail: s.version },
  ];
}

function LoginForm({
  instance,
  onClose,
  onSaved,
}: {
  instance: Instance | null;
  onClose: () => void;
  onSaved: (id: string) => void;
}) {
  const core = instance?.source === "core";
  const discovered = instance?.source === "discovered";
  const [f, setF] = useState({
    name: instance?.name ?? "",
    engine: (instance?.engine ?? "postgres") as Engine,
    host: instance?.host ?? "",
    port: instance ? String(instance.port || "") : "",
    throughAgent: instance?.throughAgent ?? false,
    environmentId: instance?.environmentId ?? "",
    allowPrivate: instance?.allowPrivate ?? false,
    tlsMode: instance?.tlsMode ?? "require",
    database: instance?.database ?? "",
    username: instance?.username ?? "",
    password: "",
    clearLogin: false,
    background:
      instance?.backgroundSeconds != null
        ? String(instance.backgroundSeconds)
        : "",
  });
  const [servers, setServers] = useState<Server[]>([]),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  useEffect(() => {
    if (core) return;
    void api<Server[]>("/environments")
      .then((list) =>
        setServers(list.filter((s) => s.endpoint?.startsWith("agent://"))),
      )
      .catch(() => setServers([]));
  }, [core]);
  const set = (p: Partial<typeof f>) => setF({ ...f, ...p });
  async function save(e: FormEvent) {
    e.preventDefault();
    const problem = core
      ? f.name.trim()
        ? ""
        : "Enter a name"
      : formError({ ...f, host: f.throughAgent ? "127.0.0.1" : f.host });
    if (problem) {
      setError(problem);
      return;
    }
    setBusy(true);
    const body = {
      name: f.name,
      engine: f.engine,
      host: f.throughAgent ? "127.0.0.1" : f.host,
      port: Number(f.port) || 0,
      throughAgent: f.throughAgent,
      environmentId: f.environmentId,
      allowPrivate: f.allowPrivate,
      tlsMode: f.tlsMode,
      database: f.database,
      username: f.username,
      password: f.password,
      clearLogin: f.clearLogin,
      backgroundSeconds: f.background ? Number(f.background) : null,
      revision: instance?.revision ?? 0,
    };
    try {
      const saved = await api<{ id: string }>(
        instance ? `/databases/${instance.id}` : "/databases",
        instance ? "PUT" : "POST",
        body,
      );
      onSaved(saved.id);
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  const modes =
    f.engine === "postgres"
      ? ["disable", "require", "verify-ca", "verify-full"]
      : ["disable", "require", "verify-full"];
  return (
    <Modal
      title={instance ? `Edit ${instance.name}` : "Add Database"}
      onClose={onClose}
    >
      <form onSubmit={(e) => void save(e)}>
        <Field label="Name">
          <input
            required
            maxLength={80}
            value={f.name}
            onChange={(e) => set({ name: e.target.value })}
          />
        </Field>
        {!instance && (
          <Field label="Engine">
            <select
              value={f.engine}
              onChange={(e) => set({ engine: e.target.value as Engine })}
            >
              <option value="postgres">PostgreSQL</option>
              <option value="valkey">Valkey</option>
              <option value="redis">Redis</option>
            </select>
          </Field>
        )}
        {!core && (
          <>
            {servers.length > 0 && (
              <label className="check">
                <input
                  type="checkbox"
                  checked={f.throughAgent}
                  disabled={discovered && !instance?.environmentId}
                  onChange={(e) => set({ throughAgent: e.target.checked })}
                />
                Connect Through the Server's Agent
              </label>
            )}
            {f.throughAgent && !discovered && (
              <Field label="Server">
                <select
                  required
                  value={f.environmentId}
                  onChange={(e) => set({ environmentId: e.target.value })}
                >
                  <option value="">Choose a server</option>
                  {servers.map((s) => (
                    <option key={s.id} value={s.id}>
                      {s.name}
                    </option>
                  ))}
                </select>
              </Field>
            )}
            {!f.throughAgent && (
              <Field label="Host">
                <input
                  required
                  value={f.host}
                  onChange={(e) => set({ host: e.target.value })}
                />
              </Field>
            )}
            <Field
              label="Port"
              hint={
                f.throughAgent
                  ? "The port on the server's loopback. The agent needs -tunnel."
                  : undefined
              }
            >
              <input
                inputMode="numeric"
                value={f.port}
                placeholder={f.engine === "postgres" ? "5432" : "6379"}
                onChange={(e) => set({ port: e.target.value })}
              />
            </Field>
            {!f.throughAgent && (
              <>
                <label className="check">
                  <input
                    type="checkbox"
                    checked={f.allowPrivate}
                    onChange={(e) => set({ allowPrivate: e.target.checked })}
                  />
                  Allow Private Addresses
                </label>
                {f.allowPrivate && (
                  <p className="notice" role="note">
                    Core will connect to addresses on its own private network
                    for this database.
                  </p>
                )}
              </>
            )}
            <Field label="TLS Mode">
              <select
                value={f.tlsMode}
                onChange={(e) => set({ tlsMode: e.target.value })}
              >
                {modes.map((m) => (
                  <option key={m}>{m}</option>
                ))}
              </select>
            </Field>
            {f.engine === "postgres" && (
              <Field label="Database (optional)" hint="postgres when empty.">
                <input
                  value={f.database}
                  onChange={(e) => set({ database: e.target.value })}
                />
              </Field>
            )}
            <Field label="User">
              <input
                autoComplete="off"
                value={f.username}
                onChange={(e) => set({ username: e.target.value })}
              />
            </Field>
            <Field
              label="Password"
              hint={
                instance?.hasLogin
                  ? "Leave empty to keep the saved one."
                  : undefined
              }
            >
              <input
                type="password"
                autoComplete="new-password"
                value={f.password}
                onChange={(e) => set({ password: e.target.value })}
              />
            </Field>
            {instance?.hasLogin && (
              <label className="check">
                <input
                  type="checkbox"
                  checked={f.clearLogin}
                  onChange={(e) => set({ clearLogin: e.target.checked })}
                />
                Remove the Login and Stop Monitoring
              </label>
            )}
          </>
        )}
        <Field
          label="Background Interval (optional)"
          hint="Seconds, 5 to 300. Empty uses the default."
        >
          <input
            inputMode="numeric"
            value={f.background}
            onChange={(e) => set({ background: e.target.value })}
          />
        </Field>
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button type="submit" className="primary" disabled={busy}>
            {busy ? "Saving…" : instance ? "Save" : "Add Database"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

function SettingsForm({ onClose }: { onClose: () => void }) {
  const [s, setS] = useState<Settings | null>(null),
    [f, setF] = useState({ background: "", longQuery: "", idleTx: "" }),
    [rules, setRules] = useState<AlertRules | null>(null),
    [error, setError] = useState("");
  useEffect(() => {
    void api<Settings>("/databases/settings")
      .then((x) => {
        setS(x);
        setF({
          background: String(x.backgroundSeconds),
          longQuery: String(x.longQuerySeconds),
          idleTx: String(x.idleTransactionSeconds),
        });
        setRules(x.alertRules ?? null);
      })
      .catch((e) => setError(message(e)));
  }, []);
  async function save(e: FormEvent) {
    e.preventDefault();
    if (!s) return;
    try {
      await api("/databases/settings", "PUT", {
        backgroundSeconds: Number(f.background),
        longQuerySeconds: Number(f.longQuery),
        idleTransactionSeconds: Number(f.idleTx),
        alertRules: rules ?? undefined,
        revision: s.revision,
      });
      onClose();
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <Modal title="Databases Settings" onClose={onClose}>
      <form onSubmit={(e) => void save(e)}>
        <SettingScope
          scope="instance"
          value={[f, rules]}
          version={s?.revision}
        />

        <Field
          label="Background Interval"
          hint="Seconds, 5 to 300. How often databases nobody is watching are sampled."
        >
          <input
            required
            type="number"
            min={5}
            max={300}
            value={f.background}
            onChange={(e) => setF({ ...f, background: e.target.value })}
          />
        </Field>
        <Field
          label="Long Running Query"
          hint="Seconds, 1 to 86400. PostgreSQL queries active this long are marked Long Running."
        >
          <input
            required
            type="number"
            min={1}
            max={86400}
            value={f.longQuery}
            onChange={(e) => setF({ ...f, longQuery: e.target.value })}
          />
        </Field>
        <Field
          label="Idle in Transaction"
          hint="Seconds, 1 to 86400. Open transactions idle this long are marked Idle in Transaction Too Long."
        >
          <input
            required
            type="number"
            min={1}
            max={86400}
            value={f.idleTx}
            onChange={(e) => setF({ ...f, idleTx: e.target.value })}
          />
        </Field>
        {rules && <AlertRuleFields rules={rules} onChange={setRules} />}
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button type="submit" className="primary" disabled={!s}>
            Save
          </button>
        </div>
      </form>
    </Modal>
  );
}

/** AlertRuleFields are the starter alert rules: a switch and threshold for
 * each, grouped by engine. Alerts go to Alerts and its Alerters. */
function AlertRuleFields({
  rules,
  onChange,
}: {
  rules: AlertRules;
  onChange: (r: AlertRules) => void;
}) {
  return (
    <>
      {(["PostgreSQL", "Valkey and Redis"] as const).map((engine) => (
        <fieldset key={engine} className="db-alert-rules">
          <legend>Alert Rules: {engine}</legend>
          <p className="help-text">
            Each rule applies to every monitored {engine} database and raises a
            Database alert rule alert in Alerts, checked at the background
            interval.
          </p>
          {alertRuleList
            .filter((r) => r.engine === engine)
            .map((r) => {
              const id = `db-rule-${r.on}`;
              return (
                <div key={r.on} className="db-alert-rule">
                  <label className="check">
                    <input
                      type="checkbox"
                      checked={rules[r.on] as boolean}
                      onChange={(e) =>
                        onChange({ ...rules, [r.on]: e.target.checked })
                      }
                      aria-describedby={`-hint`}
                    />
                    {r.label}
                  </label>
                  {r.value && (
                    <label className="db-alert-threshold" htmlFor={id}>
                      <span className="sr-only">{r.label} threshold</span>
                      <input
                        id={id}
                        type="number"
                        required
                        min={r.min}
                        max={r.max}
                        value={rules[r.value] as number}
                        disabled={!rules[r.on]}
                        onChange={(e) =>
                          onChange({
                            ...rules,
                            [r.value as string]: Number(e.target.value),
                          })
                        }
                      />
                      <span>{r.unit}</span>
                    </label>
                  )}
                  <p id={`-hint`} className="help-text">
                    {r.hint}
                  </p>
                </div>
              );
            })}
        </fieldset>
      ))}
    </>
  );
}
