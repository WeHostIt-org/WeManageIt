import { chromium, expect as baseExpect } from "@playwright/test";
import assert from "node:assert/strict";
import crypto from "node:crypto";
import fs from "node:fs";
import path from "node:path";

// What a project owns: a status, a field and a workflow its administrator, who
// administers nothing else, makes, publishes and uses for an issue, with a
// calculated field. Runs
// after work-layout.mjs on the same disposable workspace, against the built
// web app: set WMI_BASE_URL and WMI_TEST_PASSWORD_FILE;
// WMI_BROWSER_EXECUTABLE picks the browser and WMI_SHOTS names a folder for
// a screenshot of a failure.
const expect = baseExpect.configure({ timeout: 20000 });
const base = process.env.WMI_BASE_URL;
const passwordFile = process.env.WMI_TEST_PASSWORD_FILE;
if (!base || !passwordFile || !fs.existsSync(passwordFile))
  throw new Error(
    "Run work-layout.mjs first, with WMI_BASE_URL and WMI_TEST_PASSWORD_FILE",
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

async function request(route, method = "GET", data, as = context) {
  const r = await as.request.fetch(base + "/api" + route, {
    method,
    data,
    headers: { "X-WMI-Request": "1" },
  });
  assert.ok(r.ok(), `${method} ${route}: ${r.status()} ${await r.text()}`);
  const text = await r.text();

  return text ? JSON.parse(text) : null;
}
try {
  await request("/auth/login", "POST", {
    username: "work-admin",
    password: fs.readFileSync(passwordFile, "utf8").trim(),
  });
  const id = Array.from(crypto.randomBytes(3), (b) =>
    String.fromCharCode(65 + (b % 26)),
  ).join("");
  const key = "OW" + id,
    name = "owner-" + id.toLowerCase();
  const password = crypto.randomBytes(18).toString("base64url");
  const made = await request("/users", "POST", {
    username: name,
    password,
    role: "viewer",
  });
  await request("/work/projects", "POST", {
    key,
    name: "Kitchen " + key,
    template: "kanban",
    leadId: made.id,
  });
  const typeId = (await request("/work/issue-types")).find(
    (t) => t.name === "Task",
  ).id;
  await request("/auth/logout", "POST");
  await request("/auth/login", "POST", { username: name, password });

  // A status and a field for this project alone.
  await page.goto(`${base}/#work-project/${key}/settings/statuses`);
  await expect(page.getByText("It uses shared statuses only.")).toBeVisible();
  await page.getByRole("button", { name: "Add Status" }).click();
  let dialog = page.getByRole("dialog", { name: "Add Status" });
  await dialog.getByLabel("Name").fill("Tasting");
  await dialog.getByRole("button", { name: "Save Status" }).click();
  await expect(
    page.getByRole("listitem").filter({ hasText: "Tasting" }),
  ).toBeVisible();
  await page.goto(`${base}/#work-project/${key}/settings/fields`);
  await page.getByRole("button", { name: "Add Field" }).click();
  dialog = page.getByRole("dialog", { name: "Add Field" });
  await expect(dialog.getByText("Projects", { exact: true })).toHaveCount(0);
  await dialog.getByLabel("Name").fill("Spice");
  await dialog.getByLabel("Type", { exact: true }).selectOption("number");
  await dialog.getByRole("button", { name: "Save Field" }).click();
  await expect(
    page.getByRole("row").filter({ hasText: "Spice" }),
  ).toBeVisible();

  // A calculated field reads it.
  await page.getByRole("button", { name: "Add Field" }).click();
  dialog = page.getByRole("dialog", { name: "Add Field" });
  await dialog.getByLabel("Name").fill("Heat");
  await dialog.getByLabel("Type", { exact: true }).selectOption("calculated");
  await expect(dialog.getByLabel("Who May Change It")).toHaveCount(0);
  await dialog.getByLabel("Insert a Field").selectOption("Spice");
  await dialog.getByRole("textbox", { name: "Formula" }).press("End");
  await dialog
    .getByRole("textbox", { name: "Formula" })
    .pressSequentially(" * nope(2)");
  await dialog.getByRole("button", { name: "Save Field" }).click();
  await expect(dialog.getByText("there is no function nope()")).toBeVisible();
  await dialog.getByRole("textbox", { name: "Formula" }).fill("{Spice} * 1.5");
  if (shots)
    await page.screenshot({ path: path.join(shots, "work-calculated.png") });
  await dialog.getByRole("button", { name: "Save Field" }).click();
  await expect(page.getByRole("row").filter({ hasText: "Heat" })).toContainText(
    "Calculated",
  );

  // A workflow of its own, with that status.
  await page.goto(`${base}/#work-project/${key}/settings/workflows`);
  await page.getByRole("button", { name: "Create Workflow" }).click();
  dialog = page.getByRole("dialog", { name: "Create Workflow" });
  await dialog.getByLabel("Name").fill("Kitchen Flow");
  await dialog.getByRole("button", { name: "Create Workflow" }).click();
  await page.getByLabel("Add a Status").selectOption({ label: "Tasting" });
  await page.getByRole("button", { name: "Add Status", exact: true }).click();
  if (shots)
    await page.screenshot({ path: path.join(shots, "work-owned-editor.png") });
  await page.getByRole("button", { name: "Save Draft" }).click();
  const flow = (await request("/work/workflows")).find(
    (w) => w.name === "Kitchen Flow" && w.ownerProjectId,
  );
  await expect
    .poll(
      async () =>
        (await request("/work/workflows/" + flow.id)).draft.statuses.length,
    )
    .toBe(4);
  const draft = await request("/work/workflows/" + flow.id);
  await request(`/work/workflows/${flow.id}/publish`, "POST", {
    version: draft.version,
    note: "",
    statusMap: {},
  });
  await page.reload();
  await page
    .getByLabel("Default Workflow")
    .selectOption({ label: "Kitchen Flow (this project's own)" });
  await page.getByRole("button", { name: "Save Workflows" }).click();
  await expect(page.getByText("Saved", { exact: true })).toBeVisible();

  // Its issues move through it.
  const issue = await request("/work/issues", "POST", {
    projectId: key,
    typeId,
    summary: "Season the soup",
  });
  await page.goto(`${base}/#work/${issue.key}`);
  await page.getByRole("button", { name: /^Show \d+ More Fields$/ }).click();
  await expect(
    page.getByRole("button", { name: "Edit Spice", exact: true }),
  ).toBeVisible();
  const spice = (await request("/work/fields")).find(
    (f) => f.name === "Spice" && f.ownerProjectId,
  );
  await request("/work/issues/" + issue.key, "PUT", {
    revision: (await request("/work/issues/" + issue.key)).revision,
    fields: { [spice.id]: 5 },
  });
  await page.reload();
  const details = page.locator(".work-details");
  await expect(details).toContainText("7.5");
  await expect(
    page.getByRole("button", { name: "Edit Heat", exact: true }),
  ).toHaveCount(0);
  assert.deepEqual(errors, []);
  console.log("work owned: passed");
} catch (e) {
  if (shots)
    await page.screenshot({ path: path.join(shots, "work-owned-failed.png") });
  throw e;
} finally {
  await browser.close();
}
