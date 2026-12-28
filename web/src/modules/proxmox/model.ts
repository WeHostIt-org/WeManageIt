// The Proxmox page's data and the rules for what can be done to a Guest,
// kept apart from the components so they can be tested.

export type Volume = {
  key: string;
  storage: string;
  volume: string;
  size: string;
};
export type Guest = {
  vmid: number;
  name: string;
  type: string;
  node: string;
  status: string;
  template: boolean;
  cpu: number;
  maxCpu: number;
  mem: number;
  maxMem: number;
  disk: number;
  maxDisk: number;
  uptime: number;
  tags: string[];
  volumes: Volume[];
  configOk: boolean;
};
export type Node = {
  name: string;
  status: string;
  cpu: number;
  maxCpu: number;
  mem: number;
  maxMem: number;
  uptime: number;
};
export type Storage = {
  name: string;
  node: string;
  type: string;
  content: string;
  status: string;
  shared: boolean;
  used: number;
  total: number;
  guests: number[];
};
export type Inventory = {
  discoveredAt: string;
  nodes: Node[];
  guests: Guest[];
  storage: Storage[];
};
export type NodeStatus = {
  name: string;
  online: boolean;
  ip: string;
  cpu: number;
  maxCpu: number;
  mem: number;
  maxMem: number;
  rootUsed: number;
  rootTotal: number;
  load: number;
  uptime: number;
  version: string;
  kernel: string;
};
export type Capability = {
  privilege: string;
  allowed: boolean;
  partial: boolean;
};
export type ClusterStatus = {
  name: string;
  version: string;
  standalone: boolean;
  quorate: boolean;
  nodes: NodeStatus[];
  ha: {
    manager: string;
    quorum: string;
    resources: { sid: string; vmid: number; state: string; node: string }[];
  };
  capabilities: Record<string, Capability> | null;
  checkedAt: string;
};
export type Overview = {
  status: ClusterStatus | null;
  error: string;
  failures: number;
  polledAt: string | null;
  servers: Record<string, { id: string; name: string }>;
  busy: Record<string, string>;
};
export type Operation = {
  id: string;
  vmid: number;
  node: string;
  type: string;
  guest: string;
  action: string;
  target: string;
  status: string;
  evidence: string;
  jobId: string;
  requestedBy: string;
  createdAt: string;
  finishedAt: string | null;
};

export const gib = (n: number) =>
  (n / 1024 ** 3).toFixed(n < 10 * 1024 ** 3 ? 1 : 0) + " GiB";
export const percent = (part: number, whole: number) =>
  whole ? Math.round((part / whole) * 100) + "%" : "—";

export const guestName = (g: Pick<Guest, "name" | "vmid">) =>
  g.name || String(g.vmid);

export const kindLabel = (type: string) =>
  type === "qemu" ? "Virtual Machine" : "LXC Container";

export type GuestFilters = {
  search: string;
  node: string;
  type: string;
  status: string;
  linked: boolean;
};

export const noFilters: GuestFilters = {
  search: "",
  node: "",
  type: "",
  status: "",
  linked: false,
};

// guestState is the status a list shows: templates apart from stopped
// guests, and suspended virtual machines as paused.
export function guestState(g: Pick<Guest, "status" | "template">) {
  if (g.template) return "template";
  return g.status || "unknown";
}

export function filterGuests(
  guests: Guest[],
  f: GuestFilters,
  servers: Overview["servers"] = {},
) {
  const q = f.search.trim().toLowerCase();
  return guests.filter(
    (g) =>
      (!q ||
        String(g.vmid).includes(q) ||
        g.name.toLowerCase().includes(q) ||
        g.tags.some((t) => t.toLowerCase().includes(q)) ||
        (servers[g.vmid]?.name ?? "").toLowerCase().includes(q)) &&
      (!f.node || g.node === f.node) &&
      (!f.type || g.type === f.type) &&
      (!f.status || guestState(g) === f.status) &&
      (!f.linked || !!servers[g.vmid]),
  );
}

