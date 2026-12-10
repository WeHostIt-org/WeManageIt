// Live data for dashboards and Explore (docs/OBSERVABILITY.md, "Live
// data"): the instance's refresh limits, the refresh choices they allow,
// the panel stream (POST /api/observe/stream) that replaces polling while a
// view refreshes, merging the newest points it sends into what a panel
// shows, and the "updated N s ago" freshness text.
import { useEffect, useState, useSyncExternalStore } from "react";
import { api, failure } from "../../lib/api";
import type { Frame } from "../observe/lib/frames";
import type { QueryBody } from "./obsapi";
import { durationMs, formatDuration, refreshChoices } from "./time";

// DEFAULT_LIVE_REFRESH is the interval a view refreshes at when someone
// turns live updates on without choosing one.
export const DEFAULT_LIVE_REFRESH = "15s";

export type LiveSettings = {
  defaultIntervalSeconds: number;
  minRefreshSeconds: number;
  streaming: boolean;
};

export const defaultLiveSettings: LiveSettings = {
  defaultIntervalSeconds: 15,
  minRefreshSeconds: 5,
  streaming: true,
};

let settingsCache: Promise<LiveSettings> | null = null;

// loadLiveSettings reads the instance's live settings once per page load.
export function loadLiveSettings(fresh = false): Promise<LiveSettings> {
  if (!settingsCache || fresh)
    settingsCache = api<{ live?: Partial<LiveSettings> }>("/observe/settings")
      .then((s) => ({ ...defaultLiveSettings, ...(s.live ?? {}) }))
      .catch(() => {
        settingsCache = null;
        return defaultLiveSettings;
      });
  return settingsCache;
}

export function useLiveSettings(): LiveSettings {
  const [s, setS] = useState(defaultLiveSettings);
  useEffect(() => {
    let alive = true;
    void loadLiveSettings().then((x) => alive && setS(x));
    return () => {
      alive = false;
    };
  }, []);
  return s;
}

// allowedChoices keeps the refresh choices at or above the instance's
// minimum ("" is off and always allowed).
export function allowedChoices(
  choices: string[] | undefined,
  minSeconds: number,
): string[] {
  const list = choices?.length ? ["", ...choices] : refreshChoices;
  return list.filter(
    (c, i, a) =>
      a.indexOf(c) === i &&
      (c === "" || durationMs(c) >= Math.max(5, minSeconds) * 1000),
  );
}

// clampRefresh raises a refresh interval below the instance's minimum to
// the minimum (a dashboard saved with 5 s on an instance that allows 10 s
// refreshes every 10 s).
export function clampRefresh(value: string, minSeconds: number): string {
  const ms = durationMs(value);
  if (!value || !Number.isFinite(ms)) return value;
  const floor = Math.max(5, minSeconds) * 1000;
  return ms < floor ? formatDuration(floor) : value;
}

// streamableRange says whether a range can be streamed: it ends now and
// starts a fixed span back (now-6h), so Core can slide it.
export const streamableRange = (r: { from: string; to: string }) =>
  r.to.trim() === "now" && /^now-\d+[smhdwMy]$/.test(r.from.trim());

// ---- Merging appended points ----

const labelsKey = (l?: Record<string, string>) =>
  l
    ? Object.keys(l)
        .sort()
        .map((k) => `${k}=${l[k]}`)
        .join(",")
    : "";

// seriesKey names a time series frame: its refId, name and the value
// field's labels.
export function seriesKey(f: Frame): string {
  const v = f.fields.find((x) => x.type !== "time");
  return `${f.refId ?? ""}|${f.name ?? ""}|${v?.name ?? ""}|${labelsKey(v?.labels)}`;
}

// isSeries is a time series frame: a time field and a number field. Frames
// in JSON (the stream) may carry null for an empty list.
const isSeries = (f: Frame) =>
  f.fields?.length === 2 &&
  f.fields[0].values != null &&
  f.fields[1].values != null &&
  f.fields[0].type === "time" &&
  f.fields[1].type === "number";

// mergeAppend merges the newest points of one query (refId) into a panel's
// frames: each series keeps its points before from and inside the range,
// and gains the new ones; series that are new are added. Frames of other
// queries are kept as they are.
export function mergeAppend(
  frames: Frame[],
  refId: string,
  incoming: Frame[],
  from: number,
  rangeFrom: number,
): Frame[] {
  const add = new Map<string, Frame>();
  for (const f of incoming) {
    const g = { ...f, refId: f.refId ?? refId };
    if (isSeries(g)) add.set(seriesKey(g), g);
  }
  const out: Frame[] = [];
  const seen = new Set<string>();
  for (const f of frames) {
    if ((f.refId ?? "") !== refId || !isSeries(f)) {
      out.push(f);
      continue;
    }
    const key = seriesKey(f);
    seen.add(key);
    const ts = Array.from(f.fields[0].values as ArrayLike<number>);
    const vs = Array.from(f.fields[1].values as ArrayLike<unknown>);
    const keepT: number[] = [];
    const keepV: unknown[] = [];
    for (let i = 0; i < ts.length; i++)
      if (ts[i] >= rangeFrom && ts[i] < from) {
        keepT.push(ts[i]);
        keepV.push(vs[i]);
      }
    const n = add.get(key);
    if (n) {
      keepT.push(...Array.from(n.fields[0].values as ArrayLike<number>));
      keepV.push(...Array.from(n.fields[1].values as ArrayLike<unknown>));
    }
    if (!keepT.length) continue; // the series left the range
    out.push({
      ...f,
      fields: [
        { ...f.fields[0], values: keepT },
        { ...f.fields[1], values: keepV },
      ],
    });
  }
  for (const [key, f] of add) if (!seen.has(key)) out.push(f);
  return out;
}

