// The Settings registry: its categories (the bar across the top of
// Settings), the cards each holds with the labels of their fields, and the
// settings that live on other pages. Settings, its filter and the command
// palette's static index (scripts/search-static.mjs, which reads this file
// with Node's type stripping, so it imports nothing) all read it.

/** What a setting applies to. */
export type SettingsScope = "browser" | "account" | "workspace" | "instance";

export const scopeLabels: Record<SettingsScope, string> = {
  browser: "This Browser",
  account: "Your Account",
  workspace: "This Workspace",
  instance: "Everyone on This Instance",
};

export type SettingsCard = {
  id: string;
  title: string;
  /** Field labels and other words the filter matches. */
  fields: string[];
  admin: boolean;
};

/** A setting on another page, linked from its category. */
export type SettingsElsewhere = {
  title: string;
  /** The page it lives on, as named in pageAreas. */
  page: string;
  /** The page's own state after "?", such as tab=policy. */
  query?: string;
  description: string;
  keywords: string[];
  admin: boolean;
};

export type SettingsCategory = {
  slug: string;
  title: string;
  intro: string;
  /** Who sees the category: everyone, or administrators only. */
  admin: boolean;
  /** Shown only in a standalone app (docs/EDITIONS.md), such as About. */
  standalone?: boolean;
  cards: SettingsCard[];
  elsewhere: SettingsElsewhere[];
};

const card = (
  id: string,
  title: string,
  fields: string[],
  admin = true,
): SettingsCard => ({ id, title, fields, admin });
const away = (
  title: string,
  page: string,
  description: string,
  keywords: string[] = [],
  query?: string,
  admin = true,
): SettingsElsewhere => ({
  title,
  page,
  description,
  keywords,
  admin,
  ...(query ? { query } : {}),
});

