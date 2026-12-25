// A small browser harness that needs no Core: it bundles the pages a test
// names, mocks the API by path and serves both to a real browser. WMI_TEST_OUT
// chooses where the bundle goes; WMI_TEST_SHOTS, when set, is a folder for
// screenshots.
import { chromium } from "@playwright/test";
import { build } from "esbuild";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";

const web = path.join(path.dirname(fileURLToPath(import.meta.url)), "..");
export const src = (p) =>
  JSON.stringify(path.join(web, "src", p).replace(/\\/g, "/"));
export const fixture = (name) =>
  JSON.parse(
    fs.readFileSync(
      path.join(web, "tests", "fixtures", name + ".json"),
      "utf8",
    ),
  );

/** start bundles pages, which is source text: `imports` and an object
 * literal of components by name. */
export async function start({ name, imports, pages, shell = true }) {
  const dir = path.join(process.env.WMI_TEST_OUT || os.tmpdir(), "wmi-" + name);
  fs.mkdirSync(dir, { recursive: true });
  const shots = process.env.WMI_TEST_SHOTS;
  if (shots) fs.mkdirSync(shots, { recursive: true });
  const entry = path.join(dir, "page.tsx");
  fs.writeFileSync(
    entry,
    `
import { createRoot } from "react-dom/client";
import { ConfirmHost } from ${src("components/ConfirmDialog")};
import { setCacheScope } from ${src("lib/pagecache")};
${imports}
setCacheScope("u1:admin");
const pages = ${pages};
const Page = pages[new URLSearchParams(location.search).get("page")];
createRoot(document.getElementById("root")).render(
  ${
    shell
      ? `<div className="app-shell"><div className="main-shell" style={{ marginLeft: 0 }}>
    <main id="main-content"><Page /></main>
  </div><ConfirmHost /></div>`
      : "<Page />"
  }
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
  const html = `<!doctype html><html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width"><title>${name}</title><link rel="stylesheet" href="/page.css"><div id="root"></div><script src="/page.js"></script></html>`;
  const browser = await chromium.launch({
    headless: true,
    ...(process.env.WMI_BROWSER_EXECUTABLE
      ? { executablePath: process.env.WMI_BROWSER_EXECUTABLE }
      : { channel: "msedge" }),
  });
  let failed = 0;
  const errors = [];

  /** open shows one page with its own answers by path (without /api). An
   * answer may be a function of the request's body and method; changes are
   * in page.sent. */
  async function open(
    at,
    answers,
    { width = 1280, height = 800, hash = "" } = {},
  ) {
    const page = await browser.newPage({ viewport: { width, height } });
    page.setDefaultTimeout(15000);
    page.sent = [];
    page.on("pageerror", (e) => errors.push(`${at}: ${e.message}`));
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
      const to = url.pathname.replace(/^\/api/, "");
      const method = route.request().method();
      const body = route.request().postDataJSON?.() ?? null;
      if (method !== "GET" && !to.endsWith("/review"))
        page.sent.push({ to: `${method} ${to}`, body });
      const a =
        typeof answers[to] === "function"
          ? answers[to](body, method)
          : answers[to];
      if (a?.refuse)
        return route.fulfill({ status: 400, json: { error: a.refuse } });
      return a === undefined
        ? route.fulfill({ status: 404, json: { error: "Not found" } })
        : route.fulfill({ json: a });
    });
    await page.goto("http://wmi.test/?page=" + at + hash);
    return page;
  }
  async function shot(page, file, options = {}) {
    if (!shots) return;
    await page.waitForTimeout(300);
    await page.screenshot({
      path: path.join(shots, file + ".png"),
      ...options,
    });
  }
  async function check(what, fn) {
    try {
      await fn();
      console.log("ok   " + what);
    } catch (e) {
      failed++;
      console.error("FAIL " + what + "\n     " + String(e.message ?? e));
    }
  }
  async function finish() {
    await browser.close();
    for (const e of errors) console.error("page error: " + e);
    if (failed || errors.length) process.exit(1);
  }
  return { open, shot, check, finish };
}
