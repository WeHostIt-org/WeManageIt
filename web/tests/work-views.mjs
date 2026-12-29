// A project's List, Timeline and Calendar: groups, the tree, the order by
// rank, the query box and saved views; scales, sprints and links on the
// timeline; due dates by dragging, and undated issues, on the calendar.
import { chromium, expect as baseExpect } from "@playwright/test";
import assert from "node:assert/strict";
import crypto from "node:crypto";
import fs from "node:fs";
import path from "node:path";

// Runs after work-layout.mjs on the same disposable workspace: set WMI_BASE_URL and
// WMI_TEST_PASSWORD_FILE; WMI_BROWSER_EXECUTABLE picks the browser and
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
    "PL" +
    Array.from(crypto.randomBytes(3), (b) =>
      String.fromCharCode(65 + (b % 26)),
    ).join("");
  await request("/work/projects", "POST", {
    key,
    name: "Views " + key,
    template: "scrum",
  });
  const types = await request("/work/issue-types");
  const typeOf = (name) => types.find((t) => t.name === name).id;
  const add = (summary, more) =>
    request("/work/issues", "POST", {
      projectId: key,
      typeId: typeOf("Task"),
      summary,
      ...more,
    });
  const day = (n) => {
    const d = new Date();
    d.setDate(d.getDate() + n);
    return [d.getFullYear(), d.getMonth() + 1, d.getDate()]
      .map((x) => String(x).padStart(2, "0"))
      .join("-");
  };
  const issue = (i) => request("/work/issues/" + i.key);
  const parent = await add("Parent", {
    typeId: typeOf("Story"),
    priority: "high",
    startDate: day(0),
    dueDate: day(6),
  });
  const second = await add("Second", {
    priority: "low",
    startDate: day(10),
    dueDate: day(16),
  });
  const undated = await add("Undated", { priority: "low" });
  const child = await add("Child", {
    typeId: types.find((t) => t.level < 0).id,
    parentId: parent.id,
  });
  const board = (await request("/work/boards")).find(
    (b) => b.projectKey === key,
  );
  await request(`/work/boards/${board.id}/sprints`, "POST", {
    name: "Sprint A",
    startsOn: day(0),
    endsOn: day(13),
  });
  const at = (tab, query = "") =>
    page.goto(`${base}/#work-project/${key}/${tab}${query}`);

  // The list in groups, which fold.
  await at("list");
  await page.getByLabel("Group By").selectOption("priority");
  const low = page.getByRole("button", { name: /Low 2$/ });
  await expect(low).toHaveAttribute("aria-expanded", "true");
  await low.click();
  await expect(page.locator(`tr[data-issue="${second.key}"]`)).toHaveCount(0);

  // The tree: a child stands under its parent and folds away with it.
  await page.getByLabel("Group By").selectOption("parent");
  const keys = page.locator("tr[data-issue]");
  await expect(keys.nth(0)).toBeVisible();
  const kids = page.getByRole("button", {
    name: `Child Issues of ${parent.key}`,
  });
  await expect(kids).toHaveAttribute("aria-expanded", "true");
  await kids.click();
  await expect(page.locator(`tr[data-issue="${child.key}"]`)).toHaveCount(0);

  // A summary is changed in place, and an issue is made below the list.
  await page
    .getByRole("button", { name: `change Summary of ${second.key}` })
    .click();
  await page.getByLabel(`Summary of ${second.key}`).fill("Second, renamed");
  await page.keyboard.press("Enter");
  await expect(page.getByText("Second, renamed")).toBeVisible();
  await page.getByRole("button", { name: "Create Issue in the List" }).click();
  await page
    .locator(".work-inline-create")
    .getByLabel("Type")
    .selectOption("Task");
  await page.getByLabel(/^Summary of the New/).fill("Made in the list");
  await page.keyboard.press("Enter");
  await expect(
    page.locator("tr[data-issue]", { hasText: "Made in the list" }),
  ).toHaveCount(1);

  // The query box says where a query is wrong, and a view keeps it.
  await page.getByLabel("Group By").selectOption("status");
  await page.getByRole("button", { name: "Query", exact: true }).click();
  const box = page.getByLabel("Query (WQL)");
  await expect(box).toHaveValue("statusCategory != Done");
  await box.fill("priorty = low");
  await page.getByRole("button", { name: "Search", exact: true }).click();
  await expect(page.locator(".wql-problem")).toContainText("at character 1)");
  await box.fill("priority = low ORDER BY key");
  await page.getByRole("button", { name: "Search", exact: true }).click();
  await expect(keys).toHaveCount(2);
  const name = "Low " + key;
  await page.getByRole("button", { name: "View Actions" }).click();
  await page.getByRole("menuitem", { name: "Save as New View" }).click();
  const form = page.getByRole("dialog", { name: "Save New View" });
  await form.getByLabel("Name").fill(name);
  await form.getByRole("button", { name: "Save View" }).click();
  await expect(page.getByLabel("View", { exact: true })).toContainText(name);
  await page.getByLabel("View", { exact: true }).selectOption("");
  await expect(page.getByLabel("Group By")).toHaveValue("");
  await expect(keys).toHaveCount(5);
  await page.getByLabel("View", { exact: true }).selectOption({ label: name });
  await expect(keys).toHaveCount(2);
  await expect(page.getByLabel("Group By")).toHaveValue("status");
  const saved = (await request("/work/filters")).find((f) => f.name === name);
  assert.equal(
    saved.wql,
    `project = ${key} AND (priority = low) ORDER BY status ASC, key`,
  );

  // Another address of the open list is followed, and rows move with the
  // keys while they stand by rank.
  await at("list", "?columns=rank,status&sort=rank&dir=asc");
  await expect(keys.first()).toHaveAttribute("data-issue", parent.key);
  await page
    .getByRole("button", { name: `Move ${second.key}` })
    .press("ArrowUp");
  await expect(keys.first()).toHaveAttribute("data-issue", second.key);

  // The timeline: a bar's end changes one date, the dot draws a link.
  await at("timeline");
  await page.getByLabel("Level").selectOption("0");
  const bar = (i) =>
    page
      .locator(".work-tl-bar", { hasText: "" })
      .and(page.getByRole("button", { name: new RegExp("^" + i.key + " ") }));
  await expect(bar(parent)).toBeVisible();
  const drag = async (from, x, y) => {
    await page.mouse.move(from.x, from.y);
    await page.mouse.down();
    await page.mouse.move(from.x + (x - from.x) / 2, y);
    await page.mouse.move(x, y);
    await page.mouse.up();
  };
  await bar(parent).scrollIntoViewIfNeeded();
  const b = await bar(parent).boundingBox();
  const right = { x: b.x + b.width - 3, y: b.y + b.height / 2 };
  await drag(right, right.x + 20, right.y);
  await expect.poll(async () => (await issue(parent)).dueDate).toBe(day(8));
  assert.equal((await issue(parent)).startDate, day(0));
  await expect(bar(parent)).toHaveAccessibleName(new RegExp(day(8)));
  const c = await bar(parent).boundingBox();
  const d = await bar(second).boundingBox();
  await drag(
    { x: c.x + c.width + 7, y: c.y + c.height / 2 },
    d.x + d.width / 2,
    d.y + d.height / 2,
  );
  await expect(bar(second)).toHaveAccessibleName(
    new RegExp("blocked by " + parent.key),
  );
  await expect(page.locator(".work-tl-sprint")).toContainText("Sprint A");
  await page.getByLabel("Show").selectOption("quarters");
  await expect(page.getByText(/^Q[1-4] \d{4}$/).first()).toBeVisible();

  // The calendar: an undated issue is dropped on a day and moved with keys.
  await at("calendar");
  await page.getByRole("button", { name: "Undated Issues" }).click();
  const list = page.getByRole("region", { name: "Undated Issues" });
  const cell = (n) =>
    page.locator(".work-cal-day").filter({
      has: page.locator(`time[datetime="${day(n)}"]`),
    });
  await list
    .getByRole("listitem")
    .filter({ hasText: undated.key })
    .dragTo(cell(0));
  await expect(cell(0).getByRole("link", { name: /Undated/ })).toBeVisible();
  assert.equal((await issue(undated)).dueDate, day(0));
  await expect(list.getByText(undated.key)).toHaveCount(0);
  await cell(0)
    .getByRole("link", { name: /Undated/ })
    .press("Shift+ArrowUp");
  await expect.poll(async () => (await issue(undated)).dueDate).toBe(day(-7));
  await cell(0).hover();
  await cell(0)
    .getByRole("button", { name: /^Create Issue Due/ })
    .click();
  const create = page.getByRole("dialog");
  await expect(create.getByLabel("Due Date")).toHaveValue(day(0));
  await create.getByLabel(/^Type/).fill("Task");
  await create.getByLabel(/^Type/).press("Enter");
  await create.getByLabel("Summary").fill("Made on a day");
  await create.getByRole("button", { name: "Create Issue" }).click();
  await expect(
    cell(0).getByRole("link", { name: /Made on a day/ }),
  ).toBeVisible();

  assert.deepEqual(errors, []);
  console.log("work views: ok");
} catch (e) {
  if (shots)
    await page.screenshot({ path: path.join(shots, "views-failed.png") });
  throw e;
} finally {
  await browser.close();
}
