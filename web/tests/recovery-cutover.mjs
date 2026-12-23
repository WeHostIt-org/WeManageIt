import { chromium, expect } from "@playwright/test";
import { spawn } from "node:child_process";
import assert from "node:assert/strict";
import { fieldLabel } from "./support.mjs";

// Recovery cutover and failback (docs/RECOVERY.md#cutover, #failback):
// choosing the records of a cutover step from a provider, Start Run with
// every record's value now and after, the run view with the saved records
// and Revert, and Generate Failback. Core,
// sign-in and the pages are real; Recovery's answers are a fixture, since
// cutovers, their checks and reverts are covered by Go tests.
// WMI_SCREENSHOTS saves screenshots into that directory at 1440 and 390 px
// wide in the dark theme; 320 px is checked for sideways scrolling.
const base = process.env.WMI_BASE_URL;
if (!base) throw new Error("Set WMI_BASE_URL for a disposable test workspace");
const shots = process.env.WMI_SCREENSHOTS;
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
      420000,
    );
    server.on("exit", (code) => {
      clearTimeout(timeout);
      reject(
        new Error(
          `Server exited ${code}: ${output.slice(-1500).replace(/[a-f0-9]{32,}/g, "<hidden>")}`,
        ),
      );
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
  serviceWorkers: "block",
});
const dark = () =>
  localStorage.setItem(
    "wmi.appearance",
    JSON.stringify({ theme: "dark", contrast: "standard", textSize: 16 }),
  );
await context.addInitScript(dark);
const page = await context.newPage();
const errors = [];
page.on("pageerror", (e) => errors.push(e.message));
const shot = async (name, p = page) => {
  if (!shots) return;
  const size = p.viewportSize();
  await p.mouse.move(size.width - 4, size.height - 4);
  await p.screenshot({ path: `${shots}/${name}.png`, fullPage: true });
};

