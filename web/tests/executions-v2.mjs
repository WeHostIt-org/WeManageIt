import { chromium, expect } from "@playwright/test";
import { spawn } from "node:child_process";
import assert from "node:assert/strict";
import { fieldLabel } from "./support.mjs";

// Executions v2 against the real server: the Builder's Executions
// drawer following new runs, the per-node timeline, inspecting a node's
// items by side and handle, search by data and by field, the state
// filter, Copy to Editor and Undo, an automatic retry waiting with
// Cancel Retry, the retry and Error Flow settings, the Run Inspector's
// Nodes tab with Open in Builder, and the phone layout.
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
  viewport: { width: 1600, height: 1100 },
});
const page = await context.newPage();
const errors = [];
page.on("pageerror", (e) => errors.push(e.message));
const headers = { "X-WMI-Request": "1" };
async function shot(name) {
  const dir = process.env.WMI_SCREENSHOT_DIR;
  if (dir) await page.screenshot({ path: `${dir}/executions-v2-${name}.png` });
}
async function call(path, data, method = "POST") {
  const res = await page.request.fetch(base + path, { method, headers, data });
  assert.ok(res.ok(), path + ": " + (await res.text()));
  return res.json();
}
async function run(flow) {
  return (await call(`/api/flows/${flow.id}/run`, { version: flow.version }))
    .id;
}
async function until(check, timeout = 60000) {
  const end = Date.now() + timeout;
  for (;;) {
    const value = await check();
    if (value) return value;
    if (Date.now() > end) throw new Error("Timed out waiting");
    await page.waitForTimeout(250);
  }
}
const nav = (name) =>
  page
    .getByRole("navigation", { name: "Main navigation", exact: true })
    .getByRole("button", { name, exact: true })
    .click();
const drawer = () => page.getByRole("region", { name: "Executions" }).first();
const runs = () => drawer().getByRole("listbox", { name: "Runs" });
const timeline = () => drawer().getByRole("grid", { name: "Node timeline" });
const row = (name) =>
  timeline().getByRole("row").filter({ hasText: name }).first();
const openFlow = (name) =>
  page.getByRole("button", { name: new RegExp("^" + name) }).click();

