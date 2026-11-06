// Flame graph layout, without React or the DOM, so it is unit tested: the
// API's depth-first nodes (Grafana's nested-set rows) become boxes with an
// x offset and width as fractions of the root, plus the helpers the viewer
// needs (zoom, search, top functions, package colours, diff shares and
// value formatting by profile unit).
import type { Frame } from "../lib/frames";
import { formatValue } from "../lib/units";

export type FlameNode = {
  level: number;
  label: string;
  total: number;
  self: number;
  // Comparison side of a diff; total and self are then the baseline.
  totalRight?: number;
  selfRight?: number;
};

export type FlameData = {
  nodes: FlameNode[];
  total: number;
  totalRight?: number;
  unit: string;
};

export type Box = FlameNode & {
  index: number;
  parent: number; // -1 for a root
  x: number; // 0..1 of the root's width
  w: number;
  children: number[];
};

export type Layout = {
  boxes: Box[];
  // byLevel lists box indexes per level, left to right.
  byLevel: number[][];
  levels: number;
  diff: boolean;
  total: number;
  totalRight: number;
  unit: string;
};

// weight is what a box's width stands for: the baseline and comparison
// together for a diff, so both sides' stacks have room.
const weight = (n: FlameNode, diff: boolean) =>
  n.total + (diff ? (n.totalRight ?? 0) : 0);

// layout places the nodes: each child starts where its previous sibling
// ended, the first at its parent's start (what is left over is self).
export function layout(data: FlameData): Layout {
  const diff = data.nodes.some((n) => n.totalRight !== undefined);
  const boxes: Box[] = [];
  const byLevel: number[][] = [];
  const stack: { index: number; next: number }[] = [];
  let rootNext = 0;
  let sum = 0;
  for (const n of data.nodes) if (n.level === 0) sum += weight(n, diff);
  const scale = sum > 0 ? 1 / sum : 0;
  data.nodes.forEach((n, i) => {
    // A malformed level (a jump of more than one) hangs off the deepest box.
    const level = Math.max(0, Math.min(n.level, stack.length));
    stack.length = level;
    const parent = level > 0 ? stack[level - 1] : null;
    const x = parent ? parent.next : rootNext;
    const w = weight(n, diff) * scale;
    if (parent) parent.next += w;
    else rootNext += w;
    const box: Box = {
      ...n,
      level,
      index: i,
      parent: parent ? parent.index : -1,
      x,
      w,
      children: [],
    };
    boxes.push(box);
    if (parent) boxes[parent.index].children.push(i);
    (byLevel[level] ??= []).push(i);
    stack.push({ index: i, next: x });
  });
  const total =
    data.total ||
    boxes.filter((b) => b.level === 0).reduce((s, b) => s + b.total, 0);
  const totalRight =
    data.totalRight ??
    boxes
      .filter((b) => b.level === 0)
      .reduce((s, b) => s + (b.totalRight ?? 0), 0);
  return {
    boxes,
    byLevel,
    levels: byLevel.length,
    diff,
    total,
    totalRight,
    unit: data.unit,
  };
}

// ancestors lists a box's ancestors, the root first.
export function ancestors(l: Layout, index: number): number[] {
  const out: number[] = [];
  for (let p = l.boxes[index]?.parent ?? -1; p >= 0; p = l.boxes[p].parent)
    out.unshift(p);
  return out;
}

// pathOf is the labels from the root to a box; zoom is kept as a path so
// it survives new data with the same stack.
export const pathOf = (l: Layout, index: number) =>
  [...ancestors(l, index), index].map((i) => l.boxes[i].label);

// findPath finds the box a path names, or -1.
export function findPath(l: Layout, path: string[]): number {
  if (!path.length) return -1;
  let found =
    (l.byLevel[0] ?? []).find((i) => l.boxes[i].label === path[0]) ?? -1;
  for (let d = 1; d < path.length && found >= 0; d++)
    found =
      l.boxes[found].children.find((c) => l.boxes[c].label === path[d]) ?? -1;
  return found;
}

export type View = { x: number; w: number; level: number; focus: number };

// viewOf is the window a zoom shows: the focused box fills the width, its
// ancestors stay drawn above it at full width.
export function viewOf(l: Layout, focus: number): View {
  const b = focus >= 0 ? l.boxes[focus] : undefined;
  if (!b || b.w <= 0) return { x: 0, w: 1, level: 0, focus: -1 };
  return { x: b.x, w: b.w, level: b.level, focus };
}

