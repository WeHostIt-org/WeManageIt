import { chromium, expect } from "@playwright/test";
import { spawn } from "node:child_process";
import assert from "node:assert/strict";
import path from "node:path";
import { fieldLabel } from "./support.mjs";

// Executions against the real server with Deno (set DENO_BIN for the
// server): the queue summary and its pause, why waiting work waits, the
// run beside the list with live output, find and wrap, a deep link that
// survives a reload, filter tokens and quick filters in the address,
// suggestions, saved views, bulk resolution, cancelling from a row, queue
// settings, keyboard movement, and the phone layout in both themes.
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
async function shot(name, p = page) {
  const dir = process.env.WMI_SCREENSHOT_DIR;
  if (dir)
    await p.screenshot({
      path: path.join(dir, `executions-${name}.png`),
      fullPage: true,
    });
}
async function call(method, route, data) {
  const res = await page.request.fetch(base + route, {
    method,
    headers,
    data,
  });
  assert.ok(res.ok(), method + " " + route + ": " + (await res.text()));
  return res.json();
}
const runs = page.locator("table[aria-label='Executions'] tbody");
const row = (label) => page.locator("tr", { hasText: label });
const inspector = page.locator('[aria-label="Run"]');
const hash = () => page.evaluate(() => decodeURIComponent(location.hash));
try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel(fieldLabel("Username")).fill("exec-admin");
  await page
    .getByLabel(fieldLabel("Password"))
    .fill("browser-executions-password-2026");
  await page.getByRole("button", { name: "Create workspace" }).first().click();
  await page
    .getByRole("heading", { name: "Operations Overview", exact: true })
    .waitFor();
  const action = (name, script) =>
    call("POST", "/api/actions", { name, script });
  const greet = await action(
    "greet",
    'export async function main(name: string = "you") {\n  for (let i = 1; i <= 30; i++) console.log("line " + i + " of the greeting");\n  console.log(\'WMI_PROGRESS {"percent": 100, "message": "Done"}\');\n  console.log("saying hello to " + name);\n  return { greeting: `Hello ${name}` };\n}\n',
  );
  const fail = await action(
    "fail",
    "export function main() { throw new Error('boom'); }\n",
  );
  const slow = await action(
    "slow",
    'export async function main() {\n  for (let i = 0; i < 120; i++) {\n    console.log(\'WMI_PROGRESS {"percent": \' + i + \', "message": "Working"}\');\n    await new Promise((r) => setTimeout(r, 500));\n  }\n}\n',
  );
  const run = (a, args = {}) =>
    call("POST", `/api/actions/${a.id}/run`, { version: 1, arguments: args });

  // --- An empty history, then a paused queue ---
  await page.goto(base + "/#Executions");
  await expect(
    page.getByRole("heading", { name: "Executions", level: 1 }),
  ).toBeVisible();
  await expect(page.getByText("No executions yet")).toBeVisible();
  await expect(page.getByText("Queue running")).toBeVisible();
  await page.getByRole("button", { name: "Pause Queue", exact: true }).click();
  await expect(
    page.getByText(
      "Queue paused. Running work finishes; nothing new starts until you resume it.",
    ),
  ).toBeVisible();
  await expect(page.getByText("Queue paused", { exact: true })).toBeVisible();
  await run(greet, { name: "Grid" });
  // Waiting work says why it waits, in the row, the banner and the strip.
  await expect(row("Action: greet")).toContainText("Waiting", {
    timeout: 15000,
  });
  await expect(row("Action: greet")).toContainText("Executions are paused.");
  await expect(page.getByText("The queue is paused.").first()).toBeVisible();
  await expect(page.getByLabel("Queue summary")).toContainText("Waiting1");
  await shot("paused");

  // --- The run beside the list, by address ---
  await row("Action: greet")
    .getByRole("button", { name: "Action: greet", exact: true })
    .click();
  await expect(inspector).toContainText("Why it waits");
  assert.match(await hash(), /^#Executions\?run=[0-9a-f-]+$/);
  await page.reload();
  await expect(inspector).toContainText("Action: greet");
  await expect(inspector).toContainText("Waiting");
  await page.goBack();
  await expect(inspector).toHaveCount(0);
  await page.goForward();
  await expect(inspector).toContainText("Action: greet");

  // --- Resuming starts it; the output is live, searchable and wraps ---
  // The run offers to resume the queue it waits on.
  await inspector.getByRole("button", { name: "Resume queue" }).click();
  await expect(inspector.getByText("Succeeded", { exact: true })).toBeVisible({
    timeout: 60000,
  });
  const output = inspector.getByLabel("Execution output");
  await expect(output).toContainText("saying hello to Grid");
  await inspector.getByLabel("Find in output").fill("hello to");
  await expect(inspector.getByText("1 of 1")).toBeVisible();
  await expect(output.locator("mark")).toHaveText("hello to");
  const wrap = inspector.getByRole("button", { name: "Wrap" });
  await expect(wrap).toHaveAttribute("aria-pressed", "true");
  await wrap.click();
  await expect(wrap).toHaveAttribute("aria-pressed", "false");
  await inspector.getByRole("tab", { name: "Inputs & result" }).click();
  await expect(inspector.getByLabel(fieldLabel("Inputs"))).toContainText(
    '"name": "Grid"',
  );
  await expect(inspector.getByLabel(fieldLabel("Result"))).toContainText(
    "Hello Grid",
  );
  await inspector.getByRole("tab", { name: "Details" }).click();
  await expect(inspector.getByLabel("Timeline")).toContainText("waited");
  await expect(
    inspector.getByRole("button", { name: "Open the Action" }),
  ).toBeVisible();
  await shot("run");
  await page.keyboard.press("Escape");
  await expect(inspector).toHaveCount(0);
  // Focus returns to the run's row.
  await expect(
    row("Action: greet").getByRole("button", {
      name: "Action: greet",
      exact: true,
    }),
  ).toBeFocused();

  // --- Quick filters and tokens live in the address ---
  await run(fail);
  await expect(row("Action: fail")).toContainText("Failed", {
    timeout: 60000,
  });
  await page.getByRole("button", { name: "Failed", exact: true }).click();
  await expect(
    page.getByRole("button", { name: "Failed", exact: true }),
  ).toHaveAttribute("aria-pressed", "true");
  await expect.poll(hash).toBe("#Executions?q=state:failed");
  await expect(row("Action: greet")).toHaveCount(0);
  await page.reload();
  await expect(page.getByLabel("Filter executions")).toHaveValue(
    "state:failed",
  );
  await expect(row("Action: fail")).toBeVisible();
  // Suggestions complete keys and values; Enter applies.
  const filter = page.getByLabel("Filter executions");
  await filter.fill("");
  await filter.press("Enter");
  await filter.fill("kin");
  await expect(page.getByRole("option", { name: /kind:/ })).toBeVisible();
  await filter.press("Tab");
  await expect(filter).toHaveValue("kind:");
  await filter.pressSequentially("act");
  await expect(
    page.getByRole("option", { name: "kind:action.run" }),
  ).toBeVisible();
  await filter.press("Enter");
  await expect(filter).toHaveValue("kind:action.run ");
  await filter.pressSequentially("boom");
  await filter.press("Enter");
  await expect.poll(hash).toBe("#Executions?q=kind:action.run+boom");
  await expect(row("Action: fail")).toBeVisible();
  await expect(row("Action: greet")).toHaveCount(0);
  await expect(
    page.getByText(/Searched the output of \d+ recent run/),
  ).toBeVisible();
  // A date that cannot be read is named, not ignored.
  await filter.fill("after:someday");
  await filter.press("Enter");
  await expect(page.getByText('"after:someday" is not a date')).toBeVisible();
  // All filters writes the same line.
  await page.getByRole("button", { name: "Clear filters" }).first().click();
  await page.getByRole("button", { name: "All filters" }).click();
  await page
    .getByRole("group", { name: "All filters" })
    .getByLabel("failed")
    .check();
  await page.getByRole("button", { name: "Apply filters" }).click();
  await expect(filter).toHaveValue("state:failed");
  // A saved view brings the line back.
  await page.getByRole("button", { name: "Views" }).click();
  await page.getByLabel("View name").fill("Failures");
  await page.getByRole("button", { name: "Save view" }).click();
  await page.keyboard.press("Escape");
  await page.getByRole("button", { name: "Clear filters" }).first().click();
  await expect(filter).toHaveValue("");
  await page.getByRole("button", { name: "Views" }).click();
  await page.getByRole("button", { name: /^Failures/ }).click();
  await expect(filter).toHaveValue("state:failed");

  // --- Bulk resolution ---
  await row("Action: fail").getByRole("checkbox").check();
  await expect(
    page.getByRole("region", { name: "Selected runs" }),
  ).toContainText("1 selected");
  await page.getByRole("button", { name: "Mark 1 resolved" }).click();
  await page
    .getByRole("dialog")
    .getByRole("button", { name: "Mark resolved" })
    .click();
  await expect(page.getByText("Marked 1 run resolved.")).toBeVisible();
  await page.getByRole("button", { name: "Unresolved", exact: true }).click();
  await expect(page.getByText("No executions match")).toBeVisible();
  await expect(page.getByLabel("Queue summary")).toContainText(
    "None unresolved",
  );
  await page.getByRole("button", { name: "Clear filters" }).first().click();

  // --- Cancelling from a row, and keyboard movement ---
  await run(slow);
  await expect(row("Action: slow")).toContainText("Running", {
    timeout: 60000,
  });
  await expect(row("Action: slow")).toContainText("Working", {
    timeout: 30000,
  });
  await row("Action: slow")
    .getByRole("button", { name: "Cancel Action: slow" })
    .click();
  await page.getByRole("button", { name: "Confirm cancellation" }).click();
  await expect(page.getByText("Asked “Action: slow” to stop.")).toBeVisible();
  await expect(row("Action: slow")).toContainText(/Cancell/, {
    timeout: 30000,
  });
  const links = runs.locator(".row-link");
  await links.first().focus();
  await page.keyboard.press("ArrowDown");
  await expect(links.nth(1)).toBeFocused();
  await page.keyboard.press("x");
  await expect(page.getByText("1 selected")).toBeVisible();
  await page.getByRole("button", { name: "Clear selection" }).click();

  // --- Queue settings in a sheet ---
  await page.getByRole("button", { name: "Queue settings" }).click();
  const sheet = page.getByRole("dialog", { name: "Queue settings" });
  await sheet.getByLabel("Concurrent workers").fill("3");
  await sheet.getByRole("button", { name: "Save queue settings" }).click();
  await expect(
    page.getByText(
      "Execution settings saved. Running jobs keep their existing time limit.",
    ),
  ).toBeVisible();
  const saved = await call("GET", "/api/jobs/settings");
  assert.equal(saved.concurrency, 3);
  assert.equal(saved.paused, false);
  await expect(page.getByLabel("Queue summary")).toContainText(
    "of 3 shared slots busy",
  );
  await shot("desktop-dark");

  // --- Phone layout, dark and light: nothing scrolls sideways ---
  for (const theme of ["dark", "light"]) {
    const phone = await browser.newContext({
      viewport: { width: 390, height: 844 },
      storageState: await context.storageState(),
    });
    await phone.addInitScript(
      (t) =>
        localStorage.setItem(
          "wmi.appearance",
          JSON.stringify({ theme: t, contrast: "standard", textSize: 16 }),
        ),
      theme,
    );
    const p = await phone.newPage();
    p.on("pageerror", (e) => errors.push(e.message));
    await p.goto(base + "/#Executions");
    await p.getByRole("heading", { name: "Executions", level: 1 }).waitFor();
    await p.locator("tbody .row-link").first().waitFor();
    const wide = await p.evaluate(
      () => document.scrollingElement.scrollWidth - window.innerWidth,
    );
    assert.ok(wide <= 0, `${theme} phone layout scrolls sideways by ${wide}px`);
    await shot(`phone-${theme}`, p);
    await p.locator("tbody .row-link").first().click();
    const sheetRun = p.getByRole("dialog", { name: "Run" });
    await expect(sheetRun).toBeVisible();
    await expect(sheetRun.getByLabel("Execution output")).toBeVisible();
    await shot(`phone-run-${theme}`, p);
    await sheetRun.getByRole("button", { name: "Close run" }).click();
    await expect(sheetRun).toHaveCount(0);
    if (theme === "light") {
      await p.setViewportSize({ width: 1440, height: 1000 });
      await shot("desktop-light", p);
    }
    await phone.close();
  }
  assert.deepEqual(errors, []);
  console.log(
    "Executions browser test passed: summary and pause, waiting reasons, run deep link with Back, live output with find and wrap, inputs and result, tokens, suggestions, quick filters and saved views in the address, bulk resolution, row cancellation, keyboard movement, queue settings, and phone layout in dark and light.",
  );
} finally {
  await browser.close();
  server?.kill();
}
