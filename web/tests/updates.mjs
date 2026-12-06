import { chromium, expect } from "@playwright/test";
import { spawn } from "node:child_process";
import assert from "node:assert/strict";
import fs from "node:fs";
import http from "node:http";
import https from "node:https";
import path from "node:path";
import { fieldLabel } from "./support.mjs";

// Use a fresh dedicated database/workspace. WMI_FIXTURE_CERT/KEY serve a fake
// Docker engine and registry over TLS. Optional executable mode starts the server.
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

// Registry: web has a newer digest, api is current.
const old = "sha256:" + "1".repeat(64),
  fresh = "sha256:" + "2".repeat(64);
const registry = https.createServer({ key, cert: certificate }, (req, res) => {
  const auth = Buffer.from(
    (req.headers.authorization || "").replace(/^Basic /, ""),
    "base64",
  ).toString();
  if (auth !== "robot:s3cret") {
    res.setHeader("WWW-Authenticate", 'Basic realm="fixture"');
    res.writeHead(401);
    return res.end();
  }
  const digest = {
    "/v2/team/web/manifests/1": fresh,
    "/v2/team/api/manifests/1": old,
  }[req.url.split("?")[0]];
  if (digest) res.setHeader("Docker-Content-Digest", digest);
  res.writeHead(digest ? 200 : 404);
  res.end();
});
await new Promise((resolve) => registry.listen(0, "127.0.0.1", resolve));
const host = `127.0.0.1:${registry.address().port}`;

// Engine: a standalone web container and a Compose service.
const webID = "a".repeat(64),
  apiID = "b".repeat(64);
const engine = https.createServer({ key, cert: certificate }, (req, res) => {
  res.setHeader("Content-Type", "application/json");
  const route = new URL(req.url, "https://engine").pathname.replace(
    /^\/v1\.\d+/,
    "",
  );
  const body = {
    "/version": { ApiVersion: "1.47" },
    "/info": {
      Name: "fixture",
      ServerVersion: "27.1",
      OperatingSystem: "Linux",
      NCPU: 2,
      MemTotal: 1 << 30,
      Containers: 2,
      ContainersRunning: 2,
    },
    "/containers/json": [
      {
        Id: webID,
        Names: ["/web"],
        Image: `${host}/team/web:1`,
        ImageID: "sha256:" + webID,
        State: "running",
        Status: "Up",
        Ports: [],
        Labels: {},
      },
      {
        Id: apiID,
        Names: ["/shop-api-1"],
        Image: `${host}/team/api:1`,
        ImageID: "sha256:" + apiID,
        State: "running",
        Status: "Up",
        Ports: [],
        Labels: {
          "com.docker.compose.project": "shop",
          "com.docker.compose.service": "api",
        },
      },
    ],
    "/images/json": [
      {
        Id: "sha256:" + webID,
        RepoTags: [`${host}/team/web:1`],
        RepoDigests: [`${host}/team/web@${old}`],
        Created: 1,
        Size: 1,
      },
      {
        Id: "sha256:" + apiID,
        RepoTags: [`${host}/team/api:1`],
        RepoDigests: [`${host}/team/api@${old}`],
        Created: 1,
        Size: 1,
      },
    ],
    [`/containers/${webID}/json`]: {
      Id: webID,
      Name: "/web",
      Config: {
        Image: `${host}/team/web:1`,
        Env: [],
        Cmd: ["serve"],
        Labels: {},
      },
      HostConfig: { NetworkMode: "bridge", RestartPolicy: { Name: "always" } },
      State: { Running: true },
      NetworkSettings: { Networks: { bridge: {} } },
    },
  }[route];
  res.writeHead(body ? 200 : 404);
  res.end(JSON.stringify(body ?? { message: "not found" }));
});
await new Promise((resolve) => engine.listen(0, "127.0.0.1", resolve));

// Notification receiver.
const notifications = [];
const receiver = http.createServer((req, res) => {
  let body = "";
  req.on("data", (d) => (body += d));
  req.on("end", () => {
    notifications.push(JSON.parse(body));
    res.end();
  });
});
await new Promise((resolve) => receiver.listen(0, "127.0.0.1", resolve));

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
  return { status: r.status(), text: await r.text() };
}
const navigation = (p = page) =>
  p.getByRole("navigation", { name: "Main navigation", exact: true });
