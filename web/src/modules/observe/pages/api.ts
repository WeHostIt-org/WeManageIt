// Types and requests the Observe pages share: data sources, queries, time
// ranges and links between pages. The shapes follow the handlers in
// internal/modules/observability (the source of truth).
import { api, failure } from "../../../lib/api";
import type { Frame, QueryResponse } from "../lib/frames";
import { formatDateTime } from "../../../lib/datetime";

export type { Frame, QueryResponse };

export type Capabilities = {
  metrics: boolean;
  logs: boolean;
  traces: boolean;
  tables: boolean;
  annotations: boolean;
  alerting: boolean;
  adHoc: boolean;
};

export type Health = {
  ok: boolean | null;
  error: string;
  at: string | null;
  failures: number;
};

export type Datasource = {
  id: string;
  uid: string;
  kind: string;
  name: string;
  url: string;
  settings: Record<string, unknown> | null;
  secrets: Record<string, boolean> | null;
  allowPrivate: boolean;
  viaAgent: string;
  isDefault: boolean;
  workspaceId: string;
  pluginId: string;
  pluginConnection: string;
  groups: string[] | null;
  users: string[] | null;
  health: Health;
  provisionedFrom: string;
  builtin: boolean;
  queryLanguage: string;
  capabilities: Capabilities;
  version: number;
  canEdit: boolean;
};

export type SettingField = {
  name: string;
  label: string;
  type: string;
  options?: string[];
  help?: string;
};

export type DatasourceKind = {
  id: string;
  name: string;
  description: string;
  builtin: boolean;
  capabilities: Capabilities;
  queryLanguage: string;
  secretFields: string[] | null;
  settingFields: SettingField[] | null;
  urlRequired: boolean;
  pluginCredentials: boolean;
};

// A query target in Grafana's shape: refId, datasource and the language's
// own fields (expr, query, rawSql…).
export type Target = {
  refId: string;
  datasource: { uid: string; type?: string };
  hide?: boolean;
  [key: string]: unknown;
};

export const UID = {
  metrics: "wmi-metrics",
  logs: "wmi-logs",
  traces: "wmi-traces",
  profiles: "wmi-profiles",
  inventory: "wmi-inventory",
  annotations: "wmi-annotations",
};

export const loadSources = () => api<Datasource[]>("/observe/datasources");

// metadata reads metric names, labels, values, services and the like.
export function metadata(
  uid: string,
  what: string,
  opts: {
    label?: string;
    match?: string;
    q?: string;
    params?: Record<string, string>;
  } = {},
) {
  const p = new URLSearchParams({ what });
  for (const [k, v] of Object.entries(opts.params ?? {})) p.set("p." + k, v);
  if (opts.label) p.set("label", opts.label);
  if (opts.match) p.set("match", opts.match);
  if (opts.q) p.set("q", opts.q);
  return api<string[] | null>(
    `/observe/datasources/${encodeURIComponent(uid)}/metadata?${p}`,
  ).then((x) => x ?? []);
}

export type QueryBody = {
  from: string;
  to: string;
  queries?: Target[];
  panels?: {
    id: string;
    queries: Target[];
    maxDataPoints?: number;
  }[];
  // refreshMs is the view's refresh interval: Core reuses a result for at
  // most a fifth of it.
  refreshMs?: number;
};

// runQuery posts to the query API asking for Apache Arrow, and decodes
// either answer: Arrow (wmi-frames) or JSON.
export async function runQuery(
  body: QueryBody,
  signal?: AbortSignal,
): Promise<QueryResponse> {
  const res = await fetch("/api/observe/query", {
    method: "POST",
    credentials: "same-origin",
    signal,
    headers: {
      "Content-Type": "application/json",
      "X-WMI-Request": "1",
      Accept: "application/vnd.apache.arrow.stream, application/json;q=0.9",
    },
    body: JSON.stringify(body),
  });
  if (!res.ok) {
    if (res.status === 401) window.dispatchEvent(new Event("session-expired"));
    const data = await res
      .json()
      .catch(() => ({ error: "The server returned an unreadable response" }));
    throw failure(data.error || "The query failed", data, res.headers);
  }
  const buf = await res.arrayBuffer();
  // Arrow decoding loads apache-arrow only when a query runs.
  const { decodeResponse } = await import("../lib/arrow");
  return decodeResponse(buf);
}

// ---- Time ranges ----

export type Range = { from: string; to: string };

export const presets: { label: string; from: string }[] = [
  { label: "Last 5 minutes", from: "now-5m" },
  { label: "Last 15 minutes", from: "now-15m" },
  { label: "Last 30 minutes", from: "now-30m" },
  { label: "Last 1 hour", from: "now-1h" },
  { label: "Last 3 hours", from: "now-3h" },
  { label: "Last 6 hours", from: "now-6h" },
  { label: "Last 12 hours", from: "now-12h" },
  { label: "Last 24 hours", from: "now-24h" },
  { label: "Last 2 days", from: "now-2d" },
  { label: "Last 7 days", from: "now-7d" },
  { label: "Last 30 days", from: "now-30d" },
];

const unitMs: Record<string, number> = {
  s: 1000,
  m: 60_000,
  h: 3_600_000,
  d: 86_400_000,
  w: 7 * 86_400_000,
  M: 30 * 86_400_000,
  y: 365 * 86_400_000,
};

