// Dense views in a real browser, no Core needed: environments as a table,
// database filters, compact tables and compact charts, each remembered.
//
//   node tests/dense-views.mjs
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
  "wmi-dense-views",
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
import Environments from ${src("modules/environments/Environments")};
import Databases from ${src("modules/databases/Databases")};
import Marketplace from ${src("modules/marketplace/Marketplace")};
import LineChart from ${src("components/LineChart")};
import { setViewer } from ${src("lib/viewChoices")};
import { applyAppearance } from ${src("lib/theme")};
applyAppearance();
setViewer("u1");
const none = () => {};
const envs = ["web-10", "web-2", "db-1", "edge-1"].map((name, i) => ({
  id: name, name, endpoint: "", tags: i ? ["eu"] : ["us", "prod"], hasTLS: false, kind: "docker", security: {},
}));
const health = Object.fromEntries(envs.slice(0, 3).map((e, i) => [e.id, { name: e.name, version: "29.0", engine: "Docker", os: "Linux", cpus: 4, memory: 8e9, containers: 9, running: 9 - i }]));
const points = Array.from({ length: 40 }, (_, i) => ({ at: Date.now() - (40 - i) * 60000, value: 20 + (i % 7) }));
const pages = {
  environments: () => <Environments environments={envs} health={health} failures={{ "edge-1": "connection refused" }} checks={{ "web-2": { healthAt: Date.now() - 60000 } }} admin user={{ id: "u1", role: "admin" }} onSelect={none} onCluster={none} onChange={none} onRefresh={none} />,
  databases: () => <Databases admin user={{ id: "u1", role: "admin" }} />,
  marketplace: () => <Marketplace onOpenPlugin={none} />,
  chart: () => <LineChart label="CPU" unit="%" series={[{ label: "CPU", points }]} />,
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
const html = `<!doctype html><html lang="en"><meta charset="utf-8"><title>Dense Views</title><link rel="stylesheet" href="/page.css"><div id="root"></div><script src="/page.js"></script></html>`;

const browser = await chromium.launch({
  headless: true,
  ...(process.env.WMI_BROWSER_EXECUTABLE
    ? { executablePath: process.env.WMI_BROWSER_EXECUTABLE }
    : { channel: "msedge" }),
});
const ago = (minutes) => new Date(Date.now() - minutes * 60_000).toISOString();
const database = (name, more) => ({
  id: name,
  name,
  engine: "postgres",
  source: "discovered",
  status: "monitored",
  environmentId: "e1",
  environmentName: "web-1",
  container: name + "-db",
  image: "postgres:18",
  stackId: "",
  stackName: "",
  host: "",
  port: 5432,
  throughAgent: true,
  allowPrivate: true,
  tlsMode: "",
  database: "",
  username: "",
  hasLogin: true,
  backgroundSeconds: null,
  backgroundSecondsUsed: 60,
  version: "18.1",
  role: "",
  lastSampleAt: ago(1),
  lastError: "",
  revision: 1,
  ...more,
});
// Thirty categories, one plugin in each.
const categories = Array.from({ length: 30 }, (_, i) => ({
  id: "c" + i,
  label: "Category " + (i + 1),
  definition: "What it covers.",
  group: i < 15 ? "Infrastructure" : "Security",
}));
const plugins = categories.map((c, i) => ({
  id: "example.p" + i,
  version: "1.0.0",
  tier: "official",
  source: "official",
  sourceName: "Official",
  manifest: {
    id: "example.p" + i,
    name: "Plugin " + (i + 1),
    version: "1.0.0",
    api: 1,
    publisher: "Example",
    summary: "An example.",
    category: c.id,
    handlers: {},
  },
  values: {},
  saved: [],
  operations: [],
}));
const answers = {
  "/databases": [
    database("shop"),
    database("orders", { environmentName: "web-2" }),
    database("cache", { engine: "valkey", image: "valkey:9", status: "found" }),
    database("ledger", {
      source: "manual",
      environmentName: "",
      host: "db.example.com",
    }),
  ],
  "/environments": [],
  "/plugins": plugins.filter((_, i) => i < 3),
  "/addons": { version: 1, addons: [] },
  "/marketplace": {
    offers: plugins.map((p) => ({
      manifest: p.manifest,
      tier: "official",
      digest: "",
      operations: [],
    })),
    installed: plugins.filter((_, i) => i < 3),
    catalogs: [],
    notes: [],
    categories,
  },
};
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
    const a = answers[url.pathname.replace(/^\/api/, "")];
    return route
      .fulfill(
        a === undefined
          ? { status: 404, json: { error: "Not found" } }
          : { json: a },
      )
      .catch(() => {});
  });
  await page.goto(
    "http://wmi.test/?page=" +
      name +
      (hash || "#" + name[0].toUpperCase() + name.slice(1)),
  );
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
const sideways = (page) =>
  page.evaluate(() => document.documentElement.scrollWidth > innerWidth + 1);

