import { chromium, expect } from "@playwright/test";
import assert from "node:assert/strict";
import crypto from "node:crypto";

// The Docs workspace in a browser: create a space and a page, write it in
// the editor, see it rendered safely (no script from page text, stored
// images only), follow a page link, compare versions, and save after
// someone else did (the edits merge instead of overwriting). Use a fresh
// workspace: set WMI_BASE_URL and WMI_SETUP_TOKEN; WMI_BROWSER_EXECUTABLE
// picks the browser.
const base = process.env.WMI_BASE_URL;
const token = process.env.WMI_SETUP_TOKEN;
if (!base || !token)
  throw new Error(
    "Set WMI_BASE_URL and WMI_SETUP_TOKEN for a disposable test workspace",
  );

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
let dialogs = 0;
page.on("dialog", (d) => {
  dialogs++;
  void d.dismiss();
});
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

const login = {
  username: "docs-admin",
  password: crypto.randomBytes(18).toString("base64url"),
};
try {
  await request("/auth/setup", "POST", { setupToken: token, ...login });
  await request("/auth/login", "POST", login);

  // A new space is restricted by default.
  await page.goto(base + "/#docs/");
  await page.getByRole("button", { name: "New Space" }).first().click();
  await page.getByLabel(/^Name/).fill("Runbook Notes");
  await expect(page.getByRole("radio", { name: /Restricted/ })).toBeChecked();
  await page.getByRole("button", { name: "Create Space" }).click();
  await expect(page.getByRole("link", { name: "Runbook Notes" })).toBeVisible();

  // A page, written in the editor.
  await page.getByRole("button", { name: "New Page" }).first().click();
  await page.getByLabel(/^Title/).fill("Restarts");
  await page.getByRole("button", { name: "Create Page" }).click();
  await page.getByRole("radio", { name: "Write" }).click();
  const area = page.getByLabel("Page Text (Markdown)");
  await area.fill(
    [
      "Restart order.",
      "",
      "<img src=x onerror=alert(1)> [bad](javascript:alert(1)) ![pixel](https://tracker.example/p.gif)",
      "",
      "> [!WARNING]",
      "> Drain the node first.",
      "",
      "See [the checklist](./checklist).",
    ].join("\n"),
  );
  await page.getByRole("button", { name: "Save Page" }).click();
  await expect(
    page.getByRole("heading", { name: "Restarts", level: 1 }),
  ).toBeVisible();
  const prose = page.locator(".docs-prose");
  await expect(prose.getByText("Drain the node first.")).toBeVisible();
  assert.equal(
    await prose.locator("img").count(),
    0,
    "no remote or broken image loads",
  );
  assert.equal(await prose.locator('a[href^="javascript"]').count(), 0);
  await expect(prose.getByText("<img src=x onerror=alert(1)>")).toBeVisible();
  assert.equal(dialogs, 0, "no script ran");
  await expect(
    prose.getByRole("link", { name: "the checklist" }),
  ).toHaveAttribute("href", "#docs/runbook-notes/restarts/checklist");

  // History compares the two versions.
  await page.getByRole("button", { name: "History" }).click();
  await expect(page.getByText(/lines added/)).toBeVisible();
  await page.keyboard.press("Escape");

  // Someone else saves while this person edits: nothing is overwritten.
  await page.getByRole("button", { name: "Edit" }).click();
  await area.fill("Restart order, checked by the on-call engineer.");
  const space = await request("/docs/spaces/runbook-notes");
  const resolved = await request(
    `/docs/spaces/${space.key}/resolve?path=restarts`,
  );
  const current = await request(`/docs/pages/${resolved.pageId}`);
  await request(`/docs/pages/${resolved.pageId}`, "PUT", {
    title: current.title,
    slug: current.slug,
    body: current.body + "\n\nAdded elsewhere.",
    baseRevision: current.revision,
  });
  await page.getByRole("button", { name: "Save Page" }).click();
  await expect(
    page.getByText(/saved this page while you were editing/),
  ).toBeVisible();
  const merged = await area.inputValue();
  assert.match(merged, /checked by the on-call engineer/);
  assert.match(merged, /Added elsewhere/);
  await page.getByRole("button", { name: "Save Page" }).click();
  await expect(
    page.getByRole("heading", { name: "Restarts", level: 1 }),
  ).toBeVisible();

  // Trash keeps the page for restore.
  await page.getByRole("button", { name: /Actions for Restarts/ }).click();
  await page.getByText("Move to Trash", { exact: true }).click();
  await page.getByRole("button", { name: "Move to Trash" }).last().click();
  await expect(
    page.getByRole("heading", { name: "Runbook Notes", level: 1 }),
  ).toBeVisible();
  await page.goto(base + "/#Docs%20trash");
  await expect(page.getByRole("cell", { name: /Restarts/ })).toBeVisible();
  await page.getByRole("button", { name: "Restore" }).click();
  await expect(page.getByText("Restored “Restarts”.")).toBeVisible();

  assert.deepEqual(errors, []);
  console.log("docs workspace: ok");
} finally {
  await browser.close();
}
