import { dayKeyIn } from "../../lib/datetime";

// The calendar widget's month: which day each event falls on in the time
// zone the person reads WeManageIt in.
export type CalendarEvent = {
  label: string;
  from: string;
  to: string;
  freeze: boolean;
};
export type MonthDay = {
  key: string;
  day: number;
  inMonth: boolean;
  today: boolean;
  changes: number;
  freeze: boolean;
};

// Days are counted at noon UTC, where no clock change can move one.
const noon = (key: string) => Date.parse(key + "T12:00:00Z");
const day = 86_400_000;
const keyOf = (at: number) => new Date(at).toISOString().slice(0, 10);

/** monthOf is the current month in weeks, with the days that fill them up. */
export function monthOf(
  events: CalendarEvent[],
  now: number,
  zone: string,
  firstDay: number,
): { first: string; weeks: MonthDay[][] } {
  const key = dayKeyIn(zone);
  const today = key(now),
    month = today.slice(0, 7);
  const spans = events.map((e) => {
    const from = Date.parse(e.from),
      to = Date.parse(e.to);
    // What ends at midnight does not touch the next day.
    return {
      freeze: e.freeze,
      from: key(from),
      to: key(Math.max(from, to - 1)),
    };
  });
  const first = noon(month + "-01");
  let at = first - ((new Date(first).getUTCDay() - firstDay + 7) % 7) * day;
  const weeks: MonthDay[][] = [];
  do {
    const week: MonthDay[] = [];
    for (let i = 0; i < 7; i++, at += day) {
      const k = keyOf(at);
      const on = spans.filter((s) => s.from <= k && k <= s.to);
      week.push({
        key: k,
        day: Number(k.slice(8)),
        inMonth: k.startsWith(month),
        today: k === today,
        changes: on.filter((s) => !s.freeze).length,
        freeze: on.some((s) => s.freeze),
      });
    }
    weeks.push(week);
  } while (keyOf(at).startsWith(month));
  return { first: month + "-01", weeks };
}

/** comingUp are the next events that have not ended. */
export const comingUp = (events: CalendarEvent[], now: number, most: number) =>
  events.filter((e) => Date.parse(e.to) >= now).slice(0, most);
