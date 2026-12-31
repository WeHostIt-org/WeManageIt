// CI Pipelines against a real Core that reads a simulated GitLab: both
// layouts and the switch, the choice of projects, a failed job's log, retry,
// start, cancel, and nothing wider than the screen at 320px.
//
//   WMI_BASE_URL=… WMI_SETUP_TOKEN=… node tests/ci-pipelines.mjs
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { mkdtempSync, readFileSync, rmSync } from "node:fs";
import { createServer } from "node:https";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { chromium, expect } from "@playwright/test";

const base = process.env.WMI_BASE_URL,
  setup = process.env.WMI_SETUP_TOKEN;
if (!base || !setup) throw new Error("Set WMI_BASE_URL and WMI_SETUP_TOKEN");

// ---- the simulated GitLab ------------------------------------------------
const dir = mkdtempSync(join(tmpdir(), "wmi-ci-"));
execFileSync(
  "openssl",
  // prettier-ignore
  ["req", "-x509", "-newkey", "rsa:2048", "-nodes", "-days", "2", "-subj", "/CN=127.0.0.1",
   "-addext", "subjectAltName=IP:127.0.0.1", "-keyout", join(dir, "key"), "-out", join(dir, "ca")],
  { stdio: "ignore" },
);
const ca = readFileSync(join(dir, "ca"), "utf8");
const ago = (minutes) => new Date(Date.now() - minutes * 60000).toISOString();
const names = ["storefront", "billing-api", "infra-modules", "docs-site"];
// id: [project, ref, title, status, started, ended, jobs]
const runs = {
  4812: [0, "main", "Release: summer catalog", "running", 14, 0, "build:success test:running package:created deploy:created"],
  4807: [1, "main", "Update dependencies", "failed", 9, 4, "lint:success test:failed package:skipped"],
  4809: [2, "main", "Move the DNS module", "manual", 8, 0, "plan:success apply:manual"],
  4805: [0, "feature/a-rather-long-branch-name-for-a-small-screen", "Fix the cart badge", "success", 7, 3, "build:success test:success"],
  4790: [0, "main", "Search suggestions", "success", 60 * 30, 60 * 30 - 22, "build:success"],
  4780: [3, "main", "Correct the install steps", "success", 60 * 50, 60 * 50 - 3, "publish:success"],
}; // prettier-ignore
const posts = [];
const jobsOf = (id) =>
  runs[id][6].split(" ").map((x, i) => {
    const [stage, status] = x.split(":"),
      began = !["created", "manual", "skipped"].includes(status);
    return {
      id: id * 10 + i,
      name: stage === "test" ? "unit-tests" : stage,
      stage,
      status,
      allow_failure: false,
      web_url: "",
      started_at: began ? ago(runs[id][4] - i) : null,
      finished_at:
        began && status !== "running"
          ? ago(Math.max(runs[id][5], runs[id][4] - i - 1))
          : null,
      user: { username: id === 4807 ? "sam" : "dana" },
      commit: { title: runs[id][2] },
    };
  });
const gitlab = createServer(
  { key: readFileSync(join(dir, "key")), cert: ca },
  (q, s) => {
    const path = new URL(q.url, "https://x").pathname.replace("/api/v4", "");
    const send = (body, status = 200) => {
      s.writeHead(status, { "Content-Type": "application/json" });
      s.end(typeof body === "string" ? body : JSON.stringify(body));
    };
    if (q.headers["private-token"] !== "glpat-example") return send({}, 401);
    if (q.method === "POST") {
      posts.push(path);
      const id = path.match(/pipelines\/(\d+)\/(retry|cancel)/);
      if (id) runs[id[1]][3] = id[2] === "cancel" ? "canceled" : "running";
      return send({ ok: true }, 201);
    }
    if (path === "/projects")
      return send(
        names.map((n, i) => ({
          id: i + 1,
          path_with_namespace: "team/" + n,
          web_url: "https://gitlab.example.com/team/" + n,
          last_activity_at: ago(i + 1),
        })),
      );
    let m = path.match(/^\/projects\/(\d+)\/pipelines$/);
    if (m)
      return send(
        Object.entries(runs)
          .filter(([, r]) => r[0] === m[1] - 1)
          .sort((a, b) => b[0] - a[0])
          .map(([id, r]) => ({
            id: +id,
            ref: r[1],
            status: r[3],
            name: null,
            web_url: "https://gitlab.example.com/p/" + id,
            created_at: ago(r[4] + 1),
            updated_at: ago(r[5]),
          })),
      );
    m = path.match(/^\/projects\/\d+\/pipelines\/(\d+)\/jobs$/);
    if (m) return send(jobsOf(+m[1]).reverse());
    if (/\/jobs\/\d+\/trace$/.test(path))
      return send(
        "\x1b[32;1m$ go test ./...\x1b[0;m\n--- FAIL: TestInvoiceTotals (0.04s)\n    totals_test.go:88: got 104.99, want 105.00\n",
      );
    send({}, 404);
  },
);
await new Promise((r) => gitlab.listen(0, "127.0.0.1", r));

