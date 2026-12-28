// Browse first, in a real browser, no Core needed: bundles the pages, mocks
// the API, and checks that Flow template cards never overlap, that New Script
// answers while the script runtimes are slow or failing, and that Compose
// Stacks opens on its list, with the editor only for a chosen or new Stack.
//
//   node tests/browse-first.mjs [part of a check's name]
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
  "wmi-browse-first",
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
import { ConfirmHost } from ${src("components/ConfirmDialog")};
import { setCacheScope } from ${src("lib/pagecache")};
import { TemplateGallery } from ${src("modules/flows/Templates")};
import Actions from ${src("modules/actions/Actions")};
import Stacks from ${src("modules/stacks/Stacks")};
setCacheScope("u1:admin");
const server = (id, name) => ({ id, name, endpoint: "agent://" + id, tags: [], kind: "docker" });
const no = () => {};
const pages = {
  gallery: () => <TemplateGallery specs={{}} specList={[]} canSave onUse={no} onClose={no} />,
  scripts: () => <Actions username="ada" />,
  stacks: () => <Stacks environments={[server("s1", "edge"), server("s2", "production-west")]} onTerminal={no} onOpen={no} />,
  // edge is connected, production-west is not.
  reach: () => <Stacks environments={[server("s1", "edge"), server("s2", "production-west")]} checks={{ s1: { health: {}, checkedAt: Date.now() }, s2: { failure: "timed out", checkedAt: Date.now() } }} onTerminal={no} onOpen={no} />,
  stack: () => <div className="scoped-module"><Stacks environments={[server("s1", "edge")]} onTerminal={no} only="k1" /></div>,
};
const Page = pages[new URLSearchParams(location.search).get("page")];
createRoot(document.getElementById("root")).render(
  <div className="app-shell"><div className="main-shell" data-width="full" style={{ marginLeft: 0 }}>
    <main id="main-content"><Page /></main>
  </div><ConfirmHost /></div>
);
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
const html = `<!doctype html><html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width"><title>Browse first</title><link rel="stylesheet" href="/page.css"><div id="root"></div><script src="/page.js"></script></html>`;

const browser = await chromium.launch({
  headless: true,
  ...(process.env.WMI_BROWSER_EXECUTABLE
    ? { executablePath: process.env.WMI_BROWSER_EXECUTABLE }
    : { channel: "msedge" }),
});
let failed = 0;
const errors = [];

// open shows one page with its own answers by path (without /api). An answer
// is data, an Error (status 500) or a function that gives either, maybe
// later. Every change it sends is in page.sent.
async function open(name, answers, width = 1280, height = 800) {
  const page = await browser.newPage({ viewport: { width, height } });
  page.setDefaultTimeout(8000);
  page.setDefaultNavigationTimeout(30000);
  page.sent = [];
  page.on("pageerror", (e) => errors.push(`${name}: ${e.message}`));
  await page.route("http://wmi.test/**", async (route) => {
    const url = new URL(route.request().url());
    if (url.pathname === "/")
      return route.fulfill({ contentType: "text/html", body: html });
    if (url.pathname === "/page.js")
      return route.fulfill({
        contentType: "text/javascript",
        body: fs.readFileSync(path.join(dir, "page.js"), "utf8"),
      });
    if (url.pathname === "/page.css")
      return route.fulfill({ contentType: "text/css", body: css });
    const at = url.pathname.replace(/^\/api/, "");
    if (route.request().method() !== "GET")
      page.sent.push(`${route.request().method()} ${at}`);
    let a = answers[at];
    if (typeof a === "function") a = await a(route.request().method());
    // The page may be gone by the time a held answer is let go.
    return (
      a === undefined
        ? route.fulfill({ status: 404, json: { error: "Not found" } })
        : a instanceof Error
          ? route.fulfill({ status: 500, json: { error: a.message } })
          : route.fulfill({ json: a })
    ).catch(() => {});
  });
  await page.goto("http://wmi.test/?page=" + name);
  return page;
}
const shot = async (page, name) => {
  if (!shots) return;
  await page.waitForTimeout(250);
  await page.screenshot({ path: path.join(shots, name + ".png") });
};
const only = process.argv[2] ?? "";
async function check(name, fn) {
  if (!name.includes(only)) return;
  try {
    await fn();
    console.log("ok  ", name);
  } catch (e) {
    failed++;
    console.error("FAIL", name, "\n    ", e.message);
  }
}
const button = (scope, name) =>
  scope.getByRole("button", { name, exact: true });
