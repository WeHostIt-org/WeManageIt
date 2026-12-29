// The Advertising workspace's data (docs/ADVERTISING.md) and how it reads.
// Amounts are whole millionths of their currency, as the ad networks count
// them, and amounts of different currencies are never added together.
import type { Tone } from "../../components/workspace";
import type { ComboOption } from "../../components/Combobox";

export type NetworkId = "meta" | "google" | "tiktok";
export const networks: NetworkId[] = ["meta", "google", "tiktok"];
export const networkNames: Record<NetworkId, string> = {
  meta: "Meta",
  google: "Google",
  tiktok: "TikTok",
};

export type Account = {
  id: string;
  connectionId: string;
  network: NetworkId;
  externalId: string;
  name: string;
  currency: string;
  zone: string;
  status: "active" | "limited" | "closed";
  statusNote: string;
  used: boolean;
  listed: boolean;
  readAt: string | null;
  triedAt: string | null;
  nextAt: string | null;
  message: string;
  level: Level;
  grants: number;
};
export type Connection = {
  id: string;
  network: NetworkId;
  person: string;
  state: "connected" | "signin" | "disconnected";
  message: string;
  expiresAt: string | null;
  connectedBy: string;
  connectedAt: string;
  listedAt: string | null;
  accounts: Account[] | null;
};
export type ConnectionList = { connections: Connection[] };
export type NetworkApp = {
  network: NetworkId;
  label: string;
  configured: boolean;
  clientId: string;
  hasDeveloperToken: boolean;
  needsDeveloperToken: boolean;
  revision: number;
  updatedBy: string;
  updatedAt: string | null;
};
export type NetworkList = { redirectUrl: string; networks: NetworkApp[] };

export type Need = {
  kind: "signin" | "ending" | "account" | "unread" | "removed";
  level: "error" | "warning";
  network: NetworkId;
  accountId: string;
  connectionId: string;
  title: string;
  message: string;
};
export type NetworkSum = {
  network: NetworkId;
  spend: number;
  before: number;
  impressions: number;
  clicks: number;
  results: number;
};
export type SpendDay = { day: string } & Record<NetworkId, number>;
export type CurrencySpend = {
  currency: string;
  totals: NetworkSum[];
  days: SpendDay[];
};
export type Setup = {
  publicUrl: boolean;
  app: boolean;
  connected: boolean;
  chosen: boolean;
  read: boolean;
};
export type Overview = {
  manage: boolean;
  setup: Setup;
  days: number;
  since: string;
  until: string;
  needs: Need[];
  spend: CurrencySpend[];
  accounts: Account[];
};
export type Campaign = {
  accountId: string;
  account: string;
  network: NetworkId;
  currency: string;
  id: string;
  name: string;
  state: CampaignState;
  networkState: string;
  objective: string;
  budget: number | null;
  budgetKind: "" | "daily" | "total";
  spend: number;
  impressions: number;
  clicks: number;
  results: number;
  costPerResult: number | null;
};
export type CampaignList = {
  since: string;
  until: string;
  total: number;
  campaigns: Campaign[];
};

export type Level = "viewer" | "creator" | "buyer" | "publisher" | "admin";
/** levels, each with what the one before it may do as well. */
export const levels: { id: Level; name: string; may: string }[] = [
  { id: "viewer", name: "Viewer", may: "See campaigns and spend" },
  { id: "creator", name: "Creator", may: "Make ads and use the library" },
  {
    id: "buyer",
    name: "Buyer",
    may: "Draft campaigns and change budgets within limits",
  },
  {
    id: "publisher",
    name: "Publisher",
    may: "Publish and start campaigns",
  },
  { id: "admin", name: "Admin", may: "Choose who may use the account" },
];
export type Grant = {
  kind: "user" | "group";
  id: string;
  name: string;
  level: Level;
};
export type Access = { account: string; grants: Grant[] };
export type Person = Pick<Grant, "kind" | "id" | "name">;

const personKey = (p: Pick<Grant, "kind" | "id">) => p.kind + ":" + p.id;

/** addable are the people and groups found that have no access yet. */
export const addable = (found: Person[], grants: Grant[]): ComboOption[] =>
  found
    .filter((p) => !grants.some((g) => personKey(g) === personKey(p)))
    .map((p) => ({
      value: personKey(p),
      label: p.name,
      detail: p.kind === "group" ? "Group" : "Person",
    }));

export const pickPerson = (found: Person[], value: string) =>
  found.find((p) => personKey(p) === value);

