// List states in a real browser, no Core needed: bundles the pages that use
// lib/liststate.ts, mocks the API with slow and failing answers, and checks
// what shows while a read is pending, after it fails and after Retry.
//
//   node tests/list-states.mjs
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
  "wmi-list-states",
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
import { useState } from "react";
import { installLoadingSignals } from ${src("lib/loading")};
import { setCacheScope } from ${src("lib/pagecache")};
import Overview from ${src("modules/resources/Overview")};
import Git from ${src("modules/git/GitIntegration")};
import Containers from ${src("modules/containers/Containers")};
import Vulnerabilities from ${src("modules/vulnerabilities/Vulnerabilities")};
import Marketplace from ${src("modules/marketplace/Marketplace")};
import SecurityReports from ${src("modules/secreports/SecurityReports")};
import Assets from ${src("modules/websites/Assets")};
import Alerts from ${src("modules/alerts/Alerts")};
import { Events } from ${src("modules/notify/Events")};
import Executions from ${src("modules/jobs/Executions")};
import Inbox from ${src("components/NotificationInbox")};
import { HealthBanner, InstanceHealth } from ${src("modules/alerts/HealthBanner")};
installLoadingSignals();
setCacheScope("u1:admin");
const user = { id: "u1", username: "ada", role: "admin" };
const server = { id: "s1", name: "edge", endpoint: "agent://s1", tags: [], kind: "docker" };
const site = { id: "w1", name: "Site", assetDirs: ["public/img"] };
const no = () => {};
const pages = {
  overview: () => <Overview user={user} environments={[]} health={{}} failures={{}} refreshing={false} refreshSeconds={600} onRefresh={no} onAttention={no} onEnvironment={no} onVisit={no} onConnect={no} />,
  git: () => <Git environments={[server]} />,
  containers: () => { const [q, setQ] = useState(""); return <Containers environments={[server]} selected="s1" onSelect={no} user={user} settings={{ allowContainerRemoval: true }} onTerminal={no} search={q} onSearch={setQ} scoped />; },
  findings: () => <Vulnerabilities role="admin" username="ada" environments={[server]} />,
  market: () => <Marketplace onOpenPlugin={no} />,
  digest: () => <SecurityReports user={user} />,
  assets: () => <Assets site={site} />,
  alerts: () => <Alerts user={{ ...user, role: "operator" }} />,
  events: () => <Events user={user} />,
  executions: () => <Executions username="ada" />,
  health: () => <><HealthBanner onAlerts={no} /><InstanceHealth /></>,
  inbox: () => <header className="topbar"><div className="header-actions" style={{ marginLeft: "auto" }}><Inbox refreshSeconds={600} canEvents onAlerts={no} onSettings={no} onEvents={no} /></div></header>,
};
const Page = pages[new URLSearchParams(location.search).get("page")];
createRoot(document.getElementById("root")).render(
  <div className="app-shell"><div className="main-shell" style={{ marginLeft: 0 }}>
    <main id="main-content"><Page /></main>
    <footer className="main-footer"><span>Footer</span></footer>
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
  loader: { ".css": "css", ".woff2": "empty", ".woff": "empty" },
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
  logLevel: "error",
});
// The app's stylesheets in main.tsx's order, then the pages' own.
const sheets = [
  ...fs
    .readFileSync(path.join(web, "src", "main.tsx"), "utf8")
    .matchAll(/import "\.\/([^"]+\.css)"/g),
].map((m) => m[1]);
const css = [
  ...sheets.map((f) => fs.readFileSync(path.join(web, "src", f), "utf8")),
  fs.existsSync(path.join(dir, "page.css"))
    ? fs.readFileSync(path.join(dir, "page.css"), "utf8")
    : "",
].join("\n");
const html = `<!doctype html><html lang="en"><meta charset="utf-8"><title>List states</title><link rel="stylesheet" href="/page.css"><div id="root"></div><script src="/page.js"></script></html>`;

const browser = await chromium.launch({
  headless: true,
  ...(process.env.WMI_BROWSER_EXECUTABLE
    ? { executablePath: process.env.WMI_BROWSER_EXECUTABLE }
    : { channel: "msedge" }),
});
let failed = 0;
const errors = [];

