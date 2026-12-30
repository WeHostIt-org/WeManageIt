import { chromium, expect } from "@playwright/test";
import { createServer } from "node:http";
import assert from "node:assert/strict";
import { openArea, createWorkspace } from "./support.mjs";

// AI Sessions against the real server and a scripted model: an app is made
// by describing it, with a sketch attached, tried in a live preview, changed
// and saved; a script is made in a second session, and the list switches
// between them; the AI panel of the script editor proposes a change that the
// person accepts; and an administrator chooses the workspace's tools, MCP
// server and skill, then turns AI Sessions off.
const base = process.env.WMI_BASE_URL;
if (!base) throw new Error("Set WMI_BASE_URL for a disposable test workspace");
const token = process.env.WMI_SETUP_TOKEN;
if (!token) throw new Error("Set WMI_SETUP_TOKEN");
const queue = [];
const asked = [];
// answer queues what the model does next: text, then tool calls.
const answer = (say, ...calls) => queue.push({ say, calls });
// hold keeps the model waiting until release is called.
let release = null;
const listen = async (handler) => {
  const s = createServer((req, res) => {
    let raw = "";
    req.on("data", (c) => (raw += c));
    req.on("end", () => handler(JSON.parse(raw || "{}"), res));
  });
  await new Promise((resolve) => s.listen(0, "127.0.0.1", resolve));
  return s;
};
const model = await listen(async (body, res) => {
  asked.push(JSON.stringify(body));
  const n = asked.length;
  const turn = queue.shift() ?? { say: "Nothing was queued.", calls: [] };
  if (turn.say === "WAIT") {
    await new Promise((resolve) => (release = resolve));
    turn.say = "";
  }
  res.writeHead(200, { "Content-Type": "text/event-stream" });
  const send = (e) =>
    res.write(`event: ${e.type}\ndata: ${JSON.stringify(e)}\n\n`);
  send({
    type: "message_start",
    message: {
      id: "m",
      type: "message",
      role: "assistant",
      model: body.model,
      content: [],
      usage: { input_tokens: 100, output_tokens: 1 },
    },
  });
  const blocks = [
    ...(turn.say
      ? [
          [
            { type: "text", text: "" },
            { type: "text_delta", text: turn.say },
          ],
        ]
      : []),
    ...turn.calls.map(([name, input], i) => [
      { type: "tool_use", id: `toolu_${n}_${i}`, name, input: {} },
      { type: "input_json_delta", partial_json: JSON.stringify(input) },
    ]),
  ];
  blocks.forEach(([content_block, delta], index) => {
    send({ type: "content_block_start", index, content_block });
    send({ type: "content_block_delta", index, delta });
    send({ type: "content_block_stop", index });
  });
  send({
    type: "message_delta",
    delta: { stop_reason: turn.calls.length ? "tool_use" : "end_turn" },
    usage: { output_tokens: 20 },
  });
  send({ type: "message_stop" });
  res.end();
});
const mcp = await listen((body, res) => {
  const result =
    body.method === "tools/list"
      ? {
          tools: [
            {
              name: "find_order",
              description: "Finds an order",
              annotations: { readOnlyHint: true },
            },
            { name: "delete_order", description: "Deletes an order" },
          ],
        }
      : {};
  res.writeHead(200, { "Content-Type": "application/json" });
  res.end(JSON.stringify({ jsonrpc: "2.0", id: body.id, result }));
});
const modelURL = `http://127.0.0.1:${model.address().port}`;
const mcpURL = `http://127.0.0.1:${mcp.address().port}/mcp`;

