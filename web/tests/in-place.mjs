// Links that open items where the person is, and a workspace's own tabs of
// pages that live elsewhere (docs/WORKSPACE-SWITCHER.md), in the built app
// with Core's API mocked.
//
//   node tests/in-place.mjs [dist]
import assert from "node:assert/strict";
import { mockApp } from "./mock-app.mjs";

const alert = (id, workspace, title) => ({
  id,
  type: "container_state",
  level: "critical",
  workspace,
  environmentId: "e2",
  environment: "edge-2",
  resourceKind: "container",
  resourceName: "web",
  title,
  message: "",
  startedAt: "2026-12-30T08:00:00Z",
  resolvedAt: null,
  deliveries: [],
});
const alerts = [
  alert(1, "infrastructure", "web stopped"),
  alert(2, "security-access", "Port 22 is open"),
];
// The pages whose tabs are off until they are turned on: each lists one
// item of Infrastructure and one of another workspace.
const inside = (query, items) => {
  const ws = query.get("workspace");
  return items.filter((x) => !ws || x.workspaces.includes(ws));
};
const both = (make) => [
  make("inside", ["infrastructure"], 1),
  make("elsewhere", ["status"], 2),
];
const job = (label, workspaces, n) => ({
  id: "j" + n,
  sequence: n,
  kind: "compose.up",
  resource: "",
  label: "Run " + label,
  actor: "ada",
  state: "succeeded",
  createdAt: "2026-12-30T10:00:00Z",
  startedAt: "2026-12-30T10:00:00Z",
  finishedAt: "2026-12-30T10:00:01Z",
  workspace: workspaces[0],
  workspaces,
});
const incident = (title, workspaces, n) => ({
  id: "i" + n,
  number: n,
  title: "Incident " + title,
  severity: 2,
  state: "triggered",
  triggeredAt: "2026-12-30T10:00:00Z",
  signalCount: 0,
  resources: [],
  workspaces,
});
const issue = (summary, workspaces, n) => ({
  id: "w" + n,
  key: "OPS-" + n,
  projectId: "p1",
  summary: "Issue " + summary,
  typeId: "t1",
  typeName: "Task",
  typeIcon: "task",
  typeLevel: 0,
  statusId: "s1",
  statusName: "To Do",
  category: "todo",
  priority: "medium",
  assigneeId: "",
  assigneeName: "",
  labels: [],
  dueDate: null,
  parentId: "",
  revision: 1,
  createdAt: "2026-12-30T10:00:00Z",
  updatedAt: "2026-12-30T10:00:00Z",
  workspaces,
});
const space = (name, workspaces, n) => ({
  id: "s" + n,
  key: name,
  name: "Space " + name,
  description: "",
  icon: "book",
  visibility: "internal",
  access: "admin",
  pages: 0,
  workspaces,
});
const runbook = (name, workspaces, n) => ({
  id: "r" + n,
  workspaceId: "",
  name: "Runbook " + name,
  description: "",
  published: 1,
  links: [],
  version: 1,
  openRuns: 0,
  can: [],
  workspaces,
});
const sections = { hidden: [], sidebarCollapsed: false, locks: {} };
const app = await mockApp({
  "/jobs": ({ query }) => ({ items: inside(query, both(job)), nextCursor: 0 }),
  "/jobs/settings": { concurrency: 2, timeoutMinutes: 60, paused: false },
  "/incidents": ({ query }) => ({ items: inside(query, both(incident)) }),
  "POST /incidents": ({ body }) => ({
    ...incident("declared", [body.workspace], 3),
  }),
  "/work/issues": ({ query }) => {
    const items = inside(query, both(issue));
    return { items, total: items.length, offset: 0, limit: 50 };
  },
  "/work/projects": [],
  "/work/issue-types": [],
  "/work/fields": [],
  "/work/statuses": [],
  "/work/preferences": { columns: ["status"], view: "list", shortcuts: true },
  "/docs/settings": {
    canCreateSpaces: true,
    canManage: true,
    defaultVisibility: "restricted",
  },
  "/docs/spaces": both(space),
  "/runbooks": both(runbook),
  "/runbook-runs": { runs: [] },
  "PUT /me/sections": ({ body }) => Object.assign(sections, body),
  "/me/sections": () => sections,
  "/me": () => ({
    id: "u1",
    username: "ada",
    role: "admin",
    displayName: "Ada",
    sections,
  }),
  "/alerts/triage": ({ query }) => {
    const ws = query.get("workspace"),
      shown = alerts.filter((a) => !ws || a.workspace === ws);
    return {
      grouped: false,
      groups: [],
      alerts: shown,
      total: shown.length,
      matching: shown.length,
      limit: 50,
      offset: 0,
      counts: {
        open: shown.length,
        critical: shown.length,
        warning: 0,
        info: 0,
      },
      servers: [],
      resources: [],
      workspaces: alerts.map((a) => ({ id: a.workspace, count: 1 })),
    };
  },
  "/changes/timeline": ({ query }) => ({
    changes: ["deployments", "secrets"]
      .filter((a) => (query.get("areas") ?? a).split(",").includes(a))
      .map((area, i) => ({
        id: "ledger:" + i,
        at: "2026-12-30T10:00:00Z",
        source: "ledger",
        area,
        action: area,
        summary: "Changed " + area,
        objects: [{ kind: "server", id: "e2", name: "edge-2" }],
        actor: "ada",
        state: "succeeded",
      })),
    hidden: 0,
    next: "",
    from: "",
    to: "",
  }),
});
const area = (p) => p.locator(".sidebar > .nav-label").first();
const isIn = async (p, name) => {
  await p
    .locator(".sidebar > .nav-label", { hasText: new RegExp(`^${name}$`) })
    .first()
    .waitFor();
  assert.equal(await area(p).innerText(), name);
};
const related = (p) =>
  p.getByRole("navigation", { name: "Related Activity", exact: true });
