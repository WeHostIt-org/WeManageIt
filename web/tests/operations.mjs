import { chromium, expect } from "@playwright/test";
import { spawn } from "node:child_process";
import { createServer } from "node:http";
import assert from "node:assert/strict";
import { fieldLabel, openPage } from "./support.mjs";

// Backups, alerting, log access settings and the container log viewer,
// inspection and command dialogs. Backups and Alerters run against the real
// server; Docker engine responses are fixtures.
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

// A webhook receiver for Alerter test notifications.
const received = [];
const receiver = createServer((req, res) => {
  let body = "";
  req.on("data", (c) => (body += c));
  req.on("end", () => {
    received.push({ path: req.url, headers: req.headers, body });
    res.end("ok");
  });
});
await new Promise((r) => receiver.listen(0, "127.0.0.1", r));
const hookURL = `http://127.0.0.1:${receiver.address().port}/hooks/wmi`;

const browser = await chromium.launch({
  headless: true,
  ...(process.env.WMI_BROWSER_EXECUTABLE
    ? { executablePath: process.env.WMI_BROWSER_EXECUTABLE }
    : {}),
});
const context = await browser.newContext({
  viewport: { width: 1440, height: 1000 },
  acceptDownloads: true,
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
  return { status: r.status(), body: await r.json().catch(() => null) };
}
const navigation = () =>
  page.getByRole("navigation", { name: "Main navigation", exact: true });
const administration = () =>
  page.getByRole("navigation", { name: "Administration", exact: true });
// area switches the workspace area, whose pages the main navigation lists.
const area = async (name) => {
  await page.getByRole("button", { name: /Workspace area:/ }).click();
  await page
    .getByRole("navigation", { name: "Workspace areas" })
    .getByRole("button", { name: new RegExp("^" + name, "i") })
    .click();
};

try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel(fieldLabel("Username")).fill("ops-admin");
  await page
    .getByLabel(fieldLabel("Password"))
    .fill("browser-operations-password-2026");
  await page.getByRole("button", { name: "Create workspace" }).first().click();
  await page
    .getByRole("heading", { name: "Operations Overview", exact: true })
    .waitFor();

  // Backups: a manual snapshot, retention, download and delete.
  await area("Backup & Recovery");
  await openPage(page, "Backups");
  await page.getByRole("tab", { name: "Core database" }).click();
  await expect(page.getByText("No snapshots yet")).toBeVisible();
  await page.getByRole("button", { name: "Back up now" }).first().click();
  const dialog = page.getByRole("dialog");
  await expect(dialog).toContainText("Wrote wemanageit-", { timeout: 20000 });
  await expect(dialog).toContainText("master.key");
  await dialog.getByRole("button", { name: "Close dialog" }).click();
  const snapshots = page.getByRole("table", { name: "Snapshots" });
  await expect(snapshots.getByRole("row")).toHaveCount(2);
  await expect(snapshots).toContainText("Back up now");
  await expect(snapshots).toContainText("ops-admin");
  const name = (await snapshots.locator("strong.mono").textContent()).trim();
  const download = page.waitForEvent("download");
  await page.getByRole("link", { name: "Download " + name }).click();
  assert.equal((await download).suggestedFilename(), name);
  // The default daily backup Procedure is created once an administrator exists.
  await expect(
    page.getByRole("region", { name: "Backup summary" }),
  ).toContainText("Daily Core database backup");
  await page.getByLabel("Snapshots to keep").fill("5");
  await page.getByRole("button", { name: "Save retention" }).click();
  await expect(page.getByRole("status")).toContainText("retention saved");
  assert.equal((await request("/backups")).body.settings.retention, 5);
  await page.getByRole("button", { name: "More actions for " + name }).click();
  await page.getByRole("menuitem", { name: "Delete" }).click();
  await page.getByRole("button", { name: "Delete snapshot" }).click();
  await expect(page.getByText("No snapshots yet")).toBeVisible();

  // Channels (Alerters): create a webhook, send a test, keep its secret on
  // edit. They live in the Notifications workspace.
  await area("Notifications");
  await openPage(page, "Channels");
  await expect(page.getByText("No Channels Yet")).toBeVisible();
  await page.getByRole("button", { name: "Add Channel" }).first().click();
  const editor = page.getByRole("dialog");
  await editor.getByLabel("Name").fill("Ops webhook");
  await editor.getByLabel(fieldLabel("Destination")).selectOption("webhook");
  await editor.getByLabel("URL").fill(hookURL);
  await editor.getByLabel("Signing secret").fill("browser-secret");
  await editor.getByLabel("Stack unhealthy or down").uncheck();
  await editor.getByLabel("Minimum level").selectOption("critical");
  await editor.getByRole("button", { name: "Save Channel" }).click();
  await expect(page.getByRole("status")).toContainText("Ops webhook saved");
  const alerters = page.getByRole("table", { name: "Channels" });
  await expect(alerters).toContainText("critical and above");
  await expect(alerters).not.toContainText("Stack unhealthy");
  await alerters
    .getByRole("button", { name: "Send a test through Ops webhook" })
    .click();
  await expect(page.getByRole("status")).toContainText(
    "Test notification sent",
  );
  assert.equal(received.length, 1);
  assert.equal(received[0].path, "/hooks/wmi");
  assert.match(received[0].headers["x-wmi-signature"], /^sha256=[0-9a-f]{64}$/);
  assert.equal(JSON.parse(received[0].body).event, "test");
  await alerters.getByRole("button", { name: "Edit Ops webhook" }).click();
  await expect(page.getByRole("dialog").getByLabel("URL")).toHaveAttribute(
    "placeholder",
    "Saved; leave blank to keep",
  );
  await page
    .getByRole("dialog")
    .getByRole("button", { name: "Save Channel" })
    .click();
  // The reading size control is also a status output.
  await expect(
    page.getByRole("status").filter({ hasText: "saved" }),
  ).toBeVisible();
  const saved = (await request("/alerters")).body[0];
  assert.deepEqual(saved.configured, ["url", "secret"]);
  assert.equal(saved.destination.url, "");
  await alerters
    .getByRole("button", { name: "Send a test through Ops webhook" })
    .click();
  await expect.poll(() => received.length).toBe(2);

  // Alerts render with their deliveries and can be resolved.
  const triageOf = (alerts) =>
    JSON.stringify({
      grouped: false,
      groups: [],
      alerts,
      total: alerts.length,
      matching: alerts.length,
      limit: 50,
      offset: 0,
      counts: { open: 1, critical: 1, warning: 0, info: 0 },
      servers: [],
      resources: [],
    });
  let resolved = 0;
  const now = Date.now();
  await page.route(/\/api\/alerts\/triage(\?.*)?$/, (route) =>
    route.fulfill({
      contentType: "application/json",
      body: triageOf([
        {
          id: 41,
          type: "container_state",
          level: "critical",
          environmentId: "e",
          environment: "prod",
          resourceKind: "container",
          resourceId: "e/web",
          resourceName: "web",
          title: "Container web stopped with exit code 1 on prod",
          message: "Exited (1) 2 minutes ago · nginx:1",
          startedAt: new Date(now - 180000).toISOString(),
          resolvedAt: null,
          deliveries: [
            {
              alerter: "Ops webhook",
              event: "open",
              state: "sent",
              attempts: 1,
              error: "",
              sentAt: new Date().toISOString(),
            },
            {
              alerter: "Pager",
              event: "open",
              state: "pending",
              attempts: 2,
              error: "HTTP 503",
              sentAt: null,
            },
          ],
        },
      ]),
    }),
  );
  await page.route(/\/api\/alerts\/41\/resolve$/, (route) => {
    resolved++;
    return route.fulfill({
      contentType: "application/json",
      body: '{"ok":true}',
    });
  });
  await area("Overview");
  await openPage(page, "Alerts");
  await page.getByLabel("Alerts to show").selectOption("all");
  const table = page.getByRole("table", { name: "Alerts" });
  await expect(table).toContainText(
    "Container web stopped with exit code 1 on prod",
  );
  await expect(table).toContainText("Open for 3 min");
  await expect(table.locator(".update-chip.outdated")).toHaveText(
    "Pager · pending",
  );
  await table.getByRole("button", { name: "Resolve" }).click();
  await expect.poll(() => resolved).toBe(1);
  await page.unrouteAll();

  // Settings: who reads logs and inspections.
  await administration().getByRole("button", { name: "Settings" }).click();
  await page.getByRole("tab", { name: "People & Access" }).click();
  await page.getByLabel("Who Can Read Logs").selectOption("viewer");
  await page.getByLabel("Who Can Inspect Containers").selectOption("operator");
  await page
    .getByLabel("Never reveal environment values in inspections")
    .check();
  await page.getByRole("button", { name: "Save settings" }).click();
  // The reading size control is also a status output.
  await expect(
    page.getByRole("status").filter({ hasText: "saved" }),
  ).toBeVisible();
  const general = (await request("/settings")).body;
  assert.equal(general.logsRole, "viewer");
  assert.equal(general.inspectRole, "operator");
  assert.equal(general.maskEnvironment, true);
  await page
    .getByLabel("Never reveal environment values in inspections")
    .uncheck();
  await page.getByRole("button", { name: "Save settings" }).click();
  // The reading size control is also a status output.
  await expect(
    page.getByRole("status").filter({ hasText: "saved" }),
  ).toBeVisible();

  // Containers: logs with search, inspection with reveal, run a command.
  const env = await request("/environments", "POST", {
    name: "fixture-engine",
    endpoint: "unix:///var/run/docker.sock",
    tags: [],
  });
  assert.equal(env.status, 200);
  const id = env.body.id;
  const web = "a".repeat(64);
  const logQueries = [];
  let revealed = false;
  let exec = null;
  let created = null;
  await page.route(new RegExp(`/api/environments/${id}/.*`), (route) => {
    const url = new URL(route.request().url());
    const json = (body) =>
      route.fulfill({
        contentType: "application/json",
        body: JSON.stringify(body),
      });
    if (url.pathname.endsWith("/health"))
      return json({
        name: "fixture",
        version: "28",
        os: "Linux",
        cpus: 2,
        memory: 4e9,
        containers: 1,
        running: 1,
      });
    if (url.pathname.endsWith("/containers/page"))
      return json({
        items: [
          {
            Id: web,
            Names: ["/web"],
            Image: "nginx:1",
            State: "running",
            Status: "Up 1 hour",
            Ports: [],
            Labels: {},
            Created: 1760000000,
          },
        ],
        total: 1,
        offset: 0,
        limit: 50,
        states: { running: 1 },
      });
    if (url.pathname.endsWith("/logs")) {
      logQueries.push(Object.fromEntries(url.searchParams));
      const q = url.searchParams.get("q") ?? "";
      const lines = [
        "2026-10-08T10:00:01Z starting",
        "2026-10-08T10:00:02Z ERROR disk full",
        "2026-10-08T10:00:03Z recovered",
      ].filter((l) => l.toLowerCase().includes(q.toLowerCase()));
      return json({
        logs: lines.map((l) => l + "\n").join(""),
        lines: 3,
        matched: lines.length,
        limited: false,
      });
    }
    if (url.pathname.endsWith("/inspect")) {
      revealed = url.searchParams.get("reveal") === "true";
      return json({
        Id: web,
        Config: { Env: [revealed ? "PASSWORD=hunter2" : "PASSWORD=••••••"] },
      });
    }
    if (url.pathname.endsWith("/containers/review"))
      return json({
        action: "",
        target: [],
        changes: [],
        total: 0,
        hidden: 0,
        prerequisites: [],
        access: [],
        notifies: [],
        effects: [],
        runs: "",
        blocked: false,
      });
    if (
      url.pathname.endsWith("/containers") &&
      route.request().method() === "POST"
    ) {
      created = JSON.parse(route.request().postData());
      return route.fulfill({
        status: 202,
        contentType: "application/json",
        body: JSON.stringify({
          id: "11111111-2222-4333-8444-666666666666",
          state: "pending",
          kind: "container.create",
          label: "limited",
          output: "",
        }),
      });
    }
    if (url.pathname.endsWith("/exec")) {
      exec = JSON.parse(route.request().postData());
      return route.fulfill({
        status: 202,
        contentType: "application/json",
        body: JSON.stringify({
          id: "11111111-2222-4333-8444-555555555555",
          state: "pending",
          kind: "container.exec",
          label: "web",
          output: "",
        }),
      });
    }
    return route.fallback();
  });
  await area("Infrastructure");
  await openPage(page, "Containers");
  await page.getByLabel("Environment").selectOption(id);
  await page
    .getByRole("button", { name: /^Logs of / })
    .first()
    .click();
  const logs = page.getByRole("dialog");
  await expect(logs.locator("pre")).toContainText("ERROR disk full");
  await logs.getByLabel("Search logs").fill("error");
  await expect(logs.locator("pre mark")).toHaveText("ERROR");
  await expect(logs).toContainText("1 of 3 lines match");
  await logs.getByLabel("Lines").selectOption("1000");
  await logs.getByLabel("Time range").selectOption("1h");
  await expect.poll(() => logQueries.at(-1)?.since).toBe("1h");
  assert.equal(logQueries.at(-1).tail, "1000");
  assert.equal(logQueries.at(-1).q, "error");
  assert.equal(logQueries.at(-1).ignoreCase, "true");
  await logs.getByRole("button", { name: "Close dialog" }).click();
  await page
    .getByRole("button", { name: /^More actions for / })
    .first()
    .click();
  await page.getByRole("menuitem", { name: "Inspect", exact: true }).click();
  const inspect = page.getByRole("dialog");
  await expect(inspect).toContainText("Environment values are masked");
  await expect(inspect.locator("pre")).toContainText("PASSWORD=••••••");
  await inspect.getByRole("button", { name: "Reveal values" }).click();
  await expect(inspect.locator("pre")).toContainText("PASSWORD=hunter2");
  assert.equal(revealed, true);
  await inspect.getByRole("button", { name: "Close dialog" }).click();
  await page
    .getByRole("button", { name: /^More actions for / })
    .first()
    .click();
  await page.getByRole("menuitem", { name: "Run a command" }).click();
  const runDialog = page.getByRole("dialog");
  await runDialog.getByLabel(fieldLabel("Command")).fill("df -h | tail -1");
  await runDialog.getByLabel(fieldLabel("User")).fill("root");
  await runDialog.getByRole("button", { name: "Run command" }).click();
  await expect
    .poll(() => exec)
    .toEqual({
      command: "df -h | tail -1",
      shell: true,
      user: "root",
      workdir: "",
    });
  await page
    .getByRole("dialog")
    .getByRole("button", { name: "Close dialog" })
    .click();
  await page.getByRole("button", { name: "Create container" }).first().click();
  const create = page.getByRole("dialog");
  await create.getByLabel(fieldLabel("Name")).fill("limited");
  await create.getByLabel(fieldLabel("Image")).fill("nginx:1");
  await create
    .getByLabel("Additional docker run options")
    .fill(
      "--memory 512m --health-cmd 'curl -f http://localhost/' --cap-drop=ALL",
    );
  await create.getByRole("button", { name: "Review container" }).click();
  await create.getByRole("button", { name: "Create container" }).click();
  await expect
    .poll(() => created?.args)
    .toEqual([
      "--memory",
      "512m",
      "--health-cmd",
      "curl -f http://localhost/",
      "--cap-drop=ALL",
    ]);
  await page
    .getByRole("dialog")
    .getByRole("button", { name: "Close dialog" })
    .click();
  await page.unrouteAll({ behavior: "ignoreErrors" });

  // Mobile layout of the new pages, opened from their workspace areas.
  const desktop = page.viewportSize();
  for (const [target, where, heading] of [
    ["Alerts", "Overview", "Alerts"],
    ["Backups", "Backup & recovery", "Backups"],
  ]) {
    await page.setViewportSize(desktop);
    await area(where);
    await navigation()
      .getByRole("button", { name: target, exact: true })
      .click();
    await page.setViewportSize({ width: 390, height: 844 });
    await page.getByRole("heading", { name: heading, exact: true }).waitFor();
    assert.ok(
      await page.evaluate(
        () => document.documentElement.scrollWidth <= window.innerWidth + 1,
      ),
      target + " overflows on mobile",
    );
  }
  assert.deepEqual(errors, []);
  console.log(
    "Operations browser checks passed: backups (snapshot, download, retention, default procedure, delete), Alerters (webhook with signing, test, secret kept on edit, rules), alert list and resolve, log and inspect access settings, container log search, inspection reveal, command runs, docker run options and mobile layout.",
  );
} finally {
  await browser.close();
  receiver.close();
  server?.kill();
}
