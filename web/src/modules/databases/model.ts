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
  postgres?: PostgresDetail;
  valkey?: ValkeyDetail;
  traffic?: Traffic;
};

export type ValkeyCommand = {
  name: string;
  calls: number;
  usec: number;
  usecPerCall: number;
  rejectedCalls: number;
  failedCalls: number;
  callsPerSecond: number | null;
  usecPerSecond: number | null;
};

export type ValkeyClient = {
  id: string;
  name: string;
  addr?: string;
  addrHidden?: boolean;
  user?: string;
  ageSeconds: number;
  idleSeconds: number;
  db: number;
  command: string;
  flags: string;
  queryBuffer: number;
  outputMemory: number;
  totalMemory: number;
  subscriptions: number;
  weManageIt?: boolean;
};

export type SlowEntry = {
  id: number;
  at: string;
  durationMicros: number;
  command: string;
  args: string[];
  argsMasked?: boolean;
  client?: string;
  clientHidden?: boolean;
  clientName?: string;
};

export type ValkeyDetail = {
  commands: ValkeyCommand[];
  clients: ValkeyClient[];
  clientsTotal: number;
  clientsProblem?: string;
  slowLog: { entries: SlowEntry[]; length: number; problem?: string };
  latency: { event: string; at: string; latestMs: number; maxMs: number }[];
  latencyProblem?: string;
  pubsub: {
    channels: number;
    patterns: number;
    top: { channel: string; subscribers: number }[];
    namesHidden?: boolean;
    problem?: string;
  };
  replicas: {
    name: string;
    addr?: string;
    addrHidden?: boolean;
    state: string;
    offset: number;
    lagBytes: number | null;
    lagSeconds: number | null;
  }[];
};

export type Traffic = {
  container?: string;
  inBytesPerSecond: number | null;
  outBytesPerSecond: number | null;
  at?: string;
  problem?: string;
};

export type Session = {
  pid: number;
  user: string;
  database: string;
  application: string;
  client?: string;
  clientHidden?: boolean;
  backendType: string;
  state: string;
  waitEventType?: string;
  waitEvent?: string;
  querySeconds: number | null;
  transactionSeconds: number | null;
  stateSeconds: number | null;
  blockedBy?: number[];
  waiting?: string;
  query: string;
  queryMasked?: boolean;
  weManageIt?: boolean;
  flags?: ("long-query" | "idle-in-transaction")[];
};

export type Standby = {
  pid: number;
  application: string;
  client?: string;
  clientHidden?: boolean;
  state: string;
  syncState: string;
  lagBytes: number | null;
  writeLagSeconds: number | null;
  flushLagSeconds: number | null;
  replayLagSeconds: number | null;
};

export type IORow = {
  backendType: string;
  context: string;
  reads: number | null;
  writes: number | null;
  extends: number | null;
  hits: number | null;
  evictions: number | null;
};

export type Statement = {
  id: string;
  database: string;
  user: string;
  calls: number;
  totalMs: number;
  meanMs: number;
  rows: number;
  callsPerSecond: number | null;
  timeMsPerSecond: number | null;
  query: string;
  queryMasked?: boolean;
};

export type PostgresDetail = {
  sessions: Session[];
  sessionsTotal: number;
  readsAllSessions: boolean;
  standbys: Standby[];
  receiver?: {
    status: string;
    replayDelaySeconds: number | null;
    replayLagBytes: number | null;
  };
  io?: IORow[];
  statements?: {
    installed: boolean;
    problem?: string;
    setup?: string[];
    at: string;
    items: Statement[];
  };
};

/** LiveOpen is the first event of a live stream. */
export type LiveOpen = {
  interval: number;
  background: number;
  sensitive: boolean;
  masked: boolean;
  longQuerySeconds: number;
  idleTransactionSeconds: number;
  history: Sample[];
};

/** AlertRules are the starter alert rules, each off until turned on. */
export type AlertRules = {
  connections: boolean;
  connectionsPercent: number;
  idleTransaction: boolean;
  idleTransactionMinutes: number;
  blocked: boolean;
  blockedMinutes: number;
  replication: boolean;
  replicationMegabytes: number;
  xidAge: boolean;
  xidAgePercent: number;
  memory: boolean;
  memoryPercent: number;
  rejectedWrites: boolean;
  blockedClients: boolean;
  blockedClientsCount: number;
  valkeyReplication: boolean;
  valkeyReplicationMegabytes: number;
};

/** alertRuleList is how Databases Settings shows the rules: the switch,
 * its threshold (if any) and the threshold's unit and range. */
