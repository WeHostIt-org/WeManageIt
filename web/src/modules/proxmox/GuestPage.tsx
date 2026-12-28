import { useEffect, useState, type FormEvent } from "react";
import { FitCheck, GuestMetrics } from "./Capacity";
import { Camera, MoveRight, RotateCcw, Trash2 } from "lucide-react";
import { api, message } from "../../lib/api";
import { useLive } from "../../lib/live";
import { ErrorBox, Field, Modal } from "../../components/ui";
import ActionGroup from "../../components/ActionGroup";
import { TargetScope, confirmAction } from "../../components/ConfirmDialog";
import RowMenu from "../../components/RowMenu";
import { targetTitle } from "../../lib/target";
import {
  Ago,
  Facts,
  MetricStrip,
  Panel,
  ResourceHeader,
  Status,
  Tabs,
  type Crumb,
} from "../../components/workspace";
import { JobDialog, type Job } from "../jobs/Executions";
import {
  busyLabels,
  gib,
  guestActions,
  guestName,
  interrupts,
  kindLabel,
  operationLabel,
  percent,
  snapshotNameError,
  tokenReason,
  type GuestAction,
  type Guest,
  type Operation,
  type Overview,
} from "./model";
import { formatDateTime } from "../../lib/datetime";
import { HelpTip } from "../../components/HelpTip";
import { GuestOnboarding } from "./provisioning/Onboarding";
import { GuestExpose } from "./Expose";
import {
  GuestConfigTab,
  GuestConsoleTab,
  useGuestManagement,
} from "./GuestManage";

type Detail = {
  guest: Guest;
  status: string;
  qmpStatus: string;
  lock: string;
  haState: string;
  uptime: number;
  ips: string[];
  snapshots: {
    name: string;
    description: string;
    takenAt: string | null;
    ram: boolean;
    parent: string;
  }[];
  current: string;
  server: { id: string; name: string } | null;
  operations: Operation[];
  errors: string[];
};

type MigrateCheck = {
  running: boolean;
  nodes: { name: string; allowed: boolean; reason: string }[];
  localDisks: string[];
  localResources: string[];
  ha: boolean;
};

// Pending is a destructive change waiting for the Guest's name.
type Pending = {
  name: string;
  node: string;
  title: string;
  verb: string;
  text: string;
  path: string;
  method: string;
  body: Record<string, unknown>;
};

const statusTone = (s: string) =>
  s === "running" ? "good" : s === "stopped" ? "neutral" : "warn";

export const operationTone = (s: string) =>
  s === "succeeded"
    ? ("good" as const)
    : s === "failed"
      ? ("bad" as const)
      : ("warn" as const);

const uptime = (s: number) => {
  if (!s) return "—";
  const d = Math.floor(s / 86400),
    h = Math.floor((s % 86400) / 3600);
  return d ? `${d} d ${h} h` : `${h} h ${Math.floor((s % 3600) / 60)} min`;
};

