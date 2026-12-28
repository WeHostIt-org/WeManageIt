// Moving between logs, metrics and traces in Explore, and the starter queries,
// in a real browser, no Core needed: bundles the pages and mocks the API.
//
//   node tests/explore-signals.mjs
//
// WMI_TEST_OUT chooses where the bundle goes; WMI_TEST_SHOTS, when set, is a
// folder for screenshots.
import { chromium } from "@playwright/test";
import { build } from "esbuild";
import assert from "node:assert/strict";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";

const web = path.join(path.dirname(fileURLToPath(import.meta.url)), "..");
const dir = path.join(
  process.env.WMI_TEST_OUT || os.tmpdir(),
  "wmi-explore-signals",
);
fs.mkdirSync(dir, { recursive: true });
const shots = process.env.WMI_TEST_SHOTS;
if (shots) fs.mkdirSync(shots, { recursive: true });
const entry = path.join(dir, "page.tsx");
const src = (p) => JSON.stringify(path.join(web, "src", p).replace(/\\/g, "/"));
fs.writeFileSync(
  entry,
  `
import { createRoot } from "react-dom/client";
import Explore from ${src("modules/observe/pages/Explore")};
import QueryLibrary from ${src("modules/observe/pages/QueryLibrary")};
const user = { id: "u1", username: "alex", role: "admin" };
const pages = {
  explore: () => <Explore user={user} />,
  library: () => <QueryLibrary user={user} />,
};
const Page = pages[new URLSearchParams(location.search).get("page")];
createRoot(document.getElementById("root")).render(
  <div className="app-shell"><div className="main-shell" style={{ marginLeft: 0 }}>
    <main id="main-content"><Page /></main>
  </div></div>
);
`,
);
await build({
  entryPoints: [entry],
  bundle: true,
  outfile: path.join(dir, "page.js"),
  jsx: "automatic",
  nodePaths: [path.join(web, "node_modules")],
  define: { "process.env.NODE_ENV": '"production"' },
  loader: {
    ".css": "css",
    ".woff2": "empty",
    ".woff": "empty",
    ".ttf": "empty",
  },
  plugins: [
    {
      name: "virtual-wiki-docs",
      setup(b) {
        // Monaco's workers are Vite's; no page here opens an editor.
        b.onResolve({ filter: /\?worker$/ }, () => ({
          path: "worker",
          namespace: "virtual",
        }));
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
  logLevel: "error",
});
// The app's stylesheets in main.tsx's order, then the pages' own.
const css = [
  ...[
    ...fs
      .readFileSync(path.join(web, "src", "main.tsx"), "utf8")
      .matchAll(/import "\.\/([^"]+\.css)"/g),
  ].map((m) => fs.readFileSync(path.join(web, "src", m[1]), "utf8")),
  fs.existsSync(path.join(dir, "page.css"))
    ? fs.readFileSync(path.join(dir, "page.css"), "utf8")
    : "",
].join("\n");
const html = `<!doctype html><html lang="en"><meta charset="utf-8"><title>Explore</title><link rel="stylesheet" href="/page.css"><div id="root"></div><script src="/page.js"></script></html>`;

const browser = await chromium.launch({
  headless: true,
  ...(process.env.WMI_BROWSER_EXECUTABLE
    ? { executablePath: process.env.WMI_BROWSER_EXECUTABLE }
    : { channel: "msedge" }),
});
const source = (uid, name, queryLanguage, isDefault = false) => ({
  id: uid,
  uid,
  name,
  kind: uid,
  queryLanguage,
  isDefault,
  builtin: true,
  capabilities: {},
  health: { ok: true, error: "", at: null, failures: 0 },
});
const answers = {
  "/observe/datasources": [
    source("wmi-logs", "WeManageIt logs", "logql", true),
    source("wmi-metrics", "WeManageIt metrics", "promql"),
    source("wmi-traces", "WeManageIt traces", "traceql"),
  ],
  "/observe/queries": [],
  "/environments": [],
  "/stacks": [],
};
const at = Date.now() - 60_000;
// What each data source answers: one log line from a service, or nothing.
const frames = (q) =>
  q.datasource?.uid === "wmi-logs" && q.refId !== "volume"
    ? [
        {
          refId: q.refId,
          meta: { type: "logs" },
          fields: [
            { name: "timestamp", type: "time", values: [at] },
            { name: "body", type: "string", values: ["checkout failed"] },
            { name: "severity", type: "string", values: ["error"] },
            {
              name: "labels",
              type: "other",
              values: [{ service_name: "checkout" }],
            },
            { name: "traceId", type: "string", values: ["abc"] },
          ],
        },
      ]
    : [];
const asked = [];
async function open(name, width = 1280, hash = "") {
  const page = await browser.newPage({ viewport: { width, height: 800 } });
  page.setDefaultTimeout(60000);
  await page.route("http://wmi.test/**", (route) => {
    const url = new URL(route.request().url());
    if (url.pathname === "/")
      return route.fulfill({ contentType: "text/html", body: html });
    if (url.pathname === "/page.js")
      return route.fulfill({
        contentType: "text/javascript",
        body: fs.readFileSync(path.join(dir, "page.js"), "utf8"),
      });
    if (url.pathname === "/page.css")
      return route.fulfill({ contentType: "text/css", body: css });
    if (url.pathname === "/api/observe/query") {
      const body = route.request().postDataJSON();
      asked.push(body);
      return route.fulfill({
        json: {
          results: Object.fromEntries(
            body.queries.map((q) => [q.refId, { frames: frames(q) }]),
          ),
        },
      });
    }
    const a = answers[url.pathname.replace(/^\/api/, "")];
    return route
      .fulfill(
        a === undefined
          ? { status: 404, json: { error: "Not found" } }
          : { json: a },
      )
      .catch(() => {});
  });
  await page.goto("http://wmi.test/?page=" + name + hash);
  return page;
}
const shot = async (page, name) => {
  if (shots) await page.screenshot({ path: path.join(shots, name + ".png") });
};
let failed = 0;
async function check(name, fn) {
  try {
    await fn();
    console.log("ok  ", name);
  } catch (e) {
    failed++;
    console.error("FAIL", name, "\n    ", e.stack);
  }
}
const params = (page) =>
  page.evaluate(() =>
    Object.fromEntries(new URLSearchParams(location.hash.split("?")[1])),
  );
const main = (q) => q.queries[0].refId !== "volume";

await check(
  "a log line opens its service's traces, and Back returns",
  async () => {
    const from = String(at - 3_600_000);
    const to = String(at + 60_000);
    const expr = '{service_name="checkout"} |= "failed"';
    const page = await open(
      "explore",
      1280,
      "#observe/explore?" +
        new URLSearchParams({
          ds: "wmi-logs",
          queries: JSON.stringify([
            { refId: "A", datasource: { uid: "wmi-logs" }, expr },
          ]),
          from,
          to,
        }),
    );
    await page.getByText("checkout failed").first().waitFor();
    await page
      .getByRole("group", { name: "Related objects" })
      .getByRole("button", { name: "checkout" })
      .click();
    const dialog = page.getByRole("dialog", { name: "Related" });
    await dialog.getByText("Back returns to this query").waitFor();
    await shot(page, "explore-related");
    await dialog.getByRole("link", { name: "Traces" }).click();
    await page.waitForFunction(() => location.hash.includes("ds=wmi-traces"));
    let p = await params(page);
    assert.equal(
      JSON.parse(p.queries)[0].query,
      '{ resource.service.name = "checkout" }',
    );
    assert.equal(p.from, from);
    assert.equal(p.to, to);
    await page.getByText("No data in this time range.").waitFor();
    const before = asked.filter(main).length;
    await page.goBack();
    await page.getByText("checkout failed").first().waitFor();
    p = await params(page);
    assert.equal(p.ds, "wmi-logs");
    assert.equal(JSON.parse(p.queries)[0].expr, expr);
    assert.equal(p.from, from);
    assert.ok(asked.filter(main).length > before, "Back runs the query again");
    await page.close();
  },
);

await check("an empty Explore offers queries that run", async () => {
  const page = await open("explore", 1280, "#observe/explore");
  const starters = page.getByRole("region", { name: "Starter queries" });
  await starters.waitFor();
  await shot(page, "explore-starters");
  const before = asked.length;
  await starters.getByRole("button", { name: "Newest Log Lines" }).click();
  await page.getByText("checkout failed").first().waitFor();
  assert.equal(
    asked.slice(before).find(main).queries[0].expr,
    '{wmi_environment=~".+"}',
  );
  assert.equal(await starters.count(), 0);
  await page.close();
});

await check("an empty Query Library offers them too", async () => {
  const page = await open("library", 1280, "#observe/queries");
  const starters = page.getByRole("region", { name: "Starter queries" });
  await starters.waitFor();
  await shot(page, "library-starters");
  const href = await starters
    .getByRole("link", { name: "Traces with Errors" })
    .getAttribute("href");
  const p = new URLSearchParams(href.split("?")[1]);
  assert.equal(p.get("ds"), "wmi-traces");
  assert.equal(JSON.parse(p.get("queries"))[0].query, "{ status = error }");
  await page.close();
});

await browser.close();
if (failed) process.exit(1);
