import { chromium, expect } from "@playwright/test";
import { spawn } from "node:child_process";
import assert from "node:assert/strict";
import path from "node:path";

// Use a fresh dedicated database/workspace. The repository points at an
// unreachable host: this checks the UI, locks and manual runs; Go tests cover
// polling against a real Git server. Optional executable mode starts the server.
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
const context = await browser.newContext({
  viewport: { width: 1440, height: 1000 },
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
  const text = await r.text();
  return { status: r.status(), text, body: text ? JSON.parse(text) : null };
}
const navigation = (p = page) =>
  p.getByRole("navigation", { name: "Main navigation", exact: true });
try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel("Username", { exact: true }).fill("automation-admin");
  await page
    .getByLabel("Password", { exact: true })
    .fill("browser-automation-password-2026");
  await page.getByRole("button", { name: "Create workspace" }).click();
  await page
    .getByRole("heading", { name: "A little more in control." })
    .waitFor();
  const env = await request("/environments", "POST", {
    name: "local",
    endpoint: "unix:///var/run/docker.sock",
    tags: [],
  });
  const repo = await request("/git/repositories", "POST", {
    name: "web-config",
    url: "https://git.invalid/team/web.git",
    provider: "generic",
    branch: "main",
    composePath: "compose.yaml",
    environmentId: env.body.id,
    project: "web",
  });
  assert.equal(repo.status, 200, repo.text);
  assert.equal(
    (
      await request("/gitops/syncs", "POST", {
        name: "platform",
        repositoryId: repo.body.id,
        path: "resources",
      })
    ).status,
    200,
  );
  assert.equal(
    (
      await request("/users", "POST", {
        username: "automation-viewer",
        password: "browser-automation-viewer-2026",
        role: "viewer",
      })
    ).status,
    201,
  );
  await page.reload();
  await navigation()
    .getByRole("button", { name: "GitOps automation", exact: true })
    .click();
  const table = page.getByRole("table", { name: "GitOps automation" });
  const repoRow = table.locator("tbody tr", { hasText: "web-config" });
  const syncRow = table.locator("tbody tr", { hasText: "platform" });
  await expect(repoRow).toContainText("main · deploys");
  await expect(repoRow).toContainText("Manual and webhooks only");
  await expect(syncRow).toContainText("Resource Sync · resources");

  // Automate the repository: polling, Git-only and a change window.
  await repoRow.getByRole("button", { name: "Automate" }).click();
  const editor = page.locator("dialog", { hasText: "Automate web-config" });
  await expect(editor).not.toContainText("Apply changes automatically");
  await editor.getByLabel("Poll for new commits (minutes)").fill("10");
  await editor.getByLabel(/Git-only/).check();
  await editor.getByLabel("Time zone").fill("Europe/London");
  await editor.getByRole("button", { name: "Add change window" }).click();
  await editor
    .getByRole("group", { name: "Window 1 days" })
    .getByLabel("Sat")
    .check();
  await editor.getByLabel("Window 1 start").fill("22:00");
  await editor.getByLabel("Window 1 end").fill("02:00");
  await editor.getByRole("button", { name: "Save automation" }).click();
  await expect(editor).toHaveCount(0);
  await expect(repoRow).toContainText("Poll every 10 min");
  await expect(repoRow).toContainText("Reconcile off");
  await expect(repoRow).toContainText("1 change window (Europe/London)");
  await expect(repoRow).toContainText("Git-only");
  await expect(repoRow).toContainText("Not run yet");
  const saved = (await request("/gitops/automations")).body[0];
  assert.deepEqual(saved.windows, [
    { days: ["mon", "tue", "wed", "thu", "sat"], start: "22:00", end: "02:00" },
  ]);
  assert.equal(saved.owner, "automation-admin");

  // Git-only refuses a manual edit of the deployed Compose project.
  const locked = await request("/stacks", "POST", {
    environmentId: env.body.id,
    name: "web",
    definition: "services: {}\n",
  });
  assert.equal(locked.status, 409);
  assert.match(locked.body.error, /deployed from Git repository web-config/);

  // The browser enforces ranges; server validation errors are shown in the editor.
  await repoRow.getByRole("button", { name: "Edit" }).click();
  const poll = editor.getByLabel("Poll for new commits (minutes)");
  await poll.fill("5000");
  assert.equal(await poll.evaluate((input) => input.checkValidity()), false);
  await poll.fill("10");
  await editor.getByLabel("Time zone").fill("Mars/Olympus");
  await editor.getByRole("button", { name: "Save automation" }).click();
  await expect(editor.getByRole("alert")).toContainText("valid IANA time zone");
  await editor.getByRole("button", { name: "Cancel" }).click();
  // The Resource Sync offers automatic apply.
  await syncRow.getByRole("button", { name: "Automate" }).click();
  const syncEditor = page.locator("dialog", { hasText: "Automate platform" });
  await syncEditor.getByLabel(/Apply changes automatically/).check();
  await syncEditor.getByLabel("Reconcile (minutes)").fill("60");
  await syncEditor.getByLabel("Poll for new commits (minutes)").fill("0");
  await syncEditor.getByRole("button", { name: "Save automation" }).click();
  await expect(syncRow).toContainText("Poll off");
  await expect(syncRow).toContainText("Reconcile every 1 h");
  await expect(syncRow).toContainText("Applies automatically");
  if (process.env.WMI_SCREENSHOT_DIR)
    await page.screenshot({
      path: path.join(process.env.WMI_SCREENSHOT_DIR, "automation.png"),
    });

  // Run now ignores windows and shows the execution (the host is unreachable).
  await repoRow.getByRole("button", { name: "Run web-config now" }).click();
  const progress = page.locator("dialog", { hasText: "Execution progress" });
  await expect(progress).toContainText("web-config", { timeout: 30000 });
  await expect(progress).toContainText(/failed/i, { timeout: 60000 });
  await progress.getByRole("button", { name: "Close dialog" }).click();
  await expect(repoRow).toContainText("last run failed", { timeout: 20000 });

  // Removing automation lifts the lock.
  await repoRow.getByRole("button", { name: "Edit" }).click();
  await editor.getByRole("button", { name: "Remove automation" }).click();
  await editor.getByRole("button", { name: "Confirm removal" }).click();
  await expect(repoRow).toContainText("Manual and webhooks only");
  assert.equal(
    (
      await request("/stacks", "POST", {
        environmentId: env.body.id,
        name: "web",
        definition: "services: {}\n",
      })
    ).status,
    200,
  );

  // Viewers cannot see or change automation.
  const viewerContext = await browser.newContext();
  const viewer = await viewerContext.newPage();
  viewer.on("pageerror", (e) => errors.push(e.message));
  await viewer.goto(base);
  await viewer
    .getByLabel("Username", { exact: true })
    .fill("automation-viewer");
  await viewer
    .getByLabel("Password", { exact: true })
    .fill("browser-automation-viewer-2026");
  await viewer.getByRole("button", { name: "Sign in", exact: true }).click();
  await navigation(viewer).waitFor();
  await expect(
    navigation(viewer).getByRole("button", { name: "GitOps automation" }),
  ).toHaveCount(0);
  assert.equal(
    (await request("/gitops/automations", "GET", undefined, viewerContext))
      .status,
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
  await syncRow.getByRole("button", { name: "Edit" }).click();
  if (process.env.WMI_SCREENSHOT_DIR)
    await page.screenshot({
      path: path.join(process.env.WMI_SCREENSHOT_DIR, "automation-mobile.png"),
    });
  assert.deepEqual(errors, []);
  console.log(
    "GitOps automation browser checks passed: targets listed, repository automation with polling, Git-only and an overnight change window, saved owner and windows, Git-only refusal, validation errors, Resource Sync automatic apply and reconciliation, run now, removal lifting the lock, viewer restrictions and mobile layout.",
  );
} finally {
  await browser.close();
  server?.kill();
}
