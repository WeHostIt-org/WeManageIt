// The Alerts page's filters, their address and the question they ask Core
// (docs/ALERTS.md#triage). Core filters, sorts, groups, counts and pages;
// nothing here looks at the alerts themselves.
import { areaIds, areaOfHash } from "../../lib/workspaces";
import type { Alert } from "./types";

export type AlertFilters = {
  state: "open" | "all";
  /** One level, several separated by commas, or "" for all. */
  level: string;
  /** A Server's ID. */
  environment: string;
  /** kind:id of a resource or service. */
  resource: string;
  q: string;
  /** A workspace's id: only the alerts that belong to it. */
  workspace: string;
};
export type AlertScope = {
  kind: string;
  id: string;
  name: string;
  environment: string;
  count: number;
};
export type AlertGroup = {
  key: string;
  count: number;
  open: number;
  earlier: number;
  firstAt: string;
  lastAt: string;
  alert: Alert;
};
export type AlertCounts = {
  open: number;
  critical: number;
  warning: number;
  info: number;
};
export type AlertTriage = {
  grouped: boolean;
  groups: AlertGroup[];
  alerts: Alert[];
  total: number;
  matching: number;
  limit: number;
  offset: number;
  counts: AlertCounts;
  servers: AlertScope[];
  resources: AlertScope[];
  /** The matching alerts of each workspace, whichever one is shown; "" has
   * those of none. */
  workspaces: { id: string; count: number }[];
};

export const noFilters: AlertFilters = {
  state: "open",
  level: "",
  environment: "",
  resource: "",
  q: "",
  workspace: "",
};

export const levelChoices: [string, string][] = [
  ["", "All"],
  ["critical", "Critical"],
  ["warning,critical", "Warning and Critical"],
  ["warning", "Warning"],
  ["info", "Info"],
];

const levelsRe = /^(info|warning|critical)(,(info|warning|critical))*$/;

/** filtersFrom reads the filters of an address such as
 * #Alerts?level=critical. */
export function filtersFrom(hash: string): AlertFilters {
  const p = new URLSearchParams(hash.split("?").slice(1).join("?"));
  const level = p.get("level") ?? "";
  return {
    state: p.get("state") === "all" ? "all" : "open",
    level: levelsRe.test(level) ? level : "",
    environment: p.get("environment") ?? "",
    resource: p.get("resource") ?? "",
    q: (p.get("q") ?? "").slice(0, 200),
    workspace: areaIds[areaOfHash(hash)!] ?? "",
  };
}

function params(f: AlertFilters) {
  const p = new URLSearchParams();
  if (f.state === "all") p.set("state", "all");
  if (f.level) p.set("level", f.level);
  if (f.environment) p.set("environment", f.environment);
  if (f.resource) p.set("resource", f.resource);
  if (f.q.trim()) p.set("q", f.q.trim());
  if (f.workspace) p.set("workspace", f.workspace);
  return p;
}

/** alertsHref is the address of the Alerts page with filters. */
export function alertsHref(f: AlertFilters) {
  const s = params(f).toString();
  return "#Alerts" + (s ? "?" + s : "");
}

/** triagePath asks Core for a page of the list. */
export function triagePath(f: AlertFilters, grouped: boolean, offset = 0) {
  const p = params(f);
  if (!grouped) p.set("grouped", "false");
  if (offset) p.set("offset", String(offset));
  const s = p.toString();
  return "/alerts/triage" + (s ? "?" + s : "");
}

/** groupPath asks for every alert of a group that matches the filters, the
 * resolved ones with them. */
export function groupPath(f: AlertFilters, key: string, offset = 0) {
  const p = params({ ...f, state: "all" });
  p.set("group", key);
  if (offset) p.set("offset", String(offset));
  return "/alerts/triage?" + p.toString();
}

/** onlyLevel is what a count opens: the open alerts of that level, under
 * the filters already on, which are the alerts it counted. */
export const onlyLevel = (f: AlertFilters, level: string): AlertFilters => ({
  ...f,
  state: "open",
  level,
});

/** How many alerts the filters match in one workspace, or in all of them. */
export const countIn = (p: AlertTriage, workspace = "") =>
  p.workspaces
    .filter((w) => !workspace || w.id === workspace)
    .reduce((n, w) => n + w.count, 0);

/** narrowed says whether a filter hides alerts, besides the workspace. */
export const narrowed = (f: AlertFilters) =>
  !!(f.level || f.environment || f.resource || f.q.trim());