// useGuestOperations queues a Guest's operations, asking first where an
// operation needs it, and follows each in Execution Progress; GuestPage
// and the Guests list share it.
export function useGuestOperations(cluster: string, onDone: () => void) {
  const [job, setJob] = useState(""),
    [error, setError] = useState(""),
    [pending, setPending] = useState<Pending | null>(null),
    [migrating, setMigrating] = useState<Guest | null>(null),
    [snapshotting, setSnapshotting] = useState<Guest | null>(null);
  async function queue(path: string, method: string, body: unknown) {
    const j = await api<Job>(`/proxmox/${cluster}${path}`, method, body);
    setError("");
    if (j.id) setJob(j.id);
  }
  function confirm(p: Omit<Pending, "name" | "node">, g: Guest) {
    setPending({ ...p, name: guestName(g), node: g.node });
  }
  async function run(g: Guest, action: GuestAction) {
    if (action === "migrate") return setMigrating(g);
    if (action === "snapshot") return setSnapshotting(g);
    const path = `/guests/${g.vmid}/power`;
    if (action === "stop" || action === "reset")
      return confirm(
        {
          title: targetTitle(action === "stop" ? "Stop" : "Reset", {
            kind: "Guest",
            names: [guestName(g)],
          }),
          verb: action === "stop" ? "Stop" : "Reset",
          text:
            action === "stop"
              ? "Stopping cuts the power: anything not written to disk is lost. Shut Down asks the Guest to stop cleanly instead."
              : "Resetting restarts the virtual machine at once, like pressing its reset button: anything not written to disk is lost.",
          path,
          method: "POST",
          body: { action },
        },
        g,
      );
    const target = {
      kind: "Guest",
      names: [guestName(g)],
      on: "node " + g.node,
    };
    if (
      interrupts(action) &&
      !(await confirmAction({
        title: targetTitle(
          action === "reboot" ? "Reboot" : "Shut Down",
          target,
        ),
        target,
        body:
          action === "reboot"
            ? "The Guest stops cleanly and starts again. What it serves is down meanwhile."
            : "The Guest stops cleanly and stays off until it is started.",
        confirmLabel: action === "reboot" ? "Reboot Guest" : "Shut Down Guest",
        danger: true,
      }))
    )
      return;
    queue(path, "POST", { action }).catch((e) => setError(message(e)));
  }
  const dialogs = (
    <>
      {pending && (
        <ConfirmDialog
          pending={pending}
          onClose={() => setPending(null)}
          onConfirm={async (typed) => {
            await queue(pending.path, pending.method, {
              ...pending.body,
              confirm: typed,
            });
            setPending(null);
          }}
        />
      )}
      {migrating && (
        <MigrateDialog
          cluster={cluster}
          guest={migrating}
          onClose={() => setMigrating(null)}
          onMigrate={async (target) => {
            await queue(`/guests/${migrating.vmid}/migrate`, "POST", {
              target,
            });
            setMigrating(null);
          }}
        />
      )}
      {snapshotting && (
        <SnapshotDialog
          guest={snapshotting}
          onClose={() => setSnapshotting(null)}
          onTake={async (body) => {
            await queue(`/guests/${snapshotting.vmid}/snapshots`, "POST", body);
            setSnapshotting(null);
          }}
        />
      )}
      {job && (
        <JobDialog
          id={job}
          onClose={() => {
            setJob("");
            onDone();
          }}
        />
      )}
    </>
  );
  return { run, confirm, error, dialogs };
}

