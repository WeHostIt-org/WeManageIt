import { chromium, expect } from "@playwright/test";
import { spawn } from "node:child_process";
import assert from "node:assert/strict";
import { fieldLabel } from "./support.mjs";
// Recovery reports (docs/RECOVERY.md#quarterly-report): the quarter's
// summary, gaps, trend and services, the PDF and CSV links, choosing a
// quarter and recording the report as Compliance evidence. Core, sign-in
// and the pages are real; Recovery's and Compliance's answers are a fixture,
// since the report itself is covered by Go tests. WMI_SCREENSHOTS saves
// screenshots into that directory at 1440 and 390 px wide in the dark
// theme; 320 px is checked for sideways scrolling.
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
const now = new Date();
const quarter = `${now.getUTCFullYear()}-Q${Math.floor(now.getUTCMonth() / 3) + 1}`;
const iso = (minutesAgo) =>
  new Date(now.getTime() - minutesAgo * 60e3).toISOString();
const runId = "cdcdcdcd-0000-4000-8000-000000000001";
const report = (q) => ({
  quarter: q,
  from: iso(60 * 24 * 30),
  to: iso(-60 * 24 * 60),
  generatedAt: iso(0),
  generatedBy: "recovery-admin",
  summary: {
    drills: 3,
    drillsSucceeded: 2,
    drillsFailed: 1,
    liveRuns: 1,
    results: 4,
    withinRto: 3,
    overRto: 1,
    withinRpo: 2,
    overRpo: 2,
    servicesDrilled: 2,
    servicesWithObjectives: 3,
    recordProblems: 0,
  },
  services: [
    {
      service: "server:aaaaaaaa-0000-4000-8000-000000000002",
      name: "db-01",
      rtoMinutes: 60,
      rpoMinutes: 240,
      drills: 3,
      medianRtoSeconds: 1500,
      worstRtoSeconds: 4200,
      medianRpoSeconds: 7200,
      worstRpoSeconds: 36000,
      withinRto: false,
      withinRpo: false,
      lastDrilledAt: iso(60),
    },
    {
      service: "compose:shop",
      name: "shop",
      rtoMinutes: 0,
      rpoMinutes: 0,
      drills: 1,
      medianRtoSeconds: 600,
      worstRtoSeconds: 600,
      medianRpoSeconds: null,
      worstRpoSeconds: null,
      withinRto: null,
      withinRpo: null,
      lastDrilledAt: iso(120),
    },
  ],
  gaps: [
    {
      kind: "over-rto",
      subject: "db-01",
      text: "The longest recovery took 1 h 10 min, over its RTO of 60 min.",
      runId,
    },
    {
      kind: "not-drilled",
      subject: "web-01",
      text: "Has objectives, but no counted drill measured it this quarter.",
    },
    {
      kind: "no-objective",
      subject: "shop",
      text: "Drilled without an RTO or RPO to measure against.",
    },
  ],
  trend: [q, "2026-Q2", "2026-Q1", "2025-Q4"].map((t, i) => ({
    quarter: t,
    drills: 3 - Math.min(i, 2),
    results: 4 - i,
    withinRto: 3 - i,
    withinRpo: Math.min(2, 4 - i),
    judgedRto: 4 - i,
    judgedRpo: 4 - i,
    medianRtoSeconds: 1500 + i * 300,
    medianRpoSeconds: 7200,
  })),
  runs: [
    {
      id: runId,
      planName: "Orders",
      kind: "drill",
      state: "failed",
      startedAt: iso(200),
      finishedAt: iso(130),
      startedBy: "recovery-admin",
    },
  ],
  truncated: true,
  drillsOnly: false,
  links: [
    {
      kind: "Documentation",
      title: "Orders runbook",
      link: "#docs/ops/recovery/orders.md",
    },
  ],
});
const json = (route, body, status = 200) =>
  route.fulfill({
    status,
    contentType: "application/json",
    body: JSON.stringify(body),
  });
const unknown = [];
let recorded = null;
const asked = [];

