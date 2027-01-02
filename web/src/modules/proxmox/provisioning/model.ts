// Proxmox provisioning's data and the rules the forms check before asking
// Core, kept apart from the components so they can be tested. Core checks
// everything again.

import type { ExposeInput } from "../exposemodel";

export type StepParam = {
  name: string;
  label: string;
  type: string;
  options?: string[];
  required?: boolean;
  default?: string;
  hint?: string;
  /** A heading over the checkboxes that share it. */
  group?: string;
};
export type Step = {
  id: string;
  name: string;
  kind: string;
  description: string;
  params: StepParam[] | null;
  apply: string;
  check: string;
  os: string[] | null;
  roles: string[] | null;
  runsOn: string;
  hook: string;
  template: string;
  version: number;
  updatedBy: string;
  updatedAt: string;
  /** Ships with WeManageIt: never edited or removed. */
  builtIn?: boolean;
  available: boolean;
  reason?: string;
};
export type Variable = {
  name: string;
  value: string;
  secret?: boolean;
  set?: boolean;
};
export type ProfileStep = { step: string; values: Variable[] | null };
export type Profile = {
  id: string;
  name: string;
  description: string;
  includes: string[] | null;
  variables: Variable[] | null;
  steps: ProfileStep[];
  // egress is the outbound path the guests should take (uplink or
  // internal), or "" for no expectation; Network Paths reports a guest
  // whose path differs.
  egress?: string;
  version: number;
  updatedBy: string;
  updatedAt: string;
};
export type Settings = {
  namingPattern: string;
  coreUrl: string;
  coreAddress: string;
  snippetStorage: string;
  snippetDir: string;
  variables: Variable[] | null;
  nodeServers: Record<string, string> | null;
  unmanagedAlerts: boolean;
  driftAlerts: boolean;
  privateDownloads: boolean;
  version: number;
};
export type GuestVars = {
  name: string;
  ip: string;
  vmid: number;
  node: string;
  role: string;
  cluster?: string;
};
export type DryRunStep = {
  index: number;
  name: string;
  kind: string;
  runsOn: string;
  skip?: string;
  atCreate?: boolean;
  missing?: string[];
};
export type DryRun = {
  script: string;
  steps: DryRunStep[];
  missing: string[] | null;
  guest: GuestVars;
};
export type DiffLine = { op: string; text: string };
export type ProfileVersion = {
  version: number;
  savedBy: string;
  savedAt: string;
};
export type GuestNetwork = {
  id: string;
  name: string;
  cidr: string;
  gateway: string;
  dns: string[] | null;
  searchDomain: string;
  reserved: string[] | null;
  pools: string[] | null;
  bridge: string;
  vlan: number;
  version: number;
  used?: number;
  free?: number;
};
export type AddressRecord = {
  id: string;
  address: string;
  integration: string;
  vmid: number;
  guest: string;
  source: string;
  note: string;
  createdBy: string;
  createdAt: string;
};
export type AddressList = {
  network: GuestNetwork;
  addresses: AddressRecord[];
  nextFree: string;
};
export type CreateInput = {
  kind: "qemu" | "lxc";
  profile: string;
  template: number;
  osTemplate: string;
  node: string;
  storage: string;
  bridge: string;
  vlan: number;
  cores: number;
  memoryMiB: number;
  diskGiB: number;
  tags: string[];
  name: string;
  ipMode: "dhcp" | "static" | "pool";
  network: string;
  address: string;
  cidr: string;
  gateway: string;
  sshKeys: string[];
  cloudInit: string;
  start: boolean;
  /** A random console password, kept as the break-glass password. */
  consoleLogin: boolean;
  /** Installs the WeManageIt agent in a guest from a Windows template. */
  installAgent?: boolean;
  dryRun?: boolean;
  confirm?: string;
  expose?: ExposeInput;
  /** A Proxmox backup job the new guest is added to; empty for none. */
  backupJob?: string;
};
export type CreatePlan = {
  name: string;
  kind: string;
  node: string;
  address: string;
  gateway: string;
  actions: string[];
  script: string;
  steps: DryRunStep[];
  missing: string[];
  warnings: string[];
};
// BootstrapProgress is how far a guest's bootstrap script got.
export type BootstrapProgress = {
  state:
    "waiting" | "notFetched" | "failed" | "running" | "unfinished" | "finished";
  error?: string;
  fetchedAt?: string | null;
  finishedAt?: string | null;
};
export type Provision = {
  bootstrap?: BootstrapProgress | null;
  id: string;
  kind: string;
  node: string;
  vmid: number;
  name: string;
  status: string;
  evidence: string;
  jobId: string;
  requestedBy: string;
  createdAt: string;
  finishedAt: string | null;
};
export type TemplateInput = {
  node: string;
  name: string;
  vmid: number;
  imageUrl: string;
  checksum: string;
  checksumAlgorithm: string;
  imageStorage: string;
  storage: string;
  bridge: string;
  memoryMiB: number;
};
export type Template = {
  id: string;
  node: string;
  vmid: number;
  name: string;
  imageUrl: string;
  checksum: string;
  storage: string;
  status: string;
  jobId: string;
  builtBy: string;
  builtAt: string;
  ageDays: number;
};
export type Check = {
  step: number;
  name: string;
  status: string;
  output: string;
  at: string;
};
export type Onboarding = {
  managed: boolean;
  profile: string;
  profileId: string;
  profileVersion: number;
  adopted: boolean;
  checks: Check[] | null;
  checkedAt: string | null;
  server: { id: string; name: string } | null;
  serverNote?: string;
  breakGlass: boolean;
  bootstrap?: BootstrapProgress | null;
};
export type AdoptResult = {
  script?: string;
  output?: string;
  exit: number;
  checks: Check[] | null;
};
export type UnmanagedGuest = {
  vmid: number;
  name: string;
  type: string;
  node: string;
};
export type Bootstrap = {
  id: string;
  url: string;
  command: string;
  expiresAt: string;
};

