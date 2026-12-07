import { chromium, expect } from "@playwright/test";
import { spawn } from "node:child_process";
import assert from "node:assert/strict";
import { fieldLabel } from "./support.mjs";

// Full-code apps against the real server with Deno (set DENO_BIN for the
// server): a React app created from its template and edited in the
// browser with the wmi module's types, a preview, a deploy that installs
// React from npm, the app used by a workspace member in its sandbox with a
// typed backend call, sign-in for visitors, the builds and the phone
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
async function shot(p, name) {
  const dir = process.env.WMI_SCREENSHOT_DIR;
  if (dir)
    await p.screenshot({ path: `${dir}/apps-${name}.png`, fullPage: true });
}
async function call(p, path, data, method = "POST") {
  const res = await p.request.fetch(base + path, { method, headers, data });
  assert.ok(res.ok(), path + ": " + (await res.text()));
  return res.json();
}
try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel(fieldLabel("Username")).fill("apps-admin");
  await page
    .getByLabel(fieldLabel("Password"))
    .fill("browser-apps-password-2026");
  await page.getByRole("button", { name: "Create workspace" }).first().click();
  await page
    .getByRole("heading", { name: "Operations Overview", exact: true })
    .waitFor();
  const workspace = (await call(page, "/api/workspaces", null, "GET"))[0].id;
  await call(page, "/api/users", {
    username: "app-member",
    password: "app-member-password-2026",
    role: "operator",
  });
  await call(page, `/api/workspaces/${workspace}/invitations`, {
    username: "app-member",
    role: "viewer",
  });

  await page.getByRole("button", { name: /Workspace area:/ }).click();
  await page
    .getByRole("navigation", { name: "Workspace areas" })
    .getByRole("button", { name: /^Automation/ })
    .click();
  await page
    .getByRole("navigation", { name: "Main navigation", exact: true })
    .getByRole("button", { name: "Apps", exact: true })
    .click();
  await expect(page.getByText("No apps yet")).toBeVisible();

  // A React app from its template.
  await page.getByRole("button", { name: "New app" }).first().click();
  const dialog = page.locator("dialog", { hasText: "New app" });
  await dialog.getByLabel("App name").fill("Orders board");
  await dialog.getByRole("button", { name: "Create app" }).first().click();
  const files = page.getByRole("navigation", { name: "Files" });
  await expect(
    files.getByRole("button", { name: "backend/hello.ts" }),
  ).toBeVisible();
  await expect(
    files.getByRole("button", { name: "src/App.tsx" }),
  ).toHaveAttribute("aria-current", "true");
  const editor = page.locator(".monaco-editor").first();
  await expect(editor.locator(".view-lines")).toContainText('from "wmi"', {
    timeout: 20000,
  });
  // The wmi module's types and the app's own files resolve.
  await page.waitForTimeout(3000);
  await expect(editor.locator(".squiggly-error")).toHaveCount(0, {
    timeout: 20000,
  });
  // Edit in the browser: one line, so Monaco does not indent it.
  await editor.locator(".view-lines").click();
  await page.keyboard.press("Control+Home");
  await page.keyboard.insertText("// Edited in the browser.\n");
  await expect(page.getByLabel("App status")).toContainText("unsaved changes");
  await page.getByRole("button", { name: "Save", exact: true }).click();
  await expect(page.getByRole("status")).toContainText("App saved.");
  await shot(page, "editor");

  // Backends and their inputs.
  await page.getByRole("tab", { name: "Backends" }).click();
  await expect(page.getByRole("region", { name: "Backends" })).toContainText(
    "backend.hello · deno · name",
  );

  // A preview, then a deploy.
  await page.getByRole("button", { name: "Preview", exact: true }).click();
  const preview = page.locator("dialog", { hasText: "Preview: Orders board" });
  await expect(preview).toBeVisible({ timeout: 180000 });
  const previewApp = preview
    .frameLocator("iframe")
    .frameLocator("iframe.app-host-frame");
  await expect(
    previewApp.getByRole("heading", { name: "Orders board" }),
  ).toBeVisible({ timeout: 30000 });
  await preview.getByRole("button", { name: "Close dialog" }).click();
  await page.getByRole("button", { name: "Deploy", exact: true }).click();
  await expect(page.getByRole("status")).toContainText("Deployed version", {
    timeout: 180000,
  });
  await page.getByRole("tab", { name: "Builds" }).click();
  await expect(page.getByRole("table", { name: "Builds" })).toContainText(
    "deployed",
  );

  // A workspace member uses it; its backend runs as the publisher.
  const member = await browser.newPage({
    viewport: { width: 1440, height: 900 },
  });
  member.on("pageerror", (e) => errors.push(e.message));
  await member.goto(base);
  await member.getByLabel(fieldLabel("Username")).fill("app-member");
  await member
    .getByLabel(fieldLabel("Password"))
    .fill("app-member-password-2026");
  await member.getByRole("button", { name: "Sign In", exact: true }).click();
  await member
    .getByRole("heading", { name: "Operations Overview", exact: true })
    .waitFor();
  const [invite] = await call(member, "/api/invitations", null, "GET");
  await call(member, `/api/invitations/${invite.id}/accept`);
  await member.goto(base + "/apps/orders-board");
  await expect(member.locator(".app-host-bar")).toContainText("app-member");
  const app = member.frameLocator("iframe.app-host-frame");
  await app.getByLabel("Name").fill("Ada");
  await app.getByRole("button", { name: "Greet" }).click();
  await expect(app.getByRole("status")).toHaveText("Hello, Ada!", {
    timeout: 60000,
  });
  await shot(member, "app");
  // The app's code runs in a sandbox: no access to the page around it.
  const sandboxed = await member
    .locator("iframe.app-host-frame")
    .getAttribute("sandbox");
  assert.ok(
    sandboxed.includes("allow-scripts") &&
      !sandboxed.includes("allow-same-origin"),
    sandboxed,
  );

  // Visitors sign in first.
  const visitor = await browser.newPage({
    viewport: { width: 390, height: 844 },
  });
  visitor.on("pageerror", (e) => errors.push(e.message));
  await visitor.goto(base + "/apps/orders-board");
  await expect(visitor.getByLabel(fieldLabel("Username"))).toBeVisible();
  await visitor.getByLabel(fieldLabel("Username")).fill("app-member");
  await visitor
    .getByLabel(fieldLabel("Password"))
    .fill("app-member-password-2026");
  await visitor.getByRole("button", { name: "Sign In", exact: true }).click();
  await expect(
    visitor
      .frameLocator("iframe.app-host-frame")
      .getByRole("button", { name: "Greet" }),
  ).toBeVisible({ timeout: 30000 });
  await shot(visitor, "phone");

  // Phone layout of the editor.
  await page.setViewportSize({ width: 390, height: 844 });
  await page.getByRole("tab", { name: "Code" }).click();
  for (const p of [page, visitor])
    assert.ok(
      await p.evaluate(
        () => document.documentElement.scrollWidth <= window.innerWidth + 1,
      ),
      "Apps overflow on mobile: " +
        (await p.evaluate(() =>
          [...document.querySelectorAll("main *, .app-host *")]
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
  await shot(page, "editor-phone");
  assert.deepEqual(errors, []);
  console.log(
    "App browser checks passed: a React app from its template, edited in the browser with the wmi types, its backends, a preview, a deploy with React from npm, a member using it in its sandbox with a backend call, sign-in for visitors, builds, mobile layout.",
  );
} finally {
  await browser.close();
  server?.kill();
}
