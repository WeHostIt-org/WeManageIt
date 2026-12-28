// Errors' shapes (internal/modules/errortracking) and wording.

export type Rule = { field: string; match: string; group: string };
export type ProjectSettings = {
  name: string;
  platform: string;
  enabled: boolean;
  origins: string[];
  keepDays: number;
  perMinute: number;
  sample: number;
  protect: boolean;
  privacy: {
    keepEmails: boolean;
    keepAddresses: boolean;
    keepBodies: boolean;
    keepVariables: boolean;
    names: string[];
    patterns: string[];
  };
  filters: {
    local: boolean;
    crawlers: boolean;
    extensions: boolean;
    messages: string[];
    releases: string[];
    environments: string[];
  };
  rules: Rule[];
  alerts: {
    new: boolean;
    regression: boolean;
    hourly: number;
    spike: boolean;
    level: string;
  };
  deploys: {
    stack: string;
    service: string;
    prefix: string;
    environment: string;
  };
};
export type Project = ProjectSettings & {
  id: string;
  number: number;
  revision: number;
  unresolved: number;
  events: number;
  filtered: number;
  refused: number;
  refusal: string;
  refusedAt: string | null;
  lastAt: string | null;
  createdAt: string;
};
export type ProjectList = {
  projects: Project[];
  manage: boolean;
  triage: boolean;
  tenant: boolean;
  /** Bytes of source maps the tenant may keep, and how many it does. */
  mapStorage: number;
  mapsKept: number;
};
export type Key = {
  id: string;
  name: string;
  key: string;
  createdBy: string;
  createdAt: string;
};
export type Release = {
  id: string;
  version: string;
  commit: string;
  url: string;
  environment: string;
  createdAt: string;
  deployedAt: string | null;
  lastAt: string | null;
  events: number;
  newIssues: number;
  sourceMaps: number;
};
export type SourceMap = {
  id: string;
  release: string;
  file: string;
  debugId: string;
  size: number;
  createdAt: string;
};
export type IssueStatus = "unresolved" | "resolved" | "ignored";
export type Issue = {
  id: string;
  projectId: string;
  project: string;
  number: number;
  title: string;
  culprit: string;
  platform: string;
  level: string;
  status: IssueStatus;
  resolvedIn: string;
  nextRelease: boolean;
  ignoredUntil: string | null;
  ignoredEvents: number | null;
  assignee: string;
  firstAt: string;
  lastAt: string;
  events: number;
  users: number;
  firstRelease: string;
  lastRelease: string;
  regressedAt: string | null;
  revision: number;
  trend: number[];
};
export type IssueList = {
  total: number;
  items: Issue[];
  environments: string[];
};
export type Share = { value: string; count: number };
export type IssueDetail = Issue & {
  from: string;
  hours: number;
  environments: Share[];
  releases: Share[];
  tags: { name: string; values: Share[] }[];
  groups: { hash: string; title: string; kept: number }[];
  deployed: Release[];
  /** The Stack that runs the application, when its project names it. */
  stack: string;
  kept: number;
};
export type EventRow = {
  id: string;
  at: string;
  environment: string;
  release: string;
  traceId: string;
  hash: string;
};
export type Frame = {
  function: string;
  module?: string;
  file: string;
  line: number;
  column?: number;
  inApp: boolean;
  before?: string[];
  code?: string;
  after?: string[];
  vars?: Record<string, string>;
  mapped?: boolean;
};
export type ErrorEvent = {
  id: string;
  at: string;
  platform: string;
  level: string;
  environment: string;
  release: string;
  logger?: string;
  transaction?: string;
  server?: string;
  library?: string;
  message?: string;
  exceptions: {
    type: string;
    value: string;
    module?: string;
    handled?: boolean;
    frames: Frame[];
  }[];
  crumbs: {
    at?: string;
    category: string;
    level?: string;
    message: string;
    data?: Record<string, string>;
  }[];
  request?: {
    method: string;
    url: string;
    headers?: Record<string, string>;
    data?: string;
  };
  user?: Record<string, string>;
  tags: Record<string, string>;
  contexts?: Record<string, string>;
  extra?: Record<string, string>;
  traceId?: string;
  older: string;
  newer: string;
};

