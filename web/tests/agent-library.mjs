import { chromium, expect } from "@playwright/test";
import { createServer } from "node:http";
import assert from "node:assert/strict";
import { openArea, createWorkspace } from "./support.mjs";

// The Agent Library against the real server and a mock Anthropic endpoint:
// a sandbox template, a volume and an agent configuration are made on their
// tabs; a Flow's agent uses the configuration instead of settings of its
// own; an Evaluation tries the form's unsaved settings; an agent in a Flow
// is saved to the library; and a script and a Coding Agent choose the
// template and the volume.
const base = process.env.WMI_BASE_URL;
if (!base) throw new Error("Set WMI_BASE_URL for a disposable test workspace");
const token = process.env.WMI_SETUP_TOKEN;
if (!token) throw new Error("Set WMI_SETUP_TOKEN");
const key = "sk-ant-browser-0123456789abcdef";
const systems = [];
// The model answers with the system prompt it was given.
const model = createServer((req, res) => {
  let raw = "";
  req.on("data", (c) => (raw += c));
  req.on("end", () => {
    const body = JSON.parse(raw || "{}");
    const system =
      typeof body.system === "string"
        ? body.system
        : (body.system ?? []).map((b) => b.text).join("");
    systems.push(system);
    const text = system.includes("Be kind.") ? "Kind" : "Brief";
    const usage = { input_tokens: 40, output_tokens: 8 };
    const message = {
      id: "m",
      type: "message",
      role: "assistant",
      model: body.model,
      stop_reason: "end_turn",
    };
    if (!body.stream) {
      res.writeHead(200, { "Content-Type": "application/json" });
      res.end(
        JSON.stringify({
          ...message,
          content: [{ type: "text", text }],
          usage,
        }),
      );
      return;
    }
    res.writeHead(200, { "Content-Type": "text/event-stream" });
    for (const event of [
      { type: "message_start", message: { ...message, content: [], usage } },
      {
        type: "content_block_start",
        index: 0,
        content_block: { type: "text", text: "" },
      },
      {
        type: "content_block_delta",
        index: 0,
        delta: { type: "text_delta", text },
      },
      { type: "content_block_stop", index: 0 },
      {
        type: "message_delta",
        delta: { stop_reason: "end_turn" },
        usage: { output_tokens: 8 },
      },
      { type: "message_stop" },
    ])
      res.write(`event: ${event.type}\ndata: ${JSON.stringify(event)}\n\n`);
    res.end();
  });
});
await new Promise((resolve) => model.listen(0, "127.0.0.1", resolve));
const modelURL = `http://127.0.0.1:${model.address().port}`;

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
  if (dir) await page.screenshot({ path: `${dir}/agent-library-${name}.png` });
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
      `^${name.replace(/[()]/g, "\\$&")}( Required| \\(optional\\))?$`,
    ),
  );
const libraryTab = (name) =>
  page
    .getByRole("tablist", { name: "Agent Library" })
    .getByRole("tab", { name, exact: true })
    .click();
const row = (name) => page.getByRole("row", { name: new RegExp("^" + name) });

