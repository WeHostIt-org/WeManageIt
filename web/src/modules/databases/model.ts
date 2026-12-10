// The Databases page's data and the rules that turn samples into words.
import type { Tone } from "../../components/workspace";

export type Engine = "postgres" | "valkey" | "redis";
export type InstanceStatus = "core" | "monitored" | "found" | "gone";

export type Instance = {
  id: string;
  name: string;
  engine: Engine;
  source: "core" | "discovered" | "manual";
  status: InstanceStatus;
  environmentId: string;
  environmentName: string;
  container: string;
  image: string;
  stackId: string;
  stackName: string;
  host: string;
  port: number;
  throughAgent: boolean;
  allowPrivate: boolean;
  tlsMode: string;
  database: string;
  username: string;
  hasLogin: boolean;
  backgroundSeconds: number | null;
  backgroundSecondsUsed: number;
  version: string;
  role: string;
  lastSampleAt: string | null;
  lastError: string;
  revision: number;
  setup?: { commands: string[]; note: string };
};

export type Missing = { what: string; grant: string };

export type Sample = {
  at: string;
  ok: boolean;
  error?: string;
  durationMs: number;
  interval: number;
  skipped?: number;
  engine: Engine;
  version?: string;
  role?: string;
  uptimeSeconds?: number;
  gauges?: Record<string, number>;
  rates?: Record<string, number | null>;
  info?: Record<string, string>;
  missing?: Missing[];
};

export type Settings = {
  backgroundSeconds: number;
  revision: number;
  updatedBy: string;
  updatedAt: string | null;
};

export const engineLabel = (e: Engine) =>
  ({ postgres: "PostgreSQL", valkey: "Valkey", redis: "Redis" })[e] ?? e;

/** statusText is an instance's state in words, with its tone. */
export function statusText(i: Pick<Instance, "status">): [string, Tone] {
  switch (i.status) {
    case "core":
      return ["Core's Own", "neutral"];
    case "monitored":
      return ["Monitored", "good"];
    case "found":
      return ["Found, Not Monitored", "unknown"];
    case "gone":
      return ["Container Gone", "warn"];
  }
}

export type Freshness = { tone: Tone; label: string; detail?: string };

/** freshness says whether what the page shows is live. A failed sample
 * and a sample older than three intervals are never shown as fresh. */
export function freshness(
  last: Sample | undefined,
  interval: number,
  now = Date.now(),
): Freshness {
  if (!last) return { tone: "unknown", label: "Waiting For The First Sample" };
  if (!last.ok)
    return {
      tone: "bad",
      label: "Sampling Failed",
      detail: last.error || "The database did not answer",
    };
  const age = (now - new Date(last.at).getTime()) / 1000;
  if (age > 3 * Math.max(interval, 1)) return { tone: "warn", label: "Stale" };
  return { tone: "good", label: "Live" };
}

/** lastGood is the newest successful sample. */
export const lastGood = (samples: Sample[]) =>
  [...samples].reverse().find((s) => s.ok);

/** remember keeps the newest samples, up to max. */
export function remember(samples: Sample[], next: Sample, max = 60) {
  const out = [...samples, next];
  return out.length > max ? out.slice(out.length - max) : out;
}

/** Unknown values say so; they are never shown as zero. */
export const unknown = "Unknown";

export function count(n: number | undefined) {
  return n === undefined || !Number.isFinite(n)
    ? unknown
    : Math.round(n).toLocaleString();
}

/** rate shows a per-second rate; a gap (first sample or a restart) is
 * a dash with words for assistive technology. */
export function rate(r: number | null | undefined, unit = "/s") {
  if (r === null || r === undefined || !Number.isFinite(r)) return "—";
  const v = r >= 100 ? Math.round(r).toLocaleString() : r.toFixed(1);
  return v + " " + unit;
}

export function percent(r: number | null | undefined) {
  if (r === null || r === undefined || !Number.isFinite(r)) return "—";
  return (r * 100).toFixed(r >= 0.999 || r < 0.1 ? 1 : 0) + "%";
}

/** connectionUse is connections against the limit, with a near-limit
 * state at 80% and full at 95%, in words. */
export function connectionUse(used?: number, limit?: number) {
  if (used === undefined || !limit)
    return { text: unknown, tone: "unknown" as Tone };
  const share = used / limit;
  const text = `${used.toLocaleString()} of ${limit.toLocaleString()}`;
  if (share >= 0.95) return { text, tone: "bad" as Tone, state: "Full" };
  if (share >= 0.8) return { text, tone: "warn" as Tone, state: "Near Limit" };
  return { text, tone: "good" as Tone };
}

/** memoryUse is used memory against maxmemory; Valkey without a limit
 * says so. Warn at 80%, bad at 90%. */
export function memoryUse(used?: number, max?: number) {
  if (used === undefined) return { share: undefined, tone: "unknown" as Tone };
  if (!max)
    return { share: undefined, tone: "neutral" as Tone, state: "No Limit" };
  const share = used / max;
  if (share >= 0.9) return { share, tone: "bad" as Tone, state: "Nearly Full" };
  if (share >= 0.8) return { share, tone: "warn" as Tone, state: "Filling" };
  return { share, tone: "good" as Tone };
}

export function uptime(seconds?: number) {
  if (!seconds) return unknown;
  const d = Math.floor(seconds / 86400),
    h = Math.floor((seconds % 86400) / 3600),
    m = Math.floor((seconds % 3600) / 60);
  if (d) return `${d} d ${h} h`;
  if (h) return `${h} h ${m} min`;
  return `${m} min`;
}

export const address = (i: Instance) =>
  i.throughAgent
    ? `127.0.0.1:${i.port} on ${i.environmentName || "the server"}, through its agent`
    : i.host
      ? `${i.host.includes(":") ? `[${i.host}]` : i.host}:${i.port}`
      : unknown;

export const liveIntervals = [1, 2, 5];

/** formError checks the login form before it is sent. */
export function formError(f: {
  name: string;
  engine: Engine;
  host: string;
  port: string;
  throughAgent: boolean;
  environmentId: string;
  username: string;
  password: string;
  background: string;
}) {
  if (!f.name.trim()) return "Enter a name";
  if (f.throughAgent && !f.environmentId) return "Choose the server";
  if (!f.throughAgent && !f.host.trim()) return "Enter the host";
  const port = Number(f.port);
  if (f.port && (!Number.isInteger(port) || port < 1 || port > 65535))
    return "Enter a port from 1 to 65535";
  if (f.engine === "postgres" && f.password && !f.username.trim())
    return "Enter the user name of the monitoring login";
  if (f.background) {
    const b = Number(f.background);
    if (!Number.isInteger(b) || b < 5 || b > 300)
      return "Use a background interval from 5 to 300 seconds";
  }
  return "";
}
