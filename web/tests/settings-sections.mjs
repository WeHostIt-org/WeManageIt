// Settings sections in a real browser, no Core needed: at most three columns,
// no clipped labels, what each section applies to and its unsaved changes.
// Bundles the pages and mocks the API.
//
//   node tests/settings-sections.mjs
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
  "wmi-settings-sections",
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
import { DocsSettingsPage } from ${src("modules/docs/Admin")};
import { SecurityPolicyPanel } from ${src("modules/auth/IdentitySecurity")};
const pages = {
  docs: () => <DocsSettingsPage />,
  identity: () => <SecurityPolicyPanel />,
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
const html = `<!doctype html><html lang="en"><meta charset="utf-8"><title>Settings</title><link rel="stylesheet" href="/page.css"><div id="root"></div><script src="/page.js"></script></html>`;

const browser = await chromium.launch({
  headless: true,
  ...(process.env.WMI_BROWSER_EXECUTABLE
    ? { executablePath: process.env.WMI_BROWSER_EXECUTABLE }
    : { channel: "msedge" }),
});
const answers = {
  "/docs/settings": {
    createRole: "operator",
    defaultVisibility: "private",
    maxPageKb: 512,
    maxImageMb: 10,
    maxPageImagesMb: 100,
    maxSpaceImagesMb: 1000,
    autosaveSeconds: 5,
    searchLanguage: "english",
    tocMinHeadings: 3,
    maxFileMb: 25,
    maxImageWidth: 1600,
    optimiseImages: true,
    svgImages: false,
    fileTypes: ["pdf"],
    scannerAddress: "",
    scannerMaxMb: 25,
    scannerRequired: false,
    scannerInstalled: false,
    unscannedDownload: "editors",
    canSetScanner: true,
    canManage: true,
    version: 1,
  },
  "/authentication/security-summary": {
    administrators: 1,
    adminsWithoutMfa: [],
    adminsFromMappings: [],
    activeWithoutMfa: 0,
    mfaRequiredMissing: [],
    dormantAdmins: [],
    staleProviders: [],
    unusedApiKeys: [],
    emergencyAccounts: [],
    localAdmins: 1,
    activeElevations: 0,
    pendingElevations: 0,
    suspiciousSignIns: 0,
    findings: [],
  },
  "/authentication/policy": {
    sessionHours: 12,
    idleMinutes: 30,
    mfaRoles: [],
    phishingResistantRoles: [],
    passwordless: true,
    stepUpOperations: ["DELETE /api/backups/{name}"],
    twoPersonAdmin: false,
    maxElevationMinutes: 60,
    historyDays: 365,
  },
  "/authentication/policy/history": [],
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
// The most columns any settings grid shows, and the labels that are cut off.
const measure = (page) =>
  page.evaluate(() => {
    const grids = [
      ...document.querySelectorAll(".settings-fields, .identity-form-grid"),
    ];
    return {
      grids: grids.length,
      columns: Math.max(
        ...grids.map(
          (g) => getComputedStyle(g).gridTemplateColumns.split(" ").length,
        ),
      ),
      clipped: [...document.querySelectorAll("label, legend")]
        .filter((l) => l.clientWidth && l.scrollWidth > l.clientWidth + 1)
        .map((l) => l.textContent),
      sideways: document.documentElement.scrollWidth > innerWidth + 1,
    };
  });

for (const name of ["docs", "identity"])
  for (const [width, least, most] of [
    [2200, 3, 3],
    [1100, 2, 3],
    [390, 1, 1],
  ])
    await check(`${name} at ${width}px`, async () => {
      const page = await open(name, width);
      await page.locator(".setting-scope").first().waitFor();
      const m = await measure(page);
      await shot(page, `settings-${name}-${width}`);
      assert.ok(m.grids > 0, "no settings grid");
      assert.ok(
        m.columns >= least && m.columns <= most,
        `${m.columns} columns`,
      );
      assert.deepEqual(m.clipped, []);
      assert.equal(m.sideways, false, "the page scrolls sideways");
      await page.close();
    });

await check("a section marks its own unsaved changes", async () => {
  const page = await open("identity");
  const sessions = page
    .locator("section")
    .filter({ has: page.getByRole("heading", { name: "Sessions" }) });
  await sessions
    .getByText("Applies to: Everyone on This Instance")
    .first()
    .waitFor();
  assert.equal(await page.getByText("Unsaved changes").count(), 0);
  const hours = page.getByLabel("Sessions last (hours)");
  await hours.fill("10");
  await sessions.getByText("Unsaved changes").first().waitFor();
  assert.equal(await page.locator(".setting-changed").count(), 1);
  await hours.fill("12");
  await page.locator(".setting-changed").first().waitFor({ state: "detached" });
  await page.close();
});

await browser.close();
if (failed) process.exit(1);
