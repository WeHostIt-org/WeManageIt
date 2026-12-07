import { chromium, expect } from "@playwright/test";
import { spawn } from "node:child_process";
import { readFileSync } from "node:fs";
import assert from "node:assert/strict";
import { fieldLabel } from "./support.mjs";

// Website previews against the real server: the Preview page's build
// progress, the Live and Draft side by side in sandboxed frames running
// Core's own preview bridge, scrolling together, changed regions found on
// the page, Find in Content, following navigation, comparing pages, and the
// phone switch. The site's repository content, its draft and the preview
// hosts are Playwright fixtures: building and running previews needs an
// agent with Docker, which TestWebsites covers with stand-ins.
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

// Core's bridge, exactly as preview hosts serve it.
const origin = new URL(base).origin;
const bridge = readFileSync(
  new URL("../../internal/modules/websites/bridge.js", import.meta.url),
  "utf8",
).replace("__WMI_PARENT__", JSON.stringify(origin));

const live = "p-" + "a".repeat(24) + ".preview.wmi.test";
const draft = "p-" + "b".repeat(24) + ".preview.wmi.test";
const games = (ark) => `
  <ul>
    <li data-wmi-field="games.json#/games/0"><h2 data-wmi-field="games.json#/games/0/name">Minecraft</h2><p>From $5.99</p></li>
    <li data-wmi-field="games.json#/games/1"><h2 data-wmi-field="games.json#/games/1/name">${ark}</h2><p>From $23.99</p></li>
  </ul>`;
const page_ = (host, path) => {
  const ark =
    host === draft ? "ARK: Survival Evolved (PvE)" : "ARK: Survival Evolved";
  const body =
    path === "/games"
      ? `<h1>All games</h1><img alt="ARK" src="/assets/ark-1a2b3c4d.png"><p>Pick a game.</p><p data-wmi-ignore>Online now: ${host === draft ? 7 : 3}</p>`
      : `<h1>Game servers</h1><nav><a href="/games">All games</a></nav>${games(ark)}`;
  return `<!doctype html><html><head><title>Example Shop</title><script src="/.well-known/wemanageit-preview/bridge.js" data-wmi-bridge></script>
<style>body{font:16px system-ui;margin:0;padding:24px;background:#fff;color:#111}li{margin:0 0 1200px}h2{margin:0}</style></head><body>${body}<footer style="height:800px">© Example Shop</footer></body></html>`;
};

const now = Date.now();
const iso = (ms) => new Date(now + ms).toISOString();
const preview = (id, source, host, extra = {}) => ({
  id,
  source,
  commit:
    source === "draft"
      ? "4f1c9e2a7b3d" + "0".repeat(28)
      : "9a8b7c6d5e4f" + "0".repeat(28),
  draftVersion: source === "draft" ? 3 : 0,
  state: "ready",
  step: "",
  log: "Fetching public-website.\nThe site answered 200 on port 80.\nReady for 1h0m0s.\n",
  error: "",
  url: `http://${host}/`,
  environment: "web-01",
  createdBy: "site-admin",
  createdAt: iso(-600000),
  readyAt: iso(-540000),
  expiresAt: iso(3000000),
  ...extra,
});

