// Cloud (docs/CLOUD.md): provider connections and their rails, the servers
// in each account with what WeManageIt knows of them, the providers'
// catalogs, and the kill switch. Everything read from a provider is shown
// as plain text.
import { useEffect, useState, type FormEvent } from "react";
import {
  OctagonX,
  Pause,
  Server as ServerIcon,
  ShieldCheck,
  Trash2,
  Pencil,
  Play,
  Plus,
  RefreshCw,
  Archive,
  Power,
  Scaling,
} from "lucide-react";
import { api, message } from "../../lib/api";
import { useLive } from "../../lib/live";
import { CARDS_QUERY } from "../../lib/tableCards";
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
  Facts,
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
  memory,
  money,
  noFilters,
  railsSet,
  size,
  statusLabel,
  statusTone,
  totals,
  cancellable,
  destroyBlock,
  changeBlock,
  changeLabels,
  opVerbs,
  type ChangeKind,
  findingLabels,
  findingTone,
  type Findings,
  HOST_NAME,
  lifecycleLabel,
  opStateLabels,
  opStateTone,
  type Catalog,
  type CreateInput,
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
  type Settings,
} from "./model";
import { PoolDetail, PoolDialog, PoolsTab } from "./Pools";
import { SettingScope } from "../../components/SettingsSection";

type TabId =
  | "overview"
  | "providers"
  | "servers"
  | "pools"
  | "activity"
  | "housekeeping"
  | "catalog"
  | "settings";
const tabIds: TabId[] = [
  "overview",
  "providers",
  "servers",
  "pools",
  "activity",
  "housekeeping",
  "catalog",
  "settings",
];

function tabFromHash(): TabId {
  const t = new URLSearchParams(location.hash.split("?")[1] ?? "").get("tab");
  return tabIds.find((id) => id === t) ?? "overview";
}

function setHashTab(tab: TabId) {
  const base = location.hash.split("?")[0] || "#";
  const q = new URLSearchParams(location.hash.split("?")[1] ?? "");
  if (tab === "overview") q.delete("tab");
  else q.set("tab", tab);
  const s = q.toString();
  history.replaceState(null, "", base + (s ? "?" + s : ""));
}

/** usePhone follows the width at which tables become cards. */
function usePhone() {
  const [phone, setPhone] = useState(
    () =>
      typeof window !== "undefined" && window.matchMedia(CARDS_QUERY).matches,
  );
  useEffect(() => {
    const m = window.matchMedia(CARDS_QUERY);
    const on = () => setPhone(m.matches);
    m.addEventListener("change", on);
    return () => m.removeEventListener("change", on);
  }, []);
  return phone;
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
    [creating, setCreating] = useState(false);

  async function load() {
    try {
      const [o, s, k, a, p] = await Promise.all([
        api<Overview>("/cloud"),
        api<ServerList>("/cloud/servers"),
        kinds.length
          ? Promise.resolve(kinds)
          : api<ProviderKind[]>("/cloud/provider-kinds"),
        api<Operation[]>("/cloud/operations"),
        api<Pool[]>("/cloud/pools"),
      ]);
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
  return (
    <>
      <SectionTitle
        helpDoc="cloud"
        eyebrow="INFRASTRUCTURE"
        title="Cloud"
        description="Servers in your Hetzner Cloud and DigitalOcean accounts next to the Servers WeManageIt manages, with their cost, the providers' catalogs and the rails on what WeManageIt may change."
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
          <button type="button" onClick={() => setCreating(true)}>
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
            {
              id: "activity",
              label: "Activity",
              badge: ops.filter(cancellable).length || undefined,
            },
            { id: "housekeeping", label: "Housekeeping" },
            { id: "catalog", label: "Catalog" },
            { id: "settings", label: "Settings" },
          ]}
          active={tab}
          onChange={change}
        >
          {tab === "overview" && (
            <OverviewTab
              overview={overview}
              admin={admin}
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
              onOpen={setDetail}
              paused={paused}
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
          admin={admin}
          onClose={() => setOpenPool(null)}
          onEdit={() =>
            setEditingPool(pools.find((p) => p.id === openPool.id) ?? openPool)
          }
          onChanged={load}
        />
      )}
      {creating && (
        <CreateDialog
          conns={changeable}
          onClose={() => setCreating(false)}
          onCreated={() => {
            setCreating(false);
            change("activity");
            void load();
          }}
        />
      )}
    </>
  );
}

