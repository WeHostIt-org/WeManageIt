import { chromium, expect as baseExpect } from "@playwright/test";
import assert from "node:assert/strict";
import crypto from "node:crypto";
import fs from "node:fs";
import path from "node:path";

// Work's settings, planning and service desk screens open without an error
// and do not scroll sideways, wide and at 320px. Runs after work-layout.mjs
// on the same disposable workspace: set WMI_BASE_URL and
// WMI_TEST_PASSWORD_FILE; WMI_BROWSER_EXECUTABLE picks the browser and
// WMI_SHOTS names a folder for screenshots, light and dark.
const expect = baseExpect.configure({ timeout: 20000 });
const base = process.env.WMI_BASE_URL;
const passwordFile = process.env.WMI_TEST_PASSWORD_FILE;
if (!base || !passwordFile || !fs.existsSync(passwordFile))
  throw new Error(
    "Run work-layout.mjs first, with WMI_BASE_URL and WMI_TEST_PASSWORD_FILE",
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
  for (const colorScheme of ["light", "dark"]) {
    await page.emulateMedia({ colorScheme });
    await page.waitForTimeout(350);
    await page.screenshot({
      path: path.join(shots, `${name}-${colorScheme}.png`),
    });
  }
  await page.emulateMedia({ colorScheme: "light" });
}
const letters = () =>
  Array.from(crypto.randomBytes(3), (b) =>
    String.fromCharCode(65 + (b % 26)),
  ).join("");
const day = (n) =>
  new Date(Date.now() + n * 86400000).toISOString().slice(0, 10);

try {
  await request("/auth/login", "POST", {
    username: "work-admin",
    password: fs.readFileSync(passwordFile, "utf8").trim(),
  });
  const me = await request("/me");
  const soft = "SW" + letters();
  const desk = "SD" + letters();
  await request("/work/projects", "POST", {
    key: soft,
    name: "Storefront " + soft,
    template: "software",
  });
  await request("/work/projects", "POST", {
    key: desk,
    name: "Support " + desk,
    template: "servicedesk",
  });
  const types = await request("/work/issue-types");
  const typeId = (n) => types.find((t) => t.name === n).id;
  const version = await request(`/work/projects/${soft}/versions`, "POST", {
    name: "2.0",
    releaseDate: day(21),
  });
  const issue = (summary, more = {}) =>
    request("/work/issues", "POST", {
      projectId: soft,
      typeId: typeId("Task"),
      summary,
      ...more,
    });
  const epic = await issue("Faster checkout", { typeId: typeId("Epic") });
  const first = await issue("Cache the price list", {
    parentId: epic.key,
    priority: "high",
    assigneeId: me.id,
    originalEstimate: 960,
    dueDate: day(3),
    fixVersionIds: [version.id],
  });
  const second = await issue("Load test www.example.com", {
    parentId: epic.key,
    originalEstimate: 480,
    dueDate: day(6),
    fixVersionIds: [version.id],
  });
  // Work starts once it exists.
  for (const [i, n] of [
    [first, 1],
    [second, 4],
  ])
    await request("/work/issues/" + i.key, "PUT", {
      revision: i.revision,
      startDate: day(n),
    });
  const blocks = (await request("/work/link-types")).find(
    (l) => l.outward.toLowerCase() === "blocks",
  );
  await request(`/work/issues/${first.key}/links`, "POST", {
    typeId: blocks.id,
    issueId: second.key,
    direction: "outward",
  });

  const project = (key, tab) => `#work-project/${key}/${tab}`;
  const work = (section) => `#Work%20settings?section=${section}`;
  const screens = [
    ["issue", "#work/" + first.key],
    ["software-list", project(soft, "list")],
    ["software-backlog", project(soft, "backlog")],
    ["software-timeline", project(soft, "timeline")],
    ["software-reports", project(soft, "reports")],
    ["project-details", project(soft, "settings/details")],
    ["project-access", project(soft, "settings/access")],
    ["security-levels", project(soft, "settings/security")],
    ["issue-templates", project(soft, "settings/templates")],
    ["components", project(soft, "settings/components")],
    ["versions", project(soft, "settings/versions")],
    ["project-notifications", project(soft, "settings/notifications")],
    ["project-integrations", project(soft, "settings/integrations")],
    ["service-desk", project(desk, "settings/desk")],
    ["desk-queues", project(desk, "queues")],
    ["work-settings", work("general")],
    ["work-field-screens", work("screens")],
    ["priorities-and-resolutions", work("choices")],
    ["workflows", work("workflows")],
    ["shared-schemes", work("schemes")],
    ["imports", work("imports")],
    ["filters", "#Work%20filters?filter=all"],
    ["plans", "#Work%20plans"],
    ["work-dashboards", "#Work%20dashboards"],
  ];
  for (const width of [wide.width, 320]) {
    await page.setViewportSize({ width, height: wide.height });
    for (const [name, at] of screens) {
      await page.goto(base + "/#Your%20work");
      await page.goto(base + "/" + at);
      await expect(
        page.locator("main").getByRole("heading").first(),
        name,
      ).toBeVisible();
      await page.waitForLoadState("networkidle");
      await expect(page.locator('main [aria-busy="true"]'), name).toHaveCount(
        0,
      );
      await expect(
        page.getByRole("heading", { name: /Not Found|Went Wrong/i }),
        name,
      ).toHaveCount(0);
      if (name === "software-timeline") {
        await page.getByLabel(/^Level/).selectOption("-1");
        await expect(
          page.getByRole("button", { name: new RegExp("^" + second.key) }),
        ).toBeVisible();
      }
      if (name === "project-access") {
        await page
          .getByLabel("Person", { exact: true })
          .last()
          .selectOption(me.id);
        await page.getByRole("button", { name: "Preview Rights" }).click();
        await expect(
          page.getByRole("region", { name: /^Rights of/ }),
        ).toContainText(/holds? every right/);
      }
      const by = await page.evaluate(
        () => document.documentElement.scrollWidth - window.innerWidth,
      );
      assert.ok(by <= 1, `${name} at ${width}px scrolls sideways by ${by}px`);
      await shot(width === 320 ? name + "-320" : name);
    }
  }
  assert.deepEqual(errors, []);
  console.log("work screens: ok");
} catch (e) {
  if (shots) await page.screenshot({ path: path.join(shots, "failed.png") });
  throw e;
} finally {
  await browser.close();
}
