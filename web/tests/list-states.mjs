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
    const rail = p.getByLabel("Marketplace sections");
    await rail.getByRole("button", { name: /^Installed/ }).click();
    await p.getByRole("button", { name: /Example Mail/ }).waitFor();
    await shot(p, "market-installed");
    await rail.getByRole("button", { name: /^Updates/ }).click();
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
    await see(p, "Image Not Loaded");
    assert.equal(await p.locator(".asset-grid .skeleton").count(), 1);
    await shot(p, "assets-fallback");
    await p.getByRole("button", { name: "Retry the image bad.png" }).click();
    await p.getByText("Image Not Loaded").waitFor({ state: "detached" });
    slow.open(png);
    await p.locator(".asset-grid .skeleton").waitFor({ state: "detached" });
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

await check("no page threw", () => assert.deepEqual(errors, []));
await browser.close();
process.exit(failed ? 1 : 0);
