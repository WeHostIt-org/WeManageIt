// Writes dist/docs-bundle/, the in-app Wiki's pages for the public website
// (its own repository, which serves them under /docs from its wiki/ folder;
// see docs/RELEASES.md). The bundle is
//
//   manifest.json      version, commit, generatedAt and the Wiki's sections
//                      and docs, in the Wiki's order
//   pages/<slug>.md    each doc's Markdown
//
// and nothing else: the website builds its own search index from pages/.
//
// An entry with "published": false in catalog-spec.json is in the Wiki only:
// the bundle has neither the page nor its title or summary, and a link to it
// from a published page is written as plain text. This is the one way a
// page here differs from the document.
//
// The choice and order of documents is src/modules/wiki/catalog-spec.json;
// build, plain, summaryOf and slugOf repeat catalog.ts's, so every field is
// what the Wiki shows (tests/docs-bundle.mjs compares the two).
//
// VERSION (default dev) and CI_COMMIT_SHA (default git rev-parse HEAD) set
// the manifest's version and commit; DOCS_BUNDLE_OUT changes where it goes.
import { execFileSync } from "node:child_process";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";

const web = path.join(path.dirname(fileURLToPath(import.meta.url)), "..");
const repo = path.join(web, "..");

const { titleCase } = await import(
  pathToFileURL(path.join(web, "src", "lib", "workspaces.ts")).href
);
const { repoPath, rootDocs, wikiText } = await import(
  pathToFileURL(path.join(web, "src", "lib", "release-notes.ts")).href
);
const spec = JSON.parse(
  fs.readFileSync(
    path.join(web, "src", "modules", "wiki", "catalog-spec.json"),
    "utf8",
  ),
);

// sources reads what virtual:wiki-docs (vite.config.ts) serves the Wiki.
export function sources(root = repo) {
  const excluded = new Set(spec.exclude);
  const byFile = new Map();
  for (const file of fs.readdirSync(path.join(root, "docs")).sort())
    if (file.endsWith(".md") && !excluded.has(file))
      byFile.set(file, fs.readFileSync(path.join(root, "docs", file), "utf8"));
  const nodes = path.join(root, "docs", "flow-nodes");
  if (fs.existsSync(nodes))
    for (const file of fs.readdirSync(nodes).sort())
      if (file.endsWith(".md"))
        byFile.set(
          "flow-nodes/" + file,
          fs.readFileSync(path.join(nodes, file), "utf8"),
        );
  for (const file of rootDocs)
    byFile.set(
      file,
      wikiText(file, fs.readFileSync(path.join(root, file), "utf8")),
    );
  return byFile;
}