// ---- The panel stream ----

export type StreamReplace = {
  panel: string;
  results: Record<string, { frames: Frame[]; error?: string; status?: number }>;
  from: number;
  to: number;
};

export type StreamAppend = {
  panel: string;
  refId: string;
  from: number;
  to: number;
  result: { frames: Frame[]; error?: string; status?: number };
  rangeFrom: number;
  rangeTo: number;
};

export type StreamHandlers = {
  onOpen?: (intervalMs: number) => void;
  onReplace: (e: StreamReplace) => void;
  onAppend: (e: StreamAppend) => void;
};

// StreamEnd is why a stream stopped: Core's reason, or "" when the
// connection dropped.
export type StreamEnd = { reason: string; lifetime: boolean };

// openPanelStream runs a panel stream until it ends or signal aborts. It
// rejects when Core refuses the stream (streams off, too many, a range that
// does not end now), so the caller polls instead.
export async function openPanelStream(
  body: QueryBody & { refreshMs: number },
  handlers: StreamHandlers,
  signal: AbortSignal,
): Promise<StreamEnd> {
  const res = await fetch("/api/observe/stream", {
    method: "POST",
    credentials: "same-origin",
    signal,
    headers: {
      "Content-Type": "application/json",
      "X-WMI-Request": "1",
      Accept: "text/event-stream",
    },
    body: JSON.stringify(body),
  });
  if (!res.ok || !res.body) {
    if (res.status === 401) window.dispatchEvent(new Event("session-expired"));
    const data = await res
      .json()
      .catch(() => ({ error: "The stream could not be opened" }));
    throw failure(
      data.error || "The stream could not be opened",
      data,
      res.headers,
    );
  }
  const reader = res.body.getReader();
  const decoder = new TextDecoder();
  let buf = "";
  let end: StreamEnd = { reason: "", lifetime: false };
  const handle = (block: string) => {
    let name = "message";
    const data: string[] = [];
    for (const line of block.split("\n")) {
      if (line.startsWith("event:")) name = line.slice(6).trim();
      else if (line.startsWith("data:")) data.push(line.slice(5).trimStart());
    }
    if (!data.length) return;
    let v: any;
    try {
      v = JSON.parse(data.join("\n"));
    } catch {
      return;
    }
    if (name === "open") handlers.onOpen?.(Number(v.intervalMs) || 0);
    else if (name === "replace") handlers.onReplace(v as StreamReplace);
    else if (name === "append") handlers.onAppend(v as StreamAppend);
    else if (name === "end") {
      const reason = String(v.reason ?? "");
      end = { reason, lifetime: /lifetime/i.test(reason) };
    }
  };
  try {
    for (;;) {
      const { value, done } = await reader.read();
      if (done) break;
      buf += decoder.decode(value, { stream: true });
      let i: number;
      while ((i = buf.indexOf("\n\n")) >= 0) {
        handle(buf.slice(0, i));
        buf = buf.slice(i + 2);
      }
    }
  } finally {
    reader.releaseLock();
  }
  return end;
}

// ---- Freshness ----

// freshnessText says how long ago data was read, in words.
export function freshnessText(at: number, now: number): string {
  const s = Math.max(0, Math.round((now - at) / 1000));
  if (s < 2) return "Updated just now";
  if (s < 60) return `Updated ${s} s ago`;
  const m = Math.floor(s / 60);
  if (m < 60) return `Updated ${m} min ago`;
  return `Updated ${Math.floor(m / 60)} h ago`;
}

// A shared one-second clock, so many panels' "updated" texts tick together
// with one timer.
let clockNow = Date.now();
const clockSubs = new Set<() => void>();
let clockTimer: ReturnType<typeof setInterval> | undefined;
function subscribeClock(fn: () => void) {
  clockSubs.add(fn);
  if (!clockTimer)
    clockTimer = setInterval(() => {
      clockNow = Date.now();
      for (const s of clockSubs) s();
    }, 1000);
  return () => {
    clockSubs.delete(fn);
    if (!clockSubs.size && clockTimer) {
      clearInterval(clockTimer);
      clockTimer = undefined;
    }
  };
}

export function useNow(): number {
  return useSyncExternalStore(
    subscribeClock,
    () => clockNow,
    () => clockNow,
  );
}

// refreshMsOf reads a refresh value ("15s") as milliseconds, 0 when off.
export function refreshMsOf(value: string): number {
  const ms = durationMs(value);
  return Number.isFinite(ms) && ms > 0 ? ms : 0;
}
