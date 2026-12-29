import { chromium, expect as baseExpect } from "@playwright/test";
import { createServer } from "node:http";
import assert from "node:assert/strict";
import { fieldLabel, createWorkspace } from "./support.mjs";

// YOLO Mode against the real server and a fake local model
// (docs/YOLO-MODE.md): off until the policy allows it, the three steps
// ending in the password, a wrong password, the banner on every page, a
// change that runs without asking and one that still asks, End Now and the
// summary, the administrators' list, and 390 px without sideways scrolling.
const base = process.env.WMI_BASE_URL,
  token = process.env.WMI_SETUP_TOKEN;
if (!base || !token)
  throw new Error("Set WMI_BASE_URL and WMI_SETUP_TOKEN for a test workspace");

// The fake model calls the tool its person names: "call: tool {json}".
const model = createServer((req, res) => {
  if (req.url === "/v1/models") {
    res.setHeader("Content-Type", "application/json");
    res.end('{"data":[{"id":"fake-chat"}]}');
    return;
  }
  let body = "";
  req.on("data", (c) => (body += c));
  req.on("end", () => {
    const { messages } = JSON.parse(body);
    const last = messages.at(-1);
    const asked = messages.filter((m) => m.role === "user").at(-1).content;
    res.writeHead(200, { "Content-Type": "text/event-stream" });
    const send = (v) => res.write(`data: ${JSON.stringify(v)}\n\n`);
    const call = /call: (\w+) (.*)/s.exec(asked);
    const tool = call && last.role !== "tool";
    const delta = tool
      ? {
          tool_calls: [
            {
              index: 0,
              id: "call-0",
              type: "function",
              function: { name: call[1], arguments: call[2] },
            },
          ],
        }
      : { content: "Here is where it is." };
    send({ choices: [{ delta }] });
    send({
      choices: [{ delta: {}, finish_reason: tool ? "tool_calls" : "stop" }],
    });
    send({ choices: [], usage: { prompt_tokens: 20, completion_tokens: 10 } });
    res.end("data: [DONE]\n\n");
  });
});
await new Promise((r) => model.listen(0, "127.0.0.1", r));

