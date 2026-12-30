// Every section of Work Settings and Project Settings says what its settings
// apply to, and a form marks its unsaved changes until they are put back or
// saved, in the built app with Core's API mocked.
//
//   node tests/work-settings-scope.mjs [dist]
import assert from "node:assert/strict";
import { mockApp } from "./mock-app.mjs";

const project = {
  id: "p1",
  key: "OPS",
  name: "Operations",
  description: "",
  template: "service",
  category: "",
  icon: "",
  leadId: "u1",
  leadName: "Ada",
  issueTypeIds: ["t1"],
  version: 1,
  createdAt: "2026-01-01T00:00:00Z",
  updatedAt: "2026-01-01T00:00:00Z",
  archivedAt: null,
  can: [
    "browse",
    "create",
    "edit",
    "administer",
    "boards",
    "components",
    "forms",
    "versions",
  ],
  open: 0,
  total: 0,
  desk: true,
  starred: false,
  viewedAt: null,
};
const rules = { created: ["watchers", "lead"], resolved: ["reporter"] };
const P = "/work/projects/OPS";
const app = await mockApp({
  [P]: project,
  [P + "/visit"]: {},
  "/work/principals": { people: [{ id: "u1", name: "Ada" }], groups: [] },
  "/work/teams": [],
  "/work/releases": [],
  "/work/boards": [],
  "/work/marks": [],
  "/oncall/schedules": [],
  "/alerters": [],
  "/alerters/kinds": [],
  [P + "/rules"]: { rules: [], fingerprint: "f", permissions: [] },
  [P + "/security-levels"]: [],
  [P + "/templates"]: [],
  [P + "/components"]: [],
  [P + "/versions"]: [],
  [P + "/workflows"]: { default: "", types: [] },
  [P + "/notifications"]: ({ method, body }) => ({
    rules: method === "PUT" ? body.rules : rules,
    defaults: rules,
    muted: false,
    canEdit: true,
  }),
  [P + "/mute"]: ({ body }) => ({
    rules,
    defaults: rules,
    muted: body.muted,
    canEdit: true,
  }),
  [P + "/notice-texts"]: { texts: {}, kinds: ["commented"] },
  "/escalation-policies": [{ id: "e1", name: "Support On-Call" }],
  [P + "/desk"]: ({ method, body }) => ({
    enabled: true,
    name: "Help Desk",
    intro: "",
    allCustomers: false,
    knowledgeSpace: "",
    csat: false,
    customerQuotaMb: 10,
    deskQuotaMb: 100,
    requestsPerMinute: 10,
    hideAgentNames: false,
    inCalendarFeed: false,
    ...(method === "PUT" ? body : {}),
  }),
  [P + "/desk-access"]: [],
  [P + "/request-types"]: [
    { id: "r1", name: "Outage", typeId: "t1", fields: [], archived: false },
  ],
  [P + "/slas"]: [],
  [P + "/queues"]: [],
  [P + "/alert-intake"]: {
    enabled: false,
    sources: ["recovery", "alert"],
    minLevel: "warning",
    types: [],
    typeId: "",
    actorId: "u1",
    onCallSchedule: "",
    resolveTransition: "",
    labels: [],
  },
  [P + "/hooks"]: [],
  [P + "/git-sources"]: [],
  [P + "/roles"]: [],
  [P + "/dev-rules"]: [],
  [P + "/branch-repositories"]: {
    repositories: [],
    available: [{ id: "g1", name: "Shop", branch: "main" }],
  },
  [P + "/chat"]: { alerterId: "", events: [] },
  [P + "/email-in"]: {
    enabled: false,
    senders: [],
    authservIds: [],
    allowUnauthenticated: false,
    typeId: "",
  },
  [P + "/plugin-panels"]: { mode: "default", effective: false },
  "/work/settings": {
    createRole: "operator",
    maxAttachmentMb: 10,
    attachmentTypes: ["png", "txt"],
    maxLevel: 1,
    absenceVisibility: "team",
    importKeepDays: 30,
    hoursPerDay: 8,
    daysPerWeek: 5,
    aiInternalComments: false,
    panelPlugins: [],
    pluginGrants: {},
    version: 1,
    canAdminister: true,
  },
  "/work/choices": {
    priorities: [{ id: "high", name: "High", archived: false, builtIn: true }],
    resolutions: [{ id: "done", name: "Done", archived: false, builtIn: true }],
    version: 1,
  },
  "/work/projects": [],
  "/work/issue-types": [],
  "/work/statuses": [],
  "/work/link-types": [],
  "/work/fields": [],
  "/work/roles": [],
  "/work/screens": { kind: "create", fields: [] },
  "/work/workflows": [],
  "/work/schemes": [],
  "/work/calendars": [],
  "/work/orgs": [],
  "/work/customers": [],
  "/work/canned": [],
  "/work/imports": [],
  "/flows/work-rules": [],
});
const everyProject = "This Workspace, in every Work project";
const desks = "This Workspace, in every service desk";
const marks = {
  general: [everyProject],
  types: [everyProject],
  roles: [everyProject],
  statuses: [everyProject],
  choices: [everyProject],
  links: [everyProject],
  fields: ["This Workspace, in the projects each field names, or in all"],
  screens: [everyProject],
  workflows: [everyProject],
  schemes: ["This Workspace, in the projects a scheme is applied to"],
  automation: ["This Workspace, in the projects each rule names, or in all"],
  calendars: [desks],
  customers: [desks],
  canned: ["Your Account, and the desks you share a response with"],
  imports: [
    "This Workspace, in the project each import names",
    "This Workspace, in the projects the file names",
  ],
};
const here = "This Workspace, in Operations";
const projectMarks = {
  details: [here],
  access: [here],
  security: [here],
  templates: [here],
  components: [here],
  versions: [here, "This Workspace, in the projects each release names"],
  workflows: [here, here],
  statuses: [here],
  fields: [here],
  boards: [here],
  notifications: [here, here],
  desk: [here, here],
  automation: [
    here,
    "This Workspace, in the projects each rule names, or in all",
  ],
  integrations: [here, here, here, here, here, here],
};
const settings = "#work-project/OPS/settings/";
const views = [
  ...Object.entries(marks).map(([section, expected]) => [
    "work-" + section,
    "#Work%20settings?section=" + section,
    expected,
  ]),
  ...Object.entries(projectMarks).map(([section, expected]) => [
    "project-" + section,
    settings + section,
    expected,
  ]),
];
// Each panel loads on its own.
async function says(page, expected, section) {
  const labels = page.locator("main .setting-scope-label");
  await page
    .waitForFunction(
      (n) =>
        document.querySelectorAll("main .setting-scope-label").length === n,
      expected.length,
      { timeout: 10000 },
    )
    .catch(() => {});
  assert.deepEqual(
    await labels.allInnerTexts(),
    expected.map((e) => "Applies to: " + e),
    section,
  );
}
for (const width of [1440, 390]) {
  for (const [section, hash, expected] of views) {
    const page = await app.open(hash, { width });
    await says(page, expected, section);
    assert.equal(
      await page.getByText("Unsaved changes").count(),
      0,
      section + " opens without changes",
    );
    assert.ok(
      await page.evaluate(
        () => document.documentElement.scrollWidth <= innerWidth,
      ),
      `${section} scrolls sideways at ${width} px`,
    );
    await app.shoot(page, `${section}-${width}`);
    await page.context().close();
  }
}

