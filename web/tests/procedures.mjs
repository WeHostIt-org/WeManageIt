import { chromium, expect } from "@playwright/test";
import { createHmac, randomUUID } from "node:crypto";
import { spawn } from "node:child_process";
import assert from "node:assert/strict";
import path from "node:path";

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
// Procedures is in the Automation area; open the area first if needed.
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
  await page
    .getByLabel("Username", { exact: true })
    .fill("procedure-browser-admin");
  await page
    .getByLabel("Password", { exact: true })
    .fill("browser-procedure-password-2026");
  await page.getByRole("button", { name: "Create workspace" }).click();
  await page
    .getByRole("heading", { name: "Operations overview", exact: true })
    .waitFor();
  await api("/environments", "POST", {
    name: "Production north",
    endpoint: "unix:///var/run/docker.sock",
    tags: ["production"],
  });
  await api("/jobs/settings", "PUT", {
    concurrency: 2,
    timeoutMinutes: 5,
    paused: true,
  });
  await openAutomation("Procedures");
  await expect(page.getByText("Give repeatable work a routine")).toBeVisible();
  await page
    .getByRole("button", { name: "Create procedure", exact: true })
    .click();
  await page
    .getByLabel("Procedure name", { exact: true })
    .fill("Production rollout");
  await page
    .getByLabel("Description", { exact: true })
    .fill("Warm images, then deploy across the production fleet.");
  await page
    .getByLabel("Stage 1 name", { exact: true })
    .fill("Warm image cache");
  await page
    .getByLabel("Action 1.1", { exact: true })
    .selectOption("image.pull");
  await page.getByRole("checkbox", { name: /Production north/ }).check();
  await page.getByLabel("Public image reference").fill("alpine:latest");
  await page.getByRole("button", { name: "Add next stage" }).click();
  await page
    .getByLabel("Stage 2 name", { exact: true })
    .fill("Refresh application image");
  await page
    .getByLabel("Action 2.1", { exact: true })
    .selectOption("image.pull");
  const second = page.getByRole("region", { name: "Stage 2", exact: true });
  await second.getByLabel("Target selection").selectOption("tags");
  await second
    .getByLabel("Environment tags", { exact: true })
    .fill("production");
  await second.getByLabel("Public image reference").fill("nginx:stable");
  await page
    .getByRole("checkbox", { name: "Enable signed webhook runs" })
    .check();
  await page
    .getByRole("heading", { name: "Create procedure", exact: true })
    .scrollIntoViewIfNeeded();
  if (process.env.WMI_SCREENSHOT_DIR)
    await page.screenshot({
      path: path.join(process.env.WMI_SCREENSHOT_DIR, "procedures-editor.png"),
      fullPage: true,
    });
  await page
    .getByRole("button", { name: "Save procedure", exact: true })
    .click();
  await page.getByRole("dialog").waitFor({ state: "hidden" });
  let [procedure] = await api("/procedures");
  assert.equal(procedure.stages.length, 2);
  assert.deepEqual(procedure.stages[1].steps[0].tags, ["production"]);
  await page.getByRole("button", { name: "Edit", exact: true }).click();
  await page
    .getByRole("button", { name: "Move stage 2 up", exact: true })
    .click();
  await expect(page.getByLabel("Stage 1 name", { exact: true })).toHaveValue(
    "Refresh application image",
  );
  await page
    .getByRole("button", { name: "Move stage 1 down", exact: true })
    .click();
  await page
    .getByRole("button", { name: "Save procedure", exact: true })
    .click();
  await page.getByRole("dialog").waitFor({ state: "hidden" });
  await page
    .getByRole("button", { name: "Run procedure", exact: true })
    .click();
  await page.getByRole("button", { name: "Confirm", exact: true }).click();
  await expect(page.getByLabel("Execution output")).toContainText(
    "Waiting for a worker",
  );
  await page
    .getByRole("button", { name: "Cancel execution", exact: true })
    .click();
  await page
    .getByRole("button", { name: "Confirm cancellation", exact: true })
    .click();
  await expect(page.getByLabel("Execution output")).toContainText(
    "Cancelled before execution",
  );
  await page.getByRole("button", { name: "Close dialog", exact: true }).click();
  await page
    .getByRole("button", { name: "Generate webhook secret", exact: true })
    .click();
  await page.getByRole("button", { name: "Confirm", exact: true }).click();
  const secret = await page
    .getByLabel("Webhook secret", { exact: true })
    .inputValue();
  const webhook = await page
    .getByLabel("Webhook URL", { exact: true })
    .inputValue();
  await page
    .getByRole("button", { name: "I saved the secret", exact: true })
    .click();
  const timestamp = String(Math.floor(Date.now() / 1000)),
    delivery = randomUUID(),
    body = "{}";
  const signature = createHmac("sha256", secret)
    .update(`${timestamp}.${delivery}.${body}`)
    .digest("hex");
  const options = {
    data: body,
    headers: {
      "X-WMI-Timestamp": timestamp,
      "X-WMI-Delivery": delivery,
      "X-WMI-Signature": "sha256=" + signature,
    },
  };
  const first = await context.request.post(webhook, options);
  assert.equal(first.status(), 202);
  const webhookJob = await first.json();
  const duplicate = await context.request.post(webhook, options);
  assert.equal(duplicate.status(), 200);
  assert.equal((await duplicate.json()).jobId, webhookJob.id);
  await api(`/jobs/${webhookJob.id}/cancel`, "POST");
  assert.ok(!JSON.stringify(await api("/procedures")).includes(secret));
  if (process.env.WMI_SCREENSHOT_DIR)
    await page.screenshot({
      path: path.join(process.env.WMI_SCREENSHOT_DIR, "procedures.png"),
      fullPage: true,
    });
  await page.reload();
  await openAutomation("Procedures");
  await expect(
    page.getByRole("heading", { name: "Production rollout", exact: true }),
  ).toBeVisible();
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
      path: path.join(process.env.WMI_SCREENSHOT_DIR, "procedures-mobile.png"),
      fullPage: true,
    });
  await page.getByRole("button", { name: "Edit", exact: true }).click();
  assert.ok(
    await page.evaluate(() => {
      const dialog = document.querySelector("dialog");
      return dialog.scrollWidth <= dialog.clientWidth + 1;
    }),
  );
  await page.getByRole("button", { name: "Cancel", exact: true }).click();
  await page.getByRole("button", { name: "Delete", exact: true }).click();
  await page.getByRole("button", { name: "Confirm", exact: true }).click();
  await expect(page.getByText("Give repeatable work a routine")).toBeVisible();
  assert.deepEqual(errors, []);
  console.log(
    "Procedures browser smoke passed: editor, reorder, tags, persisted runs, cancellation, webhook deduplication, deletion, desktop/mobile.",
  );
} finally {
  await browser.close();
  server?.kill();
}
