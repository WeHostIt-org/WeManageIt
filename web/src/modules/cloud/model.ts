// Cloud page model (docs/CLOUD.md): the API's shapes and the pure helpers
// the page uses, kept apart so they can be tested without a browser.
import type { Tone } from "../../components/workspace";

export type ProviderKind = {
  id: string;
  label: string;
  currency: string;
  endpoint: string;
  scope: string;
  protection: boolean;
  /** reboot, rescue, rebuild, reinstall, snapshot. */
  abilities: string[];
  quotas: boolean;
  /** Its API gives invoices. */
  invoices: boolean;
  /** The connection also needs a project, a user and regions. */
  options: boolean;
};

/** ConnectionOptions are a provider's own settings that are not secret. */
export type ConnectionOptions = {
  project?: string;
  user?: string;
  regions?: string[];
};

export type Connection = {
  id: string;
  name: string;
  provider: string;
  currency: string;
  sync: boolean;
  actions: boolean;
  destroy: boolean;
  maxServers: number;
  maxVcpus: number;
  maxMemoryGb: number;
  maxMonthly: string;
  state: string;
  message: string;
  checkedAt: string | null;
  okAt: string | null;
  servers: number;
  created: number;
  createdMonthly: string;
  revision: number;
  createdBy: string;
  options: ConnectionOptions;
  /** The account's own limit on servers, where the provider tells none. */
  serverLimit: number;
  resourcesAt: string | null;
  resourcesMessage: string;
};

export type ConnectionInput = {
  name: string;
  provider: string;
  token?: string;
  sync: boolean;
  actions: boolean;
  destroy: boolean;
  maxServers: number;
  maxVcpus: number;
  maxMemoryGb: number;
  maxMonthly: string;
  revision: number;
  options?: ConnectionOptions;
  serverLimit: number;
};

export type Kind = "managed" | "agent" | "unmanaged" | "unknown";

export type CloudServer = {
  id: string;
  providerId: string;
  provider: string;
  connection: string;
  externalId: string;
  name: string;
  origin: string;
  kind: Kind;
  ownership: string;
  state: string;
  status: string;
  type: string;
  location: string;
  image: string;
  vcpus: number;
  memoryMb: number;
  diskGb: number;
  monthly: string;
  currency: string;
  ipv4: string;
  ipv6: string;
  tags: Record<string, string>;
  providerProtected: boolean;
  protected: boolean;
  volumes: number;
  environmentId: string;
  environmentName: string;
  poolId: string;
  poolName: string;
  bound: string;
  drainAt: string | null;
  providerCreated: string | null;
  seenAt: string | null;
  goneAt: string | null;
  createdBy: string;
  createdAt: string;
  version: number;
  /** The IaC environment whose built-in state holds the server. */
  managedBy?: IacRef;
  role: string;
  customer: string;
  game: string;
  /** When its time to live ends and WeManageIt destroys it. */
  expiresAt: string | null;
  /** How often a snapshot is taken: 0 never, 24 or 168. */
  snapshotHours: number;
  snapshotKeep: number;
  snapshotNext: string | null;
  rescue: boolean;
  /** Its Flow's state: "", waiting, running, done or failed. */
  setup: string;
  setupEvent: string;
  setupRun: string;
  setupMessage: string;
  flowId: string;
  /** What it earns a month, where a Flow reports it. */
  revenue: string;
  host?: HostReport;
};

/** HostReport is what a panel says of a server that hosts guests. */
export type HostReport = {
  kind: string;
  memoryMb: number;
  usedMb: number;
  freePorts: number;
  guests: number;
  players: number;
  maintenance: boolean;
  at: string;
};

/** An IaC environment that manages a cloud server. */
export type IacRef = {
  projectId: string;
  project: string;
  environmentId: string;
  environment: string;
  address: string;
};

export type ServerList = { servers: CloudServer[]; restricted: boolean };

