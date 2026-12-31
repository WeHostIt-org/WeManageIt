// The edition Core runs (docs/EDITIONS.md): the full WeManageIt, or one of
// its standalone apps, which serve only some of its modules. Core names it
// before sign-in, in GET /api/auth/status; the shell reads it once, keeps
// it here, and trims what it shows to what the edition serves.
import { useSyncExternalStore } from "react";
import type { Page } from "./workspaces";

export type Edition = {
  /** The edition's ID: full, status, observe, vulnerabilities or backup. */
  id: string;
  /** The name it is shown under, such as WeMonitorIt. */
  product: string;
  /** The product family, WeManageIt for every edition. */
  family: string;
  /** The module IDs it serves; null for the full edition, which serves
   * every module. */
  modules: string[] | null;
};

export const fullEdition: Edition = {
  id: "full",
  product: "WeManageIt",
  family: "WeManageIt",
  modules: null,
};

/** What GET /api/auth/status says about the edition. */
export type EditionStatus = {
  edition?: string;
  product?: string;
  family?: string;
  modules?: string[];
};

/** editionFromStatus reads the edition from /api/auth/status. A Core that
 * names no edition, or the full one, is the full WeManageIt. */
export function editionFromStatus(s: EditionStatus | null | undefined) {
  if (!s?.edition || s.edition === "full" || !Array.isArray(s.modules))
    return fullEdition;
  return {
    id: s.edition,
    product: s.product || fullEdition.product,
    family: s.family || fullEdition.family,
    modules: [...s.modules],
  } satisfies Edition;
}

/** isStandalone reports whether the edition is one of the standalone apps. */
export const isStandalone = (e: Edition) => e.modules !== null;

/** serves reports whether the edition serves a module. */
export const serves = (e: Edition, module: string) =>
  e.modules === null || e.modules.includes(module);

