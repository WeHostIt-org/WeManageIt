import { chromium, expect as baseExpect } from "@playwright/test";
import assert from "node:assert/strict";
import crypto from "node:crypto";
import fs from "node:fs";
import path from "node:path";

// Docs DW3 in a browser: start a page from a template, add a live block
// for a Runbook and one for an item that does not exist, see the card and
// the same "Not Available" answer, run the Runbook from the page after
// confirming, link the page to an Inventory asset and find it on the
// asset's page, and make a Runbook from the page. Use a fresh workspace:
// set WMI_BASE_URL and WMI_SETUP_TOKEN; WMI_BROWSER_EXECUTABLE picks the
// browser, and WMI_SHOTS a folder for screenshots.
const expect = baseExpect.configure({ timeout: 15000 });
const base = process.env.WMI_BASE_URL;
const token = process.env.WMI_SETUP_TOKEN;
const shots = process.env.WMI_SHOTS;
if (!base || !token)
  throw new Error(
    "Set WMI_BASE_URL and WMI_SETUP_TOKEN for a disposable test workspace",
  );
if (shots) fs.mkdirSync(shots, { recursive: true });

const browser = await chromium.launch({
  headless: true,
  ...(process.env.WMI_BROWSER_EXECUTABLE
    ? { executablePath: process.env.WMI_BROWSER_EXECUTABLE }
    : {}),
});
const context = await browser.newContext({
  viewport: { width: 1280, height: 900 },
});
const page = await context.newPage();
const errors = [];
page.on("pageerror", (e) => errors.push(e.message));
async function request(route, method = "GET", data) {
  const r = await context.request.fetch(base + "/api" + route, {
    method,
    data,
    headers: { "X-WMI-Request": "1" },
  });
  assert.ok(r.ok(), `${method} ${route}: ${r.status()} ${await r.text()}`);
  const text = await r.text();
  return text ? JSON.parse(text) : null;
}
async function shot(name, target = page) {
  if (shots) await target.screenshot({ path: path.join(shots, name + ".png") });
}

