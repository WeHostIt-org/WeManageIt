import { chromium, expect as baseExpect } from "@playwright/test";
import { spawn } from "node:child_process";
import { createHash } from "node:crypto";
import { mkdirSync } from "node:fs";
import http from "node:http";
import assert from "node:assert/strict";
import { fieldLabel, createWorkspace } from "./support.mjs";

// Connected apps against the real server (docs/CONNECTED-APPS.md): an
// administrator registers an app, signs in from its approval page, allows
// it, and the app creates a task in Work; then declining, disconnecting and
// deleting. WMI_SHOTS saves screenshots at 1440 and 390 px into that folder.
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
const go = (page, name) =>
  page.goto(base + "/#" + encodeURIComponent(name), { waitUntil: "load" });
const shoot = async (page, name) => {
  if (!shots) return;
  const w = page.viewportSize()?.width ?? 0;
  await page.mouse.move(w - 10, 600);
  await page.screenshot({ path: `${shots}/${name}-${w}.png`, fullPage: true });
};
const fits = async (page, name) => {
  const over = await page.evaluate(
    () =>
      document.documentElement.scrollWidth -
      document.documentElement.clientWidth,
  );
  assert.ok(over <= 0, `${name} scrolls sideways by ${over} px`);
};

// The app: a server that only receives the browser coming back.
const app = http.createServer((req, res) => res.end("Back in the app"));
await new Promise((resolve) => app.listen(0, "127.0.0.1", resolve));
const back = `http://127.0.0.1:${app.address().port}/callback`;
const verifier = "v".repeat(50);

