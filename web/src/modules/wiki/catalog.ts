import { titleCase, type Page } from "../../lib/workspaces";
import { repoPath, rootDocs } from "../../lib/release-notes";
import wikiDocs from "virtual:wiki-docs";
import spec from "./catalog-spec.json";

// The Wiki is built from the repository's own documentation: every
// docs/*.md file (with the README as the introduction and CHANGELOG.md as
// the release notes, lib/release-notes.ts) is read at build time, so the Wiki always matches the release it ships in.
//
// Audit of docs/ (2026-10-27). These are written for the people who build
// WeManageIt, not for the people who run it, so the Wiki leaves them out
// (catalog-spec.json "exclude"):
// - FEATURE-CHECKLIST.md: the roadmap tracker of WMI item IDs and status.
// - VERIFICATION.md: the dated log of test evidence behind each feature.
// - AUTOMATION-DESIGN-PLAN.md: a design contract that is partly proposed;
//   shown as documentation it would describe features that do not exist.
// - SECURITY-SCAN.md: the maintainers' SAST triage notes.
// - TENANCY.md: the multi-tenancy design record; nothing in it is a feature
//   people can use yet.
// docs/flow-nodes/*.md, the reference page of each Flow node, are read too
// and listed under Flow Nodes; their slugs keep the folder (flow-nodes-if).
// docs/design (design references and prototypes), docs/examples (sample
// files, shown as file references) and docs/openapi.json (the API page is
// its reader) are not Markdown pages and are not read.
//
// catalog-spec.json is the one list of what the Wiki shows and in what
// order; the command palette's index (scripts/search-static.mjs) and the
// website's docs bundle (scripts/docs-bundle.mjs) read it too.
// virtual:wiki-docs (vite.config.ts) holds those files' Markdown by file
// name; a glob would also bundle the excluded ones.
const sources: Record<string, string> = wikiDocs;

type Entry = {
  file: string;
  // The short name in the index, matching the page it documents.
  label: string;
  // For a document without a heading or opening sentence of its own (the
  // README): what to show instead of what is read from it.
  title?: string;
  summary?: string;
  pages?: Page[];
};
// description is the section's line on the Wiki's home: what its documents
// cover, short enough to show whole.
type SectionSpec = { title: string; description: string; entries: Entry[] };

// Sections follow the workspace areas, so a page's documentation is where
// its page is. A new doc that is neither listed nor excluded still appears,
// under More, so nothing written is ever missing from the Wiki.
const specs = spec.sections as SectionSpec[];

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
export type Section = {
  title: string;
  // The section's address (#wiki/section/<slug>).
  slug: string;
  // One line about the section; "" for none.
  description: string;
  docs: Doc[];
};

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

