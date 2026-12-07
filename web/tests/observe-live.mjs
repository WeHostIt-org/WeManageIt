import { chromium, expect } from "@playwright/test";
import { spawn } from "node:child_process";
import { fieldLabel } from "./support.mjs";

// Live Observe (docs/LIVE-UPDATES.md): two browser windows, each signed in
// on its own, see each other's changes on Alert Rules, Silences and Data
// Sources without reloading, and an open edit dialog follows a change made
// in the other window while keeping what someone is typing. It runs against
// a real, disposable Core: WMI_BASE_URL with WMI_SETUP_TOKEN, or
// WMI_SERVER_EXECUTABLE to start one.
const base = process.env.WMI_BASE_URL?.replace(/\/$/, "");
if (!base) throw new Error("Set WMI_BASE_URL for a disposable Core");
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
      60000,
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

const username = "observe-admin";
const password = "observe-live-password-2026";
const browser = await chromium.launch({
  headless: true,
  ...(process.env.WMI_BROWSER_EXECUTABLE
    ? { executablePath: process.env.WMI_BROWSER_EXECUTABLE }
    : {}),
});
const errors = [];
const window_ = async (name) => {
  const context = await browser.newContext({
    viewport: { width: 1440, height: 1000 },
  });
  const page = await context.newPage();
  page.on("pageerror", (e) => errors.push(`${name}: ${e.message}`));
  // What this window's person does through the API.
  const call = async (method, path, data) => {
    const r = await page.request.fetch(base + "/api" + path, {
      method,
      headers: { "Content-Type": "application/json", "X-WMI-Request": "1" },
      data,
    });
    if (!r.ok()) throw new Error(`${method} ${path}: ${await r.text()}`);
    return r.json();
  };
  const shot = async (step) => {
    const dir = process.env.WMI_SCREENSHOT_DIR;
    if (dir)
      await page.screenshot({
        path: `${dir}/observe-live-${name}-${step}.png`,
      });
  };
  return { page, call, shot };
};
const open = async (w, slug, heading) => {
  await w.page.goto(`${base}/#observe/${slug}`);
  await w.page
    .getByRole("heading", { name: heading, exact: true, level: 1 })
    .waitFor();
};
// Changes reach the other window over the event stream; allow for the
// stream's coalescing and the views' debounce, not a reload.
const soon = { timeout: 10000 };

