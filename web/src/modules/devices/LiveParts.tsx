import { useState, type ReactNode } from "react";
import ActionGroup from "../../components/ActionGroup";
import { confirmAction } from "../../components/ConfirmDialog";
import { ListState } from "../../components/ListState";
import type { RowAction } from "../../components/RowMenu";
import { Badge, Empty, ErrorBox, Field, TableWrap } from "../../components/ui";
import { Ago, bytes } from "../../components/workspace";
import { api, message } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";
import { useRead, type Read } from "../../lib/liststate";
import type { Detail, Look } from "./model";

// What runs on a Windows device now (docs/WINDOWS.md). It is asked each time
// and never stored.

export type What =
  | "services"
  | "tasks"
  | "processes"
  | "events"
  | "users"
  | "roles"
  | "programs"
  | "iis"
  | "hyperv"
  | "ad"
  | "sql";
type Service = {
  name: string;
  title: string;
  description: string;
  state: "running" | "stopped" | "paused" | "starting" | "stopping";
  start: "automatic" | "delayed" | "manual" | "disabled";
  account: string;
  pid: number;
};
type Task = {
  path: string;
  description: string;
  state: "ready" | "running" | "queued" | "disabled";
  account: string;
  highest: boolean;
  does: string[] | null;
  when: string[] | null;
  lastRun: string;
  result: number;
  nextRun: string;
};
type Process = {
  pid: number;
  name: string;
  path: string;
  account: string;
  started: string;
  cpu: number;
  memoryBytes: number;
};
type Event = {
  record: number;
  at: string;
  level: "critical" | "error" | "warning" | "information" | "verbose";
  source: string;
  id: number;
  text: string;
  audit?: "success" | "failure";
};
type Live = {
  services?: Service[];
  tasks?: Task[];
  processes?: Process[];
  events?: Event[];
  logs?: string[];
  searched?: number;
  older?: number;
};

const starts: Record<Service["start"], string> = {
  automatic: "Automatic",
  delayed: "Automatic, delayed",
  manual: "Manual",
  disabled: "Disabled",
};
const serviceStates: Record<Service["state"], Look> = {
  running: { label: "Running", tone: "good" },
  stopped: { label: "Stopped", tone: "neutral" },
  paused: { label: "Paused", tone: "warn" },
  starting: { label: "Starting", tone: "neutral" },
  stopping: { label: "Stopping", tone: "neutral" },
};
const taskStates: Record<Task["state"], Look> = {
  ready: { label: "Ready", tone: "good" },
  running: { label: "Running", tone: "good" },
  queued: { label: "Queued", tone: "neutral" },
  disabled: { label: "Disabled", tone: "neutral" },
};
const levels: Record<Event["level"], Look> = {
  critical: { label: "Critical", tone: "bad" },
  error: { label: "Error", tone: "bad" },
  warning: { label: "Warning", tone: "warn" },
  information: { label: "Information", tone: "neutral" },
  verbose: { label: "Verbose", tone: "neutral" },
};

const shown = 300;
// slow is longer than Core waits for the device.
const slow = 130_000;

export function useLive<T = Live>(
  d: Detail,
  what: What,
  query = "",
  delay = 0,
) {
  const path = `/devices/windows/${d.id}/live/${what}${query}`;
  return useRead<T>(path, () => api<T>(path), {
    timeout: slow,
    delay,
    isEmpty: () => false,
  });
}

