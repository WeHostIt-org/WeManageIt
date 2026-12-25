// Dates of the time report, as YYYY-MM-DD in UTC, as Core counts days.

export const dayOf = (at = new Date()) => at.toISOString().slice(0, 10);

export function addDays(day: string, n: number) {
  const d = new Date(day + "T00:00:00Z");
  d.setUTCDate(d.getUTCDate() + n);
  return dayOf(d);
}

export const mondayOf = (day: string) =>
  addDays(day, -((new Date(day + "T00:00:00Z").getUTCDay() + 6) % 7));

/** timePeriod is the first and last day of a named period around today. */
export function timePeriod(name: string, today: string) {
  const monday = mondayOf(today),
    month = today.slice(0, 7) + "-01";
  switch (name) {
    case "lastWeek":
      return { from: addDays(monday, -7), to: addDays(monday, -1) };
    case "month":
      return {
        from: month,
        to: addDays(addDays(month, 31).slice(0, 7) + "-01", -1),
      };
    case "lastMonth":
      return {
        from: addDays(month, -1).slice(0, 7) + "-01",
        to: addDays(month, -1),
      };
  }
  return { from: monday, to: addDays(monday, 6) };
}

const names = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"];

/** timeColumns are a timesheet's columns: days up to two weeks, else weeks. */
export function timeColumns(from: string, to: string) {
  const out: { from: string; to: string; label: string }[] = [];
  if (addDays(from, 14) > to) {
    for (let d = from; d <= to; d = addDays(d, 1))
      out.push({
        from: d,
        to: d,
        label: `${names[new Date(d + "T00:00:00Z").getUTCDay()]} ${Number(d.slice(8))}`,
      });
    return out;
  }
  for (let d = from; d <= to;) {
    const end = addDays(mondayOf(d), 6);
    out.push({ from: d, to: end < to ? end : to, label: `From ${d.slice(5)}` });
    d = addDays(end, 1);
  }
  return out;
}
