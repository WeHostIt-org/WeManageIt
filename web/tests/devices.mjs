// Devices in a real browser against the built app (npm run build), with
// Core's API mocked: the list and its filters, an install code, a device
// that keeps parts of its report to itself, asking for its screen and
// opening it after a yes, a policy, a patch run in the order chosen, the
// lifecycle report, settings, what a viewer and self-service offer, and no
// sideways scroll at 320 px.
//
//   node tests/devices.mjs [dist]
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
const ago = (hours) => new Date(Date.now() - hours * 3_600_000).toISOString();
const id = (n) => `00000000-0000-4000-8000-${String(n).padStart(12, "0")}`;

const pilot = { id: id(91), name: "Pilot" },
  office = { id: id(92), name: "Office Laptops" };
const device = (n, name, over = {}) => ({
  id: id(n),
  name,
  profile: "workstation",
  ownership: "company",
  user: "",
  userId: "",
  location: "",
  tags: [],
  state: "online",
  lastSeen: ago(0.1),
  osFamily: "linux",
  system: "Debian GNU/Linux 13",
  form: "laptop",
  vendor: "Example Corp",
  model: "Book 14",
  serial: "EX-" + n,
  diskEncryption: "on",
  secureBoot: "on",
  restartNeeded: false,
  updates: 0,
  security: 0,
  checkedAt: ago(3),
  inventoryAt: ago(3),
  problem: "",
  wanted: false,
  violations: 0,
  unknowns: 0,
  version: 1,
  canManage: true,
  groups: [office],
  ...over,
});
const laptop = device(1, "laptop-07", {
  user: "sam",
  userId: "u2",
  location: "Second floor",
  updates: 14,
  security: 3,
  restartNeeded: true,
  violations: 1,
  diskEncryption: "off",
});
const files = device(5, "win-files-01", {
  profile: "server",
  form: "server",
  osFamily: "windows",
  system: "Microsoft Windows Server 2019 Standard",
  vendor: "Example Corp",
  model: "Rack 2",
  diskEncryption: "off",
  restartNeeded: true,
  groups: [pilot],
  support: { ends: "2029-01-09", state: "supported", extended: false },
});
const front = device(6, "front-desk", {
  osFamily: "windows",
  system: "Microsoft Windows 10 Pro",
  support: { ends: "2025-10-14", state: "ended", extended: false },
});
const devices = [
  laptop,
  files,
  front,
  device(2, "laptop-08", {
    state: "away",
    lastSeen: ago(80),
    ownership: "personal",
    updates: null,
    security: null,
    unknowns: 2,
  }),
  device(3, "build-1", {
    profile: "server",
    form: "server",
    groups: [pilot],
  }),
  device(4, "laptop-09", {
    state: "waiting",
    system: "",
    vendor: "",
    model: "",
    inventoryAt: null,
    updates: null,
    groups: [],
  }),
];
const result = (d, state, findings = [], over = {}) => ({
  policyId: id(61),
  policy: "Office Security",
  kind: "security",
  deviceId: d.id,
  device: d.name,
  state,
  findings,
  since: ago(50),
  checkedAt: ago(1),
  ...over,
});
const assist = (n, status, over = {}) => ({
  id: id(n),
  deviceId: laptop.id,
  requestedBy: "ada",
  reason: "The printer you called about",
  control: false,
  recorded: false,
  status,
  person: "",
  createdAt: ago(70),
  answeredAt: null,
  endsAt: null,
  endedAt: null,
  message: "",
  connection: "",
  ...over,
});
const detail = {
  ...laptop,
  inventory: {
    collectedAt: ago(3),
    system: {
      name: "Debian GNU/Linux 13",
      kernel: "6.12.9",
      architecture: "amd64",
      bootTime: ago(200),
      restartNeeded: true,
      restartWhy: ["linux-image"],
    },
    hardware: {
      vendor: "Example Corp",
      model: "Book 14",
      serial: "EX-1",
      form: "laptop",
      cpu: "Example CPU 5",
      cpus: 8,
      memoryBytes: 17179869184,
      disks: [
        {
          name: "nvme0n1",
          model: "Example SSD",
          sizeBytes: 512110190592,
          removable: false,
        },
      ],
      battery: { percent: 81, state: "discharging", healthPercent: 92 },
    },
    security: { diskEncryption: "off", secureBoot: "on" },
    interfaces: [],
    packages: [
      { name: "openssl", version: "3.0.15-1" },
      { name: "vim", version: "9.1" },
    ],
    services: [{ name: "ssh.service", active: true, enabled: true }],
    sessions: [],
    withheld: ["compliance", "containers", "network", "sessions"],
    errors: {},
    truncated: false,
  },
  capabilities: {
    packaging: "apt",
    shares: ["packages", "services"],
    commands: [],
  },
  policies: [
    result(laptop, "violation", [
      { what: "Disk encryption", have: "off", want: "on" },
    ]),
  ],
  assists: [
    assist(71, "declined", { message: "The person at the computer declined" }),
  ],
  assistProblem: "",
};
const windows = {
  ...files,
  inventory: {
    ...detail.inventory,
    system: {
      name: files.system,
      kernel: "10.0.17763.8000",
      architecture: "amd64",
      bootTime: ago(500),
      restartNeeded: true,
      restartWhy: ["Windows Update"],
    },
    hardware: { ...detail.inventory.hardware, form: "server", battery: null },
    packages: [
      { name: "Example Backup", version: "4.2", publisher: "Example Corp" },
      { name: "Microsoft Edge", version: "143.0", publisher: "Microsoft" },
    ],
    services: [
      {
        name: "Spooler",
        title: "Print Spooler",
        account: "LocalSystem",
        active: true,
        enabled: true,
      },
    ],
    withheld: [],
    windows: {
      edition: "ServerStandard",
      release: "1809",
      build: 17763,
      revision: 8000,
      server: true,
      core: false,
      domainController: false,
      domain: "corp.example.com",
      extendedUpdates: false,
      volumes: [
        {
          drive: "C:",
          label: "System",
          fileSystem: "NTFS",
          sizeBytes: 128849018880,
          freeBytes: 41875931136,
        },
      ],
      bitlocker: [{ drive: "C:", state: "off", recoveryKey: false }],
      tpm: { present: true, ready: true, version: "2.0" },
      defender: {
        enabled: true,
        realTime: true,
        tamper: false,
        mode: "Normal",
        definitions: "1.421.3",
        definitionsAt: ago(5),
        lastScanAt: "",
      },
      antivirus: [],
      firewall: {
        domain: { enabled: true, inbound: "Block" },
        private: { enabled: true, inbound: "Block" },
        public: { enabled: false, inbound: "Allow" },
      },
      administrators: ["CORP\\Domain Admins", "WIN-FILES-01\\Administrator"],
      accountControl: true,
      remoteDesktop: true,
      remoteDesktopNla: true,
      smb1: null,
      roles: ["File and Storage Services"],
    },
  },
  capabilities: { packaging: "Windows Update", shares: [], commands: [] },
  policies: [],
  assists: [],
  assistProblem: "",
};
const lives = {
  services: {
    services: [
      {
        name: "Spooler",
        title: "Print Spooler",
        description: "Prints",
        state: "running",
        start: "automatic",
        account: "LocalSystem",
        pid: 1204,
      },
      {
        name: "RemoteRegistry",
        title: "Remote Registry",
        description: "",
        state: "stopped",
        start: "disabled",
        account: "NT AUTHORITY\\LocalService",
        pid: 0,
      },
    ],
  },
  tasks: {
    tasks: [
      {
        path: "\\Example\\Nightly Export",
        description: "",
        state: "ready",
        account: "SYSTEM",
        highest: true,
        does: ["C:\\Jobs\\export.cmd /all"],
        when: ["Daily"],
        lastRun: ago(9),
        result: 2147942402,
        nextRun: ago(-15),
      },
    ],
  },
  processes: {
    processes: [
      {
        pid: 4120,
        parent: 800,
        name: "sqlservr.exe",
        path: "C:\\Program Files\\SQL\\sqlservr.exe",
        account: "NT SERVICE\\MSSQLSERVER",
        started: ago(400),
        cpu: 12.25,
        memoryBytes: 4294967296,
        session: 0,
      },
    ],
  },
  events: {
    events: [
      {
        record: 90,
        at: ago(2),
        level: "error",
        source: "Service Control Manager",
        id: 7034,
        text: "The Print Spooler service terminated unexpectedly.\r\nIt has done this 1 time(s).",
      },
    ],
    logs: ["System", "Microsoft-Windows-TaskScheduler/Operational"],
  },
  users: {
    users: [
      {
        name: "Administrator",
        fullName: "",
        description: "Built-in account for administering the computer",
        enabled: true,
        locked: false,
        builtIn: true,
        lastSignIn: ago(30),
        groups: ["Administrators"],
      },
      {
        name: "scanner",
        fullName: "Office Scanner",
        description: "",
        enabled: true,
        locked: true,
        builtIn: false,
        lastSignIn: "",
        groups: ["Users"],
      },
    ],
    groups: [
      { name: "Administrators", description: "", members: ["Administrator"] },
      { name: "Users", description: "", members: ["scanner"] },
    ],
  },
  programs: {
    managers: ["winget"],
    programs: [
      {
        id: "7zip.7zip",
        name: "7-Zip 23.01 (x64)",
        version: "23.01",
        newer: "24.09",
        from: "winget",
        pinned: false,
      },
    ],
    work: {
      what: "programs",
      action: "upgrade",
      name: "winget:Git.Git",
      state: "done",
      text: "",
      started: ago(1),
      ended: ago(1),
    },
  },
  roles: {
    has: ["iis", "hyperv", "ad", "sql"],
    roles: [
      {
        name: "DNS",
        title: "DNS Server",
        description: "",
        kind: "role",
        installed: false,
        pending: false,
      },
      {
        name: "Web-Server",
        title: "Web Server (IIS)",
        description: "",
        kind: "role",
        installed: true,
        pending: false,
      },
      {
        name: "Telnet-Client",
        title: "Telnet Client",
        description: "",
        kind: "feature",
        installed: false,
        pending: false,
      },
    ],
  },
  iis: {
    sites: [
      {
        name: "Shop",
        running: true,
        path: "D:\\Sites\\Shop",
        pool: "Shop",
        bindings: [
          {
            address: "https://shop.example.com",
            certificate: "shop.example.com",
            until: ago(-24 * 12 - 1),
          },
        ],
      },
    ],
    pools: [
      {
        name: "Shop",
        running: true,
        runtime: ".NET CLR v4.0",
        account: "ApplicationPoolIdentity",
      },
    ],
  },
  hyperv: {
    vms: [
      {
        id: "11111111-2222-3333-4444-555555555555",
        name: "db-01",
        state: "running",
        cpu: 12,
        processors: 4,
        memoryBytes: 4294967296,
        started: ago(50),
        checkpoints: 2,
        addresses: ["192.0.2.9"],
        switches: ["LAN"],
        replication: "",
      },
    ],
  },
  ad: {
    domain: {
      name: "corp.example.com",
      forest: "corp.example.com",
      level: "Windows Server 2016",
      controllers: [
        {
          name: "dc1.corp.example.com",
          system: "Windows Server 2022 Standard",
          site: "Main",
          jobs: ["PDC", "RID"],
        },
      ],
      partners: [{ name: "DC2", lastSuccess: ago(30), failures: 3 }],
      locked: 1,
      inactive: 4,
      users: [
        {
          name: "eve",
          fullName: "Eve Example",
          path: "OU=Sales,DC=corp,DC=example,DC=com",
          enabled: true,
          locked: true,
          passwordExpired: false,
          protected: false,
          lastSignIn: ago(3),
          groups: ["Sales"],
        },
      ],
      more: true,
    },
  },
  sql: {
    instances: [
      {
        name: "MSSQLSERVER",
        version: "16.0.4165.4",
        edition: "Standard Edition (64-bit)",
        running: true,
        problem: "",
        history: true,
        databases: [
          {
            name: "Shop",
            state: "ONLINE",
            recovery: "FULL",
            sizeBytes: 8589934592,
            lastBackup: ago(20),
            lastLog: "",
          },
        ],
      },
    ],
  },
};
const asked = [];
const settings = {
  selfService: false,
  codeHours: 24,
  inventoryHours: 24,
  assist: true,
  assistControl: true,
  assistRecording: "optional",
  assistMinutes: 30,
  consentSeconds: 60,
  approvePatches: true,
  warrantyDays: 90,
  version: 3,
  gatewayProblem: "",
  approvals: true,
};
const groups = [
  { ...pilot, devices: 1, pending: 0, violation: 0, windows: [], open: true },
  {
    ...office,
    devices: 2,
    pending: 1,
    violation: 1,
    windows: [
      {
        name: "Nightly",
        days: [1, 2, 3, 4, 5],
        start: "02:00",
        end: "04:00",
        timezone: "UTC",
      },
    ],
    open: false,
    next: ago(-9),
  },
].map((g) => ({ next: null, version: 1, ...g }));
const policy = {
  id: id(61),
  name: "Office Security",
  description: "What every laptop needs",
  kind: "security",
  groupIds: [office.id],
  spec: { diskEncryption: true, securityUpdates: true },
  enabled: true,
  version: 1,
  updatedAt: ago(90),
  updatedBy: "ada",
  counts: { violation: 1, unknown: 1 },
  script: "",
};
const target = (d, group, stage, status, over = {}) => ({
  deviceId: d.id,
  name: d.name,
  groupId: group.id,
  group: group.name,
  stage,
  status,
  message: "",
  packages: 0,
  updates: d.updates,
  security: d.security,
  online: d.state === "online",
  run: "",
  changedAt: ago(1),
  ...over,
});
const stages = [
  { groupId: pilot.id, name: pilot.name, open: true, next: null },
  { groupId: office.id, name: office.name, open: false, next: ago(-9) },
];
const run = {
  id: id(81),
  name: "May security updates",
  status: "active",
  options: {
    groupIds: [pilot.id, office.id],
    securityOnly: true,
    restart: "if-required",
    procedureId: "",
    atOnce: 5,
    stopAfter: 1,
    days: 7,
    override: "",
  },
  approvalId: "",
  requestedBy: "ada",
  createdAt: ago(5),
  endsAt: ago(-160),
  finishedAt: null,
  message: "",
  counts: { succeeded: 1, pending: 1, skipped: 1 },
};
const asset = (d, over = {}) => ({
  deviceId: d.id,
  device: d.name,
  ownership: d.ownership,
  user: d.user,
  assetId: "a" + d.id,
  owner: "",
  lifecycle: "",
  assetTag: "",
  supplier: "",
  costCentre: "",
  purchaseDate: "",
  cost: null,
  currency: "",
  warrantyEnd: "",
  supportEnd: "",
  endOfLife: "",
  warranty: "unknown",
  links: 0,
  ...over,
});
const answers = {
  "/devices": devices,
  "/devices/settings": settings,
  "/devices/codes": [
    {
      id: id(95),
      name: "laptop-10",
      profile: "workstation",
      ownership: "company",
      user: "sam",
      createdBy: "ada",
      expiresAt: ago(-20),
    },
  ],
  "/devices/groups": groups,
  "/devices/policies": [policy],
  [`/devices/policies/${policy.id}`]: {
    ...policy,
    results: [
      result(devices[1], "unknown", [
        { what: "Security updates", have: "never checked", want: "none" },
      ]),
      result(laptop, "violation", [
        { what: "Disk encryption", have: "off", want: "on" },
      ]),
    ],
  },
  "/devices/patch-runs": [run],
  [`/devices/patch-runs/${run.id}`]: {
    ...run,
    stages,
    targets: [
      target(devices[2], pilot, 0, "succeeded", { packages: 4 }),
      target(laptop, office, 1, "pending"),
      target(devices[1], office, 1, "skipped", {
        message: "Personal devices are not patched from here",
      }),
    ],
  },
  "/devices/assets": {
    warrantyDays: 90,
    items: [
      asset(laptop, {
        owner: "sam",
        lifecycle: "in-stock",
        assetTag: "A-1007",
        supplier: "Example Shop",
        costCentre: "4711",
        purchaseDate: "2024-02-01",
        cost: 1249,
        currency: "EUR",
        warrantyEnd: "2027-02-01",
        warranty: "ending",
        links: 2,
      }),
      asset(devices[1], { assetId: "" }),
    ],
  },
  "/users": [
    { id: "u1", username: "ada" },
    { id: "u2", username: "sam" },
  ],
  "/procedures": [],
  "/environments": [],
  [`/environments/${files.id}/host`]: { management: { enabled: true } },
  [`/environments/${files.id}/host/updates`]: {
    distribution: "Microsoft Windows Server 2019 Standard",
    manager: "Windows Update",
    family: "windows",
    updates: [
      {
        name: "KB5091234",
        title: "2026-12 Cumulative Update for Windows Server 2019",
        current: "",
        available: "aaaaaaaa-0000-4000-8000-000000000001.201",
        repository: "Security Updates",
        security: true,
        severity: "Critical",
        sizeBytes: 734003200,
        restart: "always",
        cves: ["CVE-2026-90111", "CVE-2026-90112"],
        published: "2026-12-08T00:00:00Z",
      },
    ],
    leftOut: ["2026-12 Cumulative Update Preview"],
    security: 1,
    rebootRequired: true,
    rebootReasons: ["Windows Update"],
    metadataAt: ago(1),
    checkedAt: ago(1),
    command: "Microsoft.Update.Searcher",
    evidence: "Searched Windows Update",
  },
  [`/environments/${files.id}/host/update-plans`]: [],
  "/host-updates/settings": {
    windows: [],
    requireWindow: false,
    rebootMinutes: 15,
    version: 1,
    open: false,
    nextWindow: null,
  },
  [`/devices/windows/${files.id}/updates`]: {
    policy: { decides: "core", managers: [], server: "" },
    history: [
      {
        title: "2026-11 Cumulative Update for Windows Server 2019",
        at: ago(700),
        state: "installed",
        removed: false,
        why: "",
      },
      {
        title: "Malicious Software Removal Tool",
        at: ago(710),
        state: "failed",
        removed: false,
        why: "There is not enough space on the disk (0x80070070)",
      },
    ],
    wanted: "core",
    problem: "",
  },
  "/stacks": [],
  "/auth/status": { setupRequired: false },
  "/settings": { instanceName: "Example", refreshSeconds: 600 },
  "/me/sections": { hidden: [], sidebarCollapsed: false, locks: {} },
};

