// Pull Images in the browser, against a real Core and PostgreSQL with a fake
// Docker engine over mutual TLS. The queue is paused, so Core queues the
// pull for real while the browser is shown its execution's progress and
// result (a real pull needs Compose and an engine that pulls).
import { chromium, expect } from "@playwright/test";
import { spawn } from "node:child_process";
import assert from "node:assert/strict";
import path from "node:path";
import fs from "node:fs";
import https from "node:https";
import { fieldLabel } from "./support.mjs";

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
const shots = process.env.WMI_SCREENSHOT_DIR;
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
async function api(route, method = "GET", data) {
  const r = await context.request.fetch(base + "/api" + route, {
    method,
    data,
    headers: { "X-WMI-Request": "1" },
  });
  assert.ok(r.ok(), `${method} ${route}: ${r.status()} ${await r.text()}`);
  return r.json();
}
async function go(name) {
  const button = page
    .getByRole("navigation", { name: "Main navigation", exact: true })
    .getByRole("button", { name: new RegExp("^" + name + "( \\d+)?$") });
  if (!(await button.isVisible())) {
    await page.getByRole("button", { name: /Workspace area:/ }).click();
    await page
      .getByRole("navigation", { name: "Workspace areas" })
      .getByRole("button", { name: /^Infrastructure/ })
      .click();
  }
  await button.click();
}
const certificate = fs.readFileSync(process.env.WMI_FIXTURE_CERT, "utf8"),
  key = fs.readFileSync(process.env.WMI_FIXTURE_KEY, "utf8");
