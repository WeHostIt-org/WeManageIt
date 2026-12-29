import { chromium, expect as baseExpect } from "@playwright/test";
import assert from "node:assert/strict";
import crypto from "node:crypto";
import fs from "node:fs";
import path from "node:path";

// The fields of Work's Create and Edit forms in a browser: a new project's
// first board, the default type, components, versions, labels, dates, story
// points, a sprint, the parent and a file on Create; the same with the type
// and the reporter on Edit; the names in Details and History; and both forms
// on a narrow window. Use a fresh workspace: set WMI_BASE_URL and
// WMI_SETUP_TOKEN, or WMI_TEST_PASSWORD_FILE for one that work-layout.mjs set
// up. WMI_BROWSER_EXECUTABLE picks the browser and WMI_SHOTS names a folder
// for screenshots, light and dark.
const expect = baseExpect.configure({ timeout: 10000 });
const base = process.env.WMI_BASE_URL;
const token = process.env.WMI_SETUP_TOKEN;
const passwordFile = process.env.WMI_TEST_PASSWORD_FILE;
const again =
  passwordFile && fs.existsSync(passwordFile)
    ? fs.readFileSync(passwordFile, "utf8").trim()
    : "";
if (!base || (!token && !again))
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
const wide = { width: 1440, height: 1000 };
const context = await browser.newContext({ viewport: wide });
const page = await context.newPage();
page.setDefaultTimeout(10000);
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
/** fits checks that nothing in the open form is wider than the form. */
async function fits(label) {
  const by = await page.getByRole("dialog").evaluate((d) => {
    const all = [d, ...d.querySelectorAll(".work-form, .work-pick-many")];
    return Math.max(...all.map((e) => e.scrollWidth - e.clientWidth));
  });
  assert.ok(by <= 1, `${label} is ${by}px too wide`);
}
const letters = Array.from(crypto.randomBytes(3), (b) =>
  String.fromCharCode(65 + (b % 26)),
).join("");
const login = {
  username: "work-admin",
  password: again || crypto.randomBytes(18).toString("base64url"),
};
try {
  if (!again) {
    await request("/auth/setup", "POST", { setupToken: token, ...login });
    if (passwordFile) fs.writeFileSync(passwordFile, login.password);
  }
  await request("/auth/login", "POST", login);
  const key = "SC" + letters;
  const bugs = "BG" + letters;
  await page.goto(base + "/#Your%20work");
  await page
    .locator("#app-navigation")
    .getByRole("button", { name: "Projects", exact: true })
    .click();

  // The templates offered, and a project made from one of the new ones.
  await page
    .getByRole("button", { name: "Create Project", exact: true })
    .first()
    .click();
  const make = page.getByRole("dialog");
  for (const name of ["Scrum", "Bug Tracking", "Kanban"])
    await make
      .getByRole("button", { name: new RegExp("^" + name + " ") })
      .waitFor();
  // Found by an issue type's name; the preview shows what it sets up, and
  // the project opens where its template says.
  await make.getByLabel("Find a template").fill("candidate");
  await make.getByRole("button", { name: /Recruitment/ }).click();
  const naming = page.getByRole("dialog");
  await naming.getByText("Interviewing", { exact: true }).waitFor();
  await naming.getByRole("button", { name: "Change Template" }).click();
  await make.getByRole("button", { name: /Recruitment/ }).click();
  await naming.getByLabel(/^Name/).fill("Hiring " + letters);
  await naming.getByLabel(/^Key/).fill("HR" + letters);
  await naming.getByRole("button", { name: "Create Project" }).click();
  await page.getByRole("tab", { name: "Board", selected: true }).waitFor();
  // Its set-up saved, offered, and removed again.
  await page.goto(base + `/#work-project/HR${letters}/settings/details`);
  await page.getByRole("button", { name: "Save as Template" }).click();
  await make.getByRole("button", { name: "Save Template" }).click();
  await page.getByText(`Create Project offers Hiring ${letters}.`).waitFor();
  await page.goto(base + "/#Work%20projects");
  await page
    .getByRole("button", { name: "Create Project", exact: true })
    .first()
    .click();
  await make
    .getByRole("button", { name: "Remove template Hiring " + letters })
    .click();
  await page
    .getByRole("alertdialog")
    .getByRole("button", { name: "Remove Template" })
    .click();
  await expect(
    make.getByRole("button", { name: new RegExp("^Hiring " + letters) }),
  ).toHaveCount(0);
  await page.keyboard.press("Escape");
  for (const [k, name, template] of [
    [key, "Scrum " + key, "scrum"],
    [bugs, "Bugs " + bugs, "bugs"],
  ])
    await request("/work/projects", "POST", { key: k, name, template });

  // Every new project has a board.
  const [board] = await request("/work/boards?project=" + key);
  assert.equal(board.kind, "scrum");
  assert.equal(
    (await request("/work/boards?project=" + bugs))[0].kind,
    "kanban",
  );
  const sprint = await request(`/work/boards/${board.id}/sprints`, "POST", {
    name: "Sprint One",
  });
  await request(`/work/projects/${key}/components`, "POST", { name: "API" });
  await request(`/work/projects/${key}/components`, "POST", { name: "Web" });
  await request(`/work/projects/${key}/versions`, "POST", { name: "1.0" });
  await request(`/work/projects/${key}/versions`, "POST", { name: "1.1" });
  const types = await request("/work/issue-types");
  const typeId = (n) => types.find((t) => t.name === n).id;
  const epic = await request("/work/issues", "POST", {
    projectId: key,
    typeId: typeId("Epic"),
    summary: "Payments",
    labels: ["checkout"],
  });

  await page.goto(base + `/#work-project/${key}/board`);
  await expect(
    page.getByRole("heading", { name: "No Active Sprint" }),
  ).toBeVisible();
  await shot("fields-first-board");

  // Create, with every field.
  await page.goto(base + `/#work-project/${key}/list`);
  await page.getByRole("tab", { name: "List", exact: true }).waitFor();
  await page.keyboard.press("c");
  const form = page.getByRole("dialog");
  const field = (name) => form.getByLabel(name, { exact: true });
  const suggested = page.getByRole("listbox", { name: "Suggestions" });
  const option = (name) => suggested.getByRole("option", { name });
  // set picks from the list of a box that holds one choice.
  const set = async (box, label) => {
    await box.click();
    await option(label).first().click();
    await expect(box).toHaveValue(label);
  };
  // choose picks a component or version from the list under its box.
  const choose = async (name, label) => {
    await field(name).fill(label);
    await option(label).click();
    await expect(
      form.getByRole("button", { name: "Remove " + label, exact: true }),
    ).toBeVisible();
  };
  await set(form.getByLabel(/^Type/), "Task");
  await expect(field("Components")).toBeVisible();
  await form.getByLabel(/^Summary/).fill("Charge a saved card");
  const labels = field("Labels");
  await labels.pressSequentially("billing cards ");
  await expect(
    form.getByRole("button", { name: "Remove cards" }),
  ).toBeVisible();
  await labels.press("Backspace");
  await expect(form.getByRole("button", { name: "Remove cards" })).toHaveCount(
    0,
  );
  await labels.fill("chec");
  await expect(option(/^checkout/)).toBeVisible();
  await labels.press("ArrowDown");
  await labels.press("Enter");
  await expect(
    form.getByRole("button", { name: "Remove checkout" }),
  ).toBeVisible();
  await choose("Components", "API");
  await choose("Components", "Web");
  await form.getByRole("button", { name: "Remove Web" }).click();
  await choose("Fix Versions", "1.1");
  await choose("Affected Versions", "1.0");
  await field("Start Date").fill("2026-03-02");
  await field("Due Date").fill("2026-03-06");
  await field("Story Points").fill("5");
  await set(field("Sprint"), "Sprint One");
  await field("Parent").fill("Pay");
  await expect(option(/Payments/)).toBeVisible();
  await shot("fields-parent-list");
  // The number in its key finds it too, and Escape closes only the list.
  await field("Parent").fill(epic.key.split("-")[1]);
  await expect(option(/Payments/)).toBeVisible();
  await field("Parent").press("Escape");
  await expect(option(/Payments/)).toHaveCount(0);
  await expect(form).toBeVisible();
  await field("Parent").fill("No such issue");
  await expect(page.getByText("No Matching Issues")).toBeVisible();
  await field("Parent").fill("Pay");
  await expect(option(/Payments/)).toBeVisible();
  await field("Parent").press("Enter");
  await expect(field("Parent")).toHaveValue(epic.key);
  await expect(
    form.getByText("Payments", { exact: true }).last(),
  ).toBeVisible();
  await form.getByLabel("Files to attach").setInputFiles({
    name: "notes.txt",
    mimeType: "text/plain",
    buffer: Buffer.from("What to charge."),
  });
  await expect(
    form.getByRole("button", { name: "Remove notes.txt" }),
  ).toBeVisible();
  await fits("Create");
  await shot("fields-create");
  await page.setViewportSize({ width: 390, height: 844 });
  await fits("Create on a phone");
  await shot("fields-create-phone");
  await page.setViewportSize(wide);
  await form.getByRole("button", { name: "Create Issue" }).click();

  // Details show what was chosen, by name.
  const fact = (name) =>
    page
      .locator("dl.work-details > div")
      .filter({ has: page.locator("dt", { hasText: new RegExp(`^${name}$`) }) })
      .locator("dd");
  await expect(fact("Components")).toHaveText("API");
  await expect(fact("Fix Versions")).toHaveText("1.1");
  await expect(fact("Affected Versions")).toHaveText("1.0");
  await expect(fact("Sprint")).toHaveText("Sprint One");
  await expect(fact("Story Points")).toHaveText("5");
  await expect(fact("Labels").locator(".work-label")).toHaveText([
    "billing",
    "checkout",
  ]);
  await expect(fact("Parent")).toContainText(epic.key);
  await expect(page.getByText("notes.txt").first()).toBeVisible();
  await shot("fields-issue");

  // In Details a parent is saved as it is chosen, and so is No Parent.
  const parent = page.getByRole("combobox", { name: "Parent" });
  await page.getByRole("button", { name: "Edit Parent" }).click();
  await expect(option(/Payments/)).toBeVisible();
  await shot("fields-details-parent");
  await option("No Parent").click();
  await expect(fact("Parent")).toContainText("None");
  await page.getByRole("button", { name: "Edit Parent" }).click();
  await expect(option(/Payments/)).toBeVisible();
  // A whole key is chosen by Enter without waiting for the list.
  await parent.fill(epic.key.toLowerCase());
  await parent.press("Enter");
  await expect(fact("Parent")).toContainText(epic.key + " Payments");

  // Assignee and Priority are saved as they are chosen; Escape closes the
  // list and leaves the value.
  await page.getByRole("button", { name: "Edit Assignee" }).click();
  await shot("fields-details-assignee");
  const assignee = page.getByRole("combobox", { name: "Assignee" });
  await assignee.fill("work");
  await assignee.press("Enter");
  await expect(fact("Assignee")).not.toContainText("Unassigned");
  await page.getByRole("button", { name: "Edit Priority" }).click();
  await option("High").first().waitFor();
  await shot("fields-details-priority");
  const priority = page.getByRole("combobox", { name: "Priority" });
  await priority.press("ArrowDown");
  await priority.press("Escape");
  await expect(option("High")).toHaveCount(0);
  await expect(priority).toHaveValue("Medium");
  await priority.fill("lowest");
  await priority.press("Enter");
  await expect(fact("Priority")).toContainText("Lowest");

  // Edit changes the type, components, versions and sprint in one go.
  const edit = async () => {
    await page
      .locator(".work-issue-actions")
      .getByRole("button", { name: "Edit", exact: true })
      .click();
    await expect(form).toBeVisible();
  };
  await edit();
  await expect(field("Reporter")).toBeVisible();
  await set(field("Type"), "Bug");
  await choose("Components", "Web");
  await form.getByRole("button", { name: "Remove 1.0" }).click();
  await set(field("Sprint"), "Backlog");
  await field("Parent").fill("");
  await fits("Edit");
  await shot("fields-edit");
  await page.setViewportSize({ width: 390, height: 844 });
  await fits("Edit on a phone");
  await page.setViewportSize(wide);
  await form.getByRole("button", { name: "Save Issue" }).click();
  await expect(form).toHaveCount(0);
  await expect(fact("Components")).toHaveText("API, Web");
  await expect(fact("Sprint")).toHaveText("None");
  await expect(fact("Parent")).toHaveText("None");
  // An empty field is out of the way until it is asked for.
  await expect(fact("Affected Versions")).toHaveCount(0);
  await page.getByRole("button", { name: /^Show \d+ More Fields$/ }).click();
  await expect(fact("Affected Versions")).toHaveText("None");

  // Only the sprint changed: it is saved, and another edit still goes.
  await edit();
  await set(field("Sprint"), "Sprint One");
  await form.getByRole("button", { name: "Save Issue" }).click();
  await expect(fact("Sprint")).toHaveText("Sprint One");
  await edit();
  await field("Story Points").fill("8");
  await form.getByRole("button", { name: "Save Issue" }).click();
  await expect(fact("Story Points")).toHaveText("8");

  // The history names things and shows no ids.
  await page.getByRole("tab", { name: "History", exact: true }).click();
  const history = page.locator(".work-history");
  await expect(history).toContainText(
    "changed Components from API to API, Web",
  );
  await expect(history).toContainText("changed Type");
  assert.doesNotMatch(await history.innerText(), /[0-9a-f]{8}-[0-9a-f]{4}-/);
  await shot("fields-history");

  // A bug tracking project starts on a bug, and what belongs to the other
  // project does not go along.
  await page.goto(base + `/#work-project/${bugs}/list`);
  await page.getByRole("tab", { name: "List", exact: true }).waitFor();
  await page.waitForTimeout(300);
  await page.keyboard.press("c");
  await expect(form.getByLabel(/^Type/)).toHaveValue("");
  await set(form.getByLabel(/^Type/), "Bug");
  await expect(field("Components")).toHaveCount(0);
  await form.getByLabel(/^Project/).selectOption(key);
  await choose("Components", "API");
  await form.getByLabel(/^Project/).selectOption(bugs);
  await expect(field("Components")).toHaveCount(0);
  await form.getByLabel(/^Summary/).fill("Total is wrong");
  await form.getByRole("button", { name: "Create Issue" }).click();
  await expect(fact("Reporter")).toBeVisible();
  assert.deepEqual(errors, [], "page errors");
  console.log("work fields: passed");
} catch (e) {
  if (shots)
    await page.screenshot({ path: path.join(shots, "fields-failed.png") });
  throw e;
} finally {
  await browser.close();
}
