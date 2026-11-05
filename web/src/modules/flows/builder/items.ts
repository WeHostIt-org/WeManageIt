// Items are what graph nodes pass along: { json, binary?, pairedItem? }.
// These helpers turn a list of them into the schema tree, table and
// expressions node details shows.

export type Item = {
  json?: Record<string, unknown>;
  binary?: Record<string, unknown>;
  pairedItem?: unknown;
};

// FieldNode is one field in the schema tree.
export type FieldNode = {
  key: string;
  // path is for display: stack.name, lines[0].sku.
  path: string;
  // access reads the field after a base: .stack.name, ["odd key"].
  access: string;
  type: string;
  depth: number;
  // value is the item's own value, for the item the tree shows.
  value?: unknown;
};

const MAX_ITEMS = 20;
const MAX_DEPTH = 6;
const MAX_FIELDS = 500;
const identifier = /^[A-Za-z_$][A-Za-z0-9_$]*$/;

export function typeOf(v: unknown): string {
  if (v === null || v === undefined) return "null";
  if (Array.isArray(v)) return "array";
  return typeof v === "object" ? "object" : typeof v;
}

export const accessor = (key: string) =>
  identifier.test(key) ? "." + key : "[" + JSON.stringify(key) + "]";

// schema merges the fields of the first items' JSON into one tree, in the
// order fields first appear; arrays show their first element. Values are
// taken from item index.
export function schema(items: Item[], index = 0): FieldNode[] {
  const out: FieldNode[] = [];
  const seen = new Map<string, FieldNode>();
  const at = items[index]?.json;
  const walk = (
    v: unknown,
    own: unknown,
    path: string,
    access: string,
    depth: number,
    key: string,
    hasOwn: boolean,
  ) => {
    if (out.length >= MAX_FIELDS) return;
    if (path) {
      const known = seen.get(path);
      if (!known) {
        const f: FieldNode = { key, path, access, type: typeOf(v), depth };
        if (hasOwn) f.value = own;
        seen.set(path, f);
        out.push(f);
      } else {
        if (known.type === "null" && v !== null && v !== undefined)
          known.type = typeOf(v);
        if (hasOwn && !("value" in known)) known.value = own;
      }
    }
    if (depth >= MAX_DEPTH) return;
    if (Array.isArray(v)) {
      if (v.length > 0) {
        const o = Array.isArray(own) ? own : undefined;
        walk(
          v[0],
          o?.[0],
          path + "[0]",
          access + "[0]",
          depth + 1,
          "[0]",
          !!o && o.length > 0,
        );
      }
    } else if (v && typeof v === "object") {
      const o =
        own && typeof own === "object" && !Array.isArray(own)
          ? (own as Record<string, unknown>)
          : undefined;
      for (const [k, child] of Object.entries(v as Record<string, unknown>)) {
        walk(
          child,
          o?.[k],
          path ? path + "." + k : k,
          access + accessor(k),
          depth + 1,
          k,
          !!o && k in o,
        );
      }
    }
  };
  // The shown item first, so its fields keep their order.
  const order = [index, ...items.keys()].filter(
    (i, n, all) => i < items.length && all.indexOf(i) === n,
  );
  for (const i of order.slice(0, MAX_ITEMS)) {
    walk(items[i]?.json ?? {}, at, "", "", 0, "", at !== undefined);
  }
  return out.map((f) => ({ ...f, depth: f.depth - 1 }));
}

// columns are the dotted leaf paths of the items' JSON, for the table.
export function columns(
  items: Item[],
  max = 12,
): {
  shown: FieldNode[];
  more: number;
} {
  // Objects show through their fields; lists show as one JSON cell.
  const all = schema(items);
  const top = all.filter(
    (f) =>
      !f.path.includes("[") &&
      (f.type !== "object" ||
        !all.some((g) => g.path.startsWith(f.path + "."))),
  );
  return { shown: top.slice(0, max), more: Math.max(0, top.length - max) };
}

// valueAt reads a field's value from one item's JSON by its access path.
export function valueAt(json: unknown, access: string): unknown {
  const parts = access.match(
    /\.[A-Za-z_$][A-Za-z0-9_$]*|\[(?:\d+|"(?:[^"\\]|\\.)*")\]/g,
  );
  let v: unknown = json;
  for (const p of parts ?? []) {
    if (v === null || v === undefined) return undefined;
    const key = p.startsWith(".")
      ? p.slice(1)
      : p.startsWith('["')
        ? (JSON.parse(p.slice(1, -1)) as string)
        : Number(p.slice(1, -1));
    v = (v as Record<string | number, unknown>)[key];
  }
  return v;
}

// fieldExpression is what dropping a field writes: from the node's main
// input, $json…; from an earlier node, $("Name").item.json….
export function fieldExpression(access: string, source?: string): string {
  const base =
    source === undefined
      ? "$json"
      : "$(" + JSON.stringify(source) + ").item.json";
  return base + access;
}

export const template = (expr: string) => "{{ " + expr + " }}";

// insertAt puts text into value at the caret (or over the selection)
// and gives the caret's new place.
export function insertAt(
  value: string,
  text: string,
  start = value.length,
  end = start,
): { value: string; caret: number } {
  const s = Math.max(0, Math.min(start, value.length));
  const e = Math.max(s, Math.min(end, value.length));
  return {
    value: value.slice(0, s) + text + value.slice(e),
    caret: s + text.length,
  };
}

