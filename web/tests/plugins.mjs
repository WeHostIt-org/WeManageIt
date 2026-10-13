import { chromium, expect } from "@playwright/test";
import { spawn } from "node:child_process";
import http from "node:http";
import assert from "node:assert/strict";

// The Marketplace and the official Mailcow plugin, against the real server
// and an in-process stand-in for mailcow's API. The server needs Deno
// (DENO_BIN) to run plugin handlers.
const base = process.env.WMI_BASE_URL;
if (!base) throw new Error("Set WMI_BASE_URL for a disposable test workspace");
const mailboxes = [
  {
    username: "alice@example.com",
    name: "Alice",
    domain: "example.com",
    quota: 3221225472,
    quota_used: 1073741824,
    percent_in_use: "33",
    messages: 40,
    active: 1,
    last_imap_login: 0,
  },
  {
    username: "bob@example.com",
    name: "Bob",
    domain: "example.com",
    quota: 1073741824,
    quota_used: 0,
    percent_in_use: "0",
    messages: 0,
    active: 1,
    last_imap_login: 0,
  },
];
const posts = [];
const mailcow = http.createServer((req, res) => {
  const send = (status, body) => {
    res.writeHead(status, { "Content-Type": "application/json" });
    res.end(JSON.stringify(body));
  };
  if (req.headers["x-api-key"] !== "browser-key")
    return send(401, { type: "error", msg: "authentication failed" });
  let raw = "";
  req.on("data", (c) => (raw += c));
  req.on("end", () => {
    const path = req.url.replace("/api/v1/", "");
    if (path === "get/status/version") return send(200, { version: "2025-09" });
    if (path === "get/status/containers")
      return send(200, {
        "postfix-mailcow": {
          container: "postfix-mailcow",
          state: "running",
          image: "mailcow/postfix",
        },
      });
    if (path === "get/status/vmail") return send(200, {});
    if (path === "get/mailbox/all") return send(200, mailboxes);
    if (req.method === "POST") {
      const body = JSON.parse(raw || "null");
      posts.push(path);
      if (path === "edit/mailbox")
        for (const m of mailboxes)
          if (body.items.includes(m.username) && body.attr.active !== undefined)
            m.active = Number(body.attr.active);
      return send(200, [{ type: "success", msg: ["ok"] }]);
    }
    send(200, []);
  });
});
await new Promise((r) => mailcow.listen(0, "127.0.0.1", r));
const mailcowURL = `http://127.0.0.1:${mailcow.address().port}`;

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
  viewport: { width: 1440, height: 1000 },
  serviceWorkers: "block",
});
const page = await context.newPage();
const errors = [];
page.on("pageerror", (e) => errors.push(e.message));
const checks = [];
const nav = () =>
  page.getByRole("navigation", { name: "Main navigation", exact: true });