export const stepKinds: Record<string, string> = {
  typed: "Typed",
  custom: "Custom Shell",
  cloudinit: "Cloud-Init",
  integration: "Integration",
};

// builtins are the variables every step and the naming pattern may use.
export const builtins = [
  "guest.name",
  "guest.ip",
  "guest.vmid",
  "node",
  "role",
  "profile.version",
];

const placeholder = /\{\{\s*([a-zA-Z][a-zA-Z0-9_.-]*)\s*(\|[a-z]+)?\s*\}\}/g;

// placeholders lists the {{name}} variables a template uses, once each.
export function placeholders(text: string): string[] {
  const out: string[] = [];
  for (const m of text.matchAll(placeholder))
    if (!out.includes(m[1])) out.push(m[1]);
  return out;
}

// undefinedVariables lists what a profile's steps use that neither the
// profile, the instance, a step value nor a built-in gives. An optional
// parameter may be left blank.
export function undefinedVariables(
  profile: Profile,
  steps: Step[],
  shared: Variable[] = [],
): string[] {
  const known = new Set([
    ...builtins,
    ...(profile.variables ?? []).map((v) => v.name),
    ...shared.map((v) => v.name),
  ]);
  const out: string[] = [];
  for (const ps of profile.steps) {
    const step = steps.find((s) => s.id === ps.step);
    if (!step) continue;
    const given = new Set([
      ...(ps.values ?? []).map((v) => v.name),
      ...(step.params ?? [])
        .filter((p) => p.default || !p.required)
        .map((p) => p.name),
    ]);
    for (const name of [
      ...placeholders(step.apply),
      ...placeholders(step.check),
    ])
      if (!known.has(name) && !given.has(name) && !out.includes(name))
        out.push(name);
  }
  return out;
}

// previewName renders the naming pattern for a guest, as Core does, or
// says what it is missing.
export function previewName(
  pattern: string,
  guest: Partial<GuestVars>,
): { name: string; missing: string[] } {
  const values: Record<string, string> = {
    "guest.name": guest.name ?? "",
    "guest.ip": guest.ip ?? "",
    "guest.vmid": guest.vmid ? String(guest.vmid) : "",
    node: guest.node ?? "",
    role: guest.role ?? "",
  };
  const missing: string[] = [];
  const name = pattern.replace(placeholder, (_, key: string) => {
    const v = values[key] ?? "";
    if (!v && !missing.includes(key)) missing.push(key);
    return v;
  });
  return { name: name.toLowerCase(), missing };
}

