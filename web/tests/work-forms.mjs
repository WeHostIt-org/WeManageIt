import { chromium, expect as baseExpect } from "@playwright/test";
import assert from "node:assert/strict";
import crypto from "node:crypto";
import fs from "node:fs";
import path from "node:path";

// A project's forms: one made with its preview, filled in from the Forms tab,
// then with its public link by someone without an account, and closed. Runs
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
    "FO" +
    Array.from(crypto.randomBytes(3), (b) =>
      String.fromCharCode(65 + (b % 26)),
    ).join("");
  await request("/work/projects", "POST", {
    key,
    name: "Forms " + key,
    template: "scrum",
  });
  const dialog = page.getByRole("dialog");
  const search = (wql) =>
    request("/work/search?wql=" + encodeURIComponent(wql)).then((r) => r.items);

  // The editor, with what the form looks like beside it.
  await page.goto(base + `/#work-project/${key}/forms`);
  await expect(page.getByText("No Forms Yet")).toBeVisible();
  await page.getByRole("button", { name: "New Form" }).click();
  await dialog.getByRole("button", { name: "Save Form" }).click();
  await expect(dialog.getByText("Name the form.")).toBeVisible();
  await dialog.getByLabel(/^Name/).fill("Report a Problem");
  await dialog.getByLabel("Question for the Summary").fill("What is wrong?");
  const add = dialog.getByLabel("Add a question");
  await add.selectOption("priority");
  await add.selectOption("dueDate");
  const due = dialog.getByRole("group", { name: "Due Date" });
  await due.getByLabel("Question", { exact: true }).fill("Needed by when?");
  await due.getByLabel("When to ask Due Date").selectOption("priority");
  await dialog.getByRole("button", { name: "Save Form" }).click();
  await expect(
    dialog.getByText("Say which answer shows “Needed by when?”."),
  ).toBeVisible();
  await due.getByLabel("Answer").selectOption("high");
  const preview = dialog.getByRole("region", { name: "Preview" });
  await expect(preview.getByLabel("What is wrong?")).toBeVisible();
  await expect(preview.getByLabel(/^Needed by when/)).toHaveCount(0);
  await preview.getByLabel(/^Priority/).selectOption("high");
  await expect(preview.getByLabel(/^Needed by when/)).toBeVisible();
  await dialog.getByLabel(/^Message/).fill("We will look at it today.");
  await dialog.getByRole("button", { name: "Save Form" }).click();
  await expect(dialog).toHaveCount(0);

  // Filled in from the tab: the issue is the person's own.
  await page.getByRole("link", { name: "Fill In Report a Problem" }).click();
  await page.getByLabel("What is wrong?").fill("The door sticks");
  await page.getByLabel(/^Priority/).selectOption("high");
  await page.getByLabel(/^Needed by when/).fill("2031-02-03");
  await page.getByRole("button", { name: "Send", exact: true }).click();
  await expect(page.getByText("We will look at it today.")).toBeVisible();
  await expect(page.getByRole("link", { name: key + "-1" })).toBeVisible();
  const own = await request(`/work/issues/${key}-1`);
  assert.equal(own.summary, "The door sticks");
  assert.equal(own.priority, "high");
  assert.equal(own.dueDate, "2031-02-03");

  // The public link: off until turned on, then for anyone.
  await page.getByRole("link", { name: "All Forms" }).click();
  await expect(page.getByRole("link", { name: "1 answer" })).toBeVisible();
  const menu = async (item) => {
    await page
      .getByRole("button", { name: "Actions for Report a Problem" })
      .click();
    await page.getByRole("menuitem", { name: item }).click();
  };
  await menu("Public Link");
  await dialog.getByRole("button", { name: "Turn On Public Link" }).click();
  const link = await dialog
    .getByRole("textbox", { name: "Public Link" })
    .inputValue();
  assert.match(link, /\/public\/forms\/[\w-]{32}$/);
  await page.keyboard.press("Escape");
  await expect(page.getByText("Public Link On")).toBeVisible();
  const outside = await browser.newContext({
    viewport: { width: 390, height: 844 },
  });
  const stranger = await outside.newPage();
  stranger.on("pageerror", (e) => errors.push(e.message));
  await stranger.goto(link);
  await expect(
    stranger.getByRole("heading", { name: "Report a Problem" }),
  ).toBeVisible();
  assert.ok(
    await stranger.evaluate(
      () => document.documentElement.scrollWidth <= innerWidth,
    ),
    "the public form fits a phone",
  );
  if (shots)
    await stranger.screenshot({ path: path.join(shots, "public-form.png") });
  await stranger.getByLabel("What is wrong?").fill("The bell is silent");
  await stranger.getByLabel(/^Your Name/).fill("Kim");
  await stranger.getByLabel(/^Your Email/).fill("kim@example.com");
  await stranger.getByRole("button", { name: "Send", exact: true }).click();
  await expect(stranger.getByText("We will look at it today.")).toBeVisible();
  assert.equal(await stranger.getByText(key).count(), 0);
  const theirs = await request(`/work/issues/${key}-2`);
  assert.equal(theirs.summary, "The bell is silent");
  assert.equal(theirs.reporterName, "Kim (Public Form)");
  assert.equal(
    (await search(`project = ${key} AND form = "Report a Problem"`)).length,
    2,
  );

  // Closed, the link says so; the form is then removed.
  await menu("Stop Taking Answers");
  await expect(page.getByText("Closed", { exact: true })).toBeVisible();
  await stranger.goto(link);
  await expect(
    stranger.getByRole("heading", { name: "This Form Is Not Open" }),
  ).toBeVisible();
  await outside.close();
  await menu("Remove");
  await page
    .getByRole("alertdialog")
    .getByRole("button", { name: "Remove Form" })
    .click();
  await expect(page.getByText("No Forms Yet")).toBeVisible();
  assert.deepEqual(errors, []);
  console.log("work forms: passed");
} catch (e) {
  if (shots)
    await page.screenshot({ path: path.join(shots, "work-forms-failed.png") });
  throw e;
} finally {
  await browser.close();
}
