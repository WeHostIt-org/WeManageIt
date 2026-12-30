import assert from "node:assert/strict";
import { chromium, expect } from "@playwright/test";
import { createWorkspace, fieldLabel } from "./support.mjs";

// A home page of one's own (#54), against the real server: Customize on
// Overview, the widgets made for it, opening it after sign-in, resetting it
// to the default, and the default administrators choose for everyone and
// for groups. WMI_SCREENSHOTS saves screenshots there.
const base = process.env.WMI_BASE_URL,
  token = process.env.WMI_SETUP_TOKEN,
  shots = process.env.WMI_SCREENSHOTS;
if (!base || !token)
  throw new Error("Set WMI_BASE_URL and WMI_SETUP_TOKEN of a disposable Core");
const browser = await chromium.launch({
  headless: true,
  ...(process.env.WMI_BROWSER_EXECUTABLE
    ? { executablePath: process.env.WMI_BROWSER_EXECUTABLE }
    : {}),
});
const page = await browser.newPage({ viewport: { width: 1440, height: 1800 } });
const errors = [];
page.on("pageerror", (e) => errors.push(e.message));
const shot = (name) =>
  shots && page.screenshot({ path: `${shots}/home-page-${name}.png` });
const send = async (method, path, data) => {
  const r = await page.request.fetch(base + "/api" + path, {
    method,
    headers: { "X-WMI-Request": "1" },
    data,
  });
  assert.ok(r.ok(), `${method} ${path}: ${r.status()} ${await r.text()}`);
  return r.json();
};
const button = (name) => page.getByRole("button", { name, exact: true });
const title = (name) => page.getByRole("heading", { level: 1, name });
try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel(fieldLabel("Username")).fill("home-admin");
  await page.getByLabel(fieldLabel("Password")).fill("browser-home-page-2026");
  await createWorkspace(page);

  // Customize: a home page starting from what Overview shows, open for
  // editing with the widget list.
  await page.goto(base + "/#Overview");
  await button("Customize").click();
  const dialog = page.getByRole("dialog", {
    name: "Make a Home Page of Your Own",
  });
  await expect(
    dialog.getByRole("radio", { name: /What Overview Shows Now/ }),
  ).toBeChecked();
  await shot("customize");
  await dialog.getByRole("button", { name: "Make My Home Page" }).click();
  await expect(title("My Home")).toBeVisible();
  assert.ok(!page.url().includes("edit="), "the link does not keep edit");
  const picker = page.getByRole("dialog");
  for (const name of [
    "AI Usage and Spending",
    "Costs",
    "Open Incidents",
    "My Work",
    "Flow Runs",
    "Upcoming Schedules",
    "Backups",
    "Estate Health",
  ])
    await expect(picker.getByText(name, { exact: true }).first()).toBeVisible();
  await page.keyboard.press("Escape");
  await button("Cancel").click();
  let prefs = await send("GET", "/dashboards/preferences");
  assert.equal(prefs.startPage, "dashboard");
  const home = await send("GET", "/dashboards/" + prefs.defaultDashboardId);
  assert.deepEqual(
    home.widgets.map((w) => w.type),
    ["estate-summary", "attention", "recent", "estate-health"],
  );

  // It opens after signing in, with every new widget's data read.
  const types = [
    "ai-usage",
    "costs",
    "incidents",
    "work",
    "flow-runs",
    "schedules",
    "backups",
    "estate-health",
  ];
  await send("POST", "/incidents", { title: "Checkout is slow", severity: 2 });
  const full = await send("PUT", "/dashboards/" + home.id, {
    name: home.name,
    description: home.description,
    look: home.look,
    locked: false,
    compact: true,
    version: home.version,
    widgets: types.map((type) => ({ id: type, type })),
    layouts: {
      lg: types.map((i, n) => ({
        i,
        x: (n % 3) * 4,
        y: Math.floor(n / 3) * 8,
        w: 4,
        h: 8,
      })),
    },
  });
  const data = await send("GET", `/dashboards/${home.id}/data`);
  for (const [key, r] of Object.entries(data.keys))
    assert.equal(r.status, 200, `${key}: ${r.error}`);
  await page.goto("about:blank");
  await page.goto(base);
  await expect(title("My Home")).toBeVisible();
  for (const text of [
    "This month, no limit set",
    "This month so far.",
    "#1 Checkout is slow",
    "Nobody is on call now.",
    "Nothing is assigned to you",
    "No Flow has run yet.",
    "Nothing is due in the next 24 hours.",
    "No backup policies yet.",
    "No environments yet.",
  ])
    await expect(page.getByText(text).first()).toBeVisible();
  await shot("widgets");

  // Customize now opens the home page they have.
  await page.goto(base + "/#Overview");
  await button("Customize").click();
  await expect(title("My Home")).toBeVisible();
  await page.keyboard.press("Escape");
  await button("Cancel").click();

  // The menu: Overview first instead, and back; then a reset, which keeps
  // the version before.
  const menu = page.getByRole("button", { name: "Actions for My Home" });
  await menu.click();
  await shot("menu");
  await page
    .getByRole("menuitem", { name: "Open on Overview Instead" })
    .click();
  await menu.click();
  await page.getByRole("menuitem", { name: "Open After I Sign In" }).click();
  await expect(page.getByText("Opens after you sign in")).toBeVisible();
  await menu.click();
  await page.getByRole("menuitem", { name: /Reset to the Default/ }).click();
  await page
    .getByRole("dialog", { name: "Reset My Home to the Default?" })
    .getByRole("button", { name: "Reset to the Default" })
    .click();
  await expect(
    page.getByRole("heading", { name: "Needs Attention" }),
  ).toBeVisible();
  const versions = await send("GET", `/dashboards/${home.id}/versions`);
  assert.equal(versions[0].message, "Reset to the default");
  assert.equal(versions[0].version, full.version + 1);

  // An administrator's default, for everyone and for a group.
  await send("POST", "/iam/groups", { name: "Support", role: "" });
  const company = await send("POST", "/dashboards", {
    name: "Company",
    template: "operator-home",
  });
  await page.goto(base + "/#Manage%20dashboards");
  await page.getByRole("tab", { name: "Default for Everyone" }).click();
  await page
    .getByLabel("Home page", { exact: true })
    .selectOption({ label: "Company" });
  await page.getByLabel("People may make a home page of their own").uncheck();
  await button("Add a Group").click();
  await expect(button("Save")).toBeDisabled();
  await page
    .getByLabel("Home page for Support")
    .selectOption({ label: "My Home" });
  await button("Save").click();
  await expect(page.getByText("Default home pages saved")).toBeVisible();
  await shot("default");
  const saved = await send("GET", "/dashboards/home");
  assert.equal(saved.everyone, company.id);
  assert.equal(saved.ownPages, false);
  assert.equal(saved.groups[0].group, "Support");

  // Someone else starts on it and cannot replace it.
  await send("POST", "/users", {
    username: "home-viewer",
    password: "browser-home-viewer-2026",
    role: "viewer",
  });
  const other = await browser.newContext({
    viewport: { width: 390, height: 844 },
  });
  const phone = await other.newPage();
  phone.on("pageerror", (e) => errors.push(e.message));
  await phone.goto(base);
  await phone.getByLabel(fieldLabel("Username")).fill("home-viewer");
  await phone
    .getByLabel(fieldLabel("Password"))
    .fill("browser-home-viewer-2026");
  await phone.getByRole("button", { name: /^Sign in$/i }).click();
  await phone
    .getByRole("button", { name: "Skip for Now", exact: true })
    .click();
  await expect(
    phone.getByRole("heading", { level: 1, name: "Company" }),
  ).toBeVisible();
  await expect(phone.getByRole("button", { name: "Edit" })).toHaveCount(0);
  await expect(phone.getByRole("button", { name: "Customize" })).toHaveCount(0);
  assert.ok(
    await phone.evaluate(
      () => document.documentElement.scrollWidth <= innerWidth,
    ),
    "no sideways scroll on a phone",
  );
  if (shots) await phone.screenshot({ path: `${shots}/home-page-phone.png` });
  assert.deepEqual(errors, []);
  console.log("home page: all checks passed");
} finally {
  await browser.close();
}
