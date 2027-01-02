// Names, focus and announcements in the app's shell, a tab strip, a dialog,
// a table and the way to the reading settings from either header, in a real
// browser against the built app (npm run build), with Core's API mocked.
//
//   node tests/a11y-shell.mjs [dist]
//
// WMI_BROWSER_EXECUTABLE picks the browser (default: Edge); WMI_SHOTS names
// a folder for screenshots.
import { chromium } from "@playwright/test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { accountMenu } from "./support.mjs";

const web = path.join(path.dirname(fileURLToPath(import.meta.url)), "..");
const dist = path.resolve(process.argv[2] || path.join(web, "dist"));
if (!fs.existsSync(path.join(dist, "index.html")))
  throw new Error("Build the app first (npm run build), or pass its folder");
const shots = process.env.WMI_SHOTS || "";
if (shots) fs.mkdirSync(shots, { recursive: true });
const types = {
  ".js": "text/javascript",
  ".css": "text/css",
  ".html": "text/html",
  ".svg": "image/svg+xml",
  ".json": "application/json",
  ".woff2": "font/woff2",
  ".png": "image/png",
};
const now = Date.now();
const iso = (ms) => new Date(ms).toISOString();

const policy = {
  id: "p1",
  name: "Office Hours",
  description: "",
  enabled: true,
  principals: [],
  principalNames: {},
  connections: [],
  folders: [],
  tags: [],
  days: [1, 2, 3, 4, 5],
  start: "08:00",
  end: "18:00",
  timeZone: "UTC",
  protocols: ["ssh"],
  clipboard: false,
  clipboardKb: 0,
  fileTransfer: false,
  transferMb: 0,
  recordingRequired: false,
  stepUp: false,
  approvalRequired: false,
  breakGlass: false,
  maxMinutes: 60,
  idleMinutes: 15,
  approverGroups: [],
  updatedBy: "alex",
  updatedAt: iso(now - 86400000),
};
const settings = {
  approvalWorkspace: "",
  requestMaxMinutes: 240,
  requestWaitHours: 24,
  breakGlassMinutes: 60,
  reviewDays: 90,
};