// open shows one page with its own answers: answers[path] is data, an Error
// (500), a promise of either, or a function of the URL giving one of them.
async function open(name, answers) {
  const page = await browser.newPage({
    viewport: { width: 1280, height: 900 },
  });
  page.on("pageerror", (e) => errors.push(`${name}: ${e.message}`));
  await page.route("http://wmi.test/**", async (route) => {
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
    let a = answers[url.pathname.replace(/^\/api/, "")];
    if (typeof a === "function") a = a(url);
    a = await a;
    try {
      if (a === undefined)
        return await route.fulfill({
          status: 404,
          json: { error: "Not found" },
        });
      if (a instanceof Error)
        return await route.fulfill({ status: 500, json: { error: a.message } });
      if (a instanceof Buffer)
        return await route.fulfill({ contentType: "image/png", body: a });
      return await route.fulfill({ json: a });
    } catch {
      // The page gave the request up.
    }
  });
  await page.goto("http://wmi.test/?page=" + name);
  return page;
}
const gate = () => {
  let open;
  const wait = new Promise((r) => (open = r));
  return { wait, open };
};
const see = (page, text) =>
  page.getByText(text).first().waitFor({ state: "visible", timeout: 5000 });
const absent = async (page, text) =>
  assert.equal(
    await page.getByText(text).count(),
    0,
    `"${text}" must not show`,
  );
const shot = (page, name) =>
  shots && page.screenshot({ path: path.join(shots, name + ".png") });

async function check(name, fn) {
  try {
    await fn();
    console.log("ok  ", name);
  } catch (e) {
    failed++;
    console.error("FAIL", name, "\n    ", e.message);
  }
}

await check("Overview: pending, failed, then Retry by keyboard", async () => {
  const first = gate();
  let environments = first.wait;
  const p = await open("overview", {
    "/environments": () => environments,
    "/summary": {
      servers: { total: 0, offline: 0 },
      backups: { policies: 0, attention: 0 },
    },
    "/attention": { items: [], unavailable: [], generatedAt: new Date() },
  });
  await see(p, "No issues requiring attention");
  await absent(p, "Every Fleet Starts with One");
  await absent(p, "No environments yet");
  await shot(p, "overview-pending");
  first.open(new Error("Environments are down"));
  await see(p, "Environments are down");
  await absent(p, "Every Fleet Starts with One");
  await shot(p, "overview-error");
  environments = [];
  await p.getByRole("button", { name: "Retry" }).focus();
  await p.keyboard.press("Enter");
  await see(p, "Every Fleet Starts with One");
  await absent(p, "Environments are down");
  await p.close();
});

await check("Overview: a warning is counted, not called nothing", async () => {
  const p = await open("overview", {
    "/environments": [],
    "/summary": { servers: { total: 0, offline: 0 } },
    "/attention": {
      items: [
        {
          source: "alert",
          id: "alert:1",
          level: "warning",
          title: "Data volume: 7.5% free",
          detail: "",
          reason: "Warning",
          page: "Alerts",
          at: new Date(),
        },
      ],
      unavailable: [],
      generatedAt: new Date(),
    },
  });
  await see(p, "None critical");
  await absent(p, /^Nothing open$/);
  await p.close();
});

await check("Health banner: a long path fits a phone", async () => {
  const detail =
    "7.5% free (70.0 GiB of 931.5 GiB) on the volume of /srv/" +
    "a_long_folder_name_with_no_place_to_break_a_line".repeat(2);
  const at = new Date().toISOString();
  const p = await open("health", {
    "/health/instance": {
      checkedAt: at,
      checks: [
        {
          key: "health:disk",
          title: "Data volume",
          ok: false,
          level: "warning",
          detail,
          action: "Free space.",
          since: at,
        },
      ],
      alerts: [
        {
          id: 1,
          check: "health:disk",
          level: "warning",
          title: "Data volume: " + detail,
          message: "Free space.",
          startedAt: at,
          acknowledged: false,
          acknowledgedBy: [],
        },
      ],
    },
  });
  await p.setViewportSize({ width: 390, height: 844 });
  await see(p, "Instance Health");
  await shot(p, "health-banner-phone");
  for (const part of [".health-banner", ".instance-health"])
    assert.ok(
      await p
        .locator(part)
        .evaluate(
          (el) =>
            el.scrollWidth <= el.clientWidth + 1 &&
            el.getBoundingClientRect().right <= innerWidth,
        ),
      part + " is wider than the screen",
    );
  await p.close();
});

await check("Git Repositories: pending is not an invitation", async () => {
  const repos = gate();
  const p = await open("git", {
    "/git/repositories": repos.wait,
    "/git/accounts": [],
  });
  await see(p, "Repositories (…)");
  await absent(p, "Connect Your First Repository");
  await shot(p, "git-pending");
  repos.open([]);
  await see(p, "Connect Your First Repository");
  await p.close();
});

