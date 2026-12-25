// Generates src/generated/search-static.json, the command palette's static
// index (docs/design/search.md §8.4): every page with its area and
// keywords, the Settings categories and cards, and the H1–H3 headings of docs/*.md
// with the anchors the in-app Wiki gives them, so a doc hit opens
// #wiki/<page>/<heading>. `npm run build` runs it first.
//
// The page registry is src/lib/workspaces.ts, read with Node's own
// TypeScript type stripping (Node 22.18 or later, as the build image has).
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";

const web = path.join(path.dirname(fileURLToPath(import.meta.url)), "..");
const repo = path.join(web, "..");
const out = path.join(web, "src", "generated", "search-static.json");

const registry = await import(
  pathToFileURL(path.join(web, "src", "lib", "workspaces.ts")).href
);
const admin = new Set(registry.adminPages);
const pages = [...Object.entries(registry.pageAreas), ["Settings", "Settings"]]
  // A plugin's page is reached through its own name, not as "Plugin".
  .filter(([page]) => page !== "Plugin")
  .map(([page, area]) => ({
    page,
    area,
    keywords: registry.pageKeywords[page] ?? [],
    admin: admin.has(page),
  }));
// Settings categories and cards come from their own registry.
const catalog = await import(
  pathToFileURL(path.join(web, "src", "lib", "settings-catalog.ts")).href
);
const settings = catalog.paletteSettings();

// The Wiki's own choice of documents (src/modules/wiki/catalog-spec.json):
// every docs/*.md but the maintainers' trackers, and the README as
// Introduction.
const spec = JSON.parse(
  fs.readFileSync(
    path.join(web, "src", "modules", "wiki", "catalog-spec.json"),
    "utf8",
  ),
);
const excluded = new Set(spec.exclude);
const files = fs
  .readdirSync(path.join(repo, "docs"))
  .filter((f) => f.endsWith(".md") && !excluded.has(f))
  .sort()
  .map((f) => ({ file: f, full: path.join(repo, "docs", f) }));
for (const f of fs.readdirSync(path.join(repo, "docs", "flow-nodes")).sort())
  if (f.endsWith(".md"))
    files.push({
      file: "flow-nodes/" + f,
      full: path.join(repo, "docs", "flow-nodes", f),
    });
files.unshift({ file: "README.md", full: path.join(repo, "README.md") });
// The release notes are found by their title; three headings for every
// release would only crowd the rest out.
files.push({
  file: "CHANGELOG.md",
  full: path.join(repo, "CHANGELOG.md"),
  titleOnly: true,
});
// Titles the catalog gives a document that has no heading of its own.
const titles = new Map(
  spec.sections.flatMap((s) =>
    s.entries.filter((e) => e.title).map((e) => [e.file, e.title]),
  ),
);
const slugOf = (file) =>
  file === "README.md"
    ? "introduction"
    : file.replace(/\.md$/i, "").replace(/\//g, "-").toLowerCase();

// plain and slugger repeat the Wiki's (catalog.ts and markdown.tsx), so
// anchors match the ids the Wiki renders.
function plain(text) {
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
function slugger() {
  const seen = new Map();
  return (text) => {
    const base = plain(text)
      .toLowerCase()
      .trim()
      .replace(/[^\p{L}\p{N}\s_-]/gu, "")
      .replace(/\s/g, "-");
    const n = seen.get(base) ?? 0;
    seen.set(base, n + 1);
    return n ? `${base}-${n}` : base;
  };
}
const fenceRe = /^( {0,3})(`{3,}|~{3,})/;
const headingRe = /^ {0,3}(#{1,6})(?:\s+(.*?))?(?:\s+#+)?\s*$/;

const docs = [];
for (const { file, full, titleOnly } of files) {
  if (!fs.existsSync(full)) continue;
  const lines = fs.readFileSync(full, "utf8").split(/\r?\n/);
  const id = slugger();
  const slug = slugOf(file);
  let fence = "",
    doc = titles.get(file) ?? "";
  for (const l of lines) {
    const f = l.match(fenceRe);
    if (f) {
      if (!fence) fence = f[2][0];
      else if (f[2][0] === fence) fence = "";
      continue;
    }
    if (fence) continue;
    const h = l.match(headingRe);
    if (!h) continue;
    const text = h[2] ?? "",
      level = h[1].length,
      anchor = id(text),
      title = (titleOnly && titles.get(file)) || plain(text).trim();
    if (level === 1 && !doc) doc = title;
    if (level > (titleOnly ? 1 : 3) || !title) continue;
    docs.push({
      slug,
      doc: doc || title,
      title,
      // A page's title opens the page itself.
      anchor: level === 1 ? "" : anchor,
      level,
    });
  }
}

// One entry per line keeps diffs readable and the file small.
const json =
  "{\n" +
  Object.entries({ pages, settings, docs })
    .map(
      ([k, list]) =>
        `"${k}": [\n` + list.map((e) => JSON.stringify(e)).join(",\n") + "\n]",
    )
    .join(",\n") +
  "\n}\n";
fs.mkdirSync(path.dirname(out), { recursive: true });
if (!fs.existsSync(out) || fs.readFileSync(out, "utf8") !== json)
  fs.writeFileSync(out, json);
console.log(
  `search-static.json: ${pages.length} pages, ${settings.length} settings, ${docs.length} headings`,
);