export type Settings = {
  paused: boolean;
  pausedBy: string;
  pausedAt: string | null;
  pauseReason: string;
  approveCreate: boolean;
  approveDestroy: boolean;
  approveChange: boolean;
  selfApproval: boolean;
  approvalGroups: string[];
  enrolMinutes: number;
  /** Harden a new server on its first boot. */
  baseline: boolean;
  /** What happens to one whose agent never enrolled. */
  enrolCleanup: "leave" | "ask" | "destroy";
  /** The most a last snapshot may cost a month; empty for no cap. */
  finalSnapshotMax: string;
  version: number;
};

export type Overview = {
  settings: Settings;
  connections: Connection[];
  kinds: Record<Kind, number>;
  monthly: Record<string, string>;
  createdMonthly: Record<string, string>;
  failing: number;
  restricted: boolean;
  generatedAt: string;
};

export type CatalogType = {
  id: string;
  name: string;
  vcpus: number;
  memoryMb: number;
  diskGb: number;
  monthly: string;
  hourly: string;
  prices: Record<string, string>;
  deprecated: boolean;
  allowed: boolean;
};

export type Place = { id: string; name: string };

export type Catalog = {
  types: CatalogType[];
  locations: Place[];
  images: Place[];
  currency: string;
  readAt: string | null;
};

export const kindLabels: Record<Kind, string> = {
  managed: "Managed",
  agent: "Agent Only",
  unmanaged: "Unmanaged",
  unknown: "Unknown",
};

export const kindHelp: Record<Kind, string> = {
  managed: "WeManageIt created it, and the provider's tags agree.",
  agent: "Found in the account, with a WeManageIt agent.",
  unmanaged: "Found in the account; no agent WeManageIt knows of.",
  unknown:
    "Tagged as a WeManageIt installation's, but no record here proves it. Never changed.",
};

export const kindTone = (k: Kind): Tone =>
  k === "managed"
    ? "good"
    : k === "agent"
      ? "neutral"
      : k === "unknown"
        ? "warn"
        : "unknown";

export const statusLabel = (s: string) =>
  ({
    running: "Running",
    starting: "Starting",
    off: "Off",
    deleting: "Deleting",
    gone: "Gone",
  })[s] ?? "Unknown";

export const statusTone = (s: string): Tone =>
  s === "running"
    ? "good"
    : s === "starting" || s === "deleting"
      ? "warn"
      : s === "off" || s === "gone"
        ? "neutral"
        : "unknown";

export const connectionTone = (c: Connection): Tone =>
  c.state === "ok" ? "good" : c.state === "failing" ? "bad" : "unknown";

export const connectionState = (c: Connection) =>
  c.state === "ok"
    ? "Answering"
    : c.state === "failing"
      ? "Failing"
      : c.sync
        ? "Not Read Yet"
        : "Not Read";

/** money shows an amount with its currency, or Unknown. */
export const money = (amount: string | undefined, currency: string) =>
  amount && amount !== "0.00" ? `${amount} ${currency}` : "Unknown";

/** totals joins per-currency totals ("12.00 EUR, 6.00 USD"). */
export const totals = (m: Record<string, string>) =>
  Object.keys(m)
    .sort()
    .map((c) => `${m[c]} ${c}`)
    .join(", ") || "None";

export const memory = (mb: number) =>
  mb >= 1024
    ? `${Number.isInteger(mb / 1024) ? mb / 1024 : (mb / 1024).toFixed(1)} GB`
    : `${mb} MB`;

export const size = (s: { vcpus: number; memoryMb: number; diskGb: number }) =>
  `${s.vcpus} vCPU · ${memory(s.memoryMb)} · ${s.diskGb} GB disk`;

export type ServerFilters = {
  search: string;
  connection: string;
  kind: "" | Kind;
  /** managed: an IaC environment manages it; unmanaged: none does. */
  iac: "" | "managed" | "unmanaged";
};

export const noFilters: ServerFilters = {
  search: "",
  connection: "",
  kind: "",
  iac: "",
};

