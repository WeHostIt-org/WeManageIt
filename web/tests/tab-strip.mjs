// Rows of tabs that do not fit, in a real browser, no Core needed: bundles
// the pages with the longest rows, mocks the API and checks that the row has
// no scrollbar of its own, that More lists exactly the tabs out of view by
// pointer and keyboard, that a chosen tab comes fully into view, and that
// the page never scrolls sideways. Also Automation Home's Recent Failures.
//
//   node tests/tab-strip.mjs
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
const dir = path.join(process.env.WMI_TEST_OUT || os.tmpdir(), "wmi-tab-strip");
fs.mkdirSync(dir, { recursive: true });
const shots = process.env.WMI_TEST_SHOTS;
if (shots) fs.mkdirSync(shots, { recursive: true });
const entry = path.join(dir, "page.tsx");
const src = (p) => JSON.stringify(path.join(web, "src", p).replace(/\\/g, "/"));
fs.writeFileSync(
  entry,
  `
import { createRoot } from "react-dom/client";
import Compliance from ${src("modules/compliance/Compliance")};
import Firewall from ${src("modules/firewall/Firewall")};
import Identity from ${src("modules/auth/Identity")};
import Fleets from ${src("modules/fleets/Fleets")};
import WorkspaceHome from ${src("modules/workspaces/WorkspaceHome")};
const user = { id: "u1", username: "ada", role: "admin" };
const no = () => {};
const space = { id: "w1", name: "Default", description: "", color: "", role: "admin" };
const pages = {
  compliance: () => <Compliance role="admin" userId="u1" />,
  firewall: () => <Firewall user={user} />,
  identity: () => <Identity />,
  fleets: () => <Fleets environments={[]} user={user} />,
  home: () => <WorkspaceHome workspace={space} workspaces={[space]} invitations={[]} onAnswered={no} onChanged={no} onEdit={no} />,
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
const html = `<!doctype html><html lang="en"><meta charset="utf-8"><title>Tabs</title><link rel="stylesheet" href="/page.css"><div id="root"></div><script src="/page.js"></script></html>`;

const browser = await chromium.launch({
  headless: true,
  ...(process.env.WMI_BROWSER_EXECUTABLE
    ? { executablePath: process.env.WMI_BROWSER_EXECUTABLE }
    : { channel: "msedge" }),
});
const ago = (minutes) => new Date(Date.now() - minutes * 60_000).toISOString();
const failures = Array.from({ length: 12 }, (_, i) => ({
  id: "a" + i,
  kind: "action",
  name: "Job " + i,
  description: "",
  folderId: null,
  tags: [],
  updatedAt: ago(500),
  lastRun: { state: "failed", at: ago(100 - i), actor: "ada" },
}));
const answers = {
  "/fleets/groups": [],
  "/fleets/deployments": [],
  "/fleets/edge-jobs": [],
  "/fleets/policies": [],
  "/workspaces/w1/items": failures,
  "/workspaces/w1/folders": [],
};
async function open(name, width) {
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
    const a = answers[url.pathname.replace(/^\/api/, "")];
    return route
      .fulfill(
        a === undefined
          ? { status: 404, json: { error: "Not found" } }
          : { json: a },
      )
      .catch(() => {});
  });
  await page.goto("http://wmi.test/?page=" + name);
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
// The tabs that are cut off, the selected one's place, and the height a
// scrollbar would take from the row.
const row = (page) =>
  page.locator(".tab-strip").evaluate((s) => {
    const list = s.querySelector('[role="tablist"]'),
      l = list.getBoundingClientRect(),
      out = (t) => {
        const r = t.getBoundingClientRect();
        return r.left < l.left - 1 || r.right > l.right + 1;
      },
      tabs = [...list.querySelectorAll('[role="tab"]')],
      selected = tabs.find((t) => t.ariaSelected === "true"),
      css = getComputedStyle(list);
    return {
      hidden: tabs.filter(out).map((t) => t.firstChild.textContent),
      selected: selected.firstChild.textContent,
      selectedOut: out(selected),
      scrollbar:
        list.offsetHeight -
        list.clientHeight -
        parseFloat(css.borderTopWidth) -
        parseFloat(css.borderBottomWidth),
      sideways: document.documentElement.scrollWidth > innerWidth + 1,
    };
  });

for (const name of ["compliance", "firewall", "identity"])
  for (const width of [1024, 390])
    await check(`${name} at ${width}px reaches every tab`, async () => {
      const page = await open(name, width);
      await page.locator(".tab-strip").waitFor();
      await page.waitForTimeout(300);
      const more = page.getByRole("button", { name: "More Tabs" });
      const before = await row(page);
      assert.equal(before.scrollbar, 0);
      assert.equal(before.sideways, false);
      if (!before.hidden.length) {
        assert.equal(await more.count(), 0);
        return page.close();
      }
      // By keyboard: open, go to the last one, choose it.
      await more.focus();
      await page.keyboard.press("Enter");
      const items = page.getByRole("menuitem");
      assert.deepEqual(await items.allInnerTexts(), before.hidden);
      assert.ok(
        (await page.locator('[role="menu"] > [role="group"]').count()) > 0,
      );
      await shot(page, `tabs-${name}-${width}`);
      await page.keyboard.press("End");
      await page.keyboard.press("Enter");
      await page.waitForTimeout(500);
      const after = await row(page);
      assert.equal(after.selected, before.hidden.at(-1));
      assert.equal(after.selectedOut, false);
      assert.equal(
        await page.evaluate(() => document.activeElement.getAttribute("role")),
        "tab",
      );
      // Now the first ones are out of view, and More has them.
      await more.click();
      assert.deepEqual(await items.allInnerTexts(), after.hidden);
      await page.keyboard.press("Escape");
      assert.equal(await page.getByRole("menu").count(), 0);
      assert.ok(await more.evaluate((b) => b === document.activeElement));
      // The arrow keys still walk the row.
      await page.getByRole("tab", { selected: true }).focus();
      await page.keyboard.press("Home");
      await page.waitForTimeout(500);
      assert.equal((await row(page)).selectedOut, false);
      await page.close();
    });

await check("More comes and goes with the room", async () => {
  const page = await open("fleets", 1280);
  await page.getByRole("tab", { name: /^Groups/ }).waitFor();
  const more = page.getByRole("button", { name: "More Tabs" });
  assert.equal(await more.count(), 0);
  await page.setViewportSize({ width: 320, height: 800 });
  await more.waitFor();
  await page.setViewportSize({ width: 1280, height: 800 });
  await more.waitFor({ state: "detached" });
  await page.close();
});

await check("Automation Home keeps Recent Failures short", async () => {
  const page = await open("home", 1280);
  await page.getByRole("heading", { name: "Automation Home" }).waitFor();
  await page.getByText(/^Default · /).waitFor();
  const list = page.getByRole("list", { name: "Recent failures" });
  assert.match(await list.getByRole("listitem").first().innerText(), /Job 11/);
  assert.ok((await list.boundingBox()).height <= 226);
  await shot(page, "automation-home");
  await page.locator(".recent-failures > summary").click();
  await list.waitFor({ state: "hidden" });
  await page.reload();
  await page.locator(".recent-failures").waitFor();
  assert.equal(await list.isVisible(), false);
  await page.close();
});

await browser.close();
if (failed) {
  console.error(`${failed} check(s) failed.`);
  process.exit(1);
}
console.log("All tab strip checks passed.");
