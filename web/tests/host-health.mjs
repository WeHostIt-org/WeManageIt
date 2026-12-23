// ChatOps and host health in a real browser against the built app (npm run
// build), with Core's API mocked: problems and readings of a server, tabs by
// keyboard, the collectors dialog and what it saves, the ready-made alert
// rules, the server list on Ingestion, and a chat request confirmed; no page
// scrolls sideways at 320 px.
//
//   node tests/host-health.mjs [dist]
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
const GB = 2 ** 30;
const now = new Date().toISOString();
const later = (hours) => new Date(Date.now() + hours * 3_600_000).toISOString();

// The collectors Core and the agent share, read from their own list.
const go = fs.readFileSync(
  path.join(web, "../internal/agentprotocol/hostcollect.go"),
  "utf8",
);
const collectors = [
  ...go.matchAll(
    /^\t\{"(\w+)", "([^"]+)", "([^"]+)", "([^"]*)", (\w+), (\d+), (\d+), (\d+)\}/gm,
  ),
].map((m) => ({
  name: m[1],
  title: m[2],
  reads: m[3],
  needs: m[4],
  defaultOn: m[5] === "true",
  intervalSeconds: +m[6],
  minIntervalSeconds: +m[7],
  maxSeries: +m[8],
}));
assert.ok(collectors.length > 10, "the collectors were not read");

