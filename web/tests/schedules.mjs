import { chromium, expect } from "@playwright/test";
import { spawn } from "node:child_process";
import assert from "node:assert/strict";
import path from "node:path";
import { fieldLabel } from "./support.mjs";

// Use a fresh dedicated database/workspace. Optional executable mode starts the server itself.
const base = process.env.WMI_BASE_URL;
if (!base) throw new Error("Set WMI_BASE_URL for a disposable test workspace");
let server;
let token = process.env.WMI_SETUP_TOKEN;
if (process.env.WMI_SERVER_EXECUTABLE) {
  server = spawn(process.env.WMI_SERVER_EXECUTABLE, [], {
    env: process.env,
    windowsHide: true,
    stdio: ["ignore", "pipe", "pipe"],
  });
  token = await new Promise((resolve, reject) => {
    let output = "";
    const timeout = setTimeout(
      () => reject(new Error("Server startup timed out")),
      30000,
    );
    server.on("exit", (code) => {
      clearTimeout(timeout);
      reject(new Error(`Server exited ${code}`));
    });
    server.on("error", (error) => {
      clearTimeout(timeout);
      reject(error);
    });
    server.stderr.on("data", (data) => {
      output += data;
      const match = output.match(
        /setup token \(required only once\): ([a-f0-9]+)/,
      );
      if (match && output.includes("listening")) {
        clearTimeout(timeout);
        resolve(match[1]);
      }
    });
  });
}
if (!token) throw new Error("Set WMI_SETUP_TOKEN or WMI_SERVER_EXECUTABLE");
const browser = await chromium.launch({
  headless: true,
  ...(process.env.WMI_BROWSER_EXECUTABLE
    ? { executablePath: process.env.WMI_BROWSER_EXECUTABLE }
    : {}),
});
const context = await browser.newContext({
  viewport: { width: 1440, height: 1100 },
});
const page = await context.newPage();
const errors = [];
page.on("pageerror", (e) => errors.push(e.message));
async function api(route, method = "GET", data) {
  const r = await context.request.fetch(base + "/api" + route, {
    method,
    data,
    headers: { "X-WMI-Request": "1" },
  });
  assert.ok(r.ok(), `${method} ${route}: ${r.status()} ${await r.text()}`);
  return r.json();
}
const navigation = () =>
  page.getByRole("navigation", { name: "Main navigation", exact: true });