const containers = ["web", "db"].map((service, i) => ({
  Id: String(i + 1).repeat(64),
  Names: [`/shop-${service}-1`],
  Image: service === "web" ? "nginx:latest" : "postgres:16",
  ImageID: "sha256:" + String(i + 1).repeat(64),
  State: "running",
  Status: "Up 2 hours",
  Labels: {
    "com.docker.compose.project": "shop",
    "com.docker.compose.service": service,
  },
}));
const engine = https.createServer({ key, cert: certificate }, (req, res) => {
  res.setHeader("Content-Type", "application/json");
  const route = req.url.split("?")[0];
  if (route === "/version") res.end(JSON.stringify({ ApiVersion: "1.47" }));
  else if (route.endsWith("/info"))
    res.end(JSON.stringify({ Name: "Pull fixture", ServerVersion: "27.1" }));
  else if (route.endsWith("/containers/json"))
    res.end(JSON.stringify(containers.map((c) => ({ ...c, Ports: [] }))));
  else {
    res.writeHead(404);
    res.end("{}");
  }
});
await new Promise((resolve) => engine.listen(0, "127.0.0.1", resolve));
try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel(fieldLabel("Username")).fill("pull-admin");
  await page
    .getByLabel(fieldLabel("Password"))
    .fill("browser-pull-password-2026");
  await page.getByRole("button", { name: "Create workspace" }).first().click();
  await page.getByRole("heading", { name: "Operations overview" }).waitFor();
  await api("/jobs/settings", "PUT", {
    concurrency: 2,
    timeoutMinutes: 5,
    paused: true,
  });
  const environment = await api("/environments", "POST", {
    name: "Shop Server",
    endpoint: `https://127.0.0.1:${engine.address().port}`,
    tags: [],
    tls: { ca: certificate, certificate, key },
  });
  const saved = await api("/stacks", "POST", {
    environmentId: environment.id,
    name: "shop",
    definition:
      "services:\n  web:\n    image: nginx:latest\n  db:\n    image: postgres:16\n",
  });
  await page.reload();
  await go("Compose Stacks");
  await page.getByRole("button", { name: /^shop/ }).first().click();
  await expect(
    page.locator(".stack-services").getByText("web", { exact: true }),
  ).toBeVisible();

  // The execution the browser follows: running with progress, then done.
  let jobId = "";
  let reads = 0;
  const output = " web Pulling \n db Pulling \n";
  await page.route(/\/api\/jobs\/[0-9a-f-]{36}$/, async (route) => {
    const id = route.request().url().split("/").pop();
    if (id !== jobId) return route.continue();
    reads++;
    const running = reads < 3;
    const images = running
      ? [
          { service: "db", image: "postgres:16", state: "pulling" },
          { service: "web", image: "nginx:latest", state: "pulled" },
        ]
      : [
          { service: "db", image: "postgres:16", state: "current" },
          { service: "web", image: "nginx:latest", state: "updated" },
        ];
    await route.fulfill({
      json: {
        id,
        sequence: 1,
        kind: "compose.pull",
        resource: "compose:shop",
        label: "shop · Shop Server",
        actor: "pull-admin",
        state: running ? "running" : "succeeded",
        cancelRequested: false,
        interrupted: false,
        createdAt: new Date().toISOString(),
        startedAt: new Date().toISOString(),
        finishedAt: running ? null : new Date().toISOString(),
        output:
          output +
          `WMI_PROGRESS {"percent":50}\n` +
          (running ? "" : "web: pulled a newer nginx:latest (d1 → d2).\n"),
        progress: {
          percent: running ? 50 : 100,
          message: running ? "1 of 2 images done" : "Pull finished",
          data: { images },
          events: 2,
        },
      },
    });
  });
  await page.route(/\/api\/stacks\/[0-9a-f-]+\/pull\?job=/, (route) =>
    route.fulfill({
      json: {
        jobId,
        stackId: saved.id,
        pulledAt: new Date().toISOString(),
        services: [
          {
            service: "db",
            image: "postgres:16",
            running: { id: "sha256:pg", digest: "sha256:" + "p".repeat(64) },
            before: { id: "sha256:pg", digest: "sha256:" + "p".repeat(64) },
            after: { id: "sha256:pg", digest: "sha256:" + "p".repeat(64) },
            state: "current",
            recreate: false,
          },
          {
            service: "web",
            image: "nginx:latest",
            running: { id: "sha256:old", digest: "sha256:" + "a".repeat(64) },
            before: { id: "sha256:old", digest: "sha256:" + "a".repeat(64) },
            after: { id: "sha256:new", digest: "sha256:" + "b".repeat(64) },
            state: "updated",
            recreate: true,
          },
        ],
      },
    }),
  );

  // Pull Images for one service, from its card.
  await page
    .getByRole("button", { name: "More actions for web", exact: true })
    .click();
  await page.getByRole("menuitem", { name: "Pull Image" }).click();
  const dialog = page.getByRole("dialog", { name: "Pull Images For shop" });
  await expect(dialog.getByLabel(fieldLabel("web"))).toBeChecked();
  await expect(dialog.getByLabel(fieldLabel("db"))).not.toBeChecked();
  await dialog.getByLabel(fieldLabel("db")).check();
  if (shots)
    await page.screenshot({ path: path.join(shots, "pull-choose.png") });
  const queued = page.waitForResponse(
    (r) =>
      r.url().endsWith(`/stacks/${saved.id}/pull`) &&
      r.request().method() === "POST",
  );
  await dialog
    .getByRole("button", { name: "Pull Images", exact: true })
    .click();
  const response = await queued;
  assert.equal(response.status(), 202);
  assert.deepEqual(JSON.parse(response.request().postData()).services, []);
  jobId = (await response.json()).id;
  const job = await api("/jobs/" + jobId);
  assert.equal(job.kind, "compose.pull");
  // Live progress for each image.
  await expect(dialog.getByRole("list", { name: "Images" })).toContainText(
    "Pulling",
  );
  if (shots)
    await page.screenshot({ path: path.join(shots, "pull-progress.png") });
  // The result: before and after digests, and Recreate for web only.
  await expect(dialog.getByRole("status")).toHaveText(
    "1 newer image was pulled. 1 service runs an older image until recreated.",
  );
  await expect(
    dialog.getByRole("row", { name: /web nginx:latest/ }),
  ).toContainText("aaaaaaaaaaaa");
  await expect(
    dialog.getByRole("row", { name: /web nginx:latest/ }),
  ).toContainText("bbbbbbbbbbbb");
  await expect(
    dialog.getByRole("button", { name: "Recreate db", exact: true }),
  ).toHaveCount(0);
  if (shots)
    await page.screenshot({ path: path.join(shots, "pull-result.png") });
  // The paused pull holds the project; cancel it so a deploy can queue.
  await api("/jobs/" + jobId + "/cancel", "POST");
  const recreate = page.waitForResponse(
    (r) =>
      r.url().endsWith(`/stacks/${saved.id}/deploy`) &&
      r.request().method() === "POST",
  );
  await dialog
    .getByRole("button", { name: "Recreate web", exact: true })
    .first()
    .click();
  const recreated = await recreate;
  assert.equal(recreated.status(), 202);
  const body = JSON.parse(recreated.request().postData());
  assert.deepEqual(
    { services: body.services, local: body.local, pull: body.pull },
    { services: ["web"], local: true, pull: undefined },
  );
  await expect(dialog).toHaveCount(0);
  await page.getByRole("button", { name: "Close dialog", exact: true }).click();
  assert.equal(
    (await api("/jobs/" + (await recreated.json()).id)).kind,
    "compose.deploy",
  );

  // Deploy explains that it checks registries and pulls newer images.
  await page.getByRole("button", { name: "Deploy", exact: true }).click();
  const confirm = page.getByRole("dialog", { name: /Run Compose deploy/ });
  await expect(
    confirm.getByText(/asks each image's registry for its latest version/),
  ).toBeVisible();
  if (shots)
    await page.screenshot({ path: path.join(shots, "deploy-pull.png") });
  await confirm.getByRole("button", { name: "Cancel", exact: true }).click();

  // Narrow screens: no horizontal page scroll with the dialog open.
  await page.setViewportSize({ width: 390, height: 844 });
  await page.getByRole("button", { name: "Pull Images", exact: true }).click();
  await expect(
    page.getByRole("dialog", { name: "Pull Images For shop" }),
  ).toBeVisible();
  assert.ok(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= innerWidth + 1,
    ),
  );
  if (shots)
    await page.screenshot({ path: path.join(shots, "pull-mobile.png") });
  const audit = JSON.stringify(await api("/audit?limit=50"));
  assert.ok(audit.includes("stack.pull"), "pull audited");
  assert.deepEqual(errors, []);
  console.log(
    "Pull Images browser checks passed: per-service and whole-Stack choice, queued compose.pull, live per-image progress, before/after digests, Recreate of changed services only, Deploy explains its registry check, mobile.",
  );
} catch (error) {
  console.error("Browser page errors:", errors);
  if (shots)
    await page.screenshot({
      path: path.join(shots, "pull-failure.png"),
      fullPage: true,
    });
  throw error;
} finally {
  await browser.close();
  server?.kill();
  await new Promise((resolve) => engine.close(resolve));
}
