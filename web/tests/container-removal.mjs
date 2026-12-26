import { chromium, expect } from "@playwright/test";
import { spawn } from "node:child_process";
import assert from "node:assert/strict";
import fs from "node:fs";
import https from "node:https";
import path from "node:path";
import { control, fieldLabel, createWorkspace } from "./support.mjs";

// Removing standalone containers: the disabled Remove that points to
// Settings, the confirmation (Server, volumes, Stop and Remove with the name
// typed), Stack containers that cannot be removed, bulk removal with a
// result per container, and the container page after removal. Use a fresh
// workspace; WMI_FIXTURE_CERT/KEY serve the Docker engine fixture.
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

const anonymous = "f".repeat(64);
const containers = {};
function add(n, name, running, labels = {}, mounts = []) {
  const id = String(n).repeat(64);
  containers[id] = { id, name, running, labels, mounts };
}
add(1, "old-tool", false);
add(2, "scratch", true, {}, [
  { Type: "volume", Name: "scratch-data", Destination: "/data", RW: true },
  { Type: "volume", Name: anonymous, Destination: "/cache", RW: true },
]);
add(3, "blog-web-1", true, {
  "com.docker.compose.project": "blog",
  "com.docker.compose.service": "web",
});
add(4, "batch-a", false);
add(5, "batch-b", true);
add(6, "keeper", false);
const requests = [];
const find = (ref) =>
  Object.values(containers).find((c) => c.id === ref || c.name === ref);
const engine = https.createServer({ key, cert: certificate }, (req, res) => {
  req.resume();
  req.on("end", () => {
    res.setHeader("Content-Type", "application/json");
    const url = new URL(req.url, "https://e");
    const route = url.pathname.replace(/^\/v1\.\d+/, "");
    const send = (status, value) => {
      res.writeHead(status);
      res.end(value === undefined ? "" : JSON.stringify(value));
    };
    requests.push(`${req.method} ${route}${url.search}`);
    if (route === "/version") return send(200, { ApiVersion: "1.47" });
    // Without it the Server counts as unreachable, and its actions are off.
    if (route === "/info")
      return send(200, {
        Name: "edge",
        ServerVersion: "27.1",
        OperatingSystem: "Linux fixture",
        NCPU: 2,
        MemTotal: 4294967296,
        Containers: Object.keys(containers).length,
        ContainersRunning: Object.values(containers).filter((c) => c.running)
          .length,
      });
    if (route === "/containers/json")
      return send(
        200,
        Object.values(containers).map((c) => ({
          Id: c.id,
          Names: ["/" + c.name],
          Image: "nginx:alpine",
          State: c.running ? "running" : "exited",
          Status: c.running ? "Up 2 hours" : "Exited (0)",
          Ports: [],
          Labels: c.labels,
          Created: 1767225600,
        })),
      );
    const [, kind, ref, action] = route.split("/");
    const c = kind === "containers" ? find(ref) : undefined;
    if (!c) return send(404, { message: "No such container: " + ref });
    if (req.method === "DELETE") {
      if (c.running && url.searchParams.get("force") !== "true")
        return send(409, { message: "container is running" });
      delete containers[c.id];
      return send(204);
    }
    if (action === "json")
      return send(200, {
        Id: c.id,
        Name: "/" + c.name,
        Created: "2026-01-01T00:00:00Z",
        Image: "sha256:" + "e".repeat(64),
        Config: { Image: "nginx:alpine", Labels: c.labels, StopTimeout: 3 },
        HostConfig: { RestartPolicy: { Name: "no" } },
        Mounts: c.mounts,
        State: {
          Running: c.running,
          Status: c.running ? "running" : "exited",
          StartedAt: "2026-01-01T00:00:00Z",
          FinishedAt: "0001-01-01T00:00:00Z",
        },
        NetworkSettings: { Networks: {} },
      });
    if (action === "kill") {
      c.running = false;
      return send(204);
    }
    send(404, { message: "not found" });
  });
});
await new Promise((resolve) => engine.listen(0, "127.0.0.1", resolve));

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
// go opens a page by its link, wherever its area keeps it in the menu.
async function go(p, name) {
  await p.goto(base + "/#" + encodeURIComponent(name));
  await expect(navigation(p)).toBeVisible();
}
const shot = (name) =>
  process.env.WMI_SCREENSHOT_DIR
    ? page.screenshot({
        path: path.join(process.env.WMI_SCREENSHOT_DIR, name),
        fullPage: true,
      })
    : undefined;
