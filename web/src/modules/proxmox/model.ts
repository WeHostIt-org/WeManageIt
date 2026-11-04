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
};

export const destructive = new Set([
  "stop",
  "reset",
  "rollback",
  "delsnapshot",
]);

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
export function operationLabel(o: Pick<Operation, "action" | "target">) {
  switch (o.action) {
    case "migrate":
      return `Migrate to ${o.target}`;
    case "snapshot":
      return `Take snapshot ${o.target}`;
    case "rollback":
      return `Roll back to ${o.target}`;
    case "delsnapshot":
      return `Delete snapshot ${o.target}`;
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
