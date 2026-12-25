// Logs (design §2.1): lines with a level icon and word, time, labels,
// wrap, JSON prettify, dedupe, newest or oldest first, highlights from the
// matches field, "show context" and a link to the trace by trace id.
import { useMemo, useState, type ReactNode } from "react";
import {
  OctagonAlert,
  AlertTriangle,
  Bug,
  ChevronDown,
  ChevronRight,
  CircleHelp,
  Footprints,
  Info,
  XCircle,
} from "lucide-react";
import type { Field, Frame } from "../lib/frames";
import { dateTimeIso } from "../lib/units";
import { PanelFigure } from "./common";
import type { LogRow, PanelProps } from "./types";
import { canRelate } from "../inventory";

export type Level =
  "critical" | "error" | "warning" | "info" | "debug" | "trace" | "unknown";

export function normalizeLevel(s: unknown): Level {
  const v = String(s ?? "")
    .toLowerCase()
    .trim();
  if (/^(crit|critical|fatal|emerg|emergency|alert|panic)/.test(v))
    return "critical";
  if (/^(err|eror|error|severe)/.test(v)) return "error";
  if (/^(warn|warning)/.test(v)) return "warning";
  if (/^(info|information|informational|notice)/.test(v)) return "info";
  if (/^(debug|dbug)/.test(v)) return "debug";
  if (/^(trace|verbose)/.test(v)) return "trace";
  // Syslog and OTLP severity numbers.
  const n = Number(v);
  if (v !== "" && Number.isFinite(n)) {
    if (n >= 21) return "critical";
    if (n >= 17) return "error";
    if (n >= 13) return "warning";
    if (n >= 9) return "info";
    if (n >= 5) return "debug";
    if (n >= 1) return "trace";
  }
  return "unknown";
}

const levelInfo: Record<Level, { word: string; Icon: typeof Info }> = {
  critical: { word: "Critical", Icon: OctagonAlert },
  error: { word: "Error", Icon: XCircle },
  warning: { word: "Warning", Icon: AlertTriangle },
  info: { word: "Info", Icon: Info },
  debug: { word: "Debug", Icon: Bug },
  trace: { word: "Trace", Icon: Footprints },
  unknown: { word: "Unknown", Icon: CircleHelp },
};

type Row = LogRow & {
  levelNorm: Level;
  matches?: { start: number; end: number }[];
  dup: number;
};

const pick = (
  frame: Frame,
  names: string[],
  type?: string,
): Field | undefined =>
  frame.fields.find(
    (f) => names.includes(f.name) && (!type || f.type === type),
  ) ?? undefined;

// logRows reads log frames into rows (exported for tests).
export function logRows(frames: Frame[]): Row[] {
  const out: Row[] = [];
  for (const frame of frames) {
    const time =
      pick(frame, ["timestamp", "Time", "time", "ts"]) ??
      frame.fields.find((f) => f.type === "time");
    const body =
      pick(frame, ["body", "Line", "line", "message", "msg", "_msg"]) ??
      frame.fields.find((f) => f.type === "string");
    if (!body) continue;
    const sev = pick(frame, [
      "severity",
      "level",
      "detected_level",
      "severity_text",
    ]);
    const labels = pick(frame, ["labels", "attributes"]);
    const traceId = pick(frame, ["traceId", "trace_id", "traceID"]);
    const id = pick(frame, ["id", "uid"]);
    const matches = pick(frame, ["matches"]);
    for (let i = 0; i < body.values.length; i++) {
      const lab: Record<string, string> = {};
      const lv = labels?.values[i];
      if (lv && typeof lv === "object")
        for (const [k, v] of Object.entries(lv))
          lab[k] = typeof v === "string" ? v : JSON.stringify(v);
      // Label fields on the body field (Loki-style frames) count too.
      for (const [k, v] of Object.entries(body.labels ?? {})) lab[k] ??= v;
      const level =
        sev?.values[i] ?? lab.level ?? lab.severity ?? lab.detected_level ?? "";
      out.push({
        index: i,
        time: typeof time?.values[i] === "number" ? time.values[i] : 0,
        body:
          body.values[i] === null || body.values[i] === undefined
            ? ""
            : String(body.values[i]),
        level: String(level),
        levelNorm: normalizeLevel(level),
        labels: lab,
        traceId:
          (traceId?.values[i] ?? lab.traceId ?? lab.trace_id) || undefined,
        id:
          id?.values[i] !== undefined && id?.values[i] !== null
            ? String(id.values[i])
            : undefined,
        matches: Array.isArray(matches?.values[i])
          ? matches!.values[i]
          : undefined,
        frame,
        dup: 0,
      });
    }
  }
  return out;
}

