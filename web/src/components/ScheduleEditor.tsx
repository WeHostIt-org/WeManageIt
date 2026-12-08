import { useMemo } from "react";
import { Field } from "./ui";
import { formatDateTime, inWeekOrder, shownZone } from "../lib/datetime";

// Schedule is when a window is on, as Core's maintenance.Schedule: planned
// maintenance in Uptime and change freeze windows share it.
export type Schedule = {
  strategy: string;
  active: boolean;
  timezone: string;
  starts: string | null;
  ends: string | null;
  startTime: string;
  endTime: string;
  weekdays: number[];
  daysOfMonth: number[];
  intervalDays: number;
  cron: string;
  durationMinutes: number;
};

export const strategies: [string, string][] = [
  ["manual", "On until turned off"],
  ["single", "Once, between two times"],
  ["recurring-weekday", "Every week, on chosen days"],
  ["recurring-day-of-month", "Every month, on chosen days"],
  ["recurring-interval", "Every few days"],
  ["cron", "On a cron schedule"],
];
const days = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"];

export const blankSchedule = (): Schedule => ({
  strategy: "single",
  active: true,
  timezone: shownZone() || "UTC",
  starts: null,
  ends: null,
  startTime: "02:00",
  endTime: "04:00",
  weekdays: [],
  daysOfMonth: [],
  intervalDays: 7,
  cron: "0 3 * * 0",
  durationMinutes: 60,
});

// describeSchedule says when a schedule is on, in words. Recurring
// schedules name the time zone they run in; single windows are shown in
// the person's own zone.
export function describeSchedule(w: Schedule) {
  const time = `${w.startTime}–${w.endTime}`;
  const zone = w.timezone ? ` (${w.timezone})` : "";
  switch (w.strategy) {
    case "manual":
      return w.active ? "On until turned off" : "Off";
    case "single":
      return w.starts && w.ends
        ? `${formatDateTime(w.starts)} to ${formatDateTime(w.ends)}`
        : "—";
    case "recurring-weekday":
      return `${w.weekdays.map((d) => days[d]).join(", ")}, ${time}${zone}`;
    case "recurring-day-of-month":
      return `Day ${w.daysOfMonth.map((d) => (d === -1 ? "last" : d)).join(", ")} of each month, ${time}${zone}`;
    case "recurring-interval":
      return `Every ${w.intervalDays} days, ${time}${zone}`;
    case "cron":
      return `${w.cron}${zone}, for ${w.durationMinutes} minutes`;
  }
  return w.strategy;
}

// local turns an ISO time into a datetime-local value.
export const local = (iso: string | null) => {
  if (!iso) return "";
  const d = new Date(iso);
  return new Date(d.getTime() - d.getTimezoneOffset() * 60000)
    .toISOString()
    .slice(0, 16);
};

const toggleIn = (list: number[], v: number) =>
  list.includes(v)
    ? list.filter((x) => x !== v)
    : [...list, v].sort((a, b) => a - b);

// ScheduleEditor edits when a window is on: once, every week or month,
// every few days, on a cron schedule, or until turned off.
export function ScheduleEditor<T extends Schedule>({
  value: w,
  onChange,
}: {
  value: T;
  onChange: (patch: Partial<Schedule>) => void;
}) {
  const set = onChange;
  const recurring = [
    "recurring-weekday",
    "recurring-day-of-month",
    "recurring-interval",
  ].includes(w.strategy);
  const zones = useMemo(() => {
    try {
      return (
        Intl as unknown as { supportedValuesOf(k: string): string[] }
      ).supportedValuesOf("timeZone");
    } catch {
      return [w.timezone];
    }
  }, [w.timezone]);
  return (
    <>
      <div className="form-grid">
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
            {(zones.includes(w.timezone) ? zones : [w.timezone, ...zones]).map(
              (z) => (
                <option key={z} value={z}>
                  {z}
                </option>
              ),
            )}
          </select>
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
                onChange={(e) => set({ intervalDays: Number(e.target.value) })}
              />
            </Field>
          )}
        </div>
      )}
      {w.strategy === "recurring-weekday" && (
        <fieldset className="st-days">
          <legend>Days</legend>
          {inWeekOrder(days).map(([d, i]) => (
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
              onChange={(e) => set({ durationMinutes: Number(e.target.value) })}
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
    </>
  );
}
