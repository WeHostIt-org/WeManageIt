import { chromium, expect } from "@playwright/test";
import { spawn } from "node:child_process";
import assert from "node:assert/strict";
import { fieldLabel } from "./support.mjs";

// The author, test, deploy loop against the real server with Deno (set
// DENO_BIN for the server): inputs read from main() and customized, a
// generated form, a saved draft and its test run, a deploy with a message,
// the comparison and history, and rich results (a table and sandboxed HTML).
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
// Screenshots for review, when WMI_SCREENSHOT_DIR is set.
async function shot(name) {
  const dir = process.env.WMI_SCREENSHOT_DIR;
  if (dir)
    await page.screenshot({ path: `${dir}/action-authoring-${name}.png` });
}

async function post(path, data, method = "POST") {
  const res = await page.request.fetch(base + path, { method, headers, data });
  assert.ok(res.ok(), path + ": " + (await res.text()));
  return res.json();
}
const runs = () => page.getByRole("region", { name: "Recent runs" });
try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel(fieldLabel("Username")).fill("au-admin");
  await page
    .getByLabel(fieldLabel("Password"))
    .fill("browser-authoring-password-2026");
  await page.getByRole("button", { name: "Create workspace" }).first().click();
  await page
    .getByRole("heading", { name: "Operations Overview", exact: true })
    .waitFor();
  await post("/api/actions", {
    name: "probe",
    script:
      'export function main(host: string, port: number = 22, mode: "fast" | "safe" = "safe") {\n  return [{ host, port, mode }];\n}\n',
  });
  await post("/api/actions", {
    name: "report",
    script:
      'export function main() {\n  return { html: "<h1 id=\\"t\\">Weekly</h1><script>parent.document.title = \\"pwned\\"</script>" };\n}\n',
  });

  await page.getByRole("button", { name: /Workspace area:/ }).click();
  await page
    .getByRole("navigation", { name: "Workspace areas" })
    .getByRole("button", { name: /^Automation/ })
    .click();
  await page
    .getByRole("navigation", { name: "Main navigation", exact: true })
    .getByRole("button", { name: "Scripts", exact: true })
    .click();
  const list = page.getByRole("navigation", { name: "Scripts" });
  const results = page.getByRole("region", { name: "Test results" });
  const state = (text, timeout = 60000) =>
    expect(results.getByRole("status")).toContainText(text, { timeout });
  await list.getByRole("button", { name: /probe/ }).click();
  await expect(page.getByLabel("Draft status")).toContainText(
    "Deployed version 1 · no draft",
  );

  // Inputs read from main(), then customized.
  await page.getByRole("tab", { name: /Inputs/ }).click();
  await expect(page.getByRole("tab", { name: "Inputs (3)" })).toBeVisible();
  const host = page.getByRole("group", { name: "Input host" });
  await expect(host).toContainText("from the script");
  await host.getByLabel("Label").fill("Server host");
  await host.getByLabel("Description").fill("Name or address");
  const preview = page.getByRole("region", { name: "Form preview" });
  await expect(preview.getByLabel("Server host *")).toBeVisible();
  await expect(preview.getByLabel("port")).toHaveValue("22");
  await expect(preview.getByLabel("mode")).toHaveValue('"safe"');
  await shot("inputs");
  await expect(page.locator(".studio-heading .badge")).toHaveText(
    "Unsaved changes",
  );
  await page.getByRole("button", { name: "Save draft" }).click();
  await expect(page.getByText("Draft saved.")).toBeVisible();
  await expect(page.getByLabel("Draft status")).toContainText(
    "draft saved by au-admin",
  );

  // Test the draft with the generated form beside the editor; required
  // inputs are checked before anything runs.
  const inputs = page.getByRole("complementary", { name: "Test inputs" });
  await inputs.getByRole("button", { name: /Test Draft/ }).click();
  await expect(inputs.getByRole("alert")).toHaveText(
    "Fill in host before testing.",
  );
  await shot("test-form");
  await inputs.getByLabel("Server host *").fill("web1");
  await inputs.getByLabel("port").fill("2222");
  // Ctrl+Enter tests from anywhere in the workspace.
  await page.keyboard.press("Control+Enter");
  await state("Test succeeded");
  const table = results.getByRole("table", { name: "Result table" });
  await expect(table).toContainText("host");
  await expect(table).toContainText("web1");
  await expect(table).toContainText("2222");
  await expect(table).toContainText("safe");
  await shot("result-table");
  await results.getByRole("tab", { name: /History/ }).click();
  await expect(runs()).toContainText("draft test");

  // Compare, then deploy with a message.
  await page.getByRole("button", { name: "Compare", exact: true }).click();
  await expect(page.getByTestId("action-diff")).toBeVisible();
  await page.getByRole("button", { name: "Deploy", exact: true }).click();
  await page.getByLabel("Deploy message").fill("Label the host");
  await page.getByRole("button", { name: "Deploy version 2" }).click();
  await expect(page.getByText("Deployed version 2.")).toBeVisible();
  await expect(page.getByLabel("Draft status")).toContainText(
    "Deployed version 2 · no draft",
  );
  await page.getByRole("tab", { name: "Versions" }).click();
  await expect(
    page.getByRole("list", { name: "Version history" }),
  ).toContainText("Version 2 Label the host");
  await shot("compare");

  // Run the deployed version; the form uses the deployed labels.
  await page.getByRole("button", { name: "Run deployed" }).click();
  const runDialog = page.locator("dialog", { hasText: "Run probe" });
  await runDialog.getByLabel("Server host *").fill("web2");
  await runDialog.getByRole("button", { name: "JSON" }).click();
  await expect(runDialog.getByLabel("Arguments (JSON)")).toHaveValue(
    /"host": "web2"/,
  );
  await runDialog.getByRole("button", { name: "Run", exact: true }).click();
  await state("Run of version 2 succeeded");
  await expect(
    results.getByRole("table", { name: "Result table" }),
  ).toContainText("web2");

  // HTML results render sandboxed: no scripts, no access to the app.
  await list.getByRole("button", { name: /report/ }).click();
  await page.getByRole("button", { name: "Run deployed" }).click();
  await page
    .locator("dialog", { hasText: "Run report" })
    .getByRole("button", { name: "Run", exact: true })
    .click();
  await state("Run of version 1 succeeded");
  const frame = results.locator("iframe.result-html");
  await expect(frame).toHaveAttribute("sandbox", "");
  await expect(frame.contentFrame().locator("#t")).toHaveText("Weekly");
  assert.notEqual(await page.title(), "pwned");
  await shot("result-html");

  await page.setViewportSize({ width: 390, height: 844 });
  await page.getByRole("tab", { name: "Scripts" }).click();
  await list.getByRole("button", { name: /probe/ }).click();
  await page.getByRole("tab", { name: "Inputs (3)" }).click();
  assert.ok(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= window.innerWidth + 1,
    ),
    "Scripts overflows on mobile",
  );
  assert.deepEqual(
    errors.filter((e) => !e.includes("Blocked script execution")),
    [],
  );
  console.log(
    "Action authoring browser checks passed: inputs read from main() and customized, form preview, draft status, saving a draft, a test run through the generated form with required-field checks, result tables, comparison, deploying with a message and history, running the deployed version with form and JSON views, sandboxed HTML results, mobile layout.",
  );
} finally {
  await browser.close();
  server?.kill();
}
