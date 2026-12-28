// Network Quality: what Core answers (docs/NETWORK-QUALITY.md), the page's
// link, and how its numbers and states read.
import type { Tone } from "../../components/workspace";

export type LinkState = "ok" | "degraded" | "down" | "unreachable" | "unknown";
export type Method = "icmp" | "tcp" | "udp";
export type Topology = "full" | "hub" | "custom";

export type Link = {
  id: string;
  groupId: string;
  group: string;
  sourceId: string;
  source: string;
  targetId: string;
  target: string;
  address: string;
  method: Method;
  port: number;
  intervalSeconds: number;
  count: number;
  state: LinkState;
  since: string;
  problem: string;
  error: string;
  lastAt: string | null;
  p50Ms: number | null;
  p95Ms: number | null;
  jitterMs: number | null;
  loss: number | null;
  reverseId: string;
  reverseState: string;
  oneWay: boolean;
};

export type Pair = { a: string; b: string };
export type Target = { name: string; address: string };

export type GroupFields = {
  name: string;
  description: string;
  enabled: boolean;
  topology: Topology;
  members: string[];
  tags: string[];
  hubs: string[];
  pairs: Pair[];
  targets: Target[];
  method: Method;
  port: number;
  intervalSeconds: number;
  count: number;
  size: number;
  timeoutMs: number;
  maxLinks: number;
  warnRttMs: number;
  warnLoss: number;
  warnJitterMs: number;
  breaches: number;
  recoveries: number;
  alerts: boolean;
  capturePaths: boolean;
};

export type Group = GroupFields & {
  id: string;
  revision: number;
  links: Record<LinkState, number>;
  possible: number;
  memberCount: number;
  createdAt: string;
  updatedAt: string;
};

export type Preview = {
  servers: number;
  links: number;
  possible: number;
  sampled: boolean;
  packetsPerSecond: number;
  bitsPerSecond: number;
  withoutProbes: number;
};

export type Overview = {
  links: Record<LinkState, number>;
  oneWay: number;
  groups: number;
  servers: number;
  probing: number;
  worst: Link[];
  manage: boolean;
};

export type Stats = {
  sent: number;
  received: number;
  loss: number | null;
  minMs: number | null;
  p50Ms: number | null;
  p95Ms: number | null;
  maxMs: number | null;
  jitterMs: number | null;
};

export type History = {
  from: string;
  to: string;
  stepSeconds: number;
  points: (Stats & { at: string })[];
  summary: Stats;
  previous: (Stats & { at: string })[];
  before: Stats | null;
};

export type Hop = {
  ttl: number;
  address: string;
  sent: number;
  received: number;
  avgUs: number;
};

export type NetPath = {
  id: string;
  reason: "baseline" | "degraded" | "recovered" | "manual";
  at: string;
  address: string;
  reached: boolean;
  hops: Hop[];
  error: string;
};

export type Cell = {
  linkId: string;
  sourceId: string;
  targetId: string;
  state: LinkState;
  oneWay: boolean;
  now: Stats | null;
  before: Stats | null;
};

export type MatrixData = {
  groupId: string;
  window: string;
  from: string;
  to: string;
  nodes: { id: string; name: string; external: boolean }[];
  cells: Cell[];
};

export type Host = {
  id: string;
  name: string;
  probes: boolean;
  /** address is where the others measure it; addresses are only what its
   * agent says, and never used. */
  address: string;
  addresses: string[];
  peer: string;
  override: string;
  echoPort: number;
  problem: string;
  planError: string;
  current: boolean;
  slowed: boolean;
  packetsPerSecond: number;
  lastResults: string | null;
  groups: string[];
};

export type Settings = {
  rawDays: number;
  hourDays: number;
  packetsPerSecond: number;
  pathMinutes: number;
  revision: number;
  updatedBy: string;
  updatedAt: string;
};

