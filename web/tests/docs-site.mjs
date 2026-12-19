import { chromium, expect as baseExpect } from "@playwright/test";
import assert from "node:assert/strict";
import crypto from "node:crypto";
import fs from "node:fs";
import path from "node:path";

// Docs DW5 in a browser: set up a public space's site, read the link
// audit, publish a page, read it on the site without a session (no
// scripts, links to unpublished pages as text, drafts not shown), then
// unpublish and see it gone at once. Use a fresh workspace: set
// WMI_BASE_URL and WMI_SETUP_TOKEN; WMI_BROWSER_EXECUTABLE picks the
// browser, and WMI_SHOTS a folder for screenshots.
const expect = baseExpect.configure({ timeout: 20000 });
const base = process.env.WMI_BASE_URL;
const token = process.env.WMI_SETUP_TOKEN;
const shots = process.env.WMI_SHOTS;
if (!base || !token)
  throw new Error(
    "Set WMI_BASE_URL and WMI_SETUP_TOKEN for a disposable test workspace",
  );
if (shots) fs.mkdirSync(shots, { recursive: true });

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
async function request(route, method = "GET", data) {
  const r = await context.request.fetch(base + "/api" + route, {
    method,
    data,
    headers: { "X-WMI-Request": "1" },
  });
  assert.ok(r.ok(), `${method} ${route}: ${r.status()} ${await r.text()}`);
  const text = await r.text();
  return text ? JSON.parse(text) : null;
}
async function shot(name, target = page) {
  if (shots) await target.screenshot({ path: path.join(shots, name + ".png") });
}

const loginFile = process.env.WMI_LOGIN_FILE;
let login = {
  username: "docs-admin",
  password: crypto.randomBytes(18).toString("base64url"),
};
const again = !!loginFile && fs.existsSync(loginFile);
if (again) login = JSON.parse(fs.readFileSync(loginFile, "utf8"));
else if (loginFile) fs.writeFileSync(loginFile, JSON.stringify(login));
const run = crypto.randomBytes(3).toString("hex");
// A reader without a session.
const outsider = await browser.newContext({
  viewport: { width: 1280, height: 900 },
});
try {
  if (!again)
    await request("/auth/setup", "POST", { setupToken: token, ...login });
  await request("/auth/login", "POST", login);
  const space = await request("/docs/spaces", "POST", {
    name: "Handbook " + run,
    visibility: "public",
  });
  const guide = await request("/docs/pages", "POST", {
    spaceId: space.id,
    title: "Getting Started",
    body:
      "Welcome. Read [the internal notes](/internal-notes) and [the docs](https://example.com).\n\n" +
      "<script>alert(1)</script>\n\n```live\nrunbook RB-1\n```\n",
  });
  await request("/docs/pages", "POST", {
    spaceId: space.id,
    title: "Internal Notes",
    body: "not for the public",
  });

  await page.goto(base + "/#docs/" + space.key);
  await page.getByRole("button", { name: "Public Site" }).click();
  const dialog = page.getByRole("dialog", { name: /Public Site of/ });
  await expect(dialog).toBeVisible();
  await dialog.getByRole("textbox", { name: "Site Title" }).fill("Handbook");
  await dialog.getByRole("checkbox", { name: "Site Online" }).check();
  await dialog.getByRole("button", { name: "Save Site" }).click();
  await expect(dialog.getByText("Saved.")).toBeVisible();
  // The link audit names what the site leaves out.
  await expect(
    dialog.getByText(
      "Links to pages that are not published are shown as plain text",
    ),
  ).toBeVisible();
  await expect(dialog.getByText("Live blocks are left out")).toBeVisible();
  await shot("site-dialog");
  await dialog.getByRole("button", { name: "Publish Getting Started" }).click();
  await expect(
    dialog.getByRole("button", { name: "Unpublish Getting Started" }),
  ).toBeVisible();
  await expect(dialog.getByText("1 page published")).toBeVisible();
  await shot("site-published");
  const site = await request(`/docs/spaces/${space.id}/site`);

  // A draft stays a draft.
  const cur = await request(`/docs/pages/${guide.id}`);
  await request(`/docs/pages/${guide.id}`, "PUT", {
    title: cur.title,
    body: cur.body + "\nDraft words.",
    baseRevision: cur.revision,
  });

  const reader = await outsider.newPage();
  const scripts = [];
  // Pages that are not published answer 404 on purpose; anything else
  // in the console (a blocked script or style) fails the test.
  reader.on("console", (m) => {
    if (!m.text().includes("status of 404")) scripts.push(m.text());
  });
  const res = await reader.goto(base + site.path + "getting-started");
  assert.equal(res.status(), 200);
  const csp = res.headers()["content-security-policy"];
  assert.ok(csp.includes("default-src 'none'") && !csp.includes("script-src"));
  await expect(
    reader.getByRole("heading", { name: "Getting Started", level: 1 }),
  ).toBeVisible();
  await expect(reader.getByRole("link", { name: "the docs" })).toBeVisible();
  await expect(
    reader.getByRole("link", { name: "the internal notes" }),
  ).toHaveCount(0);
  const text = await reader.locator("main").textContent();
  assert.ok(!text.includes("Draft words"), "a draft reached the site");
  assert.ok(!text.includes("RB-1"), "a live block reached the site");
  await shot("site-page", reader);
  await reader
    .getByRole("searchbox", { name: "Search This Site" })
    .fill("public");
  await reader.getByRole("button", { name: "Search" }).click();
  await expect(reader.getByText("0 pages match")).toBeVisible();
  const notes = await reader.goto(base + site.path + "internal-notes");
  assert.equal(notes.status(), 404);
  const sitemap = await (
    await outsider.request.get(base + site.path + "sitemap.xml")
  ).text();
  assert.ok(
    sitemap.includes("getting-started") && !sitemap.includes("internal"),
  );

  // At 390 px.
  const phone = await outsider.newPage();
  await phone.setViewportSize({ width: 390, height: 844 });
  await phone.goto(base + site.path + "getting-started");
  await expect(
    phone.getByRole("heading", { name: "Getting Started", level: 1 }),
  ).toBeVisible();
  const overflow = await phone.evaluate(
    () => document.documentElement.scrollWidth > window.innerWidth + 1,
  );
  assert.ok(!overflow, "the site page scrolls sideways at 390 px");
  await shot("site-phone", phone);

  // Unpublishing takes effect at once.
  await dialog
    .getByRole("button", { name: "Unpublish Getting Started" })
    .click();
  await expect(
    dialog.getByRole("button", { name: "Publish Getting Started" }),
  ).toBeVisible();
  const gone = await reader.goto(base + site.path + "getting-started");
  assert.equal(gone.status(), 404);
  assert.deepEqual(scripts, []);
  assert.deepEqual(errors, []);
  console.log("docs site: ok");
} finally {
  await outsider.close();
  await browser.close();
}
