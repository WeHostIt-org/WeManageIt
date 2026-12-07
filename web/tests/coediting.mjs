import { chromium, expect } from "@playwright/test";
import { spawn } from "node:child_process";
import assert from "node:assert/strict";
import { fieldLabel } from "./support.mjs";

// Two people co-editing one Builder Flow against the real server, each in
// a browser of their own: presence, selections, pointers and the field
// someone types in; edits in either browser reaching the other; undo of
// your own change only; a save from one announced to the other; Review
// Changes for the unsaved draft; and Compare between saved versions.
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
const errors = [];
async function person() {
  const context = await browser.newContext({
    viewport: { width: 1440, height: 1000 },
  });
  const page = await context.newPage();
  page.on("pageerror", (e) => errors.push(e.message));
  return page;
}
const kyle = await person();
const ava = await person();
const headers = { "X-WMI-Request": "1" };
async function call(page, path, data, method = "POST") {
  const res = await page.request.fetch(base + path, { method, headers, data });
  assert.ok(res.ok(), path + ": " + (await res.text()));
  return res.json();
}
async function shot(page, name) {
  const dir = process.env.WMI_SCREENSHOT_DIR;
  if (dir) await page.screenshot({ path: `${dir}/coediting-${name}.png` });
}
const node = (page, id) => page.locator(`.react-flow__node[data-id="${id}"]`);
const status = (page) => page.getByLabel("Flow status");
async function openFlow(page, name) {
  await page.getByRole("button", { name: /Workspace area:/ }).click();
  await page
    .getByRole("navigation", { name: "Workspace areas" })
    .getByRole("button", { name: /^Automation/ })
    .click();
  await page
    .getByRole("navigation", { name: "Main navigation", exact: true })
    .getByRole("button", { name: "Flows", exact: true })
    .click();
  await page.locator(".actions-card").filter({ hasText: name }).click();
  await expect(node(page, "start")).toBeVisible();
}
const together = (page) =>
  expect(page.locator(".bn-live.live")).toHaveText("Editing together");
const position = (page, id) =>
  node(page, id).evaluate((el) => el.style.transform);

