// Notification policies (#observe/policies): the routing tree that sends a
// firing alert to Alerters by its labels, and the time intervals that mute
// a policy or say when it is active. Without a tree every matching Alerter
// is told, as before. Provisioned trees and intervals are read-only here.
import { useEffect, useState } from "react";
import { Plus } from "lucide-react";
import { allows, api, message, type User } from "../../../lib/api";
import { Empty, ErrorBox, Field, Modal } from "../../../components/ui";
import {
  Panel,
  ResourceHeader,
  Status,
  Tabs,
} from "../../../components/workspace";
import { hashParams } from "./api";
import { useLoad } from "./common";

type Matcher = { label: string; op: string; value: string };
export type Policy = {
  receivers: string[];
  matchers: Matcher[];
  continue: boolean;
  mute_time_intervals: string[];
  active_time_intervals: string[];
  routes: Policy[];
};
type Tree = {
  root: Policy;
  version: number;
  provisionedFrom?: string;
  updatedBy?: string;
  updatedAt?: string;
};
type Spec = {
  times?: { start_time: string; end_time: string }[];
  weekdays?: string[];
  days_of_month?: string[];
  months?: string[];
  years?: string[];
  location?: string;
};
type Interval = {
  id: string;
  name: string;
  time_intervals: Spec[];
  provisionedFrom?: string;
  usedBy: number;
  version: number;
};
type Alerter = { id: string; name: string };
type RouteMatch = {
  path: string;
  receivers: string[];
  muted: boolean;
  why?: string;
};

const blank = (): Policy => ({
  receivers: [],
  matchers: [],
  continue: false,
  mute_time_intervals: [],
  active_time_intervals: [],
  routes: [],
});

const norm = (p: Partial<Policy>): Policy => ({
  ...blank(),
  ...p,
  receivers: p.receivers ?? [],
  matchers: p.matchers ?? [],
  mute_time_intervals: p.mute_time_intervals ?? [],
  active_time_intervals: p.active_time_intervals ?? [],
  routes: (p.routes ?? []).map(norm),
});

// Matchers are written as Prometheus writes them: team="db", env!~"dev|qa".
export const showMatchers = (ms: Matcher[]) =>
  ms.map((m) => `${m.label}${m.op}"${m.value}"`).join(", ");

