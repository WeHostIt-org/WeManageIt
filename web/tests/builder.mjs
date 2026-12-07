import { chromium, expect } from "@playwright/test";
import { spawn } from "node:child_process";
import assert from "node:assert/strict";
import { fieldLabel } from "./support.mjs";

// The Flow Builder against the real server: adding nodes from the node
// panel (click, Enter in search and drag and drop), connecting handles,
// refused loops, undo and redo, copy and paste, groups and collapsing,
// a sticky note, Tidy Up, the node panel, saving, the Outline and JSON
// views, Versions and Restore, live reload when the Flow is saved
// elsewhere, a test run's states on the canvas, converting an Outline
// Flow, the Build runners rename, dark theme and the phone layout.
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
  permissions: ["clipboard-read", "clipboard-write"],
});
const page = await context.newPage();
const errors = [];
page.on("pageerror", (e) => errors.push(e.message));
const headers = { "X-WMI-Request": "1" };
async function shot(name) {
  const dir = process.env.WMI_SCREENSHOT_DIR;
  if (dir) await page.screenshot({ path: `${dir}/builder-${name}.png` });
}
async function call(path, data, method = "POST") {
  const res = await page.request.fetch(base + path, { method, headers, data });
  assert.ok(res.ok(), path + ": " + (await res.text()));
  return res.json();
}
const get = (path) => call(path, undefined, "GET");
const nav = (name) =>
  page
    .getByRole("navigation", { name: "Main navigation", exact: true })
    .getByRole("button", { name, exact: true })
    .click();
const canvas = () => page.locator(".bn-canvas").first();
const node = (id) => page.locator(`.react-flow__node[data-id="${id}"]`);
const handle = (id, h, side) =>
  node(id).locator(`.react-flow__handle.${side}[data-handleid="${h}"]`);
const edges = () => page.locator(".react-flow__edge");
const palette = () => page.getByRole("complementary", { name: "Add a node" });
// The node panel floats over a narrow canvas; Add Node opens it.
async function openPalette() {
  if (!(await palette().isVisible()))
    await page.getByRole("button", { name: "Add Node" }).first().click();
  await expect(palette()).toBeVisible();
}
async function wire(from, fh, to, th) {
  const a = await handle(from, fh, "source").boundingBox();
  const b = await handle(to, th, "target").boundingBox();
  await page.mouse.move(a.x + a.width / 2, a.y + a.height / 2);
  await page.mouse.down();
  await page.mouse.move(b.x + b.width / 2, b.y + b.height / 2, { steps: 8 });
  await page.mouse.up();
}
const mod = process.platform === "darwin" ? "Meta" : "Control";

