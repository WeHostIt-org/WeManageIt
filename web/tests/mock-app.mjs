// The built app (npm run build) in a real browser with Core's API mocked,
// for the page tests that need nothing else.
//
//   const app = await mockApp(answers);          // path below /api -> answer
//   const page = await app.open("#observe/slos", { width: 1440 });
//
// An answer is JSON, or a function of the request that returns it (or
// { status, json }). WMI_SHOTS, when set, is a folder app.shoot writes to.
// The first argument of the test is the built app's folder (dist).
import { chromium } from "@playwright/test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const web = path.join(path.dirname(fileURLToPath(import.meta.url)), "..");
const types = {
  ".js": "text/javascript",
  ".css": "text/css",
  ".html": "text/html",
  ".svg": "image/svg+xml",
  ".json": "application/json",
  ".woff2": "font/woff2",
  ".png": "image/png",
};

export const servers = ["edge-1", "edge-2", "db-1", "build-1"].map(
  (name, i) => ({
    id: "e" + (i + 1),
    name,
    kind: "docker",
    endpoint: "agent://e" + (i + 1),
    tags: ["production"],
    status: "online",
  }),
);
export const person = {
  id: "u1",
  username: "ada",
  role: "admin",
  displayName: "Ada",
};
const frame = {
  "/me": person,
  "/auth/status": { setupRequired: false },
  "/settings": { instanceName: "Example", refreshSeconds: 600 },
  "/environments": servers,
  "/me/sections": { hidden: [], sidebarCollapsed: false, locks: {} },
};

export async function mockApp(answers) {
  const dist = path.resolve(process.argv[2] || path.join(web, "dist"));
  if (!fs.existsSync(path.join(dist, "index.html")))
    throw new Error("Build the app first (npm run build), or pass its folder");
  const shots = process.env.WMI_SHOTS;
  if (shots) fs.mkdirSync(shots, { recursive: true });
  const browser = await chromium.launch({
    headless: true,
    ...(process.env.WMI_BROWSER_EXECUTABLE
      ? { executablePath: process.env.WMI_BROWSER_EXECUTABLE }
      : { channel: "msedge" }),
  });
  const all = { ...frame, ...answers };
  const errors = [],
    calls = [],
    missing = new Set();
  return {
    /** calls are the writes the app made: { method, path, body }. */
    calls,
    /** missing are the paths asked for that have no answer. */
    missing,
    async open(hash, { width = 1440, height = 1000, scheme = "light" } = {}) {
      const context = await browser.newContext({
        viewport: { width, height },
        reducedMotion: "reduce",
        colorScheme: scheme,
      });
      await context.route("http://wmi.test/**", async (route) => {
        const request = route.request(),
          url = new URL(request.url());
        if (!url.pathname.startsWith("/api/")) {
          const file = path.join(
            dist,
            url.pathname === "/" ? "index.html" : url.pathname,
          );
          if (!fs.existsSync(file)) return route.fulfill({ status: 404 });
          return route.fulfill({
            body: fs.readFileSync(file),
            contentType:
              types[path.extname(file)] || "application/octet-stream",
          });
        }
        const p = url.pathname.slice(4),
          method = request.method();
        if (p === "/events") return route.abort();
        const body = method === "GET" ? null : request.postDataJSON();
        if (method !== "GET") calls.push({ method, path: p, body });
        let answer = all[method + " " + p] ?? all[p];
        if (typeof answer === "function")
          answer = answer({ method, path: p, query: url.searchParams, body });
        if (answer === undefined) {
          missing.add(method + " " + p);
          return route.fulfill({ status: 404, json: { error: "Not found" } });
        }
        if (answer?.status && "json" in answer) return route.fulfill(answer);
        return route.fulfill({ json: answer });
      });
      const page = await context.newPage();
      page.on("pageerror", (e) => errors.push(`${hash}: ${e.message}`));
      await page.goto("http://wmi.test/" + hash);
      await page.locator("#main-content h1:visible").first().waitFor();
      return page;
    },
    async shoot(page, name) {
      if (!shots) return;
      await page.waitForTimeout(400);
      await page.screenshot({
        path: path.join(shots, name + ".png"),
        fullPage: true,
      });
    },
    /** narrow checks that a page does not scroll sideways on a phone. */
    async narrow(hash) {
      const page = await this.open(hash, { width: 320, height: 700 });
      await page.waitForTimeout(500);
      const over = await page.evaluate(
        () => document.documentElement.scrollWidth - window.innerWidth,
      );
      assert.ok(over <= 0, `${hash} scrolls ${over} px sideways at 320 px`);
      await page.context().close();
    },
    /** close ends the browser and fails on any error a page threw. */
    async close() {
      await browser.close();
      assert.deepEqual(errors, []);
    },
  };
}