const disk = (device, model, more) => ({
  device,
  model,
  healthy: true,
  wearPercent: null,
  temperature: 34,
  powerOnHours: 18_250,
  reallocatedSectors: 0,
  pendingSectors: 0,
  mediaErrors: null,
  latencyMs: 0.6,
  queue: 0.1,
  busyPercent: 7,
  readBytesPerSecond: 2_400_000,
  writeBytesPerSecond: 900_000,
  ...more,
});
const filesystem = (mount, type, size, free, more) => ({
  mount,
  type,
  sizeBytes: size * GB,
  availableBytes: free * GB,
  inodes: 1e7,
  inodesFree: 9.2e6,
  readOnly: false,
  missing: false,
  ...more,
});
const kernel = {
  release: "6.8.0-40-generic",
  system: "Ubuntu 24.04",
  newest: "6.8.0-52-generic",
  behind: true,
};
const problem = (level, area, title, detail) => ({
  level,
  area,
  title,
  detail,
});
const problems = [
  problem(
    "critical",
    "disks",
    "Disk sdb is failing",
    "The disk reports that it may stop working soon. Copy its data and replace it.",
  ),
  problem(
    "critical",
    "arrays",
    "Array md0 is degraded",
    "Another failed disk may lose data. Replace the failed device.",
  ),
  problem("warning", "services", "1 service failed", "nightly-export.service"),
  problem(
    "warning",
    "certificates",
    "The certificate for www.example.com expires in 6 days",
    "/etc/example/tls/www.pem",
  ),
  problem("warning", "updates", "4 security updates are pending", ""),
  problem(
    "info",
    "updates",
    "The server needs a restart",
    "Updates take effect after it.",
  ),
];
const health = {
  environmentId: "e1",
  name: "edge-1",
  at: now,
  problems,
  collectors: collectors.map((c) => ({
    name: c.name,
    state: c.name === "systemd" ? "no_access" : "ok",
    cpuSeconds: 0.02,
    seconds: 0.4,
    droppedSeries: 0,
  })),
  disks: [
    disk("nvme0n1", "Example NVMe 1 TB", { wearPercent: 12, mediaErrors: 0 }),
    disk("sda", "Example Disk 4 TB", { latencyMs: 9.4, busyPercent: 31 }),
    disk("sdb", "Example Disk 4 TB", {
      healthy: false,
      temperature: 51,
      reallocatedSectors: 312,
      pendingSectors: 16,
      latencyMs: 84.2,
      queue: 3.2,
      busyPercent: 96,
    }),
  ],
  arrays: [
    {
      name: "md0",
      kind: "mdraid",
      state: "degraded",
      healthy: false,
      devices: 2,
      missing: 1,
      errors: null,
      syncPercent: 41.7,
      sizeBytes: null,
      usedBytes: null,
      disks: [],
    },
    {
      name: "tank",
      kind: "zfs",
      state: "online",
      healthy: true,
      devices: null,
      missing: null,
      errors: null,
      syncPercent: null,
      sizeBytes: 7200 * GB,
      usedBytes: 3100 * GB,
      disks: [],
    },
  ],
  datasets: [
    {
      name: "tank/media",
      usedBytes: 2600 * GB,
      availableBytes: 4100 * GB,
    },
  ],
  filesystems: [
    filesystem("/", "ext4", 200, 88),
    filesystem("/srv/data", "xfs", 3600, 900),
  ],
  cpu: {
    load1: 1.82,
    load5: 1.4,
    load15: 1.13,
    thermalThrottles: 0,
    cores: [0, 1, 2, 3].map((n) => ({
      cpu: String(n),
      percent: 18 + n * 11,
      stealPercent: 0.3,
      hertz: 3.1e9 + n * 1e8,
    })),
  },
  memory: {
    totalBytes: 32 * GB,
    availableBytes: 13 * GB,
    cachedBytes: 9 * GB,
    buffersBytes: 0.6 * GB,
    swapTotalBytes: 4 * GB,
    swapFreeBytes: 3.6 * GB,
    swapInBytesPerSecond: 0,
    swapOutBytesPerSecond: 4096,
    oomKills: 0,
  },
  links: [
    {
      device: "eth0",
      up: true,
      bitsPerSecond: 1e10,
      errorsPerSecond: 0,
      dropsPerSecond: 0.02,
    },
  ],
  conntrackEntries: 5120,
  conntrackLimit: 262144,
  sensors: [
    {
      kind: "temperature",
      chip: "coretemp",
      sensor: "Package id 0",
      value: 58,
      limit: 100,
    },
    { kind: "fan", chip: "nct6775", sensor: "fan2", value: 1180, limit: null },
  ],
  units: [
    { name: "active", count: 212 },
    { name: "failed", count: 1 },
  ],
  failedUnits: ["nightly-export.service"],
  restartedUnits: [{ name: "proxy.service", count: 3 }],
  timeSynchronized: true,
  timeOffsetSeconds: 0.0012,
  updatesPending: 18,
  securityUpdatesPending: 4,
  packageListsAgeSeconds: 21_600,
  restartNeeded: true,
  kernel,
  processes: [
    {
      name: "postgres",
      container: "shop-db-1",
      count: 14,
      cpuPercent: 22.4,
      memoryBytes: 3 * GB,
      diskBytesPerSecond: 1_800_000,
    },
  ],
  certificates: [
    {
      path: "/etc/example/tls/www.pem",
      name: "www.example.com",
      expires: later(150),
    },
  ],
  gpus: [],
};
const servers = ["edge-1", "edge-2", "db-1"].map((name, i) => ({
  id: "e" + (i + 1),
  name,
  kind: "docker",
  endpoint: "agent://e" + (i + 1),
  tags: ["production"],
  status: "online",
}));
const starter = (key, title, severity, description, ruleUid = "") => ({
  key,
  title,
  description,
  severity,
  expression: "",
  ruleUid,
});
const answers = {
  "/me": { id: "u1", username: "ada", role: "admin", displayName: "Ada" },
  "/auth/status": { setupRequired: false },
  "/settings": { instanceName: "Example", refreshSeconds: 600 },
  "/me/sections": { hidden: [], sidebarCollapsed: false, locks: {} },
  "/environments": servers,
  "/environments/e1/host": {
    hostname: "edge-1",
    operatingSystem: "Ubuntu 24.04 LTS",
    osType: "linux",
    kernel: kernel.release,
    architecture: "x86_64",
    cpus: 4,
    memory: 32 * GB,
    engine: "Docker Engine - Community",
    engineVersion: "27.3.1",
    apiVersion: "1.47",
    storageDriver: "overlay2",
    driverStatus: [],
    loggingDriver: "json-file",
    cgroupDriver: "systemd",
    cgroupVersion: "2",
    rootDir: "/var/lib/docker",
    defaultRuntime: "runc",
    runtimes: ["runc"],
    securityOptions: ["name=seccomp"],
    containers: 14,
    images: 22,
    plugins: {
      volume: ["local"],
      network: ["bridge"],
      log: ["json-file"],
      authorization: [],
      managed: [],
    },
    management: { enabled: false, available: true, reason: "" },
    status: null,
  },
  "/observe/host-health/e1": health,
  "/observe/host-health": [
    {
      environmentId: "e1",
      name: "edge-1",
      at: now,
      critical: 2,
      warnings: 3,
      problems,
      kernel,
    },
    {
      environmentId: "e2",
      name: "edge-2",
      at: now,
      critical: 0,
      warnings: 0,
      problems: [],
      kernel: { ...kernel, release: kernel.newest, behind: false },
    },
    {
      environmentId: "e3",
      name: "db-1",
      at: null,
      critical: 0,
      warnings: 0,
      problems: [],
      kernel: { release: "", system: "", newest: "", behind: false },
    },
  ],
  "/observe/host-collectors": {
    collectors,
    servers: servers.map((s) => ({
      environmentId: s.id,
      name: s.name,
      collectors: collectors.map((c) => ({
        name: c.name,
        on: c.defaultOn,
        intervalSeconds: 0,
      })),
      cpuPercent: 5,
      certificatePaths: ["/etc/example/tls"],
      default: true,
      editable: true,
      version: 0,
    })),
  },
  "/observe/rules/host-starters": [
    starter(
      "disk-failing",
      "Disk Failing",
      "critical",
      "A disk reports that it may stop working soon.",
      "r1",
    ),
    starter(
      "array-degraded",
      "Array Degraded",
      "critical",
      "A RAID array, pool or the Unraid array is not healthy.",
    ),
    starter(
      "service-failed",
      "Service Failed",
      "warning",
      "A systemd service has been failed for five minutes.",
    ),
  ],
  "/observe/agent-logs": [],
  "/chatops": {
    manage: true,
    base: "https://manage.example.com",
    groups: [
      "status",
      "alerts",
      "oncall",
      "observe",
      "alert-actions",
      "containers",
      "run",
      "approvals",
      "issues",
    ],
    providers: [
      {
        name: "discord",
        label: "Discord",
        settings: ["applicationId", "publicKey"],
        secrets: ["botToken"],
        appOnly: false,
      },
      {
        name: "slack",
        label: "Slack",
        settings: ["teamId"],
        secrets: ["botToken", "signingSecret"],
        appOnly: false,
      },
    ],
    connections: [
      {
        id: "c1",
        provider: "slack",
        name: "Operations Slack",
        enabled: true,
        settings: { teamId: "T0EXAMPLE" },
        configured: ["botToken", "signingSecret"],
        confirmIn: "app",
        allowPrivate: false,
        addresses: [],
        channels: [
          {
            id: "h1",
            channel: "C0EXAMPLE",
            name: "ops",
            commands: ["status", "alerts", "alert-actions", "containers"],
            runnable: [],
          },
        ],
        endpoint: "/api/chatops/events/c1",
        version: 1,
        lastEventAt: now,
        lastRefusedAt: null,
      },
    ],
    links: [
      {
        id: "l1",
        connection: "Operations Slack",
        provider: "slack",
        chatUser: "U0EXAMPLE",
        chatName: "ada",
        username: "ada",
        mine: true,
        createdAt: now,
        lastUsedAt: now,
      },
    ],
    requests: [
      {
        id: "q1",
        connection: "Operations Slack",
        provider: "slack",
        channel: "ops",
        command: "restart shop-web-1 edge-1",
        summary: "Restart shop-web-1 on edge-1",
        confirmIn: "app",
        createdAt: now,
        expiresAt: later(0.2),
      },
    ],
  },
  "/chatops/activity": [
    {
      id: "a1",
      at: now,
      connection: "Operations Slack",
      provider: "slack",
      channel: "ops",
      chatUser: "U0EXAMPLE",
      chatName: "ada",
      username: "ada",
      command: "status edge-1",
      outcome: "done",
      detail: "",
    },
  ],
};

