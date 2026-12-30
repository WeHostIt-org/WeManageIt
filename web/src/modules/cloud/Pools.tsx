// Cloud pools (docs/CLOUD.md, "Pools"): groups of servers of one size on
// one connection, their autoscaling policy, what each would cost at its
// maximum against the connection's rails, and every decision the
// autoscaler took, including deciding not to act.
import { useEffect, useState, type FormEvent } from "react";
import { Archive, Lock, Pause, Pencil, Play, Plus } from "lucide-react";
import { api, message } from "../../lib/api";
import { usePhone } from "./phone";
import {
  BreakableName,
  Empty,
  ErrorBox,
  Field,
  Modal,
  TableWrap,
} from "../../components/ui";
import { confirmAction } from "../../components/ConfirmDialog";
import {
  Ago,
  Facts,
  MetricStrip,
  Panel,
  Status,
  Tabs,
} from "../../components/workspace";
import ActionGroup from "../../components/ActionGroup";
import {
  browserZone,
  formatDateTime,
  shownZone,
  timeZones,
  wallTime,
  weekdayOrder,
  formatFields,
} from "../../lib/datetime";
import { formatTags, parseTags } from "./account";
import { FlowField, LabelFields, NetworkFields, useChoices } from "./Create";
import {
  emptyPool,
  eventLabels,
  eventTone,
  firstPage,
  modeHelp,
  modeLabels,
  modeTone,
  poolProblem,
  poolStatus,
  poolToInput,
  memory,
  metricLabels,
  noPolicy,
  poolRoom,
  repeatLabels,
  size,
  statusLabel,
  statusTone,
  type Catalog,
  type CloudServer,
  type Connection,
  type Pool,
  type PoolBudget,
  type PoolInput,
  type PoolBackend,
  type PoolMode,
  type PoolPolicy,
  type PoolWindow,
  type ScaleEvent,
} from "./model";
import { loadProjects, type Project } from "../iac/api";

export function PoolsTab({
  pools,
  conns,
  admin,
  onAdd,
  onEdit,
  onOpen,
  onChanged,
  setError,
}: {
  pools: Pool[];
  conns: Connection[];
  admin: boolean;
  onAdd: () => void;
  onEdit: (p: Pool) => void;
  onOpen: (p: Pool) => void;
  onChanged: () => Promise<void>;
  setError: (e: string) => void;
}) {
  const [all, setAll] = useState(false);
  const phone = usePhone();
  if (!pools.length)
    return (
      <Empty
        title="No Pools Yet"
        action={
          admin && conns.length ? (
            <button type="button" onClick={onAdd}>
              Add Pool
            </button>
          ) : undefined
        }
      >
        {admin
          ? conns.length
            ? "A pool keeps servers of one size between a least and a most number, and can scale on the load of its Servers."
            : "Add a provider connection first."
          : "An administrator adds pools here."}
      </Empty>
    );
  async function archive(p: Pool) {
    if (
      !(await confirmAction({
        title: `Archive Pool “${p.name}”?`,
        body: "The pool stops and is hidden. Nothing changes at the provider.",
        confirmLabel: "Archive Pool",
        danger: true,
      }))
    )
      return;
    try {
      await api(`/cloud/pools/${p.id}/archive`, "POST");
      setError("");
    } catch (e) {
      setError(message(e));
    }
    void onChanged();
  }
  const rows = firstPage(pools, phone, all);
  return (
    <>
      <TableWrap label="Cloud pools">
        <table>
          <thead>
            <tr>
              <th>Pool</th>
              <th>State</th>
              <th>Servers</th>
              <th>Last Decision</th>
              <th>Monthly</th>
              {admin && <th aria-label="Actions" />}
            </tr>
          </thead>
          <tbody>
            {rows.map((p) => {
              const st = poolStatus(p);
              return (
                <tr key={p.id}>
                  <td>
                    <button
                      type="button"
                      className="text-button"
                      onClick={() => onOpen(p)}
                    >
                      <strong>
                        <BreakableName name={p.name} />
                      </strong>
                    </button>
                    <small>
                      {p.connection} · {p.type} · {p.location}
                    </small>
                  </td>
                  <td>
                    <Status tone={st.tone}>{st.label}</Status>
                    <small>
                      <Status tone={modeTone(p.mode)}>
                        {modeLabels[p.mode]}
                      </Status>
                      {p.scaleIn && " · Scale-In On"}
                    </small>
                    {p.backend === "iac" && (
                      <small>
                        Through IaC:{" "}
                        {p.iacTarget || "an environment you may not see"} (
                        {p.iacVariable})
                        {p.iacPending && " · Plan Waiting in IaC"}
                      </small>
                    )}
                    {p.state === "stopped" && p.stopReason && (
                      <small>
                        <BreakableName name={p.stopReason} />
                      </small>
                    )}
                  </td>
                  <td>
                    {p.size}
                    <small>
                      {p.minSize} to {p.maxSize}
                      {p.holdUntil && ` · held at ${p.holdSize}`}
                      {!p.holdUntil &&
                        p.least > p.minSize &&
                        ` · at least ${p.least} now`}
                      {p.pending > 0 && ` · ${p.pending} on the way`}
                      {p.draining > 0 && ` · ${p.draining} draining`}
                    </small>
                  </td>
                  <td>
                    {p.decision ? (
                      <BreakableName name={p.decision} />
                    ) : (
                      <span className="muted">None yet</span>
                    )}
                    {p.evaluatedAt && (
                      <small>
                        <Ago at={p.evaluatedAt} />
                      </small>
                    )}
                  </td>
                  <td>
                    {p.monthly} {p.currency}
                    <small>
                      At most {p.atMax} {p.currency}
                    </small>
                  </td>
                  {admin && (
                    <td className="row-actions">
                      <button
                        type="button"
                        className="icon-button"
                        aria-label={"Edit " + p.name}
                        onClick={() => onEdit(p)}
                      >
                        <Pencil size={16} aria-hidden="true" />
                      </button>
                      <button
                        type="button"
                        className="icon-button"
                        aria-label={"Archive " + p.name}
                        disabled={p.size > 0}
                        onClick={() => void archive(p)}
                      >
                        <Archive size={16} aria-hidden="true" />
                      </button>
                    </td>
                  )}
                </tr>
              );
            })}
          </tbody>
        </table>
      </TableWrap>
      {rows.length < pools.length && (
        <p className="panel-note">
          <button type="button" onClick={() => setAll(true)}>
            Show All {pools.length}
          </button>
        </p>
      )}
      {admin && (
        <p className="panel-note">
          <button type="button" onClick={onAdd}>
            <Plus size={16} aria-hidden="true" /> Add Pool
          </button>
        </p>
      )}
    </>
  );
}

