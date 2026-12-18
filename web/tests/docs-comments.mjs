import { chromium, expect as baseExpect } from "@playwright/test";
import assert from "node:assert/strict";
import crypto from "node:crypto";
import fs from "node:fs";
import path from "node:path";

// Docs DW6 in a browser: comment on a page, answer it, watch the page,
// and read a space's Page Health. Use a fresh workspace: set WMI_BASE_URL
// and WMI_SETUP_TOKEN; WMI_BROWSER_EXECUTABLE picks the browser, and
// WMI_SHOTS a folder for screenshots.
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
try {
  if (!again)
    await request("/auth/setup", "POST", { setupToken: token, ...login });
  await request("/auth/login", "POST", login);
  const space = await request("/docs/spaces", "POST", {
    name: "Operations " + run,
    visibility: "internal",
  });
  const guide = await request("/docs/pages", "POST", {
    spaceId: space.id,
    title: "Backup Guide",
    body: "How backups run.",
  });
  await request("/docs/pages", "POST", {
    spaceId: space.id,
    title: "Loose Notes",
    body: "Nobody links here.",
  });
  await request(`/docs/pages/${guide.id}/properties`, "PUT", {
    tags: [],
    ownerId: "",
    reviewBy: "2026-01-15",
  });

  // Comments and watching.
  await page.goto(base + "/#docs/" + space.key + "/backup-guide");
  const comments = page.getByRole("region", { name: /Comments/ });
  await expect(comments.getByText("No comments yet.")).toBeVisible();
  await comments
    .getByRole("textbox", { name: "Add a Comment" })
    .fill("Should we test restores @" + login.username + "?");
  await comments.getByRole("button", { name: "Post Comment" }).click();
  await expect(comments.getByText(/Should we test restores/)).toBeVisible();
  // Commenting watches the page.
  await expect(
    comments.getByRole("button", { name: "Stop Watching" }),
  ).toHaveAttribute("aria-pressed", "true");
  await comments.getByRole("button", { name: /Reply to/ }).click();
  await comments
    .getByRole("textbox", { name: /Reply to/ })
    .fill("Yes, monthly.");
  await comments.getByRole("button", { name: "Post Reply" }).click();
  await expect(comments.getByText("Yes, monthly.")).toBeVisible();
  await comments.getByRole("button", { name: "Stop Watching" }).click();
  await expect(
    comments.getByRole("button", { name: "Watch Page" }),
  ).toHaveAttribute("aria-pressed", "false");
  await comments.scrollIntoViewIfNeeded();
  await shot("comments");

  // Page Health.
  await page.getByRole("button", { name: "Page Health" }).click();
  const health = page.getByRole("dialog", { name: /Page Health in/ });
  await expect(
    health.getByRole("heading", { name: /Review Overdue/ }),
  ).toBeVisible();
  await expect(health.getByRole("heading", { name: /No Owner/ })).toBeVisible();
  await expect(health.getByRole("heading", { name: /Orphaned/ })).toBeVisible();
  await expect(health.getByText("Review was due 2026-01-15")).toBeVisible();
  await shot("page-health");
  await health.getByRole("button", { name: "Close", exact: true }).click();

  // Usable at 390 px.
  const phone = await context.newPage();
  phone.on("pageerror", (e) => errors.push(e.message));
  await phone.setViewportSize({ width: 390, height: 844 });
  await phone.goto(base + "/#docs/" + space.key + "/backup-guide");
  const small = phone.getByRole("region", { name: /Comments/ });
  await expect(small.getByText("Yes, monthly.")).toBeVisible();
  const overflow = await phone.evaluate(
    () => document.documentElement.scrollWidth > window.innerWidth + 1,
  );
  assert.ok(!overflow, "the page scrolls sideways at 390 px");
  await small.scrollIntoViewIfNeeded();
  await shot("comments-phone", phone);
  assert.deepEqual(errors, []);
  console.log("docs comments: ok");
} catch (e) {
  await shot("failure");
  throw e;
} finally {
  await browser.close();
}
