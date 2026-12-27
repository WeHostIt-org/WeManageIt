import { chromium, expect as baseExpect } from "@playwright/test";
import assert from "node:assert/strict";
import crypto from "node:crypto";
import fs from "node:fs";
import path from "node:path";

// Automation rules in Work: one made from a ready-made rule, one built from
// nothing and run from the issue's menu, each doing its work, then changed,
// turned off and removed. Runs after work-layout.mjs on the same disposable
// workspace: set WMI_BASE_URL and WMI_TEST_PASSWORD_FILE;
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
try {
  await request("/auth/login", "POST", {
    username: "work-admin",
    password: fs.readFileSync(passwordFile, "utf8").trim(),
  });
  const key =
    "RU" +
    Array.from(crypto.randomBytes(3), (b) =>
      String.fromCharCode(65 + (b % 26)),
    ).join("");
  await request("/work/projects", "POST", {
    key,
    name: "Rules " + key,
    template: "scrum",
  });
  const types = await request("/work/issue-types");
  const typeId = (name) => types.find((t) => t.name === name).id;
  const add = (summary, type) =>
    request("/work/issues", "POST", {
      projectId: key,
      typeId: typeId(type),
      summary,
    });
  /** until waits for the rule's run: the issue as it should become. */
  async function until(issue, ok, what) {
    for (let i = 0; i < 40; i++) {
      const now = await request("/work/issues/" + issue.key);
      if (ok(now)) return now;
      await page.waitForTimeout(500);
    }
    assert.fail(`${what}: ${issue.key} did not change`);
  }
  const dialog = page.getByRole("dialog");
  const open = async () => {
    await page.goto(base + `/#work-project/${key}/settings/automation`);
    await page.getByRole("button", { name: "New Rule" }).click();
  };

  // A ready-made rule, about bugs only.
  await open();
  await dialog.getByRole("button", { name: /^Assign New Bugs/ }).click();
  await dialog.getByLabel(/^Name/).fill("Bugs " + key);
  await dialog.getByRole("button", { name: "Save Rule" }).click();
  await expect(dialog.getByText("Fill in “Assign the Issue”.")).toBeVisible();
  await dialog.getByLabel("To", { exact: true }).selectOption("reporter");
  await dialog.getByRole("button", { name: "Save Rule" }).click();
  await expect(page.getByText(`Bugs ${key} is saved.`)).toBeVisible();
  const bug = await add("It broke", "Bug");
  const story = await add("A story", "Story");
  await until(bug, (x) => x.assigneeId === bug.reporterId, "Assign New Bugs");
  assert.equal(
    (await request("/work/issues/" + story.key)).assigneeId,
    "",
    "a story is not a bug",
  );

  // One from nothing: a button that moves, labels and comments, in order.
  await open();
  await dialog.getByRole("button", { name: "Start From Nothing" }).click();
  await dialog.getByLabel(/^Name/).fill("Start " + key);
  await dialog.getByLabel("What happens").selectOption("button");
  await dialog.getByRole("button", { name: "Add a Condition" }).click();
  await dialog.getByLabel("Issue Type value").selectOption("Story");
  await dialog.getByLabel(/^WQL/).fill("status = Nonsense AND");
  const then = dialog.getByLabel("Add an action");
  await then.selectOption("transition");
  await dialog.getByLabel(/^To/).fill("In Progress");
  await then.selectOption("label");
  await dialog.getByLabel("Label", { exact: true }).fill("begun");
  await then.selectOption("comment");
  await dialog
    .getByLabel("Comment", { exact: true })
    .fill("{actor} started {key}");
  await dialog.getByRole("button", { name: "Save Rule" }).click();
  await expect(dialog.getByRole("alert")).toBeVisible();
  await dialog.getByLabel(/^WQL/).fill("statusCategory != Done");
  await dialog.getByRole("button", { name: "Save Rule" }).click();
  await expect(page.getByText(`Start ${key} is saved.`)).toBeVisible();
  // Bugs do not offer it.
  assert.deepEqual(await request(`/work/issues/${bug.key}/buttons`), []);
  await page.goto(base + "/#work/" + story.key);
  await page.getByRole("button", { name: `Actions for ${story.key}` }).click();
  await page.getByRole("menuitem", { name: `Run Rule: Start ${key}` }).click();
  await expect(page.getByText(`Start ${key} has started.`)).toBeVisible();
  await until(
    story,
    (x) => x.statusName === "In Progress" && x.labels.includes("begun"),
    "the button",
  );
  await expect(page.getByText(`started ${story.key}`)).toBeVisible();

  // Changed, turned off and removed.
  await page.goto(base + `/#work-project/${key}/settings/automation`);
  await page.getByRole("button", { name: `Edit Start ${key}` }).click();
  await expect(dialog.getByLabel("What happens")).toHaveValue("button");
  await expect(dialog.getByLabel("Comment", { exact: true })).toHaveValue(
    "{actor} started {key}",
  );
  await dialog
    .getByRole("button", { name: "Move up 3. Add a Comment" })
    .click();
  await dialog.getByRole("button", { name: "Remove 3. Add a Label" }).click();
  await dialog.getByRole("button", { name: "Save Rule" }).click();
  await expect(dialog).toHaveCount(0);
  await page.getByRole("button", { name: `Actions for Start ${key}` }).click();
  await page.getByRole("menuitem", { name: "Turn Off" }).click();
  await expect(page.getByText(`Start ${key} is off.`)).toBeVisible();
  assert.deepEqual(await request(`/work/issues/${story.key}/buttons`), []);
  for (const name of ["Start " + key, "Bugs " + key]) {
    await page.getByRole("button", { name: "Actions for " + name }).click();
    await page.getByRole("menuitem", { name: "Remove" }).click();
    await page
      .getByRole("alertdialog")
      .getByRole("button", { name: "Remove Rule" })
      .click();
    await expect(page.getByText(`${name} is removed.`)).toBeVisible();
  }
  assert.deepEqual(errors, []);
  console.log("work rules: passed");
} catch (e) {
  if (shots)
    await page.screenshot({ path: path.join(shots, "work-rules-failed.png") });
  throw e;
} finally {
  await browser.close();
}
