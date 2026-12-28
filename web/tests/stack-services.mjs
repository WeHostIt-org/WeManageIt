// An open Compose Stack and the header's executions, in a real browser, no
// Core needed: bundles the pages, mocks the API and its event stream, and
// checks the services list (30 and more, 320px, 200% text), Restart, the
// address of the open Stack, stars, lone last words, the .env editor's colours, the drift marker, and that an execution whose
// window was closed still says when it finishes.
//
//   node tests/stack-services.mjs [part of a check's name]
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
  "wmi-stack-services",
);
fs.mkdirSync(dir, { recursive: true });
const shots = process.env.WMI_TEST_SHOTS;
if (shots) fs.mkdirSync(shots, { recursive: true });
const entry = path.join(dir, "page.tsx");
const src = (p) => JSON.stringify(path.join(web, "src", p).replace(/\\/g, "/"));
fs.writeFileSync(
  entry,
  `
import { createRoot } from "react-dom/client";
import { useState } from "react";
import { ConfirmHost } from ${src("components/ConfirmDialog")};
import { setCacheScope } from ${src("lib/pagecache")};
import AccountActions from ${src("components/AccountActions")};
import { ExecutionWatch } from ${src("modules/jobs/RunningExecutions")};
import { useHeaderFit } from ${src("components/headerFit")};
import Stacks from ${src("modules/stacks/Stacks")};
import QuickAccessMenu from ${src("components/QuickAccessMenu")};
import { setQuickAccess } from ${src("lib/quickaccess")};
import { setOfferedPages } from ${src("lib/sections")};
setQuickAccess({ items: [], limit: 100, recent: 5 });
setOfferedPages(["Compose stacks"]);
setCacheScope("u1:admin");
const no = () => {};
const params = new URLSearchParams(location.search);
const user = { id: "u1", username: "ada", role: params.get("role") || "admin" };
const servers = [{ id: "s1", name: "edge", endpoint: "agent://s1", tags: [], kind: "docker" }];
function App() {
  const [page, setPage] = useState("stacks"), [bar, setBar] = useState(null);
  useHeaderFit(bar);
  return (
    <div className="app-shell"><div className="main-shell" data-width="full" style={{ marginLeft: 0 }}>
      <header className="topbar" ref={setBar}>
        <QuickAccessMenu userId="u1" />
        <AccountActions user={user} refreshSeconds={30} onSecurity={no} onReading={no} onAlerts={no}
          onSettings={no} onEvents={no} onLogout={no} onExecutions={() => setPage("executions")} wikiOpen={false} />
      </header>
      <main id="main-content">
        <button onClick={() => setPage("other")}>Another Page</button>
        <p className="muted" id="prose" style={{ width: 300 }}>Words of a sentence that ends on one more short line of its own.</p>
        {page === "stacks" ? <Stacks environments={servers} onTerminal={no} onOpen={no} /> : <h1>{page}</h1>}
      </main>
    </div>
    {user.role === "admin" && <ExecutionWatch user={user} />}
    <ConfirmHost /></div>
  );
}
createRoot(document.getElementById("root")).render(<App />);
`,
);
await build({
  entryPoints: [entry],
  bundle: true,
  outfile: path.join(dir, "page.js"),
  jsx: "automatic",
  nodePaths: [path.join(web, "node_modules")],
  define: { "process.env.NODE_ENV": '"production"' },
  loader: {
    ".css": "css",
    ".woff2": "empty",
    ".woff": "empty",
    ".ttf": "empty",
  },
  plugins: [
    {
      name: "no-editor-workers",
      setup(b) {
        b.onLoad({ filter: /\.worker\.js$/ }, () => ({
          contents:
            "export default class { postMessage() {} terminate() {} addEventListener() {} removeEventListener() {} }",
        }));
      },
    },
    {
      name: "virtual-wiki-docs",
      setup(b) {
        b.onResolve({ filter: /^virtual:wiki-docs$/ }, () => ({
          path: "wiki-docs",
          namespace: "virtual",
        }));
        b.onLoad({ filter: /.*/, namespace: "virtual" }, () => ({
          contents: "export default {};",
          loader: "js",
        }));
      },
    },
  ],
  logLevel: "error",
});
// The app's stylesheets in main.tsx's order, then the pages' own.
const sheets = [
  ...fs
    .readFileSync(path.join(web, "src", "main.tsx"), "utf8")
    .matchAll(/import "\.\/([^"]+\.css)"/g),
].map((m) => m[1]);
const css = [
  ...sheets.map((f) => fs.readFileSync(path.join(web, "src", f), "utf8")),
  fs.existsSync(path.join(dir, "page.css"))
    ? fs.readFileSync(path.join(dir, "page.css"), "utf8")
    : "",
].join("\n");
const html = (theme) =>
  `<!doctype html><html lang="en" data-theme="${theme}"><meta charset="utf-8"><meta name="viewport" content="width=device-width"><title>Stacks</title><link rel="stylesheet" href="/page.css"><div id="root"></div><script src="/page.js"></script></html>`;

