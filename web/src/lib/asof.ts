// asOf formats the time a page's data was read, for "As Of <time>". It is
// the one place that formats it, so it can move to the shared date and
// time formatter (lib/datetime.ts) when that lands.

/** asOf is the time of at (ms) as the person reads times: the time alone
 * today, else the date and time. */
export function asOf(at: number, now = Date.now()) {
  const d = new Date(at);
  const time = d.toLocaleTimeString(undefined, {
    hour: "2-digit",
    minute: "2-digit",
  });
  return d.toDateString() === new Date(now).toDateString()
    ? time
    : d.toLocaleDateString() + " " + time;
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
