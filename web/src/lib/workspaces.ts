// Node reads this file as it is (scripts/search-static.mjs), so the import
// names its extension.
import { workRoute, workTabs } from "./workroute.ts";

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
  "File sharing",
  "Status",
  "Incidents",
  "Notifications",
  "Observe",
  "Remote access",
  "Docs",
  "Artificial intelligence",
  "Infrastructure as code",
  "Work",
  "Advertising",
  "Business",
] as const;
export type WorkspaceArea = (typeof workspaceAreas)[number];
/** Each area's id, as plugin manifests and Core name it (pluginkit.Areas,
 * the enum of PluginAreaInput.area in docs/openapi.json; workspaces.test.ts
 * checks they agree). Keyed by area, so a new area needs an id. */
export const areaIds: Record<WorkspaceArea, string> = {
  Dashboard: "dashboard",
  Overview: "overview",
  Infrastructure: "infrastructure",
  Automation: "automation",
  "Backup & recovery": "backup-recovery",
  "Security & access": "security-access",
  Integrations: "integrations",
  Websites: "websites",
  "Web views": "web-views",
  "File sharing": "file-sharing",
  Status: "status",
  Incidents: "incidents",
  Notifications: "notifications",
  Observe: "observe",
  "Remote access": "remote-access",
  Docs: "docs",
  "Artificial intelligence": "ai",
  "Infrastructure as code": "iac",
  Work: "work",
  Advertising: "advertising",
  Business: "business",
};
/** The id of a plugin's page that is a workspace area of its own (plugin API
 * 25). It is not one of workspaceAreas: the plugin says what it is called. */
export const ownArea = "own";
/** The area an id names; Integrations for an id this web does not know. */
export const areaById = (id: string | undefined): WorkspaceArea =>
  workspaceAreas.find((a) => areaIds[a] === id) ?? "Integrations";
/** The area whose sidebar lists an installed plugin in its Plugins group,
 * besides Integrations, which lists every plugin: the plugin's area
 * (Core's choice or the manifest's) when this web knows it and the person
 * can open it, else Integrations only. */
