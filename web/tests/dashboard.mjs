import { chromium, expect } from "@playwright/test";
import assert from "node:assert/strict";
import { fieldLabel } from "./support.mjs";

// Dashboards against the real server: the first-run templates, widgets
// reading real data, edit mode with the widget picker, settings, keyboard
// moving and resizing that persist, undo, notes edited in place, a second
// dashboard from Manage dashboards, the start page preference, and the
// phone layout. Run it against a fresh workspace:
//   WMI_BASE_URL=http://127.0.0.1:8080 WMI_SETUP_TOKEN=... npm run test:dashboard
const base = process.env.WMI_BASE_URL;
const token = process.env.WMI_SETUP_TOKEN;
if (!base || !token)
  throw new Error(
    "Set WMI_BASE_URL and WMI_SETUP_TOKEN for a fresh test workspace",
  );

const browser = await chromium.launch({
  headless: true,
  ...(process.env.WMI_BROWSER_EXECUTABLE
    ? { executablePath: process.env.WMI_BROWSER_EXECUTABLE }
    : {}),
});
const page = await browser.newPage({ viewport: { width: 1440, height: 1000 } });
const errors = [];
page.on("pageerror", (e) => errors.push(e.message));
async function shot(name) {
  const dir = process.env.WMI_SCREENSHOT_DIR;
  if (dir)
    await page.screenshot({
      path: `${dir}/dashboard-${name}.png`,
      fullPage: true,
    });
}
const get = async (path) => {
  const res = await page.request.get(base + "/api" + path);
  assert.ok(res.ok(), path + ": " + res.status() + " " + (await res.text()));
  return res.json();
};
const widget = (name) =>
  page.locator(".dg-widget", {
    has: page.getByRole("heading", { name, exact: true }),
  });

