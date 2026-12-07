import { chromium, expect } from "@playwright/test";
import { spawn } from "node:child_process";
import assert from "node:assert/strict";
import path from "node:path";
import { fieldLabel } from "./support.mjs";

// Use a fresh dedicated database/workspace with Deno installed for the server
// (DENO_BIN). Optional executable mode starts the server itself.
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
async function request(route, method = "GET", data, ctx = context) {
  const r = await ctx.request.fetch(base + "/api" + route, {
    method,
    data,
    headers: { "X-WMI-Request": "1" },
  });
  return { status: r.status(), body: await r.json() };
}
const navigation = (p = page) =>
  p.getByRole("navigation", { name: "Main navigation", exact: true });
// Actions is in the Automation area; open the area first if needed.
async function openAutomation(name, p = page) {
  const button = navigation(p).getByRole("button", { name, exact: true });
  if (!(await button.isVisible())) {
    await p.getByRole("button", { name: /Workspace area:/ }).click();
    await p
      .getByRole("navigation", { name: "Workspace areas" })
      .getByRole("button", { name: /^Automation/ })
      .click();
  }
  await button.click();
}
const editor = () => page.getByTestId("action-editor");
// Monaco groups tokens into spans; hover just inside the method name.
async function hoverListEnvironments() {
  const span = editor()
    .locator(".view-lines .view-line span span", {
      hasText: "listEnvironments",
    })
    .filter({ visible: true })
    .first();
  await expect(span).toBeVisible({ timeout: 20000 });
  await span.scrollIntoViewIfNeeded();
  // Token spans ignore pointer events, so read the position and move the mouse.
  const { x, y, width, height, text } = await span.evaluate((el) => {
    const r = el.getBoundingClientRect();
    return {
      x: r.x,
      y: r.y,
      width: r.width,
      height: r.height,
      text: el.textContent ?? "",
    };
  });
  const offset = text.indexOf("listEnvironments") + 4;
  await page.mouse.move(0, 0);
  await page.mouse.move(x + (width * offset) / text.length, y + height / 2);
}
try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel(fieldLabel("Username")).fill("actions-browser-admin");
  await page
    .getByLabel(fieldLabel("Password"))
    .fill("browser-actions-password-2026");
  await page.getByRole("button", { name: "Create workspace" }).first().click();
  await page
    .getByRole("heading", { name: "Operations Overview", exact: true })
    .waitFor();
  assert.equal(
    (
      await request("/environments", "POST", {
        name: "Local socket",
        endpoint: "unix:///var/run/docker.sock",
        tags: [],
      })
    ).status,
    200,
  );
  assert.equal(
    (
      await request("/users", "POST", {
        username: "actions-browser-viewer",
        password: "browser-actions-viewer-2026",
        role: "viewer",
      })
    ).status,
    201,
  );
  await page.reload();
  await openAutomation("Scripts");
  await expect(page.getByText("Deno is not available on Core")).toHaveCount(0);
  await page.getByRole("button", { name: "New script" }).first().click();
  const create = page.locator("dialog", { hasText: "New script" });
  await create.getByLabel(fieldLabel("Name")).fill("Inventory report");
  await create
    .getByLabel(fieldLabel("Description"))
    .fill("Counts environments and checks git");
  await create.getByRole("button", { name: "Create script" }).first().click();
  await expect(editor().locator(".view-lines")).toContainText(
    "wmi.listEnvironments()",
  );

  // Inline documentation on hover.
  const hover = page
    .locator(".monaco-hover")
    .filter({ hasText: "/api/environments" });
  await expect(async () => {
    await hoverListEnvironments();
    await expect(hover).toBeVisible({ timeout: 3000 });
  }).toPass({ timeout: 60000 });
  await expect(hover).toContainText("List environments.");
  await expect(hover).toContainText("Promise<Environment[]>");

  // Type-aware autocomplete for the generated client.
  await editor().locator(".view-lines").click();
  await page.keyboard.press("Control+End");
  await page.keyboard.press("Enter");
  await page.keyboard.type("wmi.readDocker");
  const suggest = page.locator(".suggest-widget");
  await expect(suggest).toBeVisible({ timeout: 20000 });
  await expect(suggest).toContainText("readDockerEngineHealth");
  await page.keyboard.press("Escape");
  // Unknown operations are flagged by the type checker.
  await page.keyboard.type("Nope();");
  await expect(editor().locator(".squiggly-error")).not.toHaveCount(0, {
    timeout: 20000,
  });
  for (let i = 0; i < "wmi.readDockerNope();".length; i++)
    await page.keyboard.press("Backspace");
  await expect(editor().locator(".squiggly-error")).toHaveCount(0, {
    timeout: 20000,
  });
  await page.getByRole("tab", { name: "Settings" }).click();
  await page
    .getByLabel("Default arguments (JSON)")
    .fill('{"target":"default"}');
  await page.getByRole("button", { name: "Save", exact: true }).click();
  await expect(page.getByText("Script saved as version 1.")).toBeVisible();
  const results = page.getByRole("region", { name: "Test results" });
  await results.getByRole("tab", { name: /History/ }).click();
  await expect(results).toContainText("This script has not run yet.");
  await page.getByRole("tab", { name: "Code" }).click();
  if (process.env.WMI_SCREENSHOT_DIR) {
    await expect(async () => {
      await hoverListEnvironments();
      await expect(hover).toBeVisible({ timeout: 3000 });
    }).toPass({ timeout: 60000 });
    await page.screenshot({
      path: path.join(process.env.WMI_SCREENSHOT_DIR, "actions.png"),
      fullPage: true,
    });
  }

  // Run with arguments and read captured output.
  await page.getByRole("button", { name: "Run deployed" }).click();
  const runDialog = page.locator("dialog", { hasText: "Run Inventory report" });
  await runDialog.getByLabel("Arguments (JSON)").fill('{"target":"browser"}');
  await runDialog.getByRole("button", { name: "Run", exact: true }).click();
  // The run's log and state appear in the results drawer.
  const log = results.getByLabel("Run log");
  await expect(log).toContainText("Found 1 environments", {
    timeout: 60000,
  });
  await expect(log).toContainText("git version");
  await expect(log).toContainText("exit code 0");
  await expect(log).toContainText("target browser");
  await expect(results.getByRole("status")).toContainText(
    "Run of version 1 succeeded",
    { timeout: 30000 },
  );
  if (process.env.WMI_SCREENSHOT_DIR)
    await page.screenshot({
      path: path.join(process.env.WMI_SCREENSHOT_DIR, "actions-run.png"),
    });
  await results.getByRole("tab", { name: /History/ }).click();
  await expect(
    results.getByRole("region", { name: "Recent runs" }).locator(".badge"),
  ).toHaveText(["succeeded"]);
  await expect(page.getByRole("navigation", { name: "Scripts" })).toContainText(
    "Last run succeeded",
  );

  // Cancel a long-running Action from its run log.
  const long = await request("/actions", "POST", {
    name: "Long wait",
    script:
      'console.log("waiting");\nawait new Promise((r) => setTimeout(r, 120000));\nconsole.log("done");\n',
  });
  assert.equal(long.status, 200);
  await page.reload();
  await openAutomation("Scripts");
  await page
    .getByRole("navigation", { name: "Scripts" })
    .getByRole("button", { name: /Long wait/ })
    .click();
  await page.getByRole("button", { name: "Run deployed" }).click();
  await page
    .locator("dialog", { hasText: "Run Long wait" })
    .getByRole("button", { name: "Run", exact: true })
    .click();
  await expect(log).toContainText("waiting", { timeout: 60000 });
  await results.getByRole("button", { name: "Cancel", exact: true }).click();
  await expect(results.getByRole("status")).toContainText(/cancelled|failed/i, {
    timeout: 30000,
  });
  await expect(log).not.toContainText("done");

  // Viewers cannot see or use Actions.
  const viewerContext = await browser.newContext({
    viewport: { width: 1440, height: 1100 },
  });
  const viewer = await viewerContext.newPage();
  viewer.on("pageerror", (e) => errors.push(e.message));
  await viewer.goto(base);
  await viewer
    .getByLabel(fieldLabel("Username"))
    .fill("actions-browser-viewer");
  await viewer
    .getByLabel(fieldLabel("Password"))
    .fill("browser-actions-viewer-2026");
  await viewer.getByRole("button", { name: "Sign In", exact: true }).click();
  await navigation(viewer).waitFor();
  await expect(
    navigation(viewer).getByRole("button", { name: "Scripts", exact: true }),
  ).toHaveCount(0);
  for (const [route, method, data] of [
    ["/actions", "GET"],
    ["/actions/runtime", "GET"],
    ["/actions/" + long.body.id + "/run", "POST", { version: 1 }],
  ])
    assert.equal(
      (await request(route, method, data, viewerContext)).status,
      403,
    );
  await viewerContext.close();

  await page.setViewportSize({ width: 390, height: 844 });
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
      path: path.join(process.env.WMI_SCREENSHOT_DIR, "actions-mobile.png"),
      fullPage: true,
    });
  assert.deepEqual(errors, []);
  console.log(
    "Actions browser checks passed: Monaco editor with generated-client hover docs, autocomplete and type errors, save, real Deno run with arguments, command output and authenticated API calls, run history, cancellation, viewer restrictions and mobile layout.",
  );
} finally {
  await browser.close();
  server?.kill();
}
