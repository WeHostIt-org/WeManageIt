// Search everything (docs/design/search.md): the shapes of /api/search/*
// and the pure parts of the command palette and the search page, kept
// free of React and of other modules so tests/search-unit.mjs can run them
// with Node alone.

export type Ref = { type: string; id: string; name: string };
// Navigation says where a hit opens; which fields are set depends on its type.
export type Navigation = {
  environmentId?: string;
  stackId?: string;
  container?: string;
  workspaceId?: string;
  plugin?: string;
  tab?: string;
  // connection is the plugin connection a live hit came from (API 17).
  connection?: string;
  link?: string;
};
// A span is [start, end) in UTF-16 code units, as JavaScript strings count.
export type Span = [number, number];
export type Hit = {
  type: string;
  id: string;
  name: string;
  context: Ref[];
  detail?: string;
  highlight?: Span[];
  nav: Navigation;
  source: string;
  // Sent when the level of detail asked for includes them
  // (lib/search-detail.ts).
  status?: string;
  tags?: string[];
  snippet?: { field: string; text: string; matches: Span[] };
  fields?: { name: string; value: string }[];
  changed?: string;
};
export type HitGroup = {
  type: string;
  label: string;
  icon: string;
  hits: Hit[];
  more: boolean;
};
export type Command = {
  id: string;
  title: string;
  target?: Ref;
  method?: string;
  path?: string;
  body?: unknown;
  page?: string;
  confirm: "none" | "confirm" | "step-up";
  keywords?: string[];
};
export type SearchResults = {
  groups: HitGroup[];
  commands: Command[];
  rebuilding: boolean;
};
export type Facet = { value: string; label: string; count: number };
export type SearchPage = {
  hits: Hit[];
  total: number;
  nextCursor?: string;
  facets?: Record<string, Facet[]>;
  rebuilding: boolean;
};
export type TextItem = {
  source: string;
  id: string;
  at: string;
  level?: string;
  title?: string;
  line: string;
  server?: Ref;
  fields?: Record<string, string>;
  matches?: Span[];
  link?: string;
  live?: boolean;
};
// step is a Go duration ("15m0s"); counts[i] covers from + i·step.
export type Histogram = { from: string; step: string; counts: number[] };
export type TextSearchPage = {
  items: TextItem[];
  histogram?: Histogram;
  partial: boolean;
  nextCursor?: string;
  notes: string[];
};
export type SearchField = {
  name: string;
  kind: string;
  ref?: string;
  facet?: boolean;
  label?: string;
  /** A key field: shown at Full detail and offered in Custom. */
  key?: boolean;
};
export type SearchType = {
  name: string;
  label: string;
  icon: string;
  fields: SearchField[];
  source: string;
};
export type SearchTypes = {
  types: SearchType[];
  common: SearchField[];
  sources: string[];
};
export type SearchSuggestions = { values: Facet[] };

// fieldNames maps every field name the query language accepts (in:,
// type:, the common fields and each type's) to its label, for
// autocomplete. A type sent without fields contributes none.
export function fieldNames(types: SearchTypes | null) {
  const all = new Map<string, string>([
    ["in", "What to search"],
    ["type", "Type"],
  ]);
  for (const f of types?.common ?? []) all.set(f.name, f.label || f.name);
  for (const t of types?.types ?? [])
    for (const f of t.fields ?? [])
      if (!all.has(f.name)) all.set(f.name, f.label || f.name);
  return all;
}
export type SearchCommands = { commands: Command[] };
export type SavedSearch = {
  id: string;
  name: string;
  query: string;
  scope: string;
  sharedWith: string[];
  pinned: boolean;
  mine: boolean;
  version: number;
  createdAt: string;
  updatedAt: string;
};
export type SavedSearchList = { items: SavedSearch[] };
export type SearchStatus = {
  generation: number;
  rebuilding: boolean;
  rebuildStarted: string | null;
  rebuildDone: string | null;
  lastReconcile: string | null;
  lastError: string;
  // Types the last full load could not read, by name; the rest are indexed.
  typeErrors: Record<string, string>;
  labels: Record<string, string>;
  documents: number;
  blind: number;
  outbox: number;
  lag: number;
  trigram: boolean;
  warning?: string;
  types: Record<string, number>;
  mismatches: number;
  indexes: { name: string; table: string; ready: boolean }[];
};
// A live tail line (the "line" event of /api/search/tail).
export type TailLine = {
  id: string;
  at: string;
  line: string;
  level: string;
  labels: Record<string, string>;
  matches?: Span[];
};

