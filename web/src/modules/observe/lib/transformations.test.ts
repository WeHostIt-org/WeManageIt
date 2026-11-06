import { assert, test } from "./testing";
import { applyTransformations, formatDate } from "./transformations";
import { fieldDisplayName, type Frame } from "./frames";

const ts = (): Frame[] => [
  {
    refId: "A",
    name: "a",
    fields: [
      { name: "Time", type: "time", values: [1000, 2000, 3000] },
      {
        name: "Value",
        type: "number",
        labels: { host: "x", dc: "eu" },
        values: [1, 2, 3],
      },
    ],
  },
  {
    refId: "B",
    name: "b",
    fields: [
      { name: "Time", type: "time", values: [1000, 2000, 3000] },
      {
        name: "Value",
        type: "number",
        labels: { host: "y", dc: "eu" },
        values: [10, 20, null],
      },
    ],
  },
];
const table = (): Frame[] => [
  {
    refId: "T",
    fields: [
      { name: "host", type: "string", values: ["a", "b", "a", "c"] },
      { name: "cpu", type: "number", values: [10, 20, 30, 40] },
      { name: "mem", type: "number", values: [1, 2, 3, 4] },
      {
        name: "msg",
        type: "string",
        values: ['{"k":1,"s":"x"}', 'k=2 s="y z"', "{}", "nope"],
      },
    ],
  },
];
const run = (frames: Frame[], id: string, options: any = {}) => {
  const r = applyTransformations(frames, [{ id, options }]);
  assert.deepEqual(r.notices, []);
  return r.frames;
};
const col = (f: Frame, n: string) =>
  f.fields.find((x) => x.name === n || fieldDisplayName(x, f) === n)?.values;

test("add field from calculation", () => {
  const [row] = run(table(), "calculateField", {
    mode: "reduceRow",
    reduce: { reducer: "sum", include: ["cpu", "mem"] },
    alias: "total",
  });
  assert.deepEqual(col(row, "total"), [11, 22, 33, 44]);
  const [bin] = run(table(), "calculateField", {
    mode: "binary",
    binary: { left: "cpu", operator: "/", right: "mem" },
  });
  assert.deepEqual(col(bin, "cpu / mem"), [10, 10, 10, 10]);
  const [bin2] = run(table(), "calculateField", {
    mode: "binary",
    binary: {
      left: { matcher: { id: "byName", options: "cpu" } },
      operator: "*",
      right: { fixed: "2" },
    },
    alias: "x2",
  });
  assert.deepEqual(col(bin2, "x2"), [20, 40, 60, 80]);
  const [un] = run(table(), "calculateField", {
    mode: "unary",
    unary: { operator: "ln", fieldName: "mem" },
    alias: "ln",
  });
  assert.ok(Math.abs(col(un, "ln")![1] - Math.log(2)) < 1e-12);
  const [cum] = run(table(), "calculateField", {
    mode: "cumulativeFunctions",
    cumulative: { field: "cpu", reducer: "sum" },
    alias: "c",
  });
  assert.deepEqual(col(cum, "c"), [10, 30, 60, 100]);
  const [win] = run(table(), "calculateField", {
    mode: "windowFunctions",
    window: {
      field: "cpu",
      reducer: "mean",
      windowSize: 2,
      windowSizeMode: "fixed",
    },
    alias: "w",
  });
  assert.deepEqual(col(win, "w"), [10, 15, 25, 35]);
  // Time series are joined first.
  const [joined] = run(ts(), "calculateField", {
    mode: "reduceRow",
    reduce: { reducer: "sum" },
    alias: "s",
  });
  assert.deepEqual(col(joined, "s"), [11, 22, 3]);
  const [rep] = run(ts(), "calculateField", {
    mode: "reduceRow",
    reduce: { reducer: "max" },
    replaceFields: true,
  });
  assert.equal(rep.fields.length, 2);
});

test("concatenate", () => {
  const out = run(ts(), "concatenate", { frameNameMode: "field" });
  assert.equal(out.length, 1);
  assert.equal(out[0].fields.length, 4);
  assert.equal(out[0].fields[1].config!.displayName, "a");
});

