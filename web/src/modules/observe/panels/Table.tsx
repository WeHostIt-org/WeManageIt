// Table (design §2.1): cell types (auto, colour text, colour background as
// a tone with icon, gauge, sparkline, JSON, image, data links), column
// filters, sort, pagination and footer reducers.
import { Enlargeable } from "../../../components/DiagramViewer";
import { useMemo, useState, type ReactNode } from "react";
import {
  ArrowDown,
  ArrowUp,
  ChevronLeft,
  ChevronRight,
  Clock,
  Filter,
  Hash,
  Maximize2,
  ToggleLeft,
  Type,
} from "lucide-react";
import {
  isDefaultThresholds,
  getDisplayProcessor,
  resolveLinks,
  type DisplayValue,
} from "../lib/fieldConfig";
import {
  fieldDisplayName,
  frameLength,
  reduceValues,
  reducerName,
  type Field,
  type Frame,
} from "../lib/frames";
import { safeImageUrl } from "../lib/sanitize";
import { formattedValueToString } from "../lib/units";
import {
  describeValue,
  PanelFigure,
  StateIcon,
  ThresholdName,
  valueText,
} from "./common";
import { Sparkline } from "./Stat";
import { Modal } from "../../../components/ui";
import type { PanelProps } from "./types";

type Column = {
  field: Field;
  index: number;
  name: string;
  proc: (v: any) => DisplayValue;
  type: string;
  align: string;
  width?: number;
  filterable: boolean;
  wrap: boolean;
  inspect: boolean;
};

const typeIcon: Record<string, [typeof Hash, string]> = {
  number: [Hash, "Number"],
  time: [Clock, "Time"],
  string: [Type, "Text"],
  boolean: [ToggleLeft, "True or false"],
};

const legacyType: Record<string, string> = {
  "color-text": "color-text",
  "color-background": "color-background",
  "color-background-solid": "color-background",
  "gradient-gauge": "gauge",
  "lcd-gauge": "gauge",
  basic: "gauge",
  "json-view": "json-view",
  image: "image",
  auto: "auto",
};

function cellType(f: Field): { type: string; mode?: string } {
  const c = f.config?.custom ?? {};
  if (c.cellOptions?.type)
    return { type: c.cellOptions.type, mode: c.cellOptions.mode };
  if (c.displayMode)
    return {
      type: legacyType[c.displayMode] ?? "auto",
      mode:
        c.displayMode === "lcd-gauge"
          ? "lcd"
          : c.displayMode === "basic"
            ? "basic"
            : "gradient",
    };
  return { type: "auto" };
}

const cmp = (a: any, b: any) => {
  if (a === b) return 0;
  if (a === null || a === undefined) return 1;
  if (b === null || b === undefined) return -1;
  if (typeof a === "number" && typeof b === "number") return a - b;
  return String(a).localeCompare(String(b), undefined, { numeric: true });
};

function sparkData(v: any): { x: number[]; y: (number | null)[] } | null {
  if (Array.isArray(v))
    return {
      x: v.map((_, i) => i),
      y: v.map((x) => (typeof x === "number" ? x : null)),
    };
  if (v && Array.isArray(v.fields)) {
    const t = v.fields.find((f: Field) => f.type === "time");
    const n = v.fields.find((f: Field) => f.type === "number");
    if (!n) return null;
    return {
      x: t ? t.values : n.values.map((_: any, i: number) => i),
      y: n.values,
    };
  }
  return null;
}