export function dedupe(rows: Row[], strategy: string): Row[] {
  if (!strategy || strategy === "none") return rows;
  const sig = (b: string) =>
    strategy === "exact"
      ? b
      : strategy === "numbers"
        ? b.replace(/\d+(\.\d+)?/g, "0")
        : b.replace(/[\p{L}\p{N}]+/gu, "");
  const out: Row[] = [];
  for (const r of rows) {
    const last = out[out.length - 1];
    if (
      last &&
      last.levelNorm === r.levelNorm &&
      sig(last.body) === sig(r.body)
    )
      last.dup++;
    else out.push({ ...r, dup: 0 });
  }
  return out;
}

function Highlighted({
  text,
  matches,
}: {
  text: string;
  matches?: { start: number; end: number }[];
}) {
  if (!matches?.length) return <>{text}</>;
  const parts: ReactNode[] = [];
  let at = 0;
  const sorted = [...matches]
    .filter((m) => m && m.end > m.start)
    .sort((a, b) => a.start - b.start);
  sorted.forEach((m, k) => {
    const s = Math.max(at, m.start),
      e = Math.min(text.length, m.end);
    if (s > at) parts.push(text.slice(at, s));
    if (e > s) parts.push(<mark key={k}>{text.slice(s, e)}</mark>);
    at = Math.max(at, e);
  });
  if (at < text.length) parts.push(text.slice(at));
  return <>{parts}</>;
}

function prettify(body: string): string | null {
  const t = body.trim();
  if (!t.startsWith("{") && !t.startsWith("[")) return null;
  try {
    return JSON.stringify(JSON.parse(t), null, 2);
  } catch {
    return null;
  }
}