export function filterServers(list: CloudServer[], f: ServerFilters) {
  const q = f.search.trim().toLowerCase();
  return list.filter(
    (s) =>
      (!f.connection || s.providerId === f.connection) &&
      (!f.kind || s.kind === f.kind) &&
      (!f.iac || !!s.managedBy === (f.iac === "managed")) &&
      (!q ||
        [s.name, s.externalId, s.ipv4, s.ipv6, s.type, s.location]
          .concat(s.environmentName)
          .some((v) => v.toLowerCase().includes(q))),
  );
}

/** railsSet says whether every rail is above zero, which changes need. */
export const railsSet = (c: {
  maxServers: number;
  maxVcpus: number;
  maxMemoryGb: number;
  maxMonthly: string;
}) =>
  c.maxServers > 0 &&
  c.maxVcpus > 0 &&
  c.maxMemoryGb > 0 &&
  Number(c.maxMonthly) > 0;

/** PHONE_ROWS is how many rows a long table shows on a phone before
 * Show All. */
export const PHONE_ROWS = 20;

/** firstPage is the rows a table shows: all on a wide screen or after
 * Show All, else the first PHONE_ROWS. */
export const firstPage = <T>(rows: T[], phone: boolean, all: boolean) =>
  phone && !all ? rows.slice(0, PHONE_ROWS) : rows;

export type OpState =
  | "approval"
  | "queued"
  | "sending"
  | "sent"
  | "done"
  | "failed"
  | "unknown"
  | "rejected"
  | "cancelled";

/** Operation is one create or destroy (Activity). */
export type Operation = {
  id: string;
  providerId: string;
  connection: string;
  serverId: string;
  serverName: string;
  kind: "create" | "destroy" | ChangeKind;
  origin: string;
  state: OpState;
  request: Record<string, string>;
  approvalId: string;
  monthly: string;
  currency: string;
  requestedBy: string;
  answeredBy: string;
  message: string;
  answer: string;
  poolId: string;
  createdAt: string;
  sentAt: string | null;
  finishedAt: string | null;
};

/** Extras are the parts of a create that a person and a pool share. */
export type Extras = {
  firewallTemplate: string;
  network: string;
  sshKeys: string[];
  tags: Record<string, string>;
  role: string;
  customer: string;
  game: string;
  flowId: string;
};

export const noExtras = (): Extras => ({
  firewallTemplate: "",
  network: "",
  sshKeys: [],
  tags: {},
  role: "",
  customer: "",
  game: "",
  flowId: "",
});

export type CreateInput = Extras & {
  connection: string;
  name: string;
  type: string;
  location: string;
  image: string;
  count: number;
  ttlHours: number;
};

/** ttlChoices are the times to live to choose from, in hours. */
export const ttlChoices: [number, string][] = [
  [0, "Never"],
  [1, "1 Hour"],
  [4, "4 Hours"],
  [12, "12 Hours"],
  [24, "1 Day"],
  [72, "3 Days"],
  [168, "7 Days"],
  [720, "30 Days"],
];

/** Plan is what a change that was only checked would do. */
export type Plan = {
  state: "checked";
  label: string;
  monthly: string;
  currency: string;
  fingerprint: string;
};

export const opStateLabels: Record<OpState, string> = {
  approval: "Waiting for Approval",
  queued: "Queued",
  sending: "Sending",
  sent: "Checking at Provider",
  done: "Done",
  failed: "Failed",
  unknown: "Outcome Unknown",
  rejected: "Rejected",
  cancelled: "Cancelled",
};

export const opStateTone = (s: OpState): Tone =>
  s === "done"
    ? "good"
    : s === "failed" || s === "unknown"
      ? "bad"
      : s === "rejected" || s === "cancelled"
        ? "neutral"
        : "warn";

/** cancellable says whether a change has not started yet. */
export const cancellable = (o: Operation) =>
  o.state === "approval" || o.state === "queued";

/** HOST_NAME is the name rule for a server WeManageIt creates. */
export const HOST_NAME = /^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$/;

/** lifecycleLabel names what WeManageIt is doing with a server it created. */
export const lifecycleLabel = (s: string) =>
  ({
    requested: "Requested",
    creating: "Creating",
    booting: "Waiting for Agent",
    enrolled: "Enrolled",
    enrol_failed: "Agent Did Not Enrol",
    lost: "Outcome Unknown",
    failed: "Not Created",
    destroying: "Destroying",
    destroyed: "Destroyed",
  })[s] ?? "";