const top = (locator) =>
  locator.evaluate((e) => Math.round(e.getBoundingClientRect().top));
async function fits(page) {
  const wide = await page.evaluate(() => {
    const over = document.documentElement.scrollWidth - window.innerWidth;
    if (over <= 0) return "";
    const past = [...document.querySelectorAll("main *")].filter(
      (e) => e.getBoundingClientRect().right > window.innerWidth + 1,
    );
    return `${over}px too wide: ${past.map((e) => e.outerHTML.slice(0, 80)).join("\n")}`;
  });
  assert.equal(wide, "");
}

// ---- Flow template gallery

const words =
  "Approve the change with the people on call, run it on every server and report what happened to the incident channel. ";
const templates = Array.from({ length: 13 }, (_, i) => ({
  id: "t" + i,
  name:
    i % 3 === 0
      ? `Template ${i}: approve, run, verify and report a maintenance change across every environment`
      : i === 4
        ? "template-with-one-very-long-unbroken-name-" + "x".repeat(60)
        : "Template " + i,
  description: words.repeat((i % 4) + 1),
  category: ["Operations", "Incidents", "Backups"][i % 3],
  builtIn: true,
  graph: {
    nodes: Array.from({ length: (i % 7) + 1 }, (_, n) => ({
      id: "n" + n,
      name: "Step " + n,
      type: "core.step",
      position: [n * 200, 0],
      settings: {},
    })),
    edges: [],
    settings: {},
  },
  needs: Array.from({ length: i % 4 }, (_, n) => ({
    kind: n ? "plugin" : "infrastructure",
    label: n
      ? "An Integration With a Long Name " + n
      : "Permission to Change Containers",
    installed: n === 1,
  })),
}));

for (const [width, height] of [
  [1600, 900],
  [1280, 800],
  [1024, 600],
  [768, 1024],
  [390, 844],
  [320, 640],
])
  await check(`Template gallery at ${width}px: cards are whole`, async () => {
    const p = await open(
      "gallery",
      { "/flow-templates": templates },
      width,
      height,
    );
    await p.getByRole("option", { name: /^Template 1 / }).waitFor();
    await shot(p, `gallery-${width}`);
    const problems = await p.locator(".tpl-card").evaluateAll((cards) => {
      const found = [];
      const box = cards.map((c) => c.getBoundingClientRect());
      cards.forEach((c, i) => {
        for (let j = i + 1; j < cards.length; j++)
          if (
            box[i].left < box[j].right - 1 &&
            box[j].left < box[i].right - 1 &&
            box[i].top < box[j].bottom - 1 &&
            box[j].top < box[i].bottom - 1
          )
            found.push(`cards ${i} and ${j} overlap`);
        // Every part is inside its card, and none cuts its text off.
        for (const part of c.querySelectorAll("strong, span")) {
          const r = part.getBoundingClientRect();
          if (
            r.bottom > box[i].bottom + 1 ||
            r.right > box[i].right + 1 ||
            r.top < box[i].top - 1 ||
            (getComputedStyle(part).overflow !== "visible" &&
              part.scrollHeight > part.clientHeight + 1)
          )
            found.push(`card ${i} cuts off "${part.textContent.slice(0, 30)}"`);
        }
      });
      return found;
    });
    assert.deepEqual(problems, []);
    assert.equal(await p.locator(".tpl-card").count(), 13);
    // The last card can be reached by keyboard and is then in view.
    const last = p.locator(".tpl-card").last();
    await last.focus();
    await p.keyboard.press("Enter");
    assert.equal(await last.getAttribute("aria-selected"), "true");
    await fits(p);
    await p.close();
  });

// ---- New Script

const runtimes = {
  declarations: "",
  denoVersion: "2.1.0",
  runtimes: [
    {
      id: "deno",
      label: "TypeScript (Deno)",
      kind: "deno",
      language: "typescript",
      template: "",
    },
    {
      id: "python",
      label: "Python",
      kind: "container",
      language: "python",
      template: "print('hi')",
    },
  ],
  dialects: [],
  ecosystems: [],
  workflow: "",
};
const scripts = {
  "/actions": [],
  "/actions/languages": [],
  "/stack-values": [],
};