// isExpression is whether a parameter value is a template.
export const isExpression = (v: unknown) =>
  typeof v === "string" && v.includes("{{");

// fixedToExpression starts an expression from a fixed value.
export function fixedToExpression(v: unknown): string {
  if (v === undefined || v === null || v === "") return "";
  if (typeof v === "string") return v;
  return template(JSON.stringify(v));
}

// preview shows a value in one line.
export function preview(v: unknown, max = 80): string {
  const s =
    typeof v === "string"
      ? JSON.stringify(v)
      : (JSON.stringify(v) ?? "undefined");
  return s.length > max ? s.slice(0, max - 1) + "…" : s;
}

// checkPinned parses pinned data typed as JSON: a list of items, each an
// object; plain objects are wrapped as { json }.
export function checkPinned(
  text: string,
  limit: number,
): { items: Item[] } | { error: string } {
  let v: unknown;
  try {
    v = JSON.parse(text);
  } catch {
    return { error: "This is not valid JSON." };
  }
  if (!Array.isArray(v)) return { error: "Pinned data is a list of items." };
  if (v.length > limit) return { error: `Pin at most ${limit} items.` };
  const items: Item[] = [];
  for (const [i, x] of v.entries()) {
    if (!x || typeof x !== "object" || Array.isArray(x))
      return { error: `Item ${i + 1} is not an object.` };
    const o = x as Record<string, unknown>;
    if (
      "json" in o &&
      o.json &&
      typeof o.json === "object" &&
      !Array.isArray(o.json)
    )
      items.push(o as Item);
    else items.push({ json: o });
  }
  return { items };
}

// A file reference in an item's binary, as the binary data store gives it.
export type FileRef = {
  id: string;
  mimeType: string;
  fileName: string;
  size: number;
};

// ItemFile is one file of the items: the item it is on and its name there.
export type ItemFile = { item: number; name: string; ref: FileRef };

const isRef = (v: unknown): v is FileRef =>
  !!v &&
  typeof v === "object" &&
  typeof (v as FileRef).id === "string" &&
  typeof (v as FileRef).size === "number";

// filesOf lists the items' files, item by item, in each item's order.
export function filesOf(items: Item[]): ItemFile[] {
  const out: ItemFile[] = [];
  items.forEach((it, item) => {
    for (const [name, ref] of Object.entries(it.binary ?? {}))
      if (isRef(ref)) out.push({ item, name, ref });
  });
  return out;
}

// previewKind is how a file can be previewed, as Core serves it with
// ?inline=1 (binhttp.go): SVG and HTML are text, never rendered.
export type PreviewKind = "image" | "pdf" | "audio" | "video" | "text" | "";
const imageTypes = ["image/png", "image/jpeg", "image/gif", "image/webp"];
const textTypes = [
  "application/json",
  "application/xml",
  "application/x-ndjson",
  "application/yaml",
  "application/x-yaml",
  "application/javascript",
  "application/sql",
  "image/svg+xml",
];
export function previewKind(mimeType: string): PreviewKind {
  const t = mimeType.toLowerCase().split(";")[0].trim();
  if (t === "application/pdf") return "pdf";
  if (imageTypes.includes(t)) return "image";
  if (t.startsWith("audio/")) return "audio";
  if (t.startsWith("video/")) return "video";
  if (
    t.startsWith("text/") ||
    textTypes.includes(t) ||
    t.endsWith("+json") ||
    t.endsWith("+xml")
  )
    return "text";
  return "";
}

// fileURL is where Core serves a file: a run's, or a Flow's pinned one.
export function fileURL(
  ref: FileRef,
  at: { job?: string; flowId?: string },
  inline = false,
): string {
  const base = at.job
    ? `/api/flow-runs/${encodeURIComponent(at.job)}/files/`
    : `/api/flows/${encodeURIComponent(at.flowId ?? "")}/pinned-files/`;
  return base + encodeURIComponent(ref.id) + (inline ? "?inline=1" : "");
}

// delimitedRows reads CSV or TSV text into rows, up to limit rows; quoted
// fields may hold delimiters, doubled quotes and line breaks.
export function delimitedRows(
  text: string,
  delimiter: string,
  limit: number,
): string[][] {
  const rows: string[][] = [];
  let row: string[] = [];
  let field = "";
  let quoted = false;
  for (let i = 0; i < text.length && rows.length < limit; i++) {
    const c = text[i];
    if (quoted) {
      if (c === '"' && text[i + 1] === '"') {
        field += '"';
        i++;
      } else if (c === '"') quoted = false;
      else field += c;
    } else if (c === '"' && field === "") quoted = true;
    else if (c === delimiter) {
      row.push(field);
      field = "";
    } else if (c === "\n" || c === "\r") {
      if (c === "\r" && text[i + 1] === "\n") i++;
      row.push(field);
      rows.push(row);
      row = [];
      field = "";
    } else field += c;
  }
  if ((field !== "" || row.length) && rows.length < limit) {
    row.push(field);
    rows.push(row);
  }
  return rows;
}
