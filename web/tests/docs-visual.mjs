import { chromium } from "@playwright/test";
import { build } from "esbuild";
import assert from "node:assert/strict";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";

// The Docs editor's Visual mode in a real browser: every page in docs/ and
// a corpus of hard Markdown read back exactly as written when nothing is
// changed; a change to one block leaves every other block's text as it
// was; and a block the converter cannot carry over unchanged is read-only.
// No server is needed. WMI_BROWSER_EXECUTABLE picks the browser.

const web = path.join(path.dirname(fileURLToPath(import.meta.url)), "..");
const out = fs.mkdtempSync(
  path.join(process.env.WMI_UNIT_OUT || os.tmpdir(), "docs-visual-"),
);
const entry = `
import { blockRanges } from "./src/modules/wiki/markdown";
import { visualMarkup } from "./src/modules/docs/render";
import { drawVisual, readVisual, markdownFromDom } from "./src/modules/docs/visual";
const view = { space: "ops", path: "runbooks/page" };
const markup = (md) => visualMarkup(md, view);
const root = () => document.getElementById("root");
window.draw = (source) => {
  const model = drawVisual(root(), source, blockRanges(source), markup);
  window.model = model;
  return model.blocks.map((b) => ({ from: b.from, to: b.to, fixed: b.fixed }));
};
window.read = () => readVisual(root(), window.model);
// edit appends text to the last text of block k, as typing at its end
// would, and returns the page read back and what the edited block shows.
window.edit = (k, text) => {
  const el = root().querySelector('[data-block="' + k + '"]');
  const walker = document.createTreeWalker(el, NodeFilter.SHOW_TEXT);
  let last = null;
  for (let n = walker.nextNode(); n; n = walker.nextNode())
    if (
      n.textContent.trim() &&
      !n.parentElement.closest("button, [contenteditable=false]")
    )
      last = n;
  if (!last) return null;
  last.textContent += text;
  const back = readVisual(root(), window.model);
  const probe = document.createElement("div");
  probe.innerHTML = markup(markdownFromDom(el));
  return { back, shown: el.innerHTML, again: probe.innerHTML };
};
`;
await build({
  stdin: { contents: entry, resolveDir: web, loader: "tsx" },
  bundle: true,
  format: "iife",
  platform: "browser",
  outfile: path.join(out, "harness.js"),
  jsx: "automatic",
  loader: { ".css": "empty" },
  define: { "process.env.NODE_ENV": '"production"' },
  logLevel: "error",
  plugins: [
    {
      name: "virtual-wiki-docs",
      setup(b) {
        b.onResolve({ filter: /^virtual:wiki-docs$/ }, () => ({
          path: "wiki-docs",
          namespace: "virtual",
        }));
        b.onLoad({ filter: /.*/, namespace: "virtual" }, () => ({
          contents: "export default {};",
          loader: "js",
        }));
      },
    },
  ],
});
fs.writeFileSync(
  path.join(out, "index.html"),
  '<!doctype html><meta charset="utf-8"><div id="root" contenteditable="true"></div><script src="harness.js"></script>',
);

const corpus = [
  "- one\n\n  ```bash\n  echo hi\n  ```\n- two",
  "- item with a quote\n\n  > quoted\n- item with a table\n\n  | a | b |\n  | - | - |\n  | 1 | 2 |",
  "1. First paragraph.\n\n   Second paragraph of the same item.\n\n2. Next",
  "| Left | Centre | Right |\n| :--- | :---: | ---: |\n| a | b | c |",
  "###### Sixth level",
  "\\- not a list\n\n\\--- not a rule\n\n\\# not a heading\n\n1\\. not a number",
  "Mail <mailto:ops@example.com> or see <https://example.com/docs>.",
  "![a [bracketed] alt](/api/docs/attachments/00000000-0000-4000-8000-000000000000)",
  "![unbalanced ] alt](/api/docs/attachments/00000000-0000-4000-8000-000000000001)",
  "> [!WARNING]\n> Drain the node first.\n>\n> Then restart.",
  "- [ ] open task\n- [x] done task",
  "Line one  \nline two\\\nline three",
  '**bold _and italic_** with `code` and ~~gone~~ and a [link](../other "Title")',
  "```mermaid\nflowchart LR\n  A --> B\n```",
  "Text with | pipes | and ~tildes~ and <angle> brackets and 3 * 4 = 12.",
  "Setext heading\n===",
  "\n\n  Leading blank lines and trailing spaces   \n\n\n",
  "* star list\n+ plus list",
  "<!-- a comment --> and <b>html</b>",
  "",
];

