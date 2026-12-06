import { chromium, expect } from "@playwright/test";
import { spawn } from "node:child_process";
import assert from "node:assert/strict";
import { fieldLabel } from "./support.mjs";

// Node details against the real server: Settings first, Run to Here,
// the Input and Output items in Schema, Table and JSON views, the
// expanded view, dragging a field into a parameter with its preview,
// the fx toggle, pinning, editing and unpinning data, Run This Node
// reusing the last run, Shift Enter, and the phone layout.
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
  permissions: ["clipboard-read", "clipboard-write"],
});
const page = await context.newPage();
const errors = [];
page.on("pageerror", (e) => errors.push(e.message));
const headers = { "X-WMI-Request": "1" };
async function shot(name) {
  const dir = process.env.WMI_SCREENSHOT_DIR;
  if (dir) await page.screenshot({ path: `${dir}/node-details-${name}.png` });
}
async function call(path, data, method = "POST") {
  const res = await page.request.fetch(base + path, { method, headers, data });
  assert.ok(res.ok(), path + ": " + (await res.text()));
  return res.json();
}
const nav = (name) =>
  page
    .getByRole("navigation", { name: "Main navigation", exact: true })
    .getByRole("button", { name, exact: true })
    .click();
const node = (id) => page.locator(`.react-flow__node[data-id="${id}"]`);
const panel = () => page.locator(".nd-panel");
// The docked panel covers the right of the canvas, so close it first.
async function pick(id) {
  if (await panel().isVisible())
    await panel().getByRole("button", { name: "Close node details" }).click();
  await node(id).click();
}
const wide = () => page.getByRole("dialog", { name: /^Node details: / });
const tab = (name) =>
  panel()
    .getByRole("tablist", { name: "Node details" })
    .getByRole("tab", { name, exact: true });
const param = (scope, label) =>
  scope.locator(".nd-param").filter({ hasText: label });

const stacks = [
  { name: "pangolin", server: "staff01", health: "bad", restarts: 4 },
  { name: "mailcow", server: "staff02", health: "good", restarts: 0 },
  { name: "authentik", server: "staff01", health: "good", restarts: 1 },
];
const n = (id, name, type, x, y, parameters) => ({
  id,
  name,
  type,
  position: [x, y],
  parameters,
  settings: {},
});
const graph = {
  schema: {
    type: "object",
    properties: { stacks: { type: "array", default: stacks } },
  },
  nodes: [
    n("start", "Start", "trigger.manual", 0, 0),
    n("split", "List Stacks", "core.splitOut", 280, 0, {
      list: "{{ $json.stacks }}",
    }),
    n("check", "Is Unhealthy?", "core.if", 560, 0, {
      condition: "{{ $json.health == 'bad' }}",
    }),
    n("restart", "Restart", "core.noop", 840, -100),
    n("keep", "Keep", "core.noop", 840, 100),
    n("pause", "Pause", "core.wait", 1120, -100, { amount: 1 }),
  ],
  edges: [
    { id: "e1", source: "start", target: "split" },
    { id: "e2", source: "split", target: "check" },
    { id: "e3", source: "check", sourceHandle: "true", target: "restart" },
    { id: "e4", source: "check", sourceHandle: "false", target: "keep" },
    { id: "e5", source: "restart", target: "pause" },
  ],
  settings: {},
};