const browser = await chromium.launch({
  headless: true,
  ...(process.env.WMI_BROWSER_EXECUTABLE
    ? { executablePath: process.env.WMI_BROWSER_EXECUTABLE }
    : { channel: "msedge" }),
});
// The header the person uses: new or classic.
let switcher = "new";
async function session(role) {
  const calls = [];
  const context = await browser.newContext({
    viewport: { width: 1440, height: 900 },
  });
  await context.route("http://wmi.test/**", async (route) => {
    const req = route.request();
    const url = new URL(req.url());
    if (!url.pathname.startsWith("/api/")) {
      const file = path.join(
        dist,
        url.pathname === "/" ? "index.html" : url.pathname,
      );
      if (!fs.existsSync(file)) return route.fulfill({ status: 404 });
      return route.fulfill({
        body: fs.readFileSync(file),
        contentType: types[path.extname(file)] || "application/octet-stream",
      });
    }
    const p = url.pathname.slice(4);
    calls.push({ method: req.method(), path: p, body: req.postData() });
    const json = (body, status = 200) =>
      route.fulfill({
        status,
        contentType: "application/json",
        body: JSON.stringify(body),
      });
    if (p === "/me")
      return json({ id: "u1", username: "alex", role, displayName: "Alex" });
    if (p === "/me/sections")
      return json({ hidden: [], sidebarCollapsed: false, locks: {}, switcher });
    if (p === "/events") return route.abort();
    if (p === "/tenancy/me") return route.fulfill({ status: 404 });
    if (p === "/auth/status") return json({ setupRequired: false });
    if (p === "/settings")
      return json({ instanceName: "WeManageIt", refreshSeconds: 60 });
    if (p === "/remote/connections")
      return json({ manage: true, folders: [], connections: [] });
    if (p === "/remote/policies") return json([policy]);
    if (p === "/remote/access-settings") {
      // Saving takes a while, long enough to be told about.
      if (req.method() === "PUT") await new Promise((r) => setTimeout(r, 1800));
      return json(settings);
    }
    if (p === "/workspaces") return json([]);
    if (p === "/iam/groups") return json([]);
    if (p === "/users") return json([{ id: "u1", username: "alex" }]);
    if (
      req.method() === "GET" &&
      /^\/(environments|invitations|plugins|websites\/sites)$/.test(p)
    )
      return json([]);
    return route.fulfill({ status: 404, body: "{}" });
  });
  const page = await context.newPage();
  const errors = [];
  page.on("pageerror", (e) => errors.push(e.message));
  return { context, page, calls, errors };
}
async function open(page, errors, hash, heading) {
  await page.goto("http://wmi.test/" + hash);
  await page
    .getByRole("heading", { name: heading })
    .waitFor({ timeout: 15000 })
    .catch(async (e) => {
      console.error(
        errors,
        (await page.locator("body").innerText()).slice(0, 800),
      );
      throw e;
    });
}
async function shot(page, name) {
  if (shots) await page.screenshot({ path: path.join(shots, name) });
}
const { context, page, errors } = await session("admin");
const client = await context.newCDPSession(page);
// What assistive technology reads: controls with a role but no name.
const controls = new Set([
  "button",
  "link",
  "textbox",
  "searchbox",
  "combobox",
  "checkbox",
  "radio",
  "switch",
  "tab",
  "menuitem",
  "slider",
  "spinbutton",
  "dialog",
  "tablist",
  "navigation",
]);
async function unnamed() {
  const { nodes } = await client.send("Accessibility.getFullAXTree");
  const seen = nodes.filter((n) => !n.ignored && controls.has(n.role?.value));
  assert.ok(seen.length > 3, "the page has controls");
  return seen.filter((n) => !n.name?.value?.trim()).map((n) => n.role.value);
}
// Where the focus is: the landmark or box that holds it, and its name.
const focus = () =>
  page.evaluate(() => {
    const e = document.activeElement;
    const place = e.closest("dialog, [role=dialog], main, nav, header, aside");
    return {
      tag: e.tagName,
      text: (e.getAttribute("aria-label") || e.textContent || "").trim(),
      skip: e.matches(".skip-link"),
      place: place
        ? place.getAttribute("role") || place.tagName.toLowerCase()
        : "",
      shown: (() => {
        const r = e.getBoundingClientRect();
        return r.width > 0 && r.height > 0;
      })(),
    };
  });

await open(page, errors, "#Access%20policies", "Access Policies");
await page.locator("tbody tr").first().waitFor();

// Names: the shell, the page and its table.
assert.deepEqual(await unnamed(), [], "every control in the shell has a name");
assert.ok(
  await page.evaluate(() =>
    [...document.querySelectorAll("main table")].every(
      (t) =>
        t.querySelectorAll("thead th").length > 0 &&
        // The scrolling region around a table carries its name.
        !!t.closest("table[aria-label], [role=region][aria-label]"),
    ),
  ),
  "tables have column headers and a name",
);

// Focus order: Skip to Content first, then the shell, then the page.
await page.keyboard.press("Tab");
assert.ok((await focus()).skip, "the first stop is Skip to Content");
const places = [];
for (let i = 0; i < 200; i++) {
  await page.keyboard.press("Tab");
  const f = await focus();
  if (f.tag === "BODY") break;
  assert.ok(f.shown, `a hidden control takes the focus: ${f.text}`);
  places.push(f.place);
  if (f.place === "main") break;
}
assert.equal(places.at(-1), "main", "Tab reaches the page after the shell");
await page.evaluate(() => document.querySelector(".skip-link").focus());
await page.keyboard.press("Enter");
await page.waitForFunction(
  () =>
    document.activeElement?.matches("main") ||
    !!document.activeElement?.closest("main"),
);

// A dialog takes the focus, keeps it, closes with Escape and gives it back.
const opener = page.getByRole("button", { name: "Access Settings" });
await opener.focus();
await page.keyboard.press("Enter");
const dialog = page.getByRole("dialog", { name: "Access Settings" });
await dialog.getByRole("button", { name: "Save" }).waitFor();
assert.deepEqual(await unnamed(), [], "every control in the dialog has a name");
for (let i = 0; i < 25; i++) {
  const inside = await page.evaluate(
    () =>
      document.activeElement === document.body ||
      !!document.activeElement.closest("dialog"),
  );
  assert.ok(inside, "Tab stays in the dialog");
  await page.keyboard.press(i % 5 === 4 ? "Shift+Tab" : "Tab");
}
await page.keyboard.press("Escape");
await dialog.waitFor({ state: "detached" });
assert.ok(
  await opener.evaluate((e) => e === document.activeElement),
  "the focus returns to what opened the dialog",
);