const browser = await chromium.launch({
  headless: true,
  ...(process.env.WMI_BROWSER_EXECUTABLE
    ? { executablePath: process.env.WMI_BROWSER_EXECUTABLE }
    : {}),
});
const page = await browser.newPage({ viewport: { width: 1440, height: 1000 } });
const errors = [];
page.on("pageerror", (e) => errors.push(e.message));
async function shot(name) {
  const dir = process.env.WMI_SCREENSHOT_DIR;
  if (dir)
    await page.screenshot({
      path: `${dir}/websites-preview-${name}.png`,
      fullPage: true,
    });
}
const call = async (method, path, data) => {
  const res = await page.request.fetch(base + path, {
    method,
    data,
    headers: { "X-WMI-Request": "1" },
  });
  assert.ok(res.ok(), `${method} ${path}: ${res.status()} ${await res.text()}`);
  return res.json();
};
try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel(fieldLabel("Username")).fill("site-admin");
  await page
    .getByLabel(fieldLabel("Password"))
    .fill("browser-sites-password-2026");
  await Promise.all([
    page.waitForResponse((r) => r.url().endsWith("/api/auth/setup") && r.ok()),
    page.getByRole("button", { name: "Create workspace" }).first().click(),
  ]);

  // A real site connection; its repository is never fetched here.
  const account = await call("POST", "/api/git/accounts", {
    name: "gitlab",
    address: "https://git.example.com",
    username: "bot",
    token: "token",
  });
  const repo = await call("POST", "/api/git/repositories", {
    name: "public-website",
    url: "https://git.example.com/acme/public_website.git",
    provider: "generic",
    accountId: account.id,
    branch: "main",
  });
  const env = await call("POST", "/api/environments", {
    name: "web-01",
    endpoint: "unix:///var/run/docker.sock",
    tags: [],
  });
  const site = await call("POST", "/api/websites/sites", {
    name: "Example Shop",
    domains: ["example.com"],
    repositoryId: repo.id,
    contentDir: "src/content",
    assetDirs: ["public"],
    environmentId: env.id,
    container: "public_website",
    image: "registry.example.com/acme/public_website",
  });
  await call("PUT", "/api/websites/preview-settings", {
    domain: "preview.wmi.test",
    minutes: 60,
  });

  // The site's content and its draft.
  const gamesValue = {
    games: [
      { id: "minecraft-java", name: "Minecraft", homePrice: 5.99 },
      { id: "ark-evolved", name: "ARK: Survival Evolved", homePrice: 17.99 },
    ],
  };
  const schema = {
    key: "",
    label: "Games",
    type: "object",
    fields: [
      {
        key: "games",
        label: "Games",
        type: "list",
        title: "name",
        item: {
          key: "",
          label: "Game",
          type: "object",
          fields: [
            { key: "id", label: "ID", type: "text" },
            { key: "name", label: "Name", type: "text" },
            { key: "homePrice", label: "Home price", type: "number" },
          ],
        },
      },
    ],
  };
  await page.route(`**/api/websites/sites/${site.id}/content`, (route) =>
    route.fulfill({
      json: {
        commit: "9a8b7c6d5e4f" + "0".repeat(28),
        branch: "main",
        schema: false,
        files: [
          {
            path: "games.json",
            label: "Games",
            schema,
            value: gamesValue,
            source: JSON.stringify(gamesValue, null, 2),
          },
        ],
      },
    }),
  );
  const draftValue = structuredClone(gamesValue);
  draftValue.games[1].name = "ARK: Survival Evolved (PvE)";
  await page.route(`**/api/websites/sites/${site.id}/draft`, (route) =>
    route.fulfill({
      json: {
        baseCommit: "4f1c9e2a7b3d" + "0".repeat(28),
        headCommit: "4f1c9e2a7b3d" + "0".repeat(28),
        version: 3,
        operations: [],
        updatedBy: "site-admin",
        updatedAt: iso(-700000),
        reviewState: "editing",
        files: [{ path: "games.json", source: "", value: draftValue }],
        changes: [
          {
            path: "games.json",
            pointer: "/games/1/name",
            op: "set",
            before: "ARK: Survival Evolved",
            after: "ARK: Survival Evolved (PvE)",
            changed: true,
          },
          {
            path: "pages/about.json",
            pointer: "/story",
            op: "set",
            before: "",
            after: "Started by gamers.",
            changed: true,
          },
        ],
        assets: [],
        code: [],
      },
    }),
  );

  // Previews: none, then the draft builds while the live one is ready.
  let previews = [];
  await page.route(`**/api/websites/sites/${site.id}/previews`, (route) => {
    if (route.request().method() === "POST") {
      const p = preview("d1", "draft", draft, {
        state: "building",
        step: "Building the image",
        log: "Fetching public-website at 4f1c9e2a7b3d.\nApplying 1 changed files from draft version 3.\nBuilding wmi-preview/x:d1 with Dockerfile on the agent.\n#5 [build 4/6] RUN npm ci\n",
        url: "",
      });
      previews = [p, ...previews];
      return route.fulfill({ status: 202, json: p });
    }
    return route.fulfill({ json: previews });
  });
  // The preview hosts: the site's pages, sandboxed as Core serves them.
  const sandbox =
    "sandbox allow-scripts allow-popups allow-popups-to-escape-sandbox; frame-ancestors " +
    origin +
    "; form-action 'none'; base-uri 'self'; object-src 'none'";
  await page.route(/^http:\/\/p-[a-z]{24}\.preview\.wmi\.test\//, (route) => {
    const url = new URL(route.request().url());
    if (url.pathname === "/.well-known/wemanageit-preview/bridge.js")
      return route.fulfill({
        contentType: "text/javascript",
        body: bridge,
        headers: { "X-Content-Type-Options": "nosniff" },
      });
    if (url.pathname.startsWith("/assets/"))
      return route.fulfill({ contentType: "image/png", body: "" });
    return route.fulfill({
      contentType: "text/html; charset=utf-8",
      body: page_(url.host, url.pathname),
      headers: { "Content-Security-Policy": sandbox },
    });
  });

  await page.goto(base + "/#Preview");
  // The site list loads when the app starts.
  await page.reload();
  await expect(page.getByRole("heading", { name: "Preview" })).toBeVisible();
  const draftLane = page.locator(".pv-lane", {
    has: page.getByRole("heading", { name: "Draft" }),
  });
  const liveLane = page.locator(".pv-lane", {
    has: page.getByRole("heading", { name: "Live" }),
  });
  await expect(draftLane.getByText("Not built")).toBeVisible();

  // Building shows the steps and the build's output as it comes.
  previews = [preview("l1", "live", live)];
  await draftLane.getByRole("button", { name: "Build draft preview" }).click();
  await expect(draftLane.getByText("Building", { exact: true })).toBeVisible();
  await expect(draftLane.locator('[aria-current="step"]')).toHaveText(
    /Build the image/,
  );
  await expect(draftLane.getByText("RUN npm ci")).toBeVisible();
  await expect(
    liveLane.getByRole("link", { name: "Open preview" }),
  ).toHaveAttribute("href", `http://${live}/`);
  await shot("building");

  // Once both are ready, they open side by side.
  previews = [preview("d1", "draft", draft), preview("l1", "live", live)];
  await page.reload();
  const compare = page.locator(".cmp");
  await expect(
    compare.getByRole("heading", { name: "Side by side" }),
  ).toBeVisible();
  const frames = compare.locator("iframe");
  await expect(frames).toHaveCount(2);
  for (const f of await frames.all()) {
    await expect(f).toHaveAttribute(
      "sandbox",
      "allow-scripts allow-popups allow-popups-to-escape-sandbox",
    );
    await expect(f).toHaveAttribute("referrerpolicy", "no-referrer");
  }
  await expect(frames.first()).toHaveAttribute("src", `http://${live}/`);
  await expect(frames.last()).toHaveAttribute("src", `http://${draft}/`);
  // The bridge reports the page: the name is on it, the About story not.
  await expect(compare.getByText("1 of 2 changes on this page")).toBeVisible();
  await compare.getByText("Changes not shown on this page").click();
  await expect(compare.locator(".cmp-elsewhere li")).toHaveText(
    "story: empty → Started by gamers.",
  );
  await shot("side-by-side");

  // Scrolling one scrolls the other.
  const liveFrame = page.frameLocator(".cmp iframe >> nth=0");
  const draftFrame = page.frameLocator(".cmp iframe >> nth=1");
  await draftFrame.locator("footer").evaluate(() => window.scrollTo(0, 900));
  await expect
    .poll(() => liveFrame.locator("body").evaluate(() => window.scrollY))
    .toBeGreaterThan(300);

  // Find in Content names the field a region shows and opens it.
  // At 100% zoom, so clicks land where the element is drawn.
  await compare.getByLabel("Zoom").selectOption("1");
  await compare.getByRole("button", { name: "Find in Content" }).click();
  await draftFrame.locator("h2", { hasText: "ARK" }).click();
  await expect(
    compare.getByText("Games › ARK: Survival Evolved › Name"),
  ).toBeVisible();
  await expect(compare.getByText("games.json#/games/1/name")).toBeVisible();
  await compare.getByRole("button", { name: "Find in Content" }).click();

  // Following a link in one frame takes the other to the same page.
  await draftFrame.getByRole("link", { name: "All games" }).click();
  await expect(frames.first()).toHaveAttribute("src", `http://${live}/games`);
  await expect(compare.locator("#cmp-path")).toHaveValue("/games");

  // Comparing pages: the home page shows the draft's change, the games
  // page shows the same in both builds.
  await compare.locator("#cmp-route-list").fill("/\n/games");
  await compare.getByRole("button", { name: "Compare pages" }).click();
  const results = compare.locator(".cmp-results li");
  await expect(results).toHaveCount(2, { timeout: 60000 });
  await expect(results.nth(0)).toContainText("Different");
  await expect(results.nth(1)).toContainText("Same");
  await results.nth(0).getByRole("button", { name: "Show lines" }).click();
  await expect(results.nth(0).locator(".cmp-diff")).toContainText(
    "ARK: Survival Evolved (PvE)",
  );
  await shot("compare-pages");

  // Clicking Open in Content goes to the field's file.
  await compare.getByRole("button", { name: "Find in Content" }).click();
  await compare.locator("#cmp-path").fill("/");
  await compare.getByRole("button", { name: "Open", exact: true }).click();
  await draftFrame.locator("h2", { hasText: "Minecraft" }).click();
  await compare.getByRole("button", { name: "Open in Content" }).click();
  await page.waitForURL(/#Content/);

  // On a phone, one build shows at a time with a switch between them.
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto(base + "/#Preview");
  await expect(compare.getByRole("group", { name: "Show" })).toBeVisible();
  await expect(frames.first()).toBeHidden();
  await expect(frames.last()).toBeVisible();
  await compare
    .getByRole("group", { name: "Show" })
    .getByRole("button", { name: "Live" })
    .click();
  await expect(frames.first()).toBeVisible();
  await expect(frames.last()).toBeHidden();
  const overflow = await page.evaluate(
    () =>
      document.documentElement.scrollWidth -
      document.documentElement.clientWidth,
  );
  assert.equal(overflow, 0, "no horizontal scroll on a phone");
  await shot("phone");

  assert.deepEqual(errors, []);
  console.log("websites preview browser test passed");
} catch (e) {
  await shot("failure");
  throw e;
} finally {
  await browser.close();
  server?.kill();
}
