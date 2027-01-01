// Business's Leave (#Business%20leave): what someone has left, what they
// asked for, who is away, and the rules (docs/BUSINESS.md).
import { useEffect, useState } from "react";
import {
  CalendarPlus,
  ChevronLeft,
  ChevronRight,
  Plus,
  Settings2,
  UserRoundCheck,
} from "lucide-react";
import { message } from "../../lib/api";
import { formatDate } from "../../lib/datetime";
import { useList } from "../../lib/liststate";
import { confirmAction } from "../../components/ConfirmDialog";
import { ListState } from "../../components/ListState";
import {
  Empty,
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
  TableWrap,
} from "../../components/ui";
import { Panel, Status } from "../../components/workspace";
import { CalendarDialog } from "./FollowUps";
import { day, pageHash, type Overview, type Ref } from "./model";
import { EditDialog, Text, maxAge, useAddress, useMe } from "./parts";
import {
  addDays,
  dayName,
  daysFrom,
  daysText,
  kindOf,
  leaveState,
  mondayOf,
  number,
  onDay,
  spanText,
  today,
  type Balance,
  type LeaveCalendar,
  type LeaveCheck,
  type LeaveInput,
  type LeaveKind,
  type LeavePlace,
  type PeopleSettings,
  type PersonLeave,
  type StandIn,
  type WaitingLeave,
} from "./staff";
import {
  Check,
  PersonField,
  sendTo,
  useAct,
  usePeople,
  usePeopleSettings,
} from "./staffparts";
import "./business.css";

const usePersonLeave = (person: string, year: string, on = true) =>
  useList<PersonLeave>(
    on
      ? `/business/leave?${new URLSearchParams({ ...(person && { person }), ...(year && { year }) })}`
      : null,
    { maxAge, isEmpty: () => false },
  );

export default function BusinessLeave() {
  const me = useMe(),
    at = useAddress("leave"),
    [dialog, setDialog] = useState<"" | "ask" | "rules" | "standin" | "feed">(
      "",
    ),
    act = useAct();
  const self = me.data?.self,
    manage = me.data?.people === "manage",
    year = at.get("year");
  return (
    <>
      <SectionTitle
        helpDoc="business"
        eyebrow="BUSINESS"
        title="Leave"
        description="Requests, what is left, and who is away."
        action={
          me.data && (
            <div className="bz-actions">
              {self && (
                <button type="button" onClick={() => setDialog("standin")}>
                  <UserRoundCheck size={16} aria-hidden="true" />
                  Stand-In
                </button>
              )}
              {manage && (
                <button type="button" onClick={() => setDialog("rules")}>
                  <Settings2 size={16} aria-hidden="true" />
                  Leave Rules
                </button>
              )}
              {(self || manage) && (
                <button
                  type="button"
                  className="primary"
                  onClick={() => setDialog("ask")}
                >
                  <Plus size={16} aria-hidden="true" />
                  {self ? "Request Leave" : "Add Leave"}
                </button>
              )}
            </div>
          )
        }
      />
      {act.says}
      <div className="bz-stack">
        {(manage || me.data?.leads) && <WaitingPanel />}
        {me.data && (self || me.data.people) && <Away me={me.data} />}
        {self && (
          <LeavePanel
            year={year}
            onYear={(y) => at.set({ year: y })}
            onFeed={() => setDialog("feed")}
          />
        )}
        {me.data && !self && !manage && (
          <Empty title="Your Account Is Not in the Directory">
            Ask someone who manages people to add it. Then you can request leave
            here.
          </Empty>
        )}
      </div>
      {dialog === "ask" && me.data && (
        <LeaveDialog
          me={me.data}
          onDone={act.say}
          onClose={() => setDialog("")}
        />
      )}
      {dialog === "rules" && <RulesDialog onClose={() => setDialog("")} />}
      {dialog === "standin" && <StandInDialog onClose={() => setDialog("")} />}
      {dialog === "feed" && (
        <CalendarDialog leave onClose={() => setDialog("")} />
      )}
    </>
  );
}