export function pluginArea(
  plugin: { area?: string },
  available: readonly WorkspaceArea[],
): WorkspaceArea {
  const a = areaById(plugin.area);
  return available.includes(a) ? a : "Integrations";
}
export const pageAreas = {
  Dashboard: "Dashboard",
  "Manage dashboards": "Dashboard",
  Overview: "Overview",
  Start: "Overview",
  // Getting started (docs/ONBOARDING.md), also at /welcome.
  Welcome: "Overview",
  // Search everything: #Search?q=â€¦ (docs/design/search.md Â§8.3).
  Search: "Overview",
  Resources: "Overview",
  Activity: "Overview",
  "Service logs": "Overview",
  Alerts: "Overview",
  Cost: "Overview",
  // The Infrastructure workspace opens on its overview.
  "Infrastructure overview": "Infrastructure",
  Inventory: "Infrastructure",
  "Network inventory": "Infrastructure",
  Devices: "Infrastructure",
  "Service map": "Infrastructure",
  Hardware: "Infrastructure",
  Readiness: "Infrastructure",
  Environments: "Infrastructure",
  Fleets: "Infrastructure",
  "App catalog": "Infrastructure",
  "App templates": "Infrastructure",
  Kubernetes: "Infrastructure",
  "Docker Swarm": "Infrastructure",
  Servers: "Infrastructure",
  Hosts: "Infrastructure",
  Proxmox: "Infrastructure",
  Cloud: "Infrastructure",
  Databases: "Infrastructure",
  Monitoring: "Infrastructure",
  "Right-sizing": "Infrastructure",
  Containers: "Infrastructure",
  Images: "Infrastructure",
  Networks: "Infrastructure",
  Volumes: "Infrastructure",
  "Image updates": "Infrastructure",
  "Update proposals": "Infrastructure",
  "Azure containers": "Infrastructure",
  "Compose stacks": "Infrastructure",
  Terminals: "Infrastructure",
  Executions: "Automation",
  Checkouts: "Automation",
  "Image builds": "Automation",
  "Build runners": "Automation",
  "Resource syncs": "Automation",
  "GitOps automation": "Automation",
  Procedures: "Automation",
  Runbooks: "Automation",
  "Change calendar": "Automation",
  "CI pipelines": "Automation",
  "Delivery metrics": "Automation",
  "Recent changes": "Automation",
  Actions: "Automation",
  Flows: "Automation",
  Apps: "Automation",
  Connections: "Automation",
  "AI Sessions": "Automation",
  "Agent Library": "Automation",
  "Component Catalog": "Automation",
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
  "Proxmox Backup Server": "Backup & recovery",
  // Recovery orchestration (docs/RECOVERY.md).
  Recovery: "Backup & recovery",
  "Recovery objectives": "Backup & recovery",
  "Recovery plans": "Backup & recovery",
  "Recovery runs": "Backup & recovery",
  "Recovery drills": "Backup & recovery",
  "Recovery reports": "Backup & recovery",
  Security: "Security & access",
  Vulnerabilities: "Security & access",
  Software: "Security & access",
  "Supply chain": "Security & access",
  Compliance: "Security & access",
  "Deploy Policies": "Security & access",
  Fail2ban: "Security & access",
  Tenants: "Security & access",
  "Kill Switches": "Security & access",
  Firewall: "Security & access",
  Detections: "Security & access",
  "File Integrity": "Security & access",
  Cases: "Security & access",
  Assessments: "Security & access",
  Hunt: "Security & access",
  Secrets: "Security & access",
  "Secret Scanning": "Security & access",
  "Security Reports": "Security & access",
  CrowdSec: "Security & access",
  "Intrusion protection": "Security & access",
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
  // File Sharing (docs/FILE-SHARING.md).
  Shares: "File sharing",
  "Share Users": "File sharing",
  Protocols: "File sharing",
  "File Connections": "File sharing",
  Boards: "Web views",
  "Web apps": "Web views",
  "Embed policy": "Web views",
  "Status overview": "Status",
  Monitors: "Status",
  "Status pages": "Status",
  "Status page incidents": "Status",
  Maintenance: "Status",
  "Docker sockets": "Status",
  "Vantage points": "Status",
  "Status settings": "Status",
  "Uptime import": "Status",
  "Incidents overview": "Incidents",
  Incidents: "Incidents",
  "On-call": "Incidents",
  "Escalation policies": "Incidents",
  "Incident rules": "Incidents",
  "Inbound integrations": "Incidents",
  "Incident reports": "Incidents",
  "My on-call": "Incidents",
  "Incident settings": "Incidents",
  // Notifications (docs/NOTIFICATIONS.md): Channels are the Alerters.
  "Notifications overview": "Notifications",
  "Notification events": "Notifications",
  Sources: "Notifications",
  Routes: "Notifications",
  "Event types": "Notifications",
  Templates: "Notifications",
  "My notifications": "Notifications",
  Channels: "Notifications",
  ChatOps: "Notifications",
  Subscribers: "Notifications",
  Deliveries: "Notifications",
  "Notification add-ons": "Notifications",
  "Notification settings": "Notifications",
  Explore: "Observe",
  "Metrics browser": "Observe",
  "Logs browser": "Observe",
  Traces: "Observe",
  Profiles: "Observe",
  "Query Library": "Observe",
  "Alert rules": "Observe",
  Silences: "Observe",
  "Notification policies": "Observe",
  SLOs: "Observe",
  Errors: "Observe",
  "Web analytics": "Observe",
  "Network quality": "Observe",
  "Data sources": "Observe",
  Ingestion: "Observe",
  "Telemetry storage": "Observe",
  Correlations: "Observe",
  Snapshots: "Observe",
  "Grafana migration": "Observe",
  "Remote connections": "Remote access",
  "Remote sessions": "Remote access",
  "Session recordings": "Remote access",
  "Access requests": "Remote access",
  "Access policies": "Remote access",
  "Access reviews": "Remote access",
  // Docs workspace (docs/DOCS-WORKSPACE.md): spaces of pages people write,
  // apart from the built-in Wiki. A page opens over Spaces: #docs/<space>/<path>.
  Spaces: "Docs",
  "Docs search": "Docs",
  "Docs trash": "Docs",
  "Docs settings": "Docs",
  // Artificial Intelligence (docs/AI.md). AI usage and AI evaluations moved
  // here from Automation; their old links still open them.
  "AI overview": "Artificial intelligence",
  "My AI": "Artificial intelligence",
  "AI assistant": "Artificial intelligence",
  "AI memory": "Artificial intelligence",
  "Connect a client": "Artificial intelligence",
  "AI tools and access": "Artificial intelligence",
  "AI providers": "Artificial intelligence",
  "AI permissions": "Artificial intelligence",
  "AI policy": "Artificial intelligence",
  "AI usage": "Artificial intelligence",
  "AI evaluations": "Artificial intelligence",
  "AI local models": "Artificial intelligence",
  "AI knowledge": "Artificial intelligence",
  // Infrastructure as code (docs/IAC.md): plans of repositories' OpenTofu
  // or Terraform configuration, run on runners and never applied (IC1).
  "IaC overview": "Infrastructure as code",
  "IaC projects": "Infrastructure as code",
  "IaC runs": "Infrastructure as code",
  "IaC drift": "Infrastructure as code",
  "IaC resources": "Infrastructure as code",
  "IaC policies": "Infrastructure as code",
  "IaC runners": "Infrastructure as code",
  // Business (docs/BUSINESS.md).
  "Business companies": "Business",
  "Business requests": "Business",
  "Business servers": "Business",
  "Business incidents": "Business",
  "Business deals": "Business",
  "Business follow-ups": "Business",
  "Business playbooks": "Business",
  "Business reports": "Business",
  "Business directory": "Business",
  "Business contracts": "Business",
  "Business quotes": "Business",
  "Business service catalogue": "Business",
  "Business purchasing": "Business",
  "Business stock": "Business",
  "Business expenses": "Business",
  "Business invoices": "Business",
  "Business margin": "Business",
  "Business budgets": "Business",
  "Business my page": "Business",
  "Business leave": "Business",
  "Business joining and leaving": "Business",
  "Business time sheets": "Business",
  "Business equipment": "Business",
  "Business policies and news": "Business",
  "Business personal data": "Business",
  // Advertising (docs/ADVERTISING.md).
  "Advertising overview": "Advertising",
  "Advertising campaigns": "Advertising",
  "Advertising create": "Advertising",
  "Advertising library": "Advertising",
  "Advertising research": "Advertising",
  "Advertising brands": "Advertising",
  "Advertising queue": "Advertising",
  "Advertising reports": "Advertising",
  "Advertising insights": "Advertising",
  "Advertising rules": "Advertising",
  "Advertising connections": "Advertising",
  // Work (docs/WORK.md): projects of issues with custom fields and rights
  // per project. A project's tabs are pages of their own, at
  // #work-project/<KEY>/<tab> (lib/workroute.ts), and an issue opens over
  // its project's list: #work/<KEY>.
  "Your work": "Work",
  "Work projects": "Work",
  "Work summary": "Work",
  "Work project settings": "Work",
  Issues: "Work",
  "Work boards": "Work",
  Backlog: "Work",
  "Work reports": "Work",
  "Work forms": "Work",
  "Work development": "Work",
  "Work filters": "Work",
  "Work dashboards": "Work",
  "Work queues": "Work",
  "Work timeline": "Work",
  "Work plans": "Work",
  "Work calendar": "Work",
  "Work goals": "Work",
  "Work teams": "Work",
  "Work automation": "Work",
  "Work settings": "Work",
} satisfies Record<string, WorkspaceArea>;
export type Page = keyof typeof pageAreas | "Settings";

/** Pages that also have a tab in other workspaces, in the sidebar's Related
 * Activity group: the same page over the same data, opened on what belongs
 * to that workspace (#Alerts?workspace=infrastructure). */
export const areaCopies: Partial<
  Record<WorkspaceArea, readonly Exclude<Page, "Settings">[]>
> = {
  Infrastructure: [
    "Alerts",
    "Recent changes",
    "Executions",
    "Incidents",
    "Issues",
    "Spaces",
    "Runbooks",
  ],
  "Backup & recovery": [
    "Alerts",
    "Recent changes",
    "Executions",
    "Spaces",
    "Runbooks",
  ],
  "Security & access": [
    "Alerts",
    "Recent changes",
    "Executions",
    "Incidents",
    "Issues",
    "Spaces",
  ],
  Status: ["Alerts", "Incidents"],
  Observe: ["Alerts", "Incidents", "Issues"],
  Incidents: ["Runbooks"],
};
/** Copied tabs that show without being asked for. The others are off until
 * the person turns them on (Your Account, Sections) or an administrator
 * always shows them, so a sidebar grows only by choice. */
