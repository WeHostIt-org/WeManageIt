import {
  GuestSettingsPanel,
  NewGuestDialog,
  OrphansPanel,
  SnapshotsPanel,
  StartOrderPanel,
  TasksPanel,
} from "./ClusterManage";
import { useEffect, useState, type FormEvent } from "react";
import { Pencil, Plus, RefreshCw, Trash2 } from "lucide-react";
import { api, apiFresh, message } from "../../lib/api";
import { useLive } from "../../lib/live";
import {
  Badge,
  Empty,
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
  TableWrap,
} from "../../components/ui";
import FilterBar from "../../components/FilterBar";
import { confirmAction } from "../../components/ConfirmDialog";
import ActionGroup from "../../components/ActionGroup";
import RowMenu from "../../components/RowMenu";
import {
  Ago,
  MetricStrip,
  Panel,
  Status,
  Tabs,
} from "../../components/workspace";
import { GuestUpdates } from "./GuestUpdates";
import { FirewallPanel, NetworkPanel, StoragePanel } from "./Infrastructure";
import { GuestBackups } from "./GuestBackups";
import { AdminPanel, NotificationsOverview } from "./Admin";
import { CapacityPanel, CostsPanel, MonitoringPanel } from "./Capacity";
import { Provisioning } from "./provisioning/Provisioning";
import { GuestPage, OperationsTable, useGuestOperations } from "./GuestPage";
import {
  busyLabels,
  filterGuests,
  gib,
  guestActions,
  guestName,
  guestState,
  interrupts,
  kindLabel,
  noFilters,
  percent,
  storageTone,
  type GuestFilters,
  type Inventory,
  type Overview,
} from "./model";

type Integration = {
  id: string;
  name: string;
  url: string;
  tokenId: string;
  /** Custom headers sent to the cluster; their values never come back. */
  headerNames: string[];
  fingerprint: string;
  version: number;
  discoveredAt: string | null;
  error: string;
  nodes: number;
  guests: number;
};

const featureNames: Record<string, string> = {
  power: "power",
  migrate: "migrate",
  snapshot: "snapshots",
  rollback: "rollback",
  backup: "backups",
  console: "console",
};

const uptime = (s: number) => {
  if (!s) return "—";
  const d = Math.floor(s / 86400);
  return d ? `${d} d` : `${Math.floor(s / 3600)} h`;
};

