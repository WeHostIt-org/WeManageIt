import { chromium, expect as baseExpect } from "@playwright/test";
import assert from "node:assert/strict";
import crypto from "node:crypto";
import fs from "node:fs";
import path from "node:path";

// Work's two levels in a browser: the sidebar, a project's tabs, old links,
// starring, the Summary, the List and All Issues, both settings, dragging a
// card and its Move To menu with a workflow that refuses some moves, what a
// viewer sees, and the tabs on a narrow window. Use a fresh workspace: set
// WMI_BASE_URL and WMI_SETUP_TOKEN; WMI_BROWSER_EXECUTABLE picks the
// browser, WMI_TEST_PASSWORD_FILE keeps the administrator's password for a
// later run, and WMI_SHOTS names a folder for screenshots, light and dark.
const expect = baseExpect.configure({ timeout: 20000 });
const base = process.env.WMI_BASE_URL;
const token = process.env.WMI_SETUP_TOKEN;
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
const wide = { width: 1440, height: 1000 };
const context = await browser.newContext({ viewport: wide });
const page = await context.newPage();
const errors = [];
page.on("pageerror", (e) => errors.push(e.message));

async function request(route, method = "GET", data, from = context) {
  const r = await from.request.fetch(base + "/api" + route, {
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
  for (const colorScheme of ["light", "dark"]) {
    await page.emulateMedia({ colorScheme });
    await page.waitForTimeout(350);
    await page.screenshot({
      path: path.join(shots, `${name}-${colorScheme}.png`),
    });
  }
  await page.emulateMedia({ colorScheme: "light" });
}
async function noSidewaysScroll(label) {
  const by = await page.evaluate(
    () => document.documentElement.scrollWidth - window.innerWidth,
  );
  assert.ok(by <= 1, `${label} scrolls sideways by ${by}px`);
}
const hash = () => decodeURIComponent(new URL(page.url()).hash);
const letters = () =>
  Array.from(crypto.randomBytes(3), (b) =>
    String.fromCharCode(65 + (b % 26)),
  ).join("");
const sidebar = page.locator("#app-navigation");
const tab = (name) => page.getByRole("tab", { name, exact: true });
const day = (n) =>
  new Date(Date.now() + n * 86400000).toISOString().slice(0, 10);

const login = {
  username: "work-admin",
  password: again || crypto.randomBytes(18).toString("base64url"),
};
try {
  if (!again) {
    await request("/auth/setup", "POST", { setupToken: token, ...login });
    if (passwordFile) fs.writeFileSync(passwordFile, login.password);
  }
  await request("/auth/login", "POST", login);
  const me = await request("/me");
  // The test machine's own alerts would push the pages down.
  await page.goto(base + "/#Your%20work");
  await page.waitForLoadState("networkidle");
  const alerts = page.getByRole("button", { name: "Acknowledge", exact: true });
  for (let n = await alerts.count(); n > 0; n--) {
    await alerts.first().click();
    await expect(alerts).toHaveCount(n - 1);
  }

  // Two projects: one plain with a workflow that lets work start and then
  // ship, one with a service desk.
  const ops = "OP" + letters();
  const desk = "HD" + letters();
  // A later run on the same workspace tells its project from the earlier.
  const called = "Platform Operations" + (again ? " " + ops : "");
  const statuses = await request("/work/statuses");
  // A project may own a status of the same name.
  const st = (n) => statuses.find((s) => s.name === n && !s.ownerProjectId).id;
  const types = await request("/work/issue-types");
  const typeId = (n) => types.find((t) => t.name === n).id;
  const project = await request("/work/projects", "POST", {
    key: ops,
    name: called,
    description: "Keeping the shared services running.",
    template: "kanban",
  });
  await request("/work/projects", "POST", {
    key: desk,
    name: "Help Desk",
    template: "servicedesk",
  });
  const simple = (await request("/work/workflows")).find(
    (w) => w.name === "Simple",
  );
  const flow = await request("/work/workflows", "POST", {
    name: "Start Then Ship " + ops,
    copyFrom: simple.id,
  });
  const drafted = await request(`/work/workflows/${flow.id}/draft`, "PUT", {
    definition: {
      ...flow.draft,
      transitions: [
        { id: "", name: "Start", from: [st("To Do")], to: st("In Progress") },
        { id: "", name: "Ship", from: [st("In Progress")], to: st("Done") },
      ].map((t) => ({ conditions: [], validators: [], actions: [], ...t })),
    },
    version: flow.version,
  });
  await request(`/work/workflows/${flow.id}/publish`, "POST", {
    version: drafted.version,
  });
  await request(`/work/projects/${ops}/workflows`, "PUT", {
    ...(await request(`/work/projects/${ops}/workflows`)),
    default: flow.id,
  });
  // The project's first board has the columns of the workflow it started
  // with; it stands aside for one with the columns of this one.
  const [came] = await request("/work/boards?project=" + ops);
  assert.equal(came.name, "Kanban Board");
  await request("/work/boards/" + came.id, "PUT", {
    projectId: ops,
    name: came.name,
    kind: came.kind,
    config: came.config,
    version: came.version,
    archived: true,
  });
  const board = await request("/work/boards", "POST", {
    projectId: ops,
    name: "Operations Flow",
    kind: "kanban",
  });
  const issue = (summary, more = {}) =>
    request("/work/issues", "POST", {
      projectId: ops,
      typeId: typeId("Task"),
      summary,
      ...more,
    });
  await issue("Replace the failing disk on db1.example.com", {
    priority: "highest",
    dueDate: day(-2),
    assigneeId: me.id,
    labels: ["storage"],
  });
  await issue("Renew the certificate of www.example.com", {
    priority: "high",
    dueDate: day(3),
    assigneeId: me.id,
  });
  await issue("Rotate the backup keys", { dueDate: day(5) });
  await issue("Review the alert thresholds", { priority: "low" });
  await issue("Login page answers slowly", { typeId: typeId("Bug") });
  await issue("Write the patching runbook");
  await request(`/work/issues/${ops}-4/transition`, "POST", {
    statusId: st("In Progress"),
  });

  // The sidebar holds the Work level, in order, and none of a project's own
  // pages.
  await page.goto(base + "/#Your%20work");
  await expect(sidebar.getByRole("button", { name: /^Home/ })).toHaveAttribute(
    "aria-current",
    "page",
  );
  const names = async (label) =>
    (
      await sidebar
        .getByRole("navigation", { name: label })
        .getByRole("button")
        .locator(".nav-text")
        .allTextContents()
    ).map((s) => s.trim());
  assert.deepEqual(await names("Main navigation"), ["Home", "Projects"]);
  assert.deepEqual(await names("Across Projects"), [
    "Filters",
    "Dashboards",
    "Plans",
    "Goals",
    "Teams",
  ]);
  assert.deepEqual(await names("Work Settings"), ["Work Settings"]);
  if (!again)
    await expect(
      sidebar.getByRole("navigation", { name: "Starred Projects" }),
    ).toHaveCount(0);

  // A project opens on its Summary, from its card.
  await sidebar.getByRole("button", { name: "Projects", exact: true }).click();
  await shot("projects");
  await page.getByRole("link", { name: called }).last().click();
  await expect(
    page.getByRole("heading", { name: called, level: 1 }),
  ).toBeVisible();
  await expect(tab("Summary")).toHaveAttribute("aria-selected", "true");
  assert.equal(hash(), `#work-project/${ops}/summary`);
  assert.deepEqual(await page.getByRole("tab").allTextContents(), [
    "Summary",
    "Timeline",
    "Backlog",
    "Board",
    "List",
    "Calendar",
    "Forms",
    "Development",
    "Reports",
  ]);
  // One that was opened is under Recent Projects until it is starred.
  if (!again)
    await expect(
      sidebar
        .getByRole("navigation", { name: "Recent Projects" })
        .getByRole("button", { name: called })
        .first(),
    ).toHaveAttribute("aria-current", "true");
  const metric = (name) =>
    page
      .locator(".metric-strip > div")
      .filter({ has: page.getByText(name, { exact: true }) })
      .locator("strong");
  await expect(metric("Open")).toHaveText("6");
  await expect(metric("Overdue")).toHaveText("1");
  await expect(metric("Due Soon")).toHaveText("2");
  await expect(metric("Unassigned")).toHaveText("4");
  await expect(
    page.getByRole("list", { name: "Issues by status" }).getByRole("listitem"),
  ).toHaveCount(2);

  // Starring puts it in the sidebar.
  const star = page.getByRole("button", { name: "Star " + called });
  await star.focus();
  await page.keyboard.press("Enter");
  const starred = sidebar
    .getByRole("navigation", { name: "Starred Projects" })
    .getByRole("button", { name: called })
    .first();
  await expect(starred).toHaveAttribute("aria-current", "true");
  await shot("summary");

  // One icon size in the sidebar, the header and the cards.
  const badge = async (at) => {
    const b = await at.boundingBox();
    return [Math.round(b.width), Math.round(b.height)];
  };
  const inSidebar = await badge(sidebar.locator(".project-badge").first());
  assert.deepEqual(
    await badge(page.locator(".resource-title .project-badge")),
    inSidebar,
  );

  // The tabs, by keyboard too.
  await tab("Summary").focus();
  await page.keyboard.press("ArrowRight");
  await expect(tab("Timeline")).toHaveAttribute("aria-selected", "true");
  await expect(tab("Timeline")).toBeFocused();
  assert.equal(hash(), `#work-project/${ops}/timeline`);
  await page.getByLabel(/^Level/).selectOption("-1");
  await expect(
    page.getByRole("button", { name: new RegExp("^" + ops + "-2\\b") }),
  ).toBeVisible();
  await shot("timeline");
  await tab("Backlog").click();
  await expect(
    page.getByRole("heading", { name: "No Backlog Yet" }),
  ).toBeVisible();
  await tab("Calendar").click();
  await expect(page.getByRole("heading", { name: "Calendar" })).toBeVisible();
  await tab("Reports").click();
  await expect(
    page.getByRole("heading", { name: "Cumulative Flow" }),
  ).toBeVisible();
  await tab("List").click();
  await expect(
    page.getByRole("link", { name: ops + "-1", exact: true }),
  ).toBeVisible();
  await page.getByLabel("Assignee").selectOption("none");
  await expect(
    page.getByRole("link", { name: ops + "-1", exact: true }),
  ).toHaveCount(0);
  assert.equal(hash(), `#work-project/${ops}/list?assignee=none`);
  await shot("list");
  // An issue opens beside the list, and Back closes it with the filters
  // kept.
  await page.getByRole("link", { name: ops + "-3", exact: true }).click();
  await expect(
    page
      .getByRole("complementary", { name: `Issue ${ops}-3` })
      .getByRole("heading", { name: /^Rotate the backup keys/, level: 2 }),
  ).toBeVisible();
  await expect(starred).toHaveAttribute("aria-current", "true");
  await page.goBack();
  await expect(page.locator(".work-panel")).toHaveCount(0);
  await expect(page.getByLabel("Assignee")).toHaveValue("none");

  // Board: a column is a borderless tray that its cards stand on.
  await page.goto(`${base}/#work-project/${ops}/board`);
  const columns = page.locator(".work-column");
  const cardIn = (n, key) =>
    columns.nth(n).getByRole("link", { name: key, exact: true });
  await expect(cardIn(0, ops + "-1")).toBeVisible();
  assert.deepEqual(
    await columns.nth(1).evaluate((e) => {
      const s = getComputedStyle(e);
      return [s.borderWidth, s.backgroundColor === "rgba(0, 0, 0, 0)"];
    }),
    ["0px", false],
  );
  await shot("board");
  const card = (key) =>
    page.locator(".work-board-card").filter({
      has: page.getByRole("link", { name: key, exact: true }),
    });
  const statusOf = async (key) =>
    (await request("/work/issues/" + key)).statusName;

  // The board is brought into view first, so that nothing scrolls while a
  // card is held.
  const drag = async (key, to) => {
    await page
      .locator(".work-columns")
      .evaluate((e) => e.scrollIntoView({ behavior: "instant" }));
    await page.waitForTimeout(300);
    await card(key).dragTo(columns.nth(to), {
      sourcePosition: { x: 120, y: 20 },
      targetPosition: { x: 150, y: 80 },
    });
  };
  // Dragging changes the status when the workflow leads there.
  await drag(ops + "-2", 1);
  await expect(cardIn(1, ops + "-2")).toBeVisible();
  await expect.poll(() => statusOf(ops + "-2")).toBe("In Progress");
  // It does not when there is no transition: the card goes back and the
  // board says why until told otherwise.
  const blocked = page.locator(".work-column-blocked");
  await card(ops + "-3").hover({ position: { x: 120, y: 20 } });
  await page.mouse.down();
  await columns.nth(1).hover();
  await columns.nth(2).hover();
  await expect(blocked).toHaveCount(1);
  await expect(columns.nth(2)).toHaveClass(/work-column-blocked/);
  await shot("board-blocked");
  await page.mouse.up();
  await expect(blocked).toHaveCount(0);
  const refused = page.getByRole("alert").filter({ hasText: ops + "-3" });
  await expect(refused).toContainText("No transition you may use");
  await expect(refused).toBeInViewport({ ratio: 1 });
  await expect(cardIn(0, ops + "-3")).toBeVisible();
  assert.equal(await statusOf(ops + "-3"), "To Do");
  await page.waitForTimeout(1500);
  await expect(refused).toBeVisible();
  await shot("board-refused");
  await page.getByRole("button", { name: "Dismiss" }).click();
  await expect(refused).toHaveCount(0);
  // The Move To menu, by keyboard and by single clicks.
  const menu = page.getByRole("button", { name: `Move To: ${ops}-3` });
  await menu.focus();
  await page.keyboard.press("Enter");
  await expect(
    page.getByRole("menuitem", { name: "Move to In Progress" }),
  ).toBeFocused();
  await shot("board-move-to");
  await page.keyboard.press("Enter");
  await expect(cardIn(1, ops + "-3")).toBeVisible();
  await expect.poll(() => statusOf(ops + "-3")).toBe("In Progress");
  await page.getByRole("button", { name: `Move To: ${ops}-6` }).click();
  await page.getByRole("menuitem", { name: "Move to Done" }).click();
  await expect(
    page.getByRole("alert").filter({ hasText: ops + "-6" }),
  ).toContainText("No transition you may use");
  assert.equal(await statusOf(ops + "-6"), "To Do");

  // Move Freely lifts the workflow's rules, and gives them back.
  const freely = page.getByRole("checkbox", { name: "Move Freely" });
  const setFreely = async (on) => {
    await page.goto(`${base}/#work-project/${ops}/settings/workflows`);
    await freely.setChecked(on);
    if (on) await shot("move-freely");
    await page.getByRole("button", { name: "Save Workflows" }).click();
    await expect(page.getByText("Saved", { exact: true })).toBeVisible();
    await page.goto(`${base}/#work-project/${ops}/board`);
    await expect(cardIn(0, ops + "-6")).toBeVisible();
  };
  await setFreely(true);
  await drag(ops + "-6", 2);
  await expect.poll(() => statusOf(ops + "-6")).toBe("Done");
  await card(ops + "-6")
    .getByRole("link", { name: ops + "-6" })
    .click();
  const beside = page.getByRole("complementary", { name: `Issue ${ops}-6` });
  await beside.getByRole("button", { name: /^Edit Type/ }).click();
  await shot("type-in-place");
  await page
    .getByRole("listbox", { name: "Suggestions" })
    .getByRole("option", { name: "Epic" })
    .click();
  await expect
    .poll(async () => (await request(`/work/issues/${ops}-6`)).typeName)
    .toBe("Epic");
  const six = await request(`/work/issues/${ops}-6`);
  await request(`/work/issues/${ops}-6`, "PUT", {
    revision: six.revision,
    typeId: typeId("Task"),
  });
  await page.goto(`${base}/#work-project/${ops}/board`);
  await page.reload();
  await expect(cardIn(2, ops + "-6")).toBeVisible();
  await drag(ops + "-6", 0);
  await expect.poll(() => statusOf(ops + "-6")).toBe("To Do");
  await setFreely(false);

  // Old links open the project they name, or the one opened last.
  for (const [old, want] of [
    ["#Work%20boards?board=" + board.id, `#work-project/${ops}/board`],
    ["#Issues?project=" + desk, `#work-project/${desk}/list`],
    ["#Work%20timeline", `#work-project/${desk}/timeline`],
    ["#Issues", `#work-project/${desk}/list`],
    ["#Work%20queues?project=" + desk, `#work-project/${desk}/queues`],
    ["#Issues?assignee=me", "#Work filters?filter=all"],
  ]) {
    await page.goto(base + "/#Your%20work");
    await expect(page.getByRole("tab", { name: /^Assigned/ })).toBeVisible();
    // The next link needs this visit recorded, which happens after opening.
    const visited = want.startsWith("#work-project/")
      ? page.waitForResponse((r) =>
          r.url().endsWith(`/projects/${want.split("/")[1]}/visit`),
        )
      : null;
    await page.goto(base + "/" + old);
    await expect
      .poll(hash, { message: old })
      .toContain(want.replace("%20", " ").replace("+", " "));
    await expect(page.getByRole("heading").first()).toBeVisible();
    await visited;
  }
  await expect(page.getByLabel("Saved Filter")).toHaveValue("all");
  await expect(page.getByLabel("Assignee")).toHaveValue("me");
  await page.getByLabel("Assignee").selectOption("");
  await expect(
    page.getByRole("link", { name: ops + "-4", exact: true }),
  ).toBeVisible();
  await shot("all-issues");
  await page.goto(base + "/#Your%20work");
  await expect(
    page.getByRole("region", { name: "Recent Projects" }).getByRole("listitem"),
  ).not.toHaveCount(0);
  await shot("your-work");

  // Queues belong to service projects.
  await page.goto(`${base}/#work-project/${desk}/queues`);
  await expect(tab("Queues")).toHaveAttribute("aria-selected", "true");
  await shot("queues");

  // Settings at both levels, each section with its own address.
  await page.goto(`${base}/#work-project/${ops}/settings`);
  const sections = page.getByRole("navigation", { name: "Project Settings" });
  await expect(sections.getByRole("link", { name: "Details" })).toHaveAttribute(
    "aria-current",
    "page",
  );
  await sections.getByRole("link", { name: "People and Access" }).click();
  await expect(page.getByRole("button", { name: "Add Rule" })).toBeVisible();
  assert.equal(hash(), `#work-project/${ops}/settings/access`);
  await shot("project-settings");
  await sections.getByRole("switch", { name: "Advanced" }).check();
  await sections.getByRole("link", { name: "Automation" }).click();
  await expect(
    page.getByRole("heading", { name: "Automation Rules" }),
  ).toBeVisible();
  // Fields side by side start on one line, also with help below one (#57).
  for (const [section, heading] of [
    ["integrations", "Email In"],
    ["integrations", "Webhooks"],
    ["desk", "Service Desk"],
  ]) {
    await page.goto(`${base}/#work-project/${ops}/settings/${section}`);
    await expect(
      page.getByRole("heading", { name: heading }).first(),
    ).toBeVisible();
    const uneven = await page.evaluate(() =>
      [...document.querySelectorAll(".work-form, .work-filters")].flatMap(
        (row) => {
          if (row.querySelector(":scope > button")) return [];
          const fields = [...row.querySelectorAll(":scope > .field")];
          return fields.flatMap((f, i) => {
            const a = f.getBoundingClientRect();
            const b = fields[i - 1]?.getBoundingClientRect();
            const beside = b && a.left >= b.right && a.top < b.bottom;
            return beside && Math.abs(a.top - b.top) > 1
              ? [f.querySelector("label")?.textContent]
              : [];
          });
        },
      ),
    );
    assert.deepEqual(uneven, [], `${heading}: fields that start too low`);
    const tall = await page
      .locator(".work-form > .field > :is(input, select:not([multiple]))")
      .evaluateAll((all) =>
        all.filter((e) => e.offsetHeight > 60).map((e) => e.ariaLabel ?? e.id),
      );
    assert.deepEqual(tall, [], `${heading}: one-line fields that stretch`);
    await shot("settings-" + heading.toLowerCase().replace(" ", "-"));
  }
  await page.goto(base + "/#Work%20automation");
  await expect(
    page.getByRole("heading", { name: "Work Settings", level: 1 }),
  ).toBeVisible();
  await expect(
    page.getByRole("heading", { name: "Automation Rules" }),
  ).toBeVisible();
  await page
    .getByRole("navigation", { name: "Work Settings" })
    .getByRole("link", { name: "Issue Types" })
    .click();
  assert.equal(hash(), "#Work settings?section=types");
  await shot("work-settings");
  await page.goto(base + "/#Work%20teams");
  await expect(
    page.getByRole("heading", { name: "Teams", level: 1 }),
  ).toBeVisible();
  await expect(page.getByRole("heading", { name: "Absences" })).toBeVisible();

  // Create Issue starts in the project that is open.
  await page.goto(`${base}/#work-project/${desk}/list`);
  await expect(tab("List")).toHaveAttribute("aria-selected", "true");
  await page
    .getByRole("banner")
    .getByRole("button", { name: "Create Issue" })
    .click();
  await expect(page.getByRole("dialog").getByLabel(/^Project/)).toHaveValue(
    desk,
  );
  await page.keyboard.press("Escape");

  // Narrow: the tab strip scrolls inside itself, the chosen tab is in view,
  // and settings sections become a list.
  for (const width of [390, 320]) {
    await page.setViewportSize({ width, height: 800 });
    for (const t of [
      "summary",
      "timeline",
      "board",
      "list",
      "reports",
      "settings",
    ]) {
      await page.goto(`${base}/#work-project/${ops}/${t}`);
      const chosen = page.locator(
        '.work-project [role="tab"][aria-selected="true"]',
      );
      await expect(chosen).toHaveText(new RegExp(t, "i"));
      await page.waitForLoadState("networkidle");
      // Alerts above the project may push the strip down the page.
      await page
        .locator('.work-project [role="tablist"]')
        .first()
        .evaluate((e) => e.scrollIntoView({ block: "center" }));
      await expect(chosen).toBeInViewport({ ratio: 0.9 });
      // Clear of the chevrons that cover the strip's ends.
      const clear = await chosen.evaluate((e) => {
        const box = e.getBoundingClientRect();
        return [0.05, 0.95].every((at) =>
          e.contains(
            document.elementFromPoint(
              box.left + box.width * at,
              box.top + box.height / 2,
            ),
          ),
        );
      });
      assert.ok(clear, `the ${t} tab is covered at ${width}px`);
      await noSidewaysScroll(`${t} at ${width}px`);
      if (t === "summary" || t === "board") await shot(`${t}-${width}`);
    }
    await page.goto(`${base}/#work-project/${ops}/settings/components`);
    await expect(page.getByLabel("Section")).toHaveValue("components");
    await page.getByLabel("Section").selectOption("versions");
    await expect(page.getByRole("heading", { name: "Versions" })).toBeVisible();
    await noSidewaysScroll(`project settings at ${width}px`);
  }
  await page.getByRole("button", { name: "Open navigation" }).click();
  await expect(starred).toBeVisible();
  await shot("sidebar-320");
  await starred.click();
  await expect(tab("Summary")).toHaveAttribute("aria-selected", "true");
  await page.setViewportSize(wide);

  // Collapsed, the sidebar keeps the project's icon and names it.
  await page.getByRole("button", { name: "Collapse Sidebar" }).click();
  await expect(starred).toBeVisible();
  await shot("sidebar-collapsed");
  await page.getByRole("button", { name: "Expand Sidebar" }).click();

  // A viewer sees the project without what changes it; an outsider sees no
  // project at all.
  const person = async (username) => {
    const password = crypto.randomBytes(18).toString("base64url");
    const made = await request("/users", "POST", {
      username,
      password,
      role: "viewer",
    });
    const c = await browser.newContext({ viewport: wide });
    await request("/auth/login", "POST", { username, password }, c);
    const p = await c.newPage();
    p.on("pageerror", (e) => errors.push(e.message));
    return { id: made.id, page: p, context: c };
  };
  const viewer = await person("viewer-" + ops.toLowerCase());
  const outsider = await person("outsider-" + ops.toLowerCase());
  const rules = await request(`/work/projects/${ops}/rules`);
  await request(`/work/projects/${ops}/rules`, "PUT", {
    fingerprint: rules.fingerprint,
    rules: [
      {
        principalKind: "user",
        principalId: viewer.id,
        permissions: ["browse"],
      },
    ],
  });
  await viewer.page.goto(`${base}/#work-project/${ops}/settings`);
  const links = viewer.page
    .getByRole("navigation", { name: "Project Settings" })
    .getByRole("link");
  await expect(links).toHaveText([
    "Issue Templates",
    "Components",
    "Versions",
    "Workflows",
    "Boards",
    "Notifications",
  ]);
  await expect(
    viewer.page.getByRole("button", { name: "Add Component" }),
  ).toHaveCount(0);
  await expect(
    viewer.page.getByRole("button", { name: "Create Issue" }),
  ).toHaveCount(0);
  await viewer.page.goto(`${base}/#work-project/${ops}/board`);
  await viewer.page.getByRole("button", { name: `Move To: ${ops}-1` }).click();
  await viewer.page
    .getByRole("menuitem", { name: "Move to In Progress" })
    .click();
  await expect(viewer.page.getByRole("alert")).toContainText(
    "may not change the status",
  );
  await outsider.page.goto(`${base}/#work-project/${ops}/board`);
  await expect(
    outsider.page.getByRole("heading", { name: "Project Not Found" }),
  ).toBeVisible();
  await outsider.page.goto(base + "/#Work%20boards");
  await expect(
    outsider.page.getByRole("heading", { name: "Projects", level: 1 }),
  ).toBeVisible();
  assert.equal(project.key, ops);
  assert.deepEqual(errors, []);
  console.log("work layout: ok");
} catch (e) {
  if (shots) await page.screenshot({ path: path.join(shots, "failed.png") });
  throw e;
} finally {
  await browser.close();
}