// useChange asks the device for one change and reads again after it.
export function useChange(d: Detail, what: What, done: () => void) {
  const [busy, setBusy] = useState(""),
    [error, setError] = useState(""),
    [notice, setNotice] = useState("");
  async function change(
    row: {
      name: string;
      title: string;
      started?: string;
      value?: string;
      secret?: string;
    },
    action: string,
    said: string,
    ask?: {
      title: string;
      body: string;
      confirmLabel: string;
      danger?: boolean;
    },
  ) {
    if (ask && !(await confirmAction({ danger: true, ...ask }))) return false;
    setBusy(row.name);
    setError("");
    setNotice("");
    try {
      await api(`/devices/windows/${d.id}/live/${what}`, "POST", {
        name: row.name,
        action,
        started: row.started ?? "",
        ...(row.value && { value: row.value }),
        ...(row.secret && { secret: row.secret }),
      });
      setNotice(`${row.title}: ${said}.`);
      return true;
    } catch (e) {
      setError(message(e));
      return false;
    } finally {
      setBusy("");
      done();
    }
  }
  return { busy, error, notice, change };
}

// LiveList is a list that the device answers with, its search and its state.
export function LiveList<T>({
  d,
  title,
  noun,
  read,
  rows,
  text,
  say,
  head,
  row,
  actions = d.canManage,
  tools,
  children,
  find,
}: {
  d: Detail;
  title: string;
  noun: string;
  read: Read<unknown>;
  rows: T[];
  text: (t: T) => string;
  say: { error: string; notice: string };
  head: string[];
  row: (t: T) => ReactNode;
  // actions is whether the rows end with what can be done to them, tools
  // stand beside the heading, and children above the list.
  actions?: boolean;
  tools?: ReactNode;
  children?: ReactNode;
  // find is a search that the device does, in place of one in the list.
  find?: { label: string; value: string; onChange: (v: string) => void };
}) {
  const [q, setQ] = useState("");
  const words = q.trim().toLowerCase();
  const list = rows.filter((t) => text(t).toLowerCase().includes(words));
  const bar = (
    <div className="toolbar" role="search">
      <input
        type="search"
        className="search"
        aria-label={find?.label ?? "Search " + noun}
        placeholder={find?.label ?? `Search ${rows.length} ${noun}`}
        value={find?.value ?? q}
        onChange={(e) => (find?.onChange ?? setQ)(e.target.value)}
      />
    </div>
  );
  return (
    <section className="panel" aria-label={title}>
      <div className="panel-heading">
        <h2>{title}</h2>
        <div className="button-row">
          <button
            type="button"
            disabled={read.refreshing}
            onClick={() => void read.retry()}
          >
            {read.refreshing ? "Reading…" : "Read Again"}
          </button>
          {tools}
        </div>
      </div>
      <ErrorBox error={say.error} />
      {say.notice && (
        <p className="notice" role="status">
          {say.notice}
        </p>
      )}
      {find && bar}
      <ListState read={read} loading={"Asking " + d.name} empty={null}>
        {children}
        {!find && bar}
        <TableWrap>
          <table aria-label={title}>
            <thead>
              <tr>
                {head.map((h) => (
                  <th key={h}>{h}</th>
                ))}
                {actions && <th aria-label="Actions" />}
              </tr>
            </thead>
            <tbody>{list.slice(0, shown).map(row)}</tbody>
          </table>
        </TableWrap>
        <p className="muted" role="status">
          {list.length > shown
            ? `The first ${shown} of ${list.length}. Search to narrow them.`
            : `${list.length} of ${rows.length} ${noun}.`}
        </p>
      </ListState>
    </section>
  );
}

// Away stands where a live part would be while the device cannot answer.
export function Away({ d }: { d: Detail }) {
  return (
    <Empty title="The Device Is Away">
      {d.name} answers this itself, so it shows when the device is connected.
    </Empty>
  );
}

