import type { Gadget } from "./model";

/** layouts are how a dashboard's columns stand beside each other. */
export const layouts: Record<string, { label: string; columns: number }> = {
  "": { label: "As Many as Fit", columns: 0 },
  "1": { label: "One Column", columns: 1 },
  "2": { label: "Two Columns", columns: 2 },
  "3": { label: "Three Columns", columns: 3 },
  left: { label: "Wide Left Column", columns: 2 },
  right: { label: "Wide Right Column", columns: 2 },
};

/** columnsOf puts gadgets into the layout's columns; one column holds them
 * all in a layout that has none of its own. */
export function columnsOf(gadgets: Gadget[], layout: string): Gadget[][] {
  const n = Math.max(1, layouts[layout]?.columns ?? 0);
  const out: Gadget[][] = Array.from({ length: n }, () => []);
  for (const g of gadgets) out[Math.min(g.column ?? 0, n - 1)].push(g);
  return out;
}

/** placeGadget moves a gadget into a column, before another one or last. */
export function placeGadget(
  gadgets: Gadget[],
  id: string,
  column: number,
  before = "",
): Gadget[] {
  const moving = gadgets.find((g) => g.id === id);
  if (!moving || before === id) return gadgets;
  const rest = gadgets.filter((g) => g.id !== id);
  const at = rest.findIndex((g) => g.id === before);
  rest.splice(at < 0 ? rest.length : at, 0, { ...moving, column });
  return rest;
}

/** stepGadget is where an arrow key takes a gadget: up and down in its
 * column, left and right to the next one, near the height it has. */
export function stepGadget(
  gadgets: Gadget[],
  layout: string,
  id: string,
  key: string,
): Gadget[] | null {
  const columns = columnsOf(gadgets, layout);
  const c = columns.findIndex((list) => list.some((g) => g.id === id));
  if (c < 0) return null;
  const row = columns[c].findIndex((g) => g.id === id);
  if (key === "ArrowUp" && row > 0)
    return placeGadget(gadgets, id, c, columns[c][row - 1].id);
  if (key === "ArrowDown" && row < columns[c].length - 1)
    return placeGadget(gadgets, id, c, columns[c][row + 2]?.id);
  const to = key === "ArrowLeft" ? c - 1 : key === "ArrowRight" ? c + 1 : -1;
  if (to < 0 || to >= columns.length) return null;
  return placeGadget(gadgets, id, to, columns[to][row]?.id);
}

/** slices folds what is past the sixth group of a pie into Other. */
export function slices(categories: string[], values: number[]) {
  const all = categories
    .map((label, i) => ({ label, value: values[i] ?? 0 }))
    .filter((s) => s.value > 0);
  if (all.length <= 6) return all;
  return [
    ...all.slice(0, 6),
    { label: "Other", value: all.slice(6).reduce((n, s) => n + s.value, 0) },
  ];
}