export const alertRuleList: {
  engine: "PostgreSQL" | "Valkey and Redis";
  on: keyof AlertRules;
  label: string;
  value?: keyof AlertRules;
  unit?: string;
  min?: number;
  max?: number;
  hint: string;
}[] = [
  {
    engine: "PostgreSQL",
    on: "connections",
    label: "Connections Near the Limit",
    value: "connectionsPercent",
    unit: "%",
    min: 1,
    max: 100,
    hint: "Warning from this share of max_connections, critical from 95%.",
  },
  {
    engine: "PostgreSQL",
    on: "idleTransaction",
    label: "Idle in Transaction",
    value: "idleTransactionMinutes",
    unit: "minutes",
    min: 1,
    max: 1440,
    hint: "A session idle in an open transaction this long.",
  },
  {
    engine: "PostgreSQL",
    on: "blocked",
    label: "Blocked by a Lock",
    value: "blockedMinutes",
    unit: "minutes",
    min: 1,
    max: 1440,
    hint: "A session waiting for a lock this long.",
  },
  {
    engine: "PostgreSQL",
    on: "replication",
    label: "Standby Behind",
    value: "replicationMegabytes",
    unit: "MB",
    min: 1,
    max: 1048576,
    hint: "A standby's replay this far behind its primary.",
  },
  {
    engine: "PostgreSQL",
    on: "xidAge",
    label: "Transaction ID Age",
    value: "xidAgePercent",
    unit: "%",
    min: 1,
    max: 95,
    hint: "Warning from this share of the wraparound limit, critical from 75%.",
  },
  {
    engine: "Valkey and Redis",
    on: "memory",
    label: "Memory Filling Up",
    value: "memoryPercent",
    unit: "%",
    min: 1,
    max: 100,
    hint: "Warning from this share of maxmemory, critical 10 points higher.",
  },
  {
    engine: "Valkey and Redis",
    on: "rejectedWrites",
    label: "Writes Refused",
    hint: "Critical as soon as writes are refused for memory, or keys are evicted on a noeviction server.",
  },
  {
    engine: "Valkey and Redis",
    on: "blockedClients",
    label: "Blocked Clients",
    value: "blockedClientsCount",
    unit: "clients",
    min: 1,
    max: 100000,
    hint: "This many clients waiting in blocking commands.",
  },
  {
    engine: "Valkey and Redis",
    on: "valkeyReplication",
    label: "Replica Behind",
    value: "valkeyReplicationMegabytes",
    unit: "MB",
    min: 1,
    max: 1048576,
    hint: "A replica's offset this far behind its primary.",
  },
];

export type Settings = {
  backgroundSeconds: number;
  longQuerySeconds: number;
  idleTransactionSeconds: number;
  alertRules?: AlertRules;
  revision: number;
  updatedBy: string;
  updatedAt: string | null;
};

/** list is a list from the API, or an empty one when it came as null or
 * was left out (an older Core sends null for some empty lists). */
const list = <T>(v: T[] | null | undefined): T[] => (Array.isArray(v) ? v : []);

/** readInstance is an instance as the page uses it: every list is a list. */
export function readInstance(i: Instance): Instance {
  return i.setup
    ? { ...i, setup: { ...i.setup, commands: list(i.setup.commands) } }
    : i;
}

/** readSample is a sample as the page uses it, whatever Core sent: every
 * list in it is a list (empty when it came as null or was left out), and
 * a live section that is there has all its parts. A missing section stays
 * missing, so the page shows that it waits for a live reading. */
export function readSample(s: Sample): Sample {
  const out: Sample = { ...s, missing: list(s.missing) };
  const p = s.postgres;
  if (p) {
    out.postgres = {
      ...p,
      sessions: list(p.sessions),
      sessionsTotal: p.sessionsTotal ?? list(p.sessions).length,
      standbys: list(p.standbys),
      // No io means the server has no pg_stat_io; that is not an empty list.
      io: p.io ?? undefined,
      receiver: p.receiver ?? undefined,
      statements: p.statements
        ? {
            ...p.statements,
            items: list(p.statements.items),
            setup: list(p.statements.setup),
          }
        : undefined,
    };
  } else out.postgres = undefined;
  const v = s.valkey;
  if (v) {
    const slow = v.slowLog ?? { entries: [], length: 0 };
    out.valkey = {
      ...v,
      commands: list(v.commands),
      clients: list(v.clients),
      clientsTotal: v.clientsTotal ?? list(v.clients).length,
      slowLog: {
        ...slow,
        entries: list(slow.entries).map((e) => ({ ...e, args: list(e.args) })),
        length: slow.length ?? 0,
      },
      latency: list(v.latency),
      pubsub: {
        ...v.pubsub,
        channels: v.pubsub?.channels ?? 0,
        patterns: v.pubsub?.patterns ?? 0,
        top: list(v.pubsub?.top),
      },
      replicas: list(v.replicas),
    };
  } else out.valkey = undefined;
  return out;
}

