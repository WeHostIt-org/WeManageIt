// Decodes query results sent as Apache Arrow (design §10.6, decision 9).
//
// The server's "wmi-frames" container (internal/telemetry/arrowipc):
//
//   header: "WMIF" | version byte 1 | 3 reserved zero bytes   (8 bytes)
//   frame*: uint32 LE stream length | uint32 reserved | Arrow IPC stream
//
// Each stream is one frame. Schema custom_metadata carries name, refId and
// meta (JSON); field custom_metadata carries name, type, labels (JSON) and
// config (JSON). "other" columns are Utf8 holding JSON. Time columns are
// Timestamp(ms, UTC).
//
// For a batch response, each frame's meta.custom is an envelope
// {panel, refId, status, error, from, to, inner}; decodeResponse rebuilds
// {results, panels} from it and restores meta.custom = inner. An error or
// empty result arrives as a frame with no fields.
import { tableFromIPC } from "apache-arrow";
import {
  normalizeFrames,
  type Field,
  type FieldType,
  type Frame,
  type QueryResponse,
  type QueryResult,
} from "./frames";

export const WMIF_MAGIC = 0x574d4946; // "WMIF", big endian
export const WMIF_VERSION = 1;

export const isWmif = (buf: Uint8Array) =>
  buf.byteLength >= 8 &&
  new DataView(buf.buffer, buf.byteOffset, buf.byteLength).getUint32(
    0,
    false,
  ) === WMIF_MAGIC;

// splitWmif returns one Arrow IPC stream per frame. It is pure, so the
// container format is testable without Arrow.
export function splitWmif(input: ArrayBuffer | Uint8Array): Uint8Array[] {
  const buf = input instanceof Uint8Array ? input : new Uint8Array(input);
  if (!isWmif(buf)) throw new Error("Not a wmi-frames container");
  if (buf[4] !== WMIF_VERSION)
    throw new Error(`Unsupported wmi-frames version ${buf[4]}`);
  const dv = new DataView(buf.buffer, buf.byteOffset, buf.byteLength);
  const out: Uint8Array[] = [];
  for (let p = 8; p < buf.byteLength;) {
    if (p + 8 > buf.byteLength) throw new Error("Truncated wmi-frames header");
    const n = dv.getUint32(p, true);
    p += 8;
    if (p + n > buf.byteLength) throw new Error("Truncated wmi-frames stream");
    out.push(buf.subarray(p, p + n));
    p += n;
  }
  return out;
}

// buildWmif wraps Arrow IPC streams in a container (used by tests and by
// snapshots built in the browser). Arrow streams are multiples of 8 bytes,
// so every stream stays 8-byte aligned.
export function buildWmif(streams: Uint8Array[]): Uint8Array {
  let size = 8;
  for (const s of streams) size += 8 + s.byteLength;
  const out = new Uint8Array(size);
  const dv = new DataView(out.buffer);
  dv.setUint32(0, WMIF_MAGIC, false);
  out[4] = WMIF_VERSION;
  let p = 8;
  for (const s of streams) {
    dv.setUint32(p, s.byteLength, true);
    p += 8;
    out.set(s, p);
    p += s.byteLength;
  }
  return out;
}

const parseJSON = (s: string | null | undefined): any => {
  if (s === null || s === undefined || s === "") return undefined;
  try {
    return JSON.parse(s);
  } catch {
    return undefined;
  }
};

const FIELD_TYPES = new Set(["time", "number", "string", "boolean", "other"]);

// Arrow timestamp units to milliseconds.
const unitToMs = [1000, 1, 1e-3, 1e-6];

function arrowFieldType(t: any): FieldType {
  // typeId: 2 Int, 3 Float, 5 Utf8, 6 Bool, 10 Timestamp, 8 Date
  switch (t?.typeId) {
    case 2:
    case 3:
    case 7:
      return "number";
    case 6:
      return "boolean";
    case 8:
    case 10:
      return "time";
    case 5:
      return "string";
  }
  return "other";
}

// timeValues reads a timestamp column from its raw int64 chunks, so values
// beyond ±2^53 (which vector.get rejects) still decode.
function timeValues(
  vector: any,
  rows: number,
  unit: number,
): (number | null)[] {
  const out: (number | null)[] = new Array(rows).fill(null);
  const scale = unitToMs[unit] ?? 1;
  let r = 0;
  for (const data of vector.data ?? []) {
    const vals = data.values;
    for (let i = 0; i < data.length && r < rows; i++, r++) {
      if (!vector.isValid(r)) continue;
      const raw = vals[i];
      out[r] =
        typeof raw === "bigint" ? Number(raw) * scale : Number(raw) * scale;
    }
  }
  return out;
}

// decodeStream decodes one Arrow IPC stream to a frame.
export function decodeStream(bytes: Uint8Array): Frame {
  const table = tableFromIPC(bytes);
  const md = table.schema.metadata;
  const rows = table.numRows;
  const fields: Field[] = table.schema.fields.map((f: any, i: number) => {
    const fm: Map<string, string> = f.metadata ?? new Map();
    const declared = fm.get("type");
    const type: FieldType =
      declared && FIELD_TYPES.has(declared)
        ? (declared as FieldType)
        : arrowFieldType(f.type);
    const vector: any = table.getChildAt(i);
    let values: any[];
    if (!vector) values = new Array(rows).fill(null);
    else if (f.type?.typeId === 10)
      values = timeValues(vector, rows, f.type.unit ?? 1);
    else {
      values = new Array(rows);
      for (let r = 0; r < rows; r++) {
        let v: any;
        try {
          v = vector.get(r);
        } catch {
          v = null;
        }
        if (v === null || v === undefined) values[r] = null;
        else if (type === "other")
          values[r] = typeof v === "string" ? (parseJSON(v) ?? v) : v;
        else if (typeof v === "bigint") values[r] = Number(v);
        else if (type === "time")
          values[r] = v instanceof Date ? v.getTime() : Number(v);
        else values[r] = v;
      }
    }
    const field: Field = { name: fm.get("name") ?? f.name, type, values };
    const labels = parseJSON(fm.get("labels"));
    if (labels && typeof labels === "object") field.labels = labels;
    const config = parseJSON(fm.get("config"));
    if (config && typeof config === "object") field.config = config;
    return field;
  });
  const frame: Frame = { meta: parseJSON(md.get("meta")) ?? {}, fields };
  const name = md.get("name");
  if (name) frame.name = name;
  const refId = md.get("refId");
  if (refId) frame.refId = refId;
  return frame;
}

