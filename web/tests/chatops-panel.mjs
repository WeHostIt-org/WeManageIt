// The ChatOps control panel against a real Core: a command is made from an
// Action, saved as a draft, published and restored; a message is designed;
// a channel's access changes; and nothing overflows at 320px.
//
//   WMI_BASE_URL=… WMI_SETUP_TOKEN=… node tests/chatops-panel.mjs
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import { chromium, expect } from "@playwright/test";

const base = process.env.WMI_BASE_URL,
  token = process.env.WMI_SETUP_TOKEN;
if (!base || !token) throw new Error("Set WMI_BASE_URL and WMI_SETUP_TOKEN");
const browser = await chromium.launch(
  process.env.WMI_BROWSER_EXECUTABLE
    ? { executablePath: process.env.WMI_BROWSER_EXECUTABLE }
    : {},
);
const context = await browser.newContext({
  viewport: { width: 1440, height: 1000 },
});
const page = await context.newPage();
page.setDefaultTimeout(10_000);
const errors = [];
page.on("pageerror", (e) => errors.push(e.message));
async function api(route, method = "GET", data) {
  const r = await context.request.fetch(base + "/api" + route, {
    method,
    data,
    headers: { "X-WMI-Request": "1" },
  });
  assert.ok(r.ok(), `${method} ${route}: ${r.status()} ${await r.text()}`);
  const text = await r.text();
  return text ? JSON.parse(text) : null;
}
const button = (name) => page.getByRole("button", { name, exact: true });
const open = async (hash) => {
  await page.goto(base + "/" + hash);
  await page.getByRole("tab", { name: "Overview", exact: true }).waitFor();
};
const shot = async (name) => {
  if (process.env.WMI_SCREENSHOT_DIR)
    await page.screenshot({
      path: `${process.env.WMI_SCREENSHOT_DIR}/${name}.png`,
    });
};
try {
  await api("/auth/setup", "POST", {
    setupToken: token,
    username: "chatops-admin",
    password: "a-long-test-password-2026",
  });
  const action = await api("/actions", "POST", {
    name: "Clear Cache",
    runtime: "deno",
    script: "export async function main(site: string) { return site }",
    arguments: {},
  });
  await api("/chatops/connections", "POST", {
    provider: "slack",
    name: "Ops",
    enabled: true,
    confirmIn: "app",
    settings: { teamId: "T0EXAMPLE" },
    secrets: { botToken: "xoxb-example", signingSecret: "example" },
    channels: [
      { channel: "C0EXAMPLE1", name: "#ops", commands: ["status"] },
      { channel: "C0EXAMPLE2", name: "#on-call", commands: ["oncall"] },
    ],
  });

  // Make a Chat Command fills the builder in.
  await open("#ChatOps?make=action:" + action.id);
  await expect(page.getByLabel("Command", { exact: true })).toHaveValue(
    "clear-cache",
  );
  await button("Add the input site").click();
  await page.getByRole("checkbox", { name: "#ops" }).check();
  await button("Save Draft").click();
  await expect(
    page.getByRole("heading", { name: "Edit /clear-cache" }),
  ).toBeVisible();
  let config = await api("/chatops/config");
  assert.equal(config.published.commands.length, 0, "a draft only");
  assert.equal(config.draft.commands[0].inputs[0].name, "site");
  await button("Commands").click();
  await shot("chatops-commands");

  await button("Publish").click();
  await page.getByText(/^Published\./).waitFor();
  config = await api("/chatops/config");
  assert.equal(config.published.commands.length, 1);
  assert.equal(config.changes.length, 0);

  // A pack: what its channel lacks is said, and its commands are drafts.
  await button("Add a Pack").click();
  const dialog = page.getByRole("dialog", { name: "Add Commands" });
  await dialog.getByRole("button", { name: /^Web Hosting/ }).click();
  await dialog.getByRole("checkbox", { name: "#ops" }).check();
  await expect(dialog.getByRole("status")).toContainText("Restart Containers");
  const box = await dialog.boundingBox();
  assert.ok(box.x > 100, "the dialog is in the middle");
  await shot("chatops-pack");
  await dialog.getByRole("checkbox", { name: /^\/outdated/ }).uncheck();
  await dialog.getByRole("button", { name: /^Add \d Commands$/ }).click();
  await dialog.waitFor({ state: "hidden" });
  config = await api("/chatops/config");
  const bounce = config.draft.commands.find((c) => c.name === "bounce");
  assert.equal(bounce.reply, "restart {container}");
  assert.equal(bounce.channels.length, 1);
  assert.ok(!config.draft.commands.some((c) => c.name === "outdated"));

  // A command of one's own that runs a built-in one.
  await button("New Command").click();
  await page.getByLabel("Command", { exact: true }).fill("wake");
  await page.getByLabel("Description", { exact: true }).fill("Start the shop");
  await page.getByRole("button", { name: /^Built-In Command/ }).click();
  await page
    .getByLabel("Built-In Command", { exact: true })
    .selectOption("start");
  await expect(page.getByLabel("What It Runs")).toHaveValue(
    "start {container}",
  );
  await shot("chatops-shortcut");
  await button("Save Draft").click();
  await expect(page.getByRole("heading", { name: "Edit /wake" })).toBeVisible();
  await button("Commands").click();

  // Out to a file and in again: the names that are here stay as they are.
  const saving = page.waitForEvent("download");
  await button("Export Commands").click();
  const file = await (await saving).path();
  await button("Add a Pack").click();
  await dialog.getByLabel("File of commands").setInputFiles({
    name: "chat-commands.json",
    mimeType: "application/json",
    buffer: Buffer.from(
      (await readFile(file, "utf8")).replace('"wake"', '"wake-up"'),
    ),
  });
  await dialog.getByRole("button", { name: "Add 1 Command" }).click();
  await dialog.waitFor({ state: "hidden" });
  config = await api("/chatops/config");
  assert.ok(config.draft.commands.some((c) => c.name === "wake-up"));

  // A design, and leaving it unsaved asks first.
  await page.getByRole("tab", { name: "Messages" }).click();
  await page.getByLabel("Title", { exact: true }).fill("Heads up: {{.title}}");
  await expect(page.locator(".chat-likeness")).toContainText("Heads up: ");
  await page.getByRole("tab", { name: "Access" }).click();
  await page.getByRole("alertdialog").getByRole("button").first().click();
  await expect(page.getByLabel("Title", { exact: true })).toHaveValue(
    "Heads up: {{.title}}",
  );
  await button("Save Draft").click();
  await page.getByText("Saved as a draft.").waitFor();
  config = await api("/chatops/config");
  assert.equal(config.draft.messages.alert.title, "Heads up: {{.title}}");
  await page.getByRole("checkbox", { name: /^Chart of CPU/ }).check();
  await expect(page.getByRole("img", { name: /^Sample chart/ })).toBeVisible();
  await expect(page.locator(".chat-buttons")).toContainText("Start Runbook");
  await shot("chatops-messages");
  await button("Save Draft").click();
  await expect(button("Save Draft")).toBeDisabled();

  // Access: the built-in commands at once, own commands in the draft.
  await page.getByRole("tab", { name: "Access" }).click();
  await page.getByRole("checkbox", { name: "Read Status in #on-call" }).check();
  await page
    .getByRole("checkbox", { name: "/clear-cache in #on-call" })
    .check();
  await button("Save Access").click();
  await page.getByText(/^Access saved\./).waitFor();
  const overview = await api("/chatops");
  assert.ok(overview.connections[0].channels[1].commands.includes("status"));
  config = await api("/chatops/config");
  assert.equal(config.draft.commands[0].channels.length, 2);
  await shot("chatops-access");

  // Discarding goes back to what is published.
  await button("Discard").click();
  await button("Discard Draft").click();
  await page.getByText("The draft is back to what is published.").waitFor();
  config = await api("/chatops/config");
  assert.equal(config.changes.length, 0);
  assert.equal(config.draft.messages.alert, undefined);

  await page.setViewportSize({ width: 320, height: 800 });
  await open("#ChatOps?tab=commands");
  await button("Add a Pack").click();
  await dialog.waitFor();
  assert.ok(
    (await dialog.evaluate((d) => d.scrollWidth - d.clientWidth)) <= 0,
    "the dialog is too wide at 320px",
  );
  await shot("chatops-pack-320");
  for (const tab of [
    "overview",
    "connections",
    "commands",
    "messages",
    "access",
    "activity",
  ]) {
    await open("#ChatOps?tab=" + tab);
    await page.waitForLoadState("networkidle");
    const over = await page.evaluate(
      () => document.documentElement.scrollWidth - innerWidth,
    );
    assert.ok(over <= 0, `${tab} is ${over}px too wide at 320px`);
  }
  assert.deepEqual(errors, []);
  console.log("ChatOps control panel: all checks passed.");
} catch (e) {
  if (process.env.WMI_FAILURE_SCREENSHOT)
    await page.screenshot({ path: process.env.WMI_FAILURE_SCREENSHOT });
  throw e;
} finally {
  await browser.close();
}