// Proxmox operates Proxmox VE clusters: their health, Guests, nodes and
// storage, polled in the background, with backups and Guest updates.
export default function Proxmox({
  onOpenServer,
}: {
  onOpenServer?: (id: string) => void;
}) {
  const [items, setItems] = useState<Integration[] | null>(null),
    [selected, setSelected] = useState(""),
    [inventory, setInventory] = useState<Inventory | null>(null),
    [creating, setCreating] = useState(false),
    [overview, setOverview] = useState<Overview | null>(null),
    [editing, setEditing] = useState<Integration | null | undefined>(undefined),
    [busy, setBusy] = useState(false),
    [error, setError] = useState(""),
    [tab, setTab] = useState("overview"),
    [adminSection, setAdminSection] = useState("backup-jobs"),
    [guest, setGuest] = useState<number | null>(null),
    [filters, setFilters] = useState<GuestFilters>(noFilters);
  async function load() {
    try {
      const list = await api<Integration[]>("/proxmox");
      setItems(list);
      if (!selected && list[0]) setSelected(list[0].id);
    } catch (e) {
      setError(message(e));
    }
  }
  // fresh reads past Core's cache of the cluster's answers, for Refresh.
  async function loadCluster(fresh = false) {
    if (!selected) return;
    const read = fresh ? apiFresh : api;
    const [inv, o] = await Promise.all([
      read<Inventory>(`/proxmox/${selected}/inventory`).catch(() => null),
      read<Overview>(`/proxmox/${selected}/status`).catch(() => null),
    ]);
    setInventory(inv);
    setOverview(o);
  }
  useEffect(() => {
    void load();
  }, []);
  useEffect(() => {
    setInventory(null);
    setOverview(null);
    setGuest(null);
    setFilters(noFilters);
    void loadCluster();
  }, [selected]);
  // The background poll publishes every 30 seconds; operations and edits
  // publish as they happen.
  useLive(["api:/proxmox"], async () => {
    await load();
    await loadCluster();
  });
  async function refresh() {
    setBusy(true);
    try {
      setInventory(
        await api<Inventory>(`/proxmox/${selected}/discover`, "POST"),
      );
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
      void load();
      void loadCluster(true);
    }
  }
  const ops = useGuestOperations(selected, () => void loadCluster());
  const current = items?.find((i) => i.id === selected);
  const status = overview?.status;
  const servers = overview?.servers ?? {};
  const caps = status?.capabilities;
  const nodeCount = inventory?.nodes.length ?? 0;
  const crumbs = current
    ? [
        { label: "Infrastructure" },
        { label: "Proxmox", onClick: () => setGuest(null) },
        { label: current.name, onClick: () => setGuest(null) },
      ]
    : [];

  if (current && guest !== null)
    return (
      <GuestPage
        cluster={selected}
        vmid={guest}
        overview={overview}
        nodes={nodeCount}
        crumbs={crumbs}
        onBack={() => setGuest(null)}
        onOpenServer={onOpenServer}
      />
    );

  const guests = inventory?.guests ?? [];
  const listed = filterGuests(guests, filters, servers);
  const running = guests.filter((g) => !g.template && g.status === "running");
  const linked = guests.filter((g) => servers[g.vmid]).length;
  const full = (inventory?.storage ?? []).filter(
    (s) => s.total && s.used / s.total >= 0.85,
  );
  const online = status?.nodes.filter((n) => n.online).length ?? 0;
  const set = (f: Partial<GuestFilters>) => setFilters({ ...filters, ...f });
  const chips = [
    filters.node && {
      key: "node",
      label: `Node: ${filters.node}`,
      remove: () => set({ node: "" }),
    },
    filters.type && {
      key: "type",
      label: `Type: ${kindLabel(filters.type)}`,
      remove: () => set({ type: "" }),
    },
    filters.status && {
      key: "status",
      label: `Status: ${filters.status}`,
      remove: () => set({ status: "" }),
    },
    filters.linked && {
      key: "linked",
      label: "Linked to a Server",
      remove: () => set({ linked: false }),
    },
  ].filter(Boolean) as { key: string; label: string; remove: () => void }[];

  return (
    <>
      <SectionTitle
        helpDoc="proxmox"
        eyebrow="VIRTUALIZATION"
        title="Proxmox"
        description="Proxmox VE clusters' nodes, Guests and storage, polled every 30 seconds and operated with a scoped API token."
      />
      <div className="toolbar">
        {items && items.length > 0 && (
          <select
            aria-label="Cluster"
            value={selected}
            onChange={(e) => setSelected(e.target.value)}
          >
            {items.map((i) => (
              <option key={i.id} value={i.id}>
                {i.name}
              </option>
            ))}
          </select>
        )}
        {current && (
          <>
            <ActionGroup
              target={current.name}
              variant="card"
              main={[
                {
                  label: busy ? "Refreshing…" : "Refresh",
                  icon: RefreshCw,
                  disabled: busy,
                  onSelect: () => refresh(),
                },
                {
                  label: "Edit",
                  icon: Pencil,
                  onSelect: () => setEditing(current),
                },
              ]}
              more={[
                {
                  label: "Remove Cluster",
                  icon: Trash2,
                  danger: true,
                  onSelect: async () => {
                    if (
                      !(await confirmAction({
                        title: `Remove Cluster “${current.name}” From WeManageIt?`,
                        confirmLabel: "Remove Cluster",
                        danger: true,
                      }))
                    )
                      return;
                    await api(`/proxmox/${current.id}`, "DELETE");
                    setSelected("");
                    void load();
                  },
                },
              ]}
            />
          </>
        )}
        <a className="button" href="#Proxmox Backup Server">
          Backup Servers
        </a>
        <button className="primary" onClick={() => setEditing(null)}>
          <Plus size={17} />
          Add Cluster
        </button>
      </div>
      <ErrorBox error={error || ops.error} />
      {items?.length === 0 && (
        <Empty
          title="No Proxmox Clusters Yet"
          action={
            <button type="button" onClick={() => setEditing(null)}>
              Add Cluster
            </button>
          }
        >
          Add a cluster with an API token.
        </Empty>
      )}
      {current?.error && (
        <p className="notice" role="note">
          {overview && overview.failures > 1
            ? `The last ${overview.failures} polls failed: `
            : "The last poll failed: "}
          {current.error}
        </p>
      )}
      {current && !inventory && (
        <p className="muted">
          Not read yet. WeManageIt polls the cluster within 30 seconds, or
          Refresh reads it now.
        </p>
      )}
      {current && inventory && (
        <Tabs
          label={`${current.name} sections`}
          tabs={[
            { id: "overview", label: "Overview" },
            {
              id: "guests",
              label: "Guests",
              badge: guests.length,
              group: "Inventory",
            },
            {
              id: "nodes",
              label: "Nodes",
              badge: nodeCount,
              group: "Inventory",
            },
            {
              id: "storage",
              label: "Storage",
              badge: inventory.storage.length,
              group: "Inventory",
            },
            { id: "network", label: "Network", group: "Inventory" },
            { id: "orphans", label: "Orphans", group: "Inventory" },
            { id: "backups", label: "Backups", group: "Protect" },
            { id: "snapshots", label: "Snapshots", group: "Protect" },
            { id: "firewall", label: "Firewall", group: "Protect" },
            { id: "updates", label: "Updates", group: "Protect" },
            { id: "tasks", label: "Tasks", group: "Operate" },
            { id: "operations", label: "Operations", group: "Operate" },
            { id: "provisioning", label: "Provisioning", group: "Operate" },
            { id: "start-order", label: "Start Order", group: "Operate" },
            { id: "guest-settings", label: "Guest Settings", group: "Operate" },
            { id: "monitoring", label: "Monitoring", group: "Usage" },
            { id: "capacity", label: "Capacity", group: "Usage" },
            { id: "costs", label: "Costs", group: "Usage" },
            { id: "admin", label: "Administration", group: "Setup" },
          ]}
          active={tab}
          onChange={(t) => {
            setTab(t);
            setAdminSection("backup-jobs");
          }}
        >
          {tab === "overview" && (
            <>
              <MetricStrip
                label={`${current.name} summary`}
                items={[
                  {
                    label: "Cluster",
                    value: !status
                      ? "Unknown"
                      : status.standalone
                        ? "Single node"
                        : status.quorate
                          ? "Quorate"
                          : "No quorum",
                    detail: status?.version
                      ? `Proxmox VE ${status.version}`
                      : undefined,
                  },
                  {
                    label: "Nodes Online",
                    value: status
                      ? `${online} / ${status.nodes.length}`
                      : "Unknown",
                  },
                  {
                    label: "Guests Running",
                    value: String(running.length),
                    detail: `${linked} linked to Servers`,
                  },
                  {
                    label: "Storage",
                    value: full.length ? `${full.length} near full` : "Healthy",
                    detail: `${inventory.storage.length} storages`,
                  },
                ]}
              />
              <p className="muted">
                {overview?.polledAt && (
                  <>
                    <Ago at={overview.polledAt} prefix="Updated " />.{" "}
                  </>
                )}
                {caps &&
                  "The token may: " +
                    (Object.entries(caps)
                      .filter(([, c]) => c.allowed || c.partial)
                      .map(
                        ([k, c]) =>
                          featureNames[k] + (c.allowed ? "" : " (some Guests)"),
                      )
                      .join(", ") || "only read") +
                    "."}
              </p>
              <NodesTable inventory={inventory} overview={overview} />
              <NotificationsOverview
                cluster={selected}
                onOpen={() => {
                  setAdminSection("notifications");
                  setTab("admin");
                }}
              />
              {status && status.ha.resources.length > 0 && (
                <Panel title="High Availability" flush meta={status.ha.manager}>
                  <div
                    className="table-scroll"
                    tabIndex={0}
                    aria-label="HA resources"
                  >
                    <table>
                      <thead>
                        <tr>
                          <th>Resource</th>
                          <th>State</th>
                          <th>Node</th>
                        </tr>
                      </thead>
                      <tbody>
                        {status.ha.resources.map((h) => (
                          <tr key={h.sid}>
                            <td>{h.sid}</td>
                            <td>
                              <Status
                                tone={
                                  ["error", "fence", "recovery"].includes(
                                    h.state,
                                  )
                                    ? "bad"
                                    : h.state === "started"
                                      ? "good"
                                      : "neutral"
                                }
                              >
                                {h.state}
                              </Status>
                            </td>
                            <td>{h.node || "—"}</td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>
                </Panel>
              )}
            </>
          )}
          {tab === "guests" && (
            <>
              <div className="form-actions">
                <button type="button" onClick={() => setCreating(true)}>
                  New Guest
                </button>
              </div>
              <FilterBar
                search={filters.search}
                onSearch={(search) => set({ search })}
                searchLabel="Search Guests"
                placeholder="ID, name, tag or Server…"
                chips={chips}
                shown={listed.length}
                total={guests.length}
                noun="Guests"
                onClear={() => setFilters(noFilters)}
              >
                <Field label="Node">
                  <select
                    value={filters.node}
                    onChange={(e) => set({ node: e.target.value })}
                  >
                    <option value="">All</option>
                    {inventory.nodes.map((n) => (
                      <option key={n.name}>{n.name}</option>
                    ))}
                  </select>
                </Field>
                <Field label="Type">
                  <select
                    value={filters.type}
                    onChange={(e) => set({ type: e.target.value })}
                  >
                    <option value="">All</option>
                    <option value="qemu">Virtual Machine</option>
                    <option value="lxc">LXC Container</option>
                  </select>
                </Field>
                <Field label="Status">
                  <select
                    value={filters.status}
                    onChange={(e) => set({ status: e.target.value })}
                  >
                    <option value="">All</option>
                    <option value="running">Running</option>
                    <option value="stopped">Stopped</option>
                    <option value="template">Template</option>
                  </select>
                </Field>
                <label className="check">
                  <input
                    type="checkbox"
                    checked={filters.linked}
                    onChange={(e) => set({ linked: e.target.checked })}
                  />
                  Linked to a Server
                </label>
              </FilterBar>
              <TableWrap>
                <table aria-label="Proxmox Guests">
                  <thead>
                    <tr>
                      <th>Guest</th>
                      <th>Status</th>
                      <th>Node</th>
                      <th>Use</th>
                      <th>Server</th>
                      <th aria-label="Actions" />
                    </tr>
                  </thead>
                  <tbody>
                    {listed.map((g) => {
                      const busyWith = overview?.busy[String(g.vmid)];
                      const state = guestState(g);
                      const server = servers[g.vmid];
                      return (
                        <tr key={g.vmid}>
                          <td>
                            <button
                              type="button"
                              className="text-button"
                              onClick={() => setGuest(g.vmid)}
                            >
                              <strong>
                                {g.vmid} {g.name}
                              </strong>
                            </button>
                            <small>
                              {kindLabel(g.type)}
                              {g.tags.length > 0 && " · " + g.tags.join(", ")}
                            </small>
                          </td>
                          <td>
                            <Badge
                              tone={
                                busyWith
                                  ? "warn"
                                  : state === "running"
                                    ? "good"
                                    : state === "template"
                                      ? "neutral"
                                      : "warn"
                              }
                            >
                              {busyWith
                                ? (busyLabels[busyWith] ?? state)
                                : state}
                            </Badge>
                          </td>
                          <td>{g.node}</td>
                          <td>
                            {g.status === "running"
                              ? `${Math.round(g.cpu * 100)}% of ${g.maxCpu} CPUs · ${gib(g.mem)} of ${gib(g.maxMem)}`
                              : `${g.maxCpu} CPUs · ${gib(g.maxMem)}`}
                          </td>
                          <td>
                            {server && onOpenServer ? (
                              <button
                                type="button"
                                className="text-button"
                                onClick={() => onOpenServer(server.id)}
                              >
                                {server.name}
                              </button>
                            ) : server ? (
                              server.name
                            ) : (
                              <span className="muted">Not linked</span>
                            )}
                          </td>
                          <td className="row-actions">
                            <RowMenu
                              label={`Actions for ${guestName(g)}`}
                              actions={guestActions(g, {
                                busy: busyWith,
                                capabilities: caps,
                                nodes: nodeCount,
                              }).map((a) => ({
                                label: a.label,
                                danger: a.danger || interrupts(a.action),
                                disabled: a.disabled,
                                reason: a.reason,
                                onSelect: () => ops.run(g, a.action),
                              }))}
                            />
                          </td>
                        </tr>
                      );
                    })}
                    {listed.length === 0 && (
                      <tr>
                        <td colSpan={6} className="muted">
                          {guests.length
                            ? "No Guests match."
                            : "No Guests yet."}
                        </td>
                      </tr>
                    )}
                  </tbody>
                </table>
              </TableWrap>
            </>
          )}
          {tab === "nodes" && (
            <NodesTable inventory={inventory} overview={overview} />
          )}
          {tab === "storage" && (
            <TableWrap>
              <table aria-label="Proxmox storage">
                <thead>
                  <tr>
                    <th>Storage</th>
                    <th>Used</th>
                    <th>Guests</th>
                  </tr>
                </thead>
                <tbody>
                  {inventory.storage.map((s) => (
                    <tr key={s.node + "/" + s.name}>
                      <td>
                        <strong>{s.name}</strong>
                        <small>
                          {s.type} on{" "}
                          {s.shared ? "every node (shared)" : s.node} ·{" "}
                          {s.content}
                        </small>
                      </td>
                      <td>
                        <Status tone={storageTone(s.used, s.total)}>
                          {gib(s.used)} of {gib(s.total)} (
                          {percent(s.used, s.total)})
                        </Status>
                      </td>
                      <td>{s.guests.length ? s.guests.join(", ") : "—"}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </TableWrap>
          )}
          {tab === "storage" && (
            <StoragePanel cluster={selected} inventory={inventory} />
          )}
          {tab === "network" && (
            <NetworkPanel
              cluster={selected}
              clusterName={current.name}
              nodes={inventory.nodes.map((n) => n.name)}
            />
          )}
          {tab === "firewall" && (
            <FirewallPanel
              cluster={selected}
              clusterName={current.name}
              inventory={inventory}
            />
          )}
          {tab === "backups" && (
            <GuestBackups
              cluster={selected}
              guests={inventory.guests}
              storage={inventory.storage}
            />
          )}
          {tab === "updates" && (
            <GuestUpdates cluster={selected} guests={inventory.guests} />
          )}
          {tab === "provisioning" && (
            <Provisioning cluster={selected} inventory={inventory} />
          )}
          {tab === "operations" && <OperationsTable cluster={selected} />}
          {tab === "tasks" && (
            <TasksPanel
              cluster={selected}
              nodes={inventory.nodes.map((n) => n.name)}
            />
          )}
          {tab === "snapshots" && (
            <SnapshotsPanel cluster={selected} clusterName={current.name} />
          )}
          {tab === "start-order" && (
            <StartOrderPanel cluster={selected} inventory={inventory} />
          )}
          {tab === "orphans" && (
            <OrphansPanel cluster={selected} clusterName={current.name} />
          )}
          {tab === "guest-settings" && <GuestSettingsPanel />}
          {tab === "monitoring" && <MonitoringPanel cluster={selected} />}
          {tab === "capacity" && <CapacityPanel cluster={selected} />}
          {tab === "costs" && <CostsPanel cluster={selected} />}
          {tab === "admin" && (
            <AdminPanel
              cluster={selected}
              clusterName={current.name}
              inventory={inventory}
              section={adminSection}
            />
          )}
        </Tabs>
      )}
      {ops.dialogs}
      {creating && inventory && (
        <NewGuestDialog
          cluster={selected}
          inventory={inventory}
          onClose={() => {
            setCreating(false);
            void refresh();
          }}
        />
      )}
      {editing !== undefined && (
        <Editor
          integration={editing}
          onClose={() => setEditing(undefined)}
          onSaved={(id) => {
            setEditing(undefined);
            setSelected(id);
            void load();
          }}
        />
      )}
    </>
  );
}

// NodesTable is each node's health: the background poll's when it has
// one, else the inventory's.
function NodesTable({
  inventory,
  overview,
}: {
  inventory: Inventory;
  overview: Overview | null;
}) {
  const health = new Map(overview?.status?.nodes.map((n) => [n.name, n]) ?? []);
  return (
    <Panel title="Nodes" flush>
      <div className="table-scroll" tabIndex={0}>
        <table aria-label="Proxmox nodes">
          <thead>
            <tr>
              <th>Node</th>
              <th>Status</th>
              <th>CPU</th>
              <th>Memory</th>
              <th>Root Disk</th>
              <th>Load</th>
              <th>Uptime</th>
              <th>Version</th>
            </tr>
          </thead>
          <tbody>
            {inventory.nodes.map((n) => {
              const h = health.get(n.name);
              const cpu = h?.cpu ?? n.cpu,
                maxCpu = h?.maxCpu || n.maxCpu,
                mem = h?.mem ?? n.mem,
                maxMem = h?.maxMem || n.maxMem;
              return (
                <tr key={n.name}>
                  <td>
                    <strong>{n.name}</strong>
                    {h?.ip && <small className="mono">{h.ip}</small>}
                  </td>
                  <td>
                    <Status tone={n.status === "online" ? "good" : "bad"}>
                      {n.status}
                    </Status>
                  </td>
                  <td>
                    {Math.round(cpu * 100)}% of {maxCpu}
                  </td>
                  <td>
                    {gib(mem)} of {gib(maxMem)}
                  </td>
                  <td>
                    {h?.rootTotal
                      ? `${gib(h.rootUsed)} of ${gib(h.rootTotal)}`
                      : "—"}
                  </td>
                  <td>{h?.online ? h.load.toFixed(2) : "—"}</td>
                  <td>{uptime(h?.uptime ?? n.uptime)}</td>
                  <td>
                    {h?.version || "—"}
                    {h?.kernel && <small>{h.kernel}</small>}
                  </td>
                </tr>
              );
            })}
          </tbody>
        </table>
      </div>
    </Panel>
  );
}

type Header = { name: string; value: string };

/** Headers a proxy in front of the cluster asks for. Saved values are hidden:
 * an empty one keeps what is saved under that name. */
function HeaderFields({
  value,
  onChange,
  saved,
}: {
  value: Header[];
  onChange: (v: Header[]) => void;
  saved: string[];
}) {
  const update = (i: number, p: Partial<Header>) =>
    onChange(value.map((h, j) => (j === i ? { ...h, ...p } : h)));
  const kept = (name: string) =>
    saved.some((s) => s.toLowerCase() === name.trim().toLowerCase());
  return (
    <fieldset>
      <legend>Custom Headers</legend>
      <p className="help-text">
        Sent with every request to this cluster, for a reverse proxy that asks
        for its own token. Values are stored as secrets and never shown again.
      </p>
      {value.map((h, i) => (
        <div className="form-grid" key={i}>
          <Field label={`Header ${i + 1} Name`}>
            <input
              className="mono"
              value={h.name}
              placeholder="X-Proxy-Token"
              onChange={(e) => update(i, { name: e.target.value })}
              required
            />
          </Field>
          <Field label={`Header ${i + 1} Value`}>
            <input
              type="password"
              autoComplete="new-password"
              value={h.value}
              placeholder={kept(h.name) ? "Saved · leave empty to keep" : ""}
              onChange={(e) => update(i, { value: e.target.value })}
              required={!kept(h.name)}
            />
          </Field>
          <button
            type="button"
            className="icon-button"
            aria-label={`Remove ${h.name || `header ${i + 1}`}`}
            onClick={() => onChange(value.filter((_, j) => j !== i))}
          >
            <Trash2 size={16} />
          </button>
        </div>
      ))}
      <button
        type="button"
        disabled={value.length >= 10}
        onClick={() => onChange([...value, { name: "", value: "" }])}
      >
        <Plus size={16} />
        Add Header
      </button>
    </fieldset>
  );
}

function Editor({
  integration,
  onClose,
  onSaved,
}: {
  integration: Integration | null;
  onClose: () => void;
  onSaved: (id: string) => void;
}) {
  const [name, setName] = useState(integration?.name ?? ""),
    [url, setUrl] = useState(integration?.url ?? ""),
    [tokenId, setTokenId] = useState(integration?.tokenId ?? ""),
    [secret, setSecret] = useState(""),
    [fingerprint, setFingerprint] = useState(integration?.fingerprint ?? ""),
    [headers, setHeaders] = useState<Header[]>(
      (integration?.headerNames ?? []).map((name) => ({ name, value: "" })),
    ),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      const body = {
        name,
        url,
        tokenId,
        tokenSecret: secret,
        fingerprint,
        headers,
        version: integration?.version ?? 0,
      };
      const res = integration
        ? await api<{ id: string }>(`/proxmox/${integration.id}`, "PUT", body)
        : await api<{ id: string }>("/proxmox", "POST", body);
      onSaved(res.id);
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal
      title={integration ? "Edit " + integration.name : "Add a Proxmox Cluster"}
      onClose={onClose}
    >
      <form onSubmit={save}>
        <ErrorBox error={error} />
        <p className="muted">
          Create an API token for a user with the PVEAuditor role on /, with
          privilege separation off or the same role on the token.
        </p>
        <Field label="Name">
          <input
            value={name}
            onChange={(e) => setName(e.target.value)}
            required
          />
        </Field>
        <Field label="Address" hint="Such as https://pve.example.org:8006.">
          <input
            className="mono"
            value={url}
            onChange={(e) => setUrl(e.target.value)}
            required
          />
        </Field>
        <Field
          label="Token ID"
          hint="user@realm!name, such as wemanageit@pve!discovery."
        >
          <input
            className="mono"
            value={tokenId}
            onChange={(e) => setTokenId(e.target.value)}
            required
          />
        </Field>
        <Field label="Token secret">
          <input
            type="password"
            autoComplete="new-password"
            value={secret}
            placeholder={integration ? "Saved · leave empty to keep" : ""}
            onChange={(e) => setSecret(e.target.value)}
            required={!integration}
          />
        </Field>
        <Field
          helpDoc="proxmox"
          label="Certificate fingerprint"
          hint="SHA-256, for a self-signed cluster certificate (Datacenter → nodes → Certificates). Empty: trust public certificates."
        >
          <input
            className="mono"
            value={fingerprint}
            onChange={(e) => setFingerprint(e.target.value)}
          />
        </Field>
        <HeaderFields
          value={headers}
          onChange={setHeaders}
          saved={integration?.headerNames ?? []}
        />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" type="submit" disabled={busy}>
            Save
          </button>
        </div>
      </form>
    </Modal>
  );
}
