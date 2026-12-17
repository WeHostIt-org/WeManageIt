import { chromium, expect } from "@playwright/test";
import { spawn } from "node:child_process";
import assert from "node:assert/strict";
import { fieldLabel } from "./support.mjs";

// Recovery orchestration (docs/RECOVERY.md): the Recovery and Recovery
// Objectives pages, and the Recovery Plans builder: a plan drafted from
// services, a step added, steps moved by keyboard and by drag, a suggestion
// applied, the draft saved, a dry run, versions compared and a publish.
// Core, sign-in and the pages are real; Recovery's answers are a fixture,
// since judging coverage, rights, versions and Approvals are covered by Go
// tests. WMI_SCREENSHOTS saves screenshots into that directory, at desktop
// size and 390 px wide in the dark theme.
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
await context.addInitScript(() =>
  localStorage.setItem(
    "wmi.appearance",
    JSON.stringify({ theme: "dark", contrast: "standard", textSize: 16 }),
  ),
);
const page = await context.newPage();
const errors = [];
page.on("pageerror", (e) => errors.push(e.message));
const shot = async (name, p = page) => {
  if (shots)
    await p.screenshot({ path: `${shots}/${name}.png`, fullPage: true });
};

// --- Fixture ---
const now = Date.now();
const iso = (hoursAgo) => new Date(now - hoursAgo * 3600e3).toISOString();
const ids = {
  app: "aaaaaaaa-0000-4000-8000-000000000001",
  db: "aaaaaaaa-0000-4000-8000-000000000002",
  policy: "bbbbbbbb-0000-4000-8000-000000000001",
  action: "cccccccc-0000-4000-8000-000000000001",
  credential: "dddddddd-0000-4000-8000-000000000001",
};
const finding = (code, message, points, severity = "warning") => ({
  code,
  message,
  points,
  severity,
});
const service = (over) => ({
  objective: null,
  protection: "protected",
  lastCopy: iso(3),
  dataAgeMinutes: 180,
  rpoStatus: "met",
  rtoStatus: "not-measured",
  lastTested: iso(200),
  testStatus: "tested",
  copies: 2,
  sites: ["Site A", "Site B"],
  siteStatus: "offsite",
  site: "Site A",
  protectors: [{ source: "policy", id: ids.policy, name: "Nightly files" }],
  findings: [],
  score: 100,
  ...over,
});
const objective = (key, rpo, rto) => ({
  id: key,
  serviceKey: key,
  rpoMinutes: rpo,
  rtoMinutes: rto,
  site: "Site A",
  notes: "",
  excluded: false,
  version: 1,
  updatedBy: "recovery-admin",
  updatedAt: iso(48),
});
const services = [
  service({
    key: "server:" + ids.app,
    kind: "server",
    name: "app-01",
    serverId: ids.app,
    objective: objective("server:" + ids.app, 1440, 240),
  }),
  service({
    key: "server:" + ids.db,
    kind: "server",
    name: "db-01",
    serverId: ids.db,
    objective: objective("server:" + ids.db, 240, 120),
    dataAgeMinutes: 600,
    rpoStatus: "breached",
    lastTested: null,
    testStatus: "never",
    copies: 1,
    sites: ["Site A"],
    siteStatus: "same-site",
    findings: [
      finding(
        "rpo_breach",
        "The newest copy is 10 h old against an RPO of 4 h",
        40,
      ),
      finding("untested", "Never restore-tested", 30),
      finding("single_copy", "Only one copy", 15),
    ],
    score: 15,
  }),
  service({
    key: "database:" + ids.db + "/orders",
    kind: "database",
    name: "orders",
    serverId: ids.db,
    protection: "unknown",
    why: "The Server did not answer",
    lastCopy: null,
    dataAgeMinutes: null,
    rpoStatus: "unknown",
    testStatus: "unknown",
    copies: 0,
    sites: [],
    siteStatus: "unknown",
    protectors: [{ source: "policy", hidden: true }],
    findings: [
      finding(
        "unknown",
        "Whether it is protected is unknown: the Server did not answer",
        100,
        "critical",
      ),
    ],
    score: 0,
  }),
  service({
    key: "stack:" + ids.app + "/storefront",
    kind: "stack",
    name: "storefront",
    serverId: ids.app,
    findings: [finding("no_objective", "No RPO set", 15, "info")],
    rpoStatus: "not-set",
    score: 85,
  }),
];
const overview = {
  readiness: {
    score: 50,
    services: 4,
    losses: [
      { code: "unknown", label: "Protection unknown", points: 25, services: 1 },
      { code: "rpo_breach", label: "Past the RPO", points: 10, services: 1 },
      {
        code: "untested",
        label: "Never restore-tested",
        points: 7.5,
        services: 1,
      },
      { code: "single_copy", label: "One copy", points: 3.8, services: 1 },
      { code: "no_objective", label: "No RPO set", points: 3.7, services: 1 },
    ],
  },
  counts: {
    services: 4,
    protected: 3,
    partial: 0,
    none: 0,
    unknown: 1,
    stateless: 0,
    excluded: 0,
    rpoBreached: 1,
    rpoNotSet: 1,
    untested: 1,
    singleCopy: 1,
    sameSite: 1,
  },
  collectedAt: iso(0.2),
  stale: false,
  problems: [],
  worst: [services[2], services[1], services[3]],
  canManage: true,
  canConfigure: true,
};
const catalog = {
  services: services.map((s) => ({ id: s.key, name: s.name, kind: s.kind })),
  servers: [
    { id: ids.app, name: "app-01" },
    { id: ids.db, name: "db-01" },
  ],
  policies: [{ id: ids.policy, name: "Nightly files" }],
  actions: [{ id: ids.action, name: "Start storefront" }],
  procedures: [],
  flows: [],
  runbooks: [],
  credentials: [{ id: ids.credential, name: "Orders database login" }],
  stepTypes: [
    "manual",
    "action",
    "procedure",
    "flow",
    "runbook",
    "restore",
    "check",
    "wait",
  ],
};
const refs = {
  ["service:server:" + ids.db]: { name: "db-01", usable: true },
  ["service:database:" + ids.db + "/orders"]: { name: "orders", usable: true },
  ["service:stack:" + ids.app + "/storefront"]: {
    name: "storefront",
    usable: true,
  },
  ["server:" + ids.app]: { name: "app-01", usable: true },
  ["server:" + ids.db]: { name: "db-01", usable: true },
  ["backup-policy:" + ids.policy]: { name: "Nightly files", usable: true },
  ["action:" + ids.action]: { name: "Start storefront", usable: true },
  ["credential:" + ids.credential]: {
    name: "Orders database login",
    usable: true,
  },
};
let plan = null;
const saves = [];
const published = [];
const summary = (p) => ({
  id: p.id,
  name: p.name,
  description: p.description,
  publishedVersion: p.publishedVersion,
  pending: !!p.pending,
  changed: p.changed,
  archived: p.archived,
  stages: p.draft.stages.length,
  steps: p.draft.stages.reduce((n, s) => n + s.steps.length, 0),
  version: p.version,
  updatedBy: p.updatedBy,
  updatedAt: p.updatedAt,
});
const others = [
  {
    id: "eeeeeeee-0000-4000-8000-000000000001",
    name: "Site A power loss",
    description: "Bring the web tier back at Site B",
    publishedVersion: 3,
    pending: false,
    changed: false,
    archived: false,
    stages: 4,
    steps: 11,
    version: 9,
    updatedBy: "recovery-admin",
    updatedAt: iso(72),
  },
];
const json = (route, body, status = 200) =>
  route.fulfill({
    status,
    contentType: "application/json",
    body: JSON.stringify(body),
  });

