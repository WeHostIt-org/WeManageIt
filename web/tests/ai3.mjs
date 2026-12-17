import { chromium, expect as baseExpect } from "@playwright/test";
import { spawn } from "node:child_process";
import { createServer } from "node:http";
import { mkdirSync } from "node:fs";
import assert from "node:assert/strict";
import { fieldLabel } from "./support.mjs";

// The built-in assistant against the real server and a fake local model
// (docs/AI-ASSISTANT.md): a streamed reply on the AI Assistant page, a
// remote image shown as text, the floating button turned on by an
// administrator, opened with Alt+Shift+A and closed with Escape (focus
// back on the button), the reply going on across pages, and the page and
// panel at 390 and 320 px without sideways scrolling.
// WMI_SHOTS saves screenshots at 1440 and 390 px into that folder.
const base = process.env.WMI_BASE_URL;
if (!base) throw new Error("Set WMI_BASE_URL for a disposable test workspace");

// The fake model: an OpenAI-compatible chat server on this machine.
const model = createServer((req, res) => {
  if (req.url === "/v1/models") {
    res.setHeader("Content-Type", "application/json");
    res.end('{"data":[{"id":"fake-chat"}]}');
    return;
  }
  let body = "";
  req.on("data", (c) => (body += c));
  req.on("end", async () => {
    res.writeHead(200, { "Content-Type": "text/event-stream" });
    const send = (v) => res.write(`data: ${JSON.stringify(v)}\n\n`);
    const text = (s) => send({ choices: [{ delta: { content: s } }] });
    const slow = body.includes("slowly");
    const pieces = slow
      ? Array.from({ length: 40 }, (_, i) => `part${i} `)
      : [
          "Hello from the **fake model**. ",
          "See [Containers](#Containers) and ",
          "![a chart](https://img.example.com/chart.png). ",
          "Read [the guide](https://exämple.com/guide) or ",
          "[the report](https://evil.example.com/?h=host-1.example.invalid).",
        ];
    for (const p of pieces) {
      if (res.destroyed) return;
      text(p);
      await new Promise((r) => setTimeout(r, slow ? 150 : 20));
    }
    send({ choices: [{ delta: {}, finish_reason: "stop" }] });
    send({ choices: [], usage: { prompt_tokens: 20, completion_tokens: 10 } });
    res.end("data: [DONE]\n\n");
  });
});
await new Promise((r) => model.listen(0, "127.0.0.1", r));
const modelURL = `http://127.0.0.1:${model.address().port}/v1`;