await check("New Script opens before the runtimes are read", async () => {
  let answer;
  const held = new Promise((resolve) => (answer = resolve));
  const p = await open("scripts", {
    ...scripts,
    "/actions/runtime": () => held,
  });
  await button(p, "New Script").click();
  const dialog = p.getByRole("dialog", { name: "New Script" });
  await dialog.getByText("Loading script runtimes…").waitFor();
  await shot(p, "new-script-loading");
  const name = dialog.getByLabel("Name");
  assert.ok(await name.evaluate((e) => e === document.activeElement));
  await p.keyboard.type("nightly-report");
  assert.ok(await button(dialog, "Create Script").isDisabled());
  answer(runtimes);
  await dialog.getByLabel("Runtime").waitFor();
  assert.equal(await name.inputValue(), "nightly-report");
  await shot(p, "new-script-ready");
  await button(dialog, "Create Script").click();
  await dialog.waitFor({ state: "detached" });
  await p.getByRole("heading", { level: 1, name: "nightly-report" }).waitFor();
  await p.close();
});

await check("New Script says why runtimes failed, and retries", async () => {
  let fail = true;
  const p = await open("scripts", {
    ...scripts,
    "/actions/runtime": () =>
      fail ? new Error("Runtimes are down") : runtimes,
  });
  await p.getByText("Runtimes are down").waitFor();
  await button(p, "New Script").click();
  const dialog = p.getByRole("dialog", { name: "New Script" });
  await dialog.getByRole("alert").getByText("Runtimes are down").waitFor();
  await dialog.getByLabel("Name").fill("kept");
  await shot(p, "new-script-error");
  assert.ok(await button(dialog, "Create Script").isDisabled());
  fail = false;
  await button(dialog, "Retry").click();
  await dialog.getByLabel("Runtime").waitFor();
  assert.equal(await dialog.getByLabel("Name").inputValue(), "kept");
  assert.equal(await dialog.getByRole("alert").count(), 0);
  await button(dialog, "Cancel").click();
  await dialog.waitFor({ state: "detached" });
  await p.close();
});

await check("Import From Windmill also opens at once", async () => {
  const p = await open("scripts", {
    ...scripts,
    "/actions/runtime": new Error("Runtimes are down"),
  });
  await button(p, "Import From Windmill").click();
  const dialog = p.getByRole("dialog", {
    name: "Import Scripts From Windmill",
  });
  await button(dialog, "Retry").waitFor();
  await p.close();
});

for (const width of [1440, 1100, 390])
  await check(
    `No scripts at ${width}px: one New Script, one Import`,
    async () => {
      const p = await open(
        "scripts",
        { ...scripts, "/actions/runtime": runtimes },
        width,
      );
      await p.getByText("No scripts in this workspace yet.").waitFor();
      const count = async () => {
        assert.equal(
          await p.getByRole("button", { name: "New Script" }).count(),
          1,
        );
        assert.equal(
          await p.getByRole("button", { name: /^Import/ }).count(),
          1,
        );
      };
      await count();
      await shot(p, `scripts-empty-${width}`);
      if (width === 390) {
        await p.getByRole("tab", { name: "Scripts" }).click();
        await count();
      }
      await fits(p);
      await p.close();
    },
  );

await check("A failed script list is not an empty one", async () => {
  let fail = true;
  const p = await open("scripts", {
    ...scripts,
    "/actions": () => (fail ? new Error("List is down") : []),
    "/actions/runtime": runtimes,
  });
  await p.getByText("The scripts could not be loaded.").waitFor();
  assert.equal(
    await p.getByText("No scripts in this workspace yet.").count(),
    0,
  );
  fail = false;
  await button(p, "Retry").click();
  await p.getByText("No scripts in this workspace yet.").waitFor();
  await p.close();
});

// ---- Compose Stacks

