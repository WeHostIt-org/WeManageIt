// Stacked table cells: instead of a column per value, a row's main value
// leads its cell and related values sit under it as smaller lines (the
// Volumes table's name with its driver and scope under it). Fewer, wider
// columns fit the page instead of scrolling sideways. The markup is in
// components/StackedCell.tsx, the styles in tables.css, "Stacked cells".
// These helpers hold the parts with no React in them, so they can be
// tested on their own.

/** A secondary line: its label is read to screen readers before the value
 * ("Image: nginx:1.27") and shown nowhere, since its place in the cell and
 * its look say what it is. */
export type StackLine = {
  label: string;
  value: unknown;
  /** Monospaced, for IDs, digests, paths and image references. */
  mono?: boolean;
  /** Cut short to the column's width (full value on hover and focus)
   * instead of wrapping: for long values that are rarely read in full,
   * such as a description. A line wraps by default, so a path or image
   * reference stays whole. */
  truncate?: boolean;
};

/** isShown tells a value worth a line: not null, undefined, false or an
 * empty string, list or dash placeholder. */
export function isShown(value: unknown): boolean {
  if (value === null || value === undefined || value === false) return false;
  if (typeof value === "string") {
    const t = value.trim();
    return t !== "" && t !== "—" && t !== "-";
  }
  if (Array.isArray(value)) return value.some(isShown);
  return true;
}

/** stackLines keeps the lines that have a value, in order. */
export function stackLines<T extends Pick<StackLine, "value">>(
  lines: readonly (T | null | undefined | false)[] | undefined,
): T[] {
  return (lines ?? []).filter((l): l is T => !!l && isShown(l.value));
}

/** joinShown joins the shown values with a middle dot ("local · anonymous"),
 * the separator the tables already use for a line of short facts. */
export function joinShown(
  values: readonly unknown[],
  separator = " · ",
): string {
  return values
    .filter(isShown)
    .map((v) => String(v).trim())
    .join(separator);
}

/** middleTruncate shortens a long identifier to its start and end around an
 * ellipsis ("sha256:1a2b3c…7e8f9a"), where both ends tell values apart. The
 * cell keeps the full value for hover, focus and copying. */
export function middleTruncate(value: string, max = 24): string {
  const chars = Array.from(value);
  if (max < 5 || chars.length <= max) return value;
  const keep = max - 1;
  const head = Math.ceil(keep / 2);
  const tail = keep - head;
  return chars.slice(0, head).join("") + "…" + chars.slice(-tail).join("");
}

/** A sortable column, as a merged header lists them. */
export type SortField<T extends string> = { field: T; label: string };

/** mergedSort is the aria-sort of a header that merges several sortable
 * columns: the order of whichever of its fields the table is sorted by. */
export function mergedSort<T extends string>(
  fields: readonly SortField<T>[],
  sort: { field: T; desc: boolean },
): "ascending" | "descending" | "none" {
  if (!fields.some((f) => f.field === sort.field)) return "none";
  return sort.desc ? "descending" : "ascending";
}

/** nextSort is the sort after choosing a field: the same field flips its
 * order, another starts ascending. */
export function nextSort<T extends string>(
  field: T,
  sort: { field: T; desc: boolean },
): { field: T; desc: boolean } {
  return { field, desc: sort.field === field ? !sort.desc : false };
}