/** readLiveOpen is a live stream's first event with its history read. */
export function readLiveOpen(o: LiveOpen): LiveOpen {
  return { ...o, history: list(o.history).map(readSample) };
}

export const engineLabel = (e: Engine) =>
  ({ postgres: "PostgreSQL", valkey: "Valkey", redis: "Redis" })[e] ?? e;

/** hostOf is where an instance runs, in the words of its list. */
export const hostOf = (i: Instance) =>
  i.source === "core" ? "Core" : i.environmentName || i.host || "Unknown";

export type DatabaseFilter = {
  query: string;
  host: string;
  engine: string;
  status: string;
};
export const noFilter: DatabaseFilter = {
  query: "",
  host: "",
  engine: "",
  status: "",
};

/** filterDatabases keeps the instances that match every choice, and whose
 * name, place, container or image has every word. */
export function filterDatabases(list: Instance[], f: DatabaseFilter) {
  const words = f.query.toLowerCase().split(/\s+/).filter(Boolean);
  return list.filter((i) => {
    if (f.host && hostOf(i) !== f.host) return false;
    if (f.engine && i.engine !== f.engine) return false;
    if (f.status && i.status !== f.status) return false;
    const text = [
      i.name,
      hostOf(i),
      i.host,
      i.container,
      i.image,
      i.stackName,
      i.database,
      engineLabel(i.engine),
      i.version,
    ]
      .join(" ")
      .toLowerCase();
    return words.every((w) => text.includes(w));
  });
}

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
  if (!last) return { tone: "unknown", label: "Waiting for the First Sample" };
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

/** remember keeps the newest samples, up to max. Only the newest good
 * sample keeps its live detail (sessions, statements): older ones keep
 * their numbers for charts. */
