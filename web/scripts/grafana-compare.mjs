// What tests/grafana-comparison.mjs compares and reports: the dashboard both
// apps show, and the pure functions that say how far two answers, two drawn
// lines or two printed values are apart. Tested in
// tests/grafana-compare-unit.mjs.
//
//   VERSION=1.2.3 node scripts/grafana-compare.mjs report.json page.md
//
// writes the page again from a run's report.json, naming the version that
// was released from it (the publish-docs job).
import fs from "node:fs";
import { pathToFileURL } from "node:url";

export const datasource = { type: "prometheus", uid: "comparison" };

const colours = ["#e02020", "#1f60c4", "#37872d"];
const target = (expr, extra = {}) => ({
  refId: "A",
  expr,
  datasource,
  range: true,
  legendFormat: "__auto",
  ...extra,
});
// A line is recognised by its colour, so each has one of its own and
// nothing else is drawn over it. They are asked to be solid: WeManageIt
// otherwise dashes the second line and on, so colour is never the only
// difference between them.
const lines = (names, custom = {}, defaults = {}) => ({
  defaults: {
    custom: {
      drawStyle: "line",
      lineWidth: 2,
      lineStyle: { fill: "solid" },
      fillOpacity: 0,
      showPoints: "never",
      ...custom,
    },
    ...defaults,
  },
  overrides: names.map((name, i) => ({
    matcher: { id: "byName", options: name },
    properties: [
      { id: "color", value: { mode: "fixed", fixedColor: colours[i] } },
    ],
  })),
});
const reduce = (calc) => ({
  reduceOptions: { calcs: [calc], fields: "", values: false },
});

// panels: `lines` are compared as drawn, `text` as printed, and the data of
// every panel as answered.
export const panels = [
  {
    title: "Temperature",
    type: "timeseries",
    targets: [
      target("parity_temperature", {
        interval: "30s",
        legendFormat: "{{room}}",
      }),
    ],
    fieldConfig: lines(
      ["north", "south"],
      {},
      { unit: "celsius", min: 10, max: 30 },
    ),
    lines: ["north", "south"],
  },
  {
    title: "Requests by Status",
    type: "timeseries",
    targets: [
      target("sum by (code) (rate(parity_requests_total[$__rate_interval]))", {
        interval: "1m",
        legendFormat: "{{code}}",
      }),
    ],
    fieldConfig: lines(["200", "500"], {}, { unit: "reqps", min: 0, max: 2 }),
    lines: ["200", "500"],
  },
  {
    title: "Requests, Stacked",
    type: "timeseries",
    targets: [
      target("sum by (code) (rate(parity_requests_total[5m]))", {
        interval: "1m",
        legendFormat: "{{code}}",
      }),
    ],
    fieldConfig: lines(
      ["200", "500"],
      { stacking: { mode: "normal", group: "A" } },
      { unit: "reqps", min: 0, max: 3 },
    ),
    lines: ["200", "500"],
  },
  {
    title: "Temperature, Stepped",
    type: "timeseries",
    targets: [
      target('avg_over_time(parity_temperature{room="north"}[5m])', {
        interval: "5m",
        legendFormat: "north",
      }),
    ],
    fieldConfig: lines(
      ["north"],
      { lineInterpolation: "stepAfter" },
      { unit: "celsius", min: 10, max: 30 },
    ),
    lines: ["north"],
  },
  {
    title: "Error Ratio, Log Scale",
    type: "timeseries",
    targets: [
      target(
        'sum(rate(parity_requests_total{code="500"}[5m])) / sum(rate(parity_requests_total[5m]))',
        { interval: "1m", legendFormat: "ratio" },
      ),
    ],
    fieldConfig: lines(
      ["ratio"],
      { scaleDistribution: { type: "log", log: 10 } },
      { min: 0.1, max: 1 },
    ),
    lines: ["ratio"],
  },
  {
    title: "Temperature Now",
    type: "stat",
    targets: [
      target("parity_temperature", {
        interval: "30s",
        legendFormat: "{{room}}",
      }),
    ],
    fieldConfig: { defaults: { unit: "celsius", decimals: 2 }, overrides: [] },
    options: { ...reduce("lastNotNull"), graphMode: "none" },
    text: true,
  },
  {
    title: "Mean Error Ratio",
    type: "stat",
    targets: [
      target(
        'sum(rate(parity_requests_total{code="500"}[5m])) / sum(rate(parity_requests_total[5m]))',
        { interval: "1m" },
      ),
    ],
    fieldConfig: {
      defaults: { unit: "percentunit", decimals: 1 },
      overrides: [],
    },
    options: { ...reduce("mean"), graphMode: "none" },
    text: true,
  },
  {
    title: "Requests in Total",
    type: "stat",
    targets: [target("sum(parity_requests_total)", { interval: "30s" })],
    fieldConfig: { defaults: { unit: "short", decimals: 2 }, overrides: [] },
    options: { ...reduce("max"), graphMode: "none" },
    text: true,
  },
  {
    title: "Slowest Tenth",
    type: "gauge",
    targets: [
      target(
        "histogram_quantile(0.9, sum by (le) (rate(parity_latency_seconds_bucket[5m])))",
        { interval: "1m" },
      ),
    ],
    fieldConfig: {
      defaults: { unit: "s", decimals: 0, min: 0, max: 2 },
      overrides: [],
    },
    options: reduce("lastNotNull"),
    text: true,
  },
  {
    title: "Warmest by Room",
    type: "bargauge",
    targets: [
      target("parity_temperature", {
        interval: "30s",
        legendFormat: "{{room}}",
      }),
    ],
    fieldConfig: {
      defaults: { unit: "celsius", decimals: 2, min: 0, max: 40 },
      overrides: [],
    },
    options: { ...reduce("max"), orientation: "horizontal" },
    text: true,
  },
  {
    title: "Requests by Instance",
    type: "table",
    targets: [
      target("sum by (instance, code) (parity_requests_total)", {
        range: false,
        instant: true,
        format: "table",
      }),
    ],
    // Without the time, which each writes in the person's own format.
    transformations: [
      { id: "organize", options: { excludeByName: { Time: true } } },
    ],
    fieldConfig: { defaults: { decimals: 0 }, overrides: [] },
    options: {},
    text: true,
  },
].map((p, i) => ({
  id: i + 1,
  gridPos: { x: (i % 3) * 8, y: Math.floor(i / 3) * 8, w: 8, h: 8 },
  datasource,
  ...p,
}));

