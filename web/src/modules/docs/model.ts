// The Docs workspace (docs/DOCS-WORKSPACE.md): the shapes of /api/docs and
// the links of its spaces and pages. A space or page opens over the Spaces
// page at #docs/<space key>/<page path>, optionally ?h=<heading>.

export type Access = "view" | "edit" | "admin" | "pages";
export type Visibility = "restricted" | "internal" | "public";

export type DocsSettings = {
  createRole: "viewer" | "operator" | "admin";
  defaultVisibility: "restricted" | "internal";
  maxPageKb: number;
  maxImageMb: number;
  maxPageImagesMb: number;
  maxSpaceImagesMb: number;
  autosaveSeconds: number;
  searchLanguage: string;
  tocMinHeadings: number;
  fileTypes: string[];
  maxFileMb: number;
  svgImages: boolean;
  optimiseImages: boolean;
  maxImageWidth: number;
  /** The installation's scanner: the address only for administrators of
   * the whole installation (canSetScanner). */
  scannerAddress: string;
  scannerInstalled: boolean;
  scannerMaxMb: number;
  scannerRequired: boolean;
  unscannedDownload: "restricted" | "readers";
  version: number;
  updatedBy: string;
  updatedAt: string;
  canCreateSpaces: boolean;
  canManage: boolean;
  canSetScanner: boolean;
  /** These are a tenant's Docs (ui.tsx, InTenant). */
  tenant?: boolean;
  jobs?: JobProgress;
};

/** JobProgress is the background work still to do. */
export type JobProgress = {
  links: number;
  search: number;
  files: number;
  unscanned: number;
};

export type Space = {
  id: string;
  key: string;
  name: string;
  description: string;
  icon: string;
  visibility: Visibility;
  ownerId: string;
  ownerName: string;
  homePageId?: string;
  version: number;
  createdBy: string;
  createdAt: string;
  updatedAt: string;
  deletedAt?: string;
  deletedBy?: string;
  access: Access;
  pages: number;
  // The ids of the other workspaces it shows in.
  workspaces?: string[];
};

export type TreeNode = {
  id: string;
  parentId?: string;
  title: string;
  slug: string;
  path: string;
  position: number;
  access: Access;
};

export type Crumb = { id: string; title: string; path: string };

export type Page = {
  id: string;
  spaceId: string;
  spaceKey: string;
  spaceName: string;
  parentId?: string;
  slug: string;
  title: string;
  body: string;
  path: string;
  revision: number;
  position: number;
  createdByName: string;
  createdAt: string;
  updatedByName: string;
  updatedAt: string;
  deletedAt?: string;
  access: Access;
  breadcrumbs: Crumb[];
  hasDraft: boolean;
  tags: string[] | null;
  ownerId?: string;
  ownerName?: string;
  reviewBy?: string;
};

/** Attachment is an image or file stored with a page. */
export type Attachment = {
  id: string;
  url: string;
  name: string;
  contentType: string;
  kind: "image" | "file";
  size: number;
  width?: number;
  height?: number;
  optimised?: boolean;
  scan: "none" | "clean" | "unscanned" | "found";
  /** Whether the caller may download it (unscanned files go to fewer). */
  downloadable: boolean;
  createdByName: string;
  createdAt: string;
};

export type LinkedPage = {
  pageId: string;
  spaceKey: string;
  spaceName: string;
  title: string;
  path: string;
};

export type BrokenLink = LinkedPage & { href: string };

/** Alias is another address of a page. clash is a page the caller may read
 * that lives at the address or holds an alias there; of marks another
 * page's alias at this page's own address. */
export type Alias = { path: string; clash?: LinkedPage; of?: LinkedPage };

/** tagSearchLink opens Docs Search for pages carrying a tag. */
export function tagSearchLink(tag: string, spaceKey?: string): string {
  const q = new URLSearchParams({ tags: tag });
  if (spaceKey) q.set("space", spaceKey);
  return "#Docs%20search?" + q.toString();
}

export type TagCount = { tag: string; count: number };

export type RecentSearch = {
  query: string;
  space: string;
  tags: string[] | null;
  searchedAt: string;
};