const page = await browser.newPage({
  viewport: { width: 1440, height: 1000 },
  ignoreHTTPSErrors: true,
});
page.on("pageerror", (e) => errors.push(e.message));
try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel(fieldLabel("Username")).fill("apps-admin");
  await page
    .getByLabel(fieldLabel("Password"))
    .fill("browser-apps-password-2026");
  await createWorkspace(page);
  const call = async (method, path, data) => {
    const res = await page.request.fetch(base + path, {
      method,
      headers: { "X-WMI-Request": "1" },
      data,
    });
    assert.ok(res.ok(), `${method} ${path}: ${await res.text()}`);
    return res.json();
  };
  await call("POST", "/api/work/projects", {
    key: "BOT",
    name: "Bot",
    template: "software",
  });

  // Register the app; its secret is shown once.
  await go(page, "Identity & access");
  await page.getByRole("tab", { name: "Connected Apps" }).click();
  await page.getByRole("button", { name: "New Connected App" }).click();
  const form = page.getByRole("dialog", { name: "New Connected App" });
  await form.getByLabel(fieldLabel("Name")).fill("Team Bot");
  await form
    .getByLabel(/^Description/)
    .fill("Manages Work tasks from the team chat.");
  await form.getByLabel(/^Return address/).fill(back);
  for (const scope of ["work:read", "work:write"]) {
    await form.getByLabel(/^Add access/).fill(scope);
    await page.getByRole("option", { name: scope }).first().click();
  }
  await shoot(page, "register-app");
  await form.getByRole("button", { name: "Register App" }).click();
  const saved = page.getByRole("dialog", { name: "Save the App's Secret" });
  const id = await saved.getByLabel("App ID").inputValue();
  const secret = await saved.getByLabel("App secret").inputValue();
  assert.match(secret, /^wmis_/);
  await shoot(page, "app-secret");
  await saved.getByRole("button", { name: "I Saved the Secret" }).click();
  const row = page.getByRole("row", { name: /Team Bot/ });
  await expect(row).toContainText("0 people");

  // A browser that is not signed in signs in first and comes back.
  const ask = (extra = {}) =>
    base +
    "/oauth/apps/authorize?" +
    new URLSearchParams({
      response_type: "code",
      client_id: id,
      redirect_uri: back,
      state: "state-1",
      code_challenge: createHash("sha256").update(verifier).digest("base64url"),
      code_challenge_method: "S256",
      ...extra,
    });
  await call("POST", "/api/auth/logout");
  await page.goto(ask());
  await page.getByRole("link", { name: "Sign In" }).click();
  await page.getByLabel(fieldLabel("Username")).fill("apps-admin");
  await page
    .getByLabel(fieldLabel("Password"))
    .fill("browser-apps-password-2026");
  await page.getByRole("button", { name: "Sign In", exact: true }).click();
  const title = page.getByRole("heading", {
    name: "Allow Team Bot to Act as You?",
  });
  await expect(title).toBeVisible();
  await expect(page.getByRole("listitem")).toHaveText([
    "See Work: projects, tasks and comments",
    "Change Work: projects, tasks and comments",
  ]);
  await shoot(page, "approval");
  await page.setViewportSize({ width: 390, height: 844 });
  await fits(page, "The approval page");
  await shoot(page, "approval");
  await page.setViewportSize({ width: 1440, height: 1000 });
  await page.getByRole("button", { name: "Allow", exact: true }).click();
  await page.waitForURL(back + "?*");
  const answer = new URL(page.url()).searchParams;
  assert.equal(answer.get("state"), "state-1");

  // The app's side, without the person's cookies: tokens, then a task.
  const outside = (await browser.newContext({ ignoreHTTPSErrors: true }))
    .request;
  const tokens = await outside
    .post(base + "/oauth/apps/token", {
      headers: {
        Authorization:
          "Basic " + Buffer.from(`${id}:${secret}`).toString("base64"),
      },
      form: {
        grant_type: "authorization_code",
        code: answer.get("code"),
        redirect_uri: back,
        code_verifier: verifier,
      },
    })
    .then((r) => r.json());
  const asApp = (method, path, data) =>
    outside.fetch(base + path, {
      method,
      headers: {
        Authorization: "Bearer " + tokens.access_token,
        "X-WMI-Request": "1",
      },
      data,
    });
  const types = await (await asApp("GET", "/api/work/issue-types")).json();
  const made = await asApp("POST", "/api/work/issues", {
    projectId: "BOT",
    typeId: types.find((t) => t.name === "Task").id,
    summary: "Made from chat",
  });
  assert.equal(made.status(), 201, await made.text());
  assert.equal((await asApp("GET", "/api/environments")).status(), 403);

  // Declining tells the app; a wrong return address goes nowhere.
  await page.goto(ask());
  await page.getByRole("button", { name: "Decline" }).click();
  await page.waitForURL(back + "?*");
  assert.equal(new URL(page.url()).searchParams.get("error"), "access_denied");
  await page.goto(ask({ redirect_uri: back + "/other" }));
  await expect(page.getByRole("alert")).toContainText("return address");
  assert.ok(page.url().startsWith(base));
  await shoot(page, "approval-refused");

  // The person's own list, and disconnecting.
  await page.goto(base + "/#settings/account?card=sign-in");
  const card = page.locator("section.panel", {
    has: page.getByRole("heading", { name: "Connected Apps" }),
  });
  await expect(card).toContainText("Team Bot");
  await card.scrollIntoViewIfNeeded();
  await shoot(page, "my-connected-apps");
  await card.getByRole("button", { name: "Disconnect" }).click();
  await page
    .getByRole("alertdialog", { name: "Disconnect Team Bot?" })
    .getByRole("button", { name: "Disconnect" })
    .click();
  await expect(card).toContainText("No apps are connected.");
  assert.equal((await asApp("GET", "/api/work/issue-types")).status(), 401);

  // Deleting the app.
  await page.setViewportSize({ width: 390, height: 844 });
  await go(page, "Identity & access");
  await page.getByRole("tab", { name: "Connected Apps" }).click();
  await row.first().waitFor();
  await fits(page, "Connected Apps");
  await shoot(page, "connected-apps");
  await page.setViewportSize({ width: 1440, height: 1000 });
  await shoot(page, "connected-apps");
  await row.getByRole("button", { name: "Delete" }).click();
  await page
    .getByRole("alertdialog", { name: "Delete Team Bot?" })
    .getByRole("button", { name: "Delete App" })
    .click();
  await expect(page.getByText("No apps are registered.")).toBeVisible();
  // An app that only signs people in: asked once, then straight through.
  await call("PUT", "/api/authentication/settings", {
    ...(await call("GET", "/api/authentication/settings")),
    // An address of numbers cannot be the public one.
    publicURL: base.replace("127.0.0.1", "localhost"),
  });
  await page.getByRole("button", { name: "New Connected App" }).click();
  await form
    .getByLabel(/^What it is for/)
    .selectOption("Sign people in to the app");
  await form.getByLabel(fieldLabel("Name")).fill("Streams");
  await form.getByLabel(/^Return address/).fill(back);
  await form.getByLabel("Names of their groups").uncheck();
  await shoot(page, "register-sign-in");
  await form.getByRole("button", { name: "Register App" }).click();
  const streams = await saved.getByLabel("App ID").inputValue();
  const issuer = await saved.getByLabel(/^Issuer/).inputValue();
  const streamsSecret = await saved.getByLabel("App secret").inputValue();
  await saved.getByRole("button", { name: "I Saved the Secret" }).click();
  await expect(page.getByRole("row", { name: /Streams/ })).toContainText(
    "Signs people in",
  );
  const found = await call(
    "GET",
    new URL(issuer).pathname + "/.well-known/openid-configuration",
  );
  assert.equal(found.issuer, issuer);
  const tokenAddress = base + new URL(found.token_endpoint).pathname;
  const signIn = () =>
    ask({ client_id: streams, scope: "openid profile", nonce: "n-1" });
  await page.goto(signIn());
  await expect(
    page.getByRole("heading", { name: "Sign In to Streams?" }),
  ).toBeVisible();
  await expect(page.getByText("Your email address")).toBeVisible();
  await expect(page.getByText("The names of your groups")).toHaveCount(0);
  await shoot(page, "approve-sign-in");
  await page.getByRole("button", { name: "Sign In", exact: true }).click();
  await page.waitForURL(/callback\?/);
  await page.goto(signIn());
  await page.waitForURL(/callback\?/);
  const signedIn = await page.request.post(tokenAddress, {
    form: {
      grant_type: "authorization_code",
      code: new URL(page.url()).searchParams.get("code"),
      redirect_uri: back,
      code_verifier: verifier,
      client_id: streams,
      client_secret: streamsSecret,
    },
  });
  const claims = JSON.parse(
    Buffer.from((await signedIn.json()).id_token.split(".")[1], "base64url"),
  );
  assert.equal(claims.preferred_username, "apps-admin");
  assert.equal(claims.nonce, "n-1");
  assert.equal("groups" in claims, false);
  assert.deepEqual(errors, []);
  console.log("Connected apps browser test passed");
} catch (e) {
  if (process.env.WMI_FAILURE_SCREENSHOT)
    await page.screenshot({
      path: process.env.WMI_FAILURE_SCREENSHOT,
      fullPage: true,
    });
  throw e;
} finally {
  await browser.close();
  app.close();
  server?.kill();
}