// headingAt is the line of a page's title: its first "# " heading outside
// fenced code (a shell comment in an example is not one), or -1.
export function headingAt(lines: string[]) {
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
export function headingOf(markdown: string) {
  const lines = markdown.split(/\r?\n/);
  return lines[headingAt(lines)]?.slice(2);
}

// summaryOf is a page's first sentence of prose, for the Wiki's home.
export function summaryOf(markdown: string) {
  const lines = markdown.split(/\r?\n/);
  let i = headingAt(lines) + 1;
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

// readable is a document as the Wiki shows it. The Markdown reader builds
// text, never HTML, so the few HTML lines GitLab draws (the README's centred
// banner and badges, folded sections, comments) would show as tags: comments
// and centred blocks go, a fold's summary becomes a heading, and an alert
// (> [!WARNING]) is a quote that starts with its title.
export function readable(markdown: string) {
  const out: string[] = [];
  let fence = "",
    comment = false,
    centred = false;
  for (const l of markdown.split(/\r?\n/)) {
    const f = l.match(/^ {0,3}(`{3,}|~{3,})/)?.[1];
    if (f && !comment && !centred) {
      if (!fence) fence = f[0];
      else if (f[0] === fence) fence = "";
    } else if (!fence) {
      if (comment) {
        comment = !l.includes("-->");
        continue;
      }
      if (/^ {0,3}<!--/.test(l)) {
        comment = !l.includes("-->");
        continue;
      }
      if (centred) {
        centred = !/^\s*<\/div>/i.test(l);
        continue;
      }
      if (/^\s*<div\b/i.test(l)) {
        centred = !/<\/div>/i.test(l);
        continue;
      }
      const fold = l.match(
        /^\s*(?:<details[^>]*>\s*)?<summary>(.*?)<\/summary>\s*$/i,
      );
      if (fold) {
        out.push("", "### " + fold[1].replace(/<[^>]+>/g, "").trim(), "");
        continue;
      }
      if (/^\s*<\/?details[^>]*>\s*$/i.test(l)) continue;
      const alert = l.match(/^ {0,3}> ?\[!([a-z]+)\]\s*(.*?)\s*$/i);
      if (alert) {
        const kind =
          alert[1][0].toUpperCase() + alert[1].slice(1).toLowerCase();
        out.push(`> **${alert[2] || kind}**`, ">");
        continue;
      }
    }
    out.push(l);
  }
  return out.join("\n");
}

const sectionSlug = (title: string) =>
  title
    .toLowerCase()
    .replace(/[^\p{L}\p{N}]+/gu, "-")
    .replace(/^-|-$/g, "");

const slugOf = (file: string) =>
  file === "README.md"
    ? "introduction"
    : file.replace(/\.md$/i, "").replace(/\//g, "-").toLowerCase();

const nodePage = (file: string) => file.startsWith("flow-nodes/");

export function build(from: Record<string, string>): {
  sections: Section[];
  docs: Doc[];
} {
  const byFile = new Map<string, string>();
  for (const [file, markdown] of Object.entries(from))
    byFile.set(file, markdown);
  const make = (e: Entry, section: string): Doc => {
    const markdown = byFile.get(e.file)!;
    const title =
      e.title ?? (plain(headingOf(markdown) ?? e.label).trim() || e.label);
    return {
      slug: slugOf(e.file),
      file: e.file,
      path: repoPath(e.file),
      label: titleCase(e.label),
      title,
      summary: e.summary ?? summaryOf(markdown),
      section,
      markdown,
      pages: e.pages ?? [],
    };
  };
  const listed = new Set<string>();
  const section = (title: string, docs: Doc[], description = ""): Section => ({
    title,
    slug: sectionSlug(title),
    description,
    docs,
  });
  const sections: Section[] = specs.map((s) =>
    section(
      titleCase(s.title),
      s.entries
        .filter((e) => byFile.has(e.file))
        .map((e) => {
          listed.add(e.file);
          return make(e, titleCase(s.title));
        }),
      s.description,
    ),
  );
  const titleOf = (file: string) => plain(headingOf(byFile.get(file)!) ?? file);
  const nodes = [...byFile.keys()]
    .filter((f) => nodePage(f) && !listed.has(f))
    .map((file) => make({ file, label: titleOf(file) }, "Flow Nodes"))
    .sort((a, b) => a.label.localeCompare(b.label));
  if (nodes.length)
    sections.push(section("Flow Nodes", nodes, spec.flowNodes.description));
  const more = [...byFile.keys()]
    .filter((f) => !nodePage(f) && !listed.has(f))
    .sort()
    .map((file) => {
      const heading = headingOf(byFile.get(file)!);
      return make({ file, label: plain(heading ?? file) }, "More");
    });
  // Unplaced documents share no subject, so nothing describes them.
  if (more.length) sections.push(section("More", more));
  const kept = sections.filter((s) => s.docs.length);
  return { sections: kept, docs: kept.flatMap((s) => s.docs) };
}

export const { sections, docs } = build(sources);
export const docBySlug = new Map(docs.map((d) => [d.slug, d]));
export const sectionBySlug = new Map(sections.map((s) => [s.slug, s]));
export const sectionOf = (doc: Doc) =>
  sections.find((s) => s.docs.includes(doc))!;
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
  const file = rootDocs.includes(full) ? full : full.replace(/^docs\//, "");
  const doc = docByFile.get(file);
  if (doc) return { kind: "wiki", slug: doc.slug, anchor };
  return { kind: "file", path: full };
}