const copiesOn: readonly Page[] = ["Alerts", "Recent changes"];
export const optionalCopy = (p: Page) => !copiesOn.includes(p);
/** Whether an area has its own tab of a page that lives in another. */
export const copiedIn = (a: WorkspaceArea, p: Page): boolean =>
  p !== "Settings" && !!areaCopies[a]?.includes(p);
/** Whether a page belongs to an area: it lives there, or has a tab there. */
export const livesIn = (p: Page, a: WorkspaceArea) =>
  p !== "Settings" && (pageAreas[p] === a || copiedIn(a, p));
/** The area a page opens in on its own: the one whose tab the address
 * names, else the one it lives in. */
export function homeOf(p: Page, hash = ""): WorkspaceArea {
  if (p === "Settings") return "Overview";
  const named = areaOfHash(hash);
  return named && copiedIn(named, p) ? named : pageAreas[p];
}
/** The address of an area's own tab of a page. */
export const copyHash = (a: WorkspaceArea, p: Page) =>
  "#" + encodeURIComponent(p) + "?workspace=" + areaIds[a];
/** An address with the workspace it narrows its page to, or without one. */
export function withWorkspace(hash: string, id = ""): string {
  const [path, rest = ""] = hash.split("?"),
    params = new URLSearchParams(rest);
  params.delete("workspace");
  const others = params.toString();
  return (
    path +
    (id || others ? "?" : "") +
    [id && "workspace=" + id, others].filter(Boolean).join("&")
  );
}
/** The area an address narrows a page to (workspace=<id>), if it names one. */
export function areaOfHash(hash: string): WorkspaceArea | undefined {
  const id = new URLSearchParams(hash.split("?")[1] ?? "").get("workspace");
  return id ? workspaceAreas.find((a) => areaIds[a] === id) : undefined;
}

// Words a title keeps in lowercase unless they open or close it.
const minorWords = new Set(
  "a an the and or nor but of in on at to for by with as per via vs".split(" "),
);

/** Title Case for a title written in sentence case: "Status page incidents"
 * becomes "Status Page Incidents", "Backup & recovery" "Backup & Recovery".
 * Words that already carry capitals (API, GitOps, SLOs) keep them. */
export function titleCase(s: string) {
  const words = s.split(" ");
  return words
    .map((w, i) =>
      w
        .split("-")
        .map((part, _, parts) => {
          const inside =
            i > 0 &&
            i < words.length - 1 &&
            parts.length === 1 &&
            minorWords.has(part);
          return /^[a-z]/.test(part) && !inside
            ? part[0].toUpperCase() + part.slice(1)
            : part;
        })
        .join("-"),
    )
    .join(" ");
}

/** A page's name as navigation, breadcrumbs, headers and search show it.
 * Page names stay in sentence case because links, saved last pages and the
 * server's attention items use them as ids. */
export const pageTitle = (p: Page) =>
  p === "Right-sizing" ? "Rightsizing" : titleCase(p);
// Sidebar names that differ from the page's title: the Infrastructure
// overview is the workspace's "Overview", and Actions are Scripts.
const navNames: Partial<Record<Page, string>> = {
  Actions: "Scripts",
  "Infrastructure overview": "Overview",
  Security: "Overview",
  "Your work": "Home",
  "Notifications overview": "Overview",
  "Notification events": "Events",
  "Notification add-ons": "Add-Ons",
  "Notification settings": "Settings",
  "Docs search": "Search",
  "Docs trash": "Trash",
  "Docs settings": "Settings",
  "AI overview": "Overview",
  "AI tools and access": "Tools and Access",
  "AI assistant": "Assistant",
  "AI memory": "Memory",
  "AI providers": "Providers",
  "AI permissions": "Permissions",
  "AI policy": "Policy",
  "AI usage": "Usage",
  "AI evaluations": "Evaluations",
  "AI local models": "Local Models",
  "AI knowledge": "Knowledge",
  "Business companies": "Companies",
  "Business requests": "Requests",
  "Business servers": "Servers",
  "Business incidents": "Incidents",
  "Business deals": "Deals",
  "Business follow-ups": "Follow-Ups",
  "Business playbooks": "Playbooks",
  "Business reports": "Reports",
  "Business directory": "Directory",
  "Business contracts": "Contracts",
  "Business quotes": "Quotes",
  "Business service catalogue": "Service Catalogue",
  "Business purchasing": "Purchasing",
  "Business stock": "Stock",
  "Business expenses": "Expenses",
  "Business invoices": "Invoices",
  "Business margin": "Margin",
  "Business budgets": "Budgets",
  "Business my page": "My Page",
  "Business leave": "Leave",
  "Business joining and leaving": "Joining and Leaving",
  "Business time sheets": "Time Sheets",
  "Business equipment": "Equipment",
  "Business policies and news": "Policies and News",
  "Business personal data": "Personal Data",
  "Advertising overview": "Overview",
  "Advertising campaigns": "Campaigns",
  "Advertising create": "Create Ads",
  "Advertising library": "Creative Library",
  "Advertising research": "Research",
  "Advertising brands": "Brands",
  "Advertising queue": "Publishing Queue",
  "Advertising reports": "Reports",
  "Advertising insights": "Insights",
  "Advertising rules": "Rules and Budgets",
  "Advertising connections": "Connections",
  "IaC overview": "Overview",
  "IaC projects": "Projects",
  "IaC runs": "Runs",
  "IaC drift": "Drift",
  "IaC resources": "Resources",
  "IaC policies": "Policies",
  "IaC runners": "Runners",
  "Work projects": "Projects",
  "Work boards": "Boards",
  "Work reports": "Reports",
  "Work forms": "Forms",
  "Work development": "Development",
  "Work filters": "Filters",
  "Work dashboards": "Dashboards",
  "Work queues": "Queues",
  "Work timeline": "Timeline",
  "Work plans": "Plans",
  "Work calendar": "Calendar",
  "Work goals": "Goals",
  "Work teams": "Teams",
  "Work automation": "Automation Rules",
};
/** A page's name in the sidebar. */
export const navTitle = (p: Page) => navNames[p] ?? pageTitle(p);
/** The name of an area's own tab of a page: "Spaces" says what it lists only
 * beside the other pages of Docs. */
