import { chromium, expect } from "@playwright/test";
import { spawn } from "node:child_process";
import assert from "node:assert/strict";
import { fieldLabel } from "./support.mjs";

// Durable workflows against the real server with Deno (set DENO_BIN for the
// server): the editor type-checks the ./workflow.ts import, a workflow
// Action shows as one, a run opens its live diagram with the parallel
// calls, an Action call and a sleep, a call's result, the finished result,
// the workflow runs table, cancelling a sleeping run and the phone layout.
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
const page = await browser.newPage({ viewport: { width: 1440, height: 1000 } });
const errors = [];
page.on("pageerror", (e) => errors.push(e.message));
const headers = { "X-WMI-Request": "1" };
async function shot(name) {
  const dir = process.env.WMI_SCREENSHOT_DIR;
  if (dir)
    await page.screenshot({
      path: `${dir}/workflows-${name}.png`,
      fullPage: true,
    });
}
async function post(path, data, method = "POST") {
  const res = await page.request.fetch(base + path, { method, headers, data });
  assert.ok(res.ok(), path + ": " + (await res.text()));
  return res.json();
}
async function openAction(name) {
  await page.evaluate(() => (location.hash = "Actions"));
  // Narrow screens show one region at a time.
  const scripts = page
    .getByRole("tablist", { name: "Workspace regions" })
    .getByRole("tab", { name: "Scripts" });
  if (await scripts.isVisible()) await scripts.click();
  await page
    .getByRole("navigation", { name: "Scripts" })
    .getByRole("button", { name: new RegExp(name) })
    .click();
}
// Workflow runs are listed in the results drawer's history.
async function workflowRuns() {
  const results = page.getByRole("region", { name: "Test results" });
  const views = page.getByRole("tablist", { name: "Workspace regions" });
  if (await views.isVisible())
    await views.getByRole("tab", { name: "Results" }).click();
  await results.getByRole("tab", { name: /History/ }).click();
  return results.getByRole("region", { name: "Workflow runs" });
}
async function run(name) {
  await page.getByRole("button", { name: "Run deployed" }).click();
  await page
    .locator("dialog", { hasText: "Run " + name })
    .getByRole("button", { name: "Run", exact: true })
    .click();
}
const runView = () => page.locator("dialog", { hasText: "Workflow run:" });
const graph = () => runView().getByRole("region", { name: "Run graph" });
const script = [
  'import { action, sleep, step, task } from "./workflow.ts";',
  "",
  'const square = task("square", (n: number) => n * n);',
  "",
  "export async function main() {",
  '  const seed = await step("seed", () => 3);',
  "  const squares = await Promise.all([square(seed), square(seed + 1)]);",
  '  const doubled = await action("double", { n: squares[0] + squares[1] });',
  "  await sleep(1);",
  "  return { squares, doubled };",
  "}",
  "",
].join("\n");
try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel(fieldLabel("Username")).fill("workflow-admin");
  await page
    .getByLabel(fieldLabel("Password"))
    .fill("browser-workflows-password-2026");
  await page.getByRole("button", { name: "Create workspace" }).first().click();
  await page
    .getByRole("heading", { name: "Operations Overview", exact: true })
    .waitFor();
  await post("/api/actions", {
    name: "double",
    script: "export function main(n: number) {\n  return n * 2;\n}\n",
  });
  await post("/api/actions", { name: "pipeline", script });
  await post("/api/actions", {
    name: "slow",
    script:
      'import { sleep } from "./workflow.ts";\n\nexport async function main() {\n  await sleep(600);\n  return "woke";\n}\n',
  });

  // The editor knows the workflow helpers and marks the Action.
  await openAction("pipeline");
  await expect(page.locator(".monaco-editor .view-lines")).toContainText(
    "./workflow.ts",
    { timeout: 20000 },
  );
  // Let the type checker settle: the import resolves, so no errors.
  await page.waitForTimeout(3000);
  await expect(page.locator(".monaco-editor .squiggly-error")).toHaveCount(0, {
    timeout: 20000,
  });
  await expect(page.getByText("durable workflow")).toBeVisible();

  // A run opens its live diagram and finishes.
  await run("pipeline");
  await expect(runView()).toBeVisible({ timeout: 30000 });
  await expect(runView().getByLabel("Workflow state")).toContainText(
    "succeeded",
    { timeout: 90000 },
  );
  await expect(graph()).toContainText("step seed");
  await expect(graph()).toContainText("2 in parallel");
  await expect(graph()).toContainText("task square");
  await expect(graph()).toContainText("action double");
  await expect(graph()).toContainText("sleep 1s");
  await expect(graph()).toContainText("Durable sleep, holds no worker");
  await expect(graph()).toContainText("Recorded step, runs once");
  await expect(
    runView().getByRole("region", { name: "Workflow result" }),
  ).toContainText("50");
  await shot("run");
  // A call's result.
  await graph()
    .getByRole("button", { name: /^Step c3: / })
    .click();
  const call = runView().getByRole("complementary", { name: /^Call / });
  await expect(call).toContainText("succeeded");
  await expect(call).toContainText("50");
  await call.getByRole("button", { name: "View execution" }).click();
  const progress = page.locator("dialog", { hasText: "Execution progress" });
  await expect(progress).toContainText(/succeeded/i, { timeout: 30000 });
  await progress.getByRole("button", { name: "Close dialog" }).click();
  await runView().getByRole("button", { name: "Close dialog" }).click();
  const table = await workflowRuns();
  await expect(table.locator(".badge")).toHaveText(["succeeded"]);
  await table.getByRole("button", { name: "Open run" }).click();
  await expect(runView().getByLabel("Workflow state")).toContainText(
    "succeeded",
  );
  await runView().getByRole("button", { name: "Close dialog" }).click();

  // Cancel a sleeping run.
  await openAction("slow");
  await run("slow");
  await expect(runView().getByLabel("Workflow state")).toContainText(
    "waiting",
    { timeout: 60000 },
  );
  await expect(graph()).toContainText("sleep 600s");
  await expect(graph()).toContainText(/until/);
  await runView().getByRole("button", { name: "Cancel the run" }).click();
  await expect(runView().getByLabel("Workflow state")).toContainText(
    "cancelled",
    { timeout: 30000 },
  );
  await runView().getByRole("button", { name: "Close dialog" }).click();
  await expect((await workflowRuns()).locator(".badge")).toHaveText([
    "cancelled",
  ]);

  // Phone layout.
  await page.setViewportSize({ width: 390, height: 844 });
  await openAction("pipeline");
  await (
    await workflowRuns()
  )
    .getByRole("button", { name: "Open run" })
    .click();
  await expect(graph()).toBeVisible();
  await shot("phone");
  assert.ok(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= window.innerWidth + 1,
    ),
    "Workflow run overflows on mobile",
  );
  assert.deepEqual(errors, []);
  console.log(
    "Workflow browser checks passed: editor type checking of ./workflow.ts, the durable workflow marker, a run's live diagram with steps, parallel tasks, an Action call and a sleep, a call's result and execution, the result, the workflow runs table, cancelling a sleeping run, mobile layout.",
  );
} finally {
  await browser.close();
  server?.kill();
}
