// Devices: what Core answers under /api/devices, and how the pages say it.
import type { Window } from "../../components/MaintenanceWindows";
import { formatDate } from "../../lib/datetime";

export type Named = { id: string; name: string };
export type Device = {
  id: string;
  name: string;
  profile: "server" | "workstation";
  ownership: "company" | "personal";
  user: string;
  userId: string;
  location: string;
  tags: string[];
  state: "waiting" | "online" | "away" | "revoked";
  lastSeen: string;
  osFamily: string;
  system: string;
  form: string;
  vendor: string;
  model: string;
  serial: string;
  diskEncryption: string;
  secureBoot: string;
  restartNeeded: boolean;
  updates: number | null;
  security: number | null;
  checkedAt: string | null;
  inventoryAt: string | null;
  problem: string;
  wanted: boolean;
  violations: number;
  unknowns: number;
  version: number;
  canManage: boolean;
  groups: Named[];
};
export type Finding = { what: string; have: string; want: string };
export type PolicyState =
  "compliant" | "violation" | "unknown" | "not-applicable";
export type PolicyKind = "software" | "security" | "baseline" | "script";
export type Result = {
  policyId: string;
  policy: string;
  kind: PolicyKind;
  deviceId: string;
  device: string;
  state: PolicyState;
  findings: Finding[];
  since: string;
  checkedAt: string;
};
export type Assist = {
  id: string;
  deviceId: string;
  requestedBy: string;
  reason: string;
  control: boolean;
  recorded: boolean;
  status: "asking" | "active" | "declined" | "ended" | "failed";
  person: string;
  createdAt: string;
  answeredAt: string | null;
  endsAt: string | null;
  endedAt: string | null;
  message: string;
  connection: string;
};
export type Report = {
  collectedAt: string;
  system: {
    name: string;
    kernel: string;
    architecture: string;
    bootTime: string;
    restartNeeded: boolean;
    restartWhy: string[] | null;
  };
  hardware: {
    vendor: string;
    model: string;
    serial: string;
    form: string;
    cpu: string;
    cpus: number;
    memoryBytes: number;
    disks:
      | {
          name: string;
          model: string;
          sizeBytes: number;
          removable: boolean;
        }[]
      | null;
    battery?: { percent: number; state: string; healthPercent: number };
  };
  security: { diskEncryption: string; secureBoot: string };
  interfaces: {
    name: string;
    mac: string;
    up: boolean;
    addresses: string[] | null;
  }[];
  packages: { name: string; version: string }[];
  services: { name: string; active: boolean; enabled: boolean }[];
  sessions: { user: string; kind: string; active: boolean; since?: string }[];
  withheld: string[];
  errors: Record<string, string>;
  truncated: boolean;
};
export type Capabilities = {
  packaging: string;
  shares: string[];
  commands: { command: string; enabled: boolean; reason?: string }[];
};
export type Detail = Device & {
  inventory: Report | null;
  capabilities: Capabilities | null;
  policies: Result[];
  assists: Assist[];
  assistProblem: string;
};
export type Settings = {
  selfService: boolean;
  codeHours: number;
  inventoryHours: number;
  assist: boolean;
  assistControl: boolean;
  assistRecording: "never" | "optional" | "always";
  assistMinutes: number;
  consentSeconds: number;
  approvePatches: boolean;
  warrantyDays: number;
  version: number;
  gatewayProblem: string;
  approvals: boolean;
};
export type Code = {
  id: string;
  name: string;
  profile: string;
  ownership: string;
  user: string;
  createdBy: string;
  expiresAt: string;
};
export type Group = {
  id: string;
  name: string;
  devices: number;
  pending: number;
  violation: number;
  windows: Window[] | null;
  open: boolean;
  next: string | null;
  version: number;
};
export type Software = { name: string; version?: string };
export type Spec = {
  required?: Software[];
  forbidden?: Software[];
  diskEncryption?: boolean;
  secureBoot?: boolean;
  securityUpdates?: boolean;
  restarted?: boolean;
  reportDays?: number;
  actionId?: string;
  catchUp?: boolean;
};
export type Policy = {
  id: string;
  name: string;
  description: string;
  kind: PolicyKind;
  groupIds: string[];
  spec: Spec;
  enabled: boolean;
  version: number;
  updatedAt: string;
  updatedBy: string;
  counts: Partial<Record<PolicyState, number>>;
  script: string;
};
export type PolicyDetail = Policy & { results: Result[] };
export type PatchOptions = {
  groupIds: string[];
  securityOnly: boolean;
  restart: "never" | "if-required" | "always";
  procedureId: string;
  atOnce: number;
  stopAfter: number;
  days: number;
  override: string;
};
export type PatchTarget = {
  deviceId: string;
  name: string;
  groupId: string;
  group: string;
  stage: number;
  status: string;
  message: string;
  packages: number;
  updates: number | null;
  security: number | null;
  online: boolean;
  run: string;
  changedAt: string;
};
export type PatchStage = {
  groupId: string;
  name: string;
  open: boolean;
  next: string | null;
};
export type PatchPreview = {
  stages: PatchStage[];
  targets: PatchTarget[];
  digest: string;
  approval: boolean;
};
export type PatchRun = {
  id: string;
  name: string;
  status: string;
  options: PatchOptions;
  approvalId: string;
  requestedBy: string;
  createdAt: string;
  endsAt: string;
  finishedAt: string | null;
  message: string;
  counts: Record<string, number>;
};
export type PatchRunDetail = PatchRun & {
  stages: PatchStage[];
  targets: PatchTarget[];
};
export type Asset = {
  deviceId: string;
  device: string;
  ownership: string;
  user: string;
  assetId: string;
  owner: string;
  lifecycle: string;
  assetTag: string;
  supplier: string;
  costCentre: string;
  purchaseDate: string;
  cost: number | null;
  currency: string;
  warrantyEnd: string;
  supportEnd: string;
  endOfLife: string;
  warranty: "ended" | "ending" | "covered" | "unknown";
  links: number;
};
export type Assets = { warrantyDays: number; items: Asset[] };