export type ChangeKind =
  | "resize"
  | "stop"
  | "start"
  | "reboot"
  | "rescue"
  | "unrescue"
  | "rebuild"
  | "snapshot";

/** opVerbs name an operation's kind: the verb and its -ing form. */
export const opVerbs: Record<Operation["kind"], [string, string]> = {
  create: ["Create", "Creating"],
  destroy: ["Destroy", "Destroying"],
  resize: ["Resize", "Resizing"],
  stop: ["Stop", "Stopping"],
  start: ["Start", "Starting"],
  reboot: ["Reboot", "Rebooting"],
  rescue: ["Rescue", "Rescuing"],
  unrescue: ["End Rescue of", "Ending Rescue of"],
  rebuild: ["Rebuild", "Rebuilding"],
  snapshot: ["Take Snapshot of", "Taking Snapshot of"],
};

export const changeLabels: Record<ChangeKind, string> = {
  resize: "Resize Server",
  stop: "Stop Server",
  start: "Start Server",
  reboot: "Reboot Server",
  rescue: "Start Rescue System",
  unrescue: "End Rescue System",
  rebuild: "Rebuild Server",
  snapshot: "Take Snapshot",
};

/** interrupts says whether a change stops what runs on the server, so it
 * asks for the server's name typed. */
export const interrupts = (k: ChangeKind) => k !== "start" && k !== "snapshot";

/** changeBlock says why a server cannot be resized, stopped or started
 * through WeManageIt, from what the page knows (Core reads the provider
 * again before it asks, and before it sends), or "" when it may be. */
export function changeBlock(
  s: CloudServer,
  c: Connection | undefined,
  paused: boolean,
  kind: ChangeKind,
  abilities?: string[],
) {
  if (s.kind !== "managed")
    return "WeManageIt changes only servers it created itself.";
  if (s.poolId && kind !== "reboot" && kind !== "snapshot")
    return "This server is its pool's; change the pool instead.";
  const ability = kind === "unrescue" ? "rescue" : kind;
  if (
    abilities &&
    !["resize", "stop", "start"].includes(kind) &&
    !abilities.includes(ability)
  )
    return "The provider has no such action in its API.";
  if (!c?.actions) return "This connection does not allow changes.";
  if (paused) return "Cloud changes are stopped by the kill switch.";
  if (!["booting", "enrolled", "enrol_failed"].includes(s.state))
    return "This server cannot be changed in its current state.";
  if (kind === "stop" && s.status === "off")
    return "The server is already stopped.";
  if (kind === "start" && s.status !== "off")
    return "The server is not stopped.";
  if (kind === "resize" && s.status !== "off")
    return "Stop the server before resizing it.";
  if ((kind === "reboot" || kind === "rescue") && s.status !== "running")
    return "The server is not running.";
  if (kind === "rescue" && s.rescue)
    return "The server is already in its rescue system.";
  if (kind === "unrescue" && !s.rescue)
    return "The server is not in its rescue system.";
  if (kind === "snapshot" && s.status !== "running" && s.status !== "off")
    return "Wait until the server is running or stopped.";
  if (kind === "rebuild") {
    if (!c.destroy)
      return "A rebuild erases the disk, and this connection does not allow destroying.";
    if (s.protected || s.providerProtected) return "This server is protected.";
    if (s.rescue) return "End the rescue system first.";
  }
  return "";
}

/** destroyBlock says why a server cannot be destroyed through WeManageIt,
 * from what the page knows (Core checks again, and at the provider), or
 * "" when it may be. */