// The module each page needs: a page shows only in editions that serve it.
// null marks a page that only makes sense in the full WeManageIt: Overview
// sums up everything WeManageIt manages, so a standalone app opens on its
// own home page instead (editionHome).
export const pageModules: Record<Exclude<Page, "Settings">, string | null> = {
  Dashboard: "dashboards",
  "Manage dashboards": "dashboards",
  Overview: null,
  Start: "startpage",
  Welcome: "settings",
  Search: "search",
  Resources: "inventory",
  Activity: "audit",
  "Service logs": "servicelogs",
  Alerts: "alerts",
  Cost: "costs",
  "Right-sizing": "rightsizing",
  "Infrastructure overview": "monitoring",
  Inventory: "inventory",
  "Network inventory": "ipam",
  Devices: "devices",
  "Service map": "inventory",
  Hardware: "inventory",
  Readiness: "readiness",
  Environments: "environments",
  Fleets: "fleets",
  "App catalog": "appcatalog",
  "App templates": "templates",
  Kubernetes: "kubernetes",
  "Docker Swarm": "swarm",
  Servers: "agents",
  Hosts: "hosts",
  Proxmox: "proxmox",
  Cloud: "cloud",
  Databases: "databases",
  Monitoring: "monitoring",
  Containers: "containers",
  Images: "containers",
  Networks: "containers",
  Volumes: "containers",
  "Image updates": "updates",
  "Update proposals": "updatebot",
  "Azure containers": "aci",
  "Compose stacks": "stacks",
  Terminals: "terminals",
  Executions: "jobs",
  Checkouts: "checkouts",
  "Image builds": "builds",
  "Build runners": "builders",
  "Resource syncs": "gitops",
  "GitOps automation": "automation",
  Procedures: "procedures",
  Runbooks: "runbooks",
  "Change calendar": "changes",
  "CI pipelines": "cipipelines",
  "Delivery metrics": "deliverymetrics",
  "Recent changes": "changes",
  Actions: "actions",
  Flows: "flows",
  Apps: "apps",
  Connections: "connresources",
  "AI Sessions": "flows",
  "Agent Library": "flows",
  "Component Catalog": "components",
  Storage: "storage",
  "Data tables": "datatables",
  // Artificial Intelligence (docs/AI.md).
  "AI overview": "ai",
  "My AI": "ai",
  "Connect a client": "ai",
  "AI tools and access": "ai",
  "AI assistant": "ai",
  "AI memory": "ai",
  "AI providers": "ai",
  "AI policy": "ai",
  "AI permissions": "ai",
  "AI usage": "ai",
  "AI evaluations": "flows",
  "AI local models": "ai",
  "AI knowledge": "ai",
  // Infrastructure as code (docs/IAC.md): the full app only.
  "IaC overview": "iac",
  "IaC projects": "iac",
  "IaC runs": "iac",
  "IaC drift": "iac",
  "IaC resources": "iac",
  "IaC policies": "iac",
  "IaC runners": "iac",
  // Work (docs/WORK.md): the full app only.
  "Your work": "work",
  "Work projects": "work",
  Issues: "work",
  "Work boards": "work",
  Backlog: "work",
  "Work reports": "work",
  "Work forms": "work",
  "Work development": "work",
  "Work filters": "work",
  "Work dashboards": "work",
  "Work queues": "work",
  "Work timeline": "work",
  "Work plans": "work",
  "Work calendar": "work",
  "Work goals": "work",
  "Work teams": "work",
  "Work summary": "work",
  "Work project settings": "work",
  "Work automation": "work",
  "Work settings": "work",
  Pipelines: "pipelines",
  Dependencies: "actions",
  Schedules: "schedules",
  Approvals: "approvals",
  "HTTP routes": "routes",
  Triggers: "triggers",
  Workers: "workers",
  Versions: "delivery",
  "Changes & promotion": "delivery",
  "Delivery settings": "delivery",
  "Workspace home": "workspaces",
  Folders: "workspaces",
  Trash: "workspaces",
  "Workspace settings": "workspaces",
  Backups: "backups",
  "Proxmox Backup Server": "recovery",
  Recovery: "recovery",
  "Recovery objectives": "recovery",
  "Recovery plans": "recovery",
  "Recovery runs": "recovery",
  "Recovery drills": "recovery",
  "Recovery reports": "recovery",
  Security: "auth",
  Vulnerabilities: "vulnerabilities",
  Software: "software",
  "Supply chain": "supplychain",
  Compliance: "compliance",
  "Deploy Policies": "compliance",
  Fail2ban: "fail2ban",
  Tenants: "tenancy",
  "Kill Switches": null,
  Firewall: "firewall",
  Detections: "secanalytics",
  "File Integrity": "secanalytics",
  Cases: "secanalytics",
  Assessments: "secanalytics",
  Hunt: "secanalytics",
  Secrets: "secrets",
  "Secret Scanning": "secanalytics",
  "Security Reports": "secanalytics",
  CrowdSec: "crowdsec",
  "Intrusion protection": "crowdsec",
  "Identity & access": "auth",
  Marketplace: "plugins",
  Plugin: "plugins",
  API: "api",
  Registries: "registries",
  "Git repositories": "git",
  "Git webhooks": "webhooks",
  "Shared configuration": "stacks",
  Import: "imports",
  Sites: "websites",
  Content: "websites",
  Assets: "websites",
  Code: "websites",
  Preview: "websites",
  "Onboarding report": "websites",
  Changes: "websites",
  Releases: "websites",
  Shares: "fileshare",
  "Share Users": "fileshare",
  Protocols: "fileshare",
  "File Connections": "fileshare",
  Boards: "webviews",
  Spaces: "docs",
  "Docs search": "docs",
  "Docs trash": "docs",
  "Docs settings": "docs",
  "Web apps": "webviews",
  "Embed policy": "webviews",
  "Status overview": "uptime",
  Monitors: "uptime",
  "Status pages": "uptime",
  "Status page incidents": "uptime",
  Maintenance: "uptime",
  "Docker sockets": "uptime",
  "Vantage points": "uptime",
  "Status settings": "uptime",
  "Uptime import": "uptime",
  "Incidents overview": "incidents",
  Incidents: "incidents",
  "On-call": "incidents",
  "Escalation policies": "incidents",
  "Incident rules": "incidents",
  "Inbound integrations": "incidents",
  "Incident reports": "incidents",
  "My on-call": "incidents",
  "Incident settings": "incidents",
  "Notifications overview": "notify",
  "Notification events": "notify",
  Sources: "notify",
  Routes: "notify",
  "Event types": "notify",
  Templates: "notify",
  "My notifications": "notify",
  Channels: "alerts",
  ChatOps: "chatops",
  Subscribers: "notify",
  Deliveries: "alerts",
  "Notification add-ons": "notify",
  "Notification settings": "notify",
  Explore: "observability",
  "Metrics browser": "observability",
  "Logs browser": "observability",
  Traces: "observability",
  // Profiles are kept by the Pyroscope add-on: only with Core add-ons.
  Profiles: "addons",
  "Query Library": "observability",
  "Alert rules": "observability",
  Silences: "observability",
  "Notification policies": "observability",
  SLOs: "observability",
  "Network quality": "netquality",
  Errors: "errortracking",
  "Web analytics": "webanalytics",
  "Business companies": "business",
  "Business requests": "business",
  "Business servers": "business",
  "Business incidents": "business",
  "Business deals": "business",
  "Business follow-ups": "business",
  "Business playbooks": "business",
  "Business reports": "business",
  "Business directory": "business",
  "Business contracts": "business",
  "Business quotes": "business",
  "Business service catalogue": "business",
  "Business purchasing": "business",
  "Business stock": "business",
  "Business expenses": "business",
  "Business invoices": "business",
  "Business margin": "business",
  "Business budgets": "business",
  "Business my page": "business",
  "Business leave": "business",
  "Business joining and leaving": "business",
  "Business time sheets": "business",
  "Business equipment": "business",
  "Business policies and news": "business",
  "Business personal data": "business",
  "Advertising overview": "advertising",
  "Advertising campaigns": "advertising",
  "Advertising create": "advertising",
  "Advertising library": "advertising",
  "Advertising research": "advertising",
  "Advertising brands": "advertising",
  "Advertising queue": "advertising",
  "Advertising reports": "advertising",
  "Advertising insights": "advertising",
  "Advertising rules": "advertising",
  "Advertising connections": "advertising",
  "Data sources": "observability",
  Ingestion: "observability",
  "Telemetry storage": "observability",
  Correlations: "observability",
  Snapshots: "observability",
  "Grafana migration": "observability",
  "Remote connections": "remote",
  "Remote sessions": "remote",
  "Session recordings": "remote",
  "Access requests": "remote",
  "Access policies": "remote",
  "Access reviews": "remote",
};