// Where the palette or the search page sends the person; App.open() goes.
export type Destination =
  | {
      kind: "page";
      page: string;
      /** A Settings category (its slug) and card to open, for Settings. */
      category?: string;
      section?: string;
    }
  | { kind: "hit"; hit: Hit }
  | { kind: "doc"; slug: string; anchor: string }
  | { kind: "search"; query: string }
  | { kind: "terminal"; serverId: string; name?: string }
  | { kind: "run"; type: string; id: string; workspaceId?: string }
  | { kind: "link"; hash: string };

// ---- the old palette shape ---------------------------------------------

// While the index is first built, GET /api/search answers in the shape the
// header search had before: one flat list.
export type LegacyResult = {
  kind: string;
  id: string;
  name: string;
  context: string;
  detail?: string;
  environmentId?: string;
  stackId?: string;
};
export type LegacyResults = {
  results: LegacyResult[];
  truncated: boolean;
  unreachable: string[];
};

export const isLegacy = (x: unknown): x is LegacyResults =>
  !!x &&
  typeof x === "object" &&
  Array.isArray((x as LegacyResults).results) &&
  !Array.isArray((x as SearchResults).groups);

const legacyGroups: Record<string, [string, string, string]> = {
  // old kind: [type, label, icon]
  environment: ["server", "Servers", "server"],
  stack: ["stack", "Compose stacks", "layers"],
  service: ["service", "Stack services", "box"],
  container: ["container", "Containers", "container"],
  website: ["website", "Websites", "globe"],
  repository: ["repository", "Git repositories", "git-branch"],
  checkout: ["checkout", "Checkouts", "folder-git"],
  build: ["build", "Image builds", "hammer"],
  builder: ["builder", "Build runners", "factory"],
  sync: ["sync", "Resource syncs", "refresh-cw"],
  automation: ["automation", "GitOps automation", "repeat"],
  procedure: ["procedure", "Procedures", "list-checks"],
  action: ["action", "Actions", "zap"],
  flow: ["flow", "Flows", "workflow"],
  schedule: ["schedule", "Schedules", "calendar-clock"],
  registry: ["registry", "Registries", "package"],
  webhook: ["webhook", "Git webhooks", "webhook"],
};

// fromLegacy groups the old flat list by kind, in the order kinds first
// appear, so the palette renders both shapes the same way.
export function fromLegacy(old: LegacyResults): SearchResults {
  const groups: HitGroup[] = [];
  const byType = new Map<string, HitGroup>();
  for (const r of old.results) {
    const [type, label, icon] = legacyGroups[r.kind] ?? [r.kind, r.kind, ""];
    let g = byType.get(type);
    if (!g) {
      g = { type, label, icon, hits: [], more: false };
      byType.set(type, g);
      groups.push(g);
    }
    g.hits.push({
      type,
      id: r.id,
      name: r.name,
      context: r.context ? [{ type: "", id: "", name: r.context }] : [],
      ...(r.detail ? { detail: r.detail } : {}),
      nav: {
        ...(r.environmentId ? { environmentId: r.environmentId } : {}),
        ...(r.stackId ? { stackId: r.stackId } : {}),
        ...(r.kind === "container" ? { container: r.name } : {}),
      },
      source: "legacy",
    });
  }
  // The old shape said "truncated" per kind; the new one says "more".
  if (old.truncated) for (const g of groups) g.more = g.hits.length >= 20;
  return { groups, commands: [], rebuilding: true };
}

// ---- highlights ---------------------------------------------------------

export type Segment = { text: string; mark: boolean };

// segments splits text at highlight spans ([start, end) in UTF-16 code
// units), clamping spans to the text and merging overlaps.
export function segments(text: string, spans?: Span[] | null): Segment[] {
  const clean = (spans ?? [])
    .map(
      ([a, b]) =>
        [
          Math.max(0, Math.min(a, text.length)),
          Math.max(0, Math.min(b, text.length)),
        ] as Span,
    )
    .filter(([a, b]) => b > a)
    .sort((x, y) => x[0] - y[0]);
  const merged: Span[] = [];
  for (const s of clean) {
    const last = merged.at(-1);
    if (last && s[0] <= last[1]) last[1] = Math.max(last[1], s[1]);
    else merged.push([s[0], s[1]]);
  }
  const out: Segment[] = [];
  let at = 0;
  for (const [a, b] of merged) {
    if (a > at) out.push({ text: text.slice(at, a), mark: false });
    out.push({ text: text.slice(a, b), mark: true });
    at = b;
  }
  if (at < text.length || !out.length)
    out.push({ text: text.slice(at), mark: false });
  return out;
}

// ---- palette modes and keys --------------------------------------------

