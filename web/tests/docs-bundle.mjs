// Checks that the website's docs bundle (scripts/docs-bundle.mjs) is the
// in-app Wiki: the same sections and docs, in the same order, with the
// same fields, as src/modules/wiki/catalog.ts computes, less the pages marked
// "published": false, and the pages are the documents, without links to those. catalog.ts is loaded through Vite (with
// vite.config.ts, so virtual:wiki-docs is the real one); it needs no
// server: `npm run test:docs-bundle`.
import { test, after } from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { createServer } from "vite";
import { withoutLinksTo, write } from "../scripts/docs-bundle.mjs";
import { repoPath } from "../src/lib/release-notes.ts";

const web = path.join(path.dirname(fileURLToPath(import.meta.url)), "..");
const repo = path.join(web, "..");
const out = fs.mkdtempSync(path.join(os.tmpdir(), "wmi-docs-bundle-"));
after(() => fs.rmSync(out, { recursive: true, force: true }));

const vite = await createServer({
  root: web,
  logLevel: "error",
  server: { middlewareMode: true, hmr: false, ws: false },
  appType: "custom",
  // Only catalog.ts is loaded; nothing needs pre-bundling.
  optimizeDeps: { noDiscovery: true, entries: [] },
  plugins: [
    {
      // No file watcher: the module is loaded once, and a shared CI runner
      // can be out of watch handles (EMFILE). `server.watch: null` given
      // above would be dropped, since merging with vite.config.ts skips
      // null values; the resolved config is where it sticks.
      name: "docs-bundle-no-watch",
      configResolved(config) {
        config.server.watch = null;
      },
    },
  ],
});
assert.equal(vite.config.server.watch, null, "Vite's file watcher is off");
const catalog = await vite.ssrLoadModule("/src/modules/wiki/catalog.ts");
await vite.close();

const manifest = write(out, { version: "v1.2.3", sha: "0".repeat(40) });
const spec = JSON.parse(
  fs.readFileSync(path.join(web, "src/modules/wiki/catalog-spec.json"), "utf8"),
);
const kept = new Set(
  spec.sections
    .flatMap((s) => s.entries)
    .filter((e) => e.published === false)
    .map((e) => e.file),
);
const published = catalog.sections
  .map((s) => ({ ...s, docs: s.docs.filter((d) => !kept.has(d.file)) }))
  .filter((s) => s.docs.length);

test("the manifest has the Wiki's sections and docs, in order", () => {
  assert.deepEqual(
    manifest.sections.map((s) => s.title),
    published.map((s) => s.title),
  );
  const fields = ({ slug, file, path, label, title, summary }) => ({
    slug,
    file,
    path,
    label,
    title,
    summary,
  });
  assert.deepEqual(
    manifest.sections.map((s) => s.docs),
    published.map((s) => s.docs.map(fields)),
  );
  // Prev/next in the Wiki follows docs, which is the sections flattened.
  assert.deepEqual(
    manifest.sections.flatMap((s) => s.docs.map((d) => d.slug)),
    catalog.docs.filter((d) => !kept.has(d.file)).map((d) => d.slug),
  );
});

test("the manifest's version has no v and the commit is as given", () => {
  assert.equal(manifest.version, "1.2.3");
  assert.equal(manifest.commit, "0".repeat(40));
  assert.ok(!Number.isNaN(Date.parse(manifest.generatedAt)));
});

test("pages are the published documents, and nothing else is written", () => {
  assert.deepEqual(fs.readdirSync(out).sort(), ["manifest.json", "pages"]);
  const pages = fs.readdirSync(path.join(out, "pages")).sort();
  const docs = published.flatMap((s) => s.docs);
  assert.deepEqual(pages, docs.map((d) => d.slug + ".md").sort());
  const paths = new Set([...kept].map(repoPath));
  for (const d of docs) {
    const page = fs.readFileSync(path.join(out, "pages", d.slug + ".md"));
    const written = fs.readFileSync(path.join(repo, d.path), "utf8");
    assert.equal(written, d.markdown, d.path);
    assert.equal(
      page.toString("utf8"),
      withoutLinksTo(written, d.path, paths),
      d.path,
    );
  }
});