let server;
let token = process.env.WMI_SETUP_TOKEN;
if (process.env.WMI_SERVER_EXECUTABLE) {
  server = spawn(process.env.WMI_SERVER_EXECUTABLE, [], {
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
const go = (page, name) =>
  page.goto(base + "/#" + encodeURIComponent(name), { waitUntil: "load" });
const shoot = async (page, name) => {
  if (!shots) return;
  const w = page.viewportSize()?.width ?? 0;
  await page.mouse.move(w - 10, 300);
  // Let the panel's and the phone menu's transitions finish.
  await page.waitForTimeout(600);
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
// Remote images are never loaded: any request to the image host fails the
// test.
const outside = [];
page.on("request", (r) => {
  if (r.url().includes("img.example.com")) outside.push(r.url());
});
try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel(fieldLabel("Username")).fill("ai3-admin");
  await page
    .getByLabel(fieldLabel("Password"))
    .fill("browser-ai3-password-2026");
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
  // The assistant may read everywhere; the fake model is a local provider.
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

  // The page: a reply streams in, formatted, with the image as text.
  await go(page, "AI assistant");
  await page.getByRole("heading", { name: "AI Assistant" }).waitFor();
  await page.getByLabel("Model").fill("fake-chat");
  await page.getByLabel("Message").fill("Hello there");
  await page.getByRole("button", { name: "Send" }).click();
  const log = page.getByRole("list", { name: "Conversation" });
  await expect(log).toContainText("Hello from the fake model.");
  await expect(log.locator("strong", { hasText: "fake model" })).toBeVisible();
  await expect(log.getByRole("link", { name: "Containers" })).toHaveAttribute(
    "href",
    "#Containers",
  );
  await expect(log).toContainText("Image not loaded: a chart");
  await expect(log.locator("img")).toHaveCount(0);
  // Outside links: the host first, as punycode; one holding a masked value
  // is text with a note, not a link.
  await expect(log.locator(".ai-md-host").first()).toHaveText(
    "xn--exmple-cua.com",
  );
  await expect(log).toContainText("masked values in it were not filled in");
  await expect(log.locator("a[href*='evil.example.com']")).toHaveCount(0);
  await expect(page.getByRole("button", { name: "Send" })).toBeVisible();
  await shoot(page, "ai-assistant");

  // The button is off until an administrator turns it on.
  await go(page, "Containers");
  await page.waitForTimeout(500);
  await expect(page.getByRole("button", { name: /^Assistant/ })).toHaveCount(0);
  await go(page, "AI assistant");
  await page.getByRole("tab", { name: "Assistant Settings" }).click();
  await page.getByLabel(fieldLabel("Floating Button")).selectOption("all");
  await page.getByLabel(fieldLabel("Reason")).fill("Browser test");
  await page.getByRole("button", { name: "Save Assistant Settings" }).click();
  await expect(page.getByLabel(fieldLabel("Floating Button"))).toHaveValue(
    "all",
  );
  await shoot(page, "ai-assistant-settings");

  // On another page: Alt+Shift+A opens the panel, the conversation is the
  // same, and Escape closes it with focus back on the button.
  await go(page, "Containers");
  const fab = page.getByRole("button", { name: /^Assistant/ });
  await expect(fab).toBeVisible();
  await page.keyboard.press("Alt+Shift+A");
  const panel = page.getByRole("dialog", { name: "Assistant" });
  await expect(panel).toBeVisible();
  await expect(panel).toContainText("Hello from the fake model.");
  await expect(panel.getByLabel("Message")).toBeFocused();
  await expect(panel.locator(".ai-fab-here")).toContainText(/^Can /);
  await shoot(page, "ai-assistant-panel");
  // A slow reply goes on when the page changes, and Stop ends it.
  await panel.getByLabel("Message").fill("Answer slowly please");
  await panel.getByRole("button", { name: "Send" }).click();
  await expect(panel.getByRole("button", { name: "Stop" })).toBeVisible();
  // The page changes inside the app, so the panel stays open.
  await go(page, "Images");
  await page.getByRole("heading", { name: /^Images/ }).waitFor();
  if (!(await panel.isVisible())) await page.keyboard.press("Alt+Shift+A");
  await expect(panel).toContainText("part3");
  await panel.getByRole("button", { name: "Stop" }).click();
  await expect(panel.getByRole("button", { name: "Send" })).toBeVisible();
  await expect(panel).toContainText(/Stopped/);
  await page.keyboard.press("Escape");
  await expect(panel).toBeHidden();
  await expect(fab).toBeFocused();

  // Phones: the page and the open panel fit at 390 and 320 px.
  for (const width of [390, 320]) {
    await page.setViewportSize({ width, height: 844 });
    await go(page, "AI assistant");
    await page.getByRole("heading", { name: "AI Assistant" }).waitFor();
    await noSideways(page, `AI Assistant at ${width} px`);
    if (width === 390) await shoot(page, "ai-assistant");
    await go(page, "Containers");
    await fab.click();
    await expect(panel).toBeVisible();
    const box = await panel.boundingBox();
    assert.ok(box && box.x >= 0 && box.x + box.width <= width, "panel fits");
    await noSideways(page, `the panel at ${width} px`);
    if (width === 390) await shoot(page, "ai-assistant-panel");
    await page.keyboard.press("Escape");
  }
  // Signing out forgets the conversation in this browser: the next
  // person to sign in starts with an empty assistant.
  await page.setViewportSize({ width: 1440, height: 1000 });
  await go(page, "Containers");
  await fab.click();
  await expect(panel).toContainText("Hello from the fake model.");
  await page.keyboard.press("Escape");
  await page.locator("summary[aria-label^='Account:']").click();
  await page.getByRole("button", { name: "Sign Out" }).click();
  await page.getByLabel(fieldLabel("Password")).waitFor();
  await page.getByLabel(fieldLabel("Username")).fill("ai3-admin");
  await page
    .getByLabel(fieldLabel("Password"))
    .fill("browser-ai3-password-2026");
  await page.getByRole("button", { name: /^Sign In$/ }).click();
  await page
    .getByRole("heading", { name: "Operations Overview", exact: true })
    .waitFor();
  await go(page, "Containers");
  await fab.click();
  await expect(panel).toBeVisible();
  await expect(panel).not.toContainText("Hello from the fake model.");
  await page.keyboard.press("Escape");
  assert.deepEqual(outside, [], "a remote image was requested");
  assert.deepEqual(errors, []);
  console.log("AI assistant browser test passed");
} catch (e) {
  if (process.env.WMI_FAILURE_SCREENSHOT)
    await page.screenshot({
      path: process.env.WMI_FAILURE_SCREENSHOT,
      fullPage: true,
    });
  throw e;
} finally {
  await browser.close();
  server?.kill();
  model.close();
}
