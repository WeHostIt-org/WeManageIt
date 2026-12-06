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
const { default: SwaggerParser } = await import("@apidevtools/swagger-parser");
const { default: Ajv } = await import("ajv/dist/2020.js");
const { default: addFormats } = await import("ajv-formats");
try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel(fieldLabel("Username")).fill("api-browser-admin");
  await page
    .getByLabel(fieldLabel("Password"))
    .fill("browser-api-password-2026");
  await page.getByRole("button", { name: "Create workspace" }).click();
  await page.getByRole("heading", { name: "Operations overview" }).waitFor();
  await api("/jobs/settings", "PUT", {
    concurrency: 2,
    timeoutMinutes: 5,
    paused: true,
  });
  const spec = await api("/openapi.json");
  const resolved = await SwaggerParser.dereference(structuredClone(spec));
  const ajv = new Ajv({ strict: false });
  addFormats(ajv);
  function validate(path, method, status, body) {
    const schema =
      resolved.paths[path][method].responses[status].content["application/json"]
        .schema;
    const check = ajv.compile(schema);
    assert.ok(
      check(body),
      `${method} ${path}: ${JSON.stringify(check.errors)}`,
    );
  }
  for (const route of [
    "/me",
    "/auth/status",
    "/me/security",
    "/me/api-keys",
    "/users",
    "/authentication/settings",
    "/authentication/providers",
    "/authentication/users",
    "/environments",
    "/agents",
    "/agent-keys",
    "/stacks",
    "/stack-values",
    "/git/accounts",
    "/git/repositories",
    "/procedures",
    "/procedures/targets",
    "/schedules",
    "/jobs",
    "/jobs/settings",
    "/settings",
    "/audit",
  ]) {
    validate("/api" + route, "get", 200, await api(route));
  }
  const environment = await api("/environments", "POST", {
    name: "API fixture",
    endpoint: "unix:///var/run/docker.sock",
  });
  validate("/api/environments", "post", 200, environment);
  const stack = await api("/stacks", "POST", {
    name: "api-fixture",
    environmentId: environment.id,
    definition: "services:\n  app:\n    image: busybox",
  });
  validate("/api/stacks", "post", 200, stack);
  validate("/api/stacks", "get", 200, await api("/stacks"));
  const job = await api(`/stacks/${stack.id}/deploy`, "POST", { version: 1 });
  validate("/api/stacks/{id}/{action}", "post", 202, job);
  validate("/api/jobs/{id}", "get", 200, await api(`/jobs/${job.id}`));
  const key = await api("/me/api-keys", "POST", {
    name: "Browser integration",
    role: "viewer",
    days: 1,
  });
  await navigation().getByRole("button", { name: "API", exact: true }).click();
  await page
    .getByRole("heading", { name: "API explorer.", exact: true })
    .waitFor();
  const detail = page.getByRole("region", { name: "Endpoint detail" });
  const endpoints = page.getByRole("complementary", { name: "API endpoints" });
  await page.getByRole("button", { name: "Send Request", exact: true }).click();
  await expect(detail.locator(".api-result")).toContainText(
    "api-browser-admin",
  );
  await page.getByLabel("Search endpoints").fill("nonexistent endpoint");
  await expect(
    page.getByText("No matching endpoints. Try another search or module."),
  ).toBeVisible();
  await page.getByLabel("Search endpoints").fill("");
  await page.getByLabel(fieldLabel("Module")).selectOption("settings");
  await endpoints.getByRole("button", { name: /PUT/ }).click();
  await expect(
    page.getByRole("button", { name: "Send Request", exact: true }),
  ).toBeDisabled();
  await page.getByLabel("Request body (JSON)").fill(
    JSON.stringify({
      instanceName: "API verified workspace",
      refreshSeconds: 15,
      allowContainerRemoval: false,
    }),
  );
  await page.getByRole("checkbox").check();
  await page.getByRole("button", { name: "Send Request", exact: true }).click();
  await expect(detail.locator(".api-result")).toContainText(
    "API verified workspace",
  );
  await expect(page.getByRole("checkbox")).not.toBeChecked();
  await page.getByLabel("Authenticate with").selectOption("key");
  await page.getByLabel(fieldLabel("API key")).fill(key.key);
  await page.getByRole("checkbox").check();
  await page.getByRole("button", { name: "Send Request", exact: true }).click();
  await expect(detail.locator(".api-result")).toContainText("403");
  await page.getByLabel("Authenticate with").selectOption("session");
  await page.getByLabel(fieldLabel("Module")).selectOption("");
  await page.getByLabel("Search endpoints").fill("websocket");
  await endpoints
    .getByRole("button", { name: /Open the WebSocket API/ })
    .click();
  await page.getByLabel("Execution ID").fill(job.id);
  await page
    .getByRole("button", { name: "Watch Execution", exact: true })
    .click();
  await expect(detail.locator(".api-stream pre")).toContainText("pending");
  await api(`/jobs/${job.id}/cancel`, "POST");
  await expect(detail.locator(".api-stream pre")).toContainText("cancelled", {
    timeout: 10000,
  });
  await page.getByRole("button", { name: "Disconnect", exact: true }).click();
  await expect(detail.locator(".api-stream")).toContainText("Disconnected");
  const screenshots = process.env.WMI_SCREENSHOT_DIR || "../docs/screenshots";
  await page.screenshot({
    path: path.join(screenshots, "api-websocket.png"),
    fullPage: true,
  });
  await page.getByLabel("Search endpoints").fill("Read current identity");
  await endpoints
    .getByRole("button", { name: /Read current identity/ })
    .click();
  await page.getByRole("button", { name: "Send Request", exact: true }).click();
  await expect(detail.locator(".api-result")).toContainText(
    "api-browser-admin",
  );
  await page.getByLabel("Search endpoints").fill("");
  await page.screenshot({
    path: path.join(screenshots, "api-explorer.png"),
    fullPage: true,
  });
  const downloadPromise = page.waitForEvent("download");
  await page.getByRole("link", { name: "OpenAPI 3.1" }).click();
  const download = await downloadPromise;
  assert.equal(download.suggestedFilename(), "wemanageit-openapi.json");
  await page.setViewportSize({ width: 390, height: 844 });
  await expect
    .poll(() =>
      page.locator(".sidebar").evaluate((e) => e.getBoundingClientRect().right),
    )
    .toBeLessThanOrEqual(0);
  assert.ok(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= innerWidth + 1,
    ),
    "Mobile overflow",
  );
  await page.screenshot({
    path: path.join(screenshots, "api-explorer-mobile.png"),
    fullPage: true,
  });
  assert.deepEqual(errors, []);
  console.log(
    "API browser checks passed: contract response validation, search/filter, HTTP reads and writes, confirmation, key role restrictions, download, live job cancellation snapshots, desktop/mobile.",
  );
} finally {
  await browser.close();
  server?.kill();
}
