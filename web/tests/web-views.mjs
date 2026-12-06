import { chromium, expect } from "@playwright/test";
import { spawn } from "node:child_process";
import { createServer } from "node:http";
import assert from "node:assert/strict";
import { fieldLabel } from "./support.mjs";

// Web views against the real server: the first-run board, the quick-add
// picker with a container's web interface and a pasted address, framing
// refused with its fallback card and "Try embedding anyway", sandboxing,
// keyboard reordering and resizing that persist, the tabs layout, the embed
// policy page and the phone layout. Docker servers are Playwright fixtures
// (the discovery response), and so is Core's page check for the refusing
// page, because Core never fetches loopback addresses; the pages themselves
// are served locally and framed by the browser.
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

// The pages to embed: one that allows framing and one that refuses it.
const pages = createServer((req, res) => {
  if (req.url === "/deny") {
    res.writeHead(200, {
      "Content-Type": "text/html",
      "X-Frame-Options": "DENY",
    });
    res.end("<title>Router</title><h1>Router admin</h1>");
    return;
  }
  res.writeHead(200, { "Content-Type": "text/html" });
  res.end("<title>Status</title><h1>All systems normal</h1>");
});
await new Promise((resolve) => pages.listen(0, "127.0.0.1", resolve));
// The pages share WeManageIt's host name (localhost or 127.0.0.1), so they
// count as its own host.
const pagesHost = new URL(base).hostname;
const pagesBase = `http://${pagesHost}:${pages.address().port}`;

const env = {
  id: "5f0c2c1e-8f3a-4c55-9d7e-0a1b2c3d4e5f",
  name: "nas-01",
  endpoint: "https://nas.lan:2376",
  tags: [],
  hasTLS: true,
  kind: "docker",
  security: {},
};
const discovery = {
  environmentId: env.id,
  environment: env.name,
  address: pagesHost,
  addressSource: "saved",
  notes: [],
  states: {
    status: { state: "running", health: "healthy" },
    agent: { state: "running", health: "" },
  },
  apps: [
    // As released servers sent it: a container whose web port waits for
    // the server's address had "urls": null, which blanked the app.
    {
      container: "agent",
      containerId: "b".repeat(64),
      name: "Agent app",
      image: "nginx:1.29",
      state: "running",
      status: "Up 1 hour",
      health: "",
      project: "",
      service: "",
      urls: null,
      unaddressed: [8080],
    },
    {
      container: "status",
      containerId: "a".repeat(64),
      name: "Status page",
      image: "louislam/uptime-kuma:2",
      state: "running",
      status: "Up 2 hours (healthy)",
      health: "healthy",
      project: "monitoring",
      service: "status",
      unaddressed: [],
      urls: [
        {
          url: pagesBase + "/",
          source: "port",
          detail: "Port " + pages.address().port,
          likely: true,
          allowed: true,
        },
      ],
    },
  ],
};

