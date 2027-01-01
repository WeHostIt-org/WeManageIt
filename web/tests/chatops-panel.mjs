// The ChatOps control panel against a real Core: a command is made from an
// Action, saved as a draft, published and restored; a message is designed;
// a channel's access changes; posts, an incident room and connections are
// set up; a tenant has a panel of its own; and nothing overflows at 320px.
//
//   WMI_BASE_URL=… WMI_SETUP_TOKEN=… node tests/chatops-panel.mjs
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import { chromium, expect } from "@playwright/test";
import { fieldLabel } from "./support.mjs";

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

  // Posts: a board with a real preview, a report, and the public command.
  await page.getByRole("tab", { name: "Posts" }).click();
  await button("New Status Board").click();
  await expect(page.locator(".chatops-side")).toContainText(
    "Choose a channel.",
  );
  await page.getByLabel("Name", { exact: true }).fill("Main Board");
  await page.getByRole("combobox", { name: "Channel" }).click();
  await page.getByRole("option", { name: /^#ops/ }).click();
  await expect(page.locator(".chat-likeness")).toContainText("Main Board");
  await shot("chatops-post");
  await button("Save").click();
  await page.getByText("Saved. The board appears in #ops").waitFor();
  await expect(
    page.getByRole("heading", { name: "Edit Main Board" }),
  ).toBeVisible();
  await page.getByLabel("Update Every").selectOption("5");
  await button("Posts").click();
  await page.getByRole("alertdialog").getByRole("button").first().click();
  await button("Save").click();
  await expect(button("Save")).toBeDisabled();
  await button("Posts").click();
  await expect(
    page.getByRole("row", { name: /Main Board.*Updates every 5 minutes/ }),
  ).toBeVisible();
  await button("New Report").click();
  await page.getByRole("combobox", { name: "Channel" }).click();
  await page.getByRole("option", { name: /^#on-call/ }).click();
  await page.getByLabel("Send", { exact: true }).selectOption("weekly");
  await page.getByLabel("Day", { exact: true }).selectOption("Friday");
  await page.getByLabel("Time (UTC)").fill("16:00");
  await button("Save").click();
  await page.getByText("Saved. It goes out on schedule.").waitFor();
  await button("Posts").click();
  await page.getByRole("switch", { name: "Morning Summary is on" }).click();
  await page.getByText("Morning Summary is off.").waitFor();
  const posts = await api("/chatops/posts");
  assert.deepEqual(
    posts.map((p) => [p.name, p.enabled, p.every, p.day, p.time]),
    [
      ["Main Board", true, 5, 0, ""],
      ["Morning Summary", false, 0, 5, "16:00"],
    ],
  );
  await page
    .getByRole("switch", { name: "Public status command is on" })
    .check();
  await page.getByText("Choose a status page.").waitFor();
  await shot("chatops-posts");
  await page
    .getByRole("switch", { name: "Public status command is on" })
    .uncheck();

  // An incident room, whose preview is a made-up incident.
  await button("New Incident Room").click();
  await page.getByRole("combobox", { name: "Channel" }).click();
  await page.getByRole("option", { name: /^#ops/ }).click();
  await button("Its Own Channel").click();
  await page
    .getByLabel("Open a Room For")
    .selectOption("Critical Incidents Only");
  const side = page.locator(".chatops-side");
  await expect(side).toContainText("INC-42");
  await expect(side).not.toContainText("Summary of INC-42");
  await button("When It Is Resolved").click();
  await expect(side).toContainText("Summary of INC-42");
  await shot("chatops-room");
  await button("Save").click();
  await page.getByText("Saved. Incidents from now on get a room.").waitFor();
  await button("Posts").click();
  await expect(
    page.getByRole("row", { name: /Incident Rooms.*Critical Incidents Only/ }),
  ).toBeVisible();
  const room = (await api("/chatops/posts")).find((p) => p.kind === "room");
  assert.deepEqual(
    [room.own, room.severity, room.summary, room.close],
    [true, 1, true, true],
  );
  await shot("chatops-rooms");

  // Which side connects decides the fields. Neither bot is turned on, so
  // nothing outside is called.
  await page.getByRole("tab", { name: "Connections" }).click();
  await button("Add Connection").first().click();
  const editor = page.getByRole("dialog", { name: "Add Chat Connection" });
  await expect(editor.getByLabel(fieldLabel("Public Key"))).toHaveCount(0);
  await editor
    .getByRole("button", { name: "Discord Calls WeManageIt" })
    .click();
  await expect(editor.getByLabel(fieldLabel("Public Key"))).toBeVisible();
  await editor
    .getByRole("button", { name: "WeManageIt Connects to Discord" })
    .click();
  await shot("chatops-connect");
  await editor.getByLabel(fieldLabel("Name")).fill("Community");
  await editor
    .getByLabel(fieldLabel("Application ID"))
    .fill("123456789012345678");
  await editor.getByLabel(fieldLabel("Bot Token")).fill("example");
  await editor
    .getByLabel(fieldLabel("Take Commands and Post Messages"))
    .uncheck();
  await editor.getByRole("button", { name: "Save Connection" }).click();
  const setup = page.getByRole("dialog", { name: "Set Up Community" });
  await expect(setup).toContainText("needs no public address");
  await expect(setup.getByLabel("Address the Platform Posts To")).toHaveCount(
    0,
  );
  await shot("chatops-setup");
  await setup.getByRole("button", { name: "Close" }).last().click();
  await button("Add Connection").first().click();
  await editor
    .getByLabel(fieldLabel("Platform"))
    .selectOption("Microsoft Teams");
  await expect(editor.getByText("How It Connects")).toHaveCount(0);
  await expect(editor.getByLabel(fieldLabel("Client Secret"))).toBeVisible();
  await editor.getByLabel(fieldLabel("Platform")).selectOption("Google Chat");
  await editor.getByLabel(fieldLabel("Service Account Key")).fill("{\n}");
  await shot("chatops-google");
  await editor.getByRole("button", { name: "Cancel" }).click();
  const made = (await api("/chatops")).connections.find(
    (c) => c.name === "Community",
  );
  assert.equal(made.dialOut, true);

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
    "posts",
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
  await open("#ChatOps?tab=posts");
  await button("New Report").click();
  await page.getByLabel("Servers and Monitors").selectOption("some");
  assert.ok(
    (await page.evaluate(
      () => document.documentElement.scrollWidth - innerWidth,
    )) <= 0,
    "the post editor is too wide at 320px",
  );
  await shot("chatops-post-320");
  await button("Posts").click();
  await button("Discard Changes").click();
  await button("New Incident Room").click();
  assert.ok(
    (await page.evaluate(
      () => document.documentElement.scrollWidth - innerWidth,
    )) <= 0,
    "the room editor is too wide at 320px",
  );
  await shot("chatops-room-320");
  await open("#ChatOps?tab=connections");
  await button("Add Connection").first().click();
  await editor.waitFor();
  assert.ok(
    (await editor.evaluate((d) => d.scrollWidth - d.clientWidth)) <= 0,
    "the connection editor is too wide at 320px",
  );
  await shot("chatops-connect-320");

  // A tenant shapes a bot of its own, and sees only what reaches it.
  const settings = await api("/tenancy/settings");
  await api("/tenancy/settings", "PUT", {
    enabled: true,
    version: settings.version,
  });
  const tenant = await api("/tenants", "POST", {
    slug: "northwind",
    name: "Northwind",
    ownerInvitation: true,
  });
  const other = await browser.newContext({
    viewport: { width: 1440, height: 1000 },
  });
  const theirs = await other.newPage();
  theirs.setDefaultTimeout(10_000);
  theirs.on("pageerror", (e) => errors.push(e.message));
  const refused = [];
  theirs.on("response", (r) => {
    if (r.status() >= 400 && r.url().includes("/api/chatops"))
      refused.push(`${r.status()} ${r.url()}`);
  });
  const ask = async (route, method, data) => {
    const r = await other.request.fetch(base + "/api" + route, {
      method,
      data,
      headers: { "X-WMI-Request": "1" },
    });
    assert.ok(r.ok(), `${method} ${route}: ${r.status()} ${await r.text()}`);
    const text = await r.text();
    return text ? JSON.parse(text) : null;
  };
  const password = "a-long-test-password-2026";
  await ask("/tenancy/invitations/accept", "POST", {
    token: tenant.invitation.token,
    username: "olga",
    password,
  });
  await ask("/auth/login", "POST", { username: "olga", password });
  await ask("/chatops/connections", "POST", {
    provider: "slack",
    name: "Shop Team",
    enabled: true,
    confirmIn: "chat",
    dialOut: false,
    settings: { teamId: "T0EXAMPLE" },
    secrets: { botToken: "xoxb-example", signingSecret: "example" },
    channels: [{ channel: "C0EXAMPLE3", name: "#shop", commands: ["status"] }],
  });
  await theirs.goto(base + "/");
  await theirs
    .getByRole("navigation", { name: "Tenant pages" })
    .getByRole("button", { name: "ChatOps" })
    .click();
  const tab = (name) => theirs.getByRole("tab", { name }).click();
  const press = (name) =>
    theirs.getByRole("button", { name, exact: true }).click();
  await tab("Commands");
  await expect(theirs.getByText("/wmi restart")).toBeVisible();
  await expect(theirs.getByText("/wmi page", { exact: true })).toHaveCount(0);
  if (process.env.WMI_SCREENSHOT_DIR)
    await theirs.screenshot({
      path: process.env.WMI_SCREENSHOT_DIR + "/chatops-tenant.png",
    });
  await press("New Command");
  await expect(theirs.getByRole("button", { name: /^Action/ })).toHaveCount(0);
  await theirs.getByLabel("Command", { exact: true }).fill("fix-shop");
  await theirs
    .getByLabel("Description", { exact: true })
    .fill("Restart the shop");
  await theirs
    .getByLabel("Built-In Command", { exact: true })
    .selectOption("restart");
  await theirs.getByRole("checkbox", { name: "#shop" }).check();
  await press("Save Draft");
  await theirs.getByRole("heading", { name: "Edit /fix-shop" }).waitFor();
  await press("Commands");
  await press("Publish");
  await theirs.getByText(/^Published\./).waitFor();
  await tab("Messages");
  await expect(theirs.getByText("Alert Opened")).toHaveCount(0);
  await tab("Posts");
  await press("New Status Board");
  await theirs.getByLabel("Servers", { exact: true }).waitFor();
  await press("Save");
  await theirs.getByText("Saved. The board appears in #shop").waitFor();
  await press("Posts");
  await expect(theirs.getByText("Public Status Command")).toHaveCount(0);
  await expect(theirs.getByText("Incident Rooms")).toHaveCount(0);
  await tab("Access");
  await tab("Overview");
  await tab("Connections");
  assert.equal((await ask("/chatops/config")).published.commands.length, 1);
  assert.equal((await api("/chatops/config")).published.commands.length, 1);
  assert.ok(
    !JSON.stringify(await api("/chatops/config")).includes("fix-shop"),
    "a tenant's command stays in the tenant",
  );
  await theirs.setViewportSize({ width: 320, height: 800 });
  for (const name of ["Overview", "Commands", "Messages", "Posts"]) {
    await tab(name);
    await theirs.waitForLoadState("networkidle");
    assert.ok(
      (await theirs.evaluate(
        () => document.documentElement.scrollWidth - innerWidth,
      )) <= 0,
      `the tenant's ${name} is too wide at 320px`,
    );
  }
  assert.deepEqual(refused, []);
  assert.deepEqual(errors, []);
  console.log("ChatOps control panel: all checks passed.");
} catch (e) {
  if (process.env.WMI_FAILURE_SCREENSHOT)
    await page.screenshot({ path: process.env.WMI_FAILURE_SCREENSHOT });
  throw e;
} finally {
  await browser.close();
}
