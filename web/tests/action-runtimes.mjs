import { chromium, expect } from "@playwright/test";
import { spawn } from "node:child_process";
import assert from "node:assert/strict";

// Action runtimes in the editor against the real server: choosing a
// runtime swaps the template and fields, a Python Action keeps its server,
// image and shared-secret bindings, and a SQL Action runs on Core against
// the server's own PostgreSQL. Container runs are covered by Go tests.
const base = process.env.WMI_BASE_URL;
if (!base) throw new Error("Set WMI_BASE_URL for a disposable test workspace");
let server;
let token = process.env.WMI_SETUP_TOKEN;
if (process.env.WMI_SERVER_EXECUTABLE) {
  server = spawn(process.env.WMI_SERVER_EXECUTABLE, [], {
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
async function post(path, data, method = "POST") {
  const res = await page.request.fetch(base + path, { method, headers, data });
  assert.ok(res.ok(), path + ": " + (await res.text()));
  return res.json();
}
const editorText = () =>
  page
    .getByTestId("action-editor")
    .locator(".view-lines")
    .innerText()
    .then((s) => s.replace(/ /g, " "));
try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel("Username", { exact: true }).fill("rt-admin");
  await page
    .getByLabel("Password", { exact: true })
    .fill("browser-runtimes-password-2026");
  await page.getByRole("button", { name: "Create workspace" }).click();
  await page
    .getByRole("heading", { name: "Operations overview", exact: true })
    .waitFor();
  await post("/api/environments", {
    name: "Local socket",
    endpoint: "unix:///var/run/docker.sock",
    tags: [],
  });
  await post(
    "/api/stack-values/APP_DB",
    { value: process.env.DATABASE_URL, secret: true },
    "PUT",
  );
  await post(
    "/api/stack-values/DEPLOY_KEY",
    { value: "s3cr3t", secret: true },
    "PUT",
  );

  await page.getByRole("button", { name: /Workspace area:/ }).click();
  await page
    .getByRole("navigation", { name: "Workspace areas" })
    .getByRole("button", { name: /^Automation/ })
    .click();
  await page
    .getByRole("navigation", { name: "Main navigation", exact: true })
    .getByRole("button", { name: "Actions", exact: true })
    .click();

  // Python in a container: the template, server, image and a binding.
  await page.getByRole("button", { name: "New Action" }).click();
  await page.getByTestId("action-editor").locator(".view-lines").waitFor();
  await expect.poll(editorText).toContain("listEnvironments");
  await page.getByLabel("Runtime").selectOption("python");
  await expect.poll(editorText).toContain("urllib.request");
  await expect(page.getByLabel("Database")).toHaveCount(0);
  await expect(page.getByLabel("Image (optional)")).toHaveAttribute(
    "placeholder",
    "python:3.13-slim",
  );
  await expect(
    page.getByText("WMI_API_URL, WMI_TOKEN and WMI_ARGS"),
  ).toBeVisible();
  // Python is not checked as TypeScript.
  await page.waitForTimeout(1500);
  await expect(page.locator(".squiggly-error")).toHaveCount(0);
  await page.getByLabel("Name", { exact: true }).fill("py-report");
  await page.getByRole("button", { name: "Save", exact: true }).click();
  await expect(
    page.getByRole("alert").filter({ hasText: "Choose the Docker server" }),
  ).toBeVisible();
  await page.getByLabel("Server").selectOption({ label: "Local socket" });
  await page.getByRole("button", { name: "Add variable" }).click();
  await page.getByLabel("Variable name").fill("DEPLOY_KEY");
  await page
    .getByLabel("Shared value for DEPLOY_KEY")
    .selectOption("DEPLOY_KEY");
  await page.getByRole("button", { name: "Save", exact: true }).click();
  await expect(page.getByText("Action saved.")).toBeVisible();
  await page.reload();
  await page
    .getByRole("complementary", { name: "Actions" })
    .getByRole("button", { name: /py-report/ })
    .click();
  // A saved Action's settings are on their tab, its language fixed.
  await page.getByRole("tab", { name: "Settings" }).click();
  await expect(page.getByLabel("Runtime")).toHaveValue("python");
  await expect(page.getByLabel("Runtime")).toBeDisabled();
  await page.getByRole("button", { name: "Copy in another language" }).click();
  const copy = page.locator("dialog", { hasText: "Copy py-report" });
  await copy.getByLabel("Language for the copy").selectOption("ruby");
  await expect(copy).toContainText("Can run now");
  await copy.getByRole("button", { name: "Create the copy" }).click();
  await expect(page.getByLabel("Name", { exact: true })).toHaveValue(
    "py-report (Ruby)",
  );
  await expect(page.getByLabel("Runtime")).toHaveValue("ruby");
  await expect(
    page.getByRole("status").filter({ hasText: "py-report is unchanged" }),
  ).toBeVisible();
  await expect.poll(editorText).toContain('require "json"');
  await page.getByRole("button", { name: "Compare languages" }).click();
  const matrix = page.locator("dialog", { hasText: "Language support" });
  await expect(matrix.getByRole("row", { name: /Rust/ })).toContainText(
    "Template and pinned image only",
  );
  await matrix.getByRole("button", { name: "Close dialog" }).click();
  await page
    .getByRole("complementary", { name: "Actions" })
    .getByRole("button", { name: /py-report/ })
    .click();
  await page.getByRole("tab", { name: "Settings" }).click();
  await expect(page.getByLabel("Runtime")).toHaveValue("python");
  await expect(page.getByLabel("Server")).not.toHaveValue("");
  await expect(page.getByLabel("Shared value for DEPLOY_KEY")).toHaveValue(
    "DEPLOY_KEY",
  );
  await expect(
    page.getByRole("complementary", { name: "Actions" }),
  ).toContainText("Python");

  // Runtime-specific fields.
  await page.getByRole("button", { name: "New Action" }).click();
  await page.getByLabel("Runtime").selectOption("ansible");
  await expect(page.getByLabel("Inventory")).toBeVisible();
  await expect.poll(editorText).toContain("hosts: all");
  await page.getByLabel("Runtime").selectOption("container");
  await expect(page.getByLabel("Command")).toBeVisible();
  await expect(page.getByLabel("Image", { exact: true })).toBeVisible();

  // SQL on Core against PostgreSQL.
  await page.getByLabel("Runtime").selectOption("sql");
  await expect.poll(editorText).toContain("SELECT 1 AS answer");
  await expect(page.getByLabel("Server")).toHaveCount(0);
  await page.getByLabel("Database").selectOption("postgresql");
  await expect(
    page.getByText("A connection URL, such as postgres://"),
  ).toBeVisible();
  await page.getByLabel("Connection secret").selectOption("APP_DB");
  await page.getByLabel("Name", { exact: true }).fill("db-check");
  await page.getByRole("button", { name: "Save and run" }).click();
  const runDialog = page.locator("dialog", { hasText: "Run db-check" });
  await expect(runDialog).toContainText("The SQL runs on Core");
  await runDialog.getByRole("button", { name: "Run", exact: true }).click();
  const output = page.getByRole("dialog");
  await expect(output).toContainText("answer", { timeout: 30000 });
  await expect(output).toContainText("(1 row)");
  await output.getByRole("button", { name: "Close dialog" }).click();

  await page.setViewportSize({ width: 390, height: 844 });
  assert.ok(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= window.innerWidth + 1,
    ),
    "Actions overflows on mobile",
  );
  assert.deepEqual(errors, []);
  console.log(
    "Action runtime browser checks passed: runtime choice with templates and highlighting, container settings (server, image, shared-secret variables) saved and reloaded, Ansible inventory and container command fields, SQL on Core against PostgreSQL with a real run, mobile layout.",
  );
} finally {
  await browser.close();
  server?.kill();
}
