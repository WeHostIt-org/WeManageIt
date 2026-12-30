import { assert, test } from "./testing";
import {
  applyFieldConfig,
  applyMappings,
  defaultThresholds,
  getDisplayProcessor,
  interpolate,
  isDefaultThresholds,
  namedSteps,
  resolveLinks,
  safeHref,
  type FieldConfigSource,
} from "./fieldConfig";
import {
  fieldDisplayName,
  joinFrames,
  reduceValues,
  type Frame,
} from "./frames";
import { nearestPaletteColour } from "./palette";

const frames = (): Frame[] => [
  {
    refId: "A",
    name: "cpu",
    fields: [
      { name: "Time", type: "time", values: [1000, 2000, 3000] },
      {
        name: "Value",
        type: "number",
        labels: { host: "web-1" },
        values: [10, 50, 95],
      },
    ],
  },
  {
    refId: "B",
    name: "mem",
    fields: [
      { name: "Time", type: "time", values: [1000, 2000, 3000] },
      { name: "used", type: "number", values: [1024, 2048, null] },
      { name: "state", type: "string", values: ["ok", "warn", "down"] },
    ],
  },
];

test("display names follow Grafana's rules", () => {
  const fr = frames();
  assert.equal(fieldDisplayName(fr[0].fields[1], fr[0], fr), "cpu web-1");
  assert.equal(fieldDisplayName(fr[1].fields[1], fr[1], fr), "mem used");
  const single: Frame = {
    name: "up",
    fields: [
      {
        name: "Value",
        type: "number",
        labels: { __name__: "up", job: "api", instance: "a" },
        values: [1],
      },
    ],
  };
  assert.equal(
    fieldDisplayName(single.fields[0], single, [single]),
    'up{job="api", instance="a"}',
  );
  const cfg: Frame = {
    fields: [
      {
        name: "x",
        type: "number",
        config: { displayName: "Shown" },
        values: [],
      },
    ],
  };
  assert.equal(fieldDisplayName(cfg.fields[0], cfg), "Shown");
  const ds: Frame = {
    fields: [
      {
        name: "x",
        type: "number",
        config: { displayNameFromDS: "From DS" },
        values: [],
      },
    ],
  };
  assert.equal(fieldDisplayName(ds.fields[0], ds), "From DS");
  const two: Frame[] = [
    {
      fields: [
        { name: "Value", type: "number", labels: { host: "a" }, values: [] },
      ],
    },
    {
      fields: [
        { name: "Value", type: "number", labels: { host: "b" }, values: [] },
      ],
    },
  ];
  assert.equal(fieldDisplayName(two[1].fields[0], two[1], two), "b");
});

test("overrides by name, regex, type, query and value", () => {
  const src: FieldConfigSource = {
    defaults: { unit: "short", decimals: 1 },
    overrides: [
      {
        matcher: { id: "byName", options: "mem used" },
        properties: [{ id: "unit", value: "bytes" }],
      },
      {
        matcher: { id: "byRegexp", options: "/^cpu/" },
        properties: [
          { id: "unit", value: "percent" },
          { id: "custom.lineWidth", value: 3 },
        ],
      },
      {
        matcher: { id: "byType", options: "string" },
        properties: [{ id: "displayName", value: "State" }],
      },
      {
        matcher: { id: "byFrameRefID", options: "B" },
        properties: [{ id: "decimals", value: 0 }],
      },
      {
        matcher: {
          id: "byValue",
          options: { reducer: "max", op: "gte", value: 90 },
        },
        properties: [
          { id: "color", value: { mode: "fixed", fixedColor: "red" } },
        ],
      },
    ],
  };
  const out = applyFieldConfig(frames(), src);
  const cpu = out[0].fields[1],
    used = out[1].fields[1],
    state = out[1].fields[2];
  assert.equal(cpu.config!.unit, "percent");
  assert.equal(cpu.config!.custom.lineWidth, 3);
  assert.equal(cpu.config!.color.fixedColor, "red");
  assert.equal(used.config!.unit, "bytes");
  assert.equal(used.config!.decimals, 0);
  assert.equal(state.config!.displayName, "State");
  assert.equal(state.state!.displayName, "State");
  // Auto range across number fields.
  assert.equal(cpu.state!.range!.min, 10);
  assert.equal(cpu.state!.range!.max, 2048);
  assert.equal(cpu.state!.seriesIndex, 0);
  assert.equal(used.state!.seriesIndex, 1);
});

