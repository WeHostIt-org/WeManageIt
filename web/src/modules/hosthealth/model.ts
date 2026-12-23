// Host health documents (docs/HOST-HEALTH.md) and how the page words them.
export type Level = "critical" | "warning" | "info";
export type HostProblem = {
  level: Level;
  area: string;
  title: string;
  detail: string;
};
// A value the server did not report is null.
type N = number | null;
export type HostDisk = {
  device: string;
  model: string;
  healthy: boolean | null;
  wearPercent: N;
  temperature: N;
  powerOnHours: N;
  reallocatedSectors: N;
  pendingSectors: N;
  mediaErrors: N;
  latencyMs: N;
  queue: N;
  busyPercent: N;
  readBytesPerSecond: N;
  writeBytesPerSecond: N;
};
export type HostArrayDisk = {
  name: string;
  role: string;
  healthy: boolean;
  errors: number;
  temperature: N;
};
export type HostArray = {
  name: string;
  kind: string;
  state: string;
  healthy: boolean;
  devices: N;
  missing: N;
  errors: N;
  syncPercent: N;
  sizeBytes: N;
  usedBytes: N;
  disks: HostArrayDisk[] | null;
};
export type HostFilesystem = {
  mount: string;
  type: string;
  sizeBytes: N;
  availableBytes: N;
  inodes: N;
  inodesFree: N;
  readOnly: boolean;
  missing: boolean;
};
export type HostSensor = {
  kind: "temperature" | "fan" | "power";
  chip: string;
  sensor: string;
  value: number;
  limit: N;
};
export type HostKernel = {
  release: string;
  system: string;
  newest: string;
  behind: boolean;
};
export type HostCount = { name: string; count: number };
export type CollectorReport = {
  name: string;
  state: string;
  cpuSeconds: number;
  seconds: number;
  droppedSeries: number;
};
export type HostHealth = {
  environmentId: string;
  name: string;
  at: string | null;
  problems: HostProblem[];
  collectors: CollectorReport[];
  disks: HostDisk[];
  arrays: HostArray[];
  datasets: { name: string; usedBytes: number; availableBytes: number }[];
  filesystems: HostFilesystem[];
  cpu: {
    load1: N;
    load5: N;
    load15: N;
    thermalThrottles: N;
    cores: { cpu: string; percent: N; stealPercent: N; hertz: N }[];
  };
  memory: {
    totalBytes: N;
    availableBytes: N;
    cachedBytes: N;
    buffersBytes: N;
    swapTotalBytes: N;
    swapFreeBytes: N;
    swapInBytesPerSecond: N;
    swapOutBytesPerSecond: N;
    oomKills: N;
  };
  links: {
    device: string;
    up: boolean | null;
    bitsPerSecond: N;
    errorsPerSecond: N;
    dropsPerSecond: N;
  }[];
  conntrackEntries: N;
  conntrackLimit: N;
  sensors: HostSensor[];
  units: HostCount[];
  failedUnits: string[];
  restartedUnits: HostCount[];
  timeSynchronized: boolean | null;
  timeOffsetSeconds: N;
  updatesPending: N;
  securityUpdatesPending: N;
  packageListsAgeSeconds: N;
  restartNeeded: boolean | null;
  kernel: HostKernel;
  processes: {
    name: string;
    container: string;
    count: number;
    cpuPercent: N;
    memoryBytes: number;
    diskBytesPerSecond: N;
  }[];
  certificates: { path: string; name: string; expires: string }[];
  gpus: {
    id: string;
    name: string;
    percent: N;
    memoryUsedBytes: N;
    memoryTotalBytes: N;
    temperature: N;
    watts: N;
  }[];
};
export type HostSummary = {
  environmentId: string;
  name: string;
  at: string | null;
  critical: number;
  warnings: number;
  problems: HostProblem[];
  kernel: HostKernel;
};
export type Collector = {
  name: string;
  title: string;
  reads: string;
  needs: string;
  defaultOn: boolean;
  intervalSeconds: number;
  minIntervalSeconds: number;
  maxSeries: number;
};
export type CollectorChoice = {
  name: string;
  on: boolean;
  intervalSeconds: number;
};
export type CollectSettings = {
  environmentId: string;
  name: string;
  collectors: CollectorChoice[];
  cpuPercent: number;
  certificatePaths: string[];
  default: boolean;
  editable: boolean;
  version: number;
};
export type CollectorList = {
  collectors: Collector[];
  servers: CollectSettings[];
};
export type Starter = {
  key: string;
  title: string;
  description: string;
  severity: string;
  expression: string;
  ruleUid: string;
};

export type Tone = "good" | "warn" | "bad" | "neutral" | "unknown";
export const levelTones: Record<Level, Tone> = {
  critical: "bad",
  warning: "warn",
  info: "neutral",
};
export const levelWords: Record<Level, string> = {
  critical: "Critical",
  warning: "Warning",
  info: "Notice",
};

/** collectorState says how a collector does, in words. */
export function collectorState(on: boolean, state?: string): [Tone, string] {
  if (!on) return ["neutral", "Off"];
  switch (state) {
    case "ok":
      return ["good", "Working"];
    case "not_installed":
      return ["warn", "Program not installed"];
    case "no_access":
      return ["warn", "No access"];
    case "nothing":
      return ["neutral", "Nothing to read"];
    case "error":
      return ["bad", "Failed"];
    default:
      return ["unknown", "No report yet"];
  }
}

/** fixed is a number with its unit, "Unknown" when the server gave none:
 * a missing reading never shows as zero. */
export const fixed = (n: N | undefined, unit = "", digits = 0) =>
  n === null || n === undefined
    ? "Unknown"
    : n.toLocaleString(undefined, { maximumFractionDigits: digits }) + unit;

/** counted is a number with the right form of its noun. */
export const counted = (n: number, one: string, many = one + "s") =>
  `${fixed(n)} ${n === 1 ? one : many}`;

export const usedPercent = (total: N, free: N) =>
  total && free !== null ? ((total - free) / total) * 100 : null;

export function linkSpeed(bits: N) {
  if (!bits) return "Unknown";
  return bits >= 1e9
    ? fixed(bits / 1e9, " Gbit/s", 1)
    : fixed(bits / 1e6, " Mbit/s");
}

export const sensorValue = (s: HostSensor) =>
  s.kind === "temperature"
    ? fixed(s.value, " °C", 1)
    : s.kind === "fan"
      ? fixed(s.value, " rpm")
      : fixed(s.value, " W", 1);

export const arrayKinds: Record<string, string> = {
  mdraid: "Software RAID",
  zfs: "ZFS",
  btrfs: "Btrfs",
  unraid: "Unraid",
};

/** daysLeft is the whole days until at, negative once it is past. */
export const daysLeft = (at: string, now = Date.now()) =>
  Math.floor((Date.parse(at) - now) / 86_400_000);

/** settingsBody is what a save sends: the chosen collectors, and one folder
 * per line without blanks or repeats. */
export function settingsBody(s: CollectSettings, folders: string) {
  const paths = folders
    .split("\n")
    .map((p) => p.trim())
    .filter(Boolean);
  return {
    collectors: s.collectors,
    cpuPercent: s.cpuPercent,
    certificatePaths: [...new Set(paths)],
    version: s.version,
  };
}

/** needsFolders says that Certificate Files is on with nowhere to look. */
export const needsFolders = (s: CollectSettings, folders: string) =>
  s.collectors.some((c) => c.name === "certificates" && c.on) &&
  !folders.trim();
