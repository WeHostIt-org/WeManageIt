// Pure layout functions for the dashboard grid: place, move, resize,
// compact and derive one screen width's layout from another. Positions
// and sizes are in grid cells: columns from the left, rows from the top.

export type Item = {
  i: string;
  x: number;
  y: number;
  w: number;
  h: number;
  hidden?: boolean;
  locked?: boolean;
};
export type Layout = Item[];
export type Breakpoint = "xl" | "lg" | "md" | "sm" | "xs";
export type Layouts = Partial<Record<Breakpoint, Layout>>;
export type Limits = Record<string, { minW: number; minH: number }>;

export const breakpoints: {
  id: Breakpoint;
  min: number;
  cols: number;
  label: string;
}[] = [
  { id: "xl", min: 1600, cols: 12, label: "Very wide screens" },
  { id: "lg", min: 1100, cols: 12, label: "Wide screens" },
  { id: "md", min: 800, cols: 8, label: "Tablets and narrow windows" },
  { id: "sm", min: 560, cols: 4, label: "Small tablets" },
  { id: "xs", min: 0, cols: 1, label: "Phones" },
];
// columns is a breakpoint's column count. wide is the dashboard's grid
// width at lg and xl: 12, or 24 for Grafana's grid.
export const columns = (bp: Breakpoint, wide = 12) =>
  (bp === "lg" || bp === "xl") && wide === 24
    ? 24
    : breakpoints.find((b) => b.id === bp)!.cols;
// breakpointFor picks the breakpoint for the dashboard's own width.
export const breakpointFor = (width: number): Breakpoint =>
  breakpoints.find((b) => width >= b.min)!.id;

export const MAX_H = 60;

const byPosition = (a: Item, b: Item) => a.y - b.y || a.x - b.x;
export const sorted = (l: Layout) => [...l].sort(byPosition);

export const collides = (a: Item, b: Item) =>
  a.i !== b.i &&
  a.x < b.x + b.w &&
  b.x < a.x + a.w &&
  a.y < b.y + b.h &&
  b.y < a.y + a.h;

export const bottom = (l: Layout) =>
  l.reduce((n, it) => (it.hidden ? n : Math.max(n, it.y + it.h)), 0);

// clamp keeps an item inside the grid and at least its minimum size.
export function clamp(it: Item, cols: number, limits: Limits): Item {
  const min = limits[it.i] ?? { minW: 1, minH: 1 };
  const minW = Math.min(min.minW, cols);
  const w = Math.max(minW, Math.min(cols, Math.round(it.w)));
  const h = Math.max(min.minH, Math.min(MAX_H, Math.round(it.h)));
  const x = Math.max(0, Math.min(cols - w, Math.round(it.x)));
  return { ...it, x, y: Math.max(0, Math.round(it.y)), w, h };
}

// compact settles a layout: fixed items keep their place, the others are
// pushed below anything they overlap and, with gravity, pulled up as far
// as they go without passing another item.
export function compact(
  l: Layout,
  gravity = true,
  fixed: string[] = [],
): Layout {
  const placed: Item[] = [];
  const statics = l.filter((it) => fixed.includes(it.i) && !it.hidden);
  placed.push(...statics);
  const out = new Map<string, Item>(statics.map((it) => [it.i, it]));
  for (const original of sorted(l)) {
    if (out.has(original.i)) continue;
    if (original.hidden) {
      out.set(original.i, original);
      continue;
    }
    const it = { ...original };
    if (gravity && !it.locked) {
      while (
        it.y > 0 &&
        !placed.some((p) => collides({ ...it, y: it.y - 1 }, p))
      )
        it.y--;
    }
    for (;;) {
      const hit = placed.filter((p) => collides(it, p));
      if (!hit.length) break;
      it.y = Math.max(...hit.map((p) => p.y + p.h));
    }
    placed.push(it);
    out.set(it.i, it);
  }
  return l.map((it) => out.get(it.i)!);
}

