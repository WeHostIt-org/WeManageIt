import { assert, test } from "../observe/lib/testing";
import { comingUp, monthOf } from "./month";

const event = (from: string, to: string, freeze = false) => ({
  label: "x",
  from,
  to,
  freeze,
});
const now = Date.parse("2026-12-28T12:00:00Z");
const find = (m: ReturnType<typeof monthOf>, key: string) =>
  m.weeks.flat().find((d) => d.key === key)!;

test("a month starts on the week's first day and fills its weeks", () => {
  const monday = monthOf([], now, "UTC", 1),
    sunday = monthOf([], now, "UTC", 0);
  assert.equal(monday.weeks[0][0].key, "2026-11-30");
  assert.equal(sunday.weeks[0][0].key, "2026-11-29");
  assert.equal(monday.weeks.at(-1)!.at(-1)!.key, "2027-01-03");
  assert.equal(find(monday, "2026-12-28").today, true);
  assert.equal(find(monday, "2026-11-30").inMonth, false);
});

test("an event is on its day in the reader's time zone", () => {
  const events = [
    event("2026-12-10T02:00:00Z", "2026-12-10T02:00:00Z"),
    event("2026-12-20T05:00:00Z", "2026-12-22T05:00:00Z", true),
  ];
  const m = monthOf(events, now, "America/Toronto", 1);
  assert.equal(find(m, "2026-12-09").changes, 1);
  assert.equal(find(m, "2026-12-10").changes, 0);
  // From midnight to midnight is two days, not three.
  assert.deepEqual(
    m.weeks
      .flat()
      .filter((d) => d.freeze)
      .map((d) => d.key),
    ["2026-12-20", "2026-12-21"],
  );
  assert.equal(find(monthOf(events, now, "UTC", 1), "2026-12-10").changes, 1);
});

test("what is over is not coming up", () => {
  const events = [
    event("2026-12-10T02:00:00Z", "2026-12-10T02:00:00Z"),
    event("2026-12-20T00:00:00Z", "2026-12-30T00:00:00Z", true),
    event("2026-12-29T00:00:00Z", "2026-12-29T00:00:00Z"),
  ];
  assert.deepEqual(comingUp(events, now, 5), events.slice(1));
  assert.equal(comingUp(events, now, 1).length, 1);
});
