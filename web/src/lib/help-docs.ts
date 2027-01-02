// Where each help text's "Open the Guide" link leads (components/HelpTip).
//
// A help text names a topic (HelpTip's doc) and, when it explains one part
// of a page, a heading in that topic's guide (HelpTip's section). A help
// text that names no topic uses the open page's guide (pageGuide). The
// unit test (help-docs.test.ts) fails when a topic, a page or a help text
// points at a guide or a heading that does not exist.
import spec from "../modules/wiki/catalog-spec.json";
import { wikiHash } from "./wiki";

export type HelpTopic = { file: string; heading?: string };

// helpTopics: the parts of the app, by the folder their pages are in, and
// the guide that explains each (docs/<file>, at heading when given).
export const helpTopics = {
  aci: { file: "AZURE-CONTAINERS.md" },
  actions: { file: "ACTIONS.md" },
  agents: { file: "AGENT-SETUP.md" },
  ai: { file: "AI.md" },
  "ai.assistant": { file: "AI-ASSISTANT.md" },
  "ai.memory": { file: "AI-MEMORY.md" },
  "ai.yolo": { file: "YOLO-MODE.md" },
  "ai.evaluations": { file: "AI-EVALUATIONS.md" },
  "ai.local-models": { file: "AI-LOCAL-MODELS.md" },
  iac: { file: "IAC.md" },
  work: { file: "WORK.md" },
  "ai.mcp": { file: "MCP.md" },
  alerts: { file: "ALERTS.md" },
  api: { file: "API-INTEGRATION.md" },
  approvals: { file: "APPROVALS.md" },
  appcatalog: { file: "APP-CATALOG.md" },
  apps: { file: "APPS.md" },
  startpage: { file: "START-PAGE.md" },
  auth: { file: "AUTHENTICATION.md" },
  "auth.connected-apps": { file: "CONNECTED-APPS.md" },
  backups: { file: "BACKUPS.md" },
  "backups.recovery": { file: "DISASTER-RECOVERY.md" },
  builders: { file: "BUILDERS.md" },
  builds: { file: "BUILDS.md" },
  cache: { file: "CACHE.md" },
  changes: { file: "CHANGE-CALENDAR.md" },
  "recent-changes": { file: "CHANGE-TIMELINE.md" },
  chatops: { file: "CHATOPS.md" },
  hosthealth: { file: "HOST-HEALTH.md" },
  checkouts: { file: "CHECKOUTS.md" },
  cloud: { file: "CLOUD.md" },
  compliance: { file: "COMPLIANCE.md" },
  "deploy-policies": { file: "DEPLOY-POLICIES.md" },
  journeys: { file: "JOURNEYS.md" },
  "ai-sessions": { file: "AI-SESSIONS.md" },
  "agent-library": { file: "AGENT-LIBRARY.md" },
  "component-catalog": { file: "COMPONENT-CATALOG.md" },
  connections: { file: "AUTOMATION-RESOURCES.md" },
  pipelines: { file: "AUTOMATION-PIPELINES.md" },
  dbt: { file: "DBT.md" },
  containers: { file: "CONTAINERS.md" },
  costs: { file: "COST.md" },
  rightsizing: { file: "RIGHT-SIZING.md" },
  dashboard: { file: "DASHBOARDS.md" },
  databases: { file: "DATABASES.md" },
  recovery: { file: "RECOVERY.md" },
  "recovery.verify": { file: "RECOVERY.md", heading: "Verify steps" },
  delivery: { file: "DELIVERY.md" },
  "docs-workspace": { file: "DOCS-WORKSPACE.md" },
  environments: { file: "CONNECTIONS.md" },
  fail2ban: { file: "FAIL2BAN.md" },
  firewall: { file: "FIREWALL.md" },
  "network-paths": { file: "NETWORK-PATHS.md" },
  "network-quality": { file: "NETWORK-QUALITY.md" },
  "error-tracking": { file: "ERROR-TRACKING.md" },
  "web-analytics": { file: "WEB-ANALYTICS.md" },
  business: { file: "BUSINESS.md" },
  advertising: { file: "ADVERTISING.md" },
  "ci-pipelines": { file: "CI-PIPELINES.md" },
  "delivery-metrics": { file: "DELIVERY-METRICS.md" },
  "security-analytics": { file: "SECURITY-ANALYTICS.md" },
  detections: { file: "DETECTIONS.md" },
  "security-behaviour": { file: "SECURITY-BEHAVIOUR.md" },
  "file-integrity": { file: "FILE-INTEGRITY.md" },
  "kill-switches": { file: "KILL-SWITCHES.md" },
  cases: { file: "CASES.md" },
  assessments: { file: "ASSESSMENTS.md" },
  hunting: { file: "HUNTING.md" },
  secrets: { file: "SECRETS.md" },
  "secrets.master-key": { file: "MASTER-KEY.md" },
  "secrets.files": { file: "CONFIG-FILES.md" },
  "secret-scanning": { file: "SECRET-SCANNING.md" },
  "security-reports": { file: "SECURITY-REPORTS.md" },
  crowdsec: { file: "CROWDSEC.md" },
  files: { file: "FILES.md" },
  fileshare: { file: "FILE-SHARING.md" },
  tenancy: { file: "TENANTS.md" },
  fleets: { file: "FLEETS.md" },
  flows: { file: "FLOWS.md" },
  "flows.ai": { file: "FLOWS-AI.md" },
  "flows.builder": { file: "FLOWS-BUILDER.md" },
  "flows.insights": { file: "FLOW-INSIGHTS.md" },
  git: { file: "GIT.md" },
  gitops: { file: "GITOPS.md" },
  hosts: { file: "HOSTS.md" },
  imports: { file: "IMPORT.md" },
  incidents: { file: "INCIDENTS.md" },
  infrastructure: { file: "MONITORING.md" },
  inventory: { file: "INVENTORY.md" },
  network: { file: "NETWORK-INVENTORY.md" },
  devices: { file: "DEVICES.md" },
  windows: { file: "WINDOWS.md" },
  jobs: { file: "JOBS.md" },
  kubernetes: { file: "KUBERNETES.md" },
  "kubernetes.protection": { file: "KUBERNETES-PROTECTION.md" },
  marketplace: { file: "PLUGINS.md" },
  "marketplace.addons": { file: "ADDONS.md" },
  notify: { file: "NOTIFICATIONS.md" },
  observe: { file: "OBSERVABILITY.md" },
  "observe.slos": { file: "OBSERVABILITY.md", heading: "SLOs" },
  onboarding: { file: "ONBOARDING.md" },
  procedures: { file: "PROCEDURES.md" },
  readiness: { file: "READINESS.md" },
  proxmox: { file: "PROXMOX.md" },
  "proxmox.admin": { file: "PROXMOX.md", heading: "Administration" },
  "proxmox.monitoring": { file: "PROXMOX.md", heading: "Monitoring" },
  "proxmox.capacity": { file: "PROXMOX.md", heading: "Capacity" },
  "proxmox.costs": { file: "PROXMOX.md", heading: "Costs" },
  "proxmox.expose": { file: "PROXMOX.md", heading: "Expose through the proxy" },
  "proxmox.firewall": { file: "PROXMOX.md", heading: "Firewall" },
  "proxmox.network": { file: "PROXMOX.md", heading: "Network" },
  "proxmox.provisioning": { file: "PROXMOX-PROVISIONING.md" },
  "proxmox.storage": { file: "PROXMOX.md", heading: "Storage" },
  pbs: { file: "PBS.md" },
  registries: { file: "REGISTRIES.md" },
  "remote-access": { file: "REMOTE-ACCESS.md" },
  routes: { file: "HTTP-ROUTES.md" },
  runbooks: { file: "RUNBOOKS.md" },
  schedules: { file: "SCHEDULES.md" },
  search: { file: "SEARCH.md" },
  "settings.agent-certificates": { file: "TLS.md", heading: "Certificates" },
  "settings.agent-trust": { file: "TLS.md", heading: "Agent Trust" },
  "settings.audit": { file: "AUDIT.md" },
  "settings.date-time": { file: "DATE-TIME.md" },
  "settings.flows": { file: "FLOWS.md" },
  "settings.dashboard-sharing": {
    file: "DASHBOARDS.md",
    heading: "Public Dashboards",
  },
  "settings.https": { file: "TLS.md", heading: "Serving HTTPS" },
  "settings.metrics": { file: "METRICS.md" },
  "settings.opentelemetry": { file: "TRACING.md", heading: "Settings" },
  "settings.performance": { file: "PERFORMANCE.md" },
  "settings.replicas": { file: "HIGH-AVAILABILITY.md" },
  "settings.starter-kits": { file: "STARTER-KITS.md" },
  "settings.sample-data": { file: "SAMPLE-DATA.md" },
  "settings.supporter": { file: "SUPPORTER-KEY.md" },
  "settings.sections": { file: "SECTIONS.md" },
  "settings.switcher": { file: "WORKSPACE-SWITCHER.md" },
  "settings.telemetry": { file: "UPGRADES.md", heading: "Anonymous telemetry" },
  "settings.versions": { file: "UPGRADES.md", heading: "In-app upgrades" },
  "settings.workspaces": { file: "WORKSPACES.md" },
  stacks: { file: "STACKS.md" },
  status: { file: "STATUS.md" },
  "status.pages": { file: "STATUS-PAGES.md" },
  swarm: { file: "SWARM.md" },
  teleport: { file: "TELEPORT.md" },
  templates: { file: "TEMPLATES.md" },
  terminals: { file: "TERMINALS.md" },
  triggers: { file: "TRIGGERS.md" },
  updates: { file: "IMAGE-UPDATES.md" },
  updatebot: { file: "UPDATE-PROPOSALS.md" },
  supplychain: { file: "SUPPLY-CHAIN.md" },
  vulnerabilities: { file: "VULNERABILITIES.md" },
  webhooks: { file: "WEBHOOKS.md" },
  websites: { file: "WEBSITES.md" },
  webviews: { file: "WEB-VIEWS.md" },
  workers: { file: "WORKERS.md" },
  workspaces: { file: "WORKSPACES.md" },
  // The help and accessibility guide, for help on shared parts of the app.
  help: { file: "ACCESSIBILITY.md" },
} satisfies Record<string, HelpTopic>;