export function parseMatchers(s: string): Matcher[] | string {
  const out: Matcher[] = [];
  const re =
    /\s*([a-zA-Z_][a-zA-Z0-9_]*)\s*(=~|!~|!=|=)\s*"((?:[^"\\]|\\.)*)"\s*(,|$)/y;
  let at = 0;
  const text = s.trim();
  while (at < text.length) {
    re.lastIndex = at;
    const m = re.exec(text);
    if (!m) return `Could not read the matchers from "${text.slice(at)}"`;
    out.push({ label: m[1], op: m[2], value: m[3].replace(/\\"/g, '"') });
    at = re.lastIndex;
  }
  return out;
}

// Paths address a policy in the tree: [] is the root, [0, 2] its first
// child's third child.
const at = (root: Policy, path: number[]) =>
  path.reduce((p, i) => p.routes[i], root);

function edit(root: Policy, path: number[], f: (p: Policy) => Policy | null) {
  const copy = norm(structuredClone(root));
  if (path.length === 0) return f(copy) ?? copy;
  const parent = at(copy, path.slice(0, -1));
  const i = path[path.length - 1];
  const next = f(parent.routes[i]);
  if (next) parent.routes[i] = next;
  else parent.routes.splice(i, 1);
  return copy;
}

export default function NotificationPolicies({ user }: { user: User }) {
  const canWrite = allows(user.role, "operator");
  const [tab, setTab] = useState(() =>
    hashParams().get("tab") === "intervals" ? "intervals" : "policies",
  );
  const tree = useLoad(() => api<Tree>("/observe/policies"), [], {
    keys: ["api:/observe/policies"],
  });
  const intervals = useLoad(
    () => api<Interval[]>("/observe/time-intervals"),
    [],
    { keys: ["api:/observe/time-intervals"] },
  );
  const [alerters, setAlerters] = useState<Alerter[]>([]);
  useEffect(() => {
    api<Alerter[]>("/alerters")
      .then(setAlerters)
      .catch(() => setAlerters([]));
  }, []);
  return (
    <div className="workspace-page ox-page">
      <ResourceHeader
        crumbs={[{ label: "Observe" }, { label: "Notification Policies" }]}
        title="Notification Policies"
      />
      <Tabs
        label="Notification policies"
        tabs={[
          { id: "policies", label: "Policies" },
          {
            id: "intervals",
            label: "Time Intervals",
            badge: intervals.data ? String(intervals.data.length) : undefined,
          },
        ]}
        active={tab}
        onChange={setTab}
      >
        {tab === "policies" ? (
          <PolicyTab
            tree={tree.data}
            error={tree.error}
            reload={() => void tree.reload()}
            intervals={intervals.data ?? []}
            alerters={alerters}
            canWrite={canWrite}
          />
        ) : (
          <IntervalTab
            list={intervals.data}
            error={intervals.error}
            reload={() => {
              void intervals.reload();
              void tree.reload();
            }}
            canWrite={canWrite}
          />
        )}
      </Tabs>
    </div>
  );
}

function PolicyTab({
  tree,
  error,
  reload,
  intervals,
  alerters,
  canWrite,
}: {
  tree: Tree | null | undefined;
  error: string;
  reload: () => void;
  intervals: Interval[];
  alerters: Alerter[];
  canWrite: boolean;
}) {
  const [draft, setDraft] = useState<Policy | null>(null);
  const [editing, setEditing] = useState<number[] | null>(null);
  const [saveError, setSaveError] = useState("");
  const [busy, setBusy] = useState(false);
  const provisioned = tree?.provisionedFrom;
  const writable = canWrite && !provisioned;
  const root = draft ?? (tree ? norm(tree.root) : null);
  const names = (ids: string[]) =>
    ids.map((id) => alerters.find((a) => a.id === id)?.name ?? id).join(", ");
  const save = () => {
    if (!draft || !tree) return;
    setBusy(true);
    setSaveError("");
    api("/observe/policies", "PUT", { root: draft, version: tree.version })
      .then(() => {
        setDraft(null);
        reload();
      })
      .catch((e) => setSaveError(message(e)))
      .finally(() => setBusy(false));
  };
  const empty = root && root.receivers.length === 0 && root.routes.length === 0;
  const node = (p: Policy, path: number[]) => (
    <li key={path.join(".") || "root"}>
      <div className="np-policy">
        <div>
          <strong>
            {path.length === 0
              ? "Default Policy"
              : p.matchers.length
                ? showMatchers(p.matchers)
                : "Every alert"}
          </strong>
          <span className="help-text">
            {p.receivers.length
              ? "Alerters: " + names(p.receivers)
              : path.length === 0
                ? "No Alerters: alerts that reach here go to every matching Alerter"
                : "Alerters: same as its parent"}
            {p.continue ? ". Continues to the next policy" : ""}
            {p.mute_time_intervals.length
              ? ". Muted during " + p.mute_time_intervals.join(", ")
              : ""}
            {p.active_time_intervals.length
              ? ". Active only during " + p.active_time_intervals.join(", ")
              : ""}
          </span>
        </div>
        {writable && (
          <div className="button-row">
            <button type="button" onClick={() => setEditing(path)}>
              Edit
            </button>
            <button
              type="button"
              onClick={() =>
                setDraft(
                  edit(root!, path, (x) => ({
                    ...x,
                    routes: [...x.routes, blank()],
                  })),
                )
              }
            >
              Add Child
            </button>
            {path.length > 0 && (
              <button
                type="button"
                onClick={() => setDraft(edit(root!, path, () => null))}
              >
                Remove
              </button>
            )}
          </div>
        )}
      </div>
      {p.routes.length > 0 && (
        <ol>{p.routes.map((c, i) => node(c, [...path, i]))}</ol>
      )}
    </li>
  );
  return (
    <>
      <ErrorBox error={error || saveError} />
      {provisioned && (
        <p className="help-text">
          Provisioned from {provisioned}. Change it there; it is read-only here.
        </p>
      )}
      {root && empty && !draft && (
        <Empty
          title="No Notification Policies"
          action={
            writable ? (
              <button
                type="button"
                onClick={() => setDraft({ ...blank(), routes: [blank()] })}
              >
                Start a Policy Tree
              </button>
            ) : undefined
          }
        >
          Firing alerts go to every Alerter that matches them. A policy tree
          sends each alert to chosen Alerters by its labels.
        </Empty>
      )}
      {root && (!empty || draft) && (
        <Panel
          title="Policy Tree"
          meta={draft ? "Unsaved changes" : undefined}
          action={
            draft ? (
              <div className="button-row">
                <button type="button" onClick={() => setDraft(null)}>
                  Discard
                </button>
                <button
                  type="button"
                  className="primary"
                  disabled={busy}
                  onClick={save}
                >
                  Save Policies
                </button>
              </div>
            ) : undefined
          }
        >
          <p className="help-text">
            An alert enters the default policy and goes down to the first child
            that matches it, then to that child's children. A policy that
            continues lets the next matching sibling take the alert too.
          </p>
          <ol className="np-tree">{node(root, [])}</ol>
        </Panel>
      )}
      {root && !empty && <RouteTest names={names} />}
      {editing && root && (
        <PolicyForm
          policy={at(root, editing)}
          isRoot={editing.length === 0}
          intervals={intervals}
          alerters={alerters}
          onClose={() => setEditing(null)}
          onDone={(p) => {
            setDraft(edit(root, editing, () => p));
            setEditing(null);
          }}
        />
      )}
    </>
  );
}

function PolicyForm({
  policy,
  isRoot,
  intervals,
  alerters,
  onClose,
  onDone,
}: {
  policy: Policy;
  isRoot: boolean;
  intervals: Interval[];
  alerters: Alerter[];
  onClose: () => void;
  onDone: (p: Policy) => void;
}) {
  const [matchers, setMatchers] = useState(showMatchers(policy.matchers));
  const [receivers, setReceivers] = useState(policy.receivers);
  const [cont, setCont] = useState(policy.continue);
  const [mute, setMute] = useState(policy.mute_time_intervals);
  const [active, setActive] = useState(policy.active_time_intervals);
  const [error, setError] = useState("");
  const toggle = (list: string[], v: string, set: (x: string[]) => void) =>
    set(list.includes(v) ? list.filter((x) => x !== v) : [...list, v]);
  const done = () => {
    const ms = isRoot ? [] : parseMatchers(matchers);
    if (typeof ms === "string") {
      setError(ms);
      return;
    }
    onDone({
      ...policy,
      matchers: ms,
      receivers,
      continue: cont,
      mute_time_intervals: isRoot ? [] : mute,
      active_time_intervals: isRoot ? [] : active,
    });
  };
  return (
    <Modal
      title={isRoot ? "Edit Default Policy" : "Edit Policy"}
      onClose={onClose}
    >
      <ErrorBox error={error} />
      {!isRoot && (
        <Field
          label="Matchers"
          hint='Labels the alert must have, such as team="db", severity=~"critical|page". Empty matches every alert.'
          error={error}
          onEdit={() => setError("")}
        >
          <input
            value={matchers}
            onChange={(e) => setMatchers(e.target.value)}
            spellCheck={false}
          />
        </Field>
      )}
      <fieldset>
        <legend>Alerters</legend>
        {alerters.length === 0 && (
          <p className="help-text">No Alerters yet. Add one under Alerts.</p>
        )}
        {alerters.map((a) => (
          <label className="check" key={a.id}>
            <input
              type="checkbox"
              checked={receivers.includes(a.id)}
              onChange={() => toggle(receivers, a.id, setReceivers)}
            />
            {a.name}
          </label>
        ))}
      </fieldset>
      {!isRoot && (
        <>
          <label className="check">
            <input
              type="checkbox"
              checked={cont}
              onChange={(e) => setCont(e.target.checked)}
            />
            Continue to the next matching policy
          </label>
          <fieldset>
            <legend>Muted During</legend>
            {intervals.length === 0 && (
              <p className="help-text">
                No time intervals yet. Add one on the Time Intervals tab.
              </p>
            )}
            {intervals.map((t) => (
              <label className="check" key={"m" + t.id}>
                <input
                  type="checkbox"
                  checked={mute.includes(t.name)}
                  onChange={() => toggle(mute, t.name, setMute)}
                />
                {t.name}
              </label>
            ))}
          </fieldset>
          <fieldset>
            <legend>Active Only During</legend>
            {intervals.map((t) => (
              <label className="check" key={"a" + t.id}>
                <input
                  type="checkbox"
                  checked={active.includes(t.name)}
                  onChange={() => toggle(active, t.name, setActive)}
                />
                {t.name}
              </label>
            ))}
          </fieldset>
        </>
      )}
      <div className="button-row">
        <button type="button" onClick={onClose}>
          Cancel
        </button>
        <button type="button" className="primary" onClick={done}>
          Done
        </button>
      </div>
    </Modal>
  );
}

function RouteTest({ names }: { names: (ids: string[]) => string }) {
  const [labels, setLabels] = useState('alertname="HighLoad", team="db"');
  const [result, setResult] = useState<{
    matches: RouteMatch[];
    receivers: string[];
    held: boolean;
  } | null>(null);
  const [error, setError] = useState("");
  const run = () => {
    const ms = parseMatchers(labels);
    if (typeof ms === "string") {
      setError(ms);
      return;
    }
    setError("");
    api<{ matches: RouteMatch[]; receivers: string[]; held: boolean }>(
      "/observe/policies/test",
      "POST",
      { labels: Object.fromEntries(ms.map((m) => [m.label, m.value])) },
    )
      .then(setResult)
      .catch((e) => setError(message(e)));
  };
  return (
    <Panel title="Test Routing">
      <form
        className="np-test"
        onSubmit={(e) => {
          e.preventDefault();
          run();
        }}
      >
        <Field
          label="Alert Labels"
          hint='Written as name="value", comma separated.'
          error={error}
          onEdit={() => setError("")}
        >
          <input
            value={labels}
            onChange={(e) => setLabels(e.target.value)}
            spellCheck={false}
          />
        </Field>
        <button type="submit">Test</button>
      </form>
      {result && (
        <div aria-live="polite">
          {result.held ? (
            <Status tone="warn">
              Held back now: every policy that takes it is muted
            </Status>
          ) : (
            <Status tone="good">
              Goes to {names(result.receivers) || "no Alerter"}
            </Status>
          )}
          <ul>
            {result.matches.map((m) => (
              <li key={m.path}>
                <code>{m.path}</code>: {names(m.receivers) || "no Alerter"}
                {m.muted ? ` (muted: ${m.why})` : ""}
              </li>
            ))}
          </ul>
        </div>
      )}
    </Panel>
  );
}

const describe = (s: Spec) =>
  [
    s.times?.length
      ? s.times.map((t) => `${t.start_time} to ${t.end_time}`).join(", ")
      : "",
    s.weekdays?.join(", ") ?? "",
    s.days_of_month?.length ? "days " + s.days_of_month.join(", ") : "",
    s.months?.join(", ") ?? "",
    s.years?.join(", ") ?? "",
    s.location ?? "",
  ]
    .filter(Boolean)
    .join("; ") || "Always";

function IntervalTab({
  list,
  error,
  reload,
  canWrite,
}: {
  list: Interval[] | null | undefined;
  error: string;
  reload: () => void;
  canWrite: boolean;
}) {
  const [editing, setEditing] = useState<Interval | "new" | null>(null);
  const [opError, setOpError] = useState("");
  const remove = (t: Interval) =>
    api(`/observe/time-intervals/${t.id}`, "DELETE")
      .then(reload)
      .catch((e) => setOpError(message(e)));
  return (
    <>
      <ErrorBox error={error || opError} />
      {canWrite && (
        <div className="button-row">
          <button
            type="button"
            className="primary"
            onClick={() => setEditing("new")}
          >
            <Plus size={16} aria-hidden="true" /> New Time Interval
          </button>
        </div>
      )}
      {list && list.length === 0 && (
        <Empty title="No Time Intervals">
          A time interval names times such as nights or weekends. Policies use
          it to stay quiet then, or to notify only then.
        </Empty>
      )}
      {list && list.length > 0 && (
        <Panel title="Time Intervals" meta={String(list.length)} flush>
          <div
            className="table-scroll"
            tabIndex={0}
            role="region"
            aria-label="Time intervals"
          >
            <table className="ox-table">
              <thead>
                <tr>
                  <th scope="col">Name</th>
                  <th scope="col">When</th>
                  <th scope="col">Used By</th>
                  {canWrite && (
                    <th scope="col">
                      <span className="sr-only">Actions</span>
                    </th>
                  )}
                </tr>
              </thead>
              <tbody>
                {list.map((t) => (
                  <tr key={t.id}>
                    <th scope="row">
                      {t.name}
                      {t.provisionedFrom && (
                        <span className="ox-detail">
                          Provisioned from {t.provisionedFrom}
                        </span>
                      )}
                    </th>
                    <td>{t.time_intervals.map(describe).join(" or ")}</td>
                    <td>
                      {t.usedBy === 1 ? "1 policy" : `${t.usedBy} policies`}
                    </td>
                    {canWrite && (
                      <td>
                        {!t.provisionedFrom && (
                          <div className="button-row">
                            <button type="button" onClick={() => setEditing(t)}>
                              Edit
                            </button>
                            <button
                              type="button"
                              disabled={t.usedBy > 0}
                              title={
                                t.usedBy > 0
                                  ? "Policies use it; take it off them first"
                                  : undefined
                              }
                              onClick={() => void remove(t)}
                            >
                              Delete
                            </button>
                          </div>
                        )}
                      </td>
                    )}
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </Panel>
      )}
      {editing && (
        <IntervalForm
          interval={editing === "new" ? null : editing}
          onClose={() => setEditing(null)}
          onSaved={() => {
            setEditing(null);
            reload();
          }}
        />
      )}
    </>
  );
}

const list = (s: string) =>
  s
    .split(",")
    .map((x) => x.trim())
    .filter(Boolean);

function IntervalForm({
  interval,
  onClose,
  onSaved,
}: {
  interval: Interval | null;
  onClose: () => void;
  onSaved: () => void;
}) {
  const first = interval?.time_intervals[0] ?? {};
  const [name, setName] = useState(interval?.name ?? "");
  const [times, setTimes] = useState(
    (first.times ?? []).map((t) => `${t.start_time}-${t.end_time}`).join(", "),
  );
  const [weekdays, setWeekdays] = useState((first.weekdays ?? []).join(", "));
  const [days, setDays] = useState((first.days_of_month ?? []).join(", "));
  const [months, setMonths] = useState((first.months ?? []).join(", "));
  const [years, setYears] = useState((first.years ?? []).join(", "));
  const [location, setLocation] = useState(first.location ?? "");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const save = () => {
    const spec: Spec = {
      times: list(times).map((t) => {
        const [start_time, end_time] = t.split("-").map((x) => x.trim());
        return { start_time, end_time: end_time ?? "" };
      }),
      weekdays: list(weekdays),
      days_of_month: list(days),
      months: list(months),
      years: list(years),
      location: location.trim() || undefined,
    };
    // The form edits the first interval; others (from files) are kept.
    const rest = interval?.time_intervals.slice(1) ?? [];
    setBusy(true);
    api(
      interval
        ? `/observe/time-intervals/${interval.id}`
        : "/observe/time-intervals",
      interval ? "PUT" : "POST",
      {
        name: name.trim(),
        time_intervals: [spec, ...rest],
        version: interval?.version ?? 0,
      },
    )
      .then(onSaved)
      .catch((e) => setError(message(e)))
      .finally(() => setBusy(false));
  };
  return (
    <Modal
      title={interval ? "Edit Time Interval" : "New Time Interval"}
      onClose={onClose}
    >
      <ErrorBox error={error} />
      <form
        onSubmit={(e) => {
          e.preventDefault();
          save();
        }}
      >
        <Field label="Name" required>
          <input value={name} onChange={(e) => setName(e.target.value)} />
        </Field>
        <p className="help-text">
          Every field you fill in must match; empty fields match any time.
          Separate several values with commas, and write ranges with a colon.
        </p>
        <Field
          label="Times of Day"
          hint="Such as 09:00-17:00, in 24-hour time."
        >
          <input value={times} onChange={(e) => setTimes(e.target.value)} />
        </Field>
        <Field
          label="Weekdays"
          hint="Such as monday:friday, or saturday, sunday."
        >
          <input
            value={weekdays}
            onChange={(e) => setWeekdays(e.target.value)}
          />
        </Field>
        <Field
          label="Days of the Month"
          hint="Such as 1:7, or -1 for the last day."
        >
          <input value={days} onChange={(e) => setDays(e.target.value)} />
        </Field>
        <Field label="Months" hint="Such as december, or 6:8.">
          <input value={months} onChange={(e) => setMonths(e.target.value)} />
        </Field>
        <Field label="Years" hint="Such as 2027, or 2027:2028.">
          <input value={years} onChange={(e) => setYears(e.target.value)} />
        </Field>
        <Field label="Time Zone" hint="Such as Europe/Amsterdam. Empty is UTC.">
          <input
            value={location}
            onChange={(e) => setLocation(e.target.value)}
          />
        </Field>
        <div className="button-row">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button type="submit" className="primary" disabled={busy}>
            Save
          </button>
        </div>
      </form>
    </Modal>
  );
}