export const livePanel = {
  id: 1,
  title: "Sent",
  type: "stat",
  gridPos: { x: 0, y: 0, w: 24, h: 10 },
  datasource,
  targets: [target("parity_sent_ms", { range: false, instant: true })],
  fieldConfig: { defaults: { unit: "none", decimals: 0 }, overrides: [] },
  options: { ...reduce("lastNotNull"), graphMode: "none" },
};

// dashboard is a Grafana dashboard with these panels, as Grafana exports it.
export function dashboard(uid, title, list, time, refresh = "") {
  return {
    uid,
    title,
    schemaVersion: 41,
    timezone: "utc",
    time,
    refresh,
    tags: [],
    templating: { list: [] },
    annotations: { list: [] },
    // Lines and text are what this file compares; Grafana needs neither.
    panels: list.map(({ lines: _l, text: _t, ...p }) => p),
  };
}

// seriesOf turns a query's frames (Grafana's or WeManageIt's) into
// labels -> time -> value, without the labels WeManageIt adds to say where
// a series came from. A table has one row for each set of labels.
export function seriesOf(frames) {
  const out = new Map();
  const put = (labels, t, v) => {
    const key = JSON.stringify(
      Object.entries(labels)
        .filter(([k]) => k !== "__name__" && !k.startsWith("wmi_"))
        .sort(([a], [b]) => (a < b ? -1 : 1)),
    );
    if (!out.has(key)) out.set(key, new Map());
    out.get(key).set(t, v);
  };
  for (const f of frames ?? []) {
    const fields = f.schema
      ? f.schema.fields.map((x, i) => ({
          ...x,
          values: (f.data?.values?.[i] ?? []).map((v, row) => {
            // Grafana sends NaN and infinities beside the values.
            const e = f.data?.entities?.[i];
            if (e?.NaN?.includes(row)) return NaN;
            if (e?.Inf?.includes(row)) return Infinity;
            if (e?.NegInf?.includes(row)) return -Infinity;
            return v;
          }),
        }))
      : (f.fields ?? []);
    const time = fields.find((x) => x.type === "time");
    const words = fields.filter((x) => x.type === "string");
    for (const n of fields.filter((x) => x.type === "number"))
      n.values.forEach((v, row) => {
        const labels = { ...n.labels };
        for (const w of words) labels[w.name] = w.values[row];
        put(labels, time ? Number(time.values[row]) : 0, v);
      });
  }
  return out;
}

const apart = (a, b) => {
  a = a === null ? NaN : Number(a);
  b = b === null ? NaN : Number(b);
  if (Object.is(a, b) || a === b) return 0;
  if (!Number.isFinite(a) || !Number.isFinite(b)) return Infinity;
  const size = Math.max(Math.abs(a), Math.abs(b));
  return size > 1e-9 ? Math.abs(a - b) / size : Math.abs(a - b);
};