const browser = await chromium.launch({
  headless: true,
  ...(process.env.WMI_BROWSER_EXECUTABLE
    ? { executablePath: process.env.WMI_BROWSER_EXECUTABLE }
    : { channel: "msedge" }),
});
let failed = 0;
const errors = [];

// ---- A Core with one Git Stack of many services

const service = (i) => {
  const name =
    i === 3 ? "a-service-with-a-very-long-name-that-goes-on" : `service-${i}`;
  const stopped = i % 7 === 5;
  return {
    name,
    state: stopped ? "unhealthy" : i % 7 === 6 ? "starting" : "healthy",
    ignored: i === 8,
    containers: Array.from({ length: i === 2 ? 3 : 1 }, (_, n) => ({
      Id: `${i}${n}`.padEnd(16, "0"),
      Names: [`/shop-${name}-${n + 1}`],
      Image: `registry.example.com/team/${name}:2026.1`,
      State: stopped ? "exited" : "running",
      Status: stopped ? "Exited (0) 2 hours ago" : "Up 2 hours",
      Ports:
        i % 3 === 0
          ? [
              { PublicPort: 8000 + i, PrivatePort: 80, Type: "tcp" },
              { PublicPort: 9000 + i, PrivatePort: 90, Type: "tcp" },
              { PublicPort: 9100 + i, PrivatePort: 91, Type: "udp" },
            ]
          : [],
      Labels: {},
    })),
  };
};
const stack = (id, name, configuration = {}) => ({
  id,
  name,
  environmentId: "s1",
  version: 1,
  definition: "services:\n  web:\n    image: nginx\n",
  updated: "2026-01-01T00:00:00Z",
  services: [{ name: "web", image: "nginx" }],
  configuration: {
    source: "editor",
    files: [],
    hostFiles: [],
    envFile:
      '# Settings of the shop\nAPP_TAG=stable\nREGION=eu # near us\nGREETING="hello $APP_TAG"\nDB_PASSWORD=bao://kv/shop#password\nnot a setting',
    bindings: {},
    arguments: {},
    ignoredServices: [],
    ...configuration,
  },
});
const job = (id, over = {}) => ({
  id,
  sequence: Number(id.slice(1)),
  kind: "compose.restart",
  resource: "compose:agent://s1:shop",
  label: "shop · edge",
  actor: "ada",
  state: "running",
  cancelRequested: false,
  interrupted: false,
  createdAt: new Date(Date.now() - 30_000).toISOString(),
  startedAt: new Date(Date.now() - 20_000).toISOString(),
  finishedAt: null,
  output: "Container shop-web-1  Restarting\n",
  ...over,
});
function core(services = 34) {
  const jobs = new Map();
  const starred = [];
  return {
    jobs,
    starred,
    answers: {
      "/me/quick-access/items": (req) => {
        const e = {
          ...req.postDataJSON(),
          id: "q" + (starred.length + 1),
          position: starred.length,
          createdAt: "2026-12-25T10:00:00Z",
        };
        starred.push(e);
        return { json: { items: [...starred], limit: 100, recent: 5 } };
      },
      "/stacks": [
        stack("k1", "shop"),
        stack("k2", "blog", {
          source: "git",
          git: {
            repositoryId: "r1",
            branch: "main",
            commit: "",
            runDirectory: "",
            filePaths: ["compose.yaml"],
          },
        }),
      ],
      "/stacks/status": [
        {
          id: "k1",
          state: "running",
          health: "healthy",
          running: services,
          containers: services,
        },
        {
          id: "k2",
          state: "running",
          health: "healthy",
          running: 1,
          containers: 1,
        },
      ],
      "/image-updates": { images: [], policies: [] },
      "/git/repositories": [{ id: "r1", name: "sites" }],
      "/compliance/drift": [
        { asset: "stack:k2", detector: "git-stack", key: "file" },
      ],
      "/stacks/k1/services": {
        services: Array.from({ length: services }, (_, i) => service(i)),
        health: "starting",
      },
      "/stacks/k2/services": { services: [service(0)], health: "healthy" },
      "/stacks/k1/restart": (req) => {
        const j = job("j" + (jobs.size + 1));
        jobs.set(j.id, j);
        core.sent = req.postDataJSON();
        return {
          status: 202,
          headers: { Location: "/api/jobs/" + j.id },
          json: j,
        };
      },
      "/jobs": (req) => {
        const q = new URL(req.url()).searchParams;
        return {
          json: {
            items: [...jobs.values()].filter(
              (j) =>
                (!q.get("actor") || j.actor === q.get("actor")) &&
                (q.get("state") || "").includes(j.state),
            ),
            nextCursor: 0,
          },
        };
      },
    },
  };
}