const container = (name) => ({
  Id: name,
  Names: ["/" + name],
  Image: "nginx",
  State: "running",
  Status: "Up",
  Ports: [],
  Labels: {},
});
const containerPage = (...names) => ({
  items: names.map(container),
  total: names.length,
  offset: 0,
  limit: 50,
  states: { running: 2 },
});

await check(
  "Containers: a late answer to the old search is dropped",
  async () => {
    const slow = gate();
    const p = await open("containers", {
      "/environments/s1/containers/page": (url) => {
        const q = url.searchParams.get("q");
        if (q === "a") return slow.wait;
        return q ? containerPage("beta") : containerPage("alpha", "beta");
      },
    });
    await see(p, "2 of 2 containers");
    const search = p.getByLabel("Search containers");
    await search.fill("a");
    await see(p, "Updating…");
    await see(p, "alpha");
    await shot(p, "containers-updating");
    await search.fill("b");
    await see(p, "1 of 2 containers");
    slow.open(containerPage("alpha"));
    await p.waitForTimeout(300);
    await absent(p, "alpha");
    await see(p, "beta");
    await p.close();
  },
);

await check(
  "Containers: a failed refresh keeps the rows, Retry clears it",
  async () => {
    let answer = containerPage("alpha");
    const p = await open("containers", {
      "/environments/s1/containers/page": () => answer,
    });
    await see(p, "alpha");
    answer = new Error("Engine down");
    await p.getByLabel("Refresh containers").click();
    await see(p, "Engine down");
    await see(p, "Showing the last good data, as of");
    await see(p, "alpha");
    await shot(p, "containers-stale");
    answer = containerPage("gamma");
    await p.getByRole("button", { name: "Retry" }).click();
    await see(p, "gamma");
    await absent(p, "Engine down");
    await p.close();
  },
);

const finding = (id) => ({
  id,
  advisory: id,
  aliases: [],
  title: "",
  package: "openssl",
  installed: "1",
  fixed: "2",
  status: "fixed",
  severity: "HIGH",
  bucket: "High",
  priority: 70,
  rationale: [],
  artifact: { name: "nginx" },
  resources: [],
  workflow: "new",
  owner: { username: "" },
});
const overview = {
  buckets: {},
  exploited: 0,
  overdue: 0,
  uncertain: 0,
  accepted: 0,
  pendingExceptions: 0,
  artifacts: [],
  coverage: [],
  people: [],
  policy: { ai: { enabled: false } },
  settings: { maxAgeHours: 24 },
  intel: { kevVersion: "1" },
  database: { installed: true, db: { updatedAt: new Date() }, stale: false },
};

await check(
  "Findings: pending rows, then the old rows stay for a new filter",
  async () => {
    const first = gate(),
      next = gate();
    const p = await open("findings", {
      "/vulnerabilities": overview,
      "/vulnerabilities/findings": (url) =>
        url.searchParams.get("severity") ? next.wait : first.wait,
    });
    await p.getByLabel("Loading findings…").waitFor();
    await absent(p, "No Findings");
    await shot(p, "findings-pending");
    first.open({ items: [finding("CVE-2026-1")], total: 1 });
    await see(p, "CVE-2026-1");
    await p.getByLabel("Severity", { exact: true }).selectOption({ index: 1 });
    await see(p, "Updating…");
    await see(p, "CVE-2026-1");
    await shot(p, "findings-updating");
    next.open({ items: [], total: 0 });
    await see(p, "No Findings");
    await absent(p, "CVE-2026-1");
    await p.close();
  },
);

const manifest = {
  id: "example.mail",
  name: "Example Mail",
  version: "1.0.0",
  api: 1,
  publisher: "Example",
  summary: "Mailboxes.",
  category: "email",
  handlers: {},
};
const plugin = {
  id: manifest.id,
  version: "1.0.0",
  tier: "official",
  source: "official",
  sourceName: "Official",
  manifest,
  values: {},
  saved: [],
  operations: [],
};

