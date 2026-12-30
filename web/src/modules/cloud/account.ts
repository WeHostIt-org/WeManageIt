// What a cloud account costs and holds beside its servers (docs/CLOUD.md):
// spend, invoices, limits, resources and firewall templates, as the API
// answers them, with the pure helpers the screens use.
import type { Tone } from "../../components/workspace";
import { formatFields } from "../../lib/datetime";
import type { OpState } from "./model";

export const spendGroups = [
  "provider",
  "pool",
  "role",
  "customer",
  "game",
  "tag",
  "kind",
  "server",
] as const;
export type SpendGroup = (typeof spendGroups)[number];

export const spendGroupLabels: Record<SpendGroup, string> = {
  provider: "Connection",
  pool: "Pool",
  role: "Role",
  customer: "Customer",
  game: "Game",
  tag: "Tag",
  kind: "Resource Type",
  server: "Server",
};

export type SpendRow = {
  key: string;
  label: string;
  currency: string;
  servers: number;
  spent: string;
  forecast: string;
  budget?: string;
  percent?: number;
  revenue?: string;
  margin?: string;
};

export type Spend = {
  month: string;
  by: SpendGroup;
  totals: SpendRow[];
  rows: SpendRow[];
  days: { day: string; currency: string; amount: string }[];
  tags: string[];
  since: string;
  restricted: boolean;
};

/** spendLabel names a row, also one that belongs to nothing. */
export function spendLabel(by: SpendGroup, r: Pick<SpendRow, "key" | "label">) {
  if (by === "kind" && r.key)
    return r.key === "server"
      ? "Servers"
      : (resourceKinds[r.key as ResourceKind]?.many ?? r.label);
  if (r.label) return r.label;
  return {
    provider: "Unknown",
    pool: "In No Pool",
    role: "No Role",
    customer: "No Customer",
    game: "No Game",
    tag: "Without the Tag",
    kind: "Unknown",
    server: "Unknown",
  }[by];
}

/** spendTone warns from 80% of a limit and calls the limit itself bad. */
export const limitTone = (percent: number): "" | "warning" | "critical" =>
  percent >= 100 ? "critical" : percent >= 80 ? "warning" : "";

/** monthDays lists a month's days with what each cost in a currency, and a
 * forecast for the days still to come: the last full day's, or today's. */
export function monthDays(s: Spend, currency: string, today: string) {
  const [y, m] = s.month.split("-").map(Number);
  const count = new Date(Date.UTC(y, m, 0)).getUTCDate();
  const known = new Map(
    s.days
      .filter((d) => d.currency === currency)
      .map((d) => [d.day, Number(d.amount)]),
  );
  const row = s.totals.find((t) => t.currency === currency);
  const days = Array.from(
    { length: count },
    (_, i) => `${s.month}-${String(i + 1).padStart(2, "0")}`,
  );
  const ahead = days.filter((d) => d > today).length;
  const left = Math.max(
    0,
    Number(row?.forecast ?? 0) - Number(row?.spent ?? 0),
  );
  // Today is still being counted, so it takes its share of what is to come.
  const each = days.includes(today) ? left / (ahead + 0.5) : 0;
  return days.map((day) => ({
    day,
    spent: day > today ? 0 : (known.get(day) ?? 0),
    forecast: day > today ? each : 0,
  }));
}

/** months lists the months to choose from, newest first: from the first day
 * counted, at most the last 24. */
export function months(since: string, now: Date) {
  const out: string[] = [];
  const first = since.slice(0, 7);
  const d = new Date(Date.UTC(now.getUTCFullYear(), now.getUTCMonth(), 1));
  while (out.length < 24) {
    const m = d.toISOString().slice(0, 7);
    if (out.length && (!first || m < first)) break;
    out.push(m);
    d.setUTCMonth(d.getUTCMonth() - 1);
  }
  return out;
}

export const monthName = (m: string) =>
  formatFields(m + "-01T00:00:00Z", {
    month: "long",
    year: "numeric",
    timeZone: "UTC",
  });

