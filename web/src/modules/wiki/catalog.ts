import { titleCase, type Page } from "../../lib/workspaces";

// The Wiki is built from the repository's own documentation: every
// docs/*.md file (and the README as the introduction) is read at build
// time, so the Wiki always matches the release it ships in.
//
// Audit of docs/ (2026-10-27). These are written for the people who build
// WeManageIt, not for the people who run it, so the Wiki leaves them out:
// - FEATURE-CHECKLIST.md: the roadmap tracker of WMI item IDs and status.
// - VERIFICATION.md: the dated log of test evidence behind each feature.
// - AUTOMATION-DESIGN-PLAN.md: a design contract that is partly proposed;
//   shown as documentation it would describe features that do not exist.
// - SECURITY-SCAN.md: the maintainers' SAST triage notes.
// docs/flow-nodes/*.md, the reference page of each Flow node, are read too
// and listed under Flow Nodes; their slugs keep the folder (flow-nodes-if).
// docs/design (design references and prototypes), docs/examples (sample
// files, shown as file references) and docs/openapi.json (the API page is
// its reader) are not Markdown pages and are not read.
const sources = {
  ...import.meta.glob<string>(
    [
      "../../../../docs/*.md",
      "!**/FEATURE-CHECKLIST.md",
      "!**/VERIFICATION.md",
      "!**/AUTOMATION-DESIGN-PLAN.md",
      "!**/SECURITY-SCAN.md",
    ],
    { query: "?raw", import: "default", eager: true },
  ),
  ...import.meta.glob<string>("../../../../docs/flow-nodes/*.md", {
    query: "?raw",
    import: "default",
    eager: true,
  }),
  ...import.meta.glob<string>("../../../../README.md", {
    query: "?raw",
    import: "default",
    eager: true,
  }),
};

type Entry = {
  file: string;
  // The short name in the index, matching the page it documents.
  label: string;
  pages?: Page[];
};
type SectionSpec = { title: string; entries: Entry[] };

