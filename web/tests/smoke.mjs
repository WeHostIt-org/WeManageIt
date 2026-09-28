import { chromium } from "@playwright/test";
import assert from "node:assert/strict";
import path from "node:path";

// Run only against a fresh, dedicated test workspace. This creates test accounts.
const base = process.env.WMI_BASE_URL;
const token = process.env.WMI_SETUP_TOKEN;
if (!base || !token)
  throw new Error(
    "Set WMI_BASE_URL and WMI_SETUP_TOKEN for a fresh test workspace.",
  );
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
const password = "browser-test-password-2026";
try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel("Username", { exact: true }).fill("browser-admin");
  await page.getByLabel("Password", { exact: true }).fill(password);
  await page.getByRole("button", { name: "Create workspace" }).click();
  await page
    .getByRole("heading", { name: "A little more in control." })
    .waitFor();
  assert.equal(await page.getByText("Every fleet starts with one").count(), 1);
  if (process.env.WMI_SCREENSHOT_DIR)
    await page.screenshot({
      path: path.join(process.env.WMI_SCREENSHOT_DIR, "overview.png"),
      fullPage: true,
    });
  await page
    .getByRole("button", { name: "Connect environment", exact: true })
    .click();
  await page.getByLabel("Environment name").fill("Browser test engine");
  await page.getByLabel("Tags").fill("test, local");
  await page.getByRole("button", { name: "Save environment" }).click();
  await page.getByRole("dialog").waitFor({ state: "hidden" });
  await page
    .getByRole("navigation", { name: "Main navigation", exact: true })
    .getByRole("button", { name: /Environments/ })
    .click();
  await page.getByRole("heading", { name: "Browser test engine" }).waitFor();
  await page.getByRole("button", { name: "Edit Browser test engine" }).click();
  await page.getByLabel("Environment name").fill("Renamed engine");
  await page.getByRole("button", { name: "Save environment" }).click();
  await page.getByRole("heading", { name: "Renamed engine" }).waitFor();
  await page
    .getByRole("navigation", { name: "Main navigation", exact: true })
    .getByRole("button", { name: "Executions", exact: true })
    .click();
  await page
    .locator("summary")
    .filter({ hasText: "Execution settings" })
    .click();
  await page.getByLabel("Pause the queue; let running jobs finish").check();
  await page.getByRole("button", { name: "Save execution settings" }).click();
  await page
    .getByText(
      "Execution settings saved. Running jobs keep their existing time limit.",
    )
    .waitFor();
  await page
    .getByRole("navigation", { name: "Main navigation", exact: true })
    .getByRole("button", { name: "Compose stacks" })
    .click();
  await page.getByLabel("Project name").fill("browser-stack");
  await page.getByRole("button", { name: "Save definition" }).click();
  await page
    .getByText("Definition saved. Validate it before deploying.")
    .waitFor();
  await page.getByRole("button", { name: "Validate", exact: true }).click();
  await page
    .getByRole("dialog")
    .getByText("pending", { exact: true })
    .waitFor();
  await page.getByRole("button", { name: "Close dialog", exact: true }).click();
  // Leaving/reloading the page must not cancel accepted work.
  await page.reload();
  await page
    .getByRole("navigation", { name: "Main navigation", exact: true })
    .getByRole("button", { name: "Executions", exact: true })
    .click();
  await page.getByRole("cell", { name: "pending", exact: true }).waitFor();
  await page
    .getByRole("button", { name: "View execution", exact: true })
    .click();
  await page
    .getByRole("button", { name: "Cancel execution", exact: true })
    .click();
  await page
    .getByRole("button", { name: "Confirm cancellation", exact: true })
    .click();
  await page
    .getByRole("dialog")
    .getByText("cancelled", { exact: true })
    .waitFor();
  await page.getByRole("button", { name: "Close dialog", exact: true }).click();
  await page
    .locator("summary")
    .filter({ hasText: "Execution settings" })
    .click();
  await page.getByLabel("Pause the queue; let running jobs finish").uncheck();
  await page.getByRole("button", { name: "Save execution settings" }).click();
  await page
    .getByText(
      "Execution settings saved. Running jobs keep their existing time limit.",
    )
    .waitFor();
  await page.getByRole("cell", { name: "cancelled", exact: true }).waitFor();
  if (process.env.WMI_SCREENSHOT_DIR)
    await page.screenshot({
      path: path.join(process.env.WMI_SCREENSHOT_DIR, "executions.png"),
      fullPage: true,
    });
  await page
    .getByRole("navigation", { name: "Main navigation", exact: true })
    .getByRole("button", { name: "Compose stacks", exact: true })
    .click();
  await page.getByRole("button", { name: /browser-stack/ }).click();
  await page.getByRole("button", { name: "Forget stack" }).click();
  await page.getByRole("button", { name: "Confirm forget" }).click();
  await page
    .getByRole("button", { name: "Confirm forget" })
    .waitFor({ state: "hidden" });
  await page
    .getByRole("navigation", { name: "Administration", exact: true })
    .getByRole("button", { name: "Settings" })
    .click();
  await page.getByLabel("Workspace name").fill("Browser Test Workspace");
  await page.getByRole("button", { name: "Save settings" }).click();
  await page.getByText("Workspace settings saved.").waitFor();
  await page.getByLabel("New username").fill("browser-viewer");
  await page.getByLabel("Initial password").fill(password);
  await page.getByRole("button", { name: "Add user" }).click();
  await page.getByText("User created.").waitFor();
  await page
    .getByRole("navigation", { name: "Administration", exact: true })
    .getByRole("button", { name: "Activity" })
    .click();
  await page.getByRole("cell", { name: "user.create", exact: true }).waitFor();
  await page
    .getByRole("navigation", { name: "Main navigation", exact: true })
    .getByRole("button", { name: /Environments/ })
    .click();
  await page.getByRole("button", { name: "Forget Renamed engine" }).click();
  await page
    .getByRole("button", { name: "Forget environment", exact: true })
    .click();
  await page
    .getByRole("heading", { name: "Your first connection starts here" })
    .waitFor();
  await page.setViewportSize({ width: 390, height: 844 });
  await page.getByRole("button", { name: "Open navigation" }).click();
  await page
    .getByRole("navigation", { name: "Main navigation", exact: true })
    .getByRole("button", { name: "Overview" })
    .click();
  await page.waitForFunction(
    () => document.querySelector(".sidebar").getBoundingClientRect().right <= 0,
  );
  assert.ok(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= window.innerWidth,
    ),
    "Mobile page overflows",
  );
  if (process.env.WMI_SCREENSHOT_DIR)
    await page.screenshot({
      path: path.join(process.env.WMI_SCREENSHOT_DIR, "mobile.png"),
      fullPage: true,
    });
  await page.getByRole("button", { name: "Open navigation" }).click();
  await page.getByRole("button", { name: "Sign out" }).click();
  await page.getByLabel("Username", { exact: true }).fill("browser-viewer");
  await page.getByLabel("Password", { exact: true }).fill(password);
  await page.getByRole("button", { name: "Sign in", exact: true }).click();
  await page
    .getByRole("heading", { name: "A little more in control." })
    .waitFor();
  await page.setViewportSize({ width: 1440, height: 1000 });
  assert.equal(
    await page
      .getByRole("button", { name: "Connect environment", exact: true })
      .count(),
    0,
  );
  assert.equal(
    await page
      .getByRole("navigation", { name: "Main navigation", exact: true })
      .getByRole("button", { name: "Compose stacks" })
      .count(),
    0,
  );
  const denied = await page.evaluate(async () => {
    const r = await fetch("/api/settings", {
      method: "PUT",
      headers: { "Content-Type": "application/json", "X-WMI-Request": "1" },
      body: JSON.stringify({
        instanceName: "forbidden",
        refreshSeconds: 10,
        allowContainerRemoval: true,
      }),
    });
    return r.status;
  });
  assert.equal(denied, 403);
  const deniedJobs = await page.evaluate(
    async () => (await fetch("/api/jobs")).status,
  );
  assert.equal(deniedJobs, 403);
  assert.deepEqual(errors, []);
  console.log(
    "Browser smoke passed: setup, environment CRUD, Compose save/forget, persistent executions after reload, queue pause/resume, cancellation, settings, users, audit, mobile layout, sign-out, viewer authorization.",
  );
} finally {
  await browser.close();
}
