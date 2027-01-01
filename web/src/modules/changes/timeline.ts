// The change timeline, as Core's /api/changes/timeline and /related serve
// it (docs/CHANGE-TIMELINE.md): what changed, by reference, never a value.
import type { Tone } from "../../components/workspace";
import { assetHash } from "../inventory/types";
import {
  areaIds,
  areaOfHash,
  detailHash,
  type WorkspaceArea,
} from "../../lib/workspaces";

export type ChangeObject = { kind: string; id: string; name: string };

export type Change = {
  id: string;
  at: string;
  source: "ledger" | "audit" | "inventory" | "execution" | "upgrade" | "plugin";
  area: string;
  action: string;
  summary: string;
  objects: ChangeObject[] | null;
  actor: string;
  origin?: string;
  state: string;
  finishedAt?: string;
  jobId?: string;
};

export type ChangePage = {
  changes: Change[];
  hidden: number;
  next: string;
  from: string;
  to: string;
};

export type RelatedChange = Change & {
  distance: number;
  minutesBefore: number;
  why: string;
};

export type Related = {
  at: string;
  minutes: number;
  changes: RelatedChange[];
  hidden: number;
  others: number;
  mapped: boolean;
  truncated: boolean;
};

export type TimelineSettings = {
  lookbackMinutes: number;
  depth: number;
  notify: boolean;
  notifyCount: number;
};

/** The areas of internal/modules/changes/timeline.go, with their labels. */
export const areas: [string, string][] = [
  ["deployments", "Deployments"],
  ["restarts", "Restarts"],
  ["upgrades", "Upgrades"],
  ["automation", "Automation"],
  ["firewall", "Firewall"],
  ["secrets", "Secrets"],
  ["backups", "Backups"],
  ["cloud", "Cloud"],
  ["access", "Users and Access"],
  ["monitoring", "Monitoring"],
  ["settings", "Settings"],
  ["inventory", "Inventory"],
  ["plugins", "Plugins"],
  ["other", "Other"],
];
// The workspace each area of changes belongs to; those of none are left out.
const areaWorkspaces: Record<string, WorkspaceArea> = {
  deployments: "Infrastructure",
  restarts: "Infrastructure",
  upgrades: "Infrastructure",
  cloud: "Infrastructure",
  inventory: "Infrastructure",
  automation: "Automation",
  firewall: "Security & access",
  secrets: "Security & access",
  access: "Security & access",
  backups: "Backup & recovery",
  monitoring: "Observe",
  plugins: "Integrations",
};
/** The id of the workspace an area of changes belongs to, if any. */
export const workspaceOf = (area: string): string | undefined =>
  areaIds[areaWorkspaces[area]];
/** The areas of changes that belong to a workspace; every one without it. */
export const areasIn = (workspace: string) =>
  areas.filter(([id]) => !workspace || workspaceOf(id) === workspace);

export const areaLabel = (area: string) =>
  areas.find(([id]) => id === area)?.[1] ?? area;

export type Filters = {
  areas: string[];
  server: string;
  actor: string;
  q: string;
  /** Hours back from now, or "" with from and to. */
  hours: string;
  /** A workspace's id: only the areas that belong to it. */
  workspace: string;
};
export const noFilters: Filters = {
  areas: [],
  server: "",
  actor: "",
  q: "",
  hours: "24",
  workspace: "",
};
export const spans: [string, string][] = [
  ["1", "Last Hour"],
  ["6", "Last 6 Hours"],
  ["24", "Last 24 Hours"],
  ["168", "Last 7 Days"],
  ["720", "Last 30 Days"],
  ["2160", "Last 90 Days"],
];

export function filtersFrom(hash: string): Filters {
  const q = new URLSearchParams(hash.split("?")[1] ?? "");
  const hours = q.get("hours") ?? "",
    named = areaIds[areaOfHash(hash)!] ?? "",
    // A workspace no area belongs to has nothing to narrow to.
    workspace = areasIn(named).length ? named : "";
  return {
    areas: (q.get("areas") ?? "")
      .split(",")
      .filter((a) => areasIn(workspace).some(([id]) => id === a)),
    server: q.get("server") ?? "",
    actor: q.get("actor") ?? "",
    q: q.get("q") ?? "",
    hours: spans.some(([h]) => h === hours) ? hours : noFilters.hours,
    workspace,
  };
}

