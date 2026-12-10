// Observability panels on a dashboard: obs.* widgets drawn with the
// Observe panel library. This file holds what the dashboard page needs
// around PanelView: library panels, rows that collapse and repeat,
// repeated panels, the one batched query per dashboard view, annotation
// queries, and the data list panels (alert, dashboard, annotation lists).
import { useEffect, useMemo, useRef, useState } from "react";
import { api, message } from "../../lib/api";
import { compact, type Layout, type Item } from "../../components/grid/layout";
import type { Frame } from "../observe/lib/frames";
import type { Annotation } from "../observe/panels/types";
import {
  dashboardHash,
  loadDashboards,
  loadLibraryPanel,
  type AnnotationQuery,
  type LibraryPanel,
  type Variable,
  type Widget,
} from "./model";
import {
  dsUID,
  framesOfResults,
  postQuery,
  type PanelQuery,
  type QueryBody,
  type Target,
  type VarsPayload,
} from "./obsapi";
import { autoInterval, durationMs } from "./time";
import { mergeAppend, openPanelStream, streamableRange } from "./live";
import {
  interpolate,
  interpolateTarget,
  repeatValues,
  scopeOf,
  type Scope,
} from "./variables";

// Panel is the Grafana-shaped config of an obs.* widget.
export type PanelConfig = {
  datasource?: { uid?: string; type?: string } | string | null;
  targets?: Target[];
  transformations?: {
    id: string;
    options?: unknown;
    disabled?: boolean;
    filter?: unknown;
    topic?: string;
  }[];
  fieldConfig?: { defaults?: Record<string, unknown>; overrides?: unknown[] };
  options?: Record<string, unknown>;
  interval?: string;
  maxDataPoints?: number | null;
  timeFrom?: string | null;
  timeShift?: string | null;
  cacheTimeout?: string | null;
  compareTo?: string | null;
  repeat?: string;
  repeatDirection?: "h" | "v";
  maxPerRow?: number;
  links?: { title: string; url: string; targetBlank?: boolean }[];
  library?: string | { uid: string } | null;
  libraryPanel?: { uid: string; name?: string } | null;
  description?: string;
  transparent?: boolean;
  hideTimeOverride?: boolean;
  [key: string]: unknown;
};

export type RowConfig = {
  title?: string;
  collapsed?: boolean;
  repeat?: string;
  repeatDirection?: "h" | "v";
  panels?: string[];
};

// Widget types and the panel registry's ids differ for a few types.
const toRegistry: Record<string, string> = {
  "obs.nodegraph": "nodeGraph",
  "obs.statetimeline": "state-timeline",
  "obs.statushistory": "status-history",
};
export const registryId = (type: string) =>
  toRegistry[type] ?? type.replace(/^obs\./, "");
export const widgetType = (id: string) =>
  Object.entries(toRegistry).find(([, r]) => r === id)?.[0] ??
  "obs." + id.toLowerCase();

export const isPanel = (type: string) =>
  type.startsWith("obs.") && type !== "obs.row";
// Panel types that run no queries.
const noQuery = new Set([
  "obs.text",
  "obs.news",
  "obs.dashlist",
  "obs.alertlist",
  "obs.annolist",
  "obs.placeholder",
  "obs.row",
]);
export const runsQueries = (type: string) =>
  type.startsWith("obs.") && !noQuery.has(type);

export const configOf = (w: Widget) => (w.config ?? {}) as PanelConfig;

// libraryUID is the library panel a widget shows, if any.
export function libraryUID(c: PanelConfig): string {
  const l = c.library;
  if (typeof l === "string") return l;
  if (l && typeof l === "object" && l.uid) return l.uid;
  return c.libraryPanel?.uid ?? "";
}

// useLibrary loads the library panels the widgets use.
export function useLibrary(widgets: Widget[]) {
  const [panels, setPanels] = useState<
    Record<string, LibraryPanel | { error: string }>
  >({});
  const uids = useMemo(
    () =>
      [...new Set(widgets.map((w) => libraryUID(configOf(w))).filter(Boolean))]
        .sort()
        .join(","),
    [widgets],
  );
  const [nonce, setNonce] = useState(0);
  useEffect(() => {
    if (!uids) return;
    let alive = true;
    for (const uid of uids.split(","))
      loadLibraryPanel(uid)
        .then((p) => alive && setPanels((x) => ({ ...x, [uid]: p })))
        .catch(
          (e) =>
            alive &&
            setPanels((x) => ({
              ...x,
              [uid]: { error: message(e) },
            })),
        );
    return () => {
      alive = false;
    };
  }, [uids, nonce]);
  return { library: panels, reloadLibrary: () => setNonce((n) => n + 1) };
}

