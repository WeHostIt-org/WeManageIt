// Checks that the website's docs bundle (scripts/docs-bundle.mjs) is the
// in-app Wiki: the same sections and docs, in the same order, with the
// same fields, as src/modules/wiki/catalog.ts computes, and the pages are
// the documents byte for byte. catalog.ts is loaded through Vite (with
// vite.config.ts, so virtual:wiki-docs is the real one); it needs no
// server: `npm run test:docs-bundle`.
import { test, after } from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { createServer } from "vite";
import { write } from "../scripts/docs-bundle.mjs";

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

test("the manifest has the Wiki's sections and docs, in order", () => {
  assert.deepEqual(
    manifest.sections.map((s) => s.title),
    catalog.sections.map((s) => s.title),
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
    catalog.sections.map((s) => s.docs.map(fields)),
  );
  // Prev/next in the Wiki follows docs, which is the sections flattened.
  assert.deepEqual(
    manifest.sections.flatMap((s) => s.docs.map((d) => d.slug)),
    catalog.docs.map((d) => d.slug),
  );
});

test("the manifest's version has no v and the commit is as given", () => {
  assert.equal(manifest.version, "1.2.3");
  assert.equal(manifest.commit, "0".repeat(40));
  assert.ok(!Number.isNaN(Date.parse(manifest.generatedAt)));
});

test("pages are the documents byte for byte, and nothing else is written", () => {
  assert.deepEqual(fs.readdirSync(out).sort(), ["manifest.json", "pages"]);
  const pages = fs.readdirSync(path.join(out, "pages")).sort();
  assert.deepEqual(pages, catalog.docs.map((d) => d.slug + ".md").sort());
  for (const d of catalog.docs) {
    const page = fs.readFileSync(path.join(out, "pages", d.slug + ".md"));
    assert.ok(page.equals(fs.readFileSync(path.join(repo, d.path))), d.path);
    assert.equal(page.toString("utf8"), d.markdown, d.path);
  }
});

test("maintainers' documents are left out", () => {
  const spec = JSON.parse(
    fs.readFileSync(
      path.join(web, "src/modules/wiki/catalog-spec.json"),
      "utf8",
    ),
  );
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
