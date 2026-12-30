import { chromium, expect } from "@playwright/test";
import assert from "node:assert/strict";
import { createWorkspace, fieldLabel } from "./support.mjs";

// The diagram viewer and the "?" beside page titles, against the real
// server: a click on a guide's diagram opens it larger, where the wheel,
// the buttons, the keys and dragging zoom and move it, and Escape puts
// focus back; and every page of a workspace has one "?" by its title that
// leads to its guide. WMI_SCREENSHOTS saves screenshots there.
const base = process.env.WMI_BASE_URL,
  token = process.env.WMI_SETUP_TOKEN,
  shots = process.env.WMI_SCREENSHOTS;
if (!base || !token)
  throw new Error("Set WMI_BASE_URL and WMI_SETUP_TOKEN of a disposable Core");
const browser = await chromium.launch({
  headless: true,
  ...(process.env.WMI_BROWSER_EXECUTABLE
    ? { executablePath: process.env.WMI_BROWSER_EXECUTABLE }
    : {}),
});
const page = await browser.newPage({ viewport: { width: 1440, height: 1000 } });
const errors = [];
page.on("pageerror", (e) => errors.push(e.message));
const shot = (name) =>
  shots && page.screenshot({ path: `${shots}/diagram-${name}.png` });
try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel(fieldLabel("Username")).fill("viewer-admin");
  await page.getByLabel(fieldLabel("Password")).fill("browser-diagrams-2026");
  await createWorkspace(page);

  // A page without an explanation has a "?" that opens its guide.
  await page.goto(base + "/#Incidents");
  const guide = page.getByRole("link", {
    name: "Help: open the guide for this page",
  });
  await expect(
    page.getByRole("heading", { name: "Incidents", level: 1 }),
  ).toBeVisible();
  await expect(guide).toBeVisible();
  await shot("incidents");
  await guide.click();
  await expect(page.locator("#wiki-title, .wiki h1").first()).toContainText(
    "Incidents",
  );
  // One that has an explanation shows its "?" alone, unless help shows in
  // place.
  for (const [hash, title] of [
    ["Build%20runners", "Build Runners"],
    ["Alerts", "Alerts"],
    ["AI%20usage", "AI Usage"],
  ]) {
    await page.goto(base + "/#" + hash);
    const h1 = page.getByRole("heading", { level: 1 }).filter({
      hasText: title,
    });
    await expect(h1.first()).toBeVisible();
    const marks = await page.evaluate(
      () =>
        [...document.querySelectorAll("h1 > .help-tip, .page-guide")].filter(
          (el) => el.checkVisibility() && el.getClientRects().length,
        ).length,
    );
    assert.equal(marks, 1, `${title} has ${marks} "?" beside its title`);
  }
  await shot("title");
  console.log('ok  page titles have one "?" that leads to their guide');

  // The viewer.
  await page.goto(base + "/#wiki/introduction");
  const open = page.getByRole("button", { name: /^Enlarge: Diagram/ }).first();
  await expect(open).toBeVisible({ timeout: 20000 });
  await open.scrollIntoViewIfNeeded();
  const drawn = await open.locator("img").boundingBox();
  assert.ok(
    drawn.width > 200 && drawn.height > 100,
    `the diagram is drawn ${drawn.width} by ${drawn.height} in the page`,
  );
  await open.hover();
  await shot("page");
  await open.click();
  const viewer = page.getByRole("dialog", { name: /^Diagram/ });
  await expect(viewer).toBeVisible();
  assert.match(
    await viewer.evaluate((el) => getComputedStyle(el).backgroundColor),
    /^rgb\(/,
    "the page shows through the viewer",
  );
  const img = viewer.locator("img");
  const box = () => img.boundingBox();
  const area = await viewer.locator(".diagram-viewer-area").boundingBox();
  const fitted = await box();
  const popup = await viewer.boundingBox();
  const window = page.viewportSize();
  assert.ok(
    popup.x > 0 &&
      popup.y > 0 &&
      Math.abs(popup.x * 2 + popup.width - window.width) < 20 &&
      Math.abs(popup.y * 2 + popup.height - window.height) < 3,
    "the viewer is not a popup in the middle of the screen",
  );
  assert.ok(
    fitted.x >= area.x &&
      fitted.y >= area.y &&
      fitted.x + fitted.width <= area.x + area.width &&
      fitted.y + fitted.height <= area.y + area.height,
    "the whole diagram does not show at first",
  );
  await shot("viewer");
  const at = { x: area.x + 300, y: area.y + 300 };
  await page.mouse.move(at.x, at.y);
  await page.mouse.wheel(0, -200);
  await expect
    .poll(async () => (await box()).width)
    .toBeGreaterThan(fitted.width * 1.2);
  const zoomed = await box();
  // The spot under the pointer stayed there.
  assert.ok(
    Math.abs(
      (at.x - zoomed.x) / zoomed.width - (at.x - fitted.x) / fitted.width,
    ) < 0.01,
    "the wheel did not zoom at the pointer",
  );
  await page.mouse.down();
  await page.mouse.move(at.x + 80, at.y + 40, { steps: 4 });
  await page.mouse.up();
  const moved = await box();
  assert.ok(
    Math.abs(moved.x - zoomed.x - 80) < 2 &&
      Math.abs(moved.y - zoomed.y - 40) < 2,
    "dragging did not move the diagram",
  );
  await page.keyboard.press("0");
  await expect
    .poll(async () => Math.round((await box()).width))
    .toBe(Math.round(fitted.width));
  await page.keyboard.press("ArrowRight");
  await expect
    .poll(async () => Math.round((await box()).x))
    .toBe(Math.round(fitted.x) - 60);
  await viewer.getByRole("button", { name: "Zoom In" }).click();
  await viewer.getByRole("button", { name: "Fit" }).click();
  await viewer
    .getByRole("button", { name: "Full Screen", exact: true })
    .click();
  await viewer.getByRole("button", { name: "Exit Full Screen" }).click();
  await expect(
    viewer.getByRole("button", { name: "Full Screen", exact: true }),
  ).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(viewer).toHaveCount(0);
  await expect(open).toBeFocused();
  console.log("ok  a diagram opens larger, zooms, moves and closes");

  await page.setViewportSize({ width: 390, height: 844 });
  await open.click();
  await expect(viewer.getByRole("button", { name: "Close" })).toBeInViewport();
  await shot("phone");
  assert.deepEqual(errors, []);
} catch (e) {
  if (process.env.WMI_FAILURE_SCREENSHOT)
    await page.screenshot({ path: process.env.WMI_FAILURE_SCREENSHOT });
  throw e;
} finally {
  await browser.close();
}