export const newProject: ProjectSettings = {
  name: "",
  platform: "",
  enabled: true,
  origins: [],
  keepDays: 30,
  perMinute: 300,
  sample: 100,
  protect: true,
  privacy: {
    keepEmails: false,
    keepAddresses: false,
    keepBodies: false,
    keepVariables: false,
    names: [],
    patterns: [],
  },
  filters: {
    local: true,
    crawlers: true,
    extensions: true,
    messages: [],
    releases: [],
    environments: [],
  },
  rules: [],
  alerts: {
    new: true,
    regression: true,
    hourly: 0,
    spike: true,
    level: "warning",
  },
  deploys: { stack: "", service: "", prefix: "", environment: "" },
};

export const settingsOf = (p: ProjectSettings): ProjectSettings => ({
  name: p.name,
  platform: p.platform,
  enabled: p.enabled,
  origins: p.origins,
  keepDays: p.keepDays,
  perMinute: p.perMinute,
  sample: p.sample,
  protect: p.protect,
  privacy: p.privacy,
  filters: p.filters,
  rules: p.rules,
  alerts: p.alerts,
  deploys: p.deploys,
});

export const count = (n: number) => n.toLocaleString();

export const periods: [string, string][] = [
  ["1", "Last 24 Hours"],
  ["7", "Last 7 Days"],
  ["14", "Last 14 Days"],
  ["30", "Last 30 Days"],
  ["90", "Last 90 Days"],
];
export const sorts = [
  { value: "last", label: "Last Seen" },
  { value: "first", label: "First Seen" },
  { value: "events", label: "Events" },
  { value: "users", label: "Users" },
];
export const statuses: [string, string][] = [
  ["unresolved", "Unresolved"],
  ["resolved", "Resolved"],
  ["ignored", "Ignored"],
  ["all", "All"],
];
export const levels = ["fatal", "error", "warning", "info", "debug"];
export const capital = (s: string) => s.charAt(0).toUpperCase() + s.slice(1);
export const levelTone = (l: string) =>
  l === "fatal" || l === "error" ? "bad" : l === "warning" ? "warn" : "neutral";

/** stateText says how an issue stands, with what would bring it back. */
export function stateText(i: Issue): string {
  if (i.status === "resolved")
    return i.resolvedIn
      ? `Resolved in ${i.resolvedIn}`
      : i.nextRelease
        ? "Resolved in the next release"
        : "Resolved";
  if (i.status === "ignored") {
    if (i.ignoredEvents !== null)
      return `Ignored for ${count(Math.max(0, i.ignoredEvents - i.events))} more events`;
    return i.ignoredUntil ? "Ignored for a while" : "Ignored";
  }
  return i.regressedAt ? "Back after it was resolved" : "Unresolved";
}

export type Route = {
  tab: string;
  project: string;
  issue: string;
  event: string;
  status: string;
  days: string;
  sort: string;
  q: string;
  level: string;
  environment: string;
  release: string;
  assignee: string;
};
const defaults: Route = {
  tab: "issues",
  project: "",
  issue: "",
  event: "",
  status: "unresolved",
  days: "14",
  sort: "last",
  q: "",
  level: "",
  environment: "",
  release: "",
  assignee: "",
};
const base = "#Errors";
export const isRoute = (hash: string) =>
  hash === base || hash.startsWith(base + "?");
