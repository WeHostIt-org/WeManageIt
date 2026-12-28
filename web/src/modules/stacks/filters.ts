// Saved Stack list filters: search, filters, sorting and grouping, kept in
// the address after the page (#Compose%20stacks?server=a&status=stopped) so
// a filtered list survives a reload and can be linked. Matching is done in
// the browser: the list is not paginated, and hundreds of Stacks are cheap.
import type { Stack } from "../../lib/api";

/** A Stack's state from GET /api/stacks/status. */
export type StackStatus = {
  id: string;
  state: "running" | "partial" | "stopped" | "unknown";
  health: string;
  running: number;
  containers: number;
  lastDeploy?: { state: "succeeded" | "failed"; finished: string };
};

/** A Stack with what the list filters on besides its own fields. */
export type Row = {
  stack: Stack;
  /** The Server's name; empty when it may not be read. */
  server: string;
  /** The Git repository's name, for Git Stacks. */
  repository: string;
  /** Missing until the status arrives. */
  status?: StackStatus;
  tags: string[];
  autoUpdate: boolean;
  updates: boolean;
  /** Whether the person starred it. */
  starred?: boolean;
  /** Open config drift items other than being behind origin (Git Stacks). */
  drift?: number;
};

export const STATES = ["running", "partial", "stopped", "unknown"] as const;
export const STATE_LABELS: Record<string, string> = {
  running: "Running",
  partial: "Partly Running",
  stopped: "Stopped",
  unknown: "Unknown",
};
export const SOURCES = ["editor", "host", "git"] as const;
export const SOURCE_LABELS: Record<string, string> = {
  editor: "Editor",
  host: "Host Files",
  git: "Git",
};
export const DEPLOYS = ["succeeded", "failed", "never"] as const;
export const DEPLOY_LABELS: Record<string, string> = {
  succeeded: "Succeeded",
  failed: "Failed",
  never: "Never",
};
export const WITHIN = [1, 7, 30] as const;
export const SORTS = ["name", "server", "status", "deployed", "services"];
export const SORT_LABELS: Record<string, string> = {
  name: "Name",
  server: "Server",
  status: "Status",
  deployed: "Last Deployed",
  services: "Services",
};

export type Filters = {
  text: string;
  servers: string[];
  states: string[];
  sources: string[];
  repository: string;
  branch: string;
  /** Git Stacks whose latest fetched commit is not the deployed one. */
  behind: boolean;
  /** Stacks whose running config differs from Git. */
  drifted: boolean;
  /** "on", "off" or "" for either. */
  auto: string;
  updates: boolean;
  webhook: boolean;
  /** Stacks the person starred. */
  starred: boolean;
  tags: string[];
  /** "succeeded", "failed", "never" or "" for any. */
  deploy: string;
  /** Deployed within this many days; 0 for any time. */
  within: number;
  sort: string;
  group: boolean;
};

export const none: Filters = {
  text: "",
  servers: [],
  states: [],
  sources: [],
  repository: "",
  branch: "",
  behind: false,
  drifted: false,
  auto: "",
  updates: false,
  webhook: false,
  starred: false,
  tags: [],
  deploy: "",
  within: 0,
  sort: "name",
  group: false,
};

/** How many filters are on, not counting the search, sort and grouping. */
export function active(f: Filters) {
  return (
    f.servers.length +
    f.states.length +
    f.sources.length +
    f.tags.length +
    [f.repository, f.branch, f.auto, f.deploy].filter(Boolean).length +
    [f.behind, f.drifted, f.updates, f.webhook, f.starred, f.within > 0].filter(
      Boolean,
    ).length
  );
}

/** Whether anything narrows the list: a filter or the search. */
export function narrowed(f: Filters) {
  return active(f) > 0 || !!f.text.trim();
}

/** The filters with every filter and the search cleared, keeping the sort
 * and grouping. */
export function cleared(f: Filters): Filters {
  return { ...none, sort: f.sort, group: f.group };
}

const only = (values: string[], allowed: readonly string[]) => [
  ...new Set(values.filter((v) => allowed.includes(v))),
];

