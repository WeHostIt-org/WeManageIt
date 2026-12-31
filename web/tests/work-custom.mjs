import { chromium, expect as baseExpect } from "@playwright/test";
import assert from "node:assert/strict";
import crypto from "node:crypto";
import fs from "node:fs";
import path from "node:path";

// Create Project's Custom Project: a project set up on its board, with a new
// issue type, fields and statuses, made and used; what is typed is kept while
// looking at the templates; and the dialog on a phone. Runs after
// work-layout.mjs on the same disposable workspace, or alone on a fresh one:
// set WMI_BASE_URL and WMI_TEST_PASSWORD_FILE, and WMI_SETUP_TOKEN when it is
// fresh; WMI_BROWSER_EXECUTABLE picks the browser and WMI_SHOTS names a
// folder for screenshots, light and dark.
const expect = baseExpect.configure({ timeout: 20000 });
const base = process.env.WMI_BASE_URL;
const passwordFile = process.env.WMI_TEST_PASSWORD_FILE;
const token = process.env.WMI_SETUP_TOKEN;
if (!base || !passwordFile || (!token && !fs.existsSync(passwordFile)))
  throw new Error(
    "Set WMI_BASE_URL and WMI_TEST_PASSWORD_FILE, and WMI_SETUP_TOKEN for a fresh workspace",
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
page.setDefaultTimeout(15000);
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

try {
  const login = { username: "work-admin", password: "" };
  if (fs.existsSync(passwordFile))
    login.password = fs.readFileSync(passwordFile, "utf8").trim();
  else {
    login.password = crypto.randomBytes(18).toString("base64url");
    await request("/auth/setup", "POST", { setupToken: token, ...login });
    fs.writeFileSync(passwordFile, login.password);
  }
  await request("/auth/login", "POST", login);
  const id = Array.from(crypto.randomBytes(3), (b) =>
    String.fromCharCode(65 + (b % 26)),
  ).join("");
  const key = "CP" + id;

  await page.goto(base + "/#Work%20projects");
  await page
    .getByRole("button", { name: "Create Project", exact: true })
    .first()
    .click();
  const gallery = page.getByRole("dialog", { name: "Create Project" });
  await gallery.getByRole("button", { name: /^Custom Project/ }).waitFor();
  const cut = await gallery
    .getByRole("button", { name: /^Custom Project/ })
    .evaluate((e) => e.scrollHeight - e.clientHeight);
  assert.ok(cut <= 1, `the Custom Project choice is cut off by ${cut}px`);
  // Only the list of templates scrolls, not the dialog around it (#37).
  const beyond = await gallery.evaluate((e) => e.scrollHeight - e.clientHeight);
  assert.ok(beyond <= 1, `the dialog scrolls ${beyond}px past its end`);
  await shot("custom-gallery");
  await gallery.getByRole("button", { name: /^Custom Project/ }).click();

  const dialog = page.getByRole("dialog", { name: "Create Custom Project" });
  await dialog.getByRole("textbox", { name: /^Name/ }).fill("House Renovation");
  await expect(dialog.getByRole("textbox", { name: /^Key/ })).toHaveValue("HR");
  await dialog.getByRole("textbox", { name: /^Key/ }).fill(key);

  // Issue types: one a template brings, and one of our own.
  await dialog.getByRole("button", { name: "Idea", exact: true }).click();
  await dialog.getByRole("button", { name: "New Type" }).click();
  await dialog.getByLabel("Type Name").fill("Room " + id);
  await dialog.getByRole("button", { name: "Rocket" }).click();
  await dialog.getByLabel("Type Name").press("Enter");
  await expect(
    dialog.getByRole("button", { name: "Room " + id }),
  ).toHaveAttribute("aria-pressed", "true");

  // A field with choices shows on the example card.
  await dialog.getByRole("button", { name: "Add Field" }).click();
  await expect(dialog.getByLabel("Field name")).toBeFocused();
  await page.keyboard.type("Room");
  await dialog.getByLabel("Type of Room").selectOption("select");
  await dialog.getByLabel(/^Choices of Room/).fill("Kitchen, Garden");
  await expect(dialog.getByText("Kitchen", { exact: true })).toBeVisible();

  // Columns: rename, add, order and remove.
  const names = dialog.getByLabel("Status name");
  await names.first().fill("Ideas");
  await dialog.getByRole("button", { name: "Add Status" }).click();
  await expect(names.nth(3)).toBeFocused();
  await page.keyboard.type("Waiting");
  await dialog.getByRole("button", { name: "Move Waiting earlier" }).click();
  await expect(names.nth(2)).toHaveValue("Waiting");
  await dialog.getByRole("button", { name: "Remove In Progress" }).click();
  await expect(names).toHaveCount(3);

  // The set-up is kept while looking at the templates.
  await dialog.getByRole("button", { name: "Change Template" }).click();
  await gallery.getByRole("button", { name: /^Custom Project/ }).click();
  await expect(names.nth(1)).toHaveValue("Waiting");
  await expect(dialog.getByRole("textbox", { name: /^Key/ })).toHaveValue(key);
  await dialog.locator(".work-custom-side").evaluate((e) => (e.scrollTop = 0));
  await shot("custom-setup");
  await dialog
    .locator(".work-custom-side")
    .evaluate((e) => (e.scrollTop = e.scrollHeight));
  await shot("custom-setup-end");

  // The outline of a focused box is not cut off by the part that scrolls.
  const opens = dialog.getByLabel("Opens On");
  await opens.focus();
  const room = await opens.evaluate((e) => {
    const side = e.closest(".work-custom-side").getBoundingClientRect();
    const box = e.getBoundingClientRect();
    return box.left - side.left;
  });
  assert.ok(room >= 4, `only ${room}px beside the box for its outline`);
  await shot("custom-focus");

  await page.setViewportSize({ width: 390, height: 844 });
  const over = await dialog.evaluate((e) => e.scrollWidth - e.clientWidth);
  assert.ok(over <= 1, `the dialog scrolls sideways by ${over}px on a phone`);
  await shot("custom-phone");
  await page.setViewportSize({ width: 1440, height: 1000 });

  // Escape asks before it discards the set-up.
  await dialog.getByRole("textbox", { name: /^Name/ }).press("Escape");
  const ask = page.getByRole("alertdialog", { name: "Discard This Project?" });
  await ask.getByRole("button", { name: "Cancel" }).click();
  await expect(names.nth(1)).toHaveValue("Waiting");

  await dialog.getByRole("button", { name: "Create Project" }).click();
  await expect(dialog).toHaveCount(0);
  await expect(
    page.getByRole("tab", { name: "Board", exact: true }),
  ).toHaveAttribute("aria-selected", "true");
  await shot("custom-made");

  const project = await request("/work/projects/" + key);
  assert.equal(project.templateName, "Custom");
  assert.equal(project.freeMoves, true);
  assert.equal(project.issueTypeIds.length, 3);
  const [board] = await request("/work/boards?project=" + key);
  assert.deepEqual(
    board.config.columns.map((c) => c.name),
    ["Ideas", "Waiting", "Done"],
  );
  // An issue goes from the first column straight to the last.
  const issue = await request("/work/issues", "POST", {
    projectId: key,
    typeId: project.issueTypeIds[2],
    summary: "Plan the kitchen",
  });
  assert.equal(issue.statusName, "Ideas");
  const moves = await request(`/work/issues/${issue.key}/transitions`);
  assert.deepEqual((moves.transitions ?? moves).map((m) => m.name).sort(), [
    "Done",
    "Waiting",
  ]);
  assert.deepEqual(errors, []);
  console.log("work-custom: all passed");
} catch (e) {
  if (shots)
    await page.screenshot({ path: path.join(shots, "custom-failure.png") });
  throw e;
} finally {
  await browser.close();
}