// moveTo puts one item at a cell and settles the rest around it.
export function moveTo(
  l: Layout,
  id: string,
  x: number,
  y: number,
  cols: number,
  limits: Limits,
  gravity = true,
): Layout {
  const next = l.map((it) =>
    it.i === id ? clamp({ ...it, x, y }, cols, limits) : it,
  );
  return compact(next, gravity, [
    id,
    ...next.filter((it) => it.locked).map((it) => it.i),
  ]);
}

// resizeTo gives one item a size and settles the rest around it.
export function resizeTo(
  l: Layout,
  id: string,
  w: number,
  h: number,
  cols: number,
  limits: Limits,
  gravity = true,
): Layout {
  const next = l.map((it) =>
    it.i === id ? clamp({ ...it, w, h }, cols, limits) : it,
  );
  return compact(next, gravity, [
    id,
    ...next.filter((it) => it.locked).map((it) => it.i),
  ]);
}

// place adds an item where it first fits, scanning from the top.
export function place(
  l: Layout,
  it: Omit<Item, "x" | "y">,
  cols: number,
  limits: Limits,
): Layout {
  const sized = clamp({ ...it, x: 0, y: 0 }, cols, limits);
  const visible = l.filter((p) => !p.hidden);
  for (let y = 0; y <= bottom(l); y++)
    for (let x = 0; x + sized.w <= cols; x++) {
      const at = { ...sized, x, y };
      if (!visible.some((p) => collides(at, p))) return [...l, at];
    }
  return [...l, { ...sized, x: 0, y: bottom(l) }];
}

// derive makes a layout for cols columns from a wider one: positions and
// widths scale, the order by row and column is kept, and the result is
// compacted. One column stacks everything in reading order.
export function derive(
  from: Layout,
  fromCols: number,
  cols: number,
  limits: Limits,
): Layout {
  if (cols === 1) {
    let y = 0;
    return sorted(from).map((it) => {
      const out = { ...it, x: 0, w: 1, y };
      if (!it.hidden) y += it.h;
      return out;
    });
  }
  const scaled = sorted(from).map((it) =>
    clamp(
      {
        ...it,
        x: Math.round((it.x * cols) / fromCols),
        w: Math.max(1, Math.round((it.w * cols) / fromCols)),
      },
      cols,
      limits,
    ),
  );
  return compact(scaled, true);
}

// layoutFor returns the layout for a breakpoint: its own when someone
// arranged that width, otherwise derived from the nearest wider one that
// has its own (lg is always there). Widgets missing from a saved layout
// are added where they fit.
export function layoutFor(
  layouts: Layouts,
  bp: Breakpoint,
  ids: string[],
  limits: Limits,
  wide = 12,
): { layout: Layout; custom: boolean } {
  const cols = columns(bp, wide);
  const own = layouts[bp];
  if (own && own.length) {
    let l = own
      .filter((it) => ids.includes(it.i))
      .map((it) => clamp(it, cols, limits));
    for (const id of ids)
      if (!l.some((it) => it.i === id)) {
        const base = layouts.lg?.find((it) => it.i === id);
        l = place(
          l,
          { i: id, w: base?.w ?? cols, h: base?.h ?? 4 },
          cols,
          limits,
        );
      }
    return { layout: l, custom: bp !== "lg" };
  }
  const order: Breakpoint[] = ["xl", "lg", "md", "sm", "xs"];
  const wider =
    order
      .slice(0, order.indexOf(bp))
      .reverse()
      .find((b) => b === "lg" || (layouts[b]?.length ?? 0) > 0) ?? "lg";
  const source =
    wider === bp ? [] : layoutFor(layouts, wider, ids, limits, wide).layout;
  const lgCols = columns(wider, wide);
  return {
    layout: lgCols === cols ? source : derive(source, lgCols, cols, limits),
    custom: false,
  };
}

// describe says where an item is, for screen readers.
export const describe = (it: Item, cols: number) =>
  cols === 1
    ? `row ${it.y + 1}, ${it.h} rows tall`
    : `column ${it.x + 1}, row ${it.y + 1}, ${it.w} by ${it.h}`;