/** searchLanguages are the languages full-text search can stem words in. */
export const searchLanguages: Record<string, string> = {
  simple: "None (Exact Words)",
  danish: "Danish",
  dutch: "Dutch",
  english: "English",
  finnish: "Finnish",
  french: "French",
  german: "German",
  italian: "Italian",
  norwegian: "Norwegian",
  portuguese: "Portuguese",
  spanish: "Spanish",
  swedish: "Swedish",
};

/** fileTypeChoices are the file types a page may hold, when settings allow. */
export const fileTypeChoices = [
  "pdf",
  "txt",
  "md",
  "csv",
  "json",
  "log",
  "zip",
  "gz",
  "7z",
  "tar",
  "docx",
  "xlsx",
  "pptx",
  "odt",
  "ods",
  "odp",
] as const;

/** snippetParts splits a search snippet on its match marks (U+0002 starts
 * a matched word, U+0003 ends it), for highlighting without markup. */
export function snippetParts(snippet: string) {
  const out: { text: string; match: boolean }[] = [];
  let match = false;
  let text = "";
  for (const ch of snippet) {
    if (ch === "\u0002" || ch === "\u0003") {
      if (text) out.push({ text, match });
      text = "";
      match = ch === "\u0002";
    } else text += ch;
  }
  if (text) out.push({ text, match });
  return out;
}

/** cleanTag turns typed text into a tag as the server keeps it. */
export function cleanTag(s: string) {
  return s
    .trim()
    .toLowerCase()
    .replace(/[\s_]+/g, "-")
    .replace(/[^a-z0-9-]/g, "")
    .replace(/-+/g, "-")
    .replace(/^-|-$/g, "")
    .slice(0, 40);
}