export type HelpTopicKey = keyof typeof helpTopics;

type SpecEntry = { file: string; pages?: string[] };
// pageGuides: each page's guide, the first guide that names the page in
// the Wiki's catalog (catalog-spec.json), unless pageGuideOverrides picks
// a better one for a page several guides name.
const pageGuideOverrides: Record<string, string> = {
  Settings: "CONFIGURATION.md",
  "Identity & access": "AUTHENTICATION.md",
  Backups: "BACKUPS.md",
};
export const pageGuides: Record<string, string> = (() => {
  const out: Record<string, string> = {};
  for (const s of spec.sections as { entries: SpecEntry[] }[])
    for (const e of s.entries) for (const p of e.pages ?? []) out[p] ??= e.file;
  return { ...out, ...pageGuideOverrides };
})();

// The page HelpTip links to when a help text names no topic. App sets it
// as pages open; Overview's guide is the introduction.
let currentPage = "Overview";
const pageListeners = new Set<() => void>();
export const setHelpPage = (page: string) => {
  if (page === currentPage) return;
  currentPage = page;
  pageListeners.forEach((l) => l());
};
export const helpPage = () => currentPage;
export const onHelpPage = (l: () => void) => {
  pageListeners.add(l);
  return () => void pageListeners.delete(l);
};

