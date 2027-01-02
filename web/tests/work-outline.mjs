import { chromium, expect as baseExpect } from "@playwright/test";
import assert from "node:assert/strict";
import crypto from "node:crypto";
import fs from "node:fs";
import path from "node:path";

// Initiatives and epics beside a board in a browser: the outline, a board
// for each level, an epic of another project, moving epics between
// initiatives by dragging and from the menu, creating at a level, and a
// phone. Use a fresh workspace: set WMI_BASE_URL and WMI_SETUP_TOKEN;
// WMI_BROWSER_EXECUTABLE picks the browser and WMI_SHOTS names a folder for
// screenshots, light and dark.
const expect = baseExpect.configure({ timeout: 15000 });
const base = process.env.WMI_BASE_URL;
const token = process.env.WMI_SETUP_TOKEN;
if (!base || !token)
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
const login = {
  username: "work-admin",
  password: crypto.randomBytes(18).toString("base64url"),
};
try {
  await request("/auth/setup", "POST", { setupToken: token, ...login });
  await request("/auth/login", "POST", login);
  const types = await request("/work/issue-types");
  const typeId = (n) => types.find((t) => t.name === n).id;
  for (const [key, name] of [
    ["SHOP", "Web Shop"],
    ["PAY", "Payments"],
  ])
    await request("/work/projects", "POST", {
      key,
      name,
      template: "software",
    });
  const add = (projectId, type, summary, parentId = "") =>
    request("/work/issues", "POST", {
      projectId,
      typeId: typeId(type),
      summary,
      parentId,
    });
  const fast = await add("SHOP", "Initiative", "Make checkout faster");
  const canada = await add("SHOP", "Initiative", "Open the shop in Canada");
  const redesign = await add("SHOP", "Epic", "Checkout redesign", fast.key);
  const saved = await add("PAY", "Epic", "Saved cards", fast.key);
  const access = await add("SHOP", "Epic", "Accessibility fixes");
  await add("SHOP", "Story", "One-page address form", redesign.key);
  await add("PAY", "Story", "Pay with a saved card", saved.key);

  const outline = page.getByRole("navigation", {
    name: "Initiatives and Epics",
  });
  const cards = page.locator(".work-board-card");
  const card = (text) => cards.filter({ hasText: text });
  const row = (text) => outline.getByRole("link", { name: text });
  const parentOf = async (key) =>
    (await request("/work/issues/" + key)).parent?.key ?? "";

  // The board opens on its issues as before, with the outline beside it.
  await page.goto(base + "/#work-project/SHOP/board");
  await expect(outline).toBeVisible();
  await expect(row("All Issues")).toHaveAttribute("aria-current", "page");
  await expect(row("Saved cards")).toBeVisible();

  // A level at a time, down and up again.
  await row("All Initiatives").click();
  await expect(cards).toHaveCount(2);
  await expect(card("Make checkout faster")).toContainText("0 of 2 done");
  await shot("initiatives");
  await card("Make checkout faster")
    .getByRole("link", { name: "Open Epic Board" })
    .click();
  await expect(cards).toHaveCount(2);
  await expect(card("Saved cards")).toContainText("PAY-");
  await shot("epics");
  await card("Saved cards")
    .getByRole("link", { name: "Open Issue Board" })
    .click();
  await expect(card("Pay with a saved card")).toHaveCount(1);
  await shot("issues");

  // A new issue in another project's epic is made in that project.
  const first = page.locator(".work-column").first();
  await first.getByRole("button", { name: /^Create Issue/ }).click();
  await first.getByLabel("Type").selectOption({ label: "Story" });
  await first.getByPlaceholder("Summary").fill("Remove a saved card");
  await first.getByRole("button", { name: "Create Story" }).click();
  await expect(card("Remove a saved card")).toContainText("PAY-");
  await page.goBack();
  await expect(card("Checkout redesign")).toHaveCount(1);

  // Another project's epic moves through its own workflow.
  await card("Saved cards")
    .getByRole("button", { name: /^Move To/ })
    .click();
  await page
    .getByRole("menuitem", { name: /^Move to/ })
    .first()
    .click();
  await expect
    .poll(async () => (await request("/work/issues/" + saved.key)).statusId)
    .not.toBe(saved.statusId);

  // Epics change initiative by dragging and from the card's menu.
  await row("Accessibility fixes").dragTo(row("Open the shop in Canada"));
  await expect.poll(() => parentOf(access.key)).toBe(canada.key);
  await card("Checkout redesign").dragTo(row("Open the shop in Canada"));
  await expect.poll(() => parentOf(redesign.key)).toBe(canada.key);
  await expect(card("Checkout redesign")).toHaveCount(0);
  await row("Open the shop in Canada").click();
  await card("Checkout redesign")
    .getByRole("button", { name: /^Move To/ })
    .click();
  await shot("menu");
  await page
    .getByRole("menuitem", { name: "Put in Make checkout faster" })
    .click();
  await expect.poll(() => parentOf(redesign.key)).toBe(fast.key);

  // Creating an epic puts it in the initiative.
  await first.getByRole("button", { name: /^Create Epic/ }).click();
  await first.getByPlaceholder("Summary").fill("Prices in dollars");
  await first.getByRole("button", { name: "Create Epic" }).click();
  await expect(card("Prices in dollars")).toHaveCount(1);
  await expect(row("Prices in dollars")).toBeVisible();

  // The Done column collapses to a strip that still takes cards. Each board
  // remembers it, and only a column of finished work can.
  const column = (name) => page.getByRole("group", { name: name + ":" });
  await expect(page.locator(".work-column-head [aria-expanded]")).toHaveCount(
    1,
  );
  const open = (await column("Done").boundingBox()).width;
  await page.getByRole("button", { name: "Collapse Done" }).click();
  const expand = page.getByRole("button", { name: "Expand Done" });
  await expect(expand).toBeFocused();
  const strip = (await column("Done").boundingBox()).width;
  assert.ok(strip < 60 && open > 150, `Done went from ${open} to ${strip}px`);
  await card("Prices in dollars").dragTo(column("Done"));
  await expect(column("Done")).toHaveAccessibleName("Done: 1 cards");
  await expect(card("Prices in dollars")).toHaveCount(0);
  await shot("collapsed");
  await page.reload();
  await expect(expand).toBeVisible();
  await row("All Initiatives").click();
  await expect(row("All Initiatives")).toHaveAttribute("aria-current", "page");
  await expect(expand).toBeVisible();
  await page.goBack();
  await expect(column("Done")).toHaveAccessibleName("Done: 1 cards");
  await column("Done").click({ position: { x: 20, y: 300 } });
  await expect(card("Prices in dollars")).toHaveCount(1);
  await page.getByRole("button", { name: "Collapse Done" }).click();
  await expand.press("Enter");
  await expect(card("Prices in dollars")).toHaveCount(1);
  await shot("expanded");

  // The details open beside the board, which stays.
  await page.getByRole("link", { name: "Details", exact: true }).click();
  await expect(page.locator(".work-panel")).toBeVisible();
  await expect(card("Prices in dollars")).toHaveCount(1);
  await shot("details");

  // A phone starts without the outline and keeps the path.
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto(base + "/#work-project/SHOP/board?in=" + fast.key);
  await page.reload();
  await expect(card("Saved cards")).toHaveCount(1);
  await expect(outline).toHaveCount(0);
  await shot("phone");
  await page
    .getByRole("button", { name: "Initiatives and Epics", exact: true })
    .click();
  await expect(outline).toBeVisible();
  await shot("phone-outline");
  const wide = await page.evaluate(
    () => document.documentElement.scrollWidth - window.innerWidth,
  );
  assert.ok(wide <= 1, `the phone page scrolls sideways by ${wide}px`);
  assert.deepEqual(errors, []);
  console.log("Initiatives and epics beside a board work");
} catch (e) {
  if (shots) await page.screenshot({ path: path.join(shots, "failure.png") });
  throw e;
} finally {
  await browser.close();
}