// Schedules is in the Automation area; open the area first if needed.
async function openAutomation(name) {
  const button = navigation().getByRole("button", { name, exact: true });
  if (!(await button.isVisible())) {
    await page.getByRole("button", { name: /Workspace area:/ }).click();
    await page
      .getByRole("navigation", { name: "Workspace areas" })
      .getByRole("button", { name: /^Automation/ })
      .click();
  }
  await button.click();
}
try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel(fieldLabel("Username")).fill("schedule-browser-admin");
  await page
    .getByLabel(fieldLabel("Password"))
    .fill("browser-schedule-password-2026");
  await page.getByRole("button", { name: "Create workspace" }).first().click();
  await page
    .getByRole("heading", { name: "Operations Overview", exact: true })
    .waitFor();
  await api("/jobs/settings", "PUT", {
    concurrency: 2,
    timeoutMinutes: 5,
    paused: true,
  });
  await openAutomation("Schedules");
  await expect(
    page.getByText("Create a Procedure, Flow or Action First", { exact: true }),
  ).toBeVisible();
  const procedure = await api("/procedures", "POST", {
    name: "Nightly image refresh",
    description: "Test workflow",
    webhook: false,
    stages: [
      {
        name: "Refresh",
        steps: [
          {
            action: "image.pull",
            targets: [],
            tags: ["schedule-test"],
            image: "alpine:latest",
          },
        ],
      },
    ],
  });
  await page.reload();
  await openAutomation("Schedules");
  await page
    .getByRole("button", { name: "New Schedule", exact: true })
    .first()
    .click();
  await page
    .getByLabel(fieldLabel("Schedule name"))
    .fill("Nightly production refresh");
  await page.getByLabel(fieldLabel("Timezone")).fill("America/Toronto");
  await page.getByLabel(fieldLabel("Cron expression")).fill("not a cron");
  await expect(
    page.getByRole("button", { name: "Save Schedule", exact: true }),
  ).toBeDisabled();
  await expect(page.getByRole("alert")).toContainText("five cron fields");
  await page.getByLabel(fieldLabel("Cron expression")).fill("0 2 * * *");
  await page
    .getByLabel(fieldLabel("After downtime or queue pause"))
    .selectOption("once");
  await expect(page.locator(".schedule-preview li")).toHaveCount(5);
  if (process.env.WMI_SCREENSHOT_DIR)
    await page.screenshot({
      path: path.join(process.env.WMI_SCREENSHOT_DIR, "schedules-editor.png"),
      fullPage: true,
    });
  await page
    .getByRole("button", { name: "Save Schedule", exact: true })
    .click();
  await page.getByRole("dialog").waitFor({ state: "hidden" });
  let [schedule] = await api("/schedules");
  assert.equal(schedule.procedureId, procedure.id);
  assert.equal(schedule.missedPolicy, "once");
  assert.equal(schedule.timezone, "America/Toronto");
  await page.getByRole("button", { name: "Disable", exact: true }).click();
  await expect(
    page.getByRole("button", { name: "Enable", exact: true }),
  ).toBeVisible();
  await page.getByRole("button", { name: "Enable", exact: true }).click();
  await expect(
    page.getByRole("button", { name: "Disable", exact: true }),
  ).toBeVisible();
  await page.getByRole("button", { name: "Edit", exact: true }).click();
  await page
    .getByLabel(fieldLabel("Schedule name"))
    .fill("Daily production refresh");
  await page
    .getByRole("button", { name: "Save Schedule", exact: true })
    .click();
  await page.getByRole("dialog").waitFor({ state: "hidden" });
  await page.getByRole("button", { name: "History", exact: true }).click();
  await expect(page.getByText("No occurrences recorded yet.")).toBeVisible();
  await page.getByRole("button", { name: "Close dialog", exact: true }).click();
  await page.reload();
  await openAutomation("Schedules");
  await expect(
    page.getByRole("heading", {
      name: "Daily production refresh",
      exact: true,
    }),
  ).toBeVisible();
  if (process.env.WMI_SCREENSHOT_DIR)
    await page.screenshot({
      path: path.join(process.env.WMI_SCREENSHOT_DIR, "schedules.png"),
      fullPage: true,
    });
  await page.setViewportSize({ width: 390, height: 844 });
  await page
    .getByRole("button", { name: "Open navigation", exact: true })
    .click();
  await page
    .getByRole("button", { name: "Close navigation", exact: true })
    .click();
  await page.waitForFunction(
    () => document.querySelector(".sidebar").getBoundingClientRect().right <= 1,
  );
  assert.ok(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= innerWidth + 1,
    ),
  );
  if (process.env.WMI_SCREENSHOT_DIR)
    await page.screenshot({
      path: path.join(process.env.WMI_SCREENSHOT_DIR, "schedules-mobile.png"),
      fullPage: true,
    });
  await page.getByRole("button", { name: "Edit", exact: true }).click();
  assert.ok(
    await page.evaluate(() => {
      const d = document.querySelector("dialog");
      return d.scrollWidth <= d.clientWidth + 1;
    }),
  );
  await page.getByRole("button", { name: "Cancel", exact: true }).click();
  await page.getByRole("button", { name: "Delete", exact: true }).click();
  await page
    .getByRole("button", { name: "Delete Schedule", exact: true })
    .click();
  await expect(
    page.getByText("Give Your Workflows a Timetable", { exact: true }),
  ).toBeVisible();
  assert.equal((await api("/schedules")).length, 0);
  assert.deepEqual(errors, []);
  console.log(
    "Schedules browser smoke passed: preview, validation, create/edit, enable/disable, history, reload, deletion, desktop/mobile.",
  );
} finally {
  await browser.close();
  server?.kill();
}
