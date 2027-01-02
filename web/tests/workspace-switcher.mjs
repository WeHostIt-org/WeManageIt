// The new header and the workspace switcher in a real browser, no Core
// needed: bundles the whole app, mocks the API and its event stream, and
// checks opening, keys, search, pins, live lines, Needs You, the menus, the
// tour, what a viewer sees, the classic header and the narrow layouts.
//
//   node tests/workspace-switcher.mjs [part of a check's name]
//
// WMI_TEST_OUT chooses where the bundle goes; WMI_TEST_SHOTS, when set, is a
// folder for screenshots.
import { chromium } from "@playwright/test";
import { build } from "esbuild";
import assert from "node:assert/strict";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";

const web = path.join(path.dirname(fileURLToPath(import.meta.url)), "..");
const dir = path.join(
  process.env.WMI_TEST_OUT || os.tmpdir(),
  "wmi-workspace-switcher",
);
fs.mkdirSync(dir, { recursive: true });
const shots = process.env.WMI_TEST_SHOTS;
if (shots) fs.mkdirSync(shots, { recursive: true });
const docs = {
  "SERVERS.md": "# Servers\n\nHow to add a server.\n",
  "README.md": "# WeManageIt\n\nWelcome.\n",
};
await build({
  entryPoints: [path.join(web, "src", "main.tsx")],
  bundle: true,
  outfile: path.join(dir, "main.js"),
  jsx: "automatic",
  define: {
    "process.env.NODE_ENV": '"production"',
    "import.meta.env": '{"PROD":false,"DEV":false,"MODE":"test"}',
  },
  // The page asks for them, as in a build.
  external: ["/fonts/*"],
  loader: {
    ".css": "css",
    ".woff2": "empty",
    ".woff": "empty",
    ".ttf": "empty",
    ".svg": "dataurl",
    ".png": "empty",
  },
  plugins: [
    {
      name: "stubs",
      setup(b) {
        b.onLoad({ filter: /\.worker\.js$/ }, () => ({
          contents:
            "export default class { postMessage() {} terminate() {} addEventListener() {} removeEventListener() {} }",
        }));
        b.onResolve({ filter: /^virtual:wiki-docs$/ }, () => ({
          path: "wiki-docs",
          namespace: "virtual",
        }));
        b.onLoad({ filter: /.*/, namespace: "virtual" }, () => ({
          contents: `export default ${JSON.stringify(docs)};`,
          loader: "js",
        }));
      },
    },
  ],
  logLevel: "error",
});
const html = `<!doctype html><html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width"><title>WeManageIt</title><link rel="stylesheet" href="/main.css"><div id="root"></div><script src="/main.js"></script></html>`;

const browser = await chromium.launch({
  headless: true,
  ...(process.env.WMI_BROWSER_EXECUTABLE
    ? { executablePath: process.env.WMI_BROWSER_EXECUTABLE }
    : { channel: "msedge" }),
});
let failed = 0;
const errors = [];

// ---- A Core with something to say in most workspaces