const browser = await chromium.launch({
  headless: true,
  ...(process.env.WMI_BROWSER_EXECUTABLE
    ? { executablePath: process.env.WMI_BROWSER_EXECUTABLE }
    : { channel: "msedge" }),
});
const errors = [],
  sent = [];
async function open(width, height, hash, colorScheme = "dark") {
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
      sent.push([request.method(), p, request.postDataJSON()]);
      return route.fulfill({
        json: p.startsWith("/chatops")
          ? { result: "shop-web-1 is restarting." }
          : (answers[p] ?? {}),
      });
    }
    if (p in answers) return route.fulfill({ json: answers[p] });
    return route.fulfill({ status: 404, json: { error: "Not found" } });
  });
  const page = await context.newPage();
  page.on("pageerror", (e) => errors.push(`${hash}: ${e.message}`));
  await page.goto("http://wmi.test/" + hash);
  return page;
}
const shoot = async (page, name) => {
  if (!shots) return;
  await page.waitForTimeout(300);
  await page.screenshot({ path: path.join(shots, name + ".png") });
};
// sideways names what reaches past the window, when the page scrolls.
const sideways = (page) =>
  page.evaluate(() => {
    const wide = document.documentElement.clientWidth;
    if (document.documentElement.scrollWidth <= wide) return [];
    return [...document.querySelectorAll("main *")]
      .filter((e) => e.getBoundingClientRect().right > wide + 1)
      .map((e) => `${e.tagName}.${e.className}`)
      .slice(0, 12);
  });

