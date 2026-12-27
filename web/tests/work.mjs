import { chromium, expect as baseExpect } from "@playwright/test";
import assert from "node:assert/strict";
import crypto from "node:crypto";
import fs from "node:fs";
import path from "node:path";

// Work in a browser: create a project and an issue, see its description
// rendered safely, comment, log work, move it to done, and check that
// nothing scrolls sideways on a phone. Use a fresh workspace: set
// WMI_BASE_URL and WMI_SETUP_TOKEN; WMI_BROWSER_EXECUTABLE picks the
// browser, and WMI_SHOTS names a folder for screenshots at 1440 and 390 (and 320 for the issue view and board)
// pixels.
const expect = baseExpect.configure({ timeout: 15000 });
const base = process.env.WMI_BASE_URL;
const token = process.env.WMI_SETUP_TOKEN;
// WMI_TEST_PASSWORD_FILE keeps work-admin's password, so a later run signs
// in again on a workspace this test set up before.
const passwordFile = process.env.WMI_TEST_PASSWORD_FILE;
const again =
  passwordFile && fs.existsSync(passwordFile)
    ? fs.readFileSync(passwordFile, "utf8").trim()
    : "";
if (!base || (!token && !again))
  throw new Error(
    "Set WMI_BASE_URL and WMI_SETUP_TOKEN for a disposable test workspace",
  );
const shots = process.env.WMI_SHOTS;
if (shots) fs.mkdirSync(shots, { recursive: true });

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
let dialogs = 0;
page.on("dialog", (d) => {
  dialogs++;
  void d.dismiss();
});
async function request(route, method = "GET", data) {
  const r = await context.request.fetch(base + "/api" + route, {
    method,
    data,
    headers: { "X-WMI-Request": "1" },
  });
  assert.ok(r.ok(), `${method} ${route}: ${r.status()} ${await r.text()}`);
  const text = await r.text();
  return text ? JSON.parse(text) : null;
}
async function shot(name) {
  if (!shots) return;
  await page.mouse.move(1000, 5);
  await page.waitForTimeout(400);
  await page.screenshot({
    path: path.join(shots, name + ".png"),
    // Full-page captures of the wide layout misplace the sticky sidebar.
    fullPage: page.viewportSize().width < 1000,
  });
}
async function noSidewaysScroll(label) {
  const wide = await page.evaluate(
    () => document.documentElement.scrollWidth - window.innerWidth,
  );
  assert.ok(wide <= 1, `${label} scrolls sideways by ${wide}px`);
}

const login = {
  username: "work-admin",
  password: again || crypto.randomBytes(18).toString("base64url"),
};
// Each run uses its own project key, so a workspace can be reused.
const key =
  "W" +
  Array.from(crypto.randomBytes(3), (b) =>
    String.fromCharCode(65 + (b % 26)),
  ).join("");
const tab = (name) => page.getByRole("tab", { name, exact: true });
// Moves a card or an issue with its Move To menu.
async function moveTo(name, to) {
  await page.getByRole("button", { name: "Move To: " + name }).click();
  await page
    .getByRole("menuitem", { name: "Move to " + to, exact: true })
    .click();
}
const boardAction = async (name) => {
  await page.getByRole("button", { name: "Board Actions" }).click();
  await page.getByRole("menuitem", { name, exact: true }).click();
};
// Opens a section of Project Settings or Work Settings, as its links do.
const projectSettings = (section) =>
  page.goto(`${base}/#work-project/${key}/settings/${section}`);
const workSettings = (section) =>
  page.goto(base + "/#Work%20settings?section=" + section);
