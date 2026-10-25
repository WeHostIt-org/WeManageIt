import { useEffect, useMemo, useState, type FormEvent } from "react";
import RowMenu from "../../components/RowMenu";
import { Empty, ErrorBox, Field, Modal } from "../../components/ui";
import { Ago, Panel, ResourceHeader, Status } from "../../components/workspace";
import { allows, api, message, type Role } from "../../lib/api";
import type { Monitor, Window } from "./model";

const strategies: [string, string][] = [
  ["manual", "On until turned off"],
  ["single", "Once, between two times"],
  ["recurring-weekday", "Every week, on chosen days"],
  ["recurring-day-of-month", "Every month, on chosen days"],
  ["recurring-interval", "Every few days"],
  ["cron", "On a cron schedule"],
];
const days = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"];

// schedule describes a window's timing in words.
function schedule(w: Window) {
  const time = `${w.startTime}–${w.endTime}`;
  switch (w.strategy) {
    case "manual":
      return w.active ? "On until turned off" : "Off";
    case "single":
      return w.starts && w.ends
        ? `${new Date(w.starts).toLocaleString()} to ${new Date(w.ends).toLocaleString()}`
        : "—";
    case "recurring-weekday":
      return `${w.weekdays.map((d) => days[d]).join(", ")}, ${time}`;
    case "recurring-day-of-month":
      return `Day ${w.daysOfMonth.map((d) => (d === -1 ? "last" : d)).join(", ")} of each month, ${time}`;
    case "recurring-interval":
      return `Every ${w.intervalDays} days, ${time}`;
    case "cron":
      return `${w.cron}, for ${w.durationMinutes} minutes`;
  }
  return w.strategy;
}

const blank = (): Window => ({
  id: "",
  title: "",
  description: "",
  strategy: "single",
  active: true,
  timezone: Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC",
  starts: null,
  ends: null,
  startTime: "02:00",
  endTime: "04:00",
  weekdays: [],
  daysOfMonth: [],
  intervalDays: 7,
  cron: "0 3 * * 0",
  durationMinutes: 60,
  monitorIds: [],
  version: 0,
  updatedAt: "",
});

// local turns an ISO time into a datetime-local value.
const local = (iso: string | null) => {
  if (!iso) return "";
  const d = new Date(iso);
  return new Date(d.getTime() - d.getTimezoneOffset() * 60000)
    .toISOString()
    .slice(0, 16);
};