/** WaitingPanel is the requests the reader answers. */
export function WaitingPanel({ quiet }: { quiet?: boolean }) {
  const read = useList<{ leave: WaitingLeave[] }>("/business/leave/waiting", {
      maxAge: 0,
      isEmpty: (d) => d.leave.length === 0,
    }),
    [declining, setDeclining] = useState<WaitingLeave | null>(null),
    act = useAct();
  if (quiet && !read.data?.leave.length) return null;
  return (
    <Panel title="Waiting for You" meta={read.data?.leave.length || undefined}>
      {act.says}
      <ListState
        read={read}
        loading="Loading requests…"
        empty={<p className="muted">No requests are waiting.</p>}
      >
        <ul className="bz-rows">
          {read.data?.leave.map((l) => (
            <li key={l.id}>
              <div>
                <b>{l.person}</b>
                <small>
                  <KindName id={l.kind} />, {spanText(l)}: {daysText(l.days)}
                  {l.limited && `. ${daysText(l.left)} left after it`}
                </small>
                {l.note && <small>“{l.note}”</small>}
                {l.away.length > 0 && (
                  <small>Also away then: {l.away.join(", ")}</small>
                )}
                {l.for && <small>You answer for {l.for}.</small>}
              </div>
              <button
                type="button"
                disabled={act.busy}
                aria-label={"Decline the leave of " + l.person}
                onClick={() => setDeclining(l)}
              >
                Decline
              </button>
              <button
                type="button"
                className="primary"
                disabled={act.busy}
                aria-label={"Approve the leave of " + l.person}
                onClick={() =>
                  void act.run(
                    () =>
                      sendTo(`leave/${l.id}/answer`, {
                        approve: true,
                        answer: "",
                      }),
                    `The leave of ${l.person} was approved.`,
                  )
                }
              >
                Approve
              </button>
            </li>
          ))}
        </ul>
      </ListState>
      {declining && (
        <EditDialog
          title={"Decline the Leave of " + declining.person}
          saveLabel="Decline"
          start={{ answer: "" }}
          save={(v) =>
            sendTo(`leave/${declining.id}/answer`, { approve: false, ...v })
          }
          onClose={() => setDeclining(null)}
        >
          {(v, set) => (
            <Text
              label="Why"
              rows={3}
              max={300}
              hint="They read this."
              value={v.answer}
              onChange={(answer) => set({ answer })}
            />
          )}
        </EditDialog>
      )}
    </Panel>
  );
}

/** KindName names a kind, which the reader's own page of leave lists. */
function KindName({ id }: { id: string }) {
  const settings = usePeopleSettings(!!id);
  return <>{id ? kindOf(settings.data?.kinds ?? [], id) : "Away"}</>;
}

