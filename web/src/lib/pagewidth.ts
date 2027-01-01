// How wide each page may grow (DESIGN.md, Page Width). This is the one place
// a page says so; App puts the class on the page container (.main-shell's
// data-width) and evolution.css turns it into a width:
//
//   bounded  a reading width: overviews, cards, settings, forms, documents
//   wide     a larger cap: dense tables scanned across many columns
//   full     the whole window, with a working pane that fills its height
//            (lib/workpane.ts): editors, logs, terminals, queries, boards
//
// A page that opens an editor or a console over its list names that view in
// viewWidths and draws <OpenView> beside it while it shows.
import {
  createContext,
  useContext,
  useLayoutEffect,
  useSyncExternalStore,
} from "react";
import type { Detail, Page } from "./workspaces";

export type PageWidth = "bounded" | "wide" | "full";

/** The class of a route that names none. */
export const usualWidth: PageWidth = "bounded";

/** Every page's class. Page is the key, so a new page does not compile
 * until it is here; pagewidth.test.ts lists them all. */
export const pageWidths: Record<Page, PageWidth> = {
  Settings: "bounded",
  // Dashboard and Overview.
  Dashboard: "bounded",
  "Manage dashboards": "bounded",
  Overview: "bounded",
  Start: "wide",
  Welcome: "bounded",
  Search: "wide",
  Resources: "wide",
  Activity: "wide",
  "Service logs": "full",
  Alerts: "wide",
  Cost: "bounded",
  "Right-sizing": "bounded",
  // Infrastructure.
  "Infrastructure overview": "bounded",
  Inventory: "wide",
  "Service map": "full",
  Hardware: "wide",
  "Network inventory": "wide",
  Devices: "wide",
  Readiness: "wide",
  Environments: "wide",
  Fleets: "wide",
  "App catalog": "bounded",
  "App templates": "bounded",
  Kubernetes: "wide",
  "Docker Swarm": "wide",
  Servers: "wide",
  Hosts: "wide",
  Proxmox: "wide",
  Cloud: "wide",
  Databases: "wide",
  Monitoring: "bounded",
  Containers: "wide",
  Images: "wide",
  Networks: "wide",
  Volumes: "wide",
  "Image updates": "wide",
  "Update proposals": "wide",
  "Azure containers": "wide",
  "Compose stacks": "full",
  Terminals: "full",
  // Automation.
  Executions: "wide",
  Checkouts: "wide",
  "Image builds": "wide",
  "Build runners": "bounded",
  "Resource syncs": "wide",
  "GitOps automation": "bounded",
  Procedures: "wide",
  Runbooks: "bounded",
  "Change calendar": "wide",
  "CI pipelines": "wide",
  "Delivery metrics": "wide",
  "Recent changes": "wide",
  Actions: "full",
  Flows: "wide",
  Apps: "wide",
  Connections: "bounded",
  "AI Sessions": "full",
  "Agent Library": "wide",
  "Component Catalog": "wide",
  Storage: "full",
  "Data tables": "full",
  Pipelines: "full",
  Dependencies: "bounded",
  Schedules: "wide",
  Approvals: "bounded",
  "HTTP routes": "wide",
  Triggers: "wide",
  Workers: "wide",
  Versions: "full",
  "Changes & promotion": "full",
  "Delivery settings": "bounded",
  "Workspace home": "bounded",
  Folders: "bounded",
  Trash: "bounded",
  "Workspace settings": "bounded",
  // Backup and recovery.
  Backups: "wide",
  "Proxmox Backup Server": "wide",
  Recovery: "bounded",
  "Recovery objectives": "wide",
  "Recovery plans": "bounded",
  "Recovery runs": "wide",
  "Recovery drills": "bounded",
  "Recovery reports": "bounded",
  // Security and access.
  Security: "bounded",
  Vulnerabilities: "wide",
  Software: "wide",
  "Supply chain": "wide",
  Compliance: "wide",
  "Deploy Policies": "wide",
  Fail2ban: "wide",
  Tenants: "wide",
  "Kill Switches": "wide",
  Firewall: "wide",
  Detections: "wide",
  "File Integrity": "wide",
  Cases: "wide",
  Assessments: "wide",
  Hunt: "full",
  Secrets: "wide",
  "Secret Scanning": "wide",
  "Security Reports": "bounded",
  CrowdSec: "wide",
  "Intrusion protection": "wide",
  "Identity & access": "wide",
  // Integrations.
  Marketplace: "bounded",
  Plugin: "wide",
  API: "wide",
  Registries: "bounded",
  "Git repositories": "wide",
  "Git webhooks": "wide",
  "Shared configuration": "bounded",
  Import: "bounded",
  // Websites.
  Sites: "bounded",
  Content: "full",
  Assets: "wide",
  Code: "full",
  Preview: "bounded",
  "Onboarding report": "bounded",
  Changes: "full",
  Releases: "bounded",
  // File Sharing.
  Shares: "wide",
  "Share Users": "wide",
  Protocols: "bounded",
  "File Connections": "wide",
  // Web Views.
  Boards: "full",
  "Web apps": "bounded",
  "Embed policy": "bounded",
  // Status.
  "Status overview": "bounded",
  Monitors: "wide",
  "Status pages": "bounded",
  "Status page incidents": "bounded",
  Maintenance: "bounded",
  "Docker sockets": "bounded",
  "Vantage points": "bounded",
  "Status settings": "bounded",
  "Uptime import": "bounded",
  // Incidents.
  "Incidents overview": "bounded",
  Incidents: "wide",
  "On-call": "wide",
  "Escalation policies": "bounded",
  "Incident rules": "bounded",
  "Inbound integrations": "bounded",
  "Incident reports": "bounded",
  "My on-call": "bounded",
  "Incident settings": "bounded",
  // Notifications.
  "Notifications overview": "bounded",
  "Notification events": "wide",
  Sources: "bounded",
  Routes: "bounded",
  "Event types": "bounded",
  Templates: "bounded",
  "My notifications": "bounded",
  Channels: "bounded",
  ChatOps: "bounded",
  Subscribers: "wide",
  Deliveries: "wide",
  "Notification add-ons": "bounded",
  "Notification settings": "bounded",
  // Observe.
  Explore: "full",
  "Metrics browser": "full",
  "Logs browser": "full",
  Traces: "full",
  Profiles: "full",
  "Query Library": "wide",
  "Alert rules": "wide",
  Silences: "wide",
  "Notification policies": "bounded",
  SLOs: "wide",
  "Network quality": "wide",
  Errors: "wide",
  "Web analytics": "wide",
  "Business companies": "wide",
  "Business requests": "wide",
  "Business servers": "wide",
  "Business incidents": "wide",
  "Business deals": "wide",
  "Business follow-ups": "wide",
  "Business playbooks": "wide",
  "Business reports": "wide",
  "Business directory": "wide",
  "Business contracts": "wide",
  "Business quotes": "wide",
  "Business service catalogue": "wide",
  "Business purchasing": "wide",
  "Business stock": "wide",
  "Business expenses": "wide",
  "Business invoices": "wide",
  "Business margin": "wide",
  "Business budgets": "wide",
  "Business my page": "wide",
  "Business leave": "wide",
  "Business joining and leaving": "wide",
  "Business time sheets": "wide",
  "Business equipment": "wide",
  "Business policies and news": "wide",
  "Business personal data": "wide",
  "Advertising overview": "wide",
  "Advertising campaigns": "wide",
  "Advertising create": "wide",
  "Advertising library": "wide",
  "Advertising research": "wide",
  "Advertising brands": "wide",
  "Advertising queue": "wide",
  "Advertising reports": "wide",
  "Advertising insights": "wide",
  "Advertising rules": "wide",
  "Advertising connections": "wide",
  "Data sources": "bounded",
  Ingestion: "bounded",
  "Telemetry storage": "bounded",
  Correlations: "bounded",
  Snapshots: "bounded",
  "Grafana migration": "bounded",
  // Remote Access.
  "Remote connections": "full",
  "Remote sessions": "wide",
  "Session recordings": "wide",
  "Access requests": "wide",
  "Access policies": "bounded",
  "Access reviews": "wide",
  // Docs.
  Spaces: "bounded",
  "Docs search": "bounded",
  "Docs trash": "bounded",
  "Docs settings": "bounded",
  // Artificial Intelligence.
  "AI overview": "bounded",
  "My AI": "bounded",
  "AI assistant": "bounded",
  "AI memory": "bounded",
  "Connect a client": "bounded",
  "AI tools and access": "wide",
  "AI providers": "bounded",
  "AI permissions": "wide",
  "AI policy": "bounded",
  "AI usage": "bounded",
  "AI evaluations": "bounded",
  "AI local models": "bounded",
  "AI knowledge": "bounded",
  // Infrastructure as Code.
  "IaC overview": "bounded",
  "IaC projects": "wide",
  "IaC runs": "wide",
  "IaC drift": "wide",
  "IaC resources": "wide",
  "IaC policies": "bounded",
  "IaC runners": "bounded",
  // Work. One class for all of it: people switch between a project's tabs
  // all the time, and the page must not change size under them.
  "Your work": "full",
  "Work projects": "full",
  Issues: "full",
  "Work boards": "full",
  Backlog: "full",
  "Work reports": "full",
  "Work forms": "full",
  "Work development": "full",
  "Work filters": "full",
  "Work dashboards": "full",
  "Work queues": "full",
  "Work timeline": "full",
  "Work plans": "full",
  "Work calendar": "full",
  "Work goals": "full",
  "Work teams": "full",
  "Work summary": "full",
  "Work project settings": "full",
  "Work automation": "full",
  "Work settings": "full",
};