// placeIn says where a box is drawn in a view, as fractions of the
// width, or null when it is outside it.
export function placeIn(
  l: Layout,
  v: View,
  index: number,
): { x: number; w: number } | null {
  const b = l.boxes[index];
  if (v.focus >= 0 && b.level < v.level) {
    // Above the focus only its ancestors show, across the whole width.
    return ancestors(l, v.focus).includes(index) ? { x: 0, w: 1 } : null;
  }
  const x = (b.x - v.x) / v.w;
  const w = b.w / v.w;
  if (x >= 1 || x + w <= 0) return null;
  return { x, w };
}

// boxAt finds the box drawn at a level and horizontal fraction of a view.
export function boxAt(l: Layout, v: View, level: number, fx: number): number {
  const row = l.byLevel[level];
  if (!row) return -1;
  if (v.focus >= 0 && level < v.level) {
    const a = ancestors(l, v.focus);
    return a[level] ?? -1;
  }
  const gx = v.x + fx * v.w;
  // Boxes of a level are in x order: binary search the last one starting
  // at or before gx.
  let lo = 0,
    hi = row.length - 1,
    hit = -1;
  while (lo <= hi) {
    const mid = (lo + hi) >> 1;
    if (l.boxes[row[mid]].x <= gx) {
      hit = mid;
      lo = mid + 1;
    } else hi = mid - 1;
  }
  if (hit < 0) return -1;
  const b = l.boxes[row[hit]];
  return gx < b.x + b.w ? row[hit] : -1;
}

// matching lists the boxes whose label contains q (any case), with the
// value they cover counted once where matches nest.
export function matching(
  l: Layout,
  q: string,
  exact = false,
): { hits: Set<number>; total: number } {
  const hits = new Set<number>();
  const needle = q.trim().toLowerCase();
  if (!needle) return { hits, total: 0 };
  let total = 0;
  for (const b of l.boxes) {
    const label = b.label.toLowerCase();
    if (exact ? label !== needle : !label.includes(needle)) continue;
    hits.add(b.index);
    if (!ancestors(l, b.index).some((a) => hits.has(a))) total += b.total;
  }
  return { hits, total };
}

export type TopRow = {
  label: string;
  self: number;
  total: number;
  selfRight: number;
  totalRight: number;
};

// topFunctions sums self and total per function. A function that calls
// itself (recursion) counts its total once, at the outermost call.
export function topFunctions(l: Layout): TopRow[] {
  const rows = new Map<string, TopRow>();
  const walk = (i: number, open: Map<string, number>) => {
    const b = l.boxes[i];
    let r = rows.get(b.label);
    if (!r)
      rows.set(
        b.label,
        (r = {
          label: b.label,
          self: 0,
          total: 0,
          selfRight: 0,
          totalRight: 0,
        }),
      );
    r.self += b.self;
    r.selfRight += b.selfRight ?? 0;
    const outer = !open.get(b.label);
    if (outer) {
      r.total += b.total;
      r.totalRight += b.totalRight ?? 0;
    }
    open.set(b.label, (open.get(b.label) ?? 0) + 1);
    for (const c of b.children) walk(c, open);
    open.set(b.label, open.get(b.label)! - 1);
  };
  // Stacks are hundreds deep at most, so recursing is fine. The root
  // ("total") is not a function: start below it.
  for (const r of l.byLevel[0] ?? []) {
    if (l.boxes[r].label === "total")
      l.boxes[r].children.forEach((c) => walk(c, new Map()));
    else walk(r, new Map());
  }
  return [...rows.values()];
}

