import { assert, test } from "../observe/lib/testing";
import { duration, parseDuration, setWorkday } from "./model";
import { mondayOf, timeColumns, timePeriod } from "./time";

test("a period's first and last day", () => {
  // 23 December 2026 is a Wednesday.
  const today = "2026-12-23";
  assert.equal(mondayOf(today), "2026-12-21");
  assert.equal(mondayOf("2026-12-27"), "2026-12-21");
  assert.deepEqual(timePeriod("week", today), {
    from: "2026-12-21",
    to: "2026-12-27",
  });
  assert.deepEqual(timePeriod("lastWeek", today), {
    from: "2026-12-14",
    to: "2026-12-20",
  });
  assert.deepEqual(timePeriod("month", today), {
    from: "2026-12-01",
    to: "2026-12-31",
  });
  assert.deepEqual(timePeriod("lastMonth", "2027-03-31"), {
    from: "2027-02-01",
    to: "2027-02-28",
  });
});

test("a timesheet has days, or weeks when it is long", () => {
  const days = timeColumns("2026-12-21", "2026-12-27");
  assert.equal(days.length, 7);
  assert.equal(days[0].label, "Mon 21");
  const weeks = timeColumns("2026-12-01", "2026-12-31");
  assert.deepEqual(
    weeks.map((w) => [w.from, w.to]),
    [
      ["2026-12-01", "2026-12-06"],
      ["2026-12-07", "2026-12-13"],
      ["2026-12-14", "2026-12-20"],
      ["2026-12-21", "2026-12-27"],
      ["2026-12-28", "2026-12-31"],
    ],
  );
});

test("durations follow the working day and week", () => {
  assert.equal(duration(480), "1d");
  assert.equal(parseDuration("1w"), 2400);
  setWorkday({ hours: 6, days: 4 });
  assert.equal(duration(480), "1d 2h");
  assert.equal(parseDuration("1d 30m"), 390);
  assert.equal(parseDuration("1w"), 1440);
  setWorkday({ hours: 8, days: 5 });
  assert.equal(parseDuration("soon"), NaN);
});
