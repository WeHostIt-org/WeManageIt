// The Schedule node's rule (docs/flow-nodes/schedule.md), written as cron
// the way Core writes it (flows/schedulenode.go), for its preview and the
// node's subtitle on the canvas.

export const SCHEDULE = "trigger.schedule";

export const WEEKDAYS = ["sun", "mon", "tue", "wed", "thu", "fri", "sat"];
export const WEEKDAY_LABELS = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"];
export const INTERVALS = ["minutes", "hours", "days", "weeks", "months"];

type Params = Record<string, unknown>;

const int = (v: unknown, def: number) => {
  const n = typeof v === "number" ? v : Number(v);
  return Number.isFinite(n) && v !== "" && v !== undefined && v !== null
    ? Math.trunc(n)
    : def;
};

function time(p: Params): [number, number] | null {
  const t = String(p.time ?? "02:00").trim() || "02:00";
  const m = /^(\d{1,2}):(\d{2})$/.exec(t);
  if (!m) return null;
  const h = Number(m[1]),
    mi = Number(m[2]);
  return h < 24 && mi < 60 ? [h, mi] : null;
}

/** scheduleCron is a Schedule node's rule as five-field cron, or an error. */
export function scheduleCron(p: Params): { cron?: string; error?: string } {
  if ((p.repeat ?? "interval") === "cron") {
    const cron = String(p.expression ?? "")
      .trim()
      .split(/\s+/)
      .filter(Boolean)
      .join(" ");
    return cron
      ? { cron }
      : { error: "Give a cron expression, such as 0 2 * * *" };
  }
  const every = int(p.every, 1);
  const step = (f: string) => (every === 1 ? f : `${f}/${every}`);
  const within = (lo: number, hi: number, what: string) =>
    every < lo || every > hi ? `Every ${lo} to ${hi} ${what}` : "";
  const at = time(p);
  const interval = String(p.interval ?? "days");
  let error = "";
  switch (interval) {
    case "minutes":
      error = within(1, 59, "minutes");
      return error ? { error } : { cron: `${step("*")} * * * *` };
    case "hours": {
      error = within(1, 23, "hours");
      const m = int(p.minute, 0);
      if (!error && (m < 0 || m > 59)) error = "At minute 0 to 59";
      return error ? { error } : { cron: `${m} ${step("*")} * * *` };
    }
  }
  if (!at) return { error: "Give the time as HH:MM, such as 02:00" };
  const [h, m] = at;
  switch (interval) {
    case "days":
      error = within(1, 31, "days");
      return error ? { error } : { cron: `${m} ${h} ${step("*")} * *` };
    case "weeks": {
      if (every !== 1)
        return {
          error: "Weeks repeat every week; choose the days, or use cron",
        };
      const chosen = Array.isArray(p.weekdays) ? p.weekdays : ["mon"];
      const days = WEEKDAYS.flatMap((d, i) =>
        chosen.includes(d) ? [String(i)] : [],
      );
      return days.length
        ? { cron: `${m} ${h} * * ${days.join(",")}` }
        : { error: "Choose at least one day of the week" };
    }
    case "months": {
      error = within(1, 12, "months");
      const d = int(p.dayOfMonth, 1);
      if (!error && (d < 1 || d > 31)) error = "On day 1 to 31";
      return error ? { error } : { cron: `${m} ${h} ${d} ${step("*")} *` };
    }
  }
  return { error: "Every is minutes, hours, days, weeks or months" };
}

const plural = (n: number, one: string) => (n === 1 ? one : `${n} ${one}s`);

/** scheduleSummary is a short description of a Schedule node's rule, such
 * as "Every day at 02:00 · Europe/London". */
export function scheduleSummary(p: Params): string {
  const tz = String(p.timezone || "UTC");
  if ((p.repeat ?? "interval") === "cron") {
    const { cron } = scheduleCron(p);
    return cron ? `Cron ${cron} · ${tz}` : "No timetable yet";
  }
  const every = int(p.every, 1);
  const at = String(p.time || "02:00");
  let text = "";
  switch (String(p.interval ?? "days")) {
    case "minutes":
      text = `Every ${plural(every, "minute")}`;
      break;
    case "hours":
      text = `Every ${plural(every, "hour")} at :${String(int(p.minute, 0)).padStart(2, "0")}`;
      break;
    case "days":
      text = `Every ${plural(every, "day")} at ${at}`;
      break;
    case "weeks": {
      const chosen = Array.isArray(p.weekdays) ? p.weekdays : ["mon"];
      const days = WEEKDAYS.flatMap((d, i) =>
        chosen.includes(d) ? [WEEKDAY_LABELS[i]] : [],
      );
      text = `${days.join(", ") || "No days"} at ${at}`;
      break;
    }
    case "months":
      text = `Every ${plural(every, "month")} on day ${int(p.dayOfMonth, 1)} at ${at}`;
      break;
  }
  return `${text} · ${tz}`;
}
