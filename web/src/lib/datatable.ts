// What the table under a chart (components/DataTable.tsx) shows: its rows
// after a search, a date range and a sort, and the same rows as CSV.

export type CellValue = number | string | boolean | null | undefined;

export type DataColumn = {
  label: string;
  /** The value sorting and CSV use. A time is in milliseconds. */
  value: (row: number) => CellValue;
  /** What the cell reads as; searching looks here. */
  text: (row: number) => string;
  /** The column holds times: the date range reads it, CSV writes ISO 8601. */
  time?: boolean;
};

export type DataSort = { column: number; desc: boolean };

export type DataFilter = {
  query: string;
  /** Bounds in milliseconds, both included. */
  from?: number;
  to?: number;
  sort?: DataSort;
};

const missing = (v: CellValue) =>
  v === null || v === undefined || (typeof v === "number" && Number.isNaN(v));

function compare(a: CellValue, b: CellValue): number {
  if (typeof a === "number" && typeof b === "number") return a - b;
  return String(a).localeCompare(String(b), undefined, { numeric: true });
}

/** pickRows is the rows to show, in order. Every word of the query must be
 * in the row. Rows without a value sort last, whichever way the rest go. */
export function pickRows(
  columns: DataColumn[],
  count: number,
  { query, from, to, sort }: DataFilter,
): number[] {
  const words = query.toLowerCase().split(/\s+/).filter(Boolean);
  const time = columns.find((c) => c.time);
  const rows: number[] = [];
  for (let r = 0; r < count; r++) {
    if (time && (from !== undefined || to !== undefined)) {
      const at = time.value(r);
      if (typeof at !== "number") continue;
      if (from !== undefined && at < from) continue;
      if (to !== undefined && at > to) continue;
    }
    if (words.length) {
      const line = columns
        .map((c) => c.text(r))
        .join(" ")
        .toLowerCase();
      if (!words.every((w) => line.includes(w))) continue;
    }
    rows.push(r);
  }
  const by = sort && columns[sort.column];
  if (!by) return rows;
  return rows
    .map((r) => ({ r, v: by.value(r) }))
    .sort((a, b) => {
      const gone = Number(missing(a.v)) - Number(missing(b.v));
      if (gone || missing(a.v)) return gone || a.r - b.r;
      return (sort.desc ? -1 : 1) * compare(a.v, b.v) || a.r - b.r;
    })
    .map((x) => x.r);
}

// A spreadsheet runs a cell that starts like a formula; a leading quote
// makes it text. Numbers are written as they are.
const csvText = (s: string) => {
  const safe = /^[=+\-@\t\r]/.test(s) ? "'" + s : s;
  return /[",\r\n]/.test(safe) ? `"${safe.replace(/"/g, '""')}"` : safe;
};

/** csvOf writes the rows, in the order given. */
export function csvOf(columns: DataColumn[], rows: number[]): string {
  const cell = (c: DataColumn, r: number) => {
    const v = c.value(r);
    if (missing(v)) return "";
    if (typeof v === "number")
      return c.time ? new Date(v).toISOString() : String(v);
    return csvText(String(v));
  };
  return [
    columns.map((c) => csvText(c.label)).join(","),
    ...rows.map((r) => columns.map((c) => cell(c, r)).join(",")),
  ].join("\r\n");
}

/** csvName turns a chart's title into a file name. */
export const csvName = (title: string) =>
  (title
    .normalize("NFKD")
    .replace(/[^\w.-]+/g, "-")
    .replace(/^[-.]+|[-.]+$/g, "")
    .slice(0, 80)
    .toLowerCase() || "chart") + ".csv";

export const minHeight = 160,
  maxHeight = 1200,
  usualHeight = 320;

/** tableHeight keeps a height (in pixels) within its bounds. */
export const tableHeight = (px: number) =>
  Number.isFinite(px) && px > 0
    ? Math.round(Math.min(maxHeight, Math.max(minHeight, px)))
    : usualHeight;

/** heightKey is the height a key press asks for, or null for other keys. */
export function heightKey(key: string, shift: boolean, now: number) {
  const step = shift ? 160 : 40;
  if (key === "ArrowDown") return tableHeight(now + step);
  if (key === "ArrowUp") return tableHeight(now - step);
  if (key === "Home") return minHeight;
  if (key === "End") return maxHeight;
  return null;
}
