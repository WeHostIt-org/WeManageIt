// A dashboard's gadgets, its columns by dragging and with the keys, and the
// wallboard. Runs after work-layout.mjs on the same disposable workspace: set
// WMI_BASE_URL and WMI_TEST_PASSWORD_FILE; WMI_BROWSER_EXECUTABLE picks the
// browser and WMI_SHOTS names a folder for screenshots.
import { chromium, expect as baseExpect } from "@playwright/test";
import assert from "node:assert/strict";
import crypto from "node:crypto";
import fs from "node:fs";
import path from "node:path";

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
    "DB" +
    Array.from(crypto.randomBytes(3), (b) =>
      String.fromCharCode(65 + (b % 26)),
    ).join("");
  await request("/work/projects", "POST", {
    key,
    name: "Boards " + key,
    template: "scrum",
  });
  const task = (await request("/work/issue-types")).find(
    (t) => t.name === "Task",
  );
  for (const [summary, priority] of [
    ["One", "high"],
    ["Two", "high"],
    ["Three", "low"],
  ])
    await request("/work/issues", "POST", {
      projectId: key,
      typeId: task.id,
      summary,
      priority,
    });
  const query = "project = " + key;
  const gadget = (kind, more) => ({
    id: "",
    kind,
    title: "",
    filterId: "",
    wql: "",
    boardId: "",
    field: "",
    yField: "",
    days: 0,
    chart: "",
    limit: 0,
    column: 0,
    ...more,
  });
  const made = await request("/work/dashboards", "POST", {
    name: "Board " + key,
    description: "",
    shares: [],
    layout: "2",
    gadgets: [
      gadget("stats", { wql: query, field: "priority", chart: "donut" }),
      gadget("table", {
        wql: query,
        field: "status",
        yField: "priority",
        chart: "heat",
      }),
      gadget("text", { text: "Read **this** first.", column: 1 }),
    ],
  });
  const saved = async () =>
    (await request("/work/dashboards"))
      .find((d) => d.id === made.id)
      .gadgets.map((g) => g.kind + g.column)
      .join(" ");
  const open = "/#Work%20dashboards?dashboard=" + made.id;

  // A pie names every slice with its number, and a heat map keeps numbers.
  await page.goto(base + open);
  const pie = page.locator(".work-pie");
  await expect(pie.getByRole("listitem")).toHaveCount(2);
  await expect(pie).toContainText("2 (67%)");
  await expect(page.locator(".work-heat td").first()).toHaveText(/\d/);
  await expect(page.locator(".work-gadget strong")).toHaveText("this");

  // A gadget is dragged to another column, and moved with the keys.
  const columns = page.locator(".work-gadget-column");
  const grip = (name) => page.getByRole("button", { name: "Move " + name });
  await grip("Statistics").dragTo(columns.nth(1).getByText("first."));
  await expect(columns.nth(1).locator(".work-gadget")).toHaveCount(2);
  await expect.poll(saved).toBe("table0 stats1 text1");
  await grip("Text").press("ArrowUp");
  await expect.poll(saved).toBe("table0 text1 stats1");
  await expect(grip("Text")).toBeFocused();
  await grip("Text").press("ArrowLeft");
  await expect.poll(saved).toBe("text0 table0 stats1");
  await page.getByLabel("Layout").selectOption("3");
  await expect(columns).toHaveCount(3);
  await expect(columns.nth(2)).toContainText("Drag a gadget here.");

  // Words and links are written in the editor.
  await page.getByRole("button", { name: "Edit Dashboard" }).click();
  const form = page.getByRole("dialog");
  await form.getByLabel("New Gadget").selectOption("links");
  await form.getByRole("button", { name: "Add Gadget" }).click();
  await form.getByRole("button", { name: "Add Link" }).click();
  await form.getByLabel("Label of Link 1").fill("Handbook");
  await form.getByLabel("Address of Link 1").fill("https://example.org/book");
  await form.getByRole("button", { name: "Save Dashboard" }).click();
  await expect(page.getByRole("link", { name: "Handbook" })).toHaveAttribute(
    "href",
    "https://example.org/book",
  );

  // The wallboard leaves only the gadgets, and Escape ends it.
  await page.getByRole("button", { name: "Wallboard", exact: true }).click();
  await expect(
    page.getByRole("heading", { name: "Board " + key }),
  ).toBeVisible();
  await expect(page.getByLabel("Layout")).toBeHidden();
  await expect(grip("Text")).toHaveCount(0);
  await expect(pie).toBeVisible();
  if (shots) await page.screenshot({ path: path.join(shots, "wallboard.png") });
  assert.match(page.url(), /wall=true/);
  await page.keyboard.press("Escape");
  await expect(page.getByLabel("Layout")).toBeVisible();

  // The new search fields are found.
  const found = await request(
    "/work/search?wql=" +
      encodeURIComponent(`${query} AND creator = currentUser() AND votes = 0`),
  );
  assert.equal((found.items ?? found.issues ?? found).length, 3);

  assert.deepEqual(errors, []);
  console.log("work dashboards: ok");
} catch (e) {
  if (shots)
    await page.screenshot({ path: path.join(shots, "dashboards-failed.png") });
  throw e;
} finally {
  await browser.close();
}
