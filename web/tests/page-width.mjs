// Page width in a real browser against the built app (npm run build), with
// Core's API mocked: at 1280, 1920 and 2560 px the Scripts editor grows with
// the window and fills its height, while the Infrastructure overview stops
// at the bounded width; the splitters move by pointer and keyboard and are
// saved to the account; and neither page scrolls sideways at 320 px.
//
//   node tests/page-width.mjs [dist]
//
// WMI_TEST_SHOTS, when set, is a folder for screenshots, named with
// WMI_TEST_LABEL; WMI_SHOTS_ONLY takes them without the checks.
import { chromium } from "@playwright/test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const web = path.join(path.dirname(fileURLToPath(import.meta.url)), "..");
const dist = path.resolve(process.argv[2] || path.join(web, "dist"));
if (!fs.existsSync(path.join(dist, "index.html")))
  throw new Error("Build the app first (npm run build), or pass its folder");
const shots = process.env.WMI_TEST_SHOTS;
const label = process.env.WMI_TEST_LABEL
  ? process.env.WMI_TEST_LABEL + "-"
  : "";
const only = !!process.env.WMI_SHOTS_ONLY;
if (shots) fs.mkdirSync(shots, { recursive: true });
const types = {
  ".js": "text/javascript",
  ".css": "text/css",
  ".html": "text/html",
  ".svg": "image/svg+xml",
  ".json": "application/json",
  ".woff2": "font/woff2",
  ".png": "image/png",
};

const servers = ["edge-1", "edge-2", "db-1", "build-1"].map((name, i) => ({
  id: "e" + (i + 1),
  name,
  kind: "docker",
  endpoint: "agent://e" + (i + 1),
  tags: ["production"],
  status: "online",
}));
const code = `// Reports the services that restarted since the last run.
export async function main(server: string, hours = 24) {
  const since = new Date(Date.now() - hours * 3_600_000);
  const response = await fetch(\`https://status.example.com/\${server}\`);
  const services: { name: string; restartedAt: string }[] =
    await response.json();
  return services
    .filter((s) => new Date(s.restartedAt) > since)
    .map((s) => s.name);
}
`;
const schema = {
  type: "object",
  properties: {
    server: { type: "string", description: "The server to report on" },
    hours: { type: "integer", default: 24 },
  },
  required: ["server"],
};
const scripts = [
  "Restarted Services",
  "Rotate Logs",
  "Check Certificates",
  "Export Inventory",
].map((name, i) => ({
  id: "a" + (i + 1),
  name,
  description: "Runs every night.",
  runtime: "typescript",
  script: code,
  network: "bridge",
  timeoutSeconds: 60,
  secrets: {},
  settings: {},
  schema,
  codebase: "",
  version: 3,
  arguments: {},
  draft: null,
  lastRun: null,
  updatedAt: "2026-12-01T09:00:00Z",
}));
const now = new Date().toISOString();
const answers = {
  "/actions/a1/runs": [],
  "/actions/a1/workflow-runs": [],
  "/actions/a1/versions": [],
  "/actions/languages": [],
  "/stack-values": [],
  "/infrastructure/overview": {
    generatedAt: now,
    liveSeconds: 600,
    intervalSeconds: 60,
    counts: {
      servers: 4,
      online: 4,
      offline: 0,
      critical: 0,
      warnings: 1,
      firing: 1,
      imageUpdates: 3,
      failedDeployments: 0,
    },
    servers: servers.map((s, i) => ({
      environmentId: s.id,
      name: s.name,
      kind: s.kind,
      tags: s.tags,
      supported: true,
      agent: {
        online: true,
        lastSeen: now,
        mode: "agent",
        approved: true,
        revoked: false,
      },
      latest: {
        at: now,
        cpu: 12 + i * 9,
        memoryUsed: (3 + i) * 2 ** 30,
        memoryTotal: 16 * 2 ** 30,
        diskUsed: (40 + i * 12) * 2 ** 30,
        diskTotal: 200 * 2 ** 30,
        disks: [],
      },
      lastAttempt: now,
      lastError: "",
      thresholds: { cpu: 90, memory: 90, disk: 90 },
      alerts: [],
    })),
    items: [],
    unavailable: [],
  },
  "/me": { id: "u1", username: "ada", role: "admin", displayName: "Ada" },
  "/auth/status": { setupRequired: false },
  "/settings": { instanceName: "Example", refreshSeconds: 600 },
  "/environments": servers,
  "/actions": scripts,
  "/actions/a1": scripts[0],
  "/actions/runtime": {
    declarations: "",
    denoVersion: "2.5.0",
    runtimes: [
      {
        id: "typescript",
        name: "TypeScript",
        kind: "script",
        available: true,
        extension: "ts",
        language: "typescript",
      },
    ],
  },
  "/me/sections": { hidden: [], sidebarCollapsed: false, locks: {} },
};