export function ServicesLive({ d }: { d: Detail }) {
  const read = useLive(d, "services");
  const say = useChange(d, "services", () => void read.retry());
  return (
    <LiveList
      d={d}
      title="Services"
      noun="services"
      read={read}
      rows={read.data?.services ?? []}
      text={(s) => `${s.title} ${s.name} ${s.description}`}
      say={say}
      head={["Service", "Now", "At Start", "Runs As"]}
      row={(s) => {
        const title = s.title || s.name;
        const at = { name: s.name, title };
        const look = serviceStates[s.state];
        const stopped = s.state === "stopped";
        const start = (to: Service["start"]): RowAction => ({
          label: "Start: " + starts[to],
          disabled: s.start === to,
          onSelect: () =>
            say.change(
              at,
              to,
              `now starts as ${starts[to].toLowerCase()}`,
              to === "disabled"
                ? {
                    title: `Disable “${title}”?`,
                    body: "It no longer starts, not with the computer and not when something needs it. It keeps running until it stops.",
                    confirmLabel: "Disable Service",
                  }
                : undefined,
            ),
        });
        return (
          <tr key={s.name}>
            <td>
              {title}
              <small className="mono">{s.name}</small>
            </td>
            <td>
              <Badge tone={look.tone}>{look.label}</Badge>
            </td>
            <td>{starts[s.start]}</td>
            <td>{s.account}</td>
            {d.canManage && (
              <td>
                <ActionGroup
                  target={title}
                  main={[
                    stopped
                      ? {
                          label: "Start",
                          disabled: !!say.busy || s.start === "disabled",
                          reason:
                            s.start === "disabled"
                              ? "A disabled service cannot start"
                              : undefined,
                          onSelect: () => say.change(at, "start", "started"),
                        }
                      : {
                          label: "Restart",
                          disabled: !!say.busy,
                          onSelect: () =>
                            say.change(at, "restart", "restarted", {
                              title: `Restart “${title}”?`,
                              body: "What uses it is interrupted, and the services that depend on it restart with it.",
                              confirmLabel: "Restart Service",
                            }),
                        },
                  ]}
                  more={[
                    start("automatic"),
                    start("delayed"),
                    start("manual"),
                    { ...start("disabled"), danger: true },
                    {
                      label: "Stop",
                      danger: true,
                      disabled: stopped || !!say.busy,
                      onSelect: () =>
                        say.change(at, "stop", "stopped", {
                          title: `Stop “${title}”?`,
                          body: "What uses it stops working, and the services that depend on it stop too.",
                          confirmLabel: "Stop Service",
                        }),
                    },
                  ]}
                />
              </td>
            )}
          </tr>
        );
      }}
    />
  );
}

export function TasksLive({ d }: { d: Detail }) {
  const read = useLive(d, "tasks");
  const say = useChange(d, "tasks", () => void read.retry());
  return (
    <LiveList
      d={d}
      title="Scheduled Tasks"
      noun="tasks"
      read={read}
      rows={read.data?.tasks ?? []}
      text={(t) => `${t.path} ${t.description} ${(t.does ?? []).join(" ")}`}
      say={say}
      head={["Task", "State", "Last Run", "Next Run"]}
      row={(t) => {
        const name = t.path.split("\\").pop() || t.path;
        const at = { name: t.path, title: name };
        const look = taskStates[t.state];
        const off = t.state === "disabled";
        return (
          <tr key={t.path}>
            <td>
              {name}
              <small className="mono">{t.path}</small>
              <small>
                Runs as {t.account || "nobody"}
                {t.highest && ", with all its rights"}
              </small>
              {(t.does ?? []).map((x, i) => (
                <small key={i} className="mono">
                  {x}
                </small>
              ))}
            </td>
            <td>
              <Badge tone={look.tone}>{look.label}</Badge>
            </td>
            <td>
              {t.lastRun ? <Ago at={t.lastRun} /> : "Never"}
              {t.lastRun && t.result !== 0 && t.state !== "running" && (
                <small>
                  Result 0x{(t.result >>> 0).toString(16).toUpperCase()}
                </small>
              )}
            </td>
            <td>
              {t.nextRun && !off ? formatDateTime(t.nextRun) : "Not planned"}
              {!!t.when?.length && <small>{t.when.join(", ")}</small>}
            </td>
            {d.canManage && (
              <td>
                <ActionGroup
                  target={name}
                  main={[
                    t.state === "running"
                      ? {
                          label: "Stop",
                          disabled: !!say.busy,
                          onSelect: () =>
                            say.change(at, "stop", "stopped", {
                              title: `Stop “${name}”?`,
                              body: "What it is doing ends at once and may be left half done.",
                              confirmLabel: "Stop Task",
                            }),
                        }
                      : {
                          label: "Run Now",
                          disabled: !!say.busy || off,
                          reason: off
                            ? "A disabled task cannot run"
                            : undefined,
                          onSelect: () => say.change(at, "run", "started"),
                        },
                  ]}
                  more={[
                    off
                      ? {
                          label: "Enable",
                          onSelect: () => say.change(at, "enable", "enabled"),
                        }
                      : {
                          label: "Disable",
                          danger: true,
                          onSelect: () =>
                            say.change(at, "disable", "disabled", {
                              title: `Disable “${name}”?`,
                              body: "It no longer runs until somebody enables it.",
                              confirmLabel: "Disable Task",
                            }),
                        },
                  ]}
                />
              </td>
            )}
          </tr>
        );
      }}
    />
  );
}