const browser = await chromium.launch(
  process.env.WMI_BROWSER_EXECUTABLE
    ? { executablePath: process.env.WMI_BROWSER_EXECUTABLE }
    : {},
);
const context = await browser.newContext({
  viewport: { width: 1440, height: 1400 },
});
const page = await context.newPage();
page.setDefaultTimeout(10_000);
const errors = [];
page.on("pageerror", (e) => errors.push(e.message));
async function api(route, method = "GET", data) {
  const r = await context.request.fetch(base + "/api" + route, {
    method,
    data,
    headers: { "X-WMI-Request": "1" },
  });
  assert.ok(r.ok(), `${method} ${route}: ${r.status()} ${await r.text()}`);
  const text = await r.text();
  return text ? JSON.parse(text) : null;
}
const button = (name) => page.getByRole("button", { name, exact: true });
const heading = (name) => page.getByRole("heading", { name, exact: true });
const open = async () => {
  await page.goto(base + "/#CI%20pipelines");
  await page.locator("h1", { hasText: "CI Pipelines" }).waitFor();
};
const shot = async (name) => {
  if (!process.env.WMI_SCREENSHOT_DIR) return;
  await page.waitForTimeout(400);
  await page.screenshot({
    path: `${process.env.WMI_SCREENSHOT_DIR}/${name}.png`,
  });
};
const fits = async (what) =>
  assert.ok(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= innerWidth,
    ),
    what + " is wider than the screen",
  );
try {
  await api("/auth/setup", "POST", {
    setupToken: setup,
    username: "ci-admin",
    password: "a-long-test-password-2026",
  });
  await open();
  await heading("No Git Account Yet").waitFor();
  await api("/git/accounts", "POST", {
    name: "Our GitLab",
    address: "https://127.0.0.1:" + gitlab.address().port,
    username: "token",
    token: "glpat-example",
    ca,
  });

  // By what is happening.
  await page.reload();
  await heading("Running Now").waitFor();
  for (const h of ["Needs You", "Earlier"]) await heading(h).waitFor();
  await page.getByText("14 min of about 23 min").waitFor();
  await shot("ci-state");
  await button("Failed").click();
  await expect(heading("Running Now")).toHaveCount(0);
  await button("All").click();
  await page.getByLabel("Search pipelines").fill("dns");
  await expect(page.locator(".ci-rows > li")).toHaveCount(1);
  await page.getByLabel("Search pipelines").fill("nothing like it");
  await button("Clear Filters").click();

  // The failed one: its log, and a retry.
  await button("team/billing-api").click();
  const dialog = page.getByRole("dialog");
  await dialog.getByText("got 104.99, want 105.00").waitFor();
  await shot("ci-failed");
  await dialog.getByRole("button", { name: "Retry Failed Jobs" }).click();
  await page
    .getByText("team/billing-api #4807 is being tried again.")
    .waitFor();
  assert.deepEqual(posts, ["/projects/2/pipelines/4807/retry"]);
  await page.keyboard.press("Escape");

  // A job that waits for a person.
  await button("Review of #4809, team/infra-modules").click();
  await dialog.getByRole("button", { name: "Start apply" }).click();
  await page
    .getByText("A job of team/infra-modules #4809 is starting.")
    .waitFor();
  assert.equal(posts[1], "/projects/3/jobs/48091/play");
  await page.keyboard.press("Escape");

  // Cancel asks first.
  await button("Cancel #4812, team/storefront").click();
  await button("Cancel Pipeline").click();
  await page.getByText("team/storefront #4812 is being canceled.").waitFor();
  assert.equal(posts[2], "/projects/1/pipelines/4812/cancel");

  // The switch is remembered.
  await button("By Project").click();
  await expect(page.locator(".ci-cards > section")).toHaveCount(4);
  await expect
    .poll(async () => (await api("/ci-pipelines")).preferences.layout)
    .toBe("project");
  await shot("ci-project");
  await page.reload();
  await expect(page.locator(".ci-cards > section")).toHaveCount(4);

  // My projects.
  await button("Choose Projects").click();
  await dialog.getByRole("checkbox", { name: /storefront/ }).check();
  await dialog.getByRole("checkbox", { name: /infra-modules/ }).check();
  await dialog.getByRole("checkbox", { name: /Add projects/ }).check();
  await dialog.getByLabel("Your Usernames on GitLab and GitHub").fill("@sam");
  await shot("ci-choose");
  await dialog.getByRole("button", { name: "Save as My Default" }).click();
  await page.getByText("Saved. This page opens with these projects.").waitFor();
  // sam's pipeline in billing-api (4807) brings that project along.
  await expect(page.locator(".ci-cards > section")).toHaveCount(3);
  await button("All Projects").click();
  await expect(page.locator(".ci-cards > section")).toHaveCount(4);

  // Phones.
  await page.setViewportSize({ width: 320, height: 800 });
  await fits("By Project");
  await shot("ci-project-phone");
  await button("By What Is Happening").click();
  await heading("Running Now").waitFor();
  await fits("By What Is Happening");
  await shot("ci-state-phone");
  await button("team/billing-api").first().click();
  await dialog.getByText("unit-tests", { exact: true }).waitFor();
  await fits("A pipeline");
  await shot("ci-failed-phone");
  await page.keyboard.press("Escape");
  assert.deepEqual(errors, []);
  console.log("ci-pipelines: all checks passed");
} catch (e) {
  await shot("ci-failure");
  throw e;
} finally {
  await browser.close();
  gitlab.close();
  gitlab.closeAllConnections();
  rmSync(dir, { recursive: true, force: true });
}