function Cell({
  col,
  value,
  row,
  frame,
  frames,
  props,
}: {
  col: Column;
  value: any;
  row: number;
  frame: Frame;
  frames: Frame[];
  props: PanelProps;
}) {
  const { type, mode } = cellType(col.field);
  const links = resolveLinks(col.field.config?.links, {
    value,
    field: col.field,
    frame,
    frames,
    rowIndex: row,
    timeRange: props.timeRange,
  });
  const spark =
    type === "sparkline" ||
    (value && typeof value === "object" && Array.isArray(value.fields))
      ? sparkData(value)
      : null;
  if (spark) {
    const last = [...spark.y].reverse().find((v) => v !== null);
    const d = col.proc(last ?? null);
    return (
      <span className="obs-cell-spark">
        <Sparkline
          x={spark.x}
          y={spark.y}
          color={d.color}
          width={90}
          height={20}
          fill={false}
        />
        <span>{valueText(d)}</span>
      </span>
    );
  }
  const d = col.proc(value);
  const text = valueText(d);
  let content: ReactNode = text;
  if (
    type === "json-view" ||
    (col.field.type === "other" && value && typeof value === "object")
  ) {
    const json = JSON.stringify(value, null, 2) ?? "";
    content =
      json.length > 60 ? (
        <details className="obs-cell-json">
          <summary>{json.replace(/\s+/g, " ").slice(0, 57)}…</summary>
          <pre>{json}</pre>
        </details>
      ) : (
        <code>{json}</code>
      );
  } else if (type === "image") {
    const src = typeof value === "string" ? value : "";
    content =
      src && safeImageUrl(src) ? (
        <Enlargeable
          src={src}
          alt={col.field.config?.custom?.cellOptions?.alt ?? col.name}
          className="obs-cell-image"
          loading="lazy"
          decoding="async"
        />
      ) : (
        <span className="obs-note">
          Image not shown (only embedded or same-site images)
        </span>
      );
  } else if (type === "gauge") {
    const range = col.field.state?.range ?? { min: 0, max: 100 };
    const min = range.min ?? 0,
      max = range.max ?? 100;
    const f = d.isNull
      ? 0
      : max === min
        ? 1
        : Math.min(1, Math.max(0, (d.numeric - min) / (max - min)));
    content = (
      <span className="obs-cell-gauge">
        <span
          className={
            "obs-bar-track small" + (mode === "lcd" ? " segmented" : "")
          }
          aria-hidden="true"
        >
          <span
            className="obs-bar-fill"
            style={{ width: `${f * 100}%`, background: d.color }}
          />
        </span>
        <span>{text}</span>
        <ThresholdName d={d} hideBase />
      </span>
    );
  } else if (type === "color-text") {
    content = (
      <span style={{ color: d.color }} className="obs-cell-colour">
        <StateIcon d={d} />
        {text}
        {d.threshold && d.tone !== "neutral" && (
          <span className="sr-only"> ({d.threshold.name})</span>
        )}
      </span>
    );
  } else if (type === "color-background") {
    content = (
      <span
        className={"obs-cell-tone tone-" + d.tone}
        style={{
          background: `color-mix(in srgb, ${d.color} 18%, var(--panel))`,
          borderColor: d.color,
        }}
      >
        <StateIcon d={d} />
        {text}
        {d.threshold && d.tone !== "neutral" && (
          <span className="obs-cell-tone-name">{d.threshold.name}</span>
        )}
      </span>
    );
  } else if (
    d.icon ||
    // In a plain cell, only thresholds somebody chose mark a value.
    (d.threshold &&
      d.tone !== "neutral" &&
      !isDefaultThresholds(col.field.config?.thresholds))
  ) {
    content = (
      <span className="obs-cell-colour">
        <StateIcon d={d} />
        {text}
      </span>
    );
  }
  if (links.length)
    return (
      <span className="obs-cell-links">
        <a
          href={links[0].href}
          target={links[0].target}
          rel={links[0].target ? "noopener noreferrer" : undefined}
          title={links[0].title}
        >
          {content}
        </a>
        {links.slice(1).map((l, i) => (
          <a
            key={i}
            href={l.href}
            target={l.target}
            rel={l.target ? "noopener noreferrer" : undefined}
            className="obs-cell-extra-link"
          >
            {l.title}
          </a>
        ))}
      </span>
    );
  return <>{content}</>;
}