export type Look = { label: string; tone: "good" | "warn" | "bad" | "neutral" };

export const deviceStates: Record<Device["state"], Look> = {
  waiting: { label: "Waiting for Approval", tone: "warn" },
  online: { label: "Online", tone: "good" },
  away: { label: "Away", tone: "neutral" },
  revoked: { label: "Revoked", tone: "bad" },
};
export const policyStates: Record<PolicyState, Look> = {
  compliant: { label: "Compliant", tone: "good" },
  violation: { label: "Violation", tone: "bad" },
  unknown: { label: "Not Known", tone: "warn" },
  "not-applicable": { label: "Does Not Apply", tone: "neutral" },
};
export const policyKinds: Record<PolicyKind, { label: string; text: string }> =
  {
    software: {
      label: "Software",
      text: "What must be installed, and what must not.",
    },
    security: {
      label: "Security",
      text: "Encryption, Secure Boot, security updates and restarts.",
    },
    baseline: {
      label: "Baseline",
      text: "The device still matches its approved Compliance baseline.",
    },
    script: {
      label: "Script",
      text: "An Action has run on every device in its deployed version.",
    },
  };
export const patchStates: Record<string, Look> = {
  approval: { label: "Waiting for Approval", tone: "warn" },
  active: { label: "Running", tone: "neutral" },
  pending: { label: "Waiting", tone: "neutral" },
  starting: { label: "Starting", tone: "neutral" },
  running: { label: "Updating", tone: "neutral" },
  succeeded: { label: "Succeeded", tone: "good" },
  failed: { label: "Failed", tone: "bad" },
  skipped: { label: "Left Out", tone: "neutral" },
  cancelled: { label: "Cancelled", tone: "neutral" },
  stopped: { label: "Stopped", tone: "warn" },
  rejected: { label: "Rejected", tone: "bad" },
  expired: { label: "Expired", tone: "warn" },
};
export const assistStates: Record<Assist["status"], Look> = {
  asking: { label: "Waiting for an Answer", tone: "warn" },
  active: { label: "Active", tone: "good" },
  declined: { label: "Declined", tone: "neutral" },
  ended: { label: "Ended", tone: "neutral" },
  failed: { label: "Failed", tone: "bad" },
};
export const warranties: Record<Asset["warranty"], Look> = {
  ended: { label: "Ended", tone: "bad" },
  ending: { label: "Ends Soon", tone: "warn" },
  covered: { label: "Covered", tone: "good" },
  unknown: { label: "Not Recorded", tone: "neutral" },
};
/** What a workstation may report beyond hardware, system and security. */
export const shares: { id: string; label: string }[] = [
  { id: "packages", label: "Installed software" },
  { id: "services", label: "Services" },
  { id: "sessions", label: "Who is signed in" },
  { id: "network", label: "Network addresses" },
  { id: "compliance", label: "Configuration files for Compliance" },
  { id: "containers", label: "Containers" },
];
/** What Core never keeps about a personal device. */
export const neverPersonal = ["services", "sessions", "network"];
export const defaultShares = ["packages", "services"];
export const shareName = (id: string) =>
  shares.find((s) => s.id === id)?.label ?? id;

