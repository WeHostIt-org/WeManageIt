import { useEffect, useState, type FormEvent, type ReactNode } from "react";
import { api, message } from "../../lib/api";
import { formatDate, formatDateTime } from "../../lib/datetime";
import { Badge, ErrorBox, Field, Modal } from "../../components/ui";
import { Ago, Panel, Status, Tabs, bytes } from "../../components/workspace";
import RowMenu from "../../components/RowMenu";
import { JobDialog, type Job } from "../jobs/Executions";
import { NodePicker, TypedConfirm } from "./Infrastructure";
import {
  notificationKindLabels,
  tokenFlagLabels,
  type Access,
  type AccessToken,
  type AdminSettings,
  type BackupJob,
  type ClusterAdmin,
  type HostBackup,
  type HostBackups,
  type Inventory,
  type NodeCertificate,
  type NodeDisks,
  type NodeService,
  type NodeSystem,
  type NodeUpdates,
  type NotificationStatus,
} from "./model";
import "./proxmox.css";
import SettingsSection, {
  differs,
  SettingScope,
} from "../../components/SettingsSection";

type Props = { cluster: string; clusterName: string; inventory: Inventory };

// confirmState is a pending typed confirmation: what to type, what it
// does, and the call it makes with the typed text.
type ConfirmState = {
  title: string;
  name: string;
  action: string;
  body: ReactNode;
  run: (typed: string) => Promise<void>;
} | null;

