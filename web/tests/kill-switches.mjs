import { chromium, expect as baseExpect } from "@playwright/test";
import assert from "node:assert/strict";
import { fieldLabel, createWorkspace } from "./support.mjs";

// Kill Switches against the real server (docs/KILL-SWITCHES.md): Kill All
// takes two presses, the banner on every page, the reason afterwards, a
// reason needed to turn things back on, one switch by itself, the log, and
// the page at 390 px without sideways scrolling.
const base = process.env.WMI_BASE_URL,
  token = process.env.WMI_SETUP_TOKEN;
if (!base || !token)
  throw new Error("Set WMI_BASE_URL and WMI_SETUP_TOKEN for a test workspace");
const browser = await chromium.launch({
  headless: true,
  ...(process.env.WMI_BROWSER_EXECUTABLE
    ? { executablePath: process.env.WMI_BROWSER_EXECUTABLE }
    : {}),
});
const expect = baseExpect.configure({ timeout: 20000 });
const errors = [];
const page = await browser.newPage({ viewport: { width: 1440, height: 1000 } });
page.on("pageerror", (e) => errors.push(e.message));
const shot = (name) =>
  process.env.WMI_TEST_OUT
    ? page.screenshot({
        path: `${process.env.WMI_TEST_OUT}/${name}.png`,
        fullPage: true,
      })
    : undefined;
try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel(fieldLabel("Username")).fill("kill-admin");
  await page.getByLabel(fieldLabel("Password")).fill("browser-kill-password-1");
  await createWorkspace(page);
  await page.goto(base + "/#" + encodeURIComponent("Kill Switches"));
  const kill = page.getByRole("button", { name: /Kill All|Press Again/ });
  await expect(kill).toContainText("Kill All");
  await shot("kill-idle");

  // One press arms it, and it resets by itself.
  await kill.click();
  await expect(kill).toContainText("Press Again");
  await shot("kill-armed");
  await expect(kill).toContainText("Kill All", { timeout: 8000 });
  const banner = page.locator(".kill-banner");
  await expect(banner).toHaveCount(0);

  await kill.click();
  await kill.click();
  await expect(
    page.getByRole("heading", { name: "Everything Is Stopped" }),
  ).toBeVisible();
  await expect(banner).toContainText("Kill All is on.");
  await expect(banner).toContainText("kill-admin");
  await expect(page.getByText("Reason Needed", { exact: true })).toBeVisible();
  await shot("kill-on");
  await page.getByLabel("What Happened?").fill("Browser test");
  await page.getByRole("button", { name: "Save Reason" }).click();
  await expect(page.getByText("Reason Saved")).toBeVisible();
  await expect(page.getByText("Reason Needed", { exact: true })).toHaveCount(0);

  // The banner follows to other pages.
  await page.goto(base + "/#Overview");
  await expect(banner).toBeVisible();
  await banner.getByRole("link", { name: "Open Kill Switches" }).click();

  // One switch back on, then the rest.
  await page.getByRole("button", { name: "Turn Agent Jobs Back On" }).click();
  const dialog = page.getByRole("dialog", { name: "Turn These Back On?" });
  await expect(dialog.getByRole("checkbox")).toHaveCount(3);
  await shot("kill-resume");
  await dialog.getByRole("button", { name: "Turn 1 Back On" }).click();
  await expect(dialog).toHaveCount(0);
  await expect(banner).toContainText("AI and Automations are stopped");
  await page
    .getByRole("button", { name: "Turn Back On…", exact: true })
    .first()
    .click();
  await dialog.getByRole("button", { name: "Turn 2 Back On" }).click();
  await expect(banner).toHaveCount(0);
  await expect(kill).toContainText("Kill All");

  // A switch Kill All leaves alone works by itself.
  await page.getByRole("button", { name: "Stop Cloud Changes" }).click();
  await expect(
    page.getByRole("button", { name: "Turn Cloud Changes Back On" }),
  ).toBeVisible();
  await expect(banner).toHaveCount(0);
  await expect(page.getByText("Kill All Turned On")).toBeVisible();

  await page.setViewportSize({ width: 390, height: 844 });
  await page.reload();
  await expect(kill).toBeVisible();
  const wide = await page.evaluate(
    () => document.documentElement.scrollWidth - innerWidth,
  );
  assert.ok(wide <= 0, `scrolls sideways by ${wide}px at 390px`);
  await shot("kill-phone");
  assert.deepEqual(errors, []);
  console.log("Kill Switches: passed");
} finally {
  await browser.close();
}
