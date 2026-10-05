import { chromium, expect } from "@playwright/test";
import { spawn } from "node:child_process";
import assert from "node:assert/strict";
import fs from "node:fs";
import https from "node:https";
import path from "node:path";

// Use a fresh dedicated database/workspace. Optional executable mode starts
// the server itself. WMI_FIXTURE_CERT/KEY serve both fixtures over HTTPS.
const base = process.env.WMI_BASE_URL;
if (!base) throw new Error("Set WMI_BASE_URL for a disposable test workspace");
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
const certificate = fs.readFileSync(process.env.WMI_FIXTURE_CERT, "utf8"),
  key = fs.readFileSync(process.env.WMI_FIXTURE_KEY, "utf8");

// Docker engine fixture: records registry credentials sent with pulls.
const pulls = [];
const engine = https.createServer({ key, cert: certificate }, (req, res) => {
  res.setHeader("Content-Type", "application/json");
  const route = req.url.split("?")[0].replace(/^\/v1\.\d+/, "");
  if (route === "/version") res.end(JSON.stringify({ ApiVersion: "1.47" }));
  else if (route === "/info")
    res.end(
      JSON.stringify({
        Name: "registry-fixture",
        ServerVersion: "27.1",
        OperatingSystem: "Linux fixture",
        NCPU: 2,
        MemTotal: 4294967296,
        Containers: 0,
        ContainersRunning: 0,
      }),
    );
  else if (route === "/containers/json") res.end("[]");
  else if (route === "/images/create" && req.method === "POST") {
    pulls.push({
      image: new URL(req.url, "https://x").searchParams.get("fromImage"),
      auth: req.headers["x-registry-auth"] || "",
    });
    res.end('{"status":"Pulling from team/app"}\n{"status":"Downloaded"}\n');
  } else {
    res.writeHead(404);
    res.end('{"message":"not found"}');
  }
});
// Registry fixture: v2 token handshake for robot/s3cret, catalog and tags.
const registry = https.createServer({ key, cert: certificate }, (req, res) => {
  res.setHeader("Content-Type", "application/json");
  const url = new URL(req.url, "https://" + req.headers.host);
  if (url.pathname === "/token") {
    const [user, pass] = Buffer.from(
      (req.headers.authorization || "").replace(/^Basic /, ""),
      "base64",
    )
      .toString()
      .split(":");
    if (user !== "robot" || pass !== "s3cret") {
      res.writeHead(401);
      res.end("{}");
      return;
    }
    res.end(JSON.stringify({ token: "fixture-token" }));
    return;
  }
  if (req.headers.authorization !== "Bearer fixture-token") {
    res.setHeader(
      "WWW-Authenticate",
      `Bearer realm="https://${req.headers.host}/token",service="fixture"`,
    );
    res.writeHead(401);
    res.end("{}");
    return;
  }
  if (url.pathname === "/v2/") res.end("{}");
  else if (url.pathname === "/v2/_catalog")
    res.end(JSON.stringify({ repositories: ["team/app", "team/db"] }));
  else if (url.pathname === "/v2/team/app/tags/list")
    res.end(JSON.stringify({ name: "team/app", tags: ["1.0", "latest"] }));
  else {
    res.writeHead(404);
    res.end("{}");
  }
});
await new Promise((resolve) => engine.listen(0, "127.0.0.1", resolve));
await new Promise((resolve) => registry.listen(0, "127.0.0.1", resolve));
const registryAddress = `127.0.0.1:${registry.address().port}`;

const browser = await chromium.launch({
  headless: true,
  ...(process.env.WMI_BROWSER_EXECUTABLE
    ? { executablePath: process.env.WMI_BROWSER_EXECUTABLE }
    : {}),
});
const context = await browser.newContext({
  viewport: { width: 1440, height: 1000 },
});
const page = await context.newPage();
const errors = [];
page.on("pageerror", (e) => errors.push(e.message));
async function request(route, method = "GET", data, ctx = context) {
  const r = await ctx.request.fetch(base + "/api" + route, {
    method,
    data,
    headers: { "X-WMI-Request": "1" },
  });
  return { status: r.status(), body: await r.json(), text: await r.text() };
}
const navigation = (p = page) =>
  p.getByRole("navigation", { name: "Main navigation", exact: true });
