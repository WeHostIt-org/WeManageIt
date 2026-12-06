import { chromium, expect } from "@playwright/test";
import { spawn } from "node:child_process";
import assert from "node:assert/strict";
import { fieldLabel } from "./support.mjs";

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
  await page.getByLabel(fieldLabel("Username")).fill("rt-admin");
  await page
    .getByLabel(fieldLabel("Password"))
    .fill("browser-runtimes-password-2026");
  await page.getByRole("button", { name: "Create workspace" }).first().click();
  await page
    .getByRole("heading", { name: "Operations Overview", exact: true })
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
    .getByRole("button", { name: "Scripts", exact: true })
    .click();
  const list = page.getByRole("navigation", { name: "Scripts" });
  const create = page.locator("dialog", { hasText: "New script" });

  // Python in a container: the language is chosen when the script is
  // created, with its fields and hint.
  await page.getByRole("button", { name: "New script" }).first().click();
  await create.getByLabel("Runtime").selectOption("python");
  await expect(create.getByLabel("Database")).toHaveCount(0);
  await expect(create.getByLabel("Image (optional)")).toHaveAttribute(
    "placeholder",
    "python:3.13-slim",
  );
  // The runtime hint is help text, hidden while Help is off.
  await expect(
    create.getByText("WMI_API_URL, WMI_TOKEN and WMI_ARGS"),
  ).toBeAttached();
  await create.getByLabel(fieldLabel("Name")).fill("py-report");
  await create.getByRole("button", { name: "Create script" }).first().click();
  await page.getByTestId("action-editor").locator(".view-lines").waitFor();
  await expect.poll(editorText).toContain("urllib.request");
  // Python is not checked as TypeScript.
  await page.waitForTimeout(1500);
  await expect(page.locator(".squiggly-error")).toHaveCount(0);
  // The first save makes version 1; a Python script needs no server for it.
  await page.getByRole("button", { name: "Save", exact: true }).click();
  await expect(page.getByText("Script saved as version 1.")).toBeVisible();
  await page.getByRole("tab", { name: "Settings" }).click();
  // Scripts run on WeManageIt unless told to use a container on a Server.
  await page.getByRole("radio", { name: /^Container on a Server/ }).check();
  await page.getByLabel("Server").selectOption({ label: "Local socket" });
  await page.getByRole("button", { name: "Add variable" }).first().click();
  await page.getByLabel("Variable name").fill("DEPLOY_KEY");
  await page
    .getByLabel("Shared value for DEPLOY_KEY")
    .selectOption("DEPLOY_KEY");
  await page.getByRole("button", { name: "Save Draft", exact: true }).click();
  await expect(page.getByText("Draft saved.")).toBeVisible();
  await page.reload();
  await list.getByRole("button", { name: /py-report/ }).click();
  await page.getByRole("tab", { name: "Settings" }).click();
  // A saved script keeps its language; a copy takes another one.
  await expect(page.getByLabel("Runtime")).toHaveValue("python");
  await expect(page.getByLabel("Runtime")).toBeDisabled();
  await page.getByRole("button", { name: "Copy in another language" }).click();
  const copy = page.locator("dialog", { hasText: "Copy py-report" });
  await copy.getByLabel("Language for the copy").selectOption("ruby");
  await expect(copy).toContainText("Can run now");
  await copy.getByRole("button", { name: "Create the copy" }).first().click();
  await expect(page.getByRole("heading", { level: 1 })).toHaveText(
    "py-report (Ruby)",
  );
  await expect(page.getByLabel("Draft status")).toContainText(
    "py-report is unchanged",
  );
  await expect.poll(editorText).toContain('require "json"');
  await page.getByRole("tab", { name: "Settings" }).click();
  await expect(page.getByLabel("Runtime")).toHaveValue("ruby");
  await expect(page.getByLabel("Runtime")).toBeEnabled();
  await page.getByRole("button", { name: "Compare languages" }).click();
  const matrix = page.locator("dialog", { hasText: "Language support" });
  await expect(matrix.getByRole("row", { name: /Rust/ })).toContainText(
    "Template and pinned image only",
  );
  for (const name of [/POSIX Shell/, /Perl/, /Lua/]) {
    await expect(matrix.getByRole("row", { name })).toHaveCount(1);
  }
  await matrix.getByRole("button", { name: "Close dialog" }).click();
  await list.getByRole("button", { name: /py-report/ }).click();
  await page.getByRole("tab", { name: "Settings" }).click();
  await expect(page.getByLabel("Runtime")).toHaveValue("python");
  await expect(page.getByLabel("Server")).not.toHaveValue("");
  await expect(page.getByLabel("Shared value for DEPLOY_KEY")).toHaveValue(
    "DEPLOY_KEY",
  );
  await expect(list).toContainText("PY");

  // Runtime-specific fields.
  await page.getByRole("button", { name: "New script" }).first().click();
  await create.getByLabel("Runtime").selectOption("ansible");
  await expect(create.getByLabel("Inventory")).toBeVisible();
  await create.getByLabel("Runtime").selectOption("container");
  await expect(create.getByLabel("Command")).toBeVisible();
  await expect(create.getByLabel(fieldLabel("Image"))).toBeVisible();
  // POSIX Shell, Perl and Lua run in their own pinned images.
  for (const [id, image] of [
    ["sh", "alpine:3.24@sha256:"],
    ["perl", "perl:5.42-slim"],
    ["lua", "nickblah/lua:5.4-alpine"],
  ]) {
    await create.getByLabel("Runtime").selectOption(id);
    await expect(create.getByLabel("Image (optional)")).toHaveAttribute(
      "placeholder",
      new RegExp("^" + image.replace(/[.*+?^${}()|[\]\\/]/g, "\\$&")),
    );
  }

  // SQL on Core against PostgreSQL.
  await create.getByLabel("Runtime").selectOption("sql");
  await expect(create.getByLabel("Server")).toHaveCount(0);
  await create.getByLabel("Database").selectOption("postgresql");
  await expect(
    create.getByText("A connection URL, such as postgres://"),
  ).toBeVisible();
  await create.getByLabel("Connection secret").selectOption("APP_DB");
  await create.getByLabel(fieldLabel("Name")).fill("db-check");
  await create.getByRole("button", { name: "Create script" }).first().click();
  await expect.poll(editorText).toContain("SELECT 1 AS answer");
  // Testing a new script saves it first, then shows its output.
  await page
    .getByRole("button", { name: /Test Draft/ })
    .first()
    .click();
  const log = page
    .getByRole("region", { name: "Test results" })
    .getByLabel("Run log");
  await expect(log).toContainText("answer", { timeout: 30000 });
  await expect(log).toContainText("(1 row)");

  await page.setViewportSize({ width: 390, height: 844 });
  assert.ok(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= window.innerWidth + 1,
    ),
    "Scripts overflows on mobile",
  );
  assert.deepEqual(errors, []);
  console.log(
    "Action runtime browser checks passed: runtime choice with templates and highlighting, container settings (server, image, shared-secret variables) saved and reloaded, Ansible inventory and container command fields, SQL on Core against PostgreSQL with a real run, mobile layout.",
  );
} finally {
  await browser.close();
  server?.kill();
}