// decodeArrow decodes a wmi-frames container into frames. A frame that
// fails to decode becomes an empty frame with an error notice rather than
// failing the rest.
export function decodeArrow(input: ArrayBuffer | Uint8Array): Frame[] {
  return splitWmif(input).map((bytes, i) => {
    try {
      return decodeStream(bytes);
    } catch (e) {
      return {
        meta: {
          notices: [
            {
              severity: "error" as const,
              text: `Frame ${i + 1} could not be read: ${(e as Error).message}`,
            },
          ],
        },
        fields: [],
      };
    }
  });
}

// envelopeToResponse rebuilds the JSON response shape from frames whose
// meta.custom carries the batch envelope. Frames without an envelope go
// to results under their refId.
export function envelopeToResponse(frames: Frame[]): QueryResponse {
  const results: Record<string, QueryResult> = {};
  const panels: NonNullable<QueryResponse["panels"]> = {};
  const slot = (env: any, refId: string): QueryResult => {
    let target: Record<string, QueryResult>;
    if (
      env &&
      env.panel !== undefined &&
      env.panel !== null &&
      env.panel !== ""
    ) {
      const id = String(env.panel);
      panels[id] ??= { results: {} };
      if (typeof env.from === "number") panels[id].from = env.from;
      if (typeof env.to === "number") panels[id].to = env.to;
      target = panels[id].results;
    } else target = results;
    target[refId] ??= { frames: [], error: "", status: 200 };
    return target[refId];
  };
  for (const f of frames) {
    const custom = f.meta?.custom;
    const env =
      custom &&
      typeof custom === "object" &&
      ("refId" in custom || "panel" in custom)
        ? custom
        : null;
    const refId = String(env?.refId ?? f.refId ?? "A");
    const r = slot(env, refId);
    if (env) {
      if (env.error) r.error = String(env.error);
      if (typeof env.status === "number") r.status = env.status;
    }
    if (!f.fields.length && env) continue; // the error or empty marker
    const meta = { ...(f.meta ?? {}) };
    if (env) {
      if (env.inner === undefined) delete meta.custom;
      else meta.custom = env.inner;
    }
    r.frames.push({ ...f, refId, meta });
  }
  const out: QueryResponse = { results };
  if (Object.keys(panels).length) out.panels = panels;
  return out;
}

// decodeResponse accepts a wmi-frames body, JSON text or a parsed JSON
// response, and returns the JSON response shape.
export function decodeResponse(
  body: ArrayBuffer | Uint8Array | string | any,
): QueryResponse {
  if (body instanceof ArrayBuffer || body instanceof Uint8Array) {
    const buf = body instanceof Uint8Array ? body : new Uint8Array(body);
    if (isWmif(buf)) return envelopeToResponse(decodeArrow(buf));
    body = new TextDecoder().decode(buf);
  }
  if (typeof body === "string") body = JSON.parse(body);
  return normalizeResponse(body);
}

// decodeFrames accepts a wmi-frames body or JSON frames (an array, or one
// response) and returns frames.
export function decodeFrames(
  body: ArrayBuffer | Uint8Array | string | any,
): Frame[] {
  if (body instanceof ArrayBuffer || body instanceof Uint8Array) {
    const buf = body instanceof Uint8Array ? body : new Uint8Array(body);
    if (isWmif(buf)) return decodeArrow(buf);
    body = new TextDecoder().decode(buf);
  }
  if (typeof body === "string") body = JSON.parse(body);
  if (Array.isArray(body)) return normalizeFrames(body);
  if (body && typeof body === "object" && Array.isArray(body.frames))
    return normalizeFrames(body.frames);
  const r = normalizeResponse(body);
  return Object.values(r.results ?? {}).flatMap((x) => x.frames);
}

function normalizeResult(r: any, refId: string): QueryResult {
  return {
    frames: normalizeFrames(r?.frames).map((f) => ({
      ...f,
      refId: f.refId ?? refId,
    })),
    error: typeof r?.error === "string" ? r.error : "",
    status: typeof r?.status === "number" ? r.status : 200,
  };
}

export function normalizeResponse(body: any): QueryResponse {
  const out: QueryResponse = { results: {} };
  if (!body || typeof body !== "object") return out;
  for (const [k, v] of Object.entries(body.results ?? {}))
    out.results![k] = normalizeResult(v, k);
  if (body.panels && typeof body.panels === "object") {
    out.panels = {};
    for (const [id, p] of Object.entries<any>(body.panels)) {
      const results: Record<string, QueryResult> = {};
      for (const [k, v] of Object.entries(p?.results ?? {}))
        results[k] = normalizeResult(v, k);
      out.panels[id] = { results, from: p?.from, to: p?.to };
    }
  }
  return out;
}
