// Checks that the documentation still matches the app (docs/RELEASES.md,
// "Docs health"): links, headings and pictures that exist, the pages,
// settings and API routes a document names, every document's place in the
// Wiki, its tables, the workspaces the README describes, the feature
// checklist, the tenancy table inventory, and the registries behind pages, sections
// and rights. It reads files only, needs no build, browser or server, and
// takes a few seconds.
//
//   npm run docs:health                     prints what is wrong, and how
//                                           much of the checklist is built
//                                           and how many tables are whose
//   npm run docs:health -- --report <file>  also writes a Code Quality
//                                           report for the merge request
//
// It exits with 1 when it finds anything. TypeScript registries are read
// with Node's own type stripping, as search-static.mjs does.
import fs from "node:fs";
import path from "node:path";
import { createHash } from "node:crypto";
import { fileURLToPath, pathToFileURL } from "node:url";
import { build, plain, sources } from "./docs-bundle.mjs";

const web = path.join(path.dirname(fileURLToPath(import.meta.url)), "..");
const repo = path.join(web, "..");
const lib = (name) =>
  import(pathToFileURL(path.join(web, "src", "lib", name)).href);

const fenceRe = /^\s{0,8}(?:[-*>]\s+)?(`{3,}|~{3,})/;
const headingRe = /^ {0,3}(#{1,6})(?:\s+(.*?))?(?:\s+#+)?\s*$/;

// slugger gives headings the ids the Wiki gives them (search-static.mjs).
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

// scan splits a document into its lines of text (fenced code left out) and
// its headings' ids.
export function scan(markdown) {
  const id = slugger();
  const anchors = new Set();
  const text = [];
  const code = [];
  let fence = "";
  markdown.split(/\r?\n/).forEach((line, i) => {
    const f = line.match(fenceRe)?.[1];
    if (f && (!fence || (f[0] === fence[0] && f.length >= fence.length))) {
      fence = fence ? "" : f;
      return;
    }
    if (fence) return void code.push({ line: i + 1, text: line });
    const h = line.match(headingRe);
    if (h) anchors.add(id(h[2] ?? ""));
    for (const m of line.matchAll(/<a\s+(?:id|name)="([^"]+)"/g))
      anchors.add(m[1]);
    text.push({ line: i + 1, text: line });
  });
  return { anchors, text, code };
}

// links are a line's Markdown and HTML targets, outside inline code.
export function links(line) {
  const out = [];
  const bare = line.replace(/`+[^`]*`+/g, (s) => " ".repeat(s.length));
  for (const m of bare.matchAll(
    /(!?)\[(?:[^\]\\]|\\.)*\]\(\s*<?([^)\s>]+)>?(?:\s+"[^"]*")?\s*\)/g,
  ))
    out.push({ target: m[2], image: m[1] === "!" });
  for (const m of bare.matchAll(/<(img|a)\s[^>]*?(?:src|href)="([^"]+)"/g))
    out.push({ target: m[2], image: m[1] === "img" });
  // A picture inside a link: [![alt](picture)](target).
  for (const m of bare.matchAll(/\)\]\(\s*([^)\s]+)\s*\)/g))
    out.push({ target: m[1], image: false });
  return out;
}

const placeholder = (s) => /^(\{.*\}|<.*>|:\w+|\.\.\.|…|\*)$/.test(s);

// apiIndex answers whether a route a document names is in the contract. A
// path that is the start of others names the group, as "/api/costs" does.
export function apiIndex(spec) {
  const routes = Object.entries(spec.paths).map(([p, ops]) => ({
    parts: p.split("/").filter(Boolean),
    methods: new Set(Object.keys(ops).map((m) => m.toUpperCase())),
  }));
  const fits = (want, have) =>
    want === have ||
    placeholder(want) ||
    placeholder(have) ||
    // {id}.csv and {name}:retag keep a fixed part beside the parameter.
    (want.endsWith("*") && have.startsWith(want.slice(0, -1))) ||
    (have.includes("{") &&
      new RegExp(
        "^" +
          have
            .split(/\{[^}]*\}/)
            .map((s) => s.replace(/[.*+?^${}()|[\]\\]/g, "\\$&"))
            .join(".+") +
          "$",
      ).test(want));
  return (route, method) => {
    const parts = route.split("/").filter(Boolean);
    const found = routes.filter(
      (r) =>
        r.parts.length >= parts.length &&
        parts.every((s, i) => fits(s, r.parts[i])),
    );
    if (!found.length) return "missing";
    const exact = found.filter((r) => r.parts.length === parts.length);
    if (method && exact.length && !exact.some((r) => r.methods.has(method)))
      return "method";
    return "";
  };
}

