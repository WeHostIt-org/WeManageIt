// Setup checklists, the two kinds of empty page, a plugin's page before it is
// connected and what cost figures stand on, in a real browser, no Core
// needed: bundles the pages and mocks the API.
//
//   node tests/setup-checklists.mjs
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
  "wmi-setup-checklists",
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
import Backups from ${src("modules/backups/Backups")};
import Databases from ${src("modules/databases/Databases")};
import Sites from ${src("modules/websites/Sites")};
import IacOverview from ${src("modules/iac/IacOverview")};
import AIOverview from ${src("modules/ai/AIOverview")};
import CostPage from ${src("modules/costs/Cost")};
import PluginWorkspace from ${src("modules/marketplace/PluginWorkspace")};
import { NotificationsOverview } from ${src("modules/notify/Notifications")};
const user = { id: "u1", username: "ada", role: "admin" };
const no = () => {};
const servers = ["web-1", "web-2"].map((name, i) => ({
  id: "e" + (i + 1), name, endpoint: "agent://e" + (i + 1), tags: [], hasTLS: false,
  kind: "docker", security: {}, connection: { mode: "standard", checkinSeconds: 0, snapshotAt: null, lastSeen: "", asleep: false },
}));
const site = { id: "s1", name: "Example", domains: [], repositoryId: "r1", repository: "site", branch: "", contentDir: "src", assetDirs: [], environmentId: "", environment: "", container: "", image: "", checkUrl: "", previewEnvironmentId: "", previewDockerfile: "", previewPort: 80, version: 1, updatedAt: "", role: "admin" };
const pages = {
  environments: () => <Environments environments={servers} health={{}} failures={{}} checks={{}} admin onRefresh={no} onSelect={no} onCluster={no} />,
  backups: () => <Backups environments={servers} />,
  databases: () => <Databases admin />,
  sites: () => <Sites user={user} sites={[]} siteId="" onSelect={no} onChanged={no} />,
  site: () => <Sites user={user} sites={[site]} siteId="s1" onSelect={no} onChanged={no} />,
  iac: () => <IacOverview />,
  ai: () => <AIOverview onOpen={(p) => (location.hash = "#" + encodeURIComponent(p))} />,
  costs: () => <CostPage onOpenServer={no} onOpenStack={no} />,
  plugin: () => <PluginWorkspace id="fixture" tab="" onTab={no} onMarketplace={no} />,
  notify: () => <NotificationsOverview user={user} />,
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
        b.onResolve({ filter: /^virtual:wiki-docs$/ }, () => ({
          path: "wiki-docs",
          namespace: "virtual",
        }));
        // The code editor's workers: no page here opens it.
        b.onResolve({ filter: /\?worker$/ }, () => ({
          path: "worker",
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
const html = `<!doctype html><html lang="en"><meta charset="utf-8"><title>Setup</title><link rel="stylesheet" href="/page.css"><div id="root"></div><script src="/page.js"></script></html>`;

const browser = await chromium.launch({
  headless: true,
  ...(process.env.WMI_BROWSER_EXECUTABLE
    ? { executablePath: process.env.WMI_BROWSER_EXECUTABLE }
    : { channel: "msedge" }),
});
const ago = (minutes) => new Date(Date.now() - minutes * 60_000).toISOString();
const eur = (amount) => ({ amount, currency: "EUR" });
const plugin = {
  id: "fixture",
  version: "1.0.0",
  tier: "local",
  source: "",
  sourceName: "",
  configured: false,
  values: {},
  saved: [],
  testedAt: null,
  testOk: null,
  testError: "",
  revision: 1,
  operations: null,
  manifest: {
    id: "fixture",
    name: "Fixture",
    version: "1.0.0",
    publisher: "Example",
    summary: "",
    category: "other",
    license: "MIT",
    api: 5,
    connection: {
      fields: [
        { id: "url", label: "Service Address", type: "url", required: true },
        { id: "key", label: "API Key", type: "secret", required: true },
      ],
    },
    egress: ["{url}"],
    page: {
      title: "Fixture",
      tabs: [{ id: "home", label: "Home", sections: [] }],
    },
    handlers: {
      list: { file: "a.ts", export: "list", mode: "read" },
      stop: {
        file: "a.ts",
        export: "stop",
        mode: "write",
        label: "Stop a Service",
      },
    },
  },
};
const answers = {
  "/monitoring": [{ environmentId: "e2", latest: { cpu: 1 } }],
  "/environments": [
    { id: "e1", name: "web-1", kind: "docker", endpoint: "agent://e1" },
  ],
  "/backup-policies": [],
  "/backup-repositories": [],
  "/backup-dashboard": {
    policies: 0,
    enabledPolicies: 0,
    servers: 0,
    repositories: 0,
    snapshots: 0,
    storedBytes: 0,
    measured: 0,
    trend: [],
    recent: [],
    attention: [],
  },
  "/backup-recovery-points": { policies: [] },
  "/backup-restore-tests": [],
  "/databases": [],
  "/git/repositories": [],
  "/iac/overview": {
    projects: 0,
    environments: 0,
    running: 0,
    failed24h: 0,
    changes: 0,
    images: 0,
    recent: [],
  },
  "/ai/overview": {
    killSwitch: false,
    canUse: true,
    admin: true,
    manager: true,
    providers: [],
    me: { calls: 0, tokens: 0, costUsd: 0 },
    cloudEnabled: 0,
    localReady: 0,
    flowsMode: "policy",
    noticeDue: false,
    actEnabled: false,
    rules: 0,
    month: "2026-01",
  },
  "/costs/trend": [],
  "/costs/breakdown": {
    by: "source",
    month: "2026-01",
    currency: "EUR",
    restricted: false,
    rows: [
      {
        key: "cloud",
        label: "Example Cloud",
        spend: eur("80.00"),
        forecast: eur("120.00"),
        lastMonth: eur("0"),
        change: null,
        trend: [],
      },
      {
        key: "manual",
        label: "Manual Costs",
        spend: eur("20.00"),
        forecast: eur("20.00"),
        lastMonth: eur("0"),
        change: null,
        trend: [],
      },
    ],
  },
  "/costs/summary": {
    month: "2026-01",
    current: true,
    currency: "EUR",
    spend: eur("100.00"),
    forecast: eur("140.00"),
    lastMonth: eur("90.00"),
    rates: "",
    missing: [],
    unattached: eur("25.00"),
    sources: [
      {
        id: "cloud",
        kind: "plugin",
        label: "Example Cloud",
        state: "",
        lastRun: ago(60),
        lastOk: ago(60),
        error: "",
        invalid: 0,
        lines: 4,
        provider: "cloud",
      },
      {
        id: "manual",
        kind: "manual",
        label: "Manual Costs",
        state: "",
        lastRun: null,
        lastOk: null,
        error: "",
        invalid: 0,
        lines: 1,
        provider: "manual",
      },
    ],
    budgets: { total: 0, warning: 0, exceeded: 0 },
    topServers: [],
    topStacks: [],
    changes: [],
    restricted: false,
    canManage: true,
  },
  "/plugins/fixture": plugin,
  "/alerters": [{ id: "c1", enabled: true }],
  "/alert-deliveries": { pending: 0, failed: 0, exhausted: 0, deliveries: [] },
  "/notify/routes": [{ id: "r1", enabled: true, steps: [], sent7d: 0 }],
  "/notify/overview": {
    events24h: 0,
    bySeverity: {},
    sources: 1,
    eventTypes: 3,
    recent: [],
  },
};
async function open(name, width = 1280, hash = "") {
  const page = await browser.newPage({ viewport: { width, height: 800 } });
  page.setDefaultTimeout(20000);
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
    const called = route.request().method() + " " + url.pathname;
    if (called === "PUT /api/plugins/fixture/connection") {
      Object.assign(plugin, {
        configured: true,
        saved: ["key"],
        revision: 2,
        values: { url: "https://service.example.com" },
      });
      return route.fulfill({ json: { id: "" } });
    }
    if (called === "POST /api/plugins/fixture/connection/test") {
      Object.assign(plugin, {
        testedAt: ago(0),
        testOk: false,
        testError: "refused the key",
      });
      return route.fulfill({ json: { ok: false, error: "refused the key." } });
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
const steps = (scope) =>
  scope
    .locator(".setup-steps > li")
    .evaluateAll((all) =>
      all.map(
        (li) =>
          li.querySelector("strong").textContent + ": " + li.dataset.state,
      ),
    );
const sideways = (page) =>
  page.evaluate(() => document.documentElement.scrollWidth > innerWidth + 1);

await check("an environment's checklist keeps the Server", async () => {
  const page = await open("environments");
  await page.getByRole("button", { name: "Setup of web-1" }).click();
  const dialog = page.getByRole("dialog", { name: "Setup of web-1" });
  await dialog.locator(".setup-steps").waitFor();
  assert.deepEqual(await steps(dialog), [
    "Connect the Engine: missing",
    "Run the WeManageIt Agent: done",
    "Collect Metrics: missing",
    "Back Up This Server: missing",
  ]);
  await dialog
    .getByRole("heading", { name: "Setup for This Environment" })
    .waitFor();
  await shot(page, "setup-environment");
  await dialog
    .getByRole("link", { name: "Take Me There: Back Up This Server" })
    .click();
  assert.match(page.url(), /#Backups\?tab=policies&server=e1$/);
  await dialog.waitFor({ state: "detached" });
  await page.close();
});

await check(
  "Backups: not set up, then the policy step keeps the Server",
  async () => {
    const page = await open("backups");
    await page.getByRole("region", { name: "No Server Backups Yet" }).waitFor();
    await page.getByText("Pass a Restore Test").waitFor();
    assert.deepEqual((await steps(page)).slice(0, 3), [
      "Add a Repository: missing",
      "Add a Backup Policy: blocked",
      "Finish a First Backup: blocked",
    ]);
    await shot(page, "setup-backups");
    await page.evaluate(
      () => (location.hash = "#Backups?tab=policies&server=e2"),
    );
    await page.getByText("web-2 has no backup policy.").waitFor();
    assert.equal(
      await page.getByRole("tab", { name: "Policies", selected: true }).count(),
      1,
    );
    await page.close();
  },
);

await check("Databases: set up, nothing found", async () => {
  const page = await open("databases");
  await page.getByRole("region", { name: "No Databases Found" }).waitFor();
  await page.getByText("Set Up, Nothing Found").waitFor();
  await shot(page, "setup-databases");
  await page.close();
});

for (const [name, heading] of [
  ["sites", "No Websites Yet"],
  ["iac", "No Projects Yet"],
])
  await check(name + ": not set up, at 390px too", async () => {
    const page = await open(name, 390);
    await page.getByRole("region", { name: heading }).waitFor();
    await page.getByText("Not Set Up", { exact: true }).waitFor();
    assert.equal(await sideways(page), false);
    await shot(page, "setup-" + name + "-390");
    await page.close();
  });

await check("a website's checklist opens its settings", async () => {
  const page = await open("site");
  const list = page.locator(".setup-checklist");
  await list
    .getByRole("heading", { name: "Publish Setup for Example" })
    .waitFor();
  await list
    .getByRole("button", { name: "Take Me There: Choose the Server" })
    .click();
  await page.getByRole("dialog").waitFor();
  await page.close();
});

await check("a checklist stays closed once closed", async () => {
  const page = await open("ai");
  const list = page.locator(".setup-checklist");
  await list.getByRole("heading", { name: "Setup for This Page" }).waitFor();
  await list.getByText("Set Up a Provider").waitFor();
  await shot(page, "setup-ai");
  await list.locator("summary").click();
  await list.locator(".setup-steps").waitFor({ state: "hidden" });
  await page.reload();
  await list.waitFor();
  await page.waitForTimeout(200);
  assert.equal(await list.locator(".setup-steps").isVisible(), false);
  await list.locator("summary").click();
  await list.locator(".setup-steps").waitFor();
  await page.close();
});

await check("Notifications: a route that sends nowhere", async () => {
  const page = await open("notify");
  await page.locator(".setup-steps").waitFor();
  assert.deepEqual(await steps(page), [
    "Add a Channel: done",
    "Turn On a Route: done",
    "Send to a Channel or an Audience: missing",
    "See a Message Arrive: blocked",
  ]);
  await page.getByText("No Events Yet").waitFor();
  await shot(page, "setup-notify");
  await page.close();
});

await check("Cost says what its figures stand on", async () => {
  const page = await open("costs");
  const panel = page.getByRole("region", {
    name: "What These Figures Stand On",
  });
  await panel.getByText("75% is tied to a Server.").waitFor();
  await panel.getByText(/^Example Cloud .80\.00$/).waitFor();
  await shot(page, "setup-costs");
  await panel.getByRole("button", { name: "Change Currency" }).click();
  assert.equal(
    await page.getByRole("tab", { name: "Settings", selected: true }).count(),
    1,
  );
  await page.close();
});

await check("a plugin saves and tests separately", async () => {
  const page = await open("plugin");
  const before = page.getByRole("region", { name: "Before You Connect" });
  await before.getByText("Service Address").waitFor();
  await before.getByText("Stop a Service").waitFor();
  const test = page.getByRole("button", { name: "Test Connection" });
  assert.equal(await test.isDisabled(), true);
  await shot(page, "setup-plugin");
  await page.getByLabel(/Service Address/).fill("https://service.example.com");
  await page.getByRole("textbox", { name: /API Key/ }).fill("example-key");
  await page
    .locator("form")
    .filter({ has: page.getByLabel(/Service Address/) })
    .getByRole("button", { name: "Save", exact: true })
    .click();
  await page
    .getByText("Saved. Test the connection to check these settings.")
    .waitFor();
  await page.waitForFunction(() =>
    [...document.querySelectorAll("button")].some(
      (b) => b.textContent === "Test Connection" && !b.disabled,
    ),
  );
  await test.click();
  await page
    .getByText(/refused the key\. Your settings are saved and kept\./)
    .waitFor();
  assert.equal(
    await page.getByLabel(/Service Address/).inputValue(),
    "https://service.example.com",
  );
  await shot(page, "setup-plugin-failed");
  await page.close();
});

await browser.close();
if (failed) {
  console.error(`${failed} check(s) failed.`);
  process.exit(1);
}
console.log("All setup checklist checks passed.");