const minutes = (n) => new Date(Date.now() - n * 60_000).toISOString();
const job = (id, over = {}) => ({
  id,
  sequence: 1,
  kind: "action.run",
  resource: "",
  label: "Rotate logs",
  actor: "ada",
  state: "running",
  cancelRequested: false,
  interrupted: false,
  createdAt: minutes(2),
  startedAt: minutes(2),
  finishedAt: null,
  output: "",
  ...over,
});
function core({ role = "admin", sections = {}, answers = {} } = {}) {
  const c = {
    puts: [],
    sections: {
      hidden: [],
      sidebarCollapsed: false,
      grouped: {},
      panes: {},
      locks: {},
      switcherDefault: "new",
      ...sections,
    },
  };
  const servers = ["edge-01", "edge-02", "db-01"].map((name, i) => ({
    id: "s" + i,
    name: name + ".example.com",
    endpoint: "agent://s" + i,
    tags: [],
    kind: "docker",
  }));
  c.answers = {
    "/auth/status": { setupRequired: false },
    "/me": () => ({
      json: {
        id: "u1",
        username: "ada",
        displayName: "Ada Park",
        role,
        kind: "person",
        sections: c.sections,
      },
    }),
    "/me/sections": (req) => {
      if (req.method() === "PUT") {
        const body = req.postDataJSON();
        c.puts.push(body);
        c.sections = { ...c.sections, ...body };
      }
      return { json: c.sections };
    },
    "/settings": {
      instanceName: "Example Operations",
      refreshSeconds: 60,
      allowContainerRemoval: false,
    },
    "/environments": servers,
    "/environments/s0/health": { state: "connected", version: "28" },
    "/environments/s1/health": { state: "connected", version: "28" },
    "/environments/s2/health": { state: "unreachable", error: "No answer" },
    "/approvals": [
      {
        id: "a1",
        title: "Deploy to edge-02",
        sourceName: "Deploy",
        createdAt: minutes(12),
        canRespond: true,
      },
      {
        id: "a2",
        title: "Rotate a secret",
        sourceName: "Rotate",
        createdAt: minutes(30),
        canRespond: true,
      },
      {
        id: "a3",
        title: "Somebody else's",
        sourceName: "Other",
        createdAt: minutes(30),
        canRespond: false,
      },
    ],
    "/incidents": {
      items: [
        {
          id: "i1",
          number: 7,
          title: "db-01 does not answer",
          triggeredAt: minutes(180),
          resources: [],
          responders: [],
          state: "triggered",
          severity: 2,
        },
      ],
      next: 0,
    },
    "/notifications": (req) => {
      const attention = new URL(req.url()).searchParams.get("attention");
      return {
        json: {
          unread: 4,
          attention: 1,
          levels: { info: 3, warning: 1, critical: 0 },
          types: [],
          nextBefore: 0,
          items:
            attention === "false"
              ? []
              : [
                  {
                    id: 5,
                    alertId: 9,
                    eventId: null,
                    event: "open",
                    type: "alert.disk",
                    level: "warning",
                    title: "Disk nearly full",
                    message: "",
                    link: "",
                    context: "",
                    environment: "edge-01.example.com",
                    createdAt: minutes(50),
                    readAt: null,
                    archivedAt: null,
                  },
                ],
        },
      };
    },
    "/me/notify/preferences": { mutedUntil: null },
    "/jobs": (req) => {
      const states = new URL(req.url()).searchParams.get("state") || "";
      return {
        json: {
          items: states.includes("running")
            ? [
                job("j1", {
                  sequence: 3,
                  progress: { percent: 57, message: "Step 4 of 7", events: 4 },
                }),
                job("j2", { sequence: 2, label: "Prune images" }),
                job("j3", {
                  label: "Update build-01",
                  state: "pending",
                  startedAt: null,
                }),
              ]
            : [],
          nextCursor: 0,
        },
      };
    },
    "/backup-policies": [
      { id: "b1", enabled: true, lastRun: { status: "succeeded" } },
      { id: "b2", enabled: true, lastRun: { status: "partial" } },
    ],
    "/iac/overview": { projects: 3, running: 0, failed24h: 0, recent: [] },
    "/remote/sessions": [],
    "/observe/slos": [{ id: "o1", standing: { state: "healthy" } }],
    "/uptime/overview": {
      counts: { total: 12, up: 12 },
      attention: [],
      maintenance: [],
    },
    "/web-views/boards": [{ id: "w1", name: "Main", items: [] }],
    "/work/my-work": { assigned: [1, 2, 3, 4, 5], watching: [], opened: [] },
    "/websites/sites": [{ id: "x1", name: "Example" }],
    "/plugins": [],
    "/versions": {
      core: "1.0.0",
      update: "available",
      latest: { version: "1.1.0", url: "" },
      coreUpgrade: { eligible: true },
      agentUpgrade: { eligible: false },
      agents: [],
    },
    "/search/commands": { commands: [] },
    "/search": { results: [], groups: [], total: 0 },
    ...answers,
  };
  return c;
}

async function open(
  c,
  { width = 1440, height = 900, theme = "dark", text = 100, hash = "" } = {},
) {
  const context = await browser.newContext({ viewport: { width, height } });
  const page = await context.newPage();
  page.setDefaultTimeout(20000);
  page.setDefaultNavigationTimeout(90000);
  page.asked = [];
  page.on("pageerror", (e) => errors.push(e.message));
  await page.addInitScript(
    ([look, size]) => {
      if (!localStorage.getItem("wmi.appearance"))
        localStorage.setItem("wmi.appearance", JSON.stringify({ theme: look }));
      if (!localStorage.getItem("wmi.recent.u1"))
        localStorage.setItem(
          "wmi.recent.u1",
          JSON.stringify([
            { hash: "Approvals", title: "Approvals", kind: "", at: 2 },
            { hash: "Schedules", title: "Schedules", kind: "", at: 1 },
          ]),
        );
      if (size !== 100)
        addEventListener("load", () =>
          setTimeout(() => {
            document.documentElement.style.fontSize = size + "%";
          }),
        );
      window.EventSource = class {
        constructor() {
          this.readyState = 1;
          setTimeout(() => this.on?.open?.({}), 0);
        }
        addEventListener(type, fn) {
          (this.on ??= {})[type] = fn;
        }
        close() {}
      };
    },
    [theme, text],
  );
  await page.route("http://wmi.test/**", async (route) => {
    const req = route.request();
    const url = new URL(req.url());
    if (url.pathname === "/")
      return route.fulfill({ contentType: "text/html", body: html });
    if (url.pathname === "/main.js" || url.pathname === "/main.css")
      return route.fulfill({
        contentType: url.pathname.endsWith("js")
          ? "text/javascript"
          : "text/css",
        body: fs.readFileSync(path.join(dir, url.pathname.slice(1)), "utf8"),
      });
    if (url.pathname.startsWith("/fonts/"))
      return route.fulfill({
        body: fs.readFileSync(path.join(web, "public", url.pathname)),
      });
    const at = url.pathname.replace(/^\/api/, "");
    page.asked.push(`${req.method()} ${at}`);
    let a = c.answers[at];
    if (typeof a === "function") a = await a(req);
    else if (a !== undefined) a = { json: a };
    return route
      .fulfill(a ?? { status: 404, json: { error: "Not found" } })
      .catch(() => {});
  });
  await page.goto("http://wmi.test/" + (hash || "#Servers"));
  await page.locator(".app-shell").waitFor();
  return page;
}
const only = process.argv[2] ?? "";
async function check(name, fn) {
  if (!name.includes(only)) return;
  try {
    await fn();
    console.log("ok  ", name);
  } catch (e) {
    failed++;
    console.error("FAIL", name, "\n    ", e.stack);
    if (shots)
      for (const c of browser.contexts())
        for (const p of c.pages())
          await p
            .screenshot({ path: path.join(shots, "failed.png") })
            .catch(() => {});
  } finally {
    for (const c of browser.contexts()) await c.close();
  }
}
const button = (scope, name, exact = true) =>
  scope.getByRole("button", { name, exact });