// Sections follow the workspace areas, so a page's documentation is where
// its page is. A new doc that is neither listed nor excluded still appears,
// under More, so nothing written is ever missing from the Wiki.
const specs: SectionSpec[] = [
  {
    title: "Getting started",
    entries: [
      { file: "README.md", label: "Introduction", pages: ["Overview"] },
      { file: "ARCHITECTURE.md", label: "Architecture" },
      {
        file: "CONNECTIONS.md",
        label: "Connection methods",
        pages: ["Environments"],
      },
      { file: "AGENT-SETUP.md", label: "Agent setup", pages: ["Servers"] },
      { file: "DEPLOYMENT.md", label: "Deploying Core" },
      { file: "NATIVE.md", label: "Native installation" },
      { file: "UPGRADES.md", label: "Upgrades" },
      { file: "LIVE-UPDATES.md", label: "Live Updates" },
      { file: "RELEASES.md", label: "Releases and images" },
      {
        file: "HIGH-AVAILABILITY.md",
        label: "High availability",
        pages: ["Settings"],
      },
    ],
  },
  {
    title: "Dashboard",
    entries: [
      {
        file: "DASHBOARDS.md",
        label: "Dashboards",
        pages: ["Dashboard", "Manage dashboards"],
      },
    ],
  },
  {
    title: "Overview",
    entries: [
      {
        file: "RESOURCES.md",
        label: "Resource organization",
        pages: ["Resources"],
      },
      { file: "SEARCH.md", label: "Search everything", pages: ["Search"] },
      { file: "ALERTS.md", label: "Alerts", pages: ["Alerts"] },
      { file: "COST.md", label: "Cost", pages: ["Cost"] },
      { file: "NOTIFICATION-RECIPES.md", label: "Notification recipes" },
      { file: "AUDIT.md", label: "Audit trail", pages: ["Activity"] },
      { file: "TRACING.md", label: "Tracing and OpenTelemetry" },
      {
        file: "LOGS.md",
        label: "Logs and inspection",
        pages: ["Service logs"],
      },
      { file: "METRICS.md", label: "Prometheus metrics" },
    ],
  },
  {
    title: "Infrastructure",
    entries: [
      {
        file: "INVENTORY.md",
        label: "Inventory and service map",
        pages: ["Inventory", "Service map", "Hardware"],
      },
      { file: "CONTAINERS.md", label: "Containers", pages: ["Containers"] },
      { file: "STACKS.md", label: "Compose stacks", pages: ["Compose stacks"] },
      { file: "IMAGES.md", label: "Images", pages: ["Images"] },
      {
        file: "IMAGE-UPDATES.md",
        label: "Image updates",
        pages: ["Image updates"],
      },
      { file: "NETWORKS.md", label: "Networks", pages: ["Networks"] },
      { file: "VOLUMES.md", label: "Volumes", pages: ["Volumes"] },
      { file: "TERMINALS.md", label: "Terminals", pages: ["Terminals"] },
      { file: "HOSTS.md", label: "Hosts", pages: ["Hosts"] },
      {
        file: "MONITORING.md",
        label: "Monitoring",
        pages: ["Monitoring", "Infrastructure overview"],
      },
      { file: "FLEETS.md", label: "Fleets and Edge", pages: ["Fleets"] },
      {
        file: "TEMPLATES.md",
        label: "App templates",
        pages: ["App templates"],
      },
      { file: "MOVES.md", label: "Moving workloads" },
      { file: "KUBERNETES.md", label: "Kubernetes", pages: ["Kubernetes"] },
      {
        file: "KUBERNETES-PROTECTION.md",
        label: "Kubernetes volume protection",
      },
      { file: "SWARM.md", label: "Docker Swarm", pages: ["Docker Swarm"] },
      { file: "PROXMOX.md", label: "Proxmox VE", pages: ["Proxmox"] },
      {
        file: "AZURE-CONTAINERS.md",
        label: "Azure containers",
        pages: ["Azure containers"],
      },
      { file: "PODMAN.md", label: "Podman" },
    ],
  },
  {
    title: "Automation",
    entries: [
      {
        file: "WORKSPACES.md",
        label: "Automation workspaces",
        pages: ["Workspace home", "Folders", "Trash", "Workspace settings"],
      },
      {
        file: "ACTIONS.md",
        label: "Actions",
        pages: ["Actions", "Dependencies"],
      },
      { file: "SCRIPT-ISOLATION.md", label: "Script isolation" },
      { file: "FLOWS.md", label: "Flows", pages: ["Flows"] },
      { file: "FLOWS-BUILDER.md", label: "Getting started with Flows" },
      { file: "FLOWS-WMI-NODES.md", label: "WeManageIt Nodes" },
      { file: "CREDENTIALS.md", label: "Credentials" },
      { file: "PROCEDURES.md", label: "Procedures", pages: ["Procedures"] },
      { file: "RUNBOOKS.md", label: "Runbooks", pages: ["Runbooks"] },
      { file: "SCHEDULES.md", label: "Schedules", pages: ["Schedules"] },
      { file: "TRIGGERS.md", label: "Triggers", pages: ["Triggers"] },
      { file: "APPROVALS.md", label: "Approvals", pages: ["Approvals"] },
      {
        file: "CHANGE-CALENDAR.md",
        label: "Change Calendar",
        pages: ["Change calendar"],
      },
      { file: "HTTP-ROUTES.md", label: "HTTP routes", pages: ["HTTP routes"] },
      { file: "APPS.md", label: "Apps", pages: ["Apps"] },
      {
        file: "AUTOMATION-RESOURCES.md",
        label: "Connection resources",
        pages: ["Connections"],
      },
      {
        file: "AUTOMATION-STORAGE.md",
        label: "Workspace storage",
        pages: ["Storage"],
      },
      {
        file: "AUTOMATION-DATA-TABLES.md",
        label: "Data tables",
        pages: ["Data tables"],
      },
      { file: "FLOWS-AI.md", label: "AI in Flows", pages: ["AI usage"] },
      { file: "FLOW-EVALUATIONS.md", label: "Flow evaluations" },
      { file: "FLOW-INSIGHTS.md", label: "Flow Insights" },
      { file: "FLOWS-RAG.md", label: "Retrieval in Flows" },
      { file: "flow-nodes/README.md", label: "Flow Node Reference" },
      {
        file: "AUTOMATION-PIPELINES.md",
        label: "Pipelines",
        pages: ["Pipelines"],
      },
      { file: "JOBS.md", label: "Jobs and executions", pages: ["Executions"] },
      { file: "WORKERS.md", label: "Workers", pages: ["Workers"] },
      {
        file: "DELIVERY.md",
        label: "Versions and promotion",
        pages: ["Versions", "Changes & promotion", "Delivery settings"],
      },
      { file: "CHECKOUTS.md", label: "Checkouts", pages: ["Checkouts"] },
      { file: "BUILDS.md", label: "Image builds", pages: ["Image builds"] },
      { file: "BUILDERS.md", label: "Build runners", pages: ["Build runners"] },
      {
        file: "GITOPS.md",
        label: "Resource syncs",
        pages: ["Resource syncs"],
      },
      {
        file: "GITOPS-AUTOMATION.md",
        label: "GitOps automation",
        pages: ["GitOps automation"],
      },
    ],
  },
  {
    title: "Backup & recovery",
    entries: [
      {
        file: "BACKUP-POLICIES.md",
        label: "Backup policies",
        pages: ["Backups"],
      },
      { file: "BACKUP-ADMINISTRATION.md", label: "Backup administration" },
      { file: "BACKUPS.md", label: "Database backup and restore" },
      { file: "DISASTER-RECOVERY.md", label: "Disaster recovery" },
      { file: "PBS.md", label: "Proxmox Backup Server (plugin)" },
    ],
  },
  {
    title: "Security & access",
    entries: [
      {
        file: "AUTHENTICATION.md",
        label: "Authentication and sign-in",
        pages: ["Identity & access", "Security"],
      },
      { file: "PERMISSIONS.md", label: "Permissions and groups" },
      { file: "TLS.md", label: "TLS and environment security" },
      { file: "TELEPORT.md", label: "Teleport" },
      { file: "FAIL2BAN.md", label: "Fail2ban", pages: ["Fail2ban"] },
      {
        file: "VULNERABILITIES.md",
        label: "Vulnerabilities",
        pages: ["Vulnerabilities", "Software"],
      },
      {
        file: "COMPLIANCE.md",
        label: "Compliance and drift",
        pages: ["Compliance"],
      },
    ],
  },
  {
    title: "Integrations",
    entries: [
      { file: "REGISTRIES.md", label: "Registries", pages: ["Registries"] },
      { file: "GIT.md", label: "Git integration", pages: ["Git repositories"] },
      { file: "WEBHOOKS.md", label: "Git webhooks", pages: ["Git webhooks"] },
      {
        file: "SHARED-CONFIGURATION.md",
        label: "Shared configuration",
        pages: ["Shared configuration"],
      },
      { file: "PANGOLIN.md", label: "Pangolin" },
      {
        file: "PLUGINS.md",
        label: "Plugins and the Marketplace",
        pages: ["Marketplace", "Plugin"],
      },
      { file: "ADDONS.md", label: "Core add-ons" },
      {
        file: "IMPORT.md",
        label: "Import from Komodo, Portainer or Uptime Kuma",
        pages: ["Import", "Uptime import"],
      },
    ],
  },
  {
    title: "Websites",
    entries: [
      {
        file: "WEBSITES.md",
        label: "Websites",
        pages: [
          "Sites",
          "Content",
          "Assets",
          "Code",
          "Preview",
          "Changes",
          "Releases",
          "Onboarding report",
        ],
      },
    ],
  },
  {
    title: "Web views",
    entries: [
      {
        file: "WEB-VIEWS.md",
        label: "Web views",
        pages: ["Boards", "Web apps", "Embed policy"],
      },
    ],
  },
  {
    title: "Status",
    entries: [
      {
        file: "STATUS.md",
        label: "Uptime monitoring",
        pages: [
          "Status overview",
          "Monitors",
          "Maintenance",
          "Docker sockets",
          "Vantage points",
          "Status settings",
        ],
      },
      {
        file: "STATUS-PAGES.md",
        label: "Status pages",
        pages: ["Status pages", "Status page incidents"],
      },
    ],
  },
  {
    title: "Incidents",
    entries: [
      {
        file: "INCIDENTS.md",
        label: "Incidents and on-call",
        pages: [
          "Incidents overview",
          "Incidents",
          "On-call",
          "Escalation policies",
          "My on-call",
          "Incident reports",
          "Incident rules",
          "Inbound integrations",
          "Incident settings",
        ],
      },
    ],
  },
  {
    title: "Observe",
    entries: [
      {
        file: "OBSERVABILITY.md",
        label: "Observe",
        pages: [
          "Explore",
          "Metrics browser",
          "Logs browser",
          "Traces",
          "Profiles",
          "Alert rules",
          "Silences",
          "SLOs",
          "Data sources",
          "Ingestion",
          "Telemetry storage",
          "Correlations",
          "Snapshots",
        ],
      },
    ],
  },
  {
    title: "API & tools",
    entries: [
      { file: "API-INTEGRATION.md", label: "API integration", pages: ["API"] },
      { file: "API.md", label: "Management API" },
      { file: "CLI.md", label: "Command-line client" },
      { file: "CONFIGURATION.md", label: "Configuration as code" },
      { file: "OPERATOR.md", label: "Kubernetes operator" },
      { file: "CLIENTS.md", label: "Client libraries" },
      { file: "MCP.md", label: "MCP for AI tools" },
    ],
  },
];

