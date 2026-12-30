// A cloud server's details (docs/CLOUD.md, "Servers"): what it is, costs
// and holds, its Flow, its snapshots, its labels and upkeep, and every
// change it can be asked. The API checks each change again.
import { useEffect, useState, type FormEvent, type ReactNode } from "react";
import {
  Camera,
  LifeBuoy,
  Play,
  Power,
  RotateCcw,
  RotateCw,
  Scaling,
  ShieldCheck,
  Trash2,
} from "lucide-react";
import { api, message } from "../../lib/api";
import { useLive } from "../../lib/live";
import { formatDate, formatDateTime } from "../../lib/datetime";
import {
  BreakableName,
  ErrorBox,
  Field,
  Modal,
  TableWrap,
} from "../../components/ui";
import ActionGroup from "../../components/ActionGroup";
import type { RowAction } from "../../components/RowMenu";
import { Ago, Facts, Panel, Status } from "../../components/workspace";
import { formatTags, resourceName, type Resource } from "./account";
import {
  changeBlock,
  changeLabels,
  destroyBlock,
  interrupts,
  kindHelp,
  kindLabels,
  kindTone,
  lifecycleLabel,
  memory,
  money,
  setupEvents,
  setupLabel,
  setupTone,
  size,
  statusLabel,
  statusTone,
  ttlChoices,
  type Catalog,
  type ChangeKind,
  type CloudServer,
  type Connection,
} from "./model";

