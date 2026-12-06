import { chromium, expect } from "@playwright/test";
import { spawn } from "node:child_process";
import assert from "node:assert/strict";
import { fieldLabel } from "./support.mjs";

// Flow permissions against the real server: a Viewer, an Operator and a
// Developer of one workspace open Flows from the sidebar and see the
// Builder their access allows: read-only with a chip below write access,
// Run for the Operator, Save, Test and New Flow for the Developer, and
// the owner of automatic runs in Settings.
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
const errors = [];
const headers = { "X-WMI-Request": "1" };
async function open() {
  const context = await browser.newContext({
    viewport: { width: 1440, height: 1000 },
  });
  const page = await context.newPage();
  page.on("pageerror", (e) => errors.push(e.message));
  return { context, page };
}
async function request(context, method, path, data) {
  const res = await context.request.fetch(base + path, {
    method,
    headers,
    data,
  });
  assert.ok(res.ok(), `${method} ${path}: ${res.status()} ${await res.text()}`);
  return res.json();
}
async function shot(page, name) {
  const dir = process.env.WMI_SCREENSHOT_DIR;
  if (dir)
    await page.screenshot({
      path: `${dir}/flow-permissions-${name}.png`,
      fullPage: true,
    });
}
const nav = (page, name) =>
  page
    .getByRole("navigation", { name: "Main navigation", exact: true })
    .getByRole("button", { name, exact: true });

const admin = await open();
try {
  const { page } = admin;
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel(fieldLabel("Username")).fill("perm-admin");
  await page
    .getByLabel(fieldLabel("Password"))
    .fill("browser-perm-password-2026");
  await page.getByRole("button", { name: "Create workspace" }).first().click();
  await page
    .getByRole("heading", { name: "Operations Overview", exact: true })
    .waitFor();
  const ws = await request(admin.context, "POST", "/api/workspaces", {
    name: "Ops",
  });
  const people = {};
  for (const [name, role] of [
    ["perm-viewer", "viewer"],
    ["perm-operator", "operator"],
    ["perm-developer", "developer"],
  ]) {
    await request(admin.context, "POST", "/api/users", {
      username: name,
      password: name + "-password-2026",
      role: "viewer",
    });
    await request(
      admin.context,
      "POST",
      `/api/workspaces/${ws.id}/invitations`,
      { username: name, role },
    );
    const person = await open();
    await request(person.context, "POST", "/api/auth/login", {
      username: name,
      password: name + "-password-2026",
    });
    const [invite] = await request(person.context, "GET", "/api/invitations");
    await request(
      person.context,
      "POST",
      `/api/invitations/${invite.id}/accept`,
    );
    people[role] = person;
  }
  // The Developer saves the Flow, so its automatic runs act as them.
  await request(people.developer.context, "POST", "/api/flows", {
    workspaceId: ws.id,
    name: "Nightly Patch Report",
    kind: "graph",
    graph: {
      nodes: [
        {
          id: "start",
          name: "Start",
          type: "trigger.manual",
          position: [0, 0],
        },
        { id: "done", name: "Done", type: "core.noop", position: [300, 0] },
      ],
      edges: [{ id: "e1", source: "start", target: "done" }],
    },
  });

  const expectations = {
    viewer: { label: "View", note: "Read Only · You can view this Flow" },
    operator: { label: "Run", note: "Read Only · You can run this Flow" },
    developer: { label: "Edit", note: "" },
  };
  for (const [role, want] of Object.entries(expectations)) {
    const p = people[role].page;
    await p.goto(base);
    await p.getByRole("button", { name: /Workspace area:/ }).click();
    await p
      .getByRole("navigation", { name: "Workspace areas" })
      .getByRole("button", { name: /^Automation/ })
      .click();
    await p.getByLabel("Automation workspace").selectOption({ label: "Ops" });
    await nav(p, "Flows").click();
    const card = p
      .getByRole("complementary", { name: "Flows" })
      .getByRole("button", { name: /Nightly Patch Report/ });
    await expect(card.getByLabel("Access")).toHaveText(want.label);
    await card.click();
    await expect(p.getByLabel("Flow status")).toContainText("Builder Flow");
    const save = p.getByRole("button", { name: "Save", exact: true });
    const run = p.getByRole("button", { name: "Run", exact: true });
    const test = p.getByRole("button", { name: "Test", exact: true });
    const create = p.getByRole("button", { name: "New Flow", exact: true });
    if (want.note) {
      await expect(p.getByRole("status", { name: "Read only" })).toHaveText(
        want.note,
      );
      await expect(save).toHaveCount(0);
      await expect(test).toHaveCount(0);
      await expect(create).toHaveCount(0);
      await expect(p.getByLabel(fieldLabel("Name"))).toHaveAttribute(
        "readonly",
        "",
      );
      // The canvas is read-only: no node panel, no undo.
      await expect(p.getByRole("button", { name: "Undo" })).toHaveCount(0);
    } else {
      await expect(p.getByRole("status", { name: "Read only" })).toHaveCount(0);
      await expect(save).toBeVisible();
      await expect(test).toBeVisible();
      await expect(create).toBeVisible();
    }
    await expect(run).toHaveCount(role === "viewer" ? 0 : 1);
    await shot(p, role);
    // Settings name who automatic runs act as.
    await p
      .getByRole("tablist", { name: "Flow editor" })
      .getByRole("tab", { name: "Settings" })
      .click();
    await expect(p.getByLabel("Automatic Runs")).toHaveValue(
      "Act as perm-developer, who last saved this Flow",
    );
  }
  // An administrator still sees Flows in navigation and edits.
  await page.getByRole("button", { name: /Workspace area:/ }).click();
  await page
    .getByRole("navigation", { name: "Workspace areas" })
    .getByRole("button", { name: /^Automation/ })
    .click();
  await nav(page, "Flows").click();
  await expect(
    page.getByRole("button", { name: "New Flow", exact: true }).first(),
  ).toBeVisible();
  assert.deepEqual(errors, []);
  console.log(
    "Flow permission browser checks passed: Flows in navigation for workspace members, access per Flow in the list, the read-only Builder with its chip for a Viewer and an Operator, Run for the Operator, Save, Test and New Flow for the Developer, and the owner of automatic runs in Settings.",
  );
} finally {
  await browser.close();
  server?.kill();
}