test("threshold steps always have names", () => {
  const s = namedSteps({
    mode: "absolute",
    steps: [
      { value: null, color: "green" },
      { value: 70, color: "yellow" },
      { value: 90, color: "red", name: "Down" },
    ],
  });
  assert.deepEqual(
    s.map((x) => x.name),
    ["Base", "Warning", "Down"],
  );
  const two = namedSteps({
    mode: "absolute",
    steps: [
      { value: null, color: "green" },
      { value: 80, color: "red" },
    ],
  });
  assert.deepEqual(
    two.map((x) => x.name),
    ["Base", "Critical"],
  );
});

test("display processor: unit, thresholds, tone and colour", () => {
  const field = {
    name: "v",
    type: "number" as const,
    values: [],
    config: {
      unit: "percent",
      thresholds: {
        mode: "absolute" as const,
        steps: [
          { value: null, color: "green" },
          { value: 80, color: "red" },
        ],
      },
      color: { mode: "thresholds" },
    },
  };
  const p = getDisplayProcessor(field);
  const hi = p(95);
  assert.equal(hi.text, "95");
  assert.equal(hi.suffix, "%");
  assert.equal(hi.threshold!.name, "Critical");
  assert.equal(hi.tone, "bad");
  assert.equal(hi.color, "var(--obs-c-red)");
  const lo = p(10);
  assert.equal(lo.threshold!.name, "Base");
  assert.equal(lo.tone, "good");
  const none = p(null);
  assert.equal(none.text, "No value");
  assert.equal(none.isNull, true);
});

test("percentage thresholds use the field range", () => {
  const field = {
    name: "v",
    type: "number" as const,
    values: [0, 200],
    config: {
      min: 0,
      max: 200,
      thresholds: {
        mode: "percentage" as const,
        steps: [
          { value: null, color: "green" },
          { value: 50, color: "orange" },
        ],
      },
    },
  };
  const [f] = applyFieldConfig([{ fields: [field] }], {
    defaults: {},
    overrides: [],
  })[0].fields;
  assert.equal(getDisplayProcessor(f)(120).threshold!.name, "Critical");
  assert.equal(getDisplayProcessor(f)(80).threshold!.name, "Base");
});

test("value mappings: value, range, regex, special", () => {
  const mappings: any[] = [
    {
      type: "value",
      options: {
        "1": { text: "Up", color: "green" },
        "0": { text: "Down", color: "red" },
      },
    },
    { type: "range", options: { from: 10, to: 20, result: { text: "Teen" } } },
    {
      type: "regex",
      options: { pattern: "^host-(\\d+)$", result: { text: "Host $1" } },
    },
    {
      type: "special",
      options: { match: "null", result: { text: "Missing", color: "gray" } },
    },
    { type: "special", options: { match: "empty", result: { text: "Blank" } } },
  ];
  assert.equal(applyMappings(1, mappings)!.text, "Up");
  assert.equal(applyMappings(15, mappings)!.text, "Teen");
  assert.equal(applyMappings("host-12", mappings)!.text, "Host 12");
  assert.equal(applyMappings(null, mappings)!.text, "Missing");
  assert.equal(applyMappings("", mappings)!.text, "Blank");
  assert.equal(applyMappings(42, mappings), null);
  const d = getDisplayProcessor({
    name: "s",
    type: "number",
    values: [],
    config: { mappings },
  })(0);
  assert.equal(d.text, "Down");
  assert.equal(d.tone, "bad");
});

test("links interpolate and refuse unsafe schemes", () => {
  const field = {
    name: "v",
    type: "number" as const,
    labels: { host: "web 1" },
    values: [5],
    config: {},
  };
  const frame: Frame = {
    fields: [{ name: "Time", type: "time", values: [1000] }, field],
  };
  const ctx = {
    value: 5,
    field,
    frame,
    rowIndex: 0,
    timeRange: { from: 1000, to: 2000 },
  };
  assert.equal(
    interpolate(
      "/d/x?var-host=${__field.labels.host}&v=${__value.raw}&${__url_time_range}",
      ctx,
      true,
    ),
    "/d/x?var-host=web%201&v=5&from=1000&to=2000",
  );
  const links = resolveLinks(
    [
      {
        title: "Host ${__field.labels.host}",
        url: "https://x.test/${__value.raw}",
      },
      { title: "bad", url: "javascript:alert(1)" },
    ],
    ctx,
  );
  assert.equal(links.length, 1);
  assert.equal(links[0].title, "Host web 1");
  assert.equal(safeHref(" JaVaScRiPt:alert(1)"), null);
  assert.equal(safeHref("data:text/html,x"), null);
  assert.equal(safeHref("/ok"), "/ok");
});

