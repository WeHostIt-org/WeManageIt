// Browse first, in a real browser, no Core needed: bundles the pages, mocks
// the API, and checks that Flow template cards never overlap, that New Script
// answers while the script runtimes are slow or failing.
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
setCacheScope("u1:admin");
const no = () => {};
const pages = {
  gallery: () => <TemplateGallery specs={{}} specList={[]} canSave onUse={no} onClose={no} />,
  scripts: () => <Actions username="ada" />,
};
const Page = pages[new URLSearchParams(location.search).get("page")];
createRoot(document.getElementById("root")).render(
  <div className="app-shell"><div className="main-shell" style={{ marginLeft: 0 }}>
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
          contents: "export default class {}",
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

await browser.close();
if (errors.length) {
  failed++;
  console.error("Page errors:\n" + errors.join("\n"));
}
if (failed) process.exitCode = 1;
else console.log("All browse-first checks passed.");