export type Doc = {
  slug: string;
  file: string;
  // The repository path, shown as the page's source.
  path: string;
  label: string;
  title: string;
  summary: string;
  section: string;
  markdown: string;
  pages: Page[];
};
export type Section = { title: string; docs: Doc[] };

// fileOf is a source's path below docs/ (flow-nodes/if.md), or README.md.
const fileOf = (key: string) =>
  key.match(/\/docs\/(.+)$/)?.[1] ?? key.split("/").pop()!;

// plain strips inline Markdown, for summaries, search and heading anchors.
export function plain(text: string) {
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

// summaryOf is a page's first sentence of prose, for the Wiki's home.
function summaryOf(markdown: string) {
  const lines = markdown.split(/\r?\n/);
  let i = lines.findIndex((l) => l.startsWith("# ")) + 1;
  const para: string[] = [];
  for (let fence = false; i < lines.length; i++) {
    const l = lines[i].trim();
    if (/^(```|~~~)/.test(l)) fence = !fence;
    else if (fence) continue;
    else if (!l || /^(#|\||>|[-*+] |\d+\. )/.test(l)) {
      if (para.length) break;
    } else para.push(l);
  }
  const text = plain(para.join(" "));
  const first = (text.match(/^.{40,}?[.!?:](?=\s|$)/)?.[0] ?? text).replace(
    /:$/,
    ".",
  );
  return first.length > 220 ? first.slice(0, 217).trimEnd() + "…" : first;
}

const slugOf = (file: string) =>
  file === "README.md"
    ? "introduction"
    : file.replace(/\.md$/i, "").replace(/\//g, "-").toLowerCase();

const nodePage = (file: string) => file.startsWith("flow-nodes/");

function build(): { sections: Section[]; docs: Doc[] } {
  const byFile = new Map<string, string>();
  for (const [key, markdown] of Object.entries(sources))
    byFile.set(fileOf(key), markdown);
  const make = (e: Entry, section: string): Doc => {
    const markdown = byFile.get(e.file)!;
    const title =
      plain(markdown.match(/^# (.+)$/m)?.[1] ?? e.label).trim() || e.label;
    return {
      slug: slugOf(e.file),
      file: e.file,
      path: e.file === "README.md" ? "README.md" : "docs/" + e.file,
      label: titleCase(e.label),
      title,
      summary: summaryOf(markdown),
      section,
      markdown,
      pages: e.pages ?? [],
    };
  };
  const listed = new Set<string>();
  const sections: Section[] = specs.map((s) => ({
    title: titleCase(s.title),
    docs: s.entries
      .filter((e) => byFile.has(e.file))
      .map((e) => {
        listed.add(e.file);
        return make(e, titleCase(s.title));
      }),
  }));
  const titleOf = (file: string) =>
    plain(byFile.get(file)!.match(/^# (.+)$/m)?.[1] ?? file);
  const nodes = [...byFile.keys()]
    .filter((f) => nodePage(f) && !listed.has(f))
    .map((file) => make({ file, label: titleOf(file) }, "Flow Nodes"))
    .sort((a, b) => a.label.localeCompare(b.label));
  if (nodes.length) sections.push({ title: "Flow Nodes", docs: nodes });
  const more = [...byFile.keys()]
    .filter((f) => !nodePage(f) && !listed.has(f))
    .sort()
    .map((file) => {
      const heading = byFile.get(file)!.match(/^# (.+)$/m)?.[1];
      return make({ file, label: plain(heading ?? file) }, "More");
    });
  if (more.length) sections.push({ title: "More", docs: more });
  const kept = sections.filter((s) => s.docs.length);
  return { sections: kept, docs: kept.flatMap((s) => s.docs) };
}

export const { sections, docs } = build();
export const docBySlug = new Map(docs.map((d) => [d.slug, d]));
const docByFile = new Map(docs.map((d) => [d.file, d]));

// docForPage is the documentation of an application page, if it has one.
export function docForPage(page: Page) {
  return docs.find((d) => d.pages.includes(page));
}

export type Target =
  | { kind: "wiki"; slug: string; anchor: string }
  | { kind: "app"; hash: string }
  | { kind: "external"; href: string }
  | { kind: "file"; path: string };

// resolveLink turns a link in a document into where it leads: another Wiki
// page, a page of the application, the web, or a repository file the Wiki
// does not show.
export function resolveLink(href: string, from: Doc): Target {
  if (/^(https?:|mailto:)/i.test(href)) return { kind: "external", href };
  const [path, anchor = ""] = href.split("#");
  if (!path) return { kind: "wiki", slug: from.slug, anchor };
  const base = from.path.split("/").slice(0, -1);
  const parts = [...base];
  for (const p of path.split("/")) {
    if (p === "..") parts.pop();
    else if (p && p !== ".") parts.push(p);
  }
  const full = parts.join("/");
  if (full === "docs/openapi.json") return { kind: "app", hash: "#API" };
  const file = full === "README.md" ? "README.md" : full.replace(/^docs\//, "");
  const doc = docByFile.get(file);
  if (doc) return { kind: "wiki", slug: doc.slug, anchor };
  return { kind: "file", path: full };
}
