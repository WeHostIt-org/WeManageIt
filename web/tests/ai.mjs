import { chromium, expect as baseExpect } from "@playwright/test";
import { spawn } from "node:child_process";
import assert from "node:assert/strict";
import { fieldLabel } from "./support.mjs";

// The Artificial Intelligence workspace against the real server
// (docs/AI.md): cloud providers refused by default, enabling one for a
// group, a personal key saved and removed (never shown again), the kill
// switch on and off with its banner, a permission change through review,
// and every AI page at 390 px without sideways scrolling.
const base = process.env.WMI_BASE_URL;
if (!base) throw new Error("Set WMI_BASE_URL for a disposable test workspace");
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
// Pages load their code on first visit; allow for a cold start.
const expect = baseExpect.configure({ timeout: 20000 });
const errors = [];
const headers = { "X-WMI-Request": "1" };
// A made-up key for this test only.
const personalKey = "test-e2e-personal-key-0001";
const go = (page, name) =>
  page.goto(base + "/#" + encodeURIComponent(name), { waitUntil: "load" });

const context = await browser.newContext({
  viewport: { width: 1440, height: 1000 },
  ignoreHTTPSErrors: true,
});
const page = await context.newPage();
page.on("pageerror", (e) => errors.push(e.message));
try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel(fieldLabel("Username")).fill("ai-admin");
  await page
    .getByLabel(fieldLabel("Password"))
    .fill("browser-ai-password-2026");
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

  // Cloud providers are refused until enabled, with the reason in words.
  await go(page, "AI providers");
  const anthropic = page.locator("section.rpanel", {
    has: page.getByRole("heading", { name: "Anthropic", exact: true }),
  });
  await expect(anthropic).toContainText(/cloud providers are off/i);

  // Enabling Anthropic for one group.
  const group = await call("POST", "/api/iam/groups", { name: "AI Pilots" });
  await page.reload();
  await anthropic.getByRole("button", { name: "Edit Policy" }).click();
  const dialog = page.getByRole("dialog", { name: "Anthropic Policy" });
  await dialog.getByLabel("Cloud Use").selectOption("groups");
  await dialog.getByRole("checkbox", { name: "AI Pilots" }).check();
  await dialog.getByRole("button", { name: "Save Policy" }).click();
  await expect(dialog).toBeHidden();
  await expect(anthropic).toContainText("Groups: AI Pilots");
  const policy = await call("GET", "/api/ai/policy");
  const saved = policy.providers.find((p) => p.name === "ai_anthropic");
  assert.equal(saved.policy.cloudMode, "groups");
  assert.deepEqual(saved.policy.groups, [group.id]);

  // A personal key: saved, never shown again, then removed.
  const ollama = (await call("GET", "/api/ai/policy")).providers.find(
    (p) => p.name === "ai_ollama",
  );
  await call("PUT", "/api/ai/policy/providers/ai_ollama", {
    cloudMode: "none",
    keyMode: "per_user",
    endpoint: "http://127.0.0.1:11434/v1",
    models: [],
    defaultModel: "",
    version: ollama.policy.version,
  });
  await go(page, "My AI");
  const row = page.getByRole("row", { name: /Ollama/ });
  await row.getByRole("button", { name: "Add Key" }).click();
  const keyDialog = page.getByRole("dialog", { name: "Add Your Ollama Key" });
  await keyDialog.getByLabel(fieldLabel("Ollama Key")).fill(personalKey);
  await keyDialog.getByRole("button", { name: "Save Key" }).click();
  await expect(keyDialog).toBeHidden();
  await expect(row.getByRole("button", { name: "Replace Key" })).toBeVisible();
  await page.reload();
  assert.ok(
    !(await page.content()).includes(personalKey),
    "the key is never shown again",
  );
  const me = await page.request.get(base + "/api/ai/me", { headers });
  assert.ok(!(await me.text()).includes(personalKey), "nor returned");
  await row.getByRole("button", { name: "Remove" }).click();
  // The confirmation names what stops.
  await expect(page.getByText("Remove Your Ollama Key?")).toBeVisible();
  await page.getByRole("button", { name: "Remove Key" }).click();
  await expect(row.getByRole("button", { name: "Add Key" })).toBeVisible();
  await expect(page.getByRole("dialog")).toHaveCount(0);

  // The kill switch, on and off, with the banner on every page.
  await go(page, "AI policy");
  const kill = page.locator("section.rpanel", {
    // The heading also holds its help button.
    has: page.getByRole("heading", { name: /^Kill Switch/ }),
  });
  await kill.getByLabel("Reason").fill("Browser test");
  await kill.getByRole("button", { name: "Turn Kill Switch On" }).click();
  await expect(kill).toContainText("On: All AI Stopped");
  const banner = page.locator(".ai-banner");
  await expect(banner).toContainText("AI kill switch is on.");
  await expect(banner).toContainText("Browser test");
  await go(page, "AI providers");
  await expect(page.locator(".ai-banner")).toBeVisible();
  await go(page, "AI policy");
  await kill.getByRole("button", { name: "Turn Kill Switch Off" }).click();
  await expect(page.getByText("Turn The AI Kill Switch Off?")).toBeVisible();
  await page.getByRole("button", { name: "Turn Off", exact: true }).click();
  await expect(kill).toContainText("Off: AI Runs");
  await expect(page.locator(".ai-banner")).toHaveCount(0);

  // A permission change goes through review before it is saved.
  await go(page, "AI permissions");
  await page.getByLabel("Rules For").selectOption({ label: "Everyone" });
  const cell = page.getByRole("button", {
    name: /^Explain on Infrastructure: /,
  });
  await cell.click();
  await expect(cell).toHaveAccessibleName(/, not saved$/);
  await page.getByLabel("Reason").fill("Pilot");
  await page.getByRole("button", { name: "Review 1 Change" }).click();
  const review = page.getByRole("dialog", { name: "Review Changes" });
  await expect(review).toContainText("Infrastructure");
  await review.getByRole("button", { name: "Save Changes" }).click();
  await expect(review).toBeHidden();
  await expect(page.getByText("1 rule saved.")).toBeVisible();
  const rules = await call(
    "GET",
    "/api/ai/permissions/rules?layer=instance&subject=",
  );
  assert.ok(
    rules.rules.some(
      (r) =>
        r.node === "infrastructure" &&
        r.capability === "explain" &&
        r.effect === "allow",
    ),
    "the rule is saved",
  );

  // Every AI page at 390 px, without sideways scrolling.
  await page.setViewportSize({ width: 390, height: 844 });
  for (const name of [
    "AI overview",
    "My AI",
    "AI providers",
    "AI permissions",
    "AI policy",
    "AI usage",
    "AI evaluations",
  ]) {
    await go(page, name);
    await page.getByRole("heading", { level: 1 }).first().waitFor();
    const overflow = await page.evaluate(
      () =>
        document.documentElement.scrollWidth -
        document.documentElement.clientWidth,
    );
    assert.ok(overflow <= 0, `${name} scrolls sideways by ${overflow} px`);
  }
  assert.deepEqual(errors, []);
  console.log("AI workspace browser test passed");
} catch (e) {
  // WMI_FAILURE_SCREENSHOT keeps the page as it was when a step failed.
  if (process.env.WMI_FAILURE_SCREENSHOT)
    await page.screenshot({
      path: process.env.WMI_FAILURE_SCREENSHOT,
      fullPage: true,
    });
  throw e;
} finally {
  await browser.close();
  server?.kill();
}
