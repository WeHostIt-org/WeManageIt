import { assert, test } from "../lib/testing";
import type { Frame } from "../lib/frames";
import {
  ancestors,
  boxAt,
  colourIndex,
  diffTone,
  findPath,
  formatProfileValue,
  fromFrame,
  isFlameFrame,
  layout,
  matching,
  maxShareChange,
  packageOf,
  pathOf,
  placeIn,
  shareChange,
  topFunctions,
  viewOf,
  type FlameData,
} from "./flame";
import {
  defaultDiff,
  parseProfilesHash,
  parseSelector,
  profilesHash,
  selectorOf,
} from "./state";

// total(100) ─ main(60) ─ work(40) ─ runtime.mallocgc(10)
//            │          └ idle(10)
//            └ gc(30) ─ work(5)
const sample: FlameData = {
  unit: "nanoseconds",
  total: 100,
  nodes: [
    { level: 0, label: "total", total: 100, self: 10 },
    { level: 1, label: "main.main", total: 60, self: 10 },
    { level: 2, label: "main.work", total: 40, self: 30 },
    { level: 3, label: "runtime.mallocgc", total: 10, self: 10 },
    { level: 2, label: "main.idle", total: 10, self: 10 },
    { level: 1, label: "runtime.gcBgMarkWorker", total: 30, self: 25 },
    { level: 2, label: "main.work", total: 5, self: 5 },
  ],
};

test("layout places children after their siblings", () => {
  const l = layout(sample);
  assert.equal(l.levels, 4);
  assert.equal(l.diff, false);
  const b = l.boxes;
  assert.equal(b[0].x, 0);
  assert.equal(b[0].w, 1);
  assert.equal(b[1].x, 0);
  assert.equal(b[1].w, 0.6);
  assert.equal(b[4].x, 0.4); // main.idle after main.work (40)
  assert.equal(b[5].x, 0.6); // gc after main (60)
  assert.equal(b[6].x, 0.6);
  assert.equal(b[3].parent, 2);
  assert.deepEqual(b[1].children, [2, 4]);
  assert.deepEqual(l.byLevel[2], [2, 4, 6]);
  assert.deepEqual(ancestors(l, 3), [0, 1, 2]);
});

test("zoom keeps ancestors and scales the focus to the width", () => {
  const l = layout(sample);
  const v = viewOf(l, 2);
  assert.deepEqual(placeIn(l, v, 2), { x: 0, w: 1 });
  assert.deepEqual(placeIn(l, v, 0), { x: 0, w: 1 }); // ancestor
  assert.equal(placeIn(l, v, 5), null); // not an ancestor, above focus
  assert.equal(placeIn(l, v, 4), null); // sibling, outside the window
  assert.deepEqual(placeIn(l, v, 3), { x: 0, w: 0.25 });
  assert.equal(boxAt(l, v, 3, 0.1), 3);
  assert.equal(boxAt(l, v, 3, 0.9), -1);
  assert.equal(boxAt(l, v, 1, 0.9), 1);
  const all = viewOf(l, -1);
  assert.equal(boxAt(l, all, 1, 0.7), 5);
  assert.equal(boxAt(l, all, 2, 0.45), 4);
});

test("paths survive new data", () => {
  const l = layout(sample);
  const p = pathOf(l, 3);
  assert.deepEqual(p, ["total", "main.main", "main.work", "runtime.mallocgc"]);
  assert.equal(
    findPath(
      layout({ ...sample, nodes: sample.nodes.map((n) => ({ ...n })) }),
      p,
    ),
    3,
  );
  assert.equal(findPath(l, ["total", "nope"]), -1);
});

test("search counts nested matches once", () => {
  const l = layout(sample);
  const m = matching(l, "MAIN.");
  assert.equal(m.hits.size, 4);
  assert.equal(m.total, 65); // main.main (60) + main.work under gc (5)
  assert.equal(matching(l, "main.work", true).hits.size, 2);
  assert.equal(matching(l, " ").hits.size, 0);
});

test("top functions sum self and count recursion once", () => {
  const l = layout(sample);
  const rows = topFunctions(l);
  const work = rows.find((r) => r.label === "main.work")!;
  assert.equal(work.self, 35);
  assert.equal(work.total, 45);
  assert.ok(!rows.some((r) => r.label === "total"));
  const rec = layout({
    unit: "count",
    total: 10,
    nodes: [
      { level: 0, label: "total", total: 10, self: 0 },
      { level: 1, label: "f", total: 10, self: 2 },
      { level: 2, label: "f", total: 8, self: 8 },
    ],
  });
  const f = topFunctions(rec).find((r) => r.label === "f")!;
  assert.equal(f.total, 10);
  assert.equal(f.self, 10);
});

test("packages and stable colours", () => {
  assert.equal(packageOf("net/http.(*conn).serve"), "net/http");
  assert.equal(
    packageOf("github.com/acme/api/store.(*DB).Query"),
    "github.com/acme/api/store",
  );
  assert.equal(packageOf("runtime.mallocgc"), "runtime");
  assert.equal(packageOf("sync.(*Mutex).Lock"), "sync");
  assert.equal(packageOf("com.example.Foo.bar"), "com.example");
  assert.equal(packageOf("total"), "total");
  assert.equal(
    colourIndex("runtime.mallocgc", 14),
    colourIndex("runtime.gcBgMarkWorker", 14),
  );
  assert.equal(
    colourIndex("net/http.(*conn).serve", 14),
    colourIndex("net/http.HandlerFunc.ServeHTTP", 14),
  );
});

