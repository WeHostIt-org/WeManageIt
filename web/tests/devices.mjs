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
const devices = [
  laptop,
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
    const manages = role !== "viewer";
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
  await tab(page, "Policies");
  await page.getByText("Disk encryption").waitFor();
  await tab(page, "Software");
  await page
    .getByRole("searchbox", { name: "Search installed software" })
    .fill("ssl");
  await page.getByText("1 packages.").waitFor();
  await tab(page, "Services and Network");
  await page.getByText("this device does not report it").waitFor();
  await shoot(page, "withheld");

  // Asking, waiting for the person, and opening the screen after the yes.
  await tab(page, "Remote Assistance");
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
      .getByRole("tab", { name: "Remote Assistance", exact: true })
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
  const narrow = async (title) => {
    await tab(phone.page, title);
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
    "Services and Network",
    "Remote Assistance",
  ])
    await narrow(title);
  await phone.context.close();
  assert.deepEqual(errors, []);
  console.log("ok  devices");
} finally {
  await browser.close();
}
