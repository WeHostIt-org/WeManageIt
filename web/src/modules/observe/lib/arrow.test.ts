import {
  Bool,
  Field as AField,
  Float64,
  RecordBatch,
  Schema,
  Table,
  TimestampMillisecond,
  Utf8,
  tableToIPC,
  vectorFromArray,
} from "apache-arrow";
import { assert, test } from "./testing";
import {
  buildWmif,
  decodeArrow,
  decodeFrames,
  decodeResponse,
  envelopeToResponse,
  splitWmif,
} from "./arrow";

type Col = {
  name: string;
  type: string;
  arrow: any;
  values: any[];
  labels?: object;
  config?: object;
};

function stream(cols: Col[], meta: Record<string, string>): Uint8Array {
  const vectors: Record<string, any> = {};
  for (const c of cols) vectors[c.name] = vectorFromArray(c.values, c.arrow);
  const plain = new Table(vectors);
  const fields = cols.map((c, i) => {
    const md = new Map<string, string>([
      ["name", c.name],
      ["type", c.type],
    ]);
    if (c.labels) md.set("labels", JSON.stringify(c.labels));
    if (c.config) md.set("config", JSON.stringify(c.config));
    return new AField(c.name, plain.schema.fields[i].type, true, md);
  });
  const schema = new Schema(fields, new Map(Object.entries(meta)));
  const table = new Table(
    schema,
    plain.batches.map((b) => new RecordBatch(schema, b.data)),
  );
  return tableToIPC(table, "stream");
}

const series = () =>
  stream(
    [
      {
        name: "Time",
        type: "time",
        arrow: new TimestampMillisecond(),
        values: [1700000000000, 1700000015000, null],
      },
      {
        name: "Value",
        type: "number",
        arrow: new Float64(),
        values: [1.5, null, 3],
        labels: { job: "api" },
        config: { unit: "reqps" },
      },
    ],
    {
      name: "http_requests_total",
      refId: "A",
      meta: JSON.stringify({
        type: "timeseries-multi",
        notices: [{ severity: "warning", text: "partial ⚠" }],
      }),
    },
  );

const logs = () =>
  stream(
    [
      {
        name: "timestamp",
        type: "time",
        arrow: new TimestampMillisecond(),
        values: [1700000000000],
      },
      { name: "body", type: "string", arrow: new Utf8(), values: ["hello"] },
      {
        name: "labels",
        type: "other",
        arrow: new Utf8(),
        values: [JSON.stringify({ user: "ana" })],
      },
      { name: "ok", type: "boolean", arrow: new Bool(), values: [true] },
    ],
    { refId: "B", meta: JSON.stringify({ type: "logs" }) },
  );

test("splits the container and decodes frames", () => {
  const buf = buildWmif([series(), logs()]);
  assert.equal(String.fromCharCode(...buf.subarray(0, 4)), "WMIF");
  assert.equal(buf[4], 1);
  const parts = splitWmif(buf);
  assert.equal(parts.length, 2);
  // Every stream starts on an 8-byte boundary.
  for (const p of parts) assert.equal(p.byteOffset % 8, 0);
  const frames = decodeArrow(buf);
  assert.equal(frames[0].name, "http_requests_total");
  assert.equal(frames[0].refId, "A");
  assert.equal(frames[0].meta!.type, "timeseries-multi");
  assert.equal(frames[0].meta!.notices![0].text, "partial ⚠");
  assert.deepEqual(frames[0].fields[0].values, [
    1700000000000,
    1700000015000,
    null,
  ]);
  assert.equal(frames[0].fields[0].type, "time");
  assert.deepEqual(frames[0].fields[1].values, [1.5, null, 3]);
  assert.deepEqual(frames[0].fields[1].labels, { job: "api" });
  assert.deepEqual(frames[0].fields[1].config, { unit: "reqps" });
  assert.equal(frames[1].fields[2].type, "other");
  assert.deepEqual(frames[1].fields[2].values[0], { user: "ana" });
  assert.equal(frames[1].fields[3].values[0], true);
});