const browser = await chromium.launch({
  headless: true,
  ...(process.env.WMI_BROWSER_EXECUTABLE
    ? { executablePath: process.env.WMI_BROWSER_EXECUTABLE }
    : {}),
});
const page = await browser.newPage({ viewport: { width: 1440, height: 1000 } });
const errors = [];
page.on("pageerror", (e) => errors.push(e.message));
async function shot(name) {
  const dir = process.env.WMI_SCREENSHOT_DIR;
  if (dir)
    await page.screenshot({
      path: `${dir}/web-views-${name}.png`,
      fullPage: true,
    });
}
const tile = (name) => page.locator(".wv-tile", { hasText: name });
const boardItems = async () => {
  const res = await page.request.get(base + "/api/web-views/boards");
  assert.ok(res.ok(), res.status() + " " + (await res.text()));
  return (await res.json())[0].items;
};
try {
  await page.route("**/api/environments", (route) =>
    route.request().method() === "GET"
      ? route.fulfill({ json: [env] })
      : route.continue(),
  );
  await page.route(`**/api/environments/${env.id}/web-apps`, (route) =>
    route.fulfill({ json: discovery }),
  );
  await page.route(`**/api/environments/${env.id}/*`, (route) =>
    route.request().url().endsWith("/web-apps")
      ? route.fallback()
      : route.fulfill({ status: 502, json: { error: "Fixture server" } }),
  );
  await page.route("**/api/web-views/probe", async (route) => {
    const { url } = route.request().postDataJSON();
    if (url.endsWith("/deny"))
      return route.fulfill({
        json: {
          reachable: true,
          status: 200,
          finalUrl: url,
          title: "Router",
          icon: "",
          framing: "refused",
          reason: "It sends X-Frame-Options: DENY",
        },
      });
    return route.continue();
  });

  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel(fieldLabel("Username")).fill("views-admin");
  await page
    .getByLabel(fieldLabel("Password"))
    .fill("browser-views-password-2026");
  await page.getByRole("button", { name: "Create workspace" }).first().click();
  await page.waitForURL(/#Overview|\/$/);
  await page.goto(base + "/#Boards");

  // First run: a board from a suggestion found on the servers.
  await expect(
    page.getByRole("heading", { name: "Your web apps, beside your Servers" }),
  ).toBeVisible();
  await shot("welcome");
  await page.getByRole("button", { name: /^Status page/ }).click();
  await expect(page.getByRole("heading", { name: "My board" })).toBeVisible();
  await expect(tile("Status page")).toBeVisible();
  await expect(tile("Status page").getByText("Healthy")).toBeVisible();
  const frame = tile("Status page").locator("iframe");
  await expect(frame).toHaveAttribute("src", pagesBase + "/");
  await expect(frame).toHaveAttribute("referrerpolicy", "no-referrer");
  // Pages on WeManageIt's own host run isolated, whatever their port.
  await expect(frame).toHaveAttribute("sandbox", "allow-scripts allow-forms");
  assert.equal((await boardItems())[0].sandbox, "isolated");
  await expect(
    page.frameLocator(".wv-tile iframe").getByText("All systems normal"),
  ).toBeVisible();

  // The picker: search a container, then paste an address that refuses
  // framing.
  await page.getByRole("button", { name: "Add page" }).first().click();
  const picker = page.getByRole("dialog", { name: "Add a page to My board" });
  await picker
    .getByLabel("Search containers, or paste an address")
    .fill("kuma");
  await expect(picker.getByText("Status page")).toBeVisible();
  await picker.getByLabel("Search containers, or paste an address").fill("");
  await expect(picker.getByText("Agent app")).toBeVisible();
  await expect(
    picker.getByText("Ports 8080 need the server's address"),
  ).toBeVisible();
  await picker
    .getByLabel("Search containers, or paste an address")
    .fill("kuma");
  await expect(
    picker.getByRole("button", { name: /already on My board/ }),
  ).toBeVisible();
  await picker
    .getByLabel("Search containers, or paste an address")
    .fill(`${pagesHost}:${pages.address().port}/deny`);
  await picker.getByRole("button", { name: "Add this page" }).first().click();
  await expect(picker.getByRole("status")).toHaveText("1 added to My board");
  await shot("picker");
  await picker.getByRole("button", { name: "Done" }).click();
  const router = tile("Router");
  await expect(
    router.getByText(
      `${pagesHost}:${pages.address().port} does not allow embedding`,
    ),
  ).toBeVisible();
  await expect(
    router.getByText("It sends X-Frame-Options: DENY"),
  ).toBeVisible();
  const open = router.getByRole("link", { name: "Open in a new tab" });
  await expect(open).toHaveAttribute("target", "_blank");
  await expect(open).toHaveAttribute("rel", "noopener noreferrer");
  await shot("refused");
  await router.getByRole("button", { name: "Try embedding anyway" }).click();
  await expect(router.locator("iframe")).toHaveAttribute(
    "src",
    pagesBase + "/deny",
  );

  // Keyboard alternatives to dragging persist: move the router first and
  // widen it.
  await router.getByRole("button", { name: /^Move Router/ }).focus();
  await page.keyboard.press("ArrowLeft");
  await expect
    .poll(async () => (await boardItems()).map((i) => i.title).join(","))
    .toBe("Router,Status page");
  await page.getByRole("button", { name: /^Resize Router/ }).focus();
  await page.keyboard.press("ArrowRight");
  await expect.poll(async () => (await boardItems())[0].w).toBe(7);
  await page.reload();
  await expect(tile("Router")).toHaveCSS("grid-column-start", "span 7");

  // Tabs: one page at a time, arrow keys between them.
  await page.getByRole("button", { name: "Tabs" }).click();
  const tabs = page.getByRole("tablist", { name: "Pages on My board" });
  await expect(tabs.getByRole("tab")).toHaveCount(2);
  await tabs.getByRole("tab", { name: "Router" }).focus();
  await page.keyboard.press("ArrowRight");
  await expect(tabs.getByRole("tab", { name: "Status page" })).toHaveAttribute(
    "aria-selected",
    "true",
  );
  await shot("tabs");

  // A page that cannot be drawn shows an error in its own tile, with
  // Retry; the board, its other pages and the app stay.
  await page.route("**/api/web-views/boards", async (route) => {
    if (route.request().method() !== "GET") return route.continue();
    const res = await route.fetch();
    const boards = await res.json();
    boards[0].items[0].blocked = { unexpected: "shape" };
    return route.fulfill({ response: res, json: boards });
  });
  await page.goto(base + "/#Boards");
  await page.reload();
  await page.getByRole("button", { name: "Grid" }).click();
  const broken = page
    .getByRole("alert")
    .filter({ hasText: "could not be shown" });
  await expect(broken).toBeVisible();
  await expect(broken.getByRole("button", { name: "Retry" })).toBeVisible();
  await expect(tile("Status page")).toBeVisible();
  await expect(
    page.getByRole("navigation", { name: "Main navigation" }),
  ).toBeVisible();
  await shot("tile-error");
  await page.unroute("**/api/web-views/boards");

  // The embed policy.
  await page.goto(base + "/#Embed%20policy");
  await page.getByLabel("Who may embed any address").selectOption("admin");
  await page.getByLabel("Allowed hosts").fill("*.example.com");
  await page.getByRole("button", { name: "Save policy" }).click();
  await expect(
    page.getByRole("status").filter({ hasText: "Saved" }),
  ).toBeVisible();
  const policy = await (
    await page.request.get(base + "/api/web-views/settings")
  ).json();
  assert.equal(policy.anyUrlRole, "admin");
  assert.deepEqual(policy.allowedHosts, ["*.example.com"]);

  // The phone layout stacks tiles without sideways scrolling.
  await page.goto(base + "/#Boards");
  await page.getByRole("button", { name: "Grid" }).click();
  await page.setViewportSize({ width: 390, height: 844 });
  await page.reload();
  await expect(tile("Status page")).toBeVisible();
  await shot("phone");
  assert.ok(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= window.innerWidth + 1,
    ),
    "Web views overflow on mobile: " +
      (await page.evaluate(() =>
        [...document.querySelectorAll("main *")]
          .filter(
            (e) => e.getBoundingClientRect().right > window.innerWidth + 1,
          )
          .slice(0, 6)
          .map(
            (e) =>
              `${e.tagName}.${e.className} ${Math.round(e.getBoundingClientRect().right)}`,
          )
          .join(", "),
      )),
  );
  assert.deepEqual(errors, []);
  console.log(
    "Web views browser checks passed: first-run board from a discovered app beside one whose port waits for an address (urls null), picker search and pasted address, refused framing with its fallback and override, sandbox attributes, keyboard reorder and resize persisted, tabs layout, a broken page contained to its tile with Retry, embed policy, mobile layout.",
  );
} finally {
  await browser.close();
  pages.close();
  server?.kill();
}