// --- Fixture ---
const now = Date.now();
const iso = (minutesAgo) => new Date(now - minutesAgo * 60e3).toISOString();
const ids = {
  plan: "ffffffff-0000-4000-8000-000000000005",
  failback: "ffffffff-0000-4000-8000-000000000006",
  run: "cdcdcdcd-0000-4000-8000-000000000005",
};
const provider = "dns-example|main";
const providerName = "Example DNS (main)";
const record = {
  zone: "z1",
  zoneName: "example.com",
  id: "r1",
  type: "A",
  name: "app.example.com",
};
const definition = {
  variables: [],
  environments: [],
  stages: [
    {
      id: "stage-1",
      name: "Switch",
      steps: [
        {
          id: "page",
          type: "maintenance",
          title: "Show maintenance page",
          provider,
          maintenance: "on",
          records: [record],
        },
        {
          id: "dns",
          type: "cutover",
          title: "Point app at the recovery site",
          provider,
          records: [{ ...record, to: "203.0.113.20", ttl: 60 }],
          dependsOn: ["page"],
        },
      ],
    },
  ],
};
const plan = {
  id: ids.plan,
  name: "Shop",
  description: "Move the shop to the recovery site",
  draft: definition,
  publishedVersion: 2,
  pending: null,
  archived: false,
  archivedAt: null,
  archivedBy: "",
  version: 4,
  createdBy: "recovery-admin",
  createdAt: iso(4000),
  updatedBy: "recovery-admin",
  updatedAt: iso(3000),
  refs: {
    ["cutover-provider:" + provider]: { name: providerName, usable: true },
  },
  changed: false,
  canEdit: true,
  canManage: true,
};
const catalog = {
  services: [],
  servers: [],
  policies: [],
  actions: [],
  procedures: [],
  flows: [],
  runbooks: [],
  credentials: [],
  stepTypes: ["manual", "check", "wait", "approval", "cutover", "maintenance"],
};
const zones = [
  {
    id: "z1",
    name: "example.com",
    records: [
      {
        id: "r1",
        type: "A",
        name: "app.example.com",
        content: "203.0.113.10",
        ttl: 300,
        outside: true,
      },
      {
        id: "r2",
        type: "A",
        name: "mail.example.com",
        content: "203.0.113.30",
        ttl: 300,
        outside: true,
      },
    ],
  },
];
const saved = {
  ...record,
  from: "203.0.113.10",
  fromTtl: 300,
  to: "203.0.113.20",
  ttl: 60,
  outside: true,
  applied: true,
};
const cutovers = [
  {
    stepId: "page",
    title: "Show maintenance page",
    type: "maintenance",
    provider,
    providerName,
    maintenance: "on",
    records: [{ ...saved, to: "", ttl: 0, applied: false }],
    minutes: 1,
    canRevert: false,
    key: "k-page",
  },
  {
    stepId: "dns",
    title: "Point app at the recovery site",
    type: "cutover",
    provider,
    providerName,
    records: [{ ...saved, applied: false }],
    minutes: 12,
    canRevert: false,
    key: "k-dns",
  },
];
let started = null;
let reverted = null;
let failbackMade = false;
let settings = {
  kinds: ["server"],
  intervalMinutes: 30,
  testDays: 90,
  alertGaps: true,
  alertScore: true,
  publishApproval: false,
  approvalGroups: [],
  selfApproval: false,
  maxPlans: 500,
  runApproval: false,
  maxActiveRuns: 20,
  notifyRuns: true,
  drillTag: "recovery-drill",
  maxDrillMinutes: 240,
  notifyDrills: true,
  cutoverResolvers: ["1.1.1.1", "8.8.8.8", "9.9.9.9"],
  version: 3,
};
const step = (over) => ({
  stage: "Switch",
  stageIndex: 0,
  rollback: false,
  attempt: 1,
  tries: 1,
  owner: "",
  optional: false,
  destructive: true,
  replaces: "",
  link: "",
  doneBy: "",
  retriedBy: "",
  startedAt: iso(20),
  finishedAt: iso(10),
  deadline: null,
  notBefore: null,
  dependsOn: [],
  evidence: [],
  instructions: "",
  canComplete: false,
  skipBy: "",
  snapshot: "",
  stillRunning: false,
  ...over,
});
const run = () => ({
  id: ids.run,
  planId: ids.plan,
  planName: plan.name,
  planVersion: 2,
  state: "succeeded",
  mode: "forward",
  kind: "live",
  environment: "",
  reason: started?.reason ?? "",
  breakGlass: false,
  startedBy: "recovery-admin",
  createdAt: iso(25),
  startedAt: iso(20),
  finishedAt: iso(10),
  done: 2,
  outcome: "Every step finished.",
  approvalId: "a1",
  version: 9,
  steps: [
    step({
      stepId: "page",
      title: "Show maintenance page",
      type: "maintenance",
      state: "succeeded",
      message: "The maintenance page is shown for 1 records",
      cutover: { ...cutovers[0], appliedAt: iso(19), canRevert: !reverted },
    }),
    step({
      stepId: "dns",
      title: "Point app at the recovery site",
      type: "cutover",
      state: "succeeded",
      message: "All 1 records answer their new values",
      dependsOn: ["page"],
      evidence: [
        {
          at: iso(11),
          kind: "check",
          text: "A app.example.com answers 203.0.113.20 from 1.1.1.1, 8.8.8.8, 9.9.9.9",
        },
      ],
      cutover: {
        ...cutovers[1],
        records: [saved],
        appliedAt: iso(18),
        checkedAt: iso(11),
        canRevert: !reverted,
        ...(reverted
          ? { revertedAt: iso(0), revertedBy: "recovery-admin" }
          : {}),
      },
    }),
  ],
  events: [
    {
      id: 1,
      at: iso(25),
      actor: "recovery-admin",
      kind: "run.started",
      stepId: "",
      message: "Started version 2",
    },
  ],
  next: { kind: "none", stepId: "", text: "Nothing to do: the run succeeded." },
  measured: { elapsedSeconds: 600, rtoMinutes: 0, services: [] },
  hasRollback: false,
  canAct: true,
  recordProblem: "",
});
const json = (route, body, status = 200) =>
  route.fulfill({
    status,
    contentType: "application/json",
    body: JSON.stringify(body),
  });
const unknown = [];