const shot = async (page, name) => {
  if (!shots) return;
  await page.waitForTimeout(600);
  await page.screenshot({ path: path.join(shots, name + ".png") });
};
const dialogOf = (p) => p.getByRole("dialog", { name: "Where To?" });
const focused = (p) =>
  p.evaluate(() => {
    const e = document.activeElement;
    return (
      e?.getAttribute("aria-label") ||
      e?.querySelector("strong")?.textContent.trim() ||
      e?.textContent.trim()
    );
  });
async function openSwitcher(p) {
  await p.locator(".head-area").click();
  await dialogOf(p).waitFor();
  return dialogOf(p);
}
// Nothing in scope sticks out past the window's sides.
async function fits(page, scope) {
  const past = await page.evaluate((s) => {
    const w = innerWidth + 1;
    return [...document.querySelectorAll(s + ", " + s + " *")]
      .filter((e) => {
        const r = e.getBoundingClientRect(),
          style = getComputedStyle(e);
        return (
          r.width > 1 &&
          (r.right > w || r.left < -1) &&
          style.visibility !== "hidden" &&
          e.checkVisibility() &&
          !e.closest(".sr-only")
        );
      })
      .map((e) => e.outerHTML.slice(0, 100));
  }, scope);
  assert.deepEqual(past, []);
}

// ---- The switcher

for (const theme of ["dark", "light"])
  await check(
    `The switcher opens with everything in it (${theme})`,
    async () => {
      const p = await open(core(), { theme });
      await p.getByText("Ctrl K").waitFor();
      await shot(p, `header-${theme}`);
      const d = await openSwitcher(p);
      for (const g of [
        "Start Here",
        "Run",
        "Protect",
        "Watch",
        "Publish",
        "Team",
        "Connect",
      ])
        await d
          .getByRole("heading", { name: new RegExp("^" + g + " ") })
          .waitFor();
      // The line under each comes from Core's answers.
      for (const line of [
        "1 of 3 servers offline",
        "2 approvals waiting for you",
        "1 backup partly failed",
        "3 projects",
        "No sessions open",
        "1 SLO within budget",
        "All 12 monitors up",
        "1 open incident",
        "4 unread",
        "1 website",
        "1 board",
        "5 issues assigned to you",
        "No plugins yet",
      ])
        await d.getByText(line, { exact: true }).waitFor();
      assert.equal(await focused(p), "Search the workspace");
      const here = d.locator('.area-tile[aria-current="true"]');
      assert.match(await here.innerText(), /Infrastructure\s+You Are Here/);
      // Beside them.
      await d.getByText("Deploy to edge-02, Rotate a secret").waitFor();
      assert.equal(await d.getByText("Somebody else's").count(), 0);
      await d.getByText("db-01 does not answer").waitFor();
      await d.getByText("Disk nearly full").waitFor();
      await d.getByRole("heading", { name: "Running Now" }).waitFor();
      await d.getByText("Rotate logs").waitFor();
      await d.getByText("Running 57% · Step 4 of 7").waitFor();
      // Every row there has the same shape, and none that runs warns.
      const rows = await d
        .locator(".area-side ul.need-list > li")
        .evaluateAll((all) =>
          all.map((li) => {
            const row = li.firstElementChild,
              x = (s) => row.querySelector(s)?.getBoundingClientRect();
            return {
              text: row.querySelector(".need-text").firstChild.textContent,
              parts: [...row.children].map((e) => e.className || e.tagName),
              icon: Math.round(x(".need-icon").left),
              title: Math.round(x(".need-text").left),
              end: Math.round(x("time")?.right ?? 0),
              lines: row.querySelectorAll("small").length,
              spinner: !!row.querySelector(".spinner"),
              bar: row.querySelector("progress")?.value,
              warn: !!row.querySelector(".warn"),
            };
          }),
        );
      const timed = rows.filter((r) => !["Docs", "Wiki"].includes(r.text));
      assert.equal(timed.length, 6);
      for (const r of timed) {
        assert.deepEqual(r.parts, ["need-icon", "need-text", "TIME"], r.text);
        assert.equal(r.lines, 1, r.text);
        assert.equal(r.warn, r.text === "Disk nearly full", r.text);
        assert.equal(
          r.spinner,
          ["Rotate logs", "Prune images"].includes(r.text),
          r.text,
        );
        assert.equal(r.bar, r.text === "Rotate logs" ? 57 : undefined);
      }
      for (const k of ["icon", "title"])
        assert.equal(new Set(rows.map((r) => r[k])).size, 1, k);
      assert.equal(new Set(timed.map((r) => r.end)).size, 1);
      await d.getByText("Infrastructure as Code", { exact: true }).waitFor();
      assert.deepEqual(
        await d.locator(".area-hints > span").allTextContents(),
        ["↑↓ Move", "Enter Open", "Esc Close"],
      );
      const foot = d.locator(".area-foot");
      for (const name of [
        "Account",
        "Accessibility",
        theme === "dark" ? "Use Light Theme" : "Use Dark Theme",
        "Settings",
        "Sign Out",
      ])
        await button(foot, name).waitFor();
      await fits(p, ".area-dialog");
      await shot(p, `switcher-${theme}`);
    },
  );