// open shows the app; page.asked lists what it read and page.change sends
// changes down the event stream.
async function open(
  c,
  {
    width = 1280,
    height = 900,
    theme = "dark",
    role = "admin",
    text = 100,
    hash = "",
  } = {},
) {
  const page = await browser.newPage({ viewport: { width, height } });
  page.setDefaultTimeout(15000);
  page.setDefaultNavigationTimeout(60000);
  page.asked = [];
  page.on("pageerror", (e) => errors.push(e.message));
  await page.addInitScript(
    ([look, size]) => {
      localStorage.setItem("wmi.appearance", JSON.stringify({ theme: look }));
      // Past the largest text size the app offers, as browser zoom may be.
      if (size !== 100)
        addEventListener("load", () =>
          setTimeout(() => {
            document.documentElement.style.fontSize = size + "%";
          }),
        );
      window.EventSource = class {
        constructor() {
          this.readyState = 1;
          this.on = {};
          (window.streams ??= []).push(this);
          setTimeout(() => this.on.open?.({}), 0);
        }
        addEventListener(type, fn) {
          this.on[type] = fn;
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
      return route.fulfill({ contentType: "text/html", body: html(theme) });
    if (url.pathname === "/page.js")
      return route.fulfill({
        contentType: "text/javascript",
        body: fs.readFileSync(path.join(dir, "page.js"), "utf8"),
      });
    if (url.pathname === "/page.css")
      return route.fulfill({ contentType: "text/css", body: css });
    const at = url.pathname.replace(/^\/api/, "");
    page.asked.push(`${req.method()} ${at}`);
    const one = /^\/jobs\/(\w+)$/.exec(at);
    let a = one ? c.jobs.get(one[1]) : c.answers[at];
    if (typeof a === "function") a = a(req);
    else if (a !== undefined) a = { json: a };
    return route
      .fulfill(a ?? { status: 404, json: { error: "Not found" } })
      .catch(() => {});
  });
  page.change = (...ids) =>
    page.evaluate(
      (list) =>
        window.streams.at(-1).on.change({
          data: JSON.stringify(list.map((id) => ({ kind: "job", id }))),
        }),
      ids,
    );
  await page.goto("http://wmi.test/?role=" + role + hash);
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
  } finally {
    for (const c of browser.contexts()) await c.close();
  }
}
const button = (scope, name) =>
  scope.getByRole("button", { name, exact: true });
const shot = async (target, name) => {
  if (!shots) return;
  await new Promise((r) => setTimeout(r, 300));
  await target.screenshot({ path: path.join(shots, name + ".png") });
};
async function fits(page) {
  const wide = await page.evaluate(() => {
    const over = document.documentElement.scrollWidth - window.innerWidth;
    if (over <= 0) return "";
    const past = [...document.querySelectorAll("body *")].filter(
      (e) => e.getBoundingClientRect().right > window.innerWidth + 1,
    );
    return `${over}px too wide: ${past.map((e) => e.outerHTML.slice(0, 90)).join("\n")}`;
  });
  assert.equal(wide, "");
}
async function openStack(p, name = "shop") {
  await p.locator(".stack-item", { hasText: name }).click();
  await p
    .locator(".stack-editor-head")
    .getByRole("heading", { name })
    .waitFor();
}

// ---- The list

for (const theme of ["dark", "light"])
  await check(
    `The page opens on the list, with a drift marker (${theme})`,
    async () => {
      const p = await open(core(), { theme });
      const blog = p.locator(".stack-item", { hasText: "blog" });
      await blog.getByText("Drifted From Git").waitFor();
      // The marker is part of the row's name; the link is on the Stack.
      assert.match(await blog.innerText(), /Drifted From Git/);
      assert.equal(await blog.locator(".stack-flag.drift svg").count(), 1);
      assert.equal(await p.getByText("Review Git Differences").count(), 0);
      assert.equal(await p.locator(".stack-editor").count(), 0);
      await shot(p, `issue-1-5-list-${theme}`);
      await button(p, "New Compose Stack").click();
      await p.getByLabel("Compose YAML").waitFor();
      await p.close();
    },
  );

// ---- Services

for (const [width, text] of [
  [1600, 100],
  [1280, 100],
  [768, 100],
  [320, 100],
  [1280, 200],
  [640, 200],
])
  await check(`34 services at ${width}px and ${text}% text`, async () => {
    const p = await open(core(), { width, text });
    await openStack(p);
    const list = p.locator(".stack-service-list");
    await list.waitFor();
    assert.equal(await p.locator(".stack-service").count(), 34);
    await fits(p);
    const problems = await list.evaluate((el) => {
      const found = [];
      for (const line of el.querySelectorAll(".stack-service-line")) {
        const parts = [
          ...line.querySelectorAll(
            ".stack-service-name, .stack-service-state, .stack-service-facts > span, .stack-service-actions > *",
          ),
        ].map((c) => c.getBoundingClientRect());
        parts.forEach((a, i) =>
          parts.slice(i + 1).forEach((b) => {
            if (
              a.left < b.right - 1 &&
              b.left < a.right - 1 &&
              a.top < b.bottom - 1 &&
              b.top < a.bottom - 1
            )
              found.push("overlap in " + line.innerText.slice(0, 40));
          }),
        );
      }
      return found;
    });
    assert.deepEqual(problems, []);
    if (width >= 1280 && text === 100) {
      const tall = await p
        .locator(".stack-service-line")
        .evaluateAll((l) => Math.max(...l.map((e) => e.offsetHeight)));
      assert.ok(tall <= 100, `a service is two lines, not ${tall}px`);
      // The state ends the first line; the buttons end the second, level
      // with the container.
      const at = await p
        .locator(".stack-service-line")
        .first()
        .evaluate((el) => {
          const box = (s) => {
            const r = el.querySelector(s).getBoundingClientRect();
            return { mid: r.top + r.height / 2, right: r.right };
          };
          return {
            name: box(".stack-service-name"),
            state: box(".stack-service-state"),
            facts: box(".stack-service-facts"),
            actions: box(".stack-service-actions"),
          };
        });
      assert.ok(Math.abs(at.name.mid - at.state.mid) < 4, JSON.stringify(at));
      assert.ok(
        Math.abs(at.facts.mid - at.actions.mid) < 4,
        JSON.stringify(at),
      );
      assert.ok(
        Math.abs(at.state.right - at.actions.right) < 4,
        JSON.stringify(at),
      );
      assert.ok(at.actions.mid > at.name.mid + 16, JSON.stringify(at));
    }
    // Every button keeps its name and its tip when only its icon fits.
    const first = p.locator(".stack-service").nth(1);
    for (const a of ["Deploy", "Pull", "Restart", "Stop"]) {
      const b = button(first, a + " service-1");
      assert.ok(await b.getAttribute("title"));
      const label = b.locator(".button-label");
      if (width <= 768) assert.ok(!(await label.isVisible()), a);
      if (width === 1600) assert.ok(await label.isVisible(), a);
      assert.ok((await b.boundingBox()).width >= 24);
    }
    // The menu opens inside the window, wherever the list is.
    const more = button(p, "More actions for service-20");
    await more.scrollIntoViewIfNeeded();
    await more.click();
    const box = await p.getByRole("menu").boundingBox();
    const at = await more.boundingBox();
    assert.ok(box.x >= 0 && box.x + box.width <= width + 1, "menu fits");
    assert.ok(
      Math.min(
        Math.abs(box.y - (at.y + at.height)),
        Math.abs(box.y + box.height - at.y),
      ) < 40,
      `menu at ${box.y}, button at ${at.y}`,
    );
    await shot(p, `issue-3-services-${width}-${text}`);
    await p.close();
  });

for (const theme of ["dark", "light"])
  await check(`A service's line, menu and containers (${theme})`, async () => {
    const p = await open(core(), { theme });
    await openStack(p);
    const line = p.locator(".stack-service", { hasText: "service-2" }).first();
    const services = p.locator(".stack-services");
    await line.waitFor();
    // Told in words, never by colour alone.
    await services.getByText("Stopped", { exact: true }).first().waitFor();
    await services.getByText("Starting", { exact: true }).first().waitFor();
    await services.getByText("Healthy · Ignored").waitFor();
    assert.equal(
      await line.getByRole("link", { name: "shop-service-2-1" }).count(),
      1,
    );
    await line.getByText("Up 2 hours", { exact: true }).waitFor();
    // Stopped: Start instead of Restart.
    assert.equal(await button(p, "Start service-5").count(), 1);
    assert.equal(await button(p, "Restart service-5").count(), 0);
    const name = button(line, "service-2");
    assert.equal(await name.getAttribute("aria-expanded"), "false");
    await name.focus();
    await p.keyboard.press("Enter");
    assert.equal(await name.getAttribute("aria-expanded"), "true");
    assert.equal(
      await line.getByRole("button", { name: /^Terminal in / }).count(),
      3,
    );
    await button(line, "More actions for service-2").click();
    const menu = p.getByRole("menu");
    assert.deepEqual(
      (await menu.getByRole("menuitem").allInnerTexts()).map((t) => t.trim()),
      ["Ignore for Health", "Logs"],
    );
    await services.scrollIntoViewIfNeeded();
    await shot(p, `issue-3-service-open-${theme}`);
    await p.keyboard.press("Escape");
    await p.getByLabel("Find a Service").fill("service-31");
    assert.equal(await p.locator(".stack-service").count(), 1);
    await p.close();
  });

// ---- Restart

for (const theme of ["dark", "light"])
  await check(`Restart a Stack and one service (${theme})`, async () => {
    const c = core();
    const p = await open(c, { theme });
    await openStack(p);
    await button(p.locator(".stack-actions"), "Restart").click();
    const ask = p.getByRole("dialog", { name: "Run Compose restart?" });
    await ask.getByText("Saved changes are not applied").waitFor();
    await shot(p, `issue-4-restart-${theme}`);
    await button(ask, "Confirm restart").click();
    await p.getByRole("dialog", { name: "Execution Progress" }).waitFor();
    assert.deepEqual(core.sent, { version: 1, services: [] });
    await button(p, "Close dialog").click();
    await button(p, "Restart service-1").click();
    await button(
      p.getByRole("dialog", { name: "Run Compose restart for service-1?" }),
      "Confirm restart",
    ).click();
    await p.getByRole("dialog", { name: "Execution Progress" }).waitFor();
    assert.deepEqual(core.sent, { version: 1, services: ["service-1"] });
    // With changes not saved nothing runs, and a line says why.
    await button(p, "Close dialog").click();
    await p.getByLabel("Compose YAML").fill("services: {}\n");
    assert.ok(
      await button(p.locator(".stack-actions"), "Restart").isDisabled(),
    );
    for (const a of ["Deploy", "Pull", "Restart", "Stop"])
      assert.ok(await button(p, a + " service-1").isDisabled(), a);
    await p.getByText("Save or discard your changes to act").waitFor();
    await p.close();
  });

// ---- The address

const at = (p) => p.evaluate(() => location.hash);
const inEditor = (p, name) =>
  p.locator(".stack-editor-head").getByRole("heading", { name }).waitFor();
const inList = (p) => p.locator(".stack-editor").waitFor({ state: "detached" });
const PAGE = "#Compose%20stacks";

await check("The address keeps the open Stack", async () => {
  const p = await open(core(), { hash: PAGE });
  await openStack(p);
  assert.equal(await at(p), PAGE + "?stack=k1");
  await p.locator(".stack-item", { hasText: "blog" }).click();
  await inEditor(p, "blog");
  assert.equal(await at(p), PAGE + "?stack=k2");
  await p.goBack();
  await inEditor(p, "shop");
  await p.goBack();
  await inList(p);
  assert.equal(await at(p), PAGE);
  assert.match(
    await p.evaluate(() => document.activeElement.className),
    /stack-item/,
  );
  await p.goForward();
  await inEditor(p, "shop");
  await p.reload();
  await inEditor(p, "shop");
  assert.equal(await at(p), PAGE + "?stack=k1");
  await p.close();
});

await check("A link opens a Stack beside the filtered list", async () => {
  const p = await open(core(), { hash: PAGE + "?stack=k2&q=blog" });
  await inEditor(p, "blog");
  assert.equal(await p.locator(".stack-item").count(), 1);
  assert.equal(await at(p), PAGE + "?stack=k2&q=blog");
  await p.close();
});

await check("A link to a Stack that is gone opens the list", async () => {
  const p = await open(core(), { hash: PAGE + "?stack=nope" });
  await p.getByText("The Stack this link opens is no longer saved.").waitFor();
  await inList(p);
  assert.equal(await p.locator(".stack-item").count(), 2);
  assert.equal(await at(p), PAGE);
  await p.close();
});

await check("Back asks before it drops unsaved changes", async () => {
  const p = await open(core(), { hash: PAGE });
  await openStack(p);
  await p.getByLabel("Compose YAML").fill("services: {}\n");
  await p.locator(".stack-editor-head").getByText("Unsaved Changes").waitFor();
  await p.goBack();
  const ask = p.getByRole("alertdialog", {
    name: "Discard Changes to “shop”?",
  });
  await button(ask, "Cancel").click();
  await ask.waitFor({ state: "detached" });
  assert.equal(await at(p), PAGE + "?stack=k1");
  await inEditor(p, "shop");
  await p.goBack();
  await button(ask, "Discard Changes").click();
  await inList(p);
  assert.equal(await at(p), PAGE);
  await p.close();
});

// ---- Stars

for (const theme of ["dark", "light"])
  await check(
    `A Stack is starred from its row and its page (${theme})`,
    async () => {
      const c = core();
      const p = await open(c, { theme, hash: PAGE });
      const star = p
        .locator(".stack-row", { hasText: "shop" })
        .getByRole("button", { name: /shop (to|from) Quick Access$/ });
      await star.waitFor();
      assert.equal(await star.getAttribute("aria-pressed"), "false");
      await star.click();
      await p
        .locator(".stack-row")
        .getByRole("button", { name: "Remove shop from Quick Access" })
        .waitFor();
      assert.equal(c.starred.length, 1);
      assert.deepEqual(
        [c.starred[0].kind, c.starred[0].href, c.starred[0].label],
        ["view", "#stack/k1/overview", "shop"],
      );
      await shot(p, `issue-10-list-${theme}`);
      await openStack(p);
      // The same star, beside the open Stack's name.
      assert.equal(
        await p
          .locator(".stack-editor-head")
          .getByRole("button", { name: "Remove shop from Quick Access" })
          .getAttribute("aria-pressed"),
        "true",
      );
      await shot(p, `issue-10-stack-${theme}`);
      await button(p, "Quick Access").click();
      const menu = p.getByRole("dialog", { name: "Quick Access" });
      assert.equal(
        await menu.getByRole("link", { name: /shop/ }).getAttribute("href"),
        "#stack/k1/overview",
      );
      assert.equal(await menu.getByText("Pinned View").count(), 0);
      await p.close();
    },
  );

// ---- Lone last words

await check("No last word alone on a line", async () => {
  const p = await open(core(), { hash: PAGE });
  await openStack(p);
  // lone counts the widths at which the last line is one word.
  const lone = (target) =>
    target.evaluate((el) => {
      const words = document.createRange();
      const text = document
        .createTreeWalker(el, NodeFilter.SHOW_TEXT)
        .nextNode();
      const start = text.data.trimEnd().lastIndexOf(" ");
      const before = text.data.slice(0, start).trimEnd().lastIndexOf(" ") + 1;
      const top = (from) => {
        words.setStart(text, from);
        words.setEnd(text, from + 1);
        return words.getBoundingClientRect().top;
      };
      const found = [];
      for (let w = 180; w <= 520; w += 7) {
        el.style.width = w + "px";
        if (top(start + 1) > top(before) + 4) found.push(w);
      }
      el.style.width = "";
      return found;
    });
  assert.deepEqual(await lone(p.locator("#prose")), []);
  await button(p.locator(".stack-actions"), "Restart").click();
  const asked = p.getByText("Saved changes are not applied");
  assert.deepEqual(await lone(asked), []);
  // The measure finds one where the rule is off.
  await asked.evaluate((el) => (el.style.textWrapStyle = "auto"));
  assert.notEqual((await lone(asked)).length, 0);
  await p.close();
});

// ---- .env

for (const theme of ["dark", "light"])
  await check(`The .env editor's colours (${theme})`, async () => {
    const p = await open(core(), { theme });
    await openStack(p);
    const box = p.locator(".stack-env-editor");
    await box
      .locator(".view-line", { hasText: "Settings of the shop" })
      .waitFor();
    await box.scrollIntoViewIfNeeded();
    await p.waitForTimeout(500);
    const look = await box.evaluate((el) => {
      const rgb = (c) =>
        c
          .match(/[\d.]+/g)
          .slice(0, 3)
          .map(Number);
      const lum = (c) => {
        const [r, g, b] = rgb(c).map((v) =>
          (v /= 255) <= 0.03928 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4,
        );
        return 0.2126 * r + 0.7152 * g + 0.0722 * b;
      };
      const line = getComputedStyle(
        el.querySelector(
          ".monaco-editor .monaco-editor-background, .monaco-editor-background",
        ),
      ).backgroundColor;
      return [...el.querySelectorAll(".view-line span span")]
        .filter((s) => s.textContent.trim())
        .map((s) => {
          const color = getComputedStyle(s).color;
          const [a, b] = [lum(color), lum(line)].sort((x, y) => y - x);
          return {
            text: s.textContent.replace(/\u00a0/g, " "),
            color,
            contrast: (a + 0.05) / (b + 0.05),
          };
        });
    });
    const colour = (t) => look.find((s) => s.text.includes(t))?.color;
    const kinds = ["# Settings", "APP_TAG", "stable", "bao://"].map(colour);
    assert.ok(kinds.every(Boolean), JSON.stringify(look));
    assert.equal(new Set(kinds).size, 4, JSON.stringify(look));
    // 4.8 leaves room for the current line's slightly raised background.
    for (const s of look)
      assert.ok(s.contrast >= 4.8, `${s.text} has ${s.contrast.toFixed(2)}`);
    await shot(p, `issue-2-env-${theme}`);
    // Labelled as before, typed into, and Tab moves on.
    const input = p.getByRole("textbox", { name: "Stack .env contents" });
    await input.focus();
    await p.keyboard.press("Control+End");
    await p.keyboard.type("\nEXTRA=1");
    await p
      .locator(".stack-editor-head")
      .getByText("Unsaved Changes")
      .waitFor();
    assert.ok(await input.getAttribute("aria-describedby"));
    await p.keyboard.press("Tab");
    assert.ok(
      await box.evaluate((el) => !el.contains(document.activeElement)),
      "Tab leaves the editor",
    );
    await p.close();
  });

// ---- Executions

for (const theme of ["dark", "light"])
  await check(
    `A closed execution says when it finishes (${theme})`,
    async () => {
      const c = core();
      const p = await open(c, { theme });
      await openStack(p);
      const inbox = p.locator(".running-executions");
      assert.equal(await inbox.count(), 0);
      await button(p.locator(".stack-actions"), "Restart").click();
      await button(p, "Confirm restart").click();
      const progress = p.getByRole("dialog", { name: "Execution Progress" });
      await progress.getByText("a notice says when it finishes").waitFor();
      await button(p, "Close dialog").click();
      await button(p, "Another Page").click();
      // The button counts it, lists it and opens its window again.
      const summary = inbox.locator("summary");
      await summary.waitFor();
      assert.equal(
        await summary.getAttribute("aria-label"),
        "Your executions, 1 running",
      );
      await summary.click();
      await inbox.getByText("shop · edge").waitFor();
      await shot(p, `issue-6-list-${theme}`);
      await inbox.getByText("shop · edge").click();
      await progress.waitFor();
      await button(p, "Close dialog").click();
      assert.ok(await summary.evaluate((e) => e === document.activeElement));
      // It ends while they are on another page.
      c.jobs.set(
        "j1",
        job("j1", { state: "failed", finishedAt: new Date().toISOString() }),
      );
      await p.change("j1");
      const notice = p.locator(".running-notice");
      await notice.getByText("Failed").waitFor();
      await p
        .getByRole("status", { name: "Finished executions" })
        .getByText("Restart shop · edge failed.")
        .waitFor({ state: "attached" });
      assert.ok(
        await p.evaluate(() => document.activeElement?.tagName === "SUMMARY"),
        "the notice takes no focus",
      );
      await shot(p, `issue-6-notice-${theme}`);
      await notice.getByRole("button", { name: /^View Execution/ }).click();
      await progress.getByText("Mark Resolved").waitFor();
      assert.equal(await notice.count(), 0);
      await button(p, "Close dialog").click();
      await summary.click();
      await inbox.getByText("Just Finished").waitFor();
      await button(inbox, "All Executions").click();
      await p.getByRole("heading", { name: "executions" }).waitFor();
      await p.close();
    },
  );

await check("An execution seen to its end gives no notice", async () => {
  const c = core();
  const p = await open(c);
  await openStack(p);
  await button(p.locator(".stack-actions"), "Restart").click();
  await button(p, "Confirm restart").click();
  const progress = p.getByRole("dialog", { name: "Execution Progress" });
  await progress.getByText("a notice says").waitFor();
  c.jobs.set(
    "j1",
    job("j1", { state: "succeeded", finishedAt: new Date().toISOString() }),
  );
  await p.change("j1");
  await progress.getByText("Find this again in Executions.").waitFor();
  await button(p, "Close dialog").click();
  await p.waitForTimeout(1200);
  assert.equal(await p.locator(".running-notice").count(), 0);
  assert.equal(
    await p.locator(".running-executions summary").getAttribute("aria-label"),
    "Your executions, none running",
  );
  await p.close();
});

await check("Executions in the header at 320px", async () => {
  const c = core();
  for (let i = 1; i <= 12; i++) c.jobs.set("j" + i, job("j" + i));
  const p = await open(c, { width: 320, height: 640 });
  const summary = p.locator(".running-executions summary");
  await summary.click();
  const box = await p
    .locator(".running-executions .inbox-popover")
    .boundingBox();
  assert.ok(box.x >= 0 && box.x + box.width <= 321, JSON.stringify(box));
  await shot(p, "issue-6-list-320");
  await p.close();
});

await check("Someone who may not read executions gets no button", async () => {
  const c = core();
  c.jobs.set("j1", job("j1"));
  const p = await open(c, { role: "viewer" });
  await p.locator(".account-menu").first().waitFor();
  await p.waitForTimeout(500);
  assert.equal(await p.locator(".running-executions").count(), 0);
  assert.ok(!p.asked.some((a) => a.startsWith("GET /jobs")));
  await p.close();
});

await browser.close();
if (errors.length) {
  failed++;
  console.error("Page errors:\n" + errors.join("\n"));
}
if (failed) process.exitCode = 1;
else console.log("All Stack services and executions checks passed.");
