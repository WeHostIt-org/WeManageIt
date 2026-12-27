import { chromium, expect as baseExpect } from "@playwright/test";
import assert from "node:assert/strict";
import crypto from "node:crypto";
import fs from "node:fs";
import path from "node:path";

// The Development tab: a project connected to a Git source of Delivery
// Metrics lists the merge requests, builds and deployments that name its
// issues. Runs after work-layout.mjs on the same disposable workspace,
// against the built web app: set WMI_BASE_URL and WMI_TEST_PASSWORD_FILE;
// WMI_BROWSER_EXECUTABLE picks the browser and WMI_SHOTS names a folder for
// screenshots.
const expect = baseExpect.configure({ timeout: 20000 });
const base = process.env.WMI_BASE_URL;
const passwordFile = process.env.WMI_TEST_PASSWORD_FILE;
if (!base || !passwordFile || !fs.existsSync(passwordFile))
  throw new Error(
    "Run work-layout.mjs first, with WMI_BASE_URL and WMI_TEST_PASSWORD_FILE",
  );
const shots = process.env.WMI_SHOTS;
if (shots) fs.mkdirSync(shots, { recursive: true });
const shot = (name) =>
  shots && page.screenshot({ path: path.join(shots, name + ".png") });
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
let source;
try {
  await request("/auth/login", "POST", {
    username: "work-admin",
    password: fs.readFileSync(passwordFile, "utf8").trim(),
  });
  const id = Array.from(crypto.randomBytes(3), (b) =>
    String.fromCharCode(65 + (b % 26)),
  ).join("");
  const key = "DV" + id;
  const project = await request("/work/projects", "POST", {
    key,
    name: "Code " + key,
    template: "kanban",
  });
  const typeId = (await request("/work/issue-types")).find(
    (t) => t.name === "Task",
  ).id;
  const issue = await request("/work/issues", "POST", {
    projectId: project.id,
    typeId,
    summary: "Speed up the search",
  });
  source = await request("/delivery-metrics/sources", "POST", {
    name: "GitLab " + key,
    kind: "gitlab",
    enabled: true,
  });
  const deliver = async (event, body) => {
    const r = await context.request.fetch(base + source.path, {
      method: "POST",
      data: body,
      headers: {
        "X-Gitlab-Token": source.secret,
        "X-Gitlab-Event": event,
        "X-Gitlab-Event-UUID": crypto.randomUUID(),
      },
    });
    assert.ok(r.ok(), `${event}: ${r.status()} ${await r.text()}`);
  };

  // Nothing is connected yet; the way there is on the page.
  await page.goto(base + `/#work-project/${key}/development`);
  await expect(page.getByText("No Git Connection")).toBeVisible();
  await page.getByRole("link", { name: "Connect Git" }).click();
  await expect(page).toHaveURL(new RegExp(key + "/settings/integrations"));
  await page
    .getByLabel("Kind", { exact: true })
    .selectOption({ label: "GitLab " + key });
  await expect(page.getByLabel("Name", { exact: true })).toHaveValue(
    "GitLab " + key,
  );
  await page.getByRole("button", { name: "Add Webhook" }).click();
  const row = page.getByRole("row").filter({ hasText: "GitLab " + key });
  await expect(row).toContainText("Delivery Metrics: GitLab " + key);
  await expect(row.getByRole("button", { name: "New Secret" })).toHaveCount(0);
  await expect(page.getByRole("dialog")).toHaveCount(0);

  // What the Git server sends.
  const git = "https://git.example.com/shop/app";
  await deliver("Merge Request Hook", {
    object_kind: "merge_request",
    object_attributes: {
      iid: 7,
      title: `${issue.key} Index the titles`,
      action: "open",
      source_branch: "index",
      url: git + "/-/merge_requests/7",
    },
  });
  await deliver("Pipeline Hook", {
    object_kind: "pipeline",
    object_attributes: { id: 41, ref: issue.key + "-index", status: "failed" },
    project: { web_url: git },
    commit: { message: "Index" },
  });
  await deliver("Deployment Hook", {
    object_kind: "deployment",
    deployment_id: 9,
    status: "success",
    status_changed_at: new Date().toISOString(),
    environment: "production",
    ref: "main",
    commit_title: "Ship " + issue.key,
    commit_url: git + "/-/commit/0123456789abcdef0123456789abcdef01234567",
    deployable_url: git + "/-/jobs/1",
    project: { path_with_namespace: "shop/app" },
  });

  await page.goto(base + `/#work-project/${key}/development`);
  await page.reload();
  const table = page.getByRole("table");
  await expect(table).toContainText("!7 " + issue.key);
  await expect(table).toContainText("Open");
  await expect(
    table.getByRole("link", { name: issue.key, exact: true }),
  ).toBeVisible();
  await expect(page.getByLabel("Environments")).toContainText("production");
  await shot("work-development");
  await page.getByLabel("Show", { exact: true }).selectOption("pipeline");
  await expect(page).toHaveURL(/kind=pipeline/);
  await expect(table).toContainText("Failed");
  await page.getByLabel("State", { exact: true }).selectOption("succeeded");
  await expect(page.getByText("No Builds")).toBeVisible();
  await page.getByLabel("Show", { exact: true }).selectOption("deployment");
  await expect(table).toContainText("production");
  await page.getByRole("searchbox", { name: "Search" }).last().fill("nothing");
  await expect(page.getByText("No Deployments")).toBeVisible();
  await page.getByRole("searchbox", { name: "Search" }).last().fill(issue.key);
  await expect(table).toContainText("Succeeded");

  // The issue opens beside the list.
  await table.getByRole("link", { name: issue.key, exact: true }).click();
  await expect(
    page.getByRole("complementary", { name: "Issue " + issue.key }),
  ).toContainText("Speed up the search");
  await page.keyboard.press("Escape");

  // On a phone nothing is wider than the page.
  await page.setViewportSize({ width: 390, height: 844 });
  await expect(table).toBeVisible();
  assert.ok(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= innerWidth,
    ),
    "the page scrolls sideways on a phone",
  );
  await shot("work-development-phone");
  assert.deepEqual(errors, []);
  console.log("work development: passed");
} catch (e) {
  await shot("work-development-failed");
  throw e;
} finally {
  if (source)
    await request(
      `/delivery-metrics/sources/${source.id}?deployments=remove`,
      "DELETE",
    ).catch(() => {});
  await browser.close();
}