export const copyTitle = (p: Page) => (p === "Spaces" ? "Docs" : navTitle(p));
/** A workspace area's name as the sidebar and the area menu show it. */
export const areaTitle = (a: WorkspaceArea) =>
  a === "Infrastructure as code" ? "Infrastructure as Code" : titleCase(a);

// Pages only administrators open; others are sent to Overview, and search
// leaves them out of everyone else's results.
export const adminPages: Page[] = [
  "Activity",
  "Access policies",
  "Access reviews",
  "App catalog",
  "Backups",
  "Identity & access",
  "Tenants",
  "Kill Switches",
  "Import",
  "Shared configuration",
  "Compose stacks",
  "Registries",
  "Executions",
  "Git repositories",
  "Checkouts",
  "Image builds",
  "Build runners",
  "Resource syncs",
  "GitOps automation",
  "Procedures",
  "Actions",
  // Flows open to workspace members, read-only below write access.
  "Apps",
  "Dependencies",
  "Terminals",
  // Schedules and HTTP routes open to workspace members too.
  "Git webhooks",
  "Triggers",
  "Workers",
  "Service logs",
  "Versions",
  "Changes & promotion",
  "Delivery settings",
  "Marketplace",
  "Plugin",
  "Ingestion",
  "Telemetry storage",
  "Correlations",
  "Grafana migration",
  "Channels",
  "Deliveries",
];

