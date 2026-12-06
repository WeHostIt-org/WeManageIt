import { chromium, expect } from "@playwright/test";
import { spawn } from "node:child_process";
import { readFile } from "node:fs/promises";
import assert from "node:assert/strict";
import { fieldLabel } from "./support.mjs";

// Flow templates and imports against the real server: the built-in
// gallery and its preview, copying a built-in to the workspace library,
// using a template, saving a Builder Flow as a template, live library
// updates, editing, archiving and restoring a template, and importing a
// workflow exported from n8n with its report of unconverted nodes.
const base = process.env.WMI_BASE_URL;
if (!base) throw new Error("Set WMI_BASE_URL for a disposable test workspace");
let server;
let token = process.env.WMI_SETUP_TOKEN;
if (process.env.WMI_SERVER_EXECUTABLE) {
  server = spawn(process.env.WMI_SERVER_EXECUTABLE, [], {
    env: process.env,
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
// A sample workflow we wrote, shaped like an n8n export.
const sample = await readFile(
  new URL(
    "../../internal/modules/flows/testdata/n8n/ticket-triage.json",
    import.meta.url,
  ),
  "utf8",
);
const browser = await chromium.launch({
  headless: true,
  ...(process.env.WMI_BROWSER_EXECUTABLE
    ? { executablePath: process.env.WMI_BROWSER_EXECUTABLE }
    : {}),
});
const context = await browser.newContext({
  viewport: { width: 1440, height: 1000 },
});
const page = await context.newPage();
const errors = [];
page.on("pageerror", (e) => errors.push(e.message));
const headers = { "X-WMI-Request": "1" };
async function shot(name) {
  const dir = process.env.WMI_SCREENSHOT_DIR;
  if (dir) await page.screenshot({ path: `${dir}/templates-${name}.png` });
}
async function call(path, data, method = "POST") {
  const res = await page.request.fetch(base + path, { method, headers, data });
  assert.ok(res.ok(), path + ": " + (await res.text()));
  return res.json();
}
const nav = (name) =>
  page
    .getByRole("navigation", { name: "Main navigation", exact: true })
    .getByRole("button", { name, exact: true })
    .click();
const dialog = (name) => page.getByRole("dialog", { name, exact: true });
const gallery = () => dialog("Start From a Template");
const cards = () =>
  gallery().getByRole("listbox", { name: "Templates" }).getByRole("option");
const card = (text) => cards().filter({ hasText: text });
const preview = () =>
  gallery().getByRole("complementary", { name: "Template preview" });
async function newMenu(item) {
  await page.getByRole("button", { name: "New Flow options" }).first().click();
  await page.getByRole("menuitem", { name: new RegExp("^" + item) }).click();
}

try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel(fieldLabel("Username")).fill("template-admin");
  await page
    .getByLabel(fieldLabel("Password"))
    .fill("browser-templates-password-2026");
  await page.getByRole("button", { name: "Create workspace" }).first().click();
  await page
    .getByRole("heading", { name: "Operations Overview", exact: true })
    .waitFor();
  await page.getByRole("button", { name: /Workspace area:/ }).click();
  await page
    .getByRole("navigation", { name: "Workspace areas" })
    .getByRole("button", { name: /^Automation/ })
    .click();
  await nav("Flows");

  // The gallery lists the eight built-ins; search narrows them.
  await newMenu("From a Template");
  await expect(gallery()).toBeVisible();
  await expect(cards()).toHaveCount(8);
  await expect(
    gallery().getByRole("tab", { name: "Workspace Library · 0" }),
  ).toBeVisible();
  await gallery().getByLabel("Search templates").fill("webhook");
  await expect(card("Webhook to Alert")).toBeVisible();
  assert.ok((await cards().count()) < 8, "Search doesn't narrow the gallery");
  await gallery().getByLabel("Search templates").fill("");
  await card("Approve, Then Run an Action").click();
  await expect(preview().locator(".react-flow__node").first()).toBeVisible();
  await expect(preview()).toContainText("You will set");
  await expect(preview()).toContainText("Permissions");
  await shot("gallery");

  // Copy to Library adds it to the workspace's library and shows the copy.
  await preview().getByRole("button", { name: "Copy to Library" }).click();
  await expect(
    gallery().getByRole("tab", { name: "Workspace Library · 1" }),
  ).toHaveAttribute("aria-selected", "true");
  await expect(card("Approve, Then Run an Action (Copy)")).toHaveAttribute(
    "aria-selected",
    "true",
  );
  await expect(preview()).toContainText("Saved");

  // Use Template opens a built-in in the Builder as a new Flow.
  await gallery().getByRole("tab", { name: "Built-in" }).click();
  await card("Approve, Then Run an Action").click();
  await gallery().getByRole("button", { name: "Use Template" }).click();
  await expect(gallery()).toBeHidden();
  await expect(page.getByLabel(fieldLabel("Name"))).toHaveValue(
    "Approve, Then Run an Action",
  );
  await expect(
    page.getByText(/Opened the template as a new Flow/),
  ).toBeVisible();
  await expect(page.locator(".react-flow__node")).toHaveCount(3);

  // Save as Template puts the open Flow in the library.
  await page.getByRole("button", { name: "Save as Template" }).click();
  const save = dialog("Save as Template");
  await save.getByLabel("Name").fill("Nightly approvals");
  await save.getByLabel("Category").fill("Team runbooks");
  await save.getByRole("button", { name: "Save Template" }).click();
  await expect(save).toBeHidden();
  await expect(page.getByText(/Saved Nightly approvals/)).toBeVisible();

  // A change made elsewhere shows in the open gallery.
  await newMenu("From a Template");
  await gallery()
    .getByRole("tab", { name: /^Workspace Library/ })
    .click();
  await expect(cards()).toHaveCount(2);
  const list = await call("/api/flow-templates", undefined, "GET");
  const own = (list.items ?? list).find((t) => t.name === "Nightly approvals");
  await call(
    `/api/flow-templates/${own.id}`,
    { name: "Weekly approvals", category: "Team runbooks" },
    "PUT",
  );
  await expect(card("Weekly approvals")).toBeVisible();

  // Edit Details, Archive and Restore.
  await card("Weekly approvals").click();
  await preview().getByRole("button", { name: "Edit Details" }).click();
  const edit = dialog("Edit Template Details");
  await edit.getByLabel("Description").fill("Approvals for the weekly run.");
  await edit.getByRole("button", { name: "Save Details" }).click();
  await expect(edit).toBeHidden();
  await expect(card("Approvals for the weekly run.")).toBeVisible();
  await preview().getByRole("button", { name: "Archive" }).click();
  await expect(cards()).toHaveCount(1);
  await gallery().getByText("Show archived").click();
  await expect(cards()).toHaveCount(2);
  await card("Weekly approvals").click();
  await expect(
    gallery().getByRole("button", { name: "Use Template" }),
  ).toBeDisabled();
  await preview().getByRole("button", { name: "Restore" }).click();
  await expect(card("Weekly approvals").getByText("Archived")).toHaveCount(0);
  await shot("library");
  await gallery().getByRole("button", { name: "Cancel" }).click();

  // Importing a workflow exported from n8n reports every node and keeps
  // the ones with no equivalent as disabled placeholders.
  await newMenu("Import");
  const imp = dialog("Import a Flow");
  await imp.getByRole("tab", { name: "n8n JSON" }).click();
  await imp.getByLabel("Exported workflow (JSON)").fill("{not json");
  await imp.getByRole("button", { name: "Check" }).click();
  await expect(imp.getByRole("alert")).toBeVisible();
  await imp.getByLabel("Exported workflow (JSON)").fill(sample);
  await imp.getByRole("button", { name: "Check" }).click();
  const table = imp.getByRole("table", { name: "Imported nodes" });
  await expect(table).toBeVisible();
  await expect(imp.getByLabel("Import summary")).toContainText(
    "1 not converted",
  );
  await expect(
    table.getByRole("row").filter({ hasText: "Post to chat" }),
  ).toContainText("Not converted");
  await expect(imp.getByText(/Choose Credentials for/)).toContainText(
    "Desk API key",
  );
  await shot("import-report");
  await imp.getByRole("button", { name: "Open in Builder" }).click();
  await expect(imp).toBeHidden();
  await expect(page.getByLabel(fieldLabel("Name"))).toHaveValue(
    "Ticket triage",
  );
  await expect(
    page.locator(".react-flow__node").filter({ hasText: "Post to chat" }),
  ).toBeVisible();
  await expect(page.getByText(/Imported\. Save to keep it\./)).toBeVisible();
  await shot("imported");

  // On a phone the gallery stays inside the screen.
  await page.setViewportSize({ width: 390, height: 844 });
  await newMenu("From a Template");
  await expect(cards()).toHaveCount(8);
  assert.ok(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= window.innerWidth + 1,
    ),
    "The gallery overflows on a phone",
  );
  await shot("phone");
  assert.deepEqual(errors, []);
  console.log(
    "Flow template browser checks passed: the built-in gallery, search and preview, Copy to Library, Use Template, Save as Template, live library updates, Edit Details, Archive and Restore, the n8n import report and placeholders, and the phone layout.",
  );
} finally {
  await browser.close();
  server?.kill();
}