export function destroyBlock(
  s: CloudServer,
  c: Connection | undefined,
  paused: boolean,
) {
  if (s.kind !== "managed")
    return "WeManageIt destroys only servers it created itself.";
  if (s.protected || s.providerProtected) return "This server is protected.";
  if (s.volumes > 0)
    return "This server has data volumes attached; WeManageIt does not destroy it.";
  if (!c?.destroy) return "This connection does not allow destroying servers.";
  if (paused) return "Cloud changes are stopped by the kill switch.";
  if (!["booting", "enrolled", "enrol_failed"].includes(s.state))
    return "This server cannot be destroyed in its current state.";
  return "";
}

export type PoolMode = "off" | "simulate" | "notify" | "propose" | "act";

/** Pool is a group of servers of one size on one connection (CP3). */
export type Pool = {
  id: string;
  name: string;
  providerId: string;
  connection: string;
  currency: string;
  type: string;
  location: string;
  image: string;
  minSize: number;
  maxSize: number;
  mode: PoolMode;
  metric: PoolMetric;
  outAbove: number;
  inBelow: number;
  sustainMinutes: number;
  cooldownOutMinutes: number;
  cooldownInMinutes: number;
  maxStep: number;
  scaleIn: boolean;
  drainMinutes: number;
  state: "ok" | "stopped";
  stopReason: string;
  stoppedAt: string | null;
  errors: number;
  backoffUntil: string | null;
  lastOutAt: string | null;
  lastInAt: string | null;
  evaluatedAt: string | null;
  decision: string;
  signal: string;
  target: number;
  size: number;
  enrolled: number;
  pending: number;
  draining: number;
  unitMonthly: string;
  atMax: string;
  monthly: string;
  version: number;
  createdBy: string;
  updatedBy: string;
  updatedAt: string | null;
  /** cloud: the pool creates and destroys servers; iac: it asks an IaC
   * environment for a plan with iacVariable set to the new size. */
  backend: PoolBackend;
  iacEnvironmentId: string;
  iacVariable: string;
  /** project / environment of an IaC pool. */
  iacTarget: string;
  /** An autoscale plan of the environment waits for review or apply. */
  iacPending: boolean;
  policy: PoolPolicy;
  /** The fewest servers now: the pool's own, or scheduled capacity. */
  least: number;
  paused: boolean;
  pausedBy: string;
  holdSize: number | null;
  holdUntil: string | null;
  holdBy: string;
  queuedOrders: number;
  queuedMemoryMb: number;
  queuedAt: string | null;
};

export type PoolMetric = "cpu" | "memory" | "capacity";

export const metricLabels: Record<PoolMetric, string> = {
  cpu: "CPU Use",
  memory: "Memory Use",
  capacity: "Memory Given to Guests",
};

/** PoolPolicy is what a pool weighs beside its thresholds, and what it
 * gives its servers. */
export type PoolPolicy = Extras & {
  headroom: number;
  guestMemoryMb: number;
  minFreePorts: number;
  dayCap: string;
  monthCap: string;
  fromHour: number;
  toHour: number;
  /** 0 is Sunday; none means every day. */
  days: number[];
  timezone: string;
  waitHours: number;
  finalSnapshot: boolean;
  flowBy: string;
};

export const noPolicy = (timezone = "UTC"): PoolPolicy => ({
  ...noExtras(),
  headroom: 0,
  guestMemoryMb: 0,
  minFreePorts: 0,
  dayCap: "",
  monthCap: "",
  fromHour: 0,
  toHour: 0,
  days: [],
  timezone,
  waitHours: 0,
  finalSnapshot: false,
  flowBy: "",
});

/** PoolWindow is scheduled capacity. */
export type PoolWindow = {
  id: string;
  name: string;
  startsAt: string;
  endsAt: string;
  servers: number;
  repeats: "none" | "daily" | "weekly";
  timezone: string;
  createdBy: string;
  active: boolean;
};

export const repeatLabels: Record<PoolWindow["repeats"], string> = {
  none: "Once",
  daily: "Every Day",
  weekly: "Every Week",
};