// Other words people search for a page by. scripts/search-static.mjs reads
// these, with the page names, into the palette's static index.
export const pageKeywords: Partial<Record<Page, string[]>> = {
  "App catalog": ["self-hosted", "install", "app store", "marketplace"],
  Start: ["launcher", "home page", "bookmarks", "links", "wall screen"],
  Dashboard: ["home", "widgets", "kiosk", "tv mode"],
  "Manage dashboards": ["playlists", "library panels", "folders"],
  Profiles: ["pyroscope", "profiling", "flame graph", "pprof", "cpu"],
  "Query Library": [
    "saved queries",
    "promql",
    "logql",
    "traceql",
    "shared queries",
  ],
  Overview: ["home", "summary", "health"],
  Welcome: [
    "getting started",
    "onboarding",
    "tour",
    "setup checklist",
    "first steps",
  ],
  "AI overview": ["artificial intelligence", "llm", "assistant", "kill switch"],
  "My AI": [
    "api key",
    "provider key",
    "own key",
    "default model",
    "connected clients",
  ],
  "Connect a client": [
    "mcp",
    "claude",
    "cursor",
    "vs code",
    "ai key",
    "oauth",
    "connector",
  ],
  "AI memory": [
    "custom instructions",
    "remember",
    "forget",
    "shared memory",
    "preferences",
  ],
  "AI assistant": ["chat", "ask ai", "conversation", "floating button"],
  "AI tools and access": [
    "mcp tools",
    "ai keys",
    "oauth clients",
    "ai requests",
  ],
  "AI providers": ["ollama", "anthropic", "openai", "gemini", "models", "llm"],
  "AI policy": ["kill switch", "redaction", "cloud ai", "local only"],
  "AI permissions": ["ai access", "capabilities", "presets", "what ai may do"],
  "AI usage": ["tokens", "ai cost", "ai limits", "model prices"],
  "AI evaluations": ["evals", "test cases", "ai judge"],
  "AI knowledge": [
    "knowledge store",
    "embeddings",
    "search by meaning",
    "index again",
  ],
  "AI local models": [
    "ollama",
    "vllm",
    "lm studio",
    "llama.cpp",
    "gpu",
    "model server",
  ],
  "IaC overview": ["infrastructure as code", "opentofu", "terraform"],
  "IaC projects": ["opentofu", "terraform", "tofu", "plan", "webhook"],
  "IaC runs": ["plans", "plan output", "resource changes", "cost estimate"],
  "IaC drift": ["drift", "drift detection", "reconcile", "accept drift"],
  "IaC resources": [
    "managed resources",
    "state resources",
    "unmanaged servers",
    "import",
  ],
  "IaC policies": ["policy", "opa", "rego", "conftest", "waivers"],
  "IaC runners": ["runner images", "opentofu image", "limits"],
  "Your work": ["assigned to me", "my issues", "watching", "recent issues"],
  "Work projects": [
    "projects",
    "project keys",
    "project rights",
    "components",
    "versions",
  ],
  Issues: ["tickets", "tasks", "bugs", "stories", "epics"],
  "Work boards": ["kanban", "scrum", "columns", "cards", "wip"],
  Backlog: ["sprints", "planning", "rank", "retrospective", "capacity"],
  "Work forms": ["request", "intake", "public form", "survey"],
  "Work development": [
    "branches",
    "commits",
    "merge requests",
    "pull requests",
    "builds",
    "deployments",
  ],
  "Work reports": ["burndown", "velocity", "cumulative flow", "cycle time"],
  "Work filters": [
    "wql",
    "query",
    "search",
    "saved filter",
    "subscription",
    "export",
    "bulk edit",
    "find duplicates",
    "duplicate issues",
  ],
  "Work dashboards": [
    "gadget",
    "dashboard",
    "statistics",
    "created vs resolved",
  ],
  "Work queues": ["service desk", "queue", "sla", "requests", "customers"],
  "Work timeline": ["roadmap", "gantt", "schedule", "dates", "dependencies"],
  "Work plans": ["planning", "scenario", "capacity", "risks", "teams"],
  "Work calendar": ["due dates", "sprints", "releases", "ical", "subscribe"],
  "Work goals": ["objectives", "outcomes", "progress", "targets"],
  "Work teams": ["members", "capacity", "absences", "time off", "hours"],
  "Work summary": ["project overview", "project status", "recent activity"],
  "Work project settings": [
    "project rights",
    "access",
    "components",
    "versions",
    "releases",
    "alert intake",
  ],
  "Work automation": ["automation", "rules", "flows", "triggers", "webhooks"],
  "Work settings": [
    "issue types",
    "statuses",
    "custom fields",
    "screens",
    "link types",
  ],
  Search: ["find", "query", "logs", "everything"],
  Resources: ["catalog", "tags", "inventory"],
  Activity: ["audit", "history", "trail", "events"],
  "Service logs": ["logs", "core", "workers"],
  Alerts: ["problems", "warnings"],
  "Notifications overview": ["notifications", "events", "routing"],
  Channels: [
    "alerters",
    "discord",
    "telegram",
    "slack",
    "email",
    "webhook",
    "destinations",
  ],
  ChatOps: [
    "chat",
    "bot",
    "commands",
    "discord",
    "slack",
    "telegram",
    "matrix",
    "mattermost",
    "slash command",
    "command builder",
    "message designer",
  ],
  Deliveries: ["alert deliveries", "retries", "failed notifications"],
  "Right-sizing": [
    "limits",
    "capacity",
    "oversized",
    "headroom",
    "cpu",
    "memory",
    "recommendations",
  ],
  Cost: ["costs", "spend", "billing", "budget", "invoice", "forecast"],
  Cloud: [
    "cloud provisioning",
    "hetzner",
    "digitalocean",
    "vps",
    "droplets",
    "provider connections",
    "server types",
    "catalog",
    "kill switch",
    "budget rails",
    "autoscaling",
    "create server",
    "destroy server",
    "resize server",
    "stop server",
    "start server",
    "orphan servers",
    "idle servers",
    "housekeeping",
    "cloud activity",
    "cloud pools",
    "server pools",
    "pool cost",
  ],
  Environments: ["servers", "docker", "endpoints", "hosts"],
  Servers: ["agents", "enrol", "machines"],
  Hosts: ["files", "packages", "reboot"],
  Monitoring: ["metrics", "cpu", "memory", "disk"],
  Databases: [
    "postgres",
    "postgresql",
    "valkey",
    "redis",
    "connections",
    "live",
  ],
  "Infrastructure overview": [
    "dashboard",
    "live",
    "usage",
    "offline",
    "warnings",
  ],
  Containers: ["docker", "running"],
  "Compose stacks": ["stacks", "compose", "deploy"],
  Terminals: ["shell", "ssh", "console"],
  "Remote connections": [
    "remote access",
    "ssh",
    "bastion",
    "jump host",
    "connect",
    "launcher",
  ],
  "Remote sessions": [
    "live sessions",
    "watch",
    "who is connected",
    "end session",
  ],
  "Session recordings": [
    "replay",
    "recordings",
    "session audit",
    "legal hold",
    "asciicast",
  ],
  "Access requests": [
    "just in time access",
    "request access",
    "break glass",
    "emergency access",
  ],
  "Access policies": [
    "remote access policy",
    "approval required",
    "access hours",
    "session limits",
  ],
  "Access reviews": ["access review", "recertification", "unused access"],
  Executions: ["runs", "jobs", "output"],
  Actions: ["scripts", "run"],
  Flows: ["workflows", "pipelines", "builder", "canvas", "automation"],
  "Build runners": [
    "builders",
    "image build machines",
    "build servers",
    "aws builds",
  ],
  Schedules: ["cron", "timers"],
  Backups: ["restore", "snapshots", "restic"],
  "Proxmox Backup Server": [
    "pbs",
    "datastores",
    "vzdump",
    "garbage collection",
  ],
  Readiness: ["scorecard", "production readiness", "maturity", "exemptions"],
  Recovery: ["disaster recovery", "readiness", "dr"],
  "Recovery objectives": ["rto", "rpo", "coverage", "restore tests"],
  "Recovery plans": ["dr plan", "runbook", "failover", "stages"],
  "Recovery runs": ["disaster", "failover", "declare", "rollback"],
  "Recovery drills": ["drill", "rehearsal", "rto", "rpo", "test"],
  "Recovery reports": ["quarterly", "audit", "pdf", "evidence", "trend"],
  Security: ["posture", "security overview", "findings"],
  "Identity & access": ["users", "groups", "sso", "oidc", "saml", "people"],
  Vulnerabilities: ["cve", "scan", "findings"],
  Software: ["sbom", "packages", "inventory", "cyclonedx", "spdx"],
  "Supply chain": [
    "signature",
    "provenance",
    "licence",
    "license",
    "vex",
    "purl",
    "base image",
  ],
  Devices: [
    "workstations",
    "laptops",
    "endpoints",
    "enrolment",
    "patching",
    "remote assistance",
    "warranty",
    "device policies",
  ],
  "Network inventory": [
    "ipam",
    "dcim",
    "prefixes",
    "subnets",
    "addresses",
    "vlan",
    "racks",
    "cables",
    "dhcp",
    "topology",
  ],
  Fail2ban: ["bans", "jails", "banned", "ip", "intrusion"],
  // Tenants' tabs: Tenants, Plans, Usage, Servers; a tenant's Overview, Members,
  // Invitations, Activity, Sections, Quota.
  Tenants: [
    "sections",
    "withhold",
    "tenant sections",
    "tenancy",
    "tenant",
    "customers",
    "multi-tenant",
    "organisations",
    "members",
    "invitations",
    "activity",
    "suspend",
    "archive",
    "support access",
    "export",
    "plans",
    "quotas",
    "limits",
    "usage",
    "metering",
    "servers",
    "dedicated",
    "shared nodes",
  ],
  Errors: [
    "error tracking",
    "exceptions",
    "crashes",
    "stack trace",
    "source maps",
    "releases",
  ],
  "Business companies": [
    "customers",
    "contacts",
    "crm",
    "clients",
    "suppliers",
    "prospects",
  ],
  "Business requests": [
    "customer requests",
    "tickets",
    "service desk",
    "support",
  ],
  "Business servers": ["customer servers", "linked servers", "assets"],
  "Business incidents": ["customer incidents", "outages"],
  "Business deals": [
    "sales",
    "pipeline",
    "quotes",
    "opportunities",
    "crm",
    "leads",
    "forecast",
  ],
  "Business follow-ups": ["reminders", "calls", "meetings", "promises"],
  "Business playbooks": ["onboarding", "customer success", "churn"],
  "Business reports": [
    "sales report",
    "customer report",
    "headcount",
    "win rate",
  ],
  "Business directory": [
    "people",
    "employees",
    "staff",
    "org chart",
    "hr",
    "managers",
  ],
  "Business contracts": [
    "agreements",
    "renewals",
    "service levels",
    "recurring revenue",
  ],
  "Business quotes": ["offers", "proposals", "estimates", "accept online"],
  "Business service catalogue": ["prices", "products", "price list", "margins"],
  "Business purchasing": [
    "purchase orders",
    "suppliers",
    "bills",
    "price requests",
    "approvals",
  ],
  "Business stock": ["spare parts", "warehouse", "disks", "inventory count"],
  "Business expenses": ["claims", "receipts", "travel", "reimbursement"],
  "Business invoices": [
    "billing",
    "quickbooks",
    "xero",
    "accounting",
    "payments",
    "overdue",
    "reminders",
  ],
  "Business margin": ["profit", "project cost", "cost centres", "hour rates"],
  "Business budgets": ["spending plan", "forecast", "limits"],
  "Business my page": ["my leave", "my documents", "self service", "profile"],
  "Business leave": [
    "vacation",
    "holidays",
    "time off",
    "sick",
    "absence",
    "pto",
  ],
  "Business joining and leaving": [
    "onboarding",
    "offboarding",
    "new hire",
    "starters",
    "leavers",
  ],
  "Business time sheets": ["hours", "payroll", "work logs"],
  "Business equipment": ["laptops", "phones", "keys", "hand out"],
  "Business policies and news": [
    "handbook",
    "announcements",
    "letters",
    "read and accept",
  ],
  "Business personal data": ["gdpr", "privacy", "retention", "data requests"],
  "Advertising overview": [
    "ads",
    "ad spend",
    "campaigns",
    "marketing",
    "facebook ads",
    "instagram",
    "cost per result",
  ],
  "Advertising campaigns": [
    "ad campaigns",
    "campaign builder",
    "ad sets",
    "launch ads",
    "pause ads",
    "ad budget",
  ],
  "Advertising create": [
    "image ads",
    "video ads",
    "ad copy",
    "remix",
    "ad generator",
    "creative",
  ],
  "Advertising library": [
    "ad images",
    "ad videos",
    "creatives",
    "assets",
    "ad review",
  ],
  "Advertising research": [
    "competitor ads",
    "ad library",
    "swipe file",
    "other companies' ads",
  ],
  "Advertising brands": [
    "brand colors",
    "products",
    "audiences",
    "tone of voice",
    "pictures",
  ],
  "Advertising queue": [
    "ad approvals",
    "publish ads",
    "waiting ads",
    "scheduled ads",
  ],
  "Advertising reports": [
    "ad report",
    "cost per result",
    "roas",
    "ad performance",
    "breakdown",
  ],
  "Advertising insights": [
    "winning ads",
    "worn out ads",
    "ad fatigue",
    "experiments",
    "a/b test",
    "patterns",
  ],
  "Advertising rules": [
    "spend limit",
    "ad budgets",
    "pause all ads",
    "automatic rules",
    "approvals",
  ],
  "Advertising connections": [
    "ad accounts",
    "ad networks",
    "meta",
    "facebook",
    "google ads",
    "tiktok",
    "developer token",
  ],
  "Web analytics": [
    "visitors",
    "page views",
    "website traffic",
    "referrers",
    "campaigns",
    "goals",
    "conversions",
    "bounce rate",
  ],
  "Network quality": [
    "latency",
    "packet loss",
    "jitter",
    "ping",
    "round trip time",
    "mesh probes",
    "traceroute",
    "network path",
  ],
  Firewall: [
    "nftables",
    "iptables",
    "ufw",
    "firewalld",
    "rules",
    "blocked",
    "blocks",
    "ports",
    "geoip",
    "pangolin",
    "traefik",
    "proxy",
    "access log",
    "cloudflare",
    "waf",
    "traffic",
    "flows",
    "netflow",
    "conntrack",
    "top talkers",
    "egress",
    "new destinations",
    "exposure",
    "exposure map",
    "open ports",
    "listening ports",
    "attack surface",
    "external scan",
    "port scan",
    "certificate expiry",
    "dns origin",
    "findings",
    "expected ports",
    "rule sets",
    "ruleset",
    "firewall rules",
    "managed rules",
    "default deny",
    "rollback",
    "drift",
    "adopt",
    "apply rules",
    "threat intel",
    "feeds",
    "blocklist",
    "spamhaus",
    "tor exits",
    "abuseipdb",
    "active response",
    "auto ban",
    "dry run",
    "under attack",
    "access rules",
    "intrusion detection",
    "ids",
    "suricata",
    "zeek",
    "signatures",
    "et open",
    "pcap",
    "ja3",
    "ja4",
    "tls fingerprints",
    "dns anomalies",
    "investigate",
    "ip lookup",
    "address investigation",
    "server investigation",
    "notes",
    "reverse dns",
    "top attackers",
    "logs",
    "hunt",
    "saved hunts",
    "saved queries",
    "reports",
    "scheduled reports",
    "firewall alerts",
  ],
  Detections: [
    "security analytics",
    "detection rules",
    "rules",
    "hits",
    "overview",
    "settings",
    "sigma",
    "mitre",
    "att&ck",
    "threshold",
    "new value",
    "suppressions",
    "false positive",
    "siem",
    "brute force",
    "coverage",
    "att&ck matrix",
    "technique gaps",
    "retention",
    "keep hits",
    "data retention",
    "how long",
    "behaviour",
    "behavior",
    "beaconing",
    "dns tunnelling",
    "exfiltration",
    "port scan",
    "password spraying",
    "baseline",
    "anomaly",
  ],
  Cases: [
    "case",
    "investigation",
    "evidence",
    "timeline",
    "notes",
    "tasks",
    "uploads",
    "files",
    "merge",
    "export",
    "pdf",
    "sla",
    "overdue",
    "closure",
    "lessons learned",
    "incident",
    "indicators",
    "ban",
    "open cases",
    "closed cases",
    "assigned to me",
    "settings",
  ],
  "Deploy Policies": [
    "check policy",
    "policy sets",
    "privileged",
    "latest tag",
    "allowed registries",
    "resource limits",
    "violations",
    "exceptions",
    "override",
    "guardrails",
  ],
  Assessments: [
    "configuration assessment",
    "hardening",
    "benchmark",
    "packs",
    "ssh",
    "sysctl",
    "kernel parameters",
    "sudo",
    "file permissions",
    "auditd",
    "audit rules",
    "ntp",
    "score",
    "trend",
    "exceptions",
    "waivers",
    "risk",
    "prioritization",
    "servers",
    "configuration",
    "settings",
    "kill switch",
  ],
  Hunt: [
    "threat hunting",
    "flow replay",
    "flows",
    "who talked to",
    "hunt",
    "search",
    "query",
    "saved queries",
    "pivot",
    "facets",
    "compare",
    "time compare",
    "export",
    "csv",
    "query to rule",
    "make a rule",
    "events",
    "traffic",
    "flows",
    "logs",
    "audit trail",
    "file changes",
  ],
  Secrets: [
    "secrets management",
    "secret inventory",
    "passwords",
    "tokens",
    "api keys",
    "reveal secret",
    "usage map",
    "unused secrets",
    "expiring secrets",
    "rotate secrets",
    "rotation",
  ],
  "Secret Scanning": [
    "secrets",
    "secrets in logs",
    "leaked credentials",
    "tokens",
    "api keys",
    "passwords",
    "private keys",
    "redact",
    "mask at ingest",
    "repository scan",
    "findings",
    "settings",
  ],
  "Security Reports": [
    "security digest",
    "weekly report",
    "digest",
    "top rules",
    "mean time to acknowledge",
    "mtta",
    "exposure delta",
    "vulnerability burn-down",
    "burn down",
    "sent",
    "schedule",
    "markdown",
    "csv",
  ],
  "Kill Switches": [
    "kill all",
    "emergency stop",
    "stop everything",
    "panic button",
    "pause automations",
    "stop agents",
  ],
  "File Integrity": [
    "fim",
    "file integrity monitoring",
    "changes",
    "baseline",
    "hashes",
    "ssh keys",
    "authorized_keys",
    "cron",
    "systemd",
    "sudoers",
    "users",
    "kernel modules",
    "privileged containers",
    "host sensors",
    "servers",
    "settings",
    "kill switch",
  ],
  CrowdSec: [
    "decisions",
    "bouncers",
    "lapi",
    "ban",
    "allowlist",
    "hub",
    "scenarios",
  ],
  "Intrusion protection": [
    "blocked",
    "never ban",
    "bans",
    "fail2ban",
    "crowdsec",
  ],
  Marketplace: ["plugins", "extensions"],
  API: ["tokens", "openapi", "keys"],
  Registries: ["docker registry", "images"],
  "Git repositories": ["git", "repos"],
  "Shared configuration": ["variables", "secrets", "env"],
  Shares: ["file sharing", "sftp", "webdav", "folders", "grants", "share"],
  "Share Users": ["file sharing", "partners", "external", "sftp", "ssh keys"],
  Protocols: [
    "file sharing",
    "sftp",
    "scp",
    "ssh",
    "host key",
    "port 2222",
    "file share page",
  ],
  "File Connections": [
    "file sharing",
    "sftp",
    "ftps",
    "webdav",
    "gateway",
    "remote",
    "client",
  ],
  "Status pages": ["public", "uptime"],
  Monitors: ["uptime", "checks", "ping"],
  Incidents: ["outages", "status"],
  Runbooks: ["playbooks", "checklists", "how to"],
  Spaces: ["docs", "pages", "knowledge base", "documentation", "handbook"],
  "CI pipelines": [
    "gitlab",
    "github actions",
    "workflow runs",
    "build status",
    "failed job",
    "job log",
  ],
  "Delivery metrics": [
    "deployment frequency",
    "lead time",
    "change failure rate",
    "time to restore",
    "mean time to recovery",
    "dora",
    "engineering metrics",
  ],
  "Change calendar": [
    "freeze",
    "change freeze",
    "maintenance",
    "override",
    "change window",
  ],
  "Recent changes": [
    "what changed",
    "timeline",
    "history",
    "deploys",
    "restarts",
    "audit",
  ],
};

