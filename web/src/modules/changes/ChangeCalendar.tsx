import {
  useCallback,
  useEffect,
  useMemo,
  useState,
  type FormEvent,
} from "react";
import { ChevronLeft, ChevronRight, Plus } from "lucide-react";
import { api, message, type Role } from "../../lib/api";
import { useLive } from "../../lib/live";
import {
  Empty,
  ErrorBox,
  Field,
  LiveNotice,
  Modal,
  SectionTitle,
} from "../../components/ui";
import { Ago, Panel, Status, Tabs } from "../../components/workspace";
import RowMenu from "../../components/RowMenu";
import {
  blankSchedule,
  describeSchedule,
  ScheduleEditor,
} from "../../components/ScheduleEditor";
import {
  addDays,
  classes,
  classLabel,
  days,
  describeScope,
  emptyScope,
  items,
  modeLabel,
  modes,
  modeTone,
  overlaps,
  range,
  requestStateTone,
  sameDay,
  step,
  untilWords,
  type Calendar,
  type ChangeRequest,
  type Freeze,
  type Item,
  type Override,
  type Scope,
  type View,
} from "./model";
import "./changes.css";
import { formatDate, formatDateTime, formatTime } from "../../lib/datetime";
import { HelpTip } from "../../components/HelpTip";
import { SubscribeButton } from "./Subscribe";
import { pluginHash } from "../../lib/workspaces";

type Named = { id: string; name: string; environmentId?: string };

// useNames loads Server and Stack names for scopes and pickers.
function useNames() {
  const [servers, setServers] = useState<Named[]>([]);
  const [stacks, setStacks] = useState<Named[]>([]);
  useEffect(() => {
    api<Named[]>("/environments")
      .then(setServers)
      .catch(() => {});
    api<Named[]>("/stacks")
      .then(setStacks)
      .catch(() => {});
  }, []);
  const names = useMemo(
    () =>
      Object.fromEntries([...servers, ...stacks].map((x) => [x.id, x.name])),
    [servers, stacks],
  );
  return { servers, stacks, names };
}

const tabs = [
  { id: "calendar", label: "Calendar" },
  { id: "freezes", label: "Freeze Windows" },
  { id: "requests", label: "Change Requests" },
  { id: "overrides", label: "Overrides" },
];

// ChangeCalendar shows past and planned changes with freeze, maintenance
// and allow windows, and manages freeze windows, change requests and
// overrides (docs/CHANGE-CALENDAR.md).
export default function ChangeCalendar({ role }: { role: Role }) {
  const [tab, setTab] = useState(() => {
    const t = new URLSearchParams(location.hash.split("?")[1] ?? "").get("tab");
    return tabs.some((x) => x.id === t) ? (t as string) : "calendar";
  });
  const names = useNames();
  return (
    <>
      <SectionTitle
        helpDoc="changes"
        eyebrow="Automation"
        title="Change Calendar"
        description="Past and planned changes, and the freeze windows that hold them back."
        action={
          <SubscribeButton
            role={role}
            servers={names.servers}
            stacks={names.stacks}
          />
        }
      />
      <Tabs label="Change calendar" tabs={tabs} active={tab} onChange={setTab}>
        {tab === "calendar" && <CalendarView names={names.names} />}
        {tab === "freezes" && <Freezes role={role} {...names} />}
        {tab === "requests" && <Requests />}
        {tab === "overrides" && <Overrides role={role} names={names.names} />}
      </Tabs>
    </>
  );
}

const views: [View, string][] = [
  ["month", "Month"],
  ["week", "Week"],
  ["day", "Day"],
  ["agenda", "Agenda"],
];