export const stateLabels: Record<LinkState, string> = {
  ok: "Healthy",
  degraded: "Degraded",
  down: "Down",
  unreachable: "Unreachable",
  unknown: "Not Measured",
};
export const stateTones: Record<LinkState, Tone> = {
  ok: "good",
  degraded: "warn",
  down: "bad",
  unreachable: "bad",
  unknown: "unknown",
};
export const stateList = Object.keys(stateLabels) as LinkState[];

export const methodLabels: Record<Method, string> = {
  icmp: "ICMP Echo",
  tcp: "TCP Connect",
  udp: "UDP Echo",
};
export const topologyLabels: Record<Topology, string> = {
  full: "Full Mesh",
  hub: "Hub and Spoke",
  custom: "Custom Pairs",
};
export const reasonLabels: Record<NetPath["reason"], string> = {
  baseline: "Healthy Baseline",
  degraded: "When It Degraded",
  recovered: "After Recovery",
  manual: "Captured by Hand",
};

/** newGroup is Core's defaults (GroupInput in internal/modules/netquality). */
export const newGroup: GroupFields = {
  name: "",
  description: "",
  enabled: true,
  topology: "full",
  members: [],
  tags: [],
  hubs: [],
  pairs: [],
  targets: [],
  method: "icmp",
  port: 443,
  intervalSeconds: 15,
  count: 5,
  size: 56,
  timeoutMs: 1000,
  maxLinks: 200,
  warnRttMs: 250,
  warnLoss: 5,
  warnJitterMs: 50,
  breaches: 3,
  recoveries: 3,
  alerts: true,
  capturePaths: true,
};

export const windows = [
  ["15m", "Last 15 Minutes"],
  ["1h", "Last Hour"],
  ["6h", "Last 6 Hours"],
  ["24h", "Last 24 Hours"],
  ["7d", "Last 7 Days"],
  ["30d", "Last 30 Days"],
] as const;
const hours: Record<string, number> = {
  "15m": 0.25,
  "1h": 1,
  "6h": 6,
  "24h": 24,
  "7d": 168,
  "30d": 720,
};

/** historyPath reads a link's window, with the one before it. */
export function historyPath(id: string, window: string, now = Date.now()) {
  // Whole minutes, so the page cache can keep an answer for a while.
  const to = Math.floor(now / 60_000) * 60_000;
  const from = to - (hours[window] ?? 6) * 3_600_000;
  const iso = (t: number) =>
    encodeURIComponent(new Date(t).toISOString().replace(".000", ""));
  return `/network-quality/links/${id}/history?from=${iso(from)}&to=${iso(to)}&compare=true`;
}

export function ms(v: number | null | undefined) {
  if (v === null || v === undefined) return "—";
  return (
    (v < 10 ? v.toFixed(2) : v < 100 ? v.toFixed(1) : v.toFixed(0)) + " ms"
  );
}
export function loss(v: number | null | undefined) {
  if (v === null || v === undefined) return "—";
  return (v === 0 || v >= 10 ? v.toFixed(0) : v.toFixed(1)) + "%";
}
export function traffic(bits: number) {
  if (bits < 1000) return Math.round(bits) + " bit/s";
  if (bits < 1e6) return (bits / 1000).toFixed(1) + " kbit/s";
  return (bits / 1e6).toFixed(1) + " Mbit/s";
}

/** change says how a value moved against the window before, in words; empty
 * when either is not known. */
export function change(
  now: number | null | undefined,
  before: number | null | undefined,
  show: (v: number) => string,
) {
  if (now === null || now === undefined) return "";
  if (before === null || before === undefined) return "";
  const d = now - before;
  if (Math.abs(d) < 0.01) return "Same as before";
  return `${show(Math.abs(d))} ${d > 0 ? "more" : "less"} than before`;
}