// toMs reads a time the API accepts (now, now-6h, ms, RFC 3339) as ms.
export function toMs(t: string, now = Date.now()): number {
  const s = t.trim();
  if (s === "now" || s === "") return now;
  const rel = /^now([+-])(\d+)([smhdwMy])$/.exec(s);
  if (rel) {
    const n = Number(rel[2]) * unitMs[rel[3]];
    return rel[1] === "-" ? now - n : now + n;
  }
  if (/^\d+$/.test(s)) return Number(s);
  const d = Date.parse(s);
  return Number.isFinite(d) ? d : now;
}

export const absolute = (r: Range, now = Date.now()) => ({
  from: toMs(r.from, now),
  to: toMs(r.to, now),
});

// describeRange says a range in words.
export function describeRange(r: Range) {
  const p = presets.find((x) => x.from === r.from);
  if (p && r.to === "now") return p.label;
  const fmt = (t: string) => (/^now/.test(t) ? t : formatDateTime(toMs(t)));
  return `${fmt(r.from)} to ${fmt(r.to)}`;
}

// durationText says a span of milliseconds briefly.
export function durationText(ms: number | null | undefined) {
  if (ms === null || ms === undefined || !Number.isFinite(ms)) return "Unknown";
  if (ms < 1) return `${(ms * 1000).toFixed(0)} µs`;
  if (ms < 1000) return `${ms.toFixed(ms < 10 ? 1 : 0)} ms`;
  if (ms < 60_000) return `${(ms / 1000).toFixed(2)} s`;
  return `${(ms / 60_000).toFixed(1)} min`;
}

export const percent = (v: number | null | undefined, digits = 2) =>
  v === null || v === undefined || !Number.isFinite(v)
    ? "Unknown"
    : `${(v * 100).toFixed(digits)}%`;

// ---- Links between pages ----

export type ExploreState = {
  ds: string;
  queries: Target[];
  range: Range;
  split?: { ds: string; queries: Target[] } | null;
};

export function exploreHash(s: Partial<ExploreState>) {
  const p = new URLSearchParams();
  if (s.ds) p.set("ds", s.ds);
  if (s.queries) p.set("queries", JSON.stringify(s.queries));
  if (s.range) {
    p.set("from", s.range.from);
    p.set("to", s.range.to);
  }
  if (s.split) p.set("split", JSON.stringify(s.split));
  return "#observe/explore?" + p.toString();
}

export function openExplore(s: Partial<ExploreState>) {
  location.hash = exploreHash(s);
}

// hashParams reads the parameters after "?" in the location's fragment.
export function hashParams() {
  const i = location.hash.indexOf("?");
  return new URLSearchParams(i < 0 ? "" : location.hash.slice(i + 1));
}

// ---- Frame helpers ----

export const fieldOf = (f: Frame, name: string) =>
  f.fields.find((x) => x.name === name);

export const rowsOf = (f: Frame) =>
  f.fields.reduce((n, x) => Math.max(n, x.values.length), 0);

export function cellText(v: unknown, type?: string): string {
  if (v === null || v === undefined) return "";
  if (type === "time" && typeof v === "number") return formatDateTime(v);
  if (typeof v === "number")
    return Number.isInteger(v) ? String(v) : v.toPrecision(6);
  if (typeof v === "object") return JSON.stringify(v);
  return String(v);
}

// toCSV renders a frame as CSV.
export function toCSV(f: Frame) {
  const esc = (s: string) =>
    /[",\n]/.test(s) ? '"' + s.replace(/"/g, '""') + '"' : s;
  const head = f.fields.map((x) => {
    const labels = x.labels
      ? Object.entries(x.labels)
          .map(([k, v]) => `${k}="${v}"`)
          .join(",")
      : "";
    return esc(labels ? `${x.name} {${labels}}` : x.name);
  });
  const lines = [head.join(",")];
  for (let i = 0; i < rowsOf(f); i++)
    lines.push(
      f.fields
        .map((x) =>
          esc(
            x.type === "time" && typeof x.values[i] === "number"
              ? new Date(x.values[i]).toISOString()
              : cellText(x.values[i]),
          ),
        )
        .join(","),
    );
  return lines.join("\n");
}

export function download(name: string, text: string, type = "text/csv") {
  const url = URL.createObjectURL(new Blob([text], { type }));
  const a = document.createElement("a");
  a.href = url;
  a.download = name;
  document.body.appendChild(a);
  a.click();
  a.remove();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}

// framesOf flattens a response's results in refId order.
export function framesOf(r: QueryResponse | null | undefined): Frame[] {
  if (!r?.results) return [];
  return Object.keys(r.results)
    .sort()
    .flatMap((k) => r.results![k].frames ?? []);
}

export function errorsOf(r: QueryResponse | null | undefined): string[] {
  if (!r?.results) return [];
  return Object.entries(r.results)
    .filter(([, v]) => v.error)
    .map(([k, v]) => `${k}: ${v.error}`);
}

// Folders hold dashboards, rules and SLOs.
export type Folder = { id: string; uid: string; title: string };
export const loadFolders = () =>
  api<Folder[]>("/dashboard-folders").catch(() => [] as Folder[]);

// Rule states counted by the evaluator.
export type RuleState = Record<string, number>;

// kv helpers for label and annotation editors.
export const toPairs = (m: Record<string, string> | null | undefined) =>
  Object.entries(m ?? {});
export const fromPairs = (p: [string, string][]) =>
  Object.fromEntries(p.filter(([k]) => k.trim() !== ""));
