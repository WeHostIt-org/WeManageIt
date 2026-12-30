// File Integrity (docs/FILE-INTEGRITY.md): types and pure helpers, tested
// in model.test.ts.
import type { DiffLine } from "../firewall/rulesets";

export type Tone = "good" | "warn" | "bad" | "neutral" | "unknown";

export type FIMConfig = {
  environmentId: string;
  enabled: boolean;
  paths: string[];
  exclude: string[];
  sensors: boolean;
  /** diffs keeps masked texts of listed files, to show what changed. */
  diffs: boolean;
  /** groupId is the group whose choice the Server follows. */
  groupId?: string;
  everyMinutes: number;
  maxFiles: number;
  maxMB: number;
  maxFileMB: number;
  cpuPercent: number;
  version: number;
  updatedAt?: string;
  updatedBy?: string;
};

export type FIMServer = {
  environmentId: string;
  name: string;
  eligible: boolean;
  enabled: boolean;
  sensors: boolean;
  diffs: boolean;
  /** group names the group whose choice the Server follows. */
  group?: string;
  everyMinutes: number;
  state: string;
  message: string;
  checkedAt: string | null;
  baselineAt: string | null;
  tookMs: number;
  files: number;
  hashedBytes: number;
  complete: boolean;
  stopped: string;
  dropped: number;
  refused: { path: string; reason: string }[];
  changes24h: number;
  scanning: boolean;
};

export type FIMOverview = {
  servers: FIMServer[];
  changes24h: number;
  stopped: boolean;
  canCollect: boolean;
  canSettings: boolean;
  /** diffs says that Servers may keep copies of listed files. */
  diffs: boolean;
};

export type FIMState = {
  size?: number;
  mode?: string;
  owner?: string;
  mtime?: string;
  sha256?: string;
  target?: string;
  skipped?: string;
  detail?: string;
};

export type ChangeKind = "added" | "modified" | "metadata" | "removed";

export type FIMChange = {
  id: number;
  environmentId: string;
  server: string;
  path: string;
  kind: string;
  change: ChangeKind;
  category: string;
  duringUpdate: boolean;
  before: FIMState | null;
  after: FIMState | null;
  detectedAt: string;
  /** diff says that a difference was kept. */
  diff: boolean;
};

export type FIMDiff = {
  lines: DiffLine[];
  /** onlyMasked: the difference is in what is hidden. */
  onlyMasked: boolean;
  truncated: boolean;
};

export type FIMGroup = {
  id: string;
  name: string;
  servers: number;
  /** own counts its Servers with a choice of their own. */
  own: number;
  config: FIMConfig | null;
};

export type FIMSettings = {
  stopped: boolean;
  /** diffs allows Servers to keep masked copies of listed files. */
  diffs: boolean;
  concurrency: number;
  version: number;
};

export const changeKinds: ChangeKind[] = [
  "added",
  "modified",
  "metadata",
  "removed",
];

export const categories = [
  "ssh_keys",
  "ssh",
  "cron",
  "systemd",
  "sudo",
  "account",
  "docker",
  "binary",
  "boot",
  "kernel_module",
  "container",
  "application",
  "config",
  "other",
];

/** defaultConfig is what a group starts from; the Core's own default. */
export const defaultConfig = (): FIMConfig => ({
  environmentId: "",
  enabled: true,
  paths: [
    "/etc",
    "/usr/local/bin",
    "/usr/local/sbin",
    "/root/.ssh",
    "/home/*/.ssh",
    "/opt",
    "/srv",
    "/var/spool/cron",
  ],
  exclude: ["*.swp", "/etc/ld.so.cache"],
  sensors: true,
  diffs: false,
  everyMinutes: 60,
  maxFiles: 20000,
  maxMB: 512,
  maxFileMB: 64,
  cpuPercent: 20,
  version: 0,
});

