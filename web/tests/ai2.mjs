import { chromium, expect as baseExpect } from "@playwright/test";
import { spawn } from "node:child_process";
import { createHash } from "node:crypto";
import { mkdirSync } from "node:fs";
import assert from "node:assert/strict";
import { fieldLabel } from "./support.mjs";

// AI clients against the real server (docs/MCP.md): an AI key made on
// Connect a Client, shown once and tested; the tools it gets on AI Tools
// and Access; an OAuth client approved on the consent page and revoked
// from My AI; and every page at 390 px without sideways scrolling.
// WMI_SHOTS saves screenshots at 1440 and 390 px into that folder.
const base = process.env.WMI_BASE_URL;
if (!base) throw new Error("Set WMI_BASE_URL for a disposable test workspace");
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
const shots = process.env.WMI_SHOTS;
if (shots) mkdirSync(shots, { recursive: true });
const browser = await chromium.launch({
  headless: true,
  ...(process.env.WMI_BROWSER_EXECUTABLE
    ? { executablePath: process.env.WMI_BROWSER_EXECUTABLE }
    : {}),
});
const expect = baseExpect.configure({ timeout: 20000 });
const errors = [];
const headers = { "X-WMI-Request": "1" };
const go = (page, name) =>
  page.goto(base + "/#" + encodeURIComponent(name), { waitUntil: "load" });
const shoot = async (page, name) => {
  if (!shots) return;
  const w = page.viewportSize()?.width ?? 0;
  // Away from the navigation rail, so its flyout stays closed.
  await page.mouse.move(w - 10, 600);
  await page.screenshot({ path: `${shots}/${name}-${w}.png`, fullPage: true });
};

