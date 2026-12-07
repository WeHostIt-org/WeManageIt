import { chromium, expect } from "@playwright/test";
import { spawn } from "node:child_process";
import assert from "node:assert/strict";
import { fieldLabel } from "./support.mjs";

// Testing in the Builder against the real server: changed-node markers
// after a test run and Run Changed; P to pin and F2 to rename (a rename
// changes nothing); listening on a Webhook node for a test event, pinned
// when it arrives; the command bar (Ctrl K) with Test Flow, Add Node and
// the hand-over to Global Search; Import cURL on HTTP Request, leaving the
// token out; Test Chat opening on a Chat node; and the phone layout.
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
      60000,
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
  if (dir)
    await page.screenshot({ path: `${dir}/builder-testing-${name}.png` });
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
async function pick(id) {
  if (await panel().isVisible())
    await panel().getByRole("button", { name: "Close node details" }).click();
  await node(id).click();
}
const tab = (name) =>
  panel()
    .getByRole("tablist", { name: "Node details" })
    .getByRole("tab", { name, exact: true });
const canvas = () => page.locator(".bn-canvas").first();
const commands = () => page.getByRole("dialog", { name: "Builder Commands" });
async function command(query) {
  await canvas().focus();
  await page.keyboard.press("Control+k");
  await expect(commands()).toBeVisible();
  await commands().getByLabel("Command or node").fill(query);
}
const pill = () => page.locator(".bn-changed-pill");

const n = (id, name, type, x, y, parameters) => ({
  id,
  name,
  type,
  position: [x, y],
  parameters,
  settings: {},
});
const graph = {
  nodes: [
    n("start", "Start", "trigger.manual", 0, 0),
    n("roll", "Roll", "core.code", 280, 0, { code: "return {n: 4};" }),
    n("use", "Use", "core.noop", 560, 0),
    n("hook", "Orders Hook", "trigger.webhook", 0, 260, {
      method: "POST",
      path: "/bt/orders/:id",
      auth: "none",
    }),
    n("after", "After Hook", "core.noop", 280, 260),
  ],
  edges: [
    { id: "e1", source: "start", target: "roll" },
    { id: "e2", source: "roll", target: "use" },
    { id: "e3", source: "hook", target: "after" },
  ],
  settings: {},
};

