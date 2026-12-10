import { assert, test } from "../observe/lib/testing";
import type { Frame } from "../observe/lib/frames";
import {
  allowedChoices,
  clampRefresh,
  freshnessText,
  mergeAppend,
  refreshMsOf,
  streamableRange,
} from "./live";
import { liveStateText } from "./LiveStatus";

const series = (
  refId: string,
  labels: Record<string, string>,
  ts: number[],
  vs: number[],
): Frame => ({
  refId,
  fields: [
    { name: "Time", type: "time", values: ts },
    { name: "Value", type: "number", labels, values: vs },
  ],
});

test("refresh choices stay at or above the instance's minimum", () => {
  assert.deepEqual(allowedChoices(["5s", "10s", "1m"], 10), ["", "10s", "1m"]);
  assert.ok(allowedChoices(undefined, 5).includes("15s"));
  assert.ok(!allowedChoices(undefined, 30).includes("15s"));
  assert.equal(clampRefresh("5s", 10), "10s");
  assert.equal(clampRefresh("1m", 10), "1m");
  assert.equal(clampRefresh("", 10), "");
  assert.equal(refreshMsOf("15s"), 15000);
  assert.equal(refreshMsOf(""), 0);
});

test("only ranges that end now are streamed", () => {
  assert.ok(streamableRange({ from: "now-6h", to: "now" }));
  assert.ok(!streamableRange({ from: "now-6h", to: "now-1h" }));
  assert.ok(!streamableRange({ from: "now/d", to: "now" }));
  assert.ok(!streamableRange({ from: "1700000000000", to: "now" }));
});

test("appended points replace the settling tail and slide the range", () => {
  const cur = [
    series("A", { job: "a" }, [0, 5, 10, 15, 20], [1, 2, 3, 4, 5]),
    series("A", { job: "gone" }, [0, 3], [9, 9]),
    series("B", { job: "a" }, [0, 5], [7, 7]),
  ];
  const incoming = [
    series("A", { job: "a" }, [15, 20, 25], [40, 50, 60]),
    series("A", { job: "new" }, [25], [1]),
  ];
  const out = mergeAppend(cur, "A", incoming, 15, 5);
  const a = out.find(
    (f) => f.refId === "A" && f.fields[1].labels?.job === "a",
  )!;
  assert.deepEqual(a.fields[0].values, [5, 10, 15, 20, 25]);
  assert.deepEqual(a.fields[1].values, [2, 3, 40, 50, 60]);
  // A series whose points all left the range is dropped.
  assert.ok(!out.some((f) => f.fields[1].labels?.job === "gone"));
  // A new series is added; other queries are untouched.
  assert.ok(out.some((f) => f.fields[1].labels?.job === "new"));
  assert.ok(
    out.some((f) => f.refId === "B" && f.fields[0].values.length === 2),
  );
  // The input is not changed.
  assert.equal(cur[0].fields[0].values.length, 5);
  // An empty series arrives from Core as null values, and is ignored.
  const empty = {
    refId: "A",
    fields: [
      { name: "Time", type: "time", values: null },
      { name: "Value", type: "number", values: null },
    ],
  } as unknown as Frame;
  // (job a keeps its settled points; "gone" leaves; B stays.)
  assert.equal(mergeAppend(cur, "A", [empty], 15, 5).length, 2);
});

test("freshness reads in words", () => {
  assert.equal(freshnessText(10_000, 10_500), "Updated just now");
  assert.equal(freshnessText(0, 12_000), "Updated 12 s ago");
  assert.equal(freshnessText(0, 125_000), "Updated 2 min ago");
});

test("the live status speaks only of state", () => {
  const base = {
    refresh: "15s",
    paused: false,
    streaming: false,
    stale: false,
  };
  assert.equal(liveStateText(base), "Live updates on, every 15s");
  // Moving between polling and the stream says the same thing.
  assert.equal(
    liveStateText({ ...base, streaming: true }),
    liveStateText(base),
  );
  assert.equal(liveStateText({ ...base, paused: true }), "Live updates paused");
  assert.match(liveStateText({ ...base, stale: true }), /failing/);
  assert.equal(liveStateText({ ...base, refresh: "" }), "");
});