function OverviewTab({
  overview,
  admin,
  onAdd,
}: {
  overview: Overview;
  admin: boolean;
  onAdd: () => void;
}) {
  const conns = overview.connections;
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
          ? "Connect a Hetzner Cloud project or a DigitalOcean account with an API token. WeManageIt only reads it until you turn changes on."
          : "An administrator connects provider accounts here."}
      </Empty>
    );
  const k = overview.kinds;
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
        ]}
      />
      {overview.restricted && (
        <p className="help-text">
          You see the cloud servers of the Servers you can read.
        </p>
      )}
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
                  {s.managedBy && (
                    <small title={s.managedBy.address}>
                      <Status tone="neutral">Managed by IaC</Status>{" "}
                      {s.managedBy.project} / {s.managedBy.environment}
                    </small>
                  )}
                </td>
                <td>
                  <Status tone={statusTone(s.status)}>
                    {statusLabel(s.status)}
                  </Status>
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

function SettingsTab({
  settings,
  admin,
  onSaved,
}: {
  settings: Settings;
  admin: boolean;
  onSaved: () => Promise<void>;
}) {
  const [s, setS] = useState(settings),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  useEffect(() => setS(settings), [settings]);
  async function save(next: Settings) {
    setBusy(true);
    try {
      setS(await api<Settings>("/cloud/settings", "PUT", next));
      setError("");
      await onSaved();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  async function kill(on: boolean) {
    if (
      !(await confirmAction(
        on
          ? {
              title: "Stop All Cloud Changes?",
              body: "Nothing is created, resized, stopped or destroyed by anyone or the autoscaler until it is turned off. Reading accounts goes on.",
              confirmLabel: "Stop All Cloud Changes",
              danger: true,
            }
          : {
              title: "Allow Cloud Changes Again?",
              body: "Connections with changes allowed may create, resize, stop, start and destroy servers within their rails again.",
              confirmLabel: "Allow Changes",
            },
      ))
    )
      return;
    await save({ ...s, paused: on, pauseReason: on ? s.pauseReason : "" });
  }
  return (
    <>
      <ErrorBox error={error} />
      <Panel title="Kill Switch">
        <p>
          <Status tone={s.paused ? "bad" : "good"}>
            {s.paused ? "Cloud Changes Stopped" : "Cloud Changes Allowed"}
          </Status>
          {s.paused && s.pausedAt && (
            <span className="muted">
              {" "}
              by {s.pausedBy} <Ago at={s.pausedAt} />
              {s.pauseReason && `: ${s.pauseReason}`}
            </span>
          )}
        </p>
        <p className="help-text">
          Stops everything that creates, resizes, stops or destroys a cloud
          server, on every connection, at once. Turning it off asks you to sign
          in again.
        </p>
        {admin && !s.paused && (
          <>
            <Field label="Reason (optional)">
              <input
                value={s.pauseReason}
                maxLength={300}
                onChange={(e) => setS({ ...s, pauseReason: e.target.value })}
              />
            </Field>
            <button
              type="button"
              className="danger"
              disabled={busy}
              onClick={() => void kill(true)}
            >
              <OctagonX size={16} aria-hidden="true" /> Stop All Cloud Changes
            </button>
          </>
        )}
        {admin && s.paused && (
          <button
            type="button"
            disabled={busy}
            onClick={() => void kill(false)}
          >
            Allow Changes Again
          </button>
        )}
      </Panel>
      <Panel title="Approvals and Enrolment">
        <SettingScope scope="instance" value={s} />
        <form
          onSubmit={(e) => {
            e.preventDefault();
            void save(s);
          }}
        >
          <fieldset disabled={!admin || busy}>
            <label className="check">
              <input
                type="checkbox"
                checked={s.approveCreate}
                onChange={(e) =>
                  setS({ ...s, approveCreate: e.target.checked })
                }
              />
              Creating a server needs an approval
            </label>
            <label className="check">
              <input
                type="checkbox"
                checked={s.approveDestroy}
                onChange={(e) =>
                  setS({ ...s, approveDestroy: e.target.checked })
                }
              />
              Destroying a server needs an approval
            </label>
            <label className="check">
              <input
                type="checkbox"
                checked={s.approveChange}
                onChange={(e) =>
                  setS({ ...s, approveChange: e.target.checked })
                }
              />
              Resizing, stopping or starting a server needs an approval
            </label>
            <label className="check">
              <input
                type="checkbox"
                checked={s.selfApproval}
                onChange={(e) => setS({ ...s, selfApproval: e.target.checked })}
              />
              The person who asked may approve it
            </label>
            <Field
              label="Approver Groups"
              hint="Comma-separated. Empty: any administrator."
            >
              <input
                value={s.approvalGroups.join(", ")}
                onChange={(e) =>
                  setS({
                    ...s,
                    approvalGroups: e.target.value
                      .split(",")
                      .map((g) => g.trim())
                      .filter(Boolean),
                  })
                }
              />
            </Field>
            <Field
              label="Minutes to Enrol"
              hint="How long a new server has to install the agent, 5 to 120."
            >
              <input
                type="number"
                min={5}
                max={120}
                value={s.enrolMinutes}
                onChange={(e) =>
                  setS({ ...s, enrolMinutes: Number(e.target.value) })
                }
              />
            </Field>
            {admin && (
              <div className="form-actions">
                <button className="primary" type="submit">
                  Save Settings
                </button>
              </div>
            )}
          </fieldset>
        </form>
        {!admin && (
          <p className="help-text">Only administrators change these.</p>
        )}
      </Panel>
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
        }
      : emptyInput(kinds[0]?.id ?? "hetzner"),
  );
  const [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const kind = kinds.find((k) => k.id === v.provider);
  const set = (p: Partial<ConnectionInput>) => setV({ ...v, ...p });
  const needsRails = (v.actions || v.destroy) && !railsSet(v);
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      if (connection)
        await api(`/cloud/providers/${connection.id}`, "PUT", {
          ...v,
          provider: undefined,
        });
      else await api("/cloud/providers", "POST", v);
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
        <Field label="API Token">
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
        <label className="check">
          <input
            type="checkbox"
            checked={v.actions}
            onChange={(e) => set({ actions: e.target.checked })}
          />
          Allow Changes (create servers)
        </label>
        <label className="check">
          <input
            type="checkbox"
            checked={v.destroy}
            onChange={(e) => set({ destroy: e.target.checked })}
          />
          Allow Destroy (only servers WeManageIt created)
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

function ServerDialog({
  server: s,
  connection,
  paused,
  onClose,
  onOpenServer,
  onChanged,
}: {
  server: CloudServer;
  connection: Connection | undefined;
  paused: boolean;
  onClose: () => void;
  onOpenServer?: (id: string) => void;
  onChanged: () => Promise<void>;
}) {
  const [error, setError] = useState(""),
    [busy, setBusy] = useState(false),
    [destroying, setDestroying] = useState(false),
    [changing, setChanging] = useState<ChangeKind | null>(null);
  const tags = Object.entries(s.tags).sort();
  const managed = s.kind === "managed";
  const blocked = destroyBlock(s, connection, paused);
  const power: ChangeKind = s.status === "off" ? "start" : "stop";
  const powerBlocked = changeBlock(s, connection, paused, power);
  const resizeBlocked = changeBlock(s, connection, paused, "resize");
  async function protect(on: boolean) {
    setBusy(true);
    try {
      await api(`/cloud/servers/${s.id}/protect`, "POST", {
        protected: on,
        version: s.version,
      });
      setError("");
      await onChanged();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  if (changing)
    return (
      <ChangeDialog
        server={s}
        kind={changing}
        onClose={() => setChanging(null)}
        onDone={() => {
          onClose();
          void onChanged();
        }}
      />
    );
  if (destroying)
    return (
      <DestroyDialog
        server={s}
        onClose={() => setDestroying(false)}
        onDone={() => {
          onClose();
          void onChanged();
        }}
      />
    );
  return (
    <Modal title={s.name} onClose={onClose}>
      <ErrorBox error={error} />
      <p>
        <Status tone={kindTone(s.kind)}>{kindLabels[s.kind]}</Status>{" "}
        <span className="muted">{kindHelp[s.kind]}</span>
      </p>
      <Facts
        items={[
          ["Connection", s.connection],
          ["Provider ID", <span className="mono">{s.externalId || "—"}</span>],
          ["Status", statusLabel(s.status)],
          ...(lifecycleLabel(s.state)
            ? [["WeManageIt", lifecycleLabel(s.state)] as [string, string]]
            : []),
          ...(s.poolName
            ? [
                [
                  "Pool",
                  s.drainAt ? `${s.poolName} · Draining` : s.poolName,
                ] as [string, string],
              ]
            : []),
          ...(s.managedBy
            ? [
                [
                  "Managed by IaC",
                  `${s.managedBy.project} / ${s.managedBy.environment}: ${s.managedBy.address}`,
                ] as [string, string],
              ]
            : []),
          ["Type", `${s.type} (${size(s)})`],
          ["Location", s.location],
          ["Image", s.image],
          ["Public IPv4", <span className="mono">{s.ipv4 || "—"}</span>],
          ["Public IPv6", <span className="mono">{s.ipv6 || "—"}</span>],
          ["Estimated Monthly", money(s.monthly, s.currency)],
          [
            "Protection",
            [
              s.providerProtected && "Provider delete protection",
              s.protected && "Protected in WeManageIt",
            ]
              .filter(Boolean)
              .join(", ") || "None",
          ],
          ["Volumes", String(s.volumes)],
          ["Memory", memory(s.memoryMb)],
          ...(s.createdBy
            ? [["Created By", s.createdBy] as [string, string]]
            : []),
          ["Seen", s.seenAt ? <Ago at={s.seenAt} /> : "—"],
        ]}
      />
      <h3>Tags</h3>
      {tags.length ? (
        <ul className="plain-list mono">
          {tags.map(([k, val]) => (
            <li key={k}>
              <BreakableName name={k + "=" + val} />
            </li>
          ))}
        </ul>
      ) : (
        <p className="muted">No tags.</p>
      )}
      {managed && blocked && <p className="help-text">Destroy: {blocked}</p>}
      {managed && !s.poolId && powerBlocked && (
        <p className="help-text">
          {power === "stop" ? "Stop" : "Start"}: {powerBlocked}
        </p>
      )}
      {managed && !s.poolId && !powerBlocked && resizeBlocked && (
        <p className="help-text">Resize: {resizeBlocked}</p>
      )}
      <div className="form-actions">
        {managed && (
          <button
            type="button"
            disabled={busy}
            aria-pressed={s.protected}
            onClick={() => void protect(!s.protected)}
          >
            <ShieldCheck size={16} aria-hidden="true" />
            {s.protected ? "Remove Protection" : "Protect"}
          </button>
        )}
        {managed && !powerBlocked && (
          <button type="button" onClick={() => setChanging(power)}>
            {power === "stop" ? (
              <Power size={16} aria-hidden="true" />
            ) : (
              <Play size={16} aria-hidden="true" />
            )}
            {changeLabels[power]}
          </button>
        )}
        {managed && !resizeBlocked && (
          <button type="button" onClick={() => setChanging("resize")}>
            <Scaling size={16} aria-hidden="true" /> Resize Server
          </button>
        )}
        {managed && !blocked && (
          <button
            type="button"
            className="danger"
            onClick={() => setDestroying(true)}
          >
            <Trash2 size={16} aria-hidden="true" /> Destroy Server
          </button>
        )}
        {s.environmentId && onOpenServer && (
          <button
            type="button"
            onClick={() => {
              onClose();
              onOpenServer(s.environmentId);
            }}
          >
            Open Server
          </button>
        )}
        <button type="button" className="primary" onClick={onClose}>
          Close
        </button>
      </div>
    </Modal>
  );
}

function DestroyDialog({
  server: s,
  onClose,
  onDone,
}: {
  server: CloudServer;
  onClose: () => void;
  onDone: () => void;
}) {
  const [confirm, setConfirm] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function destroy(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      await api(`/cloud/servers/${s.id}/destroy`, "POST", { confirm });
      onDone();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal title={`Destroy “${s.name}”?`} onClose={onClose}>
      <form onSubmit={destroy}>
        <ErrorBox error={error} />
        <p>
          The server and its disk are deleted at {s.connection}. This cannot be
          undone.
        </p>
        <p className="help-text">
          Before anything is sent, WeManageIt reads the server from the provider
          and checks that its tags prove WeManageIt created it. It may ask you
          to sign in again, and an approval when Cloud settings ask for one.
        </p>
        <Field label={`Type ${s.name} to Confirm`}>
          <input
            className="mono"
            value={confirm}
            autoComplete="off"
            spellCheck={false}
            onChange={(e) => setConfirm(e.target.value)}
          />
        </Field>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button
            type="submit"
            className="danger"
            disabled={busy || confirm !== s.name}
          >
            Destroy Server
          </button>
        </div>
      </form>
    </Modal>
  );
}

/** ChangeDialog asks to stop, start or resize a server WeManageIt created.
 * Stop and resize interrupt the server, so they ask for its name typed. */
function ChangeDialog({
  server: s,
  kind,
  onClose,
  onDone,
}: {
  server: CloudServer;
  kind: ChangeKind;
  onClose: () => void;
  onDone: () => void;
}) {
  const [confirm, setConfirm] = useState(""),
    [type, setType] = useState(""),
    [catalog, setCatalog] = useState<Catalog | null>(null),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  useEffect(() => {
    if (kind !== "resize") return;
    api<Catalog>(`/cloud/providers/${s.providerId}/catalog`)
      .then(setCatalog)
      .catch((e) => setError(message(e)));
  }, [kind, s.providerId]);
  const sizes = (catalog?.types ?? []).filter(
    (t) =>
      t.allowed && !t.deprecated && t.id !== s.type && t.prices[s.location],
  );
  const chosen = sizes.find((t) => t.id === type);
  const typed = kind === "start" || confirm === s.name;
  async function send(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      await api(`/cloud/servers/${s.id}/change`, "POST", {
        kind,
        type: kind === "resize" ? type : "",
        confirm,
      });
      onDone();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  const title =
    kind === "stop"
      ? `Stop “${s.name}”?`
      : kind === "start"
        ? `Start “${s.name}”?`
        : `Resize “${s.name}”`;
  return (
    <Modal title={title} onClose={onClose}>
      <form onSubmit={send}>
        <ErrorBox error={error} />
        {kind === "stop" && (
          <p>
            {s.connection} shuts the server down cleanly. Everything on it stops
            until it is started again; the provider may still charge for it
            while it is off.
          </p>
        )}
        {kind === "start" && <p>{s.connection} powers the server on.</p>}
        {kind === "resize" && (
          <>
            <p>
              The server changes size at {s.connection} while it is stopped. Its
              disk stays as it is, so it can be resized back. It stays stopped
              afterwards.
            </p>
            <Field label="New Size">
              <select
                value={type}
                onChange={(e) => setType(e.target.value)}
                required
              >
                <option value="">Choose a size</option>
                {sizes.map((t) => (
                  <option key={t.id} value={t.id}>
                    {t.id} · {size(t)} · {t.prices[s.location]} {s.currency}
                    /month
                  </option>
                ))}
              </select>
            </Field>
            <Facts
              items={[
                [
                  "Now",
                  `${s.type} (${size(s)}) · ${money(s.monthly, s.currency)}/month`,
                ],
                [
                  "After",
                  chosen
                    ? `${chosen.id} (${size(chosen)}) · ${chosen.prices[s.location]} ${s.currency}/month`
                    : "Choose a size",
                ],
              ]}
            />
          </>
        )}
        <p className="help-text">
          Before anything is sent, WeManageIt reads the server from the provider
          and checks its tags and state again
          {kind === "resize" &&
            ", and the connection's rails with the new price"}
          . The change calendar is asked, and an approval when Cloud settings
          ask for one.
          {kind !== "start" && " It may ask you to sign in again."}
        </p>
        {kind !== "start" && (
          <Field label={`Type ${s.name} to Confirm`}>
            <input
              className="mono"
              value={confirm}
              autoComplete="off"
              spellCheck={false}
              onChange={(e) => setConfirm(e.target.value)}
            />
          </Field>
        )}
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button
            type="submit"
            className={kind === "start" ? "primary" : "danger"}
            disabled={busy || !typed || (kind === "resize" && !chosen)}
          >
            {changeLabels[kind]}
          </button>
        </div>
      </form>
    </Modal>
  );
}

function CreateDialog({
  conns,
  onClose,
  onCreated,
}: {
  conns: Connection[];
  onClose: () => void;
  onCreated: () => void;
}) {
  const [v, setV] = useState<CreateInput>({
      connection: conns[0]?.id ?? "",
      name: "",
      type: "",
      location: "",
      image: "",
    }),
    [catalog, setCatalog] = useState<Catalog | null>(null),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const set = (p: Partial<CreateInput>) => setV((x) => ({ ...x, ...p }));
  useEffect(() => {
    if (!v.connection) return;
    setCatalog(null);
    api<Catalog>(`/cloud/providers/${v.connection}/catalog`)
      .then((c) => {
        setCatalog(c);
        const t = c.types.find((x) => x.allowed && !x.deprecated);
        set({
          type: t?.id ?? "",
          location: c.locations[0]?.id ?? "",
          image: c.images[0]?.id ?? "",
        });
      })
      .catch((e) => setError(message(e)));
  }, [v.connection]);
  const conn = conns.find((c) => c.id === v.connection);
  const allowed = (catalog?.types ?? []).filter(
    (t) => t.allowed && !t.deprecated,
  );
  const chosen = allowed.find((t) => t.id === v.type);
  const price = chosen?.prices[v.location] ?? "";
  const nameOk = HOST_NAME.test(v.name);
  async function create(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      await api("/cloud/servers", "POST", v);
      onCreated();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal title="Create Server" onClose={onClose}>
      <form onSubmit={create}>
        <ErrorBox error={error} />
        <Field label="Connection">
          <select
            value={v.connection}
            onChange={(e) => set({ connection: e.target.value })}
          >
            {conns.map((c) => (
              <option key={c.id} value={c.id}>
                {c.name}
              </option>
            ))}
          </select>
        </Field>
        <Field
          label="Name"
          hint="Lower-case letters, digits and hyphens. The agent enrols under this name, so no Server may have it yet."
        >
          <input
            className="mono"
            value={v.name}
            maxLength={63}
            autoComplete="off"
            spellCheck={false}
            aria-invalid={v.name !== "" && !nameOk}
            onChange={(e) => set({ name: e.target.value })}
            required
          />
        </Field>
        {catalog && !catalog.readAt && (
          <p className="notice" role="note">
            The catalog has not been read yet. Read Now on the Providers tab
            reads it.
          </p>
        )}
        <Field label="Size">
          <select
            value={v.type}
            onChange={(e) => set({ type: e.target.value })}
          >
            {allowed.map((t) => (
              <option key={t.id} value={t.id}>
                {t.id} · {size(t)}
              </option>
            ))}
          </select>
        </Field>
        <Field label="Location">
          <select
            value={v.location}
            onChange={(e) => set({ location: e.target.value })}
          >
            {(catalog?.locations ?? []).map((l) => (
              <option key={l.id} value={l.id}>
                {l.id} · {l.name}
              </option>
            ))}
          </select>
        </Field>
        <Field label="Image">
          <select
            value={v.image}
            onChange={(e) => set({ image: e.target.value })}
          >
            {(catalog?.images ?? []).map((i) => (
              <option key={i.id} value={i.id}>
                {i.name}
              </option>
            ))}
          </select>
        </Field>
        {conn && (
          <Facts
            items={[
              [
                "Estimated Monthly",
                price
                  ? `${price} ${conn.currency}`
                  : "Unknown at this location",
              ],
              [
                "Connection Rails",
                `${conn.created} of ${conn.maxServers} servers · ${conn.createdMonthly} of ${conn.maxMonthly} ${conn.currency}/month`,
              ],
            ]}
          />
        )}
        <p className="help-text">
          The server boots with a single-use key that enrols its agent and
          expires soon after. The provider keeps that key in the server's user
          data; it is useless once used or expired. WeManageIt may ask you to
          sign in again, and an approval when Cloud settings ask for one.
        </p>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button
            type="submit"
            className="primary"
            disabled={busy || !nameOk || !v.type || !price}
          >
            Create Server
          </button>
        </div>
      </form>
    </Modal>
  );
}

/** HousekeepingTab lists billed servers that may not be needed. It only
 * reads: acting on one is a person's decision, through the server's own
 * guarded actions or the provider's console. */
function HousekeepingTab({
  servers,
  onOpen,
  paused,
}: {
  servers: CloudServer[];
  onOpen: (s: CloudServer) => void;
  paused: boolean;
}) {
  const [data, setData] = useState<Findings | null>(null),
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
  if (error) return <ErrorBox error={error} />;
  if (!data) return null;
  const total = totals(data.monthly);
  return (
    <>
      <p className="help-text">
        Servers that are billed but may not be needed: ones whose owner no
        record proves, ones WeManageIt created whose agent never enrolled, ones
        found with no agent (so not in the Inventory), stopped ones the provider
        still bills, and idle ones (CPU averaged under 5% and never passed 20%
        over at least 12 hours of readings). WeManageIt never stops or destroys
        anything because of a finding.
      </p>
      {data.findings.length === 0 ? (
        <Empty title="Nothing to Tidy">
          Every server in the connected accounts is accounted for and in use.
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
                detail: "What these servers cost, from the providers' prices",
              },
            ]}
          />
          <TableWrap label="Housekeeping findings">
            <table>
              <thead>
                <tr>
                  <th>Server</th>
                  <th>Finding</th>
                  <th>Estimated Monthly</th>
                  <th>Why</th>
                </tr>
              </thead>
              <tbody>
                {data.findings.map((f) => {
                  const s = servers.find((x) => x.id === f.serverId);
                  return (
                    <tr key={f.serverId}>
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
                          {f.connection} · {f.type} · {f.location}
                        </small>
                      </td>
                      <td>
                        <Status tone={findingTone(f.kind)}>
                          {findingLabels[f.kind]}
                        </Status>
                      </td>
                      <td>{money(f.monthly, f.currency)}</td>
                      <td>{f.reason}</td>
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
    </>
  );
}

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
        Servers created, resized, stopped, started and destroyed through
        WeManageIt are listed here with the provider's answer.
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
              <th>Provider'S Answer</th>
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
                  {o.origin === "autoscale" ? "Autoscaler" : o.requestedBy}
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