for (const width of [1920, 1440, 1280, 1100, 900, 768, 375])
  await check(`Tiles fill every row at ${width}px`, async () => {
    const p = await open(core(), { width });
    const d = await openSwitcher(p);
    const groups = await d.locator(".area-tiles").evaluateAll((all) =>
      all.map((g) => {
        const box = g.getBoundingClientRect(),
          rows = {};
        for (const c of g.children) {
          const r = c.getBoundingClientRect();
          (rows[Math.round(r.top)] ??= []).push(r);
        }
        return Object.values(rows).map((r) => ({
          n: r.length,
          gap: Math.round(box.right - r.at(-1).right),
        }));
      }),
    );
    assert.equal(groups.length, 7);
    for (const rows of groups) {
      for (const r of rows) assert.ok(Math.abs(r.gap) <= 1, "a gap: " + r.gap);
      // One alone only in a single column, or as an odd one across two.
      const total = rows.reduce((n, r) => n + r.n, 0);
      if (total % 2 === 0) assert.equal(new Set(rows.map((r) => r.n)).size, 1);
    }
    await shot(p, `tiles-${width}`);
  });

await check("Ctrl+K opens and closes, Escape steps back", async () => {
  const p = await open(core());
  await p.locator(".head-area").focus();
  await p.keyboard.press("Control+k");
  const d = dialogOf(p);
  await d.waitFor();
  await p.keyboard.press("Control+k");
  await d.waitFor({ state: "hidden" });
  assert.equal(await focused(p), "Workspace area: Infrastructure");
  await p.keyboard.press("/");
  await d.waitFor();
  await p.keyboard.type("backup");
  await d.getByRole("option", { name: "Backup & Recovery" }).waitFor();
  await p.keyboard.press("Escape");
  assert.equal(await d.getByRole("combobox").inputValue(), "");
  await d.getByRole("heading", { name: /^Run / }).waitFor();
  await p.keyboard.press("Escape");
  await d.waitFor({ state: "hidden" });
  // The rest of the page is out of reach while it is open.
  await openSwitcher(p);
  for (let i = 0; i < 80; i++) await p.keyboard.press("Tab");
  assert.ok(
    await p.evaluate(
      () =>
        document.activeElement === document.body ||
        !!document.activeElement.closest(".area-dialog"),
    ),
  );
});

await check("Arrow keys walk the workspaces", async () => {
  const p = await open(core());
  const d = await openSwitcher(p);
  await d.getByText("1 open incident", { exact: true }).waitFor();
  await p.keyboard.press("ArrowDown");
  assert.match(await focused(p), /^Approvals/);
  await p.keyboard.press("ArrowDown");
  assert.match(await focused(p), /^Dashboard/);
  await p.keyboard.press("ArrowRight");
  assert.match(await focused(p), /^Overview/);
  await p.keyboard.press("ArrowUp");
  await p.keyboard.press("ArrowUp");
  assert.equal(await focused(p), "Search the workspace");
  await p.keyboard.press("ArrowUp");
  assert.match(await focused(p), /^Integrations/);
  await p.keyboard.press("Enter");
  await d.waitFor({ state: "hidden" });
  await button(p, "Workspace area: Integrations").waitFor();
});

await check("Search finds workspaces, pages and docs", async () => {
  const p = await open(core());
  const d = await openSwitcher(p);
  await p.keyboard.type("incident");
  const options = d.getByRole("option");
  await options.first().waitFor();
  assert.match(await options.first().innerText(), /^Incidents/);
  await d.getByText("Workspaces", { exact: true }).waitFor();
  await shot(p, "search");
  await p.keyboard.press("Enter");
  await d.waitFor({ state: "hidden" });
  await button(p, "Workspace area: Incidents").waitFor();
  // Another search box hands its query over.
  await p.evaluate(() =>
    window.dispatchEvent(
      new CustomEvent("wmi:search-everything", { detail: "schedules" }),
    ),
  );
  await d.waitFor();
  assert.equal(await d.getByRole("combobox").inputValue(), "schedules");
});

await check("A pin is kept on the account, in both places", async () => {
  const c = core();
  const p = await open(c);
  const d = await openSwitcher(p);
  await d.locator(".area-cell", { hasText: "Observe" }).hover();
  await button(d, "Pin Observe").click();
  await d.getByRole("heading", { name: /^Pinned / }).waitFor();
  assert.equal(await button(d, "Unpin Observe").count(), 2);
  await p.waitForFunction(() => true);
  assert.deepEqual(c.puts.at(-1).pinnedAreas, ["observe"]);
  await button(d, "Unpin Observe").first().click();
  assert.equal(await d.getByRole("heading", { name: /^Pinned / }).count(), 0);
  assert.equal(await focused(p), "Search the workspace");
  await p.waitForTimeout(200);
  assert.deepEqual(c.puts.at(-1).pinnedAreas, []);
});

await check("A viewer sees only their own, and no guesses", async () => {
  const c = core({
    role: "viewer",
    sections: { hidden: ["observe"] },
    answers: {
      "/uptime/overview": () => ({ status: 500, json: { error: "x" } }),
    },
  });
  const p = await open(c);
  const d = await openSwitcher(p);
  await d.getByText("5 issues assigned to you").waitFor();
  assert.equal(
    await d.locator(".area-tile", { hasText: "Observe" }).count(),
    0,
  );
  assert.equal(await d.getByText(/monitors? up/).count(), 0);
  assert.equal(await d.getByText(/partly failed|plugins/).count(), 0);
  // Core is not asked what a viewer may not read.
  assert.ok(!p.asked.includes("GET /backup-policies"));
  assert.ok(!p.asked.includes("GET /observe/slos"));
  assert.ok(!p.asked.includes("GET /versions"));
  assert.equal(
    await d.getByRole("heading", { name: "Running Now" }).count(),
    0,
  );
});

