import { chromium, expect as baseExpect } from "@playwright/test";
import { createServer } from "node:http";
import { mkdirSync } from "node:fs";
import assert from "node:assert/strict";
import { fieldLabel } from "./support.mjs";

// Error Help against the real server and a fake local model
// (docs/AI-ASSISTANT.md, Error Help And Logs): no Help With AI button until
// an administrator turns Error Help on in AI Policy, then one on a failed
// execution; pressing it sends nothing and shows What Will Be Shared, a
// part can be left out, and sending opens the reply on the AI Assistant
// page, where the message says something was shared. The policy page and
// the preview at 390 and 320 px without sideways scrolling.
// WMI_SHOTS saves screenshots at 1440 and 390 px into that folder.
const base = process.env.WMI_BASE_URL;
if (!base) throw new Error("Set WMI_BASE_URL for a disposable test workspace");
const token = process.env.WMI_SETUP_TOKEN;
if (!token) throw new Error("Set WMI_SETUP_TOKEN");

// The fake model records what it was sent.
const received = [];
const model = createServer((req, res) => {
  if (req.url === "/v1/models") {
    res.setHeader("Content-Type", "application/json");
    res.end('{"data":[{"id":"fake-chat"}]}');
    return;
  }
  let body = "";
  req.on("data", (c) => (body += c));
  req.on("end", () => {
    received.push(body);
    res.writeHead(200, { "Content-Type": "text/event-stream" });
    const send = (v) => res.write(`data: ${JSON.stringify(v)}\n\n`);
    send({
      choices: [
        {
          delta: {
            content: "The pull failed because the engine is not reachable.",
          },
        },
      ],
    });
    send({ choices: [{ delta: {}, finish_reason: "stop" }] });
    send({ choices: [], usage: { prompt_tokens: 20, completion_tokens: 10 } });
    res.end("data: [DONE]\n\n");
  });
});
await new Promise((r) => model.listen(0, "127.0.0.1", r));
const modelURL = `http://127.0.0.1:${model.address().port}/v1`;

const shots = process.env.WMI_SHOTS;
if (shots) mkdirSync(shots, { recursive: true });
const browser = await chromium.launch({
  headless: true,
  ...(process.env.WMI_BROWSER_EXECUTABLE
    ? { executablePath: process.env.WMI_BROWSER_EXECUTABLE }
    : {}),
});
const expect = baseExpect.configure({ timeout: 20000 });
const errors = [];
const headers = { "X-WMI-Request": "1" };
const go = (page, hash) => page.goto(base + "/#" + hash, { waitUntil: "load" });
const shoot = async (page, name) => {
  if (!shots) return;
  const w = page.viewportSize()?.width ?? 0;
  await page.waitForTimeout(500);
  await page.screenshot({ path: `${shots}/${name}-${w}.png`, fullPage: true });
};
const noSideways = async (page, what) => {
  const overflow = await page.evaluate(
    () =>
      document.documentElement.scrollWidth -
      document.documentElement.clientWidth,
  );
  assert.ok(overflow <= 0, `${what} scrolls sideways by ${overflow} px`);
};