export default function Maintenance({ role }: { role: Role }) {
  const [windows, setWindows] = useState<Window[] | null>(null);
  const [monitors, setMonitors] = useState<Monitor[]>([]);
  const [editing, setEditing] = useState<Window | null>(null);
  const [error, setError] = useState("");
  const operator = allows(role, "operator");
  const load = () => {
    api<Window[]>("/uptime/maintenance")
      .then(setWindows)
      .catch((e) => setError(message(e)));
  };
  useEffect(() => {
    load();
    api<Monitor[]>("/uptime/monitors")
      .then(setMonitors)
      .catch(() => {});
  }, []);
  async function remove(w: Window) {
    if (!confirm(`Delete the window ${w.title}?`)) return;
    try {
      await api("/uptime/maintenance/" + w.id, "DELETE");
      load();
    } catch (e) {
      setError(message(e));
    }
  }
  async function toggle(w: Window) {
    try {
      await api("/uptime/maintenance/" + w.id, "PUT", {
        ...w,
        active: !w.active,
        on: undefined,
        from: undefined,
        to: undefined,
      });
      load();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <div className="workspace-page st-page">
      <ResourceHeader
        title="Maintenance"
        meta="Monitors in a window record maintenance instead of checking, and notify nobody"
        actions={
          operator && (
            <button
              type="button"
              className="primary"
              onClick={() => setEditing(blank())}
            >
              New Window
            </button>
          )
        }
      />
      <ErrorBox error={error} />
      {windows && windows.length === 0 ? (
        <Empty
          title="No Maintenance Windows"
          action={
            operator && (
              <button
                type="button"
                className="primary"
                onClick={() => setEditing(blank())}
              >
                New Window
              </button>
            )
          }
        >
          Plan upgrades so they do not count as outages: once, every week, every
          month, every few days, on a cron schedule, or until you turn it off.
        </Empty>
      ) : (
        <Panel title="Windows" flush>
          <div className="table-scroll">
            <table className="st-table">
              <thead>
                <tr>
                  <th scope="col">Window</th>
                  <th scope="col">When</th>
                  <th scope="col">State</th>
                  <th scope="col" className="num">
                    Monitors
                  </th>
                  {operator && (
                    <th scope="col">
                      <span className="sr-only">Actions</span>
                    </th>
                  )}
                </tr>
              </thead>
              <tbody>
                {!windows && (
                  <tr>
                    <td colSpan={5} className="st-quiet">
                      Loading…
                    </td>
                  </tr>
                )}
                {windows?.map((w) => (
                  <tr key={w.id}>
                    <th scope="row">
                      {operator ? (
                        <button
                          type="button"
                          className="row-link"
                          onClick={() => setEditing(w)}
                        >
                          {w.title}
                        </button>
                      ) : (
                        w.title
                      )}
                      {w.description && (
                        <small className="st-target">{w.description}</small>
                      )}
                    </th>
                    <td>
                      {schedule(w)}
                      <small className="st-target">{w.timezone}</small>
                    </td>
                    <td>
                      {w.on ? (
                        <Status tone="neutral">On now</Status>
                      ) : w.strategy !== "manual" && !w.active ? (
                        <Status tone="neutral">Turned off</Status>
                      ) : w.from ? (
                        <Ago at={w.from} prefix="next " />
                      ) : (
                        <span className="st-quiet">No upcoming time</span>
                      )}
                    </td>
                    <td className="num">{w.monitorIds.length}</td>
                    {operator && (
                      <td className="st-actions">
                        <RowMenu
                          label={"Actions for " + w.title}
                          actions={[
                            { label: "Edit", onSelect: () => setEditing(w) },
                            {
                              label: w.active ? "Turn Off" : "Turn On",
                              onSelect: () => toggle(w),
                            },
                            {
                              label: "Delete",
                              danger: true,
                              onSelect: () => remove(w),
                            },
                          ]}
                        />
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
        <WindowEditor
          window={editing}
          monitors={monitors}
          onClose={() => setEditing(null)}
          onSaved={() => {
            setEditing(null);
            load();
          }}
        />
      )}
    </div>
  );
}

function WindowEditor({
  window: initial,
  monitors,
  onClose,
  onSaved,
}: {
  window: Window;
  monitors: Monitor[];
  onClose: () => void;
  onSaved: () => void;
}) {
  const [w, setW] = useState(initial);
  const [filter, setFilter] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const set = (patch: Partial<Window>) => setW((x) => ({ ...x, ...patch }));
  const recurring = [
    "recurring-weekday",
    "recurring-day-of-month",
    "recurring-interval",
  ].includes(w.strategy);
  const shown = useMemo(
    () =>
      monitors.filter((m) =>
        m.name.toLowerCase().includes(filter.trim().toLowerCase()),
      ),
    [monitors, filter],
  );
  const zones = useMemo(() => {
    try {
      return (
        Intl as unknown as { supportedValuesOf(k: string): string[] }
      ).supportedValuesOf("timeZone");
    } catch {
      return [w.timezone];
    }
  }, [w.timezone]);
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      const { on: _on, from: _from, to: _to, ...body } = w;
      void _on;
      void _from;
      void _to;
      await api(
        w.id ? "/uptime/maintenance/" + w.id : "/uptime/maintenance",
        w.id ? "PUT" : "POST",
        body,
      );
      onSaved();
    } catch (err) {
      setError(message(err));
      setBusy(false);
    }
  }
  const toggleIn = (list: number[], v: number) =>
    list.includes(v)
      ? list.filter((x) => x !== v)
      : [...list, v].sort((a, b) => a - b);
  return (
    <Modal
      title={w.id ? "Edit Maintenance Window" : "New Maintenance Window"}
      onClose={onClose}
      wide
    >
      <form className="st-window-form" onSubmit={save}>
        <ErrorBox error={error} />
        <div className="form-grid">
          <Field label="Title">
            <input
              value={w.title}
              maxLength={150}
              required
              onChange={(e) => set({ title: e.target.value })}
              placeholder="Database upgrade"
            />
          </Field>
          <Field label="When">
            <select
              value={w.strategy}
              onChange={(e) => set({ strategy: e.target.value })}
            >
              {strategies.map(([v, l]) => (
                <option key={v} value={v}>
                  {l}
                </option>
              ))}
            </select>
          </Field>
          <Field label="Time zone">
            <select
              value={w.timezone}
              onChange={(e) => set({ timezone: e.target.value })}
            >
              {(zones.includes(w.timezone)
                ? zones
                : [w.timezone, ...zones]
              ).map((z) => (
                <option key={z} value={z}>
                  {z}
                </option>
              ))}
            </select>
          </Field>
          <Field label="Description">
            <input
              value={w.description}
              maxLength={2000}
              onChange={(e) => set({ description: e.target.value })}
            />
          </Field>
        </div>
        {(w.strategy === "single" || recurring) && (
          <div className="form-grid">
            <Field
              label={w.strategy === "single" ? "Starts" : "First date"}
              hint={
                w.strategy === "recurring-interval"
                  ? "Counting starts on this day."
                  : w.strategy === "single"
                    ? undefined
                    : "Optional."
              }
            >
              <input
                type="datetime-local"
                value={local(w.starts)}
                onChange={(e) =>
                  set({
                    starts: e.target.value
                      ? new Date(e.target.value).toISOString()
                      : null,
                  })
                }
                required={
                  w.strategy === "single" || w.strategy === "recurring-interval"
                }
              />
            </Field>
            <Field
              label={w.strategy === "single" ? "Ends" : "Last date"}
              hint={w.strategy === "single" ? undefined : "Optional."}
            >
              <input
                type="datetime-local"
                value={local(w.ends)}
                onChange={(e) =>
                  set({
                    ends: e.target.value
                      ? new Date(e.target.value).toISOString()
                      : null,
                  })
                }
                required={w.strategy === "single"}
              />
            </Field>
          </div>
        )}
        {recurring && (
          <div className="form-grid">
            <Field label="From" hint="In the window's time zone.">
              <input
                type="time"
                value={w.startTime}
                required
                onChange={(e) => set({ startTime: e.target.value })}
              />
            </Field>
            <Field label="Until" hint="An earlier time ends the next day.">
              <input
                type="time"
                value={w.endTime}
                required
                onChange={(e) => set({ endTime: e.target.value })}
              />
            </Field>
            {w.strategy === "recurring-interval" && (
              <Field label="Every (days)">
                <input
                  type="number"
                  min={1}
                  max={3650}
                  value={w.intervalDays}
                  onChange={(e) =>
                    set({ intervalDays: Number(e.target.value) })
                  }
                />
              </Field>
            )}
          </div>
        )}
        {w.strategy === "recurring-weekday" && (
          <fieldset className="st-days">
            <legend>Days</legend>
            {days.map((d, i) => (
              <label key={d} className="check">
                <input
                  type="checkbox"
                  checked={w.weekdays.includes(i)}
                  onChange={() => set({ weekdays: toggleIn(w.weekdays, i) })}
                />
                {d}
              </label>
            ))}
          </fieldset>
        )}
        {w.strategy === "recurring-day-of-month" && (
          <fieldset className="st-days st-month">
            <legend>Days of the month</legend>
            {[...Array.from({ length: 31 }, (_, i) => i + 1), -1].map((d) => (
              <label key={d} className="check">
                <input
                  type="checkbox"
                  checked={w.daysOfMonth.includes(d)}
                  onChange={() =>
                    set({ daysOfMonth: toggleIn(w.daysOfMonth, d) })
                  }
                />
                {d === -1 ? "Last day" : d}
              </label>
            ))}
          </fieldset>
        )}
        {w.strategy === "cron" && (
          <div className="form-grid">
            <Field
              label="Cron expression"
              hint="Minute, hour, day of month, month, weekday."
            >
              <input
                className="mono"
                value={w.cron}
                required
                onChange={(e) => set({ cron: e.target.value })}
              />
            </Field>
            <Field label="Lasting (minutes)">
              <input
                type="number"
                min={1}
                max={43200}
                value={w.durationMinutes}
                onChange={(e) =>
                  set({ durationMinutes: Number(e.target.value) })
                }
              />
            </Field>
          </div>
        )}
        <label className="check">
          <input
            type="checkbox"
            checked={w.active}
            onChange={(e) => set({ active: e.target.checked })}
          />
          {w.strategy === "manual" ? "On now" : "Turned on"}
        </label>
        <fieldset className="st-monitor-pick">
          <legend>
            Monitors{" "}
            <span className="st-quiet">
              ({w.monitorIds.length} chosen; a group includes its members)
            </span>
          </legend>
          <input
            type="search"
            placeholder="Filter monitors"
            aria-label="Filter monitors"
            value={filter}
            onChange={(e) => setFilter(e.target.value)}
          />
          <div className="st-monitor-list">
            {shown.map((m) => (
              <label key={m.id} className="check">
                <input
                  type="checkbox"
                  checked={w.monitorIds.includes(m.id)}
                  onChange={(e) =>
                    set({
                      monitorIds: e.target.checked
                        ? [...w.monitorIds, m.id]
                        : w.monitorIds.filter((x) => x !== m.id),
                    })
                  }
                />
                {m.name}
              </label>
            ))}
            {shown.length === 0 && (
              <p className="st-quiet">No monitor matches.</p>
            )}
          </div>
        </fieldset>
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button type="submit" className="primary" disabled={busy}>
            {busy ? "Saving…" : "Save Window"}
          </button>
        </div>
      </form>
    </Modal>
  );
}
