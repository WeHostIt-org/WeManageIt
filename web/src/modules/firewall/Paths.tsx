// Firewall › Network Paths (docs/NETWORK-PATHS.md): how each published
// service is reached (proxy, proxy with sign-in, mesh, direct, tunnel or
// internal), what was declared for it, findings where the two differ, and
// how Servers and Proxmox guests reach out. Read-only apart from intents,
// accepting findings and the settings.
import {
  useCallback,
  useEffect,
  useMemo,
  useState,
  type FormEvent,
} from "react";
import { Download } from "lucide-react";
import { api, message, type User } from "../../lib/api";
import { formatDate, formatDateTime } from "../../lib/datetime";
import { useLive } from "../../lib/live";
import { Badge, Empty, ErrorBox, Field, Modal } from "../../components/ui";
import { Panel, Status } from "../../components/workspace";
import { LoadingPlaceholder } from "../../components/Skeleton";
import RowMenu from "../../components/RowMenu";
import {
  classLabels,
  classTone,
  egressKinds,
  egressPath,
  findingLabels,
  intentText,
} from "./pathsmodel";
import { SettingScope } from "../../components/SettingsSection";

export type PathRow = {
  environmentId: string;
  server: string;
  proto: string;
  port: number;
  address: string;
  process?: string;
  container?: string;
  class: string;
  auth: string;
  firewall: string;
  declared: string;
  declaredBy: string;
  configured: string[];
  observed: string[];
  findings: string[];
  lastSeen: string | null;
  lastTraffic: string | null;
};

export type MeshRow = {
  source: string;
  kind: string;
  id: string;
  name: string;
  detail: string;
  environmentId?: string;
  rules: number;
  lastUsed?: string;
  findings: string[];
};

export type PathFinding = {
  id: string;
  environmentId: string;
  kind: string;
  title: string;
  detail: string;
  status: string;
  reason: string;
  acceptedBy: string;
  acceptedAt: string | null;
  acceptUntil: string | null;
  stale: boolean;
  firstSeen: string;
  lastSeen: string;
};

export type PathIntent = {
  id: string;
  scope: string;
  target: string;
  intent: string;
  note: string;
  updatedBy: string;
  updatedAt: string;
};

export type PathSettings = {
  meshRanges: string[];
  privateRanges: string[];
  alerts: boolean;
  acceptDays: number;
  /** Per mesh plugin, the exact set of its ranges an administrator approved. */
  approvedMeshRanges: Record<string, string[]>;
  version: number;
};

/** PluginRanges is what one mesh plugin reported and what was refused. */
export type PluginRanges = {
  source: string;
  ranges: string[];
  refused: { range: string; reason: string }[];
  approved: boolean;
};

export type PathsView = {
  paths: PathRow[];
  egress: {
    kind: string;
    environmentId?: string;
    name: string;
    path: string;
    detail: string;
    findings?: string[];
  }[];
  mesh: MeshRow[];
  findings: PathFinding[];
  intents: PathIntent[];
  sources: { name: string; available: boolean; note: string }[];
  settings: PathSettings;
  mayReview: boolean;
  pluginRanges: PluginRanges[];
  layersAt: string | null;
};

async function download(format: "csv" | "json") {
  const response = await fetch(`/api/firewall/paths?format=${format}`, {
    credentials: "same-origin",
  });
  if (!response.ok) {
    const data = await response.json().catch(() => ({}));
    throw new Error(data.error || "Download failed");
  }
  const url = URL.createObjectURL(await response.blob());
  const link = document.createElement("a");
  link.href = url;
  link.download = `network-paths.${format}`;
  link.click();
  URL.revokeObjectURL(url);
}