// A desk's own address, and what pages on-call.
{
  const page = await app.open(settings + "desk");
  await page
    .getByRole("textbox", { name: "Email Customers From" })
    .fill("support@example.com");
  assert.equal(await page.getByText("Page On-Call For").count(), 0);
  await page
    .getByRole("combobox", { name: "Escalation Policy" })
    .selectOption("e1");
  await page.getByLabel("New Requests: Outage").check();
  await page.getByLabel("Requests That Miss an SLA").check();
  await app.shoot(page, "desk-paging");
  const [put] = await Promise.all([
    page.waitForRequest(
      (r) => r.method() === "PUT" && r.url().endsWith("/desk"),
    ),
    page.getByRole("button", { name: "Save Service Desk" }).click(),
  ]);
  const sent = put.postDataJSON();
  assert.equal(sent.mailFrom, "support@example.com");
  assert.equal(sent.escalationPolicy, "e1");
  assert.deepEqual(sent.pageTypes, ["r1"]);
  assert.equal(sent.pageOnBreach, true);
  await page.context().close();
}

// The sections are the ones the pages list.
for (const [name, hash, tested] of [
  ["Work Settings", "#Work%20settings", marks],
  ["Project Settings", settings + "details", projectMarks],
]) {
  const page = await app.open(hash);
  const links = page.getByRole("navigation", { name }).getByRole("link");
  await links.first().waitFor();
  if (name === "Project Settings") {
    // The advanced sections come with the switch. A link to one lists it.
    const list = page.getByRole("navigation", { name });
    const security = list.getByRole("link", { name: "Security Levels" });
    assert.equal(await security.count(), 0);
    await list.getByRole("switch", { name: "Advanced" }).check();
    await security.click();
    await list.getByRole("switch", { name: "Advanced" }).uncheck();
    assert.equal(await security.count(), 1);
    assert.equal(await list.getByRole("link", { name: "Fields" }).count(), 0);
    await list.getByRole("switch", { name: "Advanced" }).check();
    await app.shoot(page, "project-advanced");
  }
  assert.equal(
    await links.count(),
    Object.keys(tested).length,
    `a section of ${name} is missing from this test`,
  );
  await page.context().close();
}

// Every tab of the Service Desk section that holds settings.
{
  const page = await app.open(settings + "desk");
  for (const tab of ["Request Types", "SLAs", "Queues"]) {
    await page
      .getByRole("tablist", { name: "Service Desk" })
      .getByRole("tab", { name: tab, exact: true })
      .click();
    await page.getByRole("heading", { name: tab, exact: true }).waitFor();
    await says(page, [here], tab);
  }
  await page.context().close();
}

// A choice put back is no change, muting keeps the rules not saved yet, and
// saving ends the mark.
{
  const page = await app.open(settings + "notifications");
  const lead = page.getByLabel("Created: Project Lead");
  const mark = page.getByText("Unsaved changes");
  await lead.click();
  await mark.waitFor();
  await lead.click();
  await mark.waitFor({ state: "detached" });
  await lead.click();
  await mark.waitFor();
  const was = await lead.isChecked();
  await page.getByLabel("Mute This Project for Me").click();
  await page.waitForFunction(() =>
    [...document.querySelectorAll("main label")].some(
      (l) =>
        /Mute This Project/.test(l.textContent) &&
        l.querySelector("input").checked,
    ),
  );
  assert.equal(await lead.isChecked(), was, "muting undid an unsaved rule");
  assert.equal(await mark.count(), 1);
  await page.getByRole("button", { name: "Save Rules" }).click();
  await mark.waitFor({ state: "detached" });
  await page.context().close();
}
{
  const page = await app.open(settings + "automation");
  const alerts = page.getByLabel("Alerts", { exact: true });
  await alerts.click();
  await page.getByText("Unsaved changes").waitFor();
  await alerts.click();
  await page.getByText("Unsaved changes").waitFor({ state: "detached" });
  await page.context().close();
}
await app.close();
console.log("Work and Project Settings: every section says what it applies to");