try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel(fieldLabel("Username")).fill("removal-admin");
  await page
    .getByLabel(fieldLabel("Password"))
    .fill("browser-removal-password-2026");
  await createWorkspace(page);
  const env = JSON.parse(
    (
      await request("/environments", "POST", {
        name: "edge",
        endpoint: `https://127.0.0.1:${engine.address().port}`,
        tags: [],
        tls: { ca: certificate, certificate, key },
      })
    ).text,
  );
  for (const [route, body] of [
    [
      "/stacks",
      {
        name: "blog",
        environmentId: env.id,
        definition: "services:\n  web:\n    image: nginx:alpine\n",
      },
    ],
    [
      "/users",
      {
        username: "removal-operator",
        password: "browser-removal-operator-2026",
        role: "operator",
      },
    ],
  ])
    assert.ok([200, 201].includes((await request(route, "POST", body)).status));
  await page.reload();
  await go(page, "Containers");
  const table = page.locator("table").first();
  const row = (name) =>
    table
      .getByRole("row")
      .filter({ has: page.getByText(name, { exact: true }) });
  await expect(row("old-tool")).toBeVisible();

  // Off in Settings: Remove is there but disabled, and links to the switch.
  await page.getByRole("button", { name: "More actions for old-tool" }).click();
  const menu = page.locator(".action-menu-list");
  await expect(menu.getByRole("menuitem", { name: "Remove" })).toBeDisabled();
  await shot("container-removal-off.png");
  await menu
    .getByRole("menuitem", {
      name: "Turn on container removal in Settings → Workspace",
    })
    .click();
  const toggle = page.getByLabel(
    control("Allow administrators to remove containers"),
  );
  // The link brings its Settings card into view and focuses the card.
  await expect(toggle).toBeInViewport();
  await toggle.check();
  await page.getByRole("button", { name: "Save Settings" }).click();
  await expect(page.getByText("Saved.", { exact: true })).toBeVisible();
  await page.reload();
  await go(page, "Containers");

  // A Stack's container cannot be removed or selected, and says why.
  await page
    .getByRole("button", { name: "More actions for blog-web-1" })
    .click();
  await expect(menu.getByRole("menuitem", { name: "Remove" })).toBeDisabled();
  await expect(menu).toContainText(
    "Managed by Stack blog; remove it from the Stack",
  );
  await page.keyboard.press("Escape");
  await expect(page.getByLabel("Select blog-web-1")).toBeDisabled();

  // A running container: Stop and Remove needs its name typed; the named
  // volume is kept and the anonymous one goes when asked.
  await page.getByRole("button", { name: "More actions for scratch" }).click();
  await menu.getByRole("menuitem", { name: "Remove" }).click();
  const dialog = page.locator("dialog", {
    hasText: "Remove Container “scratch”?",
  });
  await expect(dialog).toContainText("nginx:alpine");
  await expect(dialog).toContainText("edge");
  await expect(dialog).toContainText("waits up to 3 seconds");
  await expect(dialog).toContainText("scratch-data");
  await expect(dialog).toContainText("named, kept");
  const stopRemove = dialog.getByRole("button", { name: "Stop and Remove" });
  await expect(stopRemove).toBeDisabled();
  await dialog.getByLabel("Also remove anonymous volumes (1)").check();
  await dialog.getByLabel("Type scratch to confirm").fill("scratch");
  await shot("container-removal-dialog.png");
  await stopRemove.click();
  await expect(dialog).toHaveCount(0);
  await expect(row("scratch")).toHaveCount(0);
  assert.ok(
    requests.some((r) =>
      r.startsWith(`DELETE /containers/${"2".repeat(64)}?force=true&v=true`),
    ),
  );
  assert.ok(requests.some((r) => r.includes("/kill?signal=SIGTERM")));

  // Bulk: one stopped and one running container, the running one skipped
  // unless asked to stop it.
  await page.getByLabel("Select batch-a").check();
  await page.getByLabel("Select batch-b").check();
  await page.getByRole("button", { name: "Remove Selected" }).click();
  const bulk = page.locator("dialog", { hasText: "Remove 2 Containers?" });
  await bulk.getByRole("button", { name: "Remove Containers" }).click();
  const results = bulk.getByRole("list", { name: "Results" });
  await expect(results).toContainText("batch-a · Removed");
  await expect(results).toContainText("batch-b · Running; skipped");
  await bulk.getByRole("button", { name: "Close", exact: true }).click();
  await expect(row("batch-a")).toHaveCount(0);
  await page.getByLabel("Select batch-b").check();
  await page.getByRole("button", { name: "Remove Selected" }).click();
  // One container is named in the title, however it was chosen.
  const again = page.locator("dialog", {
    hasText: "Remove Container “batch-b”?",
  });
  await again.getByLabel(/Stop the 1 running container first/).check();
  await expect(
    again.getByRole("button", { name: "Stop and Remove" }),
  ).toBeDisabled();
  await again.getByLabel(/to confirm/).fill("1");
  await again.getByRole("button", { name: "Stop and Remove" }).click();
  await expect(again.getByRole("list", { name: "Results" })).toContainText(
    "batch-b · Removed",
  );
  await again.getByRole("button", { name: "Close", exact: true }).click();
  await expect(row("batch-b")).toHaveCount(0);

  // The container's page shows Removed and leads back to the Server.
  await row("keeper")
    .getByRole("button", { name: "keeper", exact: true })
    .click();
  await page.getByRole("button", { name: "More actions for keeper" }).click();
  await menu.getByRole("menuitem", { name: "Remove" }).click();
  await page
    .locator("dialog", { hasText: "Remove Container “keeper”?" })
    .getByRole("button", { name: "Remove Container" })
    .click();
  await expect(page.getByText("Removed", { exact: true })).toBeVisible();
  await shot("container-removal-removed.png");
  await page.getByRole("button", { name: "Back to edge Containers" }).click();
  await expect(
    page.getByText("old-tool", { exact: true }).first(),
  ).toBeVisible();
  await shot("container-removal-back.png");
  await expect(page.locator(".scoped-module table")).not.toContainText(
    "keeper",
  );

  // Removed elsewhere: the list updates without a reload.
  await go(page, "Containers");
  await expect(row("old-tool")).toBeVisible();
  assert.equal(
    (
      await request(
        `/environments/${env.id}/containers/${"1".repeat(64)}/remove`,
        "POST",
      )
    ).status,
    200,
  );
  await expect(row("old-tool")).toHaveCount(0, { timeout: 10000 });

  // Operators see no Remove and no selection.
  const operatorContext = await browser.newContext();
  const operator = await operatorContext.newPage();
  operator.on("pageerror", (e) => errors.push(e.message));
  await operator.goto(base);
  await operator.getByLabel(fieldLabel("Username")).fill("removal-operator");
  await operator
    .getByLabel(fieldLabel("Password"))
    .fill("browser-removal-operator-2026");
  await operator.getByRole("button", { name: "Sign in" }).click();
  await go(operator, "Containers");
  await operator
    .getByRole("button", { name: "More actions for blog-web-1" })
    .click();
  await expect(
    operator
      .locator(".action-menu-list")
      .getByRole("menuitem", { name: "Remove" }),
  ).toHaveCount(0);
  await expect(operator.getByLabel("Select blog-web-1")).toHaveCount(0);
  assert.equal(
    (
      await request(
        `/environments/${env.id}/containers/${"3".repeat(64)}/remove`,
        "POST",
        undefined,
        operatorContext,
      )
    ).status,
    403,
  );
  assert.deepEqual(errors, []);
  console.log("Container removal browser test passed");
} finally {
  await browser.close();
  engine.close();
  server?.kill();
}
