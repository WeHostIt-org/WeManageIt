import { chromium, expect } from "@playwright/test";
import { spawn } from "node:child_process";
import assert from "node:assert/strict";
import path from "node:path";
import { fieldLabel } from "./support.mjs";

// Use a fresh dedicated database/workspace. Optional executable mode starts
// the server. No Docker is needed: runs are checked until the docker CLI
// starts (Go tests cover the CLI calls with a stand-in).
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
async function request(route, method = "GET", data) {
  const r = await context.request.fetch(base + "/api" + route, {
    method,
    data,
    headers: { "X-WMI-Request": "1" },
  });
  return { status: r.status(), text: await r.text() };
}
const navigation = () =>
  page.getByRole("navigation", { name: "Main navigation", exact: true });
try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel(fieldLabel("Username")).fill("builds-admin");
  await page
    .getByLabel(fieldLabel("Password"))
    .fill("browser-builds-password-2026");
  await page.getByRole("button", { name: "Create workspace" }).click();
  await page.getByRole("heading", { name: "Operations overview" }).waitFor();
  assert.equal(
    (
      await request("/environments", "POST", {
        name: "local",
        endpoint: "unix:///var/run/docker.sock",
        tags: [],
      })
    ).status,
    200,
  );
  await page.reload();

  // Create a build with a Dockerfile written here.
  await navigation().getByRole("button", { name: "Image builds" }).click();
  await expect(page.getByText("No builds yet")).toBeVisible();
  await page.getByRole("button", { name: "New build" }).click();
  const form = page.locator("dialog", { hasText: "New image build" });
  await form.getByLabel("Name").fill("tools");
  await form.getByLabel("Dockerfile written here").check();
  await form.getByLabel(fieldLabel("Dockerfile")).fill("FROM busybox\n");
  await form
    .getByLabel(fieldLabel("Image"))
    .fill("registry.example.org/ops/tools");
  await form.getByLabel("Tags").fill("latest, bad tag!");
  await form.getByLabel("Build secrets").fill("npm=s3cret");
  await form.getByLabel("Build arguments").fill("VERSION=1");
  await form.getByRole("button", { name: "Save build" }).click();
  await expect(form).toContainText("may use letters, digits");
  await form.getByLabel("Tags").fill("latest, {number}");
  await form.getByLabel("Extra flags").fill("--push");
  await form.getByRole("button", { name: "Save build" }).click();
  await expect(form).toContainText("--push is set by the build's own settings");
  await form.getByLabel("Extra flags").fill("--platform=linux/amd64");
  await form.getByRole("button", { name: "Save build" }).click();
  await expect(form).toHaveCount(0);
  const card = page.getByRole("article", { name: "tools" });
  await expect(card).toContainText("Dockerfile written here → local");
  await expect(card).toContainText(
    "registry.example.org/ops/tools:latest, {number}",
  );
  await expect(card).toContainText("Not built");
  const listed = await request("/builds");
  assert.ok(!listed.text.includes("s3cret"));
  assert.match(listed.text, /"secretNames":\["npm"\]/);

  // Editing keeps the saved secret unless it is unticked.
  await card.getByRole("button", { name: "Edit" }).click();
  const edit = page.locator("dialog", { hasText: "Edit image build" });
  await expect(edit.getByLabel("Keep npm")).toBeChecked();
  await edit.getByLabel("Builder").selectOption("docker");
  await edit.getByRole("button", { name: "Save build" }).click();
  await expect(edit).toHaveCount(0);
  await expect(card).toContainText("docker build");
  assert.match((await request("/builds")).text, /"secretNames":\["npm"\]/);

  // A run starts and reports what happened (no Docker here).
  await card.getByRole("button", { name: "Build", exact: true }).click();
  const output = page.getByLabel("Execution output");
  await expect(output).toContainText("Build #1 of tools from its Dockerfile", {
    timeout: 30000,
  });
  await page.getByRole("button", { name: "Close dialog" }).click();
  await expect(card).toContainText("Not built");

  // Webhooks and Procedures can trigger builds.
  await navigation().getByRole("button", { name: "Procedures" }).click();
  await page.getByRole("button", { name: "Create Procedure" }).click();
  const procedure = page.locator("dialog", { hasText: "Create Procedure" });
  await procedure
    .getByLabel(fieldLabel("Action 1.1"))
    .selectOption("build.run");
  await expect(procedure).toContainText("tools · local");
  await procedure.getByRole("button", { name: "Close dialog" }).click();

  // Resources list builds.
  await navigation().getByRole("button", { name: "Resources" }).click();
  await expect(page.getByRole("table", { name: "Resources" })).toContainText(
    "Image build",
  );
  if (process.env.WMI_SCREENSHOT_DIR) {
    await navigation().getByRole("button", { name: "Image builds" }).click();
    await page.screenshot({
      path: path.join(process.env.WMI_SCREENSHOT_DIR, "builds.png"),
      fullPage: true,
    });
  }
  await navigation().getByRole("button", { name: "Image builds" }).click();
  await page.setViewportSize({ width: 390, height: 844 });
  assert.ok(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= innerWidth + 1,
    ),
  );
  await page.setViewportSize({ width: 1440, height: 1000 });
  await card.getByRole("button", { name: "Delete" }).click();
  await page
    .locator("dialog", { hasText: "Delete tools?" })
    .getByRole("button", { name: "Delete" })
    .click();
  await expect(page.getByText("No builds yet")).toBeVisible();
  assert.deepEqual(errors, []);
  console.log(
    "Image build browser checks passed: an inline build with validation of tags and reserved flags, write-only secrets kept on edit, the builder choice, a run reporting its progress, the Procedure action, Resources, the mobile layout and deletion.",
  );
} finally {
  await browser.close();
  server?.kill();
}