export function ServerDialog({
  server: s,
  connection,
  abilities,
  paused,
  onClose,
  onOpenServer,
  onChanged,
}: {
  server: CloudServer;
  connection: Connection | undefined;
  /** What the provider's API can do to a server. */
  abilities: string[];
  /** The kill switch is on. */
  paused: boolean;
  onClose: () => void;
  onOpenServer?: (id: string) => void;
  onChanged: () => Promise<void>;
}) {
  const [error, setError] = useState(""),
    [busy, setBusy] = useState(false),
    [destroying, setDestroying] = useState(false),
    [changing, setChanging] = useState<{
      kind: ChangeKind;
      snapshot?: Resource;
    } | null>(null),
    [snapshots, setSnapshots] = useState<Resource[]>([]);
  const managed = s.kind === "managed";
  async function readSnapshots() {
    try {
      const r = await api<{ resources: Resource[] }>(
        `/cloud/resources?kind=snapshot&server=${s.id}`,
      );
      setSnapshots(r.resources);
    } catch {
      setSnapshots([]);
    }
  }
  useEffect(() => {
    void readSnapshots();
  }, [s.id]);
  useLive(["api:/cloud"], readSnapshots);
  const block = (kind: ChangeKind) =>
    changeBlock(s, connection, paused, kind, abilities);
  async function send(path: string, body?: unknown) {
    setBusy(true);
    try {
      await api(`/cloud/servers/${s.id}/${path}`, "POST", body);
      setError("");
      await onChanged();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const done = () => {
    onClose();
    void onChanged();
  };
  if (changing)
    return (
      <ChangeDialog
        server={s}
        kind={changing.kind}
        snapshot={changing.snapshot}
        reinstalls={abilities.includes("reinstall")}
        onClose={() => setChanging(null)}
        onDone={done}
      />
    );
  if (destroying)
    return (
      <DestroyDialog
        server={s}
        canSnapshot={abilities.includes("snapshot") && !s.poolId}
        onClose={() => setDestroying(false)}
        onDone={done}
      />
    );
  const power: ChangeKind = s.status === "off" ? "start" : "stop";
  const action = (
    kind: ChangeKind,
    icon: RowAction["icon"],
    snapshot?: Resource,
  ): RowAction => ({
    label: changeLabels[kind],
    icon,
    disabled: !!block(kind),
    reason: block(kind),
    showReason: true,
    onSelect: () => setChanging({ kind, snapshot }),
  });
  const why = destroyBlock(s, connection, paused);
  const tags = formatTags(s.tags);
  return (
    <Modal title={s.name} onClose={onClose} wide>
      <ErrorBox error={error} />
      <p>
        <Status tone={statusTone(s.status)}>{statusLabel(s.status)}</Status>{" "}
        <Status tone={kindTone(s.kind)}>{kindLabels[s.kind]}</Status>{" "}
        <span className="muted">{kindHelp[s.kind]}</span>
      </p>
      {s.rescue && (
        <p className="notice" role="note">
          The server runs its rescue system. End Rescue System starts it from
          its own disk again.
        </p>
      )}
      {s.expiresAt && (
        <p className="notice" role="note">
          WeManageIt destroys this server <Ago at={s.expiresAt} />, on{" "}
          {formatDateTime(s.expiresAt)}.
        </p>
      )}
      <div className="cl-half cl-top">
        <Panel title="What It Is">
          <Facts
            items={[
              ["Connection", s.connection],
              [
                "Provider ID",
                <span className="mono">{s.externalId || "—"}</span>,
              ],
              lifecycleLabel(s.state)
                ? ["WeManageIt", lifecycleLabel(s.state)]
                : ["WeManageIt", undefined],
              [
                "Pool",
                s.poolName
                  ? s.drainAt
                    ? `${s.poolName} · Draining`
                    : s.poolName
                  : undefined,
              ],
              [
                "Managed by IaC",
                s.managedBy
                  ? `${s.managedBy.project} / ${s.managedBy.environment}: ${s.managedBy.address}`
                  : undefined,
              ],
              ["Location", s.location],
              ["Image", s.image],
              ["Public IPv4", <span className="mono">{s.ipv4 || "—"}</span>],
              ["Public IPv6", <span className="mono">{s.ipv6 || "—"}</span>],
              ["Tags", tags ? <BreakableName name={tags} /> : "None"],
              [
                "Protection",
                [
                  s.providerProtected && "Provider delete protection",
                  s.protected && "Protected in WeManageIt",
                ]
                  .filter(Boolean)
                  .join(", ") || "None",
              ],
              ["Created By", s.createdBy || undefined],
              ["Seen", s.seenAt ? <Ago at={s.seenAt} /> : "—"],
            ]}
          />
        </Panel>
        <div>
          <Panel title="What It Costs and Holds">
            <Facts
              items={[
                ["Size", `${s.type}, ${size(s)}`],
                ["Estimated Monthly", money(s.monthly, s.currency)],
                [
                  "Earned",
                  Number(s.revenue) > 0
                    ? `${s.revenue} ${s.currency} a month`
                    : undefined,
                ],
                ["Volumes", String(s.volumes)],
                [
                  "Guests",
                  s.host
                    ? `${s.host.guests}, with ${memory(s.host.usedMb)} of ${memory(s.host.memoryMb)} given`
                    : undefined,
                ],
                ["Players", s.host ? String(s.host.players) : undefined],
                ["Free Ports", s.host ? String(s.host.freePorts) : undefined],
                [
                  "Takes New Guests",
                  s.host
                    ? s.host.maintenance
                      ? "No, in maintenance"
                      : "Yes"
                    : undefined,
                ],
                ["Reported", s.host ? <Ago at={s.host.at} /> : undefined],
              ]}
            />
          </Panel>
          {s.flowId && (
            <Panel title="Its Flow">
              <p>
                <Status tone={setupTone(s.setup)}>
                  {setupEvents[s.setupEvent] ?? "Setting Up"}:{" "}
                  {setupLabel(s) || "Waiting to Start"}
                </Status>
              </p>
              {s.setupMessage && <p>{s.setupMessage}</p>}
              <div className="row-actions">
                <a
                  className="button"
                  href={
                    `#Flows?flow=${encodeURIComponent(s.flowId)}` +
                    (s.setupRun ? `&run=${encodeURIComponent(s.setupRun)}` : "")
                  }
                >
                  Open Run
                </a>
                {s.setup === "failed" &&
                  s.setupEvent !== "leave" &&
                  s.state === "enrolled" && (
                    <button
                      type="button"
                      disabled={busy}
                      onClick={() => void send("setup")}
                    >
                      Run Again
                    </button>
                  )}
              </div>
            </Panel>
          )}
        </div>
      </div>
      {managed && (
        <Panel
          className="cl-gap"
          title="Snapshots"
          detail={
            s.snapshotHours
              ? `Every ${s.snapshotHours === 24 ? "day" : "week"}, keeps ${s.snapshotKeep}.` +
                (s.snapshotNext
                  ? ` The next is on ${formatDateTime(s.snapshotNext)}.`
                  : "")
              : "Not taken on a schedule."
          }
          flush
          action={
            !block("snapshot") && (
              <button
                type="button"
                onClick={() => setChanging({ kind: "snapshot" })}
              >
                <Camera size={16} aria-hidden="true" /> Take Snapshot
              </button>
            )
          }
        >
          {snapshots.length === 0 ? (
            <p className="panel-note muted">None yet.</p>
          ) : (
            <TableWrap label="Snapshots of the server">
              <table>
                <thead>
                  <tr>
                    <th>Snapshot</th>
                    <th>Size</th>
                    <th>Estimated Monthly</th>
                    <th aria-label="Actions" />
                  </tr>
                </thead>
                <tbody>
                  {snapshots.map((x) => (
                    <tr key={x.id}>
                      <td>
                        <BreakableName name={resourceName(x)} />
                        <small>
                          {x.created && formatDate(x.created)}
                          {x.purpose === "schedule" && " · Scheduled"}
                          {x.status !== "available" && ` · ${x.status}`}
                        </small>
                      </td>
                      <td>
                        {x.sizeGb ? `${Number(x.sizeGb.toFixed(1))} GB` : "—"}
                      </td>
                      <td>{money(x.monthly, x.currency)}</td>
                      <td className="row-actions">
                        {x.origin === "created" &&
                          x.status === "available" &&
                          !block("rebuild") && (
                            <button
                              type="button"
                              aria-label={"Rebuild from it: " + resourceName(x)}
                              onClick={() =>
                                setChanging({ kind: "rebuild", snapshot: x })
                              }
                            >
                              Rebuild From It
                            </button>
                          )}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </TableWrap>
          )}
        </Panel>
      )}
      <Upkeep
        key={s.version}
        server={s}
        connection={connection}
        snapshots={abilities.includes("snapshot")}
        onChanged={onChanged}
      />
      <div className="form-actions">
        {managed && (
          <ActionGroup
            target={s.name}
            variant="header"
            main={[
              ...(!block(power)
                ? [
                    {
                      label: changeLabels[power],
                      icon: power === "start" ? Play : Power,
                      onSelect: () => setChanging({ kind: power }),
                    },
                  ]
                : []),
              ...(!block("reboot")
                ? [
                    {
                      label: changeLabels.reboot,
                      icon: RotateCw,
                      onSelect: () => setChanging({ kind: "reboot" as const }),
                    },
                  ]
                : []),
            ]}
            more={[
              ...(block(power) ? [action(power, Power)] : []),
              action("resize", Scaling),
              ...(abilities.includes("rescue")
                ? [action(s.rescue ? "unrescue" : "rescue", LifeBuoy)]
                : []),
              ...(abilities.includes("rebuild")
                ? [{ ...action("rebuild", RotateCcw), danger: true }]
                : []),
              {
                label: s.protected ? "Remove Protection" : "Protect",
                icon: ShieldCheck,
                disabled: busy,
                onSelect: () =>
                  void send("protect", {
                    protected: !s.protected,
                    version: s.version,
                  }),
              },
              {
                label: "Destroy Server",
                icon: Trash2,
                danger: true,
                disabled: !!why,
                reason: why,
                showReason: true,
                onSelect: () => setDestroying(true),
              },
            ]}
          />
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

/** Upkeep holds a server's labels, its time to live and its snapshot
 * schedule. */
function Upkeep({
  server: s,
  connection,
  snapshots,
  onChanged,
}: {
  server: CloudServer;
  connection: Connection | undefined;
  snapshots: boolean;
  onChanged: () => Promise<void>;
}) {
  const start = {
    role: s.role,
    customer: s.customer,
    game: s.game,
    // -1 leaves the time to live as it is.
    ttlHours: s.expiresAt ? -1 : 0,
    snapshotHours: s.snapshotHours,
    snapshotKeep: s.snapshotKeep || 7,
  };
  const [v, setV] = useState(start),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const set = (p: Partial<typeof start>) => setV({ ...v, ...p });
  const managed = s.kind === "managed";
  const changed = JSON.stringify(v) !== JSON.stringify(start);
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      await api(`/cloud/servers/${s.id}/details`, "PUT", {
        ...v,
        version: s.version,
      });
      setError("");
      await onChanged();
    } catch (e) {
      setError(message(e));
    }
    setBusy(false);
  }
  const text = (key: "role" | "customer" | "game", label: string) => (
    <Field label={label}>
      <input
        value={v[key]}
        maxLength={80}
        onChange={(e) => set({ [key]: e.target.value })}
      />
    </Field>
  );
  return (
    <Panel
      className="cl-gap"
      title="Labels and Upkeep"
      detail="Costs can be grouped by the labels. They stay in WeManageIt."
    >
      <form onSubmit={save}>
        <ErrorBox error={error} />
        <div className="form-grid">
          {text("role", "Role")}
          {text("customer", "Customer")}
          {text("game", "Game")}
          {managed && !s.poolId && (
            <Field label="Destroy It After">
              <select
                value={v.ttlHours}
                disabled={!connection?.destroy}
                onChange={(e) => set({ ttlHours: Number(e.target.value) })}
              >
                {s.expiresAt && (
                  <option value={-1}>
                    As Set, {formatDateTime(s.expiresAt)}
                  </option>
                )}
                {ttlChoices.map(([hours, label]) => (
                  <option key={hours} value={hours}>
                    {hours ? label + " From Now" : label}
                  </option>
                ))}
              </select>
            </Field>
          )}
          {managed && snapshots && (
            <>
              <Field label="Take a Snapshot">
                <select
                  value={v.snapshotHours}
                  disabled={!connection?.actions}
                  onChange={(e) =>
                    set({ snapshotHours: Number(e.target.value) })
                  }
                >
                  <option value={0}>Never</option>
                  <option value={24}>Every Day</option>
                  <option value={168}>Every Week</option>
                </select>
              </Field>
              {v.snapshotHours > 0 && (
                <Field label="Snapshots to Keep">
                  <input
                    type="number"
                    min={1}
                    max={30}
                    value={v.snapshotKeep}
                    onChange={(e) =>
                      set({ snapshotKeep: Number(e.target.value) })
                    }
                  />
                </Field>
              )}
            </>
          )}
        </div>
        {v.snapshotHours > 0 && !connection?.destroy && (
          <p>
            Older snapshots are not removed, and stay billed, because this
            connection does not allow destroying.
          </p>
        )}
        {v.ttlHours > 0 && (
          <p>
            The server and its disk are destroyed by themselves when the time is
            up. You may be asked to sign in again.
          </p>
        )}
        {changed && (
          <div className="form-actions">
            <button type="button" onClick={() => setV(start)}>
              Cancel
            </button>
            <button type="submit" className="primary" disabled={busy}>
              Save Details
            </button>
          </div>
        )}
      </form>
    </Panel>
  );
}

function DestroyDialog({
  server: s,
  canSnapshot,
  onClose,
  onDone,
}: {
  server: CloudServer;
  canSnapshot: boolean;
  onClose: () => void;
  onDone: () => void;
}) {
  const [confirm, setConfirm] = useState(""),
    [snapshot, setSnapshot] = useState(false),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function destroy(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      await api(`/cloud/servers/${s.id}/destroy`, "POST", {
        confirm,
        snapshot,
      });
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
        {s.flowId && <p>Its Flow runs first, and must finish.</p>}
        <p className="help-text">
          Before anything is sent, WeManageIt reads the server from the provider
          and checks that its tags prove WeManageIt created it. It may ask you
          to sign in again, and an approval when Cloud settings ask for one.
        </p>
        {canSnapshot && (
          <label className="check">
            <input
              type="checkbox"
              checked={snapshot}
              onChange={(e) => setSnapshot(e.target.checked)}
            />
            Take a Last Snapshot First (billed until you delete it)
          </label>
        )}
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

/** ChangeDialog asks for one change of a server WeManageIt created. What
 * interrupts the server asks for its name typed. */
function ChangeDialog({
  server: s,
  kind,
  snapshot,
  reinstalls,
  onClose,
  onDone,
}: {
  server: CloudServer;
  kind: ChangeKind;
  snapshot?: Resource;
  /** A rebuilt server installs its agent again by itself. */
  reinstalls: boolean;
  onClose: () => void;
  onDone: () => void;
}) {
  const [confirm, setConfirm] = useState(""),
    [type, setType] = useState(""),
    [image, setImage] = useState(""),
    [name, setName] = useState(""),
    [keys, setKeys] = useState<Resource[]>([]),
    [chosenKeys, setChosenKeys] = useState<string[]>([]),
    [catalog, setCatalog] = useState<Catalog | null>(null),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  useEffect(() => {
    if (kind === "resize" || (kind === "rebuild" && !snapshot))
      api<Catalog>(`/cloud/providers/${s.providerId}/catalog`)
        .then(setCatalog)
        .catch((e) => setError(message(e)));
    if (kind === "rescue")
      api<{ resources: Resource[] }>(
        `/cloud/resources?kind=ssh-key&provider=${s.providerId}`,
      )
        .then((r) => setKeys(r.resources))
        .catch((e) => setError(message(e)));
  }, [kind, s.providerId, snapshot]);
  const sizes = (catalog?.types ?? []).filter(
    (t) =>
      t.allowed && !t.deprecated && t.id !== s.type && t.prices[s.location],
  );
  const chosen = sizes.find((t) => t.id === type);
  const typed = !interrupts(kind) || confirm === s.name;
  const complete =
    kind === "resize"
      ? !!chosen
      : kind === "rebuild"
        ? !!snapshot || !!image
        : kind === "rescue"
          ? chosenKeys.length > 0
          : true;
  async function send(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      await api(`/cloud/servers/${s.id}/change`, "POST", {
        kind,
        confirm,
        ...(kind === "resize" ? { type } : {}),
        ...(kind === "rebuild"
          ? snapshot
            ? { snapshotId: snapshot.id }
            : { image }
          : {}),
        ...(kind === "rescue" ? { sshKeys: chosenKeys } : {}),
        ...(kind === "snapshot" ? { name } : {}),
      });
      onDone();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  const titles: Record<ChangeKind, string> = {
    stop: `Stop “${s.name}”?`,
    start: `Start “${s.name}”?`,
    resize: `Resize “${s.name}”`,
    reboot: `Reboot “${s.name}”?`,
    rescue: `Start the Rescue System of “${s.name}”?`,
    unrescue: `End the Rescue System of “${s.name}”?`,
    rebuild: `Rebuild “${s.name}”?`,
    snapshot: `Take a Snapshot of “${s.name}”`,
  };
  const says: Record<ChangeKind, ReactNode> = {
    stop: `${s.connection} shuts the server down cleanly. Everything on it stops until it is started again; the provider may still charge for it while it is off.`,
    start: `${s.connection} powers the server on.`,
    resize:
      "The server changes size at the provider while it is stopped, so what runs on it is down until you start it again. Its disk stays as it is, so it can be resized back.",
    reboot:
      "The server restarts. Everything on it is down for a minute or more.",
    rescue:
      "The server restarts into the provider's rescue system. Everything on it is down until the rescue system is ended.",
    unrescue: "The server restarts from its own disk.",
    rebuild: (
      <>
        Everything on the server&apos;s disk is erased and replaced with{" "}
        {snapshot ? (
          <>
            the snapshot <strong>{resourceName(snapshot)}</strong>
          </>
        ) : (
          "a new system"
        )}
        . Its addresses stay. This cannot be undone.{" "}
        {!snapshot &&
          (reinstalls
            ? "The agent installs itself again."
            : "This provider starts it without the agent; install the agent again by hand.")}
      </>
    ),
    snapshot:
      "The provider copies the server's disk while it runs. Stop the server first when its data must be exactly consistent. A snapshot is billed until it is deleted.",
  };
  return (
    <Modal title={titles[kind]} onClose={onClose}>
      <form onSubmit={send}>
        <ErrorBox error={error} />
        <p>{says[kind]}</p>
        {kind === "resize" && (
          <>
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
        {kind === "rebuild" && !snapshot && (
          <Field label="Image">
            <select
              value={image}
              onChange={(e) => setImage(e.target.value)}
              required
            >
              <option value="">Choose an image</option>
              {(catalog?.images ?? []).map((i) => (
                <option key={i.id} value={i.id}>
                  {i.name}
                </option>
              ))}
            </select>
          </Field>
        )}
        {kind === "rescue" && (
          <fieldset>
            <legend>SSH Keys That May Sign In</legend>
            {!keys.length && (
              <p className="muted">
                The account has none. Add one under Resources first.
              </p>
            )}
            {keys.map((k) => (
              <label className="check" key={k.id}>
                <input
                  type="checkbox"
                  checked={chosenKeys.includes(k.id)}
                  onChange={(e) =>
                    setChosenKeys(
                      e.target.checked
                        ? [...chosenKeys, k.id]
                        : chosenKeys.filter((x) => x !== k.id),
                    )
                  }
                />
                {resourceName(k)}
              </label>
            ))}
          </fieldset>
        )}
        {kind === "snapshot" && (
          <Field label="Name">
            <input
              value={name}
              maxLength={80}
              placeholder={`${s.name} and the time`}
              onChange={(e) => setName(e.target.value)}
            />
          </Field>
        )}
        <p className="help-text">
          Before anything is sent, WeManageIt reads the server from the provider
          and checks its tags and state again
          {kind === "resize" &&
            ", and the connection's rails with the new price"}
          . The change calendar is asked, and an approval when Cloud settings
          ask for one.
          {interrupts(kind) && " It may ask you to sign in again."}
        </p>
        {interrupts(kind) && (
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
            className={interrupts(kind) ? "danger" : "primary"}
            disabled={busy || !typed || !complete}
          >
            {changeLabels[kind]}
          </button>
        </div>
      </form>
    </Modal>
  );
}