export type Mode = "all" | "commands" | "pages" | "docs" | "people";
const prefixes: Record<string, Mode> = {
  ">": "commands",
  "#": "pages",
  "?": "docs",
  "@": "people",
};
export const modeLabels: Record<Mode, string> = {
  all: "Everything",
  commands: "Commands",
  pages: "Pages and settings",
  docs: "Documentation",
  people: "People and groups",
};

// parseMode reads the palette's prefix: > commands, # pages and settings,
// ? docs, @ people. Anything else searches everything.
export function parseMode(raw: string): { mode: Mode; term: string } {
  const s = raw.trimStart();
  const mode = prefixes[s[0]];
  return mode
    ? { mode, term: s.slice(1).trim() }
    : { mode: "all", term: raw.trim() };
}

// What a mode asks the server for; null when it is answered locally.
// detail is the level of detail to ask for (lib/search-detail.ts
// detailQuery), such as "detail=minimal".
export function serverRequest(
  mode: Mode,
  term: string,
  detail = "",
): string | null {
  if (!term || [...term].length > 200) return null;
  const more = detail ? "&" + detail : "";
  if (mode === "all") return "/search?q=" + encodeURIComponent(term) + more;
  if (mode === "people")
    return "/search?q=" + encodeURIComponent(term) + "&kinds=user,group" + more;
  return null;
}

export type PaletteAction =
  "next" | "previous" | "open" | "search" | "actions" | "back" | "close";

// paletteKey maps a key press in the palette's input to what it does.
// actions is true while a result's actions are showing.
export function paletteKey(
  e: {
    key: string;
    ctrlKey?: boolean;
    metaKey?: boolean;
    shiftKey?: boolean;
    altKey?: boolean;
  },
  actions: boolean,
  hasActive: boolean,
): PaletteAction | null {
  switch (e.key) {
    case "ArrowDown":
      return "next";
    case "ArrowUp":
      return "previous";
    case "Enter":
      if (e.ctrlKey || e.metaKey) return "search";
      return hasActive ? "open" : null;
    case "Tab":
      if (e.shiftKey) return actions ? "back" : null;
      return hasActive && !actions ? "actions" : null;
    case "ArrowLeft":
      return actions ? "back" : null;
    case "Escape":
      return actions ? "back" : "close";
  }
  return null;
}

// step moves the active option, wrapping at either end; -1 when empty.
export function step(active: number, count: number, by: number) {
  if (count <= 0) return -1;
  if (active < 0) return by > 0 ? 0 : count - 1;
  return (((active + by) % count) + count) % count;
}

// ---- the static index ---------------------------------------------------

export type StaticPage = {
  page: string;
  area: string;
  keywords: string[];
  admin: boolean;
};
export type StaticSetting = {
  title: string;
  keywords: string[];
  admin: boolean;
  /** The Settings category it is in, and its card; none for a category. */
  category?: string;
  card?: string;
};
export type StaticDoc = {
  slug: string;
  doc: string;
  title: string;
  anchor: string;
  level: number;
};
export type StaticIndex = {
  pages: StaticPage[];
  settings: StaticSetting[];
  docs: StaticDoc[];
};

// score ranks a static entry for a term: every word must match the title
// or a keyword; exact and prefix title matches rank first. 0 is no match.
export function score(term: string, title: string, keywords: string[] = []) {
  const words = term.toLowerCase().split(/\s+/).filter(Boolean);
  if (!words.length) return 0;
  const t = title.toLowerCase(),
    k = keywords.map((w) => w.toLowerCase());
  const whole = term.trim().toLowerCase();
  let total = t === whole ? 100 : t.startsWith(whole) ? 60 : 0;
  for (const w of words) {
    const s = t.split(/[^\p{L}\p{N}]+/u).some((part) => part.startsWith(w))
      ? 30
      : t.includes(w)
        ? 20
        : k.some((x) => x === w)
          ? 15
          : k.some((x) => x.startsWith(w))
            ? 10
            : k.some((x) => x.includes(w))
              ? 5
              : 0;
    if (!s) return 0;
    total += s;
  }
  return total;
}

export type StaticMatch =
  | { kind: "page"; page: string; area: string; score: number }
  | {
      kind: "setting";
      title: string;
      category?: string;
      card?: string;
      score: number;
    }
  | {
      kind: "doc";
      slug: string;
      doc: string;
      title: string;
      anchor: string;
      score: number;
    };

