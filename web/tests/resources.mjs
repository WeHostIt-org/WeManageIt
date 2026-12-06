import { chromium, expect } from "@playwright/test";
import { spawn } from "node:child_process";
import assert from "node:assert/strict";
import fs from "node:fs";
import https from "node:https";
import path from "node:path";
import { fieldLabel, openPage } from "./support.mjs";

// Use a fresh dedicated database/workspace. WMI_FIXTURE_CERT/KEY serve a fake
// Docker engine over TLS. Optional executable mode starts the server.
const base = process.env.WMI_BASE_URL;
if (!base) throw new Error("Set WMI_BASE_URL for a disposable test workspace");
let server;
let token = process.env.WMI_SETUP_TOKEN;
if (process.env.WMI_SERVER_EXECUTABLE) {
  server = spawn(process.env.WMI_SERVER_EXECUTABLE, [], {
    env: process.env,
    windowsHide: true,
    stdio: ["ignore", "pipe", "pipe"],
  });
  token = await new Promise((resolve, reject) => {
    let output = "";
    const timeout = setTimeout(
      () => reject(new Error("Server startup timed out")),
      30000,
    );
    server.on("exit", (code) => {
      clearTimeout(timeout);
      reject(new Error(`Server exited ${code}`));
    });
    server.stderr.on("data", (data) => {
      output += data;
      const match = output.match(
        /setup token \(required only once\): ([a-f0-9]+)/,
      );
      if (match && output.includes("listening")) {
        clearTimeout(timeout);
        resolve(match[1]);
      }
    });
  });
}
if (!token) throw new Error("Set WMI_SETUP_TOKEN or WMI_SERVER_EXECUTABLE");
const certificate = fs.readFileSync(process.env.WMI_FIXTURE_CERT, "utf8"),
  key = fs.readFileSync(process.env.WMI_FIXTURE_KEY, "utf8");

// Engine fixture: 60 containers, so the list spans two pages.
const containers = [
  ["redis-cache", "redis:7", "running"],
  ["web", "nginx:1.27", "exited"],
  ...Array.from({ length: 58 }, (_, i) => [
    `svc-${String(i + 1).padStart(2, "0")}`,
    "app:1",
    i % 3 ? "running" : "exited",
  ]),
].map(([name, image, state], i) => ({
  Id: String(i).padStart(64, "0"),
  Names: ["/" + name],
  Image: image,
  State: state,
  Status: state === "running" ? "Up" : "Exited (0)",
  Created: 1700000000 + i,
  Ports: [],
  Labels: {},
}));
const engine = https.createServer({ key, cert: certificate }, (req, res) => {
  res.setHeader("Content-Type", "application/json");
  const route = new URL(req.url, "https://engine").pathname.replace(
    /^\/v1\.\d+/,
    "",
  );
  const body = {
    "/version": { ApiVersion: "1.47" },
    "/info": {
      Name: "fixture",
      ServerVersion: "27.1",
      OperatingSystem: "Linux fixture",
      NCPU: 2,
      MemTotal: 4294967296,
      Containers: 60,
      ContainersRunning: 39,
    },
    "/containers/json": containers,
  }[route];
  res.writeHead(body ? 200 : 404);
  res.end(JSON.stringify(body ?? { message: "not found" }));
});
await new Promise((resolve) => engine.listen(0, "127.0.0.1", resolve));

const browser = await chromium.launch({
  headless: true,
  ...(process.env.WMI_BROWSER_EXECUTABLE
    ? { executablePath: process.env.WMI_BROWSER_EXECUTABLE }
    : {}),
});
const context = await browser.newContext({
  viewport: { width: 1440, height: 1000 },
});
const page = await context.newPage();
const errors = [];
page.on("pageerror", (e) => errors.push(e.message));
async function request(route, method = "GET", data, ctx = context) {
  const r = await ctx.request.fetch(base + "/api" + route, {
    method,
    data,
    headers: { "X-WMI-Request": "1" },
  });
  return { status: r.status(), text: await r.text() };
}
const navigation = (p = page) =>
  p.getByRole("navigation", { name: "Main navigation", exact: true });
// The header box opens the command palette, whose combobox searches.
const searchTrigger = (p = page) =>
  p.locator(".topbar").getByRole("button", { name: "Search…" });
const searchBox = (p = page) =>
  p.getByRole("combobox", { name: "Search the workspace" });
async function search(text, p = page) {
  if (!(await searchBox(p).isVisible())) await searchTrigger(p).click();
  await searchBox(p).fill(text);
}
const shot = (name, p = page) =>
  process.env.WMI_SCREENSHOT_DIR &&
  p.screenshot({
    path: path.join(process.env.WMI_SCREENSHOT_DIR, name),
    fullPage: true,
  });
