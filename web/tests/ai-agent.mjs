import { chromium, expect } from "@playwright/test";
import { spawn } from "node:child_process";
import { createServer } from "node:http";
import assert from "node:assert/strict";
import { fieldLabel, openArea, createWorkspace } from "./support.mjs";

// AI in Flows against the real server and a mock Anthropic endpoint: an
// agent's Tools handle with a node as its tool, the Agent's and the Chat
// node's details, a signed-in chat on its hosted page with the tool call
// and reply, the conversation listed in Node Details, the AI Usage page
// with its limits, and the phone layout of the chat.
const base = process.env.WMI_BASE_URL;
if (!base) throw new Error("Set WMI_BASE_URL for a disposable test workspace");
const key = "sk-ant-browser-0123456789abcdef";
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
    const last = body.messages.at(-1);
    const answered =
      Array.isArray(last.content) && last.content[0]?.type === "tool_result";
    res.writeHead(200, { "Content-Type": "application/json" });
    res.end(
      JSON.stringify({
        id: "m",
        type: "message",
        role: "assistant",
        model: "claude-sonnet-5-5",
        stop_reason: answered ? "end_turn" : "tool_use",
        content: answered
          ? [
              {
                type: "text",
                text: "**pangolin** is unhealthy; the others are fine.",
              },
            ]
          : [
              {
                type: "tool_use",
                id: "toolu_1",
                name: "list_stacks",
                input: { server: "staff01" },
              },
            ],
        usage: { input_tokens: answered ? 220 : 180, output_tokens: 14 },
      }),
    );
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
  if (dir) await page.screenshot({ path: `${dir}/ai-agent-${name}.png` });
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

