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
    .getByRole("button", { name: "Git repositories", exact: true })
    .click();
  await page.getByRole("button", { name: /^Accounts/ }).click();
  for (const [name, address] of [
    ["Work account", "https://git.example.org"],
    ["Other account", "https://other.example.org"],
  ]) {
    await page
      .getByRole("button", { name: "Add account", exact: true })
      .click();
    await page.getByLabel("Account name", { exact: true }).fill(name);
    await page.getByLabel("Account address", { exact: true }).fill(address);
    await page.getByLabel("Git username", { exact: true }).fill("reader");
    await page
      .getByLabel("Access token", { exact: true })
      .fill("browser-test-token");
    await page
      .getByRole("button", { name: "Save account", exact: true })
      .click();
    await page.getByRole("dialog").waitFor({ state: "hidden" });
  }
  await page.getByRole("button", { name: /^Repositories/ }).click();
  for (const [name, address, account] of [
    ["Work repository", "https://git.example.org/team/app.git", "Work account"],
    [
      "Other repository",
      "https://other.example.org/team/app.git",
      "Other account",
    ],
  ]) {
    await page
      .getByRole("button", { name: "Add repository", exact: true })
      .click();
    await page.getByLabel("Repository name", { exact: true }).fill(name);
    await page.getByLabel("Repository URL", { exact: true }).fill(address);
    await page
      .getByLabel("Git account", { exact: true })
      .selectOption({ label: account + " \u00b7 " + new URL(address).origin });
    await page
      .getByLabel("Compose file path", { exact: true })
      .fill("compose.yaml");
    if (name === "Work repository")
      await page.getByLabel("Enable push webhooks", { exact: true }).check();
    else
      await page
        .getByLabel("Pinned commit", { exact: true })
        .fill("a".repeat(40));
    await page
      .getByRole("button", { name: "Save repository", exact: true })
      .click();
    await page.getByRole("dialog").waitFor({ state: "hidden" });
  }
  const workRepo = page.locator(".git-card").filter({
    has: page.getByRole("heading", { name: "Work repository", exact: true }),
  });
  await workRepo.getByRole("button", { name: "Sync", exact: true }).click();
  await page
    .getByRole("dialog")
    .getByText("pending", { exact: true })
    .waitFor();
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
  await workRepo.getByRole("button", { name: "Edit", exact: true }).click();
  await page.getByLabel("Branch", { exact: true }).fill("release/stable");
  await page
    .getByRole("button", { name: "Save repository", exact: true })
    .click();
  await page.getByRole("dialog").waitFor({ state: "hidden" });
  await workRepo
    .getByRole("button", { name: "Webhook secret", exact: true })
    .click();
  await page.getByRole("button", { name: "Confirm", exact: true }).click();
  await page
    .getByRole("heading", {
      name: "Webhook setup \u2014 copy the secret now",
      exact: true,
    })
    .waitFor();
  await page.getByRole("button", { name: "Close dialog", exact: true }).click();
  if (process.env.WMI_SCREENSHOT_DIR)
    await page.screenshot({
      path: path.join(process.env.WMI_SCREENSHOT_DIR, "git-repositories.png"),
      fullPage: true,
    });
  await page.setViewportSize({ width: 390, height: 844 });
  await page.waitForFunction(
    () => document.querySelector(".sidebar").getBoundingClientRect().right <= 0,
  );
  assert.equal(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= innerWidth,
    ),
    true,
  );
  if (process.env.WMI_SCREENSHOT_DIR)
    await page.screenshot({
      path: path.join(
        process.env.WMI_SCREENSHOT_DIR,
        "git-repositories-mobile.png",
      ),
      fullPage: true,
    });
  await page.setViewportSize({ width: 1440, height: 1000 });
  for (const name of ["Work repository", "Other repository"]) {
    await page
      .locator(".git-card")
      .filter({ has: page.getByRole("heading", { name, exact: true }) })
      .getByRole("button", { name: "Forget", exact: true })
      .click();
    await page.getByRole("button", { name: "Confirm", exact: true }).click();
    await page.getByRole("dialog").waitFor({ state: "hidden" });
  }
  await page.getByRole("button", { name: /^Accounts/ }).click();
  await page
    .locator(".git-card")
    .filter({
      has: page.getByRole("heading", { name: "Work account", exact: true }),
    })
    .getByRole("button", { name: "Edit account", exact: true })
    .click();
  assert.equal(
    await page.getByLabel("Access token", { exact: true }).inputValue(),
    "",
  );
  await page.getByRole("button", { name: "Save account", exact: true }).click();
  await page.getByRole("dialog").waitFor({ state: "hidden" });
  for (const name of ["Work account", "Other account"]) {
    await page
      .locator(".git-card")
      .filter({ has: page.getByRole("heading", { name, exact: true }) })
      .getByRole("button", { name: "Remove account", exact: true })
      .click();
    await page.getByRole("button", { name: "Confirm", exact: true }).click();
    await page.getByRole("dialog").waitFor({ state: "hidden" });
  }
  await page
    .getByRole("navigation", { name: "Main navigation", exact: true })
    .getByRole("button", { name: "Containers", exact: true })
    .click();
  await page
    .getByRole("button", { name: "Create container", exact: true })
    .click();
  await page.getByLabel("Name", { exact: true }).fill("browser-container");
  await page.getByLabel("Image", { exact: true }).fill("nginx:alpine");
  await page.getByLabel("Network", { exact: true }).fill("bridge");
  await page.getByRole("button", { name: "Add port", exact: true }).click();
  await page.getByLabel("Protocol 1", { exact: true }).selectOption("udp");
  await page.getByRole("button", { name: "Add mount", exact: true }).click();
  await page.getByLabel("Mount type 1", { exact: true }).selectOption("bind");
  await page.getByLabel("Source 1", { exact: true }).fill("/srv/data");
  await page.getByLabel("Container path 1", { exact: true }).fill("/data");
  await page.getByLabel("Read only", { exact: true }).check();
  await page
    .getByLabel("Environment variables", { exact: true })
    .fill("TEST=browser");
  await page.getByLabel("Command arguments", { exact: true }).fill("sleep\n60");
  await page.getByLabel("Labels", { exact: true }).fill("team=test");
  await page.getByRole("dialog").evaluate((el) => (el.scrollTop = 0));
  if (process.env.WMI_SCREENSHOT_DIR)
    await page.screenshot({
      path: path.join(process.env.WMI_SCREENSHOT_DIR, "container-editor.png"),
      fullPage: true,
    });
  await page
    .getByRole("dialog")
    .getByRole("button", { name: "Create container", exact: true })
    .click();
  await page
    .getByRole("dialog")
    .getByText("pending", { exact: true })
    .waitFor();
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
  // UI-only Docker fixtures: exercise edit prefill, confirmation and conflict feedback.
  // Real API authorization, revision checks and queueing are covered by Go integration tests.
  const editId = "a".repeat(64);
  await page.route("**/api/environments/*/containers", (route) =>
    route.request().method() === "GET"
      ? route.fulfill({
          json: [
            {
              Id: editId,
              Names: ["/fixture"],
              Image: "nginx:alpine",
              State: "running",
              Status: "Up",
              Ports: [],
            },
          ],
        })
      : route.continue(),
  );
  await page.route("**/containers/" + editId + "/definition", (route) =>
    route.fulfill({
      json: {
        revision: "reviewed",
        input: {
          name: "fixture",
          image: "nginx:alpine",
          restart: "always",
          network: "bridge",
          env: ["EXISTING=kept"],
          command: ["sleep", "60"],
          labels: { team: "ops" },
          ports: [],
          mounts: [],
          start: true,
          pull: false,
        },
      },
    }),
  );
  let replacementPayload;
  await page.route("**/containers/" + editId + "/replace", (route) => {
    replacementPayload = route.request().postDataJSON();
    return route.fulfill({
      status: 409,
      json: {
        error: "Container changed. Reopen the editor and review it again",
      },
    });
  });
  await page
    .getByRole("button", { name: "Refresh containers", exact: true })
    .click();
  await page
    .getByRole("button", { name: "Edit / redeploy", exact: true })
    .click();
  assert.equal(
    await page
      .getByLabel("Environment variables", { exact: true })
      .inputValue(),
    "EXISTING=kept",
  );
  assert.equal(
    await page.getByLabel("Name", { exact: true }).getAttribute("readonly"),
    "",
  );
  await page.getByLabel("Image", { exact: true }).fill("nginx:new");
  await page.getByLabel("I understand this replaces", { exact: false }).check();
  await page
    .getByRole("button", { name: "Queue replacement", exact: true })
    .click();
  await page
    .getByText("Container changed. Reopen the editor and review it again", {
      exact: true,
    })
    .waitFor();
  assert.equal(replacementPayload.revision, "reviewed");
  assert.equal(replacementPayload.confirm, true);
  assert.equal(replacementPayload.image, "nginx:new");
  assert.deepEqual(replacementPayload.command, ["sleep", "60"]);
  await page.setViewportSize({ width: 390, height: 844 });
  assert.equal(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= window.innerWidth,
    ),
    true,
  );
  await page.getByRole("dialog").evaluate((el) => (el.scrollTop = 0));
  if (process.env.WMI_SCREENSHOT_DIR)
    await page.screenshot({
      path: path.join(
        process.env.WMI_SCREENSHOT_DIR,
        "container-editor-mobile.png",
      ),
      fullPage: true,
    });
  await page.getByRole("button", { name: "Close dialog", exact: true }).click();
  await page.setViewportSize({ width: 1440, height: 1000 });
  await page.unroute("**/api/environments/*/containers");
  await page.unroute("**/containers/" + editId + "/definition");
  await page.unroute("**/containers/" + editId + "/replace");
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
    .first()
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
  await page
    .getByRole("cell", { name: "cancelled", exact: true })
    .first()
    .waitFor();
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
  assert.equal(
    await page.evaluate(async () => (await fetch("/api/git/accounts")).status),
    403,
  );
  assert.equal(
    await page
      .getByRole("navigation", { name: "Main navigation", exact: true })
      .getByRole("button", { name: "Git repositories", exact: true })
      .count(),
    0,
  );
  assert.deepEqual(errors, []);
  console.log(
    "Browser smoke passed: setup, environment CRUD, Compose save/forget, Git accounts/repositories/webhook setup and queued sync, container create/cancel and editor replacement/conflict checks, persistent executions after reload, queue pause/resume, cancellation, settings, users, audit, mobile layout, sign-out, viewer authorization.",
  );
} finally {
  await browser.close();
}
