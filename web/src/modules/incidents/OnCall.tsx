import {
  useCallback,
  useContext,
  useEffect,
  useState,
  type FormEvent,
} from "react";
import { ArrowLeftRight, CalendarPlus, Plus, Siren } from "lucide-react";
import { Empty, ErrorBox, Field, Modal } from "../../components/ui";
import { Panel, ResourceHeader, Status } from "../../components/workspace";
import { allows, api, message, type Role } from "../../lib/api";
import type { OnCallStep, Policy, PolicyTest, Schedule, Shift } from "./model";
import { HandoffNotes, RequestSwap, span } from "./OnCallPeople";
import { PageNow, testLine } from "./PageNow";
import { PolicyEditor } from "./PolicyEditor";
import { usePeople, type Named } from "./people";
import { InTenant } from "../../lib/in-tenant";
import { confirmAction } from "../../components/ConfirmDialog";
import { formatDateTime, shownZone } from "../../lib/datetime";

const count = (n: number, one: string, many: string) =>
  `${n} ${n === 1 ? one : many}`;

/** localInput is a time as a datetime-local field has it. */
const localInput = (d: Date) =>
  new Date(d.getTime() - d.getTimezoneOffset() * 60_000)
    .toISOString()
    .slice(0, 16);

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
  // editing is the schedule open in the editor, "new" for one to be made.
  const [editing, setEditing] = useState<Schedule | "new" | null>(null);
  const [override, setOverride] = useState(false);
  const [swap, setSwap] = useState(false);
  const [paging, setPaging] = useState(false);
  const [policies, setPolicies] = useState<Policy[]>([]);
  const [notice, setNotice] = useState("");
  const [feed, setFeed] = useState("");
  const users = usePeople();
  const tenant = useContext(InTenant);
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
  // On the platform a team's managers set up its schedules too.
  const setUp = admin || !tenant;
  async function remove(s: Schedule) {
    if (
      !(await confirmAction({
        title: `Delete ${s.name}?`,
        body: "Its shifts, overrides and handoff notes go with it. A schedule an escalation policy pages cannot be deleted.",
        confirmLabel: "Delete Schedule",
        danger: true,
      }))
    )
      return;
    try {
      await api(`/oncall/schedules/${s.id}`, "DELETE", { version: s.version });
      setSelected("");
      load();
    } catch (e) {
      setError(message(e));
    }
  }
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
        meta={list ? count(list.length, "schedule", "schedules") : "Loading…"}
        actions={
          <>
            {allows(role, "operator") && (
              <button type="button" onClick={startPaging}>
                <Siren size={16} aria-hidden="true" /> Page On-Call
              </button>
            )}
            {setUp && (
              <button
                type="button"
                className="primary"
                onClick={() => setEditing("new")}
              >
                <Plus size={16} aria-hidden="true" /> New Schedule
              </button>
            )}
          </>
        }
      />
      <ErrorBox error={error} />
      {notice && <p role="status">{notice}</p>}
      {list && list.length === 0 ? (
        <Empty
          title="No Schedules"
          action={
            setUp && (
              <button type="button" onClick={() => setEditing("new")}>
                New Schedule
              </button>
            )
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
                  {setUp && (
                    <>
                      <button type="button" onClick={ics}>
                        Calendar Feed
                      </button>
                      <button type="button" onClick={() => setEditing(current)}>
                        Edit
                      </button>
                      <button
                        type="button"
                        className="danger"
                        onClick={() => remove(current)}
                      >
                        Delete
                      </button>
                    </>
                  )}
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
      {editing && (
        <ScheduleEditor
          schedule={editing === "new" ? null : editing}
          users={users}
          onClose={() => setEditing(null)}
          onSaved={(s) => {
            setEditing(null);
            setSelected(s.id);
            load();
          }}
        />
      )}
      {paging && (
        <PageNow
          policies={policies}
          schedules={list ?? []}
          users={users}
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

function ScheduleEditor({
  schedule,
  users,
  onClose,
  onSaved,
}: {
  schedule: Schedule | null;
  users: Named[];
  onClose: () => void;
  onSaved: (s: Schedule) => void;
}) {
  const layers = schedule?.layers ?? [];
  const first = layers[0];
  const [name, setName] = useState(schedule?.name ?? "");
  const [timezone, setTimezone] = useState(
    schedule?.timezone ?? (shownZone() || "UTC"),
  );
  const [rotation, setRotation] = useState(first?.rotation ?? "weekly");
  const [handoff, setHandoff] = useState(() => {
    const d = first ? new Date(first.handoff) : new Date();
    if (!first) d.setHours(9, 0, 0, 0);
    return localInput(d);
  });
  const [participants, setParticipants] = useState<string[]>(
    first?.participants ?? [],
  );
  const [error, setError] = useState("");
  async function save(e: FormEvent) {
    e.preventDefault();
    try {
      onSaved(
        await api<Schedule>(
          "/oncall/schedules" + (schedule ? "/" + schedule.id : ""),
          schedule ? "PUT" : "POST",
          {
            name,
            timezone,
            description: schedule?.description,
            teamId: schedule?.teamId,
            version: schedule?.version,
            layers: [
              {
                ...(first ?? { name: "Primary", restrictions: [] }),
                rotation,
                handoff: new Date(handoff).toISOString(),
                participants,
              },
              ...layers.slice(1),
            ],
          },
        ),
      );
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <Modal
      title={schedule ? `Edit ${schedule.name}` : "New Schedule"}
      onClose={onClose}
    >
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
            onChange={(e) => setRotation(e.target.value as typeof rotation)}
          >
            <option value="daily">Daily</option>
            <option value="weekly">Weekly</option>
            {rotation === "custom" && <option value="custom">Custom</option>}
          </select>
        </Field>
        {layers.length > 1 && (
          <p className="muted">
            This changes the first of its {layers.length} layers; the others
            stay as they are.
          </p>
        )}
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
              {u.name}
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
            {schedule ? "Save" : "Create"}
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
  users: Named[];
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
                {u.name}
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
  const tenant = useContext(InTenant);
  // On the platform a team's managers set up its policies too.
  const setUp = allows(role, "admin") || !tenant;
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
  async function remove(p: Policy) {
    if (
      !(await confirmAction({
        title: `Delete ${p.name}?`,
        body: "Open incidents that follow it page nobody further. A policy a rule or an integration names cannot be deleted.",
        confirmLabel: "Delete Policy",
        danger: true,
      }))
    )
      return;
    try {
      await api(`/escalation-policies/${p.id}`, "DELETE", {
        version: p.version,
      });
      setOpen(null);
      load();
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
        meta={list ? count(list.length, "policy", "policies") : "Loading…"}
        actions={
          setUp && (
            <button
              type="button"
              className="primary"
              onClick={() => setEditing("new")}
            >
              <Plus size={16} aria-hidden="true" /> New Policy
            </button>
          )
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
                  {count(p.steps.length, "step", "steps")}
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
              setUp && (
                <div className="inc-actions">
                  <button type="button" onClick={() => setEditing(open)}>
                    Edit
                  </button>
                  <button
                    type="button"
                    className="danger"
                    onClick={() => remove(open)}
                  >
                    Delete
                  </button>
                </div>
              )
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
                  {setUp && (s.people.length > 0 || s.alerters > 0) && (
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
                ? `If nobody acknowledges, ${tenant ? "Owners and Admins are told" : "administrators are alerted"}.`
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