const browser = await chromium.launch({
  headless: true,
  ...(process.env.WMI_BROWSER_EXECUTABLE
    ? { executablePath: process.env.WMI_BROWSER_EXECUTABLE }
    : { channel: "msedge" }),
});
const errors = [];
async function start(width, height, over = {}) {
  const { role = "admin", colorScheme = "dark", selfService = false } = over;
  const context = await browser.newContext({
    viewport: { width, height },
    reducedMotion: "reduce",
    colorScheme,
  });
  const sent = [];
  // The device's one open session, as Core has it.
  const state = { session: null };
  // A screen that stays connecting: nothing is drawn in this test.
  await context.routeWebSocket(/\/attach$/, () => undefined);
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
    if (p === "/me")
      return route.fulfill({
        json: { id: "u1", username: "ada", role, displayName: "Ada" },
      });
    if (
      request.method() !== "GET" &&
      (p.startsWith("/devices") || p === "/terminals")
    ) {
      sent.push([request.method(), p, request.postDataJSON()]);
      if (p === "/devices/codes")
        return route.fulfill({
          status: 201,
          json: {
            keyId: id(96),
            command: "curl https://core.example.com/install | sh",
            expiresAt: ago(-24),
          },
        });
      if (p === "/devices/patch-runs/preview")
        return route.fulfill({
          json: {
            stages,
            targets: answers[`/devices/patch-runs/${run.id}`].targets.map(
              (t) => ({
                ...t,
                status: t.status === "skipped" ? "skipped" : "pending",
              }),
            ),
            digest: "abc",
            approval: true,
          },
        });
      if (p === "/devices/patch-runs")
        return route.fulfill({ status: 201, json: run });
      if (p === `/devices/${laptop.id}/assist`) {
        state.session = assist(72, "asking", { createdAt: ago(0) });
        return route.fulfill({ status: 202, json: state.session });
      }
      if (p.endsWith("/end")) state.session = null;
      if (p === "/terminals")
        return route.fulfill({
          json: { id: "t1", name: "laptop-07", graphical: "vnc" },
        });
      return route.fulfill({ json: {} });
    }
    const live = p.split(`/devices/windows/${files.id}/live/`)[1];
    if (live === "events") {
      asked.push(url.search);
      return route.fulfill({
        json: {
          ...lives.events,
          older: url.search.includes("before") ? 0 : 77,
        },
      });
    }
    if (live) return route.fulfill({ json: lives[live] });
    const manages = role !== "viewer";
    if (p === `/devices/${files.id}`) return route.fulfill({ json: windows });
    if (p === `/devices/${laptop.id}`)
      return route.fulfill({
        json: {
          ...detail,
          canManage: manages,
          assists: !manages
            ? []
            : state.session
              ? [state.session, ...detail.assists]
              : detail.assists,
        },
      });
    if (p === "/devices/settings")
      return route.fulfill({ json: { ...settings, selfService } });
    if (role === "viewer" && p === "/devices/patch-runs")
      return route.fulfill({ status: 403, json: { error: "Not allowed" } });
    if (p === "/events") return route.abort();
    if (p in answers) return route.fulfill({ json: answers[p] });
    return route.fulfill({ status: 404, json: { error: "Not found" } });
  });
  const page = await context.newPage();
  page.on("pageerror", (e) => errors.push(e.message));
  await page.goto("http://wmi.test/#Devices");
  await page
    .getByRole("table", { name: "All devices" })
    .getByText("laptop-07")
    .waitFor();
  return { page, sent, context, state };
}
const shoot = async (page, title) => {
  if (!shots) return;
  await page.waitForTimeout(300);
  await page.screenshot({
    path: path.join(shots, "devices-" + title + ".png"),
    fullPage: true,
  });
};
// A field's hint is a button that carries its label too.
const field = (scope, label) =>
  scope
    .locator("input, select, textarea")
    .and(
      scope.getByLabel(
        new RegExp(
          "^" + label.replace(/[()]/g, "\\$&") + "\\W*(required\\W*)?$",
          "i",
        ),
      ),
    );