// apiRoutes are the /api routes in inline code: "GET /api/x", "/api/x",
// "PUT/DELETE /api/x" and "GET, POST /api/x". Another service's address
// (https://host/api/…) is not one.
export function apiRoutes(line) {
  const out = [];
  for (const span of line.matchAll(/`([^`]+)`/g)) {
    const m = span[1].match(
      /^(?:((?:GET|POST|PUT|PATCH|DELETE)(?:(?:\s*[,/|]\s*|\s+)(?:GET|POST|PUT|PATCH|DELETE))*)\s+)?(\/api\/(?:<[^>]*>|[^\s`])*)/,
    );
    if (!m) continue;
    const cut = m[2].split(/[?#[]/)[0];
    // "/api/costs/…" and "/api/backup-*" name a group of routes.
    const group = /(?:\/|…|\.\.\.|\*)$/.test(cut);
    const route = cut.replace(/(?:[.,;:/]|…)+$/, "");
    if (route === "/api") continue;
    const methods = (!group && m[1]?.match(/[A-Z]+/g)) || [""];
    for (const method of methods) out.push({ method, route });
  }
  return out;
}

// appLinks are the app's own addresses a document gives in inline code.
export function appLinks(line) {
  return [...line.matchAll(/`#((?:observe|settings)\/[a-z0-9-]+)[^`]*`/g)].map(
    (m) => m[1],
  );
}

// settingsPaths are "Settings → Category → Card" in bold or running text;
// each gives the words after the first arrow.
export function settingsPaths(line) {
  return [...line.matchAll(/\*\*Settings((?:\s*[→›]\s*[^→›*]+)+)\*\*/g)].map(
    (m) =>
      m[1]
        .split(/[→›]/)
        .map((s) => plain(s).trim())
        .filter(Boolean),
  );
}

// Routes and Settings that are not WeManageIt's, or not in its contract:
// the update page answers /api/maintenance before Core starts.
const elsewhere = {
  routes: {
    "docs/API.md": ["/api/maintenance"],
    "docs/AI-LOCAL-MODELS.md": ["/api/version", "/api/tags", "/api/ps"],
    "docs/ARCHITECTURE.md": ["/api/endpoints/{id}/docker"],
    "docs/PLUGINS.md": ["/api/v1"],
  },
  // The Settings tab of an Action, a Flow or a dashboard, and other
  // products' own settings.
  settings: {
    "docs/ACTIONS.md": ["Copy in Another Language", "Where It Runs"],
    "docs/AUTOMATION-STORAGE.md": ["Where It Runs"],
    "docs/CHANGE-CALENDAR.md": ["Apps"],
    "docs/DASHBOARDS.md": ["Annotations"],
    "docs/FLOW-INSIGHTS.md": ["Insights"],
    "docs/FLOWS.md": ["Automatic Runs"],
    "docs/IMPORT.md": ["Profile", "Export", "Backup"],
    "docs/NOTIFICATIONS.md": ["Webhooks"],
    "docs/SCRIPT-ISOLATION.md": ["Isolation"],
    "docs/UPGRADES.md": ["Where It Runs"],
  },
};

// tables finds rows that do not fit their table: another number of cells
// than its heading, or a row that belongs to no table, as a merge leaves
// them. Lines are what scan returns.
export function tables(lines) {
  const row = (t) => /^\s*\|/.test(t ?? "");
  const cells = (t) =>
    t
      .trim()
      .replace(/\\\|/g, "")
      .replace(/^\||\|$/g, "")
      .split("|").length;
  const out = [];
  let width = 0;
  lines.forEach(({ line, text }, i) => {
    const joined = lines[i - 1]?.line === line - 1 && row(lines[i - 1].text);
    if (!row(text)) return;
    if (!joined) {
      const rule = lines[i + 1];
      width =
        rule?.line === line + 1 && /^[\s|:-]*-[\s|:-]*$/.test(rule.text)
          ? cells(rule.text)
          : 0;
      if (!width)
        return void out.push({ line, message: "A row without a table" });
    }
    if (width && cells(text) !== width)
      out.push({
        line,
        message: `The row has ${cells(text)} cells, its table ${width}`,
      });
  });
  return out;
}

/**
 * check returns every problem as { check, file, line, message }.
 * options replace what it reads, for the tests.
 */
export async function check(options = {}) {
  const root = options.root ?? repo;
  const problems = [];
  const add = (kind, file, line, message) =>
    problems.push({ check: kind, file, line, message });

  // Every Markdown file under docs/, the README and the changelog. Plans under
  // docs/design describe what was meant to be built, so only their links
  // are checked.
  const files = ["README.md", "CHANGELOG.md"];
  (function walk(dir) {
    for (const e of fs
      .readdirSync(path.join(root, dir), { withFileTypes: true })
      .sort((a, b) => (a.name < b.name ? -1 : 1)))
      if (e.isDirectory()) walk(dir + "/" + e.name);
      else if (e.name.endsWith(".md")) files.push(dir + "/" + e.name);
  })("docs");
  const pages = new Map(
    files.map((f) => [f, scan(fs.readFileSync(path.join(root, f), "utf8"))]),
  );

  // Links, headings and pictures.
  const exists = new Map();
  const there = (rel) => {
    if (!exists.has(rel)) exists.set(rel, fs.existsSync(path.join(root, rel)));
    return exists.get(rel);
  };
  for (const [file, page] of pages)
    for (const { line, text } of page.text)
      for (const { target, image } of links(text)) {
        if (/^(?:[a-z][a-z0-9+.-]*:|\/\/)/i.test(target)) continue;
        let [rel, anchor] = target.split("#");
        try {
          rel = decodeURIComponent(rel.split("?")[0]);
          anchor = anchor && decodeURIComponent(anchor);
        } catch {
          add("Links", file, line, `${target} is not a valid address`);
          continue;
        }
        const to = rel
          ? path.posix.normalize(path.posix.join(path.posix.dirname(file), rel))
          : file;
        if (to.startsWith("../") || rel.startsWith("/")) {
          add("Links", file, line, `${target} leaves the repository`);
        } else if (!there(to)) {
          add(
            image ? "Pictures" : "Links",
            file,
            line,
            `${target} does not exist`,
          );
        } else if (
          anchor &&
          pages.has(to) &&
          !pages.get(to).anchors.has(anchor)
        )
          add("Links", file, line, `${to} has no heading #${anchor}`);
      }

  // Tables, except in designs, which are history.
  for (const [file, page] of pages)
    if (!/^docs\/(?:design|_discard)\//.test(file) && file !== "CHANGELOG.md")
      for (const { line, message } of tables(page.text))
        add("Tables", file, line, message);

  // Every document's title and place in the Wiki.
  const spec =
    options.catalog ??
    JSON.parse(
      fs.readFileSync(
        path.join(web, "src", "modules", "wiki", "catalog-spec.json"),
        "utf8",
      ),
    );
  const byFile = sources(root);
  const { titleCase, pageAreas, observeSlugs, workspaceAreas } =
    await lib("workspaces.ts");
  const { repoPath } = await lib("release-notes.ts");
  // The README describes every workspace.
  const readme = pages.get("README.md").text;
  for (const area of workspaceAreas) {
    const name = titleCase(area).replace("&", "&amp;");
    if (
      !readme.some((l) =>
        l.text
          .toLowerCase()
          .startsWith(`<summary><b>${name.toLowerCase()}</b>`),
      )
    )
      add("README", "README.md", 1, `Does not describe the workspace ${area}`);
  }
  const at = "web/src/modules/wiki/catalog-spec.json";
  const listed = new Set();
  const titled = new Set();
  for (const s of spec.sections)
    for (const e of s.entries) {
      if (listed.has(e.file)) add("Wiki", at, 1, `${e.file} is listed twice`);
      listed.add(e.file);
      if (e.title) titled.add(e.file);
      if (!byFile.has(e.file))
        add("Wiki", at, 1, `${e.file} is listed and does not exist`);
      for (const p of e.pages ?? [])
        if (p !== "Settings" && !Object.hasOwn(pageAreas, p))
          add(
            "Wiki",
            at,
            1,
            `${e.file} names a page that does not exist: ${p}`,
          );
    }
  for (const [file, markdown] of byFile) {
    const where = repoPath(file);
    if (!file.startsWith("flow-nodes/") && !listed.has(file))
      add("Wiki", where, 1, "Not in the Wiki: add it to catalog-spec.json");
    if (
      !titled.has(file) &&
      !pages.get(where)?.text.some((l) => /^# \S/.test(l.text))
    )
      add("Wiki", where, 1, "Has no title (a first line starting with #)");
    if (!markdown.trim()) add("Wiki", where, 1, "Is empty");
  }
  const slugs = new Map();
  for (const s of build(byFile))
    for (const d of s.docs) {
      if (slugs.has(d.slug))
        add("Wiki", d.path, 1, `Has the same address as ${slugs.get(d.slug)}`);
      slugs.set(d.slug, d.path);
      if (!d.summary) add("Wiki", d.path, 1, "Has no opening paragraph");
    }

  // The routes, pages and settings the Wiki's documents name.
  const openapi =
    options.openapi ??
    JSON.parse(
      fs.readFileSync(path.join(root, "docs", "openapi.json"), "utf8"),
    );
  const known = apiIndex(openapi);
  const { settingsCategories } = await lib("settings-catalog.ts");
  for (const file of byFile.keys()) {
    // The release notes name what each release had, not what is here now.
    if (file === "CHANGELOG.md") continue;
    const where = repoPath(file);
    for (const { line, text } of pages.get(where).text) {
      for (const { method, route } of apiRoutes(text)) {
        if (elsewhere.routes[where]?.includes(route)) continue;
        const bad = known(route, method);
        if (bad === "missing")
          add("API routes", where, line, `${route} is not in the API contract`);
        else if (bad)
          add("API routes", where, line, `${route} does not answer ${method}`);
      }
      for (const link of appLinks(text)) {
        const [area, name] = link.split("/");
        if (area === "observe" && !Object.hasOwn(observeSlugs, name))
          add("Pages", where, line, `#${link} opens no page`);
        if (
          area === "settings" &&
          !settingsCategories.some((c) => c.slug === name)
        )
          add("Pages", where, line, `#${link} opens no Settings category`);
      }
      for (const [first, second] of settingsPaths(text)) {
        if (elsewhere.settings[where]?.includes(first)) continue;
        const category = settingsCategories.find((c) => c.title === first);
        if (!category) {
          add("Settings", where, line, `Settings has no category ${first}`);
          continue;
        }
        if (
          second &&
          ![...category.cards, ...category.elsewhere].some(
            (c) => c.title === second || (c.fields ?? []).includes(second),
          )
        )
          add("Settings", where, line, `Settings → ${first} has no ${second}`);
      }
    }
  }

  // Titles in Settings and the Wiki's sections are Title Case (DESIGN.md);
  // headings inside a document are sentence case and are left alone.
  const settingsFile = "web/src/lib/settings-catalog.ts";
  for (const c of settingsCategories)
    for (const t of [c.title, ...c.cards.map((x) => x.title)])
      if (titleCase(t) !== t)
        add("Titles", settingsFile, 1, `"${t}" should be "${titleCase(t)}"`);

  checklist(
    options.checklist ??
      fs.readFileSync(path.join(root, "docs", "FEATURE-CHECKLIST.md"), "utf8"),
    add,
  );
  tableInventory(
    options.tenancy ??
      fs.readFileSync(path.join(root, "docs", "TENANCY.md"), "utf8"),
    add,
  );
  await registries(root, add, openapi);
  return problems.sort(
    (a, b) =>
      a.check.localeCompare(b.check) ||
      a.file.localeCompare(b.file) ||
      a.line - b.line,
  );
}

// checklist: ids once each and never a retired one, a document for every
// built group, and no counts written by hand: every branch that adds an item
// would change the same lines. It returns the counts instead, as area →
// [implemented, remaining]. Remaining keeps some built items beside what is
// left of them, so the box may differ from the section.
export function checklist(markdown, add) {
  const file = "docs/FEATURE-CHECKLIST.md";
  const retired = new Set(
    [
      ...(markdown.split(/^## Retired IDs$/m)[1] ?? "").matchAll(
        /^\| ([A-Z]+-\d+) \|/gm,
      ),
    ].map((m) => m[1]),
  );
  const seen = new Map();
  const counts = new Map();
  let part = "",
    area = "",
    group = null;
  const closeGroup = () => {
    if (group && group.rows && !group.doc)
      add("Checklist", file, group.line, `${group.title} links no document`);
    group = null;
  };
  markdown.split(/\r?\n/).forEach((text, i) => {
    const line = i + 1;
    const h = text.match(/^(#{2,4}) (.+)$/);
    if (h) {
      closeGroup();
      if (h[1] === "##") [part, area] = [h[2].trim(), ""];
      else if (h[1] === "###") area = h[2].trim();
      if (part === "Implemented" && h[1] !== "##")
        group = { title: h[2].trim(), line, rows: 0, doc: false };
      return;
    }
    if (
      /^\|[^|]*\|(?:[\s*]*\d[\d,]*[\s*]*\|)+\s*$/.test(text) ||
      (part === "Summary" && /\d/.test(text))
    )
      add(
        "Checklist",
        file,
        line,
        "Counts are not written here: npm run docs:health prints them",
      );
    if (group && /\]\([^)]+\)/.test(text)) group.doc = true;
    const row = text.match(/^\s*- \[(.)\] (.*)$/);
    if (!row || (part !== "Implemented" && part !== "Remaining")) return;
    if (group) group.rows++;
    const id = row[2].match(/^(WMI-\d{4}|[A-Z]{2,4}-\d{3}) — \S/)?.[1];
    if (!id)
      return add(
        "Checklist",
        file,
        line,
        "An item starts with its id, as in WMI-0001 — Sentence.",
      );
    if (seen.has(id))
      add("Checklist", file, line, `${id} is already on line ${seen.get(id)}`);
    seen.set(id, line);
    if (retired.has(id))
      add("Checklist", file, line, `${id} is retired: use a new id`);
    if (part === "Implemented" && row[1] !== "x")
      add("Checklist", file, line, `${id} is under Implemented and not ticked`);
    const n = counts.get(area) ?? [0, 0];
    n[row[1] === "x" ? 0 : 1]++;
    counts.set(area, n);
  });
  closeGroup();
  return counts;
}

// countLines writes the counts for reading, with their total.
export function countLines(counts) {
  const total = [0, 0];
  for (const n of counts.values()) n.forEach((v, i) => (total[i] += v));
  const rows = [
    ["Feature checklist", "Implemented", "Remaining"],
    ...[...counts].map(([area, n]) => [area, ...n]),
    ["Total", ...total],
  ];
  const wide = Math.max(...rows.map((r) => r[0].length));
  return rows.map(
    ([area, done, left]) =>
      `${area.padEnd(wide)}  ${String(done).padStart(11)}  ${String(left).padStart(9)}`,
  );
}

// tableInventory: docs/TENANCY.md says what each class of table means and
// never how many there are, in figures or in words, for the same reason.
// A figure that is a limit ("transactions of 50 tables") is not a count.
export function tableInventory(markdown, add) {
  const count =
    /(?<!transactions of )\b(?:\d[\d,]*|ten|eleven|twelve|\w+teen|(?:twen|thir|for|fif|six|seven|eigh|nine)ty(?:-\w+)?|\w+ hundred)\*{0,2} (?:[\w-]+ ){0,2}tables\b/i;
  let inventory = false;
  markdown.split(/\r?\n/).forEach((text, i) => {
    if (/^## /.test(text)) inventory = text === "## Table inventory";
    if (
      count.test(text) ||
      (inventory &&
        (/^\|.*\|[\s*]*\d[\d,]*[\s*]*\|/.test(text) ||
          /\*\*[^*]*\(\d[\d,]*\)[^*]*\*\*/.test(text)))
    )
      add(
        "Tables",
        "docs/TENANCY.md",
        i + 1,
        "Table counts are not written here: npm run docs:health prints them",
      );
  });
}

const tableLists = [
  ["platformTables", "Platform-global"],
  ["sharedTables", "Shared-readable"],
  ["tenantTables", "Tenant-owned"],
  ["pendingTables", "Pending"],
];

// tableCounts counts the tables of internal/tenancy/registry.go by class.
// TestTenancyInventory holds that registry to the schema Core creates.
export function tableCounts(registry) {
  // As buildRegistry does, a later list wins over an earlier one.
  const classes = new Map();
  for (const [list, label] of tableLists) {
    const names = registry
      .split("const " + list + " = `")[1]
      ?.split("`")[0]
      .split(/\s+/)
      .filter(Boolean);
    if (!names) throw new Error("registry.go has no " + list);
    for (const name of names) classes.set(name, label);
  }
  const held = registry.match(/^var notAdopted = .*\{\r?\n([\s\S]*?)^\}/m);
  if (!held) throw new Error("registry.go has no notAdopted");
  for (const [, name] of held[1].matchAll(/^\s*"(\w+)":/gm))
    classes.set(name, "Not adopted yet");
  const counts = new Map(tableLists.map(([, label]) => [label, 0]));
  for (const label of classes.values())
    counts.set(label, (counts.get(label) ?? 0) + 1);
  return counts.set("Total", classes.size);
}

// registries: every page opens something and has a section of its own;
// every section Core names is a page or a workspace; every right is
// described, documented and allows a route that exists; every add-on is
// documented.
async function registries(root, add, openapi) {
  const read = (f) => fs.readFileSync(path.join(root, f), "utf8");
  const { areaIds, pageAreas, observeSlugs } = await lib("workspaces.ts");
  // The pages of a Work project share one shell.
  const { isProjectPage } = await lib("workroute.ts");
  const shown =
    read("web/src/App.tsx") + read("web/src/modules/notify/Notifications.tsx");
  const slug = (s) =>
    s
      .toLowerCase()
      .replace(/[^a-z0-9]+/g, "-")
      .replace(/^-|-$/g, "");
  const sections = new Set();
  for (const [page, area] of Object.entries(pageAreas)) {
    if (
      page !== "Plugin" &&
      !shown.includes(`page === "${page}"`) &&
      !(shown.includes("isProjectPage(page) &&") && isProjectPage(page)) &&
      !new RegExp(`^\\s*"?${page}"?:`, "m").test(shown)
    )
      add("Registries", "web/src/App.tsx", 1, `${page} opens nothing`);
    const key = areaIds[area] + "/" + slug(page);
    if (sections.has(key))
      add(
        "Registries",
        "web/src/lib/workspaces.ts",
        1,
        `${page} shares the section ${key} with another page`,
      );
    sections.add(key).add(areaIds[area]);
  }
  for (const [link, page] of Object.entries(observeSlugs))
    if (!Object.hasOwn(pageAreas, page))
      add(
        "Registries",
        "web/src/lib/workspaces.ts",
        1,
        `#observe/${link} opens ${page}, which is not a page`,
      );

  let file = "internal/sections/sections.go";
  let on = false;
  read(file)
    .split(/\r?\n/)
    .forEach((text, i) => {
      if (/^var event(Sections|Prefixes) = /.test(text)) on = true;
      else if (text === "}") on = false;
      const key = on && text.match(/^\s+"[^"]+":\s+"([a-z0-9/-]+)"/)?.[1];
      if (key && !sections.has(key))
        add("Registries", file, i + 1, `${key} is not a page's section`);
    });

  file = "internal/modules/auth/permissions.go";
  const code = read(file);
  const guide = [...sources(root).values()].join("\n").toLowerCase();
  const routes = Object.keys(openapi.paths);
  const named = new Set();
  const entries = [
    ...code.matchAll(/\{Name: "([a-z0-9.-]+)", Label: "([^"]*)"/g),
  ];
  entries.forEach((m, i) => {
    const line = code.slice(0, m.index).split("\n").length;
    const body = code.slice(m.index, entries[i + 1]?.index);
    const say = (text) =>
      add("Registries", file, line, `The right ${m[1]} ${text}`);
    if (named.has(m[1])) say("is defined twice");
    named.add(m[1]);
    if (!m[2] || !/Description: "[^"]{10,}/.test(body)) say("is not described");
    if (m[2] && !guide.includes(m[2].toLowerCase()))
      say(`(${m[2]}) is in no document`);
    const list = body.match(
      /match:\s*\[\]string\{([^}]*(?:\{[^}]*\}[^}]*)*)\}/,
    );
    for (const [, route] of (list?.[1] ?? "").matchAll(
      /"!?(?:[A-Z]+|\*) (\/api\/[^"]*)"/g,
    )) {
      const fits = route.endsWith("*")
        ? (p) => p.startsWith(route.slice(0, -1))
        : (p) =>
            p.replace(/\{[^}]*\}/g, "{}") === route.replace(/\{[^}]*\}/g, "{}");
      if (!routes.some(fits)) say(`names ${route}, which does not exist`);
    }
  });

  const dir = "internal/modules/addons/catalog";
  const addons = read("docs/ADDONS.md").toLowerCase();
  for (const id of fs.readdirSync(path.join(root, dir)).sort()) {
    const manifest = `${dir}/${id}/addon.json`;
    if (!fs.existsSync(path.join(root, manifest))) continue;
    const { name } = JSON.parse(read(manifest));
    if (!name || !addons.includes(name.toLowerCase()))
      add("Registries", manifest, 1, `${name || id} is not in docs/ADDONS.md`);
  }
}

