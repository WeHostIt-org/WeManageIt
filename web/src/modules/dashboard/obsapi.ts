// Requests the dashboard makes to the Observe API: the batched panel
// query (Apache Arrow with a JSON fallback), data sources and metadata.
import { api, failure } from "../../lib/api";
import type { Frame, QueryResponse } from "../observe/lib/frames";

export type { Frame, QueryResponse };

export type DatasourceRef = { uid?: string; type?: string };

export type Datasource = {
  id: string;
  uid: string;
  kind: string;
  name: string;
  isDefault: boolean;
  builtin: boolean;
  queryLanguage: string;
  pluginId?: string;
  capabilities?: Record<string, boolean>;
};

export type Target = {
  refId: string;
  datasource?: DatasourceRef | null;
  hide?: boolean;
  [key: string]: unknown;
};

export type PanelQuery = {
  id: string;
  queries: Target[];
  maxDataPoints?: number;
  intervalMs?: number;
  timeFrom?: string;
  timeShift?: string;
  cacheTimeout?: string;
  compareTo?: string;
};

export type VarsPayload = Record<
  string,
  { values: string[]; all?: boolean; allValue?: string }
>;

export type QueryBody = {
  from: string;
  to: string;
  queries?: Target[];
  panels?: PanelQuery[];
  vars?: VarsPayload;
  adhoc?: { key: string; operator: string; value: string }[];
  dashboard?: string;
  timezone?: string;
  // refreshMs is the view's refresh interval: Core reuses a result for at
  // most a fifth of it.
  refreshMs?: number;
};

let sourcesCache: Promise<Datasource[]> | null = null;
// loadDatasources reads the data sources once per page load.
export function loadDatasources(fresh = false): Promise<Datasource[]> {
  if (!sourcesCache || fresh)
    sourcesCache = api<Datasource[]>("/observe/datasources").catch((e) => {
      sourcesCache = null;
      throw e;
    });
  return sourcesCache;
}

export const defaultSource = (list: Datasource[]) =>
  list.find((d) => d.isDefault) ??
  list.find((d) => d.uid === "wmi-metrics") ??
  list[0];

// dsUID reads a panel's or target's datasource ({uid} or a legacy name).
export function dsUID(ds: unknown): string {
  if (!ds) return "";
  if (typeof ds === "string") return ds;
  if (typeof ds === "object" && ds && "uid" in ds)
    return String((ds as DatasourceRef).uid ?? "");
  return "";
}

export function metadata(
  uid: string,
  what: string,
  opts: { label?: string; match?: string; q?: string } = {},
) {
  const p = new URLSearchParams({ what });
  if (opts.label) p.set("label", opts.label);
  if (opts.match) p.set("match", opts.match);
  if (opts.q) p.set("q", opts.q);
  return api<string[] | null>(
    `/observe/datasources/${encodeURIComponent(uid)}/metadata?${p}`,
  ).then((x) => x ?? []);
}

// postQuery runs the query API asking for Apache Arrow and decodes either
// answer (Arrow wmi-frames or JSON).
export async function postQuery(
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
  const { decodeResponse } = await import("../observe/lib/arrow");
  return decodeResponse(buf);
}

// framesOfResults flattens a panel's results to frames, in refId order,
// with the first error and the worst status.
export function framesOfResults(
  results:
    | Record<string, { frames: Frame[]; error?: string; status?: number }>
    | undefined,
) {
  const frames: Frame[] = [];
  let error = "";
  let status = 200;
  for (const k of Object.keys(results ?? {}).sort()) {
    const r = results![k];
    frames.push(
      ...(r.frames ?? []).map((f) => ({ ...f, refId: f.refId ?? k })),
    );
    if (r.error && !error) error = `${k}: ${r.error}`;
    if ((r.status ?? 200) > status) status = r.status ?? 200;
  }
  return { frames, error, status };
}

// download saves text as a file.
export function download(
  name: string,
  text: string,
  type = "application/json",
) {
  const url = URL.createObjectURL(new Blob([text], { type }));
  const a = document.createElement("a");
  a.href = url;
  a.download = name;
  document.body.appendChild(a);
  a.click();
  a.remove();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}

// toCSV writes a frame as CSV.
export function toCSV(f: Frame): string {
  const esc = (v: unknown) => {
    const s =
      v === null || v === undefined
        ? ""
        : typeof v === "object"
          ? JSON.stringify(v)
          : String(v);
    return /[",\n\r]/.test(s) ? `"${s.replace(/"/g, '""')}"` : s;
  };
  const head = f.fields.map((x) =>
    esc(
      x.labels && Object.keys(x.labels).length
        ? `${x.name} ${JSON.stringify(x.labels)}`
        : x.name,
    ),
  );
  const n = f.fields.reduce((m, x) => Math.max(m, x.values.length), 0);
  const lines = [head.join(",")];
  for (let i = 0; i < n; i++)
    lines.push(
      f.fields
        .map((x) =>
          esc(
            x.type === "time" && typeof x.values[i] === "number"
              ? new Date(x.values[i]).toISOString()
              : x.values[i],
          ),
        )
        .join(","),
    );
  return lines.join("\n");
}