// WMI_LOGIN_FILE keeps the administrator's sign-in for a second run
// against the same workspace (the setup token works once).
const loginFile = process.env.WMI_LOGIN_FILE;
let login = {
  username: "docs-admin",
  password: crypto.randomBytes(18).toString("base64url"),
};
const again = !!loginFile && fs.existsSync(loginFile);
if (again) login = JSON.parse(fs.readFileSync(loginFile, "utf8"));
else if (loginFile) fs.writeFileSync(loginFile, JSON.stringify(login));
const run = crypto.randomBytes(3).toString("hex");
try {
  if (!again)
    await request("/auth/setup", "POST", { setupToken: token, ...login });
  await request("/auth/login", "POST", login);

  // A published Runbook and a service in Inventory.
  const rb = await request("/runbooks", "POST", {
    name: "Restart the Shop " + run,
    description: "Restart the shop's web service.",
    draft: {
      steps: [{ id: "tell", kind: "instruction", title: "Tell the team" }],
    },
  });
  await request(`/runbooks/${rb.id}/publish`, "POST", {
    version: rb.version,
    changeNote: "First",
  });
  const asset = await request("/inventory/assets", "POST", {
    kind: "service",
    name: "Shop API " + run,
  });
  const space = await request("/docs/spaces", "POST", {
    name: "Operations " + run,
    visibility: "internal",
  });

  // A page from the Runbook template.
  await page.goto(base + "/#docs/" + space.key);
  await page.getByRole("button", { name: "New Page" }).first().click();
  await page.getByLabel(/^Title/).fill("Shop Restarts");
  await page.getByLabel("Template", { exact: true }).selectOption("runbook");
  await shot("new-page-template");
  await page.getByRole("button", { name: "Create Page" }).click();
  await page.getByRole("radio", { name: "Write" }).click();
  const area = page.getByLabel("Page Text (Markdown)");
  await expect(area).toHaveValue(/## When to Use This/);

  // Live blocks from the toolbar: the Runbook, and one that does not exist.
  await area.focus();
  await area.press("Control+End");
  await page.getByRole("button", { name: "Live Block", exact: true }).click();
  await page.getByLabel("Kind", { exact: true }).selectOption("runbook");
  await page.getByLabel("ID", { exact: true }).fill(rb.id);
  await shot("live-dialog");
  await page.getByRole("button", { name: "Add Live Block" }).click();
  await expect(area).toHaveValue(new RegExp("```live\\nrunbook " + rb.id));
  await area.press("Control+End");
  await area.pressSequentially("\n```live\nmonitor no-such-check\n```\n");
  await page.getByRole("button", { name: "Save Page" }).click();

  const card = page.locator(
    'aside[aria-label="Runbook: Restart the Shop ' + run + '"]',
  );
  await expect(card).toBeVisible();
  await expect(card.getByText("Published Version")).toBeVisible();
  const missing = page.locator('aside[aria-label="Uptime Check"]');
  await expect(missing.getByText("Not Available")).toBeVisible();
  await card.scrollIntoViewIfNeeded();
  await shot("live-cards");

  // Running asks first, names the version, and runs as the reader.
  await card.getByRole("button", { name: "Start Run" }).click();
  const confirm = page.getByRole("alertdialog");
  await expect(confirm.getByText(/runs version 1 as you/)).toBeVisible();
  await shot("live-run-confirm");
  await confirm.getByRole("button", { name: "Start Run" }).click();
  await expect(card.getByText(/^Started\./)).toBeVisible();
  await shot("live-run-started");

  // Linking the page to the service lists it on the service's page.
  await page.evaluate(() => window.scrollTo(0, 0));
  await page.getByRole("button", { name: /Actions for Shop Restarts/ }).click();
  await page.getByText("Linked Assets", { exact: true }).click();
  await page
    .getByLabel("Find an Asset", { exact: true })
    .fill("Shop API " + run);
  await page.getByRole("button", { name: "Find" }).click();
  await page.getByRole("button", { name: "Link", exact: true }).click();
  await expect(
    page.getByRole("dialog").getByRole("link", { name: "Shop API " + run }),
  ).toBeVisible();
  await shot("linked-assets");
  await page.getByRole("button", { name: "Close", exact: true }).click();
  await expect(page.locator(".docs-assets")).toContainText("Shop API " + run);

  // A Runbook from the page.
  await page.evaluate(() => window.scrollTo(0, 0));
  await page.getByRole("button", { name: /Actions for Shop Restarts/ }).click();
  await page
    .getByText("Create Runbook From This Page", { exact: true })
    .click();
  await page.getByLabel(/^Name/).fill("Shop Restarts From Docs");
  await page.getByRole("button", { name: "Create Runbook" }).click();
  await expect(page.getByRole("link", { name: "Open Runbook" })).toBeVisible();
  await shot("runbook-from-page");
  await page.getByRole("button", { name: "Close", exact: true }).click();

  // At phone width the card still reads and its button is reachable.
  const phone = await context.newPage();
  await phone.setViewportSize({ width: 390, height: 844 });
  await phone.goto(base + "/#docs/" + space.key + "/shop-restarts");
  const small = phone.locator(
    'aside[aria-label="Runbook: Restart the Shop ' + run + '"]',
  );
  await expect(small.getByRole("button", { name: "Start Run" })).toBeVisible();
  await small.scrollIntoViewIfNeeded();
  await shot("live-cards-390", phone);
  await phone.close();

  await page.goto(base + "/#inventory/asset/" + encodeURIComponent(asset.id));
  const docsPanel = page.getByRole("region", { name: "Docs Pages" });
  await expect(
    docsPanel.getByRole("link", { name: "Shop Restarts" }),
  ).toBeVisible();
  await docsPanel.scrollIntoViewIfNeeded();
  await shot("asset-docs-pages");

  assert.deepEqual(errors, []);
  console.log("docs live blocks: ok");
} finally {
  await browser.close();
}