await check(
  "Marketplace: Installed and Updates without the catalogue",
  async () => {
    const catalogue = gate();
    let market = catalogue.wait;
    const p = await open("market", {
      "/marketplace": () => market,
      "/plugins": [plugin],
      "/addons": { version: 1, addons: [] },
    });
    await p.getByLabel("Loading the Marketplace…").waitFor();
    await p.getByRole("tab", { name: /^Installed/ }).click();
    await p.getByRole("button", { name: /Example Mail/ }).waitFor();
    await shot(p, "market-installed");
    await p.getByRole("tab", { name: /^Updates/ }).click();
    await see(p, "Checking the catalogs for updates…");
    await see(p, "Example Mail");
    await absent(p, "Everything Is Up to Date");
    catalogue.open(new Error("The catalog did not answer"));
    await see(p, "Updates could not be checked.");
    await shot(p, "market-updates-error");
    market = {
      offers: [
        {
          manifest: { ...manifest, version: "1.1.0" },
          tier: "official",
          digest: "",
          operations: [],
        },
      ],
      installed: [plugin],
      catalogs: [],
      notes: [],
      categories: [],
    };
    await p.getByRole("button", { name: "Retry" }).click();
    await p.getByText("Update to 1.1.0").first().waitFor();
    await p.close();
  },
);

await check(
  "Security Reports: elapsed time while building, then Retry",
  async () => {
    const digest = gate();
    const p = await open("digest", { "/security-reports/digest": digest.wait });
    await p
      .getByRole("timer")
      .filter({ hasText: /^[1-9]/ })
      .waitFor();
    await shot(p, "digest-building");
    digest.open(new Error("The digest failed"));
    await see(p, "The digest failed");
    await p.getByRole("button", { name: "Retry" }).waitFor();
    assert.equal(await p.getByRole("timer").count(), 0);
    await p.close();
  },
);

await check(
  "Website Assets: pending, fallback and Retry per image",
  async () => {
    const png = Buffer.from(
      "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==",
      "base64",
    );
    const slow = gate();
    const asset = (n) => ({
      path: "public/img/" + n,
      url: "/img/" + n,
      size: 10,
      draft: false,
      references: [],
    });
    const p = await open("assets", {
      "/websites/sites/w1/assets": {
        commit: "c",
        assets: [asset("good.png"), asset("bad.png"), asset("slow.png")],
      },
      "/websites/sites/w1/content": { files: [] },
      "/websites/sites/w1/assets/file": (url) => {
        const file = url.searchParams.get("path");
        if (file.endsWith("slow.png")) return slow.wait;
        if (file.endsWith("bad.png") && !url.searchParams.get("retry"))
          return new Error("no");
        return png;
      },
    });
    // Images answer in any order, and a retried one is pending again.
    const pending = (n) =>
      p.waitForFunction(
        (n) => document.querySelectorAll(".asset-grid .skeleton").length === n,
        n,
      );
    await see(p, "Image Not Loaded");
    await pending(1);
    await shot(p, "assets-fallback");
    await p.getByRole("button", { name: "Retry the image bad.png" }).click();
    await p.getByText("Image Not Loaded").waitFor({ state: "detached" });
    await pending(1);
    slow.open(png);
    await pending(0);
    await p.close();
  },
);

await check("the footer stays at the bottom while a page loads", async () => {
  const p = await open("git", {
    "/git/repositories": new Promise(() => {}),
    "/git/accounts": new Promise(() => {}),
  });
  const footer = p.locator(".main-footer");
  await footer.waitFor();
  const box = await footer.boundingBox();
  assert.ok(box.y + box.height > 850, `footer ends at ${box.y + box.height}`);
  await p.close();
});

// ---- alert triage (docs/ALERTS.md#triage) ----

