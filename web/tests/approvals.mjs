import { chromium, expect } from "@playwright/test";
import { spawn } from "node:child_process";
import assert from "node:assert/strict";
import { fieldLabel } from "./support.mjs";

// Approvals against the real server with Deno (set DENO_BIN for the
// server): a workspace group, a durable workflow that waits for the group's
// approval with a form and no self-approval, the inbox where a member
// answers it, a Flow approval step built in the editor and answered in the
// run view, the public approval page for a link open to anyone, and the
// phone layout.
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
const browser = await chromium.launch({
  headless: true,
  ...(process.env.WMI_BROWSER_EXECUTABLE
    ? { executablePath: process.env.WMI_BROWSER_EXECUTABLE }
    : {}),
});
const page = await browser.newPage({ viewport: { width: 1440, height: 1000 } });
const errors = [];
page.on("pageerror", (e) => errors.push(e.message));
const headers = { "X-WMI-Request": "1" };
async function shot(p, name) {
  const dir = process.env.WMI_SCREENSHOT_DIR;
  if (dir)
    await p.screenshot({
      path: `${dir}/approvals-${name}.png`,
      fullPage: true,
    });
}
async function call(p, path, data, method = "POST") {
  const res = await p.request.fetch(base + path, { method, headers, data });
  assert.ok(res.ok(), path + ": " + (await res.text()));
  return res.json();
}
const nav = (p, name) =>
  p
    .getByRole("navigation", { name: "Main navigation", exact: true })
    .getByRole("button", { name, exact: true })
    .click();