async function recoveryAPI(route) {
  const req = route.request();
  const url = new URL(req.url());
  const p = url.pathname.replace(/^\/api\/recovery/, "");
  const m = req.method();
  const body = req.postData() ? JSON.parse(req.postData()) : null;
  if (p === "/overview") return json(route, overview);
  if (p === "/services")
    return json(route, {
      services,
      collectedAt: overview.collectedAt,
      stale: false,
      canManage: true,
    });
  if (p === "/catalog") return json(route, catalog);
  if (p === "/plans" && m === "GET")
    return json(route, {
      plans: url.searchParams.get("archived")
        ? []
        : [...others, ...(plan ? [summary(plan)] : [])],
      canManage: true,
    });
  if (p === "/plans" && m === "POST") {
    assert.deepEqual(
      body.services.sort(),
      [
        "database:" + ids.db + "/orders",
        "stack:" + ids.app + "/storefront",
      ].sort(),
    );
    plan = {
      id: "ffffffff-0000-4000-8000-000000000001",
      name: body.name,
      description: body.description,
      draft: {
        variables: [{ name: "domain", value: "shop.example.test" }],
        environments: [
          { name: "Site B", values: { domain: "shop-b.example.test" } },
        ],
        stages: [
          {
            id: "stage-1",
            name: "Data",
            steps: [
              {
                id: "step-1",
                type: "restore",
                title: "Restore orders",
                service: "database:" + ids.db + "/orders",
                target: ids.db,
                backup: ids.policy,
              },
            ],
          },
          {
            id: "stage-2",
            name: "Apps",
            steps: [
              {
                id: "step-2",
                type: "manual",
                title: "Restore storefront",
                service: "stack:" + ids.app + "/storefront",
                target: ids.app,
                instructions: "Restore storefront and confirm it answers.",
              },
            ],
          },
        ],
      },
      publishedVersion: 0,
      pending: null,
      archived: false,
      archivedAt: null,
      archivedBy: "",
      version: 1,
      createdBy: "recovery-admin",
      createdAt: iso(0),
      updatedBy: "recovery-admin",
      updatedAt: iso(0),
      refs,
      changed: true,
      canEdit: true,
      canManage: true,
    };
    return json(route, plan, 201);
  }
  const id = plan?.id;
  if (p === `/plans/${id}` && m === "GET") return json(route, plan);
  if (p === `/plans/${id}` && m === "PUT") {
    assert.equal(body.version, plan.version);
    saves.push(body);
    plan = {
      ...plan,
      name: body.name,
      description: body.description,
      draft: body.definition,
      version: plan.version + 1,
      changed: true,
    };
    return json(route, plan);
  }
  if (p === `/plans/${id}/validate`)
    return json(route, {
      environment: body.environment,
      issues: [
        {
          level: "warning",
          step: "step-1",
          message: "This backup was never restore-tested",
        },
        {
          level: "error",
          step: "step-3",
          message: "Variable port is not defined",
        },
      ],
      errors: 1,
      warnings: 1,
      steps: 3,
    });
  if (p === `/plans/${id}/suggestions`)
    return json(route, {
      suggestions: [
        {
          step: "step-3",
          after: "step-2",
          reason: "storefront depends on orders",
        },
      ],
    });
  if (p === `/plans/${id}/versions`)
    return json(route, {
      versions: published
        .map((v, i) => ({
          version: i + 1,
          changeNote: v,
          publishedBy: "recovery-admin",
          approvedBy: "",
          publishedAt: iso(0),
        }))
        .reverse(),
    });
  if (p === `/plans/${id}/diff`)
    return json(route, {
      changes: [
        { kind: "added", of: "step", id: "step-3", name: "Start the shop" },
      ],
    });
  if (p === `/plans/${id}/publish`) {
    published.push(body.changeNote);
    plan = {
      ...plan,
      publishedVersion: published.length,
      version: plan.version + 1,
      changed: false,
    };
    return json(route, { state: "published", version: published.length });
  }
  return json(route, { error: "Not found in fixture: " + m + " " + p }, 404);
}