export type Measure = "p95" | "loss" | "jitter";
export const measures: [Measure, string][] = [
  ["p95", "Latency (p95)"],
  ["loss", "Packet Loss"],
  ["jitter", "Jitter"],
];
export const valueOf = (s: Stats | null, m: Measure) =>
  !s ? null : m === "p95" ? s.p95Ms : m === "loss" ? s.loss : s.jitterMs;
export const showValue = (v: number | null, m: Measure) =>
  m === "loss" ? loss(v) : ms(v);

/** heat is how strongly a cell is coloured, 0 to 4, against the group's
 * threshold: 0 far below, 2 near it, 3 past it and 4 far past. */
export function heat(value: number, limit: number) {
  if (limit <= 0) return 0;
  const r = value / limit;
  return r >= 2 ? 4 : r >= 1 ? 3 : r >= 0.6 ? 2 : r >= 0.25 ? 1 : 0;
}

export type Route = {
  tab: string;
  link: string;
  group: string;
  state: string;
  server: string;
};
const base = "#observe/network-quality";
export const isRoute = (hash: string) =>
  hash === base || hash.startsWith(base + "?");
export function routeFrom(hash: string): Route {
  const q = new URLSearchParams(isRoute(hash) ? hash.slice(base.length) : "");
  return {
    tab: q.get("tab") ?? "overview",
    link: q.get("link") ?? "",
    group: q.get("group") ?? "",
    state: q.get("state") ?? "",
    server: q.get("server") ?? "",
  };
}
export function routeHash(r: Partial<Route>) {
  const q = new URLSearchParams();
  for (const [k, v] of Object.entries(r))
    if (v && !(k === "tab" && v === "overview")) q.set(k, v);
  const s = q.toString();
  return base + (s ? "?" + s : "");
}

export type HopRow = {
  ttl: number;
  before?: Hop;
  after?: Hop;
  change: "same" | "moved" | "added" | "gone" | "silent";
};

/** comparePaths lines two captures up hop by hop. A hop that did not answer
 * in one of them says nothing about a change. */
export function comparePaths(before: Hop[], after: Hop[]): HopRow[] {
  const rows: HopRow[] = [];
  for (let i = 0; i < Math.max(before.length, after.length); i++) {
    const b = before[i],
      a = after[i];
    rows.push({
      ttl: i + 1,
      before: b,
      after: a,
      change: !b
        ? "added"
        : !a
          ? "gone"
          : !a.address || !b.address
            ? "silent"
            : a.address === b.address
              ? "same"
              : "moved",
    });
  }
  return rows;
}

/** formProblem checks a group before it is sent; Core checks everything
 * again. */
export function formProblem(g: GroupFields) {
  if (!g.name.trim()) return "Enter a name";
  if (!g.members.length && !g.tags.length && g.topology !== "custom")
    return "Choose at least one server or tag";
  if (g.topology === "hub" && !g.hubs.length) return "Choose at least one hub";
  if (g.topology === "custom" && !g.pairs.length && !g.targets.length)
    return "Add at least one pair or target";
  if (g.pairs.some((p) => !p.a || !p.b))
    return "Choose both servers of each pair";
  if (g.pairs.some((p) => p.a === p.b))
    return "A pair is two different servers";
  if (g.targets.some((t) => !t.address.trim()))
    return "Enter an address for each target";
  if (g.method !== "icmp" && !(g.port >= 1 && g.port <= 65535))
    return "Enter a port from 1 to 65535";
  return "";
}

/** sloDraft is the SLO of a link: the share of rounds that got an answer. */
export const sloDraft = (l: Link) => ({
  name: `Network ${l.source} to ${l.target}`.slice(0, 120),
  description: `Rounds of the ${l.group} group that got an answer.`,
  folderId: "",
  sli: {
    type: "threshold",
    query: `wmi_netmesh_up{link_id="${l.id}"}`,
    op: "ge",
    threshold: 1,
  },
  target: 0.995,
  windowDays: 28,
  alerting: { fastBurn: true, slowBurn: true, labels: {}, annotations: {} },
  labels: {},
});
