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
  // Every box and button above a page is as tall as the next.
  const barHeights = () =>
    page
      .locator(
        ".work-bar :is(input[type=search], select), .work-bar .work-toggle, .work-bar-end > button:not(.icon-button)",
      )
      .evaluateAll((a) => [...new Set(a.map((e) => e.offsetHeight))]);

  // Cards have no box to tick until Select, and keep their size under the
  // pointer and while they are selected.
  await page.goto(board);
  const cardSize = () =>
    card(1).evaluate((e) => [e.offsetWidth, e.offsetHeight]);
  await expect(card(1)).toBeVisible();
  await expect(page.getByLabel("Search Board")).toBeVisible();
  assert.deepEqual(await barHeights(), [40]);
  const size = await cardSize();
  await card(1).hover();
  assert.deepEqual(await cardSize(), size);
  const boxes = page.locator(".work-board-card").getByRole("checkbox");
  await expect(boxes).toHaveCount(0);
  const select = page.getByRole("button", { name: "Select", exact: true });
  await select.click();
  await expect(boxes).toHaveCount(3);
  assert.deepEqual(await cardSize(), size);
  const several = page.getByRole("group", { name: "Selected Cards" });
  await expect(several.getByLabel("Move Selected To")).toBeDisabled();
  await card(1).getByText("Images jump").click();
  await card(2).focus();
  await page.keyboard.press("Space");
  await expect(several.getByText("2 selected")).toBeVisible();
  assert.ok(!page.url().includes("issue="), "a click selects, not opens");
  await several
    .getByLabel("Move Selected To")
    .selectOption("Selected for Development");
  await expect(
    page.locator(".work-column").nth(1).locator(".work-board-card"),
  ).toHaveCount(2);
  await several.getByRole("button", { name: "Done", exact: true }).click();
  await expect(boxes).toHaveCount(0);
  await expect(several).toHaveCount(0);
  await expect(select).toHaveAttribute("aria-pressed", "false");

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

  // Seven steps stand in the panel without a bar to scroll them.
  const row = steps.locator("li").first();
  await expect(row).toBeVisible();
  assert.ok(
    await steps.evaluate((ol) => {
      for (const name of [
        "Selected for Development",
        "In Review",
        "Testing",
        "Waiting for Release",
      ]) {
        const li = ol.children[1].cloneNode(true);
        li.querySelector("span:last-child")?.replaceChildren(name);
        ol.append(li);
      }
      const fits =
        ol.scrollWidth <= ol.clientWidth &&
        getComputedStyle(ol).overflowX === "visible";
      return fits;
    }),
    "the steps fit",
  );
  await steps.scrollIntoViewIfNeeded();
  if (shots)
    await page.screenshot({ path: path.join(shots, "panel-steps.png") });
  await page.reload();

  // The bar between the page and the panel resizes it, for good.
  const bar = page.getByRole("separator", { name: "Issue Panel Size" });
  const width = () => panel.evaluate((e) => e.offsetWidth);
  await expect(
    panel.getByRole("heading", { name: /^Images jump/ }),
  ).toBeVisible();
  const usual = await width();
  const at = await bar.boundingBox();
  await page.mouse.move(at.x + at.width / 2, at.y + at.height / 2);
  await page.mouse.down();
  await page.mouse.move(at.x - 150, at.y + at.height / 2, { steps: 5 });
  await page.mouse.up();
  await expect.poll(width).toBeGreaterThan(usual + 100);
  const wide = await width();
  await bar.focus();
  await page.keyboard.press("ArrowRight");
  await expect.poll(width).toBeLessThan(wide);
  await page.waitForTimeout(1500);
  const kept = await width();
  await page.reload();
  await expect(panel).toBeVisible();
  await expect
    .poll(async () => Math.abs((await width()) - kept))
    .toBeLessThan(8);

  // Or issues open in a popup, until the panel is asked for again.
  await panel
    .getByRole("button", { name: /^More actions/ })
    .first()
    .click();
  await page.getByRole("menuitem", { name: "Open Issues in a Popup" }).click();
  const popup = page.getByRole("dialog", { name: `Issue ${key}-1` });
  await expect(
    popup.getByRole("heading", { name: /^Images jump/ }),
  ).toBeVisible();
  await expect(panel).toHaveCount(0);
  if (shots) await page.screenshot({ path: path.join(shots, "popup.png") });
  await popup.getByRole("button", { name: "Edit Summary" }).click();
  await popup.getByLabel("Summary", { exact: true }).fill("Images hold still");
  await page.keyboard.press("Enter");
  await expect(
    popup.getByRole("heading", { name: /^Images hold still/ }),
  ).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(popup).toHaveCount(0);
  assert.ok(!page.url().includes("issue="));
  await page.reload();
  await card(1).getByText("Images hold still").click();
  await expect(popup).toBeVisible();
  await popup
    .getByRole("button", { name: /^More actions/ })
    .first()
    .click();
  await page
    .getByRole("menuitem", { name: "Open Issues in the Side Panel" })
    .click();
  await expect(panel).toBeVisible();
  await expect(popup).toHaveCount(0);

  // The list's boxes are as tall as each other too.
  await page.goto(`${base}/#work-project/${key}/list`);
  await expect(page.getByLabel("Assignee")).toBeVisible();
  assert.deepEqual(await barHeights(), [40]);
  await page.goto(`${base}/#work-project/${key}/board?issue=${key}-1`);
  await expect(panel).toBeVisible();

  // How far the child issues are stands clear of the button above it.
  const parent = await request(`/work/issues/${key}-1`);
  const childType = (await request(`/work/projects/${key}`)).issueTypes;
  const kid = types.find((t) => t.level < 0) ?? childType?.[0];
  await request("/work/issues", "POST", {
    projectId: key,
    typeId: kid.id,
    summary: "Measure images",
    parentId: parent.id,
  });
  await page.reload();
  const done = panel.getByRole("progressbar", { name: "Child issues done" });
  await expect(done).toBeVisible();
  const above = await panel
    .getByRole("button", { name: "Add Child Issue" })
    .boundingBox();
  const track = await done.boundingBox();
  assert.ok(
    track.y - (above.y + above.height) >= 10,
    `the bar stands ${track.y - above.y - above.height}px under the button`,
  );
  if (shots) await page.screenshot({ path: path.join(shots, "children.png") });

  // Help opens the page's guide over the project and stays open (#71); Back
  // returns to the project with its issue.
  const project = page.url();
  await page
    .getByRole("link", { name: /open the guide/ })
    .first()
    .click();
  await expect(page).toHaveURL(/#wiki\/work/);
  await expect(
    page.getByRole("heading", { name: "Work", level: 1 }),
  ).toBeVisible();
  await page.waitForLoadState("networkidle");
  assert.match(page.url(), /#wiki\/work/, "the guide stays open");
  if (shots) await page.screenshot({ path: path.join(shots, "guide.png") });
  await page.goBack();
  await expect(panel).toBeVisible();
  assert.equal(page.url(), project);

  // Its own page is one link away.
  await panel.getByRole("link", { name: /own page/ }).click();
  await expect(
    page.getByRole("heading", { name: /^Images hold still/, level: 1 }),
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
