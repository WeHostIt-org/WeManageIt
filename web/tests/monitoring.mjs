import { chromium, expect } from "@playwright/test";
import { spawn } from "node:child_process";
import assert from "node:assert/strict";
import path from "node:path";
import { fieldLabel, openPage } from "./support.mjs";

// Use a fresh dedicated database/workspace. Optional executable mode starts the server itself.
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
    server.on("error", (error) => {
      clearTimeout(timeout);
      reject(error);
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
// The app follows the system colour scheme; the chart checks use the dark one.
const context = await browser.newContext({
  viewport: { width: 1440, height: 1100 },
  colorScheme: "dark",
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
  return { status: r.status(), body: await r.json() };
}
const navigation = (p = page) =>
  p.getByRole("navigation", { name: "Main navigation", exact: true });

// Agent-backed metrics are UI fixtures; collection, alerting, history and
// pruning are covered by the PostgreSQL Go tests.
const now = Date.now();
const defaults = {
  cpuWarning: 80,
  cpuCritical: 95,
  memoryWarning: 85,
  memoryCritical: 95,
  diskWarning: 80,
  diskCritical: 90,
};
const servers = [
  {
    environmentId: "11111111-1111-4111-8111-111111111111",
    name: "edge-toronto-01",
    tags: [],
    supported: true,
    latest: {
      at: new Date(now - 30000).toISOString(),
      cpu: 97.5,
      memoryUsed: 30064771072,
      memoryTotal: 34359738368,
      diskUsed: 400e9,
      diskTotal: 1000e9,
      disks: [
        {
          mount: "/",
          device: "/dev/nvme0n1p2",
          fsType: "ext4",
          total: 1000e9,
          used: 400e9,
        },
      ],
    },
    lastAttempt: new Date(now - 30000).toISOString(),
    lastError: "",
    thresholds: defaults,
    alerts: [
      {
        id: 7,
        environmentId: "11111111-1111-4111-8111-111111111111",
        environment: "edge-toronto-01",
        resource: "cpu",
        level: "critical",
        value: 97.5,
        threshold: 95,
        startedAt: new Date(now - 600000).toISOString(),
        resolvedAt: null,
      },
      {
        id: 8,
        environmentId: "11111111-1111-4111-8111-111111111111",
        environment: "edge-toronto-01",
        resource: "memory",
        level: "warning",
        value: 87.5,
        threshold: 85,
        startedAt: new Date(now - 300000).toISOString(),
        resolvedAt: null,
      },
    ],
  },
  {
    environmentId: "22222222-2222-4222-8222-222222222222",
    name: "storage-montreal",
    tags: [],
    supported: true,
    latest: {
      at: new Date(now - 30000).toISOString(),
      cpu: 12.25,
      memoryUsed: 8589934592,
      memoryTotal: 68719476736,
      diskUsed: 7e12,
      diskTotal: 16e12,
      disks: [
        {
          mount: "/",
          device: "/dev/sda2",
          fsType: "ext4",
          total: 1e12,
          used: 0.5e12,
        },
        {
          mount: "/tank",
          device: "tank/data",
          fsType: "zfs",
          total: 15e12,
          used: 6.5e12,
        },
      ],
    },
    lastAttempt: new Date(now - 30000).toISOString(),
    lastError: "",
    thresholds: { ...defaults, diskWarning: 70 },
    alerts: [],
  },
  {
    environmentId: "33333333-3333-4333-8333-333333333333",
    name: "build-runner",
    tags: [],
    supported: true,
    latest: null,
    lastAttempt: new Date(now - 30000).toISOString(),
    lastError: "Upgrade this server's agent to collect metrics",
    thresholds: defaults,
    alerts: [],
  },
  {
    environmentId: "44444444-4444-4444-8444-444444444444",
    name: "Local socket",
    tags: [],
    supported: false,
    latest: null,
    lastAttempt: null,
    lastError: "",
    thresholds: defaults,
    alerts: [],
  },
];
function series(id, offset, gap) {
  const points = [];
  for (let i = 287; i >= 0; i--) {
    if (gap && i > 100 && i < 120) continue;
    const at = Math.floor((now - i * 300000) / 300000) * 300000;
    const wave = Math.sin(i / 18 + offset);
    points.push({
      at: new Date(at).toISOString(),
      cpu: Math.max(1, Math.min(99, 40 + offset * 12 + wave * 25)),
      memory: 30 + offset * 20 + wave * 5,
      disk: 40 + offset * 4,
    });
  }
  return { environmentId: id, points };
}
const historyRequests = [];
const thresholdRequests = [];
await page.route(/\/api\/monitoring(\/.*)?(\?.*)?$/, async (route) => {
  const url = new URL(route.request().url());
  const json = (body, status = 200) =>
    route.fulfill({
      status,
      contentType: "application/json",
      body: JSON.stringify(body),
    });
  if (url.pathname === "/api/monitoring") return json(servers);
  if (url.pathname === "/api/monitoring/history") {
    historyRequests.push(url.searchParams.get("range"));
    return json({
      range: url.searchParams.get("range"),
      bucketSeconds: 300,
      series: [
        series(servers[0].environmentId, 2, false),
        series(servers[1].environmentId, 0, true),
      ],
    });
  }
  if (url.pathname.endsWith("/thresholds")) {
    const body = JSON.parse(route.request().postData());
    thresholdRequests.push(body);
    servers[1].thresholds = body;
    return json(body);
  }
  return route.fallback(); // Settings use the real server.
});
try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page
    .getByLabel(fieldLabel("Username"))
    .fill("monitoring-browser-admin");
  await page
    .getByLabel(fieldLabel("Password"))
    .fill("browser-monitoring-password-2026");
  await page.getByRole("button", { name: "Create workspace" }).first().click();
  await page.getByRole("heading", { name: "Operations overview" }).waitFor();
  const viewerUser = await request("/users", "POST", {
    username: "monitoring-browser-viewer",
    password: "browser-monitoring-viewer-2026",
    role: "viewer",
  });
  assert.equal(viewerUser.status, 201);
  await openPage(page, "Monitoring");

  // Alerts, charts, legend and direct labels.
  const alerts = page.getByRole("region", { name: "Active alerts" });
  await expect(alerts.getByText("Critical")).toBeVisible();
  await expect(alerts).toContainText(
    "edge-toronto-01 cpu at 98% (threshold 95%)",
  );
  await expect(alerts).toContainText("memory at 88% (threshold 85%)");
  for (const title of ["CPU", "Memory", "Disk"]) {
    const chart = page.getByRole("region", { name: title + " usage" });
    await expect(
      chart
        .getByRole("list", { name: title + " legend" })
        .getByRole("listitem"),
    ).toHaveText(["edge-toronto-01", "storage-montreal", "build-runner"]);
    await expect(chart.locator("path.series")).toHaveCount(3);
    await expect(chart.locator("text.direct-label")).toHaveText([
      "edge-toron…",
      "storage-mo…",
    ]);
  }
  const cpu = page.getByRole("region", { name: "CPU usage" });
  // The gap in storage-montreal's history breaks its line instead of bridging it.
  assert.equal(
    (
      (await cpu.locator("path.series").nth(1).getAttribute("d")).match(/M/g) ||
      []
    ).length,
    2,
  );
  assert.equal(
    await cpu.locator("path.series").nth(0).getAttribute("stroke"),
    // The first slot of the dark palette: the context asks for dark.
    "#3987e5",
  );
  const box = await cpu.locator("svg[role=img]").boundingBox();
  await page.mouse.move(box.x + box.width * 0.3, box.y + box.height / 2);
  const tooltip = cpu.getByRole("status");
  await expect(tooltip).toBeVisible();
  await expect(tooltip.locator("div")).toHaveCount(2);
  await expect(tooltip).toContainText("edge-toronto-01");
  await expect(tooltip).toContainText("storage-montreal");
  await expect(cpu.locator("line.crosshair")).toHaveCount(1);
  await page.mouse.move(0, 0);
  await expect(tooltip).toHaveCount(0);
  await cpu.getByRole("button", { name: "Show table for CPU" }).click();
  await expect(cpu.getByRole("columnheader")).toHaveText([
    "TIME",
    "EDGE-TORONTO-01",
    "STORAGE-MONTREAL",
    "BUILD-RUNNER",
  ]);
  assert.ok((await cpu.getByRole("row").count()) > 280);
  await cpu.getByRole("button", { name: "Show chart for CPU" }).click();

  // Server cards: status, meters with thresholds and collection errors.
  const card = (name) =>
    page.locator(".monitor-server", {
      has: page.getByRole("heading", { name }),
    });
  await expect(card("edge-toronto-01").locator(".badge")).toHaveText(
    "Critical",
  );
  await expect(card("storage-montreal").locator(".badge")).toHaveText(
    "Healthy",
  );
  await expect(card("build-runner").locator(".badge")).toHaveText("No data");
  await expect(card("build-runner")).toContainText(
    "Upgrade this server's agent to collect metrics",
  );
  await expect(card("Local socket").locator(".badge")).toHaveText(
    "Agent required",
  );
  await expect(
    card("Local socket").getByRole("button", { name: /Edit Thresholds/ }),
  ).toHaveCount(0);
  await expect(
    card("edge-toronto-01").getByRole("meter", { name: "CPU" }),
  ).toHaveAttribute("aria-valuenow", "98");
  await expect(
    card("edge-toronto-01").locator(".meter-track i.critical"),
  ).toHaveCount(1);
  await expect(
    card("edge-toronto-01").locator(".meter-track i.warning"),
  ).toHaveCount(1);
  await expect(card("storage-montreal")).toContainText("8.0 GiB of 64.0 GiB");
  await expect(card("storage-montreal")).toContainText("/, /tank");

  // Range filter reloads history.
  await page
    .getByRole("group", { name: "Time range" })
    .getByRole("button", { name: "7d" })
    .click();
  await expect.poll(() => historyRequests.at(-1)).toBe("7d");
  await expect(
    page
      .getByRole("group", { name: "Time range" })
      .getByRole("button", { name: "7d" }),
  ).toHaveAttribute("aria-pressed", "true");

  // Threshold editing.
  await page
    .getByRole("button", { name: "Edit thresholds for storage-montreal" })
    .click();
  const dialog = page.locator("dialog", {
    hasText: "Alert thresholds · storage-montreal",
  });
  await expect(dialog.getByLabel("Disk warning (%)")).toHaveValue("70");
  await dialog.getByLabel("CPU warning (%)").fill("60");
  await dialog.getByLabel("CPU critical (%)").fill("85");
  await dialog.getByRole("button", { name: "Save thresholds" }).click();
  await expect(dialog).toHaveCount(0);
  assert.deepEqual(thresholdRequests, [
    {
      cpuWarning: 60,
      cpuCritical: 85,
      memoryWarning: 85,
      memoryCritical: 95,
      diskWarning: 70,
      diskCritical: 90,
    },
  ]);

  // Real settings API: defaults, validation, persistence and audit.
  await expect(page.getByLabel("Collection interval (seconds)")).toHaveValue(
    "60",
  );
  await expect(page.getByLabel("Keep history (days)")).toHaveValue("30");
  assert.equal(
    (
      await request("/monitoring/settings", "PUT", {
        intervalSeconds: 5,
        retentionDays: 30,
      })
    ).status,
    400,
  );
  await page.getByLabel("Collection interval (seconds)").fill("120");
  await page.getByLabel("Keep history (days)").fill("14");
  await page.getByRole("button", { name: "Save settings" }).click();
  await expect(page.getByText("Monitoring settings saved.")).toBeVisible();
  assert.deepEqual((await request("/monitoring/settings")).body, {
    intervalSeconds: 120,
    retentionDays: 14,
  });
  const audit = await request("/audit");
  assert.ok(audit.body.some((e) => e.action === "monitoring.settings"));
  if (process.env.WMI_SCREENSHOT_DIR)
    await page.screenshot({
      path: path.join(process.env.WMI_SCREENSHOT_DIR, "monitoring.png"),
      fullPage: true,
    });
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
      path: path.join(process.env.WMI_SCREENSHOT_DIR, "monitoring-mobile.png"),
      fullPage: true,
    });

  // Viewers read monitoring but cannot change settings or thresholds.
  const viewerContext = await browser.newContext({
    viewport: { width: 1440, height: 1100 },
  });
  const viewer = await viewerContext.newPage();
  viewer.on("pageerror", (e) => errors.push(e.message));
  await viewer.route(/\/api\/monitoring(\/history)?(\?.*)?$/, (route) => {
    const url = new URL(route.request().url());
    return route.fulfill({
      contentType: "application/json",
      body: JSON.stringify(
        url.pathname.endsWith("/history")
          ? { range: "24h", bucketSeconds: 300, series: [] }
          : servers,
      ),
    });
  });
  await viewer.goto(base);
  await viewer
    .getByLabel(fieldLabel("Username"))
    .fill("monitoring-browser-viewer");
  await viewer
    .getByLabel(fieldLabel("Password"))
    .fill("browser-monitoring-viewer-2026");
  await viewer.getByRole("button", { name: "Sign In", exact: true }).click();
  await openPage(viewer, "Monitoring");
  await expect(
    viewer.getByRole("heading", { name: "edge-toronto-01" }),
  ).toBeVisible();
  await expect(
    viewer.getByRole("button", { name: /Edit Thresholds/ }),
  ).toHaveCount(0);
  await expect(viewer.getByText("Collection and retention")).toHaveCount(0);
  await expect(
    viewer.getByText("No samples in this range yet.").first(),
  ).toBeVisible();
  assert.equal(
    (await request("/monitoring", "GET", undefined, viewerContext)).status,
    200,
  );
  assert.equal(
    (
      await request(
        "/monitoring/settings",
        "PUT",
        { intervalSeconds: 60, retentionDays: 30 },
        viewerContext,
      )
    ).status,
    403,
  );
  assert.equal(
    (
      await request(
        "/monitoring/" + servers[0].environmentId + "/thresholds",
        "PUT",
        defaults,
        viewerContext,
      )
    ).status,
    403,
  );
  await viewerContext.close();
  assert.deepEqual(errors, []);
  console.log(
    "Monitoring browser checks passed: alerts, multi-server charts with legend/direct labels/gaps/crosshair tooltip/table view, server status and meters, range filter, threshold editing, real settings validation/persistence/audit, viewer restrictions and mobile layout.",
  );
} finally {
  await browser.close();
  server?.kill();
}