const ago = (hours) => new Date(Date.now() - hours * 3600e3).toISOString();
const alertRow = (id, level, name, title, hours, resolved = false) => ({
  id,
  type: "container_state",
  level,
  environmentId: "s1",
  environment: "edge",
  resourceKind: "container",
  resourceId: name,
  resourceName: name,
  title,
  message: "Exited (137)",
  startedAt: ago(hours),
  resolvedAt: resolved ? ago(hours - 0.5) : null,
  deliveries: [],
});
const allAlerts = [
  alertRow(1, "critical", "web", "web stopped", 1),
  alertRow(2, "critical", "web", "web stopped", 5),
  alertRow(3, "critical", "db", "db stopped", 2),
  alertRow(4, "warning", "cache", "cache is slow", 0.5),
  alertRow(5, "warning", "cache", "cache is slow", 30, true),
];
// triage answers as Core does, over a few alerts.
function triage(url) {
  const q = url.searchParams;
  const levels = q.get("level")?.split(",");
  const base = allAlerts.filter(
    (a) =>
      a.title.includes(q.get("q") ?? "") &&
      (!q.get("group") || a.resourceName === q.get("group")),
  );
  const open = base.filter((a) => !a.resolvedAt);
  const rows = (q.get("state") === "all" ? base : open).filter(
    (a) => !levels || levels.includes(a.level),
  );
  const grouped = !q.get("group") && q.get("grouped") !== "false";
  const groups = [...new Set(rows.map((a) => a.resourceName))].map((key) => {
    const own = rows.filter((a) => a.resourceName === key);
    return {
      key,
      count: own.length,
      open: own.filter((a) => !a.resolvedAt).length,
      earlier: base.filter((a) => a.resourceName === key).length - own.length,
      firstAt: own.at(-1).startedAt,
      lastAt: own[0].startedAt,
      alert: own[0],
    };
  });
  const count = (l) => open.filter((a) => a.level === l).length;
  return {
    grouped,
    groups: grouped ? groups : [],
    alerts: grouped ? [] : rows,
    total: grouped ? groups.length : rows.length,
    matching: rows.length,
    limit: 50,
    offset: 0,
    counts: {
      open: open.length,
      critical: count("critical"),
      warning: count("warning"),
      info: count("info"),
    },
    servers: [{ kind: "environment", id: "s1", name: "edge", count: 5 }],
    resources: [
      { kind: "container", id: "web", name: "web", environment: "edge" },
    ],
  };
}