const browser = await chromium.launch({
  headless: true,
  ...(process.env.WMI_BROWSER_EXECUTABLE
    ? { executablePath: process.env.WMI_BROWSER_EXECUTABLE }
    : {}),
});
const expect = baseExpect.configure({ timeout: 20000 });
const errors = [];
const page = await browser.newPage({ viewport: { width: 1440, height: 1000 } });
page.on("pageerror", (e) => errors.push(e.message));
const shot = async (name) => {
  if (!process.env.WMI_TEST_OUT) return;
  await page.waitForTimeout(400);
  await page.screenshot({ path: `${process.env.WMI_TEST_OUT}/${name}.png` });
};
const go = (name) => page.goto(base + "/#" + encodeURIComponent(name));
const password = "browser-yolo-password-1";
try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel(fieldLabel("Username")).fill("yolo-admin");
  await page.getByLabel(fieldLabel("Password")).fill(password);
  await createWorkspace(page);
  const call = async (method, path, data) => {
    const res = await page.request.fetch(base + path, {
      method,
      headers: { "X-WMI-Request": "1" },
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
    preset: "operator",
    apply: true,
    reason: "Browser test",
    version: rules.version,
  });
  let policy = await call("GET", "/api/ai/policy");
  await call("PUT", "/api/ai/policy/providers/ai_ollama", {
    cloudMode: "none",
    keyMode: "per_user",
    endpoint: `http://127.0.0.1:${model.address().port}/v1`,
    version: policy.providers.find((p) => p.name === "ai_ollama").policy
      .version,
  });
  policy = await call("GET", "/api/ai/policy");
  await call("PUT", "/api/ai/policy", {
    redaction: policy.redaction,
    actEnabled: true,
    retentionDays: policy.retentionDays,
    version: policy.version,
  });

  // Not allowed yet: the chat does not offer it.
  await go("AI assistant");
  await page.getByLabel("Message").waitFor();
  const start = page.getByRole("button", { name: "Turn On YOLO Mode…" });
  await expect(start).toHaveCount(0);

  // The policy.
  await go("AI policy");
  await page.getByLabel(/Let chosen people turn on YOLO Mode/).check();
  await shot("yolo-policy");
  await page.getByRole("button", { name: "Save YOLO Mode" }).click();
  await expect(page.getByText("YOLO Mode saved.")).toBeVisible();
  await expect(page.getByText("Nobody has YOLO Mode on.")).toBeVisible();

  // The steps.
  await go("AI assistant");
  await page.getByLabel("Model").fill("fake-chat");
  await start.click();
  const dialog = page.getByRole("dialog");
  await expect(dialog).toContainText("Step 1 of 3");
  await expect(dialog).toContainText("Deleting or destroying anything");
  await shot("yolo-step1");
  await dialog.getByLabel("15 Minutes").check();
  await dialog.getByRole("button", { name: "Continue" }).click();
  await expect(dialog).toContainText("Step 2 of 3");
  const onward = dialog.getByRole("button", { name: "Continue" });
  await expect(onward).toBeDisabled();
  for (const box of await dialog.getByRole("checkbox").all()) await box.check();
  await shot("yolo-step2");
  await onward.click();
  await expect(dialog).toContainText("Step 3 of 3");
  await expect(dialog).toContainText("for 15 minutes, up to $5.00");
  const turnOn = dialog.getByRole("button", { name: "Turn On YOLO Mode" });
  await dialog.getByLabel("Your Password").fill("not the password");
  await turnOn.click();
  await expect(dialog).toContainText("Current password is incorrect");
  await shot("yolo-step3");
  const banner = page.locator(".yolo-banner");
  await expect(banner).toHaveCount(0);
  await dialog.getByLabel("Your Password").fill(password);
  await turnOn.click();
  await expect(banner).toContainText("YOLO Mode is on.");
  await expect(banner).toContainText(/14:\d\d/);

  // A draft dashboard runs at once; a plan still asks.
  const log = page.getByRole("list", { name: "Conversation" });
  const say = async (text) => {
    await page.getByLabel("Message").fill(text);
    await page.getByRole("button", { name: "Send" }).click();
  };
  await say(
    'call: wmi_dashboards_propose {"name":"Staging health","panels":[{"title":"CPU","type":"text","text":"CPU"}],"why":"To watch it"}',
  );
  await expect(log).toContainText("Without Asking");
  await say(
    'call: wmi_plans_propose {"title":"Tidy staging","steps":"1. Look","why":"Clean up"}',
  );
  await expect(log).toContainText("Waiting for Approval");
  await expect(page.getByText("A plan is for you to read first")).toBeVisible();
  await shot("yolo-on");

  // On every page, and on the administrators' list.
  await go("AI policy");
  await expect(banner).toBeVisible();
  await expect(page.getByText("Confirmed with a password")).toBeVisible();
  await page.getByText("On Right Now").scrollIntoViewIfNeeded();
  await shot("yolo-active");

  await page.setViewportSize({ width: 390, height: 844 });
  for (const name of ["AI policy", "AI assistant"]) {
    await go(name);
    await expect(banner).toBeVisible();
    await page.waitForTimeout(500);
    const over = await page.evaluate(
      () =>
        document.documentElement.scrollWidth -
        document.documentElement.clientWidth,
    );
    assert.ok(over <= 0, `${name} scrolls sideways by ${over} px`);
    await shot(`yolo-390-${name.replace(" ", "-")}`);
  }
  await page.setViewportSize({ width: 1440, height: 1000 });

  await banner.getByRole("button", { name: "End Now" }).click();
  await expect(banner).toHaveCount(0);
  await expect(page.getByText("YOLO Mode Ended")).toBeVisible();
  await expect(page.getByText("You ended it.")).toBeVisible();
  await expect(start).toBeVisible();
  await page.getByText("YOLO Mode Ended").scrollIntoViewIfNeeded();
  await shot("yolo-ended");
  assert.deepEqual(errors, []);
  console.log("YOLO Mode: passed");
} finally {
  await browser.close();
  model.close();
}
