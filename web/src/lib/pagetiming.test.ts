import { assert, test } from "../modules/observe/lib/testing";
import {
  addTime,
  formatMs,
  KEEP,
  MAX_PAGES,
  pageRows,
  parseTimes,
  percentile,
  QUIET,
  settling,
  visitStart,
  type PageTimes,
} from "./pagetiming";

test("percentiles are nearest rank", () => {
  assert.equal(percentile([], 50), null);
  assert.equal(percentile([7], 95), 7);
  const hundred = Array.from({ length: 100 }, (_, i) => 100 - i);
  assert.equal(percentile(hundred, 50), 50);
  assert.equal(percentile(hundred, 95), 95);
});

test("first and repeat visits are kept apart, and the oldest are dropped", () => {
  let all: PageTimes = {};
  for (let i = 0; i < KEEP + 5; i++) all = addTime(all, "Alerts", "repeat", i);
  all = addTime(all, "Alerts", "first", 900.4);
  assert.equal(all.Alerts.repeat.length, KEEP);
  assert.equal(all.Alerts.repeat[0], 5);
  assert.deepEqual(all.Alerts.first, [900]);
  for (let i = 0; i < MAX_PAGES; i++) all = addTime(all, "P" + i, "first", 1);
  assert.equal(Object.keys(all).length, MAX_PAGES);
  assert.ok(!all.Alerts, "the page visited longest ago is dropped");
});

test("a visit starts at the click that opened the page", () => {
  assert.equal(visitStart(5000, { at: 4900, byPerson: true }, false), 4900);
  assert.equal(visitStart(5000, { at: 100, byPerson: true }, false), 5000);
  // The page the app opens on counts from the page load itself.
  assert.equal(visitStart(800, { at: 300, byPerson: false }, true), 0);
  // After signing in, it counts from the sign-in.
  assert.equal(visitStart(9000, { at: 8800, byPerson: true }, true), 8800);
});

test("a page is usable once it stays settled", () => {
  let s = settling(false, 0, null);
  assert.deepEqual(s, { since: null, usable: false });
  s = settling(true, 200, s.since);
  assert.deepEqual(s, { since: 200, usable: false });
  // A follow-up request starts the wait again.
  s = settling(false, 250, s.since);
  s = settling(true, 400, s.since);
  s = settling(true, 400 + QUIET, s.since);
  assert.deepEqual(s, { since: 400, usable: true });
});

test("the rows show both percentiles, slowest first", () => {
  const rows = pageRows({
    Alerts: { first: [100, 300], repeat: [20] },
    Servers: { first: [1400], repeat: [] },
  });
  assert.deepEqual(
    rows.map((r) => r.page),
    ["Servers", "Alerts"],
  );
  assert.deepEqual(rows[1].first, { count: 2, p50: 100, p95: 300 });
  assert.equal(formatMs(rows[0].first.p95), "1.4 s");
  assert.equal(formatMs(rows[0].repeat.p50), "None yet");
  assert.equal(formatMs(240), "240 ms");
});

test("stored times that are not times are dropped", () => {
  assert.deepEqual(parseTimes("nonsense"), {});
  assert.deepEqual(parseTimes("[1]"), {});
  assert.deepEqual(
    parseTimes('{"A":{"first":[1,"x",-2,3]},"B":null,"C":{"repeat":5}}'),
    {
      A: { first: [1, 3], repeat: [] },
      C: { first: [], repeat: [] },
    },
  );
});