export const settingsCategories: SettingsCategory[] = [
  {
    slug: "general",
    title: "General",
    intro:
      "The workspace itself: its name and refresh, Automation workspaces and configuration as code.",
    admin: true,
    cards: [
      card("workspace", "Workspace", [
        "Workspace Name",
        "Refresh Interval (Seconds)",
        "Workspace Switcher",
        "instance name",
      ]),
      card("workspaces", "Workspaces Across the Instance", [
        "Automation workspaces",
        "Keep Deleted Items (Days)",
        "Colour",
        "New workspaces start with",
        "Add a Default Member",
      ]),
      card("datetime-defaults", "Date And Time Defaults", [
        "Time Zone",
        "Date Format",
        "Clock",
        "First Day Of The Week",
        "12-hour",
        "24-hour",
        "timezone",
      ]),
      card("onboarding", "Onboarding", [
        "Welcome Message",
        "Links",
        "What Opens By Itself",
        "Checklist Items",
        "Parts Of The Welcome Page",
        "What's New",
        "tours",
        "first sign-in",
        "Start Again For Everyone",
      ]),
      card("config", "Configuration as Code", [
        "Apply a Configuration",
        "export",
        "yaml",
        "plan",
      ]),
    ],
    elsewhere: [
      away(
        "Workspace Settings",
        "Workspace settings",
        "Members, groups, error handler and encryption key of each workspace.",
        ["members", "error handler", "encryption key"],
      ),
    ],
  },
  {
    slug: "account",
    title: "Your Account",
    intro: "How WeManageIt looks to you, and your own password and sign-in.",
    admin: false,
    cards: [
      card(
        "reading",
        "Appearance & Reading",
        ["Text preset", "Spacing", "Theme", "Contrast", "dark mode", "density"],
        false,
      ),
      card(
        "datetime",
        "Date And Time",
        [
          "Time Zone",
          "Date Format",
          "Clock",
          "First Day Of The Week",
          "12-hour",
          "24-hour",
          "timezone",
        ],
        false,
      ),
      card(
        "search-results",
        "Search",
        [
          "Detail",
          "Minimal",
          "Basic",
          "Standard",
          "Detailed",
          "Full",
          "Custom",
          "Choose Items",
          "search results",
        ],
        false,
      ),
      card(
        "sections",
        "Sections",
        [
          "Hide",
          "Show",
          "Hidden sections",
          "Show All Sections",
          "workspaces",
          "pages",
          "collapse sidebar",
        ],
        false,
      ),
      card(
        "switcher",
        "Workspace Switcher",
        ["New", "Classic", "workspace menu", "switch workspaces", "pinned"],
        false,
      ),
      card(
        "my-onboarding",
        "Onboarding",
        [
          "Welcome Page",
          "Setup Checklist",
          "Take The Tour",
          "What's New",
          "tours",
          "Start Again",
        ],
        false,
      ),
      card(
        "password",
        "Your Password",
        ["Current Password", "New Password", "change password"],
        false,
      ),
      card(
        "sign-in",
        "Sign-In And Security",
        [
          "Authenticator app",
          "Passkeys",
          "Recovery codes",
          "API keys",
          "Signed-in sessions",
          "Linked login methods",
          "Temporary access",
          "account security",
          "two-factor",
          "mfa",
        ],
        false,
      ),
    ],
    elsewhere: [
      away(
        "My On-Call",
        "My on-call",
        "Your contact methods and how you are paged.",
        ["contact methods", "paging", "notification rules"],
        undefined,
        false,
      ),
    ],
  },
  {
    slug: "access",
    title: "People & Access",
    intro:
      "Who can sign in, and what each role may see and do with containers.",
    admin: false,
    cards: [
      card("people", "People", [
        "New Username",
        "Initial Password",
        "Role",
        "Email for password resets",
        "Reset second factors",
        "users",
        "accounts",
      ]),
      card("containers", "Container Access", [
        "Allow administrators to remove containers",
        "Who Can Read Logs",
        "Who Can Inspect Containers",
        "Never reveal environment values in inspections",
        "logs role",
      ]),
      card(
        "boundaries",
        "Access Boundaries",
        ["Administrator", "Operator", "Viewer", "roles"],
        false,
      ),
    ],
    elsewhere: [
      away(
        "Sign-In Providers",
        "Identity & access",
        "SSO, OIDC, SAML and LDAP providers, and sign-in settings.",
        ["sso", "oidc", "saml", "ldap", "public address"],
        "tab=providers",
      ),
      away(
        "Sections For Everyone",
        "Identity & access",
        "Always Shown, Always Hidden or User's Choice for each workspace and page, per person, group or instance.",
        ["hide sections", "always hidden", "always shown", "master control"],
        "tab=sections",
      ),
      away(
        "Groups & Permissions",
        "Identity & access",
        "Groups, resource permissions and role templates.",
        ["groups", "permissions", "role templates"],
        "tab=access",
      ),
      away(
        "Security Policy",
        "Identity & access",
        "Session length, required factors, step-up and emergency access.",
        ["session", "idle", "step-up", "passwordless", "elevation"],
        "tab=policy",
      ),
      away(
        "Service Accounts",
        "Identity & access",
        "Machine identities and trusted JWT issuers.",
        ["jwt", "machine"],
        "tab=services",
      ),
      away(
        "Invitations",
        "Identity & access",
        "Invite people by email.",
        ["invite"],
        "tab=invitations",
      ),
    ],
  },
  {
    slug: "security",
    title: "Security",
    intro:
      "Certificates, agent trust, Teleport, encryption and the audit trail.",
    admin: true,
    cards: [
      card("https", "HTTPS Certificate", [
        "Public Names",
        "Contact Email (Optional)",
        "Hostnames and Addresses",
        "Certificate (PEM)",
        "Private Key (PEM)",
        "tls",
        "ssl",
        "acme",
        "let's encrypt",
      ]),
      card("agent-trust", "Agent Trust", [
        "certificate authority",
        "system roots",
        "agents",
      ]),
      card("docker-restriction", "Docker Restriction", [
        "docker-restricted",
        "privileged containers",
        "host paths",
        "Check Connected Servers",
        "agents",
      ]),
      card("agent-certificates", "Agent Certificates", [
        "certificate authorities",
        "step-ca",
        "renewal",
        "retire",
        "agents",
      ]),
      card("teleport", "Teleport", [
        "Connect Cluster",
        "access requests",
        "terminals",
        "nodes",
        "approval rules",
        "audit log",
      ]),
      card("encryption", "Encryption", [
        "at rest",
        "in transit",
        "keys",
        "vault",
      ]),
      card("audit-retention", "Recording and Retention", [
        "Keep Entries for (Days)",
        "audit",
        "activity",
      ]),
      card("audit-forwarding", "Forwarding to Syslog and SIEM", [
        "audit",
        "syslog",
        "siem",
        "destination",
      ]),
    ],
    elsewhere: [
      away(
        "Vulnerability Scanning",
        "Vulnerabilities",
        "Automatic scans, their scope and the advisory database.",
        ["trivy", "advisory", "scan"],
      ),
      away(
        "Compliance Settings",
        "Compliance",
        "Scan, TLS and drift intervals, and how long results are kept.",
        ["drift", "scan interval"],
      ),
      away(
        "Secret Backends",
        "Shared configuration",
        "HashiCorp Vault and other external secret managers.",
        ["vault", "secrets"],
      ),
      away(
        "Activity",
        "Activity",
        "The audit log itself and its chain verification.",
        ["audit log", "verify"],
      ),
    ],
  },
  {
    slug: "notifications",
    title: "Notifications",
    intro:
      "How WeManageIt sends mail. Channels and deliveries live in the Notifications workspace.",
    admin: true,
    cards: [
      card("mail", "Mail Server", [
        "SMTP Host",
        "Port",
        "Security",
        "SMTP Username",
        "SMTP Password",
        "Sender",
        "Send a test message",
        "email",
      ]),
    ],
    elsewhere: [
      away(
        "Channels",
        "Channels",
        "Slack, Discord, Telegram, ntfy, email and webhook destinations for alerts.",
        ["slack", "discord", "telegram", "ntfy", "webhook", "alerters"],
      ),
      away(
        "Deliveries",
        "Deliveries",
        "Messages sent through Channels, retries and failures.",
        ["retry", "failed notifications"],
      ),
      away(
        "Incident Settings",
        "Incident settings",
        "Grouping and reopen windows, acknowledgement links, push confirmation, office hours and retention.",
        ["paging", "acknowledge", "office hours", "off-hours"],
      ),
      away(
        "Push Notifications",
        "Notification settings",
        "Push to browsers and phones: on or off, contact and keys.",
        ["push", "browser", "phone", "vapid"],
      ),
      away(
        "Incident Rules",
        "Incident rules",
        "Which alerts open incidents, and who is paged.",
        ["routing", "critical alerts"],
      ),
      away(
        "Status Settings",
        "Status settings",
        "Check history, custom domains and the Alerters new monitors use.",
        ["uptime", "monitors", "domains"],
      ),
    ],
  },
  {
    slug: "flows",
    title: "Flows",
    intro:
      "Where graph Flows keep the files in their items, and which private hosts they may call.",
    admin: true,
    cards: [
      card("flow-binary", "Binary Data", [
        "Store",
        "Core's disk",
        "S3 Backup Repository",
        "Prefix",
        "Largest File (MiB)",
        "Files One Run May Write (MiB)",
        "Test Store",
        "files",
        "uploads",
        "retention",
      ]),
      card("flow-hosts", "Private Hosts", [
        "Allowed Private Hosts",
        "HTTP Request",
        "private network",
      ]),
    ],
    elsewhere: [],
  },
  {
    slug: "observability",
    title: "Observability",
    intro:
      "What Core reports about itself: traces, metrics and anonymous telemetry.",
    admin: true,
    cards: [
      card("opentelemetry", "OpenTelemetry", [
        "Collector Endpoint",
        "Service Name",
        "Sample Traces (%)",
        "otel",
        "traces",
        "headers",
      ]),
      card("metrics", "Prometheus Metrics", [
        "New Scrape Token",
        "Allowed Networks",
        "scrape",
        "prometheus",
      ]),
      card("telemetry", "Anonymous Telemetry", ["Collector", "usage"]),
      card("dashboard-sharing", "Dashboard Sharing", [
        "grafana.com",
        "Grafana dashboard ID",
        "Public dashboards",
        "Public links",
        "Server-side rendering",
        "PNG",
        "PDF",
        "Renderer",
      ]),
    ],
    elsewhere: [
      away(
        "Telemetry Storage",
        "Telemetry storage",
        "Retention, engines, thresholds and live updates for metrics, logs and traces.",
        [
          "retention",
          "engines",
          "live updates",
          "live data",
          "refresh",
          "collection interval",
          "freshness",
          "streaming",
        ],
      ),
      away(
        "Service Logs",
        "Service logs",
        "How long Core and worker logs are kept, and their archive.",
        ["log retention", "archive", "s3"],
      ),
      away(
        "Monitoring",
        "Monitoring",
        "How often Server metrics are collected, and for how long they are kept.",
        ["collection interval", "metrics retention"],
      ),
    ],
  },
  {
    slug: "search",
    title: "Search",
    intro: "The search index: its health, rebuilds and auditing.",
    admin: true,
    cards: [
      card("search", "Search", [
        "index",
        "rebuild",
        "reindex",
        "audit query",
        "search text",
      ]),
    ],
    elsewhere: [],
  },
  {
    slug: "platform",
    title: "Updates & Platform",
    intro:
      "Core and agent versions, Core replicas, the performance layer, and platform settings on other pages.",
    admin: true,
    cards: [
      card("versions", "Versions", [
        "upgrade",
        "update",
        "release",
        "Release Feed",
        "Access Token",
        "agent upgrades",
      ]),
      card("replicas", "Core Replicas", ["high availability", "ha", "cluster"]),
      card("starter-kits", "Starter Kits", [
        "template",
        "dashboard",
        "alert rules",
        "game",
        "docker",
      ]),
      card("sample-data", "Sample Data", ["demo", "example", "try", "tour"]),
      card("supporter", "Supporter Key", ["badge", "licence", "license"]),
      card("performance", "Performance", [
        "valkey",
        "cache",
        "speed",
        "batching",
        "kept results",
        "rate limit",
        "duplicates",
      ]),
    ],
    elsewhere: [
      away(
        "Execution Queue",
        "Executions",
        "Concurrency, timeouts, pausing and how long executions are kept.",
        ["queue", "concurrency", "timeout"],
      ),
      away(
        "Dependencies",
        "Dependencies",
        "Private package registries and the dependency cache.",
        ["registries", "cache"],
      ),
      away(
        "Terminals",
        "Terminals",
        "Whether terminals are on, the default shell and idle timeout.",
        ["shell", "idle"],
      ),
      away(
        "Image Updates",
        "Image updates",
        "Automatic image checks, their interval and notifications.",
        ["auto-check", "interval"],
      ),
      away(
        "Supply Chain",
        "Supply chain",
        "Trusted signers, deployment rules, licences and base images.",
        ["signature", "licence", "vex"],
      ),
      away(
        "Update Proposals",
        "Update proposals",
        "Public registries, notifications, sources and update rules.",
        ["merge request", "version", "ignore"],
      ),
      away(
        "Host Package Plans",
        "Hosts",
        "Maintenance windows and reboot timing for package updates.",
        ["maintenance window", "reboot"],
      ),
      away(
        "Proxmox Guest Updates",
        "Proxmox",
        "Second approver, windows and health checks for guest updates.",
        ["approver", "guests"],
      ),
      away(
        "Inventory Sources",
        "Inventory",
        "Collection interval, inference, DNS enrichment and ownership rules.",
        ["dns", "warranty", "owner"],
        "tab=settings",
      ),
      away(
        "Devices",
        "Devices",
        "Self-service enrolment, reports, remote assistance and patch approval.",
        ["workstations", "remote assistance", "install code", "warranty"],
      ),
      away(
        "Network Discovery",
        "Network inventory",
        "What agents and cloud accounts report, how often, and who approves DNS changes.",
        ["ipam", "dns", "prefixes", "neighbours"],
      ),
      away(
        "App Publishing",
        "Apps",
        "Whether apps may be published to anyone without signing in.",
        ["anonymous", "public"],
      ),
      away(
        "Embed Policy",
        "Embed policy",
        "What people may embed in web views.",
        ["web views", "iframe"],
      ),
      away(
        "Marketplace Catalogs",
        "Marketplace",
        "Plugin catalogs and their access tokens.",
        ["plugins", "catalog"],
      ),
    ],
  },
  {
    slug: "about",
    title: "About",
    intro: "Which app this is, and how it relates to WeManageIt.",
    admin: false,
    standalone: true,
    cards: [
      card(
        "about",
        "About",
        ["edition", "upgrade", "full WeManageIt", "part of WeManageIt"],
        false,
      ),
    ],
    elsewhere: [],
  },
];