const browser = await chromium.launch({
  headless: true,
  ...(process.env.WMI_BROWSER_EXECUTABLE
    ? { executablePath: process.env.WMI_BROWSER_EXECUTABLE }
    : { channel: "msedge" }),
});
const saved = [];
async function open(width, height, hash) {
  const context = await browser.newContext({
    viewport: { width, height },
    reducedMotion: "reduce",
    colorScheme: "dark",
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
        contentType: types[path.extname(file)] || "application/octet-stream",
      });
    }
    const p = url.pathname.slice(4);
    if (p === "/me/sections" && request.method() === "PUT") {
      saved.push(request.postDataJSON());
      return route.fulfill({ json: answers["/me/sections"] });
    }
    if (p === "/events") return route.abort();
    if (p in answers) return route.fulfill({ json: answers[p] });
    return route.fulfill({ status: 404, json: { error: "Not found" } });
  });
  const page = await context.newPage();
  page.on("pageerror", (e) => errors.push(`${hash}: ${e.message}`));
  await page.goto("http://wmi.test/" + hash);
  return page;
}
const errors = [];
const box = (page, selector) => page.locator(selector).first().boundingBox();
const shoot = async (page, name) => {
  if (shots)
    await page.screenshot({ path: path.join(shots, label + name + ".png") });
};
async function openScript(page) {
  await page
    .getByRole("heading", { name: "Scripts", level: 1 })
    .or(page.locator(".studio"))
    .first()
    .waitFor();
  const row = page.getByRole("treeitem", { name: /Restarted Services/ });
  const button = page.getByRole("button", { name: /Restarted Services/ });
  await row.or(button).first().click();
  await page.locator(".region-code .monaco-editor").first().waitFor();
  await page.waitForTimeout(400);
}

try {
  const sizes = [
    [1280, 800],
    [1920, 1080],
    [2560, 1440],
  ];
  const editors = [],
    overviews = [];
  for (const [width, height] of sizes) {
    const page = await open(width, height, "#Actions");
    await openScript(page);
    await shoot(page, `scripts-${width}`);
    if (!only) {
      assert.equal(
        await page.locator(".main-shell").getAttribute("data-width"),
        "full",
      );
      const frame = await box(page, ".studio-frame"),
        editor = await box(page, ".region-code"),
        shell = await box(page, ".main-shell");
      editors.push(editor);
      // The frame spans the content area but for the page's own padding, and
      // reaches the foot of the window.
      assert.ok(frame.width >= shell.width - 64, `frame at ${width}`);
      const foot = frame.y + frame.height;
      assert.ok(foot <= height || frame.height <= 641, `foot at ${width}`);
      assert.ok(foot >= height - 40, `short at ${width}: ${foot}`);
    }
    await page.goto("http://wmi.test/#Infrastructure%20overview");
    await page
      .locator("h1:visible", { hasText: "Infrastructure Overview" })
      .waitFor();
    await page.waitForTimeout(400);
    await shoot(page, `infrastructure-overview-${width}`);
    if (!only) {
      assert.equal(
        await page.locator(".main-shell").getAttribute("data-width"),
        "bounded",
      );
      overviews.push(await box(page, "#main-content"));
    }
    await page.context().close();
  }
  if (!only) {
    // Scripts' working area grows at every step, in both directions.
    for (const side of ["width", "height"])
      assert.ok(
        editors[0][side] < editors[1][side] &&
          editors[1][side] < editors[2][side],
        side + " " + editors.map((e) => Math.round(e[side])).join(", "),
      );
    assert.ok(editors[2].width > 1300, `editor ${editors[2].width}`);
    // The overview fills a small window and stops at the bounded width.
    assert.ok(overviews.every((o) => o.width <= 1800));
    assert.equal(Math.round(overviews[2].width), 1800);

    // Splitters.
    const page = await open(1920, 1080, "#Actions");
    await openScript(page);
    const list = page.getByRole("separator", {
      name: "Resize the script list",
    });
    const before = await box(page, ".region-scripts");
    const now = Number(await list.getAttribute("aria-valuenow"));
    await list.focus();
    await page.keyboard.press("Shift+ArrowRight");
    assert.equal(Number(await list.getAttribute("aria-valuenow")), now + 5);
    const after = await box(page, ".region-scripts");
    assert.ok(after.width > before.width + 40, "keyboard resizes the list");
    const results = page.getByRole("separator", {
      name: "Resize the results",
    });
    const grip = await results.boundingBox(),
      editor = await box(page, ".region-code");
    await page.mouse.move(grip.x + grip.width / 2, grip.y + grip.height / 2);
    await page.mouse.down();
    await page.mouse.move(grip.x + grip.width / 2, grip.y - 100, { steps: 5 });
    await page.mouse.up();
    const smaller = await box(page, ".region-code");
    assert.ok(smaller.height < editor.height - 80, "dragging resizes results");
    // Saved once each has rested, one pane at a time.
    await page.waitForTimeout(900);
    const panes = Object.assign({}, ...saved.map((s) => s.panes));
    assert.deepEqual(Object.keys(panes).sort(), [
      "scripts/list",
      "scripts/results",
    ]);
    assert.equal(saved.length, 2, "a drag saves once");
    // Another browser of the same person opens with them.
    answers["/me"].sections = { ...answers["/me/sections"], panes };
    const again = await open(1920, 1080, "#Actions");
    await openScript(again);
    const kept = await box(again, ".region-scripts");
    assert.ok(Math.abs(kept.width - after.width) < 3, "sizes are remembered");

    // Small screens keep their own layout.
    for (const hash of ["#Actions", "#Infrastructure%20overview"]) {
      const phone = await open(320, 700, hash);
      await phone.locator("#main-content h1:visible").first().waitFor();
      await phone.waitForTimeout(400);
      const over = await phone.evaluate(
        () => document.documentElement.scrollWidth - window.innerWidth,
      );
      assert.ok(over <= 0, `${hash} scrolls ${over} px sideways at 320 px`);
      await phone.context().close();
    }
    assert.deepEqual(errors, []);
    console.log(
      `ok  editor ${editors.map((e) => `${Math.round(e.width)}x${Math.round(e.height)}`).join(", ")}; overview ${overviews.map((o) => Math.round(o.width)).join(", ")}`,
    );
  }
} finally {
  await browser.close();
}