export const allowedRoots = [
  "/etc",
  "/usr",
  "/bin",
  "/sbin",
  "/lib",
  "/lib64",
  "/boot",
  "/opt",
  "/srv",
  "/root/.ssh",
  "/home/*/.ssh",
  "/var/spool/cron",
];

export function changeLabel(c: ChangeKind): string {
  return {
    added: "Added",
    modified: "Modified",
    metadata: "Permissions or Owner",
    removed: "Removed",
  }[c];
}

export function changeTone(c: ChangeKind): Tone {
  return c === "metadata" || c === "added" ? "neutral" : "warn";
}

export function categoryLabel(c: string): string {
  return (
    (
      {
        ssh_keys: "SSH keys",
        ssh: "SSH",
        cron: "Scheduled jobs",
        systemd: "Services",
        sudo: "Sudo",
        account: "Users and groups",
        docker: "Docker",
        binary: "Programs",
        boot: "Boot",
        kernel_module: "Kernel modules",
        container: "Containers",
        application: "Applications",
        config: "Configuration",
        other: "Other",
      } as Record<string, string>
    )[c] ?? c
  );
}

/** itemName shows a sensor item ("user:alice") in words, a path as is. */
export function itemName(path: string, kind: string): string {
  const i = path.indexOf(":");
  if (i < 0) return path;
  const name = path.slice(i + 1);
  switch (kind) {
    case "user":
      return `User ${name}`;
    case "group":
      return `Group ${name}`;
    case "module":
      return `Kernel module ${name}`;
    case "container":
      return `Container ${name}`;
  }
  return path;
}

/** serverState says, in words and never by colour alone, how a Server's
 * file integrity monitoring stands. */
export function serverState(s: FIMServer): { tone: Tone; text: string } {
  if (!s.eligible) return { tone: "unknown", text: "Needs host management" };
  if (!s.enabled) return { tone: "neutral", text: "Off" };
  if (s.scanning) return { tone: "neutral", text: "Scanning" };
  switch (s.state) {
    case "":
      return { tone: "neutral", text: "Waiting for the first scan" };
    case "ok":
      return s.complete
        ? { tone: "good", text: "Watching" }
        : { tone: "warn", text: "Partial scan" };
    case "old_agent":
      return { tone: "warn", text: "Agent needs an upgrade" };
    case "unavailable":
      return { tone: "warn", text: "Not available" };
  }
  return { tone: "bad", text: "Scan failed" };
}

export function stoppedText(reason: string): string {
  return (
    (
      {
        files: "it reached the most files per scan",
        bytes: "it reached the most data hashed per scan",
        time: "it ran out of time",
      } as Record<string, string>
    )[reason] ?? reason
  );
}

export function skippedText(reason: string): string {
  return (
    (
      {
        secret: "Not read: may hold secrets",
        large: "Not hashed: larger than the limit",
        budget: "Not hashed: the scan's data budget was used",
        unreadable: "Could not be read",
      } as Record<string, string>
    )[reason] ?? reason
  );
}

export function bytes(n: number): string {
  if (n < 1024) return `${n} B`;
  const units = ["KB", "MB", "GB", "TB"];
  let v = n / 1024,
    i = 0;
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024;
    i++;
  }
  return `${v < 10 ? v.toFixed(1) : Math.round(v)} ${units[i]}`;
}

export function shortHash(h?: string): string {
  return h ? h.slice(0, 12) + "…" : "";
}

/** splitLines turns a textarea into a clean, de-duplicated list. */
export function splitLines(text: string): string[] {
  const out: string[] = [];
  for (const raw of text.split(/[\n,]/)) {
    const s = raw.trim();
    if (s && !out.includes(s)) out.push(s);
  }
  return out;
}

/** pathProblem says what is wrong with a watched path, as the server
 * checks it, or "" when it is fine. */