function FilterMenu({
  col,
  values,
  selected,
  onChange,
}: {
  col: Column;
  values: { key: string; label: string }[];
  selected: Set<string> | undefined;
  onChange: (s: Set<string> | undefined) => void;
}) {
  const [open, setOpen] = useState(false);
  const [q, setQ] = useState("");
  const shown = values
    .filter((v) => v.label.toLowerCase().includes(q.toLowerCase()))
    .slice(0, 200);
  return (
    <span className="obs-filter">
      <button
        type="button"
        className={"obs-icon-button" + (selected ? " active" : "")}
        aria-expanded={open}
        aria-label={`Filter ${col.name}${selected ? ` (${selected.size} chosen)` : ""}`}
        onClick={() => setOpen((o) => !o)}
      >
        <Filter size={13} aria-hidden="true" />
      </button>
      {open && (
        <div
          className="obs-filter-pop"
          role="dialog"
          aria-label={`Filter ${col.name}`}
          onKeyDown={(e) => e.key === "Escape" && setOpen(false)}
        >
          <input
            type="search"
            placeholder="Search values"
            value={q}
            onChange={(e) => setQ(e.target.value)}
            aria-label="Search values"
            autoFocus
          />
          <ul>
            {shown.map((v) => (
              <li key={v.key}>
                <label>
                  <input
                    type="checkbox"
                    checked={!selected || selected.has(v.key)}
                    onChange={(e) => {
                      const next = new Set(
                        selected ?? values.map((x) => x.key),
                      );
                      if (e.target.checked) next.add(v.key);
                      else next.delete(v.key);
                      onChange(next.size === values.length ? undefined : next);
                    }}
                  />
                  {v.label}
                </label>
              </li>
            ))}
          </ul>
          <div className="obs-filter-actions">
            <button type="button" onClick={() => onChange(undefined)}>
              Clear Filter
            </button>
            <button type="button" onClick={() => setOpen(false)}>
              Done
            </button>
          </div>
        </div>
      )}
    </span>
  );
}

const keyOf = (v: any) =>
  v === null || v === undefined
    ? "\u0000"
    : typeof v === "object"
      ? JSON.stringify(v)
      : String(v);

