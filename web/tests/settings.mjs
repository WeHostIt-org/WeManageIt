import { chromium, expect } from "@playwright/test";
import { spawn } from "node:child_process";
import assert from "node:assert/strict";
import { fieldLabel } from "./support.mjs";

// Settings' category bar: each category's link and the Back button, the
// filter, the prompt before unsaved changes are dropped (from a tab, Back
// and the palette), live updates while a card is clean or being edited,
// the select on a phone, and what someone who is not an administrator
// sees. Use a fresh workspace: set WMI_BASE_URL and WMI_SETUP_TOKEN, or
// WMI_SERVER_EXECUTABLE to start Core here and read its setup token.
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
  viewport: { width: 1280, height: 900 },
});
const page = await context.newPage();
const errors = [];
page.on("pageerror", (e) => errors.push(e.message));
async function shot(name, p = page) {
  const dir = process.env.WMI_SCREENSHOT_DIR;
  if (dir) await p.screenshot({ path: `${dir}/settings-${name}.png` });
}
async function request(route, method = "GET", data) {
  const r = await context.request.fetch(base + "/api" + route, {
    method,
    data,
    headers: { "X-WMI-Request": "1" },
  });
  assert.ok(r.ok(), `${method} ${route}: ${r.status()} ${await r.text()}`);
  return r.json();
}
const hash = (p = page) => p.evaluate(() => location.hash);
const tabs = (p = page) =>
  p.getByRole("tablist", { name: "Settings categories" }).getByRole("tab");
const tab = (name, p = page) =>
  p
    .getByRole("tablist", { name: "Settings categories" })
    .getByRole("tab", { name: new RegExp("^" + name) });
const prompt = (p = page) =>
  p.getByRole("dialog", { name: "Discard Unsaved Changes?" });