// resolve merges a library panel's model into the widget that shows it:
// the model is the panel; the widget keeps its id and place.
export function resolve(
  w: Widget,
  library: Record<string, LibraryPanel | { error: string }>,
): { widget: Widget; library?: LibraryPanel; error?: string } {
  const uid = libraryUID(configOf(w));
  if (!uid) return { widget: w };
  const p = library[uid];
  if (!p) return { widget: w };
  if ("error" in p)
    return {
      widget: w,
      error: `The library panel ${uid} could not be loaded: ${p.error}`,
    };
  const model = { ...(p.model ?? {}) } as Record<string, unknown>;
  const title = typeof model.title === "string" ? model.title : p.name;
  delete model.title;
  delete model.gridPos;
  delete model.id;
  delete model.type;
  return {
    widget: {
      ...w,
      type: p.type,
      title: title || w.title,
      config: { ...model, library: uid },
    },
    library: p,
  };
}

// ---- Rows, repeats and the view layout ----

export type Instance = {
  // id is the grid id: the widget's own, or <id>__<n> for a repeat.
  id: string;
  widget: Widget;
  // repeat holds the repeated variable's value for this copy.
  repeat?: Record<string, string>;
  // row is the row the widget is in.
  row?: string;
  // copyOf is the original widget of a repeated copy.
  copyOf?: string;
};

export function rowOf(widgets: Widget[]): Record<string, string> {
  const out: Record<string, string> = {};
  for (const w of widgets)
    if (w.type === "obs.row")
      for (const k of ((w.config ?? {}) as RowConfig).panels ?? [])
        out[k] = w.id;
  return out;
}

