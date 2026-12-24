import { chromium, expect } from "@playwright/test";
import { spawn } from "node:child_process";
import crypto from "node:crypto";
import fs from "node:fs";
import http from "node:http";
import path from "node:path";
import zlib from "node:zlib";
import assert from "node:assert/strict";
import { fieldLabel } from "./support.mjs";

// The Marketplace and an installed plugin's page, against the real server.
// The test serves the official catalog itself, signed with a key made for
// the run and behind a deploy token, holding the fixture plugin in
// tests/fixtures/plugin, whose handlers call an in-process stand-in. The
// server is started here (WMI_SERVER_EXECUTABLE) with the catalog's address
// and key, and needs Deno (DENO_BIN) to run handlers.
if (!process.env.WMI_SERVER_EXECUTABLE)
  throw new Error(
    "Set WMI_SERVER_EXECUTABLE: the test starts the server with its own official catalog",
  );
const base = process.env.WMI_BASE_URL;
if (!base)
  throw new Error(
    "Set WMI_BASE_URL to the address the server listens on (LISTEN_ADDR)",
  );

// The stand-in the fixture plugin manages.
const mailboxes = [
  { username: "alice@example.com", name: "Alice", active: true },
  { username: "bob@example.com", name: "Bob", active: true },
];
const posts = [];
const service = http.createServer((req, res) => {
  const send = (status, body) => {
    res.writeHead(status, { "Content-Type": "application/json" });
    res.end(JSON.stringify(body));
  };
  if (req.headers["x-api-key"] !== "browser-key") return send(401, {});
  let raw = "";
  req.on("data", (c) => (raw += c));
  req.on("end", () => {
    if (req.url === "/status") return send(200, { version: "2025-09" });
    if (req.url === "/mailboxes") return send(200, mailboxes);
    if (req.method === "POST") {
      const body = JSON.parse(raw || "{}");
      posts.push(req.url);
      if (req.url === "/mailboxes/active")
        for (const m of mailboxes)
          if (m.username === body.username) m.active = body.active;
      return send(200, { ok: true });
    }
    send(404, {});
  });
});
await new Promise((r) => service.listen(0, "127.0.0.1", r));
const serviceURL = `http://127.0.0.1:${service.address().port}`;

// pack writes a .wmip bundle: a gzipped ustar archive.
function pack(dir) {
  const files = [];
  const walk = (d, prefix) => {
    for (const e of fs.readdirSync(d, { withFileTypes: true })) {
      if (e.isDirectory()) walk(path.join(d, e.name), prefix + e.name + "/");
      else files.push([prefix + e.name, fs.readFileSync(path.join(d, e.name))]);
    }
  };
  walk(dir, "");
  files.sort(([a], [b]) => (a < b ? -1 : 1));
  const blocks = [];
  for (const [name, body] of files) {
    const h = Buffer.alloc(512);
    h.write(name, 0, 100);
    h.write("0000644\0", 100);
    h.write("0000000\0", 108);
    h.write("0000000\0", 116);
    h.write(body.length.toString(8).padStart(11, "0") + "\0", 124);
    h.write("00000000000\0", 136);
    h.fill(" ", 148, 156);
    h.write("0", 156);
    h.write("ustar\0", 257);
    h.write("00", 263);
    let sum = 0;
    for (const b of h) sum += b;
    h.write(sum.toString(8).padStart(6, "0") + "\0 ", 148);
    blocks.push(h, body, Buffer.alloc((512 - (body.length % 512)) % 512));
  }
  blocks.push(Buffer.alloc(1024));
  return zlib.gzipSync(Buffer.concat(blocks));
}

// The official catalog for this run.
const fixture = path.join(
  path.dirname(
    new URL(import.meta.url).pathname.replace(/^\/([A-Za-z]:)/, "$1"),
  ),
  "fixtures",
  "plugin",
);
const bundle = pack(fixture);
const manifest = JSON.parse(
  fs.readFileSync(path.join(fixture, "plugin.json"), "utf8"),
);
const index = Buffer.from(
  JSON.stringify({
    name: "WeManageIt",
    plugins: [
      {
        manifest,
        bundle: "fixture-mail.wmip",
        sha256: crypto.createHash("sha256").update(bundle).digest("hex"),
        size: bundle.length,
      },
    ],
  }),
);
const keys = crypto.generateKeyPairSync("ed25519");
const publicKey =
  "ed25519:" +
  keys.publicKey
    .export({ format: "der", type: "spki" })
    .subarray(-32)
    .toString("base64");