try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel(fieldLabel("Username")).fill("settings-admin");
  await page
    .getByLabel(fieldLabel("Password"))
    .fill("browser-settings-password-2026");
  await page.getByRole("button", { name: "Create workspace" }).first().click();
  await expect(page.getByText("Workspace area")).toBeVisible({
    timeout: 30000,
  });

  // Routes: #settings opens General; each category has its own link; Back
  // returns; unknown categories fall back; ?card= brings a card into view.
  await page.goto(base + "/#settings");
  await expect(tab("General")).toHaveAttribute("aria-selected", "true");
  await expect.poll(() => hash()).toBe("#settings/general");
  assert.deepEqual(await tabs().allInnerTexts(), [
    "General",
    "Your Account",
    "People & Access",
    "Security",
    "Notifications",
    "Flows",
    "Observability",
    "Search",
    "Updates & Platform",
  ]);
  await tab("Security").click();
  await expect.poll(() => hash()).toBe("#settings/security");
  await expect(
    page.getByRole("heading", { name: "HTTPS Certificate" }),
  ).toBeVisible();
  // Security's cards load at once from a cold server: allow them longer.
  await expect(
    page.getByRole("heading", { name: "Recording and Retention" }),
  ).toBeVisible({ timeout: 20000 });
  await page.goBack();
  await expect.poll(() => hash()).toBe("#settings/general");
  await expect(tab("General")).toHaveAttribute("aria-selected", "true");
  await page.goForward();
  await expect(tab("Security")).toHaveAttribute("aria-selected", "true");
  await page.goto(base + "/#settings/nonsense");
  await expect.poll(() => hash()).toBe("#settings/general");
  await page.goto(base + "/#Settings");
  await expect.poll(() => hash()).toBe("#settings/general");
  await page.goto(base + "/#settings/platform?card=replicas");
  await expect(tab("Updates & Platform")).toHaveAttribute(
    "aria-selected",
    "true",
  );
  await expect
    .poll(() => page.evaluate(() => document.activeElement?.id))
    .toBe("settings-card-replicas");
  // The keyboard moves between tabs.
  await tab("Updates & Platform").focus();
  await page.keyboard.press("Home");
  await expect.poll(() => hash()).toBe("#settings/general");
  await shot("general");

  // The filter finds a field's card in another category.
  const filter = page.getByRole("combobox", { name: "Find a setting" });
  await filter.fill("smtp host");
  await expect(page.getByRole("option", { name: /Mail Server/ })).toBeVisible();
  await shot("filter");
  await page.keyboard.press("Enter");
  await expect.poll(() => hash()).toBe("#settings/notifications?card=mail");
  await expect(tab("Notifications")).toHaveAttribute("aria-selected", "true");
  await filter.fill("terminal settings zzz");
  await expect(page.getByText(/No settings match/)).toBeVisible();
  await filter.fill("terminal");
  await page
    .getByRole("group", { name: "On Other Pages" })
    .getByRole("option", { name: /Terminals/ })
    .click();
  await expect.poll(() => hash()).toBe("#Terminals");

  // Unsaved changes: a tab, Back and the palette ask; Stay keeps them and
  // the address, Discard goes.
  await page.goto(base + "/#settings/notifications");
  const host = page.getByLabel(fieldLabel("SMTP host"));
  await host.fill("smtp.example.org");
  await expect(tab("Notifications")).toContainText("unsaved changes");
  await tab("Security").click();
  await expect(prompt()).toBeVisible();
  await expect(prompt()).toContainText("Mail Server has changes");
  await shot("discard");
  await prompt().getByRole("button", { name: "Stay" }).click();
  await expect(prompt()).toBeHidden();
  await expect(tab("Notifications")).toHaveAttribute("aria-selected", "true");
  await expect(host).toHaveValue("smtp.example.org");
  await page.goBack();
  await expect(prompt()).toBeVisible();
  await prompt().getByRole("button", { name: "Stay" }).click();
  await expect.poll(() => hash()).toBe("#settings/notifications");
  await expect(host).toHaveValue("smtp.example.org");
  // Leaving Settings from the sidebar asks too.
  await page
    .getByRole("navigation", { name: "Main navigation", exact: true })
    .getByRole("button")
    .first()
    .click();
  await expect(prompt()).toBeVisible();
  await prompt().getByRole("button", { name: "Stay" }).click();
  await expect.poll(() => hash()).toBe("#settings/notifications");
  await tab("Security").click();
  await prompt().getByRole("button", { name: "Discard Changes" }).click();
  await expect.poll(() => hash()).toBe("#settings/security");
  await tab("Notifications").click();
  await expect(prompt()).toBeHidden();
  await expect(page.getByLabel(fieldLabel("SMTP host"))).toHaveValue("");

  // The palette opens a category's card.
  await page.keyboard.press("Control+k");
  await page
    .getByRole("combobox", { name: "Search the workspace" })
    .fill("#prometheus metrics");
  await page.getByRole("option", { name: "Prometheus Metrics" }).click();
  await expect.poll(() => hash()).toBe("#settings/observability?card=metrics");

  // Live: a clean card takes another administrator's change; a card being
  // edited keeps the input and offers Reload.
  await page.goto(base + "/#settings/general");
  const name = page.getByLabel(fieldLabel("Workspace name"));
  await expect(name).toHaveValue(/.+/);
  const current = await request("/settings");
  await request("/settings", "PUT", { ...current, instanceName: "Live One" });
  await expect(name).toHaveValue("Live One", { timeout: 20000 });
  await page.getByLabel("Refresh interval (seconds)").fill("42");
  await request("/settings", "PUT", { ...current, instanceName: "Live Two" });
  await expect(page.getByText(/Updated elsewhere/)).toBeVisible({
    timeout: 20000,
  });
  await expect(name).toHaveValue("Live One");
  await shot("live");
  await page.getByRole("button", { name: "Reload", exact: true }).click();
  await expect(name).toHaveValue("Live Two");
  await expect(page.getByText(/Updated elsewhere/)).toBeHidden();
  // Saving Container Access keeps the name another card set.
  await tab("People & Access").click();
  await page.getByLabel("Who can read logs").selectOption("admin");
  await page
    .getByRole("region", { name: "Container access" })
    .getByRole("button", { name: "Save Settings" })
    .click();
  await expect
    .poll(async () => (await request("/settings")).logsRole)
    .toBe("admin");
  assert.equal((await request("/settings")).instanceName, "Live Two");

  // Phone: the bar is a select.
  await page.setViewportSize({ width: 390, height: 800 });
  await expect(tabs().first()).toBeHidden();
  const select = page.getByLabel(fieldLabel("Category"));
  await expect(select).toBeVisible();
  await select.selectOption("security");
  await expect.poll(() => hash()).toBe("#settings/security");
  assert.ok(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= window.innerWidth + 1,
    ),
    "the page scrolls sideways on a phone",
  );
  await shot("phone");
  await page.setViewportSize({ width: 1280, height: 900 });

  // Someone who is not an administrator: Your Account and People & Access,
  // and administrators' categories fall back with a word why.
  await request("/users", "POST", {
    username: "settings-viewer",
    password: "browser-viewer-password-2026",
    role: "viewer",
  });
  const other = await browser.newContext({
    viewport: { width: 1280, height: 900 },
  });
  const viewer = await other.newPage();
  viewer.on("pageerror", (e) => errors.push(e.message));
  await viewer.goto(base);
  await viewer.getByLabel(fieldLabel("Username")).fill("settings-viewer");
  await viewer
    .getByLabel(fieldLabel("Password"))
    .fill("browser-viewer-password-2026");
  await viewer.getByRole("button", { name: "Sign In", exact: true }).click();
  await expect(viewer.getByText("Workspace area")).toBeVisible({
    timeout: 30000,
  });
  await viewer.goto(base + "/#settings");
  await expect.poll(() => hash(viewer)).toBe("#settings/account");
  assert.deepEqual(await tabs(viewer).allInnerTexts(), [
    "Your Account",
    "People & Access",
  ]);
  await tab("People & Access", viewer).click();
  await expect(
    viewer.getByRole("heading", { name: "Access Boundaries" }),
  ).toBeVisible();
  await expect(viewer.getByRole("heading", { name: "People" })).toHaveCount(0);
  await viewer.goto(base + "/#settings/security");
  await expect.poll(() => hash(viewer)).toBe("#settings/account");
  await expect(viewer.getByText(/isn.t available to you/)).toBeVisible();
  const vf = viewer.getByRole("combobox", { name: "Find a setting" });
  await vf.fill("smtp");
  await expect(viewer.getByText(/No settings match/)).toBeVisible();
  await shot("viewer", viewer);
  await other.close();

  assert.deepEqual(errors, []);
  console.log("settings: all checks passed");
} catch (e) {
  // What the page showed when a check failed.
  await shot("failure").catch(() => {});
  console.error(
    "Page at failure:",
    await page
      .evaluate(() => location.hash + "\n" + document.body.innerText)
      .catch(() => ""),
  );
  throw e;
} finally {
  await browser.close();
  server?.kill();
}