test("config from query results", () => {
  const frames: Frame[] = [
    ...ts(),
    {
      refId: "C",
      fields: [
        { name: "Max", type: "number", values: [100] },
        { name: "Unit", type: "string", values: ["percent"] },
        { name: "Threshold", type: "number", values: [80] },
      ],
    },
  ];
  const out = run(frames, "configFromData", {
    configRefId: "C",
    mappings: [{ fieldName: "Unit", handlerKey: "unit" }],
  });
  assert.equal(out.length, 2);
  const f = out[0].fields[1];
  assert.equal(f.config!.max, 100);
  assert.equal(f.config!.unit, "percent");
  assert.equal(f.config!.thresholds.steps[1].value, 80);
});

test("convert field type", () => {
  const frames: Frame[] = [
    {
      fields: [
        { name: "t", type: "string", values: ["2024-01-01T00:00:00Z", null] },
        { name: "n", type: "string", values: ["1.5", "x"] },
      ],
    },
  ];
  const [out] = run(frames, "convertFieldType", {
    conversions: [
      { targetField: "t", destinationType: "time" },
      { targetField: "n", destinationType: "number" },
    ],
  });
  assert.equal(out.fields[0].type, "time");
  assert.equal(out.fields[0].values[0], Date.UTC(2024, 0, 1));
  assert.deepEqual(out.fields[1].values, [1.5, null]);
});

test("extract fields: json, kvp, regex", () => {
  const [j] = run(table(), "extractFields", { source: "msg", format: "json" });
  assert.deepEqual(col(j, "k"), [1, null, null, null]);
  const [k] = run(table(), "extractFields", { source: "msg", format: "kvp" });
  assert.deepEqual(col(k, "s")![1], "y z");
  const [r] = run(table(), "extractFields", {
    source: "host",
    format: "regexp",
    regExp: "/(?<letter>[a-z])/",
    replace: true,
  });
  assert.deepEqual(col(r, "letter"), ["a", "b", "a", "c"]);
  assert.equal(r.fields.length, 1);
});

test("filter by name, value and query", () => {
  const [byName] = run(table(), "filterFieldsByName", {
    include: { names: ["host", "cpu"] },
  });
  assert.deepEqual(
    byName.fields.map((f) => f.name),
    ["host", "cpu"],
  );
  const [byPattern] = run(table(), "filterFieldsByName", {
    exclude: { pattern: "^m" },
  });
  assert.deepEqual(
    byPattern.fields.map((f) => f.name),
    ["host", "cpu"],
  );
  const [vals] = run(table(), "filterByValue", {
    type: "include",
    match: "any",
    filters: [
      { fieldName: "cpu", config: { id: "greater", options: { value: 15 } } },
    ],
  });
  assert.deepEqual(col(vals, "host"), ["b", "a", "c"]);
  const [ex] = run(table(), "filterByValue", {
    type: "exclude",
    match: "all",
    filters: [
      { fieldName: "host", config: { id: "equal", options: { value: "a" } } },
    ],
  });
  assert.deepEqual(col(ex, "host"), ["b", "c"]);
  const q = run(ts(), "filterByRefId", { include: "B" });
  assert.deepEqual(
    q.map((f) => f.refId),
    ["B"],
  );
});

test("format time", () => {
  assert.equal(
    formatDate(
      Date.UTC(2024, 1, 3, 4, 5, 6),
      "YYYY-MM-DD HH:mm:ss [UTC] ddd",
      "utc",
    ),
    "2024-02-03 04:05:06 UTC Sat",
  );
  const [f] = run(ts(), "formatTime", {
    timeField: "Time",
    outputFormat: "HH:mm:ss",
    timezone: "utc",
  });
  assert.deepEqual(f.fields[0].values, ["00:00:01", "00:00:02", "00:00:03"]);
});

test("group by", () => {
  const [g] = run(table(), "groupBy", {
    fields: {
      host: { operation: "groupby" },
      cpu: { operation: "aggregate", aggregations: ["sum", "count"] },
    },
  });
  assert.deepEqual(col(g, "host"), ["a", "b", "c"]);
  assert.deepEqual(col(g, "cpu (sum)"), [40, 20, 40]);
  assert.deepEqual(col(g, "cpu (count)"), [2, 1, 1]);
});

