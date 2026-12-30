import {
  useDeferredValue,
  useId,
  useMemo,
  useRef,
  useState,
  type PointerEvent,
  type ReactNode,
} from "react";
import {
  ArrowDown,
  ArrowUp,
  ChevronsUpDown,
  Download,
  GripHorizontal,
  Search,
} from "lucide-react";
import {
  csvName,
  csvOf,
  heightKey,
  maxHeight,
  minHeight,
  pickRows,
  tableHeight,
  type DataColumn,
  type DataSort,
} from "../lib/datatable";
import { shownZone, validZone, wallTime } from "../lib/datetime";
import { useViewChoice } from "../lib/viewChoices";
import { announce } from "../lib/announcer";
import "./data-table.css";

// The rows drawn at a time: searching and sorting always look at them all.
const PAGE = 500;

// ChartData is the "Show Data" disclosure under a chart. Its table is
// built only while it is open.
export function ChartData({
  children,
  className = "",
}: {
  children: () => ReactNode;
  className?: string;
}) {
  const [open, setOpen] = useState(false);
  return (
    <details
      className={"chart-data " + className}
      onToggle={(e) => setOpen(e.currentTarget.open)}
    >
      <summary>Show Data</summary>
      {open && children()}
    </details>
  );
}

// DataTable is a chart's numbers as a table to search, sort, narrow to a
// time range and save as CSV, in a box of its own whose height people set
// once for every chart. The first column names each row.
export default function DataTable({
  label,
  columns,
  count,
  timeZone,
  noun = "sample",
}: {
  label: string;
  columns: DataColumn[];
  count: number;
  /** The zone the times are shown in, where it is not the person's own. */
  timeZone?: string;
  noun?: string;
}) {
  const id = useId(),
    [query, setQuery] = useState(""),
    [from, setFrom] = useState(""),
    [to, setTo] = useState(""),
    [sort, setSort] = useState<DataSort>(),
    [limit, setLimit] = useState(PAGE),
    [kept, keep] = useViewChoice("data-height"),
    [dragged, setDragged] = useState<number | null>(null),
    drag = useRef<{ y: number; height: number } | null>(null);
  const search = useDeferredValue(query);
  const hasTime = columns.some((c) => c.time);
  const rows = useMemo(() => {
    // A dashboard also names a zone "browser": the person's own.
    const zone = timeZone && validZone(timeZone) ? timeZone : shownZone();
    const at = (v: string) => {
      const t = v ? wallTime(v, zone) : NaN;
      return Number.isNaN(t) ? undefined : t;
    };
    const end = at(to);
    return pickRows(columns, count, {
      query: search,
      from: at(from),
      // "To 14:05" holds what was read during that minute.
      to: end === undefined ? undefined : end + 59_999,
      sort,
    });
  }, [columns, count, search, from, to, sort, timeZone]);
  const filtered = !!(query || from || to);
  const height = dragged ?? tableHeight(Number(kept));
  const many = (n: number) =>
    `${n.toLocaleString()} ${noun}${n === 1 ? "" : "s"}`;

  function order(column: number) {
    const desc = sort?.column === column ? !sort.desc : false;
    setSort({ column, desc });
    announce(
      `Sorted by ${columns[column].label}, ${desc ? "descending" : "ascending"}`,
    );
  }
  function save() {
    const url = URL.createObjectURL(
      new Blob([csvOf(columns, rows)], { type: "text/csv" }),
    );
    const a = document.createElement("a");
    a.href = url;
    a.download = csvName(label);
    a.click();
    setTimeout(() => URL.revokeObjectURL(url), 1000);
  }
  function move(e: PointerEvent) {
    if (drag.current)
      setDragged(tableHeight(drag.current.height + e.clientY - drag.current.y));
  }
  function drop() {
    if (drag.current && dragged !== null) keep(String(dragged));
    drag.current = null;
    setDragged(null);
  }

  return (
    <div className="data-table">
      <div className={"data-table-filters" + (hasTime ? " has-time" : "")}>
        <label className="data-table-search">
          Search
          <span>
            <Search size={16} aria-hidden="true" />
            <input
              type="search"
              value={query}
              onChange={(e) => {
                setQuery(e.target.value);
                setLimit(PAGE);
              }}
            />
          </span>
        </label>
        {hasTime && (
          <>
            <label>
              From
              <input
                type="datetime-local"
                value={from}
                max={to || undefined}
                onChange={(e) => setFrom(e.target.value)}
              />
            </label>
            <label>
              To
              <input
                type="datetime-local"
                value={to}
                min={from || undefined}
                onChange={(e) => setTo(e.target.value)}
              />
            </label>
          </>
        )}
        <button
          type="button"
          disabled={!filtered}
          onClick={() => {
            setQuery("");
            setFrom("");
            setTo("");
          }}
        >
          Clear Filters
        </button>
      </div>
      <div className="data-table-box">
        <div
          className="data-table-scroll"
          style={{ height }}
          tabIndex={0}
          role="region"
          aria-label={`${label}: data`}
        >
          <table data-grid>
            <caption className="sr-only">{label}</caption>
            <thead>
              <tr>
                {columns.map((c, i) => {
                  const on = sort?.column === i;
                  const Arrow = !on
                    ? ChevronsUpDown
                    : sort.desc
                      ? ArrowDown
                      : ArrowUp;
                  return (
                    <th
                      scope="col"
                      key={i}
                      aria-sort={
                        on ? (sort.desc ? "descending" : "ascending") : "none"
                      }
                    >
                      <button
                        type="button"
                        className="sort-header"
                        onClick={() => order(i)}
                      >
                        {c.label}
                        <Arrow size={14} aria-hidden="true" />
                      </button>
                    </th>
                  );
                })}
              </tr>
            </thead>
            <tbody>
              {rows.slice(0, limit).map((r) => (
                <tr key={r}>
                  {columns.map((c, i) =>
                    i === 0 ? (
                      <th scope="row" key={i}>
                        {c.text(r)}
                      </th>
                    ) : (
                      <td key={i}>{c.text(r)}</td>
                    ),
                  )}
                </tr>
              ))}
            </tbody>
          </table>
          {!rows.length && (
            <p className="data-table-none">
              {count
                ? `No ${noun}s match. Change the search or the dates, or clear the filters.`
                : `No ${noun}s.`}
            </p>
          )}
          {rows.length > limit && (
            <button
              type="button"
              className="data-table-more"
              onClick={() => setLimit(limit + PAGE)}
            >
              Show {Math.min(PAGE, rows.length - limit)} More
            </button>
          )}
        </div>
        <div
          className="data-table-grip"
          role="separator"
          tabIndex={0}
          aria-orientation="horizontal"
          aria-label="Table height"
          aria-valuenow={height}
          aria-valuemin={minHeight}
          aria-valuemax={maxHeight}
          aria-valuetext={`${height} pixels`}
          onPointerDown={(e) => {
            if (e.button !== 0) return;
            e.currentTarget.setPointerCapture(e.pointerId);
            drag.current = { y: e.clientY, height };
          }}
          onPointerMove={move}
          onPointerUp={drop}
          onPointerCancel={drop}
          onKeyDown={(e) => {
            if (e.ctrlKey || e.metaKey || e.altKey) return;
            const next = heightKey(e.key, e.shiftKey, height);
            if (next === null) return;
            e.preventDefault();
            keep(String(next));
          }}
        >
          <GripHorizontal size={16} aria-hidden="true" />
        </div>
      </div>
      <div className="data-table-foot">
        <p id={id} role="status">
          {filtered
            ? `${rows.length.toLocaleString()} of ${many(count)}`
            : many(count)}
        </p>
        <button
          type="button"
          disabled={!rows.length}
          aria-describedby={id}
          onClick={save}
        >
          <Download size={15} aria-hidden="true" /> Export CSV
        </button>
      </div>
    </div>
  );
}
