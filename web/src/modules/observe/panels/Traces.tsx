// Traces (design §2.1): a waterfall with the critical path marked, search
// within the trace, an errors-only filter, and span details (attributes,
// events, resource) with Profiles for This Span.
import { useMemo, useState } from "react";
import { ChevronDown, ChevronRight, Flame, Route, XCircle } from "lucide-react";
import type { Frame } from "../lib/frames";
import { seriesColour } from "../lib/palette";
import {
  dateTimeIso,
  toMilliSeconds,
  formattedValueToString,
} from "../lib/units";
import { PanelFigure } from "./common";
import type { PanelProps } from "./types";
import { useProfilesStatus } from "../profiles/api";
import { profilesHash, type Pair } from "../profiles/state";
import { canRelate } from "../inventory";

// resourceLabels names what sent a span: its resource, and its service when
// the resource leaves that out.
const resourceLabels = (s: Pick<Span, "service" | "resource">) => ({
  ...(s.service && s.service !== "unknown"
    ? { "service.name": s.service }
    : {}),
  ...Object.fromEntries(s.resource.map((r) => [r.key, String(r.value)])),
});

// spanProfilesHash opens Profiles for a span: its service, its Server when
// the resource names one, its time ±30 s, narrowed to the span itself when
// the application's SDK labels profiles with span IDs.
export function spanProfilesHash(
  s: Pick<Span, "service" | "spanId" | "start" | "duration" | "resource">,
) {
  const env = s.resource.find((r) => r.key === "wmi_environment")?.value;
  const filters: Pair[] = env ? [["wmi_environment", String(env)]] : [];
  return profilesHash({
    service: s.service === "unknown" ? "" : s.service,
    filters,
    range: {
      from: String(Math.floor(s.start - 30_000)),
      to: String(Math.ceil(s.start + s.duration + 30_000)),
    },
    spans: [s.spanId],
  });
}

export type KV = { key: string; value: any };
export type Span = {
  traceId: string;
  spanId: string;
  parentId?: string;
  operation: string;
  service: string;
  start: number;
  duration: number;
  status: "error" | "ok" | "unset";
  statusMessage?: string;
  kind?: string;
  tags: KV[];
  resource: KV[];
  events: { timestamp: number; name?: string; fields: KV[] }[];
  children: Span[];
  depth: number;
};

const kvs = (v: any): KV[] => {
  if (!v) return [];
  if (typeof v === "string") {
    try {
      return kvs(JSON.parse(v));
    } catch {
      return [];
    }
  }
  if (Array.isArray(v))
    return v
      .filter((x) => x && typeof x === "object" && "key" in x)
      .map((x) => ({ key: String(x.key), value: x.value }));
  if (typeof v === "object")
    return Object.entries(v).map(([key, value]) => ({ key, value }));
  return [];
};

const statusOf = (code: any): Span["status"] => {
  const s = String(code ?? "").toLowerCase();
  if (s === "2" || s === "error" || s === "status_code_error") return "error";
  if (s === "1" || s === "ok" || s === "status_code_ok") return "ok";
  return "unset";
};