try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel(fieldLabel("Username")).fill("testing-admin");
  await page
    .getByLabel(fieldLabel("Password"))
    .fill("browser-testing-password-2026");
  await page.getByRole("button", { name: "Create workspace" }).first().click();
  await page
    .getByRole("heading", { name: "Operations Overview", exact: true })
    .waitFor();
  await call("/api/flows", { name: "testing", kind: "graph", graph });

  await page.getByRole("button", { name: /Workspace area:/ }).click();
  await page
    .getByRole("navigation", { name: "Workspace areas" })
    .getByRole("button", { name: /^Automation/ })
    .click();
  await nav("Flows");
  await page.getByRole("button", { name: /^testing/ }).click();
  await expect(node("roll")).toBeVisible();

  // Test Flow from the command bar, then the run shows on the canvas.
  await command("test flow");
  await page.keyboard.press("Enter");
  await expect(commands()).toBeHidden();
  const run = page.getByRole("dialog", { name: "Test testing" });
  await run.getByRole("button", { name: "Test", exact: true }).click();
  await expect(node("use").locator(".bn-run")).toBeVisible({
    timeout: 30000,
  });
  await expect(pill()).toHaveCount(0);

  // F2 renames in place; a new name is no change to run again.
  await pick("roll");
  await canvas().focus();
  await page.keyboard.press("F2");
  const rename = node("roll").getByLabel("Node name");
  await expect(rename).toBeFocused();
  await rename.fill("Roll Dice");
  await page.keyboard.press("Enter");
  await expect(node("roll")).toContainText("Roll Dice");
  await expect(pill()).toHaveCount(0);

  // P pins Roll's output: Roll is changed, Use after it is stale.
  await canvas().focus();
  await page.keyboard.press("p");
  await expect(page.locator(".bn-toast")).toContainText(
    "Pinned 1 item on Roll Dice",
  );
  await expect(pill()).toHaveText("2 nodes changed since run #1");
  await expect(node("roll").locator(".change-changed")).toHaveCount(1);
  await expect(node("use").locator(".change-stale")).toHaveCount(1);
  await expect(node("start").locator("[class*=change-]")).toHaveCount(0);
  await shot("changed");
  await expect(page.locator(".bn-toast")).toBeHidden({ timeout: 8000 });

  // Run Changed runs Roll and Use again and keeps Start's result.
  await page.getByRole("button", { name: "Run Changed" }).click();
  await expect(pill()).toHaveCount(0, { timeout: 30000 });
  await expect(node("roll").locator("[class*=change-]")).toHaveCount(0);
  await expect(node("use").locator(".bn-run")).toBeVisible();

  // Listen on the Webhook node; the test event is pinned on it.
  await pick("hook");
  await tab("Settings").click();
  await panel()
    .getByRole("button", { name: /^(Save and Listen|Listen for Test Event)$/ })
    .click();
  const card = panel().locator(".nd-listen-card");
  await expect(card).toContainText("Waiting for a test event");
  await expect(card.locator("input")).toHaveValue(
    /\/r\/test\/bt\/orders\/:id$/,
  );
  await expect(node("hook")).toContainText(/Listening/);
  await shot("listening");
  const sent = await page.request.post(base + "/r/test/bt/orders/5", {
    data: { qty: 3 },
  });
  assert.equal(sent.status(), 200, await sent.text());
  await expect(panel().locator(".nd-listen-card.done")).toContainText(
    "Test event received",
    { timeout: 15000 },
  );
  await expect(tab("Output")).toHaveAttribute("aria-selected", "true");
  await panel().getByRole("button", { name: "JSON", exact: true }).click();
  await expect(panel().getByLabel("Items as JSON")).toContainText('"qty": 3');
  await expect(page.getByLabel("Flow status")).toContainText("unsaved");

  // Add an HTTP Request node from the command bar and import a cURL
  // command into it; the token is left out.
  await panel().getByRole("button", { name: "Close node details" }).click();
  await page.keyboard.press("Escape");
  await command("http request");
  await expect(
    commands()
      .getByRole("option", { name: /HTTP Request/ })
      .first(),
  ).toBeVisible();
  await commands()
    .getByRole("option")
    .filter({ hasText: "HTTP Request" })
    .filter({ hasText: "core" })
    .click();
  const http = page
    .locator(".react-flow__node")
    .filter({ hasText: "HTTP Request" });
  await expect(http).toHaveCount(1);
  if (await panel().isVisible())
    await panel().getByRole("button", { name: "Close node details" }).click();
  await http.click();
  await tab("Settings").click();
  await panel().getByRole("button", { name: "Import cURL" }).first().click();
  const curl = page.getByRole("dialog", { name: "Import cURL" });
  await curl
    .getByLabel("cURL command")
    .fill(
      `curl 'https://api.example.com/orders?status=open' -H 'Authorization: Bearer sk-browser-secret' -H 'Accept: application/json' -d '{"qty":2}'`,
    );
  await expect(curl.getByRole("status")).toContainText(
    "POST https://api.example.com/orders",
  );
  await expect(curl.getByRole("status")).toContainText(
    "Left out the Authorization header",
  );
  await shot("curl");
  await curl.getByRole("button", { name: "Import", exact: true }).click();
  await expect(curl).toBeHidden();
  await expect(panel().locator('[id$="-url"]').first()).toHaveValue(
    "https://api.example.com/orders",
  );
  const draft = await page.evaluate(() => document.body.innerText);
  assert.ok(!draft.includes("sk-browser-secret"), "the token is left out");
  // The import is one step to undo.
  await page.getByRole("button", { name: "Undo" }).click();
  await expect(panel().locator('[id$="-url"]').first()).not.toHaveValue(
    "https://api.example.com/orders",
  );
  await page.getByRole("button", { name: "Redo" }).click();

  // Search Everything hands the query to Global Search.
  await command("pangolin");
  await commands()
    .getByRole("option", { name: /Search Everything for "pangolin"/ })
    .click();
  await expect(commands()).toBeHidden();
  await expect(page.getByLabel("Search the workspace")).toHaveValue("pangolin");
  await page.keyboard.press("Escape");

  // The shortcuts list has F2, P and Ctrl K.
  await canvas().focus();
  await page.keyboard.press("?");
  const keys = page.locator(".bn-shortcuts");
  await expect(keys).toContainText("Rename the selected node");
  await expect(keys).toContainText("Pin or unpin the selected node's output");
  await expect(keys).toContainText("Builder commands");
  await page.keyboard.press("Escape");

  // A Chat node brings Test Chat, which saves first while there are
  // unsaved changes.
  await command("chat trigger");
  await commands()
    .getByRole("option")
    .filter({ hasText: /Chat/ })
    .filter({ hasText: "trigger" })
    .first()
    .click();
  await page
    .getByRole("toolbar", { name: "Flow views" })
    .getByRole("button", { name: "Test Chat" })
    .click();
  const chat = page.getByRole("complementary", { name: "Test Chat" });
  await expect(chat).toBeVisible();
  await expect(
    chat.getByRole("button", { name: /Save and Send/ }),
  ).toBeVisible();
  await expect(chat).toContainText("sending saves them first");
  await shot("test-chat");
  await chat.getByRole("button", { name: "Close Test Chat" }).click();

  // Phone: the command bar fits.
  await page.setViewportSize({ width: 390, height: 844 });
  await command("");
  await shot("phone");
  assert.ok(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= window.innerWidth + 1,
    ),
    "The command bar overflows on a phone",
  );
  await page.keyboard.press("Escape");
  assert.deepEqual(errors, []);
  console.log(
    "Builder testing browser checks passed: changed-node markers and Run Changed, P to pin, F2 to rename, listening for a Webhook test event, the command bar with Test Flow, Add Node and Search Everything, Import cURL leaving the token out as one undo step, Test Chat and the phone layout.",
  );
} finally {
  await browser.close();
  server?.kill();
}