try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel(fieldLabel("Username")).fill("org-admin");
  await page
    .getByLabel(fieldLabel("Password"))
    .fill("browser-organization-password-2026");
  await page.getByRole("button", { name: "Create workspace" }).first().click();
  await page.getByRole("heading", { name: "Operations overview" }).waitFor();
  const env = JSON.parse(
    (
      await request("/environments", "POST", {
        name: "production",
        endpoint: `https://127.0.0.1:${engine.address().port}`,
        tags: ["eu"],
        tls: { ca: certificate, certificate, key },
      })
    ).text,
  );
  for (const [route, body] of [
    [
      "/stacks",
      {
        environmentId: env.id,
        name: "shop",
        definition:
          "services:\n  cache:\n    image: redis:7\n  front:\n    image: nginx:1.27\n",
      },
    ],
    [
      "/stacks",
      {
        environmentId: env.id,
        name: "blog",
        definition: "services:\n  wordpress:\n    image: wordpress:6\n",
      },
    ],
    [
      "/actions",
      { name: "report", description: "Weekly capacity report", script: "1" },
    ],
    [
      "/users",
      {
        username: "org-viewer",
        password: "browser-organization-viewer-2026",
        role: "viewer",
      },
    ],
  ])
    assert.ok(
      [200, 201].includes((await request(route, "POST", body)).status),
      route,
    );
  await page.reload();

  // Operations overview: estate summary, attention queue and estate health.
  const summary = page
    .getByRole("definition")
    .filter({ hasText: "Nothing open" });
  await expect(summary).toBeVisible();
  await expect(page.getByText("No issues requiring attention")).toBeVisible();
  const estate = page.getByRole("region", { name: "Estate health" });
  await expect(estate.getByRole("rowheader")).toHaveCount(
    JSON.parse((await request("/environments")).text).length,
  );

  // Global search: a stack service opens the stack filtered to it.
  await page.keyboard.press("/");
  await expect(searchBox()).toBeFocused();
  const results = page.getByRole("listbox", { name: "Search results" });
  // Search reads containers from the engines once a minute, so the
  // fixture engine's containers can take that long to appear.
  await expect
    .poll(
      async () => {
        const r = JSON.parse((await request("/search?q=redis")).text);
        return (r.groups ?? []).some(
          (g) =>
            g.type === "container" &&
            g.hits.some((h) => h.name === "redis-cache"),
        );
      },
      { timeout: 90000, intervals: [3000] },
    )
    .toBe(true);
  await search("redis");
  await expect(
    results.getByRole("option", { name: "redis-cache", exact: true }),
  ).toBeVisible();
  await expect(results.getByRole("option", { name: /^cache/ })).toContainText(
    "shop · production · redis:7",
  );
  await expect(
    results.getByRole("option", { name: "redis-cache", exact: true }),
  ).toContainText("production · redis:7 · running");
  await searchBox().press("ArrowDown");
  await expect(results.getByRole("option", { name: /^cache/ })).toHaveAttribute(
    "aria-selected",
    "true",
  );
  await searchBox().press("Enter");
  await expect(page.getByRole("heading", { name: "shop" })).toBeVisible();
  await openPage(page, "Compose stacks");
  await page.getByLabel(fieldLabel("Search Stacks and services")).fill("cache");
  await expect(page.locator(".stack-list")).toContainText("cache · redis:7");
  await expect(page.locator(".stack-list")).not.toContainText("blog");
  await page
    .getByLabel(fieldLabel("Search Stacks and services"))
    .fill("wordpress");
  await expect(page.locator(".stack-list")).toContainText("blog");
  await expect(page.locator(".stack-list")).not.toContainText("shop");

  // A container opens Containers filtered to it.
  await search("redis-cache");
  await expect(
    results.getByRole("option", { name: "redis-cache", exact: true }),
  ).toBeVisible();
  await results
    .getByRole("option", { name: "redis-cache", exact: true })
    .click();
  await expect(
    page.getByRole("heading", { name: "redis-cache", level: 1 }),
  ).toBeVisible();
  await openPage(page, "Containers");
  await page.getByLabel(fieldLabel("Search containers")).fill("redis-cache");
  await expect(page.locator("tbody tr")).toHaveCount(1);

  // Pages match too.
  await search("activ");
  await expect(
    results.getByRole("option", { name: "Activity", description: "Overview" }),
  ).toBeVisible();
  await searchBox().press("Escape");

  // Containers are filtered, sorted and paged by the server.
  await page.getByLabel(fieldLabel("Search containers")).fill("");
  const pager = page.getByRole("navigation", { name: "Containers pages" });
  await expect(pager).toContainText("1–50 of 60");
  await expect(page.locator("tbody tr")).toHaveCount(50);
  await pager.getByRole("button", { name: "Next page" }).click();
  await expect(pager).toContainText("51–60 of 60");
  await expect(page.locator("tbody tr")).toHaveCount(10);
  await page.getByRole("button", { name: "CONTAINER", exact: true }).click();
  await expect(pager).toContainText("1–50 of 60");
  await expect(page.locator("tbody tr").first()).toContainText("web");
  await expect(
    page.getByRole("columnheader", { name: "CONTAINER", exact: true }),
  ).toHaveAttribute("aria-sort", "descending");
  await page.getByLabel(fieldLabel("Container state")).selectOption("exited");
  await expect(page.getByLabel(fieldLabel("Container state"))).toContainText(
    "Exited (21)",
  );
  await expect(page.locator(".table-footer")).toContainText("21 of 60");

  // Resource details: description, tags and quick links on a stack.
  await openPage(page, "Resources");
  const table = page.getByRole("table", { name: "Resources" });
  await expect(table).toContainText("Compose Stack");
  await expect(table).toContainText("Weekly capacity report");
  await table
    .getByRole("row", { name: /shop/ })
    .getByRole("button", { name: "Add details" })
    .first()
    .click();
  const editor = page.locator("dialog", { hasText: "Details · shop" });
  await editor
    .getByLabel(fieldLabel("Description"))
    .fill("Customer storefront");
  await editor.getByLabel(fieldLabel("Tags")).fill("team-a, customer");
  await editor.getByLabel("Link 1 title").fill("Runbook");
  await editor
    .getByLabel("Link 1 address")
    .fill("https://wiki.example.com/shop");
  await editor.getByRole("button", { name: "Save details" }).click();
  await expect(editor).toHaveCount(0);
  const shopRow = table.getByRole("row", { name: /shop/ });
  await expect(shopRow).toContainText("Customer storefront");
  await expect(shopRow).toContainText("team-a");
  const runbook = shopRow.getByRole("link", { name: "Runbook" });
  await expect(runbook).toHaveAttribute(
    "href",
    "https://wiki.example.com/shop",
  );
  await expect(runbook).toHaveAttribute("rel", "noopener noreferrer");
  await page.getByLabel(fieldLabel("Tag")).selectOption("customer");
  await expect(table.locator("tbody tr")).toHaveCount(1);
  await page.getByLabel(fieldLabel("Tag")).selectOption("");
  await page.getByRole("button", { name: "NAME", exact: true }).click();
  await expect(table.locator("tbody tr").first()).toContainText("shop");
  await page
    .getByLabel(fieldLabel("Resource kind"))
    .selectOption("environment");
  await expect(table.locator("tbody tr")).toHaveCount(1);
  await page.getByLabel(fieldLabel("Resource kind")).selectOption("");
  await shot("resources.png");

  // Details appear on the stack, and searching a tag finds it.
  await search("customer");
  await results.getByRole("option", { name: /shop/ }).click();
  await expect(page.locator(".editor-panel")).toContainText(
    "Customer storefront",
  );

  // Environment details on its card; its tags stay the environment's tags.
  await navigation()
    .getByRole("button", { name: /^Environments/ })
    .click();
  const card = page.locator("article", { hasText: "production" });
  await card.getByRole("button", { name: "Add details" }).first().click();
  await page
    .locator("dialog[open]")
    .getByLabel("Description")
    .fill("Main site");
  await page.locator("dialog[open]").getByLabel("Tags").fill("eu, critical");
  await page
    .locator("dialog[open]")
    .getByRole("button", { name: "Save details" })
    .click();
  await expect(card).toContainText("Main site");
  await expect(card.locator(".tags")).toContainText("critical");

  // Appearance: dark and high contrast, from Settings and the top bar.
  const background = () =>
    page.evaluate(
      () => getComputedStyle(document.documentElement).backgroundColor,
    );
  const light = await background();
  await navigation(page)
    .page()
    .getByRole("navigation", { name: "Administration" })
    .getByRole("button", { name: "Settings" })
    .click();
  await page.getByRole("radio", { name: "Dark" }).check();
  await expect(page.locator("html")).toHaveAttribute("data-theme", "dark");
  const dark = await background();
  assert.notEqual(dark, light);
  assert.ok(
    dark
      .match(/\d+/g)
      .slice(0, 3)
      .every((v) => Number(v) < 60),
    "dark background " + dark,
  );
  await page.getByRole("radio", { name: "High" }).check();
  await expect(page.locator("html")).toHaveAttribute("data-contrast", "more");
  await openPage(page, "Overview");
  await shot("overview-dark-contrast.png");
  await page.reload();
  await expect(page.locator("html")).toHaveAttribute("data-theme", "dark");
  await page.getByRole("button", { name: "Use light theme" }).click();
  await expect(page.locator("html")).toHaveAttribute("data-theme", "light");
  await expect(page.locator("html")).toHaveAttribute("data-contrast", "more");
  // Panels stay white and sidebar text stays light in high contrast.
  await page.mouse.move(0, 0);
  // Let colour transitions from the dark theme finish.
  await page.waitForTimeout(800);
  const [statusCard, sidebarText] = await page.evaluate(() => [
    getComputedStyle(document.querySelector(".rpanel")).backgroundColor,
    getComputedStyle(document.querySelector(".sidebar .brand")).color,
  ]);
  assert.equal(statusCard, "rgb(255, 255, 255)");
  assert.ok(
    sidebarText
      .match(/\d+/g)
      .slice(0, 3)
      .every((v) => Number(v) > 220),
    "sidebar text " + sidebarText,
  );
  await shot("overview-contrast.png");
  await navigation(page)
    .page()
    .getByRole("navigation", { name: "Administration" })
    .getByRole("button", { name: "Settings" })
    .click();
  await page.getByRole("radio", { name: "Standard" }).check();
  await page.getByRole("radio", { name: "System" }).first().check();

  // Viewers: environments only, no editing, containers but not services.
  const viewerContext = await browser.newContext({
    viewport: { width: 1440, height: 1000 },
    colorScheme: "dark",
  });
  const viewer = await viewerContext.newPage();
  viewer.on("pageerror", (e) => errors.push(e.message));
  await viewer.goto(base);
  await viewer.getByLabel(fieldLabel("Username")).fill("org-viewer");
  await viewer
    .getByLabel(fieldLabel("Password"))
    .fill("browser-organization-viewer-2026");
  await viewer.getByRole("button", { name: "Sign In", exact: true }).click();
  // The system dark scheme applies without a saved choice.
  await expect(viewer.locator("html")).toHaveAttribute("data-theme", "dark");
  const viewerStatus = viewer.getByRole("region", { name: "Workspace status" });
  await expect(viewerStatus).toContainText("Alerts");
  await expect(viewerStatus).not.toContainText("Executions");
  await openPage(viewer, "Resources");
  const viewerTable = viewer.getByRole("table", { name: "Resources" });
  await expect(viewerTable.locator("tbody tr")).toHaveCount(1);
  await expect(viewerTable).toContainText("Main site");
  await expect(
    viewerTable.getByRole("button", { name: /details/ }),
  ).toHaveCount(0);
  await search("redis", viewer);
  const viewerResults = viewer.getByRole("listbox", {
    name: "Search results",
  });
  await expect(
    viewerResults.getByRole("option", { name: /redis-cache/ }),
  ).toBeVisible();
  await expect(
    viewerResults.getByRole("option", { name: /cache · / }),
  ).toHaveCount(0);
  await expect(viewerResults).not.toContainText("Stack service");
  assert.equal(
    (
      await request(
        `/resources/environment/${env.id}`,
        "PUT",
        { description: "x", tags: [], links: [] },
        viewerContext,
      )
    ).status,
    403,
  );
  await viewerContext.close();

  // Mobile layout with the search in the top bar.
  await openPage(page, "Overview");
  await page.setViewportSize({ width: 390, height: 844 });
  await page.waitForFunction(
    () => document.querySelector(".sidebar").getBoundingClientRect().right <= 1,
  );
  await expect(searchTrigger()).toBeVisible();
  assert.ok(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= innerWidth + 1,
    ),
  );
  await search("shop");
  await expect(results).toBeVisible();
  assert.ok(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= innerWidth + 1,
    ),
  );
  await shot("search-mobile.png");
  assert.deepEqual(errors, []);
  console.log(
    "Resource organization browser checks passed: status summary, global search (services, containers, pages, tags), stack service search, server-paged and sorted containers, resource details with tags and quick links, the catalog's filters and sorting, environment details, dark and high-contrast themes from Settings, the top bar and the system scheme, viewer limits and the mobile layout.",
  );
} finally {
  await browser.close();
  engine.close();
  server?.kill();
}