/** poolRoom adds up what the pool's servers report; null when none does. */
export function poolRoom(servers: Pick<CloudServer, "host" | "drainAt">[]) {
  const hosts = servers.flatMap((s) => (s.host ? [s.host] : []));
  if (!hosts.length) return null;
  const add = (f: (h: HostReport) => number) =>
    hosts.reduce((n, h) => n + f(h), 0);
  const total = add((h) => h.memoryMb),
    used = add((h) => h.usedMb);
  return {
    percent: total ? Math.round((used / total) * 100) : 0,
    freeMb: Math.max(0, total - used),
    freePorts: add((h) => h.freePorts),
    guests: add((h) => h.guests),
    players: add((h) => h.players),
  };
}

export type PoolBackend = "cloud" | "iac";

export type PoolInput = {
  name: string;
  connection: string;
  type: string;
  location: string;
  image: string;
  minSize: number;
  maxSize: number;
  mode: PoolMode;
  metric: PoolMetric;
  outAbove: number;
  inBelow: number;
  sustainMinutes: number;
  cooldownOutMinutes: number;
  cooldownInMinutes: number;
  maxStep: number;
  scaleIn: boolean;
  drainMinutes: number;
  version: number;
  backend: PoolBackend;
  iacEnvironmentId: string;
  iacVariable: string;
  policy: PoolPolicy;
};

export type PoolBudget = {
  currency: string;
  unitMonthly: string;
  atMax: string;
  othersServers: number;
  othersMonthly: string;
  maxServers: number;
  maxMonthly: string;
  problem: string;
};

export type ScaleEvent = {
  id: number;
  at: string;
  mode: string;
  action:
    "none" | "out" | "in" | "drain" | "undrain" | "stop" | "resume" | "change";
  count: number;
  size: number;
  target: number;
  signal: string;
  reason: string;
  actor: string;
  operations: string[];
};

export const modeLabels: Record<PoolMode, string> = {
  off: "Off",
  simulate: "Simulate",
  notify: "Notify",
  propose: "Propose",
  act: "Act",
};

export const modeHelp: Record<PoolMode, string> = {
  off: "Nothing is evaluated.",
  simulate: "Decisions are recorded; nothing is asked for.",
  notify: "An alert says what the pool would do.",
  propose: "Each change waits in Approvals.",
  act: "Changes run within the rails without an approval.",
};

export const modeTone = (m: PoolMode): Tone =>
  m === "act" ? "warn" : m === "off" ? "neutral" : "good";

/** poolStatus is a pool's state for its Status chip. */
export const poolStatus = (p: Pool): { label: string; tone: Tone } =>
  p.state === "stopped"
    ? { label: "Stopped", tone: "bad" }
    : p.paused
      ? { label: "Paused", tone: "neutral" }
      : p.mode === "off"
        ? { label: "Off", tone: "neutral" }
        : p.draining > 0
          ? { label: "Draining", tone: "warn" }
          : p.pending > 0
            ? { label: "Waiting for Servers", tone: "warn" }
            : { label: "Watching", tone: "good" };

export const eventLabels: Record<ScaleEvent["action"], string> = {
  none: "No Change",
  out: "Scale Out",
  in: "Scale In",
  drain: "Drain",
  undrain: "Drain Ended",
  stop: "Stopped",
  resume: "Resumed",
  change: "Pool Changed",
};

export const eventTone = (a: ScaleEvent["action"]): Tone =>
  a === "stop"
    ? "bad"
    : a === "out" || a === "in" || a === "drain"
      ? "warn"
      : a === "none"
        ? "neutral"
        : "good";

export const emptyPool = (connection: string): PoolInput => ({
  name: "",
  connection,
  type: "",
  location: "",
  image: "",
  minSize: 0,
  maxSize: 2,
  mode: "off",
  metric: "cpu",
  outAbove: 75,
  inBelow: 25,
  sustainMinutes: 10,
  cooldownOutMinutes: 15,
  cooldownInMinutes: 60,
  maxStep: 1,
  scaleIn: false,
  drainMinutes: 15,
  version: 0,
  backend: "cloud",
  iacEnvironmentId: "",
  iacVariable: "",
  policy: noPolicy(),
});

