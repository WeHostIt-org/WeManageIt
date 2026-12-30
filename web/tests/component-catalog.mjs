import { chromium, expect } from "@playwright/test";
import assert from "node:assert/strict";
import path from "node:path";
import { createWorkspace, fieldLabel, openPage } from "./support.mjs";

// The Component Catalog against the real server: a script is shared, sent
// back, shared again and approved, and another workspace adds it and gets
// its next version; a community component and a connection type are added;
// and an administrator sees the sources.
const base = process.env.WMI_BASE_URL;
if (!base) throw new Error("Set WMI_BASE_URL for a disposable test workspace");
const token = process.env.WMI_SETUP_TOKEN;
if (!token) throw new Error("Set WMI_SETUP_TOKEN");
const browser = await chromium.launch({
  executablePath: process.env.CHROMIUM_PATH,
});
const page = await browser.newPage({ viewport: { width: 1440, height: 900 } });
page.setDefaultTimeout(15000);
const errors = [];
page.on("pageerror", (e) => errors.push(e.message));
const shot = (name) =>
  process.env.WMI_SCREENSHOT_DIR &&
  page.screenshot({
    path: path.join(process.env.WMI_SCREENSHOT_DIR, `components-${name}.png`),
    fullPage: true,
  });
async function call(url, data, method = "POST") {
  const res = await page.request.fetch(base + url, {
    method,
    headers: { "X-WMI-Request": "1" },
    data,
  });
  assert.ok(res.ok(), url + ": " + (await res.text()));
  return res.json();
}
const card = (name) =>
  page
    .getByRole("listitem")
    .filter({ has: page.getByRole("heading", { name }) });
const code = (limit) =>
  `export async function main(order: string, limit = ${limit}) {\n  return order + " up to " + limit;\n}\n`;
