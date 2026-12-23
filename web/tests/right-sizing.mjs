// Right-sizing in a real browser against the built app (npm run build), with
// Core's API mocked: recommendations with their evidence, a request that
// repeats what was seen, Compose limits for a Stack's container, Servers
// with savings, the changes made and the settings; the page does not scroll
// sideways at 320 px.
//
//   node tests/right-sizing.mjs [dist]
//
// WMI_TEST_SHOTS, when set, is a folder for screenshots.
import { chromium } from "@playwright/test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const web = path.join(path.dirname(fileURLToPath(import.meta.url)), "..");
const dist = path.resolve(process.argv[2] || path.join(web, "dist"));
if (!fs.existsSync(path.join(dist, "index.html")))
  throw new Error("Build the app first (npm run build), or pass its folder");
const shots = process.env.WMI_TEST_SHOTS;
if (shots) fs.mkdirSync(shots, { recursive: true });
const types = {
  ".js": "text/javascript",
  ".css": "text/css",
  ".html": "text/html",
  ".svg": "image/svg+xml",
  ".json": "application/json",
  ".woff2": "font/woff2",
  ".png": "image/png",
};
const MB = 2 ** 20,
  GB = 2 ** 30;
const now = new Date().toISOString();
const from = new Date(Date.now() - 14 * 86_400_000).toISOString();
const evidence = (coverage, confidence) => ({
  from,
  to: now,
  coverage,
  confidence,
});
const limit = (used, max, recommended, change) => ({
  usage: { p50: used * 0.4, p95: used * 0.8, p99: used, peak: used * 1.1 },
  limit: max,
  recommended,
  change,
});
const container = (name, server, stack, more) => ({
  serverId: server === "edge-1" ? "e1" : "e2",
  server,
  name,
  stack,
  stackId: stack ? "s1" : "",
  service: stack ? name.split("-")[1] : "",
  throttledPercent: 0,
  outOfMemory: 0,
  restarts: 0,
  evidence: evidence(99.4, "high"),
  reasons: [],
  canApply: false,
  request: "",
  ...more,
});
const eur = (amount) => ({ amount, currency: "EUR" });
const server = (id, name, more) => ({
  serverId: id,
  server: name,
  machine: "x86_64",
  cores: 8,
  memory: 31.3 * GB,
  cpuUsage: { p50: 0.5, p95: 1.1, p99: 2, peak: 5 },
  memoryUsage: { p50: 4 * GB, p95: 5 * GB, p99: 5.2 * GB, peak: 6 * GB },
  recommendedCores: 2,
  recommendedMemory: 8 * GB,
  evidence: evidence(99.4, "high"),
  verdict: "smaller",
  combine: null,
  cost: eur("48.00"),
  saving: eur("36.00"),
  combineSaving: null,
  ...more,
});
const answers = {
  "/me": { id: "u1", username: "ada", role: "admin", displayName: "Ada" },
  "/auth/status": { setupRequired: false },
  "/settings": { instanceName: "Example", refreshSeconds: 600 },
  "/me/sections": { hidden: [], sidebarCollapsed: false, locks: {} },
  "/environments": ["edge-1", "edge-2"].map((name, i) => ({
    id: "e" + (i + 1),
    name,
    kind: "docker",
    endpoint: "agent://e" + (i + 1),
    tags: [],
    status: "online",
  })),
  "/right-sizing": {
    windowDays: 14,
    computedAt: now,
    working: false,
    manage: true,
    applies: true,
    approval: true,
    containers: [
      container("cache", "edge-1", "", {
        cpu: limit(0.2, 2, 0.25, "lower"),
        memory: limit(200 * MB, 2 * GB, 240 * MB, "lower"),
        verdict: "lower",
        reasons: ["Its limits are well above what it used."],
        canApply: true,
      }),
      container("shop-web-1", "edge-1", "shop", {
        cpu: limit(0.5, 0.5, 0.65, "raise"),
        memory: limit(500 * MB, 512 * MB, 768 * MB, "raise"),
        verdict: "raise",
        throttledPercent: 31.2,
        outOfMemory: 2,
        restarts: 2,
        reasons: [
          "The CPU limit held it back 31% of the time.",
          "It ran out of memory 2 times.",
          "The engine restarted it 2 times.",
        ],
      }),
      container("shop-db-1", "edge-1", "shop", {
        cpu: limit(0.3, 0, 0.4, "set"),
        memory: limit(900 * MB, 0, 1088 * MB, "set"),
        verdict: "set",
        evidence: evidence(71.5, "medium"),
        reasons: [
          "Without a limit it can take what other containers on the Server need.",
        ],
      }),
      container("proxy", "edge-2", "", {
        cpu: limit(0.2, 0.25, 0.25, "keep"),
        memory: limit(100 * MB, 128 * MB, 128 * MB, "keep"),
        verdict: "keep",
      }),
    ],
    stacks: [
      {
        serverId: "e1",
        server: "edge-1",
        name: "shop",
        stackId: "s1",
        containers: 2,
        changes: 2,
        unlimited: 1,
        cpu: 0.5,
        memory: 512 * MB,
        recommendedCpu: 1.05,
        recommendedMemory: 1856 * MB,
        confidence: "medium",
      },
    ],
    servers: [
      server("e1", "edge-1"),
      server("e2", "edge-2", {
        cores: 4,
        memory: 7.7 * GB,
        verdict: "keep",
        cost: eur("12.00"),
        saving: null,
        combine: {
          serverId: "e1",
          server: "edge-1",
          cpuPercent: 24,
          memoryPercent: 29,
        },
        combineSaving: eur("12.00"),
      }),
    ],
    saving: eur("48.00"),
  },
  "/right-sizing/requests": {
    applied: 1,
    cpuFreed: 1.5,
    memoryFreed: 1.5 * GB,
    cpuAdded: 0,
    memoryAdded: 0,
    firstLimits: 0,
    requests: [
      ["r3", "approval", ""],
      ["r2", "failed", "A change freeze is on until Monday"],
      ["r1", "applied", ""],
    ].map(([id, state, note]) => ({
      id,
      serverId: "e1",
      server: "edge-1",
      container: "queue",
      cpuBefore: 2,
      memoryBefore: 2 * GB,
      cpuAfter: 0.5,
      memoryAfter: 512 * MB,
      evidence: evidence(99, "high"),
      state,
      approvalId: "a1",
      executionId: "",
      message: note,
      requestedBy: "ada",
      createdAt: now,
      finishedAt: null,
    })),
  },
  "/right-sizing/settings": {
    windowDays: 14,
    refreshHours: 6,
    cpuHeadroom: 25,
    memoryHeadroom: 20,
    minCpu: 0.05,
    minMemoryMiB: 32,
    serverCpu: 60,
    serverMemory: 75,
    minCoverage: 50,
    approval: {
      required: true,
      noSelfApproval: true,
      groups: [],
      expiresHours: 72,
    },
    version: 0,
  },
};