const context = await browser.newContext({
  viewport: { width: 1440, height: 1000 },
  ignoreHTTPSErrors: true,
});
const page = await context.newPage();
page.on("pageerror", (e) => errors.push(e.message));
try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel(fieldLabel("Username")).fill("ai2-admin");
  await page
    .getByLabel(fieldLabel("Password"))
    .fill("browser-ai2-password-2026");
  await page.getByRole("button", { name: "Create workspace" }).first().click();
  await page
    .getByRole("heading", { name: "Operations Overview", exact: true })
    .waitFor();
  const call = async (method, path, data) => {
    const res = await page.request.fetch(base + path, {
      method,
      headers,
      data,
    });
    assert.ok(res.ok(), `${method} ${path}: ${await res.text()}`);
    return res.json();
  };
  // OAuth needs the public address; AI rules allow reading everywhere.
  const settings = await call("GET", "/api/authentication/settings");
  await call("PUT", "/api/authentication/settings", {
    ...settings,
    publicURL: base,
  });
  const rules = await call(
    "GET",
    "/api/ai/permissions/rules?layer=instance&subject=",
  );
  await call("POST", "/api/ai/permissions/preset", {
    layer: "instance",
    preset: "troubleshoot",
    apply: true,
    reason: "Browser test",
    version: rules.version,
  });

  // Connect a Client: a key for an editor, shown once, then tested.
  await go(page, "Connect a client");
  await page.getByRole("radio", { name: /Cursor/ }).check();
  await page.getByLabel(fieldLabel("Name")).fill("Browser editor");
  await expect(page.getByRole("radio", { name: /^Read:/ })).toBeChecked();
  await shoot(page, "connect-a-client");
  await page.getByRole("button", { name: "Create Key" }).click();
  const config = page.locator("pre.ai-config");
  await expect(config).toContainText("Bearer wmik_");
  await expect(config).toContainText(base + "/api/mcp");
  const key = (await config.textContent()).match(/wmik_[\w-]+/)[0];
  await page.getByRole("button", { name: "Test Key" }).click();
  await expect(page.locator("p.ai-test")).toContainText(
    /The key works: the client gets \d+ tools/,
  );
  await shoot(page, "connect-a-client-key");
  // The key is never shown again.
  await go(page, "My AI");
  await expect(page.getByRole("row", { name: /Browser editor/ })).toBeVisible();
  assert.ok(!(await page.content()).includes(key), "the key is shown again");
  await shoot(page, "my-ai");

  // AI Tools and Access: tools at each tier, and why others are left out.
  await go(page, "AI tools and access");
  await expect(page.getByText(/tools at the Read tier\./)).toBeVisible();
  await page
    .getByText(/^Alerts/)
    .first()
    .click();
  await expect(
    page.getByRole("row", { name: /List Alerts.*Included/ }),
  ).toBeVisible();
  await page.getByLabel("Tier").selectOption("act");
  await page
    .getByText(/^Containers/)
    .first()
    .click();
  await expect(
    page.getByRole("row", { name: /Restart a Container.*Left out/ }),
  ).toBeVisible();
  await shoot(page, "ai-tools-and-access");

  // OAuth: a client registers, the person approves it on the consent page.
  const reg = await (
    await page.request.post(base + "/oauth/register", {
      data: {
        client_name: "Browser Connector",
        redirect_uris: ["http://127.0.0.1:9/callback"],
      },
    })
  ).json();
  const verifier = "v".repeat(64);
  const challenge = createHash("sha256").update(verifier).digest("base64url");
  const q = new URLSearchParams({
    response_type: "code",
    client_id: reg.client_id,
    redirect_uri: "http://127.0.0.1:9/callback",
    code_challenge: challenge,
    code_challenge_method: "S256",
    state: "browser",
    scope: "mcp:read",
    resource: base + "/api/mcp",
  });
  let back = "";
  await page.route("http://127.0.0.1:9/**", (route) => {
    back = route.request().url();
    return route.fulfill({ status: 200, body: "back" });
  });
  await page.goto(base + "/oauth/authorize?" + q.toString());
  await expect(
    page.getByRole("heading", {
      name: "Allow Browser Connector (name chosen by the client) to Use WeManageIt?",
    }),
  ).toBeVisible();
  await expect(page.getByText("http://127.0.0.1:9")).toBeVisible();
  await shoot(page, "oauth-consent");
  await page.getByRole("button", { name: "Allow" }).click();
  await expect.poll(() => back).toContain("code=");
  const code = new URL(back).searchParams.get("code");
  const tokens = await (
    await page.request.post(base + "/oauth/token", {
      form: {
        grant_type: "authorization_code",
        code,
        client_id: reg.client_id,
        redirect_uri: "http://127.0.0.1:9/callback",
        code_verifier: verifier,
      },
    })
  ).json();
  assert.ok(tokens.access_token?.startsWith("wmio_"), "an access token");
  const list = await page.request.post(base + "/api/mcp", {
    headers: { Authorization: `Bearer ${tokens.access_token}` },
    data: { jsonrpc: "2.0", id: 1, method: "tools/list" },
  });
  assert.equal(list.status(), 200);

  // Revoked from My AI, the client stops at once.
  await go(page, "My AI");
  const row = page.getByRole("row", { name: /Browser Connector/ });
  await row.getByRole("button", { name: "Revoke" }).click();
  const dialog = page.getByRole("dialog", { name: "Revoke This AI Client?" });
  await dialog.getByRole("button", { name: "Revoke" }).click();
  await expect(dialog).toBeHidden();
  await expect(row).toContainText("Revoked");
  const after = await page.request.post(base + "/api/mcp", {
    headers: { Authorization: `Bearer ${tokens.access_token}` },
    data: { jsonrpc: "2.0", id: 1, method: "ping" },
  });
  assert.equal(after.status(), 401);

  await expect(row).toContainText("name chosen by the client");

  // Every page at 390 px, without sideways scrolling.
  await page.setViewportSize({ width: 390, height: 844 });
  for (const [name, shot, ready] of [
    ["Connect a client", "connect-a-client", "1. Choose Your Client"],
    ["AI tools and access", "ai-tools-and-access", /tools at the Read tier\./],
    ["My AI", "my-ai", "Connected Clients"],
  ]) {
    await go(page, name);
    await page.getByText(ready).first().waitFor();
    const overflow = await page.evaluate(
      () =>
        document.documentElement.scrollWidth -
        document.documentElement.clientWidth,
    );
    assert.ok(overflow <= 0, `${name} scrolls sideways by ${overflow} px`);
    await shoot(page, shot);
  }
  await page.goto(base + "/oauth/authorize?" + q.toString());
  await page.getByRole("heading", { level: 1 }).waitFor();
  await shoot(page, "oauth-consent");

  // An administrator deletes the registered client, with a reason.
  await go(page, "AI tools and access");
  const client = page.getByRole("row", {
    name: /Browser Connector.*Registered/,
  });
  await expect(client).toContainText("name chosen by the client");
  await client.getByRole("button", { name: "Delete" }).click();
  const del = page.getByRole("dialog", { name: "Delete This OAuth Client?" });
  await del.getByRole("textbox", { name: "Reason" }).fill("Test client");
  await del.getByRole("button", { name: "Delete" }).click();
  await expect(del).toBeHidden();
  await expect(client).toBeHidden();
  assert.deepEqual(errors, []);
  console.log("AI clients browser test passed");
} catch (e) {
  if (process.env.WMI_FAILURE_SCREENSHOT)
    await page.screenshot({
      path: process.env.WMI_FAILURE_SCREENSHOT,
      fullPage: true,
    });
  throw e;
} finally {
  await browser.close();
  server?.kill();
}