export const day = (date: string) => formatDate(date + "T00:00:00");

/** softwareLines and parseSoftware write software one to a line, the lowest
 * version last. */
export const softwareLines = (list: Software[] = []) =>
  list.map((s) => (s.version ? `${s.name} ${s.version}` : s.name)).join("\n");
export function parseSoftware(text: string): Software[] {
  return text
    .split("\n")
    .map((l) => l.trim())
    .filter(Boolean)
    .map((l) => {
      const [name, ...rest] = l.split(/\s+/);
      return rest.length ? { name, version: rest.join(" ") } : { name };
    });
}

/** updatesText says how far a device's updates are. */
export function updatesText(d: {
  updates: number | null;
  security: number | null;
}) {
  if (d.updates === null) return "Not checked";
  if (!d.updates) return "Up to date";
  return d.security
    ? `${d.updates} (${d.security} security)`
    : String(d.updates);
}

/** matches is the list's filter: words in the name, person, system, model,
 * serial, location, tags and groups. */
export function matches(d: Device, q: string) {
  const all = [
    d.name,
    d.user,
    d.system,
    d.vendor,
    d.model,
    d.serial,
    d.location,
    ...d.tags,
    ...d.groups.map((g) => g.name),
  ]
    .join(" ")
    .toLowerCase();
  return q
    .toLowerCase()
    .split(/\s+/)
    .every((w) => all.includes(w));
}

/** assetsCSV is the lifecycle report as a file. A value a spreadsheet would
 * run as a formula is kept as text. */
export function assetsCSV(items: Asset[]) {
  const cell = (v: string | number | null) => {
    let s = String(v ?? "");
    if (/^[=+\-@\t\r]/.test(s)) s = "'" + s;
    return /[",\n\r]/.test(s) ? `"${s.replaceAll('"', '""')}"` : s;
  };
  const rows = items.map((a) => [
    a.device,
    a.owner,
    a.lifecycle,
    a.assetTag,
    a.supplier,
    a.costCentre,
    a.purchaseDate,
    a.cost,
    a.currency,
    a.warrantyEnd,
    a.supportEnd,
    a.endOfLife,
  ]);
  return [
    "Device,Owner,Status,Asset tag,Supplier,Cost centre,Purchased,Cost,Currency,Warranty ends,Support ends,End of life",
    ...rows.map((r) => r.map(cell).join(",")),
  ].join("\n");
}

/** deviceHash is the page's address with one device open. */
export const deviceHash = (id: string) =>
  "#Devices" + (id ? "?device=" + encodeURIComponent(id) : "");