const ipv4 =
  /^(25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)(\.(25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)){3}$/;
export const isIPv4 = (s: string) => ipv4.test(s.trim());

const toInt = (ip: string) =>
  ip.split(".").reduce((n, p) => n * 256 + Number(p), 0);

// inCIDR says whether an IPv4 address is inside a network.
export function inCIDR(ip: string, cidr: string): boolean {
  const [base, bits] = cidr.split("/");
  const n = Number(bits);
  if (!isIPv4(ip) || !isIPv4(base ?? "") || !(n >= 0 && n <= 32)) return false;
  const size = 2 ** (32 - n);
  const start = Math.floor(toInt(base) / size) * size;
  const v = toInt(ip);
  return v >= start && v < start + size;
}

// rangeProblem checks one "first-last" range, or one address, in a network.
function rangeProblem(r: string, cidr: string): string {
  const [a, b = a] = r.split("-").map((x) => x.trim());
  if (!isIPv4(a) || !isIPv4(b)) return `${r} is not an address or a range`;
  if (toInt(a) > toInt(b)) return `${r} ends before it starts`;
  if (!inCIDR(a, cidr) || !inCIDR(b, cidr)) return `${r} is outside ${cidr}`;
  return "";
}

// networkProblem checks a guest network before it is saved.
export function networkProblem(n: GuestNetwork): string {
  const [base, bits] = n.cidr.split("/");
  if (!n.name.trim()) return "Name the network";
  if (!isIPv4(base ?? "") || !(Number(bits) >= 8 && Number(bits) <= 32))
    return "Give the network as an address and prefix, such as 10.0.0.0/24";
  if (n.gateway && !inCIDR(n.gateway, n.cidr))
    return `The gateway is outside ${n.cidr}`;
  for (const d of n.dns ?? [])
    if (!isIPv4(d)) return `${d} is not a DNS server address`;
  for (const r of [...(n.reserved ?? []), ...(n.pools ?? [])]) {
    const p = rangeProblem(r, n.cidr);
    if (p) return p;
  }
  if (n.vlan < 0 || n.vlan > 4094) return "A VLAN tag is 1 to 4094, or 0";
  return "";
}

const tag = /^[a-z0-9][a-z0-9_.+-]{0,39}$/;
const sshKey =
  /^(ssh-(ed25519|rsa|dss)|ecdsa-sha2-nistp(256|384|521)|sk-(ssh-ed25519|ecdsa-sha2-nistp256)@openssh\.com) [A-Za-z0-9+/=]+( .{0,200})?$/;
const lxcTemplate = /^[a-zA-Z][a-zA-Z0-9_.-]*:vztmpl\/[a-zA-Z0-9_.+-]+$/;

// createProblem checks the create wizard before its dry run.
export function createProblem(i: CreateInput): string {
  if (!i.node) return "Choose a node";
  if (!i.storage) return "Choose the storage for the guest's disk";
  if (i.kind === "qemu" && !i.template)
    return "Choose a virtual machine template";
  if (i.kind === "lxc" && !lxcTemplate.test(i.osTemplate))
    return "Choose the container template, such as local:vztmpl/debian-12-standard_12.7-1_amd64.tar.zst";
  if (i.cores < 1 || i.cores > 128) return "Give 1 to 128 cores";
  if (i.memoryMiB < 128) return "Give at least 128 MiB of memory";
  if (i.vlan < 0 || i.vlan > 4094) return "A VLAN tag is 1 to 4094, or 0";
  for (const t of i.tags)
    if (!tag.test(t)) return "Tags are lower-case letters, digits and . _ + -";
  for (const k of i.sshKeys)
    if (!sshKey.test(k.trim()))
      return "Each SSH key is one public key line, such as ssh-ed25519 AAAA… user@example.org";
  if (i.ipMode === "pool" && !i.network)
    return "Choose the network whose pool gives the address";
  if (i.ipMode === "static") {
    if (!isIPv4(i.address)) return "Give the guest's address";
    if (!i.network && !/^\d+\.\d+\.\d+\.\d+\/\d+$/.test(i.cidr))
      return "Give its network, such as 10.0.0.0/24, or choose one";
    if (!i.network && !inCIDR(i.address, i.cidr))
      return `${i.address} is outside ${i.cidr}`;
  }
  if (i.cloudInit.length > 32 * 1024) return "Keep cloud-init under 32 KiB";
  return "";
}