export type GuestAction =
  | "start"
  | "shutdown"
  | "reboot"
  | "stop"
  | "reset"
  | "suspend"
  | "resume"
  | "migrate"
  | "snapshot";

export const actionLabels: Record<GuestAction, string> = {
  start: "Start",
  shutdown: "Shut Down",
  reboot: "Reboot",
  stop: "Stop",
  reset: "Reset",
  suspend: "Suspend",
  resume: "Resume",
  migrate: "Migrate…",
  snapshot: "Take Snapshot…",
};

// Running labels say what is happening to a Guest while it is busy.
export const busyLabels: Record<string, string> = {
  start: "Starting",
  shutdown: "Shutting down",
  reboot: "Rebooting",
  stop: "Stopping",
  reset: "Resetting",
  suspend: "Suspending",
  resume: "Resuming",
  migrate: "Migrating",
  snapshot: "Taking a snapshot",
  rollback: "Rolling back",
  delsnapshot: "Deleting a snapshot",
  config: "Changing its configuration",
  resize: "Growing a disk",
  "move-disk": "Moving a disk",
  clone: "Cloning",
  template: "Converting to a template",
  destroy: "Being deleted",
};

export const destructive = new Set([
  "stop",
  "reset",
  "rollback",
  "delsnapshot",
]);

// interrupts is whether a power action takes a running Guest down, cleanly
// or not, so it is offered with the destructive ones and asks first.
export const interrupts = (a: GuestAction) =>
  a === "shutdown" || a === "reboot";

const privilegeOf: Record<GuestAction, string> = {
  start: "power",
  shutdown: "power",
  reboot: "power",
  stop: "power",
  reset: "power",
  suspend: "power",
  resume: "power",
  migrate: "migrate",
  snapshot: "snapshot",
};

export type ActionState = {
  action: GuestAction;
  label: string;
  danger: boolean;
  disabled: boolean;
  reason?: string;
};

// tokenReason says why the token cannot do something, or "" when it may
// (or WeManageIt cannot tell).
export function tokenReason(
  capabilities: ClusterStatus["capabilities"] | undefined,
  feature: string,
) {
  const c = capabilities?.[feature];
  if (!c || c.allowed || c.partial) return "";
  return `The API token lacks ${c.privilege}`;
}

// guestActions lists what can be done to a Guest in its state: power
// changes that fit it, migration and snapshots, each disabled with the
// reason when the Guest is busy or the token may not.
export function guestActions(
  g: Pick<Guest, "status" | "template" | "type">,
  opts: {
    busy?: string;
    capabilities?: ClusterStatus["capabilities"];
    nodes?: number;
    paused?: boolean;
  } = {},
): ActionState[] {
  if (g.template) return [];
  const running = g.status === "running";
  const list: GuestAction[] = running
    ? opts.paused
      ? ["resume", "stop"]
      : ["shutdown", "reboot", "migrate", "snapshot", "suspend", "stop"]
    : ["start", "migrate", "snapshot"];
  if (running && !opts.paused && g.type === "qemu") list.push("reset");
  return list
    .filter((a) => !(a === "suspend" && g.type !== "qemu"))
    .map((action) => {
      let reason = "";
      if (opts.busy)
        reason = `${busyLabels[opts.busy] ?? "An operation is running"}…`;
      else if (action === "migrate" && (opts.nodes ?? 2) < 2)
        reason = "The cluster has one node";
      else reason = tokenReason(opts.capabilities, privilegeOf[action]);
      return {
        action,
        label: actionLabels[action],
        danger: destructive.has(action),
        disabled: reason !== "",
        reason: reason || undefined,
      };
    });
}

// snapshotName checks a snapshot name as Proxmox does, or says why not.
export function snapshotNameError(name: string) {
  if (!/^[A-Za-z][A-Za-z0-9_-]{1,39}$/.test(name) || name === "current")
    return "Use 2 to 40 letters, digits, - or _, starting with a letter.";
  return "";
}