const button = (p, name) => p.getByRole("button", { name, exact: true });
const row = (p, text) => p.locator("tbody tr", { hasText: text });
const check = async (name, run) => {
  await run();
  console.log("ok  " + name);
};

const p = await app.open("#Recent%20changes");
await check(
  "a link opens the item in the workspace it was followed in",
  async () => {
    await isIn(p, "Automation");
    assert.equal(await button(p, "Open in Infrastructure").count(), 0);
    await p.getByRole("link", { name: "edge-2" }).first().click();
    await button(p, "Open in Infrastructure").waitFor();
    await isIn(p, "Automation");
    await app.shoot(p, "server-in-automation");
  },
);
await check("reloading and going back keep the workspace", async () => {
  await p.reload();
  await button(p, "Open in Infrastructure").waitFor();
  await isIn(p, "Automation");
  await p
    .locator(".guest-bar")
    .getByRole("button", { name: "Recent Changes" })
    .click();
  await row(p, "Changed secrets").waitFor();
  await isIn(p, "Automation");
  await p.goBack();
  await button(p, "Open in Infrastructure").waitFor();
});
await check("Open in Infrastructure moves, and Back returns", async () => {
  await button(p, "Open in Infrastructure").click();
  await isIn(p, "Infrastructure");
  assert.equal(await p.locator(".guest-bar").count(), 0);
  await p.goBack();
  await isIn(p, "Automation");
  await p.goForward();
  await isIn(p, "Infrastructure");
});
await check(
  "an address opened on its own is in the item's workspace",
  async () => {
    const q = await app.open(new URL(p.url()).hash);
    await isIn(q, "Infrastructure");
    assert.equal(await q.locator(".guest-bar").count(), 0);
    await q.context().close();
  },
);
await check("Related Activity opens the workspace's own alerts", async () => {
  await related(p).getByRole("button", { name: "Alerts" }).click();
  await row(p, "web stopped").waitFor();
  assert.equal(await row(p, "Port 22").count(), 0);
  assert.match(p.url(), /#Alerts\?workspace=infrastructure$/);
  await isIn(p, "Infrastructure");
  assert.equal(await p.locator(".guest-bar").count(), 0);
  await app.shoot(p, "alerts-in-infrastructure");
  await p.getByRole("button", { name: /^All Workspaces ?2$/ }).click();
  await row(p, "Port 22").waitFor();
  assert.match(await row(p, "Port 22").innerText(), /Security & Access/);
  await isIn(p, "Infrastructure");
  await app.shoot(p, "alerts-all-workspaces");
  // Its own tab starts on the workspace again.
  await related(p).getByRole("button", { name: "Alerts" }).click();
  await row(p, "Port 22").waitFor({ state: "detached" });
});
await check("Recent Changes there lists the workspace's areas", async () => {
  await related(p).getByRole("button", { name: "Recent Changes" }).click();
  await row(p, "Changed deployments").waitFor();
  assert.equal(await row(p, "Changed secrets").count(), 0);
  await isIn(p, "Infrastructure");
  await app.shoot(p, "changes-in-infrastructure");
});
await check("the sidebar's map moves to the page's own workspace", async () => {
  await p.locator(".nav-map-filter").fill("alerts");
  await p
    .locator(".nav-map details", { hasText: "Overview" })
    .getByRole("button", { name: "Alerts", exact: true })
    .first()
    .click();
  await isIn(p, "Overview");
  await row(p, "Port 22").waitFor();
  assert.equal(await p.locator(".workspace-scope").count(), 0);
  await p.context().close();
});
await check(
  "a hidden page keeps its tabs, unless an administrator hid it",
  async () => {
    sections.hidden = ["overview/alerts"];
    let q = await app.open("#Alerts?workspace=infrastructure");
    await isIn(q, "Infrastructure");
    await row(q, "web stopped").waitFor();
    assert.equal(await q.locator(".hidden-page-notice").count(), 0);
    await q.context().close();
    sections.hidden = ["infrastructure/alerts"];
    q = await app.open("#Containers");
    await related(q).getByRole("button", { name: "Recent Changes" }).waitFor();
    assert.equal(
      await related(q).getByRole("button", { name: "Alerts" }).count(),
      0,
    );
    await q.context().close();
    sections.hidden = [];
    sections.locks = {
      "overview/alerts": { mode: "hidden", source: "instance" },
    };
    q = await app.open("#Containers");
    await q.evaluate(() => {
      location.hash = "#Alerts?workspace=infrastructure";
    });
    await q.getByText("Hidden by Your Administrator").waitFor();
    assert.equal(
      await related(q).getByRole("button", { name: "Alerts" }).count(),
      0,
    );
    await q.context().close();
    sections.locks = {};
  },
);
await check("the other tabs are off until they are turned on", async () => {
  const q = await app.open("#Containers"),
    tabs = related(q);
  await tabs.getByRole("button", { name: "Alerts" }).waitFor();
  assert.equal(await tabs.getByRole("button", { name: "Issues" }).count(), 0);
  // Without its tab the page is a guest from its own workspace.
  await q.evaluate(() => {
    location.hash = "#Incidents";
  });
  await button(q, "Open in Incidents").waitFor();
  await isIn(q, "Infrastructure");
  await tabs.getByRole("button", { name: "Choose Tabs" }).click();
  const infra = q.getByRole("group", { name: "Infrastructure Shown" });
  for (const name of ["Executions", "Incidents", "Issues", "Docs", "Runbooks"])
    await infra
      .getByRole("switch", { name: new RegExp("^" + name) })
      .last()
      .click();
  await tabs.getByRole("button", { name: "Runbooks" }).waitFor();
  assert.deepEqual([...sections.added].sort(), [
    "infrastructure/executions",
    "infrastructure/incidents",
    "infrastructure/issues",
    "infrastructure/runbooks",
    "infrastructure/spaces",
  ]);
  assert.deepEqual(sections.hidden, []);
  await q.context().close();
});
await check("each lists its workspace's items, and all of them", async () => {
  const q = await app.open("#Containers"),
    scope = q.locator(".workspace-scope"),
    main = q.locator("#main-content");
  for (const [tab, page, item] of [
    ["Executions", "Executions", "Run"],
    ["Incidents", "Incidents", "Incident"],
    ["Issues", "Issues", "Issue"],
    ["Docs", "Spaces", "Space"],
    ["Runbooks", "Runbooks", "Runbook"],
  ]) {
    const own = main.getByText(item + " inside"),
      other = main.getByText(item + " elsewhere");
    await related(q).getByRole("button", { name: tab, exact: true }).click();
    await own.waitFor();
    assert.equal(await other.count(), 0, tab);
    assert.match(q.url(), new RegExp(`#${page}\\?workspace=infrastructure$`));
    await isIn(q, "Infrastructure");
    assert.equal(await q.locator(".guest-bar").count(), 0, tab);
    await app.shoot(q, tab.toLowerCase() + "-in-infrastructure");
    await scope.getByRole("button", { name: /^All Workspaces/ }).click();
    await other.waitFor();
    await isIn(q, "Infrastructure");
    assert.doesNotMatch(q.url(), /workspace=/);
    await app.shoot(q, tab.toLowerCase() + "-all-workspaces");
    await scope.getByRole("button", { name: /^Infrastructure/ }).click();
    await other.waitFor({ state: "detached" });
  }
  // What is made in a tab stays with the workspace.
  await related(q).getByRole("button", { name: "Incidents" }).click();
  await button(q, "Declare Incident").click();
  await q.getByRole("dialog").getByLabel("Title").fill("Disk full");
  await q.getByRole("dialog").getByRole("button", { name: "Declare" }).click();
  await q.waitForURL(/#incident\/3/);
  assert.equal(
    app.calls.findLast((c) => c.path === "/incidents").body.workspace,
    "infrastructure",
  );
  await q.context().close();
});
await check("an issue opened from the tab is a guest", async () => {
  const q = await app.open("#Issues?workspace=infrastructure");
  await isIn(q, "Infrastructure");
  await q.getByRole("link", { name: "OPS-1" }).click();
  await button(q, "Open in Work").waitFor();
  await q.context().close();
});
await check("all fit a phone", async () => {
  for (const page of [
    "Executions",
    "Incidents",
    "Issues",
    "Spaces",
    "Runbooks",
  ])
    await app.narrow(`#${page}?workspace=infrastructure`);
  await app.narrow("#Alerts?workspace=security-access");
  await app.narrow("#Recent%20changes?workspace=security-access");
});
if (process.env.WMI_SHOTS) {
  const q = await app.open("#Alerts?workspace=security-access", {
    width: 390,
    height: 844,
    scheme: "dark",
  });
  await app.shoot(q, "alerts-phone-dark");
}
await app.close();