function params(f: Filters) {
  const q = new URLSearchParams();
  if (f.areas.length) q.set("areas", f.areas.join(","));
  if (f.server) q.set("server", f.server);
  if (f.actor.trim()) q.set("actor", f.actor.trim());
  if (f.q.trim()) q.set("q", f.q.trim());
  return q;
}

/** changesHref is the page's own link for its filters. */
export function changesHref(f: Partial<Filters> = {}) {
  const all = { ...noFilters, ...f };
  const q = params(all);
  if (all.hours !== noFilters.hours) q.set("hours", all.hours);
  if (all.workspace) q.set("workspace", all.workspace);
  const s = q.toString();
  return "#Recent%20changes" + (s ? "?" + s : "");
}

export const narrowed = (f: Filters) => params(f).toString() !== "";

/** timelinePath is one read of the timeline: the newest page, or the one
 * before a page's next. */
export function timelinePath(f: Filters, now: number, before = "") {
  const q = params(f);
  if (f.workspace && !f.areas.length)
    q.set(
      "areas",
      areasIn(f.workspace)
        .map(([id]) => id)
        .join(","),
    );
  q.set("from", new Date(now - Number(f.hours) * 3600_000).toISOString());
  if (before) q.set("before", before);
  return "/changes/timeline?" + q;
}

/** joinPages adds an earlier page; its from and hidden count add up. */
export const joinPages = (a: ChangePage, b: ChangePage): ChangePage => ({
  ...b,
  to: a.to,
  hidden: a.hidden + b.hidden,
  changes: [
    ...a.changes,
    ...b.changes.filter((x) => !a.changes.some((y) => y.id === x.id)),
  ],
});

export const relatedPath = (objects: string[], at: string, minutes = 0) => {
  const q = new URLSearchParams();
  for (const o of objects.slice(0, 20)) q.append("object", o);
  if (at) q.set("at", at);
  if (minutes) q.set("minutes", String(minutes));
  return "/changes/related?" + q;
};

/** alertObject is what an alert is about, or "" when the service map has
 * no such thing. */
export function alertObject(a: {
  type: string;
  environmentId?: string;
  resourceKind?: string;
  resourceId?: string;
}) {
  if (a.type === "incident") return "";
  if (!a.resourceKind || a.resourceKind === "environment")
    return a.environmentId ? "server:" + a.environmentId : "";
  if (a.resourceKind === "monitor") return "uptime-monitor:" + a.resourceId;
  return ["server", "stack", "container", "uptime-monitor"].includes(
    a.resourceKind,
  ) && a.resourceId
    ? `${a.resourceKind}:${a.resourceId}`
    : "";
}

/** incidentObjects are what an incident affects. */
export const incidentObjects = (
  resources: { kind: string; id: string; assetId?: string }[],
) => [
  ...new Set(
    resources
      .map((r) =>
        r.assetId
          ? "asset:" + r.assetId
          : r.kind === "environment"
            ? "server:" + r.id
            : r.kind === "monitor"
              ? "uptime-monitor:" + r.id
              : `${r.kind}:${r.id}`,
      )
      .filter((o) => !o.endsWith(":")),
  ),
];

/** objectHref is the page of something a change touched, if it has one. */
export function objectHref(o: ChangeObject): string | undefined {
  if (o.kind === "server")
    return detailHash({
      kind: "server",
      environment: o.id,
      tab: "overview",
    });
  if (o.kind === "stack")
    return detailHash({ kind: "stack", stack: o.id, tab: "overview" });
  if (o.kind === "asset") return assetHash(o.id);
  const cut = o.id.indexOf("/");
  if (o.kind === "container" && cut > 0)
    return detailHash({
      kind: "container",
      environment: o.id.slice(0, cut),
      container: o.id.slice(cut + 1),
      tab: "overview",
    });
  return undefined;
}

export const states: Record<string, [Tone, string]> = {
  succeeded: ["good", "Succeeded"],
  failed: ["bad", "Failed"],
  running: ["warn", "Running"],
};