await check("Alerts: groups, the critical count and the switch", async () => {
  const p = await open("alerts", { "/alerts/triage": triage });
  const table = p.getByRole("table", { name: "Alerts" });
  const web = p.getByRole("button", { name: "web stopped 2 alerts" });
  await web.waitFor();
  assert.equal(await web.getAttribute("aria-expanded"), "false");
  await shot(p, "alerts-grouped");
  await web.focus();
  await p.keyboard.press("Enter");
  assert.equal(await web.getAttribute("aria-expanded"), "true");
  await table.locator("tr.group-row").nth(1).waitFor();
  assert.equal(await table.locator("tr.group-row").count(), 2);
  await shot(p, "alerts-group-open");
  // Off: one row an alert, and it stays off after a reload.
  await p.getByLabel("Group Repeats").uncheck();
  await table.locator("tbody tr").nth(3).waitFor();
  await p.reload();
  await table.locator("tbody tr").nth(3).waitFor();
  assert.equal(await p.getByLabel("Group Repeats").isChecked(), false);
  // The critical count lists exactly as many rows as it says.
  await p.getByRole("button", { name: "3 critical" }).click();
  await p.getByText("cache is slow").first().waitFor({ state: "hidden" });
  assert.equal(await table.locator("tbody tr").count(), 3);
  assert.match(p.url(), /#Alerts\?level=critical$/);
  await shot(p, "alerts-critical");
  await p.getByLabel("Search").fill("db");
  await p.getByRole("button", { name: "1 critical" }).waitFor();
  assert.equal(await table.locator("tbody tr").count(), 1);
  await p.getByLabel("Search").fill("nothing here");
  await see(p, "No Alerts Match");
  await p.getByRole("button", { name: "Clear Filters" }).click();
  await see(p, "cache is slow");
  await p.close();
});

await check("Alerts on a phone", async () => {
  const p = await open("alerts", { "/alerts/triage": triage });
  await p.setViewportSize({ width: 390, height: 844 });
  await see(p, "web stopped");
  await shot(p, "alerts-phone");
  const wide = await p.evaluate(
    () => document.documentElement.scrollWidth > innerWidth,
  );
  assert.equal(wide, false, "the page must not scroll sideways");
  await p.close();
});

await check("Bell: exact numbers, attention apart, filters", async () => {
  const item = (id, level, title) => ({
    id,
    alertId: id,
    eventId: null,
    event: "open",
    type: "alert.backup_run",
    level,
    title,
    message: "",
    link: "",
    context: "",
    environment: "edge",
    createdAt: ago(id),
    readAt: null,
    archivedAt: null,
  });
  const asked = [];
  const p = await open("inbox", {
    "/me/notify/preferences": { mutedUntil: null },
    "/notifications/read": (url) => (asked.push(url.search), { read: 1 }),
    "/notifications": (url) => {
      asked.push(url.search);
      const attention = url.searchParams.get("attention");
      const items = [
        item(1, "critical", "Backup failed"),
        item(2, "warning", "Old warning"),
      ];
      return {
        unread: 1205,
        attention: 1,
        levels: { critical: 4, warning: 1201, info: 0 },
        types: [{ type: "alert.backup_run", unread: 1205 }],
        items:
          attention === null ? items : [items[attention === "true" ? 0 : 1]],
        nextBefore: attention === "false" ? 2 : 0,
      };
    },
  });
  const exact = "1,205 unread, 1 needs attention";
  const bell = p.getByLabel("Notifications: " + exact, { exact: true });
  await bell.waitFor();
  await see(p, "99+");
  await bell.click();
  const panel = p.getByRole("dialog", { name: "Notifications" });
  await panel.getByText(exact, { exact: true }).waitFor();
  await panel.getByRole("tab", { name: "Unread" }).click();
  await panel.getByRole("heading", { name: "Needs Attention (1)" }).waitFor();
  await panel
    .getByRole("heading", { name: "Everything Else (1,204)" })
    .waitFor();
  await shot(p, "bell-unread");
  await panel.getByRole("button", { name: "Load More" }).click();
  await panel
    .getByRole("button", { name: "Mark everything else read" })
    .click();
  await panel.getByLabel("Severity").selectOption("critical");
  await panel.getByRole("button", { name: "Mark Matching Read" }).waitFor();
  await p.waitForTimeout(300);
  assert.ok(asked.includes("?attention=false&tab=unread&limit=60"));
  assert.ok(asked.includes("?attention=false"));
  assert.ok(asked.some((s) => s.startsWith("?level=critical&attention=true")));
  await p.close();
});

const job = (n, label, state) => ({
  id: "j" + n,
  sequence: n,
  kind: "stack.deploy",
  resource: "stack:" + label,
  label,
  actor: "ada",
  state,
  cancelRequested: false,
  interrupted: false,
  createdAt: ago(n),
  startedAt: ago(n),
  finishedAt: ago(n - 0.1),
});
await check("Executions: grouped by job, current failures first", async () => {
  const jobs = [
    job(1, "Deploy shop", "failed"),
    job(2, "Pull web", "succeeded"),
  ];
  const group = (latest, current, failed) => ({
    key: latest.id,
    current,
    runs: 5,
    failed,
    unresolved: failed,
    firstAt: ago(90),
    lastAt: latest.createdAt,
    failedAt: null,
    latest,
  });
  const p = await open("executions", {
    "/jobs": (url) => ({
      items: url.searchParams.get("group") ? [jobs[0]] : jobs,
      nextCursor: 0,
    }),
    "/jobs/groups": {
      groups: [group(jobs[0], true, 5), group(jobs[1], false, 2)],
      total: 2,
      failing: 1,
      recovered: 1,
      limit: 50,
      offset: 0,
      from: ago(168),
    },
  });
  await p.getByRole("table", { name: "Executions", exact: true }).waitFor();
  await p.getByLabel("Group by Job").check();
  await see(p, "Current Failures");
  await see(p, "Past Failures");
  const toggle = p.getByRole("button", { name: "Deploy shop 5 runs" });
  await toggle.click();
  await see(p, "Run #1");
  await shot(p, "executions-grouped");
  await p.getByLabel("Group by Job").uncheck();
  await p.getByRole("table", { name: "Executions", exact: true }).waitFor();
  await p.close();
});

await check("Events: grouped, opened and flat", async () => {
  const event = (id) => ({
    id,
    type: "alert.backup_run",
    sourceId: "w",
    source: "Core",
    severity: "critical",
    action: "trigger",
    title: "Backup failed",
    body: "",
    receivedAt: ago(id),
    subject: { name: "nightly" },
  });
  const p = await open("events", {
    "/notify/sources": [],
    "/notify/events": {
      events: [event(1), event(2)],
      nextBefore: 0,
      counts: {},
    },
    "/notify/event-groups": {
      groups: [
        {
          key: "k",
          count: 2,
          firstAt: ago(2),
          lastAt: ago(1),
          latest: event(1),
        },
      ],
      total: 1,
      matching: 2,
      limit: 50,
      offset: 0,
      counts: { 1: { routes: 1, sent: 1 } },
    },
  });
  await p.getByRole("button", { name: "Backup failed 2 events" }).click();
  await p.locator("tr.group-row").nth(1).waitFor();
  await shot(p, "events-grouped");
  await p.getByLabel("Group Repeats").uncheck();
  await p.getByRole("table", { name: "Events", exact: true }).waitFor();
  assert.equal(await p.locator("tr.group-row").count(), 0);
  await p.close();
});

await check("no page threw", () => assert.deepEqual(errors, []));
await browser.close();
process.exit(failed ? 1 : 0);