export function fileSize(bytes: number) {
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${Math.round(bytes / 1024)} KB`;
  return `${(bytes / 1024 / 1024).toFixed(1)} MB`;
}

export type Version = {
  revision: number;
  kind: "create" | "edit" | "restore" | "move";
  title: string;
  slug: string;
  body?: string;
  note: string;
  authorName: string;
  createdAt: string;
  size: number;
};

export type Draft = {
  title: string;
  body: string;
  baseRevision: number;
  savedAt: string;
};

export type Rule = {
  id?: string;
  pageId?: string;
  principalKind: "everyone" | "group" | "user";
  principalId: string;
  principalName?: string;
  access: "view" | "edit" | "admin" | "deny";
  from?: string;
  fromPath?: string;
  inherited?: boolean;
};

export type Rules = {
  rules: Rule[];
  inherited: Rule[];
  visibility: Visibility;
  ownerName: string;
  fingerprint: string;
};

export type Principals = {
  groups: { id: string; name: string }[];
  people: { id: string; name: string }[];
};

export type SearchResult = {
  pageId: string;
  spaceId: string;
  spaceKey: string;
  spaceName: string;
  title: string;
  path: string;
  tags: string[] | null;
  snippet: string;
};

export type TrashItem = {
  pageId: string;
  spaceId: string;
  spaceName: string;
  title: string;
  path: string;
  pages: number;
  deletedAt: string;
  deletedBy: string;
  // parentInTrash: the page above it is in the trash too, so it returns
  // with it or at a place chosen for it.
  parentInTrash: boolean;
};

export type Trash = { spaces: Space[]; pages: TrashItem[] };

export type Conflict = { error: string; code: "conflict"; current: Page };

export const visibilityLabels: Record<Visibility, string> = {
  restricted: "Restricted",
  internal: "Internal",
  public: "Public",
};

export const visibilityHints: Record<Visibility, string> = {
  restricted: "Only the people and groups you give access can open it.",
  internal: "Everyone who signs in here can read it.",
  public:
    "Everyone who signs in here can read it, and it can be published as a public site once public sites are set up. Nothing is published yet.",
};

export const accessLabels: Record<Rule["access"], string> = {
  view: "View",
  edit: "Edit",
  admin: "Admin",
  deny: "Deny",
};

/** The icons a space may have (internal/modules/docs Icons). */
export const spaceIcons = [
  "book",
  "book-open",
  "notebook",
  "library",
  "file-text",
  "folder",
  "server",
  "shield",
  "wrench",
  "life-buoy",
  "users",
  "graduation-cap",
  "rocket",
  "lightbulb",
  "globe",
  "database",
  "cloud",
  "code",
  "clipboard-list",
  "map",
] as const;

export type Route =
  | { kind: "spaces" }
  | { kind: "space"; space: string; path: string; heading: string };

/** routeFromHash reads #docs/<space>/<path…>?h=<heading>. */
export function routeFromHash(hash: string): Route {
  if (!hash.startsWith("#docs/")) return { kind: "spaces" };
  const [rest, query = ""] = hash.slice("#docs/".length).split("?");
  let parts: string[];
  try {
    parts = rest.split("/").filter(Boolean).map(decodeURIComponent);
  } catch {
    return { kind: "spaces" };
  }
  if (!parts.length) return { kind: "spaces" };
  const heading = new URLSearchParams(query).get("h") ?? "";
  return {
    kind: "space",
    space: parts[0],
    path: parts.slice(1).join("/"),
    heading,
  };
}

/** docsHash is the link of a space or a page in it. */
export function docsHash(space: string, path = "", heading = "") {
  const segs = [space, ...path.split("/").filter(Boolean)];
  return (
    "#docs/" +
    segs.map(encodeURIComponent).join("/") +
    (heading ? "?h=" + encodeURIComponent(heading) : "")
  );
}

/** resolvePath resolves a relative link written on the page at from
 * (a/b/c): "../x" is a sibling of b, "x" a sibling of c, "./x" a child of
 * c, "/x" the top of the space. null when it climbs above the space. */
export function resolvePath(from: string, link: string): string | null {
  const absolute = link.startsWith("/");
  const base = absolute ? [] : from.split("/").filter(Boolean);
  // A plain or ../ link is relative to the page's folder (its parent);
  // ./ is relative to the page itself, which can hold pages.
  if (!absolute && !link.startsWith("./")) base.pop();
  const out = [...base];
  for (const seg of link.split("/")) {
    if (seg === "" || seg === ".") continue;
    if (seg === "..") {
      if (!out.length) return null;
      out.pop();
    } else out.push(seg.replace(/\.md$/i, ""));
  }
  return out.join("/");
}

export type LinkTarget =
  | { kind: "external"; href: string }
  | { kind: "page"; path: string; heading: string }
  | { kind: "heading"; heading: string }
  | { kind: "app"; hash: string }
  | { kind: "file"; href: string }
  | { kind: "blocked" };

const attachmentRe =
  /^\/api\/docs\/attachments\/[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/;

/** isAttachment says an image source is an image stored with a page: the
 * only images a page loads. Other addresses are never fetched (no
 * tracking pixels, no requests to hosts the reader did not choose). */
export const isAttachment = (src: string) => attachmentRe.test(src);

/** linkTarget decides what a link in a page may be. Only http, https and
 * mailto leave the app; anything with another scheme (javascript:, data:,
 * vbscript:, file:…), a protocol-relative //host, or control characters
 * is blocked and shown as text. */
export function linkTarget(href: string, from: string): LinkTarget {
  const h = href.trim();
  if (!h || /[\u0000-\u001f\u007f\\]/.test(h)) return { kind: "blocked" };
  if (/^(https?:\/\/|mailto:)/i.test(h)) {
    try {
      const u = new URL(h);
      if (u.protocol === "http:" || u.protocol === "https:")
        return u.host
          ? { kind: "external", href: u.href }
          : { kind: "blocked" };
      return { kind: "external", href: h };
    } catch {
      return { kind: "blocked" };
    }
  }
  if (/^[a-z][a-z0-9+.-]*:/i.test(h) || h.startsWith("//"))
    return { kind: "blocked" };
  // A file stored with a page is downloaded, never opened as a page.
  if (attachmentRe.test(h.split("?")[0]))
    return { kind: "file", href: h.split("?")[0] };
  if (h.startsWith("/api/")) return { kind: "blocked" };
  if (h.startsWith("#docs/")) return { kind: "app", hash: h };
  if (h.startsWith("#")) return { kind: "heading", heading: h.slice(1) };
  const [pathPart, anchor = ""] = h.split("#");
  const path = resolvePath(from, pathPart);
  if (path === null) return { kind: "blocked" };
  return { kind: "page", path, heading: anchor };
}

/** childrenOf orders a tree's pages under each parent ("" is the top). */
export function childrenOf(nodes: TreeNode[]) {
  const out = new Map<string, TreeNode[]>();
  const byId = new Map(nodes.map((n) => [n.id, n]));
  // A page in a loop of parents (which Core no longer lets happen) hangs
  // at the top, so every page is shown once and no walk goes round.
  const parent = new Map<string, string>();
  for (const n of nodes)
    parent.set(n.id, n.parentId && byId.has(n.parentId) ? n.parentId : "");
  const settled = new Set<string>([""]);
  for (const n of nodes) {
    const path: string[] = [];
    const onPath = new Set<string>();
    let cur = n.id;
    while (!settled.has(cur)) {
      if (onPath.has(cur)) {
        parent.set(cur, "");
        break;
      }
      onPath.add(cur);
      path.push(cur);
      cur = parent.get(cur) ?? "";
    }
    for (const id of path) settled.add(id);
  }
  for (const n of nodes) {
    const p = parent.get(n.id) ?? "";
    out.set(p, [...(out.get(p) ?? []), n]);
  }
  for (const list of out.values())
    list.sort(
      (a, b) =>
        a.position - b.position ||
        a.title.localeCompare(b.title, undefined, { sensitivity: "base" }),
    );
  return out;
}

/** ancestors is a page and the pages above it, nearest first, stopping at
 * a loop. */
export function ancestors(nodes: TreeNode[], id: string): string[] {
  const byId = new Map(nodes.map((n) => [n.id, n]));
  const out: string[] = [];
  const seen = new Set<string>();
  for (
    let n = byId.get(id);
    n && !seen.has(n.id);
    n = byId.get(n.parentId ?? "")
  ) {
    seen.add(n.id);
    out.push(n.id);
  }
  return out;
}

export type Drop = { parentId: string; position: number };

/** dropFor is where a page dropped before, after or inside target goes:
 * its new parent and its place among the parent's other pages. */
export function dropFor(
  nodes: TreeNode[],
  moving: string,
  target: string,
  where: "before" | "after" | "inside",
): Drop | null {
  if (moving === target) return null;
  const byId = new Map(nodes.map((n) => [n.id, n]));
  // Never under itself.
  if (ancestors(nodes, target).includes(moving)) return null;
  const kids = childrenOf(nodes);
  if (where === "inside")
    return {
      parentId: target,
      position: (kids.get(target) ?? []).filter((n) => n.id !== moving).length,
    };
  const t = byId.get(target);
  if (!t) return null;
  const parentId = t.parentId && byId.has(t.parentId) ? t.parentId : "";
  const siblings = (kids.get(parentId) ?? []).filter((n) => n.id !== moving);
  const i = siblings.findIndex((n) => n.id === target);
  return { parentId, position: where === "before" ? i : i + 1 };
}

/** slugify makes a slug as Core does (Slugify). */
export function slugify(title: string, max = 80) {
  const s = title
    .normalize("NFKD")
    .replace(/[̀-ͯ]/g, "")
    .replace(/ß/g, "ss")
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-|-$/g, "")
    .slice(0, max)
    .replace(/-+$/, "");
  return s || "page";
}

// --- Live blocks and assets (DW3) -------------------------------------------

/** The kinds of live block, with the words shown for each. */
export const liveKinds: Record<string, string> = {
  asset: "Inventory Asset",
  monitor: "Uptime Check",
  slo: "SLO",
  runbook: "Runbook",
  action: "Action",
  flow: "Flow",
  "recovery-plan": "Recovery Plan",
  "iac-project": "IaC Project",
};

/** A page shows at most this many live blocks; the rest show as code. */
export const maxLiveBlocks = 20;

export type LiveRef = { kind: string; ref: string };

export type LiveCard = {
  kind: string;
  ref: string;
  available: boolean;
  title?: string;
  status?: string;
  facts?: { label: string; value: string }[];
  points?: number[];
  run?: { label: string; version: number };
  link?: string;
  /** Longer plain text shown as it is (an IaC project's README). */
  text?: string;
};

export type LiveRunResult = { status: number; result: unknown };

/** RunbookMade is a Runbook made from a page, and what did not fit. */
export type RunbookMade = { runbook: { id: string }; cut: string[] };

export type PageService = {
  assetId: string;
  available: boolean;
  name?: string;
  kind?: string;
};

export type Template = {
  key: string;
  title: string;
  description: string;
  body: string;
};

const liveRefPattern = /^[A-Za-z0-9][A-Za-z0-9:._-]{0,127}$/;

/**
 * liveBlockOf decides whether a fenced block is a live block: its info
 * string is `live`, alone, and its text one line, "<kind> <id>", with a
 * known kind and a valid ID, then only blank lines. Anything else is an
 * ordinary code block. Core decides the same way
 * (internal/modules/docs/live.go); both are tested against
 * live-blocks.json.
 */
export function liveBlockOf(info: string, text: string): LiveRef | null {
  if (info.trim() !== "live") return null;
  const lines = text.replace(/\r\n/g, "\n").split("\n");
  const f = lines[0].trim().split(/\s+/);
  if (
    f.length !== 2 ||
    !Object.hasOwn(liveKinds, f[0]) ||
    !liveRefPattern.test(f[1])
  )
    return null;
  if (lines.slice(1).some((l) => l.trim() !== "")) return null;
  return { kind: f[0], ref: f[1] };
}

// closesFence: at most three spaces, at least n of c, then only spaces.
function closesFence(line: string, c: string, n: number) {
  const t = line.replace(/^ +/, "");
  if (line.length - t.length > 3) return false;
  let k = 0;
  while (k < t.length && t[k] === c) k++;
  return k >= n && t.slice(k).replace(/[ \t]+$/, "") === "";
}

/**
 * liveBlocksOf lists a page's live blocks, in order, each time it
 * appears: fenced blocks that open at the start of a line (not indented,
 * not in a quote or list) and that liveBlockOf accepts.
 */
export function liveBlocksOf(source: string): LiveRef[] {
  const out: LiveRef[] = [];
  const lines = source.replace(/\r\n/g, "\n").split("\n");
  for (let i = 0; i < lines.length; i++) {
    const l = lines[i];
    const c = l.startsWith("```") ? "`" : l.startsWith("~~~") ? "~" : "";
    if (!c) continue;
    let n = 0;
    while (n < l.length && l[n] === c) n++;
    const info = l.slice(n);
    if (c === "`" && info.includes("`")) continue;
    const inner: string[] = [];
    let j = i + 1;
    for (; j < lines.length; j++) {
      if (closesFence(lines[j], c, n)) break;
      inner.push(lines[j]);
    }
    i = j;
    const ref = liveBlockOf(info, inner.join("\n"));
    if (ref) out.push(ref);
  }
  return out;
}

export const liveKey = (r: LiveRef) => r.kind + " " + r.ref;

/** liveRefsOf lists the live blocks a page asks Core for: each once, in
 * order, at most maxLiveBlocks. */
export function liveRefsOf(source: string): LiveRef[] {
  const out: LiveRef[] = [];
  const seen = new Set<string>();
  for (const r of liveBlocksOf(source)) {
    if (seen.has(liveKey(r))) continue;
    seen.add(liveKey(r));
    out.push(r);
  }
  return out.slice(0, maxLiveBlocks);
}
/** liveSource is the Markdown of a live block. */
export const liveSource = (kind: string, ref: string) =>
  "```live\n" + kind + " " + ref.trim() + "\n```";

/** sparkSummary says in words what a response-time chart shows. */
export function sparkSummary(points: number[]): string {
  const seen = points.filter((p) => p > 0);
  if (!seen.length) return "No response times in the last 24 hours.";
  const lo = Math.min(...seen),
    hi = Math.max(...seen);
  return `Response times over the last 24 hours, from ${lo} to ${hi} ms; the latest ${points[points.length - 1] || "not measured"}${points[points.length - 1] ? " ms" : ""}.`;
}