export function remember(samples: Sample[], next: Sample, max = 60) {
  const all = [...samples, next];
  const out = all.length > max ? all.slice(all.length - max) : all;
  let keep = out.length - 1;
  while (keep >= 0 && !out[keep].ok) keep--;
  return out.map((s, i) =>
    i !== keep && (s.postgres || s.valkey)
      ? { ...s, postgres: undefined, valkey: undefined }
      : s,
  );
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

/** duration says how long something has run: "4.2 s", "3 min 5 s",
 * "2 h 4 min"; unknown when the login could not read it. */
export function duration(seconds: number | null | undefined) {
  if (seconds === null || seconds === undefined || !Number.isFinite(seconds))
    return "—";
  const s = Math.max(0, seconds);
  if (s < 10) return `${s.toFixed(1)} s`;
  if (s < 60) return `${Math.floor(s)} s`;
  const m = Math.floor(s / 60);
  if (m < 60) return `${m} min ${Math.floor(s % 60)} s`;
  const h = Math.floor(m / 60);
  if (h < 48) return `${h} h ${m % 60} min`;
  return `${Math.floor(h / 24)} d ${h % 24} h`;
}

/** sessionState is a session's state in words with its tone; thresholds
 * the session is over come first, so they are never told by colour. */
export function sessionState(s: Session): [string, Tone] {
  if (s.flags?.includes("long-query")) return ["Long Running", "warn"];
  if (s.flags?.includes("idle-in-transaction"))
    return ["Idle in Transaction Too Long", "warn"];
  if (s.blockedBy?.length) return ["Blocked", "bad"];
  switch (s.state) {
    case "active":
      return s.waitEventType === "Lock"
        ? ["Waiting for a Lock", "warn"]
        : ["Active", "good"];
    case "idle":
      return ["Idle", "neutral"];
    case "idle in transaction":
      return ["Idle in Transaction", "neutral"];
    case "idle in transaction (aborted)":
      return ["Idle in Failed Transaction", "warn"];
    case "":
      return ["Not Readable", "unknown"];
    default:
      return [s.state.replace(/\b\w/g, (c) => c.toUpperCase()), "neutral"];
  }
}

export type SessionFilter =
  "all" | "active" | "idle-tx" | "waiting" | "flagged";

/** filterSessions keeps the sessions a filter asks for. */
export function filterSessions(list: Session[], f: SessionFilter) {
  switch (f) {
    case "active":
      return list.filter((s) => s.state === "active");
    case "idle-tx":
      return list.filter((s) => s.state.startsWith("idle in transaction"));
    case "waiting":
      return list.filter((s) => !!s.waitEventType || !!s.blockedBy?.length);
    case "flagged":
      return list.filter((s) => !!s.flags?.length);
    default:
      return list;
  }
}

export type SessionGroup = {
  name: string;
  weManageIt: boolean;
  sessions: Session[];
};

/** groupSessions groups sessions by application name: WeManageIt's own
 * first, then the rest by name; sessions without a name last. */
export function groupSessions(list: Session[]): SessionGroup[] {
  const groups = new Map<string, SessionGroup>();
  for (const s of list) {
    const name = s.application || "No Application Name";
    const g = groups.get(name) ?? {
      name,
      weManageIt: !!s.weManageIt,
      sessions: [],
    };
    g.sessions.push(s);
    groups.set(name, g);
  }
  const rank = (g: SessionGroup) =>
    g.weManageIt ? 0 : g.name === "No Application Name" ? 2 : 1;
  return [...groups.values()].sort(
    (a, b) => rank(a) - rank(b) || a.name.localeCompare(b.name),
  );
}

export type BlockNode = {
  pid: number;
  /** session is missing when the blocker is past the list's limit. */
  session?: Session;
  children: BlockNode[];
};

/** blockingTree is who blocks whom: each root holds a lock others wait
 * for and waits for nobody itself (or sits in a cycle). */
export function blockingTree(list: Session[]): BlockNode[] {
  const byPid = new Map(list.map((s) => [s.pid, s]));
  const waiters = new Map<number, number[]>();
  for (const s of list)
    for (const b of s.blockedBy ?? [])
      waiters.set(b, [...(waiters.get(b) ?? []), s.pid]);
  if (!waiters.size) return [];
  const build = (pid: number, seen: Set<number>): BlockNode => {
    const next = new Set(seen).add(pid);
    return {
      pid,
      session: byPid.get(pid),
      children: (waiters.get(pid) ?? [])
        .filter((c) => !next.has(c))
        .sort((a, b) => a - b)
        .map((c) => build(c, next)),
    };
  };
  const blocked = (pid: number) => !!byPid.get(pid)?.blockedBy?.length;
  let roots = [...waiters.keys()].filter((pid) => !blocked(pid));
  // Sessions that only block each other form a cycle: show one of them.
  if (!roots.length) roots = [Math.min(...waiters.keys())];
  return roots.sort((a, b) => a - b).map((pid) => build(pid, new Set()));
}

export type StatementSort = "total" | "mean" | "calls";

/** sortStatements orders statements, largest first. */
export function sortStatements(items: Statement[], by: StatementSort) {
  const key = (s: Statement) =>
    by === "total" ? s.totalMs : by === "mean" ? s.meanMs : s.calls;
  return [...items].sort((a, b) => key(b) - key(a));
}

/** milliseconds shows a time in ms, s or min. */
export function milliseconds(ms: number | null | undefined) {
  if (ms === null || ms === undefined || !Number.isFinite(ms)) return "—";
  if (ms < 1) return `${ms.toFixed(2)} ms`;
  if (ms < 1000) return `${ms.toFixed(ms < 10 ? 1 : 0)} ms`;
  if (ms < 60_000) return `${(ms / 1000).toFixed(1)} s`;
  return `${(ms / 60_000).toFixed(1)} min`;
}

/** xidUse is the oldest transaction ID age against the wraparound
 * limit: Watch from 50%, Near Wraparound from 75%. */
export function xidUse(age?: number, limit?: number) {
  if (age === undefined || !limit)
    return { text: unknown, tone: "unknown" as Tone };
  const share = age / limit;
  const text = `${percent(share)} of the limit`;
  if (share >= 0.75)
    return { text, share, tone: "bad" as Tone, state: "Near Wraparound" };
  if (share >= 0.5)
    return { text, share, tone: "warn" as Tone, state: "Watch" };
  return { text, share, tone: "good" as Tone };
}

/** byteRate shows bytes per second. */
export function byteRate(r: number | null | undefined) {
  if (r === null || r === undefined || !Number.isFinite(r)) return "—";
  const units = ["B/s", "KiB/s", "MiB/s", "GiB/s"];
  let i = 0,
    v = r;
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024;
    i++;
  }
  return `${v >= 10 || i === 0 ? Math.round(v) : v.toFixed(1)} ${units[i]}`;
}

/** series turns a run of samples into chart points for one value; a
 * failed sample or a gap is null, never zero. */
export function series(
  samples: Sample[],
  pick: (s: Sample) => number | null | undefined,
) {
  return samples.map((s) => {
    const v = s.ok ? pick(s) : null;
    return { at: s.at, value: v === undefined || v === null ? null : v };
  });
}

