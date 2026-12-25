// What a compliance score rests on, in words, and the address of the
// findings behind it: #Compliance?tab=findings&state=waived&asset=server:…
import { plural, type Basis } from "../../components/ScoreBasis";
import { formatDateTime } from "../../lib/datetime";

export type Score = {
  effective: number | null;
  raw: number | null;
  passed: number;
  failed: number;
  waived: number;
  na?: number;
  errors: number;
  assets: number;
};

/** CoreBasis is what Core says the overview's score covers. */
export type CoreBasis = {
  eligible: number;
  assessed: number;
  other: number;
  checks: number;
  benchmarks: string[];
  oldestScan: string | null;
  newestScan: string | null;
};

export type FindingFilter = {
  state: string;
  severity: string;
  q: string;
  asset: string;
  framework: string;
};

export const anyFinding: FindingFilter = {
  state: "open",
  severity: "",
  q: "",
  asset: "",
  framework: "",
};

export const tabIds = [
  "overview",
  "findings",
  "frameworks",
  "benchmarks",
  "policies",
  "admission",
  "drift",
  "waivers",
  "remediation",
  "reports",
  "settings",
] as const;
export type Tab = (typeof tabIds)[number];

const states = ["open", "waived", "resolved", "all"];
const severities = ["critical", "high", "medium", "low", "info"];

/** isCompliance is whether an address is this page's. */
export const isCompliance = (hash: string) =>
  hash.split("?")[0] === "#Compliance";

/** routeFrom reads the tab and the findings filter from the address. What
 * is not a known tab, state or severity falls back to the default. */
export function routeFrom(hash: string): { tab: Tab; filter: FindingFilter } {
  const q = new URLSearchParams(hash.split("?")[1] ?? "");
  const get = (k: string) => q.get(k) ?? "";
  const tab = tabIds.find((t) => t === get("tab")) ?? "overview";
  return {
    tab,
    filter: {
      state: states.includes(get("state")) ? get("state") : "open",
      severity: severities.includes(get("severity")) ? get("severity") : "",
      q: get("q"),
      asset: get("asset"),
      framework: get("framework"),
    },
  };
}

/** tabHref is a tab's address. */
export const tabHref = (tab: Tab) =>
  "#Compliance" + (tab === "overview" ? "" : "?tab=" + tab);

/** findingsHref is the address of the findings a filter keeps. */
export function findingsHref(f: Partial<FindingFilter> = {}): string {
  const q = new URLSearchParams({ tab: "findings" });
  for (const [k, v] of Object.entries({ ...anyFinding, ...f }))
    if (v && !(k === "state" && v === "open")) q.set(k, v);
  return "#Compliance?" + q.toString();
}

/** scanPeriod says when the results a score uses were read. */
export function scanPeriod(b: CoreBasis): string {
  if (!b.newestScan || !b.oldestScan) return "No scan has finished yet";
  const newest = formatDateTime(b.newestScan);
  const oldest = formatDateTime(b.oldestScan);
  return newest === oldest
    ? `The latest scan, ${newest}`
    : `The latest scan of each asset, from ${oldest} to ${newest}`;
}

/** scoreBasis puts what a score counted into words. */
export function scoreBasis(s: Score, b: CoreBasis): Basis {
  const others = b.other
    ? `, and ${plural(b.other, "container or other asset", "containers and other assets")} scanned with them`
    : "";
  const out = [
    plural(s.waived, "waived finding"),
    ...(s.na
      ? [plural(s.na, "check that does not apply", "checks that do not apply")]
      : []),
    plural(s.errors, "check that could not run", "checks that could not run"),
  ];
  return {
    source: b.benchmarks.length
      ? b.benchmarks.join(", ")
      : "Benchmarks and policies, once a scan has finished",
    counted: `${b.assessed.toLocaleString()} of ${plural(b.eligible, "server, cluster or endpoint", "servers, clusters and endpoints")}${others}. ${plural(b.checks, "check")} ran: ${s.passed.toLocaleString()} passed and ${s.failed.toLocaleString()} failed.`,
    leftOut: out.join(", "),
    period: scanPeriod(b),
    how: "Each asset scores the share of its checks that pass, weighted by severity, and the score is the average of the assets. The raw score counts waived findings as failures.",
  };
}