// GuestPage is a Guest: what Proxmox says of it now, its Server, its
// snapshots and the operations WeManageIt ran on it.
export function GuestPage({
  cluster,
  vmid,
  overview,
  nodes,
  crumbs,
  onBack,
  onOpenServer,
}: {
  cluster: string;
  vmid: number;
  overview: Overview | null;
  nodes: number;
  crumbs: Crumb[];
  onBack: () => void;
  onOpenServer?: (id: string) => void;
}) {
  const [detail, setDetail] = useState<Detail | null>(null),
    [error, setError] = useState(""),
    [tab, setTab] = useState("summary");
  async function load() {
    try {
      setDetail(await api<Detail>(`/proxmox/${cluster}/guests/${vmid}`));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    setDetail(null);
    void load();
  }, [cluster, vmid]);
  useLive([`api:/proxmox/${cluster}`], load);
  const ops = useGuestOperations(cluster, () => void load());
  const manage = useGuestManagement(cluster, () => void load());
  const nodeNames = overview?.status?.nodes.map((n) => n.name) ?? [];
  const g = detail?.guest;
  const busy = overview?.busy[String(vmid)];
  const caps = overview?.status?.capabilities;
  const actions = g
    ? guestActions(
        { ...g, status: detail.status },
        {
          busy,
          capabilities: caps,
          nodes,
          paused: detail.qmpStatus === "paused",
        },
      )
    : [];
  // Starting, snapshots and migration show; what interrupts or cuts the
  // Guest off is under More, in the destructive group.
  const primary = (["start", "resume", "snapshot", "migrate"] as const).flatMap(
    (want) => actions.filter((a) => a.action === want),
  );
  const more = actions.filter((a) => !primary.includes(a));
  const run = (action: GuestAction) => g && ops.run(g, action);
  const offer = (a: (typeof actions)[number]) => ({
    label: a.label,
    danger: a.danger || interrupts(a.action),
    disabled: a.disabled,
    reason: a.reason,
    onSelect: () => run(a.action),
  });
  const name = g ? guestName(g) : String(vmid);
  const confirmSnapshot = (
    snap: string,
    kind: "rollback" | "delete",
    start = false,
  ) =>
    g &&
    ops.confirm(
      kind === "rollback"
        ? {
            title: targetTitle("Roll Back", {
              kind: "Guest",
              names: [name],
            }),
            verb: "Roll Back",
            text: `Roll back to "${snap}"? Everything written since then is lost.${
              detail?.snapshots.find((s) => s.name === snap)?.ram
                ? " The snapshot has the memory, so the Guest resumes where it was."
                : ""
            }`,
            path: `/guests/${vmid}/snapshots/${encodeURIComponent(snap)}/rollback`,
            method: "POST",
            body: { start },
          }
        : {
            title: targetTitle("Delete", {
              kind: "Snapshot",
              names: [snap],
            }),
            verb: "Delete",
            text: `Delete the snapshot "${snap}" of ${name}? It cannot be rolled back to afterwards.`,
            path: `/guests/${vmid}/snapshots/${encodeURIComponent(snap)}`,
            method: "DELETE",
            body: {},
          },
      g,
    );
  const ha = detail?.haState;
  return (
    <>
      <ResourceHeader
        crumbs={[...crumbs, { label: name }]}
        title={`${vmid} ${name}`}
        kind={g ? kindLabel(g.type) : "Guest"}
        context={g?.node}
        meta={
          detail && g ? (
            <>
              <Status tone={statusTone(detail.status)}>
                {busy
                  ? (busyLabels[busy] ?? detail.status)
                  : detail.qmpStatus === "paused"
                    ? "suspended"
                    : detail.status}
              </Status>
              {` on ${g.node}`}
              {ha && ` · HA ${ha}`}
              {detail.lock && ` · locked (${detail.lock})`}
            </>
          ) : undefined
        }
        actions={
          <>
            <ActionGroup
              target={name}
              variant="header"
              main={primary.map(offer)}
              more={[
                ...more.map(offer),
                ...(g
                  ? [
                      {
                        label: g.template
                          ? "New Guest From Template…"
                          : "Clone…",
                        disabled: !!busy,
                        onSelect: () =>
                          manage.open(
                            "clone",
                            g,
                            nodeNames.length ? nodeNames : [g.node],
                          ),
                      },
                      ...(g.template
                        ? []
                        : [
                            {
                              label: "Start Order…",
                              onSelect: () => manage.open("start", g),
                            },
                            {
                              label: "Convert to Template…",
                              danger: true,
                              disabled: !!busy || detail?.status !== "stopped",
                              reason:
                                detail?.status !== "stopped"
                                  ? "Stop the Guest first"
                                  : undefined,
                              onSelect: () => manage.open("convert", g),
                            },
                          ]),
                      {
                        label: "Delete…",
                        danger: true,
                        disabled: !!busy || detail?.status === "running",
                        reason:
                          detail?.status === "running"
                            ? "Stop the Guest first"
                            : undefined,
                        onSelect: () => manage.open("delete", g),
                      },
                    ]
                  : []),
              ]}
            />
            <button type="button" onClick={onBack}>
              Back
            </button>
          </>
        }
      />
      <ErrorBox error={error || ops.error} />
      {detail?.errors.map((e) => (
        <p key={e} className="notice" role="note">
          {e}
        </p>
      ))}
      {detail && g && (
        <>
          <MetricStrip
            label={`${name} use`}
            items={[
              {
                label: "CPU",
                value:
                  detail.status === "running"
                    ? Math.round(g.cpu * 100) + "%"
                    : "—",
                detail: `of ${g.maxCpu} cores`,
              },
              {
                label: "Memory",
                value: detail.status === "running" ? gib(g.mem) : "—",
                detail: `of ${gib(g.maxMem)}`,
              },
              {
                label: "Disk",
                value: g.disk ? gib(g.disk) : "Unknown",
                detail: `of ${gib(g.maxDisk)}`,
              },
              { label: "Uptime", value: uptime(detail.uptime) },
            ]}
          />
          <Tabs
            label={`${name} sections`}
            tabs={[
              { id: "summary", label: "Summary" },
              { id: "configuration", label: "Configuration" },
              ...(g.template ? [] : [{ id: "console", label: "Console" }]),
              {
                id: "snapshots",
                label: "Snapshots",
                badge: detail.snapshots.length,
              },
              { id: "operations", label: "Operations" },
              ...(g.template ? [] : [{ id: "metrics", label: "Metrics" }]),
              ...(g.template
                ? []
                : [
                    { id: "onboarding", label: "Onboarding" },
                    { id: "exposure", label: "Exposure" },
                  ]),
            ]}
            active={tab}
            onChange={setTab}
          >
            {tab === "summary" && (
              <div className="workspace-columns">
                <div className="workspace-main">
                  <Panel title="Details">
                    <Facts
                      items={[
                        ["Node", g.node],
                        ["Type", kindLabel(g.type)],
                        [
                          "IP addresses",
                          detail.ips.length
                            ? detail.ips.join(", ")
                            : detail.status === "running"
                              ? g.type === "qemu"
                                ? "Not reported (is the QEMU guest agent running?)"
                                : "Not reported"
                              : "—",
                        ],
                        ["Tags", g.tags.join(", ")],
                        ["HA", ha || "Not managed"],
                        ["Memory use", percent(g.mem, g.maxMem)],
                      ]}
                    />
                  </Panel>
                  <Panel title="Disks" flush>
                    <div className="table-scroll" tabIndex={0}>
                      <table aria-label="Disks">
                        <thead>
                          <tr>
                            <th>Disk</th>
                            <th>Storage</th>
                            <th>Size</th>
                          </tr>
                        </thead>
                        <tbody>
                          {g.volumes.map((v) => (
                            <tr key={v.key}>
                              <td>{v.key}</td>
                              <td className="mono">
                                {v.storage}:{v.volume}
                              </td>
                              <td>{v.size || "—"}</td>
                            </tr>
                          ))}
                          {g.volumes.length === 0 && (
                            <tr>
                              <td colSpan={3} className="muted">
                                {g.configOk
                                  ? "No storage volumes."
                                  : "The token may not read this Guest's configuration."}
                              </td>
                            </tr>
                          )}
                        </tbody>
                      </table>
                    </div>
                  </Panel>
                </div>
                <aside className="workspace-side">
                  <Panel title="Server">
                    {detail.server ? (
                      <p className="panel-text">
                        The WeManageIt agent runs in this Guest as{" "}
                        {onOpenServer ? (
                          <button
                            type="button"
                            className="text-button"
                            onClick={() => onOpenServer(detail.server!.id)}
                          >
                            {detail.server.name}
                          </button>
                        ) : (
                          <strong>{detail.server.name}</strong>
                        )}
                        .
                      </p>
                    ) : (
                      <p className="panel-note">
                        Not linked to a Server.{" "}
                        <HelpTip as="span" doc="proxmox">
                          When the WeManageIt agent runs in this Guest, the
                          inventory links them.
                        </HelpTip>
                      </p>
                    )}
                  </Panel>
                </aside>
              </div>
            )}
            {tab === "snapshots" && (
              <Panel
                title="Snapshots"
                flush
                meta={
                  detail.current ? `Runs from ${detail.current}` : undefined
                }
                action={
                  <button
                    type="button"
                    disabled={!!busy || !!tokenReason(caps, "snapshot")}
                    title={tokenReason(caps, "snapshot") || undefined}
                    onClick={() => run("snapshot")}
                  >
                    <Camera size={16} aria-hidden="true" />
                    Take Snapshot
                  </button>
                }
              >
                <div className="table-scroll" tabIndex={0}>
                  <table aria-label="Snapshots">
                    <thead>
                      <tr>
                        <th>Snapshot</th>
                        <th>Taken</th>
                        <th>Memory</th>
                        <th>Description</th>
                        <th aria-label="Actions" />
                      </tr>
                    </thead>
                    <tbody>
                      {[...detail.snapshots].reverse().map((s) => (
                        <tr key={s.name}>
                          <td>
                            <strong>{s.name}</strong>
                            {s.name === detail.current && (
                              <small>Current state is based on it</small>
                            )}
                          </td>
                          <td>{s.takenAt ? formatDateTime(s.takenAt) : "—"}</td>
                          <td>{s.ram ? "Yes" : "No"}</td>
                          <td>{s.description || "—"}</td>
                          <td className="row-actions">
                            <RowMenu
                              label={s.name}
                              actions={[
                                {
                                  label: "Roll Back",
                                  icon: RotateCcw,
                                  danger: true,
                                  disabled:
                                    !!busy || !!tokenReason(caps, "rollback"),
                                  reason:
                                    tokenReason(caps, "rollback") || undefined,
                                  onSelect: () =>
                                    confirmSnapshot(
                                      s.name,
                                      "rollback",
                                      detail.status === "running" && !s.ram,
                                    ),
                                },
                                {
                                  label: "Delete Snapshot",
                                  icon: Trash2,
                                  danger: true,
                                  disabled:
                                    !!busy || !!tokenReason(caps, "snapshot"),
                                  reason:
                                    tokenReason(caps, "snapshot") || undefined,
                                  onSelect: () =>
                                    confirmSnapshot(s.name, "delete"),
                                },
                              ]}
                            />
                          </td>
                        </tr>
                      ))}
                      {detail.snapshots.length === 0 && (
                        <tr>
                          <td colSpan={5} className="muted">
                            No snapshots yet.
                          </td>
                        </tr>
                      )}
                    </tbody>
                  </table>
                </div>
              </Panel>
            )}
            {tab === "operations" && (
              <OperationsTable cluster={cluster} vmid={vmid} />
            )}
            {tab === "metrics" && (
              <GuestMetrics cluster={cluster} vmid={vmid} />
            )}
            {tab === "configuration" && (
              <GuestConfigTab
                cluster={cluster}
                guest={g}
                running={detail.status === "running"}
              />
            )}
            {tab === "console" && (
              <GuestConsoleTab
                cluster={cluster}
                guest={g}
                running={detail.status === "running"}
              />
            )}
            {tab === "onboarding" && (
              <GuestOnboarding
                cluster={cluster}
                vmid={vmid}
                guestName={g.name}
              />
            )}
            {tab === "exposure" && (
              <GuestExpose cluster={cluster} vmid={vmid} guestName={g.name} />
            )}
          </Tabs>
        </>
      )}
      {ops.dialogs}
      {manage.dialogs}
    </>
  );
}

