import assert from "node:assert/strict";
import { test } from "node:test";
import {
  curve,
  diffCurves,
  diffSeries,
  figures,
  panels,
  report,
  seriesOf,
} from "../scripts/grafana-compare.mjs";

// The parts of tests/grafana-comparison.mjs that need neither Grafana nor a
// browser must find a difference as well as an agreement.

const frame = (values, labels = { room: "north" }) => ({
  schema: {
    fields: [
      { name: "Time", type: "time" },
      { name: "Value", type: "number", labels },
    ],
  },
  data: { values: [values.map((_, i) => i * 1000), values] },
});
const own = (values, labels = { room: "north" }) => ({
  fields: [
    { name: "Time", type: "time", values: values.map((_, i) => i * 1000) },
    {
      name: "Value",
      type: "number",
      labels: { __name__: "x", ...labels },
      values,
    },
  ],
});

test("the same answers agree, whatever the app's frame format", () => {
  const d = diffSeries(
    seriesOf([frame([1, 2, 3])]),
    seriesOf([own([1, 2, 3])]),
  );
  assert.deepEqual(d.problems, []);
  assert.equal(d.points, 3);
});

test("another value, a missing point, series or answer is a difference", () => {
  const want = seriesOf([frame([1, 2, 3])]);
  const differs = (frames) =>
    assert.notDeepEqual(diffSeries(want, seriesOf(frames)).problems, []);
  differs([own([1, 2.01, 3])]);
  differs([own([1, null, 3])]);
  differs([own([1, 2])]);
  differs([own([1, 2, 3, 4])]);
  differs([own([1, 2, 3], { room: "south" })]);
  differs([]);
  assert.notDeepEqual(diffSeries(new Map(), new Map()).problems, []);
});

test("a table's rows are told apart by their words", () => {
  const table = (rows) => ({
    fields: [
      { name: "code", type: "string", values: rows.map((r) => r[0]) },
      { name: "Value", type: "number", values: rows.map((r) => r[1]) },
    ],
  });
  const a = seriesOf([
    table([
      ["200", 5],
      ["500", 1],
    ]),
  ]);
  const swapped = seriesOf([
    table([
      ["500", 5],
      ["200", 1],
    ]),
  ]);
  assert.equal(a.size, 2);
  assert.notDeepEqual(diffSeries(a, swapped).problems, []);
});

// picture draws a line three pixels thick, blended at its edges.
const picture = (width, height, at, [r, g, b] = [0xe0, 0x20, 0x20]) => {
  const data = Array.from({ length: width * height * 4 }, () => 20);
  for (let x = 0; x < width; x++) {
    const y = at(x / width);
    if (y === null) continue;
    for (const [dy, part] of [
      [-1, 0.5],
      [0, 1],
      [1, 0.5],
    ]) {
      const i = ((Math.round((1 - y) * height) + dy) * width + x) * 4;
      [r, g, b].forEach((c, k) => {
        data[i + k] = 20 + (c - 20) * part;
      });
    }
  }
  return { width, height, data };
};

test("a line is read back from its picture at any size", () => {
  const wave = (x) => 0.5 + 0.3 * Math.sin(x * 6);
  const a = curve(picture(800, 500, wave), "#e02020");
  const b = curve(picture(620, 410, wave), "#e02020");
  assert.equal(a.length, 200);
  const same = diffCurves(a, b);
  assert.ok(same.both > 0.99 && same.p95 < 0.01, JSON.stringify(same));
  const higher = diffCurves(
    a,
    curve(
      picture(800, 500, (x) => wave(x) + 0.03),
      "#e02020",
    ),
  );
  assert.ok(higher.p95 > 0.02, JSON.stringify(higher));
  const half = diffCurves(
    a,
    curve(
      picture(800, 500, (x) => (x < 0.5 ? wave(x) : null)),
      "#e02020",
    ),
  );
  assert.ok(half.both < 0.6, JSON.stringify(half));
  assert.equal(
    diffCurves(a, curve(picture(800, 500, wave), "#1f60c4")).both,
    0,
  );
});

test("printed values compare by number and unit", () => {
  assert.deepEqual(figures("north\n21.50\u00a0°C\nsouth 1,234 "), [
    "1234",
    "21.50°C",
  ]);
  assert.notDeepEqual(figures("21.5 °C"), figures("21.5 %"));
});

test("the report says what differs", () => {
  const good = { series: 1, points: 2, worst: 0, problems: [] };
  const text = report({
    date: "2026-01-02",
    grafana: "1.0",
    prometheus: "2.0",
    version: "3.0",
    queries: [
      { title: "Rate", query: "a|b", ok: true, series: 1, points: 2 },
      { title: "Sum", query: "c", ok: false, detail: "off by 2" },
    ],
    panels: [
      {
        title: "Lines",
        type: "timeseries",
        data: good,
        lines: [
          { name: "a", both: 1, median: 0, p95: 0.001, problems: [] },
          { name: "b", both: 0.2, median: 0, p95: 0, problems: ["gone"] },
        ],
      },
      {
        title: "Now",
        type: "stat",
        data: good,
        text: { grafana: ["1s"], wemanageit: ["1s"], problems: [] },
      },
    ],
    live: {
      seconds: 60,
      ...Object.fromEntries(
        ["grafana", "wemanageit"].map((a) => [
          a,
          {
            updates: 12,
            every: 5000,
            age: { median: 2500, max: 6000 },
            requests: 12,
            bytes: 2048,
          },
        ]),
      ),
    },
  });
  assert.match(text, /^# Grafana Comparison\n/);
  assert.match(text, /over 40 minutes of the same samples \| 1 of 2 \|/);
  assert.match(text, /Lines as drawn \| 1 of 2 \|/);
  assert.match(text, /Differs: gone/);
  assert.match(text, /Differs: off by 2/);
  assert.match(text, /`a\\\|b`/);
});

test("every compared line has a colour of its own", () => {
  for (const p of panels.filter((x) => x.lines))
    assert.deepEqual(
      p.lines,
      p.fieldConfig.overrides.map((o) => o.matcher.options),
    );
});