/** pageServed reports whether the edition shows a page. Settings shows in
 * every edition (its categories and cards are trimmed in turn). */
export function pageServed(e: Edition, page: Page | string) {
  if (e.modules === null || page === "Settings") return true;
  if (!Object.hasOwn(pageModules, page)) return false;
  const m = pageModules[page as Exclude<Page, "Settings">];
  return m !== null && serves(e, m);
}

// The module each resource page (lib/workspaces Detail) needs.
const detailModules: Record<string, string> = {
  server: "environments",
  ssh: "files",
  stack: "stacks",
  container: "containers",
  workload: "kubernetes",
  pod: "kubernetes",
};

/** detailServed reports whether the edition opens a resource page of a
 * kind (a Server, stack, container, workload, pod or SSH Server). */
export const detailServed = (e: Edition, kind: string) =>
  e.modules === null ||
  (!!detailModules[kind] && serves(e, detailModules[kind]));

// The module each tab of a Server's page needs; the overview shows in
// every edition.
const serverTabModules: Record<string, string> = {
  containers: "containers",
  statistics: "containers",
  networks: "containers",
  volumes: "containers",
  images: "containers",
  software: "software",
  host: "hosts",
  observe: "observability",
  fail2ban: "fail2ban",
  crowdsec: "crowdsec",
  cost: "costs",
};

/** serverTabServed reports whether a Server's page shows a tab in the
 * edition: WeMonitorIt keeps only the overview. */
export const serverTabServed = (e: Edition, tab: string) =>
  !serverTabModules[tab] || serves(e, serverTabModules[tab]);

/** backupServers reports whether the Servers list, a Server's page and the
 * onboarding key dialogs take WeRecoverIt's reduced, backup-first form
 * (docs/WERECOVERIT.md): each Server's backups instead of its containers
 * and metrics. Every other edition, the full one included, keeps the
 * usual form. */
export const backupServers = (e: Edition) => e.id === "backup";

// The module each Procedure step needs (procedures/edition.go in Core);
// plugin steps need plugins.
const procedureStepModules: Record<string, string> = {
  "git.sync": "git",
  "git.deploy": "git",
  "compose.validate": "stacks",
  "compose.deploy": "stacks",
  "compose.start": "stacks",
  "compose.stop": "stacks",
  "compose.down": "stacks",
  "image.pull": "containers",
  "image.updates": "updates",
  "vulnerability.scan": "vulnerabilities",
  "checkout.pull": "checkouts",
  "checkout.run": "checkouts",
  "build.run": "builds",
  "database.backup": "backups",
  "backup.run": "backuppolicies",
  "backup.restoretest": "backuppolicies",
  "backup.verify": "backuppolicies",
  "backup.replicate": "backuppolicies",
  "action.run": "actions",
};

/** procedureStepServed reports whether the edition runs a Procedure step:
 * WeRecoverIt runs the backup steps and Core's database backup. */
