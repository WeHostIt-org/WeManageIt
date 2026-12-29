import { chromium, expect as baseExpect } from "@playwright/test";
import assert from "node:assert/strict";
import crypto from "node:crypto";
import fs from "node:fs";
import path from "node:path";

// Planning in Work: grouping and folding a board, creating issues in a
// column and a sprint, moving several backlog issues, splitting one, Create
// Another, and an issue's custom fields, activity and time. Runs after
// work-layout.mjs on the same disposable workspace: set WMI_BASE_URL and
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
    name: "Planning " + key,
    template: "scrum",
  });
  const types = await request("/work/issue-types");
  const typeId = types.find((t) => t.name === "Task").id;
  const add = (summary, more) =>
    request("/work/issues", "POST", {
      projectId: key,
      typeId,
      summary,
      ...more,
    });
  await add("One", { priority: "high" });
  await add("Two", { priority: "low" });
  await add("Three", { priority: "low" });
  const room = "Room " + key;
  await request("/work/fields", "POST", {
    name: room,
    type: "text",
  });
  const board = (await request("/work/boards")).find(
    (b) => b.projectKey === key,
  );
  const sprint = await request(`/work/boards/${board.id}/sprints`, "POST", {
    name: "Sprint A",
    goal: "",
    startsOn: "",
    endsOn: "",
    capacity: null,
    version: 0,
  });

  // The backlog: an issue is created in the sprint, two are moved into it
  // together, one goes to the top, and one is split.
  await page.goto(`${base}/#work-project/${key}/backlog`);
  await page.getByRole("button", { name: "Create Issue in Sprint A" }).click();
  // The type is asked for, and nothing is made without it.
  const inline = page.locator(".work-inline-create");
  await expect(inline.getByLabel("Type")).toBeFocused();
  await expect(inline.getByLabel("Type")).toHaveValue("");
  await page.getByLabel("Summary of the New").fill("Four");
  await page.keyboard.press("Enter");
  await expect(inline.getByRole("alert")).toHaveText("Choose a type.");
  if (shots)
    await page.screenshot({ path: path.join(shots, "inline-type.png") });
  await inline.getByLabel("Type").selectOption("Task");
  await page.getByLabel("Summary of the New").focus();
  await page.keyboard.press("Enter");
  const row = (n) =>
    page.locator(".work-backlog-list > li").filter({
      has: page.getByRole("link", { name: `${key}-${n}`, exact: true }),
    });
  await expect(row(4)).toBeVisible();
  for (const n of [2, 3]) await row(n).getByRole("checkbox").check();
  await page.getByLabel("Move Selected To").selectOption("Sprint A");
  await expect(page.getByText("2 selected")).toHaveCount(0);
  const order = async () =>
    (await request(`/work/boards/${board.id}/backlog`)).sprints[0].items.map(
      (i) => i.key,
    );
  await expect.poll(async () => (await order()).length).toBe(3);
  const last = (await order())[2];
  const menu = (k, item) =>
    page
      .locator(".work-backlog-list > li")
      .filter({ has: page.getByRole("link", { name: k, exact: true }) })
      .getByRole("button", { name: /actions/i })
      .click()
      .then(() => page.getByRole("menuitem", { name: item }).click());
  await menu(last, "Move to Top");
  await expect.poll(async () => (await order())[0]).toBe(last);
  await menu(key + "-2", "Split Issue");
  await page
    .getByRole("textbox", { name: "New Issues" })
    .fill("Two, part b\n\nTwo, part c");
  await page.getByRole("button", { name: "Split Issue" }).click();
  await expect(page.getByRole("dialog")).toHaveCount(0);
  await expect(row(6)).toContainText("Two, part c");
  assert.equal((await order()).length, 5);
  assert.equal((await request(`/work/issues/${key}-5`)).priority, "low");

  // The board: a new issue stands in the column and the swimlane that it is
  // created in, and a swimlane folds away.
  await request(`/work/sprints/${sprint.id}/start`, "POST", {
    version: (await request(`/work/sprints/${sprint.id}`)).version,
  });
  await page.goto(`${base}/#work-project/${key}/board`);
  await page.getByLabel("Group By").selectOption("priority");
  const lane = page.getByRole("region", { name: "Low" });
  await lane
    .getByRole("button", { name: "Create Issue in In Progress, Low" })
    .click();
  await inline.getByLabel("Type").selectOption("Bug");
  await page.getByLabel("Summary of the New").fill("Made here");
  await page.keyboard.press("Enter");
  await expect(
    lane.getByRole("group", { name: /^In Progress/ }).getByText("Made here"),
  ).toBeVisible();
  const fold = lane.getByRole("button", { name: /^Low/ });
  await fold.click();
  await expect(fold).toHaveAttribute("aria-expanded", "false");
  await expect(lane.getByText("Made here")).toBeHidden();

  // Create Another keeps the form open for the next one.
  await page
    .getByRole("banner")
    .getByRole("button", { name: "Create Issue" })
    .click();
  const form = page.getByRole("dialog");
  await form.getByLabel("Create Another").check();
  await form.getByLabel("Summary").fill("No type");
  await expect(
    form.getByRole("button", { name: "Create Issue" }),
  ).toBeDisabled();
  await form.getByLabel(/^Type/).fill("Story");
  await form.getByLabel(/^Type/).press("Enter");
  for (const summary of ["First of two", "Second of two"]) {
    await form.getByLabel("Summary").fill(summary);
    await form.getByRole("button", { name: "Create Issue" }).click();
    await expect(form.getByRole("status")).toContainText(summary);
    await expect(form.getByLabel("Summary")).toHaveValue("");
  }
  await form.getByRole("button", { name: "Cancel" }).click();

  // An issue: its custom field is changed in place, logged work fills the
  // time bar, and All reads comments and changes together.
  await request(`/work/issues/${key}-1/comments`, "POST", {
    body: "Said so",
    visibility: "internal",
  });
  await request(`/work/issues/${key}-1/worklogs`, "POST", { minutes: 90 });
  await page.goto(`${base}/#work/${key}-1`);
  await page.getByRole("button", { name: /^Show \d+ More Fields/ }).click();
  await page.getByRole("button", { name: `Edit ${room}` }).click();
  await page.getByLabel(room, { exact: true }).fill("B12");
  await page.keyboard.press("Enter");
  await expect(
    page.locator(".work-details").getByText("B12", { exact: true }),
  ).toBeVisible();
  await expect(page.getByText("1h 30m logged")).toBeVisible();
  await page.getByRole("tab", { name: "All", exact: true }).click();
  const lines = page.locator(".work-history > li");
  await expect(lines.first()).toContainText("created the issue");
  await expect(page.locator(".work-history")).toContainText("Said so");
  await page.getByRole("button", { name: "Oldest First" }).click();
  await expect(lines.last()).toContainText("created the issue");

  // The issue's own keys: assign to me, then stop and start watching.
  await page.keyboard.press("i");
  await expect
    .poll(async () => (await request(`/work/issues/${key}-1`)).assigneeId)
    .not.toBe("");
  const watching = (await request(`/work/issues/${key}-1`)).watching;
  await page.keyboard.press("w");
  await expect
    .poll(async () => (await request(`/work/issues/${key}-1`)).watching)
    .toBe(!watching);

  // A pinned field comes first, and the voters are listed.
  await page.getByRole("button", { name: "Pin Fields" }).click();
  const pins = page.getByRole("dialog", { name: "Pin Fields" });
  await pins.getByLabel("Due Date", { exact: true }).check();
  await pins.getByRole("button", { name: "Save" }).click();
  await expect(page.locator(".work-details dt").first()).toHaveText("Due Date");
  await page.getByRole("button", { name: "Pin Fields" }).click();
  await pins.getByLabel("Due Date", { exact: true }).uncheck();
  await pins.getByRole("button", { name: "Save" }).click();
  await request(`/work/issues/${key}-1/vote`, "POST");
  await page
    .locator(".work-issue-actions [aria-haspopup='menu']")
    .last()
    .click();
  await page.getByRole("menuitem", { name: "Show Voters" }).click();
  const voters = page.getByRole("dialog", { name: `Voters of ${key}-1` });
  await expect(voters.getByRole("listitem")).toHaveCount(1);
  await page.keyboard.press("Escape");

  // A child issue is changed in its parent's list, and the backlog shows
  // the work of each person in the sprint.
  const story = types.find((t) => t.name === "Story").id;
  const parent = await add("Parent story", { typeId: story });
  const childType = types.find((t) => t.level < 0 || t.name === "Sub-task").id;
  const kid = await add("Child task", {
    typeId: childType,
    parentId: parent.id,
  });
  await page.goto(`${base}/#work/${parent.key}`);
  await page
    .getByRole("button", {
      name: new RegExp(`change status of ${kid.key}`, "i"),
    })
    .click();
  await page
    .getByLabel(new RegExp(`^status of ${kid.key}`, "i"))
    .selectOption({ label: "In Progress" });
  await page.keyboard.press("Enter");
  await expect
    .poll(async () => (await request(`/work/issues/${kid.key}`)).statusName)
    .toBe("In Progress");
  await page.goto(`${base}/#work-project/${key}/backlog`);
  await page.getByText("Work per Person").first().click();
  await expect(
    page
      .locator(".work-per-person")
      .first()
      .getByText(/\d+ issues?/)
      .first(),
  ).toBeVisible();

  // The board takes the whole window with Z, and gives it back.
  await page.goto(`${base}/#work-project/${key}/board`);
  const side = page.locator(".sidebar");
  await expect(page.getByRole("button", { name: "Full Screen" })).toBeVisible();
  await page.keyboard.press("z");
  await expect(side).toBeHidden();
  await expect(page.getByRole("button", { name: "Full Screen" })).toBeVisible();
  await page.getByRole("button", { name: "Full Screen" }).click();
  await expect(side).toBeVisible();

  // Epics and sub-tasks are no cards: an epic is a row of the board with its
  // progress, and a card lists its sub-tasks.
  const four = await request(`/work/issues/${key}-4`);
  await add("Under four", { typeId: childType, parentId: four.id });
  const epicType = types.find((t) => t.name === "Epic").id;
  const epic = await add("Backups that restore", { typeId: epicType });
  await add("Epic with nothing yet", { typeId: epicType });
  const drill = await add("Restore drill", {
    parentId: epic.id,
    labels: ["backups"],
  });
  const epicBoard = (await request("/work/boards")).find(
    (b) => b.projectKey === key,
  );
  const { sprint: active } = await request(
    `/work/boards/${epicBoard.id}/cards`,
  );
  if (active)
    await request(`/work/sprints/${active.id}/issues`, "POST", {
      add: [drill.key],
    });
  await page.reload();
  const cards = page.locator(".work-board-card");
  await expect(cards.filter({ hasText: "Restore drill" })).toHaveCount(1);
  await expect(
    page.getByRole("listitem", { name: /Under four|nothing yet|that restore/ }),
  ).toHaveCount(0);
  // Labels show by default, between the card's name and its key.
  const drillCard = cards.filter({ hasText: "Restore drill" });
  const top = async (l) => (await l.boundingBox()).y;
  const label = await top(drillCard.getByText("backups", { exact: true }));
  assert.ok(label > (await top(drillCard.getByText("Restore drill"))));
  assert.ok(label < (await top(drillCard.locator(".work-key"))));
  await cards
    .filter({ hasText: `${key}-4` })
    .getByText("0 of 1 child issues done")
    .click();
  await expect(page.getByRole("link", { name: "Under four" })).toBeVisible();
  await page.getByLabel("Group By").selectOption("epic");
  const epicRow = page.getByRole("region", { name: /Backups that restore/ });
  await expect(epicRow.getByText("0 of 1 done")).toBeVisible();
  await expect(epicRow.locator(".work-board-card")).toHaveCount(1);
  await expect(epicRow.getByRole("link", { name: epic.key })).toHaveCount(1);
  if (shots)
    await page.screenshot({ path: path.join(shots, "board-epics.png") });
  await page.getByLabel("Group By").selectOption("none");

  // Board Settings: titles, columns and the foot take the whole width, and a
  // column's fields stay inside its card (#36).
  await page.getByRole("button", { name: "Board Actions" }).click();
  await page.getByRole("menuitem", { name: "Board Settings" }).click();
  const settings = page.getByRole("dialog", { name: "Board Settings" });
  await settings.getByRole("button", { name: "Add Quick Filter" }).click();
  if (shots)
    await page.screenshot({ path: path.join(shots, "board-settings.png") });
  const layout = await settings.evaluate((d) => {
    const box = (e) => e.getBoundingClientRect();
    const form = box(d.querySelector(".work-form"));
    return {
      narrow: [...d.querySelectorAll(".work-form > h3")]
        .filter((e) => box(e).width < form.width - 1)
        .map((e) => e.textContent),
      foot: box(d.querySelector(".form-actions")).width >= form.width,
      out: [...d.querySelectorAll(".work-board-column")].filter((c) =>
        [...c.querySelectorAll("input, select, button")].some(
          (e) => box(e).right > box(c).right || box(e).left < box(c).left,
        ),
      ).length,
      columns: d.querySelectorAll(".work-board-column").length,
    };
  });
  assert.ok(layout.columns >= 2);
  assert.deepEqual(layout.narrow, []);
  assert.equal(layout.out, 0);
  assert.ok(layout.foot);
  if (shots)
    for (const [i, y] of [500, 1100, 1700, 9999].entries()) {
      await settings.evaluate((d, top) => d.scrollTo(0, top), y);
      await page.screenshot({
        path: path.join(shots, `board-settings-${i + 1}.png`),
      });
    }
  await settings.getByRole("button", { name: "Cancel" }).click();

  // A column takes a colour from Board Settings.
  await page.getByRole("button", { name: "Board Actions" }).click();
  await page.getByRole("menuitem", { name: "Board Settings" }).click();
  await settings.getByLabel("Column Colour").first().selectOption("violet");
  await settings.getByRole("button", { name: "Save Board" }).click();
  await expect(page.locator(".work-column.work-tint-violet")).toHaveCount(1);

  // A starred board is in the sidebar.
  const views = page
    .getByRole("navigation", { name: "Starred Views" })
    .getByRole("button", { name: new RegExp(key) });
  await expect(views).toHaveCount(0);
  await page
    .getByRole("button", { name: /^Star / })
    .last()
    .click();
  await expect(views).toHaveCount(1);
  // Left as it was found, for the next run.
  await page
    .getByRole("button", { name: /^Unstar / })
    .last()
    .click();
  await expect(views).toHaveCount(0);

  assert.deepEqual(errors, []);
  console.log("work planning: ok");
} catch (e) {
  if (shots)
    await page.screenshot({ path: path.join(shots, "planning-failed.png") });
  throw e;
} finally {
  await browser.close();
}
