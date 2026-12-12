import { chromium, expect } from "@playwright/test";
import assert from "node:assert/strict";
import path from "node:path";
import { spawn } from "node:child_process";
import { fieldLabel } from "./support.mjs";

// Core add-ons in the Marketplace: their own section apart from plugins,
// a detail page that says they are not plugins, install on a server and
// uninstall. Starts its own server: set WMI_SERVER_EXECUTABLE (a built
// server with DATABASE_URL, TLS=off and LISTEN_ADDR in the environment)
// and WMI_BASE_URL to match.
const base = process.env.WMI_BASE_URL;
if (!base || !process.env.WMI_SERVER_EXECUTABLE)
  throw new Error("Set WMI_BASE_URL and WMI_SERVER_EXECUTABLE.");
const shots = process.env.WMI_SCREENSHOT_DIR;

const server = spawn(process.env.WMI_SERVER_EXECUTABLE, [], {
  env: process.env,
  windowsHide: true,
  stdio: ["ignore", "pipe", "pipe"],
});
const token = await new Promise((resolve, reject) => {
  let output = "";
  const timeout = setTimeout(
    () => reject(new Error("Server startup timed out")),
    30000,
  );
  server.on("exit", (code) => {
    clearTimeout(timeout);
    reject(new Error(`Server exited ${code}: ${output.slice(-2000)}`));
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
const browser = await chromium.launch({
  headless: true,
  ...(process.env.WMI_BROWSER_EXECUTABLE
    ? { executablePath: process.env.WMI_BROWSER_EXECUTABLE }
    : {}),
});
const context = await browser.newContext({
  viewport: { width: 1440, height: 1000 },
  serviceWorkers: "block",
});
const page = await context.newPage();
const errors = [];
page.on("pageerror", (e) => errors.push(e.message));
const checks = [];
const nav = () =>
  page.getByRole("navigation", { name: "Main navigation", exact: true });
const shot = async (name) =>
  shots &&
  (await page.screenshot({
    path: path.join(shots, name + ".png"),
    fullPage: true,
  }));
const addonsSection = () => page.getByRole("region", { name: "Core add-ons" });
try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel(fieldLabel("Username")).fill("addon-admin");
  await page
    .getByLabel(fieldLabel("Password"))
    .fill("browser-addon-password-2026");
  await page.getByRole("button", { name: "Create workspace" }).first().click();
  await page
    .getByRole("heading", { name: "Operations Overview", exact: true })
    .waitFor();
  // A Docker server to install on.
  const created = await page.evaluate(async () => {
    const res = await fetch("/api/environments", {
      method: "POST",
      headers: { "Content-Type": "application/json", "X-WMI-Request": "1" },
      body: JSON.stringify({
        name: "storage-1",
        endpoint: "unix:///var/run/docker.sock",
      }),
    });
    return res.status;
  });
  assert.equal(created, 200);
  await page.getByRole("button", { name: /Workspace area:/ }).click();
  await page
    .getByRole("navigation", { name: "Workspace areas" })
    .getByRole("button", { name: /^Integrations/ })
    .click();
  await nav().getByRole("button", { name: "Marketplace", exact: true }).click();

  // Discover ends with the add-ons, apart from plugins and explained.
  const section = addonsSection();
  await expect(
    section.getByRole("heading", { name: "Core add-ons", level: 2 }),
  ).toBeVisible();
  await expect(
    section.getByText(
      /Unlike plugins, they don't manage an outside product; they extend Core\./,
    ),
  ).toBeVisible();
  // One card per add-on in Core's catalogue (internal/modules/addons/catalog),
  // less retired ones with nothing installed (Valkey, built into Core).
  await expect(section.getByRole("article")).toHaveCount(20);
  await expect(section.getByText("Core add-on", { exact: true })).toHaveCount(
    20,
  );
  const card = (name) =>
    section.getByRole("article").filter({
      has: page.getByRole("button", {
        name: new RegExp("^" + name + ": Core add-on details"),
      }),
    });
  await expect(card("Ollama").getByText("Heavy · opt-in")).toBeVisible();
  await expect(card("Meilisearch").getByText("Not used by Core")).toBeVisible();
  await expect(
    card("VictoriaMetrics").getByText("Used by Core today"),
  ).toBeVisible();
  await expect(card("Garage").getByText("Used by Core today")).toBeVisible();
  await expect(card("Garage").getByText("Not installed")).toBeVisible();
  await expect(card("Valkey")).toHaveCount(0);
  await shot("addons-discover");
  checks.push("separate section");

  // Its own rail entry, and search finds add-ons too.
  await page
    .getByRole("navigation", { name: "Marketplace sections" })
    .getByRole("button", { name: /Core Add-Ons/ })
    .click();
  await expect(addonsSection().getByRole("article")).toHaveCount(20);
  await page.getByRole("searchbox").fill("push notifications");
  // ntfy, and Apprise API, which also sends push notifications.
  await expect(addonsSection().getByRole("article")).toHaveCount(2);
  await expect(
    addonsSection().getByRole("button", { name: /^ntfy: Core add-on details/ }),
  ).toBeVisible();
  await page.getByRole("searchbox").fill("");
  checks.push("rail and search");

  // The whole card opens the details, which say it is not a plugin.
  await card("Garage").click({ position: { x: 24, y: 110 } });
  await expect(
    page.getByRole("heading", { name: "Garage", level: 1 }),
  ).toBeVisible();
  await expect(
    page.getByText("This is a Core add-on, not a plugin."),
  ).toBeVisible();
  await expect(page.getByText(/Backups › Repositories/)).toBeVisible();
  await expect(
    page.getByText(/dxflrs\/garage:v2\.4\.1@sha256:[a-f0-9]{64}/),
  ).toBeVisible();
  await shot("addons-detail");
  checks.push("detail");

  // Install on the server: generated secrets are not shown.
  await page.getByRole("button", { name: "Install", exact: true }).click();
  let dialog = page.getByRole("dialog");
  await expect(dialog.getByLabel("Server")).toHaveValue(/.+/);
  await expect(dialog.getByLabel("Stack name")).toHaveValue("wmi-garage");
  await expect(dialog.getByLabel("RPC secret")).toHaveValue("");
  await dialog.getByRole("button", { name: "Install", exact: true }).click();
  await expect(dialog).toHaveCount(0);
  const installs = page.locator(".addon-installs");
  await expect(installs.getByText("storage-1")).toBeVisible();
  await expect(installs.getByText(/Stack wmi-garage/)).toBeVisible();
  checks.push("install");

  // Back returns to the Marketplace.
  await page.goBack();
  await expect(addonsSection()).toBeVisible();
  await expect(
    card("Garage").getByText(/Installing|Unhealthy|Installed|Running/),
  ).toBeVisible();
  await page.goForward();
  await expect(
    page.getByRole("heading", { name: "Garage", level: 1 }),
  ).toBeVisible();

  // Narrow screens: no sideways scrolling.
  await page.setViewportSize({ width: 390, height: 844 });
  const overflow = await page.evaluate(
    () => document.documentElement.scrollWidth - window.innerWidth,
  );
  assert.ok(overflow <= 1, `page scrolls sideways by ${overflow}px`);
  await page.setViewportSize({ width: 1440, height: 1000 });

  // The page follows the deployment until it settles; without Docker on
  // the test server the execution fails, so the add-on is unhealthy.
  await expect(installs.getByText("Unhealthy")).toBeVisible({
    timeout: 90000,
  });
  checks.push("status");

  // Uninstall.
  await page
    .getByRole("button", { name: "Uninstall Garage from storage-1" })
    .click();
  dialog = page.getByRole("dialog");
  await expect(dialog.getByText(/volumes are kept/)).toBeVisible();
  await dialog.getByRole("button", { name: "Uninstall", exact: true }).click();
  await expect(
    page.getByText("Not Installed", { exact: true }).first(),
  ).toBeVisible();
  await expect(page.locator(".addon-installs")).toHaveCount(0);
  checks.push("uninstall");

  assert.deepEqual(errors, []);
  console.log(
    "Add-on browser checks passed: " + checks.join(", ") + ", mobile layout.",
  );
} catch (e) {
  await shot("failure").catch(() => {});
  throw e;
} finally {
  await browser.close();
  server.kill();
}