// operationLabel describes an operation in a list.
export function operationLabel(
  o: Pick<Operation, "action" | "target"> & { node?: string },
) {
  switch (o.action) {
    case "migrate":
      return `Migrate to ${o.target}`;
    case "snapshot":
      return `Take snapshot ${o.target}`;
    case "rollback":
      return `Roll back to ${o.target}`;
    case "delsnapshot":
      return `Delete snapshot ${o.target}`;
    case "config":
      return "Change configuration";
    case "resize":
      return `Grow disk ${o.target}`;
    case "move-disk":
      return `Move disk ${o.target}`;
    case "clone":
      return `Clone as ${o.target}`;
    case "template":
      return "Convert to template";
    case "destroy":
      return "Delete";
    case "create":
      return "Create";
    case "node-reboot":
      return `Planned reboot of ${o.node}`;
    default:
      return actionLabels[o.action as GuestAction] ?? o.action;
  }
}

export const storageTone = (used: number, total: number) => {
  if (!total) return "neutral" as const;
  const p = (used / total) * 100;
  return p >= 95
    ? ("bad" as const)
    : p >= 85
      ? ("warn" as const)
      : ("good" as const);
};

// Guest management: configuration, tasks, snapshots across the cluster,
// start order and decommissioning.

export type ConfigEntry = {
  key: string;
  value: string;
  pending?: string;
  delete?: boolean;
  editable: boolean;
  secret?: boolean;
};
export type GuestDisk = {
  key: string;
  volume: string;
  storage: string;
  size: string;
  media?: string;
  unused?: boolean;
};
export type GuestConfig = {
  digest: string;
  entries: ConfigEntry[];
  protected: boolean;
  pending: string[];
  disks: GuestDisk[];
};

// configChange turns edited values into what the configuration endpoint
// takes: changed values are set, emptied ones deleted, and secrets that
// were left alone are not sent.
export function configChange(
  entries: ConfigEntry[],
  edits: Record<string, string>,
) {
  const set: Record<string, string> = {},
    del: string[] = [];
  for (const [key, raw] of Object.entries(edits)) {
    const value = raw.trim();
    const e = entries.find((x) => x.key === key);
    if (e && !e.editable) continue;
    const current = e ? (e.pending ?? e.value) : "";
    if (e?.secret && value === "") continue;
    if (value === "") {
      if (e && current !== "") del.push(key);
    } else if (value !== current || e?.secret) set[key] = value;
  }
  return { set, delete: del };
}

// Settings Proxmox applies to a running Guest at once; others wait for a
// restart.
const hotKeys = new Set([
  "name",
  "hostname",
  "description",
  "tags",
  "onboot",
  "startup",
  "protection",
  "balloon",
]);
export const needsRestart = (key: string, running: boolean) =>
  running && !hotKeys.has(key);

