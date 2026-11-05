import { assert, test } from "../lib/testing";
import type { Frame } from "../lib/frames";
import { dedupe, logRows, normalizeLevel } from "./Logs";
import { criticalPath, spansFromFrames } from "./Traces";
import { heatmapFromFrames } from "./Heatmap";
import { decodeGeohash, geoPoints } from "./Geomap";
import { graphFromFrames, layoutGraph } from "./NodeGraph";
import { stateRows } from "./states";
import { panelTypeId, suggestPanels } from "./registry";

test("log rows, levels and dedupe", () => {
  const frame: Frame = {
    meta: { type: "logs" },
    fields: [
      { name: "timestamp", type: "time", values: [1, 2, 3] },
      {
        name: "body",
        type: "string",
        values: ["took 10ms", "took 12ms", "boom"],
      },
      { name: "severity", type: "string", values: ["info", "INFO", "err"] },
      {
        name: "labels",
        type: "other",
        values: [{ app: "a" }, { app: "a" }, { app: "b" }],
      },
      { name: "traceId", type: "string", values: [null, null, "abc"] },
    ],
  };
  const rows = logRows([frame]);
  assert.equal(rows.length, 3);
  assert.equal(rows[2].levelNorm, "error");
  assert.equal(rows[2].traceId, "abc");
  assert.equal(rows[0].labels.app, "a");
  assert.equal(dedupe(rows, "numbers").length, 2);
  assert.equal(dedupe(rows, "exact").length, 3);
  assert.equal(normalizeLevel("17"), "error");
  assert.equal(normalizeLevel("WARN"), "warning");
  assert.equal(normalizeLevel(""), "unknown");
});

test("trace tree and critical path", () => {
  const frame: Frame = {
    meta: { type: "trace" },
    fields: [
      { name: "traceID", type: "string", values: ["t", "t", "t", "t"] },
      { name: "spanID", type: "string", values: ["root", "a", "b", "c"] },
      {
        name: "parentSpanID",
        type: "string",
        values: [null, "root", "root", "a"],
      },
      {
        name: "operationName",
        type: "string",
        values: ["GET /", "db", "cache", "query"],
      },
      {
        name: "serviceName",
        type: "string",
        values: ["web", "web", "web", "db"],
      },
      { name: "startTime", type: "number", values: [0, 10, 20, 20] },
      { name: "duration", type: "number", values: [100, 80, 10, 60] },
      { name: "statusCode", type: "number", values: [0, 2, 0, 0] },
    ],
  };
  const { roots, spans } = spansFromFrames([frame]);
  assert.equal(roots.length, 1);
  assert.equal(spans.find((s) => s.spanId === "c")!.depth, 2);
  assert.equal(spans.find((s) => s.spanId === "a")!.status, "error");
  const cp = criticalPath(roots);
  assert.ok(cp.has("root") && cp.has("a") && cp.has("c"));
  assert.ok(!cp.has("b"));
});

test("heatmap from cumulative le buckets", () => {
  const f = (le: string, values: number[]) => ({
    name: "Value",
    type: "number" as const,
    labels: { le },
    values,
  });
  const frame: Frame = {
    fields: [
      { name: "Time", type: "time", values: [1000, 2000] },
      f("0.1", [1, 2]),
      f("0.5", [3, 2]),
      f("+Inf", [6, 4]),
    ],
  };
  const m = heatmapFromFrames([frame])!;
  assert.equal(m.buckets.length, 3);
  assert.deepEqual(m.counts[0], [1, 2, 3]);
  assert.deepEqual(m.counts[1], [2, 0, 2]);
  assert.equal(m.max, 3);
  const calc = heatmapFromFrames(
    [
      {
        fields: [
          { name: "Time", type: "time", values: [1, 2, 3] },
          { name: "v", type: "number", values: [1, 5, 9] },
        ],
      },
    ],
    { calculate: true },
  )!;
  assert.equal(calc.source, "calculated");
  assert.equal(
    calc.counts.flat().reduce((a: number, b) => a + (b ?? 0), 0),
    3,
  );
});

test("geohash and points", () => {
  const p = decodeGeohash("u4pruydqqvj")!;
  assert.ok(
    Math.abs(p.lat - 57.64911) < 0.001 && Math.abs(p.lon - 10.40744) < 0.001,
  );
  const { points } = geoPoints([
    {
      fields: [
        { name: "lat", type: "number", values: [1, 200] },
        { name: "lon", type: "number", values: [2, 3] },
        { name: "v", type: "number", values: [5, 6] },
      ],
    },
  ]);
  assert.equal(points.length, 1);
  assert.equal(points[0].value, 5);
});

test("node graph frames and layout", () => {
  const nodes: Frame = {
    name: "nodes",
    fields: [
      { name: "id", type: "string", values: ["a", "b"] },
      { name: "title", type: "string", values: ["A", "B"] },
      { name: "arc__errors", type: "number", values: [0.1, 0] },
    ],
  };
  const edges: Frame = {
    name: "edges",
    fields: [
      { name: "id", type: "string", values: ["e"] },
      { name: "source", type: "string", values: ["a"] },
      { name: "target", type: "string", values: ["c"] },
    ],
  };
  const g = graphFromFrames([nodes, edges]);
  assert.equal(g.nodes.length, 3);
  const { pos } = layoutGraph(g.nodes, g.edges);
  assert.ok(pos.get("c")!.x > pos.get("a")!.x);
});

test("state rows merge equal neighbours", () => {
  const frame: Frame = {
    fields: [
      { name: "Time", type: "time", values: [0, 10, 20, 30] },
      { name: "s", type: "string", values: ["up", "up", "down", null] },
    ],
  };
  const { rows } = stateRows([frame], "timeline", {}, 40, {});
  assert.equal(rows[0].bands.length, 2);
  assert.equal(rows[0].bands[0].to, 20);
  assert.equal(
    stateRows([frame], "history", {}, 40, {}).rows[0].bands.length,
    3,
  );
});

test("suggestions and type ids", () => {
  assert.equal(panelTypeId("obs.timeseries"), "timeseries");
  assert.equal(panelTypeId("graph"), "timeseries");
  const ts: Frame[] = [
    {
      fields: [
        { name: "Time", type: "time", values: [1, 2] },
        { name: "v", type: "number", values: [1, 2] },
      ],
    },
  ];
  assert.equal(suggestPanels(ts)[0].type, "timeseries");
  assert.equal(
    suggestPanels([
      {
        meta: { type: "logs" },
        fields: [{ name: "body", type: "string", values: ["x"] }],
      },
    ])[0].type,
    "logs",
  );
});
