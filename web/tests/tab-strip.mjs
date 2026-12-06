import { chromium, expect } from "@playwright/test";
import assert from "node:assert/strict";
import { fieldLabel } from "./support.mjs";

// Tab rows that do not fit: Identity & access and Backups at a laptop and
// a phone width. The row has no scrollbar of its own, a chevron appears
// only on the side with more tabs and scrolls the row, keyboard selection
// scrolls the selected tab fully into view with its underline, and the
// page never scrolls sideways. Run against a disposable server started
// with TLS=off: set WMI_BASE_URL and WMI_SETUP_TOKEN.
const base = process.env.WMI_BASE_URL;
const token = process.env.WMI_SETUP_TOKEN;
if (!base || !token)
  throw new Error(
    "Set WMI_BASE_URL and WMI_SETUP_TOKEN for a disposable test workspace",
  );
const browser = await chromium.launch({
  headless: true,
  ...(process.env.WMI_BROWSER_EXECUTABLE
    ? { executablePath: process.env.WMI_BROWSER_EXECUTABLE }
    : {}),
});
const page = await browser.newPage({ viewport: { width: 1024, height: 800 } });
const errors = [];
page.on("pageerror", (e) => errors.push(e.message));
async function shot(name) {
  const dir = process.env.WMI_SCREENSHOT_DIR;
  if (dir) await page.screenshot({ path: `${dir}/tab-strip-${name}.png` });
}
const strip = (label) =>
  page.locator(".tab-strip", {
    has: page.getByRole("tablist", { name: label }),
  });
// geometry reads the row: its scroll position and range, whether a
// scrollbar takes height, and where the selected tab sits.
const geometry = (label) =>
  strip(label).evaluate((s) => {
    const list = s.querySelector('[role="tablist"]');
    const tab = list.querySelector('[aria-selected="true"]');
    const l = list.getBoundingClientRect(),
      t = tab.getBoundingClientRect();
    return {
      scrollLeft: list.scrollLeft,
      overflow: list.scrollWidth - list.clientWidth,
      // Height the box loses to anything but its borders: a scrollbar.
      scrollbar:
        list.offsetHeight -
        list.clientHeight -
        parseFloat(getComputedStyle(list).borderTopWidth) -
        parseFloat(getComputedStyle(list).borderBottomWidth),
      tabInside: t.left >= l.left - 1 && t.right <= l.right + 1,
      underline: getComputedStyle(tab).borderBottomWidth,
    };
  });
const noSideways = () =>
  page.evaluate(
    () => document.documentElement.scrollWidth <= window.innerWidth + 1,
  );
try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel(fieldLabel("Username")).fill("tabs-admin");
  await page
    .getByLabel(fieldLabel("Password"))
    .fill("browser-tabs-password-2026");
  await page.getByRole("button", { name: "Create workspace" }).first().click();
  // Setup signs in; wait for the app before moving on.
  await expect(page.getByText("Workspace area")).toBeVisible({
    timeout: 30000,
  });

  for (const [hash, label] of [
    ["#Identity%20%26%20access", "Identity"],
    ["#Backups", "Backup sections"],
  ]) {
    await page.goto(base + "/" + hash);
    await page.reload();
    const name = label;
    const s = strip(name);
    await expect(s).toBeVisible();
    for (const width of [1024, 390]) {
      await page.setViewportSize({ width, height: 800 });
      await page.waitForTimeout(300);
      const g = await geometry(name);
      assert.equal(
        g.scrollbar,
        0,
        `${name} at ${width}: the row shows a scrollbar`,
      );
      assert.ok(
        await noSideways(),
        `${name} at ${width}: the page scrolls sideways`,
      );
      if (g.overflow <= 0) continue;
      // More tabs to the right only: one chevron, which scrolls the row.
      await expect(s.locator(".tab-scroll.after")).toBeVisible();
      await expect(s.locator(".tab-scroll.before")).toHaveCount(0);
      await s.locator(".tab-scroll.after").click();
      await expect
        .poll(async () => (await geometry(name)).scrollLeft)
        .toBeGreaterThan(0);
      await expect(s.locator(".tab-scroll.before")).toBeVisible();
      await shot(`${hash.slice(1, 9)}-${width}`);
      // The keyboard selects the last tab and brings it fully into view.
      await s.getByRole("tab", { selected: true }).focus();
      await page.keyboard.press("End");
      await expect
        .poll(async () => (await geometry(name)).tabInside)
        .toBe(true);
      assert.equal((await geometry(name)).underline, "2px");
      await expect(s.locator(".tab-scroll.after")).toHaveCount(0);
      // Home goes back to the first tab, also in view.
      await page.keyboard.press("Home");
      await expect
        .poll(async () => (await geometry(name)).tabInside)
        .toBe(true);
      await expect.poll(async () => (await geometry(name)).scrollLeft).toBe(0);
    }
    await page.setViewportSize({ width: 1024, height: 800 });
  }
  assert.deepEqual(errors, []);
  console.log(
    "Tab strip browser checks passed: no row scrollbar, chevrons only toward hidden tabs, chevron scrolling, keyboard selection scrolled into view with its underline, no sideways page scroll, in Identity & access and Backups at 1024 and 390 pixels.",
  );
} finally {
  await browser.close();
}
