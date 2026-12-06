import { chromium, expect } from "@playwright/test";
import { spawn } from "node:child_process";
import assert from "node:assert/strict";
import { fieldLabel } from "./support.mjs";

// Flow insights against the real server: the time saved setting, the
// Flows list's summary strip and card lines updating live as runs end,
// the period picker, the phone layout, and the Flow Insights dashboard
// template charting the wmi_flow_* metrics from Observe.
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
});
const page = await context.newPage();
const errors = [];
page.on("pageerror", (e) => errors.push(e.message));
const headers = { "X-WMI-Request": "1" };
async function shot(name, fullPage = false) {
  const dir = process.env.WMI_SCREENSHOT_DIR;
  if (dir)
    await page.screenshot({
      path: `${dir}/flow-insights-${name}.png`,
      fullPage,
    });
}
async function call(path, data, method = "POST") {
  const res = await page.request.fetch(base + path, { method, headers, data });
  assert.ok(res.ok(), path + ": " + (await res.text()));
  return res.json();
}
async function until(check, timeout = 60000) {
  const end = Date.now() + timeout;
  for (;;) {
    const value = await check();
    if (value) return value;
    if (Date.now() > end) throw new Error("Timed out waiting");
    await page.waitForTimeout(500);
  }
}
// metric is the value of an instant PromQL query on Observe's metrics.
async function metric(expr) {
  const res = await call("/api/observe/query", {
    from: "now-1h",
    to: "now",
    queries: [
      { refId: "A", datasource: { uid: "wmi-metrics" }, expr, instant: true },
    ],
  });
  const values = [...JSON.stringify(res).matchAll(/"values":\[([^\]]*)\]/g)]
    .flatMap((m) => m[1].split(","))
    .map(Number)
    .filter((v) => Number.isFinite(v) && v < 1e9);
  return values.length ? values[values.length - 1] : undefined;
}
const n = (id, name, type, x, parameters) => ({
  id,
  name,
  type,
  position: [x, 0],
  parameters,
  settings: {},
});
const graph = (next) => ({
  nodes: [n("start", "Start", "trigger.manual", 0), next],
  edges: [{ id: "e1", source: "start", target: next.id }],
  settings: {},
});
const strip = () => page.getByRole("region", { name: "Flow insights" });
const tile = (label) =>
  strip().locator(".fi-tile").filter({ hasText: label }).first();
const card = (name) =>
  page
    .getByRole("complementary", { name: "Flows" })
    .getByRole("button", { name: new RegExp("^" + name) });