export const poolToInput = (p: Pool): PoolInput => ({
  name: p.name,
  connection: p.providerId,
  type: p.type,
  location: p.location,
  image: p.image,
  minSize: p.minSize,
  maxSize: p.maxSize,
  mode: p.mode,
  metric: p.metric,
  outAbove: p.outAbove,
  inBelow: p.inBelow,
  sustainMinutes: p.sustainMinutes,
  cooldownOutMinutes: p.cooldownOutMinutes,
  cooldownInMinutes: p.cooldownInMinutes,
  maxStep: p.maxStep,
  scaleIn: p.scaleIn,
  drainMinutes: p.drainMinutes,
  version: p.version,
  backend: p.backend ?? "cloud",
  iacEnvironmentId: p.iacEnvironmentId ?? "",
  iacVariable: p.iacVariable ?? "",
  policy: p.policy,
});

/** POOL_NAME is the rule for a pool's name; its servers are named after it. */
export const POOL_NAME = /^[a-z0-9]([a-z0-9-]{0,30}[a-z0-9])?$/;

/** poolProblem says what in a pool's own fields Core would refuse, or "". */
export function poolProblem(v: PoolInput) {
  if (!POOL_NAME.test(v.name))
    return "The name is 1 to 32 lower-case letters, digits and hyphens.";
  if (!v.type || !v.location || !v.image)
    return "Choose a size, a location and an image.";
  if (v.backend === "iac" && (!v.iacEnvironmentId || !v.iacVariable))
    return "Choose the IaC environment and the variable that holds the number of servers.";
  if (
    v.backend === "iac" &&
    !/^[A-Za-z_][A-Za-z0-9_]{0,127}$/.test(v.iacVariable)
  )
    return "The count variable is a Terraform variable name, such as server_count.";
  if (
    v.maxSize < 1 ||
    v.maxSize > 100 ||
    v.minSize < 0 ||
    v.minSize > v.maxSize
  )
    return "Keep the least servers at or below the most, and the most between 1 and 100.";
  if (v.outAbove - v.inBelow < 20)
    return "Keep the scale-out threshold at least 20 points above the scale-in threshold.";
  if (
    (v.policy.headroom > 0 || v.metric === "capacity") &&
    v.policy.guestMemoryMb < 128
  )
    return "Say how much memory one guest takes, at least 128 MB, so the pool can count how many fit.";
  return "";
}

export type FindingKind =
  | "unknown"
  | "not_enrolled"
  | "unmanaged"
  | "stopped"
  | "idle"
  | "volume_unused"
  | "ip_unused"
  | "snapshot_old";

export type Finding = {
  kind: FindingKind;
  serverId: string;
  /** Set for a volume, an address or a snapshot. */
  resourceId: string;
  name: string;
  connection: string;
  externalId: string;
  serverKind: string;
  status: string;
  type: string;
  location: string;
  monthly: string;
  currency: string;
  reason: string;
};

export type Findings = {
  findings: Finding[];
  monthly: Record<string, string>;
  restricted: boolean;
  generatedAt: string;
};

export const findingLabels: Record<FindingKind, string> = {
  unknown: "Unknown Owner",
  not_enrolled: "Never Enrolled",
  unmanaged: "Not in Inventory",
  stopped: "Stopped, Still Billed",
  idle: "Idle",
  volume_unused: "Unused Volume",
  ip_unused: "Unused Address",
  snapshot_old: "Old Snapshot",
};

/** setupEvents name what a server's Flow was told. */
export const setupEvents: Record<string, string> = {
  ready: "Setting Up",
  drain: "Emptying",
  undrain: "Taking Back",
  leave: "Before the Destroy",
};

/** setupLabel says what a server's own Flow is doing, or "". */
export const setupLabel = (s: Pick<CloudServer, "setup" | "setupEvent">) =>
  ({
    waiting: "Waiting to Start",
    running: "Running",
    done: "Done",
    failed: "Failed",
  })[s.setup] ?? "";

export const setupTone = (s: string): Tone =>
  s === "done" ? "good" : s === "failed" ? "bad" : "warn";

export const findingTone = (k: FindingKind): Tone =>
  k === "unknown" || k === "not_enrolled" ? "bad" : "warn";