// diffSeries says how far two answers are apart. `worst` is relative.
export function diffSeries(want, got) {
  const problems = [];
  let points = 0;
  let worst = 0;
  for (const [key, values] of want) {
    const other = got.get(key);
    if (!other) {
      problems.push(`no series ${key}`);
      continue;
    }
    let missing = 0;
    for (const [t, v] of values) {
      if (!other.has(t)) {
        missing++;
        continue;
      }
      points++;
      worst = Math.max(worst, apart(v, other.get(t)));
    }
    if (missing) problems.push(`${key}: ${missing} points missing`);
    const extra = other.size - (values.size - missing);
    if (extra) problems.push(`${key}: ${extra} extra points`);
  }
  for (const key of got.keys())
    if (!want.has(key)) problems.push(`extra series ${key}`);
  if (!points) problems.push("no points to compare");
  if (worst > 1e-6)
    problems.push(`values up to ${worst.toExponential(1)} apart`);
  return { series: want.size, points, worst, problems };
}

// curve finds the line drawn in one colour: its height (0 bottom, 1 top) at
// evenly spaced places from left to right, null where it is not drawn.
// pixels is an RGBA picture of the plotting area alone. It runs in the
// browser too, so it uses nothing from outside itself.
export function curve({ width, height, data }, hex, places = 200) {
  const [r, g, b] = [1, 3, 5].map((i) => parseInt(hex.slice(i, i + 2), 16));
  const heights = [];
  for (let x = 0; x < width; x++) {
    // The middle of the coloured pixels, by how strongly each is coloured:
    // the edges of a line are blended with the background.
    let sum = 0;
    let weight = 0;
    for (let y = 0; y < height; y++) {
      const i = (y * width + x) * 4;
      const off = Math.hypot(data[i] - r, data[i + 1] - g, data[i + 2] - b);
      const w = Math.max(0, 1 - off / 90);
      sum += w * (y + 0.5);
      weight += w;
    }
    heights.push(weight > 0.5 ? 1 - sum / weight / height : null);
  }
  return Array.from({ length: places }, (_, i) => {
    const at = ((i + 0.5) / places) * width - 0.5;
    const a = heights[Math.max(0, Math.floor(at))];
    const c = heights[Math.min(width - 1, Math.ceil(at))];
    if (a === null || c === null) return a ?? c;
    return a + (c - a) * (at - Math.floor(at));
  });
}

// diffCurves compares two drawn lines: the share of places where both are
// drawn, and how far apart they are there, as a share of the plot's height.
export function diffCurves(want, got) {
  const off = [];
  let either = 0;
  want.forEach((v, i) => {
    if (v === null && got[i] === null) return;
    either++;
    if (v !== null && got[i] !== null) off.push(Math.abs(v - got[i]));
  });
  off.sort((a, b) => a - b);
  return {
    both: either ? off.length / either : 0,
    median: off[Math.floor(off.length / 2)] ?? 1,
    p95: off[Math.min(off.length - 1, Math.floor(off.length * 0.95))] ?? 1,
  };
}

// figures are the numbers with their units a panel prints, in a fixed form:
// spaces, thousands separators and the order do not matter, nor how often
// one is repeated (WeManageIt also writes them out for screen readers).
export function figures(text) {
  const out = [];
  const plain = text.replace(/[\u00a0\u202f\u2009]/g, " ");
  for (const m of plain.matchAll(
    /-?\d+(?:,\d{3})*(?:\.\d+)?\s*(?:°C|%|ms|s\b|K\b|Mil\b|req\/s)?/g,
  ))
    out.push(m[0].replace(/[\s,]/g, ""));
  return [...new Set(out)].sort();
}

const number = (n, digits = 1) => n.toFixed(digits);
const percent = (n) => `${number(n * 100, 1)} %`;
const cell = (s) => String(s).replace(/\|/g, "\\|").replace(/\n/g, " ");