test("grouping to matrix", () => {
  const frames: Frame[] = [
    {
      fields: [
        { name: "row", type: "string", values: ["r1", "r1", "r2"] },
        { name: "col", type: "string", values: ["c1", "c2", "c1"] },
        { name: "v", type: "number", values: [1, 2, 3] },
      ],
    },
  ];
  const [m] = run(frames, "groupingToMatrix", {
    rowField: "row",
    columnField: "col",
    valueField: "v",
    emptyValue: "zero",
  });
  assert.equal(m.fields[0].name, "row\\col");
  assert.deepEqual(col(m, "c1"), [1, 3]);
  assert.deepEqual(col(m, "c2"), [2, 0]);
});

test("histogram", () => {
  const frames: Frame[] = [
    { fields: [{ name: "v", type: "number", values: [1, 2, 2, 3, 9] }] },
  ];
  const [h] = run(frames, "histogram", { bucketSize: 2 });
  assert.deepEqual(col(h, "xMin"), [0, 2, 4, 6, 8]);
  assert.deepEqual(h.fields[2].values, [1, 3, 0, 0, 1]);
});

test("join by field: outer, inner, outer tabular", () => {
  const a: Frame = {
    fields: [
      { name: "id", type: "string", values: ["x", "y"] },
      { name: "a", type: "number", values: [1, 2] },
    ],
  };
  const b: Frame = {
    fields: [
      { name: "id", type: "string", values: ["y", "z", "y"] },
      { name: "b", type: "number", values: [20, 30, 21] },
    ],
  };
  const [o] = run([a, b], "joinByField", { byField: "id", mode: "outer" });
  assert.deepEqual(col(o, "id"), ["x", "y", "z"]);
  assert.deepEqual(o.fields[2].values, [null, 20, 30]);
  const [i] = run([a, b], "joinByField", { byField: "id", mode: "inner" });
  assert.deepEqual(col(i, "id"), ["y"]);
  const [t] = run([a, b], "joinByField", {
    byField: "id",
    mode: "outerTabular",
  });
  assert.deepEqual(col(t, "id"), ["x", "y", "y", "z"]);
  assert.deepEqual(t.fields[2].values, [null, 20, 21, 30]);
  // Old id.
  assert.equal(
    applyTransformations(
      [a, b],
      [{ id: "seriesToColumns", options: { byField: "id" } }],
    ).frames.length,
    1,
  );
});

test("labels to fields", () => {
  const out = run(ts(), "labelsToFields", {});
  assert.deepEqual(
    out[0].fields.map((f) => f.name),
    ["Time", "host", "dc", "Value"],
  );
  assert.deepEqual(col(out[0], "host"), ["x", "x", "x"]);
  const named = run(ts(), "labelsToFields", { valueLabel: "host" });
  assert.equal(named[1].fields[named[1].fields.length - 1].name, "y");
  const rows = run(ts(), "labelsToFields", { mode: "rows" });
  assert.deepEqual(col(rows[0], "label"), ["host", "dc"]);
});

test("limit", () => {
  const [l] = run(table(), "limit", { limitField: 2 });
  assert.deepEqual(col(l, "cpu"), [10, 20]);
});

test("merge", () => {
  const out = run(ts(), "merge", {});
  assert.equal(out.length, 1);
  assert.deepEqual(
    out[0].fields.map((f) => f.name),
    ["Time", "host", "dc", "Value"],
  );
  assert.equal(out[0].fields[0].values.length, 6);
});

test("organize fields", () => {
  const [o] = run(table(), "organize", {
    excludeByName: { msg: true },
    indexByName: { mem: 0, host: 1, cpu: 2 },
    renameByName: { cpu: "CPU" },
  });
  assert.deepEqual(
    o.fields.map((f) => f.name),
    ["mem", "host", "cpu"],
  );
  assert.equal(o.fields[2].config!.displayName, "CPU");
});

test("partition by values", () => {
  const out = run(table(), "partitionByValues", { fields: ["host"] });
  assert.equal(out.length, 3);
  assert.equal(out[0].name, "a");
  assert.deepEqual(col(out[0], "cpu"), [10, 30]);
  assert.equal(out[0].fields[0].labels!.host, "a");
});