const browser = await chromium.launch({
  headless: true,
  ...(process.env.WMI_BROWSER_EXECUTABLE
    ? { executablePath: process.env.WMI_BROWSER_EXECUTABLE }
    : { channel: "msedge" }),
});
const errors = [],
  reviewed = [],
  sent = [];
const review = {
  action: "Request Change",
  target: [
    { label: "Server", value: "edge-1" },
    { label: "Container", value: "cache" },
  ],
  changes: [
    {
      name: "CPU limit",
      kind: "Limit",
      effect: "change",
      detail: "From 2 CPUs to 0.25 CPUs",
      where: "cache",
    },
  ],
  total: 1,
  hidden: 0,
  prerequisites: [
    { label: "Still as recommended for", state: "unmet", detail: "" },
  ],
  access: [],
  notifies: [],
  effects: ["The container stops while it is replaced"],
  runs: "An Approval opens now. Nothing changes until it is approved",
  approval: { state: "required", detail: "Someone approves it first" },
  blocked: true,
};
async function open(width, height, colorScheme = "dark") {
  const context = await browser.newContext({
    viewport: { width, height },
    reducedMotion: "reduce",
    colorScheme,
  });
  await context.route("http://wmi.test/**", async (route) => {
    const request = route.request(),
      url = new URL(request.url());
    if (!url.pathname.startsWith("/api/")) {
      const file = path.join(
        dist,
        url.pathname === "/" ? "index.html" : url.pathname,
      );
      if (!fs.existsSync(file)) return route.fulfill({ status: 404 });
      return route.fulfill({
        body: fs.readFileSync(file),
        contentType: types[path.extname(file)] || "application/octet-stream",
      });
    }
    const p = url.pathname.slice(4);
    if (p === "/events") return route.abort();
    if (request.method() !== "GET" && !p.startsWith("/me")) {
      if (p === "/right-sizing/requests/review") {
        reviewed.push(request.postDataJSON());
        return route.fulfill({ json: review });
      }
      sent.push([request.method(), p, request.postDataJSON()]);
      return route.fulfill({ json: {} });
    }
    if (p in answers) return route.fulfill({ json: answers[p] });
    return route.fulfill({ status: 404, json: { error: "Not found" } });
  });
  const page = await context.newPage();
  page.on("pageerror", (e) => errors.push(e.message));
  await page.goto("http://wmi.test/#Right-sizing");
  return page;
}
const shoot = async (page, name) => {
  if (!shots) return;
  await page.waitForTimeout(300);
  await page.screenshot({ path: path.join(shots, name + ".png") });
};