/** Reads filters from the part of the address after "?". */
export function parse(query: string): Filters {
  const p = new URLSearchParams(query);
  const many = (key: string) => [
    ...new Set(p.getAll(key).filter((v) => v.trim())),
  ];
  const within = Number(p.get("within"));
  const sort = p.get("sort") ?? "";
  const auto = p.get("auto") ?? "";
  const deploy = p.get("deploy") ?? "";
  return {
    text: p.get("q") ?? "",
    servers: many("server"),
    states: only(p.getAll("status"), STATES),
    sources: only(p.getAll("source"), SOURCES),
    repository: p.get("repo") ?? "",
    branch: p.get("branch") ?? "",
    behind: p.get("behind") === "1",
    drifted: p.get("drifted") === "1",
    auto: auto === "on" || auto === "off" ? auto : "",
    updates: p.get("updates") === "1",
    webhook: p.get("webhook") === "1",
    starred: p.get("starred") === "1",
    tags: many("tag"),
    deploy: (DEPLOYS as readonly string[]).includes(deploy) ? deploy : "",
    within: (WITHIN as readonly number[]).includes(within) ? within : 0,
    sort: SORTS.includes(sort) ? sort : "name",
    group: p.get("group") === "1",
  };
}

/** Writes filters as the part of the address after "?"; empty when none. */
export function format(f: Filters) {
  const p = new URLSearchParams();
  if (f.text.trim()) p.set("q", f.text.trim());
  for (const s of f.servers) p.append("server", s);
  for (const s of f.states) p.append("status", s);
  for (const s of f.sources) p.append("source", s);
  if (f.repository) p.set("repo", f.repository);
  if (f.branch) p.set("branch", f.branch);
  if (f.behind) p.set("behind", "1");
  if (f.drifted) p.set("drifted", "1");
  if (f.auto) p.set("auto", f.auto);
  if (f.updates) p.set("updates", "1");
  if (f.webhook) p.set("webhook", "1");
  if (f.starred) p.set("starred", "1");
  for (const t of f.tags) p.append("tag", t);
  if (f.deploy) p.set("deploy", f.deploy);
  if (f.within) p.set("within", String(f.within));
  if (f.sort !== "name") p.set("sort", f.sort);
  if (f.group) p.set("group", "1");
  return p.toString();
}

/** A Stack's source: "editor", "host" or "git". */
export const source = (s: Stack) => s.configuration?.source || "editor";

/** Whether a Git Stack's latest fetched commit is not the deployed one. */
export const behind = (s: Stack) =>
  source(s) === "git" &&
  !!s.gitLatest &&
  !!s.gitCommit &&
  s.gitLatest !== s.gitCommit;

/** The services the search found in a row by name or image; empty when
 * the search is empty or matched the Stack itself. */
export function serviceMatches(row: Row, text: string) {
  const needle = text.trim().toLowerCase();
  if (!needle) return [];
  return (row.stack.services ?? []).filter(
    (v) =>
      v.name.toLowerCase().includes(needle) ||
      (v.image ?? "").toLowerCase().includes(needle),
  );
}

// searched is everything the search box reads besides services: the name
// (also the Compose project name), the Server, and where the files come from.
function searched(row: Row) {
  const c = row.stack.configuration;
  return [
    row.stack.name,
    row.server,
    row.repository,
    c?.git?.branch ?? "",
    c?.git?.runDirectory ?? "",
    ...(c?.git?.filePaths ?? []),
    ...(c?.hostFiles ?? []),
  ].map((v) => v.toLowerCase());
}

/** Whether a row passes the filters; now is for "deployed within". */
export function matches(row: Row, f: Filters, now = Date.now()) {
  const s = row.stack;
  const needle = f.text.trim().toLowerCase();
  if (
    needle &&
    !searched(row).some((v) => v.includes(needle)) &&
    serviceMatches(row, needle).length === 0
  )
    return false;
  if (f.servers.length && !f.servers.includes(row.server)) return false;
  if (f.states.length && !f.states.includes(row.status?.state ?? "unknown"))
    return false;
  if (f.sources.length && !f.sources.includes(source(s))) return false;
  if (f.repository && row.repository !== f.repository) return false;
  if (f.branch && (s.configuration?.git?.branch ?? "") !== f.branch)
    return false;
  if (f.behind && !behind(s)) return false;
  if (f.drifted && !row.drift) return false;
  if (f.auto && row.autoUpdate !== (f.auto === "on")) return false;
  if (f.updates && !row.updates) return false;
  if (f.starred && !row.starred) return false;
  if (f.webhook && !s.configuration?.webhook?.enabled) return false;
  if (f.tags.length && !f.tags.every((t) => row.tags.includes(t))) return false;
  const deploy = row.status?.lastDeploy;
  if (f.deploy === "never" ? !!deploy : f.deploy && deploy?.state !== f.deploy)
    return false;
  if (
    f.within &&
    (!deploy || now - Date.parse(deploy.finished) > f.within * 86_400_000)
  )
    return false;
  return true;
}

// Status sorts what needs attention first.
const stateOrder: Record<string, number> = {
  partial: 0,
  stopped: 1,
  unknown: 2,
  running: 3,
};
const byName = (a: Row, b: Row) =>
  a.stack.name.localeCompare(b.stack.name, undefined, { numeric: true });

