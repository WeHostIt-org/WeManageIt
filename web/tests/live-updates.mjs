import { chromium, expect } from "@playwright/test";
import { spawn, spawnSync } from "node:child_process";
import { fieldLabel } from "./support.mjs";

// Live updates (docs/LIVE-UPDATES.md): an open remediation plan follows a
// dry run, a review made elsewhere and an edit made elsewhere without being
// closed and opened again, and keeps what someone is typing. It runs
// against a real, disposable Core: WMI_BASE_URL with WMI_SETUP_TOKEN (or
// WMI_SERVER_EXECUTABLE to start one), and TEST_DATABASE_URL, the Core's own
// database, to add a server and two findings with psql (WMI_PSQL, default
// psql), since scanning needs Trivy.
const base = process.env.WMI_BASE_URL;
const database = process.env.TEST_DATABASE_URL;
if (!base || !database)
  throw new Error(
    "Set WMI_BASE_URL and TEST_DATABASE_URL for a disposable Core",
  );
let server;
let token = process.env.WMI_SETUP_TOKEN;
if (process.env.WMI_SERVER_EXECUTABLE) {
  server = spawn(process.env.WMI_SERVER_EXECUTABLE, [], {
    env: { ...process.env, TRIVY_BINARY: "trivy-not-installed" },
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

const sql = (text) => {
  const r = spawnSync(
    process.env.WMI_PSQL || "psql",
    [database, "-v", "ON_ERROR_STOP=1", "-q", "-c", text],
    { encoding: "utf8" },
  );
  if (r.status !== 0) throw new Error("psql: " + (r.stderr || r.error));
};
const server1 = "71000000-0000-4000-8000-000000000001";
const image = "72000000-0000-4000-8000-000000000001";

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
const shot = async (name) => {
  const dir = process.env.WMI_SCREENSHOT_DIR;
  if (dir) await page.screenshot({ path: `${dir}/live-updates-${name}.png` });
};
const errors = [];
page.on("pageerror", (e) => errors.push(e.message));
// Changes made "elsewhere": the same API another browser would call.
const elsewhere = (method, path, data) =>
  page.request.fetch(base.replace(/\/$/, "") + "/api" + path, {
    method,
    headers: { "Content-Type": "application/json", "X-WMI-Request": "1" },
    data,
  });
try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel(fieldLabel("Username")).fill("live-admin");
  await page
    .getByLabel(fieldLabel("Password"))
    .fill("browser-live-password-2026");
  await page.getByRole("button", { name: "Create workspace" }).first().click();
  await page
    .getByRole("heading", { name: "Operations Overview", exact: true })
    .waitFor();

  sql(`INSERT INTO environments(id,name,endpoint,kind) VALUES('${server1}','live-docker','unix:///var/run/docker.sock','docker');
INSERT INTO vuln_artifacts(id,kind,identity,name,sbom,format,generator,os,coverage) VALUES('${image}','image','sha256:live','nginx:1.25',''::bytea,'cyclonedx','test','debian','complete');
INSERT INTO vuln_links(artifact_id,environment_id,kind,resource,running) VALUES('${image}','${server1}','container','web',true);
INSERT INTO vuln_findings(id,artifact_id,advisory,package,installed,fixed,status,severity,bucket,score) VALUES
 (gen_random_uuid(),'${image}','CVE-2024-0001','openssl','3.0.1','3.0.9','fixable','critical','P1',9.8),
 (gen_random_uuid(),'${image}','CVE-2024-0002','zlib','1.2.11','1.2.13','fixable','high','P2',7.5);`);
  const created = await elsewhere("POST", "/vulnerabilities/plans", {
    name: "Live plan",
    filter: { environment: server1 },
  });
  if (!created.ok()) throw new Error(await created.text());
  const plan = await created.json();

  await page.getByRole("button", { name: /Workspace area:/ }).click();
  await page
    .getByRole("navigation", { name: "Workspace areas" })
    .getByRole("button", { name: /^Security & Access/ })
    .click();
  await page
    .getByRole("navigation", { name: "Main navigation", exact: true })
    .getByRole("button", { name: "Vulnerabilities" })
    .click();
  await page.getByRole("tab", { name: "Remediation" }).click();
  await page.getByRole("button", { name: "Live plan" }).click();
  const dialog = page.getByRole("dialog", { name: "Live plan" });
  await expect(dialog.getByText("No dry run yet.")).toBeVisible();

  // 1. A dry run finishes: its result appears in the open plan.
  await dialog.getByRole("button", { name: "Dry Run" }).click();
  const progress = page.getByRole("dialog", { name: "Execution Progress" });
  await expect(progress.getByText("succeeded", { exact: true })).toBeVisible({
    timeout: 30000,
  });
  await progress.getByRole("button", { name: "Close dialog" }).click();
  // Its outcome depends on reaching the server's Docker, which this test
  // does not provide; either way the result shows in the open plan.
  await expect(
    dialog.getByText(/Dry run passed|The dry run found problems/),
  ).toBeVisible({
    timeout: 10000,
  });
  await expect(dialog.getByText("No dry run yet.")).toHaveCount(0);
  await shot("dry-run");

  // 2. Reviewed elsewhere: the open plan and the list behind it follow.
  const reviewed = await elsewhere(
    "PUT",
    `/vulnerabilities/plans/${plan.id}/review`,
    { note: "Looks right" },
  );
  if (!reviewed.ok()) throw new Error(await reviewed.text());
  await expect(dialog.getByText(/Reviewed by live-admin/)).toBeVisible({
    timeout: 10000,
  });
  await expect(dialog.getByRole("button", { name: "Run Now" })).toBeVisible();
  // The list sits behind the open dialog, out of the accessibility tree.
  await expect(
    page.locator('table[aria-label="Plans"] .badge', { hasText: /^Approved$/ }),
  ).toBeVisible();

  // 3. Edited elsewhere while someone types: their input is kept, with an
  // offer to reload, and Reload shows the saved value.
  await dialog.getByText("Override and Procedure Substitutions").click();
  const reason = dialog.getByLabel(
    "Reason to run outside the maintenance windows",
  );
  await reason.fill("typed here");
  const amended = await elsewhere(
    "PUT",
    `/vulnerabilities/plans/${plan.id}/amendment`,
    { override: "Saved elsewhere", procedures: {} },
  );
  if (!amended.ok()) throw new Error(await amended.text());
  const notice = dialog.getByRole("status").filter({
    hasText: "Updated elsewhere",
  });
  await expect(notice).toBeVisible({ timeout: 10000 });
  await expect(reason).toHaveValue("typed here");
  await shot("notice");
  await notice.getByRole("button", { name: "Reload" }).click();
  await expect(reason).toHaveValue("Saved elsewhere");
  await expect(notice).toHaveCount(0);
  // The amendment returned the plan to draft, and the dialog shows it.
  await expect(
    dialog.getByRole("button", { name: "Mark Reviewed" }),
  ).toBeVisible();

  if (errors.length) throw new Error("Page errors: " + errors.join("; "));
  console.log("Live updates: browser checks passed");
} finally {
  await browser.close();
  server?.kill();
}
