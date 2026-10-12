import { chromium, expect } from "@playwright/test";
import { spawn } from "node:child_process";
import { gzipSync } from "node:zlib";
import assert from "node:assert/strict";

// Dependencies against the real server with Deno (set DENO_BIN for the
// server): a workspace default set, a private registry setting, the lock
// resolved on save and shown in the editor, updating it, uploading a
// codebase, deploying and running with them.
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
    await page.screenshot({ path: `${dir}/action-dependencies-${name}.png` });
}
async function post(path, data, method = "POST") {
  const res = await page.request.fetch(base + path, { method, headers, data });
  assert.ok(res.ok(), path + ": " + (await res.text()));
  return res.json();
}
// tarGz makes a gzipped ustar archive of text files.
function tarGz(files) {
  const blocks = [];
  for (const [name, text] of Object.entries(files)) {
    const body = Buffer.from(text);
    const header = Buffer.alloc(512);
    header.write(name, 0);
    header.write("0000644\0", 100);
    header.write("0000000\0", 108);
    header.write("0000000\0", 116);
    header.write(body.length.toString(8).padStart(11, "0") + "\0", 124);
    header.write("00000000000\0", 136);
    header.write("        ", 148);
    header.write("0", 156);
    header.write("ustar\0", 257);
    header.write("00", 263);
    let sum = 0;
    for (const b of header) sum += b;
    header.write(sum.toString(8).padStart(6, "0") + "\0 ", 148);
    blocks.push(header, body, Buffer.alloc((512 - (body.length % 512)) % 512));
  }
  blocks.push(Buffer.alloc(1024));
  return gzipSync(Buffer.concat(blocks));
}
async function finish() {
  const progress = page.locator("dialog", { hasText: "Execution progress" });
  await expect(progress).toContainText(/succeeded/i, { timeout: 90000 });
  await progress.getByRole("button", { name: "Close dialog" }).click();
}
const nav = (name) =>
  page
    .getByRole("navigation", { name: "Main navigation", exact: true })
    .getByRole("button", { name, exact: true })
    .click();
const script =
  'import ms from "ms";\nimport { label } from "./lib/fmt.ts";\n\nexport function main() {\n  return label(ms("2h"));\n}\n';