/** scopeOf is what a card's settings apply to: Your Account holds a
 * person's own, except how pages read, which the browser keeps; every other
 * category is the instance's. */
export function scopeOf(card: string): SettingsScope {
  if (card === "reading") return "browser";
  const c = settingsCategories.find((x) => x.cards.some((y) => y.id === card));
  return c?.slug === "account" ? "account" : "instance";
}

// The module a card needs (an edition's module ID, docs/EDITIONS.md): a
// standalone app that does not serve it leaves the card out.
const cardModules: Record<string, string> = {
  "starter-kits": "templates",
  "sample-data": "sampledata",
  workspaces: "workspaces",
  config: "instanceconfig",
  containers: "containers",
  teleport: "teleport",
  "agent-certificates": "stepca",
  "flow-binary": "flows",
  "flow-hosts": "flows",
  "dashboard-sharing": "observability",
  search: "search",
  "search-results": "search",
};

/** Who is looking: only administrators see administrator-only entries.
 * In a standalone app, standalone is set, serves says which modules it
 * runs and pageShown which pages it shows (lib/edition); without them every
 * card and link shows, as in the full WeManageIt. */
export type SettingsViewer = {
  admin: boolean;
  standalone?: boolean;
  serves?: (module: string) => boolean;
  pageShown?: (page: string) => boolean;
};