export function routeFrom(hash: string): Route {
  const q = new URLSearchParams(
    isRoute(hash) ? hash.slice(base.length + 1) : "",
  );
  const r = { ...defaults };
  for (const k of Object.keys(defaults) as (keyof Route)[])
    r[k] = q.get(k) ?? defaults[k];
  return r;
}
export function routeHash(r: Partial<Route>) {
  const q = new URLSearchParams();
  for (const k of Object.keys(defaults) as (keyof Route)[]) {
    const v = r[k];
    if (v !== undefined && v !== defaults[k]) q.set(k, v);
  }
  const s = q.toString();
  return base + (s ? "?" + s : "");
}
/** cleared is a route without what narrows the list. */
export const cleared = {
  q: "",
  level: "",
  environment: "",
  release: "",
  assignee: "",
};

/** listQuery is what the issue list asks for. */
export function listQuery(r: Route, limit: number) {
  const q = new URLSearchParams({ limit: String(limit) });
  for (const k of [
    "project",
    "status",
    "days",
    "sort",
    "q",
    "level",
    "environment",
    "release",
    "assignee",
  ] as const)
    if (r[k]) q.set(k, r[k]);
  return q.toString();
}

/** address is what a client library is given: it holds the key and says
 * where events go. */
export function address(origin: string, project: number, key: string) {
  const u = new URL(origin);
  return `${u.protocol}//${key}@${u.host}/hooks/errors/${project}`;
}

/** guides show how an application sends its errors. */
export const guides: {
  id: string;
  label: string;
  install: string;
  code: (dsn: string) => string;
}[] = [
  {
    id: "browser",
    label: "Browser",
    install: "npm install @sentry/browser",
    code: (dsn) => `import * as Sentry from "@sentry/browser";

Sentry.init({
  dsn: "${dsn}",
  release: "shop@1.0.0",
  environment: "production",
});`,
  },
  {
    id: "node",
    label: "Node.js",
    install: "npm install @sentry/node",
    code: (dsn) => `import * as Sentry from "@sentry/node";

Sentry.init({
  dsn: "${dsn}",
  release: "shop@1.0.0",
  environment: "production",
});`,
  },
  {
    id: "python",
    label: "Python",
    install: "pip install sentry-sdk",
    code: (dsn) => `import sentry_sdk

sentry_sdk.init(
    dsn="${dsn}",
    release="shop@1.0.0",
    environment="production",
)`,
  },
  {
    id: "go",
    label: "Go",
    install: "go get github.com/getsentry/sentry-go",
    code: (dsn) => `sentry.Init(sentry.ClientOptions{
	Dsn:         "${dsn}",
	Release:     "shop@1.0.0",
	Environment: "production",
})
defer sentry.Flush(2 * time.Second)`,
  },
  {
    id: "php",
    label: "PHP",
    install: "composer require sentry/sentry",
    code: (dsn) => `\\Sentry\\init([
    'dsn' => '${dsn}',
    'release' => 'shop@1.0.0',
    'environment' => 'production',
]);`,
  },
];

/** listOf turns a field with one entry a line into a list. */
export const listOf = (text: string) => [
  ...new Set(
    text
      .split("\n")
      .map((s) => s.trim())
      .filter(Boolean),
  ),
];

/** blocks folds a trace's calls of libraries between the application's own,
 * the latest call first. */
export function blocks(frames: Frame[], all: boolean) {
  const own = frames.some((f) => f.inApp);
  const out: { own: boolean; frames: Frame[] }[] = [];
  for (const f of [...frames].reverse()) {
    const mine = all || !own || f.inApp;
    const last = out[out.length - 1];
    if (last && last.own === mine) last.frames.push(f);
    else out.push({ own: mine, frames: [f] });
  }
  return out;
}

/** asText writes an event's errors the way a log would. */
export const asText = (e: ErrorEvent) =>
  [...e.exceptions]
    .reverse()
    .map((x) =>
      [
        [x.type, x.value].filter(Boolean).join(": "),
        ...[...x.frames]
          .reverse()
          .map((f) => `    at ${f.function || "?"} (${f.file}:${f.line})`),
      ].join("\n"),
    )
    .join("\nCaused by: ") ||
  (e.message ?? "");
