// asOf formats the time a page's data was read, for "As Of <time>",
// through the shared date and time formatter so it follows the person's
// Date And Time preferences.
import { formatDate, formatDateTime, formatTime } from "./datetime";

/** asOf is the time of at (ms) as the person reads times: the time alone
 * today (in the preferred time zone), else the date and time. */
export function asOf(at: number, now = Date.now()) {
  const time = { hour: "2-digit", minute: "2-digit" } as const;
  return formatDate(at) === formatDate(now)
    ? formatTime(at, time)
    : formatDateTime(at, {
        year: "numeric",
        month: "numeric",
        day: "numeric",
        ...time,
      });
}

/** STALE_AFTER is the age from which a page says how old its data is. */
export const STALE_AFTER = 60_000;

/** ageNote says what to show about data read at (ms) now: nothing while
 * it is recent and the Server answered, else "As Of <time>" with the
 * Server's problem. */
export function ageNote(
  at: number | null | undefined,
  problem: string,
  now = Date.now(),
): { text: string; problem: string } | null {
  if (!at) return null;
  if (!problem && now - at < STALE_AFTER) return null;
  return { text: "As Of " + asOf(at, now), problem };
}