const long = "a-very-long-stack-name-that-goes-on-".repeat(3).slice(0, 63);
const stack = (id, name, environmentId, configuration = {}) => ({
  id,
  name,
  environmentId,
  definition: `services:\n  ${name}-app:\n    image: nginx\n`,
  version: 1,
  updatedAt: new Date().toISOString(),
  services: [{ name: "web", image: "nginx" }],
  configuration: {
    source: "editor",
    files: [],
    hostFiles: [],
    envFile: "",
    bindings: {},
    arguments: {},
    ignoredServices: [],
    ...configuration,
  },
});
const git = {
  source: "git",
  git: {
    repositoryId: "r1",
    branch: "main",
    commit: "",
    runDirectory: "",
    filePaths: ["compose.yaml"],
    reclone: false,
  },
};
const status = (id, state, health, lastDeploy) => ({
  id,
  state,
  health,
  running: 1,
  containers: 1,
  lastDeploy,
});
const stacks = {
  "/stacks": [
    stack("k1", "shop", "s1"),
    stack("k2", "blog", "s2", git),
    stack("k3", long, "s2"),
  ],
  "/stacks/status": [
    status("k1", "running", "healthy", {
      state: "succeeded",
      finished: "2026-12-01T10:00:00Z",
    }),
    status("k2", "partial", "unhealthy", {
      state: "failed",
      finished: "2026-12-02T10:00:00Z",
    }),
    status("k3", "unknown", "unknown"),
  ],
  "/image-updates": {
    images: [{ state: "available", targets: [{ kind: "stack", id: "k1" }] }],
    policies: [],
  },
  "/compliance/drift": [{ asset: "stack:k2", detector: "stack", key: "image" }],
  "/git/repositories": [{ id: "r1", name: "sites" }],
  "/stacks/k1/services": { services: [], health: "unknown" },
  "/stacks/k2/services": { services: [], health: "unknown" },
  "/environments/s1/compose-projects": [
    { name: "wiki", services: 1, containers: 1 },
  ],
  "/environments/s2/compose-projects": [
    { name: "forum", services: 2, containers: 2 },
  ],
};
const editor = (p) => p.getByLabel("Compose YAML");
const row = (p, name) => p.locator(".stack-item", { hasText: name });

for (const width of [1440, 768, 390])
  await check(`Compose Stacks at ${width}px opens on the list`, async () => {
    const p = await open("stacks", stacks, width);
    await row(p, "shop").getByText("Running · Healthy").waitFor();
    assert.equal(await editor(p).count(), 0);
    assert.equal(await button(p, "Save Definition").count(), 0);
    await row(p, "shop").getByText("edge").waitFor();
    await row(p, "shop").getByText("Image Update Available").waitFor();
    await row(p, "blog").getByText("Drifted From Git").waitFor();
    await row(p, "blog").getByText("Partly Running · Unhealthy").waitFor();
    await row(p, "blog").getByText("Git: sites").waitFor();
    await row(p, "blog")
      .getByText(/^Deploy Failed /)
      .waitFor();
    await row(p, long).getByText("Never Deployed").waitFor();
    assert.equal(await button(p, "New Compose Stack").count(), 1);
    await shot(p, `stacks-${width}`);
    await fits(p);
    await p.close();
  });

for (const width of [1440, 390])
  await check(`A chosen Stack at ${width}px stays named`, async () => {
    const p = await open("stacks", stacks, width);
    await row(p, "blog").click();
    const head = p.locator(".stack-editor-head");
    const heading = head.getByRole("heading", { name: "blog" });
    await heading.waitFor();
    assert.ok(await heading.evaluate((e) => e === document.activeElement));
    await head.getByText("production-west").waitFor();
    await head.getByText("Saved", { exact: true }).waitFor();
    await shot(p, `stack-open-${width}`);
    await p.locator(".stack-services").scrollIntoViewIfNeeded();
    await p.evaluate(() => window.scrollTo(0, 500));
    await p.waitForTimeout(200);
    assert.equal(await top(head), 0);
    await shot(p, `stack-scrolled-${width}`);
    if (width > 800) {
      // The actions stay in view too, at the window's bottom.
      const bottom = await p
        .locator(".stack-actions")
        .evaluate((e) => Math.round(e.getBoundingClientRect().bottom));
      assert.ok(bottom <= 800, `actions end at ${bottom}`);
    }
    await fits(p);
    await button(p, "All Stacks").click();
    await head.waitFor({ state: "detached" });
    assert.ok(
      await row(p, "blog").evaluate((e) => e === document.activeElement),
      "focus is back on the Stack",
    );
    await p.close();
  });