// matchStatic finds pages, settings and doc headings for a term, keeping
// administrator-only entries from everyone else and pages the person
// cannot open (allowed, when given) out.
export function matchStatic(
  index: StaticIndex,
  term: string,
  mode: Mode,
  who: { admin: boolean; allowed?: string[] },
  limit = { pages: 6, settings: 4, docs: 5 },
): StaticMatch[] {
  if (!term || mode === "commands" || mode === "people") return [];
  const ok = (admin: boolean) => who.admin || !admin;
  const best = <T extends { score: number }>(list: T[], n: number) =>
    list
      .filter((m) => m.score > 0)
      .sort((a, b) => b.score - a.score)
      .slice(0, n);
  const out: StaticMatch[] = [];
  if (mode === "all" || mode === "pages") {
    out.push(
      ...best(
        index.pages
          .filter(
            (p) =>
              ok(p.admin) && (!who.allowed || who.allowed.includes(p.page)),
          )
          .map((p) => ({
            kind: "page" as const,
            page: p.page,
            area: p.area,
            score: score(term, p.page, p.keywords),
          })),
        mode === "pages" ? 12 : limit.pages,
      ),
      ...best(
        index.settings
          .filter((s) => ok(s.admin))
          .map((s) => ({
            kind: "setting" as const,
            title: s.title,
            category: s.category,
            card: s.card,
            score: score(term, s.title, s.keywords),
          })),
        mode === "pages" ? 8 : limit.settings,
      ),
    );
  }
  if (mode === "all" || mode === "docs") {
    out.push(
      ...best(
        index.docs.map((d) => ({
          kind: "doc" as const,
          slug: d.slug,
          doc: d.doc,
          title: d.title,
          anchor: d.anchor,
          // A page's own title outranks its headings.
          score: score(term, d.title) + (d.level === 1 ? 2 : 0),
        })),
        mode === "docs" ? 15 : limit.docs,
      ),
    );
  }
  return out;
}

// matchCommands filters commands by title and keywords, every word.
export function matchCommands(commands: Command[], term: string) {
  if (!term) return commands;
  return commands
    .map((c) => ({ c, s: score(term, c.title, c.keywords) }))
    .filter((x) => x.s > 0)
    .sort((a, b) => b.s - a.s)
    .map((x) => x.c);
}

// ---- query text ---------------------------------------------------------

