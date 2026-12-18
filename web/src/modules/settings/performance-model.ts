// The performance layer's settings and status as the API returns them
// (GET /api/performance/settings and /api/performance/status), and the
// small calculations the Performance card makes with them.

export type AnswerKind = "proxmox" | "registry" | "versions" | "cloud" | "dns";

export type PerformanceSettings = {
  enabled: boolean;
  lifetimes: Partial<Record<AnswerKind, number>>;
  seenBatchSeconds: number;
  sampleBatchSeconds: number;
  liveState: boolean;
  cacheMemoryPercent: number;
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
  return kind === "proxmox" ? 120 : 3600;
}

export const answerKinds: { kind: AnswerKind; label: string }[] = [
  { kind: "proxmox", label: "Proxmox Clusters" },
  { kind: "registry", label: "Registry Browsing" },
  { kind: "versions", label: "Image Version Checks" },
  { kind: "cloud", label: "Cloud Providers" },
  { kind: "dns", label: "Reverse DNS" },
];

/** sameSettings reports whether two settings say the same (the version
 * aside), so the card knows whether there is anything to save. */
export function sameSettings(a: PerformanceSettings, b: PerformanceSettings) {
  return (
    a.enabled === b.enabled &&
    a.seenBatchSeconds === b.seenBatchSeconds &&
    a.sampleBatchSeconds === b.sampleBatchSeconds &&
    a.liveState === b.liveState &&
    a.cacheMemoryPercent === b.cacheMemoryPercent &&
    answerKinds.every(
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
