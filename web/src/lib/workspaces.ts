export const workspaceAreas = [
  "Dashboard",
  "Overview",
  "Infrastructure",
  "Automation",
  "Backup & recovery",
  "Security & access",
  "Integrations",
  "Websites",
  "Web views",
  "Status",
  "Observe",
] as const;
export type WorkspaceArea = (typeof workspaceAreas)[number];
export const pageAreas = {
  Dashboard: "Dashboard",
  "Manage dashboards": "Dashboard",
  Overview: "Overview",
  Resources: "Overview",
  Activity: "Overview",
  "Service logs": "Overview",
  Alerts: "Overview",
  Environments: "Infrastructure",
  Fleets: "Infrastructure",
  "App templates": "Infrastructure",
  Kubernetes: "Infrastructure",
  "Docker Swarm": "Infrastructure",
  Servers: "Infrastructure",
  Hosts: "Infrastructure",
  Proxmox: "Infrastructure",
  Monitoring: "Infrastructure",
  Containers: "Infrastructure",
  Images: "Infrastructure",
  Networks: "Infrastructure",
  Volumes: "Infrastructure",
  "Image updates": "Infrastructure",
  "Azure containers": "Infrastructure",
  "Compose stacks": "Infrastructure",
  Terminals: "Infrastructure",
  Executions: "Automation",
  Checkouts: "Automation",
  "Image builds": "Automation",
  Builders: "Automation",
  "Resource syncs": "Automation",
  "GitOps automation": "Automation",
  Procedures: "Automation",
  Actions: "Automation",
  Flows: "Automation",
  Apps: "Automation",
  Connections: "Automation",
  Storage: "Automation",
  "Data tables": "Automation",
  Pipelines: "Automation",
  Dependencies: "Automation",
  Schedules: "Automation",
  Approvals: "Automation",
  "HTTP routes": "Automation",
  Triggers: "Automation",
  Workers: "Automation",
  Versions: "Automation",
  "Changes & promotion": "Automation",
  "Delivery settings": "Automation",
  "Workspace home": "Automation",
  Folders: "Automation",
  Trash: "Automation",
  "Workspace settings": "Automation",
  Backups: "Backup & recovery",
  Security: "Security & access",
  Vulnerabilities: "Security & access",
  "Identity & access": "Security & access",
  Marketplace: "Integrations",
  // An installed plugin's page: #plugin/<id>/<tab>.
  Plugin: "Integrations",
  API: "Integrations",
  Registries: "Integrations",
  "Git repositories": "Integrations",
  "Git webhooks": "Integrations",
  "Shared configuration": "Integrations",
  Import: "Integrations",
  Sites: "Websites",
  Content: "Websites",
  Assets: "Websites",
  Code: "Websites",
  Preview: "Websites",
  "Onboarding report": "Websites",
  Changes: "Websites",
  Releases: "Websites",
  Boards: "Web views",
  "Web apps": "Web views",
  "Embed policy": "Web views",
  "Status overview": "Status",
  Monitors: "Status",
  "Status pages": "Status",
  Incidents: "Status",
  Maintenance: "Status",
  "Docker sockets": "Status",
  "Vantage points": "Status",
  "Status settings": "Status",
  "Uptime import": "Status",
  Explore: "Observe",
  "Metrics browser": "Observe",
  "Logs browser": "Observe",
  Traces: "Observe",
  "Alert rules": "Observe",
  Silences: "Observe",
  SLOs: "Observe",
  "Data sources": "Observe",
  Ingestion: "Observe",
  "Telemetry storage": "Observe",
  Correlations: "Observe",
  Snapshots: "Observe",
} satisfies Record<string, WorkspaceArea>;
export type Page = keyof typeof pageAreas | "Settings";

// Observe pages have their own links, #observe/<slug>, which may carry the
// page's state after "?" (Explore keeps its queries there).
export const observeSlugs: Record<string, Page> = {
  explore: "Explore",
  metrics: "Metrics browser",
  logs: "Logs browser",
  traces: "Traces",
  rules: "Alert rules",
  silences: "Silences",
  slos: "SLOs",
  datasources: "Data sources",
  ingestion: "Ingestion",
  storage: "Telemetry storage",
  correlations: "Correlations",
  snapshots: "Snapshots",
  snapshot: "Snapshots",
};

// pageHash is the link of a page: #observe/<slug> for Observe pages.
export function pageHash(p: Page) {
  const slug = Object.keys(observeSlugs).find(
    (s) => observeSlugs[s] === p && s !== "snapshot",
  );
  return slug ? "#observe/" + slug : "#" + encodeURIComponent(p);
}
/** A provider link's outcome (?auth=linked or link-…), shown on Account &
 * security. */
export function isLinkOutcome(auth: string | null) {
  return auth === "linked" || !!auth?.startsWith("link-");
}