export type Task = {
  upid: string;
  node: string;
  type: string;
  id: string;
  user: string;
  status: string;
  started: string | null;
  ended: string | null;
  running: boolean;
};
// What each of Proxmox's task codes did.
const taskLabels: Record<string, string> = {
  acmedeactivate: "Deactivate ACME Account",
  acmenewcert: "Order Certificate",
  acmerefresh: "Refresh ACME Account",
  acmeregister: "Register ACME Account",
  acmerenew: "Renew Certificate",
  acmerevoke: "Revoke Certificate",
  acmeupdate: "Update ACME Account",
  aptupdate: "Refresh Package List",
  "auth-realm-sync": "Sync Realm",
  "auth-realm-sync-test": "Preview Realm Sync",
  cephcreatemds: "Create Ceph Metadata Server",
  cephcreatemgr: "Create Ceph Manager",
  cephcreatemon: "Create Ceph Monitor",
  cephcreateosd: "Create Ceph OSD",
  cephcreatepool: "Create Ceph Pool",
  cephdestroyfs: "Remove CephFS",
  cephdestroymds: "Remove Ceph Metadata Server",
  cephdestroymgr: "Remove Ceph Manager",
  cephdestroymon: "Remove Ceph Monitor",
  cephdestroyosd: "Remove Ceph OSD",
  cephdestroypool: "Remove Ceph Pool",
  cephfscreate: "Create CephFS",
  cephsetflags: "Change Ceph Flags",
  cephsetpool: "Edit Ceph Pool",
  clustercreate: "Create Cluster",
  clusterjoin: "Join Cluster",
  dircreate: "Create Directory Storage",
  dirremove: "Remove Directory Storage",
  download: "Download File",
  hamigrate: "HA Migrate",
  hashutdown: "HA Shut Down",
  hastart: "HA Start",
  hastop: "HA Stop",
  imgcopy: "Copy Disk Image",
  imgdel: "Delete Disk Image",
  lvmcreate: "Create LVM Storage",
  lvmremove: "Remove Volume Group",
  lvmthincreate: "Create LVM-Thin Storage",
  lvmthinremove: "Remove Thin Pool",
  migrateall: "Migrate All Guests",
  move_volume: "Move Container Volume",
  "pbs-download": "Download From Backup",
  pull_file: "Pull File From Container",
  push_file: "Push File to Container",
  qmclone: "Clone VM",
  qmconfig: "Configure VM",
  qmcreate: "Create VM",
  qmdelsnapshot: "Delete VM Snapshot",
  qmdestroy: "Destroy VM",
  qmigrate: "Migrate VM",
  qmmove: "Move VM Disk",
  qmpause: "Pause VM",
  qmreboot: "Reboot VM",
  qmreset: "Reset VM",
  qmrestore: "Restore VM",
  qmresume: "Resume VM",
  qmrollback: "Roll Back VM",
  qmshutdown: "Shut Down VM",
  qmsnapshot: "Snapshot VM",
  qmstart: "Start VM",
  qmstop: "Stop VM",
  qmsuspend: "Hibernate VM",
  qmtemplate: "Convert VM to Template",
  resize: "Resize Disk",
  spiceproxy: "Open SPICE Console",
  spiceshell: "Open SPICE Shell",
  srvreload: "Reload Service",
  srvrestart: "Restart Service",
  srvstart: "Start Service",
  srvstop: "Stop Service",
  startall: "Start All Guests",
  stopall: "Shut Down All Guests",
  suspendall: "Suspend All Guests",
  unknownimgdel: "Delete Unknown Disk Image",
  vncproxy: "Open Console",
  vncshell: "Open Node Shell",
  vzclone: "Clone Container",
  vzcreate: "Create Container",
  vzdelsnapshot: "Delete Container Snapshot",
  vzdestroy: "Destroy Container",
  vzdump: "Back Up Guests",
  vzmigrate: "Migrate Container",
  vzmount: "Mount Container",
  vzreboot: "Reboot Container",
  vzrestore: "Restore Container",
  vzresume: "Resume Container",
  vzrollback: "Roll Back Container",
  vzshutdown: "Shut Down Container",
  vzsnapshot: "Snapshot Container",
  vzstart: "Start Container",
  vzstop: "Stop Container",
  vzsuspend: "Suspend Container",
  vztemplate: "Convert Container to Template",
  vzumount: "Unmount Container",
  wipedisk: "Wipe Disk",
  zfscreate: "Create ZFS Storage",
  zfsremove: "Remove ZFS Pool",
};
// taskLabel is a task's action in words; its code is shown beside it, so a
// code not known here is still told apart.
export const taskLabel = (type: string) =>
  Object.hasOwn(taskLabels, type) ? taskLabels[type] : "Other Task";
export const taskTone = (t: Pick<Task, "status" | "running">) =>
  t.running
    ? ("warn" as const)
    : t.status === "OK"
      ? ("good" as const)
      : t.status.startsWith("WARNINGS")
        ? ("warn" as const)
        : ("bad" as const);