const stacks = [
  { name: "pangolin", server: "staff01", health: "bad" },
  { name: "mailcow", server: "staff02", health: "good" },
  { name: "authentik", server: "staff01", health: "good" },
];
const n = (id, name, type, x, parameters) => ({
  id,
  name,
  type,
  position: [x, 0],
  parameters,
  settings: {},
});
const health = {
  schema: {
    type: "object",
    properties: { stacks: { type: "array", default: stacks } },
  },
  nodes: [
    n("start", "Start", "trigger.manual", 0),
    n("split", "List Stacks", "core.splitOut", 280, {
      list: "{{ $json.stacks }}",
    }),
    n("check", "Is Unhealthy?", "core.if", 560, {
      condition: "{{ $json.health == 'bad' }}",
    }),
    n("pause", "Wait a Bit", "core.wait", 840, { seconds: 2 }),
    n("keep", "Keep", "core.noop", 840),
  ],
  edges: [
    { id: "e1", source: "start", target: "split" },
    { id: "e2", source: "split", target: "check" },
    { id: "e3", source: "check", sourceHandle: "true", target: "pause" },
    { id: "e4", source: "check", sourceHandle: "false", target: "keep" },
  ],
  settings: {},
};
const code = (id, name, x, content) =>
  n(id, name, "core.code", x, { language: "deno", code: content });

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
  const handler = await call("/api/flows", {
    name: "Notify On Failure",
    kind: "graph",
    graph: {
      nodes: [
        n("start", "Start", "trigger.manual", 0),
        n("note", "Note", "core.noop", 280),
      ],
      edges: [{ id: "e1", source: "start", target: "note" }],
      settings: {},
    },
  });
  const healthFlow = await call("/api/flows", {
    name: "Stack Health",
    kind: "graph",
    graph: health,
  });
  const nightly = await call("/api/flows", {
    name: "Nightly Cleanup",
    kind: "graph",
    graph: {
      nodes: [
        n("start", "Start", "trigger.manual", 0),
        code(
          "make",
          "Make",
          280,
          "export function main() { return [{ host: 'staff09', v: 7 }]; }",
        ),
        code(
          "boom",
          "Boom",
          560,
          "export function main() { throw new Error('disk full'); }",
        ),
      ],
      edges: [
        { id: "e1", source: "start", target: "make" },
        { id: "e2", source: "make", target: "boom" },
      ],
      settings: {
        retry: { attempts: 1, minutes: 60 },
        errorFlow: handler.id,
      },
    },
  });
  // A run is recorded once its coordinator starts. Run numbers count
  // every execution, so the test reads them.
  async function recorded(job, state) {
    return until(async () => {
      const res = await page.request.get(`${base}/api/flow-runs/${job}`, {
        headers,
      });
      if (!res.ok()) return false;
      const r = await res.json();
      return (!state || r.state === state) && r;
    });
  }
  // An earlier run of Stack Health to search through.
  const first = (await recorded(await run(healthFlow), "succeeded")).number;

  await page.getByRole("button", { name: /Workspace area:/ }).click();
  await page
    .getByRole("navigation", { name: "Workspace areas" })
    .getByRole("button", { name: /^Automation/ })
    .click();
  await nav("Flows");
  await openFlow("Stack Health");

  // Collapsed, the drawer is a bar naming the latest run; E opens it.
  const bar = page.getByRole("button", { name: "Open Executions" });
  await expect(bar).toContainText(`#${first}`);
  await page.locator(".bn-canvas").first().focus();
  await page.keyboard.press("e");
  await expect(runs()).toBeVisible();
  await expect(runs().getByRole("option", { name: /Latest/ })).toHaveAttribute(
    "aria-selected",
    "true",
  );
  await expect(row("Keep")).toBeVisible();

  // Latest follows a new run while it runs: Wait a Bit's bar grows.
  const second = (await recorded(await run(healthFlow))).number;
  await expect(drawer().locator(".fx-run-head")).toContainText(`#${second}`, {
    timeout: 20000,
  });
  await expect(row("Wait a Bit").locator(".fx-bar")).toHaveClass(/live/, {
    timeout: 20000,
  });
  await shot("live");
  await expect(drawer().locator(".fx-run-head")).toContainText("Succeeded", {
    timeout: 30000,
  });
  await shot("timeline");

  // Inspecting the If: its output by handle, and its input.
  await row("Is Unhealthy?").click();
  const items = drawer().getByRole("region", { name: "Is Unhealthy? items" });
  const handle = items.getByRole("group", { name: "Handle" });
  await expect(handle.getByRole("button", { name: /^true/ })).toContainText(
    "1",
  );
  await handle.getByRole("button", { name: /^false/ }).click();
  await expect(items).toContainText("mailcow");
  await items
    .getByRole("group", { name: "Items side" })
    .getByRole("button", { name: "Input" })
    .click();
  await expect(items).toContainText("authentik");

  // Search by text, by a field, and by state.
  const search = drawer().getByLabel("Search runs by data");
  await search.fill("pangolin");
  await expect(runs().getByRole("option")).toHaveCount(2);
  await expect(runs().locator("mark").first()).toHaveText("pangolin");
  await search.fill("server:staff02");
  await expect(runs().getByRole("option")).toHaveCount(2);
  await search.fill("nothing-like-this");
  await expect(drawer()).toContainText("No runs in the last 30 days match.");
  await search.fill("");
  await drawer()
    .getByRole("group", { name: "Run state" })
    .getByRole("button", { name: "Failed" })
    .click();
  await expect(drawer()).toContainText("No runs in this state.");
  await drawer()
    .getByRole("group", { name: "Run state" })
    .getByRole("button", { name: "All" })
    .click();

  // Copy to Editor pins the trigger's items; Undo takes them back.
  await runs()
    .getByRole("option", { name: new RegExp(`#${first} `) })
    .click();
  await drawer().getByRole("button", { name: "Copy to Editor" }).click();
  const copy = page.getByRole("dialog", {
    name: `Copy Run #${first} to the Editor`,
  });
  await expect(copy.getByLabel(/The trigger only/)).toBeChecked();
  await copy.getByLabel(/Every node that succeeded/).click();
  await copy.getByRole("button", { name: "Copy to Editor" }).click();
  await expect(copy).toBeHidden();
  await expect(page.getByLabel("Flow status")).toContainText("unsaved");
  await expect(
    page.getByText("Pinned items on 4 nodes. Save the Flow to keep them."),
  ).toBeVisible();
  await shot("copied");
  await page.getByRole("button", { name: "Undo" }).click();
  await expect(page.getByLabel("Flow status")).not.toContainText("unsaved");

  // A failed run waits to retry; Cancel Retry stops it and the Error
  // Flow runs instead.
  await openFlow("Nightly Cleanup");
  const failed = await run(nightly);
  await expect(drawer().locator(".fx-run-head")).toContainText("Failed", {
    timeout: 30000,
  });
  await expect(drawer()).toContainText("Retry 1 starts at", {
    timeout: 20000,
  });
  await expect(row("Boom")).toBeVisible();
  await row("Boom").click();
  await expect(
    drawer().getByRole("region", { name: "Boom items" }),
  ).toContainText("disk full");
  await shot("retry-waiting");
  // The Flow list shows the failure, not the retry queued for later.
  const listed = (await call("/api/flows", undefined, "GET")).find(
    (f) => f.id === nightly.id,
  );
  assert.equal(listed.lastRun?.state, "failed", JSON.stringify(listed.lastRun));
  await expect(
    page.getByRole("button", { name: /^Nightly Cleanup/ }),
  ).toContainText("failed");
  await drawer().getByRole("button", { name: "Cancel Retry" }).click();
  await expect(drawer()).toContainText("The automatic retry was cancelled.");

  // Opening the same Flow again shows its latest run.
  await openFlow("Nightly Cleanup");
  await expect(drawer().locator(".fx-run-head")).toContainText("#", {
    timeout: 10000,
  });

  // Settings: the retry and Error Flow fields.
  await page
    .getByRole("tablist", { name: "Flow editor" })
    .getByRole("tab", { name: "Settings" })
    .click();
  await expect(page.getByLabel("Retry failed runs")).toHaveValue("1");
  await expect(page.getByLabel("Error Flow")).toHaveValue(handler.id);
  await page.getByLabel("Wait before the first retry").selectOption("5");
  await expect(page.getByLabel("Flow status")).toContainText("unsaved");
  await page.getByRole("button", { name: "Save", exact: true }).click();
  await expect(page.getByLabel("Flow status")).not.toContainText("unsaved");
  const saved = await call(`/api/flows/${nightly.id}`, undefined, "GET");
  assert.equal(saved.graph.settings.retry.minutes, 5);

  // The Executions page's Run Inspector lists the nodes, and Open in
  // Builder comes back to this run.
  await page.evaluate(
    (job) => (location.hash = "Executions?run=" + job),
    failed,
  );
  await page.getByRole("tab", { name: /^Nodes/ }).click();
  await expect(page.getByRole("grid", { name: "Node timeline" })).toContainText(
    "Boom",
  );
  await shot("inspector");
  await page.getByRole("link", { name: "Open in Builder" }).click();
  await expect(drawer().locator(".fx-run-head")).toContainText("Failed");
  await expect(runs().getByRole("option", { name: /Latest/ })).toHaveAttribute(
    "aria-selected",
    "false",
  );

  // Phone: the drawer fits.
  await page.setViewportSize({ width: 390, height: 844 });
  // The navigation slides off as the page narrows.
  await expect(page.locator("aside.sidebar")).toHaveAttribute("inert", "");
  await page.waitForTimeout(500);
  // The drawer grows with the run instead of clipping it.
  await row("Boom").scrollIntoViewIfNeeded();
  await expect(row("Boom")).toBeInViewport();
  await shot("phone");
  assert.ok(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= window.innerWidth + 1,
    ),
    "Executions overflow on a phone",
  );
  assert.ok(second);
  assert.deepEqual(errors, []);
  console.log(
    "Executions v2 browser checks passed: the drawer following new runs, the live timeline, items by side and handle, search by text, field and state, Copy to Editor and Undo, a waiting retry with Cancel Retry, the retry and Error Flow settings, the Run Inspector's Nodes tab with Open in Builder, and the phone layout.",
  );
} catch (e) {
  await shot("failure");
  throw e;
} finally {
  await browser.close();
  server?.kill();
}