/** The tabs of the pages that open over a list (#server/<id>/<tab>). */
export const detailWidths: Record<Detail["kind"], Record<string, PageWidth>> = {
  server: {
    overview: "bounded",
    containers: "wide",
    statistics: "bounded",
    networks: "wide",
    volumes: "wide",
    images: "wide",
    software: "wide",
    host: "wide",
    observe: "bounded",
    fail2ban: "wide",
    crowdsec: "wide",
    cost: "bounded",
  },
  stack: {
    overview: "bounded",
    info: "bounded",
    configuration: "full",
    software: "wide",
    logs: "full",
    observe: "bounded",
    cost: "bounded",
  },
  container: {
    overview: "bounded",
    logs: "full",
    terminal: "bounded",
    configuration: "bounded",
    statistics: "bounded",
    networking: "bounded",
    storage: "bounded",
    observe: "bounded",
  },
  ssh: { files: "full" },
  workload: { overview: "bounded", logs: "full" },
  pod: { overview: "bounded", logs: "full", console: "full" },
};

/** The routes over a page that are not in its name: the Wiki reads as a
 * document wherever it opens, and so does Page Not Found. */
export const overlayWidths = { wiki: "bounded", missing: "bounded" } as const;

/** Views a page opens in its own place, wider than the page itself. */
export const viewWidths = {
  "Apps/Builder": "full",
  "Dashboard/Panel Editor": "full",
  "Databases/Live Queries": "full",
  "Flows/Editor": "full",
  "Hosts/Files": "full",
  "Proxmox/Console": "full",
  "Remote sessions/Watch": "full",
  "Session recordings/Replay": "full",
  "Spaces/Editor": "full",
  "Status pages/Design": "full",
  "Workspace home/App": "full",
} as const satisfies Record<string, PageWidth>;
export type PageView = keyof typeof viewWidths;