// Slow work is announced, and so is its end.
await page.evaluate(() => {
  window.said = [];
  window.addEventListener("wmi-announced", (e) => window.said.push(e.detail));
});
await opener.click();
await dialog.getByRole("button", { name: "Save" }).click();
await page.waitForFunction(() => window.said.some((x) => /Loading/.test(x)));
assert.ok(
  await page.evaluate(
    () => !!document.querySelector("dialog[open] [data-announcer]"),
  ),
  "announcements come from inside the open dialog",
);
await page.waitForFunction(() =>
  window.said.some((x) => /Finished loading/.test(x)),
);
// So is a message that appears together with its box.
await page.evaluate(() => {
  const p = document.createElement("p");
  p.className = "success";
  p.textContent = "Policy saved.";
  document.querySelector("main").append(p);
});
await page.waitForFunction(() =>
  window.said.some((x) => /Policy saved/.test(x)),
);

// The Accessibility panel is inside the window, with Close, Reset and the
// way to the account settings always in view.
async function bounded(panel, name) {
  await panel.waitFor();
  // After its opening movement.
  await panel.evaluate((e) =>
    Promise.all(e.getAnimations().map((a) => a.finished)),
  );
  for (const where of ["top", "bottom"]) {
    await panel.evaluate((e, w) => {
      e.scrollTop = w === "top" ? 0 : e.scrollHeight;
    }, where);
    const m = await panel.evaluate((e) => {
      const seen = (b) => {
        const r = b.getBoundingClientRect();
        const at = document.elementFromPoint(
          r.left + r.width / 2,
          r.top + r.height / 2,
        );
        return b === at || b.contains(at);
      };
      const r = e.getBoundingClientRect();
      return {
        scrolls: e.scrollHeight > e.clientHeight,
        inside:
          r.top >= 0 &&
          r.left >= 0 &&
          r.bottom <= innerHeight + 1 &&
          r.right <= innerWidth + 1,
        close: seen(e.querySelector("header button")),
        foot: [...e.querySelectorAll("footer button")].map(seen),
      };
    });
    assert.deepEqual(
      m,
      { scrolls: true, inside: true, close: true, foot: [true, true] },
      `${name}, scrolled to the ${where}`,
    );
  }
}
const sizes = [
  [1440, 560],
  [390, 640],
];
// The new header: Accessibility is in the account menu, which stays in the
// window and gives the focus back. It opens the Accessibility panel, whose
// last button opens Appearance & Reading.
for (const [width, height] of sizes) {
  await page.setViewportSize({ width, height });
  await open(page, errors, "#Access%20policies", "Access Policies");
  await accountMenu(page);
  const item = page.getByRole("button", { name: "Accessibility", exact: true });
  await item.waitFor();
  assert.deepEqual(await unnamed(), [], "every control in the menu has a name");
  await page.keyboard.press("Escape");
  await item.waitFor({ state: "hidden" });
  assert.ok(
    await page
      .getByLabel(/^Account:/)
      .evaluate((e) => e === document.activeElement),
    "the focus returns to the account button",
  );
  await page.keyboard.press("Enter");
  await item.scrollIntoViewIfNeeded();
  await shot(page, `a11y-account-${width}.png`);
  await item.focus();
  await page.keyboard.press("Enter");
  const menu = page.getByRole("dialog", { name: "Accessibility" });
  await bounded(menu, `the account menu's panel at ${width}×${height}`);
  assert.deepEqual(
    await unnamed(),
    [],
    "every control in the panel has a name",
  );
  await shot(page, `a11y-account-panel-${width}.png`);
  await page.keyboard.press("Escape");
  await menu.waitFor({ state: "detached" });
  assert.ok(
    await page
      .getByLabel(/^Account:/)
      .evaluate((e) => e === document.activeElement),
    "the focus returns to the account button from the panel",
  );
  await page.keyboard.press("Enter");
  await item.click();
  await menu.getByRole("button", { name: "Open Account Settings" }).click();
  await menu.waitFor({ state: "detached" });
  const title = page.getByRole("heading", { name: "Appearance & Reading" });
  await title.waitFor();
  await page.waitForFunction(() => {
    // Not under the bar that stays at the top of Settings either.
    const e = document.querySelector("#reading-title");
    const r = e.getBoundingClientRect();
    return [r.top + 2, r.bottom - 2].every((y) =>
      e.contains(document.elementFromPoint(r.left + 8, y)),
    );
  });
  // Nor is a setting that takes the focus on the way back up.
  for (let i = 0; i < 40; i++) {
    await page.keyboard.press(i < 20 ? "Tab" : "Shift+Tab");
    const under = await page.evaluate(() => {
      const e = document.activeElement;
      if (!e.closest(".settings-card") || e.matches(".settings-card"))
        return "";
      const bar = document
        .querySelector(".settings-bar")
        .getBoundingClientRect();
      return e.getBoundingClientRect().top < bar.bottom ? e.outerHTML : "";
    });
    assert.equal(under, "", "a focused setting is under the sticky bar");
  }
  assert.deepEqual(await unnamed(), [], "every reading setting has a name");
  assert.ok(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= innerWidth,
    ),
    "the reading settings do not scroll sideways",
  );
  await shot(page, `a11y-reading-${width}.png`);
}

