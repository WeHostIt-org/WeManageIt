// TextResults is the search page's Logs, Executions, Scripts, Audit and
// Alerts & incidents tabs (docs/design/search.md §8.5): a time range, a
// histogram of matches that zooms by dragging, and the matching lines in a
// virtualized list with their match spans marked. Logs and audit can
// follow new lines live over Server-Sent Events.
import {
  useEffect,
  useId,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from "react";
import {
  AlertOctagon,
  AlertTriangle,
  ArrowDown,
  Bug,
  Info,
  Radio,
  type LucideIcon,
} from "lucide-react";
import { ErrorBox } from "../../components/ui";
import { message } from "../../lib/api";
import {
  durationMs,
  relativeMs,
  type Destination,
  type Histogram,
  type Span,
  type TailLine,
  type TextItem,
  type TextSearchPage,
} from "../../lib/search";
import { searchGet, SearchError } from "./client";
import { Marked } from "./parts";
import { formatDate, formatDateTime, formatTime } from "../../lib/datetime";

type Row = {
  key: string;
  at: string;
  level?: string;
  title?: string;
  line: string;
  server?: string;
  matches?: Span[];
  item?: TextItem;
  // A marker row: "Skipped 40 lines" under sampling.
  marker?: string;
};

const ROW = 26,
  // How many live lines are kept; older ones scroll away.
  LIVE_LIMIT = 5000;
const ranges = ["-15m", "-1h", "-24h", "-7d"];
const rangeLabels: Record<string, string> = {
  "-15m": "15 minutes",
  "-1h": "1 hour",
  "-24h": "24 hours",
  "-7d": "7 days",
};

const levelIcons: Record<string, LucideIcon> = {
  error: AlertOctagon,
  fatal: AlertOctagon,
  critical: AlertOctagon,
  warn: AlertTriangle,
  warning: AlertTriangle,
  info: Info,
  debug: Bug,
};
// Level is shown by an icon and its word, never colour alone.
function Level({ level }: { level?: string }) {
  if (!level) return <span className="text-level" />;
  const l = level.toLowerCase();
  const Icon = levelIcons[l] ?? Info;
  return (
    <span
      className={
        "text-level level-" + (levelIcons[l] ? l.replace(/ing$/, "") : "other")
      }
    >
      <Icon size={14} aria-hidden="true" />
      {/* A data value: shown as the source gives it. */}
      {level}
    </span>
  );
}

const rowOf = (it: TextItem): Row => ({
  key: it.source + "/" + it.id,
  at: it.at,
  level: it.level,
  title: it.title,
  line: it.line,
  server: it.server?.name,
  matches: it.matches,
  item: it,
});

// toLocalInput writes a time for a datetime-local input.
const toLocalInput = (iso: string) => {
  const d = new Date(iso);
  if (isNaN(d.getTime())) return "";
  const off = d.getTimezoneOffset() * 60000;
  return new Date(d.getTime() - off).toISOString().slice(0, 16);
};

export default function TextResults({
  q,
  from,
  to,
  live: liveCapable,
  onRange,
  onOpen,
  onError,
}: {
  q: string;
  from: string;
  to: string;
  // Whether the tab's sources can be followed live (logs and audit).
  live: boolean;
  onRange: (from: string, to: string) => void;
  onOpen: (d: Destination) => void;
  onError: (e: SearchError | null) => void;
}) {
  const [page, setPage] = useState<TextSearchPage | null>(null),
    [loading, setLoading] = useState(false),
    [older, setOlder] = useState(false),
    [error, setError] = useState(""),
    [live, setLive] = useState(false),
    [liveRows, setLiveRows] = useState<Row[]>([]),
    [held, setHeld] = useState<Row[]>([]),
    [follow, setFollow] = useState(true),
    [tail, setTail] = useState(""),
    [absFrom, setAbsFrom] = useState(""),
    [absTo, setAbsTo] = useState("");
  const range = from || "-24h";
  // Chronological (newest at the bottom) where lines can arrive live.
  const chrono = liveCapable;
  useEffect(() => {
    setAbsFrom(relativeMs(range) === null ? toLocalInput(range) : "");
    setAbsTo(to ? toLocalInput(to) : "");
  }, [range, to]);
  const params = (cursor?: string) => {
    const p = new URLSearchParams({ q, from: range });
    if (to) p.set("to", to);
    if (cursor) p.set("cursor", cursor);
    else p.set("histogram", "1");
    return "/search/text?" + p.toString();
  };
  useEffect(() => {
    setPage(null);
    setLiveRows([]);
    setHeld([]);
    if (!q.trim()) return;
    const ctl = new AbortController();
    setLoading(true);
    searchGet<TextSearchPage>(params(), ctl.signal)
      .then((p) => {
        setPage(p);
        setError("");
        onError(null);
      })
      .catch((e) => {
        if (ctl.signal.aborted) return;
        setError(e instanceof Error ? message(e) : "Search failed");
        if (e instanceof SearchError && e.status === 400) onError(e);
      })
      .finally(() => !ctl.signal.aborted && setLoading(false));
    return () => ctl.abort();
  }, [q, range, to]);
  async function searchOlder() {
    if (!page?.nextCursor) return;
    setOlder(true);
    try {
      const next = await searchGet<TextSearchPage>(params(page.nextCursor));
      setPage({
        ...page,
        items: [...page.items, ...next.items],
        partial: next.partial,
        nextCursor: next.nextCursor,
        notes: [...new Set([...page.notes, ...next.notes])],
      });
    } catch (e) {
      setError(e instanceof Error ? message(e) : "Search failed");
    } finally {
      setOlder(false);
    }
  }
  // Live: follow new matching lines. Lines that arrive while the reader
  // has scrolled up are held, and counted, until they come back down.
  const followRef = useRef(follow);
  followRef.current = follow;
  useEffect(() => {
    if (!live || !q.trim()) return;
    const es = new EventSource("/api/search/tail?q=" + encodeURIComponent(q));
    setTail("Connecting…");
    const add = (r: Row) => {
      if (followRef.current)
        setLiveRows((rows) => [...rows, r].slice(-LIVE_LIMIT));
      else setHeld((h) => [...h, r].slice(-LIVE_LIMIT));
    };
    es.addEventListener("open", () =>
      setTail("Live: new lines appear as they arrive."),
    );
    es.addEventListener("line", (e) => {
      const l = JSON.parse((e as MessageEvent).data) as TailLine;
      add({
        key: "live/" + l.id,
        at: l.at,
        level: l.level,
        line: l.line,
        server: l.labels?.server_name ?? l.labels?.server,
        matches: l.matches,
      });
    });
    es.addEventListener("skipped", (e) => {
      const { count } = JSON.parse((e as MessageEvent).data) as {
        count: number;
      };
      add({
        key: "skip/" + Date.now() + Math.random(),
        at: new Date().toISOString(),
        line: "",
        marker: `Skipped ${count} lines`,
      });
    });
    es.addEventListener("end", (e) => {
      const { reason } = JSON.parse((e as MessageEvent).data) as {
        reason: string;
      };
      setTail("Live tail ended: " + reason);
      setLive(false);
      es.close();
    });
    es.onerror = () => {
      // EventSource reconnects by itself; say so rather than fail silently.
      if (es.readyState === EventSource.CONNECTING) setTail("Reconnecting…");
      else if (es.readyState === EventSource.CLOSED) {
        setTail("The live tail could not be opened.");
        setLive(false);
      }
    };
    return () => es.close();
  }, [live, q]);
  const rows = useMemo(() => {
    const found = (page?.items ?? []).map(rowOf);
    return chrono ? [...found.reverse(), ...liveRows] : found;
  }, [page, liveRows, chrono]);
  return (
    <div className="text-results">
      <div className="text-tools" role="group" aria-label="Time range">
        <div className="segmented" role="radiogroup" aria-label="Relative time">
          {ranges.map((r) => (
            <button
              key={r}
              type="button"
              role="radio"
              aria-checked={range === r && !to}
              onClick={() => onRange(r, "")}
            >
              {rangeLabels[r]}
            </button>
          ))}
        </div>
        <form
          className="text-absolute"
          onSubmit={(e) => {
            e.preventDefault();
            if (!absFrom) return;
            onRange(
              new Date(absFrom).toISOString(),
              absTo ? new Date(absTo).toISOString() : "",
            );
          }}
        >
          <label className="inline-label">
            From
            <input
              type="datetime-local"
              value={absFrom}
              onChange={(e) => setAbsFrom(e.target.value)}
            />
          </label>
          <label className="inline-label">
            To
            <input
              type="datetime-local"
              value={absTo}
              onChange={(e) => setAbsTo(e.target.value)}
            />
          </label>
          <button disabled={!absFrom}>Apply</button>
        </form>
        {liveCapable && (
          <button
            type="button"
            className="search-toggle"
            aria-pressed={live}
            onClick={() => {
              setLive(!live);
              setFollow(true);
              if (live) setTail("");
            }}
          >
            <Radio size={16} aria-hidden="true" />
            Live
          </button>
        )}
      </div>
      {page?.histogram && page.histogram.counts.length > 0 && (
        <HistogramChart
          histogram={page.histogram}
          onZoom={(a, b) => onRange(a, b)}
        />
      )}
      <ErrorBox error={error} />
      {page?.notes.map((n) => (
        <p className="notice" key={n}>
          {n}
        </p>
      ))}
      {page?.partial && (
        <div className="notice text-partial">
          Showing the newest matches; the search stopped after 3 s.
          {page.nextCursor && (
            <button type="button" onClick={searchOlder} disabled={older}>
              {older ? "Searching…" : "Search Older"}
            </button>
          )}
        </div>
      )}
      <Lines
        rows={rows}
        chrono={chrono}
        live={live}
        follow={follow}
        onFollow={(f) => {
          setFollow(f);
          if (f && held.length) {
            setLiveRows((r) => [...r, ...held].slice(-LIVE_LIMIT));
            setHeld([]);
          }
        }}
        held={held.length}
        onOpen={(it) => {
          // Scripts open their Action, Flow or App; others follow their link.
          if (it.source === "scripts" && it.fields?.kind && it.fields?.id)
            return onOpen({
              kind: "hit",
              hit: {
                type: it.fields.kind,
                id: it.fields.id,
                name: it.title || it.line,
                context: [],
                nav: {},
                source: "scripts",
              },
            });
          if (it.link) onOpen({ kind: "link", hash: it.link });
        }}
        olderButton={
          !page?.partial && page?.nextCursor ? (
            <button type="button" onClick={searchOlder} disabled={older}>
              {older ? "Searching…" : "Search Older"}
            </button>
          ) : null
        }
      />
      <p className="search-status" role="status">
        {loading
          ? "Searching…"
          : tail ||
            (page && !rows.length ? "No matches in this time range." : "")}
      </p>
    </div>
  );
}

// Lines draws only the rows in view, so tens of thousands stay quick.
function Lines({
  rows,
  chrono,
  live,
  follow,
  held,
  onFollow,
  onOpen,
  olderButton,
}: {
  rows: Row[];
  chrono: boolean;
  live: boolean;
  follow: boolean;
  held: number;
  onFollow: (follow: boolean) => void;
  onOpen: (it: TextItem) => void;
  olderButton: ReactNode;
}) {
  const box = useRef<HTMLDivElement>(null),
    [top, setTop] = useState(0),
    [height, setHeight] = useState(480);
  useEffect(() => {
    const el = box.current;
    if (!el) return;
    const ro = new ResizeObserver(() => setHeight(el.clientHeight));
    ro.observe(el);
    return () => ro.disconnect();
  }, [rows.length > 0]);
  // Following keeps the newest line in view.
  useEffect(() => {
    const el = box.current;
    if (el && chrono && follow) el.scrollTop = el.scrollHeight;
  }, [rows.length, chrono, follow]);
  if (!rows.length)
    return olderButton ? <div className="text-older">{olderButton}</div> : null;
  const first = Math.max(0, Math.floor(top / ROW) - 10),
    last = Math.min(rows.length, Math.ceil((top + height) / ROW) + 10);
  return (
    <div className="text-lines-frame">
      {chrono && olderButton && <div className="text-older">{olderButton}</div>}
      <div
        className="text-lines"
        ref={box}
        tabIndex={0}
        role="list"
        aria-label="Matching lines"
        onScroll={(e) => {
          const el = e.currentTarget;
          setTop(el.scrollTop);
          if (chrono && live) {
            const bottom =
              el.scrollHeight - el.clientHeight - el.scrollTop < ROW;
            if (bottom !== follow) onFollow(bottom);
          }
        }}
      >
        <div style={{ height: rows.length * ROW, position: "relative" }}>
          {rows.slice(first, last).map((r, i) => {
            const n = first + i;
            const openable =
              !!r.item &&
              (!!r.item.link ||
                (r.item.source === "scripts" && !!r.item.fields?.id));
            const body = r.marker ? (
              <span className="text-marker">{r.marker}</span>
            ) : (
              <>
                <time dateTime={r.at}>{formatDateTime(r.at)}</time>
                <Level level={r.level} />
                {r.server && <span className="text-server">{r.server}</span>}
                <span className="text-line">
                  {r.title && <strong>{r.title} </strong>}
                  <Marked text={r.line} spans={r.matches} />
                </span>
              </>
            );
            return (
              <div
                key={r.key}
                role="listitem"
                aria-setsize={rows.length}
                aria-posinset={n + 1}
                className="text-row"
                style={{ top: n * ROW, height: ROW }}
              >
                {openable ? (
                  <button
                    type="button"
                    className="text-open"
                    onClick={() => onOpen(r.item!)}
                  >
                    {body}
                  </button>
                ) : (
                  body
                )}
              </div>
            );
          })}
        </div>
      </div>
      {!chrono && olderButton && (
        <div className="text-older">{olderButton}</div>
      )}
      {live && !follow && (
        <button
          type="button"
          className="text-paused"
          onClick={() => onFollow(true)}
        >
          <ArrowDown size={16} aria-hidden="true" />
          Paused: {held} new {held === 1 ? "line" : "lines"}
        </button>
      )}
    </div>
  );
}

// HistogramChart draws matches over time. Dragging across it zooms the
// time range to the buckets covered; the range picker does the same from
// the keyboard, and Show data lists every bucket.
function HistogramChart({
  histogram,
  onZoom,
}: {
  histogram: Histogram;
  onZoom: (from: string, to: string) => void;
}) {
  const W = 640,
    H = 120,
    left = 36,
    bottom = 20,
    top = 6;
  const svg = useRef<SVGSVGElement>(null),
    [drag, setDrag] = useState<{ a: number; b: number } | null>(null),
    id = useId();
  const counts = histogram.counts,
    stepMs = durationMs(histogram.step) || 60000,
    start = new Date(histogram.from).getTime(),
    max = Math.max(1, ...counts),
    band = (W - left) / counts.length;
  const at = (i: number) => new Date(start + i * stepMs);
  const label = (d: Date) =>
    stepMs >= 86400000
      ? formatDate(d)
      : formatTime(d, { hour: "2-digit", minute: "2-digit" });
  const bucketAt = (clientX: number) => {
    const r = svg.current!.getBoundingClientRect();
    const x = ((clientX - r.left) / r.width) * W - left;
    return Math.max(0, Math.min(counts.length - 1, Math.floor(x / band)));
  };
  const total = counts.reduce((a, b) => a + b, 0);
  const every = Math.ceil(counts.length / 8);
  return (
    <figure className="line-chart text-histogram">
      <svg
        ref={svg}
        viewBox={`0 0 ${W} ${H}`}
        role="img"
        aria-label={`Matches over time: ${total} in ${counts.length} intervals of ${histogram.step}. Drag across the chart to zoom in.`}
        onPointerDown={(e) => {
          e.currentTarget.setPointerCapture(e.pointerId);
          const b = bucketAt(e.clientX);
          setDrag({ a: b, b });
        }}
        onPointerMove={(e) =>
          drag && setDrag({ ...drag, b: bucketAt(e.clientX) })
        }
        onPointerUp={() => {
          if (!drag) return;
          const a = Math.min(drag.a, drag.b),
            b = Math.max(drag.a, drag.b);
          setDrag(null);
          // A click zooms to its one interval; a drag to those it covers.
          onZoom(at(a).toISOString(), at(b + 1).toISOString());
        }}
        onPointerCancel={() => setDrag(null)}
      >
        <line
          className="chart-grid"
          x1={left}
          x2={W}
          y1={H - bottom}
          y2={H - bottom}
        />
        <text className="chart-axis" x={left - 6} y={top + 8} textAnchor="end">
          {max}
        </text>
        <text
          className="chart-axis"
          x={left - 6}
          y={H - bottom}
          textAnchor="end"
        >
          0
        </text>
        {counts.map((c, i) => {
          const h = (c / max) * (H - top - bottom);
          return (
            <g key={i}>
              <rect
                className="chart-bar series-0"
                x={left + i * band + 0.5}
                y={H - bottom - h}
                width={Math.max(1, band - 1)}
                height={h}
              >
                <title>{`${label(at(i))}: ${c}`}</title>
              </rect>
              {i % every === 0 && (
                <text
                  className="chart-axis"
                  x={left + i * band + band / 2}
                  y={H - 4}
                  textAnchor="middle"
                >
                  {label(at(i))}
                </text>
              )}
            </g>
          );
        })}
        {drag && (
          <rect
            className="text-zoom"
            x={left + Math.min(drag.a, drag.b) * band}
            y={top}
            width={(Math.abs(drag.b - drag.a) + 1) * band}
            height={H - top - bottom}
          />
        )}
      </svg>
      <figcaption>
        <details className="chart-data">
          <summary>Show Data</summary>
          <div className="table-scroll">
            <table aria-describedby={id}>
              <caption className="sr-only" id={id}>
                Matches per interval
              </caption>
              <thead>
                <tr>
                  <th scope="col">From</th>
                  <th scope="col">Matches</th>
                </tr>
              </thead>
              <tbody>
                {counts.map((c, i) => (
                  <tr key={i}>
                    <th scope="row">{formatDateTime(at(i))}</th>
                    <td>{c.toLocaleString()}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </details>
      </figcaption>
    </figure>
  );
}