try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel(fieldLabel("Username")).fill("updates-admin");
  await page
    .getByLabel(fieldLabel("Password"))
    .fill("browser-updates-password-2026");
  await page.getByRole("button", { name: "Create workspace" }).click();
  await page.getByRole("heading", { name: "Operations overview" }).waitFor();
  const env = JSON.parse(
    (
      await request("/environments", "POST", {
        name: "production",
        endpoint: `https://127.0.0.1:${engine.address().port}`,
        tags: [],
        tls: { ca: certificate, certificate, key },
      })
    ).text,
  );
  for (const [route, body] of [
    [
      "/registries",
      {
        name: "Fixture",
        provider: "custom",
        address: host,
        username: "robot",
        secret: "s3cret",
        ca: certificate,
      },
    ],
    [
      "/stacks",
      {
        environmentId: env.id,
        name: "shop",
        definition: `services:\n  api:\n    image: ${host}/team/api:1\n  worker:\n    image: ${host}/team/api:1\n`,
      },
    ],
    [
      "/users",
      {
        username: "updates-viewer",
        password: "browser-updates-viewer-2026",
        role: "viewer",
      },
    ],
  ])
    assert.ok([200, 201].includes((await request(route, "POST", body)).status));
  await page.reload();

  // Settings: on by default; add a notification webhook.
  await navigation().getByRole("button", { name: "Image updates" }).click();
  await expect(page.getByText("Nothing checked yet")).toBeVisible();
  const summary = page.getByLabel("Update summary");
  await expect(summary).toContainText("On");
  await page.getByLabel("Frequency").selectOption("60");
  await page
    .getByLabel("Notification webhook")
    .fill(`http://127.0.0.1:${receiver.address().port}/hook`);
  await page.getByRole("button", { name: "Save settings" }).click();
  await expect(page.getByRole("status")).toContainText("settings saved");
  await expect(page.getByLabel("Notification webhook")).toHaveValue("");
  await expect(page.locator("form")).toContainText("A webhook is configured");

  // Check now: web has an update, api is current; the webhook is notified.
  await page.getByRole("button", { name: "Check now" }).click();
  const output = page.getByLabel("Execution output");
  await expect(output).toContainText(
    `update available for ${host}/team/web:1`,
    {
      timeout: 30000,
    },
  );
  await expect(output).toContainText("Sent a notification about 1 update(s)");
  await page.getByRole("button", { name: "Close dialog" }).click();
  const table = page.getByRole("table", { name: "Images" });
  const web = table.getByRole("row", { name: /team\/web:1/ });
  await expect(web).toContainText("Update available");
  await expect(table.getByRole("row", { name: /team\/api:1/ })).toContainText(
    "Current",
  );
  await expect(summary).toContainText("1 container(s) run an older image");
  assert.equal(notifications.length, 1);
  assert.match(notifications[0].text, /found 1 image update/);

  // Automatic updates: the container, and the stack with an excluded service.
  await web.getByRole("checkbox", { name: "web" }).click();
  await expect(web.getByRole("checkbox", { name: "web" })).toBeChecked();
  const api = table.getByRole("row", { name: /team\/api:1/ });
  await api.getByRole("checkbox", { name: "Stack shop" }).click();
  const excluded = page.getByLabel("Services excluded from shop");
  await excluded.fill("worker");
  await excluded.blur();
  await expect(page.getByRole("status")).toContainText(
    "Excluded services saved for shop",
  );
  const policies = JSON.parse((await request("/image-updates")).text).policies;
  assert.deepEqual(
    policies.map((p) => [p.kind, p.targetName, p.excluded]),
    [
      ["container", "web", []],
      ["stack", "shop", ["worker"]],
    ],
  );

  // Update now queues the redeploy and records it.
  await web.getByRole("button", { name: "Update now" }).click();
  await expect(output).toBeVisible();
  await page.getByRole("button", { name: "Close dialog" }).click();
  const activity = page.getByLabel("Update activity");
  await expect(activity).toContainText("Updated on request by updates-admin");
  await expect(activity).toContainText("A newer image is available for web");
  await expect(activity).toContainText("Notified about 1 update(s)");
  if (process.env.WMI_SCREENSHOT_DIR)
    await page.screenshot({
      path: path.join(process.env.WMI_SCREENSHOT_DIR, "image-updates.png"),
      fullPage: true,
    });

  // The dashboard and Procedures.
  await navigation().getByRole("button", { name: "Overview" }).click();
  await expect(
    page.getByRole("region", { name: "Workspace status" }),
  ).toContainText("1 container on older images");
  await navigation().getByRole("button", { name: "Procedures" }).click();
  await page.getByRole("button", { name: "Create Procedure" }).click();
  await page
    .locator("dialog")
    .getByLabel(fieldLabel("Action 1.1"))
    .selectOption("image.updates");
  await expect(page.locator("dialog")).toContainText("production");
  await page
    .locator("dialog")
    .getByRole("button", { name: "Close dialog" })
    .click();

  // Viewers see the status but change nothing.
  const viewerContext = await browser.newContext({
    viewport: { width: 390, height: 844 },
  });
  const viewer = await viewerContext.newPage();
  viewer.on("pageerror", (e) => errors.push(e.message));
  await viewer.goto(base);
  await viewer.getByLabel(fieldLabel("Username")).fill("updates-viewer");
  await viewer
    .getByLabel(fieldLabel("Password"))
    .fill("browser-updates-viewer-2026");
  await viewer.getByRole("button", { name: "Sign In", exact: true }).click();
  await viewer.getByRole("button", { name: "Open navigation" }).click();
  await navigation(viewer)
    .getByRole("button", { name: "Image updates" })
    .click();
  await expect(viewer.getByRole("table", { name: "Images" })).toContainText(
    "Update available",
  );
  await expect(viewer.getByRole("button", { name: "Check now" })).toHaveCount(
    0,
  );
  await expect(viewer.getByRole("checkbox", { name: "web" })).toBeDisabled();
  assert.equal(
    (await request("/image-updates/check", "POST", {}, viewerContext)).status,
    403,
  );
  assert.ok(
    await viewer.evaluate(
      () => document.documentElement.scrollWidth <= innerWidth + 1,
    ),
  );
  if (process.env.WMI_SCREENSHOT_DIR)
    await viewer.screenshot({
      path: path.join(
        process.env.WMI_SCREENSHOT_DIR,
        "image-updates-mobile.png",
      ),
      fullPage: true,
    });
  await viewerContext.close();
  assert.deepEqual(errors, []);
  console.log(
    "Image update browser checks passed: default schedule, notification webhook, check now with an update and a current image, the webhook notified once, automatic updates for a container and a stack with an excluded service, update now and activity, the dashboard card, the Procedure action, viewer limits and the mobile layout.",
  );
} finally {
  await browser.close();
  registry.close();
  engine.close();
  receiver.close();
  server?.kill();
}