export function plain(text) {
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

// headingAt is the line of a page's title: its first "# " heading outside
// fenced code (a shell comment in an example is not one), or -1.
function headingAt(lines) {
  let fence = "";
  for (let i = 0; i < lines.length; i++) {
    const f = lines[i].match(/^ {0,3}(`{3,}|~{3,})/)?.[1];
    if (f) {
      if (!fence) fence = f[0];
      else if (f[0] === fence) fence = "";
    } else if (!fence && /^# ./.test(lines[i])) return i;
  }
  return -1;
}

// headingOf is a page's title as written, if it has one.
function headingOf(markdown) {
  const lines = markdown.split(/\r?\n/);
  return lines[headingAt(lines)]?.slice(2);
}

function summaryOf(markdown) {
  const lines = markdown.split(/\r?\n/);
  let i = headingAt(lines) + 1;
  const para = [];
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

const slugOf = (file) =>
  file === "README.md"
    ? "introduction"
    : file.replace(/\.md$/i, "").replace(/\//g, "-").toLowerCase();

const nodePage = (file) => file.startsWith("flow-nodes/");

// build is catalog.ts's, over byFile (path below docs/ → Markdown).
export function build(byFile) {
  const make = (e) => {
    const markdown = byFile.get(e.file);
    const title =
      e.title ?? (plain(headingOf(markdown) ?? e.label).trim() || e.label);
    return {
      slug: slugOf(e.file),
      file: e.file,
      path: repoPath(e.file),
      label: titleCase(e.label),
      title,
      summary: e.summary ?? summaryOf(markdown),
      published: e.published !== false,
      markdown,
    };
  };
  const listed = new Set();
  const sections = spec.sections.map((s) => ({
    title: titleCase(s.title),
    docs: s.entries
      .filter((e) => byFile.has(e.file))
      .map((e) => {
        listed.add(e.file);
        return make(e);
      }),
  }));
  const titleOf = (file) => plain(headingOf(byFile.get(file)) ?? file);
  const nodes = [...byFile.keys()]
    .filter((f) => nodePage(f) && !listed.has(f))
    .map((file) => make({ file, label: titleOf(file) }))
    .sort((a, b) => a.label.localeCompare(b.label));
  if (nodes.length) sections.push({ title: "Flow Nodes", docs: nodes });
  const more = [...byFile.keys()]
    .filter((f) => !nodePage(f) && !listed.has(f))
    .sort()
    .map((file) => {
      const heading = headingOf(byFile.get(file));
      return make({ file, label: plain(heading ?? file) });
    });
  if (more.length) sections.push({ title: "More", docs: more });
  return sections.filter((s) => s.docs.length);
}

// withoutLinksTo writes links to unpublished documents as their text. Links
// are relative to the page's own folder; code is left as it is.
export function withoutLinksTo(markdown, from, unpublished) {
  const link = /(?<!!)\[((?:[^\[\]]|\[[^\]]*\])*)\]\(([^()\s]+)\)/g;
  let fence = "";
  return markdown
    .split("\n")
    .map((line) => {
      const f = line.match(/^ {0,3}(`{3,}|~{3,})/)?.[1];
      if (f) {
        if (!fence) fence = f[0];
        else if (f[0] === fence) fence = "";
        return line;
      }
      if (fence) return line;
      return line.replace(link, (whole, text, to) => {
        if (/^[a-z][a-z0-9+.-]*:/i.test(to)) return whole;
        const target = path.posix.normalize(
          path.posix.join(path.posix.dirname(from), to.replace(/#.*$/, "")),
        );
        return unpublished.has(target) ? text : whole;
      });
    })
    .join("\n");
}

function commit() {
  if (process.env.CI_COMMIT_SHA) return process.env.CI_COMMIT_SHA;
  return execFileSync("git", ["rev-parse", "HEAD"], { cwd: repo })
    .toString()
    .trim();
}

// write replaces out with the bundle of the docs under root.
export function write(out, { root = repo, version, sha } = {}) {
  const all = build(sources(root));
  const unpublished = new Set(
    all.flatMap((s) => s.docs.filter((d) => !d.published).map((d) => d.path)),
  );
  const sections = all
    .map((s) => ({ ...s, docs: s.docs.filter((d) => d.published) }))
    .filter((s) => s.docs.length);
  const manifest = {
    version: (version ?? process.env.VERSION ?? "dev").replace(/^v/, ""),
    commit: sha ?? commit(),
    generatedAt: new Date().toISOString(),
    sections: sections.map((s) => ({
      title: s.title,
      docs: s.docs.map(({ slug, file, path, label, title, summary }) => ({
        slug,
        file,
        path,
        label,
        title,
        summary,
      })),
    })),
  };
  fs.rmSync(out, { recursive: true, force: true });
  fs.mkdirSync(path.join(out, "pages"), { recursive: true });
  for (const s of sections)
    for (const d of s.docs)
      fs.writeFileSync(
        path.join(out, "pages", d.slug + ".md"),
        withoutLinksTo(d.markdown, d.path, unpublished),
      );
  fs.writeFileSync(
    path.join(out, "manifest.json"),
    JSON.stringify(manifest, null, 2) + "\n",
  );
  return manifest;
}

if (
  process.argv[1] &&
  path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)
) {
  const out =
    process.env.DOCS_BUNDLE_OUT || path.join(web, "dist", "docs-bundle");
  const m = write(out);
  const pages = m.sections.reduce((n, s) => n + s.docs.length, 0);
  console.log(
    `Wrote ${path.relative(process.cwd(), out) || out}: WeManageIt ${m.version} (${m.commit.slice(0, 12)}), ${m.sections.length} sections, ${pages} pages.`,
  );
}
