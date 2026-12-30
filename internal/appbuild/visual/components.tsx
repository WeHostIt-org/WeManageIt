// The built-in components of drag-and-drop apps.
import {
  useEffect,
  useId,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from "react";
import { asText, type Component, type Engine } from "./engine";

export type Props = {
  engine: Engine;
  c: Component;
  // grid draws what is inside a container, or inside one of its tabs.
  grid: (slot?: number) => ReactNode;
  editing: boolean;
};
type View = (p: Props) => ReactNode;

const text = (p: Props, name: string) => asText(p.engine.prop(p.c, name));
const flag = (p: Props, name: string) => !!p.engine.prop(p.c, name);
const list = (p: Props, name: string): unknown[] => {
  const v = p.engine.prop(p.c, name);
  return Array.isArray(v)
    ? v
    : typeof v === "string"
      ? v
          .split(/[\n,]/)
          .map((s) => s.trim())
          .filter(Boolean)
      : [];
};

const title = (name: string) =>
  name
    .replace(/([a-z0-9])([A-Z])/g, "$1 $2")
    .replace(/[_-]+/g, " ")
    .replace(/^./, (l) => l.toUpperCase());

function Text(p: Props) {
  const size = text(p, "size");
  const Tag = size === "title" ? "h1" : size === "heading" ? "h2" : "p";
  return <Tag className={"wv-text " + size}>{text(p, "text")}</Tag>;
}

function Table(p: Props) {
  const { engine, c } = p;
  const rows = engine.output(c.id, "rows") as unknown[];
  const search = engine.output(c.id, "search") as string;
  const selected = engine.output(c.id, "selectedIndex") as number | null;
  const [sort, setSort] = useState<{ by: string; down: boolean } | null>(null);
  const [page, setPage] = useState(0);
  const chosen = list(p, "columns").map(asText);
  const columns = useMemo(() => {
    if (chosen.length) return chosen;
    const names = new Set<string>();
    for (const r of rows.slice(0, 50))
      if (r && typeof r === "object")
        for (const k of Object.keys(r)) names.add(k);
    return [...names].slice(0, 30);
  }, [rows, chosen.join("\n")]);
  const cell = (r: unknown, name: string) =>
    r && typeof r === "object" ? (r as Record<string, unknown>)[name] : r;
  const tools = flag(p, "searchable");
  // Rows keep their place in the data, whatever order they show in.
  let shown = rows.map((row, index) => ({ row, index }));
  if (tools && search) {
    const q = search.toLowerCase();
    shown = shown.filter(({ row }) =>
      columns.some((name) => asText(cell(row, name)).toLowerCase().includes(q)),
    );
  }
  if (tools && sort)
    shown = [...shown].sort((a, b) => {
      const x = cell(a.row, sort.by),
        y = cell(b.row, sort.by);
      const n =
        typeof x === "number" && typeof y === "number"
          ? x - y
          : asText(x).localeCompare(asText(y), undefined, { numeric: true });
      return sort.down ? -n : n;
    });
  const size = Math.max(1, Number(engine.prop(c, "pageSize")) || 20);
  const pages = Math.max(1, Math.ceil(shown.length / size));
  const at = Math.min(page, pages - 1);
  const selectable = flag(p, "selectable");
  const choose = (index: number) => {
    engine.setLocal(c.id, "selectedIndex", index);
    void engine.emit(c.id, "select", rows[index]);
  };
  return (
    <div className="wv-table">
      {tools && (
        <input
          type="search"
          className="wv-search"
          aria-label="Search"
          placeholder="Search"
          value={search}
          onChange={(e) => {
            engine.setLocal(c.id, "search", e.target.value);
            setPage(0);
          }}
        />
      )}
      <div className="wv-scroll" tabIndex={0} role="region" aria-label={c.id}>
        <table>
          <thead>
            <tr>
              {columns.map((name) => (
                <th
                  key={name}
                  scope="col"
                  className={
                    rows.length > 0 && typeof cell(rows[0], name) === "number"
                      ? "number"
                      : undefined
                  }
                  aria-sort={
                    sort?.by === name
                      ? sort.down
                        ? "descending"
                        : "ascending"
                      : undefined
                  }
                >
                  {tools ? (
                    <button
                      type="button"
                      onClick={() =>
                        setSort((s) =>
                          s?.by !== name
                            ? { by: name, down: false }
                            : s.down
                              ? null
                              : { by: name, down: true },
                        )
                      }
                    >
                      {title(name)}
                      <span aria-hidden="true">
                        {sort?.by === name ? (sort.down ? " ↓" : " ↑") : ""}
                      </span>
                    </button>
                  ) : (
                    title(name)
                  )}
                </th>
              ))}
            </tr>
          </thead>
          <tbody>
            {shown.slice(at * size, at * size + size).map(({ row, index }) => (
              <tr
                key={index}
                aria-selected={selectable ? selected === index : undefined}
                className={selectable ? "pick" : undefined}
                tabIndex={selectable ? 0 : undefined}
                onClick={selectable ? () => choose(index) : undefined}
                onKeyDown={(e) => {
                  if (selectable && (e.key === "Enter" || e.key === " ")) {
                    e.preventDefault();
                    choose(index);
                  }
                }}
              >
                {columns.map((name) => {
                  const v = cell(row, name);
                  return (
                    <td
                      key={name}
                      className={typeof v === "number" ? "number" : undefined}
                    >
                      {typeof v === "boolean" ? (v ? "Yes" : "No") : asText(v)}
                    </td>
                  );
                })}
              </tr>
            ))}
          </tbody>
        </table>
        {shown.length === 0 && <p className="wv-empty">{text(p, "empty")}</p>}
      </div>
      {pages > 1 && (
        <div className="wv-pages">
          <button
            type="button"
            disabled={at === 0}
            onClick={() => setPage(at - 1)}
          >
            Previous
          </button>
          <span>
            {at + 1} of {pages}
          </span>
          <button
            type="button"
            disabled={at === pages - 1}
            onClick={() => setPage(at + 1)}
          >
            Next
          </button>
        </div>
      )}
    </div>
  );
}

const compact = new Intl.NumberFormat(undefined, {
  notation: "compact",
  maximumFractionDigits: 1,
});
const full = new Intl.NumberFormat(undefined, { maximumFractionDigits: 2 });

// ticks are round numbers from the lowest to the highest value, with zero.
export function ticks(low: number, high: number): number[] {
  const min = Math.min(0, low),
    max = Math.max(0, high);
  if (min === max) return [0, 1];
  const raw = (max - min) / 4;
  const power = 10 ** Math.floor(Math.log10(raw));
  const step =
    [1, 2, 2.5, 5, 10].map((m) => m * power).find((s) => s >= raw) ?? raw;
  const out: number[] = [];
  for (let n = Math.floor(min / step); n <= Math.ceil(max / step); n++)
    out.push(Number((n * step).toPrecision(12)));
  return out;
}

function Chart(p: Props) {
  const box = useRef<HTMLDivElement>(null);
  const [size, setSize] = useState({ w: 480, h: 200 });
  const [at, setAt] = useState<number | null>(null);
  const [asTable, setAsTable] = useState(false);
  useEffect(() => {
    if (!box.current) return;
    const o = new ResizeObserver(([e]) =>
      setSize({
        w: Math.max(120, e.contentRect.width),
        h: Math.max(80, e.contentRect.height),
      }),
    );
    o.observe(box.current);
    return () => o.disconnect();
  }, [asTable]);
  const rows = list(p, "rows").filter(
    (r): r is Record<string, unknown> => !!r && typeof r === "object",
  );
  const first = rows[0] ?? {};
  const x =
    text(p, "x") ||
    Object.keys(first).find((k) => typeof first[k] !== "number") ||
    Object.keys(first)[0] ||
    "";
  const named = list(p, "y").map(asText);
  const series = (
    named.length
      ? named
      : Object.keys(first).filter(
          (k) => k !== x && typeof first[k] === "number",
        )
  ).slice(0, 8);
  const kind = text(p, "kind");
  const values = rows.map((r) =>
    series.map((s) => {
      const v = r[s];
      return v === null || v === undefined || v === "" || isNaN(Number(v))
        ? null
        : Number(v);
    }),
  );
  const flat = values.flat().filter((v): v is number => v !== null);
  const marks = ticks(
    flat.reduce((a, b) => Math.min(a, b), 0),
    flat.reduce((a, b) => Math.max(a, b), 0),
  );
  const axis = Math.max(Math.abs(marks[0]), Math.abs(marks[marks.length - 1]));
  const label = (n: number) => (axis >= 10_000 ? compact : full).format(n);
  const left = Math.max(...marks.map((m) => label(m).length)) * 7 + 10,
    top = 8,
    base = 22;
  const wide = size.w - left - 8,
    tall = size.h - top - base;
  const low = marks[0],
    high = marks[marks.length - 1];
  const py = (v: number) => top + tall * (1 - (v - low) / (high - low || 1));
  const band = wide / Math.max(1, rows.length);
  const px = (i: number) => left + band * (i + 0.5);
  // Labels that would touch are left out, evenly.
  const longest = Math.max(1, ...rows.map((r) => asText(r[x]).length));
  const every = Math.max(1, Math.ceil((Math.min(longest, 14) * 7 + 10) / band));
  const bar = Math.max(
    1,
    Math.min(
      24,
      (band * 0.8 - 2 * (series.length - 1)) / Math.max(1, series.length),
    ),
  );
  const heading = text(p, "title");
  const segments = (s: number) => {
    // A gap in the data is a gap in the line.
    const out: number[][] = [[]];
    values.forEach((row, i) =>
      row[s] === null ? out.push([]) : out[out.length - 1].push(i),
    );
    return out.filter((g) => g.length);
  };
  return (
    <figure className="wv-chart">
      <figcaption>
        <strong>{heading}</strong>
        {rows.length > 0 && (
          <button type="button" onClick={() => setAsTable(!asTable)}>
            {asTable ? "Show Chart" : "Show Table"}
          </button>
        )}
      </figcaption>
      {series.length > 1 && !asTable && (
        <ul className="wv-legend">
          {series.map((s, i) => (
            <li key={s}>
              <i style={{ background: `var(--series-${i + 1})` }} />
              {title(s)}
            </li>
          ))}
        </ul>
      )}
      {rows.length === 0 ? (
        <p className="wv-empty">Nothing to show</p>
      ) : asTable ? (
        <div
          className="wv-scroll"
          tabIndex={0}
          role="region"
          aria-label={heading || p.c.id}
        >
          <table>
            <thead>
              <tr>
                {[x, ...series].map((s) => (
                  <th key={s} scope="col">
                    {title(s)}
                  </th>
                ))}
              </tr>
            </thead>
            <tbody>
              {rows.map((r, i) => (
                <tr key={i}>
                  <td>{asText(r[x])}</td>
                  {values[i].map((v, s) => (
                    <td key={s} className="number">
                      {v === null ? "" : full.format(v)}
                    </td>
                  ))}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      ) : (
        <div
          className="wv-plot"
          ref={box}
          tabIndex={0}
          role="img"
          aria-label={`${heading || "Chart"}: ${series.map(title).join(", ")} for ${rows.length} rows`}
          onPointerMove={(e) => {
            const r = e.currentTarget.getBoundingClientRect();
            const i = Math.floor((e.clientX - r.left - left) / band);
            setAt(i >= 0 && i < rows.length ? i : null);
          }}
          onPointerLeave={() => setAt(null)}
          onBlur={() => setAt(null)}
          onKeyDown={(e) => {
            const d =
              e.key === "ArrowRight" ? 1 : e.key === "ArrowLeft" ? -1 : 0;
            if (!d) return;
            e.preventDefault();
            setAt((n) =>
              Math.max(0, Math.min(rows.length - 1, n === null ? 0 : n + d)),
            );
          }}
        >
          <svg width={size.w} height={size.h} aria-hidden="true">
            {marks.map((m) => (
              <g key={m}>
                <line
                  x1={left}
                  x2={size.w - 8}
                  y1={py(m)}
                  y2={py(m)}
                  className={m === 0 ? "base" : "grid"}
                />
                <text x={left - 6} y={py(m) + 4} textAnchor="end">
                  {label(m)}
                </text>
              </g>
            ))}
            {rows.map(
              (r, i) =>
                i % every === 0 && (
                  <text key={i} x={px(i)} y={size.h - 5} textAnchor="middle">
                    {asText(r[x]).slice(0, 14)}
                  </text>
                ),
            )}
            {at !== null && kind !== "bar" && (
              <line
                x1={px(at)}
                x2={px(at)}
                y1={top}
                y2={top + tall}
                className="base"
              />
            )}
            {kind === "bar"
              ? values.map((row, i) =>
                  row.map((v, s) => {
                    if (v === null) return null;
                    const x0 =
                      px(i) -
                      (series.length * bar + (series.length - 1) * 2) / 2 +
                      s * (bar + 2);
                    const y0 = py(0),
                      y1 = py(v);
                    const r = Math.min(4, bar / 2, Math.abs(y1 - y0));
                    const d = y1 < y0 ? r : -r;
                    return (
                      <path
                        key={`${i}-${s}`}
                        fill={`var(--series-${s + 1})`}
                        opacity={at === null || at === i ? 1 : 0.55}
                        d={`M${x0},${y0}V${y1 + d}Q${x0},${y1} ${x0 + r},${y1}H${x0 + bar - r}Q${x0 + bar},${y1} ${x0 + bar},${y1 + d}V${y0}Z`}
                      />
                    );
                  }),
                )
              : series.map((_, s) =>
                  segments(s).map((g, n) => {
                    const points = g
                      .map((i) => `${px(i)},${py(values[i][s]!)}`)
                      .join("L");
                    return (
                      <g key={`${s}-${n}`}>
                        {kind === "area" && (
                          <path
                            d={`M${px(g[0])},${py(0)}L${points}L${px(g[g.length - 1])},${py(0)}Z`}
                            fill={`var(--series-${s + 1})`}
                            opacity={0.1}
                          />
                        )}
                        <path
                          d={"M" + points}
                          fill="none"
                          stroke={`var(--series-${s + 1})`}
                          strokeWidth={2}
                          strokeLinejoin="round"
                          strokeLinecap="round"
                        />
                        {g.length === 1 && (
                          <circle
                            cx={px(g[0])}
                            cy={py(values[g[0]][s]!)}
                            r={4}
                            fill={`var(--series-${s + 1})`}
                          />
                        )}
                      </g>
                    );
                  }),
                )}
            {at !== null &&
              kind !== "bar" &&
              values[at]?.map(
                (v, s) =>
                  v !== null && (
                    <circle
                      key={s}
                      cx={px(at)}
                      cy={py(v)}
                      r={4}
                      className="dot"
                      fill={`var(--series-${s + 1})`}
                    />
                  ),
              )}
          </svg>
          {at !== null && rows[at] && (
            <div
              className="wv-tip"
              role="status"
              style={
                px(at) > size.w / 2
                  ? { right: size.w - px(at) + 12 }
                  : { left: px(at) + 12 }
              }
            >
              <strong>{asText(rows[at][x])}</strong>
              {series.map((s, i) => (
                <span key={s}>
                  <i style={{ background: `var(--series-${i + 1})` }} />
                  {title(s)}
                  <b>
                    {values[at][i] === null
                      ? "none"
                      : full.format(values[at][i]!)}
                  </b>
                </span>
              ))}
            </div>
          )}
        </div>
      )}
    </figure>
  );
}

function Statistic(p: Props) {
  const v = p.engine.prop(p.c, "value");
  return (
    <div className="wv-statistic">
      <span>{text(p, "label")}</span>
      <strong>{typeof v === "number" ? full.format(v) : asText(v)}</strong>
      {text(p, "note") && <small>{text(p, "note")}</small>}
    </div>
  );
}

const safeSource = (src: string) =>
  /^(https:|data:image\/|blob:|\.\/)/.test(src) ? src : "";

function Picture(p: Props) {
  const src = safeSource(text(p, "src"));
  if (!src) return <div className="wv-picture empty">Image</div>;
  const img = (
    <img
      src={src}
      alt={text(p, "alt")}
      style={{ objectFit: text(p, "fit") === "cover" ? "cover" : "contain" }}
    />
  );
  return p.c.events?.click?.length ? (
    <button
      type="button"
      className="wv-picture"
      onClick={() => void p.engine.emit(p.c.id, "click")}
    >
      {img}
    </button>
  ) : (
    <div className="wv-picture">{img}</div>
  );
}

const Badge = (p: Props) => (
  <span className={"wv-badge " + text(p, "tone")}>{text(p, "text")}</span>
);
const Divider = () => <hr className="wv-divider" />;

function Button(p: Props) {
  const [busy, setBusy] = useState(false);
  const [asking, setAsking] = useState(false);
  const question = text(p, "confirm");
  async function go() {
    setAsking(false);
    setBusy(true);
    try {
      await p.engine.emit(p.c.id, "click");
    } finally {
      setBusy(false);
    }
  }
  return (
    <>
      <button
        type="button"
        className={"wv-button " + text(p, "tone")}
        disabled={busy || flag(p, "disabled")}
        aria-busy={busy || undefined}
        onClick={() => (question ? setAsking(true) : void go())}
      >
        {text(p, "label")}
      </button>
      {asking && (
        <Sheet title={question} close={() => setAsking(false)}>
          <div className="wv-answers">
            <button
              type="button"
              className="wv-button plain"
              onClick={() => setAsking(false)}
            >
              Cancel
            </button>
            <button
              type="button"
              className={"wv-button " + text(p, "tone")}
              onClick={() => void go()}
            >
              {text(p, "label")}
            </button>
          </div>
        </Sheet>
      )}
    </>
  );
}

// Sheet is a dialog over the page: Escape closes it, and focus stays in it.
export function Sheet({
  title,
  close,
  children,
}: {
  title: string;
  close: () => void;
  children: ReactNode;
}) {
  const ref = useRef<HTMLDialogElement>(null);
  useEffect(() => {
    const d = ref.current;
    if (d && !d.open) d.showModal();
  }, []);
  return (
    <dialog
      ref={ref}
      className="wv-sheet"
      aria-label={title}
      onCancel={(e) => {
        e.preventDefault();
        close();
      }}
    >
      <header>
        <h2>{title}</h2>
        <button type="button" aria-label="Close" onClick={close}>
          ×
        </button>
      </header>
      {children}
    </dialog>
  );
}

function Input(kind: "text" | "area" | "number" | "date"): View {
  return function InputView(p: Props) {
    const { engine, c } = p;
    const id = useId();
    const v = engine.output(c.id, "value");
    const change = (raw: string) => {
      const next = kind === "number" ? (raw === "" ? null : Number(raw)) : raw;
      engine.setLocal(c.id, "value", next);
      void engine.emit(c.id, "change", next);
    };
    const common = {
      id,
      value: asText(v),
      required: flag(p, "required"),
      disabled: flag(p, "disabled"),
    };
    const bound = (name: string) => {
      const n = engine.prop(c, name);
      return n === null || n === undefined || n === "" ? undefined : Number(n);
    };
    return (
      <div className={"wv-field" + (kind === "area" ? " area" : "")}>
        <label htmlFor={id}>
          {text(p, "label")}
          {common.required && <span aria-hidden="true"> *</span>}
        </label>
        {kind === "area" ? (
          <textarea {...common} onChange={(e) => change(e.target.value)} />
        ) : (
          <input
            {...common}
            type={kind}
            placeholder={kind === "text" ? text(p, "placeholder") : undefined}
            min={kind === "number" ? bound("min") : undefined}
            max={kind === "number" ? bound("max") : undefined}
            step={kind === "number" ? "any" : undefined}
            onChange={(e) => change(e.target.value)}
            onKeyDown={(e) => {
              // In a form, Enter submits the form instead.
              if (e.key !== "Enter" || !c.events?.submit?.length) return;
              e.preventDefault();
              void engine.emit(c.id, "submit", v);
            }}
          />
        )}
      </div>
    );
  };
}

function Select(p: Props) {
  const { engine, c } = p;
  const id = useId();
  const raw = engine.prop(c, "options");
  const options = (
    Array.isArray(raw) ? raw : asText(raw).split("\n").filter(Boolean)
  ).map((o) =>
    o && typeof o === "object"
      ? {
          value: (o as { value?: unknown }).value,
          label: asText(
            (o as { label?: unknown }).label ??
              (o as { value?: unknown }).value,
          ),
        }
      : { value: o, label: asText(o) },
  );
  const v = engine.output(c.id, "value");
  const at = options.findIndex((o) => asText(o.value) === asText(v));
  return (
    <div className="wv-field">
      <label htmlFor={id}>
        {text(p, "label")}
        {flag(p, "required") && <span aria-hidden="true"> *</span>}
      </label>
      <select
        id={id}
        value={at}
        required={flag(p, "required")}
        disabled={flag(p, "disabled")}
        onChange={(e) => {
          const next = options[Number(e.target.value)]?.value ?? "";
          engine.setLocal(c.id, "value", next);
          void engine.emit(c.id, "change", next);
        }}
      >
        <option value={-1}>{text(p, "placeholder")}</option>
        {options.map((o, i) => (
          <option key={i} value={i}>
            {o.label}
          </option>
        ))}
      </select>
    </div>
  );
}

function Checkbox(p: Props) {
  const { engine, c } = p;
  return (
    <label className="wv-check">
      <input
        type="checkbox"
        checked={!!engine.output(c.id, "value")}
        disabled={flag(p, "disabled")}
        onChange={(e) => {
          engine.setLocal(c.id, "value", e.target.checked);
          void engine.emit(c.id, "change", e.target.checked);
        }}
      />
      {text(p, "label")}
    </label>
  );
}

function Card(p: Props) {
  const heading = text(p, "title");
  return (
    <section className="wv-card" aria-label={heading || undefined}>
      {heading && <h2>{heading}</h2>}
      {p.grid()}
    </section>
  );
}

function Tabs(p: Props) {
  const { engine, c } = p;
  const names = list(p, "tabs").map(asText);
  const active = Math.max(
    0,
    Math.min(names.length - 1, Number(engine.output(c.id, "active")) || 0),
  );
  const open = (i: number) => {
    engine.setLocal(c.id, "active", i);
    void engine.emit(c.id, "change", i);
  };
  const id = useId();
  return (
    <section className="wv-tabs">
      <div role="tablist">
        {names.map((n, i) => (
          <button
            key={i}
            type="button"
            role="tab"
            id={`${id}-${i}`}
            aria-selected={i === active}
            aria-controls={id}
            tabIndex={i === active ? 0 : -1}
            onClick={() => open(i)}
            onKeyDown={(e) => {
              const d =
                e.key === "ArrowRight" ? 1 : e.key === "ArrowLeft" ? -1 : 0;
              if (!d) return;
              const next = (i + d + names.length) % names.length;
              open(next);
              (
                e.currentTarget.parentElement?.children[next] as HTMLElement
              )?.focus();
            }}
          >
            {n}
          </button>
        ))}
      </div>
      <div role="tabpanel" id={id} aria-labelledby={`${id}-${active}`}>
        {p.grid(active)}
      </div>
    </section>
  );
}

function Form(p: Props) {
  const { engine, c } = p;
  const [busy, setBusy] = useState(false);
  const heading = text(p, "title");
  return (
    <form
      className="wv-card wv-form"
      aria-label={heading || undefined}
      onSubmit={async (e) => {
        e.preventDefault();
        if (busy || p.editing) return;
        setBusy(true);
        try {
          await engine.emit(c.id, "submit", engine.output(c.id, "values"));
          if (flag(p, "reset")) engine.reset(c.id);
        } finally {
          setBusy(false);
        }
      }}
    >
      {heading && <h2>{heading}</h2>}
      {p.grid()}
      <button className="wv-button primary" disabled={busy}>
        {text(p, "submit")}
      </button>
    </form>
  );
}

function DialogView(p: Props) {
  const { engine, c } = p;
  const heading = text(p, "title");
  // The editor shows dialogs below the page, to work on them.
  if (p.editing)
    return (
      <section className="wv-card" aria-label={heading}>
        <h2>{heading}</h2>
        {p.grid()}
      </section>
    );
  if (!engine.output(c.id, "open")) return null;
  return (
    <Sheet
      title={heading}
      close={() => {
        engine.setLocal(c.id, "open", false);
        void engine.emit(c.id, "close");
      }}
    >
      {p.grid()}
    </Sheet>
  );
}

export const views: Record<string, View> = {
  text: Text,
  table: Table,
  chart: Chart,
  statistic: Statistic,
  image: Picture,
  badge: Badge,
  divider: Divider,
  button: Button,
  textInput: Input("text"),
  textArea: Input("area"),
  numberInput: Input("number"),
  date: Input("date"),
  select: Select,
  checkbox: Checkbox,
  card: Card,
  tabs: Tabs,
  form: Form,
  dialog: DialogView,
};