// OperationsTable lists the operations WeManageIt ran on a cluster's
// Guests, or on one Guest, newest first.
export function OperationsTable({
  cluster,
  vmid,
}: {
  cluster: string;
  vmid?: number;
}) {
  const [items, setItems] = useState<Operation[] | null>(null),
    [error, setError] = useState(""),
    [job, setJob] = useState("");
  const path = `/proxmox/${cluster}/operations${vmid ? `?vmid=${vmid}` : ""}`;
  async function load() {
    try {
      setItems(await api<Operation[]>(path));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, [path]);
  useLive([`api:/proxmox/${cluster}`], load);
  return (
    <Panel
      title="Operations"
      flush
      meta="Power changes, migrations and snapshots"
    >
      <ErrorBox error={error} />
      <div className="table-scroll" tabIndex={0}>
        <table aria-label="Operations">
          <thead>
            <tr>
              <th>Operation</th>
              {!vmid && <th>Guest</th>}
              <th>Status</th>
              <th>By</th>
              <th>When</th>
            </tr>
          </thead>
          <tbody>
            {items?.map((o) => (
              <tr key={o.id}>
                <td>
                  {o.jobId ? (
                    <button
                      type="button"
                      className="text-button"
                      onClick={() => setJob(o.jobId)}
                    >
                      {operationLabel(o)}
                    </button>
                  ) : (
                    operationLabel(o)
                  )}
                </td>
                {!vmid && (
                  <td>
                    {o.vmid} {o.guest}
                  </td>
                )}
                <td>
                  <Status tone={operationTone(o.status)}>{o.status}</Status>
                </td>
                <td>{o.requestedBy}</td>
                <td>
                  <Ago at={o.createdAt} />
                </td>
              </tr>
            ))}
            {items?.length === 0 && (
              <tr>
                <td colSpan={vmid ? 4 : 5} className="muted">
                  No operations yet.
                </td>
              </tr>
            )}
          </tbody>
        </table>
      </div>
      {job && <JobDialog id={job} onClose={() => setJob("")} />}
    </Panel>
  );
}

function ConfirmDialog({
  pending,
  onClose,
  onConfirm,
}: {
  pending: Pending;
  onClose: () => void;
  onConfirm: (confirm: string) => Promise<void>;
}) {
  const [typed, setTyped] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const name = pending.name;
  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      await onConfirm(typed.trim());
    } catch (err) {
      setError(message(err));
      setBusy(false);
    }
  }
  return (
    <Modal title={pending.title} onClose={onClose}>
      <form onSubmit={submit}>
        <ErrorBox error={error} />
        <TargetScope
          target={{ kind: "Guest", names: [name], on: "node " + pending.node }}
        />
        <p>{pending.text}</p>
        <Field label={`Type the Guest's name, ${name}, to confirm`}>
          <input
            value={typed}
            autoComplete="off"
            onChange={(e) => setTyped(e.target.value)}
            required
          />
        </Field>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button
            className="danger"
            type="submit"
            disabled={busy || typed.trim() !== name}
          >
            {pending.verb}
          </button>
        </div>
      </form>
    </Modal>
  );
}

