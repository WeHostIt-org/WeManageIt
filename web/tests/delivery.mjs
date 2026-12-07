import { chromium, expect } from "@playwright/test";
import { spawn } from "node:child_process";
import assert from "node:assert/strict";
import { fieldLabel } from "./support.mjs";

// Triggers, workers, service logs, run history, versions, delivery
// settings and promotion against the real server with Deno (set DENO_BIN
// for the server): an Event Grid trigger started from the page runs on a
// delivery, a worker group gets a token, executions are searched, inspected,
// resolved and shared by public link, versions are compared and redeployed,
// a development workspace is paired with a protected production one, a
// test is associated, and a reviewed promotion applies; then the phone
// layout.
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
async function shot(name) {
  const dir = process.env.WMI_SCREENSHOT_DIR;
  if (dir)
    await page.screenshot({
      path: `${dir}/delivery-${name}.png`,
      fullPage: true,
    });
}
async function call(method, path, data) {
  const res = await page.request.fetch(base + path, { method, headers, data });
  assert.ok(res.ok(), method + " " + path + ": " + (await res.text()));
  return res.json();
}
const nav = (name) =>
  page
    .getByRole("navigation", { name: "Main navigation", exact: true })
    .getByRole("button", { name, exact: true })
    .click();
async function area(name) {
  await page.getByRole("button", { name: /Workspace area:/ }).click();
  await page
    .getByRole("navigation", { name: "Workspace areas" })
    .getByRole("button", { name: new RegExp("^" + name) })
    .click();
}
try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel(fieldLabel("Username")).fill("delivery-admin");
  await page
    .getByLabel(fieldLabel("Password"))
    .fill("browser-delivery-password-2026");
  await page.getByRole("button", { name: "Create workspace" }).first().click();
  await page
    .getByRole("heading", { name: "Operations Overview", exact: true })
    .waitFor();
  const prod = await call("POST", "/api/workspaces", { name: "Production" });
  // The app read its workspaces at sign-in, before this one existed.
  await page.reload();
  const dev = "00000000-0000-4000-8000-000000000001";
  const greet = await call("POST", "/api/actions", {
    name: "greet",
    script:
      'export function main(name: string = "you") {\n  console.log("saying hello to " + name);\n  return { greeting: `Hello ${name}` };\n}\n',
    message: "First greeting",
  });
  const fail = await call("POST", "/api/actions", {
    name: "fail",
    script: "export function main() { throw new Error('boom'); }\n",
  });

  // --- Triggers: an Event Grid trigger made in the page starts runs ---
  await area("Automation");
  await nav("Triggers");
  await expect(page.getByText("No triggers in this workspace")).toBeVisible();
  await page.getByRole("button", { name: "New trigger" }).first().click();
  const dialog = page.locator("dialog", { hasText: "New trigger" });
  await dialog.getByLabel("Name").fill("grid");
  await dialog.getByLabel("Source").selectOption({ label: "Azure Event Grid" });
  await dialog.getByLabel("Runs").selectOption({ label: "greet" });
  await dialog.getByLabel("Pass the event as").fill("");
  await dialog.getByRole("button", { name: "Save trigger" }).click();
  const endpoint = await page.getByLabel("Endpoint").inputValue();
  assert.match(endpoint, /\/hooks\/triggers\/.+\?token=/);
  await shot("trigger");
  await page
    .locator("dialog", { hasText: "Edit grid" })
    .getByRole("button", { name: "Close", exact: true })
    .click();
  const hook = new URL(endpoint);
  let res = await page.request.post(base + hook.pathname + hook.search, {
    data: [{ id: "e1", eventType: "Ping", name: "Grid" }],
  });
  assert.equal(res.status(), 200);
  await expect(page.locator("tr", { hasText: "grid" })).toContainText("1", {
    timeout: 15000,
  });

  // --- Executions: search, details, resolve and a public link ---
  await call("POST", `/api/actions/${fail.id}/run`, {
    version: 1,
    arguments: {},
  });
  await nav("Executions");
  const filter = page.getByLabel("Filter executions");
  await filter.fill("hello to Grid");
  await filter.press("Enter");
  const row = page.locator("tr", { hasText: "Action: greet" });
  await expect(row).toHaveCount(1, { timeout: 30000 });
  await expect(row).toContainText("Succeeded", { timeout: 30000 });
  await row.getByRole("button", { name: "Action: greet", exact: true }).click();
  const job = page.locator('[aria-label="Run"]');
  await job.getByRole("tab", { name: "Inputs & result" }).click();
  await expect(job.getByLabel(fieldLabel("Inputs"))).toContainText(
    '"name": "Grid"',
  );
  await expect(job.getByLabel(fieldLabel("Result"))).toContainText(
    "Hello Grid",
  );
  await job.getByRole("tab", { name: "Details" }).click();
  await expect(job).toContainText("Peak memory");
  await job.getByRole("button", { name: "Share a public link" }).click();
  const link = await job.getByLabel("Public link").inputValue();
  await job.getByRole("button", { name: "Close run" }).click();
  const viewer = await browser.newPage();
  await viewer.goto(link);
  await expect(
    viewer.getByRole("heading", { name: "Action: greet" }),
  ).toBeVisible();
  await expect(viewer.getByLabel("Result")).toContainText("Hello Grid");
  await viewer.close();
  await page.getByRole("button", { name: "Clear filters" }).first().click();
  await page.getByRole("button", { name: "Failed", exact: true }).click();
  const failed = page.locator("tr", { hasText: "Action: fail" });
  await expect(failed).toBeVisible({ timeout: 30000 });
  await failed
    .getByRole("button", { name: "Action: fail", exact: true })
    .click();
  await job.getByRole("tab", { name: "Details" }).click();
  await job.getByLabel("Resolution note").fill("Known issue, fixed upstream");
  await job.getByRole("button", { name: "Mark resolved" }).click();
  await expect(job).toContainText("Resolved by delivery-admin");
  await job.getByRole("button", { name: "Close run" }).click();
  await page.getByRole("button", { name: "Unresolved", exact: true }).click();
  await expect(page.locator("tr", { hasText: "Action: fail" })).toHaveCount(0);
  await shot("executions");

  // --- Workers: a group and its token ---
  await nav("Workers");
  await page.getByRole("button", { name: "New worker group" }).first().click();
  const wg = page.locator("dialog", { hasText: "New worker group" });
  await wg.getByLabel("Name").fill("gpu");
  await wg.getByLabel("Tags").fill("gpu, cuda");
  await wg.getByRole("button", { name: "Save worker group" }).click();
  await expect(
    page.getByRole("region", { name: "Worker group gpu" }),
  ).toContainText("tags cuda, gpu");
  await page.getByRole("button", { name: "Issue token" }).click();
  await expect(
    page.locator("dialog", { hasText: "Token for gpu" }),
  ).toContainText("wmi-worker --url");
  await page.getByRole("button", { name: "Close dialog" }).click();

  // --- Versions: compare and redeploy ---
  const action = await call("GET", "/api/actions/" + greet.id);
  await call("PUT", "/api/actions/" + greet.id, {
    name: "greet",
    script: action.script.replace("Hello", "Hi"),
    version: action.version,
    message: "Shorter",
  });
  await nav("Versions");
  const v2 = page.locator("tr", { hasText: "Shorter" });
  await v2.getByRole("button", { name: "Compare or redeploy" }).click();
  const diff = page.getByLabel("Differences");
  await expect(diff.locator(".diff-remove")).toContainText("Hello");
  await expect(diff.locator(".diff-add")).toContainText("Hi");
  await page
    .locator("dialog")
    .getByRole("button", { name: "Close dialog" })
    .click();
  await page
    .locator("tr", { hasText: "First greeting" })
    .getByRole("button", { name: "Compare or redeploy" })
    .click();
  await page.getByRole("button", { name: "Redeploy version 1" }).click();
  await expect(page.getByText("Redeployed greet version 1.")).toBeVisible();
  await expect(
    page.locator("tr", { hasText: "Redeploy version 1" }),
  ).toBeVisible();
  await shot("versions");

  // --- Delivery settings: pairing, protection and a test ---
  await nav("Delivery Settings");
  await page.getByLabel("Promotes to").selectOption({ label: "Production" });
  await page.getByLabel("Path prefix").fill("dev");
  await page.getByRole("button", { name: "Save delivery settings" }).click();
  await expect(page.getByText("Delivery settings saved.")).toBeVisible();
  const tester = await call("POST", "/api/actions", {
    name: "greet-test",
    script:
      "export function main(kind: string, name: string) { return kind + '/' + name + ' ok'; }\n",
  });
  await page.reload();
  await page.getByLabel("Tested item").fill("greet");
  await page.getByLabel("Tested kind").selectOption({ label: "Action" });
  await page.getByLabel("Test Action").selectOption({ label: "greet-test" });
  await page.getByRole("button", { name: "Add test" }).first().click();
  await expect(page.getByRole("region", { name: "CI tests" })).toContainText(
    "greet-test",
  );
  void tester;
  let rules = await call("GET", `/api/workspaces/${prod.id}/delivery`);
  await call("PUT", `/api/workspaces/${prod.id}/delivery`, {
    ...rules,
    protected: true,
    requireApprovals: 0,
    promotesFrom: undefined,
    workspaceId: undefined,
    git: {
      repositoryId: null,
      path: "",
      push: false,
      pull: false,
      prune: false,
      intervalSeconds: 60,
    },
  });
  res = await page.request.post(base + "/api/actions", {
    headers,
    data: {
      workspaceId: prod.id,
      name: "direct",
      script: "export function main() {}\n",
    },
  });
  assert.equal(res.status(), 403);

  // --- Promotion ---
  await nav("Changes & Promotion");
  // The header button; an empty list offers a second one.
  await page.getByRole("button", { name: "Promote changes" }).first().click();
  const promote = page.locator("dialog", { hasText: "Promote changes" });
  await expect(promote.getByLabel("To")).toHaveValue(prod.id);
  await expect(promote).toContainText("Items That Differ");
  await promote.getByLabel("Message").fill("First release");
  await promote.getByRole("button", { name: "Request promotion" }).click();
  const review = page.locator("dialog", { hasText: "Default → Production" });
  await expect(review).toContainText("create");
  await shot("promotion");
  await review.getByRole("button", { name: "Apply to Production" }).click();
  await expect(review.getByText("Applied", { exact: true })).toBeVisible();
  const prodActions = await call("GET", "/api/actions?workspace=" + prod.id);
  assert.ok(
    prodActions.some((a) => a.name === "greet"),
    "greet reached production",
  );
  await review.getByRole("button", { name: "Close dialog" }).click();
  await page
    .getByLabel("Automation workspace")
    .selectOption({ label: "Production" });
  await expect(page.getByText("this workspace is protected")).toBeVisible();

  // --- Service logs ---
  await area("Overview");
  await nav("Service Logs");
  await page.getByLabel("Search logs").fill("listening");
  await page.getByRole("button", { name: "Apply" }).click();
  await expect(page.locator(".log-table")).toContainText("core");

  // --- Phone layout ---
  await area("Automation");
  await nav("Changes & Promotion");
  await page.setViewportSize({ width: 390, height: 844 });
  await page.reload();
  await expect(
    page.getByRole("heading", { name: "Changes & promotion" }),
  ).toBeVisible();
  await shot("phone");
  assert.ok(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= window.innerWidth + 1,
    ),
    "Promotions overflow on mobile: " +
      (await page.evaluate(() =>
        [...document.querySelectorAll("main *")]
          .filter(
            (e) => e.getBoundingClientRect().right > window.innerWidth + 1,
          )
          .slice(0, 6)
          .map(
            (e) =>
              `${e.tagName}.${e.className} ${Math.round(e.getBoundingClientRect().right)}`,
          )
          .join(", "),
      )),
  );
  assert.deepEqual(errors, []);
  console.log(
    "Delivery browser checks passed: an Event Grid trigger made in the page ran on delivery, execution search, inputs and result, resolution and a public link, a worker group token, version diff and redeploy, pairing, protection and a test, a promotion applied, service log search, mobile layout.",
  );
} finally {
  await browser.close();
  server?.kill();
}