try {
  if (!again) {
    await request("/auth/setup", "POST", { setupToken: token, ...login });
    if (passwordFile) fs.writeFileSync(passwordFile, login.password);
  }
  await request("/auth/login", "POST", login);

  // A project, created on Projects, opens on its template's tab.
  await page.goto(base + "/#Work%20projects");
  await page.getByRole("button", { name: "Create Project" }).first().click();
  await page.getByRole("button", { name: /^Software Sprints/ }).click();
  await page.getByLabel(/^Name/).fill("Operations");
  await expect(page.getByLabel(/^Key/)).toHaveValue("OPERAT");
  await page.getByLabel(/^Key/).fill(key);
  await page.getByRole("button", { name: "Create Project" }).last().click();
  await expect(
    page.getByRole("heading", { name: "Operations", level: 1 }),
  ).toBeVisible();
  await expect(tab("Board")).toHaveAttribute("aria-selected", "true");
  await page.getByRole("button", { name: "Actions for Operations" }).click();
  await page.getByRole("menuitem", { name: "Project Settings" }).click();
  await expect(tab("Project Settings")).toHaveAttribute(
    "aria-selected",
    "true",
  );
  await page.getByRole("link", { name: "People and Access" }).click();
  await expect(page.getByRole("button", { name: "Add Rule" })).toBeVisible();
  await shot("work-project-1440");

  // Seed issues through the API, one with hostile text.
  const types = await request("/work/issue-types");
  const typeId = (n) => types.find((t) => t.name === n).id;
  const bug = await request("/work/issues", "POST", {
    projectId: key,
    typeId: typeId("Bug"),
    summary: "Disk full on db1 <script>alert(1)</script>",
    description:
      "Logs filled `/var`.\n\n<img src=x onerror=alert(1)> [bad](javascript:alert(1))\n\n- rotate logs\n- add an alert",
    priority: "high",
    labels: ["storage"],
  });
  assert.equal(bug.key, key + "-1");
  for (const s of ["Rotate logs", "Add disk alert", "Review retention"])
    await request("/work/issues", "POST", {
      projectId: key,
      typeId: typeId("Task"),
      summary: s,
    });

  // The project's list shows them; the hostile summary stays text.
  await tab("List").click();
  await expect(page.getByRole("link", { name: key + "-1" })).toBeVisible();
  await expect(page.getByText(/Disk full on db1 <script>/)).toBeVisible();
  await shot("work-issues-1440");

  // One issue: rendered safely, commented on, work logged, moved to done.
  // It opens beside the list, and from there on its own page.
  await page.getByRole("link", { name: key + "-1" }).click();
  const beside = page.getByRole("complementary", { name: `Issue ${key}-1` });
  await expect(
    beside.getByRole("heading", { name: /Disk full on db1/, level: 2 }),
  ).toBeVisible();
  await beside.getByRole("link", { name: /own page/ }).click();
  await expect(
    page.getByRole("heading", { name: /Disk full on db1/, level: 1 }),
  ).toBeVisible();
  const prose = page.locator(".docs-prose").first();
  await expect(prose.getByText("rotate logs")).toBeVisible();
  assert.equal(await prose.locator("img").count(), 0);
  assert.equal(await prose.locator('a[href^="javascript"]').count(), 0);
  await page
    .getByRole("textbox", { name: /^Add a Comment/ })
    .fill("Looking at it now.");
  await page.getByRole("button", { name: "Add Comment" }).click();
  await expect(page.getByText("Looking at it now.")).toBeVisible();
  await page.getByRole("tab", { name: "Work Log" }).click();
  await page.getByLabel(/^Time Spent/).fill("1h 30m");
  await page.getByRole("button", { name: "Log Work" }).click();
  await expect(page.getByText("1h 30m").first()).toBeVisible();
  await page.getByLabel("Change Status").selectOption({ label: "Done" });
  await page
    .getByRole("dialog")
    .getByRole("button", { name: "Done", exact: true })
    .click();
  await expect(
    page.locator('.work-track [aria-current="step"]', { hasText: "Done" }),
  ).toBeVisible();
  await page.getByRole("tab", { name: "History" }).click();
  await expect(page.getByText(/changed Status/).first()).toBeVisible();
  // Possible duplicates need no AI; AI helpers are off here, so none show.
  await page.getByRole("button", { name: "Possible Duplicates" }).click();
  await expect(
    page
      .getByText("No open issues look like this one.")
      .or(page.getByRole("list", { name: "Possible duplicates" })),
  ).toBeVisible();
  await expect(page.getByRole("button", { name: "Summarise" })).toHaveCount(0);
  await shot("work-issue-1440");
  assert.equal(dialogs, 0, "no script ran");

  // Home and Work Settings.
  await request(`/work/issues/${key}-2`, "PUT", {
    revision: 1,
    assigneeId: (await request("/me")).id,
  });
  await page.goto(base + "/#Your%20work");
  await expect(
    page.getByRole("tabpanel").getByRole("link", { name: key + "-2" }),
  ).toBeVisible();
  await shot("work-your-work-1440");
  await page.goto(base + "/#Work%20settings");
  await page.getByRole("link", { name: "Custom Fields" }).click();
  await page.getByRole("button", { name: "Add Field" }).click();
  await page.getByLabel(/^Name/).fill("Severity " + key);
  await page
    .getByRole("dialog", { name: "Add Field" })
    .getByLabel(/^Type/)
    .selectOption("select");
  await page.getByLabel(/^Options/).fill("Minor\nMajor");
  await page.getByRole("button", { name: "Save Field" }).click();
  await expect(
    page.getByRole("cell", { name: new RegExp("Severity " + key) }),
  ).toBeVisible();
  await shot("work-settings-1440");

  // A workflow of our own, copied from Simple, published and chosen for
  // the project; then a transition that waits for an approval.
  await page.getByRole("link", { name: "Workflows" }).click();
  await page.getByRole("button", { name: "Create Workflow" }).click();
  await page.getByLabel(/^Name/).fill("Gate " + key);
  await page
    .getByLabel("Start From")
    .selectOption({ label: "A copy of Simple" });
  await page
    .getByRole("dialog")
    .getByRole("button", { name: "Create Workflow" })
    .click();
  await expect(
    page.getByRole("group", { name: "Workflow diagram" }),
  ).toBeVisible();
  const todo = page.getByRole("button", { name: /^To Do:/ });
  await todo.focus();
  await page.keyboard.press("Enter");
  await expect(
    page.getByRole("heading", { name: "Transitions touching To Do" }),
  ).toBeVisible();
  await page.getByRole("button", { name: "Publish", exact: true }).click();
  await page.getByRole("button", { name: "Publish Version 1" }).click();
  await expect(page.getByText("Version 1").first()).toBeVisible();
  await shot("work-workflow-1440");
  const gate = (await request("/work/workflows")).find(
    (w) => w.name === "Gate " + key,
  );
  const def = gate.definition;
  def.transitions.push({
    id: "",
    name: "Escalate",
    from: [],
    global: true,
    to: def.statuses[def.statuses.length - 1],
    conditions: [],
    validators: [],
    actions: [],
    approval: { roles: ["admin"], groups: [], allowSelf: false, hours: 24 },
  });
  const drafted = await request(`/work/workflows/${gate.id}/draft`, "PUT", {
    definition: def,
    version: gate.version,
  });
  await request(`/work/workflows/${gate.id}/publish`, "POST", {
    version: drafted.version,
  });
  await projectSettings("workflows");
  await page
    .getByLabel("Default Workflow")
    .selectOption({ label: "Gate " + key });
  await page.getByRole("button", { name: "Save Workflows" }).click();
  await expect(page.getByText("Saved")).toBeVisible();
  await shot("work-project-workflows-1440");
  await page.goto(base + "/#work/" + key + "-3");
  await page
    .getByLabel("Change Status")
    .selectOption({ label: "Escalate (Done)" });
  await page.getByRole("button", { name: "Ask for Approval" }).click();
  await expect(page.getByText("Waiting for Approval")).toBeVisible();
  await shot("work-issue-approval-1440");
  await page.getByRole("button", { name: "Withdraw" }).click();
  await expect(page.getByLabel("Change Status")).toBeVisible();
  // Boards: a kanban board made on the project's Board tab; cards move by the Move To
  // menu and by keyboard.
  await page.goto(`${base}/#work-project/${key}/board`);
  await boardAction("Create Board");
  const dialog = page.getByRole("dialog");
  await dialog.getByLabel(/^Name/).fill("Flow " + key);
  await dialog.getByRole("button", { name: "Create Board" }).click();
  await expect(dialog).toBeHidden();
  const kanban = (await request("/work/boards?project=" + key)).find(
    (b) => b.name === "Flow " + key,
  );
  const columns = page.locator(".work-column");
  await expect(
    columns.first().getByRole("link", { name: key + "-4" }),
  ).toBeVisible();
  const second = kanban.config.columns[1].name;
  await moveTo(key + "-4", second);
  await expect(
    columns.nth(1).getByRole("link", { name: key + "-4" }),
  ).toBeVisible();
  const card = page.locator(".work-board-card", { hasText: key + "-2" });
  await card.focus();
  await page.keyboard.press("Space");
  await page.keyboard.press("ArrowRight");
  await page.keyboard.press("Space");
  await expect(
    columns.nth(1).getByRole("link", { name: key + "-2" }),
  ).toBeVisible();
  await boardAction("Board Settings");
  await expect(page.getByRole("heading", { name: "Columns" })).toBeVisible();
  await page.getByRole("button", { name: "Cancel" }).click();
  await shot("work-board-1440");

  // Backlog: a scrum board's sprint, planned and started.
  const scrum = await request("/work/boards", "POST", {
    projectId: key,
    name: "Sprints " + key,
    kind: "scrum",
  });
  await page.goto(base + "/#Backlog?board=" + scrum.id);
  await page.getByRole("button", { name: "Create Sprint" }).click();
  await page.getByLabel(/^Name/).fill("Sprint 1");
  await page.getByLabel(/^Capacity/).fill("10");
  await page
    .getByRole("dialog")
    .getByRole("button", { name: "Create Sprint" })
    .click();
  await page.getByRole("button", { name: `Actions for ${key}-2` }).click();
  await page.getByRole("menuitem", { name: "Move to Sprint 1" }).click();
  await expect(page.getByText(/1 issues/)).toBeVisible();
  await page.getByRole("button", { name: "Start Sprint" }).click();
  await expect(page.getByText("Active", { exact: true })).toBeVisible();
  await shot("work-backlog-1440");
  await page.goto(base + "/#Work%20boards?board=" + scrum.id);
  await expect(page.getByRole("link", { name: key + "-2" })).toBeVisible();

  // Reports chart the board.
  await page.goto(
    base + "/#Work%20reports?board=" + scrum.id + "&kind=burndown",
  );
  await expect(
    page.getByRole("heading", { name: "Sprint Burndown" }),
  ).toBeVisible();
  await expect(page.locator(".work-page svg").first()).toBeVisible();
  await shot("work-reports-1440");

  // Filters: WQL with suggestions, a search, a saved filter.
  await page.goto(base + "/#Work%20filters");
  const wql = page.getByRole("combobox", { name: "Query (WQL)" });
  await wql.click();
  await wql.fill("proj");
  await expect(page.getByRole("option", { name: /project/ })).toBeVisible();
  await page.keyboard.press("Tab");
  await expect(wql).toHaveValue("project ");
  await wql.fill("statuss = Done");
  await page.getByRole("button", { name: "Search", exact: true }).click();
  await expect(page.locator(".wql-problem")).toContainText("status");
  await wql.fill("project = " + key + " ORDER BY created DESC");
  await page.keyboard.press("Control+Enter");
  await expect(page.getByText(/^Issues 1 to \d+ of \d+\.$/)).toBeVisible();
  await page.getByRole("button", { name: "Save Filter" }).click();
  await page
    .getByRole("dialog")
    .getByLabel(/^Name/)
    .fill("All " + key);
  await page
    .getByRole("dialog")
    .getByRole("button", { name: "Save Filter" })
    .click();
  await expect(page.getByText("Saved All " + key + ".")).toBeVisible();
  await page.getByRole("button", { name: "Subscribe" }).click();
  await page
    .getByRole("dialog")
    .getByRole("button", { name: "Subscribe" })
    .click();
  await expect(page.getByText("Subscribed.")).toBeVisible();
  await shot("work-filters-1440");

  // Dashboards: a statistics gadget computed for the viewer.
  await page.goto(base + "/#Work%20dashboards");
  await page.getByRole("button", { name: "Create Dashboard" }).first().click();
  const dash = page.getByRole("dialog");
  await dash.getByLabel(/^Name/).fill("Team " + key);
  await dash.getByLabel("New Gadget").selectOption("stats");
  await dash.getByRole("button", { name: "Add Gadget" }).click();
  await dash.getByLabel("Query (WQL)").fill("project = " + key);
  await dash.getByLabel("New Gadget").selectOption("results");
  await dash.getByRole("button", { name: "Add Gadget" }).click();
  await dash.getByRole("button", { name: "Save Dashboard" }).click();
  await expect(dash).toBeHidden();
  await expect(page.getByRole("heading", { name: "Statistics" })).toBeVisible();
  await expect(
    page.locator(".work-gadget .rpanel-body svg").first(),
  ).toBeVisible();
  await shot("work-dashboards-1440");

  // WK5: notification rules, alert intake, webhooks with a secret shown
  // once, release notes and the Automation page.
  await projectSettings("notifications");
  await page.getByLabel("Created: Watchers").check();
  await page.getByRole("button", { name: "Save Rules" }).click();
  await expect(page.getByText("Saved the notification rules.")).toBeVisible();
  await shot("work-notifications-1440");
  await projectSettings("automation");
  await expect(page.getByLabel("Lowest Alert Level")).toBeVisible();
  await expect(
    page.getByText("Only instance administrators set up alert intake."),
  ).toBeVisible();
  await expect(
    page.getByRole("combobox", { name: "Act As" }).first(),
  ).toBeVisible();
  await shot("work-alert-intake-1440");
  await projectSettings("integrations");
  await expect(page.getByLabel(/^Trusted Mail Servers/)).toBeVisible();
  await page.getByLabel(/^Name/).fill("GitLab " + key);
  await page.getByRole("button", { name: "Add Webhook" }).click();
  const secret = page.getByRole("dialog");
  await expect(secret.getByLabel("Webhook secret")).not.toHaveValue("");
  await shot("work-webhook-secret-1440");
  await secret.getByRole("button", { name: /close/i }).click();
  await expect(page.getByRole("cell", { name: "GitLab " + key })).toBeVisible();
  await shot("work-integrations-1440");
  await projectSettings("versions");
  await page.getByLabel("New Version").fill("1.0");
  await page.getByRole("button", { name: "Add Version" }).click();
  await page.getByRole("button", { name: "Release Notes" }).click();
  await expect(
    page.getByRole("textbox", { name: "Release notes" }),
  ).toHaveValue(/# .*1\.0/);
  await shot("work-release-notes-1440");
  await page.keyboard.press("Escape");
  await page.goto(base + "/#Work%20automation");
  await expect(
    page.getByRole("heading", { name: "Automation Rules" }),
  ).toBeVisible();
  await shot("work-automation-1440");

  // The service desk (WK6): a desk with a request type, a queue and an
  // SLA, a request raised on the portal with hostile text, and the agent's
  // side of it.
  await request(`/work/projects/${key}/desk`, "PUT", {
    enabled: true,
    name: "Help Desk",
    intro: "Ask us anything.",
    allCustomers: false,
    knowledgeSpace: "",
    csat: true,
  });
  const reqType = await request(`/work/projects/${key}/request-types`, "POST", {
    name: "Get Help",
    description: "Something is not working.",
    group: "General",
    icon: "help",
    typeId: typeId("Task"),
    fields: [],
  });
  await request(`/work/projects/${key}/queues`, "POST", {
    name: "All Requests",
    wql: "",
    columns: ["key", "summary", "status", "assignee", "sla"],
  });
  await request(`/work/projects/${key}/slas`, "POST", {
    name: "First Reply",
    metric: "first_response",
    targetMinutes: 60,
    warnPercent: 75,
    calendarId: "",
    pauseStatusIds: [],
    match: { requestTypeIds: [], priorities: [] },
  });
  const portal = await context.request.fetch(
    `${base}/portal-api/desks/${key}/requests`,
    {
      method: "POST",
      headers: { "X-WMI-Request": "1" },
      data: {
        requestTypeId: reqType.id,
        summary: "<img src=x onerror=alert(1)> printer down",
        description: "<script>alert(2)</script>",
        fields: {},
        orgId: "",
      },
    },
  );
  assert.ok(
    portal.ok(),
    `portal request: ${portal.status()} ${await portal.text()}`,
  );
  const raised = await portal.json();
  await projectSettings("desk");
  await expect(page.getByLabel("Open the Desk on the Portal")).toBeChecked();
  await shot("work-service-desk-1440");
  await page.getByRole("tab", { name: "Request Types" }).click();
  await expect(page.getByText("Get Help")).toBeVisible();
  await page.getByRole("tab", { name: "SLAs" }).click();
  await expect(
    page.getByText("First Reply", { exact: true }).first(),
  ).toBeVisible();
  await page.goto(base + "/#Work%20queues?project=" + key);
  await expect(page.getByRole("heading", { name: "Queues" })).toBeVisible();
  await expect(tab("Queues")).toHaveAttribute("aria-selected", "true");
  await expect(page.getByText("printer down")).toBeVisible();
  await shot("work-queues-1440");
  await page.goto(base + "/#work/" + raised.key);
  await expect(page.getByText("Customer Request")).toBeVisible();
  await page
    .getByRole("textbox", { name: /^Add a Comment/ })
    .fill("We are on it.");
  await page.getByLabel(/^Visible To/).selectOption("public");
  await expect(
    page.getByText("Customers will see this comment."),
  ).toBeVisible();
  await page.getByRole("button", { name: "Reply to Customer" }).click();
  await expect(
    page.getByRole("dialog", { name: "Reply to the Customer?" }),
  ).toBeVisible();
  await shot("work-reply-guard-1440");
  await page.getByRole("button", { name: "Send Reply" }).click();
  await expect(page.getByText("We are on it.")).toBeVisible();
  await page.goto(base + "/support/");
  await expect(
    page.getByRole("heading", { name: "How Can We Help?" }),
  ).toBeVisible();
  await expect(
    page.getByRole("link", { name: "Help Desk" }).first(),
  ).toBeVisible();
  await shot("support-home-1440");
  await page.goto(base + "/support/#/desks/" + key);
  await expect(page.getByRole("link", { name: /Get Help/ })).toBeVisible();
  await shot("support-desk-1440");
  await page.goto(base + "/support/#/requests/" + raised.key);
  await expect(
    page.getByRole("heading", {
      name: /<img src=x onerror=alert\(1\)> printer down/,
    }),
  ).toBeVisible();
  await expect(page.getByText("We are on it.")).toBeVisible();
  await shot("support-request-1440");
  assert.equal(dialogs, 0, "hostile request text must not run");

  // Planning: the timeline, a plan with a scenario, a goal, the calendar
  // and teams.
  const day = (n) =>
    new Date(Date.now() + n * 86400000).toISOString().slice(0, 10);
  await request(`/work/issues/${key}-1/schedule`, "PUT", {
    startDate: day(1),
    dueDate: day(6),
  });
  const project = (await request("/work/projects")).find((p) => p.key === key);
  await page.goto(`${base}/#work-project/${key}/timeline`);
  await expect(page.getByRole("heading", { name: "Timeline" })).toBeVisible();
  await page.getByLabel(/^Level/).selectOption("-1");
  const bar = page.getByRole("button", {
    name: new RegExp("^" + key + "-1\\b"),
  });
  await expect(bar).toBeVisible();
  await bar.focus();
  await page.keyboard.press("ArrowRight");
  await expect(
    page.getByText(`Moved ${key}-1 to ${day(2)} to ${day(7)}.`),
  ).toBeVisible();
  await shot("work-timeline-1440");
  const plan = await request("/work/plans", "POST", {
    name: "Spring Plan",
    description: "Operations work for the spring.",
    projectIds: [project.id],
    teamIds: [],
    shared: true,
    archived: false,
  });
  await request(`/work/plans/${plan.id}/risks`, "POST", {
    title: "Vendor delay",
    likelihood: 4,
    impact: 3,
    status: "open",
  });
  await page.goto(base + "/#Work%20plans?plan=" + plan.id);
  await expect(
    page.getByRole("heading", { name: "Spring Plan" }),
  ).toBeVisible();
  await expect(page.getByText("Vendor delay")).toBeVisible();
  await page.getByRole("button", { name: "New Scenario" }).click();
  await page.getByRole("dialog").getByLabel(/^Name/).fill("Later Start");
  await page.getByRole("button", { name: "Add Scenario" }).click();
  await expect(page.getByText(/Scenario Later Start/)).toBeVisible();
  const planBar = page.getByRole("button", {
    name: new RegExp("^" + key + "-1\\b"),
  });
  await planBar.focus();
  await page.keyboard.press("ArrowRight");
  await expect(page.getByText(/the issue is unchanged/)).toBeVisible();
  const kept = await request(`/work/issues/${key}-1`);
  assert.equal(kept.dueDate, day(7), "a scenario must not move the issue");
  await shot("work-plan-1440");
  await page.getByRole("button", { name: "Apply to the Issues" }).click();
  await page.getByRole("button", { name: "Apply Dates" }).click();
  await expect(page.getByText(/Applied 1 dates/)).toBeVisible();
  const applied = await request(`/work/issues/${key}-1`);
  assert.equal(applied.dueDate, day(8), "applying writes the moved date");
  await request("/work/goals", "POST", {
    name: "Quieter Pager " + key,
    description: "Fewer alerts at night.",
    targetDate: day(30),
    status: "on_track",
    archived: false,
    issueKeys: [key + "-1"],
  });
  await page.goto(base + "/#Work%20goals");
  await expect(page.getByText("Quieter Pager " + key)).toBeVisible();
  await shot("work-goals-1440");
  await page.goto(`${base}/#work-project/${key}/calendar`);
  await expect(page.getByRole("heading", { name: "Calendar" })).toBeVisible();
  await page.getByRole("button", { name: "Subscribe" }).click();
  await expect(
    page.getByRole("dialog", { name: "Subscribe to the Work Calendar" }),
  ).toBeVisible();
  await shot("work-calendar-1440");
  await page.keyboard.press("Escape");
  await page.goto(base + "/#Work%20teams");
  await page.getByRole("button", { name: "Add Team" }).click();
  await page
    .getByRole("dialog")
    .getByLabel(/^Name/)
    .fill("Platform Team " + key);
  await page.getByRole("button", { name: "Save Team" }).click();
  await expect(page.getByText("Platform Team " + key)).toBeVisible();
  await shot("work-teams-1440");
  await page.getByLabel(/^Note/).fill("Conference");
  await page.getByRole("button", { name: "Add Absence" }).click();
  await expect(page.getByText(/Conference/).first()).toBeVisible();
  // Imports: a Jira CSV into a new project, checked, then run.
  // Reversed, so the project list filter on key still finds one project.
  const impKey = ("I" + [...key].reverse().join("")).slice(0, 9);
  await request("/work/projects", "POST", {
    key: impKey,
    name: "Imported " + impKey,
    template: "kanban",
  });
  await workSettings("imports");
  await page.getByRole("button", { name: "New Import" }).click();
  const importDialog = page.getByRole("dialog");
  await importDialog.getByLabel(/^From/).selectOption("jira_csv");
  await importDialog.getByLabel(/^Into Project/).selectOption(impKey);
  await importDialog.getByLabel(/^Export File/).setInputFiles({
    name: "jira.csv",
    mimeType: "text/csv",
    buffer: Buffer.from(
      "Summary,Issue key,Issue Type,Status,Status Category,Reporter,Comment\n" +
        'Imported task,OLD-4,Task,Done,Done,someone,"2025-01-03 09:00;someone;Old note"\n',
    ),
  });
  await importDialog.getByRole("button", { name: "Read the Source" }).click();
  await page.getByRole("button", { name: "Check Import" }).click();
  await expect(page.getByText(/Nothing was created/)).toBeVisible();
  await shot("work-import-1440");
  await page.getByRole("button", { name: "Review Import" }).click();
  await page
    .getByRole("dialog")
    .getByRole("button", { name: "Run Import" })
    .click();
  await expect(page.getByText(/Old issue addresses/)).toBeVisible({
    timeout: 20000,
  });
  const resolved = await request("/work/imports/resolve?from=OLD-4");
  assert.equal(
    resolved.key,
    impKey + "-1",
    "the old key leads to the new issue",
  );
  // Phones: nothing scrolls sideways at 390 or 320 pixels.
  for (const width of [390, 320]) {
    await page.setViewportSize({ width, height: 844 });
    for (const [hash, name] of [
      ["#Your%20work", "your-work"],
      ["#Work%20projects", "projects"],
      [`#work-project/${key}/summary`, "summary"],
      [`#work-project/${key}/list`, "list"],
      ["#Work%20filters?filter=all", "all-issues"],
      ["#Work%20teams", "teams"],
      ["#work/" + key + "-1", "issue"],
      ["#Work%20settings", "settings"],
      ["#Work%20boards?board=" + kanban.id, "board"],
      ["#Backlog?board=" + scrum.id, "backlog"],
      ["#Work%20reports?board=" + scrum.id, "reports"],
      [
        "#Work%20filters?wql=" + encodeURIComponent("project = " + key),
        "filters",
      ],
      ["#Work%20dashboards", "dashboards"],
      ["#Work%20queues?project=" + key, "queues"],
      [`#work-project/${key}/timeline`, "timeline"],
      ["#Work%20plans?plan=" + plan.id, "plan"],
      ["#Work%20goals", "goals"],
      [`#work-project/${key}/calendar`, "calendar"],
      ["support/", "support-home"],
      ["support/#/desks/" + key, "support-desk"],
      ["support/#/desks/" + key + "/new/" + reqType.id, "support-form"],
      ["support/#/requests", "support-requests"],
      ["support/#/requests/" + raised.key, "support-request"],
    ]) {
      await page.goto(base + "/" + hash);
      await page.waitForLoadState("networkidle");
      await noSidewaysScroll(`${name} at ${width}px`);
      if (width === 390) await shot(`work-${name}-390`);
      // WMI-1898: the issue view and board are also kept at 320 pixels.
      if (width === 320 && (name === "issue" || name === "board"))
        await shot(`work-${name}-320`);
    }
    await workSettings("workflows");
    await page
      .getByRole("listitem")
      .filter({ hasText: "Gate " + key })
      .getByRole("button", { name: "Open" })
      .click();
    await expect(
      page.getByRole("group", { name: "Workflow diagram" }),
    ).toBeVisible();
    await noSidewaysScroll(`workflow at ${width}px`);
    if (width === 390) await shot("work-workflow-390");
    await page.goto(base + "/#Work%20automation");
    await page.waitForLoadState("networkidle");
    await noSidewaysScroll(`automation at ${width}px`);
    if (width === 390) await shot("work-automation-390");
    for (const section of [
      "details",
      "access",
      "components",
      "versions",
      "workflows",
      "boards",
      "notifications",
      "desk",
      "automation",
      "integrations",
    ]) {
      await projectSettings(section);
      await page.waitForLoadState("networkidle");
      await noSidewaysScroll(`project ${section} at ${width}px`);
      if (width === 390) await shot(`work-project-${section}-390`);
    }
    await workSettings("imports");
    await page.waitForLoadState("networkidle");
    await noSidewaysScroll(`imports at ${width}px`);
    if (width === 390) await shot("work-imports-390");
  }
  assert.deepEqual(errors, []);
  console.log("work: ok");
} finally {
  await browser.close();
}