await check("Every workspace an operator is offered opens", async () => {
  const p = await open(core({ role: "operator" }));
  let d = await openSwitcher(p);
  const total = await d.locator(".area-tile").count();
  assert.ok(total > 5, total + " tiles");
  for (let i = 0; i < total; i++) {
    if (i) d = await openSwitcher(p);
    const tile = d.locator(".area-tile").nth(i);
    const name = (await tile.locator("strong").innerText())
      .replace("You Are Here", "")
      .trim();
    await tile.click();
    await d.waitFor({ state: "hidden" });
    // Not sent back to the home page.
    await p.waitForTimeout(150);
    assert.equal(
      await p.locator(".head-area").getAttribute("aria-label"),
      "Workspace area: " + name,
    );
    // The App Catalog is for administrators; offered here, it led home.
    assert.equal(
      await p.locator(".sidebar").getByText("App Catalog").count(),
      0,
      name,
    );
  }
});

// ---- The header

await check("The header's menus reach everything", async () => {
  const p = await open(core());
  const bell = p.getByLabel(/^Needs You: 3\. Notifications: 4 unread/);
  await bell.click();
  await p.locator(".inbox-needs").getByText("db-01 does not answer").waitFor();
  await p.getByRole("tab", { name: /^Unread/ }).waitFor();
  await shot(p, "bell");
  await p.keyboard.press("Escape");
  await p.getByLabel("Your executions, 3 running").click();
  await p.getByRole("heading", { name: "Running Now" }).waitFor();
  await shot(p, "running");
  await p.keyboard.press("Escape");
  await button(p, "Help, with an update to see").click();
  const help = p.getByRole("group", { name: /^Help/ });
  await help.getByText("Update available: 1.1.0").waitFor();
  for (const item of [
    "Docs and Wiki",
    "Help for This Page",
    "Show Explanations",
    "Take the Tour",
    "Keyboard Shortcuts",
  ])
    await help.getByText(item).waitFor();
  await shot(p, "help");
  await help.getByText("Keyboard Shortcuts").click();
  const keys = p.getByRole("dialog", { name: "Keyboard Shortcuts" });
  await keys.waitFor();
  await shot(p, "shortcuts");
  await p.keyboard.press("Escape");
  await keys.waitFor({ state: "hidden" });
  await button(p, "Account: Ada Park").click();
  const me = p.getByRole("group", { name: "Account: Ada Park" });
  for (const item of [
    "Account Settings",
    "Sign-In and Security",
    "Accessibility",
    "Use Light Theme",
    "Use Classic Header",
    "Sign Out",
  ])
    await me.getByText(item).waitFor();
  await shot(p, "account");
  await p.keyboard.press("Escape");
  assert.equal(await focused(p), "Account: Ada Park");
  await button(p, "Quick Access").click();
  await p.locator(".qa-panel").waitFor();
  await p.keyboard.press("Escape");
  await button(p, "Add Environment").first().waitFor();
});

for (const theme of ["light", "dark"])
  for (const width of [1440, 375])
    await check(
      `Accessibility in both menus, ${theme}, ${width}px`,
      async () => {
        const p = await open(core(), { width, theme });
        const panel = p.getByRole("dialog", { name: "Accessibility" });
        const inside = async () => {
          await panel.waitFor();
          await p.waitForTimeout(300);
          const box = await panel.boundingBox(),
            size = p.viewportSize();
          assert.ok(
            box.x >= 0 &&
              box.y >= 0 &&
              box.x + box.width <= size.width &&
              box.y + box.height <= size.height,
            JSON.stringify(box),
          );
        };
        const d = await openSwitcher(p);
        const opener = button(d.locator(".area-foot"), "Accessibility");
        await opener.click();
        await inside();
        assert.equal(await focused(p), "Close");
        await shot(p, `accessibility-switcher-${theme}-${width}`);
        // A setting applies at once.
        await button(panel, "Largest").click();
        assert.equal(
          await button(panel, "Largest").getAttribute("aria-pressed"),
          "true",
        );
        await inside();
        await button(panel, "Reset").click();
        // Escape closes the panel only; the switcher stays.
        await p.keyboard.press("Escape");
        await panel.waitFor({ state: "detached" });
        assert.ok(await d.isVisible());
        assert.equal(await focused(p), "Accessibility");
        // The button closes what it opened.
        if (width > 800) {
          await opener.click();
          await panel.waitFor();
          await opener.click();
          await panel.waitFor({ state: "detached" });
        }
        // Closing the switcher closes it too.
        await opener.click();
        await panel.waitFor();
        await p.keyboard.press("Control+k");
        await d.waitFor({ state: "hidden" });
        await panel.waitFor({ state: "detached" });
        await openSwitcher(p);
        assert.equal(await panel.count(), 0);
        await opener.click();
        await button(panel, "Open Account Settings").click();
        await d.waitFor({ state: "hidden" });
        await p
          .getByRole("heading", { name: "Appearance & Reading" })
          .waitFor();
        // And from the account menu.
        await button(p, "Account: Ada Park").click();
        await p
          .getByRole("group", { name: "Account: Ada Park" })
          .getByText("Accessibility")
          .click();
        await inside();
        await shot(p, `accessibility-account-${theme}-${width}`);
        if (width > 800) {
          await p.mouse.click(200, 500);
          await panel.waitFor({ state: "detached" });
        }
      },
    );

