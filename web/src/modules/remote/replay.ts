/** Replay of Remote Access recordings (docs/REMOTE-ACCESS.md, "Replay").
 *
 * A recording arrives as asciicast v2: a JSON header line, then one JSON
 * array per event, [seconds, kind, data]. Everything in it is terminal
 * output from a host, so it is only ever written into a terminal emulator
 * or shown as plain text: never parsed as HTML or run. */

export type CastHeader = {
  version: number;
  width: number;
  height: number;
  timestamp?: number;
  title?: string;
};
export type CastEvent = {
  t: number;
  kind: "o" | "i" | "r" | "m";
  data: string;
};
export type Cast = {
  header: CastHeader;
  events: CastEvent[];
  duration: number;
};

/** parseCast reads an asciicast v2 text. Lines it cannot read are skipped,
 * so a damaged line never stops the replay of the rest. */
export function parseCast(text: string): Cast {
  const lines = text.split("\n");
  let header: CastHeader = { version: 2, width: 80, height: 24 };
  try {
    const h = JSON.parse(lines[0] ?? "");
    if (h && typeof h === "object" && h.version === 2)
      header = {
        version: 2,
        width: clamp(Number(h.width) || 80, 1, 1000),
        height: clamp(Number(h.height) || 24, 1, 1000),
        timestamp: Number(h.timestamp) || undefined,
        title: typeof h.title === "string" ? h.title : undefined,
      };
  } catch {
    /* a missing header keeps the defaults */
  }
  const events: CastEvent[] = [];
  let last = 0;
  for (let i = 1; i < lines.length; i++) {
    const line = lines[i];
    if (!line) continue;
    let e: unknown;
    try {
      e = JSON.parse(line);
    } catch {
      continue;
    }
    if (!Array.isArray(e) || e.length < 3) continue;
    const [t, kind, data] = e;
    if (
      typeof t !== "number" ||
      !Number.isFinite(t) ||
      (kind !== "o" && kind !== "i" && kind !== "r" && kind !== "m") ||
      typeof data !== "string"
    )
      continue;
    // Times never go backwards, whatever the file says.
    last = Math.max(last, t);
    events.push({ t: last, kind, data });
  }
  return { header, events, duration: last };
}

const clamp = (n: number, lo: number, hi: number) =>
  Math.min(hi, Math.max(lo, Math.round(n)));

/** indexAt is the number of events at or before time t (seconds). */
export function indexAt(events: CastEvent[], t: number): number {
  let lo = 0,
    hi = events.length;
  while (lo < hi) {
    const mid = (lo + hi) >> 1;
    if (events[mid].t <= t) lo = mid + 1;
    else hi = mid;
  }
  return lo;
}

/** size parses a resize event's "COLSxROWS". */
export function size(data: string): { cols: number; rows: number } | null {
  const m = /^(\d{1,4})x(\d{1,4})$/.exec(data);
  if (!m) return null;
  return { cols: clamp(+m[1], 1, 1000), rows: clamp(+m[2], 1, 1000) };
}

// Escape sequences: CSI, OSC (ended by BEL or ST), and two-byte escapes.
const ansi =
  // eslint-disable-next-line no-control-regex
  /\x1b\[[0-?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)|\x1b[@-Z\\-_]|[\x00-\x08\x0b-\x1f\x7f]/g;

/** plain is output without escape sequences and control characters. */
export const plain = (s: string) => s.replace(ansi, "");

export type Match = { t: number; text: string };

/** search finds query in the recording's output (case-insensitive), with
 * the line around each match, at most limit matches. The text is plain,
 * for display as text. */
export function search(events: CastEvent[], query: string, limit = 200) {
  const q = query.trim().toLowerCase();
  const out: Match[] = [];
  if (!q) return out;
  let line = "",
    lineStart = 0;
  const flush = () => {
    const lower = line.toLowerCase();
    let from = 0;
    while (out.length < limit) {
      const i = lower.indexOf(q, from);
      if (i < 0) break;
      out.push({ t: lineStart, text: line.trim().slice(0, 200) });
      from = i + q.length;
      break;
    }
    line = "";
  };
  for (const e of events) {
    if (e.kind !== "o") continue;
    const text = plain(e.data.replace(/\r\n|\r/g, "\n"));
    const parts = text.split("\n");
    parts.forEach((part, i) => {
      if (i > 0) flush();
      if (!line) lineStart = e.t;
      line += part;
    });
    if (out.length >= limit) break;
  }
  if (out.length < limit) flush();
  return out;
}

export type Marker = { t: number; label: string };

/** markers are the places to jump to: each resize, each change of who
 * types in a shared session, and where output resumes after a pause of at
 * least gap seconds. */
export function markers(events: CastEvent[], gap = 5): Marker[] {
  const out: Marker[] = [];
  let last = -Infinity;
  for (const e of events) {
    if (e.kind === "r") {
      const s = size(e.data);
      if (s && e.t > 0)
        out.push({ t: e.t, label: `Resized to ${s.cols}×${s.rows}` });
    } else if (e.kind === "m") {
      out.push({ t: e.t, label: plain(e.data).slice(0, 200) });
    } else if (e.kind === "o") {
      if (e.t - last >= gap && last > -Infinity)
        out.push({ t: e.t, label: `After a ${formatTime(e.t - last)} pause` });
      last = e.t;
    }
  }
  return out.slice(0, 500);
}

/** formatTime shows seconds as m:ss, or h:mm:ss from an hour. */
export function formatTime(seconds: number) {
  const s = Math.max(0, Math.floor(seconds));
  const h = Math.floor(s / 3600),
    m = Math.floor((s % 3600) / 60),
    r = s % 60;
  const pad = (n: number) => String(n).padStart(2, "0");
  return h > 0 ? `${h}:${pad(m)}:${pad(r)}` : `${m}:${pad(r)}`;
}

export const speeds = [0.5, 1, 2, 4, 8, 16] as const;

/** formatBytes shows a size in KB, MB or GB. */
export function formatBytes(n: number) {
  if (n < 1024) return `${n} B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`;
  if (n < 1024 * 1024 * 1024) return `${(n / 1024 / 1024).toFixed(1)} MB`;
  return `${(n / 1024 / 1024 / 1024).toFixed(1)} GB`;
}
