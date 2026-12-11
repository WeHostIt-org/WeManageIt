import { assert, test } from "../observe/lib/testing";
import {
  burnSummary,
  change,
  delta,
  duration,
  scheduleText,
  settingsProblems,
  type ReportSettings,
} from "./model";

test("change says how a count moved", () => {
  assert.equal(change(5, 5), "the same as the period before");
  assert.equal(change(5, 0), "up from none the period before");
  assert.equal(change(15, 10), "up 50% on the period before");
  assert.equal(change(5, 10), "down 50% on the period before");
});

test("delta and duration read plainly", () => {
  assert.equal(delta(3), "+3");
  assert.equal(delta(-2), "-2");
  assert.equal(delta(0), "0");
  assert.equal(duration(null), "No data");
  assert.equal(duration(42.4), "42 min");
  assert.equal(duration(150), "2.5 h");
  assert.equal(duration(60 * 24 * 3), "3 days");
});

test("burnSummary is the chart in words", () => {
  assert.equal(
    burnSummary({ days: [], opened: 2, fixed: 5, openAtStart: 10, openNow: 7 }),
    "Open findings went from 10 to 7 (down): 2 new, 5 fixed.",
  );
});

test("the schedule is said and checked", () => {
  const s: ReportSettings = {
    weekly: true,
    day: 1,
    hour: 8,
    timezone: "UTC",
    version: 1,
  };
  assert.equal(scheduleText(s), "Every Monday at 08:00 UTC");
  assert.equal(scheduleText({ ...s, weekly: false }), "Not sent on a schedule");
  assert.deepEqual(settingsProblems(s), []);
  assert.equal(
    settingsProblems({ ...s, hour: 24, day: 7, timezone: " " }).length,
    3,
  );
});
