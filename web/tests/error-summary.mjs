// Errors as one plain line with a fix and the original text folded below, in
// a real browser, no Core needed: bundles the pages and mocks the API.
//
//   node tests/error-summary.mjs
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
  "wmi-error-summary",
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
import Overview from ${src("modules/backups/Overview")};
import ServiceLogs from ${src("modules/workers/ServiceLogs")};
const none = () => {};
const pages = {
  backups: () => <Overview onPolicies={none} onSnapshots={none} onRepositories={none} />,
  logs: () => <ServiceLogs />,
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
const html = `<!doctype html><html lang="en"><meta charset="utf-8"><title>Errors</title><link rel="stylesheet" href="/page.css"><div id="root"></div><script src="/page.js"></script></html>`;

const browser = await chromium.launch({
  headless: true,
  ...(process.env.WMI_BROWSER_EXECUTABLE
    ? { executablePath: process.env.WMI_BROWSER_EXECUTABLE }
    : { channel: "msedge" }),
});
const ago = (minutes) => new Date(Date.now() - minutes * 60_000).toISOString();
const token = "k".repeat(300);
const locked = {
  code: "repository-locked",
  summary:
    "The repository is locked by another operation. The lock was made 26 minutes ago.",
  fix: "Wait for the other operation to end, then try again.",
  section: "Repository Locked",
};
const raw =
  "unable to create lock in backend: repository is already locked by PID 7 (26m51.458s ago) " +
  token;
const answers = {
  "/backup-dashboard": {
    policies: 1,
    enabledPolicies: 1,
    servers: 1,
    repositories: 1,
    snapshots: 3,
    storedBytes: 0,
    measured: 0,
    trend: [],
    recent: [
      {
        id: "r1",
        policyId: "p1",
        policyName: "Nightly",
        server: "storage-01",
        trigger: "schedule",
        status: "failed",
        error: "exit status 1: " + token,
        startedAt: ago(30),
        finishedAt: ago(29),
        jobId: "",
        bytesAdded: 0,
      },
    ],
    attention: [
      {
        policyId: "p1",
        policyName: "Nightly",
        server: "storage-01",
        reason: "Last run failed: " + raw,
        lastRun: ago(30),
        status: "failed",
        error: raw,
        explained: locked,
        recoverable: { time: ago(60 * 26), repository: "Primary" },
      },
    ],
  },
  "/backup-recovery-points": { policies: [], generatedAt: ago(0) },
  "/backup-restore-tests": [],
  "/backup-repositories": [],
  "/backup-policies": [],
  "/environments": [],
  "/service-logs/sources": ["core"],
  "/service-logs/settings": { retentionDays: 7 },
  "/service-logs": [
    {
      id: 2,
      at: ago(1),
      source: "core",
      level: "error",
      message: raw,
      explained: locked,
    },
    { id: 1, at: ago(2), source: "core", level: "info", message: "started" },
  ],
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
const sideways = (page) =>
  page.evaluate(() => document.documentElement.scrollWidth > innerWidth + 1);

for (const width of [1280, 390])
  await check("a failed backup leads with a summary at " + width, async () => {
    const page = await open("backups", width);
    const row = page.locator(".attention-list li").first();
    await row.getByText(locked.summary).waitFor();
    const text = await row.innerText();
    assert.match(text, /Last run failed/i);
    assert.match(text, /can restore from Primary/);
    assert.doesNotMatch(text, /26m51|kkkk/);
    assert.equal(
      await row
        .getByRole("link", { name: "How to Fix This" })
        .getAttribute("href"),
      "#wiki/common-errors/repository-locked",
    );
    assert.equal(await sideways(page), false);
    await shot(page, "errors-backups-" + width);
    await row.getByText("Full Error").click();
    assert.equal(await row.locator("pre").innerText(), raw);
    await row.getByRole("button", { name: "Copy" }).waitFor();
    assert.equal(await sideways(page), false);
    await shot(page, "errors-backups-open-" + width);
    await page.close();
  });

for (const width of [1280, 390])
  await check("Service Logs explains a common error at " + width, async () => {
    const page = await open("logs", width);
    await page.getByText(locked.summary).waitFor();
    await page.getByText("started", { exact: true }).waitFor();
    assert.equal(await sideways(page), false);
    await shot(page, "errors-logs-" + width);
    await page.close();
  });

await browser.close();
if (failed) {
  console.error(`${failed} check(s) failed.`);
  process.exit(1);
}
console.log("All error summary checks passed.");