export function pathProblem(p: string): string {
  if (!p.startsWith("/") || p.length > 256) return `${p}: use an absolute path`;
  if (!/^[A-Za-z0-9._@+/*-]+$/.test(p))
    return `${p}: use letters, digits and . _ - @ + /`;
  const segs = p.split("/").slice(1);
  if (segs.some((s) => s === "" || s === "." || s === ".."))
    return `${p}: no empty, . or .. parts`;
  const ok = allowedRoots.some((root) => {
    const r = root.split("/").slice(1);
    if (segs.length < r.length) return false;
    return r.every((x, i) =>
      x === "*" ? segs[i] === "*" || !segs[i].includes("*") : x === segs[i],
    );
  });
  if (!ok) return `${p}: not below an allowed root`;
  return "";
}

/** configProblems lists what the server would refuse. */
export function configProblems(c: FIMConfig): string[] {
  const out: string[] = [];
  if (c.paths.length === 0 || c.paths.length > 32)
    out.push("Watch 1 to 32 paths.");
  for (const p of c.paths) {
    const why = pathProblem(p);
    if (why) out.push(why + ".");
  }
  if (c.exclude.length > 64) out.push("At most 64 exclusions.");
  for (const e of c.exclude)
    if (!/^[A-Za-z0-9._@+/*?-]+$/.test(e) || e.length > 128)
      out.push(`${e}: an exclusion uses letters, digits, . _ - @ + / * and ?.`);
  const range = (v: number, lo: number, hi: number, what: string) => {
    if (!Number.isInteger(v) || v < lo || v > hi)
      out.push(`${what} is ${lo.toLocaleString()} to ${hi.toLocaleString()}.`);
  };
  range(c.everyMinutes, 15, 1440, "Scan every (minutes)");
  range(c.maxFiles, 100, 100000, "Files per scan");
  range(c.maxMB, 1, 4096, "Data hashed per scan (MB)");
  range(c.maxFileMB, 1, 256, "Largest file hashed (MB)");
  range(c.cpuPercent, 5, 50, "Processor share (%)");
  return out;
}

/** configChanges lists, in sentences, what saving next instead of before
 * changes; the confirmation shows them. */
export function configChanges(before: FIMConfig, next: FIMConfig): string[] {
  const out: string[] = [];
  const same = (a: string[], b: string[]) =>
    a.length === b.length && a.every((x, i) => x === b[i]);
  if (before.enabled !== next.enabled)
    out.push(
      next.enabled
        ? "File integrity monitoring turns on; the first scan takes the baseline"
        : "File integrity monitoring turns off and the baseline is forgotten",
    );
  const pathsChanged = !same(before.paths, next.paths);
  const exclChanged = !same(before.exclude, next.exclude);
  if (pathsChanged) out.push(`Watches ${next.paths.join(", ")}`);
  if (exclChanged)
    out.push(
      next.exclude.length
        ? `Leaves out ${next.exclude.join(", ")}`
        : "Leaves nothing out",
    );
  if (next.enabled && before.enabled && (pathsChanged || exclChanged))
    out.push("The next scan takes a new baseline");
  if (before.sensors !== next.sensors)
    out.push(
      next.sensors
        ? "Also watches users, groups, kernel modules and containers with host access"
        : "Stops watching users, groups, kernel modules and containers",
    );
  if (before.diffs !== next.diffs)
    out.push(
      next.diffs
        ? "Keeps masked copies of the listed configuration files, to show what changed in them"
        : "Stops keeping copies of configuration files and deletes those kept",
    );
  if (before.everyMinutes !== next.everyMinutes)
    out.push(`Scans every ${next.everyMinutes} minutes`);
  if (
    before.maxFiles !== next.maxFiles ||
    before.maxMB !== next.maxMB ||
    before.maxFileMB !== next.maxFileMB ||
    before.cpuPercent !== next.cpuPercent
  )
    out.push(
      `Each scan reads at most ${next.maxFiles.toLocaleString()} files and hashes at most ${next.maxMB} MB (files up to ${next.maxFileMB} MB), using at most ${next.cpuPercent}% of a processor`,
    );
  return out;
}