const sees = (v: SettingsViewer, e: { admin: boolean }) => v.admin || !e.admin;
const inEdition = (v: SettingsViewer, card: string) =>
  !cardModules[card] || !v.serves || v.serves(cardModules[card]);

/** visibleCategories is the bar a person sees: categories with something
 * for them, and within each only the cards and links they may open. */
export function visibleCategories(v: SettingsViewer): SettingsCategory[] {
  return settingsCategories
    .filter((c) => sees(v, c) && (!c.standalone || !!v.standalone))
    .map((c) => ({
      ...c,
      cards: c.cards.filter((x) => sees(v, x) && inEdition(v, x.id)),
      elsewhere: c.elsewhere.filter(
        (x) => sees(v, x) && (!v.pageShown || v.pageShown(x.page)),
      ),
    }))
    .filter((c) => c.cards.length > 0);
}

/** defaultCategory is where #settings opens: General for administrators,
 * Your Account for everyone else. */
export const defaultCategory = (v: SettingsViewer) =>
  v.admin ? "general" : "account";

export type SettingsRoute = { category: string; card?: string };

/** settingsHash is a category's link, optionally to one card in it. */
export function settingsHash(category: string, card?: string) {
  return (
    "#settings/" +
    encodeURIComponent(category) +
    (card ? "?card=" + encodeURIComponent(card) : "")
  );
}

