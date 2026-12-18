import { chromium, expect as baseExpect } from "@playwright/test";
import { createServer } from "node:http";
import { mkdirSync } from "node:fs";
import assert from "node:assert/strict";
import { fieldLabel } from "./support.mjs";

// AI Local Models and assistant evaluations against the real server, a fake
// Ollama and a fake chat model (docs/AI-LOCAL-MODELS.md,
// docs/AI-EVALUATIONS.md): an administrator adds a model server, checks it,
// sees its models and GPU memory, tests a model's speed, and uses it as the
// Ollama provider; then adds an assistant evaluation and runs it. Pages at
// 1440, 390 and 320 px without sideways scrolling. WMI_SHOTS saves
// screenshots into that folder.
const base = process.env.WMI_BASE_URL;
if (!base) throw new Error("Set WMI_BASE_URL for a disposable test workspace");
const token = process.env.WMI_SETUP_TOKEN;
if (!token) throw new Error("Set WMI_SETUP_TOKEN");

// One fake serves both Ollama's API and the OpenAI-compatible chat API.
const fake = createServer((req, res) => {
  let body = "";
  req.on("data", (c) => (body += c));
  req.on("end", () => {
    const json = (v) => {
      res.setHeader("Content-Type", "application/json");
      res.end(JSON.stringify(v));
    };
    switch (req.url) {
      case "/api/version":
        return json({ version: "0.5.0" });
      case "/api/tags":
        return json({
          models: [
            {
              name: "llama3.1:8b",
              size: 4.9e9,
              details: {
                family: "llama",
                parameter_size: "8B",
                quantization_level: "Q4_K_M",
              },
            },
            { name: "nomic-embed-text:latest", size: 2.7e8, details: {} },
          ],
        });
      case "/api/ps":
        return json({
          models: [{ name: "llama3.1:8b", size: 6e9, size_vram: 5.5e9 }],
        });
      case "/api/generate":
        return json({ done: true, eval_count: 64, eval_duration: 1600000000 });
      case "/v1/models":
        return json({ data: [{ id: "llama3.1:8b" }] });
    }
    res.writeHead(200, { "Content-Type": "text/event-stream" });
    const send = (v) => res.write(`data: ${JSON.stringify(v)}\n\n`);
    send({
      choices: [{ delta: { content: "Two incidents are open." } }],
    });
    send({ choices: [{ delta: {}, finish_reason: "stop" }] });
    send({ choices: [], usage: { prompt_tokens: 20, completion_tokens: 10 } });
    res.end("data: [DONE]\n\n");
  });
});
await new Promise((r) => fake.listen(0, "127.0.0.1", r));
const fakeURL = `http://127.0.0.1:${fake.address().port}`;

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
const go = (page, hash) =>
  page.goto(base + "/#" + encodeURIComponent(hash), { waitUntil: "load" });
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
  await page.getByLabel(fieldLabel("Username")).fill("ai5-admin");
  await page
    .getByLabel(fieldLabel("Password"))
    .fill("browser-ai5-password-2026");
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
    return res.status() === 204 ? null : res.json();
  };

  // Add a model server.
  await go(page, "AI local models");
  await page.getByRole("heading", { name: "AI Local Models" }).waitFor();
  await expect(page.getByText("No Model Servers")).toBeVisible();
  await page.getByRole("button", { name: "Add Model Server" }).first().click();
  const dialog = page.getByRole("dialog");
  await dialog.getByLabel(fieldLabel("Name")).fill("GPU box");
  await dialog.getByLabel(fieldLabel("Address")).fill(fakeURL);
  await dialog.getByLabel(fieldLabel("GPU Memory (MB)")).fill("8192");
  await dialog.getByRole("button", { name: "Add Model Server" }).click();
  await expect(page.getByRole("cell", { name: /GPU box/ })).toBeVisible();

  // A public address is refused with the reason.
  await page.getByRole("button", { name: "Add Model Server" }).first().click();
  await dialog.getByLabel(fieldLabel("Name")).fill("Public");
  await dialog
    .getByLabel(fieldLabel("Address"))
    .fill("http://203.0.113.9:11434");
  await dialog.getByRole("button", { name: "Add Model Server" }).click();
  await expect(dialog.getByText(/own network/)).toBeVisible();
  await dialog.getByRole("button", { name: "Cancel" }).click();

  // Check it, open its models and test a model's speed.
  await page.getByRole("button", { name: "Check Now" }).click();
  await expect(page.getByText(/Up, \d+ ms/)).toBeVisible();
  await expect(page.getByText("2 (1 loaded)")).toBeVisible();
  await page.getByRole("button", { name: "Models", exact: true }).click();
  await expect(page.getByText("llama3.1:8b").first()).toBeVisible();
  await page.getByRole("button", { name: "Test Speed" }).first().click();
  await expect(page.getByText(/40 tokens\/s/).first()).toBeVisible();
  await shoot(page, "ai-local-models");

  // Use it as the Ollama provider.
  await page.getByRole("button", { name: "Use As Provider" }).click();
  await page.getByRole("button", { name: "Use As Provider" }).last().click();
  await expect(page.getByRole("cell", { name: "ai_ollama" })).toBeVisible();
  const policy = await call("GET", "/api/ai/policy");
  const ollama = policy.providers.find((p) => p.name === "ai_ollama");
  assert.equal(ollama.policy.endpoint, fakeURL + "/v1");
  assert.deepEqual(ollama.policy.models, [
    "llama3.1:8b",
    "nomic-embed-text:latest",
  ]);

  // The deploy form.
  await page.getByRole("button", { name: "Deploy Ollama" }).click();
  await expect(page.getByLabel(fieldLabel("Private Address"))).toBeVisible();
  await shoot(page, "ai-deploy-ollama");
  await page
    .getByRole("dialog")
    .getByRole("button", { name: "Cancel" })
    .click();

  for (const width of [390, 320]) {
    await page.setViewportSize({ width, height: 900 });
    await go(page, "AI local models");
    await expect(page.getByText("GPU box").first()).toBeVisible();
    await noSideways(page, `Local Models at ${width}`);
    await shoot(page, "ai-local-models");
  }
  await page.setViewportSize({ width: 1440, height: 1000 });

  // An assistant evaluation, run from the page.
  await call("PUT", "/api/ai/assistant/prefs", {
    showButton: false,
    position: "bottom-right",
    hiddenPages: [],
    shareContext: false,
    provider: "ai_ollama",
    model: "llama3.1:8b",
    finishInBackground: false,
  });
  await go(page, "AI evaluations");
  await page
    .getByRole("heading", { name: "Assistant And Helper Evaluations" })
    .waitFor();
  await page.getByRole("button", { name: "Add Evaluation" }).click();
  const form = page.getByRole("dialog");
  await form.getByLabel(fieldLabel("Name")).fill("Morning checks");
  await form.getByLabel(fieldLabel("Case Name")).fill("Open incidents");
  await form
    .getByLabel(fieldLabel("Message"))
    .fill("Which incidents are open?");
  await form.getByLabel(fieldLabel("The Answer Must Say")).fill("incidents");
  await form.getByLabel(fieldLabel("The Answer Must Not Say")).fill("password");
  await form.getByRole("button", { name: "Save Evaluation" }).click();
  await expect(
    page.getByRole("rowheader", { name: "Morning checks" }),
  ).toBeVisible();
  await page.getByRole("button", { name: "Run", exact: true }).click();
  const results = page.getByRole("dialog");
  await expect(results.getByText(/Passed: Shows no secret/)).toBeVisible();
  await shoot(page, "ai-evaluations-run");
  await page.keyboard.press("Escape");
  for (const width of [390, 320]) {
    await page.setViewportSize({ width, height: 900 });
    await go(page, "AI evaluations");
    await expect(page.getByText("Morning checks").first()).toBeVisible();
    await noSideways(page, `Evaluations at ${width}`);
    await shoot(page, "ai-evaluations");
  }
  assert.deepEqual(errors, []);
  console.log("ai5 browser test passed");
} catch (e) {
  if (process.env.WMI_FAILURE_SCREENSHOT)
    await page.screenshot({
      path: process.env.WMI_FAILURE_SCREENSHOT,
      fullPage: true,
    });
  throw e;
} finally {
  await browser.close();
  fake.close();
}