function Away({ me }: { me: Overview }) {
  const [from, setFrom] = useState(() => mondayOf(today())),
    [team, setTeam] = useState(false),
    days = daysFrom(from, 14),
    read = useList<LeaveCalendar>(
      `/business/leave/calendar?from=${from}&until=${days[13]}${team ? "&team=true" : ""}`,
      { keep: "leave-calendar", maxAge, isEmpty: (d) => !d.people.length },
    );
  const now = today(),
    off = (d: string) =>
      [0, 6].includes(new Date(d + "T00:00:00Z").getUTCDay()) ||
      read.data?.holidays.includes(d);
  return (
    <Panel
      title="Who Is Away"
      action={
        <div className="bz-actions">
          {me.self && me.people && (
            <Check label="My team" checked={team} onChange={setTeam} />
          )}
          <Moves
            what="two weeks"
            onBack={() => setFrom(addDays(from, -14))}
            onNow={() => setFrom(mondayOf(now))}
            onOn={() => setFrom(addDays(from, 14))}
          />
        </div>
      }
    >
      <ListState
        read={read}
        loading="Loading the calendar…"
        empty={<p className="muted">Nobody is in the directory yet.</p>}
      >
        <TableWrap grid label="Who is away" className="bz-table bz-cal">
          <table>
            <thead>
              <tr>
                <th scope="col">
                  <span className="sr-only">Person</span>
                </th>
                {days.map((d) => (
                  <th
                    key={d}
                    scope="col"
                    className={off(d) ? "bz-off" : undefined}
                    aria-current={d === now ? "date" : undefined}
                  >
                    {dayName(d)}
                  </th>
                ))}
              </tr>
            </thead>
            <tbody>
              {read.data?.people.map((p) => (
                <tr key={p.id}>
                  <th scope="row">{p.name}</th>
                  {days.map((d) => {
                    const l = onDay(read.data!.leave, p.id, d);
                    return (
                      <td
                        key={d}
                        className={
                          off(d)
                            ? "bz-off"
                            : l &&
                              (l.state === "asked" ? "bz-asked" : "bz-away")
                        }
                      >
                        {l && !off(d) && (
                          <span>
                            {l.state === "asked"
                              ? "Asked"
                              : l.half
                                ? "Half"
                                : "Away"}
                          </span>
                        )}
                      </td>
                    );
                  })}
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      </ListState>
      <p className="muted small">
        Grey days are weekends and holidays. Sick leave only shows as away.
      </p>
    </Panel>
  );
}

/** Moves goes back and forth in time. */
export function Moves({
  what,
  onBack,
  onNow,
  onOn,
}: {
  what: string;
  onBack: () => void;
  onNow: () => void;
  onOn: () => void;
}) {
  return (
    <div className="bz-moves" role="group" aria-label="Time shown">
      <button type="button" aria-label={"Earlier " + what} onClick={onBack}>
        <ChevronLeft size={16} aria-hidden="true" />
      </button>
      <button type="button" onClick={onNow}>
        Today
      </button>
      <button type="button" aria-label={"Later " + what} onClick={onOn}>
        <ChevronRight size={16} aria-hidden="true" />
      </button>
    </div>
  );
}

export function BalanceTable({ list }: { list: Balance[] }) {
  return (
    <TableWrap label="Leave left" className="bz-table">
      <table>
        <thead>
          <tr>
            <th scope="col">Kind</th>
            <th scope="col" className="num">
              This Year
            </th>
            <th scope="col" className="num">
              Taken
            </th>
            <th scope="col" className="num">
              Planned
            </th>
            <th scope="col" className="num">
              Left
            </th>
          </tr>
        </thead>
        <tbody>
          {list.map((b) => {
            const extra = [
              b.carried && `${number(b.carried)} carried over`,
              b.changed &&
                `${b.changed > 0 ? "+" : ""}${number(b.changed)} added`,
              b.asked && `${number(b.asked)} asked for`,
            ].filter(Boolean);
            return (
              <tr key={b.kind}>
                <th scope="row">
                  {b.name}
                  {extra.length > 0 && <small>{extra.join(", ")}</small>}
                </th>
                <td className="num">
                  {number(b.days + b.carried + b.changed)}
                </td>
                <td className="num">{number(b.taken)}</td>
                <td className="num">{number(b.booked)}</td>
                <td className="num">{number(b.left)}</td>
              </tr>
            );
          })}
        </tbody>
      </table>
    </TableWrap>
  );
}

/** LeavePanel is one person's leave of a year: the reader's own, or that of
 * the person given. */
export function LeavePanel({
  person,
  year,
  onYear,
  onFeed,
}: {
  person?: Ref;
  year: string;
  onYear: (year: string) => void;
  onFeed?: () => void;
}) {
  const read = usePersonLeave(person?.id ?? "", year),
    act = useAct(),
    [changing, setChanging] = useState(false),
    now = new Date().getFullYear(),
    d = read.data;
  return (
    <Panel
      title={person ? "Leave" : "Your Leave"}
      action={
        <div className="bz-actions">
          {onFeed && (
            <button type="button" onClick={onFeed}>
              <CalendarPlus size={16} aria-hidden="true" />
              Add to Your Calendar
            </button>
          )}
          {person && d?.manage && (
            <button type="button" onClick={() => setChanging(true)}>
              Change Days
            </button>
          )}
          <select
            aria-label="Year"
            value={year || String(now)}
            onChange={(e) => onYear(e.target.value)}
          >
            {[now + 1, now, now - 1, now - 2].map((y) => (
              <option key={y}>{y}</option>
            ))}
          </select>
        </div>
      }
    >
      {act.says}
      <ListState read={read} loading="Loading leave…" empty={null}>
        {d && (
          <div className="bz-stack">
            {d.balances.length > 0 && <BalanceTable list={d.balances} />}
            {d.leave.length === 0 ? (
              <p className="muted">No leave in {d.year}.</p>
            ) : (
              <ul className="bz-rows">
                {d.leave.map((l) => (
                  <li key={l.id}>
                    <div>
                      <b>{kindOf(d.kinds, l.kind)}</b>
                      <small>
                        {spanText(l)}: {daysText(l.days)}
                        {l.note && `. “${l.note}”`}
                      </small>
                      {(l.decidedBy || l.answer) && (
                        <small>
                          {l.decidedBy && "Answered by " + l.decidedBy}
                          {l.decidedFor && " for " + l.decidedFor}
                          {l.answer && `: “${l.answer}”`}
                        </small>
                      )}
                    </div>
                    <Status tone={leaveState[l.state][0]}>
                      {leaveState[l.state][1]}
                    </Status>
                    {(l.state === "asked" ||
                      (l.state === "approved" &&
                        (d.manage || l.from >= today()))) &&
                      (d.manage || !person) && (
                        <button
                          type="button"
                          disabled={act.busy}
                          aria-label={"Withdraw leave of " + spanText(l)}
                          onClick={async () => {
                            if (
                              await confirmAction({
                                title: "Withdraw This Leave?",
                                body: `${kindOf(d.kinds, l.kind)}, ${spanText(l)}. The days come back.`,
                                confirmLabel: "Withdraw",
                                danger: true,
                              })
                            )
                              void act.run(
                                () => sendTo(`leave/${l.id}/cancel`),
                                "The leave was withdrawn.",
                              );
                          }}
                        >
                          Withdraw
                        </button>
                      )}
                  </li>
                ))}
              </ul>
            )}
            {d.changes.length > 0 && (
              <div>
                <h3>Changes to the Days</h3>
                <ul className="bz-reports">
                  {d.changes.map((c) => (
                    <li key={c.id}>
                      {kindOf(d.kinds, c.kind)}: {c.days > 0 && "+"}
                      {daysText(c.days)}
                      <small>
                        {c.note}, {c.by}, {formatDate(c.at)}
                      </small>
                    </li>
                  ))}
                </ul>
              </div>
            )}
          </div>
        )}
      </ListState>
      {changing && person && d && (
        <EditDialog
          title={"Change the Days of " + person.name}
          start={{ kind: d.kinds[0]?.id ?? "", days: "", note: "" }}
          save={(v) => {
            const days = Number(v.days.replace(",", "."));
            if (!days) throw new Error("Say how many days, such as 2 or -1.5.");
            return sendTo("leave/changes", {
              personId: person.id,
              kind: v.kind,
              year: d.year,
              days,
              note: v.note,
            });
          }}
          onClose={() => setChanging(false)}
        >
          {(v, set) => (
            <>
              <div className="form-grid">
                <KindField
                  kinds={d.kinds}
                  value={v.kind}
                  onChange={(kind) => set({ kind })}
                />
                <Text
                  label="Days"
                  required
                  hint="Less than 0 takes days away."
                  value={v.days}
                  onChange={(days) => set({ days })}
                />
              </div>
              <Text
                label="Why"
                required
                max={300}
                hint={`${person.name} reads this. The days are for ${d.year}.`}
                value={v.note}
                onChange={(note) => set({ note })}
              />
            </>
          )}
        </EditDialog>
      )}
    </Panel>
  );
}

function KindField({
  kinds,
  value,
  onChange,
}: {
  kinds: LeaveKind[];
  value: string;
  onChange: (kind: string) => void;
}) {
  return (
    <Field label="Kind">
      <select value={value} onChange={(e) => onChange(e.target.value)}>
        {kinds.map((k) => (
          <option key={k.id} value={k.id}>
            {k.name}
          </option>
        ))}
      </select>
    </Field>
  );
}

/** LeaveDialog asks for leave, and says what it means before it is sent. */
export function LeaveDialog({
  me,
  onDone,
  onClose,
}: {
  me: Overview;
  onDone: (said: string) => void;
  onClose: () => void;
}) {
  const manage = me.people === "manage",
    own = usePersonLeave("", "", !!me.self),
    settings = usePeopleSettings(!me.self),
    people = usePeople(manage),
    kinds = own.data?.kinds ?? settings.data?.kinds;
  if (!kinds)
    return (
      <Modal title="Request Leave" onClose={onClose} medium>
        <ListState
          read={me.self ? own : settings}
          loading="Loading…"
          empty={null}
        >
          {null}
        </ListState>
      </Modal>
    );
  const start: LeaveInput = {
    personId: me.self,
    kind: kinds[0]?.id ?? "",
    from: "",
    until: "",
    half: false,
    note: "",
  };
  return (
    <EditDialog
      title={me.self ? "Request Leave" : "Add Leave"}
      saveLabel={me.self ? "Send Request" : "Add Leave"}
      start={start}
      save={async (v) => {
        const got = await sendTo<{ state: string }>("leave", ready(v));
        onDone(
          got.state === "approved"
            ? "The leave is in the calendar."
            : "The request was sent.",
        );
      }}
      onClose={onClose}
    >
      {(v, set) => (
        <>
          {manage && (
            <PersonField
              label="For"
              required
              people={people.data?.people}
              value={v.personId}
              hint={
                v.personId && v.personId !== me.self
                  ? "Leave you add for someone else counts at once."
                  : undefined
              }
              onChange={(personId) => set({ personId })}
            />
          )}
          <KindField
            kinds={kinds}
            value={v.kind}
            onChange={(kind) => set({ kind })}
          />
          <div className="form-grid">
            <Text
              label="First Day Away"
              type="date"
              required
              value={v.from}
              onChange={(from) =>
                set({
                  from,
                  until: v.until && v.until >= from ? v.until : from,
                })
              }
            />
            <Text
              label="Last Day Away"
              type="date"
              required
              value={v.until}
              onChange={(until) => set({ until })}
            />
          </div>
          {v.from && v.from === v.until && (
            <Check
              label="Only half of the day"
              checked={v.half}
              onChange={(half) => set({ half })}
            />
          )}
          <Text
            label="Note"
            max={300}
            value={v.note}
            onChange={(note) => set({ note })}
          />
          <CheckLeave of={ready(v)} />
        </>
      )}
    </EditDialog>
  );
}

const ready = (v: LeaveInput) => ({ ...v, half: v.half && v.from === v.until });

/** CheckLeave says what a request comes to, as it is typed. */
function CheckLeave({ of }: { of: LeaveInput }) {
  const [said, setSaid] = useState<LeaveCheck | null>(null),
    [error, setError] = useState(""),
    body = JSON.stringify({ ...of, note: "" }),
    whole = !!(of.personId && of.kind && of.from && of.until >= of.from);
  useEffect(() => {
    setSaid(null);
    setError("");
    if (!whole) return;
    let on = true;
    const wait = setTimeout(() => {
      sendTo<LeaveCheck>("leave/check", JSON.parse(body))
        .then((c) => on && setSaid(c))
        .catch((e) => on && setError(message(e)));
    }, 250);
    return () => {
      on = false;
      clearTimeout(wait);
    };
  }, [body, whole]);
  return (
    <div aria-live="polite">
      <ErrorBox error={error} />
      {said?.problem ? (
        <Status tone="bad">{said.problem}</Status>
      ) : (
        said && (
          <p>
            {daysText(said.days)}
            {said.skipped > 0 &&
              `, without ${daysText(said.skipped)} off in between`}
            .{" "}
            {said.left.map(
              (l) => `${daysText(l.left)} left for ${l.year} after it. `,
            )}
            {said.to ? `${said.to} answers.` : "Nobody has to approve it."}
            {said.away.length > 0 &&
              ` Also away then: ${said.away.join(", ")}.`}
          </p>
        )
      )}
    </div>
  );
}

export function StandInDialog({ onClose }: { onClose: () => void }) {
  const read = useList<StandIn>("/business/me/stand-in", {
      maxAge: 0,
      isEmpty: () => false,
    }),
    calendar = useList<LeaveCalendar>(
      `/business/leave/calendar?from=${today()}&until=${today()}`,
      { maxAge, isEmpty: () => false },
    ),
    me = useMe();
  if (!read.data)
    return (
      <Modal title="Stand-In" onClose={onClose} medium>
        <ListState read={read} loading="Loading…" empty={null}>
          {null}
        </ListState>
      </Modal>
    );
  const start = read.data;
  return (
    <EditDialog
      title="Stand-In"
      start={start}
      save={({ personId, from, until }) => {
        if (!personId) throw new Error("Choose who stands in for you.");
        return sendTo(
          "me/stand-in",
          { personId, person: "", from, until },
          "PUT",
        );
      }}
      remove={
        start.personId
          ? {
              label: "End Stand-In",
              body: "Requests of your team come to you again.",
              run: () =>
                sendTo(
                  "me/stand-in",
                  { personId: "", person: "", from: "", until: "" },
                  "PUT",
                ),
            }
          : undefined
      }
      onClose={onClose}
    >
      {(v, set) => (
        <>
          <p>
            While you are away, they answer requests for leave and hours of your
            team. The record says that they did it for you.
          </p>
          <Field label="Who Stands In for You" required>
            <select
              value={v.personId}
              onChange={(e) => set({ personId: e.target.value })}
            >
              <option value="">Choose one</option>
              {withSaved(calendar.data?.people, start).map(
                (p) =>
                  p.id !== me.data?.self && (
                    <option key={p.id} value={p.id}>
                      {p.name}
                    </option>
                  ),
              )}
            </select>
          </Field>
          <div className="form-grid">
            <Text
              label="From"
              type="date"
              required
              value={v.from}
              onChange={(from) => set({ from })}
            />
            <Text
              label="Until"
              type="date"
              required
              value={v.until}
              onChange={(until) => set({ until })}
            />
          </div>
        </>
      )}
    </EditDialog>
  );
}

/** withSaved keeps the saved stand-in among those to choose from. */
const withSaved = (people: Ref[] = [], s: StandIn): Ref[] =>
  !s.personId || people.some((p) => p.id === s.personId)
    ? people
    : [...people, { id: s.personId, name: s.person }];

const weekdays = ["Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"];

function RulesDialog({ onClose }: { onClose: () => void }) {
  const read = usePeopleSettings(),
    people = usePeople();
  if (!read.data)
    return (
      <Modal title="Leave Rules" onClose={onClose} medium>
        <ListState read={read} loading="Loading…" empty={null}>
          {null}
        </ListState>
      </Modal>
    );
  const spots = [
    ...new Set(
      (people.data?.people ?? []).map((p) => p.location).filter(Boolean),
    ),
  ];
  return (
    <EditDialog
      title="Leave Rules"
      saveLabel="Save Rules"
      start={read.data}
      save={(v) => sendTo("people/settings", v, "PUT")}
      onClose={onClose}
    >
      {(v, set) => (
        <>
          <Kinds v={v} set={set} />
          {v.places.map((p, i) => (
            <Place
              key={i}
              place={p}
              first={i === 0}
              v={v}
              spots={spots}
              onChange={(change) =>
                set({
                  places: v.places.map((x, n) =>
                    n === i ? { ...x, ...change } : x,
                  ),
                })
              }
              onRemove={() =>
                set({ places: v.places.filter((_, n) => n !== i) })
              }
            />
          ))}
          <button
            type="button"
            onClick={() =>
              set({
                places: [
                  ...v.places,
                  { ...v.places[0], location: "", extra: [], days: {} },
                ],
              })
            }
          >
            <Plus size={16} aria-hidden="true" />
            Add Rules for a Location
          </button>
        </>
      )}
    </EditDialog>
  );
}

function Kinds({
  v,
  set,
}: {
  v: PeopleSettings;
  set: (change: Partial<PeopleSettings>) => void;
}) {
  const put = (i: number, change: Partial<LeaveKind>) =>
    set({ kinds: v.kinds.map((k, n) => (n === i ? { ...k, ...change } : k)) });
  return (
    <fieldset className="bz-steps">
      <legend>Kinds of Leave</legend>
      {v.kinds.map((k, i) => {
        const name = k.name || `kind ${i + 1}`;
        return (
          <div key={k.id || "new" + i} className="bz-rule">
            <input
              aria-label={`Name of kind ${i + 1}`}
              required
              maxLength={60}
              value={k.name}
              onChange={(e) => put(i, { name: e.target.value })}
            />
            <label>
              <input
                type="number"
                min={0}
                max={366}
                step={0.5}
                aria-label={`Days a year of ${name}`}
                value={k.days}
                onChange={(e) => put(i, { days: Number(e.target.value) })}
              />
              days a year
            </label>
            <label>
              <input
                type="number"
                min={0}
                max={366}
                step={0.5}
                aria-label={`Days of ${name} that move to the next year`}
                value={k.carry}
                onChange={(e) => put(i, { carry: Number(e.target.value) })}
              />
              move on
            </label>
            <Check
              label="Needs approval"
              checked={k.asks}
              onChange={(asks) => put(i, { asks })}
            />
            <Check
              label="Cannot go below zero"
              checked={k.limited}
              onChange={(limited) => put(i, { limited })}
            />
            <Check
              label="Shows only as away"
              checked={k.quiet}
              onChange={(quiet) => put(i, { quiet })}
            />
            <button
              type="button"
              disabled={v.kinds.length === 1}
              aria-label={"Remove " + name}
              onClick={() => set({ kinds: v.kinds.filter((_, n) => n !== i) })}
            >
              Remove
            </button>
          </div>
        );
      })}
      <button
        type="button"
        onClick={() =>
          set({
            kinds: [
              ...v.kinds,
              {
                id: "",
                name: "",
                days: 0,
                carry: 0,
                limited: false,
                asks: true,
                quiet: false,
              },
            ],
          })
        }
      >
        <Plus size={16} aria-hidden="true" />
        Add Kind
      </button>
    </fieldset>
  );
}

function Place({
  place: p,
  first,
  v,
  spots,
  onChange,
  onRemove,
}: {
  place: LeavePlace;
  first: boolean;
  v: PeopleSettings;
  spots: string[];
  onChange: (change: Partial<LeavePlace>) => void;
  onRemove: () => void;
}) {
  const where = first ? "everyone else" : p.location || "this location",
    // Typed as text, so that a comma can be typed.
    [extra, setExtra] = useState(p.extra.join(", "));
  return (
    <fieldset className="bz-steps">
      <legend>
        {first
          ? v.places.length > 1
            ? "Everyone Else"
            : "Days Off"
          : p.location || "A Location"}
      </legend>
      {!first && (
        <Field label="Location" required>
          <select
            required
            value={p.location}
            onChange={(e) => onChange({ location: e.target.value })}
          >
            <option value="">Choose one</option>
            {[...new Set([...spots, p.location])].filter(Boolean).map((s) => (
              <option key={s}>{s}</option>
            ))}
          </select>
        </Field>
      )}
      <Field label="Public Holidays">
        <select
          value={p.holidays}
          onChange={(e) => onChange({ holidays: e.target.value })}
        >
          <option value="">None</option>
          {v.calendars.map((c) => (
            <option key={c.id} value={c.id}>
              {c.name}
            </option>
          ))}
        </select>
      </Field>
      <Field
        label="Other Days Off"
        hint="Days with commas between them, such as 2027-12-24, 2027-12-31."
      >
        <input
          value={extra}
          onChange={(e) => {
            setExtra(e.target.value);
            onChange({
              extra: e.target.value.split(/[\s,]+/).filter(Boolean),
            });
          }}
        />
      </Field>
      <div role="group" aria-label={"Working days of " + where}>
        {weekdays.map((name, i) => (
          <Check
            key={name}
            label={name}
            checked={p.weekdays.includes(i + 1)}
            onChange={(on) =>
              onChange({
                weekdays: on
                  ? [...p.weekdays, i + 1].sort()
                  : p.weekdays.filter((d) => d !== i + 1),
              })
            }
          />
        ))}
      </div>
      {!first && (
        <>
          <div>
            {v.kinds
              .filter((k) => k.id)
              .map((k) => (
                <label key={k.id}>
                  <input
                    type="number"
                    min={0}
                    max={366}
                    step={0.5}
                    placeholder={String(k.days)}
                    aria-label={`Days a year of ${k.name} for ${where}`}
                    value={p.days[k.id] ?? ""}
                    onChange={(e) => {
                      const { [k.id]: _, ...rest } = p.days;
                      onChange({
                        days:
                          e.target.value === ""
                            ? rest
                            : { ...rest, [k.id]: Number(e.target.value) },
                      });
                    }}
                  />
                  {k.name}
                </label>
              ))}
          </div>
          <button type="button" onClick={onRemove}>
            Remove Rules for {where}
          </button>
        </>
      )}
    </fieldset>
  );
}

/** nextLeave is the first leave that is not over. */
export const nextLeave = (d?: PersonLeave) =>
  d?.leave
    .filter(
      (l) =>
        l.until >= today() && (l.state === "approved" || l.state === "asked"),
    )
    .sort((a, b) => a.from.localeCompare(b.from))[0];

/** LeaveSummary is what is left, on My Page. */
export function LeaveSummary({ onFeed }: { onFeed: () => void }) {
  const read = usePersonLeave("", ""),
    next = nextLeave(read.data);
  return (
    <Panel
      title="Leave"
      action={
        <div className="bz-actions">
          <button type="button" onClick={onFeed}>
            <CalendarPlus size={16} aria-hidden="true" />
            Add to Your Calendar
          </button>
          <a href={pageHash("leave")}>All Leave</a>
        </div>
      }
    >
      <ListState read={read} loading="Loading leave…" empty={null}>
        {read.data && <BalanceTable list={read.data.balances} />}
        <p>
          {next
            ? `Next: ${spanText(next)}, ${leaveState[next.state][1].toLowerCase()}.`
            : "No leave is planned."}
        </p>
      </ListState>
    </Panel>
  );
}