// viewLayout turns the saved layout into what is shown: collapsed rows
// hide their panels, and rows and panels repeat for their variable's
// values (not while editing).
export function viewLayout(
  layout: Layout,
  widgets: Widget[],
  vars: Variable[],
  cols: number,
  opts: { editing: boolean; collapsed: Record<string, boolean> },
): { layout: Layout; instances: Record<string, Instance> } {
  const byId = new Map(widgets.map((w) => [w.id, w]));
  const rows = rowOf(widgets);
  const instances: Record<string, Instance> = {};
  for (const w of widgets)
    instances[w.id] = { id: w.id, widget: w, row: rows[w.id] };
  let l: Layout = layout.map((it) => ({ ...it }));
  let changed = false;
  if (opts.editing) return { layout: l, instances };

  const isCollapsed = (rowId: string) => {
    const w = byId.get(rowId);
    const saved = !!((w?.config ?? {}) as RowConfig).collapsed;
    return opts.collapsed[rowId] ?? saved;
  };

  // Rows that repeat: copy the row and its panels below it.
  for (const w of widgets) {
    if (w.type !== "obs.row") continue;
    const rc = (w.config ?? {}) as RowConfig;
    const values = repeatValues(vars, rc.repeat);
    if (values.length < 1 || !rc.repeat) continue;
    const rowItem = l.find((it) => it.i === w.id);
    if (!rowItem) continue;
    const kids = (rc.panels ?? []).filter((k) => l.some((it) => it.i === k));
    const block = [rowItem, ...l.filter((it) => kids.includes(it.i))];
    const top = rowItem.y;
    const height = Math.max(...block.map((it) => it.y + it.h)) - top;
    instances[w.id] = {
      ...instances[w.id],
      repeat: { [rc.repeat]: values[0] },
    };
    for (const k of kids)
      instances[k] = {
        ...instances[k],
        repeat: { ...(instances[k].repeat ?? {}), [rc.repeat]: values[0] },
      };
    if (values.length === 1) continue;
    changed = true;
    const extra = (values.length - 1) * height;
    l = l.map((it) =>
      !block.includes(it) && it.y >= top + height
        ? { ...it, y: it.y + extra }
        : it,
    );
    for (let n = 1; n < values.length; n++) {
      const scope = { [rc.repeat]: values[n] };
      for (const it of block) {
        const id = `${it.i}__${n}`;
        l.push({ ...it, i: id, y: it.y + n * height, locked: true });
        const base = instances[it.i];
        instances[id] = {
          id,
          widget: base.widget,
          repeat: { ...(base.repeat ?? {}), ...scope },
          row: it.i === w.id ? undefined : `${w.id}__${n}`,
          copyOf: it.i,
        };
      }
    }
  }

  // Panels that repeat.
  for (const w of widgets) {
    if (!isPanel(w.type)) continue;
    const c = configOf(w);
    const values = repeatValues(vars, c.repeat);
    if (!c.repeat || values.length < 1) continue;
    // Every instance of this widget (rows may have copied it).
    const originals = l.filter(
      (it) => it.i === w.id || instances[it.i]?.copyOf === w.id,
    );
    for (const orig of originals) {
      const inst = instances[orig.i];
      instances[orig.i] = {
        ...inst,
        repeat: { ...(inst.repeat ?? {}), [c.repeat]: values[0] },
      };
      if (values.length === 1) continue;
      changed = true;
      const n = values.length;
      let extra: number;
      const place: { x: number; y: number; w: number }[] = [];
      if (c.repeatDirection === "v") {
        for (let k = 0; k < n; k++)
          place.push({ x: orig.x, y: orig.y + k * orig.h, w: orig.w });
        extra = (n - 1) * orig.h;
      } else {
        const perRow = Math.max(1, Math.min(n, c.maxPerRow ?? 4));
        const width = Math.max(1, Math.floor(cols / perRow));
        for (let k = 0; k < n; k++)
          place.push({
            x: (k % perRow) * width,
            y: orig.y + Math.floor(k / perRow) * orig.h,
            w: width,
          });
        extra = (Math.ceil(n / perRow) - 1) * orig.h;
      }
      l = l.map((it) =>
        it.i !== orig.i && it.y >= orig.y + orig.h
          ? { ...it, y: it.y + extra }
          : it,
      );
      l = l.map((it) => (it.i === orig.i ? { ...it, ...place[0] } : it));
      for (let k = 1; k < n; k++) {
        const id = `${orig.i}~${k}`;
        l.push({ ...orig, ...place[k], i: id, locked: true });
        instances[id] = {
          id,
          widget: inst.widget,
          repeat: { ...(inst.repeat ?? {}), [c.repeat]: values[k] },
          row: inst.row,
          copyOf: w.id,
        };
      }
    }
  }

  // Collapsed rows hide their panels (and their copies).
  for (const it of l) {
    const inst = instances[it.i];
    if (!inst || inst.widget.type === "obs.row") continue;
    const row = inst.row;
    if (!row) continue;
    const rowBase = instances[row]?.copyOf ?? row;
    const collapsed = opts.collapsed[row] ?? isCollapsed(rowBase);
    if (collapsed) {
      it.hidden = true;
      changed = true;
    }
  }
  return { layout: changed ? compact(l, true) : l, instances };
}

// ---- Queries ----

export type PanelData = {
  frames: Frame[];
  error: string;
  status: number;
  from: number;
  to: number;
  // at is when the data was read; stale says why the last refresh failed
  // while the panel still shows older data.
  at?: number;
  stale?: string;
};

// LiveInput asks useObsData to stream instead of polling: the relative
// range (now-6h to now) and the refresh interval.
export type LiveInput = {
  stream: boolean;
  refreshMs: number;
  range: { from: string; to: string };
};

export type QueryInput = {
  dashboard: string;
  range: { from: number; to: number };
  vars: VarsPayload;
  adhoc: { key: string; operator: string; value: string }[];
  timezone?: string;
  defaultDatasource: string;
};

// isExpr tells a server-side expression from a data source query.
const isExpr = (uid: string | undefined) =>
  uid === "__expr__" || uid === "-100";

