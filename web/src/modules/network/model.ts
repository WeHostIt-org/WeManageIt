// The network inventory's types and the parts of its pages that need no
// screen (docs/NETWORK-INVENTORY.md).

export type FieldType =
  | "text"
  | "long"
  | "number"
  | "choice"
  | "ref"
  | "cidr"
  | "ip"
  | "mac"
  | "dns"
  | "bool";

export type KindField = {
  key: string;
  label: string;
  type: FieldType;
  ref?: string;
  options?: string[];
  required?: boolean;
  min?: number;
  max?: number;
  default?: string;
  help?: string;
};

export type Kind = {
  key: string;
  label: string;
  singular: string;
  fields: KindField[];
};

export type Values = Record<string, string | number | boolean | null>;

export type Ref = { id: string; name: string };

export type NetObject = {
  id: string;
  kind: string;
  name: string;
  values: Values;
  refs: Record<string, Ref>;
  description: string;
  tags: string[];
  fields: Record<string, string>;
  source: string;
  lastSeen: string | null;
  version: number;
  updatedAt: string;
  updatedBy: string;
  canWrite: boolean;
  reservedUntil?: string;
};

export type Page = { items: NetObject[]; total: number };

export type Branch = NetObject & {
  depth: number;
  used: number;
  size: string;
  free: string;
  addresses: number;
  next: string;
  canReserve: boolean;
};

export type Hit = NetObject & { where: string };

export type Dependant = {
  kind: string;
  id?: string;
  name: string;
  effect: "removed" | "unlinked" | "kept" | "blocks";
};

export type Reservation = {
  key: string;
  prefix: Ref;
  created: boolean;
  addresses: NetObject[];
  prefixes: NetObject[];
};

export type Slot = NetObject & { unit: number; height: number; face: string };

export type Elevation = {
  rack: NetObject;
  units: number;
  slots: Slot[];
  loose: NetObject[];
  power: NetObject[];
  used: number;
};

export type Topology = {
  nodes: {
    id: string;
    name: string;
    role: string;
    site: string;
    status: string;
  }[];
  links: {
    a: string;
    b: string;
    aInterface: string;
    bInterface: string;
    kind: "cable" | "seen";
    label: string;
  }[];
  truncated: boolean;
};

export type Settings = {
  discovery: boolean;
  cloud: boolean;
  minutes: number;
  staleDays: number;
  approveDns: boolean;
  approvalGroups: string[];
  version: number;
};

export type Source = {
  kind: "agent" | "cloud" | "dhcp";
  ref: string;
  name: string;
  enabled: boolean;
  routingDomainId: string;
  state: "unknown" | "ok" | "failed";
  message: string;
  checkedAt: string | null;
  interfaces: number;
  neighbours: number;
  routes: {
    destination: string;
    gateway: string;
    interface: string;
    metric: number;
  }[];
};

export type Finding = {
  id: string;
  kind: "unknown" | "network" | "overlap" | "duplicate" | "stale" | "unseen";
  subject: string;
  detail: string;
  routingDomainId: string;
  addressId: string;
  mac: string;
  firstSeen: string;
  lastSeen: string;
  ignored: boolean;
  reason: string;
  decidedBy: string;
};

export type Discovery = {
  settings: Settings;
  ranAt: string | null;
  sources: Source[];
  findings: Finding[];
};

export type DNSZone = {
  id: string;
  name: string;
  provider: string;
  zone: string;
  routingDomainId: string;
  ttl: number;
};

export type DNSChange = {
  id: string;
  at: string;
  requestedBy: string;
  state: "approval" | "running" | "applied" | "failed" | "rejected";
  message: string;
  decidedBy: string;
  finishedAt: string | null;
  rows: {
    key: string;
    zone: string;
    type: string;
    name: string;
    from: string;
    to: string;
    result: string;
  }[];
};

export type DNS = {
  zones: DNSZone[];
  changes: DNSChange[];
  approve: boolean;
};

export type Drift = {
  key: string;
  zone: string;
  type: string;
  name: string;
  state: "missing" | "different" | "extra";
  have: string;
  want: string;
};

