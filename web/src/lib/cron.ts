// Frequencies the builder writes as cron.
export type Frequency =
  "minutes" | "hourly" | "daily" | "weekly" | "monthly" | "custom";
export type Builder = {
  frequency: Frequency;
  every: number;
  minute: number;
  time: string;
  days: number[];
  day: number;
};
export const weekdays = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"];
export function toCron(b: Builder): string {
  const [h, m] = b.time.split(":").map((x) => Number(x) || 0);
  switch (b.frequency) {
    case "minutes":
      return `*/${Math.min(59, Math.max(1, b.every))} * * * *`;
    case "hourly":
      return `${b.minute} * * * *`;
    case "daily":
      return `${m} ${h} * * *`;
    case "weekly":
      return `${m} ${h} * * ${(b.days.length ? b.days : [1]).sort().join(",")}`;
    case "monthly":
      return `${m} ${h} ${b.day} * *`;
  }
  return "";
}
// fromCron reads an expression back into the builder, or custom.
export function fromCron(expr: string): Builder {
  const base: Builder = {
    frequency: "custom",
    every: 15,
    minute: 0,
    time: "02:00",
    days: [1],
    day: 1,
  };
  const f = expr.trim().split(/\s+/);
  if (f.length !== 5) return base;
  const [mi, ho, dom, mon, dow] = f;
  const num = (s: string) => /^\d+$/.test(s);
  const time = (h: string, m: string) =>
    `${h.padStart(2, "0")}:${m.padStart(2, "0")}`;
  if (
    /^\*\/\d+$/.test(mi) &&
    ho === "*" &&
    dom === "*" &&
    mon === "*" &&
    dow === "*"
  )
    return { ...base, frequency: "minutes", every: Number(mi.slice(2)) };
  if (num(mi) && ho === "*" && dom === "*" && mon === "*" && dow === "*")
    return { ...base, frequency: "hourly", minute: Number(mi) };
  if (num(mi) && num(ho) && mon === "*") {
    if (dom === "*" && dow === "*")
      return { ...base, frequency: "daily", time: time(ho, mi) };
    if (dom === "*" && /^\d(,\d)*$/.test(dow))
      return {
        ...base,
        frequency: "weekly",
        time: time(ho, mi),
        days: dow.split(",").map(Number),
      };
    if (num(dom) && dow === "*")
      return {
        ...base,
        frequency: "monthly",
        time: time(ho, mi),
        day: Number(dom),
      };
  }
  return base;
}