// panelQuery builds one panel's entry in the batch.
export function panelQuery(
  id: string,
  w: Widget,
  width: number,
  range: { from: number; to: number },
  scope: Scope,
  defaultDs: string,
): PanelQuery | null {
  const c = configOf(w);
  const panelDs = dsUID(c.datasource);
  const mixed = panelDs === "-- Mixed --";
  // Hidden queries are sent when an expression may read them; the server
  // runs them only for that and does not return them.
  const all = c.targets ?? [];
  const hasExpr = all.some((t) => isExpr(dsUID(t.datasource)));
  const targets = all
    .filter((t) => hasExpr || !t.hide)
    .map((t) => {
      const own = dsUID(t.datasource);
      const uid =
        own && (mixed || !panelDs || own === panelDs || isExpr(own))
          ? own
          : panelDs && !mixed
            ? panelDs
            : own || defaultDs;
      const ds =
        typeof t.datasource === "object" &&
        t.datasource &&
        dsUID(t.datasource) === uid
          ? t.datasource
          : { uid };
      return interpolateTarget({ ...t, datasource: ds }, scope);
    });
  if (!targets.length) return null;
  const maxDataPoints =
    c.maxDataPoints && c.maxDataPoints > 0
      ? c.maxDataPoints
      : Math.max(100, Math.round(width / 50) * 50);
  const iv = interpolate(c.interval ?? "", scope).replace(/^>/, "");
  const minMs = durationMs(iv);
  const intervalMs = autoInterval(
    range.to - range.from,
    maxDataPoints,
    Number.isFinite(minMs) ? minMs : 0,
  );
  const q: PanelQuery = { id, queries: targets, maxDataPoints, intervalMs };
  if (c.timeFrom) q.timeFrom = interpolate(String(c.timeFrom), scope);
  if (c.timeShift) q.timeShift = interpolate(String(c.timeShift), scope);
  if (c.cacheTimeout)
    q.cacheTimeout = interpolate(String(c.cacheTimeout), scope);
  if (c.compareTo) q.compareTo = interpolate(String(c.compareTo), scope);
  if (!targets.some((t) => !t.hide)) return null;
  return q;
}

// markStale keeps each panel's data and says why it is no longer current.
function markStale(
  d: Record<string, PanelData>,
  why: string,
): Record<string, PanelData> {
  const out: Record<string, PanelData> = {};
  for (const k of Object.keys(d)) out[k] = { ...d[k], stale: why };
  return out;
}