// packageOf reads the package part of a function name: Go's
// "net/http.(*conn).serve" is "net/http", "runtime.mallocgc" "runtime";
// Java style "com.example.Foo.bar" is "com.example" (up to the class).
export function packageOf(label: string): string {
  const slash = label.lastIndexOf("/");
  const head = label.slice(0, slash + 1);
  const parts = label.slice(slash + 1).split(".");
  if (parts.length < 2) return head + parts[0].split(":")[0];
  if (slash >= 0) return head + parts[0];
  const cls = parts.findIndex((p, i) => i > 0 && /^[A-Z(]/.test(p));
  return parts.slice(0, cls > 0 ? cls : 1).join(".");
}

// hash is FNV-1a: stable across sessions, so a package keeps its colour.
export function hash(s: string): number {
  let h = 0x811c9dc5;
  for (let i = 0; i < s.length; i++) {
    h ^= s.charCodeAt(i);
    h = Math.imul(h, 0x01000193);
  }
  return h >>> 0;
}

export const colourIndex = (label: string, buckets: number) =>
  hash(packageOf(label)) % buckets;

// shareChange is how much a box's share of all samples grew from the
// baseline to the comparison (−1..1): positive means more time in it.
export function shareChange(
  b: FlameNode,
  total: number,
  totalRight: number,
): number {
  const left = total > 0 ? b.total / total : 0;
  const right = totalRight > 0 ? (b.totalRight ?? 0) / totalRight : 0;
  return right - left;
}

// diffTone turns a share change into a direction and an intensity 0..1.
// Changes under a tenth of a percentage point read as unchanged; the rest
// scale against the largest change (square root, so small ones still
// show).
export function diffTone(
  change: number,
  maxChange: number,
): { sign: -1 | 0 | 1; strength: number } {
  if (!Number.isFinite(change) || Math.abs(change) < 0.001)
    return { sign: 0, strength: 0 };
  const m = Math.max(Math.abs(maxChange), Math.abs(change), 1e-9);
  return {
    sign: change > 0 ? 1 : -1,
    strength: Math.min(1, Math.sqrt(Math.abs(change) / m)),
  };
}

export function maxShareChange(l: Layout): number {
  let m = 0;
  for (const b of l.boxes)
    m = Math.max(m, Math.abs(shareChange(b, l.total, l.totalRight)));
  return m;
}

// unitId maps a profile unit to a value format: nanoseconds read as
// durations, bytes as sizes, counts as plain numbers.
export function unitId(unit: string): string {
  switch (unit) {
    case "nanoseconds":
    case "ns":
      return "ns";
    case "bytes":
      return "bytes";
    default:
      return "short";
  }
}

export const formatProfileValue = (v: number, unit: string) =>
  formatValue(
    v,
    unitId(unit),
    unitId(unit) === "short" && v < 1000 ? 0 : undefined,
  );

export const shareText = (part: number, whole: number) =>
  whole > 0
    ? `${((part / whole) * 100).toFixed(part / whole < 0.001 ? 3 : 2)}%`
    : "0%";

// fromFrame reads a flame graph data frame (fields level, value, self,
// label; Grafana's diff frames add valueRight and selfRight, where value
// is both sides together). Labels may be an enum: indexes into the
// field's config.type.enum.text.
export function fromFrame(frame: Frame): FlameData | null {
  const f = (n: string) => frame.fields.find((x) => x.name === n);
  const level = f("level"),
    value = f("value"),
    self = f("self"),
    label = f("label");
  if (!level || !value || !label) return null;
  const valueRight = f("valueRight"),
    selfRight = f("selfRight");
  const names: string[] | undefined = label.config?.type?.enum?.text;
  const n = level.values.length;
  const nodes: FlameNode[] = [];
  for (let i = 0; i < n; i++) {
    const raw = label.values[i];
    const name =
      names && typeof raw === "number"
        ? (names[raw] ?? String(raw))
        : String(raw ?? "");
    const total = Number(value.values[i] ?? 0);
    const node: FlameNode = {
      level: Number(level.values[i] ?? 0),
      label: name,
      total,
      self: Number(self?.values[i] ?? 0),
    };
    if (valueRight) {
      const tr = Number(valueRight.values[i] ?? 0);
      node.totalRight = tr;
      node.total = total - tr;
      node.selfRight = Number(selfRight?.values[i] ?? 0);
      node.self = node.self - node.selfRight;
    }
    nodes.push(node);
  }
  const unit = String(
    frame.meta?.custom?.unit ?? value.config?.unit ?? "short",
  );
  const roots = nodes.filter((x) => x.level === 0);
  const data: FlameData = {
    nodes,
    total: roots.reduce((s, x) => s + x.total, 0),
    unit,
  };
  if (valueRight)
    data.totalRight = roots.reduce((s, x) => s + (x.totalRight ?? 0), 0);
  return data;
}

// isFlameFrame recognises a flame graph frame from the profiles source.
export const isFlameFrame = (f: Frame) =>
  f.name === "flamegraph" ||
  f.meta?.preferredVisualisationType === "flamegraph" ||
  f.meta?.custom?.preferredVisual === "flamegraph" ||
  (f.meta as { preferredVisual?: string } | undefined)?.preferredVisual ===
    "flamegraph" ||
  (f.fields.some((x) => x.name === "level") &&
    f.fields.some((x) => x.name === "label") &&
    f.fields.some((x) => x.name === "self"));