// ---- The sidebar's map, the menu of pages, the Compose file notice

await check("The sidebar maps every workspace", async () => {
  const p = await open(core());
  const map = p.locator(".nav-map");
  const box = map.getByRole("searchbox", { name: "Filter Pages" });
  // The current workspace's pages are above it, so it is not listed twice.
  assert.equal(
    await map
      .locator("summary")
      .filter({ hasText: /^Infrastructure$/ })
      .count(),
    0,
  );
  assert.ok((await map.locator("summary").count()) > 12);
  // By keyboard: into the first group, open it, on to a page.
  await box.focus();
  await p.keyboard.press("ArrowDown");
  assert.equal(await focused(p), "Dashboard");
  await p.keyboard.press("Enter");
  await button(map, "Manage Dashboards").waitFor();
  await p.keyboard.press("Tab");
  await p.keyboard.press("Tab");
  assert.equal(await focused(p), "Manage Dashboards");
  await shot(p, "sidebar-map");
  // An open group stays open here on the next visit.
  await p.reload();
  await button(map, "Manage Dashboards").waitFor();
  // The filter looks in every workspace, by keyword too.
  await box.fill("sbom");
  await map.getByText("Security & Access", { exact: true }).waitFor();
  await button(map, "Software").waitFor();
  // What it found is in the window, under the box.
  const seen = await button(map, "Software").boundingBox();
  assert.ok(seen.y > 60 && seen.y + seen.height < 900, String(seen.y));
  assert.equal(await button(map, "Manage Dashboards").count(), 0);
  await shot(p, "sidebar-map-filter");
  await box.fill("no such page");
  await map.getByText("No page has that name.").waitFor();
  await box.fill("schedules");
  await p.keyboard.press("Enter");
  await p.waitForFunction(() => location.hash === "#Schedules");
  assert.equal(await box.inputValue(), "");
  await box.fill("x");
  await p.keyboard.press("Escape");
  assert.equal(await box.inputValue(), "");
});

await check("# lists every page by workspace", async () => {
  const p = await open(core());
  await p.keyboard.press("Control+k");
  const d = dialogOf(p);
  await d.getByRole("combobox").fill("#");
  const pages = d.getByRole("listbox").getByRole("option");
  await pages.first().waitFor();
  assert.ok((await pages.count()) > 100, "every page is listed");
  await d.getByRole("group", { name: "Observe" }).waitFor();
  await d.getByRole("combobox").fill("# compose stacks");
  await pages.filter({ hasText: "Compose Stacks" }).first().waitFor();
  await p.keyboard.press("Enter");
  await p.waitForFunction(() => /Compose/.test(location.hash));
});

await check("Search folds its detail levels under Advanced", async () => {
  const p = await open(core());
  await p.keyboard.press("Control+k");
  const d = dialogOf(p);
  await d.getByRole("combobox").fill("server");
  const advanced = d.locator(".search-detail > summary");
  assert.match(await advanced.innerText(), /^Advanced\s+Detail: Minimal/);
  const level = d.getByRole("radio", { name: "Detailed" });
  assert.equal(await level.isVisible(), false);
  assert.equal(await button(d, "Choose Items").isVisible(), false);
  await advanced.click();
  await level.waitFor();
  await button(d, "Choose Items").click();
  await d.getByText("Every Result").waitFor();
  await shot(p, "search-advanced");
});

for (const switcher of ["new", "classic"])
  await check(
    `The Compose file notice waits a week (${switcher})`,
    async () => {
      let refused = false;
      const versions = {
        core: "1.0.0",
        update: "current",
        latest: { version: "1.0.0", url: "" },
        coreUpgrade: { eligible: false },
        agentUpgrade: { eligible: false },
        agents: [],
        valkeyNotice: {
          container: "wmi-valkey-1",
          file: "",
          service: "x",
          acknowledgedUntil: null,
        },
      };
      const p = await open(
        core({
          sections: { switcher },
          answers: {
            "/versions": () => ({ json: versions }),
            // Refused once, then kept on the account.
            "/versions/valkey-notice/acknowledge": () => {
              if (!refused) {
                refused = true;
                return { status: 500, json: { error: "No" } };
              }
              const acknowledgedUntil = new Date(
                Date.now() + 7 * 86400000,
              ).toISOString();
              versions.valkeyNotice.acknowledgedUntil = acknowledgedUntil;
              return { json: { acknowledgedUntil } };
            },
          },
        }),
      );
      const notice = button(p, "Add Valkey to Your Compose File");
      await notice.waitFor();
      if (switcher === "new") {
        await notice.click();
        await shot(p, "compose-notice");
      }
      const acknowledge =
        switcher === "new"
          ? p.getByText("Acknowledge for 7 Days")
          : button(p, "Acknowledge for 7 Days");
      await acknowledge.click();
      // One that was not saved says so, and the notice stays.
      await p.getByText("Could Not Be Saved, Try Again").waitFor();
      await acknowledge.click();
      await notice.waitFor({ state: "hidden" });
      await p.reload();
      await p.locator(".app-shell").waitFor();
      await p.waitForTimeout(800);
      assert.equal(await notice.count(), 0);
      // Core says when the seven days are over.
      versions.valkeyNotice.acknowledgedUntil = null;
      await p.reload();
      await notice.waitFor();
    },
  );