const minutes = (n: number) => (n === 1 ? "1 minute" : `${n} minutes`);

const dayNames = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"];
const hour = (h: number) => String(h).padStart(2, "0") + ":00";

/** hoursText says when a pool acts on what it measures. */
export function hoursText(x: PoolPolicy) {
  const days = x.days.length
    ? x.days.map((d) => dayNames[d]).join(", ")
    : "every day";
  if (x.fromHour === x.toHour)
    return x.days.length ? `${days}, all day (${x.timezone})` : "Always";
  return `${hour(x.fromHour)} to ${hour(x.toHour)}, ${days} (${x.timezone})`;
}

export function PoolDetail({
  pool: p,
  servers,
  admin,
  onOpenServer,
  onClose,
  onEdit,
  onChanged,
}: {
  pool: Pool;
  /** The pool's servers. */
  servers: CloudServer[];
  admin: boolean;
  onOpenServer: (id: string) => void;
  onClose: () => void;
  onEdit: () => void;
  onChanged: () => Promise<void>;
}) {
  const [events, setEvents] = useState<ScaleEvent[] | null>(null),
    [error, setError] = useState(""),
    [all, setAll] = useState(false);
  const phone = usePhone();
  useEffect(() => {
    api<ScaleEvent[]>(`/cloud/pools/${p.id}/events`)
      .then(setEvents)
      .catch((e) => setError(message(e)));
  }, [p.id, p.version, p.evaluatedAt]);
  const [busy, setBusy] = useState(false),
    [windows, setWindows] = useState<PoolWindow[]>([]),
    [dialog, setDialog] = useState<"" | "hold" | "window">("");
  const loadWindows = () =>
    api<PoolWindow[]>(`/cloud/pools/${p.id}/windows`)
      .then(setWindows)
      .catch((e) => setError(message(e)));
  useEffect(() => {
    void loadWindows();
  }, [p.id]);
  async function send(path: string, body: unknown) {
    setBusy(true);
    try {
      await api(`/cloud/pools/${p.id}/${path}`, "POST", body);
      setError("");
      await onChanged();
    } catch (e) {
      setError(message(e));
    }
    setBusy(false);
  }
  async function removeWindow(w: PoolWindow) {
    if (
      !(await confirmAction({
        title: `Delete Scheduled Capacity “${w.name}”?`,
        body: "The pool goes back to its own fewest servers at those times.",
        confirmLabel: "Delete Time",
        danger: true,
      }))
    )
      return;
    try {
      await api(`/cloud/pools/${p.id}/windows/${w.id}`, "DELETE");
      setError("");
    } catch (e) {
      setError(message(e));
    }
    void loadWindows();
  }
  async function resume() {
    if (
      !(await confirmAction({
        title: `Resume Autoscaling for “${p.name}”?`,
        body: `It stopped because: ${p.stopReason} Resume only once you have looked at the cause. Its errors and waiting time are cleared.`,
        confirmLabel: "Resume Autoscaling",
      }))
    )
      return;
    setBusy(true);
    try {
      await api(`/cloud/pools/${p.id}/resume`, "POST");
      setError("");
      await onChanged();
    } catch (e) {
      setError(message(e));
    }
    setBusy(false);
  }
  const st = poolStatus(p);
  const rows = firstPage(events ?? [], phone, all);
  const room = poolRoom(servers);
  const x = p.policy;
  if (dialog === "hold")
    return (
      <HoldDialog
        pool={p}
        onClose={() => setDialog("")}
        onDone={() => {
          setDialog("");
          void onChanged();
        }}
      />
    );
  if (dialog === "window")
    return (
      <WindowDialog
        pool={p}
        onClose={() => setDialog("")}
        onDone={() => {
          setDialog("");
          void loadWindows();
        }}
      />
    );
  return (
    <Modal title={p.name} onClose={onClose} wide>
      <ErrorBox error={error} />
      <p>
        <Status tone={st.tone}>{st.label}</Status>{" "}
        <Status tone={modeTone(p.mode)}>{modeLabels[p.mode]}</Status>{" "}
        <span className="muted">{modeHelp[p.mode]}</span>
      </p>
      {p.state === "stopped" && (
        <p className="notice" role="note">
          Autoscaling stopped: {p.stopReason}
        </p>
      )}
      {p.state === "stopped" && admin && (
        <p className="panel-note">
          <button type="button" disabled={busy} onClick={() => void resume()}>
            <Play size={16} aria-hidden="true" /> Resume Autoscaling
          </button>
        </p>
      )}
      {p.holdUntil && (
        <p className="notice" role="note">
          Held at {p.holdSize} {p.holdSize === 1 ? "server" : "servers"} until{" "}
          {formatDateTime(p.holdUntil)} by {p.holdBy}, whatever the pool
          measures.
        </p>
      )}
      {p.paused && (
        <p className="notice" role="note">
          Paused by {p.pausedBy}. The pool adds and removes nothing.
        </p>
      )}
      {admin && p.backend === "cloud" && (
        <ActionGroup
          target={p.name}
          variant="header"
          main={[
            p.holdUntil
              ? {
                  label: "End Hold",
                  icon: Lock,
                  disabled: busy,
                  onSelect: () => void send("hold", { servers: 0, hours: 0 }),
                }
              : {
                  label: "Hold Size",
                  icon: Lock,
                  onSelect: () => setDialog("hold"),
                },
            {
              label: p.paused ? "Let It Go On" : "Pause Pool",
              icon: p.paused ? Play : Pause,
              disabled: busy,
              onSelect: () => void send("pause", { paused: !p.paused }),
            },
          ]}
        />
      )}
      {(room || p.queuedAt) && (
        <MetricStrip
          label="Room in the pool"
          items={[
            ...(room
              ? [
                  {
                    label: "Memory Given",
                    value: room.percent + "%",
                    detail: `${memory(room.freeMb)} free for guests`,
                  },
                  {
                    label: "Guests",
                    value: String(room.guests),
                    detail: `${room.players} players`,
                  },
                  { label: "Free Ports", value: String(room.freePorts) },
                ]
              : []),
            ...(p.queuedAt
              ? [
                  {
                    label: "Waiting Orders",
                    value: String(p.queuedOrders),
                    detail: `${memory(p.queuedMemoryMb)} asked for`,
                  },
                ]
              : []),
          ]}
        />
      )}
      {servers.length > 0 && (
        <>
          <h3>Servers</h3>
          <TableWrap label="Servers of the pool">
            <table>
              <thead>
                <tr>
                  <th>Server</th>
                  <th>State</th>
                  <th>Guests</th>
                  <th>Memory Given</th>
                  <th>Free Ports</th>
                </tr>
              </thead>
              <tbody>
                {servers.map((s) => (
                  <tr key={s.id}>
                    <td>
                      <button
                        type="button"
                        className="text-button"
                        onClick={() => {
                          onClose();
                          onOpenServer(s.id);
                        }}
                      >
                        <BreakableName name={s.name} />
                      </button>
                    </td>
                    <td>
                      <Status tone={s.drainAt ? "warn" : statusTone(s.status)}>
                        {s.drainAt ? "Leaving" : statusLabel(s.status)}
                      </Status>
                      {s.drainAt && (
                        <small>
                          <Ago at={s.drainAt} prefix="Set aside " />
                        </small>
                      )}
                    </td>
                    <td>{s.host ? s.host.guests : "—"}</td>
                    <td>
                      {s.host
                        ? `${memory(s.host.usedMb)} of ${memory(s.host.memoryMb)}`
                        : "—"}
                    </td>
                    <td>{s.host ? s.host.freePorts : "—"}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </TableWrap>
        </>
      )}
      <Panel
        className="cl-gap"
        title="Scheduled Capacity"
        detail="More servers at known busy times."
        flush
        action={
          admin &&
          p.backend === "cloud" && (
            <button type="button" onClick={() => setDialog("window")}>
              <Plus size={16} aria-hidden="true" /> Add Time
            </button>
          )
        }
      >
        {!windows.length ? (
          <p className="panel-note muted">None.</p>
        ) : (
          <TableWrap label="Scheduled capacity">
            <table>
              <thead>
                <tr>
                  <th>Name</th>
                  <th>When</th>
                  <th>At Least</th>
                  {admin && <th aria-label="Actions" />}
                </tr>
              </thead>
              <tbody>
                {windows.map((w) => (
                  <tr key={w.id}>
                    <td>
                      <strong>{w.name}</strong>
                      {w.active && (
                        <small>
                          <Status tone="good">Now</Status>
                        </small>
                      )}
                    </td>
                    <td>
                      {repeatLabels[w.repeats]},{" "}
                      {windowTime(w.startsAt, w.timezone)} to{" "}
                      {windowTime(w.endsAt, w.timezone)}
                      <small>{w.timezone}</small>
                    </td>
                    <td>
                      {w.servers} {w.servers === 1 ? "server" : "servers"}
                    </td>
                    {admin && (
                      <td className="row-actions">
                        <button
                          type="button"
                          aria-label={"Delete " + w.name}
                          onClick={() => void removeWindow(w)}
                        >
                          Delete
                        </button>
                      </td>
                    )}
                  </tr>
                ))}
              </tbody>
            </table>
          </TableWrap>
        )}
      </Panel>
      <h3>Policy</h3>
      <Facts
        items={[
          ["Connection", p.connection],
          ["Size", `${p.type} at ${p.location}`],
          ["Image", p.image],
          [
            "Servers",
            `${p.size} (${p.minSize} to ${p.maxSize}) · ${p.enrolled} enrolled`,
          ],
          [
            "Estimated Monthly",
            `${p.monthly} ${p.currency} now · ${p.atMax} ${p.currency} at most`,
          ],
          [
            "Scale Out",
            `${metricLabels[p.metric]} above ${p.outAbove}% for ${minutes(p.sustainMinutes)}, ${p.maxStep} at a time, then wait ${minutes(p.cooldownOutMinutes)}`,
          ],
          [
            "Scale In",
            p.scaleIn
              ? `Below ${p.inBelow}% for ${minutes(p.sustainMinutes)}, one server at a time after ${minutes(p.cooldownInMinutes)}, drained for ${minutes(p.drainMinutes)}` +
                (x.waitHours
                  ? `, waiting up to ${x.waitHours} hours for its guests to leave`
                  : ", only when it is empty")
              : "Off",
          ],
          [
            "Always Room For",
            x.headroom
              ? `${x.headroom} guests of ${memory(x.guestMemoryMb)}`
              : undefined,
          ],
          [
            "Fewest Free Ports",
            x.minFreePorts ? String(x.minFreePorts) : undefined,
          ],
          [
            "Spend Limits",
            [
              x.dayCap && `${x.dayCap} ${p.currency} a day`,
              x.monthCap && `${x.monthCap} ${p.currency} a month`,
            ]
              .filter(Boolean)
              .join(", ") || undefined,
          ],
          ["Acts", hoursText(x)],
          ["Tags", formatTags(x.tags) || undefined],
          ["Signal", p.signal || "—"],
        ]}
      />
      <h3>Decisions</h3>
      {events && !events.length && <p className="muted">None yet.</p>}
      {events && events.length > 0 && (
        <TableWrap label="Pool decisions">
          <table>
            <thead>
              <tr>
                <th>When</th>
                <th>Decision</th>
                <th>Why</th>
              </tr>
            </thead>
            <tbody>
              {rows.map((e) => (
                <tr key={e.id}>
                  <td>
                    <Ago at={e.at} />
                    <small>{e.actor}</small>
                  </td>
                  <td>
                    <Status tone={eventTone(e.action)}>
                      {eventLabels[e.action]}
                      {e.count > 0 && ` ${e.count}`}
                    </Status>
                    {e.mode && e.action !== "change" && (
                      <small>{modeLabels[e.mode as PoolMode] ?? e.mode}</small>
                    )}
                  </td>
                  <td>
                    <BreakableName name={e.reason} />
                    {e.signal && (
                      <small>
                        <BreakableName name={e.signal} />
                      </small>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
      {events && rows.length < events.length && (
        <p className="panel-note">
          <button type="button" onClick={() => setAll(true)}>
            Show All {events.length}
          </button>
        </p>
      )}
      <div className="form-actions">
        {admin && (
          <button type="button" onClick={onEdit}>
            <Pencil size={16} aria-hidden="true" /> Edit Pool
          </button>
        )}
        <button
          type="button"
          className="primary"
          onClick={() => {
            onClose();
            void onChanged();
          }}
        >
          Close
        </button>
      </div>
    </Modal>
  );
}

const windowTime = (at: string, zone: string) =>
  formatFields(at, {
    timeZone: zone,
    weekday: "short",
    month: "short",
    day: "numeric",
    hour: "2-digit",
    minute: "2-digit",
  });

const holdHours: [number, string][] = [
  [4, "4 Hours"],
  [12, "12 Hours"],
  [24, "1 Day"],
  [72, "3 Days"],
  [168, "7 Days"],
  [720, "30 Days"],
];

function HoldDialog({
  pool: p,
  onClose,
  onDone,
}: {
  pool: Pool;
  onClose: () => void;
  onDone: () => void;
}) {
  const [servers, setServers] = useState(p.size),
    [hours, setHours] = useState(4),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      await api(`/cloud/pools/${p.id}/hold`, "POST", { servers, hours });
      onDone();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal title={`Hold the Size of ${p.name}`} onClose={onClose}>
      <form onSubmit={save}>
        <ErrorBox error={error} />
        <p>
          The pool goes to one size and stays there, whatever it measures. It
          carries on by itself afterwards.
        </p>
        <div className="form-grid">
          <Field label="Servers">
            <input
              type="number"
              min={0}
              max={p.maxSize}
              value={servers}
              onChange={(e) => setServers(Number(e.target.value))}
            />
          </Field>
          <Field label="For">
            <select
              value={hours}
              onChange={(e) => setHours(Number(e.target.value))}
            >
              {holdHours.map(([h, label]) => (
                <option key={h} value={h}>
                  {label}
                </option>
              ))}
            </select>
          </Field>
        </div>
        {servers < p.size && (
          <p className="notice" role="note">
            This is fewer than the {p.size} servers there are now, so the pool
            destroys {p.size - servers} of them where its policy allows it.
          </p>
        )}
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button type="submit" className="primary" disabled={busy}>
            Hold Size
          </button>
        </div>
      </form>
    </Modal>
  );
}

function WindowDialog({
  pool: p,
  onClose,
  onDone,
}: {
  pool: Pool;
  onClose: () => void;
  onDone: () => void;
}) {
  const [v, setV] = useState({
      name: "",
      servers: Math.max(1, p.minSize),
      from: "",
      to: "",
      repeats: "weekly" as PoolWindow["repeats"],
      timezone: shownZone(),
    }),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const set = (x: Partial<typeof v>) => setV({ ...v, ...x });
  const from = wallTime(v.from, v.timezone),
    to = wallTime(v.to, v.timezone);
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      await api(`/cloud/pools/${p.id}/windows`, "POST", {
        name: v.name,
        servers: v.servers,
        repeats: v.repeats,
        timezone: v.timezone,
        startsAt: new Date(from).toISOString(),
        endsAt: new Date(to).toISOString(),
      });
      onDone();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal title="Add Scheduled Capacity" onClose={onClose}>
      <form onSubmit={save}>
        <ErrorBox error={error} />
        <div className="form-grid">
          <Field label="Name">
            <input
              value={v.name}
              maxLength={80}
              onChange={(e) => set({ name: e.target.value })}
              required
            />
          </Field>
          <Field label="At Least This Many Servers">
            <input
              type="number"
              min={1}
              max={p.maxSize}
              value={v.servers}
              onChange={(e) => set({ servers: Number(e.target.value) })}
            />
          </Field>
          <Field label="Starts">
            <input
              type="datetime-local"
              value={v.from}
              onChange={(e) => set({ from: e.target.value })}
              required
            />
          </Field>
          <Field label="Ends">
            <input
              type="datetime-local"
              value={v.to}
              onChange={(e) => set({ to: e.target.value })}
              required
            />
          </Field>
          <Field label="Repeats">
            <select
              value={v.repeats}
              onChange={(e) =>
                set({ repeats: e.target.value as PoolWindow["repeats"] })
              }
            >
              {(["weekly", "daily", "none"] as const).map((r) => (
                <option key={r} value={r}>
                  {repeatLabels[r]}
                </option>
              ))}
            </select>
          </Field>
          <ZoneField
            value={v.timezone}
            onChange={(timezone) => set({ timezone })}
          />
        </div>
        <p>
          The extra servers are asked for when it starts, so begin early enough
          for them to be ready. They stay within the pool&apos;s most and the
          spend limits.
        </p>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button
            type="submit"
            className="primary"
            disabled={busy || !v.name.trim() || !(to > from)}
          >
            Add Time
          </button>
        </div>
      </form>
    </Modal>
  );
}

function ZoneField({
  value,
  onChange,
}: {
  value: string;
  onChange: (z: string) => void;
}) {
  const zones = timeZones();
  return (
    <Field label="Time Zone">
      <select value={value} onChange={(e) => onChange(e.target.value)}>
        {!zones.includes(value) && <option value={value}>{value}</option>}
        {!zones.includes("UTC") && value !== "UTC" && (
          <option value="UTC">UTC</option>
        )}
        {zones.map((z) => (
          <option key={z} value={z}>
            {z}
          </option>
        ))}
      </select>
    </Field>
  );
}

const poolTabs = [
  { id: "servers", label: "Servers" },
  { id: "when", label: "When to Change" },
  { id: "room", label: "Room and Budget" },
  { id: "new", label: "New Servers" },
];

export function PoolDialog({
  pool,
  conns,
  onClose,
  onSaved,
}: {
  pool: Pool | null;
  conns: Connection[];
  onClose: () => void;
  onSaved: () => void;
}) {
  const [v, setV] = useState<PoolInput>(() =>
      pool
        ? poolToInput(pool)
        : {
            ...emptyPool(conns[0]?.id ?? ""),
            policy: noPolicy(browserZone()),
          },
    ),
    [tab, setTab] = useState("servers"),
    [tags, setTags] = useState(() => formatTags(pool?.policy.tags ?? {})),
    [catalog, setCatalog] = useState<Catalog | null>(null),
    [budget, setBudget] = useState<PoolBudget | null>(null),
    [projects, setProjects] = useState<Project[] | null>(null),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const set = (p: Partial<PoolInput>) => setV((x) => ({ ...x, ...p }));
  const setPolicy = (p: Partial<PoolPolicy>) =>
    setV((x) => ({ ...x, policy: { ...x.policy, ...p } }));
  const choices = useChoices(v.connection);
  const read = parseTags(tags);
  // IaC environments a pool may scale through: OpenTofu and Terraform ones
  // of the projects you may see (none in editions without IaC).
  useEffect(() => {
    loadProjects()
      .then(setProjects)
      .catch(() => setProjects([]));
  }, []);
  const iacEnvironments = (projects ?? [])
    .filter((p) => p.tool !== "ansible")
    .flatMap((p) =>
      (p.environments ?? []).map((e) => ({
        id: e.id,
        name: p.name + " / " + e.name,
      })),
    );
  const conn = conns.find((c) => c.id === v.connection);
  useEffect(() => {
    if (!v.connection) return;
    setCatalog(null);
    api<Catalog>(`/cloud/providers/${v.connection}/catalog`)
      .then((c) => {
        setCatalog(c);
        if (!pool) {
          const t = c.types.find((x) => x.allowed && !x.deprecated);
          set({
            type: t?.id ?? "",
            location: c.locations[0]?.id ?? "",
            image: c.images[0]?.id ?? "",
          });
        }
      })
      .catch((e) => setError(message(e)));
  }, [v.connection]);
  // The estimate follows what changes the cost: size, location, most.
  useEffect(() => {
    if (!v.connection || !v.type || !v.location || v.maxSize < 1) return;
    const t = setTimeout(() => {
      api<PoolBudget>(
        "/cloud/pools/estimate" + (pool ? `?pool=${pool.id}` : ""),
        "POST",
        v,
      )
        .then(setBudget)
        .catch(() => setBudget(null));
    }, 250);
    return () => clearTimeout(t);
  }, [v.connection, v.type, v.location, v.image, v.maxSize]);
  const allowed = (catalog?.types ?? []).filter(
    (t) => (t.allowed && !t.deprecated) || t.id === v.type,
  );
  const problem = poolProblem(v) || read.problem;
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    const body = {
      ...v,
      // An IaC pool's servers are described in its environment.
      policy:
        v.backend === "iac" ? noPolicy() : { ...v.policy, tags: read.tags },
    };
    try {
      if (pool) await api(`/cloud/pools/${pool.id}`, "PUT", body);
      else await api("/cloud/pools", "POST", body);
      onSaved();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  const num = (k: keyof PoolInput) => (e: { target: { value: string } }) =>
    set({ [k]: Number(e.target.value) } as Partial<PoolInput>);
  const x = v.policy;
  const amount = (
    k: "headroom" | "guestMemoryMb" | "minFreePorts" | "waitHours",
    max: number,
  ) => (
    <input
      type="number"
      min={0}
      max={max}
      value={x[k]}
      onChange={(e) => setPolicy({ [k]: Number(e.target.value) })}
    />
  );
  const cap = (k: "dayCap" | "monthCap") => (
    <input
      inputMode="decimal"
      value={x[k]}
      placeholder="No limit"
      onChange={(e) => setPolicy({ [k]: e.target.value })}
    />
  );
  const hours = (k: "fromHour" | "toHour") => (
    <select
      value={x[k]}
      onChange={(e) => setPolicy({ [k]: Number(e.target.value) })}
    >
      {Array.from({ length: 24 }, (_, h) => (
        <option key={h} value={h}>
          {hour(h)}
        </option>
      ))}
    </select>
  );
  return (
    <Modal
      title={pool ? "Edit Pool " + pool.name : "Add Pool"}
      onClose={onClose}
      wide
    >
      <form onSubmit={save}>
        <ErrorBox error={error} />
        <Tabs
          label="Pool settings"
          tabs={v.backend === "iac" ? poolTabs.slice(0, 2) : poolTabs}
          active={tab}
          onChange={setTab}
        >
          {tab === "servers" && (
            <>
              <Field
                label="Name"
                hint="Lower-case letters, digits and hyphens. Its servers are named after it."
              >
                <input
                  className="mono"
                  value={v.name}
                  maxLength={32}
                  autoComplete="off"
                  spellCheck={false}
                  onChange={(e) => set({ name: e.target.value })}
                  required
                />
              </Field>
              {!pool && (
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
              )}
              <Field
                label="Scales Through"
                hint={
                  pool
                    ? "A pool keeps how it scales."
                    : "Cloud creates and destroys the servers itself. IaC asks an OpenTofu or Terraform environment for a plan with the new number of servers, which you review and apply in IaC."
                }
              >
                <select
                  value={v.backend}
                  disabled={!!pool}
                  onChange={(e) =>
                    set({ backend: e.target.value as PoolBackend })
                  }
                >
                  <option value="cloud">Cloud</option>
                  <option value="iac" disabled={iacEnvironments.length === 0}>
                    Infrastructure as Code
                  </option>
                </select>
              </Field>
              {v.backend === "iac" && (
                <fieldset>
                  <legend>Infrastructure as Code</legend>
                  <p className="help-text">
                    The pool&apos;s servers are the ones this environment&apos;s
                    built-in state holds on the connection. Its plans act as you
                    and never apply by themselves; the pool waits while one is
                    waiting.
                  </p>
                  <Field label="IaC Environment">
                    <select
                      value={v.iacEnvironmentId}
                      onChange={(e) =>
                        set({ iacEnvironmentId: e.target.value })
                      }
                      required
                    >
                      <option value="">Choose an Environment</option>
                      {iacEnvironments.map((e) => (
                        <option key={e.id} value={e.id}>
                          {e.name}
                        </option>
                      ))}
                    </select>
                  </Field>
                  <Field
                    label="Count Variable"
                    hint="The Terraform variable that holds the number of servers, such as server_count."
                  >
                    <input
                      className="mono"
                      value={v.iacVariable}
                      maxLength={128}
                      autoComplete="off"
                      spellCheck={false}
                      onChange={(e) => set({ iacVariable: e.target.value })}
                      required
                    />
                  </Field>
                </fieldset>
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
              <fieldset>
                <legend>Size of the Pool</legend>
                <Field label="Least Servers">
                  <input
                    type="number"
                    min={0}
                    max={100}
                    value={v.minSize}
                    onChange={num("minSize")}
                  />
                </Field>
                <Field label="Most Servers">
                  <input
                    type="number"
                    min={1}
                    max={100}
                    value={v.maxSize}
                    onChange={num("maxSize")}
                  />
                </Field>
              </fieldset>
              {budget && conn && (
                <>
                  <Facts
                    items={[
                      [
                        "At Most Servers",
                        budget.atMax
                          ? `${budget.atMax} ${budget.currency}/month (${budget.unitMonthly} each)`
                          : "Unknown",
                      ],
                      [
                        "Rest of the Connection",
                        `${budget.othersServers} servers · ${budget.othersMonthly} ${budget.currency}/month`,
                      ],
                      [
                        "Connection Rails",
                        `${budget.maxServers} servers · ${budget.maxMonthly} ${budget.currency}/month`,
                      ],
                    ]}
                  />
                  {budget.problem && (
                    <p className="notice" role="alert">
                      {budget.problem}
                    </p>
                  )}
                </>
              )}
            </>
          )}
          {tab === "when" && (
            <>
              <fieldset>
                <legend>Autoscaling</legend>
                <Field label="Mode">
                  <select
                    value={v.mode}
                    onChange={(e) => set({ mode: e.target.value as PoolMode })}
                  >
                    {(Object.keys(modeLabels) as PoolMode[]).map((m) => (
                      <option key={m} value={m}>
                        {modeLabels[m]}: {modeHelp[m]}
                      </option>
                    ))}
                  </select>
                </Field>
                {v.mode === "act" && (
                  <p className="notice" role="note">
                    Act creates servers without an approval, within the
                    connection's rails, and spends money.
                  </p>
                )}
                {(v.mode === "propose" || v.mode === "act") &&
                  !conn?.actions && (
                    <p className="notice" role="note">
                      This connection does not allow changes.
                    </p>
                  )}
                <Field label="Scale On">
                  <select
                    value={v.metric}
                    onChange={(e) =>
                      set({ metric: e.target.value as PoolInput["metric"] })
                    }
                  >
                    {(Object.keys(metricLabels) as PoolInput["metric"][]).map(
                      (m) => (
                        <option key={m} value={m}>
                          {metricLabels[m]}
                        </option>
                      ),
                    )}
                  </select>
                </Field>
                <Field label="Scale Out Above (%)">
                  <input
                    type="number"
                    min={1}
                    max={100}
                    value={v.outAbove}
                    onChange={num("outAbove")}
                  />
                </Field>
                <Field
                  label="Scale In Below (%)"
                  hint="At least 20 points below Scale Out Above."
                >
                  <input
                    type="number"
                    min={0}
                    max={99}
                    value={v.inBelow}
                    onChange={num("inBelow")}
                  />
                </Field>
                <Field
                  label="Signal Lasts (Minutes)"
                  hint="Every minute of this window must agree, from fresh samples of every Server in the pool."
                >
                  <input
                    type="number"
                    min={5}
                    max={60}
                    value={v.sustainMinutes}
                    onChange={num("sustainMinutes")}
                  />
                </Field>
                <Field label="Wait After a Scale-Out (Minutes)">
                  <input
                    type="number"
                    min={5}
                    max={1440}
                    value={v.cooldownOutMinutes}
                    onChange={num("cooldownOutMinutes")}
                  />
                </Field>
                <Field label="Most Servers Added at Once">
                  <input
                    type="number"
                    min={1}
                    max={5}
                    value={v.maxStep}
                    onChange={num("maxStep")}
                  />
                </Field>
              </fieldset>
              <fieldset>
                <legend>Scale In</legend>
                <label className="check">
                  <input
                    type="checkbox"
                    checked={v.scaleIn}
                    onChange={(e) => set({ scaleIn: e.target.checked })}
                  />
                  Scale In (destroy empty servers this pool created)
                </label>
                {v.scaleIn && (
                  <p className="notice" role="note">
                    The pool destroys one server at a time, after draining it. A
                    server with guests, containers, volumes, protection or no
                    fresh state is never destroyed. Turning this on needs the
                    Destroy Cloud Servers right.
                  </p>
                )}
                {v.scaleIn && !conn?.destroy && (
                  <p className="notice" role="note">
                    This connection does not allow destroying servers.
                  </p>
                )}
                <Field label="Wait Before a Scale-In (Minutes)">
                  <input
                    type="number"
                    min={15}
                    max={1440}
                    value={v.cooldownInMinutes}
                    onChange={num("cooldownInMinutes")}
                  />
                </Field>
                <Field label="Drain For (Minutes)">
                  <input
                    type="number"
                    min={5}
                    max={1440}
                    value={v.drainMinutes}
                    onChange={num("drainMinutes")}
                  />
                </Field>
                {v.backend === "cloud" && (
                  <>
                    <Field
                      label="Wait for Guests to Leave (Hours)"
                      hint="0 only ever removes servers that are empty."
                      keepHint
                    >
                      {amount("waitHours", 336)}
                    </Field>
                    <label className="check">
                      <input
                        type="checkbox"
                        checked={x.finalSnapshot}
                        onChange={(e) =>
                          setPolicy({ finalSnapshot: e.target.checked })
                        }
                      />
                      Take a Snapshot Before a Server Is Destroyed
                    </label>
                  </>
                )}
              </fieldset>
              {v.backend === "cloud" && (
                <fieldset>
                  <legend>When the Pool May Act</legend>
                  <p>
                    Its fewest servers and scheduled capacity are kept at any
                    hour. The same hour twice means all day.
                  </p>
                  <div className="form-grid">
                    <Field label="From">{hours("fromHour")}</Field>
                    <Field label="To">{hours("toHour")}</Field>
                    <ZoneField
                      value={x.timezone}
                      onChange={(timezone) => setPolicy({ timezone })}
                    />
                  </div>
                  <div className="cl-days" role="group" aria-label="Days">
                    {weekdayOrder().map((d) => {
                      const on = !x.days.length || x.days.includes(d);
                      return (
                        <button
                          key={d}
                          type="button"
                          aria-pressed={on}
                          onClick={() => {
                            const now = x.days.length
                              ? x.days
                              : [0, 1, 2, 3, 4, 5, 6];
                            const next = on
                              ? now.filter((n) => n !== d)
                              : [...now, d].sort();
                            // Every day is written as none; the last day stays.
                            if (next.length)
                              setPolicy({
                                days: next.length === 7 ? [] : next,
                              });
                          }}
                        >
                          {dayNames[d]}
                        </button>
                      );
                    })}
                  </div>
                </fieldset>
              )}
            </>
          )}
          {tab === "room" && (
            <>
              <p>
                For pools whose servers host guests, such as game servers. A
                Flow reports each server&apos;s guests, memory and ports;
                without fresh reports the pool adds and removes nothing because
                of them.
              </p>
              <div className="form-grid">
                <Field label="Always Keep Room For (Guests)">
                  {amount("headroom", 1000)}
                </Field>
                <Field label="Memory for Each Guest (MB)">
                  {amount("guestMemoryMb", 1048576)}
                </Field>
                <Field label="Fewest Free Ports" hint="Over the whole pool.">
                  {amount("minFreePorts", 100000)}
                </Field>
              </div>
              <div className="form-grid">
                <Field label={`Most a Day (${conn?.currency ?? "currency"})`}>
                  {cap("dayCap")}
                </Field>
                <Field label={`Most a Month (${conn?.currency ?? "currency"})`}>
                  {cap("monthCap")}
                </Field>
              </div>
              <p>
                At a spend limit the pool adds nothing more until the next day
                or month (UTC). It never destroys servers to save money.
              </p>
            </>
          )}
          {tab === "new" && (
            <>
              <p>
                What each server the pool creates is given. Servers there now
                stay as they are.
              </p>
              <NetworkFields v={x} set={setPolicy} choices={choices} />
              <FlowField v={x} set={setPolicy} choices={choices} />
              <LabelFields
                v={x}
                set={setPolicy}
                tags={tags}
                setTags={setTags}
              />
            </>
          )}
        </Tabs>
        {problem && (
          <p className="help-text" role="status">
            {problem}
          </p>
        )}
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button
            className="primary"
            type="submit"
            disabled={busy || !!problem || !!budget?.problem}
          >
            {pool ? "Save Pool" : "Add Pool"}
          </button>
        </div>
      </form>
    </Modal>
  );
}