function MigrateDialog({
  cluster,
  guest,
  onClose,
  onMigrate,
}: {
  cluster: string;
  guest: Guest;
  onClose: () => void;
  onMigrate: (target: string) => Promise<void>;
}) {
  const [check, setCheck] = useState<MigrateCheck | null>(null),
    [target, setTarget] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  useEffect(() => {
    void api<MigrateCheck>(`/proxmox/${cluster}/guests/${guest.vmid}/migrate`)
      .then((c) => {
        setCheck(c);
        setTarget(c.nodes.find((n) => n.allowed)?.name ?? "");
      })
      .catch((e) => setError(message(e)));
  }, [cluster, guest.vmid]);
  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      await onMigrate(target);
    } catch (err) {
      setError(message(err));
      setBusy(false);
    }
  }
  return (
    <Modal title={`Migrate ${guestName(guest)}`} onClose={onClose}>
      <form onSubmit={submit}>
        <ErrorBox error={error} />
        {!check && !error && <p className="muted">Checking where it can go…</p>}
        {check && (
          <>
            <Field label={`From ${guest.node} to`}>
              <select
                value={target}
                onChange={(e) => setTarget(e.target.value)}
                required
              >
                {check.nodes.map((n) => (
                  <option key={n.name} value={n.name} disabled={!n.allowed}>
                    {n.name}
                    {!n.allowed && ` (${n.reason})`}
                  </option>
                ))}
              </select>
            </Field>
            <ul className="muted">
              {check.running && guest.type === "qemu" && (
                <li>It keeps running while it moves (live migration).</li>
              )}
              {check.running && guest.type === "lxc" && (
                <li>The container restarts on the new node.</li>
              )}
              {check.localDisks.length > 0 && (
                <li>
                  Its local disks move with it: {check.localDisks.join(", ")}.
                </li>
              )}
              {check.localResources.length > 0 && (
                <li>
                  Local resources may block it:{" "}
                  {check.localResources.join(", ")}.
                </li>
              )}
              {check.ha && <li>Proxmox HA manages it and moves it.</li>}
            </ul>
            <FitCheck cluster={cluster} node={target} vmid={guest.vmid} />
          </>
        )}
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" type="submit" disabled={busy || !target}>
            <MoveRight size={16} aria-hidden="true" />
            Migrate
          </button>
        </div>
      </form>
    </Modal>
  );
}