test("diff colours follow the change in share", () => {
  const d = layout({
    unit: "nanoseconds",
    total: 100,
    totalRight: 200,
    nodes: [
      {
        level: 0,
        label: "total",
        total: 100,
        self: 0,
        totalRight: 200,
        selfRight: 0,
      },
      {
        level: 1,
        label: "slow",
        total: 20,
        self: 20,
        totalRight: 100,
        selfRight: 100,
      },
      {
        level: 1,
        label: "fast",
        total: 80,
        self: 80,
        totalRight: 100,
        selfRight: 100,
      },
    ],
  });
  assert.equal(d.diff, true);
  // Widths stand for both sides together.
  assert.equal(d.boxes[1].w, 120 / 300);
  assert.ok(
    Math.abs(shareChange(d.boxes[1], d.total, d.totalRight) - 0.3) < 1e-9,
  );
  assert.ok(
    Math.abs(shareChange(d.boxes[2], d.total, d.totalRight) + 0.3) < 1e-9,
  );
  const max = maxShareChange(d);
  assert.equal(diffTone(0.3, max).sign, 1);
  assert.ok(Math.abs(diffTone(0.3, max).strength - 1) < 1e-9);
  assert.equal(diffTone(-0.3, max).sign, -1);
  assert.equal(diffTone(0.0005, max).sign, 0);
  assert.ok(diffTone(0.03, max).strength < 1);
});

test("values read by unit", () => {
  assert.equal(formatProfileValue(1_500_000_000, "nanoseconds"), "1.50 s");
  assert.match(formatProfileValue(2048, "bytes"), /KiB/);
  assert.equal(formatProfileValue(12, "count"), "12");
});

test("flame graph frames, plain and diff", () => {
  const frame: Frame = {
    name: "flamegraph",
    meta: { custom: { unit: "bytes" } },
    fields: [
      { name: "level", type: "number", values: [0, 1] },
      { name: "value", type: "number", values: [10, 4] },
      { name: "self", type: "number", values: [6, 4] },
      {
        name: "label",
        type: "string",
        values: [0, 1],
        config: { type: { enum: { text: ["total", "alloc"] } } },
      },
    ],
  };
  assert.ok(isFlameFrame(frame));
  const d = fromFrame(frame)!;
  assert.equal(d.unit, "bytes");
  assert.equal(d.nodes[1].label, "alloc");
  assert.equal(d.total, 10);
  const diff = fromFrame({
    fields: [
      { name: "level", type: "number", values: [0] },
      { name: "value", type: "number", values: [30] },
      { name: "valueRight", type: "number", values: [20] },
      { name: "self", type: "number", values: [30] },
      { name: "selfRight", type: "number", values: [20] },
      { name: "label", type: "string", values: ["total"] },
    ],
  })!;
  assert.equal(diff.nodes[0].total, 10);
  assert.equal(diff.nodes[0].totalRight, 20);
  assert.equal(diff.totalRight, 20);
  assert.equal(
    fromFrame({ fields: [{ name: "x", type: "number", values: [] }] }),
    null,
  );
});

test("selectors and the address", () => {
  assert.equal(selectorOf("", []), "");
  assert.equal(
    selectorOf("api", [
      ["wmi_environment", "e1"],
      ["", "x"],
      ["container", 'a"b'],
    ]),
    '{service_name="api", wmi_environment="e1", container="a\\"b"}',
  );
  assert.deepEqual(parseSelector('{service_name="api", container="a\\"b"}'), [
    ["service_name", "api"],
    ["container", 'a"b'],
  ]);
  const h = profilesHash({
    service: "api",
    filters: [["wmi_environment", "e1"]],
    range: { from: "now-6h", to: "now" },
    mode: "diff",
    baseline: { from: "1", to: "2" },
    comparison: { from: "3", to: "4" },
    spans: ["abc123"],
  });
  assert.match(h, /^#observe\/profiles\?/);
  const s = parseProfilesHash(new URLSearchParams(h.slice(h.indexOf("?") + 1)));
  assert.equal(s.service, "api");
  assert.deepEqual(s.filters, [["wmi_environment", "e1"]]);
  assert.equal(s.mode, "diff");
  assert.deepEqual(s.baseline, { from: "1", to: "2" });
  assert.deepEqual(s.spans, ["abc123"]);
  assert.equal(profilesHash({}), "#observe/profiles");
  assert.deepEqual(
    parseProfilesHash(new URLSearchParams("spans=zz,ab&f=oops")).spans,
    ["ab"],
  );
});

test("default diff splits around the last deploy", () => {
  const h = 3_600_000;
  const now = 10 * h;
  const r = { from: now - 6 * h, to: now };
  const d = defaultDiff(r, [now - 5 * h, now - 2 * h], now);
  assert.equal(d.deploy, now - 2 * h);
  assert.deepEqual(d.baseline, {
    from: String(now - 3 * h),
    to: String(now - 2 * h),
  });
  assert.deepEqual(d.comparison, {
    from: String(now - 2 * h),
    to: String(now - h),
  });
  const halves = defaultDiff(r, [], now);
  assert.equal(halves.deploy, null);
  assert.deepEqual(halves.baseline, {
    from: String(now - 6 * h),
    to: String(now - 3 * h),
  });
  // A deploy a minute ago still gets five minutes on each side.
  const recent = defaultDiff(r, [now - 60_000], now);
  assert.equal(recent.baseline.from, String(now - 60_000 - 5 * 60_000));
  assert.equal(recent.comparison.to, String(now));
});
