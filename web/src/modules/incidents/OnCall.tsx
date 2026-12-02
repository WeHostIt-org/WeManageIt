import { useCallback, useEffect, useState, type FormEvent } from "react";
import { CalendarPlus, Plus } from "lucide-react";
import { Empty, ErrorBox, Field, Modal } from "../../components/ui";
import { Panel, ResourceHeader, Status } from "../../components/workspace";
import { allows, api, message, type Role } from "../../lib/api";
import type { OnCallStep, Policy, Schedule, Shift } from "./model";

type User = { id: string; username: string };

function useUsers() {
  const [users, setUsers] = useState<User[]>([]);
  useEffect(() => {
    api<User[]>("/users")
      .then(setUsers)
      .catch(() => {});
  }, []);
  return users;
}

const fmt = (s: string) =>
  new Date(s).toLocaleString(undefined, {
    weekday: "short",
    day: "numeric",
    month: "short",
    hour: "2-digit",
    minute: "2-digit",
  });

// OnCall lists schedules with who is on call now, a schedule's next two
// weeks, overrides and the private calendar feed.
export function OnCall({ role }: { role: Role }) {
  const [list, setList] = useState<Schedule[] | null>(null);
  const [selected, setSelected] = useState<string>(
    new URLSearchParams(location.hash.split("?")[1] ?? "").get("schedule") ??
      "",
  );
  const [shifts, setShifts] = useState<Shift[]>([]);
  const [error, setError] = useState("");
  const [creating, setCreating] = useState(false);
  const [override, setOverride] = useState(false);
  const [feed, setFeed] = useState("");
  const users = useUsers();
  const load = useCallback(() => {
    api<Schedule[]>("/oncall/schedules")
      .then((l) => {
        setList(l);
        setError("");
      })
      .catch((e) => setError(message(e)));
  }, []);
  useEffect(load, [load]);
  const current = list?.find((s) => s.id === selected) ?? list?.[0] ?? null;
  useEffect(() => {
    if (!current) return;
    api<{ final: Shift[] }>(`/oncall/schedules/${current.id}/shifts`)
      .then((s) => setShifts(s.final))
      .catch((e) => setError(message(e)));
  }, [current?.id, current?.version, current]);
  const admin = allows(role, "admin");
  async function ics() {
    if (!current) return;
    try {
      setFeed(
        (
          await api<{ url: string }>(
            `/oncall/schedules/${current.id}/ics`,
            "POST",
            {},
          )
        ).url,
      );
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <div className="workspace-page inc-page">
      <ResourceHeader
        title="On-Call"
        meta={list ? `${list.length} schedules` : "Loading…"}
        actions={
          <button
            type="button"
            className="primary"
            onClick={() => setCreating(true)}
          >
            <Plus size={16} aria-hidden="true" /> New Schedule
          </button>
        }
      />
      <ErrorBox error={error} />
      {list && list.length === 0 ? (
        <Empty
          title="No Schedules"
          action={
            <button type="button" onClick={() => setCreating(true)}>
              New Schedule
            </button>
          }
        >
          A schedule says who is on call when: one or more rotations, with
          overrides for swaps and holidays. Escalation policies page whoever it
          puts on call.
        </Empty>
      ) : (
        <div className="inc-split">
          <Panel title="Schedules" flush>
            <ul className="inc-list">
              {list?.map((s) => (
                <li key={s.id}>
                  <button
                    type="button"
                    className="row-link"
                    aria-current={current?.id === s.id}
                    onClick={() => setSelected(s.id)}
                  >
                    {s.name}
                  </button>
                  <span>
                    {s.onCall ? (
                      s.onCall.name
                    ) : (
                      <Status tone="bad">Nobody on call</Status>
                    )}
                  </span>
                </li>
              ))}
            </ul>
          </Panel>
          {current && (
            <Panel
              title={current.name}
              meta={
                current.timezone + (current.team ? " · " + current.team : "")
              }
              action={
                <div className="inc-actions">
                  <button type="button" onClick={() => setOverride(true)}>
                    <CalendarPlus size={16} aria-hidden="true" /> Override
                  </button>
                  <button type="button" onClick={ics}>
                    Calendar Feed
                  </button>
                </div>
              }
            >
              {feed && (
                <p className="inc-feed">
                  Subscribe to this address in your calendar. It is shown once:{" "}
                  <code>{feed}</code>
                </p>
              )}
              {current.warnings?.map((w) => (
                <p key={w}>
                  <Status tone="warn">{w}</Status>
                </p>
              ))}
              <h3 className="inc-sub">Next Two Weeks</h3>
              <ol className="inc-shifts">
                {shifts.map((s, n) => (
                  <li key={n} className={s.userId ? "" : "inc-gap"}>
                    <span>
                      {fmt(s.starts)} – {fmt(s.ends)}
                    </span>
                    <strong>{s.userId ? s.name : "Nobody on call"}</strong>
                  </li>
                ))}
              </ol>
              {current.overrides && current.overrides.length > 0 && (
                <>
                  <h3 className="inc-sub">Overrides</h3>
                  <ul className="inc-list">
                    {current.overrides.map((o) => (
                      <li key={o.id}>
                        {o.username}: {fmt(o.starts)} – {fmt(o.ends)}
                        {o.reason && <small> · {o.reason}</small>}
                      </li>
                    ))}
                  </ul>
                </>
              )}
            </Panel>
          )}
        </div>
      )}
      {creating && (
        <NewSchedule
          users={users}
          onClose={() => setCreating(false)}
          onSaved={(s) => {
            setCreating(false);
            setSelected(s.id);
            load();
          }}
        />
      )}
      {override && current && (
        <NewOverride
          schedule={current}
          users={users}
          admin={admin}
          onClose={() => setOverride(false)}
          onSaved={() => {
            setOverride(false);
            load();
          }}
        />
      )}
    </div>
  );
}

function NewSchedule({
  users,
  onClose,
  onSaved,
}: {
  users: User[];
  onClose: () => void;
  onSaved: (s: Schedule) => void;
}) {
  const [name, setName] = useState("");
  const [timezone, setTimezone] = useState(
    Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC",
  );
  const [rotation, setRotation] = useState<"daily" | "weekly">("weekly");
  const [handoff, setHandoff] = useState(() => {
    const d = new Date();
    d.setHours(9, 0, 0, 0);
    return d.toISOString().slice(0, 16);
  });
  const [participants, setParticipants] = useState<string[]>([]);
  const [error, setError] = useState("");
  async function save(e: FormEvent) {
    e.preventDefault();
    try {
      onSaved(
        await api<Schedule>("/oncall/schedules", "POST", {
          name,
          timezone,
          layers: [
            {
              name: "Primary",
              rotation,
              handoff: new Date(handoff).toISOString(),
              participants,
              restrictions: [],
            },
          ],
        }),
      );
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <Modal title="New Schedule" onClose={onClose}>
      <form className="inc-form" onSubmit={save}>
        <ErrorBox error={error} />
        <Field label="Name">
          <input
            required
            value={name}
            onChange={(e) => setName(e.target.value)}
          />
        </Field>
        <Field label="Time zone" hint="An IANA zone such as Europe/London">
          <input
            required
            value={timezone}
            onChange={(e) => setTimezone(e.target.value)}
          />
        </Field>
        <Field label="Rotation">
          <select
            value={rotation}
            onChange={(e) => setRotation(e.target.value as "daily" | "weekly")}
          >
            <option value="daily">Daily</option>
            <option value="weekly">Weekly</option>
          </select>
        </Field>
        <Field label="First handoff">
          <input
            type="datetime-local"
            required
            value={handoff}
            onChange={(e) => setHandoff(e.target.value)}
          />
        </Field>
        <fieldset className="inc-people">
          <legend>People, in rotation order</legend>
          {users.map((u) => (
            <label key={u.id} className="inc-check">
              <input
                type="checkbox"
                checked={participants.includes(u.id)}
                onChange={(e) =>
                  setParticipants((p) =>
                    e.target.checked
                      ? [...p, u.id]
                      : p.filter((x) => x !== u.id),
                  )
                }
              />{" "}
              {u.username}
            </label>
          ))}
        </fieldset>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button
            type="submit"
            className="primary"
            disabled={participants.length === 0}
          >
            Create
          </button>
        </div>
      </form>
    </Modal>
  );
}

function NewOverride({
  schedule,
  users,
  admin,
  onClose,
  onSaved,
}: {
  schedule: Schedule;
  users: User[];
  admin: boolean;
  onClose: () => void;
  onSaved: () => void;
}) {
  const [userId, setUserId] = useState("");
  const [starts, setStarts] = useState("");
  const [ends, setEnds] = useState("");
  const [reason, setReason] = useState("");
  const [error, setError] = useState("");
  async function save(e: FormEvent) {
    e.preventDefault();
    try {
      await api(`/oncall/schedules/${schedule.id}/overrides`, "POST", {
        userId,
        starts: new Date(starts).toISOString(),
        ends: new Date(ends).toISOString(),
        reason,
      });
      onSaved();
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <Modal title={"Override " + schedule.name} onClose={onClose}>
      <form className="inc-form" onSubmit={save}>
        <ErrorBox error={error} />
        <Field
          label="Who"
          hint={admin ? undefined : "Leave empty to take the shift yourself"}
        >
          <select value={userId} onChange={(e) => setUserId(e.target.value)}>
            <option value="">Me</option>
            {users.map((u) => (
              <option key={u.id} value={u.id}>
                {u.username}
              </option>
            ))}
          </select>
        </Field>
        <Field label="From">
          <input
            type="datetime-local"
            required
            value={starts}
            onChange={(e) => setStarts(e.target.value)}
          />
        </Field>
        <Field label="Until">
          <input
            type="datetime-local"
            required
            value={ends}
            onChange={(e) => setEnds(e.target.value)}
          />
        </Field>
        <Field label="Reason">
          <input
            value={reason}
            maxLength={500}
            onChange={(e) => setReason(e.target.value)}
          />
        </Field>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button type="submit" className="primary">
            Add Override
          </button>
        </div>
      </form>
    </Modal>
  );
}

// EscalationPolicies lists policies with who each step pages now.
export function EscalationPolicies({ role }: { role: Role }) {
  const [list, setList] = useState<Policy[] | null>(null);
  const [open, setOpen] = useState<Policy | null>(null);
  const [schedules, setSchedules] = useState<Schedule[]>([]);
  const [creating, setCreating] = useState(false);
  const [error, setError] = useState("");
  const load = useCallback(() => {
    api<Policy[]>("/escalation-policies")
      .then(setList)
      .catch((e) => setError(message(e)));
    api<Schedule[]>("/oncall/schedules")
      .then(setSchedules)
      .catch(() => {});
  }, []);
  useEffect(load, [load]);
  async function show(id: string) {
    try {
      setOpen(await api<Policy>("/escalation-policies/" + id));
    } catch (e) {
      setError(message(e));
    }
  }
  void role;
  return (
    <div className="workspace-page inc-page">
      <ResourceHeader
        title="Escalation Policies"
        meta={list ? `${list.length} policies` : "Loading…"}
        actions={
          <button
            type="button"
            className="primary"
            onClick={() => setCreating(true)}
          >
            <Plus size={16} aria-hidden="true" /> New Policy
          </button>
        }
      />
      <ErrorBox error={error} />
      <div className="inc-split">
        <Panel title="Policies" flush>
          <ul className="inc-list">
            {list?.length === 0 && <li>No policies yet</li>}
            {list?.map((p) => (
              <li key={p.id}>
                <button
                  type="button"
                  className="row-link"
                  onClick={() => show(p.id)}
                >
                  {p.name}
                </button>
                <small>
                  {p.steps.length} steps
                  {p.repeats ? `, repeats ${p.repeats}×` : ""}
                </small>
              </li>
            ))}
          </ul>
        </Panel>
        {open && (
          <Panel title={open.name} meta={open.team ?? ""}>
            {open.warnings?.map((w) => (
              <p key={w}>
                <Status tone="warn">{w}</Status>
              </p>
            ))}
            <ol className="inc-steps">
              {open.now?.map((s: OnCallStep) => (
                <li key={s.position}>
                  <strong>Step {s.position}</strong>: pages{" "}
                  {s.people.length
                    ? s.people
                        .map(
                          (p) =>
                            p.name + (p.schedule ? ` (${p.schedule})` : ""),
                        )
                        .join(", ")
                    : "nobody right now"}
                  <small> · then waits {s.delayMinutes} min</small>
                </li>
              ))}
            </ol>
            <p className="inc-quiet">
              {open.fallback === "admins"
                ? "If nobody acknowledges, administrators are alerted."
                : "If nobody acknowledges, the incident stays triggered."}
              {open.ackTimeoutMinutes > 0 &&
                ` Acknowledgements lapse after ${open.ackTimeoutMinutes} minutes.`}
            </p>
          </Panel>
        )}
      </div>
      {creating && (
        <NewPolicy
          schedules={schedules}
          onClose={() => setCreating(false)}
          onSaved={(p) => {
            setCreating(false);
            load();
            show(p.id);
          }}
        />
      )}
    </div>
  );
}

function NewPolicy({
  schedules,
  onClose,
  onSaved,
}: {
  schedules: Schedule[];
  onClose: () => void;
  onSaved: (p: Policy) => void;
}) {
  const [name, setName] = useState("");
  const [first, setFirst] = useState(schedules[0]?.id ?? "");
  const [second, setSecond] = useState("");
  const [delay, setDelay] = useState(10);
  const [error, setError] = useState("");
  async function save(e: FormEvent) {
    e.preventDefault();
    const steps = [
      { delayMinutes: delay, targets: [{ kind: "schedule", id: first }] },
    ];
    if (second)
      steps.push({
        delayMinutes: delay,
        targets: [{ kind: "schedule", id: second }],
      });
    try {
      onSaved(
        await api<Policy>("/escalation-policies", "POST", {
          name,
          steps,
          repeats: 1,
          fallback: "admins",
        }),
      );
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <Modal title="New Escalation Policy" onClose={onClose}>
      <form className="inc-form" onSubmit={save}>
        <ErrorBox error={error} />
        <Field label="Name">
          <input
            required
            value={name}
            onChange={(e) => setName(e.target.value)}
          />
        </Field>
        <Field label="Step 1 pages">
          <select
            required
            value={first}
            onChange={(e) => setFirst(e.target.value)}
          >
            <option value="">Choose a schedule</option>
            {schedules.map((s) => (
              <option key={s.id} value={s.id}>
                {s.name}
              </option>
            ))}
          </select>
        </Field>
        <Field label="Then, if nobody acknowledges">
          <select value={second} onChange={(e) => setSecond(e.target.value)}>
            <option value="">
              Repeat step 1 once, then alert administrators
            </option>
            {schedules.map((s) => (
              <option key={s.id} value={s.id}>
                {s.name}
              </option>
            ))}
          </select>
        </Field>
        <Field label="Minutes to wait for an acknowledgement">
          <input
            type="number"
            min={1}
            max={1440}
            value={delay}
            onChange={(e) => setDelay(Number(e.target.value))}
          />
        </Field>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button type="submit" className="primary">
            Create
          </button>
        </div>
      </form>
    </Modal>
  );
}