export type ClusterSnapshot = {
  vmid: number;
  guest: string;
  node: string;
  type: string;
  name: string;
  description: string;
  takenAt: string | null;
  ageDays: number;
  kind: string;
  owner: string;
  chain: number;
  ram: boolean;
  rolledBack: boolean;
  reviewed: boolean;
  keep: string;
  removeAt: string | null;
  due: boolean;
};
export type SnapshotRun = {
  trigger: string;
  removed: number;
  kept: number;
  failed: number;
  evidence: string;
  requestedBy: string;
  at: string;
};
export type SnapshotList = {
  snapshots: ClusterSnapshot[];
  errors: string[];
  lastRun: SnapshotRun | null;
};
export const snapshotKinds: Record<string, string> = {
  update: "Before an update",
  manual: "Taken by a person",
  other: "Other tools",
};

export type GuestSettings = {
  deleteApprover: boolean;
  keepUpdateDays: number;
  keepManualDays: number;
  keepOtherDays: number;
  keepNames: string[];
  cleanup: boolean;
  cleanupHour: number;
  oldAlert: boolean;
  oldDays: number;
  chainAlert: number;
  // Alert when a Guest's snapshots use this percent of a storage; 0 is off.
  snapshotShare: number;
  consoleFallback: boolean;
  proxmoxConsole: boolean;
  orphanAlert: boolean;
  // Hours an Expose request from the create wizard waits for its Guest.
  exposeHours: number;
  // A pending request to turn the second administrator off.
  approverOffBy: string;
  approverOffAt: string | null;
  version: number;
};

export type Dependency = {
  vmid: number;
  dependsOn: number;
  waitSeconds: number;
};
export type StartEntry = {
  vmid: number;
  name: string;
  node: string;
  type: string;
  status: string;
  onBoot: boolean;
  order: number;
  up: number;
  down: number;
  dependsOn: Dependency[];
  plannedDown: boolean;
};
export type Maintenance = {
  node: string;
  operation: string;
  reason: string;
  startedAt: string;
  until: string;
};
export type StartOrder = { guests: StartEntry[]; maintenance: Maintenance[] };
export type RebootPlan = {
  node: string;
  shutdown: StartEntry[];
  start: StartEntry[];
  ha: StartEntry[];
  checks: string[];
  problems: string[];
  blockers: string[];
  updates: boolean;
};

// startLayers places Guests in columns for the dependency graph: a Guest
// sits one column right of the last Guest it waits for. Dependencies on
// Guests outside the list, and cycles, leave a Guest in the first column.
export function startLayers(guests: Pick<StartEntry, "vmid" | "dependsOn">[]) {
  const by = new Map(guests.map((g) => [g.vmid, g]));
  const depth = new Map<number, number>();
  const visit = (vmid: number, seen: Set<number>): number => {
    const known = depth.get(vmid);
    if (known !== undefined) return known;
    const g = by.get(vmid);
    if (!g || seen.has(vmid)) return 0;
    seen.add(vmid);
    let d = 0;
    for (const dep of g.dependsOn)
      if (by.has(dep.dependsOn))
        d = Math.max(d, visit(dep.dependsOn, seen) + 1);
    seen.delete(vmid);
    depth.set(vmid, d);
    return d;
  };
  const layers: number[][] = [];
  for (const g of guests) {
    const d = visit(g.vmid, new Set());
    (layers[d] ??= []).push(g.vmid);
  }
  return layers.map((l) => l ?? []);
}

export type DecomItem = {
  key: string;
  source: string;
  kind: string;
  id: string;
  label: string;
  detail?: string;
  vmid?: number;
  removable: boolean;
};
export type Checklist = { items: DecomItem[]; skipped: string[] };
export type CleanupResultView = { removed: number; results: string[] };