test("reduce: series to rows and reduce fields", () => {
  const [r] = run(ts(), "reduce", { reducers: ["max", "mean"] });
  assert.deepEqual(col(r, "Field"), [
    'a{host="x", dc="eu"}',
    'b{host="y", dc="eu"}',
  ]);
  assert.deepEqual(col(r, "Max"), [3, 20]);
  const [l] = run(ts(), "reduce", { reducers: ["last"], labelsToFields: true });
  assert.deepEqual(col(l, "host"), ["x", "y"]);
  const f = run(ts(), "reduce", { reducers: ["sum"], mode: "reduceFields" });
  assert.deepEqual(
    f[0].fields.map((x) => x.values),
    [[6]],
  );
});

test("rename by regex", () => {
  const [r] = run(table(), "renameByRegex", {
    regex: "^(c)pu$",
    renamePattern: "$1PU!",
  });
  assert.equal(fieldDisplayName(r.fields[1], r), "cPU!");
});

test("rows to fields", () => {
  const frames: Frame[] = [
    {
      fields: [
        { name: "name", type: "string", values: ["temp", "hum"] },
        { name: "value", type: "number", values: [21, 40] },
        { name: "unit", type: "string", values: ["celsius", "humidity"] },
      ],
    },
  ];
  const [r] = run(frames, "rowsToFields", {});
  assert.deepEqual(
    r.fields.map((f) => f.name),
    ["temp", "hum"],
  );
  assert.equal(r.fields[0].config!.unit, "celsius");
  assert.deepEqual(r.fields[1].values, [40]);
});

test("series to rows", () => {
  const [r] = run(ts(), "seriesToRows", {});
  assert.deepEqual(
    r.fields.map((f) => f.name),
    ["Time", "Metric", "Value"],
  );
  assert.equal(r.fields[0].values[0], 3000);
  assert.equal(r.fields[0].values.length, 6);
});

test("sort by", () => {
  const [s] = run(table(), "sortBy", { sort: [{ field: "cpu", desc: true }] });
  assert.deepEqual(col(s, "cpu"), [40, 30, 20, 10]);
});

test("time series to table", () => {
  const same = ts().map((f) => ({ ...f, refId: "A" }));
  const [t] = run(same, "timeSeriesTable", { A: { stat: "max" } });
  assert.deepEqual(col(t, "host"), ["x", "y"]);
  assert.equal(t.fields.find((f) => f.name === "Trend #A")!.values.length, 2);
  assert.deepEqual(col(t, "Max #A"), [3, 20]);
  assert.equal(run(ts(), "timeSeriesTable", {}).length, 2);
});

test("format string", () => {
  const [u] = run(table(), "formatString", {
    stringField: "host",
    outputFormat: "Upper Case",
  });
  assert.deepEqual(col(u, "host"), ["A", "B", "A", "C"]);
  const frames: Frame[] = [
    { fields: [{ name: "s", type: "string", values: ["hello big world"] }] },
  ];
  assert.deepEqual(
    run(frames, "formatString", { outputFormat: "Camel Case" })[0].fields[0]
      .values,
    ["helloBigWorld"],
  );
  assert.deepEqual(
    run(frames, "formatString", {
      outputFormat: "Substring",
      substringStart: 6,
      substringEnd: 9,
    })[0].fields[0].values,
    ["big"],
  );
});

test("disabled steps, filters and unknown ids", () => {
  const r = applyTransformations(table(), [
    { id: "limit", options: { limitField: 1 }, disabled: true },
    { id: "spatial", options: {} },
  ]);
  assert.equal(r.frames[0].fields[0].values.length, 4);
  assert.equal(r.notices.length, 1);
  const f = applyTransformations(ts(), [
    {
      id: "limit",
      options: { limitField: 1 },
      filter: { id: "byRefId", options: "A" },
    },
  ]);
  assert.equal(
    f.frames.find((x) => x.refId === "A")!.fields[0].values.length,
    1,
  );
  assert.equal(
    f.frames.find((x) => x.refId === "B")!.fields[0].values.length,
    3,
  );
});
