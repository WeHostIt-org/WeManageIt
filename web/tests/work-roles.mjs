import { chromium, expect as baseExpect } from "@playwright/test";
import assert from "node:assert/strict";
import crypto from "node:crypto";
import fs from "node:fs";
import path from "node:path";

// Project roles and finer rights: a role added in Work Settings, given rights
// and people in a project, and what someone who holds it then sees. Runs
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
  const key = "RO" + id,
    role = "Tester " + id,
    name = "tester-" + id.toLowerCase();
  await request("/work/projects", "POST", {
    key,
    name: "Roles " + key,
    template: "kanban",
  });
  const password = crypto.randomBytes(18).toString("base64url");
  await request("/users", "POST", {
    username: name,
    password,
    role: "viewer",
  });
  const typeId = (await request("/work/issue-types")).find(
    (t) => t.name === "Task",
  ).id;
  const issue = await request("/work/issues", "POST", {
    projectId: key,
    typeId,
    summary: "Check the lights",
  });

  // The role is added in Work Settings.
  await page.goto(`${base}/#Work settings?section=roles`);
  await page.getByRole("button", { name: "Add Role" }).click();
  let dialog = page.getByRole("dialog", { name: "Add Role" });
  await dialog.getByLabel("Name").fill(role);
  await dialog.getByLabel("Description").fill("Checks what is done");
  await dialog.getByRole("button", { name: "Save Role" }).click();
  await expect(
    page.getByRole("listitem").filter({ hasText: role }),
  ).toContainText("0 projects");

  // A rule gives the role a set of rights, then narrower ones.
  await page.goto(`${base}/#work-project/${key}/settings/access`);
  const adding = page.locator(".work-filters").filter({
    has: page.getByRole("button", { name: "Add Rule" }),
  });
  await adding.getByLabel("Applies To").selectOption("role");
  await adding
    .getByLabel("Role", { exact: true })
    .selectOption({ label: role });
  await adding.getByLabel("Rights").selectOption("Commenter");
  await adding.getByRole("button", { name: "Add Rule" }).click();
  const row = page.getByRole("row").filter({ hasText: role });
  await expect(row).toContainText("Browse, Comment");
  await row.getByRole("button", { name: "Change the rights of" }).click();
  dialog = page.getByRole("dialog", { name: "Rights of " + role });
  const box = (label) => dialog.getByLabel(label, { exact: true });
  await expect(box("Add Comments")).toBeChecked();
  await expect(box("Add Comments")).toBeDisabled();
  await box("Comment").uncheck();
  await box("Add Comments").check();
  await box("Schedule Issues").check();
  await dialog.getByRole("button", { name: "Set Rights" }).click();
  await expect(row).toContainText("Browse, Schedule Issues, Add Comments");

  // Whoever an issue is assigned to may do more with it.
  await adding.getByLabel("Applies To").selectOption("assignee");
  await adding.getByLabel("Rights").selectOption("Member");
  await adding.getByRole("button", { name: "Add Rule" }).click();
  await page.getByRole("button", { name: "Save Rights" }).click();
  await expect(page.getByText("Rights saved.")).toBeVisible();

  // The role gets its people here.
  await page.getByRole("button", { name: `Change who holds ${role}` }).click();
  dialog = page.getByRole("dialog", { name: "People in " + role });
  await dialog.getByLabel("Add a Person").selectOption({ label: name });
  await dialog.getByRole("button", { name: "Save People" }).click();
  await expect(
    page.getByRole("listitem").filter({ hasText: role }),
  ).toContainText(name);

  // The preview says where each right comes from.
  const preview = page.getByRole("region", { name: "Preview Rights" });
  await preview.getByLabel("Person").selectOption({ label: name });
  await preview.getByRole("button", { name: "Preview Rights" }).click();
  const right = (label) =>
    preview.getByRole("row").filter({
      has: page.getByRole("rowheader", { name: label, exact: true }),
    });
  await expect(right("Schedule Issues")).toContainText("the role " + role);
  await expect(right("Edit Fields")).toContainText(
    "Only on issues assigned to them",
  );

  // What the tester then sees: dates and comments on every issue, the rest
  // on the ones assigned to them.
  const theirs = await browser.newContext({
    viewport: { width: 1440, height: 1000 },
  });
  const tester = await theirs.newPage();
  tester.on("pageerror", (e) => errors.push(e.message));
  await request("/auth/login", "POST", { username: name, password }, theirs);
  await tester.goto(`${base}/#work/${issue.key}`);
  const change = (what) =>
    tester.getByRole("button", { name: "Edit " + what, exact: true });
  await expect(change("Due Date")).toBeVisible();
  await expect(change("Priority")).toHaveCount(0);
  await expect(
    tester.getByRole("textbox", { name: "Add a Comment" }),
  ).toBeVisible();
  const me = await request("/me", "GET", undefined, theirs);
  const now = await request("/work/issues/" + issue.key);
  await request("/work/issues/" + issue.key, "PUT", {
    revision: now.revision,
    assigneeId: me.id,
  });
  await tester.reload();
  await expect(change("Priority")).toBeVisible();
  await theirs.close();
  assert.deepEqual(errors, []);
  console.log("work roles: passed");
} catch (e) {
  if (shots)
    await page.screenshot({ path: path.join(shots, "work-roles-failed.png") });
  throw e;
} finally {
  await browser.close();
}