await check(
  "New Compose Stack opens the editor and asks before discarding",
  async () => {
    const p = await open("stacks", stacks);
    await row(p, "shop").waitFor();
    await button(p, "New Compose Stack").click();
    const head = p.locator(".stack-editor-head");
    await head.getByRole("heading", { name: "New Compose Stack" }).waitFor();
    await head.getByText("Not Saved Yet").waitFor();
    await head.getByText("edge").waitFor();
    await editor(p).waitFor();
    assert.equal(await button(p, "Deploy").count(), 0);
    await p.locator(".stack-editor").getByLabel("Server").selectOption("s2");
    await head.getByText("production-west").waitFor();
    await p.getByLabel("Project name").fill("wiki");
    await head.getByText("Unsaved Changes").waitFor();
    await shot(p, "stack-new");
    await button(p, "All Stacks").click();
    const ask = p.getByRole("alertdialog", {
      name: "Discard Changes to “wiki”?",
    });
    await button(ask, "Cancel").click();
    assert.equal(await p.getByLabel("Project name").inputValue(), "wiki");
    await p
      .locator(".stack-actions")
      .getByRole("button", { name: "Cancel" })
      .click();
    await button(ask, "Discard Changes").click();
    await head.waitFor({ state: "detached" });
    assert.equal(await editor(p).count(), 0);
    assert.deepEqual(p.sent, []);
    await p.close();
  },
);

await check("Saving a new Stack keeps it open", async () => {
  const list = [stack("k1", "shop", "s1")];
  const p = await open("stacks", {
    ...stacks,
    "/stacks": (method) => {
      if (method !== "POST") return list;
      list.push(stack("k9", "wiki", "s1"));
      return { id: "k9", version: 1 };
    },
    "/stacks/k9/services": { services: [], health: "unknown" },
  });
  await row(p, "shop").waitFor();
  await button(p, "New Compose Stack").click();
  await p.getByLabel("Project name").fill("wiki");
  await button(p, "Save Definition").click();
  await p
    .getByText("Definition saved. Validate it before deploying.")
    .waitFor();
  await p
    .locator(".stack-editor-head")
    .getByRole("heading", { name: "wiki" })
    .waitFor();
  await button(p, "Validate").waitFor();
  await p.close();
});

// shop can move, blog's Server cannot be reached, wiki has nowhere to go.
const host = (dir) => ({
  source: "host",
  hostFiles: [dir + "/compose.yaml"],
  workingDirectory: dir,
});
const movable = {
  ...stacks,
  "/stacks": [
    {
      ...stack("k1", "shop", "s1", host("/opt/other/shop")),
      relocatable: true,
    },
    {
      ...stack("k2", "blog", "s2", host("/opt/other/blog")),
      relocatable: true,
    },
    stack("k4", "wiki", "s1"),
  ],
  "/stacks/k1/relocate/preview": {
    source: "/opt/other/shop",
    destination: "/projects/shop",
    sizeBytes: 2048,
    files: 3,
    freeBytes: 1e9,
    downtimeSeconds: 5,
    containers: [],
    moves: [],
    stays: [],
    blockers: [],
    warnings: [],
  },
};
const unreachable = /^production-west cannot be reached/;
const moves = (p) => p.sent.filter((s) => s.includes("relocate"));

for (const width of [1440, 390])
  await check(`Relocate from the Stacks list at ${width}px`, async () => {
    const p = await open("reach", movable, width);
    const relocate = p.getByRole("button", { name: /^Relocate .+…$/ });
    await relocate.first().waitFor();
    assert.equal(await relocate.count(), 2);
    assert.ok(await button(p, "Relocate blog…").isDisabled());
    await p.getByText(unreachable).waitFor();
    await shot(p, `stacks-relocate-${width}`);
    await fits(p);
    await button(p, "Relocate shop…").click();
    const dialog = p.getByRole("dialog", { name: "Relocate shop" });
    await dialog.getByText("/projects/shop").waitFor();
    assert.equal(await editor(p).count(), 0);
    await button(dialog, "Cancel").click();
    await dialog.waitFor({ state: "detached" });
    assert.deepEqual(moves(p), ["POST /stacks/k1/relocate/preview"]);
    await p.close();
  });

await check("Relocate Stacks says which Server cannot be used", async () => {
  const p = await open("reach", movable);
  await button(p, "Relocate Stacks").click();
  const dialog = p.getByRole("dialog", { name: "Relocate Stacks" });
  await dialog.getByText("Ready", { exact: true }).waitFor();
  assert.ok(await button(dialog, "Relocate 1 Stack").isEnabled());
  await dialog.getByLabel("Server").selectOption("s2");
  await dialog.getByText(unreachable).waitFor();
  assert.ok(await button(dialog, "Relocate 0 Stacks").isDisabled());
  assert.deepEqual(moves(p), ["POST /stacks/k1/relocate/preview"]);
  await p.close();
});