const docs = [];
const walk = (d) => {
  for (const e of fs.readdirSync(d, { withFileTypes: true })) {
    const p = path.join(d, e.name);
    if (e.isDirectory()) walk(p);
    else if (p.endsWith(".md")) docs.push(p);
  }
};
walk(path.join(web, "..", "docs"));

const browser = await chromium.launch({
  headless: true,
  ...(process.env.WMI_BROWSER_EXECUTABLE
    ? { executablePath: process.env.WMI_BROWSER_EXECUTABLE }
    : {}),
});
try {
  const page = await browser.newPage();
  const errors = [];
  page.on("pageerror", (e) => errors.push(e.message));
  await page.goto(pathToFileURL(path.join(out, "index.html")).href);
  let blocks = 0,
    fixed = 0,
    edits = 0;
  const sources = [
    ...corpus.map((s, n) => ["corpus " + n, s]),
    ...docs.map((p) => [path.relative(web, p), fs.readFileSync(p, "utf8")]),
  ];
  for (const [name, source] of sources) {
    const spans = await page.evaluate((s) => window.draw(s), source);

    blocks += spans.length;
    fixed += spans.filter((s) => s.fixed).length;
    // Untouched, the page reads back exactly.
    const back = await page.evaluate(() => window.read());
    assert.equal(
      back,
      source.trim() ? source : "",
      `${name}: changed unedited`,
    );
    // An edit to one editable block keeps every other block's text, and
    // what it reads back as draws exactly what was on screen.
    const k = spans.findIndex((s) => !s.fixed);
    if (k < 0) continue;
    const r = await page.evaluate(([k]) => window.edit(k, " Zq"), [k]);
    if (!r) continue;
    edits++;
    assert.ok(
      r.back.startsWith(source.slice(0, k ? spans[k - 1].to : 0)),
      `${name}: text before the edited block changed`,
    );
    if (k + 1 < spans.length)
      assert.ok(
        r.back.endsWith(source.slice(spans[k + 1].from)),
        `${name}: text after the edited block changed`,
      );
    assert.ok(r.back.includes("Zq"), `${name}: the edit was lost`);
    // Heading anchors follow the text, so they are left out.
    const noIds = (h) => h.replace(/ id="[^"]*"/g, "");
    assert.equal(
      noIds(r.again),
      noIds(r.shown),
      `${name}: the edit reads differently`,
    );
  }
  // Some blocks the converter cannot carry over (a list item holding a
  // code block, a quote or several paragraphs); they are read-only, not
  // rewritten.
  const hard = await page.evaluate(
    (s) => window.draw(s),
    corpus[0] + "\n\n" + corpus[2] + "\n\nplain",
  );
  assert.ok(hard[0].fixed && hard[1].fixed, "lists with blocks are read-only");
  assert.equal(
    await page.locator('[data-block="0"] button').textContent(),
    "Edit in Write",
  );
  assert.equal(
    await page.locator('[data-block="0"]').getAttribute("contenteditable"),
    "false",
  );
  assert.ok(!hard[hard.length - 1].fixed, "a plain paragraph is editable");
  assert.deepEqual(errors, []);
  console.log(
    `docs visual: ok (${sources.length} pages, ${blocks} blocks, ${fixed} read-only, ${edits} edits)`,
  );
} finally {
  await browser.close();
}