try {
  const a = await window_("a");
  await a.page.goto(base);
  await a.page.getByLabel("Setup token").fill(token);
  await a.page.getByLabel(fieldLabel("Username")).fill(username);
  await a.page.getByLabel(fieldLabel("Password")).fill(password);
  await a.page
    .getByRole("button", { name: "Create Workspace" })
    .first()
    .click();
  await a.page
    .getByRole("heading", { name: "Operations Overview", exact: true })
    .waitFor();

  const b = await window_("b");
  await b.page.goto(base);
  await b.page.getByLabel(fieldLabel("Username")).fill(username);
  await b.page.getByLabel(fieldLabel("Password")).fill(password);
  await b.page.getByRole("button", { name: "Sign In" }).click();
  await b.page
    .getByRole("heading", { name: "Operations Overview", exact: true })
    .waitFor();

  // 1. Alert Rules: a rule made in one window appears in the other, and
  // goes when deleted there.
  await open(a, "rules", "Alert Rules");
  await open(b, "rules", "Alert Rules");
  const rule = await b.call("POST", "/observe/rules", {
    title: "Live disk check",
    kind: "alert",
    group: { name: "live", intervalSeconds: 60 },
    queries: [
      {
        refId: "A",
        datasource: { uid: "wmi-metrics" },
        expr: "vector(1)",
        instant: true,
      },
      {
        refId: "B",
        datasource: { uid: "__expr__" },
        type: "reduce",
        expression: "A",
        reducer: "last",
      },
      {
        refId: "C",
        datasource: { uid: "__expr__" },
        type: "threshold",
        expression: "B",
        conditions: [{ evaluator: { type: "gt", params: [5] } }],
      },
    ],
    condition: "C",
    labels: {},
    annotations: {},
  });
  await expect(a.page.getByText("Live disk check").first()).toBeVisible(soon);
  await a.shot("rule-created");
  await a.call("DELETE", `/observe/rules/${rule.uid}`);
  await expect(b.page.getByText("Live disk check")).toHaveCount(0, soon);

  // 2. Silences: made through the dialog in one window, expired in the
  // other; an open edit dialog follows a change made elsewhere.
  await open(a, "silences", "Silences");
  await open(b, "silences", "Silences");
  await a.page.getByRole("button", { name: "New Silence" }).first().click();
  let dialog = a.page.getByRole("dialog", { name: "New Silence" });
  await dialog.getByLabel("Value of matcher 1").fill("LiveCheck");
  await dialog.getByLabel("Comment").fill("Planned work from window A");
  await dialog
    .getByRole("button", { name: "Create the Silence" })
    .first()
    .click();
  await expect(dialog).toHaveCount(0);
  const row = b.page.getByRole("row", { name: /Planned work from window A/ });
  await expect(row).toBeVisible(soon);
  await b.shot("silence-created");

  await b.page
    .getByRole("row", { name: /Planned work from window A/ })
    .getByRole("button", { name: "Edit" })
    .click();
  dialog = b.page.getByRole("dialog", { name: "Edit Silence" });
  const comment = dialog.getByLabel("Comment");
  await expect(comment).toHaveValue("Planned work from window A");
  const [silence] = (await a.call("GET", "/observe/silences")).filter(
    (s) => s.comment === "Planned work from window A",
  );
  const edit = (text) =>
    a.call("PUT", `/observe/silences/${silence.id}`, {
      matchers: silence.matchers,
      startsAt: silence.startsAt,
      endsAt: silence.endsAt,
      folderId: silence.folderId ?? "",
      comment: text,
    });
  // Unedited, the dialog takes the new value.
  await edit("Changed in window A");
  await expect(comment).toHaveValue("Changed in window A", soon);
  // Edited, it keeps the input and offers to reload.
  await comment.fill("Typed in window B");
  await edit("Changed again in window A");
  const notice = dialog
    .getByRole("status")
    .filter({ hasText: "Updated elsewhere" });
  await expect(notice).toBeVisible(soon);
  await expect(comment).toHaveValue("Typed in window B");
  await b.shot("silence-notice");
  await notice.getByRole("button", { name: "Reload" }).click();
  await expect(comment).toHaveValue("Changed again in window A");
  await dialog.getByRole("button", { name: "Cancel" }).click();

  await b.page
    .getByRole("row", { name: /Changed again in window A/ })
    .getByRole("button", { name: "Expire" })
    .click();
  await expect(
    a.page.getByRole("row", { name: /Changed again in window A/ }),
  ).toHaveCount(0, soon);

  // 3. Data Sources: added in one window, renamed and deleted there while
  // the other has it open for editing.
  await open(a, "datasources", "Data Sources");
  await open(b, "datasources", "Data Sources");
  const ds = await b.call("POST", "/observe/datasources", {
    name: "Live Prometheus",
    kind: "prometheus",
    url: "http://127.0.0.1:9/",
    allowPrivate: true,
  });
  const listed = a.page.getByRole("row", { name: /Live Prometheus/ });
  await expect(listed).toBeVisible(soon);
  await a.shot("source-created");
  await listed.getByRole("button", { name: "Edit" }).click();
  dialog = a.page.getByRole("dialog", { name: "Edit Live Prometheus" });
  const name = dialog.getByLabel(fieldLabel("Name"));
  await expect(name).toHaveValue("Live Prometheus");
  const current = await b.call("GET", `/observe/datasources/${ds.uid}`);
  // The body the edit dialog sends.
  await b.call("PUT", `/observe/datasources/${ds.uid}`, {
    name: "Live Prometheus Renamed",
    kind: current.kind,
    url: current.url,
    settings: current.settings ?? {},
    secrets: {},
    allowPrivate: current.allowPrivate,
    viaAgent: current.viaAgent ?? "",
    isDefault: current.isDefault,
    workspaceId: current.workspaceId ?? "",
    pluginId: current.pluginId ?? "",
    pluginConnection: current.pluginConnection ?? "",
    groups: current.groups ?? [],
    users: current.users ?? [],
    version: current.version,
  });
  await expect(name).toHaveValue("Live Prometheus Renamed", soon);
  await expect(
    b.page.getByRole("row", { name: /Live Prometheus Renamed/ }),
  ).toBeVisible(soon);
  await b.call("DELETE", `/observe/datasources/${ds.uid}`);
  await expect(dialog.getByText("This was deleted elsewhere")).toBeVisible(
    soon,
  );
  await a.shot("source-deleted");

  if (errors.length) throw new Error("Page errors: " + errors.join("; "));
  console.log("Observe live updates: browser checks passed");
} finally {
  await browser.close();
  server?.kill();
}