// report is GitLab's Code Quality format: the merge request lists each
// finding beside its line.
export function report(problems) {
  return problems.map((p) => ({
    description: `${p.check}: ${p.message}`,
    check_name: "docs-health/" + p.check.toLowerCase().replace(/\s+/g, "-"),
    fingerprint: createHash("sha256")
      .update([p.check, p.file, p.message].join("\n"))
      .digest("hex"),
    severity: "major",
    location: { path: p.file, lines: { begin: p.line } },
  }));
}

if (
  process.argv[1] &&
  path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)
) {
  const started = Date.now();
  const problems = await check();
  const flag = process.argv.indexOf("--report");
  if (flag > 0)
    fs.writeFileSync(
      process.argv[flag + 1],
      JSON.stringify(report(problems), null, 2) + "\n",
    );
  let last = "";
  for (const p of problems) {
    if (p.check !== last) console.log(`\n${p.check}`);
    last = p.check;
    console.log(`  ${p.file}:${p.line}  ${p.message}`);
  }
  const counts = checklist(
    fs.readFileSync(path.join(repo, "docs", "FEATURE-CHECKLIST.md"), "utf8"),
    () => {},
  );
  console.log((problems.length ? "\n" : "") + countLines(counts).join("\n"));
  console.log("\nTenancy table inventory");
  for (const [label, n] of tableCounts(
    fs.readFileSync(path.join(repo, "internal/tenancy/registry.go"), "utf8"),
  ))
    console.log(label.padEnd(15) + String(n).padStart(6));
  console.log(
    `\nDocs health: ${problems.length || "no"} problem${problems.length === 1 ? "" : "s"} (${Date.now() - started} ms).`,
  );
  process.exitCode = problems.length ? 1 : 0;
}
