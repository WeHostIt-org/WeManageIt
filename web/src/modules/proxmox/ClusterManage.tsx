import { useEffect, useState, type FormEvent } from "react";
import { FitCheck } from "./Capacity";
import { api, message } from "../../lib/api";
import { useLive } from "../../lib/live";
import { ErrorBox, Field, Modal } from "../../components/ui";
import { Ago, Panel, Status } from "../../components/workspace";
import { JobDialog, type Job } from "../jobs/Executions";
import { formatDateTime } from "../../lib/datetime";
import {
  snapshotKinds,
  startLayers,
  taskLabel,
  taskTone,
  type CleanupResultView,
  type DecomItem,
  type GuestSettings,
  type Inventory,
  type RebootPlan,
  type SnapshotList,
  type StartOrder,
  type Task,
} from "./model";
import "./proxmox.css";
import SettingsSection, { differs } from "../../components/SettingsSection";

// TasksPanel lists the cluster's Proxmox tasks, with each task's log.
export function TasksPanel({
  cluster,
  nodes,
}: {
  cluster: string;
  nodes: string[];
}) {
  const [node, setNode] = useState(""),
    [errorsOnly, setErrorsOnly] = useState(false),
    [items, setItems] = useState<Task[] | null>(null),
    [log, setLog] = useState<{ task: Task; text: string } | null>(null),
    [error, setError] = useState("");
  const q = new URLSearchParams();
  if (node) q.set("node", node);
  if (errorsOnly) q.set("errors", "1");
  const path = `/proxmox/${cluster}/tasks?${q}`;
  async function load() {
    try {
      setItems(await api<Task[]>(path));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, [path]);
  async function open(task: Task) {
    try {
      const r = await api<{ log: string }>(
        `/proxmox/${cluster}/tasks/log?node=${encodeURIComponent(task.node)}&upid=${encodeURIComponent(task.upid)}`,
      );
      setLog({ task, text: r.log });
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Panel
      title="Tasks"
      flush
      meta="What Proxmox ran, from WeManageIt or elsewhere"
      action={
        <button type="button" onClick={() => void load()}>
          Refresh
        </button>
      }
    >
      <div className="px-filters">
        <Field label="Node">
          <select value={node} onChange={(e) => setNode(e.target.value)}>
            <option value="">All</option>
            {nodes.map((n) => (
              <option key={n}>{n}</option>
            ))}
          </select>
        </Field>
        <label className="check">
          <input
            type="checkbox"
            checked={errorsOnly}
            disabled={!node}
            onChange={(e) => setErrorsOnly(e.target.checked)}
          />
          Failed only (one node)
        </label>
      </div>
      <ErrorBox error={error} />
      <div className="table-scroll" tabIndex={0}>
        <table aria-label="Proxmox tasks">
          <thead>
            <tr>
              <th>TASK</th>
              <th>GUEST</th>
              <th>STATUS</th>
              <th>BY</th>
              <th>STARTED</th>
            </tr>
          </thead>
          <tbody>
            {items?.map((t) => (
              <tr key={t.upid}>
                <td>
                  <button
                    type="button"
                    className="text-button"
                    onClick={() => void open(t)}
                  >
                    {taskLabel(t.type)}
                  </button>
                  <small>
                    <code>{t.type}</code> · {t.node}
                  </small>
                </td>
                <td>{t.id || "—"}</td>
                <td>
                  <Status tone={taskTone(t)}>
                    {t.running ? "running" : t.status}
                  </Status>
                </td>
                <td>{t.user}</td>
                <td>{t.started ? <Ago at={t.started} /> : "—"}</td>
              </tr>
            ))}
            {items?.length === 0 && (
              <tr>
                <td colSpan={5} className="muted">
                  No tasks.
                </td>
              </tr>
            )}
          </tbody>
        </table>
      </div>
      {log && (
        <Modal
          title={`${taskLabel(log.task.type)} on ${log.task.node}`}
          onClose={() => setLog(null)}
          wide
        >
          <pre className="px-log" tabIndex={0}>
            {log.text || "No log."}
          </pre>
        </Modal>
      )}
    </Panel>
  );
}

// SnapshotsPanel lists every Guest's snapshots with what retention would
// do, and runs the clean-up after a preview.
export function SnapshotsPanel({
  cluster,
  clusterName,
}: {
  cluster: string;
  clusterName: string;
}) {
  const [list, setList] = useState<SnapshotList | null>(null),
    [preview, setPreview] = useState<SnapshotList | null>(null),
    [typed, setTyped] = useState(""),
    [job, setJob] = useState(""),
    [error, setError] = useState("");
  async function load() {
    try {
      setList(await api<SnapshotList>(`/proxmox/${cluster}/snapshots`));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, [cluster]);
  async function dryRun() {
    try {
      setPreview(
        await api<SnapshotList>(
          `/proxmox/${cluster}/snapshots/cleanup`,
          "POST",
          {
            dryRun: true,
          },
        ),
      );
      setTyped("");
    } catch (e) {
      setError(message(e));
    }
  }
  async function clean(e: FormEvent) {
    e.preventDefault();
    try {
      const j = await api<Job>(
        `/proxmox/${cluster}/snapshots/cleanup`,
        "POST",
        {
          confirm: typed.trim(),
          // Only what the preview showed is removed.
          snapshots: due.map((s) => ({ vmid: s.vmid, name: s.name })),
        },
      );
      setPreview(null);
      if (j.id) setJob(j.id);
    } catch (err) {
      setError(message(err));
    }
  }
  async function review(vmid: number, name: string) {
    try {
      await api(`/proxmox/${cluster}/snapshots/review`, "POST", { vmid, name });
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  const due = preview?.snapshots.filter((s) => s.due) ?? [];
  return (
    <>
      <ErrorBox error={error} />
      {list?.errors.map((e) => (
        <p key={e} className="notice" role="note">
          {e}
        </p>
      ))}
      <Panel
        title="Snapshots"
        flush
        meta={
          list?.lastRun
            ? `Last clean-up queued ${list.lastRun.removed} removals, kept ${list.lastRun.kept}`
            : "Retention is set under Guest Settings"
        }
        action={
          <button type="button" onClick={() => void dryRun()}>
            Preview Clean-Up
          </button>
        }
      >
        <div className="table-scroll" tabIndex={0}>
          <table aria-label="Snapshots in the cluster">
            <thead>
              <tr>
                <th>SNAPSHOT</th>
                <th>GUEST</th>
                <th>KIND</th>
                <th>AGE</th>
                <th>CHAIN</th>
                <th>RETENTION</th>
              </tr>
            </thead>
            <tbody>
              {list?.snapshots.map((s) => (
                <tr key={`${s.vmid}/${s.name}`}>
                  <td>
                    <strong>{s.name}</strong>
                    {s.description && <small>{s.description}</small>}
                  </td>
                  <td>
                    {s.vmid} {s.guest}
                    <small>{s.node}</small>
                  </td>
                  <td>
                    {snapshotKinds[s.kind] ?? s.kind}
                    {s.owner && <small>{s.owner}</small>}
                  </td>
                  <td>
                    {s.takenAt ? `${s.ageDays} d` : "—"}
                    {s.takenAt && <small>{formatDateTime(s.takenAt)}</small>}
                  </td>
                  <td>{s.chain}</td>
                  <td>
                    {s.due ? (
                      <Status tone="warn">Removed at the next clean-up</Status>
                    ) : s.keep ? (
                      s.keep
                    ) : s.removeAt ? (
                      `Until ${formatDateTime(s.removeAt)}`
                    ) : (
                      "Kept"
                    )}
                    {s.rolledBack && !s.reviewed && (
                      <button
                        type="button"
                        className="text-button"
                        onClick={() => void review(s.vmid, s.name)}
                      >
                        Mark Reviewed
                      </button>
                    )}
                  </td>
                </tr>
              ))}
              {list?.snapshots.length === 0 && (
                <tr>
                  <td colSpan={6} className="muted">
                    No snapshots in the cluster.
                  </td>
                </tr>
              )}
            </tbody>
          </table>
        </div>
      </Panel>
      {preview && (
        <Modal title="Clean Up Snapshots" onClose={() => setPreview(null)} wide>
          <form onSubmit={clean}>
            <p>
              {due.length
                ? `The clean-up removes ${due.length} snapshot${due.length === 1 ? "" : "s"}. Protected and named snapshots, and ones kept after a rollback, stay.`
                : "Nothing is due for removal."}
            </p>
            {due.length > 0 && (
              <ul className="px-list">
                {due.map((s) => (
                  <li key={`${s.vmid}/${s.name}`}>
                    {s.vmid} {s.guest}: {s.name} ({s.ageDays} d)
                  </li>
                ))}
              </ul>
            )}
            {due.length > 0 && (
              <Field
                label={`Type the cluster's name, ${clusterName}, to confirm`}
              >
                <input
                  value={typed}
                  autoComplete="off"
                  onChange={(e) => setTyped(e.target.value)}
                />
              </Field>
            )}
            <div className="form-actions">
              <button type="button" onClick={() => setPreview(null)}>
                Cancel
              </button>
              {due.length > 0 && (
                <button
                  className="danger"
                  type="submit"
                  disabled={typed.trim() !== clusterName}
                >
                  Remove Snapshots
                </button>
              )}
            </div>
          </form>
        </Modal>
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

// StartOrderPanel shows the order Guests start in as a graph of what
// waits for what, the nodes in maintenance, and plans node reboots.
export function StartOrderPanel({
  cluster,
  inventory,
}: {
  cluster: string;
  inventory: Inventory;
}) {
  const [order, setOrder] = useState<StartOrder | null>(null),
    [rebooting, setRebooting] = useState(""),
    [error, setError] = useState("");
  async function load() {
    try {
      setOrder(await api<StartOrder>(`/proxmox/${cluster}/start-order`));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, [cluster]);
  useLive([`api:/proxmox/${cluster}`], load);
  const layers = order ? startLayers(order.guests) : [];
  const by = new Map(order?.guests.map((g) => [g.vmid, g]) ?? []);
  return (
    <>
      <ErrorBox error={error} />
      {order?.maintenance.map((m) => (
        <p key={m.node} className="notice" role="status">
          {m.node} is in maintenance until {formatDateTime(m.until)}: {m.reason}
          . Its alerts are held.
        </p>
      ))}
      <Panel
        title="Start Order"
        meta="Set a Guest's order and what it waits for from its page"
      >
        {order && order.guests.length === 0 && (
          <p className="panel-note">No Guests start on boot yet.</p>
        )}
        <ol className="px-graph" aria-label="Start order">
          {layers.map((layer, i) => (
            <li key={i} className="px-graph-step">
              <span className="px-graph-label">Step {i + 1}</span>
              <ul>
                {layer.map((vmid) => {
                  const g = by.get(vmid)!;
                  return (
                    <li key={vmid} className="px-graph-node">
                      <strong>
                        {g.vmid} {g.name}
                      </strong>
                      <small>
                        {g.node}
                        {g.onBoot ? " · on boot" : ""}
                        {g.order ? ` · order ${g.order}` : ""}
                        {g.up ? ` · waits ${g.up} s` : ""}
                      </small>
                      {g.dependsOn.length > 0 && (
                        <small>
                          After{" "}
                          {g.dependsOn
                            .map(
                              (d) => by.get(d.dependsOn)?.name || d.dependsOn,
                            )
                            .join(", ")}
                        </small>
                      )}
                    </li>
                  );
                })}
              </ul>
            </li>
          ))}
        </ol>
      </Panel>
      <Panel title="Planned Reboots" flush>
        <div className="table-scroll" tabIndex={0}>
          <table aria-label="Nodes">
            <thead>
              <tr>
                <th>NODE</th>
                <th>GUESTS</th>
                <th aria-label="Actions" />
              </tr>
            </thead>
            <tbody>
              {inventory.nodes.map((n) => (
                <tr key={n.name}>
                  <td>
                    <strong>{n.name}</strong>
                    <small>{n.status}</small>
                  </td>
                  <td>
                    {
                      inventory.guests.filter(
                        (g) => g.node === n.name && g.status === "running",
                      ).length
                    }{" "}
                    running
                  </td>
                  <td className="row-actions">
                    <button type="button" onClick={() => setRebooting(n.name)}>
                      Plan Reboot…
                    </button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </Panel>
      {rebooting && (
        <RebootDialog
          cluster={cluster}
          node={rebooting}
          onClose={() => {
            setRebooting("");
            void load();
          }}
        />
      )}
    </>
  );
}

// RebootDialog plans a node's reboot: the checks, the shutdown and start
// order, then queues it for approval.
function RebootDialog({
  cluster,
  node,
  onClose,
}: {
  cluster: string;
  node: string;
  onClose: () => void;
}) {
  const [plan, setPlan] = useState<RebootPlan | null>(null),
    [updates, setUpdates] = useState(false),
    [reason, setReason] = useState(""),
    [typed, setTyped] = useState(""),
    [done, setDone] = useState(""),
    [error, setError] = useState("");
  const path = `/proxmox/${cluster}/nodes/${encodeURIComponent(node)}/reboot`;
  useEffect(() => {
    void api<RebootPlan>(path, "POST", { dryRun: true, updates })
      .then(setPlan)
      .catch((e) => setError(message(e)));
  }, [path, updates]);
  async function submit(e: FormEvent) {
    e.preventDefault();
    try {
      await api(path, "POST", {
        updates,
        reason: reason.trim(),
        confirm: typed.trim(),
      });
      setDone(
        "The reboot waits for another administrator to approve it under Operations. It runs once approved.",
      );
      setError("");
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <Modal title={`Plan a Reboot of ${node}`} onClose={onClose} wide>
      <form onSubmit={submit}>
        <ErrorBox error={error} />
        {done ? (
          <p role="status">{done}</p>
        ) : (
          <>
            <label className="check">
              <input
                type="checkbox"
                checked={updates}
                onChange={(e) => setUpdates(e.target.checked)}
              />
              Apply package updates before the reboot
            </label>
            {plan && (
              <>
                <h3>Checks</h3>
                <ul className="px-list">
                  {plan.checks.map((c) => (
                    <li key={c}>{c}</li>
                  ))}
                  {plan.problems.map((p) => (
                    <li key={p}>
                      <Status tone="warn">{p}</Status>
                    </li>
                  ))}
                  {plan.blockers.map((p) => (
                    <li key={p}>
                      <Status tone="bad">{p}</Status>
                    </li>
                  ))}
                </ul>
                {plan.ha.length > 0 && (
                  <>
                    <h3>Moved by High Availability</h3>
                    <p>
                      {plan.ha.map((g) => `${g.vmid} ${g.name}`).join(", ")}
                    </p>
                  </>
                )}
                <h3>Shut Down, In This Order</h3>
                <p>
                  {plan.shutdown.length
                    ? plan.shutdown.map((g) => `${g.vmid} ${g.name}`).join(", ")
                    : "No running Guests."}
                </p>
                <h3>Then Start, In This Order</h3>
                <p>
                  {plan.start.length
                    ? plan.start.map((g) => `${g.vmid} ${g.name}`).join(", ")
                    : "Nothing to start."}
                </p>
              </>
            )}
            <Field
              label="Reason"
              hint="Needed outside a maintenance window or when a check found a problem: 10 characters or more. A change freeze cannot be overridden."
            >
              <textarea
                value={reason}
                rows={2}
                onChange={(e) => setReason(e.target.value)}
              />
            </Field>
            <Field label={`Type the node's name, ${node}, to confirm`}>
              <input
                value={typed}
                autoComplete="off"
                onChange={(e) => setTyped(e.target.value)}
              />
            </Field>
          </>
        )}
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            {done ? "Close" : "Cancel"}
          </button>
          {!done && (
            <button
              className="danger"
              type="submit"
              disabled={
                !plan || plan.blockers.length > 0 || typed.trim() !== node
              }
            >
              Request Reboot
            </button>
          )}
        </div>
      </form>
    </Modal>
  );
}

// OrphansPanel lists records whose Guest is gone and removes the reviewed
// ones.
export function OrphansPanel({
  cluster,
  clusterName,
}: {
  cluster: string;
  clusterName: string;
}) {
  const [list, setList] = useState<{
      items: DecomItem[];
      skipped: string[];
    } | null>(null),
    [chosen, setChosen] = useState<Set<string>>(new Set()),
    [typed, setTyped] = useState(""),
    [result, setResult] = useState<CleanupResultView | null>(null),
    [breakGlass, setBreakGlass] = useState(false),
    [error, setError] = useState("");
  async function load() {
    try {
      const l = await api<{ items: DecomItem[]; skipped: string[] }>(
        `/proxmox/${cluster}/orphans`,
      );
      setList(l);
      setChosen(new Set());
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, [cluster]);
  async function clean(e: FormEvent) {
    e.preventDefault();
    try {
      setResult(
        await api<CleanupResultView>(
          `/proxmox/${cluster}/orphans/cleanup`,
          "POST",
          {
            remove: [...chosen],
            confirm: typed.trim(),
            breakGlass,
          },
        ),
      );
      setTyped("");
      setBreakGlass(false);
      await load();
    } catch (err) {
      setError(message(err));
    }
  }
  const breakGlassChosen = !!list?.items.some(
    (i) => i.kind === "breakglass" && chosen.has(i.key),
  );
  return (
    <form onSubmit={clean}>
      <ErrorBox error={error} />
      {result && (
        <p className="notice" role="status">
          Removed {result.removed}. {result.results.join("; ")}
        </p>
      )}
      <Panel
        title="Orphans"
        flush
        meta="Records that refer to Guests no longer in the cluster"
        action={
          <button type="button" onClick={() => void load()}>
            Scan Again
          </button>
        }
      >
        <div className="table-scroll" tabIndex={0}>
          <table aria-label="Orphans">
            <thead>
              <tr>
                <th>REMOVE</th>
                <th>RECORD</th>
                <th>WHERE</th>
              </tr>
            </thead>
            <tbody>
              {list?.items.map((i) => (
                <tr key={i.key}>
                  <td>
                    <input
                      type="checkbox"
                      aria-label={`Remove ${i.label}`}
                      disabled={!i.removable}
                      checked={chosen.has(i.key)}
                      onChange={(e) => {
                        const next = new Set(chosen);
                        if (e.target.checked) next.add(i.key);
                        else next.delete(i.key);
                        setChosen(next);
                      }}
                    />
                  </td>
                  <td>
                    {i.label}
                    {i.detail && <small>{i.detail}</small>}
                  </td>
                  <td>{i.source}</td>
                </tr>
              ))}
              {list?.items.length === 0 && (
                <tr>
                  <td colSpan={3} className="muted">
                    No orphans.
                  </td>
                </tr>
              )}
            </tbody>
          </table>
        </div>
      </Panel>
      {list && list.skipped.length > 0 && (
        <p>Not scanned: {list.skipped.join("; ")}.</p>
      )}
      {chosen.size > 0 && (
        <>
          <Field label={`Type the cluster's name, ${clusterName}, to confirm`}>
            <input
              value={typed}
              autoComplete="off"
              onChange={(e) => setTyped(e.target.value)}
            />
          </Field>
          {breakGlassChosen && (
            <label className="check">
              <input
                type="checkbox"
                checked={breakGlass}
                onChange={(e) => setBreakGlass(e.target.checked)}
              />
              Also remove break-glass passwords: they may be the only way into a
              Guest
            </label>
          )}
          <div className="form-actions">
            <button
              className="danger"
              type="submit"
              disabled={
                typed.trim() !== clusterName ||
                (breakGlassChosen && !breakGlass)
              }
            >
              Remove {chosen.size} Record{chosen.size === 1 ? "" : "s"}
            </button>
          </div>
        </>
      )}
    </form>
  );
}

// ApproverOffRequest shows a request to turn the second administrator
// off; another administrator approves or rejects it.
function ApproverOffRequest({
  by,
  at,
  onDone,
}: {
  by: string;
  at: string;
  onDone: () => void;
}) {
  const [error, setError] = useState("");
  async function decide(approve: boolean) {
    try {
      await api("/proxmox-guests/settings/approver-off", "POST", { approve });
      onDone();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <div className="notice" role="note">
      <ErrorBox error={error} />
      <p>
        {by} asked to turn the second administrator off <Ago at={at} />. Another
        administrator decides; until then it stays on, and deletions already
        waiting keep waiting.
      </p>
      <div className="form-actions">
        <button type="button" onClick={() => void decide(false)}>
          Keep It On
        </button>
        <button
          type="button"
          className="danger"
          onClick={() => void decide(true)}
        >
          Turn It Off
        </button>
      </div>
    </div>
  );
}

// GuestSettingsPanel edits the guest-management settings shared by every
// cluster.
export function GuestSettingsPanel() {
  const [s, setS] = useState<GuestSettings | null>(null),
    [base, setBase] = useState<GuestSettings | null>(null),
    [names, setNames] = useState(""),
    [saved, setSaved] = useState(false),
    [error, setError] = useState("");
  async function load() {
    try {
      const v = await api<GuestSettings>("/proxmox-guests/settings");
      setS(v);
      setBase(v);
      setNames(v.keepNames.join(", "));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, []);
  if (!s) return <ErrorBox error={error} />;
  const set = (p: Partial<GuestSettings>) => {
    setS({ ...s, ...p });
    setSaved(false);
  };
  const num = (k: keyof GuestSettings, label: string, hint?: string) => (
    <Field label={label} hint={hint}>
      <input
        inputMode="numeric"
        value={String(s[k])}
        onChange={(e) => set({ [k]: Number(e.target.value) || 0 })}
      />
    </Field>
  );
  const check = (k: keyof GuestSettings, label: string) => (
    <label className="check">
      <input
        type="checkbox"
        checked={!!s[k]}
        onChange={(e) => set({ [k]: e.target.checked })}
      />
      {label}
    </label>
  );
  async function save(e: FormEvent) {
    e.preventDefault();
    try {
      const r = await api<{ version: number; approverOffPending: boolean }>(
        "/proxmox-guests/settings",
        "PUT",
        {
          ...s,
          keepNames: names
            .split(",")
            .map((n) => n.trim())
            .filter(Boolean),
        },
      );
      const next = {
        ...s!,
        version: r.version,
        keepNames: names
          .split(",")
          .map((n) => n.trim())
          .filter(Boolean),
      };
      setS(next);
      setBase(next);
      setNames(next.keepNames.join(", "));
      setSaved(true);
      if (r.approverOffPending) await load();
      setError("");
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <form onSubmit={save} className="settings-sections">
      <ErrorBox error={error} />
      <SettingsSection
        title="Deletion and Consoles"
        scope="instance"
        detail="for every cluster"
        changed={differs(s, base, [
          "deleteApprover",
          "proxmoxConsole",
          "consoleFallback",
        ])}
      >
        {check(
          "deleteApprover",
          "A second administrator approves deleting a Guest and planned reboots",
        )}
        {s.approverOffAt && (
          <ApproverOffRequest
            by={s.approverOffBy}
            at={s.approverOffAt}
            onDone={() => void load()}
          />
        )}
        {check("proxmoxConsole", "Open consoles through Proxmox")}
        {check(
          "consoleFallback",
          "Open consoles through the host agent when Proxmox refuses",
        )}
      </SettingsSection>
      <SettingsSection
        title="Snapshot Retention"
        scope="instance"
        detail="for every cluster"
        changed={
          (!!base && names !== base.keepNames.join(", ")) ||
          differs(s, base, [
            "keepUpdateDays",
            "keepManualDays",
            "keepOtherDays",
            "cleanup",
            "cleanupHour",
          ])
        }
      >
        <p className="help-text">
          Days to keep each kind of snapshot; 0 keeps them. Protected snapshots,
          the names below and snapshots kept after a rollback are never removed
          automatically.
        </p>
        {num("keepUpdateDays", "Before Updates (Days)")}
        {num("keepManualDays", "Taken by People (Days)")}
        {num("keepOtherDays", "Other Tools (Days)")}
        <Field
          label="Never Remove"
          hint="Names separated by commas; * matches any text."
        >
          <input value={names} onChange={(e) => setNames(e.target.value)} />
        </Field>
        {check("cleanup", "Clean up on a schedule")}
        {s.cleanup && num("cleanupHour", "Hour of the Day (0 to 23)")}
      </SettingsSection>
      <SettingsSection
        title="Alerts"
        scope="instance"
        detail="for every cluster"
        changed={differs(s, base, [
          "oldAlert",
          "oldDays",
          "chainAlert",
          "snapshotShare",
          "orphanAlert",
        ])}
      >
        {check("oldAlert", "Alert on snapshots older than a limit")}
        {s.oldAlert && num("oldDays", "Limit (Days)")}
        {num("chainAlert", "Alert on Chains Longer Than", "0 turns it off.")}
        {num(
          "snapshotShare",
          "Alert When a Guest's Snapshots Use (% of a Storage)",
          "Measured on ZFS and LVM-thin storage by the node Server's agent, about hourly. 0 turns it off.",
        )}
        {check("orphanAlert", "Alert when the orphan scan finds records")}
      </SettingsSection>
      <SettingsSection
        title="Expose"
        scope="instance"
        detail="for every cluster"
        changed={differs(s, base, ["exposeHours"])}
      >
        {num(
          "exposeHours",
          "Expose Requests Expire After (Hours)",
          "How long an Expose request from the create wizard waits for its Guest, 1 to 720.",
        )}
      </SettingsSection>
      <div className="form-actions">
        {saved && <span role="status">Saved.</span>}
        <button type="submit" className="primary">
          Save Settings
        </button>
      </div>
    </form>
  );
}

// NewGuestDialog creates a virtual machine or a container from scratch.
export function NewGuestDialog({
  cluster,
  inventory,
  onClose,
}: {
  cluster: string;
  inventory: Inventory;
  onClose: () => void;
}) {
  const storages = [...new Set(inventory.storage.map((s) => s.name))];
  const [v, setV] = useState({
      kind: "qemu",
      node: inventory.nodes.find((n) => n.status === "online")?.name ?? "",
      vmid: "",
      name: "",
      cores: "2",
      memory: "2048",
      disk: "32",
      storage: storages[0] ?? "",
      bridge: "vmbr0",
      vlan: "",
      iso: "",
      osType: "l26",
      template: "",
      sshKeys: "",
      start: false,
      confirm: "",
    }),
    [job, setJob] = useState(""),
    [error, setError] = useState("");
  const set = (p: Partial<typeof v>) => setV({ ...v, ...p });
  async function submit(e: FormEvent) {
    e.preventDefault();
    try {
      const j = await api<Job>(`/proxmox/${cluster}/guests`, "POST", {
        ...v,
        vmid: Number(v.vmid) || 0,
        cores: Number(v.cores) || 0,
        memory: Number(v.memory) || 0,
        disk: Number(v.disk) || 0,
        vlan: Number(v.vlan) || 0,
      });
      if (j.id) setJob(j.id);
    } catch (err) {
      setError(message(err));
    }
  }
  if (job) return <JobDialog id={job} onClose={onClose} />;
  return (
    <Modal title="New Guest" onClose={onClose} wide>
      <form onSubmit={submit} className="px-form">
        <ErrorBox error={error} />
        <Field label="Kind">
          <select
            value={v.kind}
            onChange={(e) => set({ kind: e.target.value })}
          >
            <option value="qemu">Virtual Machine</option>
            <option value="lxc">LXC Container</option>
          </select>
        </Field>
        <Field label="Node">
          <select
            value={v.node}
            onChange={(e) => set({ node: e.target.value })}
          >
            {inventory.nodes.map((n) => (
              <option key={n.name}>{n.name}</option>
            ))}
          </select>
        </Field>
        <Field label="Name" hint="Lowercase letters, digits and -.">
          <input
            value={v.name}
            required
            onChange={(e) => set({ name: e.target.value })}
          />
        </Field>
        <Field label="ID" hint="Empty takes the next free ID.">
          <input
            inputMode="numeric"
            value={v.vmid}
            onChange={(e) => set({ vmid: e.target.value })}
          />
        </Field>
        <Field label="Cores">
          <input
            inputMode="numeric"
            value={v.cores}
            onChange={(e) => set({ cores: e.target.value })}
          />
        </Field>
        <Field label="Memory (MiB)">
          <input
            inputMode="numeric"
            value={v.memory}
            onChange={(e) => set({ memory: e.target.value })}
          />
        </Field>
        <Field label="Disk (GiB)">
          <input
            inputMode="numeric"
            value={v.disk}
            onChange={(e) => set({ disk: e.target.value })}
          />
        </Field>
        <Field label="Storage">
          <select
            value={v.storage}
            onChange={(e) => set({ storage: e.target.value })}
          >
            {storages.map((s) => (
              <option key={s}>{s}</option>
            ))}
          </select>
        </Field>
        <FitCheck
          cluster={cluster}
          node={v.node}
          cores={Number(v.cores) || 0}
          memoryMiB={Number(v.memory) || 0}
          diskGiB={Number(v.disk) || 0}
          storage={v.storage}
        />
        <Field label="Bridge">
          <input
            value={v.bridge}
            onChange={(e) => set({ bridge: e.target.value })}
          />
        </Field>
        <Field label="VLAN Tag" hint="Empty for none.">
          <input
            inputMode="numeric"
            value={v.vlan}
            onChange={(e) => set({ vlan: e.target.value })}
          />
        </Field>
        {v.kind === "qemu" ? (
          <>
            <Field label="ISO Image" hint="storage:iso/file.iso, or empty.">
              <input
                value={v.iso}
                onChange={(e) => set({ iso: e.target.value })}
              />
            </Field>
            <Field label="Operating System">
              <select
                value={v.osType}
                onChange={(e) => set({ osType: e.target.value })}
              >
                <option value="l26">Linux</option>
                <option value="win11">Windows 11</option>
                <option value="win10">Windows 10</option>
                <option value="win2022">Windows Server 2022</option>
                <option value="win2019">Windows Server 2019</option>
                <option value="other">Other</option>
              </select>
            </Field>
          </>
        ) : (
          <>
            <Field label="Container Template" hint="storage:vztmpl/file.">
              <input
                value={v.template}
                required
                onChange={(e) => set({ template: e.target.value })}
              />
            </Field>
            <Field label="SSH Keys" hint="One public key per line.">
              <textarea
                rows={3}
                value={v.sshKeys}
                onChange={(e) => set({ sshKeys: e.target.value })}
              />
            </Field>
          </>
        )}
        <label className="check">
          <input
            type="checkbox"
            checked={v.start}
            onChange={(e) => set({ start: e.target.checked })}
          />
          Start it when it is made
        </label>
        <Field label="Type the name again to confirm">
          <input
            value={v.confirm}
            autoComplete="off"
            onChange={(e) => set({ confirm: e.target.value })}
          />
        </Field>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button
            type="submit"
            disabled={!v.name || v.confirm.trim() !== v.name.trim()}
          >
            Create Guest
          </button>
        </div>
      </form>
    </Modal>
  );
}
