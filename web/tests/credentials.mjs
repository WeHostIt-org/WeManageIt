import { chromium, expect } from "@playwright/test";
import { spawn } from "node:child_process";
import assert from "node:assert/strict";
import crypto from "node:crypto";
import http from "node:http";
import path from "node:path";
import { fieldLabel } from "./support.mjs";

// Credentials v2 against the real server and a fake OAuth2 provider:
// creating an OAuth2 Credential whose client secret never comes back, the
// redirect URL to register, connecting it in a popup (PKCE), the status
// live in the list and inspector, disconnecting, Credentials kept out of
// the Resources tab, and the phone layout.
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

// The provider: consent is automatic; the token endpoint checks the
// client's credentials and the PKCE verifier.
const clientSecret = "browser-client-secret-2026";
const issued = [];
let challenge = "";
const provider = http.createServer((req, res) => {
  const u = new URL(req.url, "http://provider");
  if (u.pathname === "/authorize") {
    challenge = u.searchParams.get("code_challenge") ?? "";
    const back = new URL(u.searchParams.get("redirect_uri"));
    back.searchParams.set("code", "code-1");
    back.searchParams.set("state", u.searchParams.get("state"));
    res.writeHead(302, { Location: back.toString() });
    res.end();
    return;
  }
  if (u.pathname === "/token") {
    let body = "";
    req.on("data", (d) => (body += d));
    req.on("end", () => {
      const form = new URLSearchParams(body);
      const [id, secret] = Buffer.from(
        (req.headers.authorization ?? "").replace(/^Basic /, ""),
        "base64",
      )
        .toString()
        .split(":");
      const verified =
        crypto
          .createHash("sha256")
          .update(form.get("code_verifier") ?? "")
          .digest("base64url") === challenge;
      if (
        id !== "browser-client" ||
        decodeURIComponent(secret) !== clientSecret ||
        form.get("code") !== "code-1" ||
        !verified
      ) {
        res.writeHead(400, { "Content-Type": "application/json" });
        res.end(JSON.stringify({ error: "invalid_grant" }));
        return;
      }
      const access = "browser-access-" + crypto.randomUUID();
      const refresh = "browser-refresh-" + crypto.randomUUID();
      issued.push(access, refresh);
      res.writeHead(200, { "Content-Type": "application/json" });
      res.end(
        JSON.stringify({
          access_token: access,
          refresh_token: refresh,
          token_type: "Bearer",
          expires_in: 3600,
          scope: "read write",
        }),
      );
    });
    return;
  }
  res.writeHead(404);
  res.end();
});
await new Promise((r) => provider.listen(0, "127.0.0.1", r));
const providerURL = `http://127.0.0.1:${provider.address().port}`;

const browser = await chromium.launch({
  headless: true,
  ...(process.env.WMI_BROWSER_EXECUTABLE
    ? { executablePath: process.env.WMI_BROWSER_EXECUTABLE }
    : {}),
});
const errors = [];
const headers = { "X-WMI-Request": "1" };
const shot = (page, name) =>
  shots ? page.screenshot({ path: path.join(shots, name + ".png") }) : null;

const context = await browser.newContext({
  viewport: { width: 1440, height: 1000 },
});
const page = await context.newPage();
page.on("pageerror", (e) => errors.push(e.message));
try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel(fieldLabel("Username")).fill("cr-admin");
  await page
    .getByLabel(fieldLabel("Password"))
    .fill("browser-cr-password-2026");
  await page.getByRole("button", { name: "Create workspace" }).first().click();
  await page
    .getByRole("heading", { name: "Operations Overview", exact: true })
    .waitFor();
  // Providers return to Core's public URL.
  const settings = await (
    await page.request.get(base + "/api/authentication/settings", { headers })
  ).json();
  const saved = await page.request.put(base + "/api/authentication/settings", {
    headers,
    data: { ...settings, publicURL: base },
  });
  assert.equal(saved.status(), 200, await saved.text());

  await page.goto(base + "/#Connections");
  await page.getByRole("tab", { name: /Credentials/ }).click();
  await expect(page.getByText("No credentials yet")).toBeVisible();
  await page.getByRole("button", { name: "New credential" }).first().click();
  const create = page.getByRole("region", { name: "New credential" });
  await create.getByLabel(fieldLabel("Name")).fill("acme-oauth");
  await create.getByLabel("Type").selectOption({ label: "OAuth2" });
  await create
    .getByLabel(fieldLabel("Authorization URL"))
    .fill(providerURL + "/authorize");
  await create.getByLabel("Token URL *").fill(providerURL + "/token");
  await create.getByLabel("Client ID *").fill("browser-client");
  await create.getByLabel("Client secret").fill(clientSecret);
  await create.getByLabel("Scopes").fill("read write");
  await create
    .getByLabel("Allowed hosts *")
    .fill(`127.0.0.1:${provider.address().port}`);
  await create
    .getByRole("button", { name: "Create credential" })
    .first()
    .click();

  const table = page.getByRole("table", { name: "Credentials" });
  await expect(table).toContainText("acme-oauth");
  await expect(table).toContainText("Not Connected");
  const opened = page.getByRole("region", { name: "acme-oauth" });
  const connection = opened.getByRole("region", { name: "Connection" });
  await expect(connection.getByLabel("Redirect URL")).toHaveValue(
    base + "/oauth/callback",
  );
  await expect(opened.getByLabel("Client secret")).toHaveValue("");
  await shot(page, "credentials-new");

  // Connect: the provider's consent opens in a popup and returns to Core.
  const [popup] = await Promise.all([
    page.waitForEvent("popup"),
    connection.getByRole("button", { name: "Connect" }).click(),
  ]);
  await popup.waitForLoadState();
  await expect(popup.getByRole("heading", { name: "Connected" })).toBeVisible();
  await expect(connection).toContainText("Connected");
  await expect(connection).toContainText("read write");
  await expect(connection).toContainText("cr-admin");
  await expect(table).toContainText("Connected");
  await expect(
    connection.getByRole("button", { name: "Reconnect" }),
  ).toBeVisible();
  await shot(page, "credentials-connected");
  const html = await page.content();
  for (const secret of [clientSecret, ...issued])
    assert.ok(!html.includes(secret), "a secret or token reached the page");
  assert.equal(issued.length, 2, "one sign-in, one token exchange");

  // Disconnect forgets the tokens; the Credential stays.
  await connection.getByRole("button", { name: "Disconnect" }).click();
  await expect(connection).toContainText("Not Connected");
  await expect(table).toContainText("acme-oauth");

  // Credentials have their own tab.
  await page.getByRole("tab", { name: /Resources/ }).click();
  await expect(page.getByText("No resources yet")).toBeVisible();

  // Phone width: no sideways scrolling.
  await page.setViewportSize({ width: 390, height: 844 });
  await page.getByRole("tab", { name: /Credentials/ }).click();
  await expect(page.getByRole("table", { name: "Credentials" })).toBeVisible();
  assert.ok(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= window.innerWidth + 1,
    ),
    "Credentials overflows on mobile",
  );
  await shot(page, "credentials-phone");
  assert.deepEqual(errors, []);
  console.log(
    "Credentials browser checks passed: an OAuth2 Credential with a sealed client secret, the redirect URL, connecting in a popup with PKCE, live status, disconnecting, its own tab, phone layout.",
  );
} finally {
  await context.close();
  await browser.close();
  provider.close();
  server?.kill();
}
