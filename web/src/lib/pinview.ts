// Pin This View (docs/QUICK-ACCESS.md): saves the link of what is open now
// (an Explore query, a dashboard, one resource, a filtered list) as a
// Quick Access entry of kind view, with a label the person can edit. Only
// pages that keep what they show in their own link (#…) get it, so a pin
// is always the link the person already has; nothing else is stored.
//
// The pages, by their links:
//   #observe/explore?queries=…        Explore with at least one query
//   #observe/profiles?…               Profiles with a profile chosen
//   #observe/rules?uid=…              one alert rule
//   #dashboard/<slug>                 a saved dashboard
//   #server/<environment>[/<tab>]     one server (Environments)
//   #stack/<stack>[/<tab>]            one Compose stack
//   #container/<environment>/<name>   one container
//   #ssh/<server>[/<tab>]             one SSH server
//   #workload/… and #pod/…            one Kubernetes workload or pod
//   #inventory/asset/<id>             one inventory asset
//   #monitor/<id>                     one uptime monitor
//   #incident/<number>                one incident
//   #runbook/<id>                     one Runbook
//   #page/<id>                        one status page
//   #Compose%20stacks?…               the Compose stacks list, filtered (a
//                                     Stack open beside it is starred itself)
//   #Executions?…                     an execution or log line chosen
//   #work/<KEY>                       one Work issue
//   #work-project/<KEY>/<tab>?…       one tab of a Work project
//   #Work%20filters?filter=… or ?wql=…, #Work%20dashboards?dashboard=…
//                                     Work filters and dashboards
// Other pages either keep their state out of the link (the Inventory and
// Containers lists keep filters in the page; Flows, Apps and Scripts open
// an item once from ?flow=, ?app= or ?script= and then drop it), or have
// their own way to keep it (Search has Saved Searches, Settings and the
// Wiki their own links), so they show only the star.
import { safeHref } from "./quickaccess";
import { pageSection } from "./sections";
import { workRoute, workTabs } from "./workroute";
import { detailParents, pageTitle, type Page } from "./workspaces";

export type PinCandidate = {
  /** The page the view belongs to; its workspace groups the entry. */
  page: Page;
  pageKey: string;
  /** The link to keep: the address's fragment as it is now. */
  href: string;
  /** A suggested label, which the person can change. */
  label: string;
};

/** What the page shows that a label can use: the resource's name (from
 * the window title) and the page's heading. */
export type PinNames = { detailName?: string; heading?: string };

const maxLabel = 80;

const clip = (s: string) => {
  const t = s.replace(/\s+/g, " ").trim();
  return t.length > maxLabel ? t.slice(0, maxLabel - 1).trimEnd() + "…" : t;
};

const decode = (s: string) => {
  try {
    return decodeURIComponent(s);
  } catch {
    return s;
  }
};

// The pages whose list keeps its filters in the link, by the link's name.
const filteredLists: Partial<Record<string, Page>> = {
  "Compose stacks": "Compose stacks",
  Executions: "Executions",
  "Work filters": "Work filters",
  "Work dashboards": "Work dashboards",
  "Work plans": "Work plans",
  "Work goals": "Work goals",
  "Work automation": "Work automation",
};

// One resource's page, by the first part of its link.
const resourcePages: Record<string, Page> = {
  server: detailParents.server,
  stack: detailParents.stack,
  container: detailParents.container,
  ssh: detailParents.ssh,
  workload: detailParents.workload,
  pod: detailParents.pod,
  dashboard: "Dashboard",
  monitor: "Monitors",
  incident: "Incidents",
  runbook: "Runbooks",
  page: "Status pages",
  work: "Issues",
};

// The resource a resource link names, for a label: the container's name,
// not its environment, and the workload's or pod's own name.
function resourceName(kind: string, parts: string[]): string {
  if (kind === "container") return parts[2] ?? "";
  if (kind === "workload") return parts[4] ?? "";
  if (kind === "pod") return parts[3] ?? "";
  return parts[1] ?? "";
}

// The first query's text in an Explore link, for its label.
function exploreQuery(params: URLSearchParams): string | null {
  const raw = params.get("queries");
  if (!raw) return null;
  try {
    const qs = JSON.parse(raw) as Record<string, unknown>[];
    if (!Array.isArray(qs) || qs.length === 0) return null;
    for (const q of qs)
      for (const k of ["expr", "query", "search", "q", "label"]) {
        const v = q?.[k];
        if (typeof v === "string" && v.trim()) return v;
      }
    // Explore opens with an empty query: nothing to pin yet.
    return null;
  } catch {
    return null;
  }
}

/** pinCandidate says what Pin This View would keep for the address's
 * fragment, or null when the open page has nothing to pin: it keeps its
 * state out of its link, or shows no particular view right now. */
export function pinCandidate(
  hash: string,
  names: PinNames = {},
): PinCandidate | null {
  if (!hash.startsWith("#") || !safeHref(hash)) return null;
  const [path, query = ""] = hash.slice(1).split("?");
  const params = new URLSearchParams(query);
  const parts = path.split("/").map(decode);
  const make = (page: Page, label: string): PinCandidate | null => {
    const pageKey = pageSection(page);
    return pageKey
      ? { page, pageKey, href: hash, label: clip(label) || pageTitle(page) }
      : null;
  };
  const named = (page: Page, fallback: string) =>
    names.heading && names.heading !== pageTitle(page)
      ? `${pageTitle(page)}: ${names.heading}`
      : `${pageTitle(page)}: ${fallback}`;
  if (parts[0] === "observe") {
    if (parts[1] === "explore") {
      const q = exploreQuery(params);
      if (q === null) return null;
      return make("Explore", `Explore: ${q}`);
    }
    if (parts[1] === "profiles" && query)
      return make("Profiles", named("Profiles", "Saved View"));
    if (parts[1] === "rules" && params.get("uid"))
      return make("Alert rules", named("Alert rules", params.get("uid")!));
    return null;
  }
  if (parts[0] === "inventory" && parts[1] === "asset" && parts[2])
    return make("Inventory", names.detailName || names.heading || parts[2]);
  const project = workRoute(hash);
  if (project) {
    const tab = workTabs.find((t) => t.id === project.tab)!;
    return make(tab.page, `${names.heading || project.key}: ${tab.label}`);
  }
  const resource = resourcePages[parts[0]];
  if (resource && parts[1]) {
    const name = resourceName(parts[0], parts);
    if (!name) return null;
    if (parts[0] === "dashboard")
      return make(resource, names.heading || name.replace(/[-_]+/g, " "));
    // The window's title names the resource (a server's name, not its id).
    return make(resource, names.detailName || names.heading || name);
  }
  if (parts[0] === "Compose stacks" && params.has("stack")) {
    const rest = query.split("&").filter((p) => !p.startsWith("stack="));
    return pinCandidate(
      "#" + path + (rest.length ? "?" + rest.join("&") : ""),
      names,
    );
  }
  const list = filteredLists[parts[0]];
  if (list && parts.length === 1 && query && [...params.keys()].length > 0)
    return make(list, `${pageTitle(list)} (Filtered)`);
  return null;
}