// lines splits a text area into its non-empty lines.
export const lines = (s: string) =>
  s
    .split(/\r?\n/)
    .map((l) => l.trim())
    .filter(Boolean);

// words splits a comma- or space-separated list.
export const words = (s: string) =>
  s
    .split(/[\s,]+/)
    .map((w) => w.trim())
    .filter(Boolean);

// checkTone colours a step's result as the bootstrap reports it.
export const checkTone = (status: string) =>
  status === "pass" || status === "applied"
    ? "good"
    : status === "failed" || status === "missing"
      ? "bad"
      : "warn";

// bootstrapWarning says what went wrong with a guest's bootstrap script, or
// null when nothing did: a short label for a list and what to do about it.
export function bootstrapWarning(
  b: BootstrapProgress | null | undefined,
): { label: string; text: string } | null {
  switch (b?.state) {
    case "notFetched":
      return {
        label: "Script Not Fetched",
        text: "This guest never asked for its bootstrap script, so none of its profile's steps ran. Check on its console that it has a network and reaches the WeManageIt Address, then make a new command with Bootstrap and run it there.",
      };
    case "failed":
      return {
        label: "Script Failed",
        text: `WeManageIt could not make this guest's bootstrap script: ${b.error || "no reason was given"}. Fix that, then run the bootstrap again.`,
      };
    case "unfinished":
      return {
        label: "Script Unfinished",
        text: "This guest fetched its bootstrap script but never reported the end. Steps without a result below may not have run.",
      };
    default:
      return null;
  }
}

// statusTone colours a creation's or a template build's status.
export const statusTone = (status: string) =>
  ["succeeded", "ready"].includes(status)
    ? "good"
    : status === "failed"
      ? "bad"
      : "warn";

export function blankProfile(): Profile {
  return {
    id: "",
    name: "",
    description: "",
    includes: [],
    variables: [],
    steps: [],
    version: 0,
    updatedBy: "",
    updatedAt: "",
  };
}

export function blankNetwork(): GuestNetwork {
  return {
    id: "",
    name: "",
    cidr: "",
    gateway: "",
    dns: [],
    searchDomain: "",
    reserved: [],
    pools: [],
    bridge: "",
    vlan: 0,
    version: 0,
  };
}

// ParamBlock is what the profile editor draws together: checkboxes under one
// heading, or fields in a grid.
export type ParamBlock =
  | { kind: "fields"; params: StepParam[] }
  | { kind: "checks"; title: string; params: StepParam[] }
  | { kind: "choices"; title: string; param: StepParam };

// paramBlocks groups a step's parameters in their order: neighbours that are
// fields, and neighbouring checkboxes of one group, go together.
export function paramBlocks(params: StepParam[]): ParamBlock[] {
  const out: ParamBlock[] = [];
  for (const p of params) {
    const last = out[out.length - 1];
    if (p.type === "multiselect")
      out.push({ kind: "choices", title: p.label || p.name, param: p });
    else if (p.type === "checkbox") {
      const title = p.group ?? "";
      if (last?.kind === "checks" && last.title === title) last.params.push(p);
      else out.push({ kind: "checks", title, params: [p] });
    } else if (last?.kind === "fields") last.params.push(p);
    else out.push({ kind: "fields", params: [p] });
  }
  return out;
}

// toggleWord adds or removes one option of a multiselect's value, kept in
// the options' order.
export function toggleWord(
  value: string,
  word: string,
  on: boolean,
  options: string[],
): string {
  const chosen = new Set(words(value));
  if (on) chosen.add(word);
  else chosen.delete(word);
  return options.filter((o) => chosen.has(o)).join(" ");
}

// moveStep moves a profile's step up (-1) or down (1).
export function moveStep(steps: ProfileStep[], i: number, by: -1 | 1) {
  const j = i + by;
  if (j < 0 || j >= steps.length) return steps;
  const out = [...steps];
  [out[i], out[j]] = [out[j], out[i]];
  return out;
}
