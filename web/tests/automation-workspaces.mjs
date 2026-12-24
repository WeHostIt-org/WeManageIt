import { chromium, expect } from "@playwright/test";
import { spawn } from "node:child_process";
import assert from "node:assert/strict";
import { fieldLabel } from "./support.mjs";

// Automation workspaces against the real server: creating a workspace,
// Actions scoped to it, folders, content search, an invitation accepted by
// a read-only member, the trash, and two administrators co-editing an
// Action in separate browsers.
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
async function open(width = 1440) {
  const context = await browser.newContext({
    viewport: { width, height: 1000 },
  });
  const page = await context.newPage();
  page.on("pageerror", (e) => errors.push(e.message));
  return { context, page };
}
const headers = { "X-WMI-Request": "1" };
async function signIn(context, username, password) {
  const res = await context.request.post(base + "/api/auth/login", {
    headers,
    data: { username, password },
  });
  assert.equal(res.status(), 200, await res.text());
}
async function area(page, name) {
  await page.getByRole("button", { name: /Workspace area:/ }).click();
  await page
    .getByRole("navigation", { name: "Workspace areas" })
    .getByRole("button", { name: new RegExp("^" + name) })
    .click();
}
const nav = (page, name) =>
  page
    .getByRole("navigation", { name: "Main navigation", exact: true })
    .getByRole("button", { name, exact: true });

