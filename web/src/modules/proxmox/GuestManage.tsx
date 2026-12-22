import { lazy, Suspense, useEffect, useState, type FormEvent } from "react";
import { FitCheck } from "./Capacity";
import { api, message } from "../../lib/api";
import { ErrorBox, Field, Modal } from "../../components/ui";
import { Panel, Status } from "../../components/workspace";
import { JobDialog, type Job } from "../jobs/Executions";
import type { ConnectionState } from "../terminals/TerminalView";
import {
  configChange,
  guestName,
  needsRestart,
  type Checklist,
  type Guest,
  type GuestConfig,
  type StartOrder,
} from "./model";
import { OpenView } from "../../lib/pagewidth";

const TerminalView = lazy(() => import("../terminals/TerminalView"));

type Accepted = Job & { operation?: string; status?: string };

// useQueued follows what a change queued: its execution, or a note that it
// waits for a second administrator.
function useQueued(onDone: () => void) {
  const [job, setJob] = useState(""),
    [note, setNote] = useState("");
  function accepted(a: Accepted) {
    if (a.status === "approval")
      setNote(
        "This waits for another administrator to approve it under Operations.",
      );
    else if (a.id) setJob(a.id);
  }
  const view = (
    <>
      {note && (
        <p className="notice" role="status">
          {note}
        </p>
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
  return { accepted, view };
}

// GuestConfigTab edits a Guest's configuration against the digest Proxmox
// gave, and says which changes wait for a restart.
export function GuestConfigTab({
  cluster,
  guest,
  running,
}: {
  cluster: string;
  guest: Guest;
  running: boolean;
}) {
  const base = `/proxmox/${cluster}/guests/${guest.vmid}`;
  const [cfg, setCfg] = useState<GuestConfig | null>(null),
    [edits, setEdits] = useState<Record<string, string>>({}),
    [newKey, setNewKey] = useState(""),
    [newValue, setNewValue] = useState(""),
    [confirm, setConfirm] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false),
    [disk, setDisk] = useState<{ key: string; mode: "resize" | "move" } | null>(
      null,
    );
  async function load() {
    try {
      setCfg(await api<GuestConfig>(`${base}/config`));
      setEdits({});
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  const queued = useQueued(() => void load());
  useEffect(() => {
    void load();
  }, [base]);
  if (!cfg) return <ErrorBox error={error} />;
  const all = {
    ...edits,
    ...(newKey.trim() ? { [newKey.trim()]: newValue } : {}),
  };
  const change = configChange(cfg.entries, all);
  const changed = Object.keys(change.set).length + change.delete.length > 0;
  const disks = new Set(cfg.disks.map((d) => d.key));
  const dropsDisk = change.delete.some((k) => disks.has(k));
  const restart = [...Object.keys(change.set), ...change.delete].filter((k) =>
    needsRestart(k, running),
  );
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      queued.accepted(
        await api<Accepted>(`${base}/config`, "PUT", {
          digest: cfg!.digest,
          ...change,
          confirm: confirm.trim(),
        }),
      );
      setNewKey("");
      setNewValue("");
      setConfirm("");
      setError("");
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  return (
    <>
      <ErrorBox error={error} />
      {queued.view}
      {cfg.pending.length > 0 && (
        <p className="notice" role="note">
          Waiting for a restart: {cfg.pending.join(", ")}.
        </p>
      )}
      <form onSubmit={save}>
        <Panel
          title="Configuration"
          flush
          meta={cfg.protected ? "Protected from deletion" : undefined}
          action={
            <button type="submit" disabled={!changed || busy}>
              Save Changes
            </button>
          }
        >
          <div className="table-scroll" tabIndex={0}>
            <table aria-label="Configuration">
              <thead>
                <tr>
                  <th>SETTING</th>
                  <th>VALUE</th>
                  <th>WAITING FOR A RESTART</th>
                </tr>
              </thead>
              <tbody>
                {[...cfg.entries]
                  .sort((a, b) => a.key.localeCompare(b.key))
                  .map((e) => (
                    <tr key={e.key}>
                      <td className="mono">{e.key}</td>
                      <td>
                        {e.editable ? (
                          <input
                            aria-label={e.key}
                            type={e.secret ? "password" : "text"}
                            autoComplete="off"
                            placeholder={e.secret ? "Set; type to replace" : ""}
                            value={
                              edits[e.key] ??
                              (e.secret ? "" : (e.pending ?? e.value))
                            }
                            onChange={(x) =>
                              setEdits({ ...edits, [e.key]: x.target.value })
                            }
                          />
                        ) : (
                          <span className="mono">{e.value}</span>
                        )}
                      </td>
                      <td>
                        {e.delete
                          ? "Removed after a restart"
                          : e.pending !== undefined && e.pending !== ""
                            ? `Was ${e.secret ? "set" : e.value || "empty"}`
                            : ""}
                      </td>
                    </tr>
                  ))}
                <tr>
                  <td>
                    <input
                      aria-label="New setting"
                      placeholder="New setting, e.g. net1"
                      value={newKey}
                      onChange={(e) => setNewKey(e.target.value)}
                    />
                  </td>
                  <td colSpan={2}>
                    <input
                      aria-label="New setting's value"
                      value={newValue}
                      onChange={(e) => setNewValue(e.target.value)}
                    />
                  </td>
                </tr>
              </tbody>
            </table>
          </div>
        </Panel>
        {restart.length > 0 && (
          <p>
            {restart.join(", ")} take effect when {guestName(guest)} restarts.
          </p>
        )}
        {dropsDisk && (
          <Field
            label={`Type the Guest's name, ${guestName(guest)}, to detach or delete a disk`}
          >
            <input
              value={confirm}
              autoComplete="off"
              onChange={(e) => setConfirm(e.target.value)}
            />
          </Field>
        )}
        <p className="help-text">
          Empty a value to remove the setting. Secrets are never shown; leave
          them empty to keep them.
        </p>
      </form>
      <Panel title="Disks" flush>
        <div className="table-scroll" tabIndex={0}>
          <table aria-label="Disks">
            <thead>
              <tr>
                <th>DISK</th>
                <th>VOLUME</th>
                <th>SIZE</th>
                <th aria-label="Actions" />
              </tr>
            </thead>
            <tbody>
              {cfg.disks.map((d) => (
                <tr key={d.key}>
                  <td>
                    {d.key}
                    {d.unused && <small>Detached</small>}
                  </td>
                  <td className="mono">{d.volume}</td>
                  <td>{d.size || "—"}</td>
                  <td className="row-actions">
                    {!d.media && !d.unused && (
                      <>
                        <button
                          type="button"
                          onClick={() =>
                            setDisk({ key: d.key, mode: "resize" })
                          }
                        >
                          Grow Disk
                        </button>
                        <button
                          type="button"
                          onClick={() => setDisk({ key: d.key, mode: "move" })}
                        >
                          Move Disk
                        </button>
                      </>
                    )}
                  </td>
                </tr>
              ))}
              {cfg.disks.length === 0 && (
                <tr>
                  <td colSpan={4} className="muted">
                    No disks.
                  </td>
                </tr>
              )}
            </tbody>
          </table>
        </div>
      </Panel>
      {disk && (
        <DiskDialog
          base={base}
          disk={disk.key}
          mode={disk.mode}
          onClose={() => setDisk(null)}
          onQueued={(a) => {
            setDisk(null);
            queued.accepted(a);
          }}
        />
      )}
    </>
  );
}

function DiskDialog({
  base,
  disk,
  mode,
  onClose,
  onQueued,
}: {
  base: string;
  disk: string;
  mode: "resize" | "move";
  onClose: () => void;
  onQueued: (a: Accepted) => void;
}) {
  const [value, setValue] = useState(""),
    [error, setError] = useState("");
  async function submit(e: FormEvent) {
    e.preventDefault();
    try {
      onQueued(
        await api<Accepted>(
          `${base}/disks/${mode}`,
          "POST",
          mode === "resize"
            ? { disk, size: value.trim() }
            : { disk, storage: value.trim() },
        ),
      );
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <Modal
      title={mode === "resize" ? `Grow ${disk}` : `Move ${disk}`}
      onClose={onClose}
    >
      <form onSubmit={submit}>
        <ErrorBox error={error} />
        <Field
          label={mode === "resize" ? "New Size" : "Target Storage"}
          hint={
            mode === "resize"
              ? "A size such as 64G, or +16G to add to it. Disks only grow."
              : "Storage on the Guest's node."
          }
        >
          <input
            value={value}
            required
            onChange={(e) => setValue(e.target.value)}
          />
        </Field>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button type="submit" disabled={!value.trim()}>
            {mode === "resize" ? "Grow Disk" : "Move Disk"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

// GuestConsoleTab opens the Guest's console through Core: Proxmox's own
// terminal, or the host agent when Proxmox refuses.
export function GuestConsoleTab({
  cluster,
  guest,
  running,
}: {
  cluster: string;
  guest: Guest;
  running: boolean;
}) {
  const [session, setSession] = useState<{
      id: string;
      path: string;
      note: string;
    } | null>(null),
    [state, setState] = useState<ConnectionState | "">(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function open(path: "" | "agent") {
    setBusy(true);
    try {
      const r = await api<{
        terminal: { id: string };
        path: string;
        note: string;
      }>(`/proxmox/${cluster}/guests/${guest.vmid}/console`, "POST", {
        path,
        cols: 120,
        rows: 32,
      });
      setSession({ id: r.terminal.id, path: r.path, note: r.note });
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  async function close() {
    if (session)
      await api(`/terminals/${session.id}`, "DELETE").catch(() => undefined);
    setSession(null);
    setState("");
  }
  return (
    <Panel
      title="Console"
      meta={
        session
          ? session.path === "agent"
            ? "Through the host agent"
            : "Through Proxmox"
          : undefined
      }
      action={
        session ? (
          <button type="button" onClick={() => void close()}>
            Close Console
          </button>
        ) : (
          <>
            <button
              type="button"
              disabled={!running || busy}
              onClick={() => void open("")}
            >
              Open Console
            </button>
            <button
              type="button"
              disabled={!running || busy}
              onClick={() => void open("agent")}
            >
              Open Through Host Agent
            </button>
          </>
        )
      }
    >
      <ErrorBox error={error} />
      {!running && (
        <p className="panel-note">
          Start {guestName(guest)} to open its console.
        </p>
      )}
      {session?.note && (
        <p className="notice" role="note">
          {session.note}
        </p>
      )}
      {session && <OpenView name="Proxmox/Console" />}
      {session && (
        <>
          {state && state !== "connected" && (
            <Status tone={state === "connecting" ? "warn" : "neutral"}>
              {state}
            </Status>
          )}
          <Suspense
            fallback={<p className="panel-note">Loading the terminal…</p>}
          >
            <TerminalView
              id={session.id}
              attempt={0}
              onState={(s) => setState(s)}
            />
          </Suspense>
        </>
      )}
      <p className="help-text">
        The console is a session under Terminals, recorded in the audit log.
        {guest.type === "qemu" &&
          " A virtual machine needs a serial console (serial0: socket) for it."}
      </p>
    </Panel>
  );
}

// CloneDialog clones a Guest, or makes a Guest from a template.
export function CloneDialog({
  cluster,
  guest,
  nodes,
  onClose,
  onQueued,
}: {
  cluster: string;
  guest: Guest;
  nodes: string[];
  onClose: () => void;
  onQueued: (a: Accepted) => void;
}) {
  const [name, setName] = useState(`${guestName(guest)}-copy`),
    [vmid, setVmid] = useState(""),
    [target, setTarget] = useState(guest.node),
    [full, setFull] = useState(true),
    [storage, setStorage] = useState(""),
    [error, setError] = useState("");
  async function submit(e: FormEvent) {
    e.preventDefault();
    try {
      onQueued(
        await api<Accepted>(
          `/proxmox/${cluster}/guests/${guest.vmid}/clone`,
          "POST",
          {
            name: name.trim(),
            vmid: Number(vmid) || 0,
            target,
            full,
            storage: storage.trim(),
          },
        ),
      );
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <Modal
      title={
        guest.template
          ? `New Guest From ${guestName(guest)}`
          : `Clone ${guestName(guest)}`
      }
      onClose={onClose}
    >
      <form onSubmit={submit}>
        <ErrorBox error={error} />
        <Field label="Name">
          <input
            value={name}
            required
            onChange={(e) => setName(e.target.value)}
          />
        </Field>
        <Field label="ID" hint="Empty takes the next free ID.">
          <input
            inputMode="numeric"
            value={vmid}
            onChange={(e) => setVmid(e.target.value)}
          />
        </Field>
        <Field label="Node">
          <select value={target} onChange={(e) => setTarget(e.target.value)}>
            {nodes.map((n) => (
              <option key={n}>{n}</option>
            ))}
          </select>
        </Field>
        <label className="check">
          <input
            type="checkbox"
            checked={full}
            onChange={(e) => setFull(e.target.checked)}
          />
          Full copy (a linked clone needs the template and its storage)
        </label>
        <Field label="Storage" hint="Empty keeps the source's storage.">
          <input value={storage} onChange={(e) => setStorage(e.target.value)} />
        </Field>
        <FitCheck
          cluster={cluster}
          node={target}
          cores={guest.maxCpu}
          memoryMiB={Math.round(guest.maxMem / 1048576)}
          diskGiB={full ? Math.round(guest.maxDisk / 1073741824) : 0}
          storage={storage.trim()}
        />
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button type="submit">
            {guest.template ? "Create Guest" : "Clone"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

// DeleteDialog deletes a Guest, through the decommission checklist: each
// item that refers to the Guest is kept or removed after it is gone.
export function DeleteDialog({
  cluster,
  guest,
  onClose,
  onQueued,
}: {
  cluster: string;
  guest: Guest;
  onClose: () => void;
  onQueued: (a: Accepted) => void;
}) {
  const base = `/proxmox/${cluster}/guests/${guest.vmid}`;
  const [list, setList] = useState<Checklist | null>(null),
    [remove, setRemove] = useState<Set<string>>(new Set()),
    [purge, setPurge] = useState(true),
    [unreferenced, setUnreferenced] = useState(false),
    [typed, setTyped] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  useEffect(() => {
    void api<Checklist>(`${base}/decommission`)
      .then((l) => {
        setList(l);
        setRemove(
          new Set(l.items.filter((i) => i.removable).map((i) => i.key)),
        );
      })
      .catch((e) => setError(message(e)));
  }, [base]);
  const name = guestName(guest);
  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      onQueued(
        await api<Accepted>(`${base}/decommission`, "POST", {
          confirm: typed.trim(),
          purge,
          destroyUnreferencedDisks: unreferenced,
          remove: [...remove],
        }),
      );
    } catch (err) {
      setError(message(err));
      setBusy(false);
    }
  }
  return (
    <Modal title={`Delete ${name}`} onClose={onClose} wide role="alertdialog">
      <form onSubmit={submit}>
        <ErrorBox error={error} />
        <p>
          Deleting {name} removes its disks in Proxmox. It cannot be undone.
          Choose what else goes with it.
        </p>
        {list && (
          <div className="table-scroll" tabIndex={0}>
            <table aria-label="Connected records">
              <thead>
                <tr>
                  <th>REMOVE</th>
                  <th>RECORD</th>
                  <th>WHERE</th>
                </tr>
              </thead>
              <tbody>
                {list.items.map((i) => (
                  <tr key={i.key}>
                    <td>
                      <input
                        type="checkbox"
                        aria-label={`Remove ${i.label}`}
                        disabled={!i.removable}
                        checked={remove.has(i.key)}
                        onChange={(e) => {
                          const next = new Set(remove);
                          if (e.target.checked) next.add(i.key);
                          else next.delete(i.key);
                          setRemove(next);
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
                {list.items.length === 0 && (
                  <tr>
                    <td colSpan={3} className="muted">
                      Nothing else refers to {name}.
                    </td>
                  </tr>
                )}
              </tbody>
            </table>
          </div>
        )}
        {list && list.skipped.length > 0 && (
          <p>Not checked: {list.skipped.join("; ")}.</p>
        )}
        <label className="check">
          <input
            type="checkbox"
            checked={purge}
            onChange={(e) => setPurge(e.target.checked)}
          />
          Also remove it from Proxmox backup jobs, replication and HA
        </label>
        <label className="check">
          <input
            type="checkbox"
            checked={unreferenced}
            onChange={(e) => setUnreferenced(e.target.checked)}
          />
          Also delete disks on storage that its configuration no longer lists
        </label>
        <Field label={`Type the Guest's name, ${name}, to confirm`}>
          <input
            value={typed}
            autoComplete="off"
            required
            onChange={(e) => setTyped(e.target.value)}
          />
        </Field>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button
            className="danger"
            type="submit"
            disabled={busy || typed.trim() !== name || !list}
          >
            Delete Guest
          </button>
        </div>
      </form>
    </Modal>
  );
}

// StartOrderDialog sets a Guest's start on boot, order, delays and the
// Guests it waits for.
export function StartOrderDialog({
  cluster,
  guest,
  onClose,
  onQueued,
}: {
  cluster: string;
  guest: Guest;
  onClose: () => void;
  onQueued: (a: Accepted) => void;
}) {
  const [order, setOrder] = useState<StartOrder | null>(null),
    [onBoot, setOnBoot] = useState(false),
    [pos, setPos] = useState(""),
    [up, setUp] = useState(""),
    [down, setDown] = useState(""),
    [deps, setDeps] = useState<{ dependsOn: number; waitSeconds: number }[]>(
      [],
    ),
    [error, setError] = useState("");
  useEffect(() => {
    void api<StartOrder>(`/proxmox/${cluster}/start-order`)
      .then((o) => {
        setOrder(o);
        const me = o.guests.find((g) => g.vmid === guest.vmid);
        if (me) {
          setOnBoot(me.onBoot);
          setPos(me.order ? String(me.order) : "");
          setUp(me.up ? String(me.up) : "");
          setDown(me.down ? String(me.down) : "");
          setDeps(me.dependsOn);
        }
      })
      .catch((e) => setError(message(e)));
  }, [cluster, guest.vmid]);
  async function submit(e: FormEvent) {
    e.preventDefault();
    try {
      onQueued(
        await api<Accepted>(
          `/proxmox/${cluster}/guests/${guest.vmid}/start-order`,
          "PUT",
          {
            onBoot,
            order: Number(pos) || 0,
            up: Number(up) || 0,
            down: Number(down) || 0,
            dependsOn: deps,
          },
        ),
      );
    } catch (err) {
      setError(message(err));
    }
  }
  const others = order?.guests.filter((g) => g.vmid !== guest.vmid) ?? [];
  return (
    <Modal title={`Start Order of ${guestName(guest)}`} onClose={onClose}>
      <form onSubmit={submit}>
        <ErrorBox error={error} />
        <label className="check">
          <input
            type="checkbox"
            checked={onBoot}
            onChange={(e) => setOnBoot(e.target.checked)}
          />
          Start when the node boots
        </label>
        <Field label="Order" hint="Lower starts first; empty starts last.">
          <input
            inputMode="numeric"
            value={pos}
            onChange={(e) => setPos(e.target.value)}
          />
        </Field>
        <Field label="Wait After Start (Seconds)">
          <input
            inputMode="numeric"
            value={up}
            onChange={(e) => setUp(e.target.value)}
          />
        </Field>
        <Field label="Wait For Shutdown (Seconds)">
          <input
            inputMode="numeric"
            value={down}
            onChange={(e) => setDown(e.target.value)}
          />
        </Field>
        <Field
          label="Waits For"
          hint="During a planned reboot, this Guest starts once these run and are healthy."
        >
          <select
            multiple
            value={deps.map((d) => String(d.dependsOn))}
            onChange={(e) =>
              setDeps(
                [...e.target.selectedOptions].map((o) => ({
                  dependsOn: Number(o.value),
                  waitSeconds:
                    deps.find((d) => d.dependsOn === Number(o.value))
                      ?.waitSeconds ?? 300,
                })),
              )
            }
          >
            {others.map((g) => (
              <option key={g.vmid} value={g.vmid}>
                {g.vmid} {g.name}
              </option>
            ))}
          </select>
        </Field>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button type="submit" disabled={!order}>
            Save Start Order
          </button>
        </div>
      </form>
    </Modal>
  );
}

// ConvertDialog makes a stopped Guest a template.
export function ConvertDialog({
  cluster,
  guest,
  onClose,
  onQueued,
}: {
  cluster: string;
  guest: Guest;
  onClose: () => void;
  onQueued: (a: Accepted) => void;
}) {
  const [typed, setTyped] = useState(""),
    [error, setError] = useState("");
  const name = guestName(guest);
  async function submit(e: FormEvent) {
    e.preventDefault();
    try {
      onQueued(
        await api<Accepted>(
          `/proxmox/${cluster}/guests/${guest.vmid}/convert`,
          "POST",
          { confirm: typed.trim() },
        ),
      );
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <Modal title={`Convert ${name} to a Template`} onClose={onClose}>
      <form onSubmit={submit}>
        <ErrorBox error={error} />
        <p>
          A template cannot be started. New Guests are made from it by cloning;
          it does not become a Guest again.
        </p>
        <Field label={`Type the Guest's name, ${name}, to confirm`}>
          <input
            value={typed}
            autoComplete="off"
            onChange={(e) => setTyped(e.target.value)}
          />
        </Field>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button
            className="danger"
            type="submit"
            disabled={typed.trim() !== name}
          >
            Convert
          </button>
        </div>
      </form>
    </Modal>
  );
}

// useGuestManagement holds the clone, convert, delete and start-order
// dialogs for a Guest page.
export function useGuestManagement(cluster: string, onDone: () => void) {
  const [open, setOpen] = useState<{
    kind: "clone" | "convert" | "delete" | "start";
    guest: Guest;
    nodes: string[];
  } | null>(null);
  const queued = useQueued(onDone);
  const done = (a: Accepted) => {
    setOpen(null);
    queued.accepted(a);
  };
  const close = () => setOpen(null);
  const dialogs = (
    <>
      {queued.view}
      {open?.kind === "clone" && (
        <CloneDialog
          cluster={cluster}
          guest={open.guest}
          nodes={open.nodes}
          onClose={close}
          onQueued={done}
        />
      )}
      {open?.kind === "convert" && (
        <ConvertDialog
          cluster={cluster}
          guest={open.guest}
          onClose={close}
          onQueued={done}
        />
      )}
      {open?.kind === "delete" && (
        <DeleteDialog
          cluster={cluster}
          guest={open.guest}
          onClose={close}
          onQueued={done}
        />
      )}
      {open?.kind === "start" && (
        <StartOrderDialog
          cluster={cluster}
          guest={open.guest}
          onClose={close}
          onQueued={done}
        />
      )}
    </>
  );
  return {
    open: (
      kind: "clone" | "convert" | "delete" | "start",
      guest: Guest,
      nodes: string[] = [],
    ) => setOpen({ kind, guest, nodes }),
    dialogs,
  };
}