// spansFromFrames reads a trace frame into a tree (exported for tests).
export function spansFromFrames(frames: Frame[]): {
  roots: Span[];
  spans: Span[];
} {
  const frame = frames.find(
    (f) =>
      f.meta?.type === "trace" || f.fields.some((x) => x.name === "spanID"),
  );
  if (!frame) return { roots: [], spans: [] };
  const col = (n: string) =>
    frame.fields.find((f) => f.name === n)?.values ?? [];
  const n = col("spanID").length;
  const spans: Span[] = [];
  for (let i = 0; i < n; i++) {
    const events = (col("logs")[i] ?? []) as any[];
    spans.push({
      traceId: String(col("traceID")[i] ?? ""),
      spanId: String(col("spanID")[i]),
      parentId: col("parentSpanID")[i]
        ? String(col("parentSpanID")[i])
        : undefined,
      operation: String(col("operationName")[i] ?? ""),
      service: String(col("serviceName")[i] ?? "unknown"),
      start: Number(col("startTime")[i] ?? 0),
      duration: Number(col("duration")[i] ?? 0),
      status: statusOf(col("statusCode")[i]),
      statusMessage: col("statusMessage")[i]
        ? String(col("statusMessage")[i])
        : undefined,
      kind: col("kind")[i] ? String(col("kind")[i]) : undefined,
      tags: kvs(col("tags")[i]),
      resource: kvs(col("serviceTags")[i]),
      events: Array.isArray(events)
        ? events.map((e) => ({
            timestamp: Number(e?.timestamp ?? 0),
            name: e?.name,
            fields: kvs(e?.fields),
          }))
        : [],
      children: [],
      depth: 0,
    });
  }
  const byId = new Map(spans.map((s) => [s.spanId, s]));
  const roots: Span[] = [];
  for (const s of spans) {
    const p = s.parentId ? byId.get(s.parentId) : undefined;
    if (p && p !== s) p.children.push(s);
    else roots.push(s);
  }
  const visit = (s: Span, d: number, seen: Set<Span>) => {
    if (seen.has(s)) return;
    seen.add(s);
    s.depth = d;
    s.children.sort((a, b) => a.start - b.start);
    s.children.forEach((c) => visit(c, d + 1, seen));
  };
  roots.sort((a, b) => a.start - b.start);
  const seen = new Set<Span>();
  roots.forEach((r) => visit(r, 0, seen));
  return { roots, spans };
}

// criticalPath marks the spans that determine the trace's duration: from
// the root, the child that finishes last, then the one that finishes
// before that child starts, and so on (Jaeger's method).
export function criticalPath(roots: Span[]): Set<string> {
  const on = new Set<string>();
  const walk = (s: Span, until: number) => {
    on.add(s.spanId);
    let cursor = Math.min(until, s.start + s.duration);
    const kids = [...s.children].sort(
      (a, b) => b.start + b.duration - (a.start + a.duration),
    );
    for (const c of kids) {
      const end = c.start + c.duration;
      if (c.start >= cursor) continue;
      if (end <= s.start) continue;
      walk(c, Math.min(end, cursor));
      cursor = c.start;
      if (cursor <= s.start) break;
    }
  };
  const top = [...roots].sort(
    (a, b) => b.start + b.duration - (a.start + a.duration),
  )[0];
  if (top) walk(top, top.start + top.duration);
  return on;
}

const ms = (v: number) =>
  formattedValueToString(toMilliSeconds(v, v < 10 ? 2 : v < 100 ? 1 : 0));