export function ProcessesLive({ d }: { d: Detail }) {
  const read = useLive(d, "processes");
  const say = useChange(d, "processes", () => void read.retry());
  return (
    <LiveList
      d={d}
      title="Processes"
      noun="processes"
      read={read}
      rows={[...(read.data?.processes ?? [])].sort(
        (a, b) => b.cpu - a.cpu || b.memoryBytes - a.memoryBytes,
      )}
      text={(p) => `${p.name} ${p.path} ${p.account} ${p.pid}`}
      say={say}
      head={["Process", "Processor", "Memory", "Runs As", "Started"]}
      row={(p) => (
        <tr key={p.pid}>
          <td>
            {p.name}
            <small className="mono">
              {p.pid}
              {p.path && " " + p.path}
            </small>
          </td>
          <td>{p.cpu.toFixed(1)}%</td>
          <td>{bytes(p.memoryBytes)}</td>
          <td>{p.account}</td>
          <td>{p.started && <Ago at={p.started} />}</td>
          {d.canManage && (
            <td>
              <ActionGroup
                target={`${p.name} ${p.pid}`}
                main={[]}
                more={[
                  {
                    label: "End Process",
                    danger: true,
                    disabled: !!say.busy,
                    onSelect: () =>
                      say.change(
                        {
                          name: String(p.pid),
                          title: p.name,
                          started: p.started,
                        },
                        "end",
                        "ended",
                        {
                          title: `End “${p.name}” (${p.pid})?`,
                          body: "It ends at once, without saving what it was doing.",
                          confirmLabel: "End Process",
                        },
                      ),
                  },
                ]}
              />
            </td>
          )}
        </tr>
      )}
    />
  );
}

const common = ["System", "Application", "Security", "Setup"];