/** Sorts rows; ties fall back to the name. Last Deployed and Services put
 * the newest and the largest first. */
export function sorted(rows: Row[], sort: string) {
  const key: Record<string, (a: Row, b: Row) => number> = {
    name: () => 0,
    server: (a, b) => a.server.localeCompare(b.server),
    status: (a, b) =>
      stateOrder[a.status?.state ?? "unknown"] -
      stateOrder[b.status?.state ?? "unknown"],
    deployed: (a, b) =>
      Date.parse(b.status?.lastDeploy?.finished ?? "0") -
        Date.parse(a.status?.lastDeploy?.finished ?? "0") || 0,
    services: (a, b) =>
      (b.stack.services?.length ?? 0) - (a.stack.services?.length ?? 0),
  };
  const compare = key[sort] ?? key.name;
  return [...rows].sort((a, b) => compare(a, b) || byName(a, b));
}

/** Rows grouped by Server in Server name order, each group keeping the
 * rows' order. */
export function grouped(rows: Row[]) {
  const groups = new Map<string, Row[]>();
  for (const r of rows) {
    const list = groups.get(r.server) ?? [];
    list.push(r);
    groups.set(r.server, list);
  }
  return [...groups.entries()]
    .sort(([a], [b]) => (a && b ? a.localeCompare(b) : a ? -1 : 1))
    .map(([server, rows]) => ({ server, rows }));
}

/** The values a filter can take, from the rows, in order, with counts. */
export function options(rows: Row[], pick: (r: Row) => string[]) {
  const counts = new Map<string, number>();
  for (const r of rows)
    for (const v of new Set(pick(r)))
      if (v) counts.set(v, (counts.get(v) ?? 0) + 1);
  return [...counts.entries()]
    .sort(([a], [b]) => a.localeCompare(b, undefined, { numeric: true }))
    .map(([value, count]) => ({ value, count }));
}

/** The filters that are on, each with a label and the filters without it,
 * for removable chips. */
export function chips(
  f: Filters,
): { key: string; label: string; without: Filters }[] {
  const out: { key: string; label: string; without: Filters }[] = [];
  const drop = <K extends keyof Filters>(k: K, v: string) =>
    ({ ...f, [k]: (f[k] as string[]).filter((x) => x !== v) }) as Filters;
  for (const s of f.servers)
    out.push({
      key: "server:" + s,
      label: "Server: " + s,
      without: drop("servers", s),
    });
  for (const s of f.states)
    out.push({
      key: "status:" + s,
      label: STATE_LABELS[s],
      without: drop("states", s),
    });
  for (const s of f.sources)
    out.push({
      key: "source:" + s,
      label: SOURCE_LABELS[s],
      without: drop("sources", s),
    });
  if (f.repository)
    out.push({
      key: "repo",
      label: "Repository: " + f.repository,
      without: { ...f, repository: "" },
    });
  if (f.branch)
    out.push({
      key: "branch",
      label: "Branch: " + f.branch,
      without: { ...f, branch: "" },
    });
  if (f.behind)
    out.push({
      key: "behind",
      label: "Git Behind",
      without: { ...f, behind: false },
    });
  if (f.drifted)
    out.push({
      key: "drifted",
      label: "Drifted From Git",
      without: { ...f, drifted: false },
    });
  if (f.auto)
    out.push({
      key: "auto",
      label: "Auto Update " + (f.auto === "on" ? "On" : "Off"),
      without: { ...f, auto: "" },
    });
  if (f.updates)
    out.push({
      key: "updates",
      label: "Image Updates Available",
      without: { ...f, updates: false },
    });
  if (f.webhook)
    out.push({
      key: "webhook",
      label: "Webhook On",
      without: { ...f, webhook: false },
    });
  if (f.starred)
    out.push({
      key: "starred",
      label: "Starred",
      without: { ...f, starred: false },
    });
  for (const t of f.tags)
    out.push({ key: "tag:" + t, label: "Tag: " + t, without: drop("tags", t) });
  if (f.deploy)
    out.push({
      key: "deploy",
      label: "Last Deploy: " + DEPLOY_LABELS[f.deploy],
      without: { ...f, deploy: "" },
    });
  if (f.within)
    out.push({
      key: "within",
      label: `Deployed Within ${f.within === 1 ? "1 Day" : f.within + " Days"}`,
      without: { ...f, within: 0 },
    });
  return out;
}

/** Splits a name after "-", "_", ".", "/" and ":" (image references) so it
 * wraps there, not mid-word. */
export const breakable = (name: string) => name.split(/(?<=[-_./:])/);
