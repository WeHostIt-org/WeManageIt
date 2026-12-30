// Cloud (docs/CLOUD.md): provider connections and their rails, the servers
// in each account with what WeManageIt knows of them, the providers'
// catalogs, and the kill switch. Everything read from a provider is shown
// as plain text.
import { useEffect, useState, type FormEvent } from "react";
import {
  Pause,
  Server as ServerIcon,
  Pencil,
  Play,
  Plus,
  RefreshCw,
  Archive,
} from "lucide-react";
import { api, message } from "../../lib/api";
import { useLive } from "../../lib/live";
import { usePhone } from "./phone";
import {
  BreakableName,
  Empty,
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
  TableWrap,
} from "../../components/ui";
import FilterBar from "../../components/FilterBar";
import { confirmAction } from "../../components/ConfirmDialog";
import {
  Ago,
  MetricStrip,
  Panel,
  Status,
  Tabs,
} from "../../components/workspace";
import {
  connectionState,
  connectionTone,
  filterServers,
  firstPage,
  kindHelp,
  kindLabels,
  kindTone,
  money,
  noFilters,
  railsSet,
  size,
  statusLabel,
  statusTone,
  totals,
  cancellable,
  opVerbs,
  findingLabels,
  findingTone,
  type Findings,
  lifecycleLabel,
  opStateLabels,
  opStateTone,
  type Catalog,
  type Operation,
  type CloudServer,
  type Connection,
  type ConnectionInput,
  type Kind,
  type Overview,
  type Pool,
  type ProviderKind,
  type ServerFilters,
  type ServerList,
} from "./model";
import { limitTone, type Quota, type Resource, type Spend } from "./account";
import { PoolDetail, PoolDialog, PoolsTab } from "./Pools";
import { CostsTab } from "./Costs";
import { CreateServer } from "./Create";
import { DeleteResource, ResourcesTab } from "./Resources";
import { ServerDialog } from "./ServerDetails";
import { SettingsTab } from "./Settings";
import "./cloud.css";

type TabId =
  | "overview"
  | "providers"
  | "servers"
  | "pools"
  | "costs"
  | "resources"
  | "housekeeping"
  | "activity"
  | "catalog"
  | "settings";
const tabIds: TabId[] = [
  "overview",
  "providers",
  "servers",
  "pools",
  "costs",
  "resources",
  "housekeeping",
  "activity",
  "catalog",
  "settings",
];

const hashQuery = () => new URLSearchParams(location.hash.split("?")[1] ?? "");

function tabFromHash(): TabId {
  const t = hashQuery().get("tab");
  return tabIds.find((id) => id === t) ?? "overview";
}

function setHashTab(tab: TabId) {
  const base = location.hash.split("?")[0] || "#";
  const q = new URLSearchParams();
  if (tab === "overview") q.delete("tab");
  else q.set("tab", tab);
  const s = q.toString();
  history.replaceState(null, "", base + (s ? "?" + s : ""));
}

const providerLabel = (kinds: ProviderKind[], id: string) =>
  kinds.find((k) => k.id === id)?.label ?? id;