async function recoveryAPI(route) {
  const req = route.request();
  const url = new URL(req.url());
  const p = url.pathname.replace(/^\/api\/recovery/, "");
  const m = req.method();
  const body = req.postData() ? JSON.parse(req.postData()) : null;
  if (p === "/catalog") return json(route, catalog);
  if (p === "/cutover-providers")
    return json(route, [
      {
        id: provider,
        name: providerName,
        label: "DNS records",
        maintenance: true,
      },
    ]);
  if (p === `/cutover-providers/${encodeURIComponent(provider)}/records`)
    return json(route, zones);
  if (p === "/plans" && m === "GET")
    return json(route, { plans: [], canManage: true });
  if (p === `/plans/${ids.plan}` && m === "GET") return json(route, plan);
  if (p === `/plans/${ids.failback}` && m === "GET")
    return json(route, {
      ...plan,
      id: ids.failback,
      name: "Failback: Shop",
      publishedVersion: 0,
      description:
        "Failback of Shop (version 2), made by WeManageIt. Check every step before publishing it.",
    });
  if (p.endsWith("/versions")) return json(route, { versions: [] });
  if (p.endsWith("/suggestions")) return json(route, { suggestions: [] });
  if (p === `/plans/${ids.plan}/run-preview`)
    return json(route, {
      version: 2,
      hash: "sha256:" + "c".repeat(64),
      destructive: [
        {
          stepId: "dns",
          title: "Point app at the recovery site",
          replaces: "DNS records app.example.com",
          rollback: false,
        },
      ],
      confirm: plan.name,
      needsApproval: true,
      canBreakGlass: true,
      frozen: false,
      frozenReason: "",
      problems: [],
      activeRun: "",
      environments: [],
      canRun: true,
      restores: [],
      cutovers,
    });
  if (p === `/plans/${ids.plan}/runs` && m === "POST") {
    assert.deepEqual(body.cutovers, { page: "k-page", dns: "k-dns" });
    assert.equal(body.confirm, plan.name);
    started = body;
    return json(route, { ...run(), state: "approval" }, 202);
  }
  if (p === `/plans/${ids.plan}/failback` && m === "POST") {
    failbackMade = true;
    return json(
      route,
      { ...plan, id: ids.failback, name: "Failback: Shop" },
      201,
    );
  }
  if (p === `/runs/${ids.run}` && m === "GET") return json(route, run());
  if (p === `/runs/${ids.run}/steps/dns/revert` && m === "POST") {
    assert.equal(body.reason, "The original site is back");
    reverted = body;
    return json(route, run());
  }
  if (p === "/runs" && m === "GET")
    return json(route, { runs: [], canRun: true, canDrill: true });
  if (p === "/settings" && m === "GET")
    return json(route, { settings, locations: [] });
  if (p === "/settings" && m === "PUT") {
    assert.deepEqual(body.cutoverResolvers, ["1.1.1.1", "9.9.9.9"]);
    settings = { ...body, version: settings.version + 1 };
    return json(route, settings);
  }
  unknown.push(m + " " + p);
  return json(route, { error: "Not found in fixture: " + m + " " + p }, 404);
}

const noSideways = async (p, name) => {
  const wide = await p.evaluate(
    () => document.scrollingElement.scrollWidth - window.innerWidth,
  );
  assert.ok(wide <= 0, `${name} scrolls sideways by ${wide}px`);
};