export type DriftReport = {
  rows: Drift[];
  matches: number;
  errors: string[];
};

export type ProviderZones = {
  id: string;
  name: string;
  zones: { id: string; name: string }[];
  error: string;
};

export type ImportResult = {
  created: number;
  updated: number;
  unchanged: number;
  skipped: string[];
  preview: boolean;
  byKind: Record<string, number>;
};

export type Tone = "good" | "warn" | "bad" | "neutral";

/** title writes a value of the server's as a label: "access point" is
 * "Access Point". */
export const title = (s: string) =>
  s === "dhcp"
    ? "DHCP"
    : s.replace(
        /(^|[\s-])([a-z])/g,
        (_, gap: string, c: string) =>
          (gap === "-" ? "-" : gap) + c.toUpperCase(),
      );

/** statusTone colours a status; its label says it too. */
export function statusTone(status: string): Tone {
  switch (status) {
    case "active":
    case "assigned":
    case "connected":
      return "good";
    case "failed":
      return "bad";
    case "reserved":
    case "planned":
    case "in stock":
    case "dhcp":
      return "warn";
  }
  return "neutral";
}

/** showValue is how a list shows one field of an object. */
export function showValue(o: NetObject, f: KindField): string {
  if (f.type === "ref") return o.refs[f.key]?.name ?? "";
  const v = o.values[f.key];
  if (v === null || v === undefined || v === "") return "";
  if (f.type === "bool") return v ? "Yes" : "";
  if (f.type === "choice") return title(String(v));
  return String(v);
}

/** optionName names an object in a list to choose from. */
export function optionName(o: NetObject): string {
  switch (o.kind) {
    case "interfaces":
      return `${o.refs.device?.name ?? ""} / ${o.name}`;
    case "racks":
      return `${o.refs.site?.name ?? ""} / ${o.name}`;
    case "vlans":
      return `${o.values.vid} ${o.name}`;
  }
  return o.name;
}

/** columns are the fields a list of a kind shows beside the name. */
const listed: Record<string, string[]> = {
  sites: ["parent", "location"],
  racks: ["site", "units", "location"],
  "vlan-groups": ["site"],
  vlans: ["vid", "group", "site", "status"],
  "routing-domains": ["rd"],
  devices: ["role", "site", "rack", "unit", "status"],
  interfaces: ["device", "mac", "type", "speed", "vlan"],
  cables: ["a", "b", "type", "status"],
  "power-feeds": ["rack", "supply", "volts", "amps", "status"],
  prefixes: ["routingDomain", "role", "status", "site", "vlan"],
  ranges: ["routingDomain", "use"],
  addresses: ["status", "role", "interface", "dnsName", "mac"],
};

export const columnsOf = (k: Kind): KindField[] =>
  (listed[k.key] ?? [])
    .map((key) => k.fields.find((f) => f.key === key))
    .filter((f): f is KindField => !!f);

/** fieldsText and parseFields write custom fields one per line. */
export const fieldsText = (fields: Record<string, string>) =>
  Object.keys(fields)
    .sort()
    .map((k) => `${k}: ${fields[k]}`)
    .join("\n");

export function parseFields(text: string): Record<string, string> | string {
  const out: Record<string, string> = {};
  for (const line of text.split("\n")) {
    if (!line.trim()) continue;
    const at = line.indexOf(":");
    if (at < 1) return `Write “${line.trim()}” as a name, a colon and a value.`;
    out[line.slice(0, at).trim()] = line.slice(at + 1).trim();
  }
  return out;
}

export const listText = (text: string) =>
  text
    .split(",")
    .map((s) => s.trim())
    .filter(Boolean);

/** freeText says how much of a prefix is free. */
export function freeText(b: Pick<Branch, "free" | "size">): string {
  const short = (s: string) =>
    s.length > 9
      ? `about 10^${s.length - 1}`
      : Number(s).toLocaleString("en-US");
  return b.size.length > 9
    ? `${short(b.free)} free`
    : `${short(b.free)} of ${short(b.size)} free`;
}

