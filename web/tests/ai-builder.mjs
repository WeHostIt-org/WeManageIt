import { chromium, expect } from "@playwright/test";
import { spawn } from "node:child_process";
import { createServer } from "node:http";
import assert from "node:assert/strict";
import { fieldLabel, openArea, createWorkspace } from "./support.mjs";

// Build with AI and Evaluations against the real server and a mock
// Anthropic endpoint: a described Flow proposed on the canvas, accepted
// and saved with its version note; Fix with AI on a node that failed,
// with its parameter diff applied; and an Evaluation whose cases are
// imported, run on the saved version with live progress, and scored.
const base = process.env.WMI_BASE_URL;
if (!base) throw new Error("Set WMI_BASE_URL for a disposable test workspace");
const key = "sk-ant-browser-0123456789abcdef";
const greet = (json) => ({
  id: "greet",
  name: "Greet",
  type: "core.set",
  parameters: { mode: "json", include: "none", json },
});
const created = {
  summary: "Greets the user by name.",
  nodes: [
    { id: "start", name: "Start", type: "trigger.manual" },
    greet('{{ { reply: "Hi " + $json.user.name } }}'),
  ],
  edges: [{ source: "start", target: "greet" }],
};
const fixed = {
  summary: "Falls back to there when the input has no user.",
  nodes: [
    { id: "start", name: "Start", type: "trigger.manual" },
    greet('{{ { reply: "Hi " + ($json.user?.name ?? "there") } }}'),
  ],
  edges: [{ source: "start", target: "greet" }],
};
const requests = [];
const model = createServer((req, res) => {
  let raw = "";
  req.on("data", (c) => (raw += c));
  req.on("end", () => {
    if (req.headers["x-api-key"] !== key) {
      res.writeHead(401, { "Content-Type": "application/json" });
      res.end(
        '{"type":"error","error":{"type":"authentication_error","message":"no key"}}',
      );
      return;
    }
    const body = JSON.parse(raw);
    requests.push(body);
    if (!body.stream) {
      res.writeHead(200, { "Content-Type": "application/json" });
      res.end(
        JSON.stringify({
          id: "j",
          type: "message",
          role: "assistant",
          model: "claude-haiku-5-5",
          stop_reason: "end_turn",
          content: [{ type: "text", text: '{"score":1,"reason":"Friendly."}' }],
          usage: { input_tokens: 40, output_tokens: 8 },
        }),
      );
      return;
    }
    const system = JSON.stringify(body.system);
    const graph = system.includes("You are fixing one node") ? fixed : created;
    const events = [
      [
        "message_start",
        {
          type: "message_start",
          message: {
            id: "m",
            type: "message",
            role: "assistant",
            model: "claude-opus-5-5",
            content: [],
            usage: { input_tokens: 900, output_tokens: 1 },
          },
        },
      ],
      [
        "content_block_start",
        {
          type: "content_block_start",
          index: 0,
          content_block: { type: "text", text: "" },
        },
      ],
      [
        "content_block_delta",
        {
          type: "content_block_delta",
          index: 0,
          delta: {
            type: "text_delta",
            text: "A Start, then a Set node that writes the greeting.",
          },
        },
      ],
      ["content_block_stop", { type: "content_block_stop", index: 0 }],
      [
        "content_block_start",
        {
          type: "content_block_start",
          index: 1,
          content_block: {
            type: "tool_use",
            id: "toolu_1",
            name: "propose_graph",
            input: {},
          },
        },
      ],
      [
        "content_block_delta",
        {
          type: "content_block_delta",
          index: 1,
          delta: {
            type: "input_json_delta",
            partial_json: JSON.stringify(graph),
          },
        },
      ],
      ["content_block_stop", { type: "content_block_stop", index: 1 }],
      [
        "message_delta",
        {
          type: "message_delta",
          delta: { stop_reason: "tool_use" },
          usage: { output_tokens: 120 },
        },
      ],
      ["message_stop", { type: "message_stop" }],
    ];
    res.writeHead(200, { "Content-Type": "text/event-stream" });
    for (const [name, data] of events)
      res.write(`event: ${name}\ndata: ${JSON.stringify(data)}\n\n`);
    res.end();
  });
});
await new Promise((resolve) => model.listen(0, "127.0.0.1", resolve));
const modelURL = `http://127.0.0.1:${model.address().port}`;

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
async function shot(name) {
  const dir = process.env.WMI_SCREENSHOT_DIR;
  if (dir) await page.screenshot({ path: `${dir}/ai-builder-${name}.png` });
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
const tab = (name) =>
  page
    .getByRole("tablist", { name: "Flow editor" })
    .getByRole("tab", { name, exact: true })
    .click();

try {
  await page.goto(base);
  await page.getByLabel(fieldLabel("Setup token")).fill(token);
  await page.getByLabel(fieldLabel("Username")).fill("ai-builder");
  await page
    .getByLabel(fieldLabel("Password"))
    .fill("browser-ai-builder-password-2026");
  await createWorkspace(page);
  const workspaces = await call("/api/workspaces", undefined, "GET");
  const ws = (workspaces.workspaces ?? workspaces)[0].id;
  const policy = await call("/api/ai/policy", undefined, "GET");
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
      apiKey: key,
      baseUrl: modelURL,
      allowedHosts: modelURL.replace("http://", ""),
    },
  });
  const flow = await call("/api/flows", {
    workspaceId: ws,
    name: "Greeter",
    kind: "graph",
    graph: {
      nodes: [
        {
          id: "start",
          name: "Start",
          type: "trigger.manual",
          position: [0, 0],
          parameters: {},
          settings: {},
        },
      ],
      edges: [],
      settings: {},
    },
  });

  // --- Build with AI: describe, review on the canvas, accept, save ---
  await openArea(page, "Automation");
  await nav("Flows");
  await page.getByRole("button", { name: /^Greeter/ }).click();
  await page.getByRole("button", { name: "Build with AI" }).click();
  const build = page.getByRole("complementary", { name: "Build with AI" });
  await build.getByLabel(fieldLabel("Model Credential")).selectOption(cred.id);
  await build.getByRole("button", { name: "Create", exact: true }).click();
  await build
    .getByLabel(fieldLabel("Describe the Flow"))
    .fill("Greet whoever runs this by name");
  await build.getByRole("button", { name: "Build", exact: true }).click();
  const proposal = build.getByRole("region", { name: "Proposal" });
  await expect(proposal).toContainText("Greets the user by name.");
  await expect(proposal).toContainText("Added");
  await expect(proposal).toContainText("900 tokens in");
  await expect(build.locator(".ab-plan")).toContainText(
    "a Set node that writes the greeting",
  );
  await expect(node("greet").locator(".bn-node.ai-added")).toBeVisible();
  // The canvas moves the proposal into view.
  await page.waitForTimeout(600);
  await expect(node("greet")).toBeInViewport({ ratio: 0.9 });
  await shot("proposal");
  await proposal.getByRole("button", { name: "Accept" }).click();
  await expect(node("greet").locator(".bn-node")).toBeVisible();
  await expect(node("greet").locator(".ai-added")).toHaveCount(0);
  await page.getByRole("button", { name: "Save", exact: true }).click();
  await expect(page.getByText("Saved version 2.")).toBeVisible();
  const versions = await call(
    `/api/flows/${flow.id}/versions`,
    undefined,
    "GET",
  );
  assert.equal(versions[0].note, "Built with AI: Greets the user by name.");
  // The build asked Opus 5.5, streaming, with the Builder's node index.
  const asked = requests.find((r) => r.stream);
  assert.equal(asked.model, "claude-opus-5-5");
  assert.ok(JSON.stringify(asked.system).includes("core.set: "));

  // --- Fix with AI: a run fails, the fix shows as a diff and applies ---
  await call(`/api/flows/${flow.id}/run`, { version: 2, input: {} });
  await expect(node("greet").locator(".bn-node.failed")).toBeVisible({
    timeout: 20000,
  });
  await node("greet").click();
  const details = page.locator(".nd-panel");
  await details.getByRole("button", { name: "Fix with AI" }).click();
  const fix = details.getByRole("region", { name: "Fix with AI" });
  await expect(fix.getByLabel(fieldLabel("Model Credential"))).toHaveValue(
    cred.id,
  );
  await fix.getByRole("button", { name: "Suggest a Fix" }).click();
  await expect(fix).toContainText("Falls back to there");
  await expect(fix.locator("ins")).toContainText('?? "there"');
  await shot("fix");
  await fix.getByRole("button", { name: "Apply" }).click();
  await page.getByRole("button", { name: "Save", exact: true }).click();
  await expect(page.getByText("Saved version 3.")).toBeVisible();
  const fixAsk = requests.filter((r) => r.stream).at(-1);
  assert.ok(JSON.stringify(fixAsk.messages).includes("Cannot read"));

  // --- Evaluations: import cases, run on v3, see the scores live ---
  await tab("Evaluations");
  await page.getByRole("button", { name: "New Evaluation" }).first().click();
  const editor = page.getByRole("dialog", { name: "New Evaluation" });
  await editor.getByLabel(fieldLabel("Name")).fill("Greetings");
  await editor.getByLabel(fieldLabel("Field")).fill("reply");
  await editor.getByRole("button", { name: "Add Check" }).first().click();
  await editor.getByLabel(fieldLabel("Check")).nth(1).selectOption("judge");
  await editor.getByLabel(fieldLabel("Rubric")).fill("Is the reply friendly?");
  await editor.getByLabel(fieldLabel("Model Credential")).selectOption(cred.id);
  await editor
    .getByRole("button", { name: "Create Evaluation" })
    .first()
    .click();
  await expect(page.locator(".ev-head h3")).toHaveText("Greetings");
  await page.getByRole("button", { name: "Import" }).click();
  const importer = page.getByRole("dialog", { name: "Import Cases" });
  await importer.getByLabel(fieldLabel("Cases")).fill(
    JSON.stringify([
      {
        name: "Ada",
        input: { user: { name: "Ada" } },
        expected: { reply: "Hi Ada" },
      },
      { name: "Nobody", input: {}, expected: { reply: "Hello there" } },
    ]),
  );
  await expect(importer).toContainText("2 cases to add.");
  await importer.getByRole("button", { name: "Import" }).click();
  await expect(page.getByRole("heading", { name: "Cases (2)" })).toBeVisible();
  await page.getByRole("button", { name: "Run On v3" }).click();
  const results = page.getByRole("table", { name: "Case results" });
  await expect(
    page.getByRole("heading", { name: /^Results On v3 · 75%/ }),
  ).toBeVisible({
    timeout: 30000,
  });
  await expect(results).toContainText("Ada");
  await expect(results).toContainText("expected Hello there, got Hi there");
  await expect(
    page.getByRole("table", { name: "Evaluation runs" }),
  ).toContainText("1 of 2");
  await expect(
    page.getByRole("region", { name: "Score by version" }),
  ).toContainText("v3");
  await shot("evaluations");

  // --- Changes that are not saved run too, scored by a script ---
  await page.getByRole("button", { name: "Edit", exact: true }).first().click();
  const again = page.getByRole("dialog", { name: "Edit Evaluation" });
  await again.getByLabel(fieldLabel("Check")).nth(1).selectOption("code");
  await expect(again.locator(".monaco-editor")).toBeVisible({ timeout: 30000 });
  await again.locator(".monaco-editor").first().click();
  await page.keyboard.press("Control+A");
  await page.keyboard.insertText(
    "return {score: 0.5, reason: 'Scored ' + output.reply};",
  );
  await shot("evaluation-code");
  await again.getByRole("button", { name: /^Save/ }).first().click();
  await expect(again).toHaveCount(0);
  await page.getByLabel(fieldLabel("Name")).first().fill("Greeter changed");
  await page.getByLabel("Version", { exact: true }).selectOption("0");
  await page.getByRole("button", { name: "Run Unsaved Changes" }).click();
  await expect(
    page.getByRole("heading", { name: /^Results On changes to v3/ }),
  ).toBeVisible({ timeout: 30000 });
  await expect(results).toContainText("Custom Code: Scored Hi Ada");
  // The list shows the last run.
  await expect(page.locator(".ev-list-row")).toContainText(
    "50% on changes to v3",
  );
  assert.deepEqual(errors, []);
  console.log(
    "AI Builder browser checks passed: a proposal on the canvas accepted and saved with its version note, Fix with AI on a failed node, and an Evaluation imported, run and scored live.",
  );
} catch (e) {
  await shot("failure").catch(() => {});
  throw e;
} finally {
  await browser.close();
  server?.kill();
  model.close();
}