await check(
  "Security opens on its posture, sign-in is in the account",
  async () => {
    const p = await open(
      core({
        answers: {
          "/authentication/security-summary": {
            findings: ["2 administrators have no second factor"],
          },
          "/firewall": { reading: 3, unavailable: 0, conflicts: 0 },
          "/fim": { servers: [], changes24h: 0, stopped: false },
          "/cases": [],
          "/me/security": {
            localPassword: true,
            totp: false,
            passkey: false,
            recoveryRemaining: 0,
            passkeys: [],
            identities: [],
            providers: [],
          },
          "/me/api-keys": [],
          "/me/sessions": [],
        },
      }),
      { hash: "#Security" },
    );
    const posture = p.getByRole("region", { name: "Security Posture" });
    await posture.getByText("2 administrators have no second factor").waitFor();
    await posture.getByText("Read on 3 servers").waitFor();
    await posture.getByText("Not on for any server").waitFor();
    await posture.getByText("No open Cases").waitFor();
    // A part that cannot be read says so.
    await button(posture, "Retry").first().waitFor();
    await shot(p, "security-overview");
    await p.getByRole("link", { name: "Open Sign-In and Security" }).click();
    await p.getByRole("heading", { name: "Sign-In and Security" }).waitFor();
    await p
      .getByRole("heading", { name: "Passkeys as a Second Factor" })
      .waitFor();
    await shot(p, "sign-in-settings");
    assert.match(new URL(p.url()).hash, /^#settings\/account/);
  },
);

await check("Help for This Page opens the page's documentation", async () => {
  const p = await open(core());
  await button(p, "Help, with an update to see").click();
  await p.getByText("Help for This Page").click();
  await p.waitForFunction(() => location.hash.startsWith("#wiki"));
  const crumbs = p.getByRole("navigation", { name: "You Are Here" });
  assert.match(await crumbs.innerText(), /Wiki/);
});

await check("A Stack is named in the breadcrumb, never by its ID", async () => {
  const id = "541d64bf-2075-4e5e-b34d-c4c301bd97c4";
  let release;
  const loaded = new Promise((r) => (release = r));
  const stack = {
    id,
    name: "shop",
    // db-01 does not answer.
    environmentId: "s2",
    environment: "db-01.example.com",
    version: 1,
    updatedAt: minutes(5),
    services: [],
    configuration: { source: "inline" },
  };
  const p = await open(
    core({
      answers: { "/stacks": () => loaded.then(() => ({ json: [stack] })) },
    }),
    { hash: `#stack/${id}/overview` },
  );
  const crumbs = p.getByRole("navigation", { name: "You Are Here" });
  await crumbs.getByText("Stack", { exact: true }).waitFor();
  const shown = async () => (await crumbs.innerText()) + (await p.title());
  assert.ok(!(await shown()).includes(id));
  release();
  await crumbs.getByText("shop", { exact: true }).waitFor();
  assert.ok(!(await shown()).includes(id));
  assert.match(await p.title(), /^shop /);
});

await check("A Stack that cannot be read is called Stack", async () => {
  const id = "541d64bf-2075-4e5e-b34d-c4c301bd97c4";
  const p = await open(
    core({
      answers: {
        "/stacks": () => ({ status: 502, json: { error: "No answer" } }),
      },
    }),
    { hash: `#stack/${id}/overview` },
  );
  const crumbs = p.getByRole("navigation", { name: "You Are Here" });
  await crumbs.getByText("Stack", { exact: true }).waitFor();
  await p.waitForTimeout(500);
  assert.ok(!(await crumbs.innerText()).includes(id));
  assert.ok(!(await p.title()).includes(id));
});

// The app's own tour, also while Core has not said how far the person is.
for (const width of [1440, 390])
  await check(`The main tour walks the header at ${width}px`, async () => {
    const p = await open(core(), { width });
    if (width > 500) await button(p, "Help, with an update to see").click();
    else await button(p, "Account: Ada Park").click();
    await p.getByText("Take the Tour").locator("visible=true").click();
    const card = p.locator(".tour-card");
    const titles = [];
    for (;;) {
      titles.push(await card.getByRole("heading").innerText());
      if (titles.at(-1) === "Notifications and open incidents")
        await shot(p, "tour-bell-" + width);
      const next = button(card, "Next");
      if (!(await next.count())) break;
      const before = titles.at(-1);
      await next.click();
      await p.waitForFunction(
        (was) =>
          document.querySelector(".tour-card :is(h1, h2, h3)")?.textContent !==
          was,
        before,
      );
    }
    console.log("     ", titles.join(" | "));
    // The bell is in both headers, so its step is too.
    assert.ok(
      titles.includes("Notifications and open incidents"),
      titles.join(", "),
    );
    assert.equal(titles[0], "Everything has a workspace");
    assert.equal(titles.at(-1), "Going deeper");
    // On a phone, Quick Access and Help are in the account menu.
    assert.equal(titles.length, 8, titles.join(", "));
    await button(card, "Done").click();
    await card.waitFor({ state: "hidden" });
  });

await check("Help has getting started when Core keeps it", async () => {
  const started = {
    enabled: true,
    showWelcome: false,
    setup: false,
    goals: [],
    hints: false,
    checklist: {
      items: [
        { key: "server", state: "done", detected: true },
        { key: "backup", state: "open", detected: false },
      ],
      finished: 1,
      total: 2,
      dismissed: false,
    },
    tours: {},
    news: true,
    showNews: false,
    requireTour: false,
    message: "",
    links: [],
    hiddenCards: [],
  };
  const p = await open(core({ answers: { "/me/onboarding": started } }));
  const help = p.getByRole("group", { name: /^Help/ });
  // An item's name goes on with its second line.
  const entry = (name) =>
    help
      .getByRole("button")
      .or(help.getByRole("link"))
      .filter({ hasText: name });
  await button(p, "Help, with an update to see").click();
  for (const item of [
    "Welcome Page",
    "Take the Tour",
    "Version and Updates",
    "Docs and Wiki",
  ])
    await entry(item).waitFor();
  assert.equal(await entry("What's New").count(), 1);
  await shot(p, "help-started");
  // The app's own tour, at the new header's workspace button.
  await help.getByText("Take the Tour").click();
  await p
    .getByRole("heading", { name: "Everything has a workspace" })
    .waitFor();
  await shot(p, "tour-started");
  await p.keyboard.press("Escape");
  await button(p, "Help, with an update to see").click();
  await entry("Welcome Page").click();
  await p.waitForFunction(() => location.hash === "#Welcome");
  // Its commands are in the switcher's search.
  await p.keyboard.press("Control+k");
  await p.getByLabel("Search the workspace").fill("> tour");
  await shot(p, "tour-command");
  await p.getByRole("option", { name: "Start Tour: The App" }).waitFor();
});

await check("The classic header comes back, and is kept", async () => {
  const c = core();
  const p = await open(c);
  await button(p, "Account: Ada Park").click();
  await p.getByText("Use Classic Header").click();
  await p.locator("header.topbar").waitFor();
  assert.equal(c.puts.at(-1).switcher, "classic");
  assert.equal(await p.locator(".app-header").count(), 0);
  await p.locator(".sidebar .brand").waitFor();
  await p.getByRole("button", { name: /Workspace area:/ }).click();
  await p
    .getByRole("navigation", { name: "Workspace areas" })
    .getByRole("button", { name: /^Automation/ })
    .waitFor();
  await p.keyboard.press("Escape");
  await p.keyboard.press("Control+k");
  await p.getByRole("dialog", { name: "Search" }).waitFor();
  await p.keyboard.press("Escape");
  await shot(p, "classic");
  // And back, in Settings.
  await p.goto("http://wmi.test/#settings/account?card=switcher");
  await p.getByLabel("Header and Switcher").selectOption("new");
  await p.locator(".app-header").waitFor();
  await shot(p, "setting");
  assert.equal(c.puts.at(-1).switcher, "new");
});

await check("The instance's choice counts until a person chooses", async () => {
  const p = await open(core({ sections: { switcherDefault: "classic" } }));
  await p.locator("header.topbar").waitFor();
  await p.context().close();
  const q = await open(
    core({ sections: { switcherDefault: "classic", switcher: "new" } }),
  );
  await q.locator(".app-header").waitFor();
});

await check(
  "The sidebar starts under the header and stays when it scrolls away",
  async () => {
    const p = await open(core(), { height: 500 });
    const top = () =>
      p.evaluate(() => [
        Math.round(
          document.querySelector(".sidebar").getBoundingClientRect().top,
        ),
        Math.max(
          0,
          Math.round(
            document.querySelector(".app-header").getBoundingClientRect()
              .bottom,
          ),
        ),
      ]);
    const [side, head] = await top();
    assert.ok(head >= 60 && Math.abs(side - head) <= 1, `${side} and ${head}`);
    await p.evaluate(() => {
      document.querySelector("main").style.minHeight = "3000px";
      scrollTo(0, 400);
    });
    await p.waitForTimeout(200);
    assert.deepEqual(await top(), [side, 0]);
  },
);

// ---- Narrow and large

for (const [width, height, text] of [
  [1100, 800, 100],
  [768, 1024, 100],
  [375, 812, 100],
  [320, 640, 100],
  [320, 640, 200],
  [1280, 720, 200],
])
  await check(`Fits ${width}px at ${text}% text`, async () => {
    const p = await open(core(), { width, height, text });
    await p.getByLabel(/^Needs You: 3/).waitFor();
    await p.waitForTimeout(300);
    await fits(p, ".app-header");
    await shot(p, `header-${width}-${text}`);
    await button(p, "Account: Ada Park").click();
    await fits(p, ".head-panel");
    if (width < 700)
      for (const item of ["Quick Access", "Docs and Wiki", "What's New"])
        await p.locator(".head-narrow").getByText(item).waitFor();
    await shot(p, `account-${width}-${text}`);
    if (width < 700) {
      // Quick Access opens from there although its button is hidden.
      await p.locator(".head-narrow").getByText("Quick Access").click();
      await p.locator(".qa-panel").waitFor();
      await fits(p, ".qa-panel");
    }
    await p.keyboard.press("Escape");
    await p.getByLabel(/^Needs You: 3/).click();
    await p.locator(".inbox-needs").getByText("Needs You").waitFor();
    await shot(p, `bell-${width}-${text}`);
    await fits(p, ".notification-inbox[open] > .inbox-popover");
    await p.keyboard.press("Escape");
    const d = await openSwitcher(p);
    await fits(p, ".area-dialog");
    await shot(p, `switcher-${width}-${text}`);
    const last = d.locator(".area-tile").last();
    await last.scrollIntoViewIfNeeded();
    await last.click();
    await d.waitFor({ state: "hidden" });
  });

assert.deepEqual(errors, []);
await browser.close();
if (failed) {
  console.error(`${failed} check(s) failed.`);
  process.exit(1);
}
console.log("All workspace switcher and header checks passed.");