export type CampaignState =
  "running" | "paused" | "review" | "attention" | "ended" | "removed";
export const campaignStates: Record<CampaignState, [Tone, string]> = {
  running: ["good", "Running"],
  paused: ["neutral", "Paused"],
  review: ["warn", "In Review"],
  attention: ["bad", "Needs Attention"],
  ended: ["neutral", "Ended"],
  removed: ["neutral", "Removed"],
};

export const periods: [string, string][] = [
  ["7", "Last 7 Days"],
  ["14", "Last 14 Days"],
  ["30", "Last 30 Days"],
  ["90", "Last 90 Days"],
];

/** money writes an amount in millionths. whole leaves the cents out, for
 * large sums. */
export function money(micros: number, currency: string, whole = false) {
  const options: Intl.NumberFormatOptions = whole
    ? { maximumFractionDigits: 0 }
    : {};
  const amount = micros / 1e6;
  try {
    return new Intl.NumberFormat(undefined, {
      style: "currency",
      currency,
      ...options,
    }).format(amount);
  } catch {
    // A currency this browser does not know.
    return `${amount.toLocaleString(undefined, { maximumFractionDigits: 2, ...options })} ${currency}`.trim();
  }
}

export const count = (n: number) =>
  n.toLocaleString(undefined, { maximumFractionDigits: 1 });

export const budget = (
  c: Pick<Campaign, "budget" | "budgetKind" | "currency">,
) =>
  c.budget === null
    ? "Set lower down"
    : money(c.budget, c.currency) +
      (c.budgetKind === "daily"
        ? " a day"
        : c.budgetKind === "total"
          ? " in total"
          : "");

/** change compares a sum with the same length of time before it. */
export function change(now: number, before: number, days: number) {
  if (!before) return `Nothing in the ${days} days before`;
  const by = Math.round(((now - before) / before) * 100);
  return by === 0
    ? `As in the ${days} days before`
    : `${by > 0 ? "Up" : "Down"} ${Math.abs(by)}% on the ${days} days before`;
}

export const totalOf = (d: SpendDay) =>
  networks.reduce((sum, n) => sum + d[n], 0);

/** daysUntil is whole days, so a sign-in that ends tonight ends in 0. */
export const daysUntil = (at: string, now = Date.now()) =>
  Math.floor((Date.parse(at) - now) / 86_400_000);

/** signInState is what a sign-in's row says. */
export function signInState(c: Connection, now = Date.now()): [Tone, string] {
  if (c.state === "signin") return ["bad", "Sign in again"];
  if (c.state === "disconnected") return ["neutral", "Disconnected"];
  if (c.expiresAt) {
    const days = daysUntil(c.expiresAt, now);
    if (days < 0) return ["bad", "Sign in again"];
    if (days < 7)
      return [
        "warn",
        days === 0
          ? "Sign-in ends today"
          : `Sign-in ends in ${days} ${days === 1 ? "day" : "days"}`,
      ];
  }
  if (c.message) return ["warn", "Accounts could not be listed"];
  return ["good", "Connected"];
}

/** accountState is what an ad account's row says. c is left out for people
 * who do not manage the sign-ins. */
export function accountState(
  a: Account,
  c?: Connection,
  now = Date.now(),
): [Tone, string] {
  if (c && c.state !== "connected") return signInState(c, now);
  if (a.status !== "active") return ["bad", "Cannot run ads"];
  if (!a.listed) return ["warn", "No longer shared"];
  if (a.message) return ["warn", "Could not be read"];
  if (!a.readAt) return ["unknown", "Being read for the first time"];
  return ["good", "Up to date"];
}

export const overviewHash = "#Advertising%20overview";
export const connectionsHash = "#Advertising%20connections";

const queryOf = (hash: string, base: string) =>
  new URLSearchParams(
    hash.startsWith(base + "?") ? hash.slice(base.length + 1) : "",
  );

/** connectedIn is the sign-in a network just returned from. */
export const connectedIn = (hash: string) =>
  queryOf(hash, connectionsHash).get("connected") ?? "";

/** daysIn is the period in the overview's address. */
export function daysIn(hash: string) {
  const d = queryOf(hash, overviewHash).get("days") ?? "";
  return periods.some(([p]) => p === d) ? d : "7";
}

/** isSignInAddress says whether a sign-in may leave for this address. */
export function isSignInAddress(url: string) {
  try {
    return new URL(url).protocol === "https:";
  } catch {
    return false;
  }
}