try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel("Username", { exact: true }).fill("plugin-admin");
  await page
    .getByLabel("Password", { exact: true })
    .fill("browser-plugin-password-2026");
  await page.getByRole("button", { name: "Create workspace" }).click();
  await page
    .getByRole("heading", { name: "Operations overview", exact: true })
    .waitFor();
  await page.getByRole("button", { name: /Workspace area:/ }).click();
  await page
    .getByRole("navigation", { name: "Workspace areas" })
    .getByRole("button", { name: /^Integrations/ })
    .click();
  await nav().getByRole("button", { name: "Marketplace", exact: true }).click();

  // The official catalog ships with Core; nothing is installed yet.
  await expect(
    page.getByRole("heading", { name: "Mailcow", level: 2 }),
  ).toBeVisible();
  await expect(page.getByText("Lands in Integrations › Mailcow")).toBeVisible();
  await page.getByRole("button", { name: "Installed", exact: true }).click();
  await expect(page.getByText("No plugins installed")).toBeVisible();
  await page.getByRole("button", { name: "Discover", exact: true }).click();
  await page
    .getByRole("searchbox", { name: "Search plugins" })
    .fill("dns records");
  await expect(page.getByRole("heading", { name: "Cloudflare" })).toBeVisible();
  await page.getByRole("searchbox", { name: "Search plugins" }).fill("");
  checks.push("official catalog, search and empty states");

  // Review, then install as an execution.
  await page.getByRole("button", { name: "Review & install" }).click();
  let dialog = page.getByRole("dialog");
  await expect(dialog).toContainText("It can reach");
  await expect(dialog).toContainText("the mailcow address you enter in setup");
  await expect(dialog).toContainText("No access to WeManageIt's API");
  await dialog.getByRole("button", { name: "Install Mailcow" }).click();
  await expect(dialog).toContainText("Installed Mailcow 1.1.0.", {
    timeout: 30000,
  });
  await dialog.getByRole("button", { name: "Open Mailcow" }).click();
  await expect(
    nav().getByRole("button", { name: "Mailcow", exact: true }),
  ).toHaveAttribute("aria-current", "page");
  checks.push("reviewed install that adds an Integrations page");

  // Setup: a wrong key is reported; secrets are never shown again.
  await page.getByLabel(/mailcow address/).fill(mailcowURL);
  await page.getByLabel(/API key/).fill("wrong-key");
  await page.getByRole("button", { name: "Save and test" }).click();
  await expect(page.getByText(/refused the API key/).first()).toBeVisible({
    timeout: 30000,
  });
  await expect(page.getByLabel(/API key/)).toHaveAttribute(
    "placeholder",
    "Saved. Leave blank to keep it.",
  );
  await page.getByLabel(/API key/).fill("browser-key");
  await page.getByRole("button", { name: "Save and test" }).click();
  await expect(page.getByText("Connected", { exact: true })).toBeVisible({
    timeout: 30000,
  });
  await expect(page.getByText("2025-09")).toBeVisible({ timeout: 30000 });
  checks.push("setup panel with a failing and a passing test");

  // Tabs, tables and row actions come from the manifest.
  await page.getByRole("tab", { name: "Mailboxes", exact: true }).click();
  await expect(page).toHaveURL(/#plugin\/wemanageit\.mailcow\/mailboxes$/);
  const table = page.getByRole("table");
  await expect(table).toContainText("alice@example.com", { timeout: 30000 });
  await page.getByRole("searchbox", { name: "Search Mailboxes" }).fill("bob");
  await expect(table).not.toContainText("alice@example.com");
  await page
    .getByRole("button", { name: "Actions for bob@example.com" })
    .click();
  await expect(
    page.getByRole("button", { name: "Enable", exact: true }),
  ).toHaveCount(0);
  await page.getByRole("button", { name: "Disable", exact: true }).click();
  await expect(page.getByText("bob@example.com is disabled")).toBeVisible({
    timeout: 30000,
  });
  await expect(table).toContainText("Disabled");
  await page
    .getByRole("button", { name: "Actions for bob@example.com" })
    .click();
  await page.getByRole("button", { name: "Delete", exact: true }).click();
  dialog = page.getByRole("dialog");
  await expect(dialog).toContainText("This cannot be undone");
  await dialog.getByRole("button", { name: "Cancel" }).click();
  assert.deepEqual(posts, ["edit/mailbox"]);
  checks.push(
    "tabs with deep links, search, conditional row actions and confirmations",
  );

  await page.getByRole("tab", { name: "Tools" }).click();
  await page.getByRole("button", { name: "Export as CSV" }).click();
  await expect(
    page.getByText("alice@example.com,Alice,3072,1024,40,Active"),
  ).toBeVisible({ timeout: 30000 });
  checks.push("a read form with copyable output");

  // Activity records changes made through the plugin.
  const audit = await (
    await context.request.get(base + "/api/audit?limit=20")
  ).text();
  assert.ok(audit.includes("plugin.call"), "plugin changes are audited");
  checks.push("audited changes");

  await page.setViewportSize({ width: 390, height: 844 });
  await page.getByRole("tab", { name: "Mailboxes", exact: true }).click();
  await expect(page.getByRole("table")).toContainText("alice@example.com", {
    timeout: 30000,
  });
  assert.ok(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= window.innerWidth + 1,
    ),
    "the plugin page overflows on mobile",
  );
  await page.setViewportSize({ width: 1440, height: 1000 });

  // Uninstalling removes the page.
  await nav().getByRole("button", { name: "Marketplace", exact: true }).click();
  await page.getByRole("button", { name: /^Installed/ }).click();
  await page
    .getByRole("main")
    .getByRole("button", { name: "Mailcow", exact: true })
    .click();
  await page.getByRole("button", { name: "Uninstall" }).click();
  await page
    .getByRole("dialog")
    .getByRole("button", { name: "Uninstall" })
    .click();
  await expect(
    nav().getByRole("button", { name: "Mailcow", exact: true }),
  ).toHaveCount(0);
  checks.push("uninstall");

  assert.deepEqual(errors, []);
  console.log(
    "Plugin browser checks passed: " + checks.join(", ") + ", mobile layout.",
  );
} finally {
  await browser.close();
  server?.kill();
  mailcow.close();
}