/** The two layers App draws: a page, and the detail page over it. Each
 * stays mounted under the next, so a view belongs to its layer. */
export type Layer = "page" | "detail";
export const PageLayer = createContext<Layer>("page");

export type WidthRoute = {
  page: Page;
  detail?: Pick<Detail, "kind" | "tab"> | null;
  wiki?: boolean;
  missing?: boolean;
  /** The view open in each layer (useOpenViews). */
  views?: Partial<Record<Layer, PageView>>;
};

/** routeWidth is the class of what App shows now, in the order its layers
 * cover each other. */
export function routeWidth(r: WidthRoute): PageWidth {
  if (r.wiki) return overlayWidths.wiki;
  if (r.detail) {
    const view = r.views?.detail;
    if (view) return viewWidths[view];
    return detailWidths[r.detail.kind]?.[r.detail.tab] ?? usualWidth;
  }
  if (r.missing) return overlayWidths.missing;
  const view = r.views?.page;
  if (view) return viewWidths[view];
  return pageWidths[r.page] ?? usualWidth;
}

// The views showing now, the last opened last.
let open: { id: object; layer: Layer; view: PageView }[] = [];
let shown: Partial<Record<Layer, PageView>> = {};
const listeners = new Set<() => void>();

/** openView notes a view as showing until the function it returns runs. */
export function openView(layer: Layer, view: PageView) {
  const id = {};
  const changed = () => {
    shown = {};
    for (const v of open) shown[v.layer] = v.view;
    listeners.forEach((l) => l());
  };
  open = [...open, { id, layer, view }];
  changed();
  return () => {
    open = open.filter((v) => v.id !== id);
    changed();
  };
}
export const openViews = () => shown;

/** usePageView gives the page the width of one of its views while view is
 * set, such as an editor opened from a list. */
export function usePageView(view: PageView | false | null | undefined) {
  const layer = useContext(PageLayer);
  useLayoutEffect(
    () => (view ? openView(layer, view) : undefined),
    [layer, view],
  );
}

/** OpenView is usePageView as an element, drawn beside the view it names.
 * It shows nothing. */
export function OpenView({ name }: { name: PageView }) {
  usePageView(name);
  return null;
}

/** useOpenViews is for App: the views showing now. */
export const useOpenViews = () =>
  useSyncExternalStore((l) => {
    listeners.add(l);
    return () => listeners.delete(l);
  }, openViews);