function KVTable({ rows, label }: { rows: KV[]; label: string }) {
  if (!rows.length)
    return <p className="obs-note">No {label.toLowerCase()}.</p>;
  return (
    <div className="table-scroll" tabIndex={0} role="region" aria-label={label}>
      <table>
        <caption className="sr-only">{label}</caption>
        <tbody>
          {rows.map((r, i) => (
            <tr key={i}>
              <th scope="row">{r.key}</th>
              <td>
                <code>
                  {typeof r.value === "string"
                    ? r.value
                    : JSON.stringify(r.value)}
                </code>
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

export default function TracesPanel(props: PanelProps) {
  const { frames, title, height, timeZone, onSelect, onRelated } = props;
  const { roots, spans } = useMemo(() => spansFromFrames(frames), [frames]);
  const cp = useMemo(() => criticalPath(roots), [roots]);
  const [collapsed, setCollapsed] = useState<Set<string>>(new Set());
  const [selected, setSelected] = useState<string | null>(null);
  const [q, setQ] = useState("");
  const [errorsOnly, setErrorsOnly] = useState(false);
  const profiles = useProfilesStatus().status?.store.installed ?? false;
  const t0 = spans.length ? Math.min(...spans.map((s) => s.start)) : 0;
  const t1 = spans.length
    ? Math.max(...spans.map((s) => s.start + s.duration))
    : 1;
  const total = Math.max(1e-6, t1 - t0);
  const services = [...new Set(spans.map((s) => s.service))];
  const errors = spans.filter((s) => s.status === "error");
  const match = (s: Span) => {
    if (!q) return true;
    const ql = q.toLowerCase();
    return (
      s.operation.toLowerCase().includes(ql) ||
      s.service.toLowerCase().includes(ql) ||
      s.spanId.includes(ql) ||
      s.tags.some((t) => `${t.key}=${t.value}`.toLowerCase().includes(ql))
    );
  };
  const flat: Span[] = [];
  const walk = (s: Span) => {
    flat.push(s);
    if (!collapsed.has(s.spanId)) s.children.forEach(walk);
  };
  roots.forEach(walk);
  const shown = flat.filter(
    (s) => (!errorsOnly || s.status === "error") && (!q || match(s) || !q),
  );
  const matches = q ? spans.filter(match).length : 0;
  const sel = spans.find((s) => s.spanId === selected);
  const summary = spans.length
    ? `${title}: trace ${spans[0].traceId} with ${spans.length} spans across ${services.length} service${services.length === 1 ? "" : "s"}, ${ms(total)} long, starting ${dateTimeIso(t0, timeZone)}. ${errors.length} span${errors.length === 1 ? "" : "s"} with errors. The critical path runs through ${cp.size} spans.`
    : `${title}: no spans.`;
  const toggle = (id: string) =>
    setCollapsed((c) => {
      const n = new Set(c);
      if (n.has(id)) n.delete(id);
      else n.add(id);
      return n;
    });
  return (
    <PanelFigure
      title={title}
      summary={summary}
      frames={frames}
      timeZone={timeZone}
      className="obs-traces"
    >
      {spans.length ? (
        <>
          <div className="obs-trace-head">
            <span>
              <strong>{roots[0]?.service}</strong> {roots[0]?.operation}
            </span>
            <span>{ms(total)}</span>
            <span>{spans.length} spans</span>
            <span>{services.length} services</span>
            {errors.length > 0 && (
              <span className="status-text bad">
                <XCircle size={14} aria-hidden="true" />
                {errors.length} errors
              </span>
            )}
            <span className="obs-trace-cp-key">
              <Route size={14} aria-hidden="true" /> Critical path is outlined
            </span>
          </div>
          <div className="obs-trace-tools">
            <input
              type="search"
              value={q}
              onChange={(e) => setQ(e.target.value)}
              placeholder="Find in trace"
              aria-label="Find in trace"
            />
            {q && <span className="obs-note">{matches} matching spans</span>}
            <label>
              <input
                type="checkbox"
                checked={errorsOnly}
                onChange={(e) => setErrorsOnly(e.target.checked)}
              />{" "}
              Errors only
            </label>
          </div>
          <ol
            className="obs-waterfall"
            style={{
              maxHeight: sel
                ? Math.max(120, height * 0.55)
                : Math.max(120, height - 90),
            }}
            aria-label="Spans"
          >
            {shown.map((s) => {
              const left = ((s.start - t0) / total) * 100;
              const width = Math.max(0.3, (s.duration / total) * 100);
              const onCp = cp.has(s.spanId);
              const hit = q && match(s);
              const colour = seriesColour(services.indexOf(s.service));
              return (
                <li
                  key={s.spanId}
                  className={
                    "obs-span" +
                    (selected === s.spanId ? " selected" : "") +
                    (hit ? " hit" : "") +
                    (q && !hit ? " dim" : "")
                  }
                >
                  <div
                    className="obs-span-label"
                    style={{ paddingLeft: s.depth * 14 }}
                  >
                    {s.children.length ? (
                      <button
                        type="button"
                        className="obs-icon-button"
                        aria-expanded={!collapsed.has(s.spanId)}
                        aria-label={
                          collapsed.has(s.spanId) ? "Expand" : "Collapse"
                        }
                        onClick={() => toggle(s.spanId)}
                      >
                        {collapsed.has(s.spanId) ? (
                          <ChevronRight size={14} aria-hidden="true" />
                        ) : (
                          <ChevronDown size={14} aria-hidden="true" />
                        )}
                      </button>
                    ) : (
                      <span className="obs-icon-spacer" />
                    )}
                    <button
                      type="button"
                      className="obs-span-name"
                      onClick={() => {
                        setSelected(selected === s.spanId ? null : s.spanId);
                        onSelect?.("span", s.spanId);
                      }}
                      aria-pressed={selected === s.spanId}
                    >
                      {s.status === "error" && (
                        <XCircle
                          size={13}
                          aria-label="Error"
                          className="tone-bad"
                        />
                      )}
                      <span className="obs-span-service">{s.service}</span>{" "}
                      {s.operation}
                      {onCp && (
                        <span className="sr-only"> (on the critical path)</span>
                      )}
                    </button>
                  </div>
                  <div className="obs-span-track" aria-hidden="true">
                    <span
                      className={
                        "obs-span-bar" +
                        (onCp ? " critical" : "") +
                        (s.status === "error" ? " error" : "")
                      }
                      style={{
                        left: `${left}%`,
                        width: `${width}%`,
                        background: colour,
                      }}
                    />
                    <span
                      className="obs-span-dur"
                      style={
                        left + width > 80
                          ? { right: `${100 - left + 0.5}%` }
                          : { left: `${left + width + 0.5}%` }
                      }
                    >
                      {ms(s.duration)}
                    </span>
                  </div>
                </li>
              );
            })}
          </ol>
          {sel && (
            <section
              className="obs-span-detail"
              aria-label={`Span ${sel.operation}`}
            >
              <h3>
                {sel.service}: {sel.operation}
              </h3>
              <dl className="facts">
                <div>
                  <dt>Status</dt>
                  <dd>
                    <span
                      className={
                        "status-text " +
                        (sel.status === "error"
                          ? "bad"
                          : sel.status === "ok"
                            ? "good"
                            : "neutral")
                      }
                    >
                      {sel.status === "error"
                        ? "Error"
                        : sel.status === "ok"
                          ? "OK"
                          : "Unset"}
                      {sel.statusMessage ? `: ${sel.statusMessage}` : ""}
                    </span>
                  </dd>
                </div>
                <div>
                  <dt>Duration</dt>
                  <dd>{ms(sel.duration)}</dd>
                </div>
                <div>
                  <dt>Starts after</dt>
                  <dd>{ms(sel.start - t0)}</dd>
                </div>
                {sel.kind && (
                  <div>
                    <dt>Kind</dt>
                    <dd>{sel.kind}</dd>
                  </div>
                )}
                <div>
                  <dt>Span ID</dt>
                  <dd>
                    <code>{sel.spanId}</code>
                  </dd>
                </div>
                <div>
                  <dt>Critical path</dt>
                  <dd>{cp.has(sel.spanId) ? "Yes" : "No"}</dd>
                </div>
              </dl>
              <h4>Attributes</h4>
              <KVTable rows={sel.tags} label="Attributes" />
              <h4>Events</h4>
              {sel.events.length ? (
                <ol className="obs-span-events">
                  {sel.events.map((e, i) => (
                    <li key={i}>
                      <strong>{ms(e.timestamp - sel.start)}</strong>{" "}
                      {e.name ?? ""}{" "}
                      {e.fields
                        .map(
                          (f) =>
                            `${f.key}=${typeof f.value === "string" ? f.value : JSON.stringify(f.value)}`,
                        )
                        .join(" ")}
                    </li>
                  ))}
                </ol>
              ) : (
                <p className="obs-note">No events.</p>
              )}
              <h4>Resource</h4>
              <KVTable rows={sel.resource} label="Resource" />
              {((onRelated && canRelate(resourceLabels(sel))) || profiles) && (
                <div className="obs-log-actions">
                  {onRelated && canRelate(resourceLabels(sel)) && (
                    <button
                      type="button"
                      onClick={() => onRelated(resourceLabels(sel))}
                    >
                      Related
                    </button>
                  )}
                  {profiles && (
                    <a className="button" href={spanProfilesHash(sel)}>
                      <Flame size={14} aria-hidden="true" /> Profiles for This
                      Span
                    </a>
                  )}
                </div>
              )}
            </section>
          )}
        </>
      ) : (
        <p className="obs-empty">No spans in this trace.</p>
      )}
    </PanelFigure>
  );
}