async function fixtureAPI(route) {
  const req = route.request();
  const url = new URL(req.url());
  const p = url.pathname.replace(/^\/api/, "");
  const m = req.method();
  if (p === "/recovery/reports/quarter" && m === "GET") {
    const q = url.searchParams.get("quarter");
    asked.push(q);
    return json(route, report(q));
  }
  if (p === "/recovery/reports/quarter/evidence" && m === "POST") {
    recorded = JSON.parse(req.postData());
    return json(route, recorded);
  }
  if (p === "/compliance/frameworks")
    return json(route, [{ id: "iso27001", name: "ISO/IEC 27001" }]);
  if (p === "/compliance/frameworks/iso27001")
    return json(route, {
      id: "iso27001",
      name: "ISO/IEC 27001",
      controls: [
        {
          control: "A.5.30",
          title: "ICT readiness for business continuity",
          manual: true,
        },
      ],
    });
  unknown.push(m + " " + p);
  return json(route, { error: "Not found in fixture: " + m + " " + p }, 404);
}
const fixtured = /\/api\/(recovery\/reports|compliance\/frameworks)/;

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
    .fill("browser-recovery-reports-2026");
  await page.getByRole("button", { name: "Create workspace" }).first().click();
  await page
    .getByRole("heading", { name: "Operations Overview", exact: true })
    .waitFor();
  await page.route(fixtured, fixtureAPI);

  // --- The quarter's report ---
  await page.goto(base + "/#Recovery%20reports");
  await page
    .getByRole("heading", { name: "Recovery Reports", level: 1 })
    .waitFor();
  await expect(page.getByText("3 ended, 2 succeeded")).toBeVisible();
  await expect(page.getByText(/^Truncated:/)).toBeVisible();
  await expect(page.getByText("3 of 4")).toBeVisible();
  await expect(page.getByText("Over RTO")).toBeVisible();
  await expect(page.getByText("Not Drilled")).toBeVisible();
  const services = page.getByRole("table", {
    name: "Measured times by service",
  });
  await expect(services).toContainText("db-01");
  await expect(services).toContainText("Missed");
  await expect(services).toContainText("Not Judged");
  await expect(
    page.getByRole("table", { name: "Trend over four quarters" }),
  ).toContainText("75%");
  await expect(
    page.getByRole("link", { name: "Orders runbook" }),
  ).toHaveAttribute("href", "#docs/ops/recovery/orders.md");
  await expect(
    page.getByRole("link", { name: "Download PDF" }),
  ).toHaveAttribute(
    "href",
    `/api/recovery/reports/quarter?quarter=${quarter}&format=pdf`,
  );
  await shot("reports-desktop");

  // --- Another quarter ---
  const previous = await page
    .getByLabel(fieldLabel("Quarter"))
    .locator("option")
    .nth(1)
    .getAttribute("value");
  await page.getByLabel(fieldLabel("Quarter")).selectOption(previous);
  await expect(page).toHaveURL(new RegExp(`quarter=${previous}`));
  await expect.poll(() => asked.at(-1)).toBe(previous);
  await page.getByLabel(fieldLabel("Quarter")).selectOption(quarter);

  // --- Record as Compliance evidence ---
  await page.getByRole("button", { name: "Record As Evidence" }).click();
  const dialog = page.getByRole("dialog");
  const save = dialog.getByRole("button", { name: "Record Evidence" });
  await expect(save).toBeDisabled();
  await dialog.getByLabel(fieldLabel("Framework")).selectOption("iso27001");
  await dialog.getByLabel(fieldLabel("Control")).selectOption("A.5.30");
  await shot("record-evidence-desktop");
  await save.click();
  await expect(
    page.getByText(`Recorded the ${quarter} report as evidence of A.5.30.`),
  ).toBeVisible();
  assert.deepEqual(recorded, {
    quarter,
    framework: "iso27001",
    control: "A.5.30",
  });

  // --- 390 and 320 px, dark: nothing scrolls sideways ---
  for (const width of [390, 320]) {
    const phone = await browser.newContext({
      viewport: { width, height: 844 },
      storageState: await context.storageState(),
    });
    await phone.addInitScript(dark);
    const p = await phone.newPage();
    p.on("pageerror", (e) => errors.push(e.message));
    await p.route(fixtured, fixtureAPI);
    await p.goto(base + "/#Recovery%20reports");
    await p.locator("h1", { hasText: "Recovery Reports" }).first().waitFor();
    await p.getByText("3 ended, 2 succeeded").waitFor();
    await noSideways(p, `reports at ${width} px`);
    if (width === 390) await shot("reports-phone", p);
    await phone.close();
  }
  assert.deepEqual(errors, []);
  assert.deepEqual(unknown, []);
  console.log("recovery reports: ok");
} catch (e) {
  await shot("failure").catch(() => {});
  throw e;
} finally {
  await browser.close();
  if (server) server.kill();
}
