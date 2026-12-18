// The performance layer's settings and status as the API returns them
// (GET /api/performance/settings and /api/performance/status), and the
// small calculations the Performance card makes with them.

export type AnswerKind =
  | "proxmox"
  | "registry"
  | "versions"
  | "cloud"
  | "dns"
  | "permissions"
  | "rollups"
  | "search"
  | "catalog";

export type PerformanceSettings = {
  enabled: boolean;
  lifetimes: Partial<Record<AnswerKind, number>>;
  seenBatchSeconds: number;
  sampleBatchSeconds: number;
  liveState: boolean;
  cacheMemoryPercent: number;
  apiKeyPerMinute: number;
  webhookPerMinute: number;
  domainPerMinute: number;
  duplicateSeconds: number;
  version: number;
};

export type PerformanceStatus = {
  connection: {
    configured: boolean;
    password: boolean;
    tls: boolean;
    separate: boolean;
    cachePassword: boolean;
    cacheTLS: boolean;
  };
  memory: { used: number; limit: number; policy: string; over: boolean } | null;
  stats: {
    kinds: { kind: AnswerKind; hits: number; misses: number }[];
    bypasses: number;
    errors: number;
    refused: number;
    rejected: number;
    budgetSkips: number;
    seenBuffered: number;
    seenDirect: number;
    seenFlushed: number;
    sampleBuffered: number;
    sampleDirect: number;
    sampleFlushed: number;
    seenFailed: number;
    sampleDropped: number;
    liveHits: number;
    liveMisses: number;
    lastError: string;
    down: boolean;
    bumps: number;
    pendingBumps: boolean;
    limited: number;
    duplicates: number;
  };
  seenBatching: boolean;
  sampleBatching: boolean;
  liveState: boolean;
  lastFlush: string | null;
};

/** answerKinds are the kinds of answers Core caches, in the order the card
 * shows them, with their labels. */
/** maxLifetime is the most seconds a kind of answer may be kept. Proxmox
 * clusters change outside Core too, so theirs is short. */
export function maxLifetime(kind: AnswerKind) {
  if (kind === "permissions") return 30;
  return kind === "proxmox" ? 120 : 3600;
}

export const answerKinds: { kind: AnswerKind; label: string }[] = [
  { kind: "proxmox", label: "Proxmox Clusters" },
  { kind: "registry", label: "Registry Browsing" },
  { kind: "versions", label: "Image Version Checks" },
  { kind: "cloud", label: "Cloud Providers" },
  { kind: "dns", label: "Reverse DNS" },
];

/** computedKinds are the results Core computes from its own data and keeps
 * until something they show changes. */
export const computedKinds: { kind: AnswerKind; label: string }[] = [
  { kind: "permissions", label: "People's Permissions" },
  { kind: "rollups", label: "Summary Pages" },
  { kind: "search", label: "Search Results" },
  { kind: "catalog", label: "Plugin Catalogue" },
];

/** allKinds are every kind the card shows counts for. */
export const allKinds = [...answerKinds, ...computedKinds];

/** sameSettings reports whether two settings say the same (the version
 * aside), so the card knows whether there is anything to save. */
export function sameSettings(a: PerformanceSettings, b: PerformanceSettings) {
  return (
    a.enabled === b.enabled &&
    a.seenBatchSeconds === b.seenBatchSeconds &&
    a.sampleBatchSeconds === b.sampleBatchSeconds &&
    a.liveState === b.liveState &&
    a.cacheMemoryPercent === b.cacheMemoryPercent &&
    limitFields.every(({ key }) => a[key] === b[key]) &&
    allKinds.every(
      ({ kind }) => (a.lifetimes[kind] ?? 0) === (b.lifetimes[kind] ?? 0),
    )
  );
}

/** formatBytes is a byte count in KB, MB or GB, one decimal from MB up. */
export function formatBytes(n: number) {
  if (n < 1024) return `${n} B`;
  if (n < 1024 * 1024) return `${Math.round(n / 1024)} KB`;
  if (n < 1024 * 1024 * 1024) return `${(n / 1024 / 1024).toFixed(1)} MB`;
  return `${(n / 1024 / 1024 / 1024).toFixed(1)} GB`;
}

/** memoryShare is how much of Valkey's memory limit is used, as text. */
export function memoryShare(m: { used: number; limit: number }) {
  if (!m.limit) return "no limit set";
  return `${Math.round((m.used / m.limit) * 100)}%`;
}

/** limitFields are the shared limits and the duplicate window, with their
 * bounds (as Core checks them). */
export const limitFields: {
  key:
    | "apiKeyPerMinute"
    | "webhookPerMinute"
    | "domainPerMinute"
    | "duplicateSeconds";
  label: string;
  hint: string;
  min: number;
  max: number;
}[] = [
  {
    key: "apiKeyPerMinute",
    label: "API Key Requests per Minute",
    hint: "Per API key. 0 turns the limit off.",
    min: 0,
    max: 1000000,
  },
  {
    key: "webhookPerMinute",
    label: "Webhook Deliveries per Minute",
    hint: "Per incoming webhook or alert integration. 0 turns the limit off.",
    min: 0,
    max: 1000000,
  },
  {
    key: "domainPerMinute",
    label: "Requests per Minute on Tenant Domains",
    hint: "Per domain and address, on public tenant pages. 0 turns the limit off.",
    min: 0,
    max: 1000000,
  },
  {
    key: "duplicateSeconds",
    label: "Duplicate Window (Seconds)",
    hint: "0 to 600. How long a repeated delivery is recognised. 0 turns it off.",
    min: 0,
    max: 600,
  },
];