// report writes docs/GRAFANA-COMPARISON.md.
export function report(r) {
  const passed = (list) => list.filter((x) => !x.problems.length).length;
  const verdict = (x) =>
    x.problems.length ? `Differs: ${cell(x.problems.join("; "))}` : "Agrees";
  const drawn = r.panels.filter((p) => p.lines);
  const printed = r.panels.filter((p) => p.text);
  const out = [];
  const add = (...l) => out.push(...l, "");
  add("# Grafana Comparison");
  add(
    `The same data and the same dashboard in Grafana ${r.grafana} (reading Prometheus ${r.prometheus}) and in WeManageIt${r.version ? ` ${r.version}` : ""}, compared by a program: what the queries answer, what the panels draw and print, and how they behave while refreshing every 5 seconds. Measured on ${r.date}. [Grafana Feature Parity](GRAFANA-PARITY.md) lists what each has, feature by feature.`,
  );
  add(
    "| Compared | Agrees |",
    "| --- | --- |",
    `| PromQL queries over 40 minutes of the same samples | ${r.queries.filter((q) => q.ok).length} of ${r.queries.length} |`,
    `| Panels' data, after importing the dashboard from Grafana | ${passed(r.panels.map((p) => p.data))} of ${r.panels.length} |`,
    `| Lines as drawn | ${passed(drawn.flatMap((p) => p.lines))} of ${drawn.flatMap((p) => p.lines).length} |`,
    `| Values as printed | ${passed(printed.map((p) => p.text))} of ${printed.length} |`,
  );
  add("## Panels");
  add(
    "The dashboard is made in Grafana, exported and imported into WeManageIt. Both then answer the same time range. Values agree when they are the same within one millionth. The labels WeManageIt adds to say where a series came from (`wmi_source`) are left out.",
  );
  add(
    "| Panel | Kind | Series | Points | Data |",
    "| --- | --- | --- | --- | --- |",
    ...r.panels.map(
      (p) =>
        `| ${cell(p.title)} | ${p.type} | ${p.data.series} | ${p.data.points} | ${verdict(p.data)} |`,
    ),
  );
  add("## Drawing");
  add(
    "Each chart is opened in a window of the same size in both, and the coloured line is read back from the picture, at 200 places across the plot. The distance is a share of the plot's height, so 1 % is about 5 pixels on a chart 500 pixels high. The lines are set to solid, because WeManageIt otherwise dashes the second line and those after it, so that colour is never the only difference. A line agrees when it is drawn in the same places (97 % or more) and is at most 1 % away at 95 % of them.",
  );
  add(
    "| Panel | Line | Drawn in the same places | Apart, median | Apart, 95th percentile | Result |",
    "| --- | --- | --- | --- | --- | --- |",
    ...drawn.flatMap((p) =>
      p.lines.map(
        (l) =>
          `| ${cell(p.title)} | ${cell(l.name)} | ${percent(l.both)} | ${percent(l.median)} | ${percent(l.p95)} | ${verdict(l)} |`,
      ),
    ),
  );
  add("The values panels print, whatever their layout:");
  add(
    "| Panel | Kind | Grafana | WeManageIt | Result |",
    "| --- | --- | --- | --- | --- |",
    ...printed.map(
      (p) =>
        `| ${cell(p.title)} | ${p.type} | ${cell(p.text.grafana.join(", "))} | ${cell(p.text.wemanageit.join(", "))} | ${verdict(p.text)} |`,
    ),
  );
  add("## Refreshing Every 5 Seconds");
  add(
    `One value is written to both at the same moment, every second: the time it was sent. A panel shows it in each, refreshing every 5 seconds for ${r.live.seconds} seconds, side by side in one browser. The age is how old the value on screen was, looked at ten times a second. Requests and what they brought are counted for the whole page, not the panel alone.`,
  );
  const live = (name, l) =>
    `| ${name} | ${l.updates} | ${number(l.every / 1000)} s | ${number(l.age.median / 1000)} s | ${number(l.age.max / 1000)} s | ${l.requests} | ${number(l.bytes / 1024)} KiB |`;
  add(
    "| | Updates | Time between them, median | Age on screen, median | Oldest | Requests | Received, uncompressed |",
    "| --- | --- | --- | --- | --- | --- | --- |",
    live("Grafana", r.live.grafana),
    live("WeManageIt", r.live.wemanageit),
  );
  add("## Queries");
  add(
    "Each query runs over the same samples in Prometheus and in WeManageIt, every 30 seconds over 40 minutes. [PromQL Conformance](PROMQL-CONFORMANCE.md) covers the language in full.",
  );
  add(
    "| Query | What it is | Series | Points | Result |",
    "| --- | --- | --- | --- | --- |",
    ...r.queries.map(
      (q) =>
        `| \`${cell(q.query)}\` | ${cell(q.title)} | ${q.series} | ${q.points} | ${q.ok ? "Agrees" : "Differs: " + cell(q.detail)} |`,
    ),
  );
  add("## How It Is Made");
  add(
    "The `grafana-comparison` pipeline job runs `web/tests/grafana-comparison.mjs` against a fresh Core, Prometheus and Grafana, and fails when anything above differs or when a refresh is late. It keeps this page and both apps' screenshots with the pipeline. Each release publishes the page of its own run; the copy in the source is the one last committed.",
  );
  return out.join("\n").trimEnd() + "\n";
}

if (import.meta.url === pathToFileURL(process.argv[1] ?? "").href) {
  const [, , from, to] = process.argv;
  const r = JSON.parse(fs.readFileSync(from, "utf8"));
  if (process.env.VERSION) r.version = process.env.VERSION;
  fs.writeFileSync(to, report(r));
}