for (const width of [1280, 390]) {
  await check(
    "environments are a sortable table, remembered, at " + width,
    async () => {
      const page = await open("environments", width);
      await page.getByRole("button", { name: "Table", exact: true }).click();
      const names = () =>
        page.locator(".environment-table tbody th").allInnerTexts();
      assert.deepEqual(await names(), ["db-1", "edge-1", "web-2", "web-10"]);
      await page.getByRole("button", { name: "Workloads" }).click();
      await page.getByRole("button", { name: "Workloads" }).click();
      assert.deepEqual(await names(), ["web-10", "web-2", "db-1", "edge-1"]);
      assert.equal(
        await page
          .locator("th", { hasText: "Workloads" })
          .getAttribute("aria-sort"),
        "descending",
      );
      await page.reload();
      await page.locator(".environment-table").waitFor();
      assert.deepEqual(await names(), ["web-10", "web-2", "db-1", "edge-1"]);
      assert.equal(await sideways(page), false);
      await shot(page, "dense-environments-" + width);
      await page.getByRole("button", { name: "Cards", exact: true }).click();
      await page.locator(".environment-card").first().waitFor();
      await page.close();
    },
  );
  await check("databases are filtered at " + width, async () => {
    const page = await open("databases", width);
    const rows = page.locator("tbody tr");
    await rows.nth(3).waitFor();
    await page.getByLabel("Host").selectOption("web-1");
    assert.equal(await rows.count(), 2);
    await page.getByLabel("Engine").selectOption("valkey");
    assert.equal(await rows.count(), 1);
    await page.getByText("1 of 4").waitFor();
    await shot(page, "dense-databases-" + width);
    await page
      .getByLabel("Monitoring")
      .selectOption({ label: "Found, Not Monitored" });
    await page.getByRole("searchbox").fill("nothing");
    await page.getByText("No database matches these filters.").waitFor();
    await page.getByRole("button", { name: "Clear Filters" }).click();
    assert.equal(await rows.count(), 4);
    assert.equal(await sideways(page), false);
    await page.close();
  });
}
await check("one table is made compact, and stays so", async () => {
  const page = await open("databases");
  const row = page.locator("tbody tr").first();
  const toggle = page.getByRole("button", { name: "Compact Rows: Databases" });
  await toggle.waitFor();
  const before = (await row.boundingBox()).height;
  await toggle.click();
  assert.equal(await toggle.getAttribute("aria-pressed"), "true");
  assert.ok((await row.boundingBox()).height < before - 4);
  await shot(page, "dense-compact");
  await page.reload();
  await toggle.waitFor();
  assert.equal(await toggle.getAttribute("aria-pressed"), "true");
  // Only that table: the general spacing is unchanged.
  assert.equal(
    await page.evaluate(() => localStorage.getItem("wmi.view.u1")),
    '{"table:Databases:Databases":"compact"}',
  );
  const faces = await page.evaluate(() => [
    getComputedStyle(document.querySelector("td")).fontFamily,
    getComputedStyle(document.querySelector("h1, h2")).fontFamily,
    getComputedStyle(document.querySelector("td")).fontVariantNumeric,
  ]);
  assert.doesNotMatch(faces[0], /Lexend/);
  assert.match(faces[1], /Lexend/);
  assert.match(faces[2], /tabular-nums/);
  await toggle.click();
  assert.equal((await row.boundingBox()).height, before);
  await page.close();
});
await check(
  "a chart says its unit and sample time, and is made compact",
  async () => {
    const page = await open("chart");
    await page.getByText("Unit: %").waitFor();
    await page.getByText(/Last sample/).waitFor();
    const svg = page.locator(".line-chart > svg");
    const before = (await svg.boundingBox()).height;
    await shot(page, "dense-chart");
    await page.getByRole("button", { name: "Compact Charts" }).click();
    assert.ok((await svg.boundingBox()).height < before * 0.7);
    await shot(page, "dense-chart-compact");
    await page.close();
  },
);

for (const width of [1280, 390])
  await check(
    "the Marketplace has tabs and its own filters at " + width,
    async () => {
      const page = await open("marketplace", width);
      const filters = page.getByRole("navigation", {
        name: "Marketplace sections",
      });
      await filters.getByRole("button", { name: /Category 30/ }).waitFor();
      await shot(page, "dense-market-" + width);
      // The filters scroll without the page.
      const moved = await filters.evaluate((el) => {
        el.scrollTo(9999, 9999);
        return [el.scrollTop + el.scrollLeft > 0, scrollY];
      });
      assert.deepEqual(moved, [true, 0]);
      await filters.getByRole("button", { name: /Category 30/ }).click();
      const cards = page.locator(".market-main article");
      await page.getByText("1 plugin").first().waitFor();
      assert.equal(await cards.count(), 1);
      await page.getByRole("tab", { name: /^Installed/ }).click();
      assert.equal(await cards.count(), 3);
      await filters.getByRole("button", { name: /Category 2/ }).click();
      assert.equal(await cards.count(), 1);
      await shot(page, "dense-market-installed-" + width);
      await filters.getByRole("button", { name: /All Categories/ }).click();
      assert.equal(await cards.count(), 3);
      await page.getByRole("tab", { name: "Updates" }).click();
      await page.getByText("Everything Is Up to Date").waitFor();
      assert.equal(await sideways(page), false);
      await page.close();
    },
  );

await browser.close();
if (failed) {
  console.error(`${failed} check(s) failed.`);
  process.exit(1);
}
console.log("All dense view checks passed.");