await check(
  "An open Stack offers Relocate twice, or says why not",
  async () => {
    const p = await open("reach", movable);
    await row(p, "shop").click();
    await button(p, "Validate").waitFor();
    assert.ok(await button(p, "Validate").isEnabled());
    const relocate = p
      .locator(".stack-editor")
      .getByRole("button", { name: "Relocate…", exact: true });
    assert.equal(await relocate.count(), 2);
    await relocate.first().click();
    const dialog = p.getByRole("dialog", { name: "Relocate shop" });
    await button(dialog, "Cancel").click();
    await button(p, "All Stacks").click();
    await row(p, "blog").click();
    await p
      .locator(".stack-editor-head")
      .getByRole("heading", { name: "blog" })
      .waitFor();
    assert.equal(await relocate.count(), 2);
    for (const b of await relocate.all()) assert.ok(await b.isDisabled());
    assert.ok(await button(p, "Deploy").isDisabled());
    assert.ok(await button(p, "Forget Stack").isEnabled());
    await p.locator(".stack-editor").getByText(unreachable).first().waitFor();
    await p.close();
  },
);

await check("The Stack list has a splitter only beside an editor", async () => {
  const p = await open("stacks", stacks, 1920, 1000);
  await row(p, "shop").waitFor();
  const splitter = p.getByRole("separator", { name: "Resize the Stack list" });
  assert.equal(await splitter.count(), 0);
  await row(p, "shop").click();
  await splitter.waitFor();
  const width = () =>
    p.locator(".stack-list").evaluate((e) => e.getBoundingClientRect().width);
  const before = await width();
  await splitter.focus();
  await p.keyboard.press("ArrowRight");
  assert.ok((await width()) > before, "the list grows");
  await shot(p, "stack-open-1920");
  await fits(p);
  await button(p, "All Stacks").click();
  await splitter.waitFor({ state: "detached" });
  await p.close();
});

await check("Not Managed Yet lists the chosen Server's projects", async () => {
  const p = await open("stacks", stacks);
  await button(p, "Not Managed Yet").click();
  const dialog = p.getByRole("dialog");
  await dialog.getByText("wiki").waitFor();
  await dialog.getByLabel("Server").selectOption("s2");
  await dialog.getByText("forum").waitFor();
  assert.equal(await dialog.getByText("wiki").count(), 0);
  await shot(p, "stacks-not-managed");
  await button(dialog, "Supply a definition for forum").click();
  const head = p.locator(".stack-editor-head");
  await head.getByRole("heading", { name: "forum" }).waitFor();
  await head.getByText("production-west").waitFor();
  await p.close();
});

await check("Compose Stacks: failed, then empty, never an editor", async () => {
  let fail = true;
  const p = await open("stacks", {
    ...stacks,
    "/stacks": () => (fail ? new Error("Stacks are down") : []),
  });
  await p.getByRole("alert").getByText("Stacks are down").waitFor();
  assert.equal(await p.getByText("No Stacks Yet").count(), 0);
  assert.equal(await editor(p).count(), 0);
  fail = false;
  await button(p, "Retry").click();
  await p.getByText("No Stacks Yet").waitFor();
  await shot(p, "stacks-empty");
  assert.equal(await button(p, "New Compose Stack").count(), 1);
  assert.equal(await editor(p).count(), 0);
  await p.close();
});

await check("A Stack's own page never shows a new Stack's editor", async () => {
  let answer;
  const held = new Promise((resolve) => (answer = resolve));
  const p = await open("stack", { ...stacks, "/stacks": () => held });
  await p.getByText("Loading Stack…").waitFor();
  assert.equal(await editor(p).count(), 0);
  answer(stacks["/stacks"]);
  await editor(p).waitFor();
  assert.match(await editor(p).inputValue(), /shop-app/);
  assert.equal(await p.locator(".stack-editor-head").count(), 0);
  await shot(p, "stack-page");
  await p.close();
});

await browser.close();
if (errors.length) {
  failed++;
  console.error("Page errors:\n" + errors.join("\n"));
}
if (failed) process.exitCode = 1;
else console.log("All browse-first checks passed.");
