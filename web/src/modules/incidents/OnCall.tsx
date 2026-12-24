import { useCallback, useEffect, useState, type FormEvent } from "react";
import { ArrowLeftRight, CalendarPlus, Plus, Siren } from "lucide-react";
import { Empty, ErrorBox, Field, Modal } from "../../components/ui";
import { Panel, ResourceHeader, Status } from "../../components/workspace";
import { allows, api, message, type Role } from "../../lib/api";
import type { OnCallStep, Policy, PolicyTest, Schedule, Shift } from "./model";
import { HandoffNotes, RequestSwap, span } from "./OnCallPeople";
import { PageNow, testLine } from "./PageNow";
import { PolicyEditor } from "./PolicyEditor";
import { confirmAction } from "../../components/ConfirmDialog";
import { formatDateTime, shownZone } from "../../lib/datetime";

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
  formatDateTime(s, {
    weekday: "short",
    day: "numeric",
    month: "short",
    hour: "2-digit",
    minute: "2-digit",
  });

// OnCall lists schedules with who is on call now, a schedule's next two
// weeks, overrides and the private calendar feed.
export function OnCall({ role, userId }: { role: Role; userId: string }) {
  const [list, setList] = useState<Schedule[] | null>(null);
  const [selected, setSelected] = useState<string>(
    new URLSearchParams(location.hash.split("?")[1] ?? "").get("schedule") ??
      "",
  );
  const [shifts, setShifts] = useState<Shift[]>([]);
  const [error, setError] = useState("");
  const [creating, setCreating] = useState(false);
  const [override, setOverride] = useState(false);
  const [swap, setSwap] = useState(false);
  const [paging, setPaging] = useState(false);
  const [policies, setPolicies] = useState<Policy[]>([]);
  const [notice, setNotice] = useState("");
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
  async function startPaging() {
    // Someone who may not read policies still pages a schedule or a person.
    setPolicies(await api<Policy[]>("/escalation-policies").catch(() => []));
    setPaging(true);
  }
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
          <>
            {allows(role, "operator") && (
              <button type="button" onClick={startPaging}>
                <Siren size={16} aria-hidden="true" /> Page On-Call
              </button>
            )}
            <button
              type="button"
              className="primary"
              onClick={() => setCreating(true)}
            >
              <Plus size={16} aria-hidden="true" /> New Schedule
            </button>
          </>
        }
      />
      <ErrorBox error={error} />
      {notice && <p role="status">{notice}</p>}
      {list && list.length === 0 ? (
        <Empty
          title="No Schedules"
          action={
            <button type="button" onClick={() => setCreating(true)}>
              New Schedule
            </button>
          }
        >
          Add a schedule to say who is on call when.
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
                  {shifts.some((s) => s.userId === userId) && (
                    <button type="button" onClick={() => setSwap(true)}>
                      <ArrowLeftRight size={16} aria-hidden="true" /> Swap a
                      Shift
                    </button>
                  )}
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
              {current.unavailable && current.unavailable.length > 0 && (
                <>
                  <h3 className="inc-sub">Unavailable</h3>
                  <ul className="inc-list">
                    {current.unavailable.map((a) => (
                      <li key={a.id}>
                        {a.username}: {span(a)}
                      </li>
                    ))}
                  </ul>
                </>
              )}
              <HandoffNotes key={current.id} schedule={current} />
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
      {paging && (
        <PageNow
          policies={policies}
          schedules={list ?? []}
          users={users.map((u) => ({ id: u.id, name: u.username }))}
          onClose={() => setPaging(false)}
        />
      )}
      {swap && current && (
        <RequestSwap
          schedule={current}
          shifts={shifts}
          me={userId}
          onClose={() => setSwap(false)}
          onSaved={() => {
            setSwap(false);
            setNotice(
              "Asked for the swap. Your shift stays yours until they accept.",
            );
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
  const [timezone, setTimezone] = useState(shownZone() || "UTC");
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
          helpDoc="incidents"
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

const alerterCount = (n: number) => (n === 1 ? "1 Alerter" : `${n} Alerters`);

// EscalationPolicies lists policies with who each step pages now.
export function EscalationPolicies({ role }: { role: Role }) {
  const [list, setList] = useState<Policy[] | null>(null);
  const [open, setOpen] = useState<Policy | null>(null);
  const [schedules, setSchedules] = useState<Schedule[]>([]);
  // editing is the policy open in the editor, "new" for one to be made.
  const [editing, setEditing] = useState<Policy | "new" | null>(null);
  const [tested, setTested] = useState<PolicyTest | null>(null);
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
    setTested(null);
    try {
      setOpen(await api<Policy>("/escalation-policies/" + id));
    } catch (e) {
      setError(message(e));
    }
  }
  async function test(p: Policy, s: OnCallStep) {
    const who = [
      ...s.people.map((x) => x.name),
      ...(s.alerters ? [alerterCount(s.alerters)] : []),
    ].join(", ");
    if (
      !(await confirmAction({
        title: `Send a Test Page for Step ${s.position}?`,
        body: `${who} gets a message marked as a test. No incident opens.`,
        confirmLabel: "Send Test Page",
      }))
    )
      return;
    setError("");
    try {
      setTested(
        await api<PolicyTest>(`/escalation-policies/${p.id}/test`, "POST", {
          step: s.position,
        }),
      );
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <div className="workspace-page inc-page">
      <ResourceHeader
        title="Escalation Policies"
        meta={list ? `${list.length} policies` : "Loading…"}
        actions={
          <button
            type="button"
            className="primary"
            onClick={() => setEditing("new")}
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
          <Panel
            title={open.name}
            meta={open.team ?? ""}
            action={
              <button type="button" onClick={() => setEditing(open)}>
                Edit
              </button>
            }
          >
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
                  {s.alerters > 0 && ` and ${alerterCount(s.alerters)}`}
                  <small> · then waits {s.delayMinutes} min</small>{" "}
                  {(s.people.length > 0 || s.alerters > 0) && (
                    <button
                      type="button"
                      className="small"
                      aria-label={`Test step ${s.position}`}
                      onClick={() => test(open, s)}
                    >
                      Test
                    </button>
                  )}
                </li>
              ))}
            </ol>
            {tested && (
              <div role="status">
                <h3 className="inc-sub">Test of Step {tested.step}</h3>
                <ul className="inc-list">
                  {tested.results.map((r, n) => (
                    <li key={n}>
                      <Status tone={r.ok ? "good" : "bad"}>
                        {testLine(r)}
                      </Status>
                    </li>
                  ))}
                  {tested.problems.map((p) => (
                    <li key={p}>
                      <Status tone="warn">{p}</Status>
                    </li>
                  ))}
                </ul>
              </div>
            )}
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
      {editing && (
        <PolicyEditor
          policy={editing === "new" ? null : editing}
          schedules={schedules}
          admin={allows(role, "admin")}
          onClose={() => setEditing(null)}
          onSaved={(p) => {
            setEditing(null);
            load();
            show(p.id);
          }}
        />
      )}
    </div>
  );
}