// quote writes a value so the query language reads it as one value.
export function quote(value: string) {
  return /^[^\s"():]+$/.test(value) && !/^(AND|OR|NOT)$/.test(value)
    ? value
    : '"' + value.replace(/["\\]/g, "\\$&") + '"';
}

const clauseRe = (field: string) =>
  new RegExp(
    `(^|\\s)-?${field.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")}:("(?:[^"\\\\]|\\\\.)*"|\\S+)`,
    "g",
  );

// clauses lists the values a query gives a field, unquoted.
export function clauses(q: string, field: string): string[] {
  return [...q.matchAll(clauseRe(field))].map((m) =>
    m[2].startsWith('"') ? m[2].slice(1, -1).replace(/\\(.)/g, "$1") : m[2],
  );
}

// withoutField removes every clause of a field.
export function withoutField(q: string, field: string) {
  return q
    .replace(clauseRe(field), "$1")
    .replace(/\s{2,}/g, " ")
    .trim();
}

// toggleClause adds field:value to a query, or removes it when present;
// facets edit the query this way, so the query stays the source of truth.
export function toggleClause(q: string, field: string, value: string) {
  const text = field + ":" + quote(value);
  const present = [...q.matchAll(clauseRe(field))].find(
    (m) => !m[0].trim().startsWith("-") && m[0].trim() === text,
  );
  if (present)
    return (
      q.slice(0, present.index) +
      present[1] +
      q.slice(present.index + present[0].length)
    )
      .replace(/\s{2,}/g, " ")
      .trim();
  return (q.trim() ? q.trim() + " " : "") + text;
}

// The search page's tabs. Each sets in: to its sources.
export type Tab = {
  id: string;
  label: string;
  sources: string[];
};
export const tabs: Tab[] = [
  { id: "resources", label: "Resources", sources: [] },
  { id: "logs", label: "Logs", sources: ["logs"] },
  { id: "executions", label: "Executions", sources: ["executions"] },
  { id: "scripts", label: "Scripts", sources: ["scripts"] },
  { id: "audit", label: "Audit", sources: ["audit"] },
  {
    id: "alerts",
    label: "Alerts & Incidents",
    sources: ["alerts", "incidents"],
  },
];

// tabOf is the tab a query's in: belongs to; resources without one.
export function tabOf(q: string): Tab {
  const ins = clauses(q, "in");
  if (!ins.length || ins.includes("entities")) return tabs[0];
  return tabs.find((t) => t.sources.some((s) => ins.includes(s))) ?? tabs[0];
}

// withTab replaces a query's in: with a tab's sources.
export function withTab(q: string, tab: Tab) {
  const rest = withoutField(q, "in");
  const ins = tab.sources.map((s) => "in:" + s).join(" ");
  return [ins, rest].filter(Boolean).join(" ");
}

// The token being typed at the caret, for autocomplete: a field name, or
// a field's value after "field:".
export type Token = {
  start: number;
  end: number;
  field?: string;
  prefix: string;
};
export function tokenAt(q: string, caret: number): Token {
  let start = 0,
    inQuote = false;
  for (let i = 0; i < caret; i++) {
    if (q[i] === '"') inQuote = !inQuote;
    else if (!inQuote && (q[i] === " " || q[i] === "(")) start = i + 1;
  }
  let end = caret;
  while (end < q.length && !/[\s)]/.test(q[end])) end++;
  let text = q.slice(start, caret);
  let s = start;
  if (text.startsWith("-")) {
    text = text.slice(1);
    s++;
  }
  const colon = text.indexOf(":");
  if (colon > 0)
    return {
      start: s + colon + 1,
      end,
      field: text.slice(0, colon),
      prefix: text.slice(colon + 1).replace(/^"/, ""),
    };
  return { start: s, end, prefix: text };
}

// complete puts a completion in place of the token; a field name gets its
// colon, a value a following space.
export function complete(q: string, t: Token, value: string) {
  const insert = t.field ? quote(value) + " " : value + ":";
  const next = q.slice(0, t.start) + insert + q.slice(t.end).replace(/^ /, "");
  return { q: next, caret: t.start + insert.length };
}

// byteToIndex turns a UTF-8 byte offset (as the server reports errors)
// into an index in a JavaScript string.
export function byteToIndex(s: string, byte: number) {
  let bytes = 0;
  for (let i = 0; i < s.length;) {
    if (bytes >= byte) return i;
    const cp = s.codePointAt(i)!;
    bytes += cp < 0x80 ? 1 : cp < 0x800 ? 2 : cp < 0x10000 ? 3 : 4;
    i += cp > 0xffff ? 2 : 1;
  }
  return s.length;
}

// durationMs reads a Go duration such as "15m0s" or "1h30m".
export function durationMs(d: string) {
  const unit: Record<string, number> = {
    ns: 1e-6,
    us: 1e-3,
    µs: 1e-3,
    ms: 1,
    s: 1000,
    m: 60000,
    h: 3600000,
  };
  let ms = 0;
  for (const m of d.matchAll(/(\d+(?:\.\d+)?)(ns|us|µs|ms|s|m|h)/g))
    ms += Number(m[1]) * unit[m[2]];
  return ms;
}

// relativeMs reads a relative time such as -15m, -24h or -7d.
export function relativeMs(r: string) {
  const m = /^-(\d+)([smhdw])$/.exec(r.trim());
  if (!m) return null;
  return (
    Number(m[1]) *
    { s: 1e3, m: 6e4, h: 3.6e6, d: 8.64e7, w: 6.048e8 }[m[2] as "s"]
  );
}

// ---- the search page's address -----------------------------------------

export type SearchState = { q: string; from: string; to: string };

// searchHash is the search page's link; the URL holds the whole state, so
// a link reproduces the search (in the viewer's own scope).
export function searchHash(s: Partial<SearchState>) {
  const p = new URLSearchParams();
  if (s.q) p.set("q", s.q);
  if (s.from) p.set("from", s.from);
  if (s.to) p.set("to", s.to);
  const rest = p.toString();
  return "#Search" + (rest ? "?" + rest : "");
}

export function parseSearchHash(hash: string): SearchState {
  const [path, search = ""] = hash.replace(/^#/, "").split("?");
  if (path !== "Search") return { q: "", from: "", to: "" };
  const p = new URLSearchParams(search);
  return {
    q: p.get("q") ?? "",
    from: p.get("from") ?? "",
    to: p.get("to") ?? "",
  };
}

// logsQuery is the Logs tab's query for a hit ("Logs of …" commands).
export function logsQuery(target: Ref, context: Ref[] = []) {
  const server =
    target.type === "server"
      ? target.name
      : context.find((c) => c.type === "server")?.name;
  const parts = ["in:logs"];
  if (server) parts.push("server:" + quote(server));
  if (target.type === "container")
    parts.push("container:" + quote(target.name));
  else if (target.type !== "server") parts.push(quote(target.name));
  return parts.join(" ");
}

// apiPath strips /api from a command's path, as api() adds it.
export const apiPath = (path: string) =>
  path.startsWith("/api/") ? path.slice(4) : path;