const context = await browser.newContext({
  viewport: { width: 1440, height: 1000 },
  ignoreHTTPSErrors: true,
});
const page = await context.newPage();
page.on("pageerror", (e) => errors.push(e.message));
try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel(fieldLabel("Username")).fill("ai4-admin");
  await page
    .getByLabel(fieldLabel("Password"))
    .fill("browser-ai4-password-2026");
  await page.getByRole("button", { name: "Create workspace" }).first().click();
  await page
    .getByRole("heading", { name: "Operations Overview", exact: true })
    .waitFor();
  const call = async (method, path, data) => {
    const res = await page.request.fetch(base + path, {
      method,
      headers,
      data,
    });
    assert.ok(res.ok(), `${method} ${path}: ${await res.text()}`);
    return res.json();
  };
  const rules = await call(
    "GET",
    "/api/ai/permissions/rules?layer=instance&subject=",
  );
  await call("POST", "/api/ai/permissions/preset", {
    layer: "instance",
    preset: "troubleshoot",
    apply: true,
    reason: "Browser test",
    version: rules.version,
  });
  const policy = await call("GET", "/api/ai/policy");
  const ollama = policy.providers.find((p) => p.name === "ai_ollama");
  await call("PUT", "/api/ai/policy/providers/ai_ollama", {
    cloudMode: "none",
    keyMode: "per_user",
    endpoint: modelURL,
    version: ollama.policy.version,
  });
  await call("PUT", "/api/ai/assistant/prefs", {
    showButton: true,
    position: "bottom-right",
    hiddenPages: [],
    shareContext: true,
    provider: "ai_ollama",
    model: "fake-chat",
    finishInBackground: false,
  });

  // A failed execution: an image pull on an engine that is not there.
  const env = await call("POST", "/api/environments", {
    name: "no-engine",
    endpoint: "unix:///var/run/docker.sock",
    tags: [],
  });
  const job = await call("POST", `/api/environments/${env.id}/images/pull`, {
    image: "nginx:1.27",
  });
  for (let i = 0; i < 60; i++) {
    const j = await call("GET", `/api/jobs/${job.id}`);
    if (j.state === "failed") break;
    await page.waitForTimeout(1000);
  }
  const run = `Executions?run=${job.id}`;

  // No button while Error Help is off in the policy.
  await go(page, run);
  const output = page.getByRole("tab", { name: /Output/ });
  if (await output.count()) await output.first().click();
  await expect(page.getByText(/failed/i).first()).toBeVisible();
  await page.waitForTimeout(800);
  await expect(page.getByRole("button", { name: "Help With AI" })).toHaveCount(
    0,
  );

  // The administrator turns it on.
  await go(page, encodeURIComponent("AI policy"));
  await page.getByRole("heading", { name: "AI Policy" }).waitFor();
  await page.getByLabel("Offer Help With AI on errors and failed runs").check();
  await page.getByRole("button", { name: "Save Policy" }).click();
  await expect(page.getByRole("status")).toContainText("Policy saved.");
  await shoot(page, "ai-policy-help");

  // The button on the failed run; the preview sends nothing.
  await page.goto(base + "/#" + run, { waitUntil: "load" });
  await page.reload({ waitUntil: "load" });
  if (await output.count()) await output.first().click();
  const help = page.getByRole("button", { name: "Help With AI" }).first();
  await expect(help).toBeVisible();
  await help.click();
  const dialog = page.getByRole("dialog", { name: "What Will Be Shared" });
  await expect(dialog).toContainText("Nothing has been sent yet");
  await expect(dialog.getByLabel("Error")).toBeChecked();
  assert.equal(received.length, 0, "a preview reached the model");
  await shoot(page, "ai-help-preview");
  // Leave out the summary of the run, then send.
  const about = dialog.getByLabel(/^About /);
  await about.uncheck();
  await dialog.getByRole("button", { name: "Send To Assistant" }).click();
  await page.getByRole("heading", { name: "AI Assistant" }).waitFor();
  const log = page.getByRole("list", { name: "Conversation" });
  await expect(log).toContainText("engine is not reachable");
  await expect(log).toContainText("Sent with what you chose to share");
  assert.equal(received.length, 1);
  assert.ok(received[0].includes("WMI-DATA"), "the error went as data");
  assert.ok(!received[0].includes("Started by"), "a part left out was sent");
  await shoot(page, "ai-help-reply");

  // Phones: the policy page and the preview fit at 390 and 320 px.
  for (const width of [390, 320]) {
    await page.setViewportSize({ width, height: 844 });
    await go(page, encodeURIComponent("AI policy"));
    await page.getByRole("heading", { name: "AI Policy" }).waitFor();
    await noSideways(page, `AI Policy at ${width} px`);
    if (width === 390) await shoot(page, "ai-policy-help");
    await page.goto(base + "/#" + run, { waitUntil: "load" });
    await page.reload({ waitUntil: "load" });
    if (await output.count()) await output.first().click();
    await help.click();
    await expect(dialog).toContainText("Nothing has been sent yet");
    await noSideways(page, `the preview at ${width} px`);
    if (width === 390) await shoot(page, "ai-help-preview");
    await dialog.getByRole("button", { name: "Cancel" }).click();
  }
  assert.equal(received.length, 1, "a preview reached the model");
  assert.deepEqual(errors, []);
  console.log("AI4 Error Help browser test passed");
} catch (e) {
  if (process.env.WMI_FAILURE_SCREENSHOT)
    await page.screenshot({
      path: process.env.WMI_FAILURE_SCREENSHOT,
      fullPage: true,
    });
  throw e;
} finally {
  await browser.close();
  model.close();
}