try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel(fieldLabel("Username")).fill("insights-admin");
  await page
    .getByLabel(fieldLabel("Password"))
    .fill("browser-insights-password-2026");
  await page.getByRole("button", { name: "Create workspace" }).first().click();
  await page
    .getByRole("heading", { name: "Operations Overview", exact: true })
    .waitFor();
  const restart = await call("/api/flows", {
    name: "Restart Unhealthy Stacks",
    kind: "graph",
    graph: graph(n("pass", "Restart", "core.noop", 280)),
  });
  const certs = await call("/api/flows", {
    name: "Check Certificates",
    kind: "graph",
    graph: graph(
      n("check", "Expiring?", "core.if", 280, {
        condition: "{{ $json.certificate.days < 14 }}",
      }),
    ),
  });
  await call("/api/flows", {
    name: "Draft Flow",
    kind: "graph",
    graph: graph(n("pass", "Nothing", "core.noop", 280)),
  });
  // Observe has the Flows' counters at 0 before they run, so increase()
  // counts the first runs.
  await until(
    async () =>
      (await metric(
        'count(wmi_flow_runs_total{flow=~"Restart Unhealthy Stacks|Check Certificates"})',
      )) === 6,
    90000,
  );

  await page.evaluate(() => (location.hash = "Flows"));
  await strip().waitFor();
  await expect(tile("Runs")).toContainText("0");
  await expect(tile("Time Saved")).toContainText("Set per Flow in Settings");
  await expect(card("Draft Flow")).toContainText("No runs in the last 7 days");

  // Time saved per run is set in Settings, and saves on its own.
  await card("Restart Unhealthy Stacks").click();
  await page.getByRole("tab", { name: "Settings" }).click();
  const minutes = page.getByLabel("Time saved per run");
  await minutes.fill("2.55");
  await minutes.press("Enter");
  await expect(page.getByRole("alert")).toContainText("one decimal place");
  await minutes.fill("5");
  await minutes.press("Enter");
  await expect(
    page.getByRole("status").filter({ hasText: "Saved." }),
  ).toBeVisible();
  const saved = await call(`/api/flows/${restart.id}`, undefined, "GET");
  assert.equal(saved.savedMinutes, 5);
  assert.equal(saved.version, restart.version, "time saved made a version");
  await shot("settings");

  // Runs that end show on the strip and the cards without a reload.
  const runs = [];
  for (let i = 0; i < 3; i++)
    runs.push(
      (await call(`/api/flows/${restart.id}/run`, { version: restart.version }))
        .id,
    );
  runs.push(
    (await call(`/api/flows/${certs.id}/run`, { version: certs.version })).id,
  );
  await expect(tile("Runs")).toContainText("4", { timeout: 60000 });
  await expect(tile("Failed")).toContainText("1");
  await expect(tile("Failed")).toContainText("25%");
  await expect(tile("Time Saved")).toContainText("15 min");
  await expect(tile("Runs")).toContainText("No earlier runs");
  await expect(card("Restart Unhealthy Stacks")).toContainText(
    "3 runs · 0 failed",
  );
  await expect(card("Restart Unhealthy Stacks")).toContainText("15 min saved");
  await expect(card("Check Certificates")).toContainText("1 run · 1 failed");
  await expect(card("Check Certificates")).toContainText("no time saved set");
  await shot("list");

  // The period is a choice, remembered for next time.
  await strip().getByLabel("Insights period").selectOption("24h");
  await expect(card("Draft Flow")).toContainText(
    "No runs in the last 24 hours",
  );
  await page.reload();
  await expect(strip().getByLabel("Insights period")).toHaveValue("24h");
  await expect(tile("Runs")).toContainText("4");

  // Phone: the strip wraps into two columns without overflowing.
  await page.setViewportSize({ width: 390, height: 844 });
  await page.waitForTimeout(500);
  await strip().scrollIntoViewIfNeeded();
  await shot("phone");
  assert.ok(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= window.innerWidth + 1,
    ),
    "The Flows page overflows on a phone",
  );
  await page.setViewportSize({ width: 1440, height: 1000 });

  // The Flow Insights dashboard charts the same runs from Observe.
  await until(
    async () =>
      (await metric(
        "sum(max without(instance) (increase(wmi_flow_runs_total[1h])))",
      )) >= 3.5,
    90000,
  );
  const dash = await call("/api/dashboards", { template: "flow-insights" });
  await page.evaluate(
    (slug) => (location.hash = "dashboard/" + encodeURIComponent(slug)),
    dash.slug,
  );
  const panel = (title) =>
    page.locator(`section[aria-label="${title}"]`).first();
  await panel("Runs").waitFor();
  await expect(panel("Runs")).toContainText("4", { timeout: 60000 });
  await expect(panel("Failure Rate")).toContainText("25");
  await expect(panel("Time Saved")).toContainText("15");
  await expect(panel("Most Failures")).toContainText("Check Certificates");
  await expect(panel("All Flows")).toContainText("Restart Unhealthy Stacks");
  await page.waitForTimeout(1000);
  await shot("dashboard", true);
  assert.deepEqual(errors, []);
  console.log(
    "Flow insights browser checks passed: the time saved setting outside versions, the summary strip and card lines updating live, the period picker, the phone layout, and the Flow Insights dashboard from Observe.",
  );
} catch (e) {
  await shot("failure");
  throw e;
} finally {
  await browser.close();
  server?.kill();
}