try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel(fieldLabel("Username")).fill("recovery-admin");
  await page
    .getByLabel(fieldLabel("Password"))
    .fill("browser-recovery-cutover-2026");
  await page.getByRole("button", { name: "Create workspace" }).first().click();
  await page
    .getByRole("heading", { name: "Operations Overview", exact: true })
    .waitFor();
  await page.route(/\/api\/recovery\//, recoveryAPI);

  // --- The cutover step: provider and records ---
  await page.goto(base + "/#Recovery%20plans?plan=" + ids.plan);
  await page.getByRole("heading", { name: plan.name, level: 1 }).waitFor();
  await page
    .getByRole("button", { name: "Edit Point app at the recovery site" })
    .click();
  const edit = page.getByRole("dialog");
  await expect(
    edit.getByLabel(fieldLabel("DNS or Route Provider")),
  ).toHaveValue(provider);
  await expect(edit.getByLabel("New value of app.example.com")).toHaveValue(
    "203.0.113.20",
  );
  await edit.getByRole("button", { name: "Choose Records" }).click();
  await expect(edit.getByText("mail.example.com")).toBeVisible();
  await expect(edit.getByLabel(/app\.example\.com/).first()).toBeVisible();
  await shot("cutover-step-desktop");
  await edit.getByRole("button", { name: "Close" }).click();

  // --- Start Run shows every record now and after ---
  await page.getByRole("button", { name: "Start Run" }).click();
  const start = page.getByRole("dialog");
  await start.getByLabel(fieldLabel("Reason")).fill("Data centre power loss");
  await start.getByRole("button", { name: "Review Run" }).click();
  const traffic = start.getByRole("region", {
    name: "Traffic this run switches",
  });
  await expect(traffic).toContainText("203.0.113.10");
  await expect(traffic).toContainText("203.0.113.20");
  await expect(traffic).toContainText("up to 12 minutes");
  await expect(traffic).toContainText("shows a maintenance page");
  await start.getByLabel(fieldLabel("Type Shop to Confirm")).fill("Shop");
  await shot("start-cutover-desktop");
  await start.getByRole("button", { name: "Start Run" }).click();
  await page.waitForFunction(() => location.hash.includes("Recovery%20runs"));
  assert.equal(started.reason, "Data centre power loss");

  // --- The run: saved records and Revert ---
  await page.goto(base + "/#Recovery%20runs?run=" + ids.run);
  await page.getByRole("heading", { name: plan.name, level: 1 }).waitFor();
  await page
    .getByText("1 record at Example DNS (main) · changed")
    .first()
    .click();
  await expect(page.getByText("answers 203.0.113.20")).toBeVisible();
  await shot("cutover-run-desktop");
  await page.getByRole("button", { name: "Revert" }).nth(1).click();
  const rev = page.getByRole("dialog");
  await expect(rev).toContainText("back to 203.0.113.10");
  const doRevert = rev.getByRole("button", { name: "Revert" });
  await expect(doRevert).toBeDisabled();
  await rev.getByLabel(fieldLabel("Reason")).fill("The original site is back");
  await doRevert.click();
  await expect(page.getByText("The saved values are back.")).toBeVisible();
  assert.ok(reverted);

  // --- Generate Failback ---
  await page.goto(base + "/#Recovery%20plans?plan=" + ids.plan);
  await page.getByRole("heading", { name: plan.name, level: 1 }).waitFor();
  await page.getByRole("button", { name: "Generate Failback" }).click();
  await page
    .getByRole("heading", { name: "Failback: Shop", level: 1 })
    .waitFor();
  assert.ok(failbackMade);

  // --- 390 and 320 px, dark: nothing scrolls sideways ---
  for (const width of [390, 320]) {
    const phone = await browser.newContext({
      viewport: { width, height: 844 },
      storageState: await context.storageState(),
    });
    await phone.addInitScript(dark);
    const p = await phone.newPage();
    p.on("pageerror", (e) => errors.push(e.message));
    await p.route(/\/api\/recovery\//, recoveryAPI);
    await p.goto(base + "/#Recovery%20runs?run=" + ids.run);
    await p.locator("h1", { hasText: plan.name }).first().waitFor();
    await p.waitForTimeout(300);
    await noSideways(p, `cutover run at ${width} px`);
    if (width === 390) await shot("cutover-run-phone", p);
    await p.goto(base + "/#Recovery%20plans?plan=" + ids.plan);
    await p.locator("h1", { hasText: plan.name }).first().waitFor();
    await p.getByRole("button", { name: "Start Run" }).click();
    await p.getByLabel(fieldLabel("Reason")).fill("Data centre power loss");
    await p.getByRole("button", { name: "Review Run" }).click();
    await p
      .getByRole("region", { name: "Traffic this run switches" })
      .waitFor();
    await noSideways(p, `start run at ${width} px`);
    if (width === 390) await shot("start-cutover-phone", p);
    await phone.close();
  }
  assert.deepEqual(errors, []);
  assert.deepEqual(unknown, []);
  console.log("recovery cutover: ok");
} catch (e) {
  await shot("failure").catch(() => {});
  throw e;
} finally {
  await browser.close();
  if (server) server.kill();
}