export function EventsLive({ d }: { d: Detail }) {
  const [log, setLog] = useState("System"),
    [level, setLevel] = useState("critical,error,warning"),
    [hours, setHours] = useState("24"),
    [id, setId] = useState(""),
    [source, setSource] = useState(""),
    [text, setText] = useState(""),
    // from are the records that the earlier pages ended at.
    [from, setFrom] = useState<number[]>([]);
  const number = /^\d{1,6}$/.test(id.trim()) ? id.trim() : "";
  const query = new URLSearchParams({ log, hours });
  // Audits have no levels, so the Security log is never cut down by one.
  if (level && log !== "Security") query.set("levels", level);
  if (number) query.set("id", number);
  if (source.trim()) query.set("source", source.trim());
  if (text.trim()) query.set("text", text.trim());
  const before = from[from.length - 1];
  if (before) query.set("before", String(before));
  const read = useLive(d, "events", "?" + query, 500);
  const list = read.data?.events ?? [];
  const logs = [...new Set([...common, log, ...(read.data?.logs ?? [])])];
  const pick = (set: (v: string) => void) => (v: string) => {
    set(v);
    setFrom([]);
  };
  return (
    <section className="panel" aria-label="Event Logs">
      <div className="panel-heading">
        <h2>Event Logs</h2>
        <button
          type="button"
          disabled={read.refreshing}
          onClick={() => void read.retry()}
        >
          {read.refreshing ? "Reading…" : "Read Again"}
        </button>
      </div>
      <div className="form-grid" role="search">
        <Field label="Log">
          <select value={log} onChange={(e) => pick(setLog)(e.target.value)}>
            {logs.map((l) => (
              <option key={l}>{l}</option>
            ))}
          </select>
        </Field>
        <Field label="Level">
          <select
            value={log === "Security" ? "" : level}
            disabled={log === "Security"}
            onChange={(e) => pick(setLevel)(e.target.value)}
          >
            <option value="critical,error">Errors</option>
            <option value="critical,error,warning">Errors and Warnings</option>
            <option value="">All</option>
          </select>
        </Field>
        <Field label="From">
          <select
            value={hours}
            onChange={(e) => pick(setHours)(e.target.value)}
          >
            <option value="1">The Last Hour</option>
            <option value="24">The Last Day</option>
            <option value="168">The Last 7 Days</option>
            <option value="720">The Last 30 Days</option>
            <option value="0">All It Has</option>
          </select>
        </Field>
        <Field label="Event ID">
          <input
            inputMode="numeric"
            maxLength={6}
            value={id}
            onChange={(e) => pick(setId)(e.target.value)}
          />
        </Field>
        <Field label="Source">
          <input
            maxLength={200}
            spellCheck={false}
            value={source}
            onChange={(e) => pick(setSource)(e.target.value)}
          />
        </Field>
        <Field label="Text">
          <input
            type="search"
            maxLength={200}
            value={text}
            onChange={(e) => pick(setText)(e.target.value)}
          />
        </Field>
      </div>
      <ListState read={read} loading={"Asking " + d.name} empty={null}>
        {list.length ? (
          <TableWrap>
            <table aria-label={log + " events"}>
              <thead>
                <tr>
                  <th>Event</th>
                  <th>Level</th>
                  <th>Time</th>
                </tr>
              </thead>
              <tbody>
                {list.map((e) => (
                  <EventRow key={e.record} e={e} />
                ))}
              </tbody>
            </table>
          </TableWrap>
        ) : (
          <Empty title="No Events">
            Nothing in this log matches the choices above.
          </Empty>
        )}
        {!!read.data?.searched && (
          <p className="muted" role="status">
            Looked for the text in {read.data.searched} events.
          </p>
        )}
        {(from.length > 0 || !!read.data?.older) && (
          <div className="button-row">
            <button
              type="button"
              disabled={!from.length || read.refreshing}
              onClick={() => setFrom(from.slice(0, -1))}
            >
              Newer Events
            </button>
            <button
              type="button"
              disabled={!read.data?.older || read.refreshing}
              onClick={() => setFrom([...from, read.data!.older!])}
            >
              Older Events
            </button>
          </div>
        )}
      </ListState>
    </section>
  );
}

function EventRow({ e }: { e: Event }) {
  const look: Look = e.audit
    ? e.audit === "failure"
      ? { label: "Audit Failure", tone: "warn" }
      : { label: "Audit Success", tone: "neutral" }
    : levels[e.level];
  const [first, ...rest] = e.text.trim().split(/\r?\n/);
  return (
    <tr>
      <td>
        {rest.length ? (
          <details>
            <summary>{first || "Without a description"}</summary>
            <pre className="device-event">{rest.join("\n").trim()}</pre>
          </details>
        ) : (
          first || "Without a description"
        )}
        <small>
          {e.source}, {e.id}
        </small>
      </td>
      <td>
        <Badge tone={look.tone}>{look.label}</Badge>
      </td>
      <td>{formatDateTime(e.at)}</td>
    </tr>
  );
}
