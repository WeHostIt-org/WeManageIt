// Permission search and filters, the access trace and the AI role presets, in
// a real browser, no Core needed: bundles the pages and mocks the API.
//
//   node tests/permission-clarity.mjs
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
  "wmi-permission-clarity",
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
import { AccessInspector } from ${src("modules/auth/IdentityAccessTools")};
import { SectionPolicies } from ${src("modules/settings/Sections")};
import { AIPresets } from ${src("modules/ai/AIPresets")};
const none = () => {};
const tools = ["read.state", "read.config", "logs", "act"].map((capability, i) => ({ name: "t" + i, capability }));
const pages = {
  trace: () => <AccessInspector workspaces={[]} people={[{ id: "u1", username: "vera" }]} onOpenUser={none} />,
  sections: () => <SectionPolicies people={[{ id: "u1", username: "vera" }]} />,
  presets: () => <AIPresets tools={tools} onChange={none} />,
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
const html = `<!doctype html><html lang="en"><meta charset="utf-8"><title>Permissions</title><link rel="stylesheet" href="/page.css"><div id="root"></div><script src="/page.js"></script></html>`;

const browser = await chromium.launch({
  headless: true,
  ...(process.env.WMI_BROWSER_EXECUTABLE
    ? { executablePath: process.env.WMI_BROWSER_EXECUTABLE }
    : { channel: "msedge" }),
});
const answers = {
  "/authentication/access": [
    { method: "GET", path: "/api/stacks", title: "List stacks" },
    {
      method: "POST",
      path: "/api/stacks/{id}/{action}",
      title: "Run a stack action",
    },
  ],
  "/stacks": [{ id: "s1", name: "shop" }],
  "/iam/users/u1/trace": {
    username: "vera",
    role: "viewer",
    allowed: false,
    rule: "none",
    reason: "It needs the admin role.",
    sources: ["default viewer role"],
    ways: ["A permission: execute on this stack", "The admin role"],
    notes: [],
  },
  "/iam/groups": [{ id: "g1", name: "Ops" }],
  "/users": [{ id: "u1", username: "vera" }],
  "/sections/policies": { policies: [] },
  "/ai/permissions/tree": {
    canInstance: true,
    canGroups: true,
    groups: [{ id: "g1", name: "Ops" }],
    categories: [{ key: "ai", title: "Artificial Intelligence", pages: [] }],
    capabilities: [
      { id: "available", title: "Available" },
      { id: "read.state", title: "Read State" },
      { id: "logs", title: "Read Logs" },
      { id: "act", title: "Act With Approval" },
    ],
    presets: [
      { id: "off", title: "Off", capabilities: [] },
      {
        id: "read",
        title: "Read-Only Helper",
        capabilities: ["available", "read.state"],
      },
      {
        id: "operator",
        title: "Operator With Approvals",
        capabilities: ["available", "read.state", "logs", "act"],
      },
    ],
  },
  "/ai/permissions/preset": {
    changes: [
      {
        node: "ai",
        itemKind: "",
        itemId: "",
        capability: "read.state",
        before: "inherit",
        effect: "allow",
        overridden: [],
      },
    ],
  },
  "/ai/permissions/rules": { version: 4, rules: [] },
};
const sent = [];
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
    if (url.searchParams.has("path") && url.pathname.endsWith("/access"))
      return route.fulfill({
        json: {
          resource: "Run a stack action",
          access: "admin",
          holders: [],
          blocked: [],
          notes: [],
        },
      });
    if (route.request().method() === "POST")
      sent.push(route.request().postDataJSON());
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

for (const width of [1280, 390]) {
  await check("a person's access is traced at " + width, async () => {
    const page = await open("trace", width);
    await page.getByPlaceholder("restart a container").fill("stack action");

    await page.getByRole("button", { name: /Run a stack action/ }).click();
    await page.getByLabel("Person", { exact: true }).selectOption("u1");
    await page.getByLabel("Which One").selectOption({ label: "shop" });
    await page.getByRole("button", { name: "Check Access" }).click();
    await page.getByText("vera is denied").waitFor();
    await page.getByText("A permission: execute on this stack").waitFor();
    assert.equal(await sideways(page), false);
    await shot(page, "permissions-trace-" + width);
    await page.close();
  });
  await check(
    "sections are searched and name their workspace at " + width,
    async () => {
      const page = await open("sections", width);
      await page.getByLabel("Search Sections").fill("artificial permissions");
      await page
        .getByRole("status")
        .filter({ hasText: /section/ })
        .waitFor();
      const text = await page.locator("table").innerText();
      assert.match(text, /In Artificial Intelligence/i);
      assert.doesNotMatch(text, /In Automation/i);
      assert.equal(await sideways(page), false);
      await shot(page, "permissions-sections-" + width);
      await page.getByRole("button", { name: "Clear Filters" }).click();
      assert.match(await page.locator("table").innerText(), /In Automation/i);
      await page.close();
    },
  );
  await check("a preset is previewed, then applied at " + width, async () => {
    sent.length = 0;
    const page = await open("presets", width);
    await page.getByText("Up to 3").waitFor();
    await page.getByLabel("Apply To").selectOption("group:g1");
    await shot(page, "permissions-presets-" + width);
    await page
      .getByRole("button", { name: "Preview Read-Only Helper" })
      .click();
    const dialog = page.getByRole("dialog");
    await dialog.getByText("Artificial Intelligence").waitFor();
    assert.deepEqual([sent[0].apply, sent[0].subject], [false, "g1"]);
    await shot(page, "permissions-preview-" + width);
    await dialog.getByRole("button", { name: "Apply Preset" }).click();
    await page.getByText("Read-Only Helper applied to Ops.").waitFor();
    assert.deepEqual([sent[1].apply, sent[1].version], [true, 4]);
    assert.equal(await sideways(page), false);
    await page.close();
  });
}

await browser.close();
if (failed) {
  console.error(`${failed} check(s) failed.`);
  process.exit(1);
}
console.log("All permission clarity checks passed.");