export type Quota = {
  providerId: string;
  connection: string;
  name: string;
  used: number;
  most: number;
  percent: number;
  readAt: string;
};

export type InvoiceLine = {
  product: string;
  description: string;
  externalId: string;
  amount: string;
  serverId: string;
  serverName: string;
  estimate: string;
};

export type Invoice = {
  id: string;
  providerId: string;
  connection: string;
  month: string;
  name: string;
  source: "csv" | "api";
  currency: string;
  total: string;
  estimate: string;
  /** WeManageIt did not count the whole month. */
  partial: boolean;
  lines: number;
  matched: number;
  importedBy: string;
  importedAt: string;
  items?: InvoiceLine[];
  missing?: { serverId: string; serverName: string; estimate: string }[];
};

export type InvoicePreview = {
  header: string[];
  sample: string[][];
  columns: Record<string, string>;
  lines: number;
};

/** difference is what was billed beyond the estimate, signed; more than a
 * twentieth of the bill away is worth a look. */
export function difference(billed: string, estimate: string) {
  const d = Number(billed) - Number(estimate);
  const text = (d > 0 ? "+" : "") + d.toFixed(2);
  const off = Math.abs(d) > Math.max(1, Math.abs(Number(billed)) * 0.05);
  return { text, tone: (off ? "warn" : "good") as Tone };
}

export type ResourceKind =
  "snapshot" | "volume" | "ip" | "firewall" | "network" | "ssh-key";

export const resourceKinds: Record<
  ResourceKind,
  { one: string; many: string; add: boolean }
> = {
  snapshot: { one: "Snapshot", many: "Snapshots", add: false },
  volume: { one: "Volume", many: "Volumes", add: true },
  ip: { one: "IP Address", many: "IP Addresses", add: false },
  firewall: { one: "Firewall", many: "Firewalls", add: true },
  network: { one: "Network", many: "Networks", add: true },
  "ssh-key": { one: "SSH Key", many: "SSH Keys", add: true },
};

export type Resource = {
  id: string;
  providerId: string;
  provider: string;
  connection: string;
  kind: ResourceKind;
  externalId: string;
  name: string;
  location: string;
  detail: string;
  sizeGb: number;
  monthly: string;
  currency: string;
  inUse: boolean;
  status: string;
  tags: Record<string, string>;
  protected: boolean;
  origin: "created" | "found";
  purpose: string;
  serverId: string;
  serverName: string;
  unusedSince: string | null;
  created: string | null;
  seenAt: string | null;
  waiting: boolean;
};

export type ResourceInput = {
  connection: string;
  kind: ResourceKind;
  name: string;
  location: string;
  sizeGb: number;
  serverId: string;
  publicKey: string;
  range: string;
  templateId: string;
};

export type ResourceOperation = {
  id: string;
  providerId: string;
  connection: string;
  kind: "create" | "delete";
  resourceKind: ResourceKind;
  name: string;
  origin: string;
  state: OpState;
  approvalId: string;
  monthly: string;
  currency: string;
  requestedBy: string;
  answeredBy: string;
  message: string;
  createdAt: string;
  finishedAt: string | null;
};

export const resourceName = (r: Pick<Resource, "name" | "externalId">) =>
  r.name || r.externalId;

/** resourceAbout is a resource's line under its name. */
export const resourceAbout = (r: Resource) =>
  [
    resourceKinds[r.kind].one,
    r.sizeGb > 0 && `${Number(r.sizeGb.toFixed(1))} GB`,
    r.detail,
    r.connection,
    r.location,
  ]
    .filter(Boolean)
    .join(" · ");

/** deleteBlock says why a resource cannot be deleted now, or "" (Core
 * checks again, and at the provider). */
export function deleteBlock(
  r: Resource,
  c: { destroy: boolean } | undefined,
  paused: boolean,
) {
  const kind = resourceKinds[r.kind].one;
  const what =
    kind.startsWith("IP") || kind.startsWith("SSH")
      ? kind.replace("Address", "address").replace("Key", "key")
      : kind.toLowerCase();
  if (r.waiting) return "A change of it is already waiting.";
  if (paused) return "Cloud changes are stopped by the kill switch.";
  if (!c?.destroy) return "This connection does not allow destroying.";
  if (r.protected) return `The provider protects this ${what}.`;
  if (r.inUse) return `This ${what} is in use.`;
  return "";
}

