import { chromium, expect as baseExpect } from "@playwright/test";
import assert from "node:assert/strict";
import crypto from "node:crypto";
import fs from "node:fs";
import path from "node:path";

// An issue beside the board: opened by mouse and keyboard, edited in place,
// moved a step on, linked, and closed with the focus back on its card. Runs
// after work-layout.mjs on the same disposable workspace: set WMI_BASE_URL
// and WMI_TEST_PASSWORD_FILE; WMI_BROWSER_EXECUTABLE picks the browser and
// WMI_SHOTS names a folder for a screenshot of a failure.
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
    "PN" +
    Array.from(crypto.randomBytes(3), (b) =>
      String.fromCharCode(65 + (b % 26)),
    ).join("");
  await request("/work/projects", "POST", {
    key,
    name: "Panel " + key,
    template: "kanban",
  });
  const types = await request("/work/issue-types");
  const typeId = types.find((t) => t.name === "Task").id;
  for (const summary of ["Images jump", "Cache prices", "Sort by size"])
    await request("/work/issues", "POST", { projectId: key, typeId, summary });

  const board = `${base}/#work-project/${key}/board`;
  const beside = (n) =>
    page.getByRole("complementary", { name: `Issue ${key}-${n}` });
  const card = (n) =>
    page
      .locator(".work-board-card")
      .filter({ has: page.getByRole("link", { name: `${key}-${n}` }) });
  const panel = beside(1);

  // A click on a card opens it beside the board and moves the focus there;
  // Escape closes it and gives the focus back.
  await page.goto(board);
  await card(1).getByText("Images jump").click();
  await expect(
    panel.getByRole("heading", { name: /^Images jump/, level: 2 }),
  ).toBeVisible();
  assert.match(page.url(), new RegExp(`issue=${key}-1`));
  await expect
    .poll(() =>
      page.evaluate(() => !!document.activeElement?.closest(".work-panel")),
    )
    .toBe(true);
  await page.keyboard.press("Escape");
  await expect(panel).toHaveCount(0);
  await expect(card(1).getByRole("link", { name: `${key}-1` })).toBeFocused();

  // The keyboard opens it too, and Back closes it.
  await card(1).focus();
  await page.keyboard.press("Enter");
  await expect(panel).toBeVisible();
  await page.goBack();
  await expect(panel).toHaveCount(0);

  // Fields are changed where they are read, and the board follows.
  await card(1).getByText("Images jump").click();
  await panel.getByRole("button", { name: "Edit Priority" }).click();
  await page
    .getByRole("listbox", { name: "Suggestions" })
    .getByRole("option", { name: "High", exact: true })
    .click();
  await expect(
    panel.locator(".work-details").getByText("High", { exact: true }),
  ).toBeVisible();
  await expect(card(1).getByText("High priority")).toBeAttached();
  await panel.getByRole("button", { name: "Edit Story Points" }).click();
  const points = panel.getByLabel("Story Points", { exact: true });
  await points.fill("x");
  await page.keyboard.press("Enter");
  await expect(panel.getByText(/Story points are a number/)).toBeVisible();
  await points.fill("3");
  await page.keyboard.press("Enter");
  await expect(
    panel.getByRole("button", { name: "Edit Story Points" }),
  ).toBeVisible();
  // Escape in a field leaves the field, not the panel.
  await panel.getByRole("button", { name: "Edit Summary" }).click();
  await panel.getByLabel("Summary", { exact: true }).fill("Not kept");
  await page.keyboard.press("Escape");
  await expect(
    panel.getByRole("heading", { name: /^Images jump/ }),
  ).toBeVisible();
  const saved = await request(`/work/issues/${key}-1`);
  assert.equal(saved.priority, "high");
  assert.equal(saved.storyPoints, 3);
  assert.equal(saved.summary, "Images jump");

  // The next step is one button.
  const steps = panel.getByRole("list", { name: "Progress" });
  const before = await steps.locator('[aria-current="step"]').innerText();
  await panel.getByRole("button", { name: /^Move to / }).click();
  await expect(steps.locator('[aria-current="step"]')).not.toHaveText(before);

  // A link to another issue is added and removed here.
  await panel.getByRole("button", { name: "Add Related" }).click();
  await panel.getByLabel("Issue Key").fill(key + "-2");
  await panel
    .locator(".work-add-related")
    .getByRole("button", { name: "Link", exact: true })
    .click();
  const unlink = panel.getByRole("button", {
    name: `Remove link to ${key}-2`,
  });
  await unlink.click();
  await expect(unlink).toHaveCount(0);

  // Its own page is one link away.
  await panel.getByRole("link", { name: /own page/ }).click();
  await expect(
    page.getByRole("heading", { name: /^Images jump/, level: 1 }),
  ).toBeVisible();

  // On a phone the card opens the page: there is no room beside the board.
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto(board);
  await card(3).getByText("Sort by size").click();
  await expect(
    page.getByRole("heading", { name: /^Sort by size/, level: 1 }),
  ).toBeVisible();
  await expect(beside(3)).toHaveCount(0);

  assert.deepEqual(errors, []);
  console.log("work panel: ok");
} catch (e) {
  if (shots)
    await page.screenshot({ path: path.join(shots, "panel-failed.png") });
  throw e;
} finally {
  await browser.close();
}