try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel(fieldLabel("Username")).fill("details-admin");
  await page
    .getByLabel(fieldLabel("Password"))
    .fill("browser-details-password-2026");
  await page.getByRole("button", { name: "Create workspace" }).first().click();
  await page
    .getByRole("heading", { name: "Operations Overview", exact: true })
    .waitFor();
  await call("/api/flows", {
    name: "details",
    kind: "graph",
    graph,
  });

  await page.getByRole("button", { name: /Workspace area:/ }).click();
  await page
    .getByRole("navigation", { name: "Workspace areas" })
    .getByRole("button", { name: /^Automation/ })
    .click();
  await nav("Flows");
  await page.getByRole("button", { name: /^details/ }).click();

  // A node with no run data opens on Settings.
  await node("check").click();
  await expect(panel()).toHaveAttribute("aria-label", "Node Is Unhealthy?");
  await expect(tab("Settings")).toHaveAttribute("aria-selected", "true");
  await expect(param(panel(), "Condition").locator("textarea")).toHaveValue(
    "{{ $json.health == 'bad' }}",
  );
  await tab("Input").click();
  await expect(panel().getByText("No input data yet")).toBeVisible();

  // Run to Here runs the nodes the If depends on, and the If.
  await panel().getByRole("button", { name: "More ways to run" }).click();
  await panel()
    .getByRole("menuitem", { name: /^Run to Here/ })
    .click();
  const inputs = page.getByRole("dialog", { name: "Run to Is Unhealthy?" });
  await inputs.getByRole("button", { name: "Test", exact: true }).click();
  await expect(panel().locator(".nd-pill")).toContainText(
    "3 in · 1 true · 2 false",
    { timeout: 30000 },
  );
  await expect(node("check").locator(".bn-run")).toBeVisible();
  await expect(node("restart").locator(".bn-run")).toHaveCount(0);
  await expect(node("keep").locator(".bn-run")).toHaveCount(0);
  const tree = panel().getByRole("list", { name: "Fields" });
  await expect(tree).toContainText("pangolin");
  await panel().getByRole("button", { name: "Next item" }).click();
  await expect(tree).toContainText("mailcow");
  await panel().getByRole("button", { name: "Table", exact: true }).click();
  await expect(panel().locator(".nd-table th")).toHaveText([
    "#",
    "health",
    "name",
    "restarts",
    "server",
  ]);
  await panel().getByRole("button", { name: "JSON", exact: true }).click();
  await expect(panel().getByLabel("Items as JSON")).toContainText(
    '"authentik"',
  );
  await panel().getByRole("button", { name: "Schema", exact: true }).click();
  await tab("Output").click();
  await panel()
    .getByRole("button", { name: /^False/ })
    .click();
  await expect(panel().getByRole("list", { name: "Fields" })).toContainText(
    "mailcow",
  );
  await shot("docked");

  // Expanded: drag a field from Input into the condition.
  await panel().getByRole("button", { name: "Expand node details" }).click();
  await expect(wide()).toBeVisible();
  const condition = param(wide(), "Condition").locator("textarea");
  await condition.fill("");
  await wide()
    .locator(".nd-col")
    .first()
    .locator(".nd-tree li")
    .filter({ hasText: /^name/ })
    .dragTo(condition);
  await expect(condition).toHaveValue("{{ $json.name }}");
  await expect(param(wide(), "Condition").locator(".nd-preview")).toContainText(
    "pangolin",
  );
  await shot("expanded");
  await condition.fill("{{ $json.health == 'bad' }}");
  await page.keyboard.press("Escape");
  await expect(wide()).toBeHidden();
  await expect(panel()).toBeVisible();

  // fx turns a fixed number into an expression; Undo turns it back.
  await pick("pause");
  await tab("Settings").click();
  const amount = panel()
    .locator(".nd-param")
    .filter({ has: page.locator("#nd-p-pause-amount") });
  await amount.getByRole("button", { name: /Use an expression/ }).click();
  await expect(amount.locator("textarea")).toHaveValue("{{ 1 }}");
  await page.getByRole("button", { name: "Undo" }).click();
  await expect(amount.locator("input[type=number]")).toHaveValue("1");

  // Pin List Stacks' output, edit it, and unpin it.
  await pick("split");
  await tab("Output").click();
  await panel().getByRole("button", { name: "Pin Data" }).click();
  const banner = panel().locator(".nd-banner");
  await expect(banner).toContainText("these 3 items");
  await expect(page.getByLabel("Flow status")).toContainText("unsaved");
  await banner.getByRole("button", { name: "Edit" }).click();
  const pinText = panel().getByLabel("Pinned items (JSON)");
  await pinText.fill('{"name":"x"}');
  await panel().getByRole("button", { name: "Save Pinned Data" }).click();
  await expect(panel().getByRole("alert")).toHaveText(
    "Pinned data is a list of items.",
  );
  await pinText.fill('[{"name":"only","health":"bad"}]');
  await panel().getByRole("button", { name: "Save Pinned Data" }).click();
  await expect(banner).toContainText("this item");
  await expect(panel().getByRole("list", { name: "Fields" })).toContainText(
    "only",
  );
  await shot("pinned");
  await banner.getByRole("button", { name: "Unpin" }).click();
  await expect(banner).toBeHidden();

  // Run This Node reuses the last run's results for the nodes before it.
  await pick("keep");
  await panel().getByRole("button", { name: "Run This Node" }).click();
  await expect(panel().locator(".nd-pill")).toContainText("2 items", {
    timeout: 30000,
  });
  await expect(node("restart").locator(".bn-run")).toHaveCount(0);
  await expect(node("check").locator(".bn-run")).toBeVisible();

  // Shift Enter runs the selected node.
  await pick("restart");
  await page.locator(".bn-canvas").first().focus();
  await page.keyboard.press("Shift+Enter");
  await expect(node("restart").locator(".bn-run")).toBeVisible({
    timeout: 30000,
  });

  // Phone: the expanded view stacks its columns without overflowing.
  await page.setViewportSize({ width: 390, height: 844 });
  await page.evaluate(() => (location.hash = "Overview"));
  await page.evaluate(() => (location.hash = "Flows"));
  await page.getByRole("button", { name: /^details/ }).click();
  await page
    .getByRole("toolbar", { name: "Flow views" })
    .getByRole("button", { name: "Builder", exact: true })
    .click();
  await node("split").click();
  await panel().getByRole("button", { name: "Expand node details" }).click();
  await expect(wide()).toBeVisible();
  await shot("phone");
  assert.ok(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= window.innerWidth + 1,
    ),
    "Node details overflow on a phone",
  );
  assert.deepEqual(errors, []);
  console.log(
    "Node details browser checks passed: Settings first, Run to Here, Schema, Table and JSON views, output handles, the expanded view, drag-to-map with its preview, the fx toggle, pin, edit and unpin, Run This Node reusing the last run, Shift Enter and the phone layout.",
  );
} finally {
  await browser.close();
  server?.kill();
}
