import { chromium, expect } from "@playwright/test";
import { spawn } from "node:child_process";
import assert from "node:assert/strict";
import { fieldLabel, createWorkspace } from "./support.mjs";

// Recovery runs (docs/RECOVERY.md#running-a-plan): Start Run on a published
// plan with a destructive step, the live run view with its next thing to do,
// times against the RTO, timeline and record, completing a manual step, and
// the run list. Core, sign-in and the pages are real; Recovery's answers are
// a fixture, since the engine, rights, fences and edition limits are covered
// by Go tests with fake executors. WMI_SCREENSHOTS saves screenshots into that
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
  // Keep the pointer off the sidebar, so its flyout does not cover the page.
  const size = p.viewportSize();
  await p.mouse.move(size.width - 4, size.height - 4);
  await p.screenshot({ path: `${shots}/${name}.png`, fullPage: true });
};

// --- Fixture ---
const now = Date.now();
const iso = (minutesAgo) => new Date(now - minutesAgo * 60e3).toISOString();
const ids = {
  plan: "ffffffff-0000-4000-8000-000000000001",
  run: "abababab-0000-4000-8000-000000000001",
  app: "aaaaaaaa-0000-4000-8000-000000000001",
  db: "aaaaaaaa-0000-4000-8000-000000000002",
  policy: "bbbbbbbb-0000-4000-8000-000000000001",
  picture: "dddddddd-0000-4000-8000-000000000001",
  hidden: "dddddddd-0000-4000-8000-000000000002",
};
const definition = {
  variables: [],
  environments: [],
  stages: [
    {
      id: "stage-1",
      name: "Data",
      owner: "dba",
      steps: [
        {
          id: "db",
          type: "restore",
          title: "Restore orders",
          service: "server:" + ids.db,
          target: ids.db,
          backup: ids.policy,
          restoreMode: "replace",
          replaces: "The orders data on db-01",
        },
      ],
    },
    {
      id: "stage-2",
      name: "Apps",
      steps: [
        {
          id: "app",
          type: "manual",
          title: "Restore storefront",
          service: "server:" + ids.app,
          owner: "recovery-admin",
          instructions: "Start storefront and confirm it answers.",
        },
        {
          id: "tell",
          type: "notify",
          title: "Tell the shop team",
          instructions: "The shop is back.",
          dependsOn: ["app"],
        },
      ],
    },
  ],
};
const refs = {
  ["service:server:" + ids.app]: { name: "app-01", usable: true },
  ["service:server:" + ids.db]: { name: "db-01", usable: true },
  ["server:" + ids.app]: { name: "app-01", usable: true },
  ["server:" + ids.db]: { name: "db-01", usable: true },
  ["backup-policy:" + ids.policy]: { name: "Nightly files", usable: true },
};
const plan = {
  id: ids.plan,
  name: "Orders and storefront",
  description: "Bring the shop back",
  draft: definition,
  publishedVersion: 2,
  pending: null,
  archived: false,
  archivedAt: null,
  archivedBy: "",
  version: 7,
  createdBy: "recovery-admin",
  createdAt: iso(4000),
  updatedBy: "recovery-admin",
  updatedAt: iso(3000),
  refs,
  changed: false,
  canEdit: true,
  canManage: true,
};
const catalog = {
  services: [
    { id: "server:" + ids.app, name: "app-01", kind: "server" },
    { id: "server:" + ids.db, name: "db-01", kind: "server" },
  ],
  servers: [
    { id: ids.app, name: "app-01" },
    { id: ids.db, name: "db-01" },
  ],
  policies: [{ id: ids.policy, name: "Nightly files" }],
  actions: [],
  procedures: [],
  flows: [],
  runbooks: [],
  credentials: [],
  stepTypes: [
    "manual",
    "action",
    "procedure",
    "flow",
    "runbook",
    "restore",
    "check",
    "wait",
    "approval",
    "notify",
  ],
};
const step = (over) => ({
  stage: "Data",
  stageIndex: 0,
  rollback: false,
  state: "pending",
  attempt: 0,
  tries: 1,
  owner: "",
  optional: false,
  destructive: false,
  replaces: "",
  message: "",
  link: "",
  doneBy: "",
  startedAt: null,
  finishedAt: null,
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
let started = null;
let completed = null;
const runNow = () => {
  const done = !!completed;
  return {
    id: ids.run,
    planId: ids.plan,
    planName: plan.name,
    planVersion: 2,
    state: done ? "succeeded" : "running",
    mode: "forward",
    environment: "",
    reason: started?.reason ?? "",
    breakGlass: false,
    startedBy: "recovery-admin",
    createdAt: iso(42),
    startedAt: iso(41),
    finishedAt: done ? iso(0) : null,
    done: done ? 3 : 1,
    outcome: done ? "Every step finished." : "",
    approvalId: "",
    version: done ? 9 : 6,
    steps: [
      step({
        stepId: "db",
        title: "Restore orders",
        type: "restore",
        state: "succeeded",
        attempt: 1,
        owner: "dba",
        destructive: true,
        replaces: "The orders data on db-01",
        snapshot: "Nightly files, 16 December 02:00",
        message: "Restore over the original location finished",
        link: "#Executions?job=11111111-0000-4000-8000-000000000001",
        startedAt: iso(41),
        finishedAt: iso(17),
        evidence: [
          {
            at: iso(40),
            kind: "safety-backup",
            text: "Safety backup finished",
            link: "#Executions?job=11111111-0000-4000-8000-000000000002",
          },
          {
            at: iso(30),
            kind: "restore",
            text: "Restore over the original location queued",
            link: "#Executions?job=11111111-0000-4000-8000-000000000001",
          },
          {
            at: iso(17),
            kind: "monitor",
            text: "Storefront is up (420 ms)",
            link: "#monitor/cccccccc-0000-4000-8000-000000000001",
            picture: ids.picture,
          },
          {
            at: iso(17),
            kind: "monitor",
            text: "Checkout is up (1800 ms)",
            link: "#monitor/cccccccc-0000-4000-8000-000000000002",
            picture: ids.hidden,
          },
        ],
      }),
      step({
        stepId: "app",
        title: "Restore storefront",
        type: "manual",
        stage: "Apps",
        stageIndex: 1,
        state: done ? "succeeded" : "waiting",
        attempt: 1,
        owner: "recovery-admin",
        message: done ? "Done: storefront answers" : "Waits for recovery-admin",
        doneBy: done ? "recovery-admin" : "",
        startedAt: iso(17),
        finishedAt: done ? iso(1) : null,
        instructions: "Start storefront and confirm it answers.",
        canComplete: !done,
      }),
      step({
        stepId: "tell",
        title: "Tell the shop team",
        type: "notify",
        stage: "Apps",
        stageIndex: 1,
        state: done ? "succeeded" : "pending",
        attempt: done ? 1 : 0,
        dependsOn: ["app"],
        finishedAt: done ? iso(0) : null,
      }),
    ],
    events: [
      {
        id: 1,
        at: iso(42),
        actor: "recovery-admin",
        kind: "run.start",
        stepId: "",
        message: "Started version 2: " + (started?.reason ?? ""),
      },
      {
        id: 2,
        at: iso(41),
        actor: "",
        kind: "step.start",
        stepId: "db",
        message: "Restore orders started",
      },
      {
        id: 3,
        at: iso(17),
        actor: "",
        kind: "step.succeeded",
        stepId: "db",
        message: "Restore orders succeeded",
      },
      ...(done
        ? [
            {
              id: 4,
              at: iso(1),
              actor: "recovery-admin",
              kind: "step.complete",
              stepId: "app",
              message: "Restore storefront done: storefront answers",
            },
            {
              id: 5,
              at: iso(0),
              actor: "",
              kind: "run.finish",
              stepId: "",
              message: "The run succeeded",
            },
          ]
        : []),
    ],
    next: done
      ? { kind: "none", stepId: "", text: "Nothing to do: the run succeeded." }
      : {
          kind: "complete",
          stepId: "app",
          text: "Restore storefront waits for recovery-admin to mark it done.",
        },
    measured: {
      elapsedSeconds: done ? 41 * 60 : 41 * 60,
      rtoMinutes: 120,
      services: [
        {
          key: "server:" + ids.db,
          name: "db-01",
          rtoMinutes: 120,
          seconds: 24 * 60,
          within: true,
        },
        {
          key: "server:" + ids.app,
          name: "app-01",
          rtoMinutes: 30,
          seconds: done ? 40 * 60 : null,
          within: done ? false : null,
        },
      ],
    },
    hasRollback: false,
    canAct: true,
  };
};
const summaryOf = (r) => ({ ...r, steps: r.steps.length });
const json = (route, body, status = 200) =>
  route.fulfill({
    status,
    contentType: "application/json",
    body: JSON.stringify(body),
  });
let picture;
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
          publishedVersion: 2,
          pending: false,
          changed: false,
          archived: false,
          stages: 2,
          steps: 3,
          version: plan.version,
          updatedBy: plan.updatedBy,
          updatedAt: plan.updatedAt,
        },
      ],
      canManage: true,
    });
  if (p === `/plans/${ids.plan}` && m === "GET") return json(route, plan);
  if (p === `/plans/${ids.plan}/versions`)
    return json(route, {
      versions: [2, 1].map((v) => ({
        version: v,
        changeNote: "Version " + v,
        publishedBy: "recovery-admin",
        approvedBy: "",
        publishedAt: iso(3000 + v),
      })),
    });
  if (p === `/plans/${ids.plan}/suggestions`)
    return json(route, { suggestions: [] });
  if (p === `/plans/${ids.plan}/run-preview`)
    return json(route, {
      version: 2,
      hash: "sha256:" + "a".repeat(64),
      destructive: [
        {
          stepId: "db",
          title: "Restore orders",
          replaces: "The orders data on db-01",
          rollback: false,
        },
      ],
      confirm: plan.name,
      needsApproval: false,
      canBreakGlass: true,
      frozen: false,
      frozenReason: "",
      problems: [],
      activeRun: "",
      environments: [],
      restores: [
        {
          stepId: "db",
          title: "Restore orders",
          snapshot: "22222222-0000-4000-8000-000000000001",
          label: "Nightly files, 16 December 02:00",
          problem: "",
        },
      ],
      canRun: true,
    });
  if (p === `/plans/${ids.plan}/runs` && m === "POST") {
    assert.equal(body.version, 2);
    assert.equal(body.hash, "sha256:" + "a".repeat(64));
    assert.equal(body.confirm, plan.name);
    assert.equal(body.breakGlass, false);
    assert.deepEqual(body.snapshots, {
      db: "22222222-0000-4000-8000-000000000001",
    });
    started = body;
    return json(route, runNow(), 201);
  }
  if (p === "/runs" && m === "GET") {
    const r = runNow();
    return json(route, {
      runs:
        url.searchParams.get("active") && r.state === "succeeded"
          ? []
          : [summaryOf(r)],
    });
  }
  if (p === `/runs/${ids.run}` && m === "GET") return json(route, runNow());
  if (p === `/runs/${ids.run}/pictures/${ids.picture}`)
    return route.fulfill({ contentType: "image/jpeg", body: picture });
  if (p === `/runs/${ids.run}/pictures/${ids.hidden}`)
    return json(route, { error: "You need write permission" }, 403);
  if (p === `/runs/${ids.run}/steps/app/complete` && m === "POST") {
    assert.equal(body.outcome, "done");
    assert.equal(body.note, "storefront answers");
    completed = body;
    return json(route, runNow());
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
  picture = await page.screenshot({ type: "jpeg" });
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel(fieldLabel("Username")).fill("recovery-admin");
  await page
    .getByLabel(fieldLabel("Password"))
    .fill("browser-recovery-runs-2026");
  await createWorkspace(page);
  await page.route(/\/api\/recovery\//, recoveryAPI);

  // --- Start Run from the published plan ---
  await page.goto(base + "/#Recovery%20plans?plan=" + ids.plan);
  await page.getByRole("heading", { name: plan.name, level: 1 }).waitFor();
  await page.getByRole("button", { name: "Start Run" }).click();
  const start = page.getByRole("dialog");
  await start.getByLabel(fieldLabel("Reason")).fill("Site A lost power");
  await start.getByRole("button", { name: "Review Run" }).click();
  const review = start.getByRole("region", { name: "Review", exact: true });
  await expect(review).toContainText("The orders data on db-01");
  const go = start.getByRole("button", { name: "Start Run" });
  await expect(go).toBeDisabled();
  await start
    .getByLabel(fieldLabel(`Type ${plan.name} to Confirm`))
    .fill(plan.name);
  await shot("start-run-desktop");
  await go.click();

  // --- The live run view ---
  await page.getByRole("heading", { name: plan.name, level: 1 }).waitFor();
  assert.equal(started.reason, "Site A lost power");
  const next = page.getByRole("region", { name: "Next thing to do" });
  await expect(next).toContainText(
    "Restore storefront waits for recovery-admin",
  );
  await expect(page.getByText("within the RTO of 120 min")).toBeVisible();
  await expect(page.getByText("Safety backup finished")).toBeVisible();
  await expect(
    page.getByText("Restores Nightly files, 16 December 02:00"),
  ).toBeVisible();
  // A check step's picture shows with its evidence; one that needs a right
  // the person lacks says so instead.
  const seen = page.getByRole("img", { name: "Page seen by Restore orders" });
  await seen.first().scrollIntoViewIfNeeded();
  await expect
    .poll(() => seen.evaluateAll((l) => l.map((i) => i.naturalWidth > 0)))
    .toEqual([true]);
  await expect(page.getByText("You cannot see this picture.")).toHaveCount(1);
  await expect(
    page.getByRole("list", { name: "Run record" }).getByRole("listitem"),
  ).toHaveCount(3);
  await shot("run-desktop");

  // Complete the manual step from the next thing to do.
  await next.getByRole("button", { name: "Complete Step" }).click();
  const done = page.getByRole("dialog");
  await expect(done).toContainText("Start storefront and confirm it answers.");
  await done.getByRole("radio", { name: "Done", exact: true }).check();
  await done.getByLabel("Note").fill("storefront answers");
  await done.getByRole("button", { name: "Record Outcome" }).click();
  await expect(page.getByText("Step recorded.")).toBeVisible();
  await expect(next).toContainText("Nothing to do: the run succeeded.");
  await expect(page.getByText("over the RTO of 30 min")).toBeVisible();
  await shot("run-done-desktop");

  // --- The run list ---
  await page.goto(base + "/#Recovery%20runs");
  await page
    .getByRole("heading", { name: "Recovery Runs", level: 1 })
    .waitFor();
  await expect(page.getByRole("button", { name: plan.name })).toBeVisible();
  await shot("runs-desktop");
  await page.getByRole("checkbox", { name: "Only Active Runs" }).check();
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
      ["Recovery%20runs", "Recovery Runs", "runs-phone"],
      [`Recovery%20runs?run=${ids.run}`, plan.name, "run-phone"],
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
  console.log("recovery runs: ok");
} catch (e) {
  await shot("failure").catch(() => {});
  throw e;
} finally {
  await browser.close();
  if (server) server.kill();
}