function CalendarView({ names }: { names: Record<string, string> }) {
  const [view, setView] = useState<View>("week");
  const [day, setDay] = useState(() => new Date());
  const [filter, setFilter] = useState<string[]>([]);
  const [cal, setCal] = useState<Calendar | null>(null);
  const [error, setError] = useState("");
  const { from, to } = range(view, day);
  const load = useCallback(() => {
    const q = new URLSearchParams({
      from: from.toISOString(),
      to: to.toISOString(),
    });
    if (filter.length) q.set("classes", filter.join(","));
    return api<Calendar>("/changes/calendar?" + q)
      .then((c) => {
        setCal(c);
        setError("");
      })
      .catch((e) => setError(message(e)));
    // from and to follow view and day.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [view, day.toDateString(), filter.join(",")]);
  useEffect(() => {
    void load();
  }, [load]);
  useLive(["api:/changes"], load);
  const list = useMemo(() => (cal ? items(cal) : []), [cal]);
  const title =
    view === "month"
      ? formatDate(day, { month: "long", year: "numeric" })
      : view === "day"
        ? formatDate(day, {
            weekday: "long",
            day: "numeric",
            month: "long",
          })
        : `${formatDate(from, { day: "numeric", month: "short" })} – ${formatDate(addDays(to, -1), { day: "numeric", month: "short", year: "numeric" })}`;
  return (
    <div className="change-calendar">
      <div className="change-toolbar">
        <div className="change-nav">
          <button
            type="button"
            aria-label="Previous"
            onClick={() => setDay(step(view, day, -1))}
          >
            <ChevronLeft size={16} />
          </button>
          <button type="button" onClick={() => setDay(new Date())}>
            Today
          </button>
          <button
            type="button"
            aria-label="Next"
            onClick={() => setDay(step(view, day, 1))}
          >
            <ChevronRight size={16} />
          </button>
          <h2>{title}</h2>
        </div>
        <div className="segmented" role="group" aria-label="View">
          {views.map(([v, l]) => (
            <button
              key={v}
              type="button"
              aria-pressed={view === v}
              className={view === v ? "active" : ""}
              onClick={() => setView(v)}
            >
              {l}
            </button>
          ))}
        </div>
      </div>
      <fieldset className="change-filter">
        <legend>Classes</legend>
        {classes.map(([v, l]) => (
          <label key={v} className="check">
            <input
              type="checkbox"
              checked={filter.includes(v)}
              onChange={(e) =>
                setFilter(
                  e.target.checked
                    ? [...filter, v]
                    : filter.filter((x) => x !== v),
                )
              }
            />
            {l}
          </label>
        ))}
      </fieldset>
      <ErrorBox error={error} />
      {cal?.truncated && (
        <p className="notice">
          Only the first changes in this range are shown; narrow it.
        </p>
      )}
      {cal && view === "agenda" && (
        <Agenda cal={cal} list={list} from={from} to={to} names={names} />
      )}
      {cal && view !== "agenda" && (
        <div
          className={"change-grid " + view}
          role="grid"
          aria-label="Change calendar"
        >
          {days(from, to).map((d) => (
            <DayCell
              key={d.toISOString()}
              day={d}
              cal={cal}
              list={list.filter((i) => sameDay(d, i.at))}
              dim={view === "month" && d.getMonth() !== day.getMonth()}
              full={view === "day"}
            />
          ))}
        </div>
      )}
      <Legend />
    </div>
  );
}

function Legend() {
  return (
    <p className="change-legend muted">
      <span className="change-band freeze block state-surface" /> Freeze: block{" "}
      <span className="change-band freeze approval state-surface" /> Freeze:
      approval <span className="change-band freeze warn state-surface" />{" "}
      Freeze: warn <span className="change-band window state-surface" />{" "}
      Maintenance or allow window
    </p>
  );
}

function DayCell({
  day,
  cal,
  list,
  dim,
  full,
}: {
  day: Date;
  cal: Calendar;
  list: Item[];
  dim: boolean;
  full: boolean;
}) {
  const today = sameDay(day, new Date().toISOString());
  const freezes = cal.freezes.filter((f) => overlaps(day, f.from, f.to));
  const bands = cal.bands.filter((b) => overlaps(day, b.from, b.to));
  const shown = full ? list : list.slice(0, 6);
  return (
    <div
      role="gridcell"
      className={"change-day" + (dim ? " dim" : "") + (today ? " today" : "")}
      aria-label={day.toDateString()}
    >
      <div className="change-day-head">
        {formatDate(day, { weekday: "short", day: "numeric" })}
      </div>
      {freezes.map((f) => (
        <div
          key={f.freezeId + f.from}
          className={"change-band freeze state-surface " + f.mode}
          title={`${f.title}: ${modeLabel(f.mode)}, ${formatDateTime(f.from)} – ${formatDateTime(f.to)}`}
        >
          {f.title}
        </div>
      ))}
      {bands.map((b) => (
        <a
          key={b.id}
          href={b.link || undefined}
          className="change-band window state-surface"
          title={`${b.title} (${b.source}), ${formatDateTime(b.from)} – ${formatDateTime(b.to)}`}
        >
          {b.title}
        </a>
      ))}
      <ul className="change-items">
        {shown.map((i) => (
          <li key={i.id} className={i.past ? "" : "planned"}>
            <ItemLine item={i} />
          </li>
        ))}
      </ul>
      {list.length > shown.length && (
        <p className="muted">{list.length - shown.length} more</p>
      )}
    </div>
  );
}

function ItemLine({ item: i }: { item: Item }) {
  const time = formatTime(i.at, {
    hour: "2-digit",
    minute: "2-digit",
  });
  const body = (
    <Status tone={i.tone}>
      <span className="change-time">{time}</span> {i.label}
    </Status>
  );
  return (
    <span title={`${classLabel(i.class)} · ${i.note}`}>
      {i.link ? <a href={i.link}>{body}</a> : body}
    </span>
  );
}

function Agenda({
  cal,
  list,
  from,
  to,
  names,
}: {
  cal: Calendar;
  list: Item[];
  from: Date;
  to: Date;
  names: Record<string, string>;
}) {
  const active = days(from, to).filter(
    (d) =>
      list.some((i) => sameDay(d, i.at)) ||
      cal.freezes.some((f) => overlaps(d, f.from, f.to)),
  );
  if (!active.length)
    return (
      <Empty title="Nothing in These Two Weeks">
        No changes, planned changes or freezes.
      </Empty>
    );
  return (
    <div className="change-agenda">
      {active.map((d) => (
        <section key={d.toISOString()}>
          <h3>
            {formatDate(d, {
              weekday: "long",
              day: "numeric",
              month: "long",
            })}
          </h3>
          {cal.freezes
            .filter((f) => overlaps(d, f.from, f.to))
            .map((f) => (
              <p key={f.freezeId + f.from}>
                <Status tone={modeTone(f.mode)}>
                  Freeze {f.title}: {modeLabel(f.mode)},{" "}
                  {formatDateTime(f.from)} – {formatDateTime(f.to)}
                </Status>
              </p>
            ))}
          <div className="table-scroll">
            <table className="table">
              <tbody>
                {list
                  .filter((i) => sameDay(d, i.at))
                  .map((i) => {
                    const e = cal.events.find((x) => "e:" + x.id === i.id);
                    const p = cal.planned.find((x) => "p:" + x.id === i.id);
                    const scope = e ?? p;
                    return (
                      <tr key={i.id}>
                        <td>
                          <ItemLine item={i} />
                        </td>
                        <td>{classLabel(i.class)}</td>
                        <td className="muted">
                          {scope
                            ? describeScope(
                                {
                                  ...emptyScope(),
                                  servers: scope.servers,
                                  stacks: scope.stacks,
                                },
                                names,
                              )
                            : ""}
                        </td>
                        <td className="muted">{i.note}</td>
                      </tr>
                    );
                  })}
              </tbody>
            </table>
          </div>
        </section>
      ))}
    </div>
  );
}

// Freeze windows.

const blankFreeze = (): Freeze => ({
  id: "",
  title: "",
  description: "",
  schedule: blankSchedule(),
  scope: emptyScope(),
  classes: classes.map(([v]) => v).filter((v) => v !== "restores"),
  appliesTo: "all",
  mode: "block",
  deferred: "wait",
  approval: {
    workspace: "",
    groups: [],
    roles: [],
    allowSelf: false,
    expiresHours: 24,
    passMinutes: 60,
  },
  override: { allowed: true, maxMinutes: 120, requireIncident: false },
  enabled: true,
  createdBy: "",
  updatedBy: "",
  version: 0,
  createdAt: "",
  updatedAt: "",
  on: false,
});

function Freezes({
  role,
  servers,
  stacks,
  names,
}: {
  role: Role;
  servers: Named[];
  stacks: Named[];
  names: Record<string, string>;
}) {
  const [archived, setArchived] = useState(false);
  const [list, setList] = useState<Freeze[] | null>(null);
  const [editing, setEditing] = useState<Freeze | null>(null);
  const [error, setError] = useState("");
  const admin = role === "admin";
  const load = useCallback(
    () =>
      api<Freeze[]>("/changes/freezes" + (archived ? "?archived=true" : ""))
        .then(setList)
        .catch((e) => setError(message(e))),
    [archived],
  );
  useEffect(() => {
    void load();
  }, [load]);
  useLive(["api:/changes"], load);
  async function act(f: Freeze, action: "archive" | "restore") {
    setError("");
    try {
      await api(`/changes/freezes/${f.id}/${action}`, "POST");
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  async function toggle(f: Freeze) {
    setError("");
    try {
      await api("/changes/freezes/" + f.id, "PUT", {
        ...f,
        enabled: !f.enabled,
      });
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Panel
      title={archived ? "Archived Freeze Windows" : "Freeze Windows"}
      action={
        <div className="change-actions">
          <label className="check">
            <input
              type="checkbox"
              checked={archived}
              onChange={(e) => setArchived(e.target.checked)}
            />
            Archived
          </label>
          {admin && !archived && (
            <button
              type="button"
              className="primary"
              onClick={() => setEditing(blankFreeze())}
            >
              <Plus size={16} /> New Freeze Window
            </button>
          )}
        </div>
      }
    >
      <ErrorBox error={error} />
      {list && !list.length && (
        <Empty
          title={archived ? "No Archived Freezes" : "No Freeze Windows"}
          action={
            admin && !archived ? (
              <button type="button" onClick={() => setEditing(blankFreeze())}>
                New Freeze Window
              </button>
            ) : undefined
          }
        >
          <HelpTip as="span" doc="changes">
            {archived
              ? "Archived freezes are kept so the ledger keeps naming them."
              : "A freeze window blocks changes, holds them for an approval or warns."}
          </HelpTip>
        </Empty>
      )}
      {list && list.length > 0 && (
        <div className="table-scroll">
          <table className="table">
            <thead>
              <tr>
                <th>Title</th>
                <th>When</th>
                <th>Scope</th>
                <th>Mode</th>
                <th>Now</th>
                <th aria-label="Actions" />
              </tr>
            </thead>
            <tbody>
              {list.map((f) => (
                <tr key={f.id}>
                  <td>
                    <strong>{f.title}</strong>
                    {f.description && (
                      <div className="muted">{f.description}</div>
                    )}
                  </td>
                  <td>{describeSchedule(f.schedule)}</td>
                  <td>
                    {describeScope(f.scope, names)}
                    <div className="muted">
                      {f.classes.length === classes.length || !f.classes.length
                        ? "Every change"
                        : f.classes.map(classLabel).join(", ")}
                      {f.appliesTo === "automatic" && " · automatic only"}
                    </div>
                  </td>
                  <td>
                    <Status tone={modeTone(f.mode)}>{modeLabel(f.mode)}</Status>
                  </td>
                  <td>
                    {f.archivedAt ? (
                      <span className="muted">
                        Archived <Ago at={f.archivedAt} />
                      </span>
                    ) : !f.enabled ? (
                      <span className="muted">Turned off</span>
                    ) : f.on ? (
                      <Status tone="bad">On {untilWords(f.current?.to)}</Status>
                    ) : f.next ? (
                      <span className="muted">
                        Next {formatDateTime(f.next.from)}
                      </span>
                    ) : (
                      <span className="muted">Not planned</span>
                    )}
                  </td>
                  <td>
                    {f.quiet ? (
                      <a href={pluginHash(f.quiet.plugin)}>Open Plugin</a>
                    ) : (
                      admin && (
                        <RowMenu
                          label={"Actions for " + f.title}
                          actions={
                            f.archivedAt
                              ? [
                                  {
                                    label: "Restore",
                                    onSelect: () => act(f, "restore"),
                                  },
                                ]
                              : [
                                  {
                                    label: "Edit",
                                    onSelect: () => setEditing(f),
                                  },
                                  {
                                    label: f.enabled ? "Turn Off" : "Turn On",
                                    onSelect: () => toggle(f),
                                  },
                                  {
                                    label: "Archive",
                                    onSelect: () => act(f, "archive"),
                                  },
                                ]
                          }
                        />
                      )
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {editing && (
        <FreezeEditor
          freeze={editing}
          servers={servers}
          stacks={stacks}
          onClose={() => setEditing(null)}
          onSaved={() => {
            setEditing(null);
            void load();
          }}
        />
      )}
    </Panel>
  );
}

const split = (s: string) =>
  s
    .split(/[,\s]+/)
    .map((x) => x.trim())
    .filter(Boolean);

function FreezeEditor({
  freeze,
  servers,
  stacks,
  onClose,
  onSaved,
}: {
  freeze: Freeze;
  servers: Named[];
  stacks: Named[];
  onClose: () => void;
  onSaved: () => void;
}) {
  const [f, setF] = useState(freeze);
  const [dirty, setDirty] = useState(false);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const set = (patch: Partial<Freeze>) => {
    setDirty(true);
    setF((x) => ({ ...x, ...patch }));
  };
  const setScope = (patch: Partial<Scope>) =>
    set({ scope: { ...f.scope, ...patch } });
  // Someone else saving this freeze while it is open says so.
  const reload = useCallback(async () => {
    if (!freeze.id) return;
    const latest = await api<Freeze>("/changes/freezes/" + freeze.id);
    if (latest.version !== freeze.version) setF(latest);
  }, [freeze.id, freeze.version]);
  const live = useLive(
    freeze.id ? ["api:/changes/freezes/" + freeze.id] : [],
    reload,
    {
      dirty: () => dirty,
    },
  );
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      await api(
        f.id ? "/changes/freezes/" + f.id : "/changes/freezes",
        f.id ? "PUT" : "POST",
        f,
      );
      onSaved();
    } catch (err) {
      setError(message(err));
      setBusy(false);
    }
  }
  const pick = (
    label: string,
    all: Named[],
    chosen: string[],
    onChange: (ids: string[]) => void,
  ) => (
    <Field label={label}>
      <select
        multiple
        value={chosen}
        size={Math.min(6, Math.max(3, all.length))}
        onChange={(e) =>
          onChange([...e.target.selectedOptions].map((o) => o.value))
        }
      >
        {all.map((x) => (
          <option key={x.id} value={x.id}>
            {x.name}
          </option>
        ))}
      </select>
    </Field>
  );
  return (
    <Modal
      title={f.id ? "Edit Freeze Window" : "New Freeze Window"}
      onClose={onClose}
      wide
    >
      <form className="change-freeze-form" onSubmit={save}>
        <LiveNotice stale={live.stale} onReload={reload} />
        <ErrorBox error={error} />
        <div className="form-grid">
          <Field label="Title">
            <input
              value={f.title}
              maxLength={150}
              required
              placeholder="Black Friday"
              onChange={(e) => set({ title: e.target.value })}
            />
          </Field>
          <Field label="Description">
            <input
              value={f.description}
              maxLength={2000}
              onChange={(e) => set({ description: e.target.value })}
            />
          </Field>
        </div>
        <ScheduleEditor
          value={f.schedule}
          onChange={(patch) => set({ schedule: { ...f.schedule, ...patch } })}
        />
        <fieldset className="change-fieldset">
          <legend>Scope</legend>
          <label className="check">
            <input
              type="checkbox"
              checked={f.scope.everything}
              onChange={(e) => setScope({ everything: e.target.checked })}
            />
            Everything
          </label>
          {!f.scope.everything && (
            <div className="form-grid">
              {pick("Servers", servers, f.scope.servers, (servers) =>
                setScope({ servers }),
              )}
              {pick("Stacks", stacks, f.scope.stacks, (stacks) =>
                setScope({ stacks }),
              )}
              <Field label="Server tags" hint="Comma-separated.">
                <input
                  value={f.scope.tags.join(", ")}
                  onChange={(e) => setScope({ tags: split(e.target.value) })}
                />
              </Field>
              <Field
                label="Environments"
                hint="Servers tagged env:<name>, such as prod."
              >
                <input
                  value={f.scope.environments.join(", ")}
                  onChange={(e) =>
                    setScope({ environments: split(e.target.value) })
                  }
                />
              </Field>
            </div>
          )}
        </fieldset>
        <fieldset className="change-fieldset st-days">
          <legend>Changes it holds</legend>
          {classes.map(([v, l]) => (
            <label key={v} className="check">
              <input
                type="checkbox"
                checked={f.classes.includes(v)}
                onChange={(e) =>
                  set({
                    classes: e.target.checked
                      ? [...f.classes, v]
                      : f.classes.filter((x) => x !== v),
                  })
                }
              />
              {l}
            </label>
          ))}
        </fieldset>
        <div className="form-grid">
          <Field
            helpDoc="changes"
            label="Mode"
            hint={modes.find(([v]) => v === f.mode)?.[2]}
          >
            <select
              value={f.mode}
              onChange={(e) => set({ mode: e.target.value as Freeze["mode"] })}
            >
              {modes.map(([v, l]) => (
                <option key={v} value={v}>
                  {l}
                </option>
              ))}
            </select>
          </Field>
          <Field label="Applies to">
            <select
              value={f.appliesTo}
              onChange={(e) =>
                set({ appliesTo: e.target.value as Freeze["appliesTo"] })
              }
            >
              <option value="all">Every change</option>
              <option value="automatic">Automatic changes only</option>
            </select>
          </Field>
          <Field
            label="Automatic changes"
            hint="Schedules, automation, remediation and package runs."
          >
            <select
              value={f.deferred}
              onChange={(e) =>
                set({ deferred: e.target.value as Freeze["deferred"] })
              }
            >
              <option value="wait">Wait until the freeze ends</option>
              <option value="skip">Skip them</option>
            </select>
          </Field>
        </div>
        {f.mode === "approval" && (
          <fieldset className="change-fieldset">
            <legend>Approval</legend>
            <div className="form-grid">
              <Field
                label="Approver roles"
                hint="Comma-separated; empty is administrators."
              >
                <input
                  value={f.approval.roles.join(", ")}
                  onChange={(e) =>
                    set({
                      approval: { ...f.approval, roles: split(e.target.value) },
                    })
                  }
                />
              </Field>
              <Field label="Request expires (hours)">
                <input
                  type="number"
                  min={1}
                  max={720}
                  value={f.approval.expiresHours}
                  onChange={(e) =>
                    set({
                      approval: {
                        ...f.approval,
                        expiresHours: Number(e.target.value),
                      },
                    })
                  }
                />
              </Field>
              <Field
                label="Approved change starts within (minutes)"
                hint="It is let through once."
              >
                <input
                  type="number"
                  min={5}
                  max={1440}
                  value={f.approval.passMinutes}
                  onChange={(e) =>
                    set({
                      approval: {
                        ...f.approval,
                        passMinutes: Number(e.target.value),
                      },
                    })
                  }
                />
              </Field>
            </div>
            <label className="check">
              <input
                type="checkbox"
                checked={f.approval.allowSelf}
                onChange={(e) =>
                  set({
                    approval: { ...f.approval, allowSelf: e.target.checked },
                  })
                }
              />
              Requesters may approve their own changes
            </label>
          </fieldset>
        )}
        <fieldset className="change-fieldset">
          <legend>Emergency Override</legend>
          <label className="check">
            <input
              type="checkbox"
              checked={f.override.allowed}
              onChange={(e) =>
                set({ override: { ...f.override, allowed: e.target.checked } })
              }
            />
            Allow overrides, with a reason
          </label>
          {f.override.allowed && (
            <div className="form-grid">
              <Field label="Longest override (minutes)">
                <input
                  type="number"
                  min={5}
                  max={1440}
                  value={f.override.maxMinutes}
                  onChange={(e) =>
                    set({
                      override: {
                        ...f.override,
                        maxMinutes: Number(e.target.value),
                      },
                    })
                  }
                />
              </Field>
              <label className="check">
                <input
                  type="checkbox"
                  checked={f.override.requireIncident}
                  onChange={(e) =>
                    set({
                      override: {
                        ...f.override,
                        requireIncident: e.target.checked,
                      },
                    })
                  }
                />
                Require an incident
              </label>
            </div>
          )}
        </fieldset>
        <label className="check">
          <input
            type="checkbox"
            checked={f.enabled}
            onChange={(e) => set({ enabled: e.target.checked })}
          />
          Turned on
        </label>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button type="submit" className="primary" disabled={busy}>
            {busy ? "Saving…" : "Save Freeze Window"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

// Change requests.

function Requests() {
  const [list, setList] = useState<ChangeRequest[] | null>(null);
  const [error, setError] = useState("");
  const load = useCallback(
    () =>
      api<ChangeRequest[]>("/changes/requests")
        .then(setList)
        .catch((e) => setError(message(e))),
    [],
  );
  useEffect(() => {
    void load();
  }, [load]);
  useLive(["api:/changes", "api:/approvals"], load);
  async function cancel(r: ChangeRequest) {
    setError("");
    try {
      await api(`/changes/requests/${r.id}/cancel`, "POST");
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Panel title="Change Requests">
      <ErrorBox error={error} />
      {list && !list.length && (
        <Empty title="No Change Requests">
          <HelpTip as="span" doc="changes">
            When a freeze needs an approval, a refused change can ask for one;
            once approved it is let through once.
          </HelpTip>
        </Empty>
      )}
      {list && list.length > 0 && (
        <div className="table-scroll">
          <table className="table">
            <thead>
              <tr>
                <th>Request</th>
                <th>Change</th>
                <th>Freezes</th>
                <th>State</th>
                <th aria-label="Actions" />
              </tr>
            </thead>
            <tbody>
              {list.map((r) => (
                <tr key={r.id}>
                  <td>
                    #{r.number} by {r.requestedBy} <Ago at={r.createdAt} />
                    <div className="muted">{r.reason}</div>
                  </td>
                  <td>
                    {classLabel(r.class)}: {r.label || r.kind}
                  </td>
                  <td>{r.freezes.join(", ")}</td>
                  <td>
                    <Status tone={requestStateTone(r.state)}>
                      {r.state[0].toUpperCase() + r.state.slice(1)}
                    </Status>
                    {r.state === "approved" && r.passUntil && (
                      <div className="muted">
                        Start it {untilWords(r.passUntil)}
                      </div>
                    )}
                    {r.responder && (
                      <div className="muted">by {r.responder}</div>
                    )}
                  </td>
                  <td>
                    {r.state === "waiting" && (
                      <RowMenu
                        label={"Actions for request " + r.number}
                        actions={[
                          ...(r.approvalId
                            ? [
                                {
                                  label: "Open Approval",
                                  onSelect: () => {
                                    location.hash = "#Approvals";
                                  },
                                },
                              ]
                            : []),
                          {
                            label: "Cancel Request",
                            onSelect: () => cancel(r),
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
      )}
    </Panel>
  );
}

// Overrides.

function Overrides({
  role,
  names,
}: {
  role: Role;
  names: Record<string, string>;
}) {
  const [list, setList] = useState<Override[] | null>(null);
  const [error, setError] = useState("");
  const [opening, setOpening] = useState(false);
  const load = useCallback(
    () =>
      api<Override[]>("/changes/overrides")
        .then(setList)
        .catch((e) => setError(message(e))),
    [],
  );
  useEffect(() => {
    void load();
  }, [load]);
  useLive(["api:/changes"], load);
  async function revoke(o: Override) {
    setError("");
    try {
      await api(`/changes/overrides/${o.id}/revoke`, "POST");
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Panel
      title="Overrides"
      action={
        role === "admin" && (
          <button
            type="button"
            className="danger"
            onClick={() => setOpening(true)}
          >
            Override Freeze
          </button>
        )
      }
    >
      <ErrorBox error={error} />
      {list && !list.length && (
        <Empty title="No Overrides">
          <HelpTip as="span" doc="changes">
            An emergency override lifts freezes for a while, with a reason; each
            one is audited and sent to Alerters.
          </HelpTip>
        </Empty>
      )}
      {list && list.length > 0 && (
        <div className="table-scroll">
          <table className="table">
            <thead>
              <tr>
                <th>Override</th>
                <th>Freezes</th>
                <th>Scope</th>
                <th>Time</th>
                <th>Changes</th>
                <th aria-label="Actions" />
              </tr>
            </thead>
            <tbody>
              {list.map((o) => (
                <tr key={o.id}>
                  <td>
                    #{o.number} by {o.actor}
                    <div className="muted">{o.reason}</div>
                  </td>
                  <td>{o.freezes.join(", ")}</td>
                  <td>{describeScope(o.scope, names)}</td>
                  <td>
                    {o.active ? (
                      <Status tone="warn">Active {untilWords(o.endsAt)}</Status>
                    ) : o.revokedAt ? (
                      <span className="muted">
                        Revoked by {o.revokedBy} <Ago at={o.revokedAt} />
                      </span>
                    ) : (
                      <span className="muted">
                        Ended <Ago at={o.endsAt} />
                      </span>
                    )}
                  </td>
                  <td>{o.changes}</td>
                  <td>
                    {o.active && role === "admin" && (
                      <button type="button" onClick={() => revoke(o)}>
                        Revoke
                      </button>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {opening && (
        <OverrideDialog
          onClose={() => setOpening(false)}
          onDone={() => {
            setOpening(false);
            void load();
          }}
        />
      )}
    </Panel>
  );
}

function OverrideDialog({
  onClose,
  onDone,
}: {
  onClose: () => void;
  onDone: () => void;
}) {
  const [reason, setReason] = useState("");
  const [minutes, setMinutes] = useState(60);
  const [incident, setIncident] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      await api("/changes/overrides", "POST", {
        freezeIds: [],
        scope: { ...emptyScope(), everything: true },
        classes: [],
        minutes,
        reason,
        incident,
      });
      onDone();
    } catch (err) {
      setError(message(err));
      setBusy(false);
    }
  }
  return (
    <Modal title="Override Freeze" onClose={onClose}>
      <form onSubmit={submit}>
        <p>
          This lifts every blocking freeze on now that allows overrides, for
          every change, until it ends or is revoked. It is audited and sent to
          Alerters.
        </p>
        <HelpTip doc="changes">
          To lift a freeze for one change, start the change and override it from
          the refusal.
        </HelpTip>
        <ErrorBox error={error} />
        <Field
          label="Reason"
          hint="10 characters or more. Secrets are redacted."
        >
          <textarea
            value={reason}
            required
            minLength={10}
            maxLength={2000}
            rows={3}
            onChange={(e) => setReason(e.target.value)}
          />
        </Field>
        <div className="form-grid">
          <Field label="For (minutes)">
            <input
              type="number"
              min={1}
              max={1440}
              value={minutes}
              onChange={(e) => setMinutes(Number(e.target.value))}
            />
          </Field>
          <Field
            label="Incident"
            hint="Number or ID; some freezes require one."
          >
            <input
              value={incident}
              onChange={(e) => setIncident(e.target.value)}
            />
          </Field>
        </div>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button type="submit" className="danger" disabled={busy}>
            {busy ? "Overriding…" : "Override Freeze"}
          </button>
        </div>
      </form>
    </Modal>
  );
}