try {
  let page = await open(1440, 1100, "#Hosts");
  const panel = page.getByRole("region", { name: "Host Health", exact: true });
  await panel.getByText("Disk sdb is failing").waitFor();
  await panel.scrollIntoViewIfNeeded();
  await shoot(page, "host-health-problems");
  const tab = (name) => panel.getByRole("tab", { name });
  await tab(/^Problems/).focus();
  await page.keyboard.press("ArrowRight");
  assert.equal(await tab("Storage").getAttribute("aria-selected"), "true");
  const row = panel.getByRole("row", { name: /^sdb/ });
  assert.match(await row.innerText(), /Failing[\s\S]*Unknown[\s\S]*328/);
  await shoot(page, "host-health-storage");
  for (const [name, shot, text] of [
    ["CPU and Memory", "cpu-memory", "Slowed Down by Heat"],
    ["Network and Sensors", "network-sensors", "10 Gbit/s"],
    ["Services and Updates", "services-updates", "18 pending, 4 for security"],
    ["Processes", "processes", "shop-db-1"],
  ]) {
    await tab(name).click();
    await panel.getByText(text).first().waitFor();
    await shoot(page, "host-health-" + shot);
  }

  await panel.getByRole("button", { name: "Collectors" }).click();
  const dialog = page.getByRole("dialog", { name: "Collectors on edge-1" });
  await dialog.getByText(/Never their command lines/).waitFor();
  await shoot(page, "host-health-collectors");
  await dialog.getByLabel("Top Processes", { exact: true }).check();
  await dialog.getByLabel("Disk Health: Every (Seconds)").fill("600");
  await dialog.getByRole("button", { name: "Save" }).click();
  await dialog.waitFor({ state: "hidden" });
  const [method, where, body] = sent.pop();
  assert.equal(method + " " + where, "PUT /observe/host-collectors/e1");
  const chosen = (name) => body.collectors.find((c) => c.name === name);
  assert.equal(chosen("processes").on, true);
  assert.equal(chosen("smart").intervalSeconds, 600);

  await panel.getByRole("button", { name: "Add Alert Rules" }).click();
  const rules = page.getByRole("dialog", { name: "Add Alert Rules" });
  await rules.getByLabel(/Service Failed/).uncheck();
  assert.equal(await rules.getByLabel(/Disk Failing/).isDisabled(), true);
  await shoot(page, "host-health-alert-rules");
  await rules.getByRole("button", { name: "Add Rules" }).click();
  await rules.getByText("1 rule added.").waitFor();
  assert.deepEqual(sent.pop()[2], { keys: ["array-degraded"] });
  await page.context().close();

  page = await open(1440, 900, "#observe/ingestion");
  await page.getByRole("tab", { name: "Host Health" }).click();
  await page.getByRole("row", { name: /^edge-1.*2 critical/ }).waitFor();
  await page.getByRole("row", { name: /^db-1.*No readings/ }).waitFor();
  await shoot(page, "ingestion-host-health");
  await page.context().close();

  page = await open(1440, 1300, "#ChatOps");
  await page.getByRole("button", { name: /^Confirm: Restart/ }).waitFor();
  await shoot(page, "chatops");
  await page.getByRole("button", { name: /^Confirm: Restart/ }).click();
  await page.getByText("shop-web-1 is restarting.").waitFor();
  assert.equal(sent.pop()[1], "/chatops/requests/q1/confirm");
  await page.getByRole("button", { name: "Add Connection" }).click();
  await page.getByRole("dialog").waitFor();
  await shoot(page, "chatops-add-connection");
  await page.context().close();

  page = await open(1440, 1300, "#ChatOps", "light");
  await page.getByRole("button", { name: /^Confirm: Restart/ }).waitFor();
  await shoot(page, "chatops-light");
  await page.context().close();

  for (const [hash, text, shot] of [
    ["#Hosts", "Disk sdb is failing", "host-health-phone"],
    ["#ChatOps", "Restart shop-web-1 on edge-1", "chatops-phone"],
  ]) {
    page = await open(320, 800, hash);
    await page.getByText(text).first().waitFor();
    await page.getByText(text).first().scrollIntoViewIfNeeded();
    await shoot(page, shot);
    assert.deepEqual(await sideways(page), [], hash + " scrolls sideways");
    await page.context().close();
  }
  assert.deepEqual(errors, []);
  console.log("Host health and ChatOps pages work in the browser");
} finally {
  await browser.close();
}