async function automation(p) {
  await p.getByRole("button", { name: /Workspace area:/ }).click();
  await p
    .getByRole("navigation", { name: "Workspace areas" })
    .getByRole("button", { name: /^Automation/ })
    .click();
}
const runView = () => page.locator("dialog", { hasText: "Workflow run:" });
try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel(fieldLabel("Username")).fill("approval-admin");
  await page
    .getByLabel(fieldLabel("Password"))
    .fill("browser-approvals-password-2026");
  await page.getByRole("button", { name: "Create workspace" }).first().click();
  await page
    .getByRole("heading", { name: "Operations Overview", exact: true })
    .waitFor();
  const workspace = (await call(page, "/api/workspaces", null, "GET"))[0].id;

  // A second person joins the workspace.
  await call(page, "/api/users", {
    username: "release-lead",
    password: "release-lead-password-2026",
    role: "operator",
  });
  await call(page, `/api/workspaces/${workspace}/invitations`, {
    username: "release-lead",
    role: "viewer",
  });
  const lead = await browser.newPage({
    viewport: { width: 1440, height: 1000 },
  });
  lead.on("pageerror", (e) => errors.push(e.message));
  await lead.goto(base);
  await lead.getByLabel(fieldLabel("Username")).fill("release-lead");
  await lead
    .getByLabel(fieldLabel("Password"))
    .fill("release-lead-password-2026");
  await lead.getByRole("button", { name: "Sign In", exact: true }).click();
  await lead
    .getByRole("heading", { name: "Operations Overview", exact: true })
    .waitFor();
  const [invite] = await call(lead, "/api/invitations", null, "GET");
  await call(lead, `/api/invitations/${invite.id}/accept`);

  // The admin makes a release group with them in it.
  await automation(page);
  await nav(page, "Workspace Settings");
  const groups = page.getByRole("region", { name: "Groups" });
  await groups.getByRole("button", { name: "New group" }).first().click();
  const groupDialog = page.locator("dialog", { hasText: "New group" });
  await groupDialog.getByLabel("Group name").fill("release");
  await groupDialog.getByLabel("release-lead").check();
  await groupDialog.getByRole("button", { name: "Save group" }).click();
  await expect(
    groups.getByRole("list", { name: "Workspace groups" }),
  ).toContainText("release · release-lead");

  // A workflow waits for the group's approval; its starter cannot give it.
  await call(page, "/api/actions", {
    name: "ship",
    script: [
      'import { approval } from "./workflow.ts";',
      "",
      "export async function main() {",
      '  const ok = await approval<{ reason: string }>("ship", {',
      '    title: "Ship release 1.2?",',
      '    description: "Check the **release notes** first.",',
      '    form: { type: "object", properties: { reason: { type: "string", title: "Reason" } }, required: ["reason"] },',
      "    disallowSelfApproval: true,",
      '    groups: ["release"],',
      "  });",
      "  return { shipped: ok.payload.reason, by: ok.approver };",
      "}",
      "",
    ].join("\n"),
  });
  await page.evaluate(() => (location.hash = "Actions"));
  await page.getByRole("button", { name: /ship/ }).first().click();
  await page.getByRole("button", { name: "Run deployed" }).click();
  await page
    .locator("dialog", { hasText: "Run ship" })
    .getByRole("button", { name: "Run", exact: true })
    .click();
  await expect(runView().getByText("Waiting for approval")).toBeVisible({
    timeout: 60000,
  });
  await runView().getByRole("button", { name: "Respond" }).click();
  const prompt = runView().getByRole("region", { name: "Approval" });
  await expect(prompt).toContainText("Ship release 1.2?");
  await expect(prompt).toContainText("release notes");
  await expect(prompt).toContainText("someone else must approve");
  await expect(prompt.getByRole("button", { name: "Approve" })).toHaveCount(0);
  await shot(page, "workflow");
  await runView().getByRole("button", { name: "Close dialog" }).click();

  // The release lead answers it from Approvals.
  await lead.reload();
  await lead
    .getByRole("heading", { name: "Operations Overview", exact: true })
    .waitFor();
  await automation(lead);
  await nav(lead, "Approvals");
  const card = lead.locator(".approval-card", { hasText: "Ship release 1.2?" });
  await expect(card).toContainText("you can respond");
  await card.getByRole("button", { name: /Ship release 1.2\?/ }).click();
  const answer = card.getByRole("form", {
    name: "Respond to Ship release 1.2?",
  });
  await expect(answer.getByRole("button", { name: "Approve" })).toBeDisabled();
  await answer.getByLabel("Reason").fill("notes reviewed");
  await shot(lead, "inbox");
  await answer.getByRole("button", { name: "Approve" }).click();
  await expect(lead.getByRole("status")).toContainText(
    "Ship release 1.2?: approved by release-lead",
  );

  // The workflow finishes with the response; its run is in the results
  // drawer's history.
  await page
    .getByRole("region", { name: "Test results" })
    .getByRole("tab", { name: /History/ })
    .click();
  await page
    .getByRole("region", { name: "Workflow runs" })
    .getByRole("button", { name: "Open run" })
    .click();
  await expect(runView().getByLabel("Workflow state")).toContainText(
    "succeeded",
    {
      timeout: 60000,
    },
  );
  await expect(
    runView().getByRole("region", { name: "Workflow result" }),
  ).toContainText("notes reviewed");
  await runView().getByRole("button", { name: "Close dialog" }).click();

  // A Flow approval step, built in the editor and answered in the run view.
  await nav(page, "Flows");
  // New Flow makes a Builder Flow; this step is built in an Outline Flow.
  await page.getByRole("button", { name: "New Flow options" }).first().click();
  await page.getByRole("menuitem", { name: /Outline Flow/ }).click();
  await page.getByLabel(fieldLabel("Name")).fill("gated");
  const graph = () => page.getByRole("region", { name: "Flow graph" });
  await graph()
    .getByRole("button", { name: "Add the first step" })
    .first()
    .click();
  await page
    .locator("dialog", { hasText: "Add a step" })
    .getByRole("button", { name: "Approval", exact: true })
    .click();
  const step = page.getByRole("complementary", { name: "Step a" });
  const settings = step.getByRole("region", { name: "Approval" });
  await settings.getByLabel("Description").fill("Approve the **gate**.");
  await expect(graph()).toContainText("Waits for an approval");
  await page.getByRole("button", { name: "Create" }).click();
  await expect(page.getByText("Flow saved.")).toBeVisible();
  await page.getByRole("button", { name: "Run", exact: true }).click();
  await page
    .locator("dialog", { hasText: "Run gated" })
    .getByRole("button", { name: "Run", exact: true })
    .click();
  const run = page.getByRole("region", { name: "Run", exact: true });
  await expect(run.getByText("waiting", { exact: true }).first()).toBeVisible({
    timeout: 60000,
  });
  const gate = run.getByRole("region", { name: "Approval" });
  await expect(gate).toContainText("Approve the gate.");
  await gate.getByRole("button", { name: "Approve" }).click();
  await expect(run.getByText("succeeded", { exact: true }).first()).toBeVisible(
    {
      timeout: 60000,
    },
  );
  await shot(page, "flow");

  // A link open to anyone: the public approval page.
  await call(page, "/api/actions", {
    name: "open-gate",
    script:
      'import { approval } from "./workflow.ts";\n\nexport async function main() {\n  const ok = await approval("open", { title: "Open gate" });\n  return ok.approver;\n}\n',
  });
  const actions = await call(page, "/api/actions", null, "GET");
  const openGate = actions.find((a) => a.name === "open-gate");
  await call(page, `/api/actions/${openGate.id}/run`, {
    version: openGate.version,
    arguments: {},
  });
  let link = "";
  for (let i = 0; i < 300 && !link; i++) {
    const list = await call(page, "/api/approvals", null, "GET");
    const waiting = list.find((a) => a.title === "Open gate");
    if (waiting)
      link = (await call(page, "/api/approvals/" + waiting.id, null, "GET"))
        .urls.page;
    else await page.waitForTimeout(200);
  }
  assert.ok(link.includes("/approve/workflow/"), link);
  const outsider = await browser.newPage({
    viewport: { width: 390, height: 844 },
  });
  outsider.on("pageerror", (e) => errors.push(e.message));
  await outsider.goto(link);
  await expect(
    outsider.getByRole("heading", { name: "Open gate" }),
  ).toBeVisible();
  await shot(outsider, "public");
  await outsider.getByRole("button", { name: "Approve" }).click();
  await expect(
    outsider.getByText("Thank you; the run continues."),
  ).toBeVisible();

  // Phone layout.
  await lead.setViewportSize({ width: 390, height: 844 });
  await lead.reload();
  await automation(lead).catch(async () => {
    await lead.getByRole("button", { name: "Open navigation" }).click();
  });
  await lead.evaluate(() => (location.hash = "Approvals"));
  await lead.getByRole("button", { name: "Recent", exact: true }).click();
  await expect(lead.locator(".approval-card").first()).toBeVisible();
  for (const p of [lead, outsider])
    assert.ok(
      await p.evaluate(
        () => document.documentElement.scrollWidth <= window.innerWidth + 1,
      ),
      "Approvals overflow on mobile",
    );
  await shot(lead, "phone");
  assert.deepEqual(errors, []);
  console.log(
    "Approval browser checks passed: workspace groups, a workflow approval with a form, groups and no self-approval, the inbox where a group member answers it, the response passed on, a Flow approval step built and answered in the run view, the public approval page, mobile layout.",
  );
} finally {
  await browser.close();
  server?.kill();
}