const { context: adminContext, page } = await open();
try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel(fieldLabel("Username")).fill("ws-admin");
  await page
    .getByLabel(fieldLabel("Password"))
    .fill("browser-ws-password-2026");
  await page.getByRole("button", { name: "Create workspace" }).first().click();
  await page
    .getByRole("heading", { name: "Operations Overview", exact: true })
    .waitFor();
  for (const [username, role] of [
    ["ws-viewer", "viewer"],
    ["ws-partner", "admin"],
  ]) {
    const res = await page.request.post(base + "/api/users", {
      headers,
      data: { username, password: username + "-password-2026", role },
    });
    assert.equal(res.status(), 201, await res.text());
  }

  // Automation opens on the default workspace's home.
  await area(page, "Automation");
  await expect(
    page.getByRole("heading", { name: "Automation Home", exact: true }),
  ).toBeVisible();
  await expect(page.getByLabel("Automation workspace")).toHaveValue(
    "00000000-0000-4000-8000-000000000001",
  );
  await nav(page, "Workspace Settings").click();
  await page.getByLabel("New Workspace Name").fill("Platform Operations");
  await page.getByRole("button", { name: "Create workspace" }).first().click();
  await expect(page.getByLabel("Automation workspace")).toHaveValue(/.+/);
  await expect(
    page.getByRole("heading", { name: "Workspace settings" }),
  ).toBeVisible();
  await expect(page.getByLabel(fieldLabel("Workspace Name"))).toHaveValue(
    "Platform Operations",
  );

  // An Action created while the workspace is selected belongs to it.
  await nav(page, "Scripts").click();
  await page.getByRole("button", { name: "New script" }).first().click();
  const create = page.locator("dialog", { hasText: "New script" });
  await create.getByLabel(fieldLabel("Name")).fill("rotate-logs");
  await create.getByLabel("Description").fill("Rotates old logs");
  await create.getByRole("button", { name: "Create script" }).first().click();
  await page.getByTestId("action-editor").locator(".view-lines").waitFor();
  await page.getByRole("button", { name: "Save", exact: true }).click();
  await expect(page.getByText("Script saved as version 1.")).toBeVisible();
  await page
    .getByLabel("Automation workspace")
    .selectOption({ label: "Default" });
  await expect(
    page.getByRole("navigation", { name: "Scripts" }),
  ).not.toContainText("rotate-logs");
  await page
    .getByLabel("Automation workspace")
    .selectOption({ label: "Platform Operations" });
  await expect(page.getByRole("navigation", { name: "Scripts" })).toContainText(
    "rotate-logs",
  );

  // A folder, then filing the Action in it from its details.
  await nav(page, "Folders").click();
  await page.getByRole("button", { name: "New folder" }).first().click();
  await page.getByLabel("Folder Name").fill("Maintenance");
  await page.getByRole("button", { name: "Save folder" }).click();
  await expect(page.getByRole("table", { name: "Folders" })).toContainText(
    "Maintenance",
  );
  await nav(page, "Workspace Home").click();
  const items = page.getByRole("table", { name: "All items" });
  await expect(items).toContainText("rotate-logs");
  await items.getByRole("button", { name: "rotate-logs" }).click();
  let dialog = page.getByRole("dialog");
  await expect(dialog.getByLabel("Script")).toContainText("listEnvironments");
  await dialog.getByLabel("Folder").selectOption({ label: "Maintenance" });
  await expect(items).toContainText("Maintenance");
  await dialog.getByRole("button", { name: "Close dialog" }).click();
  await page.getByLabel(fieldLabel("Folder")).selectOption("none");
  await expect(page.getByText("No items match these filters.")).toBeVisible();
  await page.getByLabel(fieldLabel("Folder")).selectOption("");

  // Content search finds the line in the script.
  await page.getByLabel("Search Content").fill("listenvironments");
  await page.getByRole("button", { name: "Search", exact: true }).click();
  const results = page.getByRole("region", { name: "Search results" });
  await expect(results).toContainText(/1 item match/i);
  await expect(results).toContainText("script line 2");
  await expect(results).toContainText("await wmi.listEnvironments()");

  // Invite the viewer.
  await nav(page, "Workspace Settings").click();
  await page.getByLabel("Invite by User Name").fill("ws-viewer");
  await page.getByRole("button", { name: "Invite", exact: true }).click();
  await expect(
    page.getByRole("list", { name: "Pending invitations" }),
  ).toContainText("ws-viewer as viewer");

  // The viewer accepts and reads, without changing anything.
  const viewer = await open();
  await signIn(viewer.context, "ws-viewer", "ws-viewer-password-2026");
  await viewer.page.goto(base);
  await area(viewer.page, "Automation");
  await expect(
    viewer.page
      .getByRole("navigation", { name: "Main navigation", exact: true })
      .getByRole("button", { name: "Workspace home 1 invitations" }),
  ).toBeVisible();
  const invitations = viewer.page.getByRole("region", { name: "Invitations" });
  await expect(invitations).toContainText("Platform Operations as viewer");
  await invitations.getByRole("button", { name: "Accept" }).click();
  await expect(
    viewer.page.getByRole("heading", { name: "Platform Operations" }),
  ).toBeVisible();
  const viewerItems = viewer.page.getByRole("table", { name: "All items" });
  await viewerItems.getByRole("button", { name: "rotate-logs" }).click();
  const viewerDialog = viewer.page.getByRole("dialog");
  await expect(viewerDialog.getByLabel("Script")).toContainText(
    "listEnvironments",
  );
  await expect(
    viewerDialog.getByRole("button", { name: "Delete" }),
  ).toHaveCount(0);
  await expect(viewerDialog.getByLabel("Folder")).toHaveCount(0);
  await viewerDialog.getByRole("button", { name: "Close dialog" }).click();
  await expect(nav(viewer.page, "Scripts")).toHaveCount(0);
  await nav(viewer.page, "Workspace Settings").click();
  await expect(
    viewer.page.getByLabel(fieldLabel("Workspace Name")),
  ).toBeDisabled();
  await expect(
    viewer.page.getByRole("table", { name: "Workspace members" }),
  ).toContainText("ws-viewer");

  // Co-editing: a second administrator opens the same Action.
  const partner = await open();
  await signIn(partner.context, "ws-partner", "ws-partner-password-2026");
  await partner.page.goto(base);
  await area(partner.page, "Automation");
  await partner.page
    .getByLabel("Automation workspace")
    .selectOption({ label: "Platform Operations" });
  await nav(partner.page, "Scripts").click();
  await partner.page
    .getByRole("navigation", { name: "Scripts" })
    .getByRole("button", { name: /rotate-logs/ })
    .click();
  await nav(page, "Scripts").click();
  await page
    .getByRole("navigation", { name: "Scripts" })
    .getByRole("button", { name: /rotate-logs/ })
    .click();
  await expect(page.locator(".collab-status")).toContainText(
    "Editing with ws-partner",
  );
  await expect(partner.page.locator(".collab-status")).toContainText(
    "Editing with ws-admin",
  );
  const editor = page.getByTestId("action-editor");
  await editor.locator(".view-lines").click();
  await page.keyboard.press("Control+End");
  await page.keyboard.type("\n// rotated together");
  await expect(
    partner.page.getByTestId("action-editor").locator(".view-lines"),
  ).toContainText("rotated together");
  // The partner's cursor shows in the first editor.
  await partner.page
    .getByTestId("action-editor")
    .locator(".view-lines")
    .click();
  await expect(editor.locator("[class*=yRemoteSelectionHead-]")).toHaveCount(1);
  // Saving keeps the shared draft; the partner deploys it.
  await page.getByRole("button", { name: "Save draft" }).click();
  await expect(
    partner.page.getByText("ws-admin saved the draft."),
  ).toBeVisible();
  await partner.page
    .getByRole("button", { name: "Deploy", exact: true })
    .click();
  await partner.page.getByLabel("Deploy message").fill("Rotate together");
  await partner.page.getByRole("button", { name: "Deploy version 2" }).click();
  await expect(partner.page.getByText("Deployed version 2.")).toBeVisible();
  await expect(page.getByText("ws-partner deployed version 2.")).toBeVisible();
  const saved = await page.request.get(
    base +
      "/api/actions/" +
      (await page.evaluate(async () => {
        const res = await fetch("/api/actions");
        return (await res.json()).find((a) => a.name === "rotate-logs").id;
      })),
  );
  const action = await saved.json();
  assert.equal(action.version, 2);
  assert.equal(action.draft, null);
  assert.match(action.script, /\/\/ rotated together$/);
  await partner.context.close();

  // Deleting moves the Action to the trash; restoring brings it back.
  await nav(page, "Workspace Home").click();
  await items.getByRole("button", { name: "rotate-logs" }).click();
  dialog = page.getByRole("dialog");
  await dialog.getByRole("button", { name: "Delete" }).click();
  await dialog.getByRole("button", { name: "Move to trash" }).click();
  await expect(page.getByText("This workspace is empty")).toBeVisible();
  await nav(viewer.page, "Trash").click();
  await expect(
    viewer.page.getByRole("table", { name: "Deleted items" }),
  ).toContainText("rotate-logs");
  await expect(
    viewer.page.getByRole("button", { name: "Restore" }),
  ).toHaveCount(0);
  await nav(page, "Trash").click();
  await page.getByRole("button", { name: "Restore" }).click();
  await expect(page.getByRole("status")).toContainText("Restored rotate-logs.");
  await nav(page, "Workspace Home").click();
  await expect(items).toContainText("Maintenance");

  // Phone width: no sideways scrolling.
  await viewer.page.setViewportSize({ width: 390, height: 844 });
  await viewer.page.goto(base + "/#Workspace%20home");
  await expect(
    viewer.page.getByRole("table", { name: "All items" }),
  ).toBeVisible();
  assert.ok(
    await viewer.page.evaluate(
      () => document.documentElement.scrollWidth <= window.innerWidth + 1,
    ),
    "Workspace home overflows on mobile",
  );
  await viewer.context.close();
  assert.deepEqual(errors, []);
  console.log(
    "Automation workspace browser checks passed: default workspace, creating a workspace, Actions scoped to the selected workspace, folders and filing, filters, content search, invitation and read-only member, live co-editing with presence and save notices, trash and restore, mobile layout.",
  );
} finally {
  await adminContext.close();
  await browser.close();
  server?.kill();
}