// Nothing written for going public is on the website before its owner says
// so: taking a page off this list is that decision.
test("pages not approved for publication stay in the app only", () => {
  const waiting = [
    "CHANGELOG",
    "INSTALL",
    "DISTRIBUTION",
    "TOUR",
    "SAMPLE-DATA",
    "STARTER-KITS",
    "DEMO",
    "FAQ",
    "SUPPORT",
    "SUPPORTER-KEY",
    "ROADMAP",
    "COMPARISON",
    "MIGRATING",
    "MIGRATING-FROM-KOMODO",
    "MIGRATING-FROM-PORTAINER",
    "MIGRATING-FROM-UPTIME-KUMA",
    "MIGRATING-FROM-WINDMILL",
    "MIGRATING-FROM-GRAFANA",
    "MIGRATING-FROM-NOVU",
    "MIGRATING-FROM-PTERODACTYL",
    "MIGRATING-FROM-VAULTWARDEN",
  ].map((f) => f + ".md");
  assert.deepEqual([...kept].sort(), waiting.sort());
  const inApp = new Set(catalog.docs.map((d) => d.file));
  const all = ["manifest.json"]
    .concat(fs.readdirSync(path.join(out, "pages")).map((f) => "pages/" + f))
    .map((f) => fs.readFileSync(path.join(out, f), "utf8"))
    .join("\n");
  for (const f of waiting) {
    assert.ok(inApp.has(f), f + " is in the Wiki");
    assert.ok(
      !new RegExp(
        "\\]\\((docs/|\\.\\./)?" + f.replace(".", "\\.") + "[)#]",
      ).test(all),
      "a published page links to " + f,
    );
    assert.ok(!all.includes('"file": "' + f + '"'), f + " is in the manifest");
  }
});

test("links to unpublished pages become text, and code stays", () => {
  const off = new Set(["docs/DEMO.md"]);
  const page =
    "[a `b`](DEMO.md#x), [c](STACKS.md), [d](https://example.com/DEMO.md)\n```\n[e](DEMO.md)\n```\n";
  assert.equal(
    withoutLinksTo(page, "docs/X.md", off),
    page.replace("[a `b`](DEMO.md#x)", "a `b`"),
  );
  assert.equal(withoutLinksTo("[a](docs/DEMO.md)", "README.md", off), "a");
  assert.equal(
    withoutLinksTo("[a](../DEMO.md)", "docs/flow-nodes/x.md", off),
    "a",
  );
});

test("the release notes are a page, without links to commits", () => {
  const notes = catalog.docBySlug.get("changelog");
  assert.equal(notes.title, "Release Notes");
  assert.equal(notes.path, "CHANGELOG.md");
  assert.match(notes.markdown, /^## \d+\.\d+\.\d+/m);
  assert.doesNotMatch(notes.markdown, /\/commit\//);
  assert.deepEqual(
    catalog.resolveLink("../CHANGELOG.md", catalog.docBySlug.get("releases")),
    { kind: "wiki", slug: "changelog", anchor: "" },
  );
});

test("every Wiki page the app links to by name exists", () => {
  const found = [];
  (function walk(dir) {
    for (const e of fs.readdirSync(dir, { withFileTypes: true })) {
      const full = path.join(dir, e.name);
      if (e.isDirectory()) walk(full);
      else if (/\.tsx?$/.test(e.name) && !/\.test\.tsx?$/.test(e.name))
        for (const m of fs
          .readFileSync(full, "utf8")
          .matchAll(/wikiHash\(\s*"([^"]+)"|"#wiki\/([a-z0-9-]+)/g))
          found.push([path.relative(web, full), m[1] ?? m[2]]);
    }
  })(path.join(web, "src"));
  assert.ok(found.some(([, slug]) => slug === "changelog"));
  assert.deepEqual(
    found.filter(([, slug]) => !catalog.docBySlug.has(slug)),
    [],
  );
});

test("maintainers' documents are left out", () => {
  const files = new Set(catalog.docs.map((d) => d.file));
  for (const f of spec.exclude) assert.ok(!files.has(f), f);
});

test("the README's title is the Introduction's, not a comment in its code", () => {
  const intro = manifest.sections
    .flatMap((s) => s.docs)
    .find((d) => d.slug === "introduction");
  assert.equal(intro.title, "Introduction to WeManageIt");
  assert.match(intro.summary, /^What WeManageIt does/);
});
