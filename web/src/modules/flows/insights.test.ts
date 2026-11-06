import { assert, test } from "../observe/lib/testing";
import {
  cardLine,
  changeOf,
  minutesInput,
  percent,
  runTime,
  saved,
  type InsightTotals,
} from "./insights";

const totals = (t: Partial<InsightTotals>): InsightTotals => ({
  runs: 0,
  succeeded: 0,
  failed: 0,
  cancelled: 0,
  averageSeconds: 0,
  savedSeconds: 0,
  ...t,
});

test("run times and time saved read naturally", () => {
  assert.equal(runTime(0.42), "0.4 s");
  assert.equal(runTime(4.2), "4.2 s");
  assert.equal(runTime(2), "2 s");
  assert.equal(runTime(42.4), "42 s");
  assert.equal(runTime(130), "2 min 10 s");
  assert.equal(runTime(120), "2 min");
  assert.equal(runTime(3900), "1 h 5 min");
  assert.equal(saved(2700), "45 min");
  assert.equal(saved(12600), "3.5 h");
  assert.equal(saved(61 * 3600), "61 h");
  assert.equal(saved(1234 * 3600), "1,234 h");
  assert.equal(percent(0.029), "2.9%");
  assert.equal(percent(0.25), "25%");
  assert.equal(percent(0), "0%");
});

test("changes compare with the period before, green when better", () => {
  const prev = totals({
    runs: 100,
    failed: 2,
    averageSeconds: 4.5,
    savedSeconds: 3600,
  });
  const cur = totals({
    runs: 112,
    failed: 4,
    averageSeconds: 4.2,
    savedSeconds: 3600,
  });
  assert.deepEqual(changeOf("runs", cur, prev, "7 days"), {
    text: "▲ 12% vs previous 7 days",
    tone: "good",
  });
  assert.deepEqual(changeOf("failed", cur, prev, "7 days"), {
    text: "▲ 1.6 points",
    tone: "bad",
  });
  assert.deepEqual(changeOf("time", cur, prev, "7 days"), {
    text: "▼ 0.3 s",
    tone: "good",
  });
  assert.deepEqual(changeOf("saved", cur, prev, "7 days"), {
    text: "No change vs previous 7 days",
    tone: "flat",
  });
  assert.equal(changeOf("runs", cur, totals({}), "7 days"), null);
});

test("a card's line says what its Flow did", () => {
  assert.equal(cardLine(undefined, 5, "7 days"), "No runs in the last 7 days");
  assert.deepEqual(
    cardLine(
      {
        flowId: "f",
        ...totals({
          runs: 2016,
          failed: 14,
          averageSeconds: 1.8,
          savedSeconds: 34 * 3600,
        }),
      },
      1,
      "7 days",
    ),
    { runs: "2,016 runs", failed: "14 failed", rest: "1.8 s · 34 h saved" },
  );
  assert.deepEqual(
    cardLine(
      { flowId: "f", ...totals({ runs: 1, averageSeconds: 130 }) },
      null,
      "7 days",
    ),
    {
      runs: "1 run",
      failed: "0 failed",
      rest: "2 min 10 s · no time saved set",
    },
  );
});

test("time saved accepts tenths of a minute up to a week", () => {
  assert.equal(minutesInput(""), null);
  assert.equal(minutesInput(" 5 "), 5);
  assert.equal(minutesInput("1.5"), 1.5);
  assert.equal(minutesInput("1.55"), "invalid");
  assert.equal(minutesInput("-1"), "invalid");
  assert.equal(minutesInput("10081"), "invalid");
  assert.equal(minutesInput("abc"), "invalid");
});
