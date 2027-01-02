import { chromium, expect as baseExpect } from "@playwright/test";
import assert from "node:assert/strict";
import crypto from "node:crypto";
import fs from "node:fs";
import path from "node:path";

// Find Duplicates in a browser: issues imported twice, the same titles, and
// cleaning them up, undoing it and saying that two are not duplicates; then
// the choice a second import of the same source gives, and a phone. Use a
// fresh workspace: set WMI_BASE_URL and WMI_SETUP_TOKEN;
// WMI_BROWSER_EXECUTABLE picks the browser and WMI_SHOTS names a folder for
// screenshots, light and dark.
const expect = baseExpect.configure({ timeout: 15000 });
const base = process.env.WMI_BASE_URL;
const token = process.env.WMI_SETUP_TOKEN;
if (!base || !token)
  throw new Error(
    "Set WMI_BASE_URL and WMI_SETUP_TOKEN for a disposable test workspace",
  );
const shots = process.env.WMI_SHOTS;
if (shots) fs.mkdirSync(shots, { recursive: true });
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
async function shot(name) {
  if (!shots) return;
  for (const colorScheme of ["light", "dark"]) {
    await page.emulateMedia({ colorScheme });
    await page.waitForTimeout(350);
    await page.screenshot({
      path: path.join(shots, `${name}-${colorScheme}.png`),
    });
  }
  await page.emulateMedia({ colorScheme: "light" });
}
const login = {
  username: "work-admin",
  password: crypto.randomBytes(18).toString("base64url"),
};
try {
  await request("/auth/setup", "POST", { setupToken: token, ...login });
  await request("/auth/login", "POST", login);
  for (const [key, name] of [
    ["SHOP", "Web Shop"],
    ["PAY", "Payments"],
  ])
    await request("/work/projects", "POST", {
      key,
      name,
      template: "software",
    });
  const types = await request("/work/issue-types");
  const typeId = types.find((t) => t.name === "Task").id;
  const add = (projectId, summary) =>
    request("/work/issues", "POST", { projectId, typeId, summary });
  await add("SHOP", "Renew the certificate");
  await add("SHOP", "Renew the certificate");
  await add("SHOP", "Order new chairs for the office in Toronto");
  await add("PAY", "Order new chairs for our office in Toronto");

  // The same file imported twice, the second time again on purpose.
  const csv = Buffer.from(
    "Summary,Issue key,Issue Type,Status,Status Category,Reporter,Comment\n" +
      'Checkout fails,OLD-1,Task,To Do,To Do,someone,"2025-01-03 09:00;someone;Old note"\n' +
      'Search is slow,OLD-2,Task,To Do,To Do,someone,"2025-01-04 09:00;someone;Since May"\n',
  );
  async function read() {
    await page.goto(base + "/#Work%20settings?section=imports");
    await page.reload();
    await page.getByRole("button", { name: "New Import" }).click();
    const dialog = page.getByRole("dialog");
    await dialog.getByLabel(/^From/).selectOption("jira_csv");
    await dialog.getByLabel(/^Into Project/).selectOption("SHOP");
    await dialog
      .getByLabel(/^Export File/)
      .setInputFiles({ name: "jira.csv", mimeType: "text/csv", buffer: csv });
    await dialog.getByRole("button", { name: "Read the Source" }).click();
    await page.getByRole("button", { name: "Check Import" }).click();
    await expect(page.getByText(/Nothing was created/)).toBeVisible();
  }
  async function run() {
    await page.getByRole("button", { name: "Review Import" }).click();
    await page
      .getByRole("dialog")
      .getByRole("button", { name: "Run Import" })
      .click();
    await expect(page.getByText(/Old issue addresses/)).toBeVisible({
      timeout: 20000,
    });
  }
  const issues = async () =>
    (await request("/work/search?wql=" + encodeURIComponent("project = SHOP")))
      .total;
  await read();
  await expect(page.getByText(/already in Work/)).toHaveCount(0);
  await run();
  assert.equal(await issues(), 5);
  // Skipping is the choice from the start, and makes nothing new.
  await read();
  await expect(
    page.getByText("2 of these issues are already in Work."),
  ).toBeVisible();
  await expect(page.getByLabel(/^Skip Them/)).toBeChecked();
  await shot("import");
  await run();
  assert.equal(await issues(), 5, "a second import makes no second copies");
  await read();
  await page.getByLabel(/^Import Them Again/).check();
  await page.getByRole("button", { name: "Check Import" }).click();
  await expect(page.getByLabel(/^Import Them Again/)).toBeChecked();
  await run();
  assert.equal(await issues(), 7, "importing again makes them again");

  await page.goto(base + "/#Work%20filters");
  await page.getByRole("link", { name: "Find Duplicates" }).click();
  await expect(
    page.getByRole("heading", { name: "Find Duplicates" }),
  ).toBeVisible();
  const group = (name) => page.getByRole("region", { name, exact: true });
  const tick = (name) =>
    group(name).getByRole("checkbox", { name: /^Clean up the copies/ });
  await expect(group("Checkout fails")).toContainText("OLD-1");
  await expect(tick("Checkout fails")).toBeChecked();
  await expect(tick("Search is slow")).toBeChecked();
  await expect(tick("Renew the certificate")).not.toBeChecked();
  await expect(page.getByText("2 groups ticked, 2 extra copies")).toBeVisible();
  await shot("list");

  // Filtering by kind and by project.
  await page.getByRole("radio", { name: /^Similar Text/ }).check();
  await expect(page.locator(".work-dup")).toHaveCount(1);
  await page.getByRole("radio", { name: /^All/ }).check();
  await page.getByLabel("Project", { exact: true }).selectOption("PAY");
  await expect(page.locator(".work-dup")).toHaveCount(1);
  await page.getByLabel("Project", { exact: true }).selectOption("");
  await expect(page.locator(".work-dup")).toHaveCount(4);

  // The other copy is kept, and the extra ones go to the trash and return.
  await group("Checkout fails").getByRole("radio").nth(1).check();
  const keptKey = await group("Checkout fails")
    .locator(".is-kept .work-key")
    .innerText();
  await page.getByRole("button", { name: "Clean Up Ticked" }).click();
  const dialog = page.getByRole("dialog", { name: /^Clean Up 2 Extra Copies/ });
  await expect(dialog.getByLabel(/^Move to Trash/)).toBeChecked();
  await dialog.getByText("Show the 2 Issues").click();
  await expect(dialog.getByText(new RegExp("into " + keptKey))).toBeVisible();
  await shot("dialog");
  await dialog.getByRole("button", { name: "Move to Trash" }).click();
  await expect(
    page.getByText("2 extra copies moved to the trash."),
  ).toBeVisible();
  await expect(group("Checkout fails")).toHaveCount(0);
  assert.equal(await issues(), 5);
  await shot("done");
  await page.getByRole("button", { name: "Undo", exact: true }).click();
  await expect(group("Checkout fails")).toBeVisible();
  assert.equal(await issues(), 7);

  // Closing as a duplicate, one group of the same title.
  await tick("Checkout fails").uncheck();
  await tick("Search is slow").uncheck();
  await tick("Renew the certificate").check();
  await page.getByRole("button", { name: "Clean Up Ticked" }).click();
  const one = page.getByRole("dialog", { name: /^Clean Up 1 Extra Copy/ });
  await one.getByLabel(/^Close as Duplicate/).check();
  await one.getByRole("button", { name: "Close as Duplicate" }).click();
  await expect(
    page.getByText("1 extra copy closed as duplicate."),
  ).toBeVisible();
  await expect(group("Renew the certificate")).toHaveCount(0);
  assert.equal((await request("/work/issues/SHOP-2")).resolution, "duplicate");

  // Saying that two are not duplicates, and taking it back.
  const chairs = page
    .locator(".work-dup")
    .filter({ hasText: "Order new chairs" });
  await chairs.getByRole("button", { name: "Not Duplicates" }).click();
  await expect(chairs).toHaveCount(0);
  await page.getByRole("button", { name: "Undo", exact: true }).click();
  await expect(chairs).toHaveCount(1);

  await page.setViewportSize({ width: 390, height: 844 });
  await shot("phone");
  const wide = await page.evaluate(
    () => document.documentElement.scrollWidth - window.innerWidth,
  );
  assert.ok(wide <= 1, `the phone page scrolls sideways by ${wide}px`);
  assert.deepEqual(errors, []);
  console.log("Finding and cleaning up duplicates works");
} catch (e) {
  if (shots) await page.screenshot({ path: path.join(shots, "failure.png") });
  throw e;
} finally {
  await browser.close();
}