try {
  await page.goto(base);
  await field(page, "Setup token").fill(token);
  await field(page, "Username").fill("agent-library");
  await field(page, "Password").fill("browser-agent-library-password-2026");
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
      apiKey: key,
      baseUrl: modelURL,
      allowedHosts: modelURL.replace("http://", ""),
    },
  });

  await call("/api/environments", {
    name: "docker-02",
    endpoint: "unix:///var/run/docker.sock",
  });

  // --- A sandbox template ---
  await openArea(page, "Automation");
  await nav("Agent Library");
  await expect(page.getByText("No Configurations Yet")).toBeVisible();
  await libraryTab("Sandbox Templates");
  await page.getByRole("button", { name: "New Template" }).click();
  let dialog = page.getByRole("dialog", { name: "New Sandbox Template" });
  await field(dialog, "Name").fill("Coding Agent");
  await field(dialog, "Description").fill("Node, Python and Git");
  await field(dialog, "Image").fill("node:24-bookworm");
  await field(dialog, "Time Limit (minutes)").fill("20");
  await field(dialog, "CPUs").fill("4");
  await shot("template");
  await dialog.getByRole("button", { name: "Save Template" }).click();
  await expect(row("Coding Agent")).toContainText("4 CPUs, 4 GB, 20 min");
  await expect(row("Coding Agent")).toContainText("Full");
  await page.getByRole("button", { name: "Edit Coding Agent" }).click();
  dialog = page.getByRole("dialog", { name: "Edit Sandbox Template" });
  await field(dialog, "Network").selectOption("none");
  await dialog.getByRole("button", { name: "Save Template" }).click();
  await expect(row("Coding Agent")).toContainText("None");
  await shot("templates");

  // --- A volume ---
  await libraryTab("Volumes");
  await page.getByRole("button", { name: "New Volume" }).click();
  dialog = page.getByRole("dialog", { name: "New Volume" });
  await field(dialog, "Name").fill("orders-repo");
  await field(dialog, "Server").selectOption({ label: "docker-02" });
  await field(dialog, "Holds").fill("Agent memory and a Git checkout");
  await field(dialog, "Copy To").fill("agent-files");
  await dialog.getByRole("button", { name: "Save Volume" }).click();
  await expect(row("orders-repo")).toContainText("0 MB of 5 GB");
  await expect(row("orders-repo")).toContainText(
    "Storage: agent-files, after each run",
  );
  await shot("volumes");

  // --- A configuration with a tool ---
  await libraryTab("Configurations");
  await page.getByRole("button", { name: "New Configuration" }).click();
  const form = page.getByRole("region", { name: "New Configuration" });
  await field(form, "Name").fill("Support Agent");
  await field(form, "Description").fill("Answers tickets from the handbook");
  await field(form, "Model Credential").selectOption(cred.id);
  await field(form, "Model").fill("claude-opus-5-6");
  await field(form, "System prompt").fill("Be brief.");
  await field(form, "Add a tool").selectOption("core.set");
  dialog = page.getByRole("dialog");
  await field(dialog, "Name").first().fill("Tidy Up");
  await dialog.getByRole("button", { name: "Done" }).click();
  await expect(form.getByRole("listitem")).toContainText("Tidy Up");
  await form.getByRole("button", { name: "Save Configuration" }).click();
  await expect(row("Support Agent")).toContainText("claude-opus-5-6");
  await expect(row("Support Agent")).toContainText("Tidy Up");
  await expect(row("Support Agent")).toContainText("Not used");
  const [saved] = await get(
    "/api/agent-library/configurations?workspaceId=" + ws,
  );
  assert.equal(saved.config.tools.length, 1);

  // --- A Flow's agent uses it ---
  const node = (id, name, type, parameters, x, y = 0) => ({
    id,
    name,
    type,
    position: [x, y],
    parameters,
    settings: {},
  });
  const flow = await call("/api/flows", {
    workspaceId: ws,
    name: "Answers",
    kind: "graph",
    graph: {
      nodes: [
        node("start", "Start", "trigger.manual", {}, 0),
        {
          ...node(
            "agent",
            "Helper",
            "ai.agent",
            { prompt: "Hi", model: "claude-opus-5-6" },
            260,
          ),
          credentials: { credential: cred.id },
        },
        node(
          "coder",
          "Coding Agent",
          "ai.coder",
          {
            task: "Fix it",
            agent: "command",
            command: "true",
            sandbox: (
              await get("/api/agent-library/sandboxes?workspaceId=" + ws)
            )[0].id,
          },
          0,
          -130,
        ),
      ],
      edges: [
        { id: "e1", source: "start", target: "agent" },
        { id: "e2", source: "start", target: "coder" },
      ],
      settings: {},
    },
  });
  await nav("Flows");
  await page.getByRole("button", { name: /^Answers/ }).click();
  await page.locator('.react-flow__node[data-id="agent"]').click();
  const details = page.locator(".nd-panel");
  await expect(field(details, "Model Credential")).toBeVisible();
  // Its own settings can go to the library first.
  await details.getByRole("button", { name: "Save to Agent Library" }).click();
  dialog = page.getByRole("dialog", { name: "Save to Agent Library" });
  await field(dialog, "Name").fill("From the Flow");
  await dialog.getByRole("button", { name: "Save", exact: true }).click();
  await expect(details).toContainText("Saved as From the Flow.");
  await field(details, "Configuration").selectOption({
    label: "Support Agent",
  });
  await expect(field(details, "Model Credential")).toHaveCount(0);
  await expect(field(details, "System prompt")).toHaveCount(0);
  await shot("agent");
  // The Coding Agent chooses the template and the volume.
  await page.locator('.react-flow__node[data-id="coder"]').click();
  await expect(field(details, "Sandbox Template")).toContainText(
    "Coding Agent",
  );
  await field(details, "Volume").selectOption("orders-repo");
  await field(details, "Agent").selectOption("claude");
  await shot("coder");
  await field(details, "Agent").selectOption("command");
  await page.getByRole("button", { name: "Save", exact: true }).click();
  await expect(page.getByText("Saved version 2.")).toBeVisible();
  const kept = (await get("/api/flows/" + flow.id)).graph.nodes;
  assert.equal(
    kept.find((n) => n.id === "agent").parameters.configuration,
    saved.id,
  );
  assert.equal(
    kept.find((n) => n.id === "coder").parameters.volume,
    "orders-repo",
  );

  // --- Evaluate the form's unsaved settings ---
  const evaluations = `/api/flows/${flow.id}/evaluations`;
  const evaluation = await call(evaluations, {
    name: "Tone",
    target: "agent",
    checks: [{ kind: "contains", field: "output" }],
  });
  await call(`${evaluations}/${evaluation.id}/cases`, {
    name: "Greeting",
    input: { message: "Hi" },
    expected: { output: "Kind" },
  });
  await nav("Agent Library");
  await expect(row("Support Agent")).toContainText("Answers");
  await page.getByRole("button", { name: "Edit Support Agent" }).click();
  const edit = page.getByRole("region", { name: "Support Agent", exact: true });
  await field(edit, "System prompt").fill("Be kind.");
  await shot("configuration");
  await edit.getByRole("button", { name: "Evaluate" }).click();
  dialog = page.getByRole("dialog", { name: "Evaluate Support Agent" });
  await expect(dialog).toContainText("nothing is saved");
  await dialog.getByRole("button", { name: "Run Evaluation" }).click();
  await expect(dialog).toContainText("All 1 Passed", { timeout: 20000 });
  await shot("evaluate");
  assert.ok(systems.at(-1).includes("Be kind."));
  assert.equal(
    (await get("/api/agent-library/configurations/" + saved.id)).version,
    1,
  );
  await dialog
    .getByRole("button", { name: "Close", exact: true })
    .first()
    .click();
  await edit.getByRole("button", { name: "Save Configuration" }).click();
  await expect(edit).toContainText("Version 2.");
  await edit.getByRole("button", { name: "Versions" }).click();
  dialog = page.getByRole("dialog", { name: "Versions of Support Agent" });
  await dialog
    .getByRole("button", { name: "Load version 1 into the form" })
    .click();
  await expect(field(edit, "System prompt")).toHaveValue("Be brief.");

  // --- A script runs in the template ---
  await call("/api/actions", {
    workspaceId: ws,
    name: "build",
    runtime: "bash",
    script: "true",
    settings: {
      sandboxTemplate: (
        await get("/api/agent-library/sandboxes?workspaceId=" + ws)
      )[0].id,
    },
  });
  await nav("Scripts");
  await page.getByRole("button", { name: "New Script" }).first().click();
  dialog = page.getByRole("dialog", { name: "New Script" });
  await field(dialog, "Sandbox Template").selectOption({
    label: "Coding Agent",
  });
  await dialog.getByRole("button", { name: "Add Volume" }).click();
  await field(dialog, "Volume 1").selectOption("orders-repo");
  await field(dialog, "Copy Artifacts To").fill("builds");
  await expect(field(dialog, "Sandbox")).toHaveCount(0);
  await field(dialog, "Copy Artifacts To").scrollIntoViewIfNeeded();
  await shot("script");

  // The phone layout keeps every column readable.
  await dialog.getByRole("button", { name: "Cancel" }).click();
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto(base + "/#Agent Library");
  await expect(row("Support Agent")).toBeVisible();
  assert.ok(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= innerWidth + 1,
    ),
    "the page scrolls sideways on a phone",
  );
  await shot("phone");
  assert.deepEqual(errors, []);
  console.log("agent library passed");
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
}