try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel(fieldLabel("Username")).fill("recovery-admin");
  await page
    .getByLabel(fieldLabel("Password"))
    .fill("browser-recovery-plans-2026");
  await page.getByRole("button", { name: "Create workspace" }).first().click();
  await page
    .getByRole("heading", { name: "Operations Overview", exact: true })
    .waitFor();
  await page.route(/\/api\/recovery\//, recoveryAPI);

  // --- Recovery and Recovery Objectives ---
  await page.goto(base + "/#Recovery");
  await page
    .locator("h1", { hasText: /^Recovery/ })
    .first()
    .waitFor();
  await expect(page.getByText("Protection unknown")).toBeVisible();
  await shot("recovery-desktop");
  await page.goto(base + "/#Recovery%20objectives");
  await page
    .getByRole("heading", { name: "Recovery Objectives", level: 1 })
    .waitFor();
  await expect(page.getByRole("button", { name: "db-01" })).toBeVisible();
  await shot("objectives-desktop");

  // --- Recovery Plans: a plan from services ---
  await page.goto(base + "/#Recovery%20plans");
  await page
    .getByRole("heading", { name: "Recovery Plans", level: 1 })
    .waitFor();
  await expect(
    page.getByRole("button", { name: "Site A power loss" }),
  ).toBeVisible();
  await shot("plans-desktop");
  await page.getByRole("button", { name: "New Plan" }).click();
  const dialog = page.getByRole("dialog");
  await dialog.getByLabel(fieldLabel("Name")).fill("Orders and storefront");
  await dialog.getByRole("radio", { name: /^Services/ }).check();
  await dialog.getByRole("checkbox", { name: /^orders/ }).check();
  await dialog.getByRole("checkbox", { name: /^storefront/ }).check();
  await shot("plans-new-desktop");
  await dialog.getByRole("button", { name: "Create Plan" }).click();
  await page
    .getByRole("heading", { name: "Orders and storefront", level: 1 })
    .waitFor();

  // Add a step to the second stage.
  await page.getByRole("button", { name: "Add Step" }).nth(1).click();
  const step = page.getByRole("dialog");
  await step.getByLabel("Type", { exact: true }).selectOption("action");
  await step.getByLabel(fieldLabel("Title")).fill("Start the shop");
  await step.getByLabel(fieldLabel("Action")).selectOption(ids.action);
  await step
    .getByLabel("Credential", { exact: true })
    .selectOption(ids.credential);
  await step.getByRole("button", { name: "Add Argument" }).click();
  await step.getByLabel("Argument 1 value").fill("{{vars.domain}}");
  await step.getByRole("button", { name: "Keep Step" }).click();
  await expect(
    page.getByText("Credential: Orders database login"),
  ).toBeVisible();

  // Move by keyboard: Start the shop goes above Restore storefront.
  await page.getByRole("button", { name: "Move Start the shop up" }).focus();
  await page.keyboard.press("Enter");
  const stage2 = page
    .locator(".recovery-plan-steps")
    .nth(1)
    .locator(".recovery-step strong");
  await expect(stage2).toHaveText(["Start the shop", "Restore storefront"]);
  // And back by drag.
  await page
    .locator(".recovery-step", { hasText: "Restore storefront" })
    .dragTo(page.locator(".recovery-step", { hasText: "Start the shop" }));
  await expect(stage2).toHaveText(["Restore storefront", "Start the shop"]);
  // The stage list moves a step to another stage.
  await page.getByLabel("Move Start the shop to stage").selectOption("0");
  await expect(
    page
      .locator(".recovery-plan-steps")
      .nth(0)
      .locator(".recovery-step strong"),
  ).toHaveText(["Restore orders", "Start the shop"]);
  await page.getByLabel("Move Start the shop to stage").selectOption("1");

  // Apply the suggestion, then save.
  await page.getByRole("button", { name: "Apply" }).click();
  await expect(page.getByText("Waits for Restore storefront")).toBeVisible();
  await page.getByRole("button", { name: "Save Draft" }).click();
  await expect(page.getByText("Draft saved.")).toBeVisible();
  const saved = saves.at(-1).definition;
  const shop = saved.stages[1].steps.find((s) => s.title === "Start the shop");
  assert.deepEqual(shop.dependsOn, ["step-2"]);
  assert.equal(shop.credential, ids.credential);
  assert.equal(shop.instructions, undefined);

  // Dry run in an environment.
  await page.getByLabel("Environment", { exact: true }).selectOption("Site B");
  await page.getByRole("button", { name: "Run Dry Run" }).click();
  await expect(page.getByText("Variable port is not defined")).toBeVisible();
  await expect(
    page.locator(".recovery-issues").getByText("Error", { exact: true }),
  ).toBeVisible();
  await shot("plan-editor-desktop");

  // Publish and compare.
  await page.getByRole("button", { name: "Publish" }).click();
  await page
    .getByRole("dialog")
    .getByLabel("Change Note")
    .fill("First version");
  await page
    .getByRole("dialog")
    .getByRole("button", { name: "Publish" })
    .click();
  await expect(page.getByText("Version 1 published.")).toBeVisible();
  await page.getByRole("button", { name: "Compare With Draft" }).click();
  await expect(page.getByText("Step Start the shop added")).toBeVisible();

  // --- 390 px, dark: nothing scrolls sideways ---
  const phone = await browser.newContext({
    viewport: { width: 390, height: 844 },
    storageState: await context.storageState(),
  });
  await phone.addInitScript(() =>
    localStorage.setItem(
      "wmi.appearance",
      JSON.stringify({ theme: "dark", contrast: "standard", textSize: 16 }),
    ),
  );
  const p = await phone.newPage();
  p.on("pageerror", (e) => errors.push(e.message));
  await p.route(/\/api\/recovery\//, recoveryAPI);
  for (const [hash, heading, name] of [
    ["Recovery", "Recovery", "recovery-phone"],
    ["Recovery%20objectives", "Recovery Objectives", "objectives-phone"],
    ["Recovery%20plans", "Recovery Plans", "plans-phone"],
    [
      `Recovery%20plans?plan=${plan.id}`,
      "Orders and storefront",
      "plan-editor-phone",
    ],
  ]) {
    await p.goto(base + "/#" + hash);
    await p.locator("h1", { hasText: heading }).first().waitFor();
    await p.waitForTimeout(300);
    const wide = await p.evaluate(
      () => document.scrollingElement.scrollWidth - window.innerWidth,
    );
    assert.ok(wide <= 0, `${name} scrolls sideways by ${wide}px`);
    await shot(name, p);
  }
  await phone.close();
  assert.deepEqual(errors, []);
  console.log(
    "Recovery browser checks passed: readiness, objectives, a plan from services, a step added, moves by keyboard, drag and stage list, a suggestion applied, saving, a dry run, publishing, comparing, and the 390 px layout in the dark theme.",
  );
} catch (e) {
  await shot("failure").catch(() => {});
  throw e;
} finally {
  await browser.close();
  server?.kill();
}