/** usedTone warns when a prefix fills up. */
export const usedTone = (used: number) =>
  used >= 90 ? "critical" : used >= 75 ? "warning" : "";

export const findingLabels: Record<Finding["kind"], string> = {
  duplicate: "Used Twice",
  overlap: "Network Differs",
  network: "Unknown Network",
  unknown: "Unknown Address",
  stale: "No Longer Seen",
  unseen: "Never Seen",
};

export const changeLabels: Record<DNSChange["state"], string> = {
  approval: "Waiting for Approval",
  running: "Running",
  applied: "Done",
  failed: "Failed",
  rejected: "Rejected",
};

export const changeTones: Record<DNSChange["state"], Tone> = {
  approval: "warn",
  running: "warn",
  applied: "good",
  failed: "bad",
  rejected: "neutral",
};

export const effectLabels: Record<Dependant["effect"], string> = {
  removed: "Deleted with it",
  unlinked: "Stays, without the link",
  kept: "Stays as it is",
  blocks: "Must go first",
};

/** Cell is one row of a rack's drawing: a device from its highest unit
 * down, or a free unit. */
export type Cell = { unit: number; height: number; slot: Slot | null };

/** side lays out one side of a rack from the top down. Devices that take
 * both sides show on each. */
export function side(e: Elevation, face: "front" | "rear"): Cell[] {
  const at = new Map<number, Slot>();
  for (const s of e.slots)
    if (s.face === face || s.face === "both") at.set(s.unit + s.height - 1, s);
  const out: Cell[] = [];
  for (let u = e.units; u >= 1;) {
    const slot = at.get(u) ?? null;
    const height = slot ? slot.height : 1;
    out.push({ unit: u - height + 1, height, slot });
    u -= height;
  }
  return out;
}

const tiers = [
  ["router", "firewall"],
  ["switch", "access point"],
];

export type Placed = Topology["nodes"][number] & { x: number; y: number };

export const nodeWidth = 150;
export const nodeHeight = 44;

/** place lays devices out: routers and firewalls above, switches below
 * them, everything else under those, eight to a row. */
export function place(t: Topology): {
  nodes: Placed[];
  width: number;
  height: number;
} {
  const rows: Topology["nodes"][] = [];
  const tierOf = (role: string) => {
    const i = tiers.findIndex((r) => r.includes(role));
    return i < 0 ? tiers.length : i;
  };
  for (let tier = 0; tier <= tiers.length; tier++) {
    const list = t.nodes
      .filter((n) => tierOf(n.role) === tier)
      .sort(
        (a, b) => a.site.localeCompare(b.site) || a.name.localeCompare(b.name),
      );
    for (let i = 0; i < list.length; i += 8) rows.push(list.slice(i, i + 8));
  }
  const most = Math.max(1, ...rows.map((r) => r.length));
  const width = most * (nodeWidth + 24) + 24;
  const nodes = rows.flatMap((row, y) => {
    const left = (width - row.length * (nodeWidth + 24) + 24) / 2;
    return row.map((n, x) => ({
      ...n,
      x: left + x * (nodeWidth + 24),
      y: 24 + y * (nodeHeight + 64),
    }));
  });
  return { nodes, width, height: rows.length * (nodeHeight + 64) - 16 };
}

/** Lane is one row of the VLAN map: a VLAN, or the free numbers between
 * two. */
export type Lane = { from: number; to: number; vlan: NetObject | null };

/** lanes lays out the numbers of one group from 1 to 4094. */
export function lanes(vlans: NetObject[]): Lane[] {
  const out: Lane[] = [];
  let next = 1;
  for (const v of [...vlans].sort(
    (a, b) => Number(a.values.vid) - Number(b.values.vid),
  )) {
    const vid = Number(v.values.vid);
    if (vid > next) out.push({ from: next, to: vid - 1, vlan: null });
    out.push({ from: vid, to: vid, vlan: v });
    next = Math.max(next, vid + 1);
  }
  if (next <= 4094) out.push({ from: next, to: 4094, vlan: null });
  return out;
}
