import { chromium, expect } from "@playwright/test";
import { spawn } from "node:child_process";
import assert from "node:assert/strict";
import { fieldLabel } from "./support.mjs";

// The inventory against the real server: Resources opens Inventory, manual
// assets and a CSV import, the asset page and its attributes, a manual
// relationship and its impact, the service map (laid out by elkjs in a
// worker) with keyboard selection and the table view, and Hardware.
// Without engines, the assets are manual ones.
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
      60000,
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
      path: `${dir}/inventory-${name}.png`,
      fullPage: true,
    });
}
async function call(method, path, data) {
  const res = await page.request.fetch(base + "/api" + path, {
    method,
    data,
    headers: { "X-WMI-Request": "1" },
  });
  assert.ok(res.ok(), `${method} ${path}: ${res.status()} ${await res.text()}`);
  return res.json();
}
try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel(fieldLabel("Username")).fill("inventory-admin");
  await page
    .getByLabel(fieldLabel("Password"))
    .fill("browser-inventory-password-2026");
  await page.getByRole("button", { name: "Create workspace" }).first().click();
  await page.waitForURL(/#Overview|\/$/);
  // The session cookie is set once setup finishes.
  await expect
    .poll(async () => (await page.request.get(base + "/api/me")).status(), {
      timeout: 30000,
    })
    .toBe(200);

  const shop = await call("POST", "/inventory/assets", {
    kind: "service",
    name: "Shop",
    attributes: { criticality: 1, tags: ["app:shop"], links: [] },
  });
  const payments = await call("POST", "/inventory/assets", {
    kind: "external",
    name: "Payments gateway",
    attributes: { tags: [], links: [] },
  });
  await call("POST", "/inventory/edges", {
    from: shop.id,
    to: payments.id,
    type: "depends-on",
    reason: "Checkout calls the gateway",
  });
  const imported = await call("POST", "/inventory/import", {
    csv: "name,kind,manufacturer,model,serial,assetTag,warrantyEnd,site,rack\nCore switch,hardware,Ubiquiti,USW-24,F09F1,SW-1,2026-12-01,ams1,A1\n",
  });
  assert.equal(imported.created, 1);

  // Resources was replaced by Inventory.
  await page.goto(base + "/#Resources");
  await expect(page.getByRole("heading", { name: "Inventory" })).toBeVisible();
  const table = page.getByRole("table", { name: "Inventory" });
  await expect(table.getByRole("link", { name: "Shop" })).toBeVisible();
  await expect(
    table.getByRole("row", { name: /Shop/ }).getByText("1 · Critical"),
  ).toBeVisible();
  // The external gateway is critical through the service that depends on it.
  await expect(
    table
      .getByRole("row", { name: /Payments gateway/ })
      .getByText("1 · Critical"),
  ).toBeVisible();
  await shot("list");

  // The asset page and its attributes.
  await table.getByRole("link", { name: "Payments gateway" }).click();
  await expect(
    page.getByRole("heading", { name: "Payments gateway" }),
  ).toBeVisible();
  await expect(
    page.getByText("Effective criticality comes from"),
  ).toBeVisible();
  await page.getByRole("tab", { name: "Attributes" }).click();
  await page.getByLabel("Stage").selectOption("production");
  await page.getByLabel("Notes").fill("Contract renews in March");
  await page.getByRole("button", { name: "Save" }).click();
  await expect(page.getByText("Saved.")).toBeVisible();
  await page.getByRole("tab", { name: "Timeline" }).click();
  await expect(page.getByText("attributes").first()).toBeVisible();
  await page.getByRole("tab", { name: "Impact" }).click();
  await expect(page.getByRole("region", { name: "Impact" })).toBeVisible();
  await shot("asset");

  // Impact by API: the service depending on the gateway is at risk.
  const impact = await call("POST", "/inventory/impact", {
    targets: [payments.id],
    operation: "down",
  });
  assert.ok(
    impact.atRisk.some((i) => i.id === shop.id),
    JSON.stringify(impact),
  );

  // The service map, focused on the service: two nodes and the edge.
  await page.goto(base + "/#inventory/map?focus=" + shop.id);
  await expect(
    page.getByRole("heading", { name: "Service map" }),
  ).toBeVisible();
  const map = page.getByRole("group", { name: "Service map" });
  await expect(map.locator("g.gv-node")).toHaveCount(2, { timeout: 20000 });
  await expect(map.locator("g.gv-edge")).toHaveCount(1);
  // Keyboard: focus a node and select it.
  await map.locator("g.gv-node").first().focus();
  await page.keyboard.press("Enter");
  await expect(
    page.getByRole("complementary", { name: "Selected asset" }),
  ).toBeVisible();
  await shot("map");
  await page.getByLabel("Table").check();
  await expect(
    page.getByRole("table", { name: "Service map relationships" }),
  ).toContainText("depends on Payments gateway");

  // Hardware lists the imported switch, warranty first.
  await page.goto(base + "/#Hardware");
  await expect(
    page.getByRole("table", { name: "Hardware" }).getByText("Core switch"),
  ).toBeVisible();
  await expect(page.getByRole("table", { name: "Hardware" })).toContainText(
    "USW-24",
  );
  await shot("hardware");

  // Settings follow the decisions: DNS enrichment on, policy off.
  const settings = await call("GET", "/inventory/settings");
  assert.equal(settings.dnsEnrichment, true);
  assert.equal(settings.impactPolicy.typedConfirmation, 0);

  assert.deepEqual(errors, []);
  console.log("inventory browser test passed");
} finally {
  await browser.close();
  server?.kill();
}