// Storage, network and firewall (Phase 4).
export type NodeStorage = {
  storage: string;
  type: string;
  content: string[];
  active: boolean;
  enabled: boolean;
  shared: boolean;
  used: number;
  avail: number;
  total: number;
};

export type ContentItem = {
  volid: string;
  content: string;
  format: string;
  size: number;
  created: string | null;
  vmid?: number;
  notes?: string;
  protected?: boolean;
  removable: boolean;
};

export type StorageDefinition = {
  storage: string;
  type: string;
  content: string[];
  nodes: string[];
  shared: boolean;
  disabled: boolean;
  path?: string;
  server?: string;
  export?: string;
  share?: string;
  datastore?: string;
  guests: number[];
};

export type NetInterface = {
  iface: string;
  type: string;
  method: string;
  cidr?: string;
  gateway?: string;
  ports: string[];
  bondMode?: string;
  vlanId?: number;
  vlanDevice?: string;
  vlanAware?: boolean;
  autostart: boolean;
  active: boolean;
  comments?: string;
  management: boolean;
  mtu?: number;
  pending?: string;
};

export type NodeNetwork = {
  interfaces: NetInterface[];
  pending: boolean;
  changes?: string;
  managementIp: string;
  managementUnknown: boolean;
};

export type NATStatus = {
  forwarding: boolean;
  masquerade: boolean;
  source: string;
  unavailable?: string;
};

export type SDN = {
  zones: Record<string, unknown>[];
  vnets: Record<string, unknown>[];
  subnets: Record<string, unknown>[];
  pending: boolean;
};

export type FirewallRule = {
  pos: number;
  type: string;
  action: string;
  macro?: string;
  proto?: string;
  source?: string;
  dest?: string;
  sport?: string;
  dport?: string;
  iface?: string;
  log?: string;
  comment?: string;
  enable: boolean;
};

export type FirewallLevel = {
  scope: string;
  options: Record<string, string>;
  rules: FirewallRule[];
  groups: string[];
  ipsets: { name: string; comment?: string; entries: string[] }[];
  aliases: { name: string; cidr: string; comment?: string }[];
  digest: string;
  guard: string;
  pending?: { id: string; until: string };
};

// scopeLabel names a firewall scope for people.
export function scopeLabel(scope: string) {
  const [kind, name] = scope.split(":");
  if (kind === "datacenter") return "Datacenter";
  if (kind === "node") return `Node ${name}`;
  if (kind === "guest") return `Guest ${name}`;
  return `Security Group ${name}`;
}

// scopeConfirm is what a destructive firewall change asks to type.
export const scopeConfirm = (scope: string, cluster: string) =>
  scope === "datacenter" ? cluster : (scope.split(":")[1] ?? "");

// ruleSummary reads a rule in one line.
export function ruleSummary(r: FirewallRule) {
  const what = r.macro
    ? r.macro
    : [r.proto, r.dport && `port ${r.dport}`].filter(Boolean).join(" ") ||
      "any";
  const from = r.source ? ` from ${r.source}` : "";
  const to = r.dest ? ` to ${r.dest}` : "";
  return `${r.type.toUpperCase()} ${r.action} ${what}${from}${to}`;
}

// defaultAllows are the allow rules the lockout guard offers.
export const defaultAllows = [
  { name: "SSH", proto: "tcp", port: 22, source: "" },
  { name: "Web Interface", proto: "tcp", port: 8006, source: "" },
];

export const bytes = (n: number) =>
  n >= 1 << 30
    ? `${(n / (1 << 30)).toFixed(1)} GiB`
    : n >= 1 << 20
      ? `${(n / (1 << 20)).toFixed(1)} MiB`
      : `${Math.round(n / 1024)} KiB`;

// Administration (Phase 5).
export type BackupJob = {
  id: string;
  enabled: boolean;
  schedule: string;
  storage: string;
  mode: string;
  all: boolean;
  vmids: number[];
  exclude: number[];
  pool: string;
  node: string;
  compress: string;
  retention: string;
  notesTemplate: string;
  comment: string;
  nextRun?: number;
  other?: Record<string, string>;
  script?: string;
};