/** Removes a provider callback's ?auth= and &provider= from the address,
 * keeping the page. */
export function clearAuthOutcome() {
  const q = new URLSearchParams(location.search);
  if (!q.has("auth")) return;
  q.delete("auth");
  q.delete("provider");
  const rest = q.toString();
  history.replaceState(
    null,
    "",
    location.pathname + (rest ? "?" + rest : "") + location.hash,
  );
}

export function pageFromLocation(): Page {
  if (isLinkOutcome(new URLSearchParams(location.search).get("auth")))
    return "Security";
  if (location.hash.startsWith("#plugin/")) return "Plugin";
  // A dashboard's link: #dashboard/<slug>.
  if (location.hash.startsWith("#dashboard/")) return "Dashboard";
  // A monitor's page opens over the Monitors list.
  if (location.hash.startsWith("#monitor/")) return "Monitors";
  // A status page's editor opens over the Status pages list.
  if (location.hash.startsWith("#page/")) return "Status pages";
  if (location.hash.startsWith("#observe/")) {
    const slug = location.hash.slice("#observe/".length).split(/[/?]/)[0];
    return observeSlugs[slug] ?? "Explore";
  }
  try {
    // A page may keep its own state after "?", as Executions keeps filters.
    const value = decodeURIComponent(location.hash.slice(1).split("?")[0]);
    // Proxmox Backup Server moved to a plugin; Backups says where it went.
    if (value === "Proxmox Backup Server") return "Backups";
    if (value === "Settings" || Object.hasOwn(pageAreas, value))
      return value as Page;
  } catch {
    /* Invalid fragments fall back to Overview. */
  }
  return "Overview";
}

// pluginFromLocation reads an installed plugin's page link,
// #plugin/<id>/<tab>, optionally ?detail=<row key> to open one row's
// detail (plugin API 5).
export function pluginFromLocation(): {
  id: string;
  tab: string;
  detail?: string;
} | null {
  if (!location.hash.startsWith("#plugin/")) return null;
  try {
    const [path, search = ""] = location.hash.slice(1).split("?");
    const [, id, tab] = path.split("/").map(decodeURIComponent);
    const detail = new URLSearchParams(search).get("detail") ?? undefined;
    return id ? { id, tab: tab ?? "", ...(detail ? { detail } : {}) } : null;
  } catch {
    return null;
  }
}

export const pluginHash = (id: string, tab = "") =>
  "#plugin/" +
  encodeURIComponent(id) +
  (tab ? "/" + encodeURIComponent(tab) : "");

// Resource pages have their own links: #server/<environment>/<tab>,
// #stack/<stack>/<tab> and #container/<environment>/<name>/<tab>. Their list
// page stays open underneath, so Back returns to it as it was.
export type Detail =
  | { kind: "server"; environment: string; tab: string }
  | { kind: "stack"; stack: string; tab: string }
  | { kind: "container"; environment: string; container: string; tab: string }
  | {
      kind: "workload";
      environment: string;
      namespace: string;
      workloadKind: string;
      name: string;
      tab: string;
    }
  | {
      kind: "pod";
      environment: string;
      namespace: string;
      pod: string;
      tab: string;
    };

export const detailParents: Record<Detail["kind"], Page> = {
  server: "Environments",
  stack: "Compose stacks",
  container: "Containers",
  workload: "Kubernetes",
  pod: "Kubernetes",
};

export function detailFromLocation(): Detail | null {
  let parts: string[];
  try {
    parts = location.hash.slice(1).split("/").map(decodeURIComponent);
  } catch {
    return null;
  }
  const [kind, a, b, c] = parts;
  if (kind === "server" && a)
    return { kind, environment: a, tab: b || "overview" };
  if (kind === "stack" && a) return { kind, stack: a, tab: b || "overview" };
  if (kind === "container" && a && b)
    return { kind, environment: a, container: b, tab: c || "overview" };
  if (kind === "workload" && a && b && c && parts[4])
    return {
      kind,
      environment: a,
      namespace: b,
      workloadKind: c,
      name: parts[4],
      tab: parts[5] || "overview",
    };
  if (kind === "pod" && a && b && c)
    return {
      kind,
      environment: a,
      namespace: b,
      pod: c,
      tab: parts[4] || "overview",
    };
  return null;
}

export function detailHash(d: Detail) {
  const parts =
    d.kind === "server"
      ? [d.kind, d.environment, d.tab]
      : d.kind === "stack"
        ? [d.kind, d.stack, d.tab]
        : d.kind === "container"
          ? [d.kind, d.environment, d.container, d.tab]
          : d.kind === "workload"
            ? [
                d.kind,
                d.environment,
                d.namespace,
                d.workloadKind,
                d.name,
                d.tab,
              ]
            : [d.kind, d.environment, d.namespace, d.pod, d.tab];
  return "#" + parts.map(encodeURIComponent).join("/");
}