// useObsData runs every panel's queries in one batched request per
// dashboard view, again on each refresh tick. With live set (a refreshing
// view over a range that ends now) it opens one panel stream instead, and
// polls only when the stream cannot be opened.
export function useObsData(
  panels: PanelQuery[],
  input: QueryInput,
  tick: number,
  enabled: boolean,
  live?: LiveInput & { nonce?: number },
) {
  const [data, setData] = useState<Record<string, PanelData>>({});
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState("");
  const [at, setAt] = useState(0);
  const [streaming, setStreaming] = useState(false);
  const streamingRef = useRef(false);
  // gaveUp is set when Core refused the stream or it failed repeatedly:
  // the refresh tick polls instead.
  const gaveUp = useRef(false);
  const [pollNow, setPollNow] = useState(0);
  const key = JSON.stringify([
    panels,
    input.vars,
    input.adhoc,
    input.timezone,
    input.dashboard,
  ]);
  const rangeKey = `${input.range.from}-${input.range.to}`;
  const abort = useRef<AbortController | null>(null);
  const latest = useRef({ panels, input });
  latest.current = { panels, input };
  const wantStream =
    !!live?.stream &&
    live.refreshMs > 0 &&
    enabled &&
    panels.length > 0 &&
    panels.length <= 200 &&
    streamableRange(live.range);
  const streamKey = wantStream
    ? JSON.stringify([key, live!.range, live!.refreshMs, live!.nonce ?? 0])
    : "";

  // The panel stream: replace events set a panel's data, append events
  // merge the newest points. It closes while the page is hidden, reopens
  // when its lifetime runs out, and gives way to polling after failures.
  useEffect(() => {
    if (!streamKey) return;
    let stopped = false;
    let ctl: AbortController | null = null;
    let failures = 0;
    let retry: ReturnType<typeof setTimeout> | undefined;
    gaveUp.current = false;
    const giveUp = () => {
      gaveUp.current = true;
      setPollNow((n) => n + 1);
    };
    const setOn = (on: boolean) => {
      streamingRef.current = on;
      setStreaming(on);
    };
    const open = () => {
      if (stopped || document.visibilityState === "hidden") return;
      abort.current?.abort();
      ctl = new AbortController();
      const mine = ctl;
      const { panels: ps, input: inp } = latest.current;
      setLoading(true);
      const ids = new Set(ps.map((p) => p.id));
      openPanelStream(
        {
          from: live!.range.from,
          to: live!.range.to,
          panels: ps,
          vars: inp.vars,
          adhoc: inp.adhoc,
          dashboard: inp.dashboard,
          timezone: inp.timezone,
          refreshMs: live!.refreshMs,
        },
        {
          onOpen: () => {
            failures = 0;
            setOn(true);
          },
          onReplace: (e) => {
            if (mine.signal.aborted || !ids.has(e.panel)) return;
            const f = framesOfResults(e.results);
            const now = Date.now();
            setData((d) => ({
              ...d,
              [e.panel]: { ...f, from: e.from, to: e.to, at: now },
            }));
            setLoading(false);
            setError("");
            setAt(now);
          },
          onAppend: (e) => {
            if (mine.signal.aborted || !ids.has(e.panel)) return;
            const now = Date.now();
            setData((d) => {
              const cur = d[e.panel];
              if (!cur) return d;
              if ((e.result.status ?? 200) !== 200)
                return {
                  ...d,
                  [e.panel]: {
                    ...cur,
                    stale: e.result.error || "The last update failed",
                  },
                };
              const frames = mergeAppend(
                cur.frames,
                e.refId,
                e.result.frames ?? [],
                e.from,
                e.rangeFrom,
              );
              const errOther = cur.error.startsWith(`${e.refId}: `)
                ? ""
                : cur.error;
              return {
                ...d,
                [e.panel]: {
                  ...cur,
                  frames,
                  error: errOther,
                  from: e.rangeFrom,
                  to: e.rangeTo,
                  at: now,
                  stale: undefined,
                },
              };
            });
            setAt(now);
          },
        },
        mine.signal,
      )
        .then((end) => {
          if (stopped || mine.signal.aborted) return;
          setOn(false);
          if (end.lifetime) open();
          else again(end.reason || "The live connection dropped");
        })
        .catch(() => {
          if (stopped || mine.signal.aborted) return;
          setOn(false);
          setLoading(false);
          // Core refused the stream (turned off, too many open) or the
          // connection failed at once: poll instead.
          failures = 99;
          giveUp();
        });
    };
    const again = (why: string) => {
      setData((d) => markStale(d, why));
      if (++failures > 3) return giveUp(); // polling takes over
      retry = setTimeout(open, Math.min(30000, 2000 * 2 ** failures));
    };
    const onVisible = () => {
      if (document.visibilityState === "hidden") {
        ctl?.abort();
        setOn(false);
      } else if (!streamingRef.current && failures <= 3) open();
    };
    document.addEventListener("visibilitychange", onVisible);
    open();
    return () => {
      stopped = true;
      clearTimeout(retry);
      ctl?.abort();
      document.removeEventListener("visibilitychange", onVisible);
      streamingRef.current = false;
      setStreaming(false);
    };
    // streamKey stands for the inputs.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [streamKey]);

  useEffect(() => {
    if (!enabled || !panels.length) {
      setLoading(false);
      return;
    }
    // The stream keeps the panels current, unless it gave up.
    if (streamingRef.current || (wantStream && !gaveUp.current)) return;
    const timer = setTimeout(() => {
      abort.current?.abort();
      const ctl = new AbortController();
      abort.current = ctl;
      setLoading(true);
      // The query API takes up to 200 panels per request.
      const batches: PanelQuery[][] = [];
      for (let i = 0; i < panels.length; i += 200)
        batches.push(panels.slice(i, i + 200));
      const bodyOf = (b: PanelQuery[]): QueryBody => ({
        from: String(input.range.from),
        to: String(input.range.to),
        panels: b,
        vars: input.vars,
        adhoc: input.adhoc,
        dashboard: input.dashboard,
        timezone: input.timezone,
        refreshMs: live?.refreshMs || undefined,
      });
      Promise.all(batches.map((b) => postQuery(bodyOf(b), ctl.signal)))
        .then((rs) => {
          if (ctl.signal.aborted) return;
          const out: Record<string, PanelData> = {};
          const all = Object.assign(
            {},
            ...rs.map((r) => r.panels ?? {}),
          ) as NonNullable<(typeof rs)[number]["panels"]>;
          const now = Date.now();
          for (const p of panels) {
            const res = all[p.id];
            const f = framesOfResults(res?.results);
            out[p.id] = {
              ...f,
              from: res?.from ?? input.range.from,
              to: res?.to ?? input.range.to,
              at: now,
            };
          }
          setData(out);
          setError("");
          setAt(now);
        })
        .catch((e) => {
          if (ctl.signal.aborted) return;
          setError(message(e));
          // Panels keep what they show, marked as not current.
          setData((d) => markStale(d, message(e)));
        })
        .finally(() => {
          if (!ctl.signal.aborted) setLoading(false);
        });
    }, 120);
    return () => clearTimeout(timer);
    // key and rangeKey stand for the inputs.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [key, rangeKey, tick, enabled, pollNow, wantStream]);
  useEffect(() => () => abort.current?.abort(), []);
  return { data, loading, error, at, streaming };
}

// ---- Annotations ----

const annotationColour = (c?: string) =>
  c && /^[a-z-]+$/.test(c) ? c : "blue";

// eventsQuery reports whether an annotation query reads the events source
// (deploys, jobs, alerts) rather than native annotations.
const eventsQuery = (q: AnnotationQuery) => {
  const type = (q.target as { type?: unknown } | undefined)?.type;
  return typeof type === "string" && type !== "" && type !== "native";
};

export const DEPLOYS = "Deploys";

// withDeploys adds the built-in Deploys annotation, on by default, unless
// the dashboard already reads deploys. It follows the dashboard's Server,
// Stack and container variables (by their usual names) when one value is
// chosen, so a Stack dashboard marks that Stack's deploys.
export function withDeploys(
  queries: AnnotationQuery[],
  vars: Record<string, { values: string[]; all?: boolean }>,
): AnnotationQuery[] {
  if (
    queries.some(
      (q) =>
        q.name === DEPLOYS ||
        (q.target as { type?: unknown } | undefined)?.type === "deploys",
    )
  )
    return queries;
  const one = (...names: string[]) => {
    for (const n of names) {
      const v = vars[n];
      if (
        v &&
        !v.all &&
        v.values.length === 1 &&
        v.values[0] &&
        !v.values[0].startsWith("$")
      )
        return v.values[0];
    }
    return undefined;
  };
  const environment = one("wmi_environment", "server", "environment");
  const stack = one("stack", "compose_project");
  const container = one("container");
  return [
    ...queries,
    {
      name: DEPLOYS,
      enable: true,
      iconColor: "purple",
      datasource: { uid: "wmi-annotations" },
      target: {
        type: "deploys",
        ...(environment ? { environment } : {}),
        ...(stack ? { stack } : {}),
        ...(container ? { container } : {}),
      },
    },
  ];
}

// useAnnotations runs the dashboard's enabled annotation queries.
export function useAnnotations(
  queries: AnnotationQuery[],
  enabled: Record<string, boolean>,
  input: QueryInput,
  tick: number,
) {
  const [annotations, setAnnotations] = useState<Annotation[]>([]);
  const [errors, setErrors] = useState<string[]>([]);
  const on = queries.filter((q) => enabled[q.name] ?? q.enable !== false);
  const key = JSON.stringify([
    on,
    input.vars,
    input.dashboard,
    input.range.from,
    input.range.to,
    tick,
  ]);
  useEffect(() => {
    if (!on.length) {
      setAnnotations([]);
      return;
    }
    let alive = true;
    const errs: string[] = [];
    Promise.all(
      on.map(async (q, i): Promise<Annotation[]> => {
        const uid = dsUID(q.datasource);
        try {
          if (
            q.builtIn ||
            !uid ||
            (uid === "wmi-annotations" && !eventsQuery(q)) ||
            uid === "-- Grafana --" ||
            uid === "grafana"
          ) {
            const p = new URLSearchParams({
              from: String(input.range.from),
              to: String(input.range.to),
            });
            // Grafana's tag queries: every tag must match unless matchAny.
            const tq = (q.target ?? {}) as {
              tags?: string[];
              matchAny?: boolean;
              limit?: number;
            };
            const tags = q.tags?.length ? q.tags : (tq.tags ?? []);
            if (!tags.length) p.set("dashboard", input.dashboard);
            else p.set("tags", tags.join(","));
            if (q.matchAny ?? tq.matchAny) p.set("matchAny", "true");
            const limit = Number(q.limit ?? tq.limit);
            if (limit > 0) p.set("limit", String(Math.min(2000, limit)));
            const list = await api<unknown>("/observe/annotations?" + p);
            const items = (
              Array.isArray(list)
                ? list
                : ((list as { annotations?: unknown[] })?.annotations ?? [])
            ) as {
              id: number;
              time: number;
              timeEnd?: number | null;
              text: string;
              tags?: string[];
            }[];
            return items.map((a) => ({
              id: a.id,
              time: a.time,
              timeEnd: a.timeEnd ?? undefined,
              text: a.text,
              tags: a.tags,
              color: annotationColour(q.iconColor),
              source: q.name,
            }));
          }
          const target = {
            ...(q.target ?? {}),
            refId: "Anno" + i,
            datasource: { uid },
          } as Target;
          if (q.expr && !target.expr) target.expr = q.expr;
          if (q.query && !target.query) target.query = q.query;
          const r = await postQuery({
            from: String(input.range.from),
            to: String(input.range.to),
            queries: [target],
            vars: input.vars,
            dashboard: input.dashboard,
          });
          const res = r.results?.[target.refId];
          if (res?.error) throw new Error(res.error);
          return framesToAnnotations(res?.frames ?? [], q);
        } catch (e) {
          errs.push(`${q.name}: ${message(e)}`);
          return [];
        }
      }),
    ).then((lists) => {
      if (!alive) return;
      setAnnotations(lists.flat());
      setErrors(errs);
    });
    return () => {
      alive = false;
    };
    // key stands for the inputs.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [key]);
  return { annotations, errors };
}

// framesToAnnotations reads events from frames: a time field with text,
// title and tags fields, or (for series) the points where a value is set.
function framesToAnnotations(
  frames: Frame[],
  q: AnnotationQuery,
): Annotation[] {
  const out: Annotation[] = [];
  for (const f of frames) {
    const time = f.fields.find((x) => x.type === "time");
    if (!time) continue;
    const by = (n: RegExp) => f.fields.find((x) => n.test(x.name));
    const end = by(/^(timeEnd|endTime|time_end)$/i);
    const text = by(/^(text|body|message|line|description)$/i);
    const title = by(/^(title|name)$/i);
    const tags = by(/^tags$/i);
    const value =
      text || title ? undefined : f.fields.find((x) => x.type === "number");
    const labelText = value?.labels
      ? Object.entries(value.labels)
          .map(([k, v]) => `${k}=${v}`)
          .join(", ")
      : "";
    for (let i = 0; i < time.values.length && out.length < 2000; i++) {
      if (value && !value.values[i]) continue;
      out.push({
        time: Number(time.values[i]),
        timeEnd: end ? Number(end.values[i]) || undefined : undefined,
        text: String(text?.values[i] ?? labelText ?? ""),
        title: title ? String(title.values[i] ?? "") : q.name,
        tags: Array.isArray(tags?.values[i])
          ? (tags!.values[i] as string[])
          : typeof tags?.values[i] === "string"
            ? String(tags!.values[i]).split(",")
            : undefined,
        color: annotationColour(q.iconColor),
        source: q.name,
      });
    }
  }
  return out;
}

// ---- List panels: the page passes their items ----

type RuleRow = {
  uid: string;
  title: string;
  paused?: boolean;
  group?: { name?: string };
  state?: Record<string, number>;
  health?: string;
  labels?: Record<string, string>;
};

// useListItems reads what alert, dashboard and annotation list panels
// show; each is read once per refresh when such a panel is on view.
export function useListItems(
  types: string[],
  range: { from: number; to: number },
  tick: number,
) {
  const [items, setItems] = useState<Record<string, unknown[]>>({});
  const want = [...new Set(types)].sort().join(",");
  useEffect(() => {
    let alive = true;
    const set = (k: string, v: unknown[]) =>
      alive && setItems((x) => ({ ...x, [k]: v }));
    if (want.includes("obs.dashlist"))
      loadDashboards()
        .then((l) =>
          set(
            "obs.dashlist",
            l.map((d) => ({
              title: d.name,
              url: dashboardHash(d.slug),
              tags: d.tags,
            })),
          ),
        )
        .catch(() => set("obs.dashlist", []));
    if (want.includes("obs.alertlist"))
      api<RuleRow[]>("/observe/rules")
        .then((l) =>
          set(
            "obs.alertlist",
            (l ?? [])
              .filter((r) => (r as { kind?: string }).kind !== "record")
              .map((r) => {
                const s = r.state ?? {};
                const state = r.paused
                  ? "paused"
                  : s.firing
                    ? "firing"
                    : s.pending
                      ? "pending"
                      : s.error
                        ? "error"
                        : s.nodata
                          ? "nodata"
                          : "normal";
                return {
                  name: r.title,
                  state,
                  folder: r.group?.name,
                  labels: r.labels,
                  url: "#observe/rules/" + encodeURIComponent(r.uid),
                };
              }),
          ),
        )
        .catch(() => set("obs.alertlist", []));
    if (want.includes("obs.annolist"))
      api<unknown>(`/observe/annotations?from=${range.from}&to=${range.to}`)
        .then((l) => {
          const list = (
            Array.isArray(l)
              ? l
              : ((l as { annotations?: unknown[] })?.annotations ?? [])
          ) as {
            time: number;
            timeEnd?: number;
            text: string;
            tags?: string[];
            createdBy?: string;
          }[];
          set(
            "obs.annolist",
            list.map((a) => ({
              time: a.time,
              timeEnd: a.timeEnd ?? undefined,
              text: a.text,
              tags: a.tags,
              user: a.createdBy,
            })),
          );
        })
        .catch(() => set("obs.annolist", []));
    return () => {
      alive = false;
    };
  }, [want, range.from, range.to, tick]);
  return items;
}

// panelOptions gives PanelView a widget's options, with the text panel's
// variables filled in (escaped), list items, and placeholders' originals.
export function panelOptions(
  w: Widget,
  scope: Scope,
  items: Record<string, unknown[]>,
): Record<string, unknown> {
  const c = configOf(w);
  const o = { ...(c.options ?? {}) } as Record<string, unknown>;
  if (w.type === "obs.text" && typeof o.content === "string") {
    const mode = (o.mode as string) ?? "markdown";
    o.content = interpolate(o.content, scope, { escape: mode !== "code" });
  }
  if (w.type === "obs.placeholder") {
    const p = (w.config ?? {}) as {
      grafanaType?: string;
      original?: unknown;
      reason?: string;
    };
    return {
      reason: p.reason,
      original: p.original,
      originalType: p.grafanaType,
    };
  }
  if (items[w.type]) o.items = items[w.type];
  return o;
}

// itemOf finds a grid item.
export const itemOf = (l: Layout, id: string): Item | undefined =>
  l.find((it) => it.i === id);

export const panelScope = (
  vars: Variable[],
  inst: Instance | undefined,
  extra: Parameters<typeof scopeOf>[1],
) => scopeOf(vars, { ...extra, repeat: inst?.repeat });

// annotationsForPanel keeps the annotations a panel shows: a query's
// filter (Grafana's {exclude, ids}) names the panels it marks, or the
// panels it skips.
export function annotationsForPanel(
  list: Annotation[],
  queries: AnnotationQuery[],
  panelId: string,
): Annotation[] {
  const filters = new Map<string, { exclude?: boolean; ids?: unknown[] }>();
  for (const q of queries) {
    const f = q.filter as { exclude?: boolean; ids?: unknown[] } | undefined;
    if (f?.ids?.length) filters.set(q.name, f);
  }
  if (!filters.size) return list;
  return list.filter((a) => {
    const f = a.source ? filters.get(a.source) : undefined;
    if (!f) return true;
    const named = (f.ids ?? []).some((id) => String(id) === panelId);
    return f.exclude ? !named : named;
  });
}