try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel(fieldLabel("Username")).fill("dash-admin");
  await page
    .getByLabel(fieldLabel("Password"))
    .fill("browser-dashboard-password-2026");
  await page.getByRole("button", { name: "Create workspace" }).first().click();
  await page.waitForURL(/#Overview|\/$/);

  // The Dashboard area comes first in the switcher.
  await page.getByRole("button", { name: /Workspace area:/ }).click();
  const areas = page
    .getByRole("navigation", { name: "Workspace areas" })
    .getByRole("button");
  await expect(areas.first()).toHaveText(/^Dashboard/);
  await areas.first().click();

  // First run: templates.
  await expect(
    page.getByRole("heading", { name: "Build your first dashboard" }),
  ).toBeVisible();
  await shot("first-run");
  await page.getByRole("button", { name: "Use Operator home" }).click();
  await page.waitForURL(/#dashboard\/operator-home/);
  await expect(
    page.getByRole("heading", { name: "Operator home", level: 1 }),
  ).toBeVisible();
  // Widgets show real data, or say what they could not read.
  await expect(page.locator(".dg-verdict")).toBeVisible();
  await expect(widget("Estate summary").locator(".metric-strip")).toBeVisible();
  await expect(widget("Needs attention")).toBeVisible();
  await expect(widget("Servers")).toContainText(/No servers to show|Server/);
  await expect(widget("Open alerts")).toContainText("No open alerts");
  await shot("operator-home");

  // Edit: add a clock from the picker and set it up.
  await page.getByRole("button", { name: "Edit", exact: true }).click();
  await page.getByRole("button", { name: "Add", exact: true }).click();
  const picker = page.getByRole("dialog", { name: "Add a widget" });
  await picker.getByLabel("Search widgets").fill("time");
  await expect(picker.getByRole("button", { name: "Add Notes" })).toHaveCount(
    0,
  );
  await picker.getByRole("button", { name: "Add Clock" }).first().click();
  const settings = page.getByRole("dialog", { name: "Clock settings" });
  await settings.getByLabel("Title").fill("Berlin time");
  await settings
    .getByLabel(/Other time zones/)
    .fill("Europe/Berlin, America/New_York");
  await settings.getByRole("button", { name: "Apply" }).click();
  await expect(widget("Berlin time").locator(".dg-zones")).toContainText(
    "Berlin",
  );

  // Add notes too, then move and resize the clock with the keyboard.
  await page.getByRole("button", { name: "Add", exact: true }).click();
  await page
    .getByRole("dialog", { name: "Add a widget" })
    .getByRole("button", { name: "Add Notes" })
    .first()
    .click();
  await page
    .getByRole("dialog", { name: "Notes settings" })
    .getByRole("button", { name: "Apply" })
    .click();
  const grip = page.getByRole("button", { name: "Move or resize Berlin time" });
  await grip.focus();
  await page.keyboard.press("Space");
  await expect(grip).toHaveAttribute("aria-pressed", "true");
  await page.keyboard.press("ArrowUp");
  await page.keyboard.press("Shift+ArrowRight");
  await page.keyboard.press("Space");
  await expect(
    page.locator("[aria-live=polite]").filter({ hasText: "dropped" }),
  ).toHaveCount(1);
  // Undo takes back the resize-and-move, Redo puts it back.
  await page.getByRole("button", { name: "Undo" }).click();
  await page.getByRole("button", { name: "Redo" }).click();
  // The widget menu offers the same without dragging.
  const actions = widget("Berlin time").getByRole("button", {
    name: "Actions for Berlin time",
  });
  // The menu closes when the page scrolls, so scroll first.
  await actions.scrollIntoViewIfNeeded();
  await page.waitForTimeout(200);
  await actions.focus();
  await page.keyboard.press("Enter");
  await page
    .locator(".action-menu-list")
    .getByRole("menuitem", { name: "Move or resize…" })
    .click();
  const arrange = page.getByRole("dialog", {
    name: "Move or resize Berlin time",
  });
  await arrange.getByRole("button", { name: "Size M" }).click();
  await expect(arrange).toContainText("6 by 6");
  await arrange.getByRole("button", { name: "Close", exact: true }).click();
  await shot("editing");
  await page.getByRole("button", { name: "Done" }).click();
  await expect(
    page.getByRole("button", { name: "Edit", exact: true }),
  ).toBeVisible();

  const list = await get("/dashboards");
  const saved = await get("/dashboards/" + list[0].id);
  const clock = saved.widgets.find((w) => w.title === "Berlin time");
  assert.ok(clock, "clock saved");
  assert.deepEqual(clock.config.zones, ["Europe/Berlin", "America/New_York"]);
  const placed = saved.layouts.lg.find((it) => it.i === clock.id);
  assert.equal(placed.w, 6, "size M is six columns");
  assert.equal(placed.h, 6, "size M is six rows");

  // Notes are edited in place, without edit mode.
  const notes = widget("Notes");
  await notes.getByRole("button", { name: "Edit notes" }).click();
  await notes
    .getByLabel("Notes, in Markdown")
    .fill("# On call\n- **Ada** until Friday");
  await notes.getByRole("button", { name: "Save notes" }).click();
  await expect(notes.getByRole("heading", { name: "On call" })).toBeVisible();
  const after = await get("/dashboards/" + list[0].id);
  assert.match(
    after.widgets.find((w) => w.type === "notes").config.text,
    /Ada/,
  );

  // A second, blank dashboard from Manage dashboards; it joins the strip.
  await page.getByRole("link", { name: "Manage", exact: true }).click();
  await expect(
    page.getByRole("heading", { name: "Manage dashboards" }),
  ).toBeVisible();
  await page.getByRole("button", { name: "New dashboard" }).first().click();
  const create = page.getByRole("dialog", { name: "New dashboard" });
  await create.getByLabel(fieldLabel("Name")).fill("Night shift");
  await create
    .getByRole("button", { name: "Create dashboard" })
    .first()
    .click();
  await page.waitForURL(/#dashboard\/night-shift/);
  await expect(
    page.getByRole("heading", { name: "This dashboard is empty" }),
  ).toBeVisible();
  const strip = page.getByRole("navigation", { name: "Your dashboards" });
  await expect(
    strip.getByRole("link", { name: "Night shift" }),
  ).toHaveAttribute("aria-current", "page");
  await strip.getByRole("link", { name: "Operator home" }).click();
  await expect(
    page.getByRole("heading", { name: "Operator home", level: 1 }),
  ).toBeVisible();

  // The start page: after choosing it, WeManageIt opens the dashboard.
  await page.goto(base + "/#Manage%20dashboards");
  await page.getByRole("radio", { name: /My default dashboard/ }).check();
  await expect(
    page.getByRole("radio", { name: /My default dashboard/ }),
  ).toBeChecked();
  await expect
    .poll(async () => (await get("/dashboards/preferences")).startPage)
    .toBe("dashboard");
  await page.goto(base + "/");
  await expect(
    page.getByRole("heading", { name: "Operator home", level: 1 }),
  ).toBeVisible();

  // Phones: one column, no sideways scrolling.
  await page.setViewportSize({ width: 390, height: 844 });
  await page.reload();
  await expect(page.locator(".dg-verdict")).toBeVisible();
  await shot("phone");
  const columns = await page
    .locator(".dg-grid")
    .evaluate((g) => getComputedStyle(g).gridTemplateColumns.split(" ").length);
  assert.equal(columns, 1);
  assert.ok(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= window.innerWidth + 1,
    ),
    "Dashboard overflows on a phone",
  );
  assert.deepEqual(errors, []);
  console.log(
    "Dashboard browser checks passed: Dashboard area first, first-run templates, widgets with real data, picker search, settings, keyboard move and resize, undo and redo, menu sizes, persisted layout, notes in place, second dashboard from Manage, start page, phone layout.",
  );
} finally {
  await browser.close();
}