// Observe pages have their own links, #observe/<slug>, which may carry the
// page's state after "?" (Explore keeps its queries there).
export const observeSlugs: Record<string, Page> = {
  explore: "Explore",
  metrics: "Metrics browser",
  logs: "Logs browser",
  traces: "Traces",
  profiles: "Profiles",
  queries: "Query Library",
  rules: "Alert rules",
  silences: "Silences",
  policies: "Notification policies",
  slos: "SLOs",
  errors: "Errors",
  "web-analytics": "Web analytics",
  "network-quality": "Network quality",
  datasources: "Data sources",
  ingestion: "Ingestion",
  storage: "Telemetry storage",
  correlations: "Correlations",
  snapshots: "Snapshots",
  snapshot: "Snapshots",
  migration: "Grafana migration",
};

// pageHash is the link of a page: #observe/<slug> for Observe pages, and
// #settings for Settings, whose categories are #settings/<category>
// (lib/settings-catalog.ts).
export function pageHash(p: Page) {
  if (p === "Settings") return "#settings";
  const slug = Object.keys(observeSlugs).find(
    (s) => observeSlugs[s] === p && s !== "snapshot",
  );
  return slug ? "#observe/" + slug : "#" + encodeURIComponent(p);
}
// The person's own sign-in settings (settingsHash("account", "sign-in"):
// this file imports nothing from the settings catalogue).
const signInSettings = "#settings/account?card=sign-in";
/** A provider link's outcome (?auth=linked or link-â€¦), shown on Account &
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

/** The page link of an address people can type or pass on: /welcome, and
 * /tour/<id> for a tour (docs/ONBOARDING.md). null for any other. */