export default function TablePanel(props: PanelProps) {
  const { frames, options = {}, height, title, timeZone, keepColours } = props;
  const usable = frames.filter((f) => f.fields.length);
  const [frameIndex, setFrameIndex] = useState<number>(options.frameIndex ?? 0);
  const frame = usable[Math.min(frameIndex, usable.length - 1)];
  const initialSort = options.sortBy?.[0];
  const [sort, setSort] = useState<{ name: string; desc: boolean } | null>(
    initialSort
      ? { name: initialSort.displayName, desc: !!initialSort.desc }
      : null,
  );
  const [filters, setFilters] = useState<
    Record<string, Set<string> | undefined>
  >({});
  const [page, setPage] = useState(0);
  const [inspecting, setInspecting] = useState<{
    name: string;
    text: string;
  } | null>(null);

  const columns: Column[] = useMemo(() => {
    if (!frame) return [];
    return frame.fields
      .map((field, index) => ({ field, index }))
      .filter(
        ({ field }) =>
          !field.config?.custom?.hidden && !field.config?.custom?.hideFrom?.viz,
      )
      .map(({ field, index }) => {
        const c = field.config?.custom ?? {};
        return {
          field,
          index,
          name:
            field.state?.displayName ?? fieldDisplayName(field, frame, usable),
          proc: getDisplayProcessor(field, { timeZone, keepColours }),
          type: cellType(field).type,
          align:
            c.align && c.align !== "auto"
              ? c.align
              : field.type === "number"
                ? "right"
                : "left",
          width: c.width,
          filterable: !!c.filterable || !!options.filterable,
          wrap: !!c.wrapText,
          inspect: !!c.inspect,
        };
      });
  }, [frame, usable, timeZone, keepColours, options.filterable]);

  const n = frame ? frameLength(frame) : 0;
  const rows = useMemo(() => {
    let idx = [...Array(n).keys()];
    for (const col of columns) {
      const sel = filters[col.name];
      if (sel) idx = idx.filter((r) => sel.has(keyOf(col.field.values[r])));
    }
    if (sort) {
      const col = columns.find((c) => c.name === sort.name);
      if (col)
        idx.sort(
          (a, b) =>
            (sort.desc ? -1 : 1) *
              cmp(col.field.values[a], col.field.values[b]) || a - b,
        );
    }
    return idx;
  }, [n, columns, filters, sort]);

  if (!frame)
    return (
      <PanelFigure
        title={title}
        summary={`${title}: no rows.`}
        frames={frames}
        timeZone={timeZone}
      >
        <p className="obs-empty">No data</p>
      </PanelFigure>
    );

  const footer = options.footer ?? {};
  const paginate = !!(footer.enablePagination ?? options.enablePagination);
  const rowH =
    options.cellHeight === "lg" ? 48 : options.cellHeight === "md" ? 40 : 34;
  const pageSize = paginate
    ? Math.max(3, Math.floor((height - 110) / rowH))
    : rows.length;
  const pages = Math.max(1, Math.ceil(rows.length / pageSize));
  const pageNo = Math.min(page, pages - 1);
  const visible = paginate
    ? rows.slice(pageNo * pageSize, pageNo * pageSize + pageSize)
    : rows.slice(0, 2000);
  const showFooter = !!footer.show;
  const reducers: string[] = footer.reducer?.length ? footer.reducer : ["sum"];
  const footerFor = (col: Column) => {
    if (footer.countRows)
      return col === columns[0] ? `Count ${rows.length}` : "";
    if (
      footer.fields?.length &&
      !footer.fields.includes(col.name) &&
      !footer.fields.includes(col.field.name)
    )
      return "";
    if (col.field.type !== "number") return "";
    const r = reduceValues(
      rows.map((i) => col.field.values[i]),
      reducers,
    );
    return reducers
      .map(
        (c) =>
          `${reducers.length > 1 ? reducerName(c) + " " : ""}${formattedValueToString(col.proc(r[c]))}`,
      )
      .join(", ");
  };
  const toggleSort = (name: string) =>
    setSort((s) =>
      !s || s.name !== name
        ? { name, desc: false }
        : !s.desc
          ? { name, desc: true }
          : null,
    );
  const distinct = (col: Column) => {
    const seen = new Map<string, string>();
    for (const v of col.field.values)
      if (!seen.has(keyOf(v)))
        seen.set(
          keyOf(v),
          v === null || v === undefined
            ? "No value"
            : formattedValueToString(col.proc(v)),
        );
    return [...seen.entries()]
      .map(([key, label]) => ({ key, label }))
      .sort((a, b) =>
        a.label.localeCompare(b.label, undefined, { numeric: true }),
      );
  };
  const summary =
    `${title}: table of ${rows.length} row${rows.length === 1 ? "" : "s"} and ${columns.length} columns (${columns.map((c) => c.name).join(", ")}).` +
    (rows.length && columns.length
      ? ` First row: ${columns
          .slice(0, 6)
          .map(
            (c) =>
              `${c.name} ${describeValue(c.proc(c.field.values[rows[0]]))}`,
          )
          .join(", ")}.`
      : "");
  return (
    <PanelFigure
      title={title}
      summary={summary}
      frames={[frame]}
      timeZone={timeZone}
      keepColours={keepColours}
      className={"obs-table cell-" + (options.cellHeight ?? "sm")}
    >
      {usable.length > 1 && (
        <label className="obs-frame-pick">
          <span>Result</span>
          <select
            value={Math.min(frameIndex, usable.length - 1)}
            onChange={(e) => setFrameIndex(Number(e.target.value))}
          >
            {usable.map((f, i) => (
              <option key={i} value={i}>
                {f.name || f.refId || `Result ${i + 1}`}
              </option>
            ))}
          </select>
        </label>
      )}
      <div
        className="table-scroll obs-table-scroll"
        tabIndex={0}
        role="region"
        aria-label={title}
        style={{
          maxHeight: paginate
            ? undefined
            : height - (usable.length > 1 ? 40 : 0),
        }}
      >
        <table>
          <caption className="sr-only">{title}</caption>
          {options.showHeader !== false && (
            <thead>
              <tr>
                {columns.map((c) => (
                  <th
                    scope="col"
                    key={c.index}
                    title={c.field.config?.description || undefined}
                    style={{
                      textAlign: c.align as any,
                      width: c.width,
                      minWidth: c.field.config?.custom?.minWidth,
                    }}
                    aria-sort={
                      sort?.name === c.name
                        ? sort.desc
                          ? "descending"
                          : "ascending"
                        : undefined
                    }
                  >
                    <span className="obs-th">
                      <button
                        type="button"
                        className="obs-sort"
                        onClick={() => toggleSort(c.name)}
                      >
                        {options.showTypeIcons &&
                          typeIcon[c.field.type] &&
                          (() => {
                            const [Icon, label] = typeIcon[c.field.type];
                            return (
                              <span className="obs-type-icon" title={label}>
                                <Icon size={12} aria-hidden="true" />
                                <span className="sr-only">{label}: </span>
                              </span>
                            );
                          })()}
                        {c.name}
                        {sort?.name === c.name &&
                          (sort.desc ? (
                            <ArrowDown size={13} aria-hidden="true" />
                          ) : (
                            <ArrowUp size={13} aria-hidden="true" />
                          ))}
                      </button>
                      {c.filterable && (
                        <FilterMenu
                          col={c}
                          values={distinct(c)}
                          selected={filters[c.name]}
                          onChange={(s) =>
                            setFilters((f) => ({ ...f, [c.name]: s }))
                          }
                        />
                      )}
                    </span>
                  </th>
                ))}
              </tr>
            </thead>
          )}
          <tbody>
            {visible.map((r) => (
              <tr key={r}>
                {columns.map((c, ci) => {
                  const raw = c.field.values[r];
                  const cell = (
                    <>
                      <Cell
                        col={c}
                        value={raw}
                        row={r}
                        frame={frame}
                        frames={usable}
                        props={props}
                      />
                      {c.inspect && raw !== null && raw !== undefined && (
                        <button
                          type="button"
                          className="obs-inspect icon-button"
                          aria-label={`Inspect ${c.name} in row ${r + 1}`}
                          onClick={() =>
                            setInspecting({
                              name: c.name,
                              text:
                                typeof raw === "object"
                                  ? JSON.stringify(raw, null, 2)
                                  : String(raw),
                            })
                          }
                        >
                          <Maximize2 size={12} aria-hidden="true" />
                        </button>
                      )}
                    </>
                  );
                  const cls = c.wrap ? "wrap" : undefined;
                  return ci === 0 ? (
                    <th
                      scope="row"
                      key={c.index}
                      className={cls}
                      style={{ textAlign: c.align as any }}
                    >
                      {cell}
                    </th>
                  ) : (
                    <td
                      key={c.index}
                      className={cls}
                      style={{ textAlign: c.align as any }}
                    >
                      {cell}
                    </td>
                  );
                })}
              </tr>
            ))}
            {!visible.length && (
              <tr>
                <td colSpan={Math.max(1, columns.length)} className="obs-note">
                  No rows match.
                </td>
              </tr>
            )}
          </tbody>
          {showFooter && (
            <tfoot>
              <tr>
                {columns.map((c) => (
                  <td key={c.index} style={{ textAlign: c.align as any }}>
                    {footerFor(c)}
                  </td>
                ))}
              </tr>
            </tfoot>
          )}
        </table>
      </div>
      {paginate && pages > 1 && (
        <nav className="obs-pager" aria-label={`${title} pages`}>
          <button
            type="button"
            onClick={() => setPage(Math.max(0, pageNo - 1))}
            disabled={pageNo === 0}
            aria-label="Previous page"
          >
            <ChevronLeft size={16} aria-hidden="true" />
          </button>
          <span>
            Page {pageNo + 1} of {pages} · {rows.length} rows
          </span>
          <button
            type="button"
            onClick={() => setPage(Math.min(pages - 1, pageNo + 1))}
            disabled={pageNo >= pages - 1}
            aria-label="Next page"
          >
            <ChevronRight size={16} aria-hidden="true" />
          </button>
        </nav>
      )}
      {inspecting && (
        <Modal
          title={`Inspect ${inspecting.name}`}
          onClose={() => setInspecting(null)}
          closeOnBackdrop
        >
          <pre className="obs-inspect-value">{inspecting.text}</pre>
          <div className="form-actions">
            <button type="button" onClick={() => setInspecting(null)}>
              Close
            </button>
          </div>
        </Modal>
      )}
    </PanelFigure>
  );
}