/** valkeyMemory is used memory against maxmemory for Valkey's overview:
 * Filling from 70% and Nearly Full from 85%, earlier than the summary,
 * because a full noeviction server refuses writes rather than evicting.
 * No Limit says so in words. */
export function valkeyMemory(used?: number, max?: number) {
  if (used === undefined)
    return { share: undefined, tone: "unknown" as Tone, text: unknown };
  if (!max)
    return {
      share: undefined,
      tone: "neutral" as Tone,
      state: "No Limit",
      text: unknown,
    };
  const share = used / max;
  const text = `${percent(share)} of maxmemory`;
  if (share >= 0.85)
    return { share, tone: "bad" as Tone, state: "Nearly Full", text };
  if (share >= 0.7)
    return { share, tone: "warn" as Tone, state: "Filling", text };
  return { share, tone: "good" as Tone, text };
}

/** persistence says, in words, how a Valkey keeps its data and whether
 * the last save or write failed. */
export function persistence(info: Record<string, string> = {}): {
  text: string;
  tone: Tone;
  state?: string;
} {
  const aof = info.aof_enabled === "1";
  const failed =
    info.rdb_last_bgsave_status === "err" ||
    (aof && info.aof_last_write_status === "err") ||
    (aof && info.aof_last_bgrewrite_status === "err");
  const text = aof ? "Append-only file and snapshots" : "Snapshots";
  if (failed) return { text, tone: "bad", state: "Last Save Failed" };
  return { text, tone: "good" };
}

export type CommandSort = "time" | "calls" | "perCall" | "rate";

/** sortCommands orders commands, largest first; a missing rate sorts
 * last. */
export function sortCommands(items: ValkeyCommand[], by: CommandSort) {
  const key = (c: ValkeyCommand) =>
    by === "time"
      ? c.usec
      : by === "calls"
        ? c.calls
        : by === "perCall"
          ? c.usecPerCall
          : (c.callsPerSecond ?? -1);
  return [...items].sort(
    (a, b) => key(b) - key(a) || a.name.localeCompare(b.name),
  );
}

export type ClientGroup = {
  name: string;
  weManageIt: boolean;
  clients: ValkeyClient[];
};

/** groupClients groups connections by client name: WeManageIt's own
 * first, then by name, unnamed last. */
export function groupClients(list: ValkeyClient[]): ClientGroup[] {
  const groups = new Map<string, ClientGroup>();
  for (const c of list) {
    const name = c.name || "No Client Name";
    const g = groups.get(name) ?? {
      name,
      weManageIt: !!c.weManageIt,
      clients: [],
    };
    g.clients.push(c);
    groups.set(name, g);
  }
  const rank = (g: ClientGroup) =>
    g.weManageIt ? 0 : g.name === "No Client Name" ? 2 : 1;
  return [...groups.values()].sort(
    (a, b) => rank(a) - rank(b) || a.name.localeCompare(b.name),
  );
}

/** micros shows microseconds as µs, ms or s. */
export function micros(us: number | null | undefined) {
  if (us === null || us === undefined || !Number.isFinite(us)) return "—";
  if (us < 1000) return `${us.toFixed(us < 10 ? 1 : 0)} µs`;
  return milliseconds(us / 1000);
}

/** kbps shows Valkey's instantaneous KB per second as bytes per second. */
export const kbps = (k: number | undefined) =>
  k === undefined ? "—" : byteRate(k * 1024);

/** databaseHash is the link to a database's page (and a tab), or to the
 * Databases list. */
export function databaseHash(id: string, tab = "") {
  if (!id) return "#Databases";
  return `#Databases?db=${encodeURIComponent(id)}${tab ? "&tab=" + encodeURIComponent(tab) : ""}`;
}

/** routeFromHash reads the database and tab a link names. */
export function routeFromHash(hash = location.hash) {
  const [page, query = ""] = hash.slice(1).split("?");
  if (decodeURIComponent(page) !== "Databases") return { db: "", tab: "" };
  const q = new URLSearchParams(query);
  return { db: q.get("db") ?? "", tab: q.get("tab") ?? "" };
}

/** Core's own instances have fixed IDs (internal/modules/databases). */
export const corePostgresID = "00000000-0000-4000-8000-0000000000d1";
export const coreValkeyID = "00000000-0000-4000-8000-0000000000d2";

/** databaseIn is the database a container runs: the one discovered in it,
 * not one of the same name on another Server. */
export const databaseIn = (
  list: Instance[],
  environment: string,
  container: string,
) =>
  list.find(
    (i) =>
      i.source === "discovered" &&
      i.environmentId === environment &&
      i.container === container,
  );
