import { chromium, expect } from "@playwright/test";
import { spawn } from "node:child_process";
import assert from "node:assert/strict";
import { fieldLabel } from "./support.mjs";

// Recovery drills (docs/RECOVERY.md#drills): adding a drill target, Start
// Drill on a published plan with its isolation checks and backups, the drill
// in the run view with its cleanup and measured results, a schedule, and the
// Recovery Drills page. Core, sign-in and the pages are real; Recovery's
// answers are a fixture, since isolation, cleanup, schedules and measuring
// are covered by Go tests. WMI_SCREENSHOTS saves screenshots into that
// directory at 1440 and 390 px wide in the dark theme; 320 px is checked for
// sideways scrolling.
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
      180000,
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
  plan: "ffffffff-0000-4000-8000-000000000001",
  run: "cdcdcdcd-0000-4000-8000-000000000001",
  db: "aaaaaaaa-0000-4000-8000-000000000002",
  scratch: "aaaaaaaa-0000-4000-8000-000000000009",
  target: "dddddddd-0000-4000-8000-000000000001",
  schedule: "eeeeeeee-0000-4000-8000-000000000001",
  policy: "bbbbbbbb-0000-4000-8000-000000000001",
};
const definition = {
  variables: [],
  environments: [],
  stages: [
    {
      id: "stage-1",
      name: "Data",
      steps: [
        {
          id: "db",
          type: "restore",
          title: "Restore orders",
          service: "server:" + ids.db,
          target: ids.db,
          backup: ids.policy,
          restoreMode: "test",
        },
        {
          id: "tell",
          type: "notify",
          title: "Tell the shop team",
          instructions: "The shop is back.",
          dependsOn: ["db"],
        },
      ],
    },
  ],
};
const plan = {
  id: ids.plan,
  name: "Orders",
  description: "Bring the orders data back",
  draft: definition,
  publishedVersion: 3,
  pending: null,
  archived: false,
  archivedAt: null,
  archivedBy: "",
  version: 7,
  createdBy: "recovery-admin",
  createdAt: iso(4000),
  updatedBy: "recovery-admin",
  updatedAt: iso(3000),
  refs: {
    ["service:server:" + ids.db]: { name: "db-01", usable: true },
    ["server:" + ids.db]: { name: "db-01", usable: true },
    ["backup-policy:" + ids.policy]: { name: "Nightly files", usable: true },
  },
  changed: false,
  canEdit: true,
  canManage: true,
};
const catalog = {
  services: [{ id: "server:" + ids.db, name: "db-01", kind: "server" }],
  servers: [
    { id: ids.db, name: "db-01" },
    { id: ids.scratch, name: "scratch-01" },
  ],
  policies: [{ id: ids.policy, name: "Nightly files" }],
  actions: [],
  procedures: [],
  flows: [],
  runbooks: [],
  credentials: [],
  stepTypes: ["manual", "restore", "check", "wait", "approval", "notify"],
};
let target = null;
let schedule = null;
let started = null;
const targetsNow = () => ({
  targets: target ? [target] : [],
  drillTag: "recovery-drill",
  canManage: true,
  canDrill: true,
});
const step = (over) => ({
  stage: "Data",
  stageIndex: 0,
  rollback: false,
  attempt: 1,
  tries: 1,
  owner: "",
  optional: false,
  destructive: false,
  replaces: "",
  link: "",
  doneBy: "",
  startedAt: iso(30),
  finishedAt: iso(5),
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
const result = {
  runId: ids.run,
  planId: ids.plan,
  planName: plan.name,
  target: "Scratch",
  service: "server:" + ids.db,
  name: "db-01",
  counted: true,
  why: "",
  rtoMinutes: 60,
  rtoSeconds: 25 * 60,
  rtoWithin: true,
  rpoMinutes: 240,
  rpoSeconds: 10 * 3600,
  rpoWithin: false,
  method:
    "RTO from the start of the drill to the end of its last step; RPO from the time of the backup restored to the start of the drill. Restore tests on the drill target.",
  at: iso(5),
};
const drill = () => ({
  id: ids.run,
  planId: ids.plan,
  planName: plan.name,
  planVersion: 3,
  state: "succeeded",
  mode: "forward",
  kind: "drill",
  environment: "",
  reason: started?.reason ?? "",
  breakGlass: false,
  startedBy: "recovery-admin",
  createdAt: iso(31),
  startedAt: iso(30),
  finishedAt: iso(5),
  done: 2,
  outcome: "Every step finished.",
  approvalId: "",
  version: 8,
  drillTarget: "Scratch",
  cleanup: "leftovers",
  leftovers: [
    "Restore orders: the restore test's directory could not be removed",
  ],
  results: [result],
  steps: [
    step({
      stepId: "db",
      title: "Restore orders",
      type: "restore",
      state: "succeeded",
      snapshot: "Nightly files, 16 December 02:00",
      message: "Restore test on scratch-01 verified 120 files",
    }),
    step({
      stepId: "tell",
      title: "Tell the shop team",
      type: "notify",
      state: "succeeded",
      message: "Not sent: this is a drill",
      dependsOn: ["db"],
    }),
  ],
  events: [
    {
      id: 1,
      at: iso(31),
      actor: "recovery-admin",
      kind: "run.start",
      stepId: "",
      message: "Started a drill of version 3 on Scratch",
    },
    {
      id: 2,
      at: iso(5),
      actor: "",
      kind: "run.finish",
      stepId: "",
      message: "The drill succeeded",
    },
  ],
  next: {
    kind: "none",
    stepId: "",
    text: "Nothing to do: the drill succeeded.",
  },
  measured: {
    elapsedSeconds: 25 * 60,
    rtoMinutes: 60,
    services: [
      {
        key: "server:" + ids.db,
        name: "db-01",
        rtoMinutes: 60,
        seconds: 25 * 60,
        within: true,
      },
    ],
  },
  hasRollback: false,
  canAct: true,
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
  if (p === "/plans" && m === "GET")
    return json(route, {
      plans: [
        {
          id: plan.id,
          name: plan.name,
          description: plan.description,
          publishedVersion: 3,
          pending: false,
          changed: false,
          archived: false,
          stages: 1,
          steps: 2,
          version: plan.version,
          updatedBy: plan.updatedBy,
          updatedAt: plan.updatedAt,
        },
      ],
      canManage: true,
    });
  if (p === `/plans/${ids.plan}` && m === "GET") return json(route, plan);
  if (p === `/plans/${ids.plan}/versions`) return json(route, { versions: [] });
  if (p === `/plans/${ids.plan}/suggestions`)
    return json(route, { suggestions: [] });
  if (p === "/drill-targets" && m === "GET") return json(route, targetsNow());
  if (p === "/drill-targets" && m === "POST") {
    assert.deepEqual(body, {
      name: "Scratch",
      serverId: ids.scratch,
      enabled: true,
      receivesCredentials: true,
      policyEnv: false,
      version: 0,
    });
    target = {
      id: ids.target,
      name: "Scratch",
      serverId: ids.scratch,
      serverName: "scratch-01",
      enabled: true,
      isolated: true,
      problem: "",
      createdBy: "recovery-admin",
      createdAt: iso(1),
      updatedBy: "recovery-admin",
      updatedAt: iso(1),
      version: 1,
    };
    return json(route, { id: ids.target });
  }
  if (p === "/drill-schedules" && m === "GET")
    return json(route, {
      schedules: schedule ? [schedule] : [],
      canSchedule: true,
    });
  if (p === "/drill-schedules" && m === "POST") {
    assert.equal(body.planId, ids.plan);
    assert.equal(body.targetId, ids.target);
    assert.equal(body.everyDays, 30);
    assert.equal(body.enabled, true);
    schedule = {
      id: ids.schedule,
      planId: ids.plan,
      planName: plan.name,
      targetId: ids.target,
      targetName: "Scratch",
      environment: "",
      everyDays: 30,
      nextAt: body.nextAt,
      enabled: true,
      pausedReason: "",
      runAs: "recovery-admin",
      lastRun: "",
      updatedBy: "recovery-admin",
      updatedAt: iso(0),
      version: 1,
    };
    return json(route, { id: ids.schedule });
  }
  if (p === `/plans/${ids.plan}/drill-preview`) {
    assert.equal(url.searchParams.get("target"), ids.target);
    return json(route, {
      version: 3,
      hash: "sha256:" + "b".repeat(64),
      problems: [],
      isolation: [
        "scratch-01 carries the tag recovery-drill",
        "No service Recovery protects runs on scratch-01",
        "scratch-01 has no recovery objectives",
        "No step of the plan names scratch-01",
      ],
      restores: [
        {
          stepId: "db",
          title: "Restore orders",
          snapshot: "22222222-0000-4000-8000-000000000001",
          label: "Nightly files, 16 December 02:00",
          problem: "",
        },
      ],
      notSent: [{ stepId: "tell", title: "Tell the shop team", note: "" }],
      environments: [],
      canDrill: true,
      activeDrill: "",
    });
  }
  if (p === `/plans/${ids.plan}/drills` && m === "POST") {
    assert.equal(body.version, 3);
    assert.equal(body.hash, "sha256:" + "b".repeat(64));
    assert.equal(body.target, ids.target);
    assert.deepEqual(body.snapshots, {
      db: "22222222-0000-4000-8000-000000000001",
    });
    started = body;
    return json(route, drill(), 201);
  }
  if (p === "/runs" && m === "GET") {
    const kind = url.searchParams.get("kind");
    const r = { ...drill(), steps: 2 };
    return json(route, {
      runs: started && kind !== "live" ? [r] : [],
      canRun: true,
      canDrill: true,
    });
  }
  if (p === `/runs/${ids.run}` && m === "GET") return json(route, drill());
  if (p === "/drill-results")
    return json(route, { results: started ? [result] : [] });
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
    .fill("browser-recovery-drills-2026");
  await page.getByRole("button", { name: "Create workspace" }).first().click();
  await page
    .getByRole("heading", { name: "Operations Overview", exact: true })
    .waitFor();
  await page.route(/\/api\/recovery\//, recoveryAPI);

  // --- Add a drill target ---
  await page.goto(base + "/#Recovery%20drills");
  await page
    .getByRole("heading", { name: "Recovery Drills", level: 1 })
    .waitFor();
  await expect(page.getByText("No Drill Targets")).toBeVisible();
  await page.getByRole("button", { name: "Add Target" }).click();
  const add = page.getByRole("dialog");
  await add.getByLabel(fieldLabel("Name")).fill("Scratch");
  await add.getByLabel(fieldLabel("Server")).selectOption(ids.scratch);
  await add.getByLabel("May Receive Repository Credentials").check();
  await expect(add).toContainText("recovery-drill");
  await add.getByRole("button", { name: "Save Target" }).click();
  await expect(page.getByText("Drill target saved.")).toBeVisible();
  const targets = page.getByRole("table", { name: "Drill targets" });
  await expect(targets).toContainText("scratch-01");
  await expect(targets).toContainText("Set Apart");

  // --- Start Drill from the published plan ---
  await page.goto(base + "/#Recovery%20plans?plan=" + ids.plan);
  await page.getByRole("heading", { name: plan.name, level: 1 }).waitFor();
  await page.getByRole("button", { name: "Start Drill" }).click();
  const start = page.getByRole("dialog");
  const review = start.getByRole("button", { name: "Review Drill" });
  await expect(review).toBeDisabled();
  await start.getByLabel(fieldLabel("Reason")).fill("Quarterly rehearsal");
  await review.click();
  const step = start.getByRole("region", { name: "Review", exact: true });
  await expect(step).toContainText("scratch-01 carries the tag recovery-drill");
  await expect(step).toContainText("Nightly files, 16 December 02:00");
  await expect(step).toContainText("Not sent in a drill: Tell the shop team");
  const go = start.getByRole("button", { name: "Start Drill" });
  await shot("start-drill-desktop");
  await go.click();

  // --- The drill in the run view ---
  await page.getByRole("heading", { name: plan.name, level: 1 }).waitFor();
  assert.equal(started.reason, "Quarterly rehearsal");
  const facts = page.getByRole("region", { name: "Drill", exact: true });
  await expect(facts).toContainText("drill target Scratch");
  await expect(facts).toContainText("Leftovers Found");
  await expect(facts).toContainText("could not be removed");
  const measured = page.getByRole("table", { name: "Measured results" });
  await expect(measured).toContainText("RTO 25 min 0 s, within 60 min");
  await expect(measured).toContainText("RPO 10 h 0 min, over 240 min");
  await expect(measured).toContainText("Restore tests on the drill target");
  await expect(page.getByText("Not sent: this is a drill")).toBeVisible();
  await shot("drill-desktop");

  // --- A schedule and the Recovery Drills page ---
  await page.goto(base + "/#Recovery%20drills");
  await page
    .getByRole("heading", { name: "Recovery Drills", level: 1 })
    .waitFor();
  await page.getByRole("button", { name: "Add Schedule" }).click();
  const sched = page.getByRole("dialog");
  await sched.getByLabel(fieldLabel("Plan")).selectOption(ids.plan);
  await sched.getByLabel("Every").fill("30");
  await expect(sched).toContainText("Drills run as you.");
  await sched.getByRole("button", { name: "Save Schedule" }).click();
  await expect(
    page.getByText("Drill schedule saved. It runs as you."),
  ).toBeVisible();
  await expect(
    page.getByRole("table", { name: "Drill schedules" }),
  ).toContainText("30 days");
  await expect(
    page.getByRole("table", { name: "Recent drills" }),
  ).toContainText(plan.name);
  await expect(
    page.getByRole("table", { name: "Measured results" }),
  ).toContainText("db-01");
  await shot("drills-desktop");

  // --- The run list filters by kind ---
  await page.goto(base + "/#Recovery%20runs");
  await page
    .getByRole("heading", { name: "Recovery Runs", level: 1 })
    .waitFor();
  await expect(page.getByText("· Drill")).toBeVisible();
  await page.getByLabel("Kind").selectOption("live");
  await expect(page.getByText("No Runs")).toBeVisible();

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
    for (const [hash, heading, name] of [
      ["Recovery%20drills", "Recovery Drills", "drills-phone"],
      [`Recovery%20runs?run=${ids.run}`, plan.name, "drill-phone"],
    ]) {
      await p.goto(base + "/#" + hash);
      await p.locator("h1", { hasText: heading }).first().waitFor();
      await p.waitForTimeout(300);
      await noSideways(p, `${name} at ${width} px`);
      if (width === 390) await shot(name, p);
    }
    await phone.close();
  }
  assert.deepEqual(errors, []);
  assert.deepEqual(
    unknown.filter((u) => !u.startsWith("GET /settings")),
    [],
  );
  console.log("recovery drills: ok");
} catch (e) {
  await shot("failure").catch(() => {});
  throw e;
} finally {
  await browser.close();
  if (server) server.kill();
}