// The sidebar stays still while the new header scrolls out of view and back,
// open and collapsed, and its ground goes on up to the top of the window.
await page.setViewportSize({ width: 1440, height: 560 });
await open(page, errors, "#Access%20policies", "Access Policies");
const tall = await page.addStyleTag({
  content: "main { min-height: 2000px !important; }",
});
for (const collapsed of [false, true]) {
  if (collapsed) await page.locator(".head-collapse").click();
  await page.waitForTimeout(300);
  const seen = [];
  for (const y of [0, 10, 35, 60, 400, 30, 0]) {
    seen.push(
      await page.evaluate(async (y) => {
        scrollTo({ top: y, behavior: "instant" });
        await new Promise((r) =>
          requestAnimationFrame(() => requestAnimationFrame(r)),
        );
        const box = (q) => document.querySelector(q).getBoundingClientRect();
        return {
          y: scrollY,
          header: box(".app-header").bottom,
          top: box(".sidebar").top,
          height: box(".sidebar").height,
          item: box(".sidebar nav button").top,
        };
      }, y),
    );
    if (y === 400)
      await shot(page, `a11y-sidebar-${collapsed ? "collapsed" : "open"}.png`);
  }
  assert.equal(seen[4].y, 400, "the page scrolls");
  assert.ok(seen[4].header < 0, "the header scrolls out of view");
  assert.equal(seen[0].top, seen[0].header, "the sidebar starts under it");
  for (const s of seen)
    assert.deepEqual(
      [s.top, s.height, s.item],
      [seen[0].top, seen[0].height, seen[0].item],
      `the sidebar moved when the page was scrolled to ${s.y}`,
    );
}
await page.locator(".head-collapse").click();
await tall.evaluate((e) => e.remove());

// The classic header has the Accessibility panel: bounded, with Close and
// Reset always in view.
switcher = "classic";
for (const [width, height] of sizes) {
  await page.setViewportSize({ width, height });
  await page.goto("about:blank");
  await open(page, errors, "#Access%20policies", "Access Policies");
  let button = page.getByRole("button", { name: "Accessibility", exact: true });
  if (!(await button.isVisible().catch(() => false))) {
    await page.getByRole("button", { name: /^More/ }).first().click();
    button = page
      .getByRole("menuitem", { name: "Accessibility" })
      .or(page.getByRole("button", { name: "Accessibility", exact: true }))
      .first();
  }
  await button.click();
  const panel = page.getByRole("dialog", { name: "Accessibility" });
  await bounded(panel, `the classic panel at ${width}×${height}`);
  await shot(page, `a11y-panel-${width}.png`);
  await page.keyboard.press("Escape");
  await panel.waitFor({ state: "detached" });
}
assert.deepEqual(errors, []);
await browser.close();
console.log("Accessibility of the shell: all checks passed");