try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel(fieldLabel("Username")).fill("canvas-admin");
  await page
    .getByLabel(fieldLabel("Password"))
    .fill("browser-builder-password-2026");
  await page.getByRole("button", { name: "Create workspace" }).first().click();
  await page
    .getByRole("heading", { name: "Operations Overview", exact: true })
    .waitFor();

  await page.getByRole("button", { name: /Workspace area:/ }).click();
  await page
    .getByRole("navigation", { name: "Workspace areas" })
    .getByRole("button", { name: /^Automation/ })
    .click();
  await nav("Flows");

  // New Flow makes a Builder Flow that starts with a Start node.
  await page
    .getByRole("button", { name: "New Flow", exact: true })
    .first()
    .click();
  await page.getByLabel(fieldLabel("Name")).fill("canvas");
  await expect(page.getByLabel("Flow status")).toContainText("Builder Flow");
  await expect(node("start")).toBeVisible();

  // Enter in the search adds the first match after the selected node.
  await node("start").click();
  await openPalette();
  // Types match too: "core.if" finds only If, so it leads and Enter adds
  // it. ("if" alone also finds triggers such as Notification Event, which
  // list first.)
  await palette().getByLabel("Search nodes").fill("core.if");
  await expect(palette().getByRole("listitem").first()).toContainText("If");
  await palette().getByLabel("Search nodes").press("Enter");
  await expect(node("if")).toBeVisible();
  await expect(edges()).toHaveCount(1);
  // A click adds after the new If, from its first output (True).
  await openPalette();
  await palette()
    .getByRole("button", { name: /^No Operation/ })
    .click();
  await expect(node("no_operation")).toBeVisible();
  await expect(edges()).toHaveCount(2);
  await expect(
    page.locator(".bn-edge-label").filter({ hasText: "True" }),
  ).toHaveCount(1);

  // Drag and drop a Merge onto the canvas, then wire both branches in.
  await shot("start");
  // The new node is panned into view; drop the Merge below it.
  await page.keyboard.press("Escape");
  await page.waitForTimeout(300);
  const box = await node("no_operation").boundingBox();
  const at = { clientX: box.x + 40, clientY: box.y + box.height + 120 };
  const dt = await page.evaluateHandle(() => new DataTransfer());
  await openPalette();
  await palette()
    .getByRole("button", { name: /^Merge/ })
    .dispatchEvent("dragstart", { dataTransfer: dt });
  await canvas().dispatchEvent("dragover", { dataTransfer: dt, ...at });
  await canvas().dispatchEvent("drop", { dataTransfer: dt, ...at });
  await page.keyboard.press("Escape");
  await expect(node("merge")).toBeVisible();
  await shot("dropped");
  await wire("no_operation", "main", "merge", "in0");
  await wire("if", "false", "merge", "in1");
  await expect(edges()).toHaveCount(4);
  await expect(
    page.locator(".bn-edge-label").filter({ hasText: "False" }),
  ).toHaveCount(1);
  // A connection that would make a loop is refused, with the reason.
  await wire("merge", "main", "if", "main");
  await expect(edges()).toHaveCount(4);
  await shot("wired");

  // Undo and redo, from the keyboard and the toolbar.
  await canvas().focus();
  await page.keyboard.press(`${mod}+z`);
  await expect(edges()).toHaveCount(3);
  await page.getByRole("button", { name: "Redo" }).click();
  await expect(edges()).toHaveCount(4);

  // Copy and paste a node: new ID and name, then delete it.
  await node("no_operation").click();
  await page.keyboard.press(`${mod}+c`);
  await page.keyboard.press(`${mod}+v`);
  await expect(node("no_operation_2")).toBeVisible();
  await expect(node("no_operation_2")).toContainText("No Operation 2");
  await page.keyboard.press("Delete");
  await expect(node("no_operation_2")).toHaveCount(0);

  // Group If and No Operation, rename the group, collapse and expand it.
  await node("if").click();
  await node("no_operation").click({ modifiers: [mod] });
  await page.keyboard.press(`${mod}+g`);
  const frame = page.locator(".bn-group");
  await expect(frame).toContainText("Group");
  await frame.locator(".bn-group-name").dblclick();
  await page.getByLabel("Group name").fill("Branches");
  await page.getByLabel("Group name").press("Enter");
  await expect(frame).toContainText("Branches");
  await page
    .getByRole("toolbar", { name: "Canvas" })
    .getByRole("button", { name: /^Fit/ })
    .click();
  await page.getByRole("button", { name: "Collapse Branches" }).click();
  await expect(node("if")).toHaveCount(0);
  await expect(page.locator(".bn-group-card")).toContainText(
    "Group of 2 nodes",
  );
  await page.getByRole("button", { name: "Expand Branches" }).click();
  await expect(node("if")).toBeVisible();

  // A sticky note, edited in place.
  await page
    .getByRole("toolbar", { name: "Canvas" })
    .getByRole("button", { name: "Note" })
    .click();
  const note = page.locator(".bn-note");
  await expect(note).toBeVisible();
  await note.getByRole("button", { name: "Edit" }).click();
  await page.getByLabel("Note text").fill("Restarts unhealthy stacks.");
  await canvas().click({ position: { x: 20, y: 20 } });
  await expect(note).toContainText("Restarts unhealthy stacks.");

  // Tidy Up moves nodes and keeps the wiring.
  const before = await node("merge").boundingBox();
  await page.getByRole("button", { name: "Tidy Up" }).click();
  await expect
    .poll(async () => JSON.stringify(await node("merge").boundingBox()))
    .not.toBe(JSON.stringify(before));
  await expect(edges()).toHaveCount(4);

  // The node panel: rename the If and set its condition.
  await node("if").click();
  const panel = page.getByRole("complementary", { name: /^Node / });
  await expect(panel).toBeVisible();
  await panel.getByLabel("Name").fill("Is Unhealthy?");
  await panel
    .getByRole("combobox", { name: /^Test with/ })
    .selectOption("expression");
  await panel
    .getByLabel(fieldLabel("Condition"))
    .fill("{{ $json.health == 'bad' }}");
  await expect(node("if")).toContainText("Is Unhealthy?");
  await shot("panel");

  // The shortcuts dialog.
  await canvas().focus();
  await page.keyboard.press("?");
  await expect(
    page.locator("dialog", { hasText: "Keyboard Shortcuts" }),
  ).toBeVisible();
  await page.getByRole("button", { name: "Close dialog" }).click();

  // Save, and check what the server stored.
  await page.getByRole("button", { name: "Create", exact: true }).click();
  await expect(page.getByText("Flow saved.")).toBeVisible();
  const list = await get("/api/flows");
  const saved = await get(
    "/api/flows/" + list.find((f) => f.name === "canvas").id,
  );
  assert.equal(saved.kind, "graph");
  assert.deepEqual(saved.graph.nodes.map((n) => n.id).sort(), [
    "if",
    "merge",
    "no_operation",
    "start",
  ]);
  assert.equal(saved.graph.edges.length, 4);
  assert.equal(
    saved.graph.nodes.find((n) => n.id === "if").name,
    "Is Unhealthy?",
  );
  assert.equal(saved.graph.groups[0].summary, "Branches");
  assert.equal(saved.graph.notes[0].text, "Restarts unhealthy stacks.");

  // Outline lists run order with the branches indented.
  const views = page.getByRole("toolbar", { name: "Flow views" });
  await views.getByRole("button", { name: "Outline", exact: true }).click();
  const outline = page.getByRole("region", { name: "Outline" });
  await expect(outline.locator(".bn-outline-row strong")).toHaveText([
    "Start",
    "Is Unhealthy?",
    "No Operation",
    "Merge",
  ]);
  await expect(outline.locator(".bn-branch")).toHaveText(["True"]);

  // JSON: a bad document is refused; a good one applies.
  await views.getByRole("button", { name: "JSON", exact: true }).click();
  const doc = page.getByLabel("Graph document");
  const good = await doc.inputValue();
  await doc.fill("{ nodes: ");
  await page.getByRole("button", { name: "Apply" }).click();
  await expect(page.getByRole("alert")).toContainText("not valid JSON");
  await doc.fill(good.replace('"Merge"', '"Join"'));
  await page.getByRole("button", { name: "Apply" }).click();
  await views.getByRole("button", { name: "Builder", exact: true }).click();
  await expect(node("merge")).toContainText("Join");
  await page.getByRole("button", { name: "Save", exact: true }).click();
  await expect(page.getByText("Saved version 2.")).toBeVisible();

  // Someone else saves: the open, unchanged Flow reloads to their version.
  const current = await get("/api/flows/" + saved.id);
  current.graph.nodes.find((n) => n.id === "merge").name = "Join Them";
  await call(
    "/api/flows/" + saved.id,
    {
      name: "canvas",
      description: "",
      kind: "graph",
      graph: current.graph,
      version: current.version,
    },
    "PUT",
  );
  await expect(node("merge")).toContainText("Join Them", { timeout: 30000 });
  await expect(page.getByLabel("Flow status")).toContainText("Version 3");

  // Versions lists every save; restoring version 1 saves it as version 4.
  await page.getByRole("tab", { name: "Versions" }).click();
  const versions = page.getByRole("table", { name: "Flow versions" });
  await expect(versions.locator("tbody tr")).toHaveCount(3);
  await versions
    .locator("tbody tr")
    .filter({ hasText: /^1/ })
    .getByRole("button", { name: "Restore" })
    .click();
  await page
    .locator("dialog", { hasText: "Restore Version 1" })
    .getByRole("button", { name: "Restore" })
    .click();
  await expect(page.getByText("Restored as version 4.")).toBeVisible();
  await page.getByRole("tab", { name: "Flow", exact: true }).click();
  await expect(node("merge")).toContainText("Merge");

  // A test run shows each node's state and items on the canvas.
  await call("/api/flows", {
    name: "simple",
    kind: "graph",
    graph: {
      nodes: [
        {
          id: "start",
          name: "Start",
          type: "trigger.manual",
          position: [0, 0],
          settings: {},
        },
        {
          id: "pass",
          name: "Pass",
          type: "core.noop",
          position: [300, 0],
          settings: {},
        },
      ],
      edges: [{ id: "e1", source: "start", target: "pass" }],
      settings: {},
    },
  });
  await page.getByRole("button", { name: /^simple/ }).click();
  await expect(node("pass")).toBeVisible();
  await page.getByRole("button", { name: "Test", exact: true }).click();
  await page
    .locator("dialog", { hasText: "Test simple" })
    .getByRole("button", { name: "Test", exact: true })
    .click();
  // A test stays on the canvas and follows the run in the Executions drawer.
  const run = page.getByRole("region", { name: "Executions" }).first();
  await expect(run.locator(".fx-run-head")).toContainText("Succeeded", {
    timeout: 60000,
  });
  await expect(run.getByRole("grid", { name: "Node timeline" })).toContainText(
    "Pass",
  );
  await expect(
    page.locator('.react-flow__node[data-id="pass"] .bn-run'),
  ).toContainText("1 item");
  await shot("run");

  // An Outline Flow previews as a graph and converts; Restore undoes it.
  await call("/api/flows", {
    name: "legacy",
    definition: {
      value: {
        modules: [
          { id: "a", summary: "Pass it on", value: { type: "identity" } },
        ],
      },
    },
  });
  await page.getByRole("button", { name: /^legacy/ }).click();
  await expect(page.getByLabel("Flow status")).toContainText("Outline Flow");
  await page
    .getByRole("toolbar", { name: "Flow views" })
    .getByRole("button", { name: "Builder", exact: true })
    .click();
  await expect(
    page
      .getByRole("region", { name: "Builder preview" })
      .locator(".react-flow__node"),
  ).not.toHaveCount(0);
  await page.getByRole("button", { name: "Convert to Builder" }).click();
  await page
    .locator("dialog", { hasText: "Convert to Builder" })
    .getByRole("button", { name: "Convert" })
    .click();
  await expect(page.getByLabel("Flow status")).toContainText("Builder Flow");
  await expect(page.getByLabel("Flow status")).toContainText("Version 2");
  await page.getByRole("tab", { name: "Versions" }).click();
  await page
    .getByRole("table", { name: "Flow versions" })
    .locator("tbody tr")
    .filter({ hasText: "Outline" })
    .getByRole("button", { name: "Restore" })
    .click();
  await page
    .locator("dialog", { hasText: "Restore Version 1" })
    .getByRole("button", { name: "Restore" })
    .click();
  await expect(page.getByLabel("Flow status")).toContainText("Outline Flow");

  // Build runners: renamed in the menu, and old #Builders links still work.
  await page.evaluate(() => (location.hash = "Builders"));
  await expect(
    page.getByRole("heading", { name: "Build Runners", exact: true }),
  ).toBeVisible();
  await expect(
    page
      .getByRole("navigation", { name: "Main navigation", exact: true })
      .getByRole("button", { name: "Build Runners" }),
  ).toBeVisible();

  // Dark theme.
  await page.evaluate(() => (location.hash = "Flows"));
  await page.getByRole("button", { name: /^canvas/ }).click();
  await expect(node("merge")).toBeVisible();
  await page.evaluate(() => (document.documentElement.dataset.theme = "dark"));
  await shot("dark");
  await page.evaluate(() => (document.documentElement.dataset.theme = "light"));

  // Phone: the Flow opens in Outline; the Builder's + opens the node sheet.
  await page.setViewportSize({ width: 390, height: 844 });
  await page.evaluate(() => (location.hash = "Overview"));
  await page.evaluate(() => (location.hash = "Flows"));
  await page.getByRole("button", { name: /^canvas/ }).click();
  await expect(page.getByRole("region", { name: "Outline" })).toBeVisible();
  await shot("phone-outline");
  await page
    .getByRole("toolbar", { name: "Flow views" })
    .getByRole("button", { name: "Builder", exact: true })
    .click();
  await expect(palette()).toBeHidden();
  await page.getByRole("button", { name: "Add Node" }).first().click();
  await expect(palette()).toBeVisible();
  await shot("phone-builder");
  await palette().getByRole("button", { name: "Close" }).click();
  assert.ok(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= window.innerWidth + 1,
    ),
    "The Builder overflows on a phone",
  );
  assert.deepEqual(errors, []);
  console.log(
    "Flow Builder browser checks passed: node panel search, click, Enter and drag and drop, wiring and refused loops, undo and redo, copy and paste, groups, notes, Tidy Up, the node panel, saving, Outline and JSON, live reload, Versions and Restore, a test run on the canvas, converting an Outline Flow, Build runners, dark theme and the phone layout.",
  );
} finally {
  await browser.close();
  server?.kill();
}