try {
  await kyle.goto(base);
  await kyle.getByLabel("Setup token").fill(token);
  await kyle.getByLabel(fieldLabel("Username")).fill("kyle");
  await kyle
    .getByLabel(fieldLabel("Password"))
    .fill("browser-coediting-password-2026");
  await kyle.getByRole("button", { name: "Create workspace" }).first().click();
  await kyle
    .getByRole("heading", { name: "Operations Overview", exact: true })
    .waitFor();
  await call(kyle, "/api/users", {
    username: "ava",
    password: "browser-coediting-password-ava",
    role: "admin",
  });

  // A Flow with a node that has a text parameter, for the typing hint.
  const types = await call(kyle, "/api/flows/node-types", undefined, "GET");
  const texty = types.find(
    (t) =>
      !t.trigger &&
      (t.parameters ?? []).some((p) =>
        ["string", "expression"].includes(p.type),
      ),
  );
  assert.ok(texty, "a node type with a text parameter");
  const param = texty.parameters.find((p) =>
    ["string", "expression"].includes(p.type),
  );
  const graph = {
    nodes: [
      { id: "start", name: "Start", type: "trigger.manual", position: [0, 0] },
      {
        id: "list",
        name: "List Servers",
        type: "core.noop",
        position: [300, 0],
      },
      {
        id: "report",
        name: "Send Report",
        type: "core.noop",
        position: [600, 0],
      },
      {
        id: "texty",
        name: "Shape",
        type: texty.type,
        typeVersion: texty.version,
        position: [300, 200],
        parameters: {},
      },
    ],
    edges: [
      { id: "e1", source: "start", target: "list" },
      { id: "e2", source: "list", target: "report" },
    ],
    settings: {},
  };
  await call(kyle, "/api/flows", { name: "patching", kind: "graph", graph });
  await openFlow(kyle, "patching");

  await call(ava, "/api/auth/login", {
    username: "ava",
    password: "browser-coediting-password-ava",
  });
  await ava.goto(base);
  await ava
    .getByRole("heading", { name: "Operations Overview", exact: true })
    .waitFor();
  await openFlow(ava, "patching");

  // Presence: each sees the other.
  await together(kyle);
  await together(ava);
  await expect(kyle.locator(".bn-faces")).toHaveAttribute(
    "aria-label",
    "Editing now: you, ava",
  );
  await expect(kyle.locator(".bn-face")).toHaveText(["K", "A"]);

  // Ava's selection and pointer show on Kyle's canvas.
  await node(ava, "list").click();
  await expect(node(kyle, "list").locator(".bn-node.peer")).toBeVisible();
  await expect(node(kyle, "list").locator(".bn-peer-tag")).toHaveText("ava");
  const box = await ava.locator(".bn-canvas").first().boundingBox();
  await ava.mouse.move(box.x + 200, box.y + 300);
  await ava.mouse.move(box.x + 220, box.y + 320, { steps: 4 });
  await expect(kyle.locator(".bn-cursor")).toContainText("ava");
  await shot(kyle, "presence");

  // Kyle moves a node; Ava's canvas follows.
  const before = await position(ava, "report");
  const r = await node(kyle, "report").boundingBox();
  await kyle.mouse.move(r.x + 60, r.y + 20);
  await kyle.mouse.down();
  await kyle.mouse.move(r.x + 60, r.y + 140, { steps: 8 });
  await kyle.mouse.up();
  await expect.poll(() => position(ava, "report")).not.toBe(before);
  assert.equal(await position(ava, "report"), await position(kyle, "report"));

  // Ava deletes List Servers; Kyle sees it go with its connections.
  await node(ava, "list").click();
  await ava.locator(".bn-canvas").first().focus();
  await ava.keyboard.press("Delete");
  await expect(node(kyle, "list")).toHaveCount(0);
  await expect(kyle.locator(".react-flow__edge")).toHaveCount(0);

  // Undo in Kyle's browser takes back Kyle's move, not Ava's delete.
  await kyle.getByRole("button", { name: "Undo" }).click();
  await expect.poll(() => position(ava, "report")).toBe(before);
  await expect(node(ava, "list")).toHaveCount(0);
  await expect(node(kyle, "list")).toHaveCount(0);

  // Ava renames the Flow; the name field follows in Kyle's browser.
  await ava.getByLabel(fieldLabel("Name")).first().fill("patching nightly");
  await expect(kyle.getByLabel(fieldLabel("Name")).first()).toHaveValue(
    "patching nightly",
  );
  await expect(status(kyle)).toContainText("unsaved changes");

  // The field Ava types in shows in Kyle's node details.
  await node(kyle, "texty").dblclick();
  await node(ava, "texty").dblclick();
  const fieldId = `#nd-p-texty-${param.name}`;
  await ava.locator(fieldId).click();
  await ava.locator(fieldId).fill("hello");
  await expect(kyle.locator(".nd-typing")).toHaveText("ava is editing");
  await expect(kyle.locator(fieldId)).toHaveValue("hello");
  await shot(kyle, "typing");
  await ava.keyboard.press("Escape");
  await kyle.keyboard.press("Escape");

  // Review Changes draws the draft against version 1.
  await kyle.getByRole("button", { name: "Review Changes" }).click();
  await expect(kyle.getByText("Unsaved draft against version 1")).toBeVisible();
  await expect(kyle.locator(".bn-changes")).toContainText("List Servers");
  await expect(kyle.locator(".bn-changes")).toContainText("removed");
  await expect(node(kyle, "list").locator(".bn-diff-tag")).toHaveText(
    "Removed",
  );
  await expect(node(kyle, "texty").locator(".bn-diff-tag")).toHaveText(
    "Changed",
  );
  await shot(kyle, "review");

  // Kyle saves from the review; Ava is told and her draft is clean too.
  await kyle
    .getByRole("toolbar", { name: "Compare" })
    .getByRole("button", { name: "Save" })
    .click();
  await expect(status(kyle)).toContainText("Version 2");
  await expect(status(kyle)).not.toContainText("unsaved changes");
  await expect(ava.getByText("kyle saved version 2.")).toBeVisible();
  await expect(status(ava)).toContainText("Version 2");
  await expect(status(ava)).not.toContainText("unsaved changes");
  const saved = await call(kyle, "/api/flows", undefined, "GET");
  const flow = await call(kyle, "/api/flows/" + saved[0].id, undefined, "GET");
  assert.equal(flow.name, "patching nightly");
  assert.deepEqual(flow.graph.nodes.map((n) => n.id).sort(), [
    "report",
    "start",
    "texty",
  ]);

  // Compare version 1 with version 2 from the Versions tab.
  await ava.getByRole("tab", { name: "Versions" }).click();
  await ava.getByRole("button", { name: "Compare", exact: true }).click();
  await expect(
    ava.getByRole("region", { name: "Compare Version 1 With Version 2" }),
  ).toBeVisible();
  await expect(ava.locator(".bn-compare-side h4").first()).toHaveText(
    "4 Changes",
  );
  await ava.getByRole("button", { name: /Next Change/ }).click();
  await expect(ava.locator(".bn-changes button.on")).toHaveCount(1);
  await shot(ava, "compare");
  await ava.getByRole("button", { name: "Close" }).click();
  await expect(node(ava, "start")).toBeVisible();

  // Leaving the Flow leaves the room.
  await ava.close();
  await expect(kyle.locator(".bn-live")).toHaveCount(0);

  assert.deepEqual(errors, []);
  console.log("coediting: ok");
} finally {
  await browser.close();
  server?.kill();
}