test("reduce calculations", () => {
  const v = [1, null, 3, 2, 2, 10, 4];
  const r = reduceValues(v, [
    "last",
    "lastNotNull",
    "first",
    "firstNotNull",
    "min",
    "max",
    "mean",
    "sum",
    "count",
    "range",
    "diff",
    "median",
    "p50",
    "p90",
    "stdDev",
    "variance",
    "distinctCount",
    "changeCount",
    "allIsNull",
    "allIsZero",
  ]);
  assert.equal(r.last, 4);
  assert.equal(r.lastNotNull, 4);
  assert.equal(r.first, 1);
  assert.equal(r.min, 1);
  assert.equal(r.max, 10);
  assert.equal(r.sum, 22);
  assert.equal(r.count, 6);
  assert.ok(Math.abs(r.mean - 22 / 6) < 1e-9);
  assert.equal(r.range, 9);
  assert.equal(r.diff, 3);
  assert.equal(r.median, 2.5);
  assert.equal(r.p50, 3);
  assert.equal(r.p90, 10);
  assert.equal(r.distinctCount, 5);
  assert.equal(r.changeCount, 4);
  assert.equal(r.allIsNull, false);
  assert.equal(r.allIsZero, false);
  assert.ok(Math.abs(r.stdDev - Math.sqrt(r.variance)) < 1e-12);
  // Delta counts counter resets.
  assert.equal(reduceValues([5, 10, 2, 6], ["delta"]).delta, 5 + 2 + 4);
  assert.equal(reduceValues([null, null], ["allIsNull"]).allIsNull, true);
  assert.equal(reduceValues([0, 0], ["allIsZero"]).allIsZero, true);
  assert.equal(reduceValues([], ["mean"]).mean, null);
});

test("join by time: outer and inner", () => {
  const a: Frame = {
    fields: [
      { name: "Time", type: "time", values: [1, 2, 3] },
      { name: "a", type: "number", values: [10, 20, 30] },
    ],
  };
  const b: Frame = {
    fields: [
      { name: "Time", type: "time", values: [2, 3, 4] },
      { name: "b", type: "number", values: [200, 300, 400] },
    ],
  };
  const o = joinFrames([a, b])!;
  assert.deepEqual(o.fields[0].values, [1, 2, 3, 4]);
  assert.deepEqual(o.fields[1].values, [10, 20, 30, null]);
  assert.deepEqual(o.fields[2].values, [null, 200, 300, 400]);
  const i = joinFrames([a, b], { mode: "inner" })!;
  assert.deepEqual(i.fields[0].values, [2, 3]);
});

test("nearest palette colour matches palette.go", () => {
  assert.equal(nearestPaletteColour("#F2495C"), "red");
  assert.equal(nearestPaletteColour("dark-green"), "green");
  assert.equal(nearestPaletteColour("semi-dark-blue"), "blue");
  assert.equal(nearestPaletteColour("#ffffff"), "text");
  assert.equal(nearestPaletteColour("transparent"), null);
  assert.equal(nearestPaletteColour("purple"), "purple");
});

test("only thresholds somebody chose mark a plain table cell", () => {
  assert.equal(isDefaultThresholds(defaultThresholds()), true);
  // As Grafana saves an untouched panel: without names.
  assert.equal(
    isDefaultThresholds({
      mode: "absolute",
      steps: [
        { value: null, color: "green" },
        { value: 80, color: "red" },
      ],
    }),
    true,
  );
  for (const changed of [
    { mode: "percentage", steps: defaultThresholds().steps },
    { mode: "absolute", steps: defaultThresholds().steps.slice(0, 1) },
    {
      mode: "absolute",
      steps: [
        { value: null, color: "green" },
        { value: 90, color: "red" },
      ],
    },
    undefined,
  ] as const)
    assert.equal(isDefaultThresholds(changed as never), false);
});