/** isSettingsHash reports whether a location hash is a Settings link:
 * #settings, #settings/<category>, or the older #Settings. */
export const isSettingsHash = (hash: string) =>
  /^#settings(\/|\?|$)/i.test(hash);

/** parseSettingsHash reads a Settings link. category is "" for #settings
 * alone, which opens the person's default category. */
export function parseSettingsHash(hash: string): SettingsRoute {
  if (!isSettingsHash(hash)) return { category: "" };
  const [path, search = ""] = hash.slice("#settings".length).split("?");
  let category = "";
  try {
    category = decodeURIComponent(path.replace(/^\//, "").split("/")[0]);
  } catch {
    /* An undecodable category opens the default one. */
  }
  const q = new URLSearchParams(search);
  // The older link to the container removal switch, from a disabled Remove.
  if (!category && q.get("focus") === "container-removal")
    return { category: "access", card: "containers" };
  const card = q.get("card") ?? undefined;
  return card ? { category, card } : { category };
}

/** leavesSettings reports whether going from one location hash to another
 * leaves the Settings category on screen: another page, or another
 * category. Moving to a card in the same category does not. */
export function leavesSettings(from: string, to: string) {
  if (!isSettingsHash(to)) return true;
  return parseSettingsHash(from).category !== parseSettingsHash(to).category;
}

/** resolveSettingsRoute decides what a link opens for this person: the
 * category itself, or their default when it is missing, unknown or not
 * theirs to see (denied says which, so Settings can explain). */
export function resolveSettingsRoute(
  route: SettingsRoute,
  v: SettingsViewer,
): SettingsRoute & { denied: boolean } {
  const visible = visibleCategories(v);
  const found = visible.find((c) => c.slug === route.category);
  if (found) {
    const card =
      route.card && found.cards.some((c) => c.id === route.card)
        ? route.card
        : undefined;
    return card
      ? { category: found.slug, card, denied: false }
      : { category: found.slug, denied: false };
  }
  return {
    category: defaultCategory(v),
    denied:
      route.category !== "" &&
      settingsCategories.some((c) => c.slug === route.category),
  };
}

export type SettingsMatch =
  | {
      kind: "card";
      category: string;
      categoryTitle: string;
      card: string;
      title: string;
      /** The field that matched, when it was not the card's title. */
      field?: string;
      score: number;
    }
  | {
      kind: "elsewhere";
      title: string;
      page: string;
      query?: string;
      description: string;
      score: number;
    };

// rank scores one text for a query: every word must appear; a whole-text
// or word-start match ranks above a match inside a word. 0 is no match.
function rank(query: string, text: string) {
  const words = query.toLowerCase().split(/\s+/).filter(Boolean);
  const t = text.toLowerCase();
  if (!words.length) return 0;
  let total = t === query.trim().toLowerCase() ? 50 : 0;
  for (const w of words) {
    if (t.split(/[^\p{L}\p{N}]+/u).some((p) => p.startsWith(w))) total += 20;
    else if (t.includes(w)) total += 10;
    else return 0;
  }
  return total;
}

/** findSettings is the Settings filter: cards whose title or a field
 * matches, best first and in category order on ties, then settings on
 * other pages. Entries the person cannot see are left out. */
export function findSettings(
  query: string,
  v: SettingsViewer,
): SettingsMatch[] {
  if (!query.trim()) return [];
  const cards: SettingsMatch[] = [];
  const away: SettingsMatch[] = [];
  for (const c of visibleCategories(v)) {
    for (const x of c.cards) {
      const byTitle = rank(query, x.title);
      let best = byTitle ? byTitle + 5 : 0,
        field: string | undefined;
      if (!byTitle)
        for (const f of x.fields) {
          const s = rank(query, f);
          if (s > best) {
            best = s;
            field = f;
          }
        }
      if (best)
        cards.push({
          kind: "card",
          category: c.slug,
          categoryTitle: c.title,
          card: x.id,
          title: x.title,
          ...(field ? { field } : {}),
          score: best,
        });
    }
    for (const e of c.elsewhere) {
      const s = Math.max(
        rank(query, e.title),
        ...e.keywords.map((k) => rank(query, k)),
        rank(query, e.page),
      );
      if (s)
        away.push({
          kind: "elsewhere",
          title: e.title,
          page: e.page,
          ...(e.query ? { query: e.query } : {}),
          description: e.description,
          score: s,
        });
    }
  }
  // Array.sort is stable, so equal scores keep category order.
  return [
    ...cards.sort((a, b) => b.score - a.score),
    ...away.sort((a, b) => b.score - a.score),
  ];
}

/** paletteSettings is what the command palette's static index lists under
 * Settings: each category, and each card with its fields as keywords. */
export function paletteSettings() {
  return settingsCategories.flatMap((c) => [
    {
      title: c.title,
      keywords: ["settings", ...c.cards.map((x) => x.title.toLowerCase())],
      admin: c.admin,
      category: c.slug,
    },
    ...c.cards.map((x) => ({
      title: x.title,
      keywords: x.fields.map((f) => f.toLowerCase()),
      admin: c.admin || x.admin,
      category: c.slug,
      card: x.id,
    })),
  ]);
}