export function PathsTab({ user }: { user: User }) {
  const admin = user.role === "admin";
  const [view, setView] = useState<PathsView | null>(null),
    [error, setError] = useState(""),
    [filter, setFilter] = useState(""),
    [only, setOnly] = useState<"all" | "findings">("all"),
    [declaring, setDeclaring] = useState<PathRow | null>(null),
    [detail, setDetail] = useState<PathRow | null>(null),
    [reviewing, setReviewing] = useState<PathFinding | null>(null);
  const load = useCallback(() => {
    api<PathsView>("/firewall/paths")
      .then((v) => {
        setView(v);
        setError("");
      })
      .catch((e: unknown) => setError(message(e)));
  }, []);
  useEffect(load, [load]);
  useLive(["api:/firewall/paths"], load);
  const rows = useMemo(() => {
    const q = filter.trim().toLowerCase();
    return (view?.paths ?? []).filter(
      (p) =>
        (only === "all" || p.findings.length > 0) &&
        (!q ||
          `${p.server} ${p.port} ${p.process ?? ""} ${p.container ?? ""} ${p.class}`
            .toLowerCase()
            .includes(q)),
    );
  }, [view, filter, only]);
  if (!view)
    return error ? (
      <ErrorBox error={error} />
    ) : (
      <LoadingPlaceholder label="Loading the network paths…" kind="overview" />
    );
  const open = view.findings.filter((f) => f.status === "open");
  return (
    <>
      <p>
        Each listening service on your Servers, with how it is reached and what
        was declared for it. A finding is raised where the two differ.
      </p>
      <ErrorBox error={error} />
      <Panel title="Findings" meta={`${open.length} open`} flush>
        {view.findings.length === 0 ? (
          <Empty title="No Findings">
            Every path matches its intent, or nothing was declared that differs.
          </Empty>
        ) : (
          <div className="table-scroll" tabIndex={0}>
            <table aria-label="Network Paths findings">
              <thead>
                <tr>
                  <th>Finding</th>
                  <th>Detail</th>
                  <th>Status</th>
                  <th>Last Seen</th>
                  {view.mayReview && (
                    <th>
                      <span className="sr-only">Actions</span>
                    </th>
                  )}
                </tr>
              </thead>
              <tbody>
                {view.findings.map((f) => (
                  <tr key={f.id}>
                    <td>{f.title}</td>
                    <td>{f.detail}</td>
                    <td>
                      {f.status === "accepted" ? (
                        <Status tone="neutral">
                          Accepted by {f.acceptedBy}
                          {f.acceptUntil
                            ? ` until ${formatDate(f.acceptUntil)}`
                            : ""}
                          : {f.reason}
                        </Status>
                      ) : f.status === "resolved" ? (
                        <Status tone="good">Resolved</Status>
                      ) : (
                        <Status tone="warn">Open</Status>
                      )}
                      {f.stale && (
                        <div>
                          <Badge tone="unknown">Stale</Badge>{" "}
                          <span className="panel-note">
                            Not checked in the last round; kept as it was.
                          </span>
                        </div>
                      )}
                    </td>
                    <td>{formatDateTime(f.lastSeen)}</td>
                    {view.mayReview && (
                      <td>
                        <RowMenu
                          label={f.title}
                          actions={[
                            f.status === "accepted"
                              ? {
                                  label: "Reopen",
                                  onSelect: () =>
                                    void api(
                                      `/firewall/paths/findings/${f.id}`,
                                      "POST",
                                      { status: "open" },
                                    )
                                      .then(load)
                                      .catch((e: unknown) =>
                                        setError(message(e)),
                                      ),
                                }
                              : {
                                  label: "Accept…",
                                  onSelect: () => setReviewing(f),
                                },
                          ]}
                        />
                      </td>
                    )}
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Panel>
      <Panel
        title="Paths"
        meta={`${view.paths.length} services`}
        flush
        action={
          <div className="form-actions">
            <button
              type="button"
              onClick={() =>
                void download("csv").catch((e: unknown) => setError(message(e)))
              }
            >
              <Download size={16} aria-hidden="true" />
              Export CSV
            </button>
            <button
              type="button"
              onClick={() =>
                void download("json").catch((e: unknown) =>
                  setError(message(e)),
                )
              }
            >
              <Download size={16} aria-hidden="true" />
              Export JSON
            </button>
          </div>
        }
      >
        <div className="toolbar">
          <Field label="Filter">
            <input
              value={filter}
              placeholder="Server, port or process"
              onChange={(e) => setFilter(e.target.value)}
            />
          </Field>
          <Field label="Show">
            <select
              value={only}
              onChange={(e) => setOnly(e.target.value as "all" | "findings")}
            >
              <option value="all">All Services</option>
              <option value="findings">With Findings</option>
            </select>
          </Field>
        </div>
        {rows.length === 0 ? (
          <Empty title="No Paths">
            Paths come from the listening sockets agents report. Servers whose
            agents have not reported yet are left out.
          </Empty>
        ) : (
          <div className="table-scroll" tabIndex={0}>
            <table aria-label="Network Paths">
              <thead>
                <tr>
                  <th>Server</th>
                  <th>Service</th>
                  <th>Path</th>
                  <th>Declared</th>
                  <th>Evidence</th>
                  <th>Last Traffic</th>
                  <th>Findings</th>
                  {view.mayReview && (
                    <th>
                      <span className="sr-only">Actions</span>
                    </th>
                  )}
                </tr>
              </thead>
              <tbody>
                {rows.map((p) => (
                  <tr
                    key={`${p.environmentId}/${p.proto}/${p.address}/${p.port}`}
                  >
                    <td>{p.server}</td>
                    <td>
                      <button
                        type="button"
                        className="link-button"
                        onClick={() => setDetail(p)}
                      >
                        {p.proto} {p.address}:{p.port}
                      </button>
                      {(p.container || p.process) && (
                        <p>{p.container || p.process}</p>
                      )}
                    </td>
                    <td>
                      <Status tone={classTone(p.class)}>
                        {classLabels[p.class] ?? p.class}
                        {p.class === "proxy-auth" && ` (${p.auth})`}
                      </Status>
                    </td>
                    <td>{intentText(p.declared, p.declaredBy)}</td>
                    <td>
                      {[...p.configured, ...p.observed, p.firewall].join("; ")}
                    </td>
                    <td>
                      {p.lastTraffic
                        ? formatDateTime(p.lastTraffic)
                        : "None seen"}
                    </td>
                    <td>
                      {p.findings.map((f) => (
                        <Badge key={f} tone="warn">
                          {findingLabels[f] ?? f}
                        </Badge>
                      ))}
                    </td>
                    {view.mayReview && (
                      <td>
                        <RowMenu
                          label={`${p.server} port ${p.port}`}
                          actions={[
                            {
                              label: "Declare Intent…",
                              onSelect: () => setDeclaring(p),
                            },
                          ]}
                        />
                      </td>
                    )}
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Panel>
      <Panel title="Outbound" flush>
        {view.egress.length === 0 ? (
          <Empty title="No Outbound Paths">
            Agents connecting to Core and Proxmox guests show here.
          </Empty>
        ) : (
          <div className="table-scroll" tabIndex={0}>
            <table aria-label="Outbound paths">
              <thead>
                <tr>
                  <th>Name</th>
                  <th>Kind</th>
                  <th>Path</th>
                  <th>Detail</th>
                </tr>
              </thead>
              <tbody>
                {view.egress.map((e) => (
                  <tr key={`${e.kind}/${e.name}/${e.detail}`}>
                    <td>{e.name}</td>
                    <td>{egressKinds[e.kind] ?? e.kind}</td>
                    <td>
                      <Status
                        tone={
                          e.path === "internal"
                            ? "warn"
                            : e.path === "unknown"
                              ? "unknown"
                              : "good"
                        }
                      >
                        {egressPath[e.path] ?? "Direct"}
                      </Status>
                    </td>
                    <td>
                      {e.detail}
                      {(e.findings ?? []).map((f) => (
                        <Badge key={f} tone="warn">
                          {findingLabels[f] ?? f}
                        </Badge>
                      ))}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Panel>
      <Panel title="Mesh" meta={`${view.mesh.length} objects`} flush>
        {view.mesh.length === 0 ? (
          <Empty title="No Mesh Objects">
            Peers, routes and groups show here when a mesh plugin reports them.
          </Empty>
        ) : (
          <div className="table-scroll" tabIndex={0}>
            <table aria-label="Mesh peers, routes and groups">
              <thead>
                <tr>
                  <th>Name</th>
                  <th>Kind</th>
                  <th>Access Rules</th>
                  <th>Last Used</th>
                  <th>Detail</th>
                </tr>
              </thead>
              <tbody>
                {view.mesh.map((r) => (
                  <tr key={`${r.source}/${r.kind}/${r.id}`}>
                    <td>{r.name}</td>
                    <td>
                      {r.kind === "peer"
                        ? "Peer"
                        : r.kind === "route"
                          ? "Route"
                          : "Group"}
                    </td>
                    <td>{r.rules}</td>
                    <td>
                      {r.kind !== "route"
                        ? ""
                        : r.lastUsed
                          ? formatDateTime(r.lastUsed)
                          : "Not reported"}
                    </td>
                    <td>
                      {r.detail} ({r.source})
                      {r.findings.map((f) => (
                        <Badge key={f} tone="warn">
                          {findingLabels[f] ?? f}
                        </Badge>
                      ))}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Panel>
      <Panel title="Sources">
        <p className="panel-note">
          {view.layersAt
            ? `Layers read ${formatDateTime(view.layersAt)}: mesh plugins, last traffic and links between Servers are read in the background.`
            : "Mesh plugins and traffic are being read for the first time."}
        </p>
        <ul className="plain-list">
          {view.sources.map((s) => (
            <li key={s.name}>
              <Status tone={s.available ? "good" : "unknown"}>{s.name}</Status>{" "}
              {s.note}
            </li>
          ))}
        </ul>
      </Panel>
      {view.intents.length > 0 && (
        <Panel title="Declared Intents" flush>
          <div className="table-scroll" tabIndex={0}>
            <table aria-label="Declared intents">
              <thead>
                <tr>
                  <th>For</th>
                  <th>Intent</th>
                  <th>Note</th>
                  <th>By</th>
                  {view.mayReview && (
                    <th>
                      <span className="sr-only">Actions</span>
                    </th>
                  )}
                </tr>
              </thead>
              <tbody>
                {view.intents.map((i) => (
                  <tr key={i.id}>
                    <td>
                      {i.scope === "tag"
                        ? `Tag ${i.target}`
                        : intentTarget(i, view.paths)}
                    </td>
                    <td>{i.intent}</td>
                    <td>{i.note}</td>
                    <td>
                      {i.updatedBy}, {formatDateTime(i.updatedAt)}
                    </td>
                    {view.mayReview && (
                      <td>
                        <RowMenu
                          label={`the intent on ${i.target}`}
                          actions={[
                            {
                              label: "Remove",
                              danger: true,
                              onSelect: () =>
                                void api(
                                  `/firewall/paths/intents/${i.id}`,
                                  "DELETE",
                                )
                                  .then(load)
                                  .catch((e: unknown) => setError(message(e))),
                            },
                          ]}
                        />
                      </td>
                    )}
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </Panel>
      )}
      {admin && (
        <PathSettingsPanel
          settings={view.settings}
          pluginRanges={view.pluginRanges ?? []}
          onSaved={load}
        />
      )}
      {detail && (
        <ServiceDetail
          row={detail}
          findings={view.findings.filter(
            (f) =>
              f.environmentId === detail.environmentId &&
              f.title.endsWith(`: ${detail.proto} ${detail.port}`),
          )}
          onClose={() => setDetail(null)}
        />
      )}
      {declaring && (
        <IntentDialog
          row={declaring}
          admin={admin}
          onClose={() => setDeclaring(null)}
          onSaved={() => {
            setDeclaring(null);
            load();
          }}
        />
      )}
      {reviewing && (
        <AcceptDialog
          finding={reviewing}
          acceptDays={view.settings.acceptDays || 90}
          onClose={() => setReviewing(null)}
          onSaved={() => {
            setReviewing(null);
            load();
          }}
        />
      )}
    </>
  );
}

function intentTarget(i: PathIntent, paths: PathRow[]) {
  const [env, proto, port] = i.target.split("/");
  const server = paths.find((p) => p.environmentId === env)?.server ?? env;
  return i.scope === "service" ? `${server} ${proto} ${port}` : server;
}

function IntentDialog({
  row,
  admin,
  onClose,
  onSaved,
}: {
  row: PathRow;
  admin: boolean;
  onClose: () => void;
  onSaved: () => void;
}) {
  const [scope, setScope] = useState("service"),
    [tag, setTag] = useState(""),
    [intent, setIntent] = useState(
      row.declared === "undeclared" ? "private" : row.declared,
    ),
    [note, setNote] = useState(""),
    [error, setError] = useState("");
  async function submit(e: FormEvent) {
    e.preventDefault();
    const target =
      scope === "service"
        ? `${row.environmentId}/${row.proto}/${row.port}`
        : scope === "server"
          ? row.environmentId
          : tag.trim();
    try {
      await api("/firewall/paths/intents", "POST", {
        scope,
        target,
        intent,
        note,
      });
      onSaved();
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <Modal
      title={`Declare Intent for ${row.server} Port ${row.port}`}
      onClose={onClose}
    >
      <form onSubmit={submit}>
        <Field label="For">
          <select value={scope} onChange={(e) => setScope(e.target.value)}>
            <option value="service">
              This Service ({row.proto} {row.port})
            </option>
            <option value="server">Every Service on {row.server}</option>
            {admin && <option value="tag">Servers With a Tag</option>}
          </select>
        </Field>
        {scope === "tag" && (
          <Field label="Tag">
            <input
              value={tag}
              required
              onChange={(e) => setTag(e.target.value)}
            />
          </Field>
        )}
        <Field label="Intent">
          <select value={intent} onChange={(e) => setIntent(e.target.value)}>
            <option value="public">Public</option>
            <option value="private">Private</option>
            <option value="mesh">Mesh</option>
            <option value="internal">Internal</option>
          </select>
        </Field>
        <p>
          Public is meant to be reached by anyone, through the proxy. Private
          needs a sign-in. Mesh is reached only over the mesh VPN. Internal
          stays on the host or its local network.
        </p>
        <Field label="Note">
          <input
            value={note}
            maxLength={200}
            onChange={(e) => setNote(e.target.value)}
          />
        </Field>
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button type="submit" className="primary">
            Declare
          </button>
        </div>
      </form>
    </Modal>
  );
}

function AcceptDialog({
  finding,
  acceptDays,
  onClose,
  onSaved,
}: {
  finding: PathFinding;
  acceptDays: number;
  onClose: () => void;
  onSaved: () => void;
}) {
  const [reason, setReason] = useState(""),
    [error, setError] = useState("");
  async function submit(e: FormEvent) {
    e.preventDefault();
    try {
      await api(`/firewall/paths/findings/${finding.id}`, "POST", {
        status: "accepted",
        reason,
      });
      onSaved();
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <Modal title="Accept Finding" onClose={onClose}>
      <form onSubmit={submit}>
        <p>{finding.title}</p>
        <p>
          An accepted finding raises no alert for {acceptDays} days. It stays
          listed with your reason, and opens again when that time is up, when
          what it shows changes, or when you reopen it.
        </p>
        <Field label="Reason">
          <textarea
            value={reason}
            required
            minLength={5}
            maxLength={500}
            onChange={(e) => setReason(e.target.value)}
          />
        </Field>
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button type="submit" className="primary">
            Accept
          </button>
        </div>
      </form>
    </Modal>
  );
}

const splitRanges = (s: string) => s.split(/[\s,]+/).filter(Boolean);

function PathSettingsPanel({
  settings,
  pluginRanges,
  onSaved,
}: {
  settings: PathSettings;
  pluginRanges: PluginRanges[];
  onSaved: () => void;
}) {
  const [mesh, setMesh] = useState(settings.meshRanges.join(", ")),
    [priv, setPriv] = useState(settings.privateRanges.join(", ")),
    [alerts, setAlerts] = useState(settings.alerts),
    [acceptDays, setAcceptDays] = useState(settings.acceptDays || 90),
    [error, setError] = useState(""),
    [saved, setSaved] = useState(false);
  const approved = settings.approvedMeshRanges ?? {};
  async function save(approvedMeshRanges: Record<string, string[]>) {
    await api("/firewall/paths/settings", "PUT", {
      meshRanges: splitRanges(mesh),
      privateRanges: splitRanges(priv),
      alerts,
      acceptDays,
      approvedMeshRanges,
      version: settings.version,
    });
  }
  async function approve(p: PluginRanges, on: boolean) {
    const next = { ...approved };
    if (on) next[p.source] = p.ranges;
    else delete next[p.source];
    try {
      await save(next);
      setError("");
      onSaved();
    } catch (err) {
      setError(message(err));
    }
  }
  async function submit(e: FormEvent) {
    e.preventDefault();
    try {
      await save(approved);
      setSaved(true);
      setError("");
      onSaved();
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <Panel title="Network Paths Settings">
      <SettingScope
        scope="instance"
        value={[mesh, priv, alerts, acceptDays]}
        saved={[
          settings.meshRanges.join(", "),
          settings.privateRanges.join(", "),
          settings.alerts,
          settings.acceptDays || 90,
        ]}
      />
      <form onSubmit={submit} className="form-grid">
        <Field label="Mesh Ranges">
          <input
            value={mesh}
            placeholder="100.64.0.0/10"
            onChange={(e) => setMesh(e.target.value)}
          />
        </Field>
        <Field label="More Private Ranges">
          <input
            value={priv}
            placeholder="10.0.0.0/24"
            onChange={(e) => setPriv(e.target.value)}
          />
        </Field>
        <p>
          A service bound in a mesh range, or an agent connecting from one, is
          on the mesh. Private ranges never count as public.
        </p>
        <label className="check">
          <input
            type="checkbox"
            checked={alerts}
            onChange={(e) => setAlerts(e.target.checked)}
          />
          Raise alerts for open findings
        </label>
        <p>
          Off until you turn it on, so turning Network Paths on does not raise
          one alert per guest at once.
        </p>
        <Field label="Acceptances Last (Days)">
          <input
            type="number"
            min={1}
            max={730}
            value={acceptDays}
            onChange={(e) => setAcceptDays(Number(e.target.value))}
          />
        </Field>
        <h3>Ranges From Mesh Plugins</h3>
        <p>
          A plugin&apos;s ranges count as mesh only once you approve exactly the
          set it reports; a changed set needs approval again. Public space,
          ranges wider than /8 (IPv4) or /32 (IPv6) and more than 32 ranges are
          refused.
        </p>
        {pluginRanges.length === 0 ? (
          <p className="panel-note">No mesh plugin reports ranges.</p>
        ) : (
          <ul className="plain-list">
            {pluginRanges.map((p) => (
              <li key={p.source}>
                <Status tone={p.approved ? "good" : "warn"}>
                  {p.source}: {p.approved ? "Approved" : "Not Approved"}
                </Status>{" "}
                {p.ranges.join(", ") || "No ranges"}
                {p.refused.length > 0 && (
                  <p className="panel-note">
                    Refused:{" "}
                    {p.refused
                      .map((r) => `${r.range} (${r.reason})`)
                      .join("; ")}
                  </p>
                )}
                {p.ranges.length > 0 && (
                  <button
                    type="button"
                    onClick={() => void approve(p, !p.approved)}
                  >
                    {p.approved ? "Withdraw Approval" : "Approve"}
                  </button>
                )}
              </li>
            ))}
          </ul>
        )}
        {saved && <p className="panel-note">Saved.</p>}
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="submit" className="primary">
            Save Settings
          </button>
        </div>
      </form>
    </Panel>
  );
}

// ServiceDetail shows one service's declared, configured and observed
// paths side by side, with its findings.
function ServiceDetail({
  row,
  findings,
  onClose,
}: {
  row: PathRow;
  findings: PathFinding[];
  onClose: () => void;
}) {
  const column = (title: string, items: string[], empty: string) => (
    <section>
      <h3>{title}</h3>
      {items.length === 0 ? (
        <p className="panel-note">{empty}</p>
      ) : (
        <ul className="plain-list">
          {items.map((i) => (
            <li key={i}>{i}</li>
          ))}
        </ul>
      )}
    </section>
  );
  return (
    <Modal title={`${row.server} ${row.proto} ${row.port}`} onClose={onClose}>
      <p>
        <Status tone={classTone(row.class)}>
          {classLabels[row.class] ?? row.class}
          {row.class === "proxy-auth" && ` (${row.auth})`}
        </Status>{" "}
        {row.container || row.process || "No process named"}
      </p>
      <div className="form-grid">
        {column(
          "Declared",
          row.declared === "undeclared"
            ? []
            : [intentText(row.declared, row.declaredBy)],
          "Nothing declared for this service.",
        )}
        {column("Configured", row.configured, "No configuration points at it.")}
        {column(
          "Observed",
          [
            ...row.observed,
            `Firewall: ${row.firewall}`,
            row.lastTraffic
              ? `Last inbound traffic ${formatDateTime(row.lastTraffic)}`
              : "No inbound traffic seen in 30 days, or traffic is not collected",
          ],
          "Not observed.",
        )}
      </div>
      <h3>Findings</h3>
      {row.findings.length === 0 ? (
        <p className="panel-note">None.</p>
      ) : (
        <ul className="plain-list">
          {row.findings.map((k) => {
            const stored = findings.find((f) => f.kind === k);
            return (
              <li key={k}>
                <Badge tone="warn">{findingLabels[k] ?? k}</Badge>{" "}
                {stored?.status === "accepted"
                  ? `Accepted by ${stored.acceptedBy}: ${stored.reason}`
                  : stored
                    ? "Open"
                    : ""}
              </li>
            );
          })}
        </ul>
      )}
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Close
        </button>
      </div>
    </Modal>
  );
}