export type NodeUpdates = {
  packages: { package: string; old: string; new: string; origin: string }[];
  rebootRequired: boolean | null;
  rebootPackages: string[];
};

export type NodeService = {
  name: string;
  description: string;
  state: string;
  active: string;
  unitState: string;
};

export type NodeDisk = {
  path: string;
  model: string;
  serial: string;
  size: number;
  type: string;
  health: string;
  wear: string;
  used: string;
};

export type NodeDisks = {
  disks: NodeDisk[];
  zfs: Record<string, unknown>[];
  lvm: Record<string, unknown>[];
  lvmThin: Record<string, unknown>[];
};

export type NodeCertificate = {
  file: string;
  subject: string;
  issuer: string;
  notAfter: number;
  fingerprint: string;
  names: string[];
};

export type NodeSystem = {
  search: string;
  dns: string[];
  timezone: string;
  time: number;
};

export type ClusterAdmin = {
  haGroups: Record<string, unknown>[];
  haResources: Record<string, unknown>[];
  replication: Record<string, unknown>[];
  pools: Record<string, unknown>[];
  mappings: Record<string, unknown>[];
  options: Record<string, unknown>;
  join: Record<string, unknown>;
};

export type AccessToken = {
  id: string;
  user: string;
  name: string;
  expire: number;
  privsep: boolean;
  comment: string;
  flags: string[];
  own: boolean;
};

export type Access = {
  users: {
    id: string;
    enabled: boolean;
    expire: number;
    email: string;
    comment: string;
    groups: string[];
    realm: string;
    tfa: string[];
  }[];
  groups: { id: string; comment: string; users: string[] }[];
  roles: { id: string; builtin: boolean; privileges: string[] }[];
  acl: {
    path: string;
    type: string;
    ugid: string;
    role: string;
    propagate: boolean;
  }[];
  realms: { id: string; type: string; comment: string; tfa: string }[];
  tokens: AccessToken[];
  own: string;
  rotatedAt?: string;
  rotateDays: number;
};

export const tokenFlagLabels: Record<string, string> = {
  "no-expiry": "Never expires",
  expired: "Expired",
  root: "Root user",
  "full-user-rights": "Full user rights",
  "wide-role": "Wide role on /",
};

export type HostBackup = {
  id: string;
  node: string;
  takenAt: string;
  reason: string;
  files: number;
  size: number;
  changed: number;
  gitSha: string;
  gitError: string;
  drillAt: string | null;
  drillOk: boolean | null;
  drillMessage: string;
};

export type HostBackups = {
  backups: HostBackup[];
  notCovered: string[];
  drift: {
    node: string;
    added: string[];
    removed: string[];
    changed: string[];
  }[];
};

export type NotificationEvent = {
  id: number;
  receivedAt: string;
  at: string | null;
  severity: string;
  kind: string;
  subject: string;
  title: string;
  message: string;
  known: boolean;
};

export type NotificationStatus = {
  installed: boolean;
  installedAt: string | null;
  kinds: string[];
  deliveredAt: string | null;
  delivered: number;
  rejected: number;
  available: string[];
  recent: NotificationEvent[];
  unknown: number;
  error: string;
};

export const notificationKindLabels: Record<string, string> = {
  vzdump: "Backups",
  replication: "Replication",
  fencing: "Fencing",
  "package-updates": "Package Updates",
  "system-mail": "System Mail",
};

export type AdminSettings = {
  hostBackupHours: number;
  gitRepository: string;
  gitPath: string;
  units: string[];
  drillDays: number;
  drillAlertDays: number;
  drillStorage: string;
  drillVmidStart: number;
  drillVmidEnd: number;
  captureSecrets: boolean;
  rotateDays: number;
  signIns: boolean;
  expectedHours: string;
  frontProxies: string[];
  version: number;
};