const over = (page) =>
  page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
const tab = async (page, title) => {
  await page.getByRole("tab", { name: new RegExp("^" + title) }).click();
  await page.getByRole("tabpanel").waitFor();
};
// part opens one part of a device's page.
const until = async (done) => {
  for (let i = 0; i < 100; i++) {
    if (done()) return;
    await new Promise((r) => setTimeout(r, 100));
  }
  assert.fail("waited for " + done);
};
const part = async (page, title) => {
  await page
    .getByRole("navigation", { name: /^(laptop|win)-/ })
    .getByRole("button", { name: new RegExp("^" + title) })
    .click();
  await page.getByRole("region", { name: title }).first().waitFor();
};
const row = (page, table, text) =>
  page
    .getByRole("table", { name: table })
    .getByRole("row")
    .filter({ hasText: text });

try {
  const { page, sent, context, state } = await start(1440, 1000);
  await shoot(page, "list");
  await row(page, "All devices", "laptop-08")
    .getByText("Not checked")
    .waitFor();
  await page.getByLabel("Show devices").selectOption("away");
  assert.equal(await row(page, "All devices", "laptop-07").count(), 0);
  await page.getByRole("searchbox", { name: "Search devices" }).fill("nothing");
  await page
    .getByRole("button", { name: "Clear Filters", exact: true })
    .click();
  await row(page, "All devices", "laptop-07").waitFor();
  await page.getByLabel("Show systems").selectOption("windows");
  assert.equal(await row(page, "All devices", "laptop-").count(), 0);
  await row(page, "All devices", "front-desk")
    .getByText("Support Ended")
    .waitFor();
  await page.getByLabel("Show systems").selectOption("all");

  // A personal device is offered nothing that runs on it, and does not send
  // what Core never keeps.
  await page.getByRole("button", { name: "Add Device", exact: true }).click();
  let form = page.getByRole("dialog", { name: "Add Device" });
  await field(form, "Name").fill("laptop-11");
  await form.getByLabel("Run Scripts").waitFor();
  await field(form, "Belongs To").selectOption("personal");
  assert.equal(await form.getByLabel("Run Scripts").count(), 0);
  await form.getByLabel("Remote Assistance").check();
  await shoot(page, "add");
  await form
    .getByRole("button", { name: "Create Command", exact: true })
    .click();
  await page
    .getByRole("button", { name: "Copy Command", exact: true })
    .waitFor();
  await shoot(page, "command");
  const code = sent.pop()[2];
  assert.deepEqual(code.shares, ["packages"]);
  assert.deepEqual(
    [code.profile, code.ownership, code.updates, code.scripts, code.assist],
    ["workstation", "personal", true, false, true],
  );
  await page.getByRole("button", { name: "Close", exact: true }).last().click();

  await row(page, "All devices", "laptop-07")
    .getByRole("link", { name: "laptop-07", exact: true })
    .click();
  await page.getByText("Hardware and System").waitFor();
  await shoot(page, "device");
  await part(page, "Policies");
  await page.getByText("Disk encryption").waitFor();
  await part(page, "Software");
  await page
    .getByRole("searchbox", { name: "Search installed software" })
    .fill("ssl");
  await page.getByText("1 packages.").waitFor();
  await part(page, "Network");
  await page.getByText("this device does not report it").waitFor();
  await shoot(page, "withheld");

  // Asking, waiting for the person, and opening the screen after the yes.
  await part(page, "Remote Assistance");
  await page.getByRole("button", { name: "Ask to Help", exact: true }).click();
  form = page.getByRole("dialog", { name: "Ask to Help on laptop-07" });
  await field(form, "Reason").fill("The printer");
  await shoot(page, "ask");
  await form.getByRole("button", { name: "Ask Now", exact: true }).click();
  await page.getByText("has not answered yet").waitFor();
  assert.deepEqual(sent.pop(), [
    "POST",
    `/devices/${laptop.id}/assist`,
    { reason: "The printer", control: false, record: false },
  ]);
  assert.equal(
    await page
      .getByRole("button", { name: "Open Screen", exact: true })
      .count(),
    0,
  );
  state.session = assist(72, "active", {
    person: "sam",
    endsAt: ago(-0.5),
    connection: "assist:" + id(72),
  });
  await page.getByRole("button", { name: "Open Screen", exact: true }).click();
  await page.locator(".device-screen .graphical-frame").waitFor();
  const screen = await page
    .locator(".device-screen .graphical-frame")
    .boundingBox();
  assert.ok(screen.height >= 600, "the screen has room: " + screen.height);
  await shoot(page, "screen");
  const opened = sent.pop();
  assert.equal(opened[1], "/terminals");
  assert.equal(opened[2].connectionId, "assist:" + id(72));
  assert.equal(opened[2].environmentId, laptop.id);
  await page.getByRole("button", { name: "End Session", exact: true }).click();
  await page
    .getByRole("alertdialog")
    .getByRole("button", { name: "End Session", exact: true })
    .click();
  await page
    .getByRole("button", { name: "Ask to Help", exact: true })
    .waitFor();
  assert.equal(await page.locator(".device-screen").count(), 0);
  sent.length = 0;

  // A Windows computer says more, in parts of its own.
  await page.goto("http://wmi.test/#Devices?device=" + files.id);
  await page.getByText("1/9/2029").waitFor();
  await shoot(page, "windows");
  await part(page, "Security");
  await page.getByText("CORP\\Domain Admins").waitFor();
  await shoot(page, "windows-security");
  assert.ok(page.url().endsWith("&part=security"));
  await part(page, "Updates");
  await page.getByText("KB5091234", { exact: false }).first().waitFor();
  await page.getByText("WeManageIt, through patch runs").waitFor();
  await page.getByText("There is not enough space on the disk").waitFor();
  await shoot(page, "windows-updates");
  await part(page, "Event Logs");
  await page.getByText("terminated unexpectedly").click();
  await page.getByText("It has done this 1 time(s).").waitFor();
  await shoot(page, "windows-events");
  await page.getByRole("button", { name: "Older Events", exact: true }).click();
  await until(() => asked.at(-1).includes("before=77"));
  await field(page, "Level").selectOption("");
  await until(
    () => !asked.at(-1).includes("before") && !asked.at(-1).includes("levels"),
  );
  await part(page, "Scheduled Tasks");
  await page.getByText("Result 0x80070002").waitFor();
  await shoot(page, "windows-tasks");
  await page.getByRole("button", { name: "Run Now Nightly Export" }).click();
  await page.getByText("Nightly Export: started.").waitFor();
  assert.deepEqual(sent.pop(), [
    "POST",
    `/devices/windows/${files.id}/live/tasks`,
    { name: "\\Example\\Nightly Export", action: "run", started: "" },
  ]);
  await part(page, "Processes");
  await page
    .getByRole("button", { name: "More actions for sqlservr.exe 4120" })
    .click();
  await page.getByRole("menuitem", { name: "End Process" }).click();
  await page
    .getByRole("alertdialog")
    .getByRole("button", { name: "End Process", exact: true })
    .click();
  await page.getByText("sqlservr.exe: ended.").waitFor();
  assert.deepEqual(sent.pop()[2], {
    name: "4120",
    action: "end",
    started: lives.processes.processes[0].started,
  });
  await shoot(page, "windows-processes");
  await part(page, "Roles");
  await page.getByText("Copying changes from DC2 failed 3 times").waitFor();
  await page.getByText(/Ends in 1[12] Days/).waitFor();
  assert.equal(await page.getByText("Telnet Client").count(), 0);
  await page.getByText("Show every part and feature").click();
  await page.getByText("Telnet Client").waitFor();
  await shoot(page, "windows-roles");
  await page.getByRole("button", { name: "Add DNS Server" }).click();
  await page
    .getByRole("alertdialog")
    .getByRole("button", { name: "Add Role", exact: true })
    .click();
  await page.getByText("DNS Server: the installation started.").waitFor();
  assert.deepEqual(sent.pop(), [
    "POST",
    `/devices/windows/${files.id}/live/roles`,
    { name: "DNS", action: "install", started: "" },
  ]);
  await page.getByRole("button", { name: "Back Up Now Shop" }).click();
  await page.getByText("Shop: the backup started.").waitFor();
  assert.equal(sent.pop()[2].name, "MSSQLSERVER/Shop");
  await part(page, "Accounts");
  await page.getByText("Office Scanner").waitFor();
  await page.getByRole("button", { name: "More actions for scanner" }).click();
  await page.getByRole("menuitem", { name: "Set Password" }).click();
  await field(page, "Password").fill("a new one");
  await shoot(page, "windows-password");
  await page
    .getByRole("dialog")
    .getByRole("button", { name: "Set Password", exact: true })
    .click();
  await page.getByText("scanner: password changed.").waitFor();
  assert.deepEqual(sent.pop()[2], {
    name: "scanner",
    action: "password",
    started: "",
    secret: "a new one",
  });
  await shoot(page, "windows-accounts");
  await part(page, "Software");
  await page.getByText("Updated: Git.Git").waitFor();
  await page.getByText("7zip.7zip").waitFor();
  await shoot(page, "windows-programs");
  await part(page, "Terminal");
  await page.getByText("as SYSTEM, which").waitFor();
  await shoot(page, "windows-terminal");
  await part(page, "Files");
  await page.getByText("Loading files…").waitFor({ state: "detached" });
  await shoot(page, "windows-files");
  await part(page, "Services");
  await page.getByText("Print Spooler").waitFor();
  await page
    .getByRole("button", { name: "Restart Print Spooler", exact: true })
    .click();
  await page
    .getByRole("alertdialog")
    .getByRole("button", { name: "Restart Service", exact: true })
    .click();
  await page.getByText("Print Spooler: restarted.").waitFor();
  assert.equal(sent.pop()[2].action, "restart");
  await shoot(page, "windows-services");
  await part(page, "Software");
  await page.getByRole("columnheader", { name: "Publisher" }).waitFor();

  await page
    .getByRole("navigation", { name: "Breadcrumb" })
    .last()
    .getByRole("button", { name: "Devices", exact: true })
    .click();
  await tab(page, "Groups");
  await row(page, "Groups", "Office Laptops").getByText(/^Next/).waitFor();
  await shoot(page, "groups");
  await row(page, "Groups", "Pilot")
    .getByRole("button", { name: /^Set Hours/ })
    .click();
  await page.getByRole("button", { name: "Add Window", exact: true }).click();
  await page.getByRole("button", { name: "Save Hours", exact: true }).click();
  await page.getByRole("dialog").waitFor({ state: "hidden" });
  assert.equal(sent.pop()[2].windows.length, 1);

  await tab(page, "Policies");
  await shoot(page, "policies");
  await row(page, "Policies", "Office Security")
    .getByRole("button", { name: /^Results/ })
    .click();
  const first = page
    .getByRole("table", { name: "Results of Office Security" })
    .getByRole("row")
    .nth(1);
  await first.getByText("Violation").waitFor();
  await shoot(page, "results");
  await page.keyboard.press("Escape");
  await page.getByRole("button", { name: "New Policy", exact: true }).click();
  form = page.getByRole("dialog", { name: "New Policy" });
  await field(form, "Name").fill("Tools");
  await field(form, "Must Be Installed").fill("openssl 3.0.13\nfail2ban");
  await form.getByLabel("Office Laptops").check();
  await shoot(page, "policy");
  await form.getByRole("button", { name: "Save Policy", exact: true }).click();
  await form.waitFor({ state: "hidden" });
  const saved = sent.pop();
  assert.equal(saved[1], "/devices/policies");
  assert.deepEqual(saved[2].groupIds, [office.id]);
  assert.deepEqual(saved[2].spec.required, [
    { name: "openssl", version: "3.0.13" },
    { name: "fail2ban" },
  ]);

  // A patch run keeps the order it was given, and is reviewed first.
  await tab(page, "Patching");
  await shoot(page, "patching");
  await page
    .getByRole("button", { name: "New Patch Run", exact: true })
    .click();
  form = page.getByRole("dialog", { name: "New Patch Run" });
  await field(form, "Name").fill("June");
  await form.getByLabel("Add a group").selectOption(office.id);
  await form.getByLabel("Add a group").selectOption(pilot.id);
  await form
    .getByRole("button", { name: "Move Pilot Up", exact: true })
    .click();
  await shoot(page, "run");
  await form.getByRole("button", { name: "Review", exact: true }).click();
  form = page.getByRole("dialog", { name: "Review June" });
  await form.getByText("2 of 3 devices will be updated").waitFor();
  await shoot(page, "review");
  assert.deepEqual(sent.pop()[2].groupIds, [pilot.id, office.id]);
  await form
    .getByRole("button", { name: "Ask for Approval", exact: true })
    .click();
  await page.getByRole("dialog", { name: "May security updates" }).waitFor();
  assert.equal(sent.pop()[2].digest, "abc");
  await shoot(page, "progress");
  await page.keyboard.press("Escape");

  await tab(page, "Lifecycle");
  await page.getByLabel("Show warranties").selectOption("ending");
  await row(page, "Lifecycle", "laptop-07").getByText("Ends Soon").waitFor();
  const [file] = await Promise.all([
    page.waitForEvent("download"),
    page.getByRole("button", { name: "Download CSV", exact: true }).click(),
  ]);
  const csv = fs.readFileSync(await file.path(), "utf8");
  assert.ok(csv.includes("laptop-07") && !csv.includes("laptop-08"));
  await shoot(page, "lifecycle");

  await tab(page, "Settings");
  await field(page, "Longest Session (Minutes)").fill("45");
  await page
    .getByRole("button", { name: "Save Settings", exact: true })
    .click();
  await page.getByText("Settings saved.").waitFor();
  const put = sent.pop()[2];
  assert.equal(put.assistMinutes, 45);
  assert.ok(!("gatewayProblem" in put));
  await shoot(page, "settings");
  assert.ok((await over(page)) <= 0);
  await context.close();

  // A viewer reads, and is offered nothing that changes anything.
  const viewer = await start(1440, 900, {
    role: "viewer",
    colorScheme: "light",
  });
  await shoot(viewer.page, "viewer-light");
  for (const title of ["Patching", "Settings"])
    assert.equal(
      await viewer.page.getByRole("tab", { name: title, exact: true }).count(),
      0,
      title,
    );
  assert.equal(
    await viewer.page
      .getByRole("button", { name: "Add Device", exact: true })
      .count(),
    0,
  );
  await tab(viewer.page, "Policies");
  assert.equal(
    await viewer.page
      .getByRole("button", { name: "New Policy", exact: true })
      .count(),
    0,
  );
  await viewer.page.goto("http://wmi.test/#Devices?device=" + laptop.id);
  await viewer.page.getByText("Hardware and System").waitFor();
  assert.equal(
    await viewer.page
      .getByRole("button", { name: "Remote Assistance", exact: true })
      .count(),
    0,
  );
  assert.equal(
    await viewer.page
      .getByRole("button", { name: "Read Now", exact: true })
      .count(),
    0,
  );
  await viewer.context.close();

  // Self-service adds one's own workstation, and offers nothing more.
  const own = await start(1440, 900, { role: "operator", selfService: true });
  await own.page
    .getByRole("button", { name: "Add Device", exact: true })
    .click();
  form = own.page.getByRole("dialog", { name: "Add Device" });
  for (const label of ["Profile", "Used By", "Tags"])
    assert.equal(await field(form, label).count(), 0, label);
  assert.equal(await form.getByLabel("Open Terminals").count(), 0);
  await own.context.close();

  const phone = await start(320, 700);
  await shoot(phone.page, "phone");
  const narrow = async (title, go = tab) => {
    await go(phone.page, title);
    await phone.page.waitForTimeout(300);
    assert.ok(
      (await over(phone.page)) <= 0,
      title + " scrolls sideways at 320 px",
    );
  };
  for (const title of [
    "All Devices",
    "Groups",
    "Policies",
    "Patching",
    "Lifecycle",
    "Settings",
  ])
    await narrow(title);
  await phone.page.goto("http://wmi.test/#Devices?device=" + laptop.id);
  await phone.page.getByText("Hardware and System").waitFor();
  for (const title of [
    "Overview",
    "Policies",
    "Software",
    "Network",
    "Services",
    "Remote Assistance",
  ])
    await narrow(title, part);
  await phone.context.close();
  assert.deepEqual(errors, []);
  console.log("ok  devices");
} finally {
  await browser.close();
}