export function procedureStepServed(e: Edition, action: string) {
  const m = action.startsWith("plugin:")
    ? "plugins"
    : procedureStepModules[action];
  return e.modules === null || (!!m && serves(e, m));
}

/** backupGateServed reports whether anything in the edition consults the
 * backup gate before updates: image updates, vulnerability fixes, or host
 * and Proxmox package updates. WeRecoverIt has none of them. */
export const backupGateServed = (e: Edition) =>
  ["updates", "vulnerabilities", "hosts", "proxmox"].some((m) => serves(e, m));

/** editionPages keeps the entries of a list of pages (the sidebar's, for
 * one) that the edition shows, in their order. */
export function editionPages<T extends readonly [Page, ...unknown[]]>(
  e: Edition,
  entries: T[],
): T[] {
  return e.modules === null
    ? entries
    : entries.filter(([p]) => pageServed(e, p));
}

/** settingsViewer is who looks at Settings (lib/settings-catalog), in this
 * edition: a standalone app leaves out the cards and links of modules it
 * does not run, and adds About. */
export function settingsViewer(e: Edition, admin: boolean) {
  return e.modules === null
    ? { admin }
    : {
        admin,
        standalone: true,
        serves: (m: string) => serves(e, m),
        pageShown: (p: string) => pageServed(e, p),
      };
}

// Each standalone app's home: the first of these it shows the person.
const homes: Record<string, Page[]> = {
  status: ["Monitors"],
  observe: ["Dashboard", "Explore"],
  vulnerabilities: ["Vulnerabilities", "Software"],
  backup: ["Backups", "Servers"],
};

/** editionHome is where the edition opens, and where it sends someone
 * whose page is not shown: Overview in the full WeManageIt, the app's own
 * main page in a standalone app (the first of its pages the person may
 * open; isAdminPage says which need an administrator). */
export function editionHome(
  e: Edition,
  admin: boolean,
  isAdminPage: (p: Page) => boolean = () => false,
): Page {
  if (pageServed(e, "Overview")) return "Overview";
  const ok = (p: Page) => pageServed(e, p) && (admin || !isAdminPage(p));
  return (homes[e.id] ?? []).find(ok) ?? "My notifications";
}

/** productName is the name to show for the app. A page opened by its own link
 * (an approval, a form) does not ask for the status, so a browser new to a
 * standalone app only knows its name from the page's head, where Core wrote
 * it (internal/server/icons.go). */
export function productName(e: Edition): string {
  if (isStandalone(e)) return e.product;
  const meta = globalThis.document?.querySelector?.(
    'meta[name="apple-mobile-web-app-title"]',
  );
  return meta?.getAttribute("content") || e.product;
}

// What each standalone app runs, for the About card: "This app runs the
// <what> of WeManageIt on their own."
const runs: Record<string, string> = {
  status: "uptime monitors, status pages and vantage points",
  observe: "metrics, logs, traces and dashboards",
  vulnerabilities: "vulnerability and software features",
  backup: "backup policies, repositories and restores",
};

/** editionRuns names what a standalone app runs, in a sentence. */
export const editionRuns = (e: Edition) =>
  runs[e.id] ? "the " + runs[e.id] : "some of the features";

// The edition this browser last saw, so the loading screen and sign-in
// already show the app's own name before Core answers.
const storageKey = "wmi.edition";
function remembered(): Edition {
  try {
    const raw = globalThis.localStorage?.getItem(storageKey);
    return raw ? editionFromStatus(JSON.parse(raw)) : fullEdition;
  } catch {
    return fullEdition;
  }
}

let current: Edition = remembered();
const listeners = new Set<() => void>();

/** setEdition records the edition Core runs; the shell re-renders. */
export function setEdition(e: Edition) {
  current = e;
  try {
    if (e.modules === null) globalThis.localStorage?.removeItem(storageKey);
    else
      globalThis.localStorage?.setItem(
        storageKey,
        JSON.stringify({
          edition: e.id,
          product: e.product,
          family: e.family,
          modules: e.modules,
        }),
      );
  } catch {
    /* Remembering it only saves a moment on the next visit. */
  }
  listeners.forEach((l) => l());
}

/** currentEdition is the edition as last set. */
export const currentEdition = () => current;

const subscribe = (l: () => void) => {
  listeners.add(l);
  return () => void listeners.delete(l);
};

/** useEdition is the edition Core runs, for components. */
export function useEdition(): Edition {
  return useSyncExternalStore(subscribe, currentEdition, currentEdition);
}