const NAME = /^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$/;

/** resourceProblem says what Core would refuse in a new resource, or "". */
export function resourceProblem(v: ResourceInput, provider: string) {
  if (!NAME.test(v.name))
    return "The name has lower-case letters, digits and hyphens, up to 63.";
  if (v.kind === "volume" && (v.sizeGb < 10 || v.sizeGb > 10000))
    return "A volume is 10 to 10000 GB.";
  if (v.kind === "ssh-key" && v.publicKey.trim().split(/\s+/).length < 2)
    return "Paste an OpenSSH public key, such as one starting with ssh-ed25519.";
  if (v.kind === "network" && !/^[\d.]+\/\d+$/.test(v.range.trim()))
    return "The range is a private network, such as 10.0.0.0/16.";
  if (v.kind === "firewall" && !v.templateId)
    return "Choose a firewall template.";
  if (needsPlace(v, provider) && !v.location) return "Choose a location.";
  return "";
}

/** needsPlace says whether a new resource is made in one location. */
export const needsPlace = (
  v: Pick<ResourceInput, "kind" | "serverId">,
  provider: string,
) =>
  provider === "ovh"
    ? !v.serverId
    : (v.kind === "volume" && !v.serverId) ||
      (v.kind === "network" && provider === "digitalocean");

export type FirewallRule = {
  protocol: "tcp" | "udp" | "icmp";
  ports: string;
  sources: string[];
  description: string;
};

export type FirewallTemplate = {
  id: string;
  name: string;
  rules: FirewallRule[];
  version: number;
  updatedBy: string;
  updatedAt: string;
};

/** letsIn is a template in one line: "22, 443, 27000-27100/udp, ICMP". */
export const letsIn = (rules: FirewallRule[]) =>
  rules
    .map((r) => {
      const what =
        r.protocol === "icmp"
          ? "ICMP"
          : (r.ports || "all ports") + (r.protocol === "udp" ? "/udp" : "");
      return r.sources.length ? `${what} from ${r.sources.join(", ")}` : what;
    })
    .join("; ");

/** ruleProblem says what Core would refuse in a rule, or "". */
export function ruleProblem(r: FirewallRule) {
  if (r.protocol === "icmp" || !r.ports) return "";
  const m = /^(\d{1,5})(?:-(\d{1,5}))?$/.exec(r.ports);
  const a = Number(m?.[1]),
    b = Number(m?.[2] ?? m?.[1]);
  return m && a >= 1 && b <= 65535 && a <= b
    ? ""
    : "Ports are one port or a range, such as 443 or 27000-27100.";
}

/** parseTags reads "env=production, team=games"; problem says what is
 * wrong, or "". */
export function parseTags(text: string): {
  tags: Record<string, string>;
  problem: string;
} {
  const tags: Record<string, string> = {};
  const word = /^[a-z0-9]([a-z0-9_-]{0,30}[a-z0-9])?$/;
  for (const part of text.split(/[,\n]/)) {
    const t = part.trim();
    if (!t) continue;
    const [k, ...rest] = t.split("=");
    const key = k.trim(),
      value = rest.join("=").trim();
    if (!word.test(key) || (value && !word.test(value)))
      return {
        tags,
        problem:
          "A tag's name and value are up to 32 lower-case letters, digits, hyphens and underscores.",
      };
    if (key.startsWith("wmi"))
      return {
        tags,
        problem: "Tag names starting with wmi are WeManageIt's own.",
      };
    tags[key] = value;
  }
  return Object.keys(tags).length > 10
    ? { tags, problem: "Give at most 10 tags." }
    : { tags, problem: "" };
}

export const formatTags = (tags: Record<string, string>) =>
  Object.entries(tags)
    .sort()
    .map(([k, v]) => (v ? `${k}=${v}` : k))
    .join(", ");
