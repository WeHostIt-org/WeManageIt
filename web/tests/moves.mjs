import { chromium, expect } from "@playwright/test";
import { spawn } from "node:child_process";
import assert from "node:assert/strict";
import { fieldLabel } from "./support.mjs";

// Moving a container between servers from the Containers page. The move
// itself is covered by Go tests with two Docker engines; engine answers
// here are fixtures.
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
async function request(route, method = "GET", data) {
  const r = await context.request.fetch(base + "/api" + route, {
    method,
    data,
    headers: { "X-WMI-Request": "1" },
  });
  return { status: r.status(), body: await r.json().catch(() => null) };
}
try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel(fieldLabel("Username")).fill("move-admin");
  await page
    .getByLabel(fieldLabel("Password"))
    .fill("browser-move-password-2026");
  await page.getByRole("button", { name: "Create workspace" }).first().click();
  await page
    .getByRole("heading", { name: "Operations Overview", exact: true })
    .waitFor();
  const a = (
    await request("/environments", "POST", {
      name: "server-a",
      endpoint: "unix:///var/run/docker.sock",
      tags: [],
    })
  ).body;
  // Only the standard socket can be a local environment, so the second
  // server is a fixture in the environment list.
  const b = { id: "22222222-3333-4444-8555-666666666666", name: "server-b" };
  await page.route(/\/api\/environments$/, async (route) => {
    if (route.request().method() !== "GET") return route.fallback();
    const res = await route.fetch();
    const list = await res.json();
    list.push({
      id: b.id,
      name: "server-b",
      endpoint: "https://server-b:2376",
      tags: [],
      hasTLS: true,
      kind: "docker",
    });
    route.fulfill({ response: res, json: list });
  });
  await page.reload();

  let blocked = true;
  const plans = [];
  let moved = null;
  await page.route(
    /\/api\/environments\/[^/]+\/(containers\/page|health)(\?.*)?$/,
    (route) => {
      const url = new URL(route.request().url());
      const json = (body) =>
        route.fulfill({
          contentType: "application/json",
          body: JSON.stringify(body),
        });
      if (url.pathname.endsWith("/health"))
        return json({
          name: "x",
          version: "28",
          os: "Linux",
          cpus: 2,
          memory: 4e9,
          containers: 2,
          running: 2,
        });
      return json({
        items: [
          {
            Id: "a".repeat(64),
            Names: ["/api"],
            Image: "ghcr.io/team/api:1",
            State: "running",
            Status: "Up 1 hour",
            Ports: [],
            Labels: {},
            Created: 1760000000,
          },
          {
            Id: "b".repeat(64),
            Names: ["/shop-web-1"],
            Image: "nginx:1",
            State: "running",
            Status: "Up",
            Ports: [],
            Labels: { "com.docker.compose.project": "shop" },
            Created: 1760000000,
          },
        ],
        total: 2,
        offset: 0,
        limit: 50,
        states: { running: 2 },
      });
    },
  );
  await page.route(/\/api\/moves\/plan$/, (route) => {
    const body = JSON.parse(route.request().postData());
    plans.push(body);
    route.fulfill({
      contentType: "application/json",
      body: JSON.stringify({
        kind: "container",
        name: "api",
        deployed: true,
        source: { id: a.id, name: "server-a" },
        destination: { id: b.id, name: "server-b" },
        containers: [
          { name: "api", image: "ghcr.io/team/api:1", state: "running" },
        ],
        volumes: [
          { name: "api-data", driver: "local", target: "/data", copy: true },
          {
            name: "media",
            driver: "local",
            target: "/media",
            copy: false,
            reason: "shared nfs storage",
          },
        ],
        binds: [{ source: "/srv/api/uploads", target: "/uploads", copy: true }],
        networks: [{ name: "backend", action: "create" }],
        ports: ["8080/tcp"],
        warnings: [
          "The registry GHCR is limited to server-a; add server-b to it so images can be pulled",
        ],
        blockers: blocked
          ? ["Port 8080/tcp is already used by legacy on server-b"]
          : [],
      }),
    });
  });
  await page.route(/\/api\/moves$/, (route) => {
    moved = JSON.parse(route.request().postData());
    route.fulfill({
      status: 202,
      contentType: "application/json",
      body: JSON.stringify({
        id: "11111111-2222-4333-8444-777777777777",
        state: "pending",
        kind: "workload.move",
        label: "Move api",
        output: "",
      }),
    });
  });
  await page.getByRole("button", { name: /Workspace area:/ }).click();
  await page.getByRole("button", { name: /^Infrastructure/ }).click();
  await page
    .getByRole("navigation", { name: "Main navigation", exact: true })
    .getByRole("button", { name: "Containers", exact: true })
    .click();
  await page.getByLabel("Environment").selectOption(a.id);
  // Compose containers move with their stack, so only standalone ones offer it.
  await page
    .getByRole("button", { name: "More actions for shop-web-1" })
    .click();
  await expect(
    page.getByRole("menuitem", { name: "Move to another Server" }),
  ).toHaveCount(0);
  await page.keyboard.press("Escape");
  await page.getByRole("button", { name: "More actions for api" }).click();
  await page.getByRole("menuitem", { name: "Move to another Server" }).click();
  const dialog = page.getByRole("dialog");
  await expect(dialog.getByLabel("Move to")).toHaveValue(b.id);
  const planned = dialog.getByLabel("Move plan");
  await expect(planned).toContainText(
    "Port 8080/tcp is already used by legacy",
  );
  await expect(
    dialog.getByRole("button", { name: "Move", exact: true }),
  ).toBeDisabled();
  assert.deepEqual(plans[0], {
    kind: "container",
    environmentId: a.id,
    container: "api",
    destination: b.id,
  });
  await expect(planned).toContainText("api-data");
  await expect(planned).toContainText("Not copied");
  await expect(planned).toContainText("shared nfs storage");
  await expect(planned).toContainText("/srv/api/uploads");
  await expect(planned).toContainText("backend");
  await expect(planned).toContainText("Created on the destination");
  await expect(planned).toContainText("8080/tcp");
  await expect(planned).toContainText("The registry GHCR is limited");
  // Clearing the conflict and checking again enables the move.
  blocked = false;
  await dialog.getByRole("button", { name: "Cancel" }).click();
  await page.getByRole("button", { name: "More actions for api" }).click();
  await page.getByRole("menuitem", { name: "Move to another Server" }).click();
  await expect(
    page.getByRole("dialog").getByRole("button", { name: "Move", exact: true }),
  ).toBeEnabled();
  await page
    .getByRole("dialog")
    .getByLabel(/Remove the containers from server-a/)
    .uncheck();
  await page
    .getByRole("dialog")
    .getByRole("button", { name: "Move", exact: true })
    .click();
  await expect
    .poll(() => moved)
    .toEqual({
      kind: "container",
      environmentId: a.id,
      container: "api",
      destination: b.id,
      removeSource: false,
    });
  await expect(page.getByRole("dialog")).toContainText("Execution Progress");
  assert.deepEqual(errors, []);
  console.log(
    "Move browser checks passed: standalone-only move action, plan with data, networks, ports, warnings and blockers, disabled move while blocked, keep-source option and queued move.",
  );
} finally {
  await browser.close();
  server?.kill();
}
