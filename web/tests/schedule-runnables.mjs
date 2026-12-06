import { chromium, expect } from "@playwright/test";
import { spawn } from "node:child_process";
import assert from "node:assert/strict";
import { fieldLabel } from "./support.mjs";

// Schedules of Actions against the real server: the frequency builder
// writing cron, an Action target with arguments from its inputs, the
// primary schedule, a check and handlers, a one-time run that runs and
// shows in history, the timeline, the Action page's schedules, and the
// phone layout.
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
const page = await browser.newPage({ viewport: { width: 1440, height: 1000 } });
const errors = [];
page.on("pageerror", (e) => errors.push(e.message));
const headers = { "X-WMI-Request": "1" };
async function shot(name) {
  const dir = process.env.WMI_SCREENSHOT_DIR;
  if (dir)
    await page.screenshot({
      path: `${dir}/schedule-runnables-${name}.png`,
      fullPage: true,
    });
}
async function call(path, data, method = "POST") {
  const res = await page.request.fetch(base + path, { method, headers, data });
  assert.ok(res.ok(), path + ": " + (await res.text()));
  return res.json();
}
const nav = (name) =>
  page
    .getByRole("navigation", { name: "Main navigation", exact: true })
    .getByRole("button", { name, exact: true })
    .click();
const editor = () =>
  page.locator("dialog", { hasText: /New Schedule|Edit Schedule/ });
try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel(fieldLabel("Username")).fill("schedule-admin");
  await page
    .getByLabel(fieldLabel("Password"))
    .fill("browser-schedules-password-2026");
  await page.getByRole("button", { name: "Create workspace" }).first().click();
  await page
    .getByRole("heading", { name: "Operations Overview", exact: true })
    .waitFor();
  await call("/api/actions", {
    name: "report",
    script:
      "export function main(region: string, days: number = 7) {\n  return `${region}:${days}`;\n}\n",
  });
  await call("/api/actions", {
    name: "notify",
    script: "export function main(error: string) {\n  return error;\n}\n",
  });
  await page.getByRole("button", { name: /Workspace area:/ }).click();
  await page
    .getByRole("navigation", { name: "Workspace areas" })
    .getByRole("button", { name: /^Automation/ })
    .click();
  await nav("Schedules");

  // The builder writes cron; an Action's inputs become the arguments.
  await page
    .getByRole("button", { name: "New Schedule", exact: true })
    .first()
    .click();
  await editor().getByLabel(fieldLabel("Schedule name")).fill("weekly report");
  await editor().getByLabel("Runs").selectOption({ label: "report" });
  await editor().getByLabel("Frequency").selectOption("weekly");
  await editor().getByLabel("At time").fill("06:30");
  await editor()
    .getByRole("group", { name: "Days" })
    .getByRole("button", { name: "Fri" })
    .click();
  await expect(editor().getByLabel(fieldLabel("Cron expression"))).toHaveValue(
    "30 6 * * 1,5",
  );
  await expect(editor().locator(".schedule-preview li")).toHaveCount(5);
  const args = editor().getByRole("region", { name: "Arguments" });
  await args.getByLabel(/region/).fill("eu-west");
  await args.getByLabel(/Primary Schedule/).check();
  await editor().getByText("Checks and handlers").click();
  await editor().getByLabel("On failure").selectOption({ label: "notify" });
  await shot("editor");
  await editor().getByRole("button", { name: "Save Schedule" }).click();
  await editor().waitFor({ state: "hidden" });
  const weekly = page.locator(".procedure-card", { hasText: "weekly report" });
  await expect(weekly).toContainText("30 6 * * 1,5");
  await expect(weekly.getByLabel("Primary Schedule")).toBeVisible();
  const saved = (await call("/api/schedules", null, "GET")).find(
    (s) => s.name === "weekly report",
  );
  assert.deepEqual(saved.args, { region: "eu-west" });
  assert.ok(saved.primary && saved.errorHandlerId, JSON.stringify(saved));

  // A one-time run.
  await page
    .getByRole("button", { name: "New Schedule", exact: true })
    .first()
    .click();
  await editor().getByLabel(fieldLabel("Schedule name")).fill("one-off");
  await editor().getByLabel("Runs").selectOption({ label: "report" });
  await editor().getByRole("button", { name: "Once", exact: true }).click();
  await expect(editor().getByLabel(fieldLabel("Cron expression"))).toHaveCount(
    0,
  );
  await editor()
    .getByRole("region", { name: "Arguments" })
    .getByLabel(/region/)
    .fill("us-east");
  await editor().getByRole("button", { name: "Save Schedule" }).click();
  await editor().waitFor({ state: "hidden" });
  const once = page.locator(".procedure-card", { hasText: "one-off" });
  await expect(once).toContainText("ONCE");

  // The timeline shows upcoming runs.
  await page.getByRole("button", { name: "Timeline", exact: true }).click();
  const timeline = page.getByRole("region", { name: "Timeline" });
  await timeline.getByLabel("Hours before and after now").selectOption("168");
  await expect(
    timeline.locator("li", { hasText: "weekly report" }).first(),
  ).toBeVisible();
  await expect(timeline.locator("li", { hasText: "one-off" })).toHaveCount(1);
  await shot("timeline");
  await page
    .getByRole("group", { name: "Schedules view" })
    .getByRole("button", { name: "Schedules", exact: true })
    .click();

  // The Action's page lists its schedules, the primary first.
  await page.evaluate(() => (location.hash = "Actions"));
  await page
    .getByRole("button", { name: /^report/ })
    .first()
    .click();
  // Schedules are under the script's Settings.
  await page.getByRole("tab", { name: "Settings" }).click();
  const own = page.getByRole("region", { name: "Schedules" });
  await expect(own.locator("li").first()).toContainText("primary");
  await expect(own.locator("li").first()).toContainText("weekly report");
  await expect(own.locator("li")).toHaveCount(2);
  await shot("action");

  // Phone layout.
  await page.setViewportSize({ width: 390, height: 844 });
  await page.evaluate(() => (location.hash = "Schedules"));
  await page.getByRole("button", { name: "Timeline", exact: true }).click();
  await expect(page.getByRole("region", { name: "Timeline" })).toBeVisible();
  assert.ok(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= window.innerWidth + 1,
    ),
    "Schedules overflow on mobile",
  );
  await shot("phone");
  assert.deepEqual(errors, []);
  console.log(
    "Schedule browser checks passed: the frequency builder, an Action target with arguments from its inputs, the primary schedule, a failure handler, a one-time run, the timeline, the Action page's schedules, mobile layout.",
  );
} finally {
  await browser.close();
  server?.kill();
}
