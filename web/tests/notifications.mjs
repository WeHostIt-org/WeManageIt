import { chromium, expect } from "@playwright/test";
import assert from "node:assert/strict";
import path from "node:path";
import { spawn } from "node:child_process";
import { fieldLabel } from "./support.mjs";

// The Notifications workspace's Subscribers and Settings pages
// (docs/NOTIFICATIONS.md#the-subscribers-page): adding an external
// subscriber to a list, its page and preferences, an audience with what
// it reaches, Trash and Restore, and saving Settings with the leave guard.
// Starts its own server on an empty database: set WMI_SERVER_EXECUTABLE (a
// built server with DATABASE_URL, TLS=off and LISTEN_ADDR in the
// environment) and WMI_BASE_URL to match.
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
const open = (name) => nav().getByRole("button", { name, exact: true }).click();
const request = (url, method = "GET", body) =>
  page.evaluate(
    async ({ url, method, body }) => {
      const res = await fetch("/api" + url, {
        method,
        headers: { "Content-Type": "application/json", "X-WMI-Request": "1" },
        body: body ? JSON.stringify(body) : undefined,
      });
      return { status: res.status, body: await res.json().catch(() => null) };
    },
    { url, method, body },
  );
const shot = async (name) =>
  shots &&
  (await page.screenshot({
    path: path.join(shots, name + ".png"),
    fullPage: true,
  }));
try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel(fieldLabel("Username")).fill("notify-admin");
  await page
    .getByLabel(fieldLabel("Password"))
    .fill("browser-notify-password-2026");
  await page.getByRole("button", { name: "Create workspace" }).first().click();
  await page
    .getByRole("heading", { name: "Operations Overview", exact: true })
    .waitFor();
  await page.getByRole("button", { name: /Workspace area:/ }).click();
  await page
    .getByRole("navigation", { name: "Workspace areas" })
    .getByRole("button", { name: /^Notifications/ })
    .click();

  // A list to add the subscriber to.
  const list = await request("/notify/audiences", "POST", {
    name: "Customers",
    kind: "list",
    members: [],
  });
  assert.equal(list.status, 201);

  // People: the administrator is a subscriber already; add an external one.
  await open("Subscribers");
  await expect(
    page.getByRole("heading", { name: "Subscribers", level: 1 }),
  ).toBeVisible();
  const people = page.getByRole("table", { name: "People" });
  await expect(people).toContainText("notify-admin");
  await expect(people).toContainText("Person");
  await page
    .getByRole("button", { name: "Add External Subscriber" })
    .first()
    .click();
  let dialog = page.getByRole("dialog");
  await dialog.getByLabel("Name").fill("Acme Ltd");
  await dialog.getByLabel("Reference").fill("CUST-0042");
  await dialog.getByLabel("Add to list").selectOption({ label: "Customers" });
  await expect(dialog.getByText("List · Customers")).toBeVisible();
  await dialog.getByRole("button", { name: "Add Subscriber" }).first().click();
  await expect(
    page.getByRole("heading", { name: "Acme Ltd", level: 1 }),
  ).toBeVisible();
  await expect(page.getByText("Unreachable").first()).toBeVisible();
  await expect(page.getByText(/No contact methods yet/)).toBeVisible();
  await expect(
    page.getByRole("button", { name: "Add Contact Method" }),
  ).toBeVisible();
  checks.push("add external subscriber");

  // Preferences: editable for an external subscriber, with one Save.
  await page.getByRole("tab", { name: "Preferences" }).click();
  const save = page.getByRole("button", { name: "Save", exact: true });
  await expect(save).toBeDisabled();
  await page.getByLabel("Minimum level for Default").selectOption("critical");
  await expect(page.getByText(/Unsaved changes/)).toBeVisible();
  await save.click();
  await expect(page.getByRole("status")).toContainText("Changes saved");
  const subs = (await request("/notify/subscribers?kind=external")).body;
  const acme = subs.find((s) => s.name === "Acme Ltd");
  const prefs = (await request(`/notify/subscribers/${acme.id}/preferences`))
    .body;
  assert.equal(prefs.default.minLevel, "critical");
  await page.getByRole("tab", { name: "Deliveries" }).click();
  await expect(
    page.getByText(/Nothing has been sent to Acme Ltd/),
  ).toBeVisible();
  checks.push("preferences");

  // Back on the list, search by reference; Trash and Restore.
  await page
    .getByRole("navigation", { name: "Breadcrumb" })
    .getByRole("button", { name: "Subscribers" })
    .click();
  await page.getByPlaceholder("Search by name or reference").fill("cust-00");
  await expect(people.getByRole("row")).toHaveCount(2);
  await expect(people).toContainText("List · Customers");
  await people.getByRole("link", { name: "Acme Ltd" }).click();
  await page.getByRole("button", { name: "Move to Trash" }).click();
  await page
    .getByRole("dialog")
    .getByRole("button", { name: "Move to Trash" })
    .click();
  await expect(page.getByRole("status")).toContainText("is in Trash");
  await page.getByRole("button", { name: "Restore" }).click();
  await expect(page.getByRole("status")).toContainText("is restored");
  checks.push("trash and restore");

  // Audiences: Follows, Reaches Now, Used By, and adding one.
  await page.evaluate(() => (location.hash = "#Subscribers?tab=audiences"));
  const audiences = page.getByRole("table", { name: "Audiences" });
  await expect(audiences).toContainText("Customers");
  await expect(audiences).toContainText("Hand-made");
  await expect(audiences).toContainText("Not used");
  await page.getByRole("button", { name: "Add Audience" }).first().click();
  dialog = page.getByRole("dialog");
  await dialog.getByLabel("Name").fill("Admins");
  await dialog
    .getByLabel("Add members")
    .selectOption({ label: "notify-admin" });
  await dialog.getByRole("button", { name: "Add Audience" }).first().click();
  await expect(page.getByRole("status")).toContainText("Admins is added");
  await expect(audiences).toContainText("Admins");
  checks.push("audiences");

  // Settings: one Save, a refused value, and the leave guard.
  await open("Settings");
  await expect(
    page.getByRole("heading", { name: "Notification Settings", level: 1 }),
  ).toBeVisible();
  const settingsSave = page.getByRole("button", { name: "Save", exact: true });
  await expect(settingsSave).toBeDisabled();
  await page.getByLabel("Keep Events And Their Traces (Days)").fill("120");
  await settingsSave.click();
  await expect(page.getByText("Keep events for 7 to 90 days.")).toBeVisible();
  await page.getByLabel("Keep Events And Their Traces (Days)").fill("45");
  await page
    .getByLabel("Public Sender Name")
    .fill("Example Shop Notifications");
  await settingsSave.click();
  await expect(page.getByRole("status")).toContainText("Changes saved");
  const settings = (await request("/notify/settings")).body;
  assert.equal(settings.eventDays, 45);
  assert.equal(settings.senderName, "Example Shop Notifications");
  await page.getByLabel("Daily Digests Go Out At").fill("07:15");
  await open("Subscribers");
  dialog = page.getByRole("dialog", { name: "Discard Changes?" });
  await expect(dialog).toBeVisible();
  await dialog.getByRole("button", { name: "Keep Editing" }).click();
  await expect(page.getByLabel("Daily Digests Go Out At")).toHaveValue("07:15");
  checks.push("settings");

  assert.deepEqual(errors, []);
  console.log(
    "Notifications browser checks passed: " + checks.join(", ") + ".",
  );
} catch (e) {
  await shot("failure").catch(() => {});
  throw e;
} finally {
  await browser.close();
  server.kill();
}