function SnapshotDialog({
  guest,
  onClose,
  onTake,
}: {
  guest: Guest;
  onClose: () => void;
  onTake: (body: {
    name: string;
    description: string;
    ram: boolean;
  }) => Promise<void>;
}) {
  const [name, setName] = useState(""),
    [description, setDescription] = useState(""),
    [ram, setRam] = useState(false),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const invalid = name ? snapshotNameError(name) : "";
  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      await onTake({ name, description, ram });
    } catch (err) {
      setError(message(err));
      setBusy(false);
    }
  }
  return (
    <Modal title={`Take a Snapshot of ${guestName(guest)}`} onClose={onClose}>
      <form onSubmit={submit}>
        <ErrorBox error={error} />
        <Field
          helpDoc="proxmox"
          label="Name"
          hint={invalid || "Such as before-upgrade."}
        >
          <input
            value={name}
            onChange={(e) => setName(e.target.value)}
            required
            autoFocus
          />
        </Field>
        <Field label="Description">
          <textarea
            value={description}
            onChange={(e) => setDescription(e.target.value)}
            rows={3}
          />
        </Field>
        {guest.type === "qemu" && guest.status === "running" && (
          <label className="check">
            <input
              type="checkbox"
              checked={ram}
              onChange={(e) => setRam(e.target.checked)}
            />
            Include memory, so a rollback resumes it where it was
          </label>
        )}
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button
            className="primary"
            type="submit"
            disabled={busy || !name || !!invalid}
          >
            Take Snapshot
          </button>
        </div>
      </form>
    </Modal>
  );
}