test("rejects bad containers and survives a bad stream", () => {
  assert.throws(
    () => splitWmif(new Uint8Array([1, 2, 3, 4, 5, 6, 7, 8])),
    /Not a wmi-frames/,
  );
  const good = buildWmif([series()]);
  const truncated = good.subarray(0, good.byteLength - 4);
  assert.throws(() => splitWmif(truncated), /Truncated/);
  const junk = buildWmif([new Uint8Array(16).fill(7), series()]);
  const frames = decodeArrow(junk);
  assert.equal(frames.length, 2);
  assert.equal(frames[0].fields.length, 0);
  assert.equal(frames[0].meta!.notices![0].severity, "error");
  assert.equal(frames[1].refId, "A");
});

test("rebuilds the batch envelope", () => {
  const env = (custom: object, withFields = true) =>
    stream(
      withFields
        ? [{ name: "Value", type: "number", arrow: new Float64(), values: [1] }]
        : [],
      { refId: "A", meta: JSON.stringify({ type: "table", custom }) },
    );
  const buf = buildWmif([
    env({
      panel: "p1",
      refId: "A",
      status: 200,
      from: 1,
      to: 2,
      inner: { step: 15 },
    }),
    env({ panel: "p1", refId: "B", status: 403, error: "denied" }, false),
    env({ refId: "C", status: 200 }),
  ]);
  const r = decodeResponse(buf);
  assert.equal(r.panels!.p1.from, 1);
  assert.equal(r.panels!.p1.results.A.frames.length, 1);
  assert.deepEqual(r.panels!.p1.results.A.frames[0].meta!.custom, { step: 15 });
  assert.equal(r.panels!.p1.results.B.status, 403);
  assert.equal(r.panels!.p1.results.B.error, "denied");
  assert.equal(r.panels!.p1.results.B.frames.length, 0);
  assert.equal(r.results!.C.frames.length, 1);
  assert.equal(envelopeToResponse([]).results !== undefined, true);
});

test("accepts JSON frames and responses", () => {
  const json = {
    results: {
      A: { frames: [{ fields: [{ name: "v", values: [1, 2] }] }], status: 200 },
    },
  };
  const frames = decodeFrames(JSON.stringify(json));
  assert.equal(frames[0].fields[0].type, "number");
  assert.equal(frames[0].refId, "A");
  assert.equal(
    decodeFrames(
      new TextEncoder().encode(
        JSON.stringify([{ fields: [{ name: "s", values: ["x"] }] }]),
      ),
    )[0].fields[0].type,
    "string",
  );
  assert.equal(decodeResponse(json).results!.A.frames.length, 1);
});

// The Go writer's fixture, when the Arrow check folder is present.
test("decodes the server's fixture", async () => {
  const fs: any = await import("node:fs" as string).catch(() => null);
  if (!fs) return;
  const dir = "G:/wmi-tmp/observability/arrowcheck";
  if (!fs.existsSync(`${dir}/frames.wmif`)) return;
  const frames = decodeArrow(
    new Uint8Array(fs.readFileSync(`${dir}/frames.wmif`)),
  );
  const expect = JSON.parse(fs.readFileSync(`${dir}/expect.json`, "utf8"));
  assert.equal(frames.length, expect.length);
  assert.equal(frames[0].fields[0].values[0], 1700000000000);
  // Every int64 time decodes from the raw column, also beyond 2^53.
  expect[0].fields[0].values.forEach((w: any, r: number) =>
    assert.equal(
      frames[0].fields[0].values[r],
      w === null ? null : Number(BigInt(w.int64)),
    ),
  );
  assert.equal(frames[1].refId, "B");
  assert.equal(frames[1].fields[3].values[0].user, "ana");
  assert.equal(frames[0].fields[1].labels!.job, "api");
});
