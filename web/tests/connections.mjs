import { chromium, expect } from "@playwright/test";
import { spawn } from "node:child_process";
import assert from "node:assert/strict";
import http from "node:http";
import path from "node:path";
import { fieldLabel } from "./support.mjs";

// Connection resources against the real server: creating a resource from a
// built-in type with a secret that never comes back, editing it while the
// secret is kept, the types list with a built-in and a custom type, a
// viewer's read-only inspector, and the phone layout.
const base = process.env.WMI_BASE_URL;
if (!base) throw new Error("Set WMI_BASE_URL for a disposable test workspace");
const shots = process.env.WMI_SCREENSHOT_DIR;
let server;
let token = process.env.WMI_SETUP_TOKEN;
if (process.env.WMI_SERVER_EXECUTABLE) {
  server = spawn(process.env.WMI_SERVER_EXECUTABLE, [], {
    windowsHide: true,
    stdio: ["ignore", "pipe", "pipe"],
  });
  token = await new Promise((resolve, reject) => {
    let output = "";
    const timeout = setTimeout(
      () => reject(new Error("Server startup timed out")),
      60000,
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
const errors = [];
async function open(width = 1440) {
  const context = await browser.newContext({
    viewport: { width, height: 1000 },
  });
  const page = await context.newPage();
  page.on("pageerror", (e) => errors.push(e.message));
  return { context, page };
}
const headers = { "X-WMI-Request": "1" };
const nav = (page, name) =>
  page
    .getByRole("navigation", { name: "Main navigation", exact: true })
    .getByRole("button", { name, exact: true });
const shot = (page, name) =>
  shots ? page.screenshot({ path: path.join(shots, name + ".png") }) : null;
const secret = "Bearer browser-secret-token-2026";

const { context, page } = await open();
try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel(fieldLabel("Username")).fill("cn-admin");
  await page
    .getByLabel(fieldLabel("Password"))
    .fill("browser-cn-password-2026");
  await page.getByRole("button", { name: "Create workspace" }).first().click();
  await page
    .getByRole("heading", { name: "Operations Overview", exact: true })
    .waitFor();
  const res = await page.request.post(base + "/api/users", {
    headers,
    data: {
      username: "cn-viewer",
      password: "cn-viewer-password-2026",
      role: "viewer",
    },
  });
  assert.equal(res.status(), 201, await res.text());
  const workspace = "00000000-0000-4000-8000-000000000001";
  assert.equal(
    (
      await page.request.post(
        base + `/api/workspaces/${workspace}/invitations`,
        {
          headers,
          data: { username: "cn-viewer", role: "viewer" },
        },
      )
    ).status(),
    200,
  );

  // A new resource from a built-in type; the secret is sealed.
  await page.goto(base + "/#Connections");
  await expect(
    page.getByRole("heading", { name: "Connections" }),
  ).toBeVisible();
  await expect(page.getByText("No resources yet")).toBeVisible();
  await page.getByRole("button", { name: "New resource" }).first().click();
  const inspector = page.getByRole("region", { name: "New resource" });
  await inspector.getByLabel("Name").fill("acme-api");
  await inspector.getByLabel("Type").selectOption({ label: "HTTP API" });
  await inspector.getByLabel("Base address *").fill("https://acme.example");
  await inspector.getByLabel("Authorization header").fill(secret);
  await inspector
    .getByRole("button", { name: "Create resource" })
    .first()
    .click();
  const table = page.getByRole("table", { name: "Resources" });
  await expect(table).toContainText("acme-api");
  await expect(table).toContainText("1 stored");
  const opened = page.getByRole("region", { name: "acme-api" });
  await expect(opened.getByText("authorization stored")).toBeVisible();
  await expect(opened.getByLabel("Authorization header")).toHaveValue("");
  await expect(opened.getByLabel("Authorization header")).toHaveAttribute(
    "placeholder",
    /Stored/,
  );
  assert.ok(
    !(await page.content()).includes(secret),
    "secret reached the page",
  );
  await shot(page, "connections-resource");

  // Editing keeps the stored secret.
  await opened.getByLabel("Description").fill("Acme orders API");
  await opened.getByRole("button", { name: "Save resource" }).click();
  await expect(table).toContainText("Acme orders API");
  await expect(table).toContainText("1 stored");

  // Types: built in and the workspace's own.
  const custom = await page.request.post(base + "/api/resource-types", {
    headers,
    data: {
      workspaceId: workspace,
      name: "ticketing",
      title: "Ticketing system",
      schema: {
        properties: {
          url: { type: "string", title: "URL" },
          apiKey: { type: "string", title: "API key", format: "password" },
        },
      },
    },
  });
  assert.equal(custom.status(), 200, await custom.text());
  await page.getByRole("tab", { name: /Types/ }).click();
  const types = page.getByRole("table", { name: "Resource types" });
  await expect(types).toContainText("PostgreSQL");
  await expect(types).toContainText("Ticketing system");
  await types.getByRole("button", { name: "Ticketing system" }).click();
  await expect(
    page.getByRole("region", { name: "Form preview" }),
  ).toBeVisible();
  await shot(page, "connections-types");

  // Rotating the workspace key re-encrypts the stored secret.
  await page.goto(base + "/#Workspace%20settings");
  const keyPanel = page.getByRole("region", { name: "Encryption key" });
  await expect(keyPanel).toContainText("1 sealed value in 1 resource");
  const before = await keyPanel.locator(".cn-fingerprint").textContent();
  await keyPanel.getByRole("button", { name: "Rotate key" }).click();
  await page
    .getByRole("dialog")
    .getByRole("button", { name: "Rotate key" })
    .click();
  await expect(keyPanel.getByRole("status")).toContainText(
    "Key rotated; 1 sealed value re-encrypted.",
  );
  assert.notEqual(
    await keyPanel.locator(".cn-fingerprint").textContent(),
    before,
  );
  await shot(page, "connections-key");

  // An external secret backend: a fake Vault answering one key.
  const fakeVault = http.createServer((req, res) => {
    const ok =
      req.headers["x-vault-token"] === "vault-browser-token" &&
      req.url === "/v1/secret/data/apps/db";
    res.writeHead(ok ? 200 : 403, { "Content-Type": "application/json" });
    res.end(JSON.stringify(ok ? { data: { data: { value: "pw" } } } : {}));
  });
  await new Promise((r) => fakeVault.listen(0, "127.0.0.1", r));
  await page.goto(base + "/#Shared%20configuration");
  const backends = page.getByRole("region", { name: "Secret backends" });
  await expect(backends.getByText("No secret backends")).toBeVisible();
  await backends.getByRole("button", { name: "Add backend" }).first().click();
  const form = page.getByRole("dialog");
  await form.getByLabel(fieldLabel("Name")).fill("vault");
  await form
    .getByLabel("Address")
    .fill(`http://127.0.0.1:${fakeVault.address().port}`);
  await form.getByLabel("Vault token").fill("vault-browser-token");
  await form.getByLabel("Default backend for bao:// references").check();
  await form.getByRole("button", { name: "Add backend" }).first().click();
  const backendTable = page.getByRole("table", { name: "Secret backends" });
  await expect(backendTable).toContainText("HashiCorp Vault");
  await expect(backendTable).toContainText("Default");
  assert.ok(
    !(await page.content()).includes("vault-browser-token"),
    "backend credentials reached the page",
  );
  await backendTable.getByLabel("Key to read from vault").fill("apps/db");
  await backendTable.getByRole("button", { name: "Test read" }).click();
  await expect(backendTable).toContainText("Read the secret");
  await shot(page, "connections-backends");
  fakeVault.close();

  // A viewer reads without editing, and never sees the secret.
  const viewer = await open();
  await viewer.context.request.post(base + "/api/auth/login", {
    headers,
    data: { username: "cn-viewer", password: "cn-viewer-password-2026" },
  });
  const invites = await (
    await viewer.context.request.get(base + "/api/invitations", { headers })
  ).json();
  await viewer.context.request.post(
    base + `/api/invitations/${invites[0].id}/accept`,
    { headers },
  );
  await viewer.page.goto(base + "/#Connections");
  await viewer.page
    .getByRole("table", { name: "Resources" })
    .getByRole("button", { name: "acme-api" })
    .click();
  const read = viewer.page.getByRole("region", { name: "acme-api" });
  await expect(read.getByText("Stored", { exact: true })).toBeVisible();
  await expect(read.getByText("https://acme.example")).toBeVisible();
  await expect(read.getByRole("button", { name: "Save resource" })).toHaveCount(
    0,
  );
  await expect(
    viewer.page.getByRole("button", { name: "New resource" }),
  ).toHaveCount(0);
  await expect(
    read.getByRole("button", { name: "Test connection" }),
  ).toHaveCount(0);

  // Phone width: no sideways scrolling.
  await viewer.page.setViewportSize({ width: 390, height: 844 });
  await viewer.page.goto(base + "/#Connections");
  await expect(
    viewer.page.getByRole("table", { name: "Resources" }),
  ).toBeVisible();
  assert.ok(
    await viewer.page.evaluate(
      () => document.documentElement.scrollWidth <= window.innerWidth + 1,
    ),
    "Connections overflows on mobile",
  );
  await shot(viewer.page, "connections-phone");
  await viewer.context.close();
  assert.deepEqual(errors, []);
  console.log(
    "Connection resources browser checks passed: creating a resource with a sealed secret, keeping it on edit, built-in and custom types with the form preview, a viewer's read-only inspector, phone layout.",
  );
} finally {
  await context.close();
  await browser.close();
  server?.kill();
}