export function friendlyHash(path: string): string | null {
  if (/^\/welcome\/?$/.test(path)) return "#Welcome";
  const tour = /^\/tour\/([a-z0-9][a-z0-9.:-]{0,79})\/?$/.exec(path);
  return tour ? "#Welcome?tour=" + encodeURIComponent(tour[1]) : null;
}

/** Turns such an address into its page link before the app reads it. */
export function followFriendlyPath() {
  const hash = friendlyHash(location.pathname);
  if (hash) history.replaceState(null, "", "/" + hash);
  // Linking a provider ends on the person's sign-in settings, which show
  // the outcome from the address.
  if (isLinkOutcome(new URLSearchParams(location.search).get("auth")))
    history.replaceState(
      null,
      "",
      location.pathname + location.search + signInSettings,
    );
}

// pageFromLocation reads the page the address names; an address that names
// no page opens Overview underneath (App shows Page Not Found over it, see
// unknownHash).
export function pageFromLocation(): Page {
  return routeFromLocation() ?? "Overview";
}

// unknownHash is the address's fragment when it names no page, else null.
// Detail, Wiki and shared-run links are read elsewhere: check them first.
export function unknownHash(): string | null {
  return routeFromLocation() === null ? location.hash : null;
}

function routeFromLocation(): Page | null {
  if (isLinkOutcome(new URLSearchParams(location.search).get("auth")))
    return "Settings";
  if (location.hash.startsWith("#plugin/")) return "Plugin";
  // A dashboard's link: #dashboard/<slug>.
  if (location.hash.startsWith("#dashboard/")) return "Dashboard";
  // A monitor's page opens over the Monitors list.
  if (location.hash.startsWith("#monitor/")) return "Monitors";
  // A Runbook (#runbook/<id>) or a run of one (#runbook-run/<n>).
  if (/^#runbook(-run)?\//.test(location.hash)) return "Runbooks";
  // A Docs space or page (#docs/<space>/<path>) opens over Spaces.
  if (location.hash.startsWith("#docs/")) return "Spaces";
  // A Work issue (#work/<KEY>) opens over Issues.
  if (location.hash.startsWith("#work/")) return "Issues";
  // A Work project: the page of the tab its link names.
  if (/^#work-project(\/|$)/.test(location.hash)) {
    const route = workRoute(location.hash);
    return route
      ? workTabs.find((t) => t.id === route.tab)!.page
      : "Work projects";
  }
  // An incident's page opens over the Incidents list.
  if (location.hash.startsWith("#incident/")) return "Incidents";
  // A status page's editor opens over the Status pages list.
  if (location.hash.startsWith("#page/")) return "Status pages";
  // The inventory: #inventory/map is the service map, #inventory/asset/<id>
  // an asset page; Resources was replaced by Inventory (decision 6).
  if (location.hash.startsWith("#inventory/map")) return "Service map";
  if (location.hash.startsWith("#inventory/hardware")) return "Hardware";
  if (location.hash.startsWith("#inventory")) return "Inventory";
  // Readiness: #readiness/<id> is a service's scorecard.
  if (/^#readiness([/?]|$)/i.test(location.hash)) return "Readiness";
  if (/^#deploy-policies([/?]|$)/i.test(location.hash))
    return "Deploy Policies";
  // Settings: #settings, #settings/<category>, and the older #Settings.
  if (/^#settings(\/|\?|$)/i.test(location.hash)) return "Settings";
  if (location.hash.startsWith("#observe/")) {
    const slug = location.hash.slice("#observe/".length).split(/[/?]/)[0];
    return observeSlugs[slug] ?? "Explore";
  }
  try {
    // A page may keep its own state after "?", as Executions keeps filters.
    const value = decodeURIComponent(location.hash.slice(1).split("?")[0]);
    if (value === "Resources") return "Inventory";
    // Builders were renamed Build runners (Automation v2, open question A2).
    if (value === "Builders") return "Build runners";
    // Alerters and their deliveries moved from Alerts to Notifications.
    if (value === "Alerters") return "Channels";
    if (value === "Alert deliveries") return "Deliveries";
    if (value === "Alerts") {
      const tab = new URLSearchParams(location.hash.split("?")[1] ?? "").get(
        "tab",
      );
      if (tab === "alerters" || tab === "channels") return "Channels";
      if (tab === "deliveries") return "Deliveries";
    }
    if (value === "Notifications") return "Notifications overview";
    if (value === "Settings" || Object.hasOwn(pageAreas, value))
      return value as Page;
  } catch {
    /* An invalid fragment names no page. */
    return null;
  }
  // No fragment opens Overview; any other names no page.
  return /^#?$/.test(location.hash) ? "Overview" : null;
}

// pluginFromLocation reads an installed plugin's page link,
// #plugin/<id>/<tab>, optionally ?detail=<row key> to open one row's
// detail (plugin API 5), and ?connection=<id> to choose a connection
// (plugin API 17).
export function pluginFromLocation(): {
  id: string;
  tab: string;
  detail?: string;
  connection?: string;
} | null {
  if (!location.hash.startsWith("#plugin/")) return null;
  try {
    const [path, search = ""] = location.hash.slice(1).split("?");
    const [, id, tab] = path.split("/").map(decodeURIComponent);
    const params = new URLSearchParams(search),
      detail = params.get("detail") ?? undefined,
      connection = params.get("connection") ?? undefined;
    return id
      ? {
          id,
          tab: tab ?? "",
          ...(detail ? { detail } : {}),
          ...(connection ? { connection } : {}),
        }
      : null;
  } catch {
    return null;
  }
}

export const pluginHash = (id: string, tab = "") =>
  "#plugin/" +
  encodeURIComponent(id) +
  (tab ? "/" + encodeURIComponent(tab) : "");

// Resource pages have their own links: #server/<environment>/<tab>,
// #stack/<stack>/<tab>, #container/<environment>/<name>/<tab> and
// #ssh/<SSH Server>/<tab>. Their list page stays open underneath, so Back
// returns to it as it was.
export type Detail =
  | { kind: "server"; environment: string; tab: string }
  | { kind: "stack"; stack: string; tab: string }
  | { kind: "ssh"; server: string; tab: string }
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
  ssh: "Servers",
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
  if (kind === "ssh" && a) return { kind, server: a, tab: b || "files" };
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
        : d.kind === "ssh"
          ? [d.kind, d.server, d.tab]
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

// The parts of a workspace whose sidebar is long. A page's part is named
// above the first page of it.
const groups: readonly (readonly [string, readonly Page[]])[] = [
  [
    "Operations",
    [
      "Business contracts",
      "Business quotes",
      "Business service catalogue",
      "Business purchasing",
      "Business stock",
      "Business expenses",
      "Business invoices",
      "Business margin",
      "Business budgets",
    ],
  ],
  [
    "People",
    [
      "Business my page",
      "Business directory",
      "Business leave",
      "Business joining and leaving",
      "Business time sheets",
      "Business equipment",
      "Business policies and news",
      "Business personal data",
    ],
  ],
];

/** pageGroup names the part of its workspace a page is in, or "". */
export const pageGroup = (page: Page | undefined) =>
  (page && groups.find(([, pages]) => pages.includes(page))?.[0]) ?? "";