try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page
    .getByLabel("Username", { exact: true })
    .fill("registries-browser-admin");
  await page
    .getByLabel("Password", { exact: true })
    .fill("browser-registries-password-2026");
  await page.getByRole("button", { name: "Create workspace" }).click();
  await page
    .getByRole("heading", { name: "A little more in control." })
    .waitFor();
  assert.equal(
    (
      await request("/environments", "POST", {
        name: "Registry fixture",
        endpoint: `https://127.0.0.1:${engine.address().port}`,
        tags: [],
        tls: { ca: certificate, certificate, key },
      })
    ).status,
    200,
  );
  assert.equal(
    (
      await request("/users", "POST", {
        username: "registries-browser-viewer",
        password: "browser-registries-viewer-2026",
        role: "viewer",
      })
    ).status,
    201,
  );
  await page.reload();
  await navigation()
    .getByRole("button", { name: "Registries", exact: true })
    .click();
  await expect(
    page.getByRole("heading", { name: "Add a registry" }),
  ).toBeVisible();

  // Provider presets fix well-known addresses.
  await page.getByRole("button", { name: "Add registry" }).click();
  const form = page.getByRole("form", { name: "Registry settings" });
  await expect(form.getByLabel("Registry address")).toHaveValue("docker.io");
  await expect(form.getByLabel("Registry address")).toBeDisabled();
  await form.getByLabel("Provider").selectOption("google");
  await expect(form.getByLabel("User name", { exact: true })).toHaveValue(
    "_json_key",
  );

  // A self-hosted registry with a private certificate authority.
  await form.getByLabel("Provider").selectOption("custom");
  await form.getByLabel("Name", { exact: true }).fill("Private");
  await form.getByLabel("Registry address").fill(registryAddress);
  await form.getByLabel("User name", { exact: true }).fill("robot");
  await form.getByLabel("Password or token").fill("s3cret");
  await form.getByLabel("CA certificate (optional)").fill(certificate);
  await form.getByRole("button", { name: "Save" }).click();
  await expect(form.getByRole("status")).toHaveText("Registry saved.");
  const list = page.getByRole("complementary", { name: "Registries" });
  await expect(list).toContainText("Private");
  await expect(list).toContainText("All environments");
  const listed = await request("/registries");
  assert.ok(!listed.text.includes("s3cret"));
  assert.ok(!listed.text.includes("BEGIN CERTIFICATE"));

  await form.getByRole("button", { name: "Test connection" }).click();
  await expect(form.getByRole("status")).toHaveText(
    `Signed in to ${registryAddress} as robot`,
  );

  // Browse repositories and tags, then pull a tag with the stored credentials.
  const browse = page.getByRole("region", { name: "Browse images" });
  await browse.getByRole("button", { name: "List repositories" }).click();
  await expect(browse.getByRole("button", { name: "team/db" })).toBeVisible();
  await browse.getByRole("button", { name: "team/app" }).click();
  const tags = browse.getByRole("table", { name: "Tags of team/app" });
  await expect(tags).toContainText(`${registryAddress}/team/app:1.0`);
  await expect(tags).toContainText("latest");
  if (process.env.WMI_SCREENSHOT_DIR)
    await page.screenshot({
      path: path.join(process.env.WMI_SCREENSHOT_DIR, "registries.png"),
      fullPage: true,
    });
  await tags.getByRole("button", { name: "Pull" }).first().click();
  const pullDialog = page.locator("dialog", {
    hasText: `Pull ${registryAddress}/team/app:1.0`,
  });
  await pullDialog.getByRole("button", { name: "Pull image" }).click();
  const progress = page.locator("dialog", { hasText: "Execution progress" });
  await expect(progress).toContainText(
    "Using credentials from registry Private",
    { timeout: 30000 },
  );
  await expect(progress).toContainText(/succeeded/i, { timeout: 30000 });
  await progress.getByRole("button", { name: "Close dialog" }).click();
  assert.equal(pulls.length, 1);
  assert.equal(pulls[0].image, `${registryAddress}/team/app:1.0`);
  const auth = JSON.parse(Buffer.from(pulls[0].auth, "base64url").toString());
  assert.deepEqual(auth, {
    username: "robot",
    password: "s3cret",
    serveraddress: registryAddress,
  });

  // A wrong token is reported by the connection test.
  await form.getByLabel("Password or token").fill("wrong");
  await form.getByRole("button", { name: "Save" }).click();
  await expect(form.getByRole("status")).toHaveText("Registry saved.");
  await form.getByRole("button", { name: "Test connection" }).click();
  await expect(page.getByRole("alert")).toContainText(
    "rejected the user name or token",
  );

  // Limit the registry to one environment.
  await form.getByLabel("Password or token").fill("s3cret");
  await form.getByLabel("Registry fixture").check();
  await form.getByRole("button", { name: "Save" }).click();
  await expect(list).toContainText("1 environment");

  // The Containers pull dialog explains private pulls.
  await navigation()
    .getByRole("button", { name: "Containers", exact: true })
    .click();
  await page.getByRole("button", { name: "Pull image" }).click();
  await expect(
    page.locator("dialog", { hasText: "Pull an image" }),
  ).toContainText("matching registry");
  await page.getByRole("button", { name: "Cancel" }).click();

  // Viewers cannot see or use registries.
  const viewerContext = await browser.newContext({
    viewport: { width: 1440, height: 1000 },
  });
  const viewer = await viewerContext.newPage();
  viewer.on("pageerror", (e) => errors.push(e.message));
  await viewer.goto(base);
  await viewer
    .getByLabel("Username", { exact: true })
    .fill("registries-browser-viewer");
  await viewer
    .getByLabel("Password", { exact: true })
    .fill("browser-registries-viewer-2026");
  await viewer.getByRole("button", { name: "Sign in", exact: true }).click();
  await navigation(viewer).waitFor();
  await expect(
    navigation(viewer).getByRole("button", { name: "Registries", exact: true }),
  ).toHaveCount(0);
  assert.equal(
    (await request("/registries", "GET", undefined, viewerContext)).status,
    403,
  );
  await viewerContext.close();

  // Mobile layout, then delete.
  await navigation()
    .getByRole("button", { name: "Registries", exact: true })
    .click();
  await list.getByRole("button", { name: /Private/ }).click();
  await page.setViewportSize({ width: 390, height: 844 });
  await page.waitForFunction(
    () => document.querySelector(".sidebar").getBoundingClientRect().right <= 1,
  );
  assert.ok(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= innerWidth + 1,
    ),
  );
  if (process.env.WMI_SCREENSHOT_DIR)
    await page.screenshot({
      path: path.join(process.env.WMI_SCREENSHOT_DIR, "registries-mobile.png"),
      fullPage: true,
    });
  await form.getByRole("button", { name: "Delete" }).click();
  await page.getByRole("button", { name: "Delete registry" }).click();
  await expect(list).toContainText("No registries yet");
  assert.deepEqual(errors, []);
  console.log(
    "Registry browser checks passed: provider presets, saving a self-hosted registry with a private CA, secrets never returned, connection test success and failure, repository and tag browsing, pulling a tag with stored credentials, environment scoping, pull dialog guidance, viewer restrictions, mobile layout and deletion.",
  );
} finally {
  await browser.close();
  engine.close();
  registry.close();
  server?.kill();
}
