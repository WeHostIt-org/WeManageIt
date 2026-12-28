import { chromium, expect as baseExpect } from "@playwright/test";
import { createServer } from "node:http";
import assert from "node:assert/strict";
import { control, fieldLabel, createWorkspace } from "./support.mjs";

// Instructions and Memory against the real server and a fake local model
// (docs/AI-MEMORY.md): instructions for everyone and for oneself, a memory
// added, edited, forgotten and brought back, one the assistant keeps with
// Forget and Undo under the reply, asking first, shared memories, a
// temporary conversation, and 390 px without sideways scrolling.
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
const password = "browser-memory-password-1";
try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel(fieldLabel("Username")).fill("memory-admin");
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
  const policy = await call("GET", "/api/ai/policy");
  await call("PUT", "/api/ai/policy/providers/ai_ollama", {
    cloudMode: "none",
    keyMode: "per_user",
    endpoint: `http://127.0.0.1:${model.address().port}/v1`,
    version: policy.providers.find((p) => p.name === "ai_ollama").policy
      .version,
  });

  // Instructions: one's own, then everyone's with an earlier version.
  await go("AI memory");
  await page
    .getByLabel(control("How Should the Assistant Work with You?"))
    .fill("Keep answers short.\nUse 24-hour times.");
  await page.getByRole("button", { name: "Save My Instructions" }).click();
  await expect(page.getByText("In Use")).toBeVisible();
  await shot("memory-mine");
  await page.getByRole("tab", { name: "For Everyone" }).click();
  const everyone = page.getByLabel(
    control("What Should the Assistant Always Follow Here?"),
  );
  for (const text of ["First version.", "Name the Server in every answer."]) {
    await everyone.fill(text);
    await page.getByRole("button", { name: "Save for Everyone" }).click();
    await expect(page.getByRole("status").getByText("Saved.")).toBeVisible();
  }
  await page.getByRole("button", { name: "Earlier Versions" }).click();
  await expect(page.getByText("First version.")).toBeVisible();
  await page.getByRole("button", { name: "Save What People May Use" }).click();
  await shot("memory-everyone");

  // My memory: add, edit, forget, undo.
  await page.getByRole("tab", { name: "My Memory" }).click();
  await page.getByRole("button", { name: "Add", exact: true }).click();
  const dialog = page.getByRole("dialog");
  await dialog
    .getByLabel(control("What Should It Remember?"))
    .fill("Prefers docker run.");
  await dialog.getByRole("button", { name: "Remember It" }).click();
  await page.getByRole("button", { name: "Edit: Prefers docker run." }).click();
  await page.getByLabel("Edit Memory").fill("Prefers Compose files.");
  await page.getByRole("button", { name: "Save", exact: true }).click();
  const kept = page.getByText("Prefers Compose files.");
  await expect(kept).toBeVisible();
  await page.getByRole("button", { name: "Forget", exact: true }).click();
  await expect(kept).toHaveCount(0);
  await page.getByRole("button", { name: "Undo" }).click();
  await expect(kept).toBeVisible();

  // Shared: an administrator's is used at once.
  await page.getByRole("tab", { name: "Shared Memory" }).click();
  await page.getByRole("button", { name: "Add", exact: true }).click();
  await dialog
    .getByLabel(control("What Should It Remember?"))
    .fill("Production is prod-eu.");
  await dialog.getByRole("button", { name: "Add for Everyone" }).click();
  await expect(page.getByText("Production is prod-eu.")).toBeVisible();

  // In a conversation.
  await go("AI assistant");
  await page.getByLabel("Model").fill("fake-chat");
  const say = async (text) => {
    await page.getByLabel("Message").fill(text);
    await page.getByRole("button", { name: "Send" }).click();
  };
  await say(
    'call: remember {"text":"Check free disk space before a restore."}',
  );
  await expect(page.getByText("Remembered", { exact: true })).toBeVisible();
  await expect(
    page.getByText("Read 1 Memory and 1 Shared Memory"),
  ).toBeVisible();
  await page.getByRole("button", { name: "Show", exact: true }).click();
  await expect(kept).toBeVisible();
  await shot("memory-chat");
  await page.getByRole("button", { name: "Forget", exact: true }).click();
  await expect(page.getByText("Forgotten", { exact: true })).toBeVisible();
  await page.getByRole("button", { name: "Undo" }).click();
  await expect(page.getByText("Remembered", { exact: true })).toBeVisible();
  await call("PUT", "/api/ai/memory/settings", {
    remember: true,
    askFirst: true,
  });
  await say('call: remember {"text":"On call every second week."}');
  await expect(page.getByText("Remember This?")).toBeVisible();
  await go("AI memory");
  await page.getByRole("tab", { name: "My Memory (1 New)" }).click();
  await expect(page.getByText("Keep These?")).toBeVisible();
  await shot("memory-list");
  await page.getByRole("button", { name: "Keep", exact: true }).click();
  await expect(page.getByText("Keep These?")).toHaveCount(0);

  // A temporary conversation is gone once left.
  await go("AI assistant");
  await page
    .getByRole("button", { name: "Temporary Conversation", exact: true })
    .click();
  await expect(page.getByText("Nothing Here Is Kept")).toBeVisible();
  await shot("memory-temporary");
  await page.getByLabel("Model").fill("fake-chat");
  await say("hello");
  await expect(page.getByText("Here is where it is.")).toBeVisible();
  await expect(page.getByText(/^Read \d/)).toHaveCount(0);
  const gone = page.waitForResponse((r) => r.url().endsWith("/clear"));
  await page
    .getByRole("button", { name: "Leave Temporary Conversation" })
    .click();
  assert.equal((await gone).status(), 200);

  await page.setViewportSize({ width: 390, height: 844 });
  await go("AI memory");
  for (const tab of [
    "My Instructions",
    "My Memory",
    "Shared Memory",
    "For Everyone",
  ]) {
    await page.getByRole("tab", { name: tab }).click();
    await page.waitForTimeout(300);
    const over = await page.evaluate(
      () =>
        document.documentElement.scrollWidth -
        document.documentElement.clientWidth,
    );
    assert.ok(over <= 0, `${tab} scrolls sideways by ${over} px`);
    if (tab === "My Memory") await shot("memory-390");
  }
  await page.setViewportSize({ width: 1440, height: 1000 });

  // Everything at once.
  await page.getByRole("tab", { name: "My Memory" }).click();
  await page.getByRole("button", { name: "Forget Everything…" }).click();
  await page
    .getByRole("alertdialog")
    .getByRole("button", { name: "Forget Everything" })
    .click();
  await expect(page.getByText(/Nothing remembered yet/)).toBeVisible();
  assert.deepEqual(errors, []);
  console.log("Instructions and Memory: passed");
} finally {
  await browser.close();
  model.close();
}