try {
  let page = await open(1440, 1000);
  const tab = (name) => page.getByRole("tab", { name, exact: true });
  await page.getByRole("row", { name: /^cache/ }).waitFor();
  assert.equal(await page.getByRole("row", { name: /^proxy/ }).count(), 0);
  await shoot(page, "right-sizing-containers");
  await page.getByLabel("Show", { exact: true }).selectOption("all");
  await page.getByRole("row", { name: /^proxy.*About Right/ }).waitFor();

  await page.getByRole("button", { name: "Review cache" }).click();
  let dialog = page.getByRole("dialog", { name: "Review cache" });
  await dialog.getByText("99.4% of the window").waitFor();
  await shoot(page, "right-sizing-review");
  assert.equal(sent.length, 0, "reading sent a change");
  // The review comes before anything is asked; an unmet check stops it.
  const go = dialog.getByRole("button", { name: "Request Change" });
  await dialog.getByRole("button", { name: "Review Change" }).click();
  await dialog.getByText("From 2 CPUs to 0.25 CPUs").waitFor();
  assert.equal(await go.isDisabled(), true);
  assert.equal(
    await dialog.getByText("99.4% of the window").isVisible(),
    false,
  );
  await dialog.getByRole("button", { name: "Back" }).click();
  await dialog.getByText("99.4% of the window").waitFor();
  review.blocked = false;
  review.prerequisites[0].state = "met";
  await dialog.getByRole("button", { name: "Review Change" }).click();
  await dialog.getByText("Nothing changes until it is approved").waitFor();
  await shoot(page, "right-sizing-review-change");
  assert.equal(sent.length, 0, "reviewing sent a change");
  assert.equal(reviewed.length, 2);
  await go.click();
  await page.getByText("The change of cache waits for an Approval.").waitFor();
  assert.deepEqual(sent.pop(), [
    "POST",
    "/right-sizing/requests",
    { serverId: "e1", container: "cache", cpu: 0.25, memory: 240 * MB },
  ]);
  // The changes open, with what they saved and why one failed.
  await page.getByText("A change freeze is on until Monday").waitFor();
  await shoot(page, "right-sizing-changes");

  await tab("Containers").click();
  await page.getByRole("button", { name: "Review shop-web-1" }).click();
  dialog = page.getByRole("dialog", { name: "Review shop-web-1" });
  await dialog.getByText("cpus: 0.65").waitFor();
  assert.equal(
    await dialog.getByRole("button", { name: "Review Change" }).count(),
    0,
  );
  await shoot(page, "right-sizing-review-stack");
  await page.keyboard.press("Escape");
  await dialog.waitFor({ state: "hidden" });

  await tab("Containers").focus();
  await page.keyboard.press("ArrowRight");
  await page.getByRole("row", { name: /^shop.*2 of 2/ }).waitFor();
  await shoot(page, "right-sizing-stacks");
  await tab("Servers").click();
  await page.getByRole("row", { name: /^edge-1.*Oversized.*36/ }).waitFor();
  await shoot(page, "right-sizing-servers");

  await page
    .getByRole("main")
    .getByRole("button", { name: "Settings", exact: true })
    .click();
  dialog = page.getByRole("dialog", { name: "Right-Sizing Settings" });
  await dialog.getByLabel(/^CPU Headroom/).fill("40");
  await dialog.getByLabel(/^Evidence Window/).selectOption("30");
  await shoot(page, "right-sizing-settings");
  await dialog.getByRole("button", { name: "Save Settings" }).click();
  await dialog.waitFor({ state: "hidden" });
  const [method, where, body] = sent.pop();
  assert.equal(method + " " + where, "PUT /right-sizing/settings");
  assert.deepEqual([body.cpuHeadroom, body.windowDays], [40, 30]);
  await page.context().close();

  page = await open(1440, 1000, "light");
  await page.getByRole("row", { name: /^cache/ }).waitFor();
  await shoot(page, "right-sizing-light");
  await page.context().close();

  page = await open(320, 800);
  for (const name of ["Containers", "Stacks", "Servers", "Changes"]) {
    await page.getByRole("tab", { name, exact: true }).click();
    await page.getByRole("table").first().waitFor();
    const [wide, view] = await page.evaluate(() => [
      document.documentElement.scrollWidth,
      document.documentElement.clientWidth,
    ]);
    assert.ok(wide <= view, name + " scrolls sideways");
    if (name === "Containers") {
      await page.getByRole("table").first().scrollIntoViewIfNeeded();
      await shoot(page, "right-sizing-phone");
    }
  }
  await page.context().close();
  assert.deepEqual(errors, []);
  console.log("Right-sizing works in the browser");
} finally {
  await browser.close();
}