// useLoad reads a path, reloading when it changes or on demand.
function useLoad<T>(path: string) {
  const [data, setData] = useState<T | null>(null),
    [error, setError] = useState("");
  async function load() {
    try {
      setData(await api<T>(path));
      setError("");
    } catch (e) {
      setData(null);
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, [path]);
  return { data, error, load, setError };
}

const text = (v: unknown) =>
  typeof v === "string" || typeof v === "number" ? String(v) : "";

// AdminPanel is the cluster's administration: backup jobs, nodes, the
// cluster, access, host configuration backups, notifications and their
// settings. Everything here needs an administrator.
export function AdminPanel({
  cluster,
  clusterName,
  inventory,
  section = "backup-jobs",
}: Props & { section?: string }) {
  const [tab, setTab] = useState(section);
  const props = { cluster, clusterName, inventory };
  return (
    <Tabs
      label="Administration sections"
      tabs={[
        { id: "backup-jobs", label: "Backup Jobs" },
        { id: "nodes", label: "Nodes" },
        { id: "cluster", label: "Cluster" },
        { id: "access", label: "Access" },
        { id: "host-backups", label: "Host Backups" },
        { id: "notifications", label: "Notifications" },
        { id: "settings", label: "Settings" },
      ]}
      active={tab}
      onChange={setTab}
    >
      {tab === "backup-jobs" && <BackupJobs {...props} />}
      {tab === "nodes" && <NodesAdmin {...props} />}
      {tab === "cluster" && <ClusterSection {...props} />}
      {tab === "access" && <AccessSection {...props} />}
      {tab === "host-backups" && <HostBackupsSection {...props} />}
      {tab === "notifications" && <NotificationsSection {...props} />}
      {tab === "settings" && <AdminSettingsSection {...props} />}
    </Tabs>
  );
}

function selection(j: BackupJob) {
  if (j.all)
    return j.exclude.length
      ? `All guests but ${j.exclude.join(", ")}`
      : "All guests";
  if (j.pool) return `Pool ${j.pool}`;
  return `Guests ${j.vmids.join(", ")}`;
}

function BackupJobs({ cluster, inventory }: Props) {
  const base = `/proxmox/${cluster}/backup-jobs`;
  const { data, error, load, setError } = useLoad<BackupJob[]>(base);
  const [editing, setEditing] = useState<BackupJob | "new" | null>(null),
    [confirm, setConfirm] = useState<ConfirmState>(null),
    [job, setJob] = useState("");
  async function run(id: string) {
    try {
      const j = await api<Job>(`${base}/${id}/run`, "POST");
      setJob(j.id);
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <>
      <Panel
        title="Backup Jobs"
        flush
        meta="Proxmox's scheduled vzdump jobs"
        action={
          <button type="button" onClick={() => setEditing("new")}>
            Add Job
          </button>
        }
      >
        <ErrorBox error={error} />
        <div className="table-scroll" tabIndex={0}>
          <table aria-label="Backup jobs">
            <thead>
              <tr>
                <th>Job</th>
                <th>Guests</th>
                <th>Storage</th>
                <th>Next Run</th>
                <th aria-label="Actions" />
              </tr>
            </thead>
            <tbody>
              {data?.map((j) => (
                <tr key={j.id}>
                  <td>
                    <strong>{j.id}</strong>
                    <small>
                      {j.schedule} · {j.mode}
                      {j.enabled ? "" : " · off"}
                    </small>
                  </td>
                  <td className="px-wrap">{selection(j)}</td>
                  <td>
                    {j.storage}
                    {j.retention && <small>{j.retention}</small>}
                  </td>
                  <td>
                    {j.nextRun ? <Ago at={j.nextRun * 1000} /> : "Not planned"}
                  </td>
                  <td className="row-actions">
                    <RowMenu
                      label={`${j.id}`}
                      actions={[
                        { label: "Run Now", onSelect: () => void run(j.id) },
                        { label: "Edit", onSelect: () => setEditing(j) },
                        {
                          label: "Remove",
                          danger: true,
                          onSelect: () =>
                            setConfirm({
                              title: "Remove Backup Job",
                              name: j.id,
                              action: "Remove Job",
                              body: (
                                <p>
                                  Proxmox stops running {j.id}. Backups it made
                                  stay on {j.storage}.
                                </p>
                              ),
                              run: async (typed) => {
                                await api(`${base}/${j.id}`, "DELETE", {
                                  confirm: typed,
                                });
                                await load();
                              },
                            }),
                        },
                      ]}
                    />
                  </td>
                </tr>
              ))}
              {data?.length === 0 && (
                <tr>
                  <td colSpan={5} className="muted">
                    No backup jobs.
                  </td>
                </tr>
              )}
            </tbody>
          </table>
        </div>
      </Panel>
      {editing && (
        <BackupJobForm
          base={base}
          job={editing === "new" ? null : editing}
          inventory={inventory}
          onClose={() => setEditing(null)}
          onSaved={() => {
            setEditing(null);
            void load();
          }}
        />
      )}
      {confirm && (
        <TypedConfirm
          {...confirm}
          onConfirm={confirm.run}
          onClose={() => setConfirm(null)}
        >
          {confirm.body}
        </TypedConfirm>
      )}
      {job && <JobDialog id={job} onClose={() => setJob("")} />}
    </>
  );
}

const ids = (s: string) =>
  s
    .split(/[\s,]+/)
    .map((x) => Number(x))
    .filter((n) => Number.isInteger(n) && n > 0);

function BackupJobForm({
  base,
  job,
  inventory,
  onClose,
  onSaved,
}: {
  base: string;
  job: BackupJob | null;
  inventory: Inventory;
  onClose: () => void;
  onSaved: () => void;
}) {
  const storages = [
    ...new Set(
      inventory.storage
        .filter((s) => s.content.split(",").includes("backup"))
        .map((s) => s.name),
    ),
  ];
  const [form, setForm] = useState({
      id: job?.id ?? "",
      enabled: job?.enabled ?? true,
      schedule: job?.schedule ?? "02:00",
      storage: job?.storage ?? storages[0] ?? "",
      mode: job?.mode || "snapshot",
      compress: job?.compress || "zstd",
      pick: job?.all ? "all" : job?.pool ? "pool" : "guests",
      vmids: job?.vmids.join(", ") ?? "",
      exclude: job?.exclude.join(", ") ?? "",
      pool: job?.pool ?? "",
      node: job?.node ?? "",
      retention: job?.retention ?? "keep-last=3",
      notesTemplate: job?.notesTemplate ?? "{{guestname}}",
      comment: job?.comment ?? "",
    }),
    [error, setError] = useState(""),
    [remove, setRemove] = useState<string[]>([]);
  const other = Object.entries(job?.other ?? {});
  const set = (p: Partial<typeof form>) => setForm({ ...form, ...p });
  async function submit(e: FormEvent) {
    e.preventDefault();
    const body = {
      removeOptions: remove,
      id: form.id,
      enabled: form.enabled,
      schedule: form.schedule,
      storage: form.storage,
      mode: form.mode,
      compress: form.compress,
      all: form.pick === "all",
      vmids: form.pick === "guests" ? ids(form.vmids) : [],
      exclude: form.pick === "all" ? ids(form.exclude) : [],
      pool: form.pick === "pool" ? form.pool : "",
      node: form.node,
      retention: form.retention,
      notesTemplate: form.notesTemplate,
      comment: form.comment,
    };
    try {
      if (job) await api(`${base}/${job.id}`, "PUT", body);
      else await api(base, "POST", body);
      onSaved();
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <Modal
      title={job ? `Edit ${job.id}` : "Add Backup Job"}
      onClose={onClose}
      wide
    >
      <form onSubmit={submit} className="px-form">
        {!job && (
          <Field label="Job ID">
            <input
              value={form.id}
              placeholder="nightly"
              onChange={(e) => set({ id: e.target.value })}
            />
          </Field>
        )}
        <Field label="Schedule">
          <input
            value={form.schedule}
            placeholder="02:00 or sat 03:30"
            onChange={(e) => set({ schedule: e.target.value })}
          />
        </Field>
        <Field label="Guests">
          <select
            value={form.pick}
            onChange={(e) => set({ pick: e.target.value })}
          >
            <option value="guests">Chosen Guests</option>
            <option value="pool">A Pool</option>
            <option value="all">All Guests</option>
          </select>
        </Field>
        {form.pick === "guests" && (
          <Field label="Guest IDs">
            <input
              value={form.vmids}
              placeholder="100, 101"
              onChange={(e) => set({ vmids: e.target.value })}
            />
          </Field>
        )}
        {form.pick === "pool" && (
          <Field label="Pool">
            <input
              value={form.pool}
              onChange={(e) => set({ pool: e.target.value })}
            />
          </Field>
        )}
        {form.pick === "all" && (
          <Field label="Except Guest IDs">
            <input
              value={form.exclude}
              onChange={(e) => set({ exclude: e.target.value })}
            />
          </Field>
        )}
        <Field label="Node">
          <select
            value={form.node}
            onChange={(e) => set({ node: e.target.value })}
          >
            <option value="">Every Node</option>
            {inventory.nodes.map((n) => (
              <option key={n.name}>{n.name}</option>
            ))}
          </select>
        </Field>
        <Field label="Storage">
          <select
            value={form.storage}
            onChange={(e) => set({ storage: e.target.value })}
          >
            {storages.map((s) => (
              <option key={s}>{s}</option>
            ))}
          </select>
        </Field>
        <Field label="Mode">
          <select
            value={form.mode}
            onChange={(e) => set({ mode: e.target.value })}
          >
            <option value="snapshot">Snapshot</option>
            <option value="suspend">Suspend</option>
            <option value="stop">Stop</option>
          </select>
        </Field>
        <Field label="Compression">
          <select
            value={form.compress}
            onChange={(e) => set({ compress: e.target.value })}
          >
            <option value="zstd">Zstandard</option>
            <option value="lzo">LZO</option>
            <option value="gzip">Gzip</option>
            <option value="0">None</option>
          </select>
        </Field>
        <Field label="Retention">
          <input
            value={form.retention}
            placeholder="keep-last=3,keep-daily=7"
            onChange={(e) => set({ retention: e.target.value })}
          />
        </Field>
        <Field label="Notes Template">
          <input
            value={form.notesTemplate}
            onChange={(e) => set({ notesTemplate: e.target.value })}
          />
        </Field>
        <Field label="Comment">
          <input
            value={form.comment}
            onChange={(e) => set({ comment: e.target.value })}
          />
        </Field>
        <label className="check">
          <input
            type="checkbox"
            checked={form.enabled}
            onChange={(e) => set({ enabled: e.target.checked })}
          />
          Enabled
        </label>
        {other.length > 0 && (
          <fieldset className="px-checks">
            <legend>Other Options</legend>
            <p>
              Set in Proxmox and kept when you save. Tick an option to remove
              it.
            </p>
            {other.map(([k, v]) => (
              <label key={k} className="check">
                <input
                  type="checkbox"
                  checked={remove.includes(k)}
                  onChange={(e) =>
                    setRemove(
                      e.target.checked
                        ? [...remove, k]
                        : remove.filter((x) => x !== k),
                    )
                  }
                />
                Remove {k}: {v}
              </label>
            ))}
          </fieldset>
        )}
        {job?.script && (
          <p>
            Hook script {job.script} runs as root on the node with every backup.
            It is shown here only; change it in Proxmox.
          </p>
        )}
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button type="submit" className="primary">
            {job ? "Save Job" : "Add Job"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

const criticalServices = [
  "pveproxy",
  "pvedaemon",
  "pve-cluster",
  "corosync",
  "sshd",
  "ssh",
  "networking",
  "pve-firewall",
  "proxmox-firewall",
  "pve-ha-lrm",
  "pve-ha-crm",
];

function NodesAdmin({ cluster, inventory }: Props) {
  const nodes = inventory.nodes.map((n) => n.name);
  const [node, setNode] = useState(nodes[0] ?? "");
  const base = `/proxmox/${cluster}/nodes/${node}`;
  const updates = useLoad<NodeUpdates>(`${base}/apt`),
    services = useLoad<NodeService[]>(`${base}/services`),
    disks = useLoad<NodeDisks>(`${base}/disks`),
    certs = useLoad<NodeCertificate[]>(`${base}/certificates`),
    system = useLoad<NodeSystem>(`${base}/system`);
  const [confirm, setConfirm] = useState<ConfirmState>(null),
    [job, setJob] = useState(""),
    [error, setError] = useState(""),
    [note, setNote] = useState(""),
    [log, setLog] = useState<string[] | null>(null),
    [smart, setSmart] = useState<{ disk: string; text: string } | null>(null),
    [uploading, setUploading] = useState(false),
    [power, setPower] = useState<"reboot" | "shutdown" | null>(null),
    [withoutCapture, setWithoutCapture] = useState(false);
  const running = inventory.guests.filter(
    (g) => g.node === node && g.status === "running",
  ).length;
  async function act(fn: () => Promise<unknown>, done: string) {
    try {
      await fn();
      setNote(done);
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  function service(s: NodeService, action: string) {
    const go = (typed: string) =>
      api(`${base}/services/${s.name}/${action}`, "POST", {
        confirm: typed,
      }).then(() => services.load());
    if (criticalServices.includes(s.name) && action !== "reload") {
      setConfirm({
        title: `${action[0].toUpperCase()}${action.slice(1)} ${s.name}`,
        name: node,
        action: "Continue",
        body: (
          <p>
            {s.name} carries the node&apos;s management or the cluster. Doing
            this can cut {node} off until it is back.
          </p>
        ),
        run: go,
      });
    } else void act(() => go(""), `${s.name}: ${action} sent`);
  }
  return (
    <>
      <div className="px-filters">
        <NodePicker nodes={nodes} node={node} onChange={setNode} />
      </div>
      <ErrorBox error={error} />
      {note && <p className="px-note">{note}</p>}
      <Panel
        title="Updates"
        flush
        meta={
          updates.data?.rebootRequired
            ? "A reboot is needed after these"
            : undefined
        }
        action={
          <div className="form-actions">
            <button
              type="button"
              onClick={() =>
                void act(
                  () => api(`${base}/apt/refresh`, "POST"),
                  "Package lists are being refreshed",
                )
              }
            >
              Refresh
            </button>
            <label className="check">
              <input
                type="checkbox"
                checked={withoutCapture}
                onChange={(e) => setWithoutCapture(e.target.checked)}
              />
              Upgrade Without a Capture
            </label>
            <button
              type="button"
              className="primary"
              disabled={!updates.data?.packages.length}
              onClick={() =>
                setConfirm({
                  title: `Upgrade ${node}`,
                  name: node,
                  action: "Upgrade",
                  body: (
                    <>
                      <p>
                        The node&apos;s agent captures the host&apos;s
                        configuration, checks a dry run (no Proxmox package
                        removed, no Debian release change), then upgrades in a
                        unit that keeps running if the agent restarts. Guests
                        keep running; plan a reboot afterwards if one is needed.
                      </p>
                      {withoutCapture && (
                        <p>
                          It goes ahead even if the capture fails, as you chose.
                        </p>
                      )}
                    </>
                  ),
                  run: async (typed) => {
                    const j = await api<Job>(`${base}/apt/upgrade`, "POST", {
                      confirm: typed,
                      withoutCapture,
                    });
                    setJob(j.id);
                  },
                })
              }
            >
              Upgrade
            </button>
          </div>
        }
      >
        <ErrorBox error={updates.error} />
        <div className="table-scroll" tabIndex={0}>
          <table aria-label={`Updates for ${node}`}>
            <thead>
              <tr>
                <th>Package</th>
                <th>Version</th>
              </tr>
            </thead>
            <tbody>
              {updates.data?.packages.map((p) => (
                <tr key={p.package}>
                  <td>
                    <strong>{p.package}</strong>
                    {p.origin && <small>{p.origin}</small>}
                  </td>
                  <td className="px-wrap">
                    {p.old} to {p.new}
                  </td>
                </tr>
              ))}
              {updates.data?.packages.length === 0 && (
                <tr>
                  <td colSpan={2} className="muted">
                    Up to date.
                  </td>
                </tr>
              )}
            </tbody>
          </table>
        </div>
      </Panel>
      <Panel title="Services" flush>
        <ErrorBox error={services.error} />
        <div className="table-scroll" tabIndex={0}>
          <table aria-label={`Services on ${node}`}>
            <thead>
              <tr>
                <th>Service</th>
                <th>State</th>
                <th aria-label="Actions" />
              </tr>
            </thead>
            <tbody>
              {services.data?.map((s) => (
                <tr key={s.name}>
                  <td>
                    <strong>{s.name}</strong>
                    <small>{s.description}</small>
                  </td>
                  <td>
                    <Status tone={s.state === "running" ? "good" : "neutral"}>
                      {s.state || s.active}
                    </Status>
                  </td>
                  <td className="row-actions">
                    <RowMenu
                      label={`${s.name}`}
                      actions={["start", "stop", "restart", "reload"].map(
                        (a) => ({
                          label: a[0].toUpperCase() + a.slice(1),
                          danger: a === "stop",
                          onSelect: () => service(s, a),
                        }),
                      )}
                    />
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </Panel>
      <Panel
        title="System Log"
        action={
          <button
            type="button"
            onClick={() =>
              void act(async () => {
                const lines = await api<{ t: string }[]>(`${base}/syslog`);
                setLog(lines.map((l) => l.t));
              }, "")
            }
          >
            Read Log
          </button>
        }
      >
        {log ? (
          <pre className="px-log">{log.join("\n") || "Empty."}</pre>
        ) : (
          <p className="muted">
            The last 500 lines of the node&apos;s journal.
          </p>
        )}
      </Panel>
      <Panel title="Disks" flush>
        <ErrorBox error={disks.error} />
        <div className="table-scroll" tabIndex={0}>
          <table aria-label={`Disks of ${node}`}>
            <thead>
              <tr>
                <th>Disk</th>
                <th>Size</th>
                <th>Health</th>
                <th aria-label="Actions" />
              </tr>
            </thead>
            <tbody>
              {disks.data?.disks.map((d) => (
                <tr key={d.path}>
                  <td>
                    <strong>{d.path}</strong>
                    <small className="px-wrap">
                      {d.model} · {d.type}
                      {d.used ? ` · ${d.used}` : ""}
                    </small>
                  </td>
                  <td>{bytes(d.size)}</td>
                  <td>
                    <Status
                      tone={
                        d.health === "PASSED" || d.health === "OK"
                          ? "good"
                          : "warn"
                      }
                    >
                      {d.health || "Unknown"}
                    </Status>
                    {d.wear && <small>Wear {d.wear}</small>}
                  </td>
                  <td>
                    <button
                      type="button"
                      onClick={() =>
                        void act(async () => {
                          const s = await api<{ text: string; health: string }>(
                            `${base}/disks/smart?disk=${encodeURIComponent(d.path)}`,
                          );
                          setSmart({ disk: d.path, text: s.text || s.health });
                        }, "")
                      }
                    >
                      SMART
                    </button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
        {disks.data && (
          <p className="px-note">
            {disks.data.zfs.length} ZFS pools, {disks.data.lvm.length} LVM
            volume groups, {disks.data.lvmThin.length} LVM-thin pools.
          </p>
        )}
      </Panel>
      <Panel
        title="Certificates"
        flush
        action={
          <div className="form-actions">
            <button type="button" onClick={() => setUploading(true)}>
              Upload Certificate
            </button>
            <button
              type="button"
              onClick={() =>
                void act(
                  () => api(`${base}/certificates/acme`, "POST"),
                  "Ordering a certificate with ACME",
                )
              }
            >
              Order with ACME
            </button>
          </div>
        }
      >
        <ErrorBox error={certs.error} />
        <div className="table-scroll" tabIndex={0}>
          <table aria-label={`Certificates of ${node}`}>
            <thead>
              <tr>
                <th>Certificate</th>
                <th>Expires</th>
              </tr>
            </thead>
            <tbody>
              {certs.data?.map((c) => (
                <tr key={c.file}>
                  <td>
                    <strong className="px-wrap">{c.subject}</strong>
                    <small className="px-wrap">
                      {c.file} · {c.issuer}
                    </small>
                  </td>
                  <td>
                    {c.notAfter ? formatDate(c.notAfter * 1000) : "Unknown"}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </Panel>
      {system.data && (
        <SystemForm
          key={node}
          base={base}
          system={system.data}
          onSaved={() => setNote("DNS and time saved")}
        />
      )}
      <Panel title="Power">
        <p>
          {running > 0
            ? `${running} ${running === 1 ? "guest runs" : "guests run"} on ${node}. Plan a reboot under Start Order to stop and start them in order, or force it here with a reason.`
            : `No guests run on ${node}.`}
        </p>
        <div className="form-actions">
          <button
            type="button"
            className="danger"
            onClick={() => setPower("reboot")}
          >
            Reboot
          </button>
          <button
            type="button"
            className="danger"
            onClick={() => setPower("shutdown")}
          >
            Shut Down
          </button>
        </div>
      </Panel>
      <Panel title="Identity">
        <p>
          Before running anything as root, WeManageIt checks the agent set for{" "}
          {node} runs on it, and pins the node&apos;s machine ID. After
          reinstalling the node, forget the pinned identity.
        </p>
        <div className="form-actions">
          <button
            type="button"
            onClick={() =>
              setConfirm({
                title: `Forget Identity of ${node}`,
                name: node,
                action: "Forget Identity",
                body: (
                  <p>The next command on {node} pins its machine ID again.</p>
                ),
                run: async (typed) => {
                  await api(`${base}/identity`, "DELETE", { confirm: typed });
                  setNote(`The identity of ${node} is checked again next time`);
                },
              })
            }
          >
            Forget Identity
          </button>
        </div>
      </Panel>
      {power && (
        <PowerDialog
          base={base}
          node={node}
          action={power}
          running={running}
          onClose={() => setPower(null)}
          onDone={() => {
            setPower(null);
            setNote(
              `${power === "reboot" ? "Reboot" : "Shutdown"} sent to ${node}`,
            );
          }}
        />
      )}
      {uploading && (
        <CertificateDialog
          base={base}
          node={node}
          onClose={() => setUploading(false)}
          onDone={() => {
            setUploading(false);
            void certs.load();
          }}
        />
      )}
      {smart && (
        <Modal
          title={`SMART for ${smart.disk}`}
          onClose={() => setSmart(null)}
          wide
        >
          <pre className="px-log">{smart.text || "No SMART data."}</pre>
        </Modal>
      )}
      {confirm && (
        <TypedConfirm
          {...confirm}
          onConfirm={confirm.run}
          onClose={() => setConfirm(null)}
        >
          {confirm.body}
        </TypedConfirm>
      )}
      {job && <JobDialog id={job} onClose={() => setJob("")} />}
    </>
  );
}

function SystemForm({
  base,
  system,
  onSaved,
}: {
  base: string;
  system: NodeSystem;
  onSaved: () => void;
}) {
  const [form, setForm] = useState({
      search: system.search,
      dns: system.dns.join(", "),
      timezone: system.timezone,
    }),
    [error, setError] = useState("");
  async function submit(e: FormEvent) {
    e.preventDefault();
    try {
      await api(`${base}/system`, "PUT", {
        search: form.search,
        dns: form.dns.split(/[\s,]+/).filter(Boolean),
        timezone: form.timezone,
      });
      setError("");
      onSaved();
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <Panel
      title="DNS and Time"
      meta={system.time ? formatDateTime(system.time * 1000) : undefined}
    >
      <form onSubmit={submit} className="px-form">
        <Field label="Search Domain">
          <input
            value={form.search}
            onChange={(e) => setForm({ ...form, search: e.target.value })}
          />
        </Field>
        <Field label="DNS Servers">
          <input
            value={form.dns}
            placeholder="10.0.0.1, 10.0.0.2"
            onChange={(e) => setForm({ ...form, dns: e.target.value })}
          />
        </Field>
        <Field label="Time Zone">
          <input
            value={form.timezone}
            placeholder="Europe/Amsterdam"
            onChange={(e) => setForm({ ...form, timezone: e.target.value })}
          />
        </Field>
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="submit">Save</button>
        </div>
      </form>
    </Panel>
  );
}

function PowerDialog({
  base,
  node,
  action,
  running,
  onClose,
  onDone,
}: {
  base: string;
  node: string;
  action: "reboot" | "shutdown";
  running: number;
  onClose: () => void;
  onDone: () => void;
}) {
  const [typed, setTyped] = useState(""),
    [reason, setReason] = useState(""),
    [error, setError] = useState("");
  async function submit(e: FormEvent) {
    e.preventDefault();
    try {
      await api(`${base}/power`, "POST", {
        action,
        confirm: typed.trim(),
        force: running > 0,
        reason,
      });
      onDone();
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <Modal
      title={action === "reboot" ? `Reboot ${node}` : `Shut Down ${node}`}
      onClose={onClose}
    >
      <form onSubmit={submit}>
        {running > 0 && (
          <>
            <p>
              {running} {running === 1 ? "guest runs" : "guests run"} on {node}.
              They stop without the order and checks Start Order gives them.
            </p>
            <Field label="Reason">
              <input
                value={reason}
                onChange={(e) => setReason(e.target.value)}
              />
            </Field>
          </>
        )}
        <Field label={`Type ${node} to confirm`}>
          <input
            value={typed}
            autoComplete="off"
            onChange={(e) => setTyped(e.target.value)}
          />
        </Field>
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button
            type="submit"
            className="danger"
            disabled={
              typed.trim() !== node ||
              (running > 0 && reason.trim().length < 10)
            }
          >
            {action === "reboot" ? "Reboot" : "Shut Down"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

function CertificateDialog({
  base,
  node,
  onClose,
  onDone,
}: {
  base: string;
  node: string;
  onClose: () => void;
  onDone: () => void;
}) {
  const [form, setForm] = useState({ certificates: "", key: "", confirm: "" }),
    [error, setError] = useState("");
  async function submit(e: FormEvent) {
    e.preventDefault();
    try {
      await api(`${base}/certificates/custom`, "POST", form);
      onDone();
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <Modal title={`Upload Certificate for ${node}`} onClose={onClose} wide>
      <form onSubmit={submit} className="px-form">
        <p>
          The key goes to Proxmox and is not kept in WeManageIt. The web
          interface restarts with the new certificate.
        </p>
        <Field label="Certificate Chain (PEM)">
          <textarea
            rows={6}
            value={form.certificates}
            onChange={(e) => setForm({ ...form, certificates: e.target.value })}
          />
        </Field>
        <Field label="Private Key (PEM)">
          <textarea
            rows={4}
            value={form.key}
            autoComplete="off"
            onChange={(e) => setForm({ ...form, key: e.target.value })}
          />
        </Field>
        <Field label={`Type ${node} to confirm`}>
          <input
            value={form.confirm}
            autoComplete="off"
            onChange={(e) => setForm({ ...form, confirm: e.target.value })}
          />
        </Field>
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button
            type="submit"
            className="primary"
            disabled={form.confirm.trim() !== node}
          >
            Upload
          </button>
        </div>
      </form>
    </Modal>
  );
}

const clusterKinds: Record<
  string,
  { title: string; list: keyof ClusterAdmin; key: string }
> = {
  "ha-group": { title: "HA Groups", list: "haGroups", key: "group" },
  "ha-resource": { title: "HA Resources", list: "haResources", key: "sid" },
  replication: { title: "Replication Jobs", list: "replication", key: "id" },
  pool: { title: "Pools", list: "pools", key: "poolid" },
};

function ClusterSection({ cluster, inventory }: Props) {
  const base = `/proxmox/${cluster}/cluster-admin`;
  const { data, error, load } = useLoad<ClusterAdmin>(base);
  const [adding, setAdding] = useState(""),
    [confirm, setConfirm] = useState<ConfirmState>(null);
  if (!data) return <ErrorBox error={error} />;
  return (
    <>
      {Object.entries(clusterKinds).map(([kind, k]) => {
        const items = data[k.list] as Record<string, unknown>[];
        return (
          <Panel
            key={kind}
            title={k.title}
            flush
            action={
              <button type="button" onClick={() => setAdding(kind)}>
                Add
              </button>
            }
          >
            <div className="table-scroll" tabIndex={0}>
              <table aria-label={k.title}>
                <tbody>
                  {items.map((it) => {
                    const name = text(it[k.key]);
                    return (
                      <tr key={name}>
                        <td>
                          <strong>{name}</strong>
                          <small className="px-wrap">
                            {[
                              it.nodes,
                              it.state,
                              it.group,
                              it.target,
                              it.schedule,
                              it.comment,
                            ]
                              .map(text)
                              .filter(Boolean)
                              .join(" · ")}
                          </small>
                        </td>
                        <td className="row-actions">
                          <RowMenu
                            label={`${name}`}
                            actions={[
                              {
                                label: "Remove",
                                danger: true,
                                onSelect: () =>
                                  setConfirm({
                                    title: `Remove ${name}`,
                                    name,
                                    action: "Remove",
                                    body: (
                                      <p>{name} is removed from the cluster.</p>
                                    ),
                                    run: async (typed) => {
                                      await api(
                                        `${base}/${kind}/${encodeURIComponent(name)}`,
                                        "DELETE",
                                        {
                                          confirm: typed,
                                        },
                                      );
                                      await load();
                                    },
                                  }),
                              },
                            ]}
                          />
                        </td>
                      </tr>
                    );
                  })}
                  {items.length === 0 && (
                    <tr>
                      <td className="muted">None.</td>
                    </tr>
                  )}
                </tbody>
              </table>
            </div>
          </Panel>
        );
      })}
      <Panel title="Resource Mappings">
        <ul className="px-list">
          {data.mappings.map((m, i) => (
            <li key={i} className="px-wrap">
              {text(m.type)} {text(m.id)} {text(m.description)}
            </li>
          ))}
          {data.mappings.length === 0 && <li className="muted">None.</li>}
        </ul>
      </Panel>
      <OptionsForm base={base} options={data.options} onSaved={load} />
      <Panel title="Join Information">
        <dl className="px-facts">
          {Object.entries(data.join).map(([k, v]) => (
            <div key={k}>
              <dt>{k}</dt>
              <dd className="px-wrap">{text(v) || JSON.stringify(v)}</dd>
            </div>
          ))}
        </dl>
      </Panel>
      {adding && (
        <ClusterItemDialog
          base={base}
          kind={adding}
          inventory={inventory}
          onClose={() => setAdding("")}
          onDone={() => {
            setAdding("");
            void load();
          }}
        />
      )}
      {confirm && (
        <TypedConfirm
          {...confirm}
          onConfirm={confirm.run}
          onClose={() => setConfirm(null)}
        >
          {confirm.body}
        </TypedConfirm>
      )}
    </>
  );
}

function ClusterItemDialog({
  base,
  kind,
  inventory,
  onClose,
  onDone,
}: {
  base: string;
  kind: string;
  inventory: Inventory;
  onClose: () => void;
  onDone: () => void;
}) {
  const [form, setForm] = useState({
      name: "",
      nodes: "",
      group: "",
      state: "started",
      target: inventory.nodes[0]?.name ?? "",
      schedule: "*/15",
      rate: "",
      comment: "",
    }),
    [error, setError] = useState("");
  const set = (p: Partial<typeof form>) => setForm({ ...form, ...p });
  async function submit(e: FormEvent) {
    e.preventDefault();
    try {
      await api(`${base}/${kind}`, "POST", {
        ...form,
        nodes: form.nodes.split(/[\s,]+/).filter(Boolean),
      });
      onDone();
    } catch (err) {
      setError(message(err));
    }
  }
  const label: Record<string, string> = {
    "ha-group": "Group Name",
    "ha-resource": "Resource (vm:100 or ct:101)",
    replication: "Job ID (100-0)",
    pool: "Pool Name",
  };
  return (
    <Modal title={`Add ${clusterKinds[kind].title}`} onClose={onClose}>
      <form onSubmit={submit} className="px-form">
        <Field label={label[kind]}>
          <input
            value={form.name}
            onChange={(e) => set({ name: e.target.value })}
          />
        </Field>
        {kind === "ha-group" && (
          <Field label="Nodes">
            <input
              value={form.nodes}
              placeholder={inventory.nodes.map((n) => n.name).join(", ")}
              onChange={(e) => set({ nodes: e.target.value })}
            />
          </Field>
        )}
        {kind === "ha-resource" && (
          <>
            <Field label="Group">
              <input
                value={form.group}
                onChange={(e) => set({ group: e.target.value })}
              />
            </Field>
            <Field label="State">
              <select
                value={form.state}
                onChange={(e) => set({ state: e.target.value })}
              >
                <option value="started">Started</option>
                <option value="stopped">Stopped</option>
                <option value="ignored">Ignored</option>
              </select>
            </Field>
          </>
        )}
        {kind === "replication" && (
          <>
            <Field label="Target Node">
              <select
                value={form.target}
                onChange={(e) => set({ target: e.target.value })}
              >
                {inventory.nodes.map((n) => (
                  <option key={n.name}>{n.name}</option>
                ))}
              </select>
            </Field>
            <Field label="Schedule">
              <input
                value={form.schedule}
                onChange={(e) => set({ schedule: e.target.value })}
              />
            </Field>
            <Field label="Rate Limit (MB/s)">
              <input
                value={form.rate}
                onChange={(e) => set({ rate: e.target.value })}
              />
            </Field>
          </>
        )}
        <Field label="Comment">
          <input
            value={form.comment}
            onChange={(e) => set({ comment: e.target.value })}
          />
        </Field>
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button type="submit" className="primary">
            Add
          </button>
        </div>
      </form>
    </Modal>
  );
}

function OptionsForm({
  base,
  options,
  onSaved,
}: {
  base: string;
  options: Record<string, unknown>;
  onSaved: () => void;
}) {
  const [values, setValues] = useState<Record<string, string>>(
      Object.fromEntries(Object.entries(options).map(([k, v]) => [k, text(v)])),
    ),
    [error, setError] = useState(""),
    [saved, setSaved] = useState(false),
    [confirmName, setConfirmName] = useState("");
  const insecure = (values.migration ?? "").includes("insecure");
  async function submit(e: FormEvent) {
    e.preventDefault();
    try {
      await api(`${base}/options`, "PUT", {
        ...values,
        ...(insecure ? { confirm: confirmName } : {}),
      });
      setSaved(true);
      setError("");
      onSaved();
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <Panel title="Datacenter Options">
      <form onSubmit={submit} className="px-form">
        <SettingScope
          scope="instance"
          detail="for this cluster"
          changed={Object.keys(values).some(
            (k) => values[k] !== text(options[k]),
          )}
        />
        {Object.keys(values).map((k) => (
          <Field key={k} label={k}>
            <input
              value={values[k]}
              onChange={(e) => setValues({ ...values, [k]: e.target.value })}
            />
          </Field>
        ))}
        <p>
          Each value is checked before it goes to Proxmox; an empty value
          removes the option. Proxy credentials are never shown here.
        </p>
        {insecure && (
          <Field label="Type the Cluster Name to Allow Insecure Migration">
            <input
              value={confirmName}
              onChange={(e) => setConfirmName(e.target.value)}
            />
          </Field>
        )}
        {saved && <p className="px-note">Saved.</p>}
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="submit">Save Options</button>
        </div>
      </form>
    </Panel>
  );
}

function AccessSection({ cluster }: Props) {
  const base = `/proxmox/${cluster}`;
  const { data, error, load } = useLoad<Access>(`${base}/access`);
  const [confirm, setConfirm] = useState<ConfirmState>(null),
    [creating, setCreating] = useState(""),
    [granting, setGranting] = useState(false),
    [secret, setSecret] = useState<{ id: string; secret: string } | null>(null),
    [rotated, setRotated] = useState<string[] | null>(null);
  if (!data) return <ErrorBox error={error} />;
  const flagged = data.tokens.filter((t) => t.flags.length > 0).length;
  function revoke(t: AccessToken) {
    setConfirm({
      title: "Revoke Token",
      name: t.id,
      action: "Revoke",
      body: <p>Anything using {t.id} stops working at once.</p>,
      run: async (typed) => {
        await api(
          `${base}/access/users/${encodeURIComponent(t.user)}/tokens/${encodeURIComponent(t.name)}`,
          "DELETE",
          {
            confirm: typed,
          },
        );
        await load();
      },
    });
  }
  return (
    <>
      <Panel
        title="API Tokens"
        flush
        meta={`${data.tokens.length} tokens, ${flagged} flagged`}
        action={
          <button
            type="button"
            onClick={() =>
              setConfirm({
                title: "Rotate WeManageIt's Token",
                name: data.own,
                action: "Rotate Token",
                body: (
                  <p>
                    WeManageIt makes a new token for the same user, copies the
                    old token&apos;s permissions, checks the new one, switches
                    to it and removes the old one. Nothing changes if the check
                    fails.
                  </p>
                ),
                run: async (typed) => {
                  const r = await api<{ steps: string[]; warning?: string }>(
                    `${base}/rotate-token`,
                    "POST",
                    {
                      confirm: typed,
                    },
                  );
                  setRotated(r.warning ? [...r.steps, r.warning] : r.steps);
                  await load();
                },
              })
            }
          >
            Rotate Token
          </button>
        }
      >
        <p className="px-note">
          WeManageIt uses {data.own}
          {data.rotatedAt
            ? `, last rotated ${formatDate(data.rotatedAt)}`
            : ", not rotated yet"}
          . Proxmox does not report when a token was last used.
        </p>
        {rotated && (
          <ul className="px-list">
            {rotated.map((s) => (
              <li key={s}>{s}</li>
            ))}
          </ul>
        )}
        <div className="table-scroll" tabIndex={0}>
          <table aria-label="API tokens">
            <thead>
              <tr>
                <th>Token</th>
                <th>Expires</th>
                <th>Flags</th>
                <th aria-label="Actions" />
              </tr>
            </thead>
            <tbody>
              {data.tokens.map((t) => (
                <tr key={t.id}>
                  <td>
                    <strong className="px-wrap">{t.id}</strong>
                    <small>
                      {t.own ? "WeManageIt's token · " : ""}
                      {t.privsep ? "Own permissions" : "User's permissions"}
                    </small>
                  </td>
                  <td>{t.expire ? formatDate(t.expire * 1000) : "Never"}</td>
                  <td>
                    {t.flags.map((f) => (
                      <Badge key={f} tone="warn">
                        {tokenFlagLabels[f] ?? f}
                      </Badge>
                    ))}
                  </td>
                  <td className="row-actions">
                    {!t.own && (
                      <RowMenu
                        label={`${t.id}`}
                        actions={[
                          {
                            label: "Revoke",
                            danger: true,
                            onSelect: () => revoke(t),
                          },
                        ]}
                      />
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </Panel>
      <Panel title="Users" flush>
        <div className="table-scroll" tabIndex={0}>
          <table aria-label="Users">
            <thead>
              <tr>
                <th>User</th>
                <th>Two-Factor</th>
                <th aria-label="Actions" />
              </tr>
            </thead>
            <tbody>
              {data.users.map((u) => (
                <tr key={u.id}>
                  <td>
                    <strong className="px-wrap">{u.id}</strong>
                    <small className="px-wrap">
                      {u.enabled ? "Enabled" : "Disabled"}
                      {u.groups.length ? ` · ${u.groups.join(", ")}` : ""}
                      {u.email ? ` · ${u.email}` : ""}
                    </small>
                  </td>
                  <td>
                    {u.tfa.length ? (
                      u.tfa.join(", ")
                    ) : (
                      <Badge tone="warn">None</Badge>
                    )}
                  </td>
                  <td className="row-actions">
                    <RowMenu
                      label={`${u.id}`}
                      actions={[
                        {
                          label: "Create Token",
                          onSelect: () => setCreating(u.id),
                        },
                        {
                          label: "Remove",
                          danger: true,
                          onSelect: () =>
                            setConfirm({
                              title: "Remove User",
                              name: u.id,
                              action: "Remove User",
                              body: (
                                <p>
                                  {u.id} and its tokens are removed from
                                  Proxmox.
                                </p>
                              ),
                              run: async (typed) => {
                                await api(
                                  `${base}/access/users/${encodeURIComponent(u.id)}`,
                                  "DELETE",
                                  {
                                    confirm: typed,
                                  },
                                );
                                await load();
                              },
                            }),
                        },
                      ]}
                    />
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </Panel>
      <Panel
        title="Permissions"
        flush
        action={
          <button type="button" onClick={() => setGranting(true)}>
            Grant
          </button>
        }
      >
        <div className="table-scroll" tabIndex={0}>
          <table aria-label="Permissions">
            <thead>
              <tr>
                <th>Path</th>
                <th>Who</th>
                <th>Role</th>
                <th aria-label="Actions" />
              </tr>
            </thead>
            <tbody>
              {data.acl.map((a) => (
                <tr key={`${a.path} ${a.type} ${a.ugid} ${a.role}`}>
                  <td className="px-wrap">{a.path}</td>
                  <td className="px-wrap">
                    {a.ugid}
                    <small>{a.type}</small>
                  </td>
                  <td>{a.role}</td>
                  <td className="row-actions">
                    <RowMenu
                      label={`${a.ugid} on ${a.path}`}
                      actions={[
                        {
                          label: "Remove",
                          danger: true,
                          onSelect: () =>
                            setConfirm({
                              title: "Remove Permission",
                              name: a.ugid,
                              action: "Remove",
                              body: (
                                <p>
                                  {a.ugid} loses {a.role} on {a.path}.
                                </p>
                              ),
                              run: async (typed) => {
                                await api(`${base}/access/acl`, "POST", {
                                  ...a,
                                  remove: true,
                                  confirm: typed,
                                });
                                await load();
                              },
                            }),
                        },
                      ]}
                    />
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </Panel>
      <Panel title="Groups and Realms">
        <ul className="px-list">
          {data.groups.map((g) => (
            <li key={g.id} className="px-wrap">
              <strong>{g.id}</strong>: {g.users.join(", ") || "no members"}
            </li>
          ))}
          {data.realms.map((r) => (
            <li key={r.id} className="px-wrap">
              <strong>{r.id}</strong>: {r.type}
              {r.tfa ? `, two-factor ${r.tfa}` : ""}
            </li>
          ))}
        </ul>
      </Panel>
      {creating && (
        <TokenDialog
          base={base}
          user={creating}
          onClose={() => setCreating("")}
          onDone={(s) => {
            setCreating("");
            setSecret(s);
            void load();
          }}
        />
      )}
      {granting && (
        <GrantDialog
          base={base}
          roles={data.roles.map((r) => r.id)}
          onClose={() => setGranting(false)}
          onDone={() => {
            setGranting(false);
            void load();
          }}
        />
      )}
      {secret && (
        <Modal
          closeOnBackdrop={false}
          title="Token Created"
          onClose={() => setSecret(null)}
        >
          <p>
            Copy the secret now. It is shown once and WeManageIt does not keep
            it.
          </p>
          <dl className="px-facts">
            <div>
              <dt>Token</dt>
              <dd className="px-wrap">{secret.id}</dd>
            </div>
            <div>
              <dt>Secret</dt>
              <dd className="px-wrap">
                <code>{secret.secret}</code>
              </dd>
            </div>
          </dl>
          <div className="form-actions">
            <button type="button" onClick={() => setSecret(null)}>
              Done
            </button>
          </div>
        </Modal>
      )}
      {confirm && (
        <TypedConfirm
          {...confirm}
          onConfirm={confirm.run}
          onClose={() => setConfirm(null)}
        >
          {confirm.body}
        </TypedConfirm>
      )}
    </>
  );
}

function TokenDialog({
  base,
  user,
  onClose,
  onDone,
}: {
  base: string;
  user: string;
  onClose: () => void;
  onDone: (s: { id: string; secret: string }) => void;
}) {
  const [form, setForm] = useState({
      name: "",
      comment: "",
      expireDays: 90,
      privsep: true,
    }),
    [error, setError] = useState("");
  async function submit(e: FormEvent) {
    e.preventDefault();
    try {
      onDone(
        await api(
          `${base}/access/users/${encodeURIComponent(user)}/tokens`,
          "POST",
          form,
        ),
      );
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <Modal title={`Create Token for ${user}`} onClose={onClose}>
      <form onSubmit={submit} className="px-form">
        <Field label="Token Name">
          <input
            value={form.name}
            onChange={(e) => setForm({ ...form, name: e.target.value })}
          />
        </Field>
        <Field label="Expires in Days">
          <input
            type="number"
            min={0}
            max={3650}
            value={form.expireDays}
            onChange={(e) =>
              setForm({ ...form, expireDays: Number(e.target.value) })
            }
          />
        </Field>
        <Field label="Comment">
          <input
            value={form.comment}
            onChange={(e) => setForm({ ...form, comment: e.target.value })}
          />
        </Field>
        <label className="check">
          <input
            type="checkbox"
            checked={form.privsep}
            onChange={(e) => setForm({ ...form, privsep: e.target.checked })}
          />
          Separate permissions from the user
        </label>
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button type="submit" className="primary">
            Create Token
          </button>
        </div>
      </form>
    </Modal>
  );
}

function GrantDialog({
  base,
  roles,
  onClose,
  onDone,
}: {
  base: string;
  roles: string[];
  onClose: () => void;
  onDone: () => void;
}) {
  const [form, setForm] = useState({
      path: "/vms",
      type: "user",
      ugid: "",
      role: roles.includes("PVEAuditor") ? "PVEAuditor" : (roles[0] ?? ""),
      propagate: true,
      confirm: "",
    }),
    [error, setError] = useState("");
  const wide =
    form.path === "/" &&
    ["Administrator", "PVEAdmin", "PVESysAdmin"].includes(form.role);
  async function submit(e: FormEvent) {
    e.preventDefault();
    try {
      await api(`${base}/access/acl`, "POST", form);
      onDone();
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <Modal title="Grant Permission" onClose={onClose}>
      <form onSubmit={submit} className="px-form">
        <Field label="Path">
          <input
            value={form.path}
            onChange={(e) => setForm({ ...form, path: e.target.value })}
          />
        </Field>
        <Field label="For">
          <select
            value={form.type}
            onChange={(e) => setForm({ ...form, type: e.target.value })}
          >
            <option value="user">User</option>
            <option value="group">Group</option>
            <option value="token">Token</option>
          </select>
        </Field>
        <Field label="User, Group or Token">
          <input
            value={form.ugid}
            onChange={(e) => setForm({ ...form, ugid: e.target.value })}
          />
        </Field>
        <Field label="Role">
          <select
            value={form.role}
            onChange={(e) => setForm({ ...form, role: e.target.value })}
          >
            {roles.map((r) => (
              <option key={r}>{r}</option>
            ))}
          </select>
        </Field>
        <label className="check">
          <input
            type="checkbox"
            checked={form.propagate}
            onChange={(e) => setForm({ ...form, propagate: e.target.checked })}
          />
          Apply below this path too
        </label>
        {wide && (
          <Field
            label={`A wide role on /: type ${form.ugid || "the name"} to confirm`}
          >
            <input
              value={form.confirm}
              autoComplete="off"
              onChange={(e) => setForm({ ...form, confirm: e.target.value })}
            />
          </Field>
        )}
        <ErrorBox error={error} />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button
            type="submit"
            className="primary"
            disabled={wide && form.confirm.trim() !== form.ugid}
          >
            Grant
          </button>
        </div>
      </form>
    </Modal>
  );
}

function HostBackupsSection({ cluster, inventory }: Props) {
  const base = `/proxmox/${cluster}/host-backups`;
  const { data, error, load, setError } = useLoad<HostBackups>(base);
  const [job, setJob] = useState(""),
    [revealing, setRevealing] = useState<HostBackup | null>(null),
    [note, setNote] = useState("");
  async function capture(node: string) {
    try {
      const j = await api<Job>(`${base}/${node}`, "POST");
      setJob(j.id);
    } catch (e) {
      setError(message(e));
    }
  }
  async function drill(b: HostBackup) {
    try {
      const r = await api<{ ok: boolean; message: string }>(
        `${base}/${b.id}/drill`,
        "POST",
      );
      setNote(r.message);
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  async function runbook(b: HostBackup) {
    try {
      const draft = await api<Record<string, unknown>>(
        `${base}/${b.id}/runbook`,
      );
      await api("/runbooks", "POST", draft);
      setNote(`Runbook "${String(draft.name)}" created under Runbooks.`);
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <>
      <ErrorBox error={error} />
      {note && <p className="px-note">{note}</p>}
      {data && data.notCovered.length > 0 && (
        <p className="px-note">
          Not covered: {data.notCovered.join(", ")}. Set the Server whose agent
          runs on each under Provisioning, Settings.
        </p>
      )}
      <Panel
        title="Capture Now"
        action={
          <div className="form-actions">
            {inventory.nodes
              .filter((n) => !data?.notCovered.includes(n.name))
              .map((n) => (
                <button
                  key={n.name}
                  type="button"
                  onClick={() => void capture(n.name)}
                >
                  {n.name}
                </button>
              ))}
          </div>
        }
      >
        <p>
          Captures are encrypted and kept 30 per node. A Git copy, without
          secrets, is made when a repository is chosen under Settings.
        </p>
      </Panel>
      {data?.drift.map((d) => (
        <Panel key={d.node} title={`Drift on ${d.node}`}>
          <ul className="px-list">
            {d.changed.map((f) => (
              <li key={"c" + f} className="px-wrap">
                Changed {f}
              </li>
            ))}
            {d.added.map((f) => (
              <li key={"a" + f} className="px-wrap">
                Added {f}
              </li>
            ))}
            {d.removed.map((f) => (
              <li key={"r" + f} className="px-wrap">
                Removed {f}
              </li>
            ))}
          </ul>
        </Panel>
      ))}
      <Panel title="Captures" flush>
        <div className="table-scroll" tabIndex={0}>
          <table aria-label="Host configuration captures">
            <thead>
              <tr>
                <th>Node</th>
                <th>Taken</th>
                <th>Files</th>
                <th>Drill</th>
                <th aria-label="Actions" />
              </tr>
            </thead>
            <tbody>
              {data?.backups.map((b) => (
                <tr key={b.id}>
                  <td>
                    <strong>{b.node}</strong>
                    <small>{b.reason}</small>
                  </td>
                  <td>
                    <Ago at={b.takenAt} />
                    <small>
                      {b.gitSha
                        ? `Git ${b.gitSha.slice(0, 8)}`
                        : b.gitError
                          ? "Git copy failed"
                          : ""}
                    </small>
                  </td>
                  <td>
                    {b.files} files, {bytes(b.size)}
                    <small>{b.changed} changed</small>
                  </td>
                  <td>
                    {b.drillOk === null ? (
                      "Not drilled"
                    ) : (
                      <Status tone={b.drillOk ? "good" : "bad"}>
                        {b.drillOk ? "Passed" : "Failed"}
                      </Status>
                    )}
                  </td>
                  <td className="row-actions">
                    <RowMenu
                      label={`capture of ${b.node}`}
                      actions={[
                        {
                          label: "Show Files",
                          onSelect: () => setRevealing(b),
                        },
                        { label: "Run Drill", onSelect: () => void drill(b) },
                        {
                          label: "Create Rebuild Runbook",
                          onSelect: () => void runbook(b),
                        },
                      ]}
                    />
                  </td>
                </tr>
              ))}
              {data?.backups.length === 0 && (
                <tr>
                  <td colSpan={5} className="muted">
                    No captures yet.
                  </td>
                </tr>
              )}
            </tbody>
          </table>
        </div>
      </Panel>
      {revealing && (
        <RevealDialog
          base={base}
          backup={revealing}
          onClose={() => setRevealing(null)}
        />
      )}
      {job && (
        <JobDialog
          id={job}
          onClose={() => {
            setJob("");
            void load();
          }}
        />
      )}
    </>
  );
}

function RevealDialog({
  base,
  backup,
  onClose,
}: {
  base: string;
  backup: HostBackup;
  onClose: () => void;
}) {
  const [reason, setReason] = useState(""),
    [files, setFiles] = useState<string[] | null>(null),
    [file, setFile] = useState<{
      file: string;
      content: string;
      secret: boolean;
    } | null>(null),
    [error, setError] = useState("");
  async function open(name: string) {
    try {
      if (!name) {
        const r = await api<{ files: string[] }>(
          `${base}/${backup.id}/reveal`,
          "POST",
          { reason },
        );
        setFiles(r.files);
      } else {
        setFile(
          await api(`${base}/${backup.id}/reveal`, "POST", {
            reason,
            file: name,
          }),
        );
      }
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Modal title={`Files of ${backup.node}`} onClose={onClose} wide>
      {!files ? (
        <form
          onSubmit={(e) => {
            e.preventDefault();
            void open("");
          }}
        >
          <p>
            The capture holds secrets. Reading it needs a recent sign-in and a
            reason, and each file read is audited with the reason.
          </p>
          <Field label="Reason">
            <input value={reason} onChange={(e) => setReason(e.target.value)} />
          </Field>
          <ErrorBox error={error} />
          <div className="form-actions">
            <button type="button" onClick={onClose}>
              Cancel
            </button>
            <button
              type="submit"
              className="primary"
              disabled={reason.trim().length < 10}
            >
              Show Files
            </button>
          </div>
        </form>
      ) : (
        <>
          <ErrorBox error={error} />
          <div className="px-filters">
            <Field label="File">
              <select
                value={file?.file ?? ""}
                onChange={(e) => void open(e.target.value)}
              >
                <option value="">Choose a file</option>
                {files.map((f) => (
                  <option key={f}>{f}</option>
                ))}
              </select>
            </Field>
          </div>
          {file && (
            <>
              {file.secret && <Badge tone="warn">Secret</Badge>}
              <pre className="px-log">{file.content}</pre>
            </>
          )}
        </>
      )}
    </Modal>
  );
}

function NotificationsSection({ cluster, clusterName }: Props) {
  const base = `/proxmox/${cluster}/notifications`;
  const { data, error, load, setError } = useLoad<NotificationStatus>(base);
  const [kinds, setKinds] = useState<string[]>([
      "vzdump",
      "replication",
      "fencing",
      "package-updates",
    ]),
    [removing, setRemoving] = useState(false);
  useEffect(() => {
    if (data?.installed && data.kinds.length) setKinds(data.kinds);
  }, [data?.installed]);
  async function install() {
    try {
      await api(base, "POST", { kinds });
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  if (!data) return <ErrorBox error={error} />;
  return (
    <>
      <Panel
        title="Notification Webhook"
        meta={data.installed ? "Installed" : "Not installed"}
        action={
          data.installed ? (
            <button
              type="button"
              className="danger"
              onClick={() => setRemoving(true)}
            >
              Remove
            </button>
          ) : undefined
        }
      >
        <ErrorBox error={error} />
        {data.error && <p>The last install failed: {data.error}</p>}
        <p>
          Proxmox posts its notifications to Core with a secret WeManageIt keeps
          sealed. Warnings and errors become alerts.
        </p>
        <fieldset className="px-checks">
          <legend>Notification Types</legend>
          {data.available.map((k) => (
            <label key={k} className="check">
              <input
                type="checkbox"
                checked={kinds.includes(k)}
                onChange={(e) =>
                  setKinds(
                    e.target.checked
                      ? [...kinds, k]
                      : kinds.filter((x) => x !== k),
                  )
                }
              />
              {notificationKindLabels[k] ?? k}
            </label>
          ))}
        </fieldset>
        <div className="form-actions">
          <button
            type="button"
            className="primary"
            disabled={!kinds.length}
            onClick={() => void install()}
          >
            {data.installed ? "Update Webhook" : "Install Webhook"}
          </button>
        </div>
        <dl className="px-facts">
          <div>
            <dt>Last Delivery</dt>
            <dd>
              {data.deliveredAt ? <Ago at={data.deliveredAt} /> : "None yet"}
            </dd>
          </div>
          <div>
            <dt>Delivered</dt>
            <dd>{data.delivered}</dd>
          </div>
          <div>
            <dt>Refused</dt>
            <dd>{data.rejected}</dd>
          </div>
          <div>
            <dt>Unknown Types</dt>
            <dd>{data.unknown}</dd>
          </div>
        </dl>
      </Panel>
      <Panel title="Recent Notifications" flush>
        <div className="table-scroll" tabIndex={0}>
          <table aria-label="Recent Proxmox notifications">
            <thead>
              <tr>
                <th>Notification</th>
                <th>Severity</th>
                <th>Received</th>
              </tr>
            </thead>
            <tbody>
              {data.recent.map((n) => (
                <tr key={n.id}>
                  <td>
                    <strong className="px-wrap">{n.title}</strong>
                    <small className="px-wrap">
                      {notificationKindLabels[n.kind] ?? n.kind}
                      {n.known ? "" : " (unknown type)"}
                      {n.subject ? ` · ${n.subject}` : ""}
                    </small>
                  </td>
                  <td>
                    <Status
                      tone={
                        n.severity === "error"
                          ? "bad"
                          : n.severity === "warning"
                            ? "warn"
                            : "neutral"
                      }
                    >
                      {n.severity.charAt(0).toUpperCase() + n.severity.slice(1)}
                    </Status>
                  </td>
                  <td>
                    <Ago at={n.receivedAt} />
                  </td>
                </tr>
              ))}
              {data.recent.length === 0 && (
                <tr>
                  <td colSpan={3} className="muted">
                    No notifications yet.
                  </td>
                </tr>
              )}
            </tbody>
          </table>
        </div>
      </Panel>
      {removing && (
        <TypedConfirm
          title="Remove Notification Webhook"
          name={clusterName}
          action="Remove"
          onClose={() => setRemoving(false)}
          onConfirm={async (typed) => {
            await api(base, "DELETE", { confirm: typed });
            await load();
          }}
        >
          <p>The webhook target and matcher are removed from {clusterName}.</p>
        </TypedConfirm>
      )}
    </>
  );
}

function AdminSettingsSection({ cluster, inventory }: Props) {
  const path = `/proxmox/${cluster}/admin-settings`;
  const { data, error, setError } = useLoad<AdminSettings>(path);
  const [s, setS] = useState<AdminSettings | null>(null),
    [base, setBase] = useState<AdminSettings | null>(null),
    [repos, setRepos] = useState<{ id: string; name: string }[]>([]),
    [saved, setSaved] = useState(false),
    [history, setHistory] = useState<
      | {
          version: number;
          changedBy: string;
          changedAt: string;
          settings: AdminSettings;
        }[]
      | null
    >(null);
  useEffect(() => {
    if (data) {
      setS(data);
      setBase(data);
    }
  }, [data]);
  useEffect(() => {
    api<{ id: string; name: string }[]>("/git/repositories")
      .then(setRepos)
      .catch(() => setRepos([]));
  }, []);
  if (!s) return <ErrorBox error={error} />;
  const set = (p: Partial<AdminSettings>) => {
    setS({ ...s, ...p });
    setSaved(false);
  };
  async function submit(e: FormEvent) {
    e.preventDefault();
    try {
      const next = await api<AdminSettings>(path, "PUT", s);
      setS(next);
      setBase(next);
      setSaved(true);
      setError("");
    } catch (err) {
      setError(message(err));
    }
  }
  const storages = [...new Set(inventory.storage.map((x) => x.name))];
  return (
    <>
      <form onSubmit={submit} className="settings-sections">
        <SettingsSection
          title="Host Backups"
          scope="instance"
          detail="for this cluster"
          changed={differs(s, base, [
            "hostBackupHours",
            "gitRepository",
            "captureSecrets",
            "gitPath",
            "units",
          ])}
        >
          <Field label="Capture Every (Hours)">
            <input
              type="number"
              min={0}
              max={720}
              value={s.hostBackupHours}
              onChange={(e) => set({ hostBackupHours: Number(e.target.value) })}
            />
          </Field>
          <Field label="Git Copy Repository">
            <select
              value={s.gitRepository}
              onChange={(e) => set({ gitRepository: e.target.value })}
            >
              <option value="">Off</option>
              {repos.map((r) => (
                <option key={r.id} value={r.id}>
                  {r.name}
                </option>
              ))}
            </select>
          </Field>
          <label className="check">
            <input
              type="checkbox"
              checked={s.captureSecrets}
              onChange={(e) => set({ captureSecrets: e.target.checked })}
            />
            Keep the cluster auth key, token secrets and root CA key in captures
          </label>
          <Field label="Folder in the Repository">
            <input
              value={s.gitPath}
              onChange={(e) => set({ gitPath: e.target.value })}
            />
          </Field>
          <Field label="Extra Units and Cron Files">
            <input
              value={s.units.join(", ")}
              placeholder="backup-sync.timer, /etc/cron.d/cleanup"
              onChange={(e) =>
                set({ units: e.target.value.split(/[\s,]+/).filter(Boolean) })
              }
            />
          </Field>
        </SettingsSection>
        <SettingsSection
          title="Restore Drills"
          scope="instance"
          detail="for this cluster"
          changed={differs(s, base, [
            "drillDays",
            "drillStorage",
            "drillVmidStart",
            "drillVmidEnd",
            "drillAlertDays",
          ])}
        >
          <Field label="Drill Every (Days)">
            <input
              type="number"
              min={0}
              max={365}
              value={s.drillDays}
              onChange={(e) => set({ drillDays: Number(e.target.value) })}
            />
          </Field>
          <Field label="Drill Storage">
            <select
              value={s.drillStorage}
              onChange={(e) => set({ drillStorage: e.target.value })}
            >
              <option value="">No Guest Drills</option>
              {storages.map((x) => (
                <option key={x}>{x}</option>
              ))}
            </select>
          </Field>
          <Field label="Drill Guest IDs From">
            <input
              type="number"
              min={100}
              value={s.drillVmidStart}
              onChange={(e) => set({ drillVmidStart: Number(e.target.value) })}
            />
          </Field>
          <Field label="Drill Guest IDs To">
            <input
              type="number"
              min={100}
              value={s.drillVmidEnd}
              onChange={(e) => set({ drillVmidEnd: Number(e.target.value) })}
            />
          </Field>
          <p>
            Drills and verifications restore into this ID range only, and remove
            only a guest they restored and marked. Keep other guests out of it.
          </p>
          <Field label="Alert Without a Passing Drill (Days)">
            <input
              type="number"
              min={0}
              max={365}
              value={s.drillAlertDays}
              onChange={(e) => set({ drillAlertDays: Number(e.target.value) })}
            />
          </Field>
        </SettingsSection>
        <SettingsSection
          title="Tokens and Sign-Ins"
          scope="instance"
          detail="for this cluster"
          changed={differs(s, base, [
            "rotateDays",
            "signIns",
            "frontProxies",
            "expectedHours",
          ])}
        >
          <Field label="Remind to Rotate (Days)">
            <input
              type="number"
              min={0}
              max={3650}
              value={s.rotateDays}
              onChange={(e) => set({ rotateDays: Number(e.target.value) })}
            />
          </Field>
          <label className="check">
            <input
              type="checkbox"
              checked={s.signIns}
              onChange={(e) => set({ signIns: e.target.checked })}
            />
            Read sign-in events from the nodes
          </label>
          <Field label="Front Proxies">
            <input
              value={(s.frontProxies ?? []).join(", ")}
              placeholder="10.0.0.20"
              onChange={(e) =>
                set({
                  frontProxies: e.target.value.split(/[\s,]+/).filter(Boolean),
                })
              }
            />
          </Field>
          <p>
            Sign-ins relayed by these proxies make no event. Single addresses
            only; ranges are refused so a whole network is never hidden.
          </p>
          <Field label="Expected Hours">
            <input
              value={s.expectedHours}
              placeholder="08-18"
              onChange={(e) => set({ expectedHours: e.target.value })}
            />
          </Field>
        </SettingsSection>
        {saved && <p role="status">Saved.</p>}
        <ErrorBox error={error} />
        <div className="form-actions">
          <button
            type="button"
            onClick={() =>
              void api<NonNullable<typeof history>>(`${path}/history`)
                .then(setHistory)
                .catch((err: unknown) => setError(message(err)))
            }
          >
            History
          </button>
          <button type="submit" className="primary">
            Save Settings
          </button>
        </div>
      </form>
      {history && (
        <Panel title="Settings History" flush>
          <div className="table-scroll" tabIndex={0}>
            <table aria-label="Settings History">
              <thead>
                <tr>
                  <th>Version</th>
                  <th>Changed</th>
                  <th>By</th>
                  <th>Capture</th>
                  <th>Drill</th>
                  <th>Git Copy</th>
                </tr>
              </thead>
              <tbody>
                {history.map((h) => (
                  <tr key={h.version}>
                    <td>{h.version}</td>
                    <td>{formatDateTime(h.changedAt)}</td>
                    <td>{h.changedBy}</td>
                    <td>Every {h.settings.hostBackupHours} hours</td>
                    <td>
                      Every {h.settings.drillDays} days,{" "}
                      {h.settings.drillVmidStart} to {h.settings.drillVmidEnd}
                    </td>
                    <td>{h.settings.gitRepository ? "On" : "Off"}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </Panel>
      )}
    </>
  );
}

const severityTone = (s: string) =>
  s === "error" ? "bad" : s === "warning" ? "warn" : "neutral";

// NotificationsOverview shows the cluster's latest Proxmox notifications on
// the Overview: how many warnings and errors came in the last day and the
// five latest. Notifications are read by administrators only, so for
// anyone else it shows nothing.
export function NotificationsOverview({
  cluster,
  onOpen,
}: {
  cluster: string;
  onOpen: () => void;
}) {
  const [data, setData] = useState<NotificationStatus | null>(null);
  useEffect(() => {
    setData(null);
    api<NotificationStatus>(`/proxmox/${cluster}/notifications`)
      .then(setData)
      .catch(() => setData(null));
  }, [cluster]);
  if (!data) return null;
  const day = Date.now() - 24 * 3600 * 1000;
  const lastDay = data.recent.filter(
    (n) => new Date(n.receivedAt).getTime() >= day,
  );
  const errors = lastDay.filter((n) => n.severity === "error").length,
    warnings = lastDay.filter((n) => n.severity === "warning").length;
  return (
    <Panel
      title="Notifications"
      flush
      meta={
        !data.installed
          ? "Webhook not installed"
          : errors || warnings
            ? `${errors} ${errors === 1 ? "error" : "errors"}, ${warnings} ${warnings === 1 ? "warning" : "warnings"} in 24 h`
            : "None in 24 h need attention"
      }
      action={
        <button type="button" onClick={onOpen}>
          {data.installed ? "All Notifications" : "Install Webhook"}
        </button>
      }
    >
      {!data.installed && data.recent.length === 0 ? (
        <p className="px-note">
          Install the notification webhook under Administration, Notifications,
          so backup, replication, fencing and update notices from Proxmox show
          here and raise alerts.
        </p>
      ) : (
        <ul className="px-list px-notices" aria-label="Latest notifications">
          {data.recent.slice(0, 5).map((n) => (
            <li key={n.id}>
              <Status tone={severityTone(n.severity)}>
                {n.severity.charAt(0).toUpperCase() + n.severity.slice(1)}
              </Status>{" "}
              <strong className="px-wrap">{n.title}</strong>{" "}
              <small>
                {notificationKindLabels[n.kind] ?? n.kind} ·{" "}
                <Ago at={n.receivedAt} />
              </small>
            </li>
          ))}
          {data.recent.length === 0 && (
            <li className="muted">No notifications yet.</li>
          )}
        </ul>
      )}
    </Panel>
  );
}