try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel("Username", { exact: true }).fill("dep-admin");
  await page
    .getByLabel("Password", { exact: true })
    .fill("browser-dependencies-password-2026");
  await page.getByRole("button", { name: "Create workspace" }).click();
  await page
    .getByRole("heading", { name: "Operations overview", exact: true })
    .waitFor();
  await post(
    "/api/stack-values/PYPI_TOKEN",
    { value: "token-value", secret: true },
    "PUT",
  );

  await page.getByRole("button", { name: /Workspace area:/ }).click();
  await page
    .getByRole("navigation", { name: "Workspace areas" })
    .getByRole("button", { name: /^Automation/ })
    .click();
  await nav("Dependencies");
  await page.getByRole("heading", { name: "Dependencies" }).waitFor();
  const sets = page.getByRole("region", { name: "Dependency sets" });
  await expect(sets).toContainText("No dependency sets in this workspace.");

  // A set with a bad line is refused; a default npm set is kept.
  await sets.getByRole("button", { name: "New set" }).click();
  await sets.getByLabel("Set name").fill("bad");
  await sets.getByLabel("Packages").fill("not $valid");
  await sets.getByRole("button", { name: "Save set" }).click();
  await expect(page.getByRole("alert")).toContainText(
    "is not a pip requirement",
  );
  await sets.getByLabel("Set name").fill("base");
  await sets
    .getByLabel("Ecosystem", { exact: true })
    .selectOption({ label: "JavaScript and TypeScript (npm)" });
  await sets.getByLabel("Packages").fill("# pinned for everyone\nms@2.1.3");
  await sets.getByLabel("Default for this ecosystem in the workspace").check();
  await sets.getByRole("button", { name: "Save set" }).click();
  await expect(page.getByText("Saved the dependency set base.")).toBeVisible();
  await expect(sets.getByRole("listitem")).toContainText("default");

  // A private registry with a credential from a shared secret.
  const settings = page.getByRole("form", { name: "Registries and cache" });
  await settings
    .getByLabel("Python (pip) registry URL")
    .fill("https://pypi.example.com/simple");
  await settings
    .getByLabel("Python (pip) credential")
    .selectOption("PYPI_TOKEN");
  await settings.getByRole("button", { name: "Save settings" }).click();
  await expect(page.getByText("Dependency settings saved.")).toBeVisible();
  await page.reload();
  await expect(page.getByLabel("Python (pip) registry URL")).toHaveValue(
    "https://pypi.example.com/simple",
  );
  await expect(
    page.getByRole("region", { name: "Dependency caches" }),
  ).toContainText("No server has installed packages yet.");
  await shot("settings");

  // Saving an Action resolves its lock on Core.
  const created = await post("/api/actions", { name: "durations", script });
  for (let i = 0; ; i++) {
    const v = await post("/api/action-dependencies", {
      actionId: created.id,
      runtime: "deno",
      script,
    });
    if (v.lock) break;
    assert.ok(i < 120, "the lock was not resolved");
    await page.waitForTimeout(500);
  }
  await nav("Actions");
  await page
    .getByRole("complementary", { name: "Actions" })
    .getByRole("button", { name: /durations/ })
    .click();
  await page.getByRole("tab", { name: "Dependencies" }).click();
  const deps = page.getByRole("region", { name: "Dependencies" });
  const packages = deps.getByRole("table", { name: "Packages" });
  await expect(packages).toContainText("ms");
  await expect(packages).toContainText("2.1.3");
  await expect(packages).toContainText("Set base");
  await expect(deps).toContainText("locked");
  await expect(deps).toContainText("1 package pinned");
  await deps.getByText("deno.lock").click();
  await expect(deps.locator("pre.lockfile")).toContainText("npm:ms@2.1.3");
  await shot("tab");
  // Updating the lock resolves again.
  await deps.getByRole("button", { name: "Update lock" }).click();
  await finish();
  await expect(deps).toContainText("1 package pinned");

  // A codebase the script imports from.
  await deps.getByLabel("Codebase archive").setInputFiles({
    name: "code.tar.gz",
    mimeType: "application/gzip",
    buffer: tarGz({
      "lib/fmt.ts": 'export const label = (n: number) => "ms=" + n;\n',
    }),
  });
  await expect(deps).toContainText("1 files");
  await expect(deps).toContainText("lib/fmt.ts");
  await expect(page.getByLabel("Draft status")).toContainText(
    "unsaved changes",
  );
  await page.getByRole("button", { name: "Save draft" }).click();
  await expect(page.getByText("Draft saved.")).toBeVisible();
  await page.getByRole("button", { name: "Deploy", exact: true }).click();
  await page.getByLabel("Deploy message").fill("Add the codebase");
  await page.getByRole("button", { name: "Deploy version 2" }).click();
  await expect(page.getByText("Deployed version 2.")).toBeVisible();
  await page.getByRole("button", { name: "Run deployed" }).click();
  await page
    .locator("dialog", { hasText: "Run durations" })
    .getByRole("button", { name: "Run", exact: true })
    .click();
  await finish();
  await page
    .getByRole("region", { name: "Recent runs" })
    .getByRole("button", { name: "View result" })
    .first()
    .click();
  await expect(
    page.locator("dialog", { hasText: "Result of version 2" }),
  ).toContainText("ms=7200000");
  await page
    .locator("dialog", { hasText: "Result of version 2" })
    .getByRole("button", { name: "Close dialog" })
    .click();

  // Phone layout.
  await page.setViewportSize({ width: 390, height: 844 });
  await page.getByRole("tab", { name: "Dependencies" }).click();
  for (const where of ["Action dependencies tab", "Dependencies page"]) {
    if (where === "Dependencies page") {
      await page.evaluate(() => (location.hash = "Dependencies"));
      await page.getByRole("heading", { name: "Dependencies" }).waitFor();
    }
    assert.ok(
      await page.evaluate(
        () => document.documentElement.scrollWidth <= window.innerWidth + 1,
      ),
      where + " overflows on mobile",
    );
  }
  assert.deepEqual(errors, []);
  console.log(
    "Action dependencies browser checks passed: dependency sets with validation and a default set, a private registry with a shared-secret credential, the lock resolved on save and shown with its packages and lockfile, updating the lock, uploading a codebase, deploying and running with it, mobile layout.",
  );
} finally {
  await browser.close();
  server?.kill();
}