const browser = await chromium.launch({
  headless: true,
  ...(process.env.WMI_BROWSER_EXECUTABLE
    ? { executablePath: process.env.WMI_BROWSER_EXECUTABLE }
    : {}),
});
const page = await (
  await browser.newContext({ viewport: { width: 1440, height: 1000 } })
).newPage();
const errors = [];
page.on("pageerror", (e) => errors.push(e.message));
const headers = { "X-WMI-Request": "1" };
async function shot(name) {
  const dir = process.env.WMI_SCREENSHOT_DIR;
  if (dir) await page.screenshot({ path: `${dir}/ai-sessions-${name}.png` });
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
const field = (at, name) =>
  at.getByLabel(
    new RegExp(
      `^${name.replace(/[()?]/g, "\\$&")}( Required| \\(optional\\))?$`,
    ),
  );
const session = page.getByRole("region", { name: "Session", exact: true });
const result = page.getByRole("region", { name: "Result", exact: true });
const cards = page.getByRole("navigation", { name: "Sessions" });
const tab = (name) =>
  result.getByRole("tab", { name: new RegExp("^" + name) }).click();
const png = Buffer.from(
  "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==",
  "base64",
);

try {
  await page.goto(base);
  await field(page, "Setup token").fill(token);
  await field(page, "Username").fill("ai-sessions");
  await field(page, "Password").fill("browser-ai-sessions-password-2026");
  await createWorkspace(page);
  const workspaces = await get("/api/workspaces");
  const ws = (workspaces.workspaces ?? workspaces)[0].id;
  const policy = await get("/api/ai/policy");
  await call(
    "/api/ai/policy/providers/ai_anthropic",
    {
      cloudMode: "all",
      keyMode: "per_user",
      version: policy.providers.find((p) => p.name === "ai_anthropic").policy
        .version,
    },
    "PUT",
  );
  const cred = await call("/api/connection-resources", {
    workspaceId: ws,
    name: "Claude",
    type: "ai_anthropic",
    value: {
      apiKey: "sk-ant-browser-test",
      baseUrl: modelURL,
      allowedHosts: modelURL.replace("http://", ""),
    },
  });
  await call("/api/flows/settings", { privateHosts: ["127.0.0.1"] }, "PUT");

  // --- An app, with a sketch, in a live preview ---
  await openArea(page, "Automation");
  await nav("AI Sessions");
  await expect(
    page.getByRole("heading", { name: "Describe It, Then Watch It Work" }),
  ).toBeVisible();
  await cards.getByRole("button", { name: "New Session" }).click();
  let dialog = page.getByRole("dialog", { name: "New Session" });
  await field(dialog, "What Do You Want to Make?").fill(
    "Show today's orders, like this sketch.",
  );
  await field(dialog, "Work On").selectOption({ label: "A new app" });
  await field(dialog, "Framework").selectOption("vanilla");
  const chooser = page.waitForEvent("filechooser");
  await dialog.getByRole("button", { name: "Attach Files" }).click();
  await (
    await chooser
  ).setFiles({ name: "sketch.png", mimeType: "image/png", buffer: png });
  await expect(dialog.getByText("sketch.png")).toBeVisible();
  await shot("new");
  answer(
    "I'll list the orders.",
    ["set_details", { name: "Orders Today" }],
    [
      "write_file",
      {
        path: "src/main.ts",
        content:
          'const heading = document.createElement("h1");\nheading.textContent = "42 Orders";\ndocument.body.append(heading);\n',
      },
    ],
    ["build_preview", {}],
  );
  answer("The preview shows **42 orders**.");
  await dialog.getByRole("button", { name: "Start Session" }).click();
  await expect(session.getByText("The preview shows 42 orders.")).toBeVisible({
    timeout: 30000,
  });
  assert.ok(asked[0].includes('"media_type":"image/png"'), "no picture sent");
  await expect(
    page
      .frameLocator(".ais-app")
      .frameLocator("iframe")
      .getByRole("heading", { name: "42 Orders" }),
  ).toBeVisible();
  await expect(cards.getByRole("button", { name: /App Ready/ })).toBeVisible();
  await expect(session.getByRole("img", { name: "sketch.png" })).toBeVisible();
  await shot("main");
  await tab("Changes");
  await expect(
    result.getByText('+heading.textContent = "42 Orders";'),
  ).toBeVisible();
  await shot("changes");
  await tab("Runs");
  await expect(result.locator("summary").first()).toContainText("By AI");
  await tab("Preview");
  await result.getByRole("button", { name: "Save App" }).click();
  dialog = page.getByRole("dialog", { name: "Save App" });
  await expect(field(dialog, "Name")).toHaveValue("Orders Today");
  await dialog.getByRole("button", { name: "Save", exact: true }).click();
  await expect(result.getByText(/^Saved as version/)).toBeVisible();
  assert.equal((await get("/api/apps?workspace=" + ws)).length, 1);

  // --- A script beside it: it asks, is tried and stopped ---
  await cards.getByRole("button", { name: "New Session" }).click();
  dialog = page.getByRole("dialog", { name: "New Session" });
  await field(dialog, "What Do You Want to Make?").fill("Add two numbers");
  await field(dialog, "Work On").selectOption({ label: "A new script" });
  answer(
    "",
    ["set_details", { name: "Add Up" }],
    [
      "write_file",
      {
        path: "main.ts",
        content:
          "export function main(a = 1, b = 2) {\n  return { total: a + b };\n}\n",
      },
    ],
    ["ask_person", { question: "Round it?", options: ["Yes", "No"] }],
  );
  await dialog.getByRole("button", { name: "Start Session" }).click();
  await expect(session.getByText("Round it?")).toBeVisible({ timeout: 20000 });
  await expect(cards.getByText("Asks You")).toBeVisible();
  await shot("asks");
  answer("WAIT");
  await session.getByRole("button", { name: "No", exact: true }).click();
  await expect(cards.getByText("Working")).toBeVisible();
  await session.getByRole("button", { name: "Stop", exact: true }).click();
  await expect(cards.getByText("Working")).toHaveCount(0);
  release?.();
  await field(result, "Arguments (JSON)").fill('{"a": 40, "b": 2}');
  await result.getByRole("button", { name: "Run Preview" }).click();
  await expect(
    result.getByLabel("Result", { exact: true }).last(),
  ).toContainText('"total": 42', { timeout: 30000 });
  await shot("script");
  // The other session kept its place.
  await cards.getByRole("button", { name: /Orders Today/ }).click();
  await expect(session.getByText("The preview shows 42 orders.")).toBeVisible();
  await cards.getByRole("button", { name: /Add/ }).click();
  await expect(session.getByText("Round it?")).toBeVisible();
  await result.getByRole("button", { name: "Save Script" }).click();
  await page
    .getByRole("dialog", { name: "Save Script" })
    .getByRole("button", { name: "Save", exact: true })
    .click();
  await expect(result.getByText("Saved as version 1.")).toBeVisible();

  // --- The AI panel of the script editor ---
  await result.getByRole("button", { name: "Open Script" }).click();
  await page.getByRole("button", { name: "AI", exact: true }).click();
  const panel = page.getByRole("complementary", { name: "AI", exact: true });
  await expect(panel.getByText("Round it?")).toBeVisible();
  answer("", [
    "edit_file",
    { path: "main.ts", old: "a + b", new: "Math.round(a + b)" },
  ]);
  answer("It rounds now.");
  await field(panel, "Ask for a change").fill("Round it after all");
  await panel.getByRole("button", { name: "Send" }).click();
  const proposed = page.getByRole("region", { name: "Proposed Change" });
  await expect(proposed.getByText("Math.round(a + b)")).toBeVisible({
    timeout: 20000,
  });
  await shot("panel");
  await proposed.getByRole("button", { name: "Accept" }).click();
  await expect(proposed).toHaveCount(0);
  await expect(
    page.locator(".monaco-editor .view-lines").first(),
  ).toContainText("Math.round");
  answer("", [
    "edit_file",
    { path: "main.ts", old: "Math.round", new: "Math.floor" },
  ]);
  answer("It rounds down.");
  await field(panel, "Ask for a change").fill("Round down");
  await panel.getByRole("button", { name: "Send" }).click();
  await expect(proposed.getByText("Math.floor")).toBeVisible({
    timeout: 20000,
  });
  await proposed.getByRole("button", { name: "Discard" }).click();
  await expect(proposed).toHaveCount(0);
  await expect(
    page.locator(".monaco-editor .view-lines").first(),
  ).toContainText("Math.round");
  await panel.getByRole("button", { name: "Continue in AI Sessions" }).click();
  await expect(session.getByText("It rounds down.")).toBeVisible();

  // --- The app editor has the same panel ---
  await nav("Apps");
  await page
    .getByRole("button", { name: /Orders Today/ })
    .first()
    .click();
  await page.getByRole("button", { name: "AI", exact: true }).click();
  await expect(
    page
      .getByRole("complementary", { name: "AI", exact: true })
      .getByText("The preview shows 42 orders."),
  ).toBeVisible();
  await shot("app-panel");

  // --- What sessions may use, and turning them off ---
  await nav("Workspace Settings");
  await page.getByRole("button", { name: "Open AI Settings" }).click();
  await page.getByRole("button", { name: "Add Server" }).click();
  dialog = page.getByRole("dialog", { name: "Add Server" });
  await field(dialog, "Name").fill("Orders");
  await field(dialog, "Address").fill(mcpURL);
  await field(dialog, "Tools").selectOption({ label: "Only the ones chosen" });
  await dialog
    .getByRole("button", { name: "Read Tools From the Server" })
    .click();
  await dialog.getByLabel(/find_order/).check();
  await shot("server");
  await dialog.getByRole("button", { name: "Use These" }).click();
  await expect(page.getByRole("row", { name: /Orders/ })).toContainText(
    "1 of 2 allowed",
  );
  await page.getByRole("button", { name: "New Skill" }).click();
  dialog = page.getByRole("dialog", { name: "New Skill" });
  await field(dialog, "Name").fill("Shop conventions");
  await field(dialog, "Instructions").fill("Prices are in euros.");
  await dialog.getByRole("button", { name: "Save Skill" }).click();
  await expect(
    page.getByRole("row", { name: /Shop conventions/ }),
  ).toContainText("Always");
  await page.getByRole("button", { name: "Save", exact: true }).click();
  await expect(page.getByText("Settings saved.")).toBeVisible();
  await shot("settings");

  // The next message brings the tool along, and the skill once it is ticked.
  await nav("AI Sessions");
  await session.getByRole("button", { name: "Session Settings" }).click();
  dialog = page.getByRole("dialog", { name: "Session Settings" });
  await dialog.getByLabel("Shop conventions").check();
  await dialog.getByRole("button", { name: "Save", exact: true }).click();
  await expect(dialog).toHaveCount(0);
  answer("Euros it is.");
  await field(session, "Ask for a change").fill("Which currency?");
  await session.getByRole("button", { name: "Send" }).click();
  await expect(session.getByText("Euros it is.")).toBeVisible({
    timeout: 20000,
  });
  const last = asked.at(-1);
  assert.ok(last.includes("find_order") && !last.includes("delete_order"));
  assert.ok(last.includes("Prices are in euros."));

  // The phone layout keeps every part readable.
  await page.setViewportSize({ width: 390, height: 844 });
  await page.reload();
  await expect(session).toBeVisible();
  assert.ok(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= innerWidth + 1,
    ),
    "the page scrolls sideways on a phone",
  );
  await shot("phone");
  await page.setViewportSize({ width: 1440, height: 1000 });
  await page.emulateMedia({ colorScheme: "dark" });
  await cards.getByRole("button", { name: /Orders Today/ }).click();
  await expect(
    page
      .frameLocator(".ais-app")
      .frameLocator("iframe")
      .getByRole("heading", { name: "42 Orders" }),
  ).toBeVisible();
  await shot("dark");

  await nav("Workspace Settings");
  await page.getByRole("button", { name: "Open AI Settings" }).click();
  await page.getByLabel(/^Show AI Sessions/).uncheck();
  await page.getByRole("button", { name: "Save", exact: true }).click();
  await expect(page.getByText("Settings saved.")).toBeVisible();
  await expect(
    page
      .getByRole("navigation", { name: "Main navigation", exact: true })
      .getByRole("button", { name: "AI Sessions", exact: true }),
  ).toHaveCount(0);
  assert.equal(
    (
      await page.request.get(base + "/api/ai-sessions?workspaceId=" + ws)
    ).status(),
    403,
  );
  assert.deepEqual(errors, []);
  console.log("AI sessions passed");
} catch (e) {
  if (errors.length) console.error("page errors:", errors);
  if (process.env.WMI_FAILURE_SCREENSHOT)
    await page
      .screenshot({ path: process.env.WMI_FAILURE_SCREENSHOT })
      .catch(() => {});
  throw e;
} finally {
  await browser.close();
  model.close();
  mcp.close();
}