export default function Cloud({
  admin,
  onOpenServer,
}: {
  admin: boolean;
  onOpenServer?: (id: string) => void;
}) {
  const [tab, setTab] = useState<TabId>(tabFromHash),
    [overview, setOverview] = useState<Overview | null>(null),
    [servers, setServers] = useState<ServerList | null>(null),
    [kinds, setKinds] = useState<ProviderKind[]>([]),
    [error, setError] = useState(""),
    [paused, setPaused] = useState(false),
    [editing, setEditing] = useState<Connection | null | undefined>(undefined),
    [detail, setDetail] = useState<CloudServer | null>(null),
    [ops, setOps] = useState<Operation[]>([]),
    [pools, setPools] = useState<Pool[]>([]),
    [editingPool, setEditingPool] = useState<Pool | null | undefined>(
      undefined,
    ),
    [openPool, setOpenPool] = useState<Pool | null>(null),
    // creating is the query of the link that opened Create Server.
    [creating, setCreating] = useState<URLSearchParams | null>(null),
    [quotas, setQuotas] = useState<Quota[]>([]);

  async function load() {
    try {
      const [o, s, k, a, p, l] = await Promise.all([
        api<Overview>("/cloud"),
        api<ServerList>("/cloud/servers"),
        kinds.length
          ? Promise.resolve(kinds)
          : api<ProviderKind[]>("/cloud/provider-kinds"),
        api<Operation[]>("/cloud/operations"),
        api<Pool[]>("/cloud/pools"),
        api<Quota[]>("/cloud/quotas"),
      ]);
      setQuotas(l);
      setOverview(o);
      setOps(a);
      setPools(p);
      setServers(s);
      setKinds(k);
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, []);
  // #Cloud?tab=servers&server=<id> opens a server's details, and
  // #Cloud?create=1&connection=…&name=…&type=…&location=…&image=… Create
  // Server with those filled in (the assistant's links).
  const loaded = !!overview && !!servers;
  useEffect(() => {
    if (!loaded) return;
    function follow() {
      if (location.hash.slice(1).split("?")[0] !== "Cloud") return;
      const q = hashQuery();
      setTab(tabFromHash());
      if (q.get("create") === "1") setCreating(q);
      const s = servers?.servers.find((x) => x.id === q.get("server"));
      if (s) setDetail(s);
      if (q.has("create") || q.has("server")) setHashTab(tabFromHash());
    }
    follow();
    window.addEventListener("hashchange", follow);
    return () => window.removeEventListener("hashchange", follow);
  }, [loaded]);
  // Reads publish as they finish; edits as they happen. Pause holds the
  // view still while reading it.
  useLive(["api:/cloud"], load, { enabled: !paused });
  const change = (t: string) => {
    setTab(t as TabId);
    setHashTab(t as TabId);
  };

  const conns = overview?.connections ?? [];
  const list = servers?.servers ?? [];
  const changeable = conns.filter((c) => c.actions);
  const stopped = !!overview?.settings.paused;
  const openServer = (id: string) =>
    setDetail(list.find((s) => s.id === id) ?? null);
  if (creating && overview && changeable.length > 0 && !stopped)
    return (
      <CreateServer
        conns={changeable}
        settings={overview.settings}
        query={creating}
        onClose={() => setCreating(null)}
        onCreated={() => {
          setCreating(null);
          change("activity");
          void load();
        }}
      />
    );
  return (
    <>
      <SectionTitle
        helpDoc="cloud"
        eyebrow="INFRASTRUCTURE"
        title="Cloud"
        description="Servers and what they cost in your cloud accounts, with limits on what WeManageIt may change."
      />
      <div className="toolbar">
        <button
          type="button"
          aria-pressed={paused}
          onClick={() => {
            setPaused((p) => !p);
            if (paused) void load();
          }}
        >
          {paused ? (
            <>
              <Play size={16} aria-hidden="true" /> Resume Updates
            </>
          ) : (
            <>
              <Pause size={16} aria-hidden="true" /> Pause Updates
            </>
          )}
        </button>
        {changeable.length > 0 && !stopped && (
          <button
            type="button"
            onClick={() => setCreating(new URLSearchParams())}
          >
            <ServerIcon size={17} aria-hidden="true" />
            Create Server
          </button>
        )}
        {admin && (
          <button className="primary" onClick={() => setEditing(null)}>
            <Plus size={17} aria-hidden="true" />
            Add Connection
          </button>
        )}
      </div>
      <ErrorBox error={error} />
      {overview?.settings.paused && (
        <p className="notice" role="note">
          Cloud changes are stopped by the kill switch
          {overview.settings.pausedBy && ` (${overview.settings.pausedBy})`}.
          Nothing is created, resized, stopped or destroyed until an
          administrator turns it off in Settings.
        </p>
      )}
      {overview && (
        <Tabs
          label="Cloud sections"
          tabs={[
            { id: "overview", label: "Overview" },
            { id: "providers", label: "Providers", badge: conns.length },
            { id: "servers", label: "Servers", badge: list.length },
            {
              id: "pools",
              label: "Pools",
              badge:
                pools.filter((p) => p.state === "stopped").length || undefined,
            },
            { id: "costs", label: "Costs" },
            { id: "resources", label: "Resources" },
            { id: "housekeeping", label: "Housekeeping" },
            {
              id: "activity",
              label: "Activity",
              badge: ops.filter(cancellable).length || undefined,
            },
            { id: "catalog", label: "Catalog" },
            { id: "settings", label: "Settings" },
          ]}
          active={tab}
          onChange={change}
        >
          {tab === "overview" && (
            <OverviewTab
              overview={overview}
              quotas={quotas}
              servers={list}
              pools={pools}
              admin={admin}
              onOpenTab={change}
              onAdd={() => setEditing(null)}
            />
          )}
          {tab === "providers" && (
            <ProvidersTab
              conns={conns}
              kinds={kinds}
              admin={admin}
              onAdd={() => setEditing(null)}
              onEdit={setEditing}
              onChanged={load}
              setError={setError}
            />
          )}
          {tab === "servers" && servers && (
            <ServersTab
              list={servers}
              conns={conns}
              onOpen={setDetail}
              onOpenServer={onOpenServer}
            />
          )}
          {tab === "pools" && (
            <PoolsTab
              pools={pools}
              conns={conns}
              admin={admin}
              onAdd={() => setEditingPool(null)}
              onEdit={setEditingPool}
              onOpen={setOpenPool}
              onChanged={load}
              setError={setError}
            />
          )}
          {tab === "activity" && <ActivityTab ops={ops} onChanged={load} />}
          {tab === "housekeeping" && (
            <HousekeepingTab
              servers={list}
              conns={conns}
              paused={paused}
              onOpen={setDetail}
            />
          )}
          {tab === "costs" && (
            <CostsTab
              conns={conns}
              kinds={kinds}
              admin={admin}
              paused={paused}
              onOpen={(by, id) => {
                if (by === "server") openServer(id);
                else setOpenPool(pools.find((p) => p.id === id) ?? null);
              }}
            />
          )}
          {tab === "resources" && (
            <ResourcesTab
              conns={conns}
              servers={list}
              paused={paused}
              stopped={stopped}
              onOpenServer={openServer}
            />
          )}
          {tab === "catalog" && <CatalogTab conns={conns} kinds={kinds} />}
          {tab === "settings" && (
            <SettingsTab
              settings={overview.settings}
              admin={admin}
              onSaved={load}
            />
          )}
        </Tabs>
      )}
      {editing !== undefined && (
        <ConnectionDialog
          connection={editing}
          kinds={kinds}
          onClose={() => setEditing(undefined)}
          onSaved={() => {
            setEditing(undefined);
            void load();
          }}
        />
      )}
      {detail && (
        <ServerDialog
          server={list.find((s) => s.id === detail.id) ?? detail}
          connection={conns.find((c) => c.id === detail.providerId)}
          abilities={
            kinds.find((k) => k.id === detail.provider)?.abilities ?? []
          }
          paused={stopped}
          onClose={() => setDetail(null)}
          onOpenServer={onOpenServer}
          onChanged={load}
        />
      )}
      {editingPool !== undefined && (
        <PoolDialog
          pool={editingPool}
          conns={conns}
          onClose={() => setEditingPool(undefined)}
          onSaved={() => {
            setEditingPool(undefined);
            setOpenPool(null);
            void load();
          }}
        />
      )}
      {openPool && editingPool === undefined && (
        <PoolDetail
          pool={pools.find((p) => p.id === openPool.id) ?? openPool}
          servers={list.filter((s) => s.poolId === openPool.id)}
          admin={admin}
          onOpenServer={openServer}
          onClose={() => setOpenPool(null)}
          onEdit={() =>
            setEditingPool(pools.find((p) => p.id === openPool.id) ?? openPool)
          }
          onChanged={load}
        />
      )}
    </>
  );
}

function OverviewTab({
  overview,
  quotas,
  servers,
  pools,
  admin,
  onAdd,
  onOpenTab,
}: {
  overview: Overview;
  quotas: Quota[];
  servers: CloudServer[];
  pools: Pool[];
  admin: boolean;
  onAdd: () => void;
  onOpenTab: (t: TabId) => void;
}) {
  const conns = overview.connections;
  const [spend, setSpend] = useState<Spend | null>(null),
    [findings, setFindings] = useState<Findings | null>(null);
  useEffect(() => {
    // Both only add to the page; the rest stands without them.
    api<Spend>("/cloud/spend?by=provider")
      .then(setSpend)
      .catch(() => setSpend(null));
    api<Findings>("/cloud/findings")
      .then(setFindings)
      .catch(() => setFindings(null));
  }, [overview]);
  if (!conns.length)
    return (
      <Empty
        title="No Provider Connections Yet"
        action={
          admin ? (
            <button type="button" onClick={onAdd}>
              Add Connection
            </button>
          ) : undefined
        }
      >
        {admin
          ? "Connect a Hetzner Cloud project, a DigitalOcean account or an OVHcloud project. WeManageIt only reads it until you turn changes on."
          : "An administrator connects provider accounts here."}
      </Empty>
    );
  const k = overview.kinds;
  const sum = (key: "spent" | "forecast") =>
    totals(
      Object.fromEntries(
        (spend?.totals ?? []).map((t) => [t.currency, t[key]]),
      ),
    );
  const failed = servers.filter((s) => s.setup === "failed");
  const ending = servers
    .filter((s) => s.expiresAt)
    .sort((a, b) => a.expiresAt!.localeCompare(b.expiresAt!));
  const halted = pools.filter((p) => p.state === "stopped");
  const kindsFound = new Map<string, number>();
  for (const f of findings?.findings ?? [])
    kindsFound.set(
      findingLabels[f.kind],
      (kindsFound.get(findingLabels[f.kind]) ?? 0) + 1,
    );
  const calm =
    !failed.length && !ending.length && !halted.length && !kindsFound.size;
  return (
    <>
      <MetricStrip
        label="Cloud summary"
        items={[
          {
            label: "Connections",
            value: String(conns.length),
            detail: overview.failing
              ? `${overview.failing} failing`
              : "All answering or not read yet",
          },
          {
            label: "Servers",
            value: String(k.managed + k.agent + k.unmanaged + k.unknown),
            detail: `${k.managed} managed · ${k.agent} with an agent`,
          },
          {
            label: "Estimated Monthly",
            value: totals(overview.monthly),
            detail: "Before tax, from the providers' prices",
          },
          {
            label: "Created by WeManageIt",
            value: totals(overview.createdMonthly),
          },
          ...(spend?.totals.length
            ? [
                {
                  label: "Spent This Month",
                  value: sum("spent"),
                  detail: `${sum("forecast")} by the month end`,
                },
              ]
            : []),
        ]}
      />
      {overview.restricted && (
        <p className="help-text">
          You see the cloud servers of the Servers you can read.
        </p>
      )}
      <div className="cl-half">
        <Panel
          title="Account Limits"
          detail="Set by the provider. WeManageIt warns at 80%."
        >
          {quotas.length === 0 ? (
            <p className="muted">
              Not known yet. For Hetzner Cloud, enter the limit on the
              connection.
            </p>
          ) : (
            <ul className="cl-limits">
              {quotas.map((q) => (
                <li key={q.providerId + q.name}>
                  <span>
                    {q.connection}: {q.name}
                  </span>
                  <span className="meter-track" aria-hidden="true">
                    <i
                      className={limitTone(q.percent)}
                      style={{ width: Math.min(100, q.percent) + "%" }}
                    />
                  </span>
                  <span>
                    {q.used} of {q.most}
                  </span>
                </li>
              ))}
            </ul>
          )}
        </Panel>
        <Panel title="Needs Attention">
          <ul className="cl-checks">
            {halted.map((p) => (
              <li key={p.id}>
                <Status tone="bad">Pool {p.name} stopped scaling</Status>
              </li>
            ))}
            {failed.map((s) => (
              <li key={s.id}>
                <Status tone="bad">The Flow of {s.name} failed</Status>
              </li>
            ))}
            {[...kindsFound].map(([label, n]) => (
              <li key={label}>
                <Status tone="warn">
                  {label}: {n}
                </Status>
              </li>
            ))}
            {ending.slice(0, 5).map((s) => (
              <li key={s.id}>
                <Status tone="neutral">
                  {s.name} is destroyed <Ago at={s.expiresAt!} />
                </Status>
              </li>
            ))}
            {calm && (
              <li>
                <Status tone="good">Nothing</Status>
              </li>
            )}
          </ul>
          {kindsFound.size > 0 && (
            <button type="button" onClick={() => onOpenTab("housekeeping")}>
              Open Housekeeping
            </button>
          )}
        </Panel>
      </div>
      <Panel
        title="By Kind"
        meta={<Ago at={overview.generatedAt} prefix="Updated " />}
      >
        <ul className="plain-list">
          {(Object.keys(kindLabels) as Kind[]).map((kind) => (
            <li key={kind}>
              <Status tone={kindTone(kind)}>
                {kindLabels[kind]}: {k[kind]}
              </Status>{" "}
              <span className="muted">{kindHelp[kind]}</span>
            </li>
          ))}
        </ul>
      </Panel>
    </>
  );
}

function ProvidersTab({
  conns,
  kinds,
  admin,
  onAdd,
  onEdit,
  onChanged,
  setError,
}: {
  conns: Connection[];
  kinds: ProviderKind[];
  admin: boolean;
  onAdd: () => void;
  onEdit: (c: Connection) => void;
  onChanged: () => Promise<void>;
  setError: (e: string) => void;
}) {
  const [busy, setBusy] = useState("");
  if (!conns.length)
    return (
      <Empty
        title="No Provider Connections Yet"
        action={
          admin ? (
            <button type="button" onClick={onAdd}>
              Add Connection
            </button>
          ) : undefined
        }
      >
        Each connection reads one provider account with its own token.
      </Empty>
    );
  async function refresh(c: Connection) {
    setBusy(c.id);
    try {
      await api(`/cloud/providers/${c.id}/refresh`, "POST");
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy("");
      void onChanged();
    }
  }
  async function archive(c: Connection) {
    if (
      !(await confirmAction({
        title: `Archive Connection “${c.name}”?`,
        body: "WeManageIt stops reading the account and turns changes off. Its records are kept, and nothing changes at the provider.",
        confirmLabel: "Archive Connection",
        danger: true,
      }))
    )
      return;
    try {
      await api(`/cloud/providers/${c.id}/archive`, "POST");
      setError("");
    } catch (e) {
      setError(message(e));
    }
    void onChanged();
  }
  return (
    <TableWrap label="Provider connections">
      <table>
        <thead>
          <tr>
            <th>Connection</th>
            <th>State</th>
            <th>Servers</th>
            <th>Changes</th>
            <th>Rails</th>
            {admin && <th aria-label="Actions" />}
          </tr>
        </thead>
        <tbody>
          {conns.map((c) => (
            <tr key={c.id}>
              <td>
                <strong>{c.name}</strong>
                <small>
                  {providerLabel(kinds, c.provider)} · {c.currency}
                  {!c.sync && " · Not read in the background"}
                </small>
              </td>
              <td>
                <Status tone={connectionTone(c)}>{connectionState(c)}</Status>
                {c.message && (
                  <small>
                    <BreakableName name={c.message} />
                  </small>
                )}
                {c.checkedAt && (
                  <small>
                    <Ago at={c.checkedAt} prefix="Read " />
                  </small>
                )}
              </td>
              <td>
                {c.servers}
                <small>
                  {c.created} created by WeManageIt
                  {c.created > 0 &&
                    ` · ${c.createdMonthly} ${c.currency}/month`}
                </small>
              </td>
              <td>
                <Status tone={c.actions ? "warn" : "neutral"}>
                  {c.actions ? "Changes Allowed" : "Read Only"}
                </Status>
                {c.destroy && (
                  <small>
                    <Status tone="warn">Destroy Allowed</Status>
                  </small>
                )}
              </td>
              <td>
                {railsSet(c) ? (
                  <>
                    At most {c.maxServers} servers
                    <small>
                      {c.maxVcpus} vCPU · {c.maxMemoryGb} GB each ·{" "}
                      {c.maxMonthly} {c.currency}/month
                    </small>
                  </>
                ) : (
                  <span className="muted">Not set</span>
                )}
              </td>
              {admin && (
                <td className="row-actions">
                  <button
                    type="button"
                    disabled={busy === c.id}
                    onClick={() => void refresh(c)}
                  >
                    <RefreshCw size={16} aria-hidden="true" />
                    {busy === c.id ? "Reading…" : "Read Now"}
                  </button>
                  <button
                    type="button"
                    className="icon-button"
                    aria-label={"Edit " + c.name}
                    onClick={() => onEdit(c)}
                  >
                    <Pencil size={16} aria-hidden="true" />
                  </button>
                  <button
                    type="button"
                    className="icon-button"
                    aria-label={"Archive " + c.name}
                    onClick={() => void archive(c)}
                  >
                    <Archive size={16} aria-hidden="true" />
                  </button>
                </td>
              )}
            </tr>
          ))}
        </tbody>
      </table>
    </TableWrap>
  );
}

function ServersTab({
  list,
  conns,
  onOpen,
  onOpenServer,
}: {
  list: ServerList;
  conns: Connection[];
  onOpen: (s: CloudServer) => void;
  onOpenServer?: (id: string) => void;
}) {
  const [filters, setFilters] = useState<ServerFilters>(noFilters),
    [all, setAll] = useState(false);
  const phone = usePhone();
  const servers = list.servers;
  const listed = filterServers(servers, filters);
  const rows = firstPage(listed, phone, all);
  const set = (f: Partial<ServerFilters>) => setFilters({ ...filters, ...f });
  const chips = [
    filters.connection && {
      key: "connection",
      label: `Connection: ${conns.find((c) => c.id === filters.connection)?.name ?? ""}`,
      remove: () => set({ connection: "" }),
    },
    filters.kind && {
      key: "kind",
      label: `Kind: ${kindLabels[filters.kind]}`,
      remove: () => set({ kind: "" }),
    },
    filters.iac && {
      key: "iac",
      label:
        filters.iac === "managed" ? "Managed by IaC" : "Not Managed by IaC",
      remove: () => set({ iac: "" }),
    },
  ].filter(Boolean) as { key: string; label: string; remove: () => void }[];
  if (!servers.length)
    return (
      <Empty title="No Cloud Servers">
        {list.restricted
          ? "None of the Servers you can read run in a connected account."
          : "No connected account has servers yet, or it has not been read."}
      </Empty>
    );
  return (
    <>
      {list.restricted && (
        <p className="help-text">
          You see the cloud servers of the Servers you can read.
        </p>
      )}
      <FilterBar
        search={filters.search}
        onSearch={(search) => set({ search })}
        searchLabel="Search Cloud Servers"
        placeholder="Name, ID, address or Server…"
        chips={chips}
        shown={listed.length}
        total={servers.length}
        noun="servers"
        onClear={() => setFilters(noFilters)}
      >
        <Field label="Connection">
          <select
            value={filters.connection}
            onChange={(e) => set({ connection: e.target.value })}
          >
            <option value="">All</option>
            {conns.map((c) => (
              <option key={c.id} value={c.id}>
                {c.name}
              </option>
            ))}
          </select>
        </Field>
        <Field label="Kind">
          <select
            value={filters.kind}
            onChange={(e) => set({ kind: e.target.value as Kind | "" })}
          >
            <option value="">All</option>
            {(Object.keys(kindLabels) as Kind[]).map((k) => (
              <option key={k} value={k}>
                {kindLabels[k]}
              </option>
            ))}
          </select>
        </Field>
        <Field label="Infrastructure as Code">
          <select
            value={filters.iac}
            onChange={(e) =>
              set({ iac: e.target.value as ServerFilters["iac"] })
            }
          >
            <option value="">All</option>
            <option value="managed">Managed by IaC</option>
            <option value="unmanaged">Not Managed by IaC</option>
          </select>
        </Field>
      </FilterBar>
      <TableWrap label="Cloud servers">
        <table>
          <thead>
            <tr>
              <th>Server</th>
              <th>Kind</th>
              <th>Status</th>
              <th>Size</th>
              <th>Monthly</th>
              <th>Linked Server</th>
            </tr>
          </thead>
          <tbody>
            {rows.map((s) => (
              <tr key={s.id}>
                <td>
                  <button
                    type="button"
                    className="text-button"
                    onClick={() => onOpen(s)}
                  >
                    <strong>
                      <BreakableName name={s.name} />
                    </strong>
                  </button>
                  <small>
                    {s.connection} · {s.location}
                    {s.ipv4 && <span className="mono"> · {s.ipv4}</span>}
                  </small>
                </td>
                <td>
                  <Status tone={kindTone(s.kind)}>{kindLabels[s.kind]}</Status>
                  {lifecycleLabel(s.state) && (
                    <small>{lifecycleLabel(s.state)}</small>
                  )}
                  {(s.protected || s.providerProtected) && (
                    <small>Protected</small>
                  )}
                  {s.setup === "failed" && (
                    <small>
                      <Status tone="bad">Its Flow Failed</Status>
                    </small>
                  )}
                  {s.managedBy && (
                    <small title={s.managedBy.address}>
                      <Status tone="neutral">Managed by IaC</Status>{" "}
                      {s.managedBy.project} / {s.managedBy.environment}
                    </small>
                  )}
                </td>
                <td>
                  <Status tone={statusTone(s.status)}>
                    {s.rescue ? "Rescue System" : statusLabel(s.status)}
                  </Status>
                  {s.expiresAt && (
                    <small>
                      <Ago at={s.expiresAt} prefix="Destroyed " />
                    </small>
                  )}
                </td>
                <td>
                  {s.type}
                  <small>{size(s)}</small>
                </td>
                <td>{money(s.monthly, s.currency)}</td>
                <td>
                  {s.environmentId && onOpenServer ? (
                    <button
                      type="button"
                      className="text-button"
                      onClick={() => onOpenServer(s.environmentId)}
                    >
                      {s.environmentName || "Open Server"}
                    </button>
                  ) : s.environmentName ? (
                    s.environmentName
                  ) : (
                    <span className="muted">Not linked</span>
                  )}
                </td>
              </tr>
            ))}
            {listed.length === 0 && (
              <tr>
                <td colSpan={6} className="muted">
                  No servers match.
                </td>
              </tr>
            )}
          </tbody>
        </table>
      </TableWrap>
      {rows.length < listed.length && (
        <p className="panel-note">
          <button type="button" onClick={() => setAll(true)}>
            Show All {listed.length}
          </button>
        </p>
      )}
    </>
  );
}

function CatalogTab({
  conns,
  kinds,
}: {
  conns: Connection[];
  kinds: ProviderKind[];
}) {
  const [selected, setSelected] = useState(conns[0]?.id ?? ""),
    [catalog, setCatalog] = useState<Catalog | null>(null),
    [error, setError] = useState(""),
    [all, setAll] = useState(false);
  const phone = usePhone();
  useEffect(() => {
    if (!selected) return;
    setCatalog(null);
    api<Catalog>(`/cloud/providers/${selected}/catalog`)
      .then((c) => {
        setCatalog(c);
        setError("");
      })
      .catch((e) => setError(message(e)));
  }, [selected]);
  if (!conns.length)
    return (
      <Empty title="No Catalog Yet">
        The catalog lists what a connected account can create. Add a connection
        first.
      </Empty>
    );
  const current = conns.find((c) => c.id === selected);
  const types = catalog?.types ?? [];
  const rows = firstPage(types, phone, all);
  return (
    <>
      <div className="toolbar">
        <Field label="Connection">
          <select
            value={selected}
            onChange={(e) => setSelected(e.target.value)}
          >
            {conns.map((c) => (
              <option key={c.id} value={c.id}>
                {c.name} ({providerLabel(kinds, c.provider)})
              </option>
            ))}
          </select>
        </Field>
      </div>
      <ErrorBox error={error} />
      {catalog && !catalog.readAt && (
        <Empty title="Not Read Yet">
          WeManageIt reads the catalog with the account, every 6 hours. Read Now
          on the Providers tab reads it at once.
        </Empty>
      )}
      {catalog?.readAt && (
        <>
          <p className="help-text">
            Prices are the provider's, before tax, in {catalog.currency}.{" "}
            <Ago at={catalog.readAt} prefix="Read " />.
          </p>
          <TableWrap label="Server types">
            <table>
              <thead>
                <tr>
                  <th>Type</th>
                  <th>Size</th>
                  <th>Monthly</th>
                  <th>Hourly</th>
                  <th>Rails</th>
                </tr>
              </thead>
              <tbody>
                {rows.map((t) => (
                  <tr key={t.id}>
                    <td>
                      <strong className="mono">{t.id}</strong>
                      <small>
                        {t.name}
                        {t.deprecated && " · Deprecated"}
                      </small>
                    </td>
                    <td>{size(t)}</td>
                    <td>
                      {money(t.monthly, catalog.currency)}
                      {Object.keys(t.prices).length > 1 && (
                        <small>
                          {Object.entries(t.prices)
                            .sort()
                            .map(([l, p]) => `${l} ${p}`)
                            .join(" · ")}
                        </small>
                      )}
                    </td>
                    <td>{money(t.hourly, catalog.currency)}</td>
                    <td>
                      <Status tone={t.allowed ? "good" : "neutral"}>
                        {t.allowed ? "Within Rails" : "Too Large"}
                      </Status>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </TableWrap>
          {rows.length < types.length && (
            <p className="panel-note">
              <button type="button" onClick={() => setAll(true)}>
                Show All {types.length}
              </button>
            </p>
          )}
          <Panel title="Locations" meta={String(catalog.locations.length)}>
            <ul className="plain-list">
              {catalog.locations.map((l) => (
                <li key={l.id}>
                  <span className="mono">{l.id}</span> {l.name}
                </li>
              ))}
            </ul>
          </Panel>
          <Panel title="Images" meta={String(catalog.images.length)}>
            <ul className="plain-list">
              {catalog.images.map((i) => (
                <li key={i.id}>
                  <span className="mono">{i.id}</span> {i.name}
                </li>
              ))}
            </ul>
          </Panel>
          {current && !railsSet(current) && (
            <p className="help-text">
              This connection has no rails yet, so no size is within them.
            </p>
          )}
        </>
      )}
    </>
  );
}

const emptyInput = (provider: string): ConnectionInput => ({
  name: "",
  provider,
  token: "",
  sync: true,
  actions: false,
  destroy: false,
  maxServers: 0,
  maxVcpus: 0,
  maxMemoryGb: 0,
  maxMonthly: "0",
  revision: 0,
  serverLimit: 0,
});

function ConnectionDialog({
  connection,
  kinds,
  onClose,
  onSaved,
}: {
  connection: Connection | null;
  kinds: ProviderKind[];
  onClose: () => void;
  onSaved: () => void;
}) {
  const [v, setV] = useState<ConnectionInput>(() =>
    connection
      ? {
          name: connection.name,
          provider: connection.provider,
          token: "",
          sync: connection.sync,
          actions: connection.actions,
          destroy: connection.destroy,
          maxServers: connection.maxServers,
          maxVcpus: connection.maxVcpus,
          maxMemoryGb: connection.maxMemoryGb,
          maxMonthly: connection.maxMonthly,
          revision: connection.revision,
          options: connection.options,
          serverLimit: connection.serverLimit,
        }
      : emptyInput(kinds[0]?.id ?? "hetzner"),
  );
  const [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const kind = kinds.find((k) => k.id === v.provider);
  const set = (p: Partial<ConnectionInput>) => setV({ ...v, ...p });
  const [regions, setRegions] = useState(
    (connection?.options.regions ?? []).join(", "),
  );
  const needsRails = (v.actions || v.destroy) && !railsSet(v);
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    const body = {
      ...v,
      options: kind?.options
        ? {
            project: v.options?.project?.trim(),
            user: v.options?.user?.trim(),
            regions: regions.split(/[\s,]+/).filter(Boolean),
          }
        : undefined,
    };
    try {
      if (connection)
        await api(`/cloud/providers/${connection.id}`, "PUT", {
          ...body,
          provider: undefined,
        });
      else await api("/cloud/providers", "POST", body);
      onSaved();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal
      title={connection ? "Edit " + connection.name : "Add Connection"}
      onClose={onClose}
    >
      <form onSubmit={save}>
        <ErrorBox error={error} />
        <Field label="Name">
          <input
            value={v.name}
            maxLength={80}
            onChange={(e) => set({ name: e.target.value })}
            required
          />
        </Field>
        {!connection && (
          <Field label="Provider">
            <select
              value={v.provider}
              onChange={(e) => set({ provider: e.target.value })}
            >
              {kinds.map((k) => (
                <option key={k.id} value={k.id}>
                  {k.label}
                </option>
              ))}
            </select>
          </Field>
        )}
        {kind && (
          <p className="help-text">
            {kind.scope} WeManageIt calls{" "}
            <span className="mono">{kind.endpoint}</span> and nothing else.
          </p>
        )}
        {kind?.options && (
          <>
            <Field label="Project ID">
              <input
                className="mono"
                autoComplete="off"
                spellCheck={false}
                value={v.options?.project ?? ""}
                onChange={(e) =>
                  set({ options: { ...v.options, project: e.target.value } })
                }
                required
              />
            </Field>
            <Field label="OpenStack User">
              <input
                className="mono"
                autoComplete="off"
                spellCheck={false}
                value={v.options?.user ?? ""}
                onChange={(e) =>
                  set({ options: { ...v.options, user: e.target.value } })
                }
                required
              />
            </Field>
            <Field label="Regions" hint="Such as GRA11, BHS5." keepHint>
              <input
                className="mono"
                autoComplete="off"
                spellCheck={false}
                value={regions}
                onChange={(e) => setRegions(e.target.value)}
                required
              />
            </Field>
          </>
        )}
        <Field label={kind?.options ? "Password" : "API Token"}>
          <input
            type="password"
            autoComplete="new-password"
            className="mono"
            value={v.token}
            placeholder={connection ? "Saved · leave empty to keep" : ""}
            onChange={(e) => set({ token: e.target.value })}
            required={!connection}
          />
        </Field>
        <label className="check">
          <input
            type="checkbox"
            checked={v.sync}
            onChange={(e) => set({ sync: e.target.checked })}
          />
          Read Servers in the Background
        </label>
        <fieldset>
          <legend>Rails</legend>
          <p className="help-text">
            The most WeManageIt may create on this connection. 0 allows none.
          </p>
          <Field label="Most Servers">
            <input
              type="number"
              min={0}
              max={500}
              value={v.maxServers}
              onChange={(e) => set({ maxServers: Number(e.target.value) })}
            />
          </Field>
          <Field label="Largest Size, vCPUs">
            <input
              type="number"
              min={0}
              max={512}
              value={v.maxVcpus}
              onChange={(e) => set({ maxVcpus: Number(e.target.value) })}
            />
          </Field>
          <Field label="Largest Size, Memory (GB)">
            <input
              type="number"
              min={0}
              max={4096}
              value={v.maxMemoryGb}
              onChange={(e) => set({ maxMemoryGb: Number(e.target.value) })}
            />
          </Field>
          <Field label={`Most Monthly Cost (${kind?.currency ?? "currency"})`}>
            <input
              inputMode="decimal"
              value={v.maxMonthly}
              onChange={(e) => set({ maxMonthly: e.target.value })}
            />
          </Field>
        </fieldset>
        {!kind?.quotas && (
          <Field
            label="Servers the Account Allows"
            hint="The provider's own limit, from its console. 0 if you do not know it."
            keepHint
          >
            <input
              type="number"
              min={0}
              max={10000}
              value={v.serverLimit}
              onChange={(e) => set({ serverLimit: Number(e.target.value) })}
            />
          </Field>
        )}
        <label className="check">
          <input
            type="checkbox"
            checked={v.actions}
            onChange={(e) => set({ actions: e.target.checked })}
          />
          Allow Changes (create servers and resources)
        </label>
        <label className="check">
          <input
            type="checkbox"
            checked={v.destroy}
            onChange={(e) => set({ destroy: e.target.checked })}
          />
          Allow Destroy (servers WeManageIt created, and approved clean-ups)
        </label>
        {needsRails && (
          <p className="notice" role="note">
            Set every rail above 0 before allowing changes.
          </p>
        )}
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button
            className="primary"
            type="submit"
            disabled={busy || needsRails}
          >
            {connection ? "Save Connection" : "Add Connection"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

/** HousekeepingTab lists what is billed but may not be needed. Nothing is
 * changed because of a finding: a person opens the server, or asks to
 * delete the volume, address or snapshot, which waits for an approval. */
function HousekeepingTab({
  servers,
  conns,
  onOpen,
  paused,
}: {
  servers: CloudServer[];
  conns: Connection[];
  onOpen: (s: CloudServer) => void;
  paused: boolean;
}) {
  const [data, setData] = useState<Findings | null>(null),
    [deleting, setDeleting] = useState<Resource | null>(null),
    [error, setError] = useState("");
  async function load() {
    try {
      setData(await api<Findings>("/cloud/findings"));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, []);
  useLive(["api:/cloud"], load, { enabled: !paused });
  // A finding names the resource; the delete asks about it as it is now.
  async function clean(id: string) {
    try {
      const r = await api<{ resources: Resource[] }>("/cloud/resources");
      const x = r.resources.find((x) => x.id === id);
      if (x) setDeleting(x);
      setError(x ? "" : "It is no longer in the account.");
    } catch (e) {
      setError(message(e));
    }
  }
  if (!data) return <ErrorBox error={error} />;
  const total = totals(data.monthly);
  return (
    <>
      <p className="help-text">
        What is billed but may not be needed: servers whose owner no record
        proves, ones WeManageIt created whose agent never enrolled, ones found
        with no agent (so not in the Inventory), stopped ones the provider still
        bills, idle ones (CPU averaged under 5% and never passed 20% over at
        least 12 hours of readings), volumes and addresses no server has used
        for a while, and old snapshots. Nothing is changed because of a finding.
      </p>
      <ErrorBox error={error} />
      {data.findings.length === 0 ? (
        <Empty title="Nothing to Tidy">
          Everything in the connected accounts is accounted for and in use.
        </Empty>
      ) : (
        <>
          <MetricStrip
            label="Housekeeping summary"
            items={[
              { label: "Findings", value: String(data.findings.length) },
              {
                label: "Estimated Monthly",
                value: total,
                detail: "What these cost, from the providers' prices",
              },
            ]}
          />
          <TableWrap label="Housekeeping findings">
            <table>
              <thead>
                <tr>
                  <th>Server or Resource</th>
                  <th>Finding</th>
                  <th>Estimated Monthly</th>
                  <th>Why</th>
                  <th aria-label="Actions" />
                </tr>
              </thead>
              <tbody>
                {data.findings.map((f) => {
                  const s = f.resourceId
                    ? undefined
                    : servers.find((x) => x.id === f.serverId);
                  const mayDelete =
                    !!f.resourceId &&
                    conns.some((c) => c.name === f.connection && c.destroy);
                  return (
                    <tr key={f.resourceId || f.serverId}>
                      <td>
                        {s ? (
                          <button
                            type="button"
                            className="text-button"
                            onClick={() => onOpen(s)}
                          >
                            <strong>
                              <BreakableName name={f.name} />
                            </strong>
                          </button>
                        ) : (
                          <BreakableName name={f.name} />
                        )}
                        <small>
                          {[f.connection, f.type, f.location]
                            .filter(Boolean)
                            .join(" · ")}
                        </small>
                      </td>
                      <td>
                        <Status tone={findingTone(f.kind)}>
                          {findingLabels[f.kind]}
                        </Status>
                      </td>
                      <td>{money(f.monthly, f.currency)}</td>
                      <td>{f.reason}</td>
                      <td className="row-actions">
                        {mayDelete && (
                          <button
                            type="button"
                            aria-label={"Clean up " + f.name}
                            onClick={() => void clean(f.resourceId)}
                          >
                            Clean Up
                          </button>
                        )}
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </TableWrap>
        </>
      )}
      {data.restricted && (
        <p className="help-text">
          Only cloud servers linked to Servers you can read are shown.
        </p>
      )}
      {deleting && (
        <DeleteResource
          resource={deleting}
          onClose={() => setDeleting(null)}
          onDone={() => {
            setDeleting(null);
            void load();
          }}
        />
      )}
    </>
  );
}

/** originLabels name the changes WeManageIt asked for by itself. */
const originLabels: Record<string, string> = {
  autoscale: "Autoscaler",
  expiry: "End of Its Time to Live",
  cleanup: "Never Enrolled",
  schedule: "Snapshot Schedule",
  retention: "Snapshot Schedule",
};

function ActivityTab({
  ops,
  onChanged,
}: {
  ops: Operation[];
  onChanged: () => Promise<void>;
}) {
  const [error, setError] = useState(""),
    [all, setAll] = useState(false);
  const phone = usePhone();
  if (!ops.length)
    return (
      <Empty title="No Cloud Activity Yet">
        Every change of a server that WeManageIt asks of a provider is listed
        here with the provider's answer.
      </Empty>
    );
  async function cancel(o: Operation) {
    if (
      !(await confirmAction({
        title: `Cancel ${opVerbs[o.kind][1]} “${o.serverName}”?`,
        body: "Nothing has been sent to the provider yet.",
        confirmLabel: "Cancel Change",
      }))
    )
      return;
    try {
      await api(`/cloud/operations/${o.id}/cancel`, "POST");
      setError("");
    } catch (e) {
      setError(message(e));
    }
    void onChanged();
  }
  const rows = firstPage(ops, phone, all);
  return (
    <>
      <ErrorBox error={error} />
      <TableWrap label="Cloud activity">
        <table>
          <thead>
            <tr>
              <th>Change</th>
              <th>State</th>
              <th>Asked By</th>
              <th>Provider&apos;s Answer</th>
              <th aria-label="Actions" />
            </tr>
          </thead>
          <tbody>
            {rows.map((o) => (
              <tr key={o.id}>
                <td>
                  <strong>
                    {opVerbs[o.kind][0]} <BreakableName name={o.serverName} />
                  </strong>
                  <small>
                    {o.connection}
                    {o.kind === "create" &&
                      ` · ${o.request.type ?? ""} · ${o.request.location ?? ""} · ${o.monthly} ${o.currency}/month`}
                    {o.kind === "rebuild" && ` · ${o.request.imageName ?? ""}`}
                    {o.kind === "snapshot" && ` · ${o.request.snapshot ?? ""}`}
                    {o.kind === "resize" &&
                      ` · ${o.request.from ?? ""} to ${o.request.type ?? ""} · ${o.monthly} ${o.currency}/month`}
                  </small>
                </td>
                <td>
                  <Status tone={opStateTone(o.state)}>
                    {opStateLabels[o.state]}
                  </Status>
                  {o.message && (
                    <small>
                      <BreakableName name={o.message} />
                    </small>
                  )}
                </td>
                <td>
                  {originLabels[o.origin] ?? o.requestedBy}
                  <small>
                    <Ago at={o.createdAt} />
                    {o.answeredBy && ` · answered by ${o.answeredBy}`}
                  </small>
                </td>
                <td>
                  {o.answer ? (
                    <BreakableName name={o.answer} />
                  ) : (
                    <span className="muted">None yet</span>
                  )}
                </td>
                <td className="row-actions">
                  {cancellable(o) && (
                    <button
                      type="button"
                      aria-label={`Cancel ${opVerbs[o.kind][1].toLowerCase()} ${o.serverName}`}
                      onClick={() => void cancel(o)}
                    >
                      Cancel
                    </button>
                  )}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </TableWrap>
      {rows.length < ops.length && (
        <p className="panel-note">
          <button type="button" onClick={() => setAll(true)}>
            Show All {ops.length}
          </button>
        </p>
      )}
    </>
  );
}