const signature = crypto.sign(null, index, keys.privateKey).toString("base64");
const catalog = http.createServer((req, res) => {
  if (req.headers["deploy-token"] !== "catalog-read-token") {
    res.writeHead(401);
    return res.end();
  }
  const files = {
    "/catalog/index.json": index,
    "/catalog/index.json.sig": Buffer.from(signature),
    "/catalog/fixture-mail.wmip": bundle,
  };
  if (!files[req.url]) {
    res.writeHead(404);
    return res.end();
  }
  res.writeHead(200);
  res.end(files[req.url]);
});
await new Promise((r) => catalog.listen(0, "127.0.0.1", r));

const server = spawn(process.env.WMI_SERVER_EXECUTABLE, [], {
  env: {
    ...process.env,
    WMI_OFFICIAL_CATALOG_URL: `http://127.0.0.1:${catalog.address().port}/catalog/index.json`,
    WMI_OFFICIAL_CATALOG_KEY: publicKey,
  },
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
  await page.getByLabel(fieldLabel("Username")).fill("plugin-admin");
  await page
    .getByLabel(fieldLabel("Password"))
    .fill("browser-plugin-password-2026");
  await page.getByRole("button", { name: "Create workspace" }).first().click();
  await page
    .getByRole("heading", { name: "Operations Overview", exact: true })
    .waitFor();
  await page.getByRole("button", { name: /Workspace area:/ }).click();
  await page
    .getByRole("navigation", { name: "Workspace areas" })
    .getByRole("button", { name: /^Integrations/ })
    .click();
  await nav().getByRole("button", { name: "Marketplace", exact: true }).click();

  // The official catalog needs its read token before it shows anything.
  await expect(page.getByText(/needs an access token/)).toBeVisible();
  await expect(page.getByText("No plugins yet")).toBeVisible();
  await page.getByRole("button", { name: "Open catalogs" }).click();
  await page
    .getByRole("button", { name: "Access token for WeManageIt" })
    .click();
  let dialog = page.getByRole("dialog");
  await dialog.getByLabel("Access token").fill("catalog-read-token");
  await dialog.getByRole("button", { name: "Save and check" }).click();
  await expect(dialog).toBeHidden();
  await expect(page.getByRole("table")).toContainText("access token saved");
  await expect(
    page.getByRole("button", { name: "Remove WeManageIt" }),
  ).toHaveCount(0);
  await page.getByRole("button", { name: "Discover", exact: true }).click();
  await expect(
    page.getByRole("heading", { name: "Fixture Mail", level: 2 }),
  ).toBeVisible();
  await expect(
    page.getByText("Lands in Integrations › Fixture Mail"),
  ).toBeVisible();
  await page
    .getByRole("searchbox", { name: "Search plugins" })
    .fill("mailboxes stand-in");
  await expect(
    page.getByRole("heading", { name: "Fixture Mail", level: 3 }),
  ).toBeVisible();
  await page.getByRole("searchbox", { name: "Search plugins" }).fill("");
  checks.push("the official catalog behind a read token");

  // Review, then install as an execution.
  await page.getByRole("button", { name: "Review & install" }).click();
  dialog = page.getByRole("dialog");
  await expect(dialog).toContainText("It Can Reach");
  await expect(dialog).toContainText("the Service address you enter in setup");
  await expect(dialog).toContainText("List environments");
  await expect(dialog).toContainText("GET /api/environments");
  await expect(dialog).toContainText("Acts as you");
  await dialog.getByRole("button", { name: "Install Fixture Mail" }).click();
  await expect(dialog).toContainText("Installed Fixture Mail 1.0.0.", {
    timeout: 30000,
  });
  await dialog.getByRole("button", { name: "Open Fixture Mail" }).click();
  await expect(
    nav().getByRole("button", { name: "Fixture Mail", exact: true }),
  ).toHaveAttribute("aria-current", "page");
  checks.push(
    "reviewed install that adds an Integrations page and a WeManageIt operation",
  );

  // Setup: a wrong key is reported; secrets are never shown again.
  await page.getByLabel(/Service address/).fill(serviceURL);
  await page.getByLabel(/API key/).fill("wrong-key");
  await expect(page.getByText("Before You Connect")).toBeVisible();
  await page.getByRole("button", { name: "Save", exact: true }).first().click();
  await page.getByRole("button", { name: "Test Connection" }).click();
  await expect(page.getByText(/refused the API key/).first()).toBeVisible({
    timeout: 30000,
  });
  await expect(page.getByLabel(/API key/)).toHaveAttribute(
    "placeholder",
    "Saved. Leave blank to keep it.",
  );
  await expect(page.getByText(/settings are saved and kept/)).toBeVisible();
  await page.getByLabel(/API key/).fill("browser-key");
  await page.getByRole("button", { name: "Save", exact: true }).first().click();
  await page.getByRole("button", { name: "Test Connection" }).click();
  await expect(page.getByText("Connected", { exact: true })).toBeVisible({
    timeout: 30000,
  });
  await expect(page.getByText("2025-09")).toBeVisible({ timeout: 30000 });
  // The handler called WeManageIt with the operation it declared.
  await expect(page.getByText(/^\d+ servers?$/)).toBeVisible();
  checks.push("setup panel with a failing and a passing test");

  // Tabs, tables and row actions come from the manifest.
  await page.getByRole("tab", { name: "Mailboxes" }).click();
  await expect(page).toHaveURL(
    /#plugin\/dev\.wemanageit\.fixture-mail\/mailboxes$/,
  );
  const table = page.getByRole("table");
  await expect(table).toContainText("alice@example.com", { timeout: 30000 });
  await page.getByRole("searchbox", { name: "Search Mailboxes" }).fill("bob");
  await expect(table).not.toContainText("alice@example.com");
  await page
    .getByRole("button", { name: "Actions for bob@example.com" })
    .click();
  await expect(
    page.getByRole("menuitem", { name: "Enable", exact: true }),
  ).toHaveCount(0);
  await page.getByRole("menuitem", { name: "Disable", exact: true }).click();
  await expect(page.getByText("bob@example.com is disabled")).toBeVisible({
    timeout: 30000,
  });
  await expect(table).toContainText("Disabled");
  await page
    .getByRole("button", { name: "Actions for bob@example.com" })
    .click();
  await page.getByRole("menuitem", { name: "Delete", exact: true }).click();
  dialog = page.getByRole("dialog");
  await expect(dialog).toContainText("This cannot be undone");
  await dialog.getByRole("button", { name: "Cancel" }).click();
  assert.deepEqual(posts, ["/mailboxes/active"]);
  checks.push(
    "tabs with deep links, search, conditional row actions and confirmations",
  );

  await page.getByRole("tab", { name: "Tools" }).click();
  await page.getByRole("button", { name: "Export as CSV" }).click();
  await expect(page.getByText("alice@example.com,Alice")).toBeVisible({
    timeout: 30000,
  });
  checks.push("a read form with copyable output");

  const audit = await (
    await context.request.get(base + "/api/audit?limit=20")
  ).text();
  assert.ok(audit.includes("plugin.call"), "plugin changes are audited");
  checks.push("audited changes");

  await page.setViewportSize({ width: 390, height: 844 });
  await page.getByRole("tab", { name: "Mailboxes" }).click();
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
    .getByRole("button", { name: /^Fixture Mail: details/ })
    .click();
  await page.getByRole("button", { name: "Uninstall" }).click();
  await page
    .getByRole("dialog")
    .getByRole("button", { name: "Uninstall" })
    .click();
  await expect(
    nav().getByRole("button", { name: "Fixture Mail", exact: true }),
  ).toHaveCount(0);
  checks.push("uninstall");

  assert.deepEqual(errors, []);
  console.log(
    "Plugin browser checks passed: " + checks.join(", ") + ", mobile layout.",
  );
} finally {
  await browser.close();
  server.kill();
  service.close();
  catalog.close();
}