// The File Share page (files-portal) has no Wiki: its pop-ups leave the
// guide link out.
let guides = true;
export const setHelpGuides = (on: boolean) => {
  guides = on;
};
export const helpGuides = () => guides;

// plainText and headingAnchor match the Wiki's anchors (wiki/markdown.tsx
// slugger and catalog plain), without loading the Wiki.
function plainText(text: string) {
  return text
    .replace(/!?\[([^\]]*)\]\([^)]*\)/g, "$1")
    .replace(/`([^`]*)`/g, "$1")
    .replace(/(\*\*|__)(.+?)\1/g, "$2")
    .replace(/(^|[^\w*])[*_]([^*_]+)[*_](?=[^\w*]|$)/g, "$1$2")
    .replace(/<(https?:[^>]+)>/g, "$1")
    .replace(/\\([\\`*_{}[\]()#+\-.!|>~])/g, "$1")
    .replace(/&amp;/g, "&")
    .replace(/&lt;/g, "<")
    .replace(/&gt;/g, ">");
}
export const headingAnchor = (heading: string) =>
  plainText(heading)
    .toLowerCase()
    .trim()
    .replace(/[^\p{L}\p{N}\s_-]/gu, "")
    .replace(/\s/g, "-");

// docSlug is a guide's Wiki slug (wiki/catalog.ts slugOf).
export const docSlug = (file: string) =>
  file === "README.md"
    ? "introduction"
    : file.replace(/\.md$/i, "").replace(/\//g, "-").toLowerCase();

// helpTarget is where a help text's guide link leads: its topic's guide
// (at the help text's section, else the topic's heading), else the page's.
export function helpTarget(
  doc?: string,
  section?: string,
  page = currentPage,
): { file: string; heading?: string } {
  const topic = doc
    ? (helpTopics as Record<string, HelpTopic>)[doc]
    : undefined;
  if (topic) return { file: topic.file, heading: section ?? topic.heading };
  return {
    file: pageGuides[page] ?? "ACCESSIBILITY.md",
    heading: section,
  };
}

export function helpLink(doc?: string, section?: string, page?: string) {
  const t = helpTarget(doc, section, page);
  return wikiHash(docSlug(t.file), t.heading ? headingAnchor(t.heading) : "");
}