try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel(fieldLabel("Username")).fill("ada");
  await page.getByLabel(fieldLabel("Password")).fill("browser-components-2026");
  await createWorkspace(page);
  const shop = (await call("/api/workspaces", undefined, "GET"))[0].id;
  const script = {
    workspaceId: shop,
    name: "refund",
    description: "",
    runtime: "deno",
    script: code(100),
    arguments: {},
    settings: {},
  };
  const saved = await call("/api/actions", script);

  // The community is shown while nothing was approved here.
  await openPage(page, "Component Catalog");
  await expect(
    page.getByRole("heading", { name: "Component Catalog", level: 1 }),
  ).toBeVisible();
  await expect(card("Load a CSV File Into a Data Table")).toBeVisible();
  await shot("community");
  await page.getByLabel("Kind", { exact: true }).selectOption("resource_type");
  await page.getByLabel("Search components").fill("influx");
  await expect(page.locator(".cc-card")).toHaveCount(1);
  await page.getByRole("button", { name: "Add InfluxDB" }).click();
  let dialog = page.getByRole("dialog", { name: "InfluxDB" });
  await expect(dialog.getByText("Secret Token")).toBeVisible();
  await dialog.getByRole("button", { name: "Add to Workspace" }).click();
  await expect(
    page.getByText("InfluxDB is in this workspace now."),
  ).toBeVisible();
  await expect(card("InfluxDB").getByText("Added")).toBeVisible();
  await page.getByLabel("Kind", { exact: true }).selectOption("");
  await page.getByLabel("Search components").fill("");

  // A script is shared, sent back, and shared again.
  const share = async (what) => {
    await page.getByRole("button", { name: "Share a Component" }).click();
    dialog = page.getByRole("dialog", { name: "Share a Component" });
    await dialog
      .getByLabel(fieldLabel("Component"))
      .selectOption({ label: "refund" });
    await dialog
      .getByLabel(fieldLabel("Name in the Catalog"))
      .fill("Refund an Order");
    await dialog.getByLabel(fieldLabel("What It Does")).fill(what);
    await dialog
      .getByLabel(fieldLabel("What to Set After Adding"))
      .fill("The most a refund may be");
    await dialog.getByRole("button", { name: "Share for Review" }).click();
  };
  await share("Refunds an order up to a limit.");
  await expect(
    page.getByText("Version 1 of Refund an Order waits for a review."),
  ).toBeVisible();
  await page.getByRole("button", { name: "Review Refund an Order" }).click();
  let panel = page.getByRole("region", { name: "Review Refund an Order" });
  await expect(panel.getByText("Version 1, the first one")).toBeVisible();
  await expect(panel.getByText("The most a refund may be")).toBeVisible();
  await expect(panel.getByRole("button", { name: "Send Back" })).toBeDisabled();
  await panel.getByLabel("Note to ada").fill("Lower the limit");
  await panel.getByRole("button", { name: "Send Back" }).click();
  await expect(page.getByText("was sent back to ada.")).toBeVisible();
  await expect(page.getByRole("cell", { name: "Sent Back" })).toBeVisible();
  await page.getByRole("button", { name: "View Refund an Order" }).click();
  await expect(panel.getByText("Lower the limit")).toBeVisible();
  let version = saved.version;
  const edit = async (limit) => {
    await call(
      "/api/actions/" + saved.id,
      { ...script, script: code(limit), version },
      "PUT",
    );
    version++;
  };
  const approve = async () => {
    await page.getByRole("button", { name: "Review Refund an Order" }).click();
    await panel.getByRole("button", { name: "Approve" }).click();
    await expect(page.getByText("Every workspace can add it.")).toBeVisible();
  };
  await edit(50);
  await share("Refunds an order up to a limit.");
  await approve();
  await expect(page.getByText("Nothing Is Waiting")).toBeVisible();

  // Another workspace adds it, and then its next version.
  const finance = (await call("/api/workspaces", { name: "Finance" })).id;
  await edit(25);
  await share("Refunds an order up to a limit.");
  await page.getByRole("button", { name: "Review Refund an Order" }).click();
  await expect(
    panel.getByText("Version 3, compared with the approved version 2"),
  ).toBeVisible();
  await expect(
    panel.getByTestId("action-diff").getByText("25").first(),
  ).toBeVisible();
  await shot("review");
  const catalog = `/api/workspaces/${finance}/components`;
  const id = (await call(catalog, undefined, "GET")).approved[0].id;
  const copy = await call(`${catalog}/${id}/add`, { version: "2" });
  await panel.getByRole("button", { name: "Approve" }).click();
  await expect(page.getByText("Every workspace can add it.")).toBeVisible();
  const own = await call("/api/actions/" + copy.itemId, undefined, "GET");
  await call(
    "/api/actions/" + copy.itemId,
    {
      name: own.name,
      version: own.version,
      script: own.script + "// ours\n",
      arguments: {},
    },
    "PUT",
  );
  await page.evaluate((w) => {
    for (const key of Object.keys(localStorage))
      if (key.startsWith("wmi.automationWorkspace."))
        localStorage.setItem(key, w);
  }, finance);
  await page.reload();
  await page.getByRole("tab", { name: /Approved Here/ }).click();
  await shot("approved");
  await page.getByRole("button", { name: "Update Refund an Order" }).click();
  dialog = page.getByRole("dialog", { name: "Refund an Order" });
  await expect(dialog.getByText("This workspace has version 2.")).toBeVisible();
  const update = dialog.getByRole("button", { name: "Update to 3" });
  await expect(update).toBeDisabled();
  await dialog.getByLabel(/Replace the changes/).check();
  await shot("update");
  await update.click();
  await expect(page.getByText("Refund an Order was updated.")).toBeVisible();
  assert.equal(
    (await call("/api/actions/" + copy.itemId, undefined, "GET")).script,
    code(25),
  );

  // Administrators see where community components come from.
  await page.getByRole("tab", { name: /Community/ }).click();
  await page.getByRole("button", { name: "Manage Sources" }).click();
  dialog = page.getByRole("dialog", { name: "Community Sources" });
  await expect(dialog.getByText("Comes With WeManageIt")).toBeVisible();
  await dialog.getByLabel(fieldLabel("Name")).fill("Inside");
  await dialog
    .getByLabel(fieldLabel("Index Address"))
    .fill("https://127.0.0.1:9/index.json");
  await dialog.getByRole("button", { name: "Add Source" }).click();
  await expect(dialog.getByText(/must be public/)).toBeVisible();
  await shot("sources");
  await dialog
    .getByRole("button", { name: "Close", exact: true })
    .last()
    .click();

  // On a phone nothing runs off the page.
  await page.setViewportSize({ width: 390, height: 844 });
  for (const tab of [/Community/, /Approved Here/, /Waiting/]) {
    await page.getByRole("tab", { name: tab }).click();
    assert.equal(
      await page.evaluate(
        () =>
          document.documentElement.scrollWidth -
          document.documentElement.clientWidth,
      ),
      0,
    );
  }
  await page.getByRole("tab", { name: /Community/ }).click();
  await shot("phone");
  assert.deepEqual(errors, []);
  console.log("Component Catalog browser test passed");
} catch (e) {
  if (process.env.WMI_FAILURE_SCREENSHOT)
    await page.screenshot({ path: process.env.WMI_FAILURE_SCREENSHOT });
  throw e;
} finally {
  await browser.close();
}
