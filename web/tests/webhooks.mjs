import { chromium, expect } from "@playwright/test";
import { spawn } from "node:child_process";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import {
  fieldLabel,
  openPage,
  startGitServer,
  createWorkspace,
} from "./support.mjs";

// Use a fresh dedicated database/workspace. Optional executable mode starts the server itself.
// Core checks each pushed commit against the repository, so the test serves
// one over HTTPS: set WMI_FIXTURE_CERT and WMI_FIXTURE_KEY (127.0.0.1), and
// have git on PATH.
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
    server.on("error", (error) => {
      clearTimeout(timeout);
      reject(error);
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
if (!process.env.WMI_FIXTURE_CERT || !process.env.WMI_FIXTURE_KEY)
  throw new Error("Set WMI_FIXTURE_CERT and WMI_FIXTURE_KEY");
const certificate = fs.readFileSync(process.env.WMI_FIXTURE_CERT, "utf8");
const repository = await startGitServer({
  certificate,
  key: fs.readFileSync(process.env.WMI_FIXTURE_KEY, "utf8"),
  commits: 2,
});
const [firstCommit, nextCommit] = repository.commits;
const browser = await chromium.launch({
  headless: true,
  ...(process.env.WMI_BROWSER_EXECUTABLE
    ? { executablePath: process.env.WMI_BROWSER_EXECUTABLE }
    : {}),
});
const context = await browser.newContext({
  viewport: { width: 1440, height: 1100 },
});
const page = await context.newPage();
const errors = [];
page.on("pageerror", (e) => errors.push(e.message));
async function api(route, method = "GET", data) {
  const r = await context.request.fetch(base + "/api" + route, {
    method,
    data,
    headers: { "X-WMI-Request": "1" },
  });
  assert.ok(r.ok(), `${method} ${route}: ${r.status()} ${await r.text()}`);
  return r.json();
}
const navigation = () =>
  page.getByRole("navigation", { name: "Main navigation", exact: true });
try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel(fieldLabel("Username")).fill("webhook-browser-admin");
  await page
    .getByLabel(fieldLabel("Password"))
    .fill("browser-webhook-password-2026");
  await createWorkspace(page);
  await api("/jobs/settings", "PUT", {
    concurrency: 2,
    timeoutMinutes: 5,
    paused: true,
  });
  const account = await api("/git/accounts", "POST", {
    name: "fixture",
    address: repository.address,
    username: "reader",
    token: "private-token",
    ca: certificate,
  });
  await api("/git/repositories", "POST", {
    name: "Production services",
    url: repository.url,
    provider: "github",
    accountId: account.id,
    branch: "main",
  });
  await openPage(page, "Git Webhooks");
  await expect(
    page.getByText("Connect a Push to an Action", { exact: true }),
  ).toBeVisible();
  await page
    .getByRole("button", { name: "New Webhook", exact: true })
    .first()
    .click();
  await page
    .getByLabel(fieldLabel("Name"))
    .fill("Production repository refresh");
  await page.getByRole("button", { name: "Save Webhook", exact: true }).click();
  await expect(page.getByText("Needs secret", { exact: true })).toBeVisible();
  await page.getByRole("button", { name: "Set Up", exact: true }).click();
  await page
    .getByRole("button", { name: "Generate Secret", exact: true })
    .click();
  const secret = await page.getByLabel(fieldLabel("Secret")).inputValue();
  const url = await page.getByLabel(fieldLabel("Webhook URL")).inputValue();
  assert.equal(secret.length, 64);
  assert.ok(url.startsWith(base + "/hooks/automation/"));
  await page.getByRole("button", { name: "Done", exact: true }).click();
  assert.ok(!(await page.content()).includes(secret));
  const triggers = await api("/webhooks");
  assert.equal(triggers.length, 1);
  assert.ok(!JSON.stringify(triggers).includes(secret));
  const crypto = await import("node:crypto");
  async function push(commit, branch, id) {
    const body = JSON.stringify({
      ref: "refs/heads/" + branch,
      after: commit,
      repository: { clone_url: repository.url },
    });
    return context.request.post(url, {
      data: body,
      headers: {
        "Content-Type": "application/json",
        "X-Github-Event": "push",
        "X-Github-Delivery": id,
        "X-Hub-Signature-256":
          "sha256=" +
          crypto.createHmac("sha256", secret).update(body).digest("hex"),
      },
    });
  }
  const accepted = await push(firstCommit, "main", "browser-first");
  assert.equal(accepted.status(), 202, await accepted.text());
  const job = await accepted.json();
  assert.ok(job.id, JSON.stringify(job));
  const duplicate = await push(firstCommit, "main", "browser-duplicate");
  assert.equal(duplicate.status(), 200, await duplicate.text());
  assert.equal(
    (await push("b".repeat(40), "other", "browser-other")).status(),
    202,
  );
  assert.equal((await push(nextCommit, "main", "browser-busy")).status(), 409);
  await page.getByRole("button", { name: "Deliveries", exact: true }).click();
  await expect(
    page.getByText("accepted · pending", { exact: true }),
  ).toBeVisible();
  await expect(page.getByText("blocked", { exact: true })).toBeVisible();
  await expect(page.getByText("ignored", { exact: true })).toBeVisible();
  await page
    .getByRole("button", { name: "View Execution", exact: true })
    .click();
  await expect(
    page.getByText("git.sync · Started by webhook-browser-admin", {
      exact: true,
    }),
  ).toBeVisible();
  await page.getByRole("button", { name: "Close dialog", exact: true }).click();
  await page.getByRole("button", { name: "Close dialog", exact: true }).click();
  await api("/jobs/" + job.id + "/cancel", "POST");
  assert.equal((await push(nextCommit, "main", "browser-busy")).status(), 202);
  await page.getByRole("button", { name: "Edit", exact: true }).click();
  await page.getByLabel(fieldLabel("Enabled")).uncheck();
  await page.getByRole("button", { name: "Save Webhook", exact: true }).click();
  await expect(page.getByText("Disabled", { exact: true })).toBeVisible();
  assert.equal((await push("d".repeat(40), "main", "disabled")).status(), 404);
  await page.getByRole("button", { name: "Edit", exact: true }).click();
  await page.getByLabel(fieldLabel("Enabled")).check();
  await page.getByRole("button", { name: "Save Webhook", exact: true }).click();
  await expect(page.getByText("Enabled", { exact: true })).toBeVisible();
  if (process.env.WMI_SCREENSHOT_DIR)
    await page.screenshot({
      path: path.join(process.env.WMI_SCREENSHOT_DIR, "webhooks-desktop.png"),
      fullPage: true,
    });
  await page.setViewportSize({ width: 390, height: 844 });
  await page
    .getByRole("button", { name: "Open navigation", exact: true })
    .click();
  await page
    .getByRole("button", { name: "Close navigation", exact: true })
    .click();
  await page.waitForFunction(
    () => document.querySelector(".sidebar").getBoundingClientRect().right <= 1,
  );
  assert.ok(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= innerWidth + 1,
    ),
  );
  if (process.env.WMI_SCREENSHOT_DIR)
    await page.screenshot({
      path: path.join(process.env.WMI_SCREENSHOT_DIR, "webhooks-mobile.png"),
      fullPage: true,
    });
  await page.getByRole("button", { name: "Edit", exact: true }).click();
  assert.ok(
    await page.evaluate(() => {
      const d = document.querySelector("dialog");
      return d.scrollWidth <= d.clientWidth + 1;
    }),
  );
  await page.getByRole("button", { name: "Cancel", exact: true }).click();
  await page.getByRole("button", { name: "Delete", exact: true }).click();
  await page
    .getByRole("button", { name: "Delete Webhook", exact: true })
    .click();
  await expect(
    page.getByText("Connect a Push to an Action", { exact: true }),
  ).toBeVisible();
  assert.equal((await api("/webhooks")).length, 0);
  // Exercise the real server's action adapters without running workloads.
  const env = await api("/environments", "POST", {
    name: "webhook-target",
    endpoint: "unix:///var/run/docker.sock",
    tags: [],
  });
  const repo = (await api("/git/repositories"))[0];
  await api("/git/repositories/" + repo.id, "PUT", {
    ...repo,
    environmentId: env.id,
    project: "webhook-stack",
    composePath: "compose.yaml",
  });
  const stack = await api("/stacks", "POST", {
    name: "webhook-stack",
    environmentId: env.id,
    definition: "services: {}",
    configuration: { source: "editor" },
  });
  const procedure = await api("/procedures", "POST", {
    name: "Push workflow",
    description: "Git fetch",
    webhook: false,
    stages: [
      {
        name: "Fetch",
        steps: [{ action: "git.sync", targets: [repo.id], tags: [] }],
      },
    ],
  });
  const sync = await api("/gitops/syncs", "POST", {
    name: "Push plan",
    repositoryId: repo.id,
    path: ".",
  });
  const action = await api("/actions", "POST", {
    name: "On push",
    runtime: "deno",
    script:
      "export async function main(commit: string, branch: string) { return commit; }",
  });
  for (const [kindOf, targetId, kind] of [
    ["git.deploy", "", "git.deploy"],
    ["stack.refresh", stack.id, "git.refresh"],
    ["procedure.run", procedure.id, "procedure.run"],
    ["gitops.refresh", sync.id, "gitops.plan"],
    ["action.run", action.id, "action.run"],
  ]) {
    const t = await api("/webhooks", "POST", {
      name: kindOf,
      repositoryId: repo.id,
      action: kindOf,
      targetId,
      enabled: true,
    });
    const s = await api("/webhooks/" + t.id + "/secret", "POST", {
      version: t.version,
    });
    const body = JSON.stringify({
      ref: "refs/heads/main",
      after: nextCommit,
      repository: { clone_url: repo.url },
    });
    const r = await context.request.post(base + s.path, {
      data: body,
      headers: {
        "Content-Type": "application/json",
        "X-Github-Event": "push",
        "X-Github-Delivery": kindOf,
        "X-Hub-Signature-256":
          "sha256=" +
          crypto.createHmac("sha256", s.secret).update(body).digest("hex"),
      },
    });
    assert.equal(r.status(), 202, await r.text());
    const j = await r.json();
    assert.equal(j.kind, kind);
    await api("/jobs/" + j.id + "/cancel", "POST");
  }
  assert.deepEqual(errors, []);
  console.log(
    "Webhook browser smoke passed: configuration, one-time secret, signed delivery, replay, busy retry, ignored branch, history, execution, disable, delete, desktop/mobile.",
  );
} finally {
  await browser.close();
  repository.close();
  server?.kill();
}