try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel(fieldLabel("Username")).fill("ai-admin");
  await page
    .getByLabel(fieldLabel("Password"))
    .fill("browser-ai-agent-password-2026");
  await createWorkspace(page);
  const workspaces = await call("/api/workspaces", undefined, "GET");
  const ws = (workspaces.workspaces ?? workspaces)[0].id;
  // Cloud providers are off until an administrator turns them on.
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
  const n = (id, name, type, x, y, parameters, settings = {}) => ({
    id,
    name,
    type,
    position: [x, y],
    parameters,
    settings,
  });
  const flow = await call("/api/flows", {
    workspaceId: ws,
    name: "Ops Assistant",
    kind: "graph",
    graph: {
      nodes: [
        n("chat", "Chat", "trigger.chat", 0, 0, {
          path: "/ops-assistant",
          title: "Ops Assistant",
          auth: "user",
        }),
        {
          ...n("agent", "Agent", "ai.agent", 300, 0, {
            model: "claude-sonnet-5-5",
            stream: false,
            memory: "conversation",
          }),
          credentials: { credential: cred.id },
        },
        n(
          "stacks",
          "List Stacks",
          "core.set",
          300,
          220,
          {
            mode: "json",
            include: "none",
            json: '{{ { stacks: [{name: "pangolin", health: "bad"}, {name: "authentik", health: "good"}], server: $tool.input.server } }}',
          },
          {
            tool: {
              description: "Lists the Stacks on a Server with their health.",
              inputs: [{ name: "server", type: "string", required: true }],
            },
          },
        ),
      ],
      edges: [
        { id: "e1", source: "chat", target: "agent" },
        {
          id: "t1",
          source: "agent",
          sourceHandle: "tools",
          target: "stacks",
          targetHandle: "tool",
        },
      ],
      settings: {},
    },
  });

  // The Builder: the tool hangs from the agent's Tools handle.
  await openArea(page, "Automation");
  await nav("Flows");
  await page.getByRole("button", { name: /^Ops Assistant/ }).click();
  await expect(node("agent").locator(".bn-tools-handle")).toBeVisible();
  await expect(node("stacks").locator(".as-tool")).toBeVisible();
  await expect(node("stacks")).toContainText("Tool · list_stacks");
  await expect(page.locator(".react-flow__edge.tool")).toHaveCount(1);
  await pick("agent");
  const tools = panel().getByRole("region", { name: "Tools" });
  await expect(tools.getByRole("heading")).toHaveText("Tools · 1");
  await expect(tools).toContainText("list_stacks");
  await shot("builder");
  await pick("stacks");
  const tool = panel().getByRole("region", { name: "Tool" });
  await expect(tool).toContainText("Tool of Agent");
  await expect(tool.getByLabel("Input 1 name")).toHaveValue("server");
  await pick("chat");
  const chat = panel().getByRole("region", { name: "Chat" });
  await expect(chat.locator(".nd-chat-url")).toHaveText(
    new URL(base).origin + "/chat/ops-assistant",
  );
  await expect(chat.getByRole("link", { name: "Open Chat" })).toBeVisible();

  // The hosted page: the tool call shows, then the reply.
  const chatPage = await context.newPage();
  chatPage.on("pageerror", (e) => errors.push(e.message));
  await chatPage.goto(base + "/chat/ops-assistant");
  await expect(
    chatPage.getByRole("heading", { name: "Ops Assistant" }),
  ).toBeVisible();
  await chatPage
    .getByLabel("Message")
    .fill("Which stacks on staff01 are unhealthy?");
  await chatPage.getByRole("button", { name: "Send" }).click();
  await expect(chatPage.locator(".chat-msg.bot").last()).toContainText(
    "pangolin is unhealthy; the others are fine.",
  );
  await expect(chatPage.locator(".chat-msg.bot strong")).toHaveText("pangolin");
  const dir = process.env.WMI_SCREENSHOT_DIR;
  if (dir) await chatPage.screenshot({ path: `${dir}/ai-agent-chat.png` });
  await chatPage.setViewportSize({ width: 390, height: 844 });
  assert.ok(
    await chatPage.evaluate(
      () => document.documentElement.scrollWidth <= window.innerWidth + 1,
    ),
    "The chat page overflows on a phone",
  );
  if (dir)
    await chatPage.screenshot({ path: `${dir}/ai-agent-chat-phone.png` });
  await chatPage.close();

  // Node Details lists the conversation, live.
  await pick("agent");
  await panel()
    .getByRole("tablist", { name: "Node details" })
    .getByRole("tab", { name: "Settings", exact: true })
    .click();
  await expect(
    panel().getByRole("region", { name: "Conversations" }),
  ).toContainText(/1 conversation|Clear Conversation/);

  // What the reply's requests used, and cost, beside its output.
  await page.reload();
  await page.getByRole("button", { name: /^Ops Assistant/ }).click();
  await page.getByRole("tab", { name: "Executions" }).click();
  await page
    .getByRole("main")
    .getByRole("button", { name: /Agent/ })
    .first()
    .click();
  await expect(page.locator(".nd-used")).toHaveText(
    /^2 AI requests · 400 tokens in · 28 out · \$0\.0011$/,
  );
  await shot("cost");

  // AI Usage: the calls by model and Flow, and a limit.
  await page.goto(base + "/#AI%20usage");
  await expect(
    page.getByRole("heading", { name: /^AI Usage/, level: 1 }),
  ).toBeVisible();
  await expect(page.locator(".ai-provider")).toContainText("Anthropic");
  const byModel = page.getByRole("table").first();
  await expect(byModel).toContainText("claude-sonnet-5-5");
  await expect(page.getByRole("table").nth(1)).toContainText("Ops Assistant");
  await call(
    "/api/flows/ai/limits",
    {
      workspaceId: ws,
      provider: "ai_anthropic",
      scope: "instance",
      monthlyTokens: 400,
    },
    "PUT",
  );
  await expect(page.locator(".ai-provider")).toContainText("of 400 tokens");
  await expect(page.locator(".ai-provider")).toContainText("Limit reached");
  await shot("usage");
  assert.deepEqual(errors, []);
  console.log(
    "AI browser checks passed: the Tools handle and tool node, Agent, Tool and Chat details, a signed-in chat with a tool call and reply, the phone chat, the conversation in Node Details, and AI Usage with a live limit.",
  );
} finally {
  await browser.close();
  server?.kill();
  model.close();
}