export type MonitorSettings = {
  metrics: boolean;
  monitorMinutes: number;
  stoppedAlert: boolean;
  backupDays: number;
  backupSkipTag: string;
  updateDays: number;
  diskAlert: boolean;
  certDays: number;
  templateDays: number;
  cpuOvercommit: number;
  memoryOvercommit: number;
  diskOvercommit: number;
  forecastDays: number;
  rightSizing: boolean;
  rightSizePercent: number;
  costRule: string;
  costGroupBy: string;
  fixedShares: Record<string, number>;
  version: number;
};

export type NodeFacts = {
  node: string;
  updates: number;
  updatesSince: string | null;
  disks: { path: string; model: string; health: string; wear: string }[];
  zfs: {
    name: string;
    health: string;
    size: number;
    alloc: number;
    free: number;
    frag: number;
  }[];
  certificates: { file: string; subject: string; notAfter: number }[];
  errors: string[];
  checkedAt: string;
};

export type NodeCapacity = {
  node: string;
  online: boolean;
  cpus: number;
  vcpus: number;
  cpuRatio: number;
  cpuUsed: number;
  memoryTotal: number;
  memoryAllocated: number;
  memoryUsed: number;
  memoryRatio: number;
  guests: number;
  forecastDays: number | null;
  over: string[];
};

export type StorageCapacity = {
  key: string;
  name: string;
  node: string;
  shared: boolean;
  total: number;
  used: number;
  allocated: number;
  ratio: number;
  forecastDays: number | null;
  over: boolean;
};

export type Capacity = {
  nodes: NodeCapacity[];
  storage: StorageCapacity[];
  rightSizing: {
    vmid: number;
    name: string;
    node: string;
    cpus: number;
    memory: number;
    cpuAverage: number;
    memoryAverage: number;
    suggestCpus: number;
    suggestMemory: number;
    samples: number;
  }[];
  settings: MonitorSettings;
};

export type Fit = {
  fits: boolean;
  warnings: string[];
  node: NodeCapacity;
  storage: StorageCapacity | null;
};

// costMonth is the month the Costs tab's field shows: the chosen one, else
// the one the report is for.
export const costMonth = (chosen: string, report?: { month: string } | null) =>
  chosen || report?.month || "";
export type Costs = {
  month: string;
  currency: string;
  rule: string;
  groupBy: string;
  nodes: {
    node: string;
    cost: number;
    allocated: number;
    unallocated: number;
  }[];
  guests: {
    vmid: number;
    name: string;
    node: string;
    group: string;
    share: number;
    cost: number;
    idle: boolean;
    oversized: boolean;
  }[];
  groups: { group: string; cost: number; guests: number }[];
  total: number;
  unallocated: number;
  missing: string[];
  note: string;
};

/** Chart is a guest metrics chart: PromQL per legend. */
export type Chart = {
  id: string;
  title: string;
  unit: string;
  exprs: [string, string][];
};

export function guestCharts(cluster: string, vmid: number): Chart[] {
  const m = (n: string) =>
    `wmi_proxmox_guest_${n}{cluster_id="${cluster}",vmid="${vmid}"}`;
  return [
    {
      id: "cpu",
      title: "CPU",
      unit: "percentunit",
      exprs: [["CPU", m("cpu_ratio")]],
    },
    {
      id: "memory",
      title: "Memory",
      unit: "bytes",
      exprs: [
        ["Used", m("memory_used_bytes")],
        ["Total", m("memory_total_bytes")],
      ],
    },
    {
      id: "network",
      title: "Network",
      unit: "Bps",
      exprs: [
        ["In", m("net_in_bytes_per_second")],
        ["Out", m("net_out_bytes_per_second")],
      ],
    },
    {
      id: "disk",
      title: "Disk Throughput",
      unit: "Bps",
      exprs: [
        ["Read", m("disk_read_bytes_per_second")],
        ["Write", m("disk_write_bytes_per_second")],
      ],
    },
  ];
}