export default function LogsPanel(props: PanelProps) {
  const {
    frames,
    options = {},
    height,
    title,
    timeZone,
    onShowContext,
    onOpenTrace,
    onRelated,
  } = props;
  const [showTime, setShowTime] = useState<boolean>(options.showTime ?? true);
  const [showLabels, setShowLabels] = useState<boolean>(
    options.showLabels ?? false,
  );
  const [wrap, setWrap] = useState<boolean>(options.wrapLogMessage ?? false);
  const [pretty, setPretty] = useState<boolean>(
    options.prettifyLogMessage ?? false,
  );
  const [dedup, setDedup] = useState<string>(options.dedupStrategy ?? "none");
  const [order, setOrder] = useState<string>(options.sortOrder ?? "Descending");
  const [open, setOpen] = useState<Set<number>>(new Set());
  const all = useMemo(() => logRows(frames), [frames]);
  const rows = useMemo(() => {
    const sorted = [...all].sort((a, b) =>
      order === "Ascending" ? a.time - b.time : b.time - a.time,
    );
    return dedupe(sorted, dedup);
  }, [all, order, dedup]);
  // Labels every row shares are listed once above the lines.
  const common = useMemo(() => {
    if (!all.length) return {} as Record<string, string>;
    const c: Record<string, string> = { ...all[0].labels };
    for (const r of all)
      for (const k of Object.keys(c)) if (r.labels[k] !== c[k]) delete c[k];
    return c;
  }, [all]);
  const counts = useMemo(() => {
    const m: Partial<Record<Level, number>> = {};
    for (const r of all) m[r.levelNorm] = (m[r.levelNorm] ?? 0) + 1;
    return m;
  }, [all]);
  const LIMIT = 2000;
  const shown = rows.slice(0, LIMIT);
  const summary = all.length
    ? `${title}: ${all.length} log lines` +
      (all.length
        ? ` from ${dateTimeIso(Math.min(...all.map((r) => r.time)), timeZone)} to ${dateTimeIso(Math.max(...all.map((r) => r.time)), timeZone)}`
        : "") +
      ". " +
      (Object.entries(counts) as [Level, number][])
        .map(([l, n]) => `${levelInfo[l].word}: ${n}`)
        .join(", ") +
      "."
    : `${title}: no log lines.`;
  const toggle = (i: number) =>
    setOpen((s) => {
      const n = new Set(s);
      if (n.has(i)) n.delete(i);
      else n.add(i);
      return n;
    });
  const details = options.enableLogDetails !== false;
  return (
    <PanelFigure
      title={title}
      summary={summary}
      frames={frames}
      timeZone={timeZone}
      className="obs-logs"
    >
      <div className="obs-logs-bar" role="group" aria-label="Log display">
        <label>
          <input
            type="checkbox"
            checked={showTime}
            onChange={(e) => setShowTime(e.target.checked)}
          />{" "}
          Time
        </label>
        <label>
          <input
            type="checkbox"
            checked={showLabels}
            onChange={(e) => setShowLabels(e.target.checked)}
          />{" "}
          Labels
        </label>
        <label>
          <input
            type="checkbox"
            checked={wrap}
            onChange={(e) => setWrap(e.target.checked)}
          />{" "}
          Wrap lines
        </label>
        <label>
          <input
            type="checkbox"
            checked={pretty}
            onChange={(e) => setPretty(e.target.checked)}
          />{" "}
          Prettify JSON
        </label>
        <label>
          Dedupe{" "}
          <select value={dedup} onChange={(e) => setDedup(e.target.value)}>
            <option value="none">None</option>
            <option value="exact">Exact</option>
            <option value="numbers">Numbers</option>
            <option value="signature">Signature</option>
          </select>
        </label>
        <label>
          Order{" "}
          <select value={order} onChange={(e) => setOrder(e.target.value)}>
            <option value="Descending">Newest first</option>
            <option value="Ascending">Oldest first</option>
          </select>
        </label>
      </div>
      {options.showCommonLabels && Object.keys(common).length > 0 && (
        <p className="obs-logs-common">
          Common labels:{" "}
          {Object.entries(common).map(([k, v]) => (
            <span key={k} className="obs-label-pill">
              {k}={v}
            </span>
          ))}
        </p>
      )}
      <ol
        className={"obs-logs-list" + (wrap ? " wrap" : "")}
        style={{ maxHeight: Math.max(80, height - 70) }}
        aria-label={`${title} lines`}
      >
        {shown.map((r, i) => {
          const L = levelInfo[r.levelNorm];
          const body = pretty ? (prettify(r.body) ?? r.body) : r.body;
          const isOpen = open.has(i);
          const labelText = Object.entries(r.labels)
            .filter(([k]) => !(k in common) || !options.showCommonLabels)
            .map(([k, v]) => `${k}=${v}`);
          return (
            <li key={i} className={"obs-log-row level-" + r.levelNorm}>
              <div className="obs-log-line">
                {details ? (
                  <button
                    type="button"
                    className="obs-icon-button"
                    aria-expanded={isOpen}
                    aria-label={isOpen ? "Hide details" : "Show details"}
                    onClick={() => toggle(i)}
                  >
                    {isOpen ? (
                      <ChevronDown size={14} aria-hidden="true" />
                    ) : (
                      <ChevronRight size={14} aria-hidden="true" />
                    )}
                  </button>
                ) : null}
                <span className={"obs-log-level level-" + r.levelNorm}>
                  <L.Icon size={14} aria-hidden="true" />
                  {L.word}
                </span>
                {showTime && (
                  <time dateTime={new Date(r.time).toISOString()}>
                    {dateTimeIso(r.time, timeZone)}
                  </time>
                )}
                {showLabels && labelText.length > 0 && (
                  <span className="obs-log-labels">{labelText.join(" ")}</span>
                )}
                <span
                  className={
                    "obs-log-body" + (pretty && body !== r.body ? " pre" : "")
                  }
                >
                  {body === r.body ? (
                    <Highlighted text={body} matches={r.matches} />
                  ) : (
                    body
                  )}
                </span>
                {r.dup > 0 && (
                  <span
                    className="obs-log-dup"
                    title={`${r.dup} more identical lines`}
                  >
                    ×{r.dup + 1}
                  </span>
                )}
              </div>
              {isOpen && (
                <div className="obs-log-details">
                  <dl className="facts">
                    <div>
                      <dt>Level</dt>
                      <dd>{r.level || "Unknown"}</dd>
                    </div>
                    {Object.entries(r.labels).map(([k, v]) => (
                      <div key={k}>
                        <dt>{k}</dt>
                        <dd>{v}</dd>
                      </div>
                    ))}
                    {r.traceId && (
                      <div>
                        <dt>Trace</dt>
                        <dd>
                          {onOpenTrace ? (
                            <button
                              type="button"
                              className="link"
                              onClick={() => onOpenTrace(String(r.traceId))}
                            >
                              {r.traceId}
                            </button>
                          ) : (
                            r.traceId
                          )}
                        </dd>
                      </div>
                    )}
                  </dl>
                  <div className="obs-log-actions">
                    {onShowContext && (
                      <button type="button" onClick={() => onShowContext(r)}>
                        Show Context
                      </button>
                    )}
                    {r.traceId && onOpenTrace && (
                      <button
                        type="button"
                        onClick={() => onOpenTrace(String(r.traceId))}
                      >
                        Open Trace
                      </button>
                    )}
                    {onRelated && canRelate(r.labels) && (
                      <button type="button" onClick={() => onRelated(r.labels)}>
                        Related
                      </button>
                    )}
                  </div>
                </div>
              )}
            </li>
          );
        })}
      </ol>
      {!rows.length && <p className="obs-empty">No log lines.</p>}
      {rows.length > LIMIT && (
        <p className="obs-note">
          Showing {LIMIT.toLocaleString()} of {rows.length.toLocaleString()}{" "}
          lines.
        </p>
      )}
    </PanelFigure>
  );
}
