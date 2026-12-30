// Onboarding (docs/ONBOARDING.md) in a real browser against the built app
// (npm run build), with Core's API mocked: a first administrator's welcome
// page opens by itself once, the checklist ticks itself, the main tour runs
// by keyboard alone with focus kept in its card, an invited viewer is told
// only of pages they have, What's New opens once per version, the Help menu
// has its entries, a page's tour banner stays away once dismissed, the demo's
// banner starts the tour of the main pages, the sample data switch works, a
// plugin's tour says whose it is and starts nowhere but on its page, opening
// a page's link changes nothing, and nothing scrolls sideways at 320 px.
//
//   node tests/onboarding.mjs [dist]
//
// WMI_TEST_SHOTS, when set, is a folder for screenshots, light and dark.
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

const servers = ["edge-1", "edge-2", "db-1"].map((name, i) => ({
  id: "e" + (i + 1),
  name,
  kind: "docker",
  endpoint: "agent://e" + (i + 1),
  tags: ["production"],
  status: "online",
}));
const health = {
  checks: [
    ["database", "ready", "Connected and up to date"],
    ["cache", "ready", "Connected"],
    ["address", "ready", "https://manage.example.com"],
    ["time-zone", "ready", "Europe/Amsterdam"],
    ["email", "setup", "Not set, invitations are links only"],
    ["core-backup", "setup", "No schedule yet"],
  ].map(([key, state, detail]) => ({ key, state, detail })),
};
const news = {
  version: "2.0.0",
  updated: "2026-12-20T09:00:00Z",
  entries: [
    {
      number: 3,
      date: "2026-12-20",
      kind: "new",
      area: "Backup",
      title: "Restore Tests",
      text: "A policy can test its own restore.",
      page: "Backups",
      role: "viewer",
      new: true,
    },
    {
      number: 2,
      date: "2026-12-18",
      kind: "changed",
      area: "Monitoring",
      title: "Quieter Alerts",
      text: "Repeats of one problem arrive as one alert.",
      page: "Alerts",
      role: "viewer",
      new: true,
    },
  ],
};
const adminKeys = [
  "server",
  "monitor",
  "channel",
  "two-factor",
  "backup",
  "invite",
  "git",
  "sections",
];

/** A stand-in for Core's onboarding of one person. */
function core({ role = "admin", first = true, whatsNew = false } = {}) {
  const me = {
    seen: !first,
    goals: [],
    hints: true,
    dismissed: false,
    news: whatsNew,
    tours: {},
    done: new Set(["two-factor"]),
    marks: {},
  };
  const keys =
    role === "admin" ? adminKeys : ["notifications", "two-factor", "sections"];
  const state = () => {
    const items = keys.map((key) => ({
      key,
      state: me.done.has(key) ? "done" : (me.marks[key] ?? "open"),
      detected: me.done.has(key),
    }));
    return {
      enabled: true,
      showWelcome: !me.seen,
      setup: role === "admin",
      goals: me.goals,
      hints: me.hints,
      checklist: {
        items,
        finished: items.filter((i) => i.state !== "open").length,
        total: items.length,
        dismissed: me.dismissed,
      },
      tours: me.tours,
      news: me.news,
      showNews: me.news && me.seen,
      requireTour: false,
      message: "Questions? Ask the operations team.\n<b>Not markup</b>",
      links: [{ label: "House Rules", url: "https://help.example.com/rules" }],
      hiddenCards: [],
    };
  };
  const answer = (method, p, body) => {
    if (p === "/me/onboarding" && method === "PUT") {
      if (body.welcomeSeen) me.seen = true;
      if (body.newsSeen) me.news = false;
      if (body.goals) me.goals = body.goals;
      if ("hints" in body) me.hints = body.hints;
      if ("checklistDismissed" in body) me.dismissed = body.checklistDismissed;
    }
    const item = /^\/me\/onboarding\/items\/(.+)$/.exec(p);
    if (item) me.marks[item[1]] = body.state === "auto" ? "open" : body.state;
    const tour = /^\/me\/onboarding\/tours\/(.+)$/.exec(p);
    if (tour)
      me.tours[decodeURIComponent(tour[1])] = {
        ...body,
        at: "2026-12-20T09:00:00Z",
      };
    if (p === "/me/onboarding/whats-new") return news;
    return p.startsWith("/me/onboarding") ? state() : undefined;
  };
  return { me, role, answer };
}

const browser = await chromium.launch({
  headless: true,
  ...(process.env.WMI_BROWSER_EXECUTABLE
    ? { executablePath: process.env.WMI_BROWSER_EXECUTABLE }
    : { channel: "msedge" }),
});
const errors = [],
  outside = [];
async function open(
  person,
  {
    at = "",
    width = 1440,
    height = 900,
    scheme = "dark",
    plugins = [],
    changes,
    extra = {},
    locale,
  } = {},
) {
  const context = await browser.newContext({
    viewport: { width, height },
    reducedMotion: "reduce",
    colorScheme: scheme,
    ...(locale ? { locale } : {}),
  });
  const answers = {
    "/me": {
      id: "u-" + person.role,
      username: "ada",
      role: person.role,
      displayName: "Ada",
    },
    "/auth/status": { setupRequired: false },
    "/settings": { instanceName: "Example", refreshSeconds: 600 },
    "/environments": servers,
    // The classic header; workspace-switcher.mjs covers Help in the new one.
    "/me/sections": {
      hidden: [],
      sidebarCollapsed: false,
      locks: {},
      switcher: "classic",
    },
    "/onboarding/health": health,
    "/flows": [],
    "/plugins": plugins,
    ...Object.fromEntries(plugins.map((p) => ["/plugins/" + p.id, p])),
    ...extra,
  };
  // Nothing may leave for another host.
  context.on("request", (r) => {
    const u = new URL(r.url());
    if (/^https?:$/.test(u.protocol) && u.host !== "wmi.test")
      outside.push(r.url());
  });
  await context.route("http://wmi.test/**", async (route) => {
    const request = route.request(),
      url = new URL(request.url());
    if (!url.pathname.startsWith("/api/")) {
      const file = path.join(
        dist,
        /\.\w+$/.test(url.pathname) && !url.pathname.startsWith("/tour/")
          ? url.pathname
          : "index.html",
      );
      if (!fs.existsSync(file)) return route.fulfill({ status: 404 });
      return route.fulfill({
        body: fs.readFileSync(file),
        contentType: types[path.extname(file)] || "application/octet-stream",
      });
    }
    const p = url.pathname.slice(4);
    if (p === "/events") return route.abort();
    if (request.method() !== "GET") changes?.push(`${request.method()} ${p}`);
    const own = person.answer(
      request.method(),
      p,
      request.postData() ? request.postDataJSON() : {},
    );
    if (own) return route.fulfill({ json: own });
    if (p in answers) return route.fulfill({ json: answers[p] });
    return route.fulfill({ status: 404, json: { error: "Not found" } });
  });
  const page = await context.newPage();
  // Where only changes are looked for, most answers are 404: a page may fail.
  if (!changes) page.on("pageerror", (e) => errors.push(`${at}: ${e.message}`));
  await page.goto("http://wmi.test/" + at);
  return page;
}
const shoot = async (page, name) => {
  if (!shots) return;
  await page.waitForTimeout(300);
  await page.screenshot({ path: path.join(shots, name + ".png") });
};
const card = (page) => page.locator(".tour-card");
const inCard = (page) =>
  page.evaluate(() => !!document.activeElement?.closest(".tour-card"));
const sideways = (page) =>
  page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
async function check(name, run) {
  await run();
  console.log("ok  " + name);
}

try {
  await check("a first administrator is welcomed once", async () => {
    const person = core();
    const page = await open(person);
    await page
      .getByRole("heading", { level: 1, name: /^Welcome to .*, Ada$/ })
      .waitFor();
    await page.getByText("Needs Setup").first().waitFor();
    // The administrator's words are text, never markup.
    await page.getByText("<b>Not markup</b>").waitFor();
    const link = page.getByRole("link", { name: "House Rules" });
    assert.match(await link.getAttribute("rel"), /noopener/);
    // No sample data switch where the server has no sandbox.
    assert.equal(await page.getByText(/sample data/i).count(), 0);
    await shoot(page, "welcome-admin-dark");
    assert.equal(person.me.seen, true);
    await page.goto("http://wmi.test/");
    await page.locator("#main-content h1:visible").first().waitFor();
    assert.equal(
      await page.getByRole("heading", { name: /^Welcome to/ }).count(),
      0,
    );
    // It stays at its own address.
    await page.goto("http://wmi.test/welcome");
    await page.getByRole("heading", { name: /^Welcome to/ }).waitFor();
    await page.context().close();
  });

  await check("the checklist ticks itself and takes marks", async () => {
    const person = core({ first: false });
    const page = await open(person, { at: "#Welcome" });
    const list = page.getByRole("region", { name: "Setup Checklist" });
    await list.getByText("1 of 8 done").waitFor();
    // Someone adds a server: the list reads it when the page is next opened.
    person.me.done.add("server");
    await page.goto("http://wmi.test/#Alerts");
    await page.goto("http://wmi.test/#Welcome");
    await list.getByText("2 of 8 done").waitFor();
    await list
      .getByRole("button", { name: "More actions for Connect Git" })
      .click();
    await page.getByRole("menuitem", { name: "Skip This" }).click();
    await list.getByText("3 of 8 done").waitFor();
    assert.equal(person.me.marks.git, "skipped");
    await list.getByText("Skipped", { exact: true }).waitFor();
    await page
      .getByRole("link", { name: "Setup Checklist: 3 of 8 done" })
      .waitFor();
    await list.getByRole("button", { name: "Dismiss Checklist" }).click();
    await page.getByRole("button", { name: "Show the Checklist" }).waitFor();
    assert.equal(await page.locator(".ob-ring").count(), 0);
    await page.context().close();
  });

  await check("a German browser gets the tour in German", async () => {
    const page = await open(core({ first: false }), {
      at: "#Flows",
      locale: "de-AT",
    });
    const banner = page.getByRole("region", { name: "Page tour" });
    await banner.getByText("Neu bei Flows?").waitFor();
    await shoot(page, "banner-de");
    await page.goto("http://wmi.test/#Welcome?tour=core");
    await card(page).getByText("Schritt 1 von 8").waitFor();
    assert.equal(await page.locator(".tour").getAttribute("lang"), "de");
    await card(page).getByRole("button", { name: "Weiter" }).click();
    await card(page)
      .getByRole("heading", { name: "Von hier aus alles finden" })
      .waitFor();
    await shoot(page, "tour-de");
    await page.keyboard.press("Escape");
    await page.context().close();
    // A language the tours lack is English.
    const other = await open(core({ first: false }), {
      at: "#Flows",
      locale: "nl-NL",
    });
    await other
      .getByRole("region", { name: "Page tour" })
      .getByText("New to Flows?")
      .waitFor();
    await other.context().close();
  });

  await check("the main tour works by keyboard alone", async () => {
    const person = core({ first: false });
    const page = await open(person, { at: "#Welcome" });
    const start = page.getByRole("button", { name: /Take the 2-Minute Tour/ });
    await start.focus();
    await page.keyboard.press("Enter");
    await card(page).getByText("Step 1 of 8").waitFor();
    assert.ok(await inCard(page), "focus moves into the card");
    // The live region says the step.
    assert.match(
      await page.locator(".tour [role=status]").textContent(),
      /^Step 1 of 8\. Everything has a workspace/,
    );
    // Tab goes round inside the card, both ways.
    for (const key of ["Tab", "Tab", "Tab", "Tab", "Shift+Tab", "Shift+Tab"]) {
      await page.keyboard.press(key);
      assert.ok(await inCard(page), key + " leaves the card");
    }
    await page.keyboard.press("ArrowRight");
    await card(page).getByText("Step 2 of 8").waitFor();
    await shoot(page, "tour-dark");
    // The spotlight is on the search box.
    const spot = await page.locator(".tour-spot").boundingBox(),
      search = await page.locator('[data-tour="search"]').boundingBox();
    assert.ok(spot.x <= search.x && spot.y <= search.y);
    // Search does not open over the tour.
    const dialogs = page.locator("[role=dialog], dialog[open]"),
      before = await dialogs.count();
    await page.keyboard.press("Control+k");
    await page.waitForTimeout(200);
    assert.equal(await dialogs.count(), before);
    await page.keyboard.press("ArrowLeft");
    await card(page).getByText("Step 1 of 8").waitFor();
    for (let i = 2; i <= 8; i++) {
      await page.keyboard.press("ArrowRight");
      await card(page).getByText(`Step ${i} of 8`).waitFor();
    }
    // The last step waits for Done.
    await page.keyboard.press("ArrowRight");
    await card(page).getByText("Step 8 of 8").waitFor();
    await card(page).getByRole("button", { name: "Done" }).focus();
    await page.keyboard.press("Enter");
    await card(page).waitFor({ state: "detached" });
    assert.equal(person.me.tours.core.outcome, "completed");
    assert.ok(!(await page.locator("#root").getAttribute("inert")));

    // Escape closes it, and focus returns to what opened it.
    await page.goto("http://wmi.test/#Welcome");
    await start.focus();
    await page.keyboard.press("Enter");
    await card(page).waitFor();
    await page.keyboard.press("Escape");
    await card(page).waitFor({ state: "detached" });
    assert.ok(
      await start.evaluate((b) => b === document.activeElement),
      "focus returns",
    );
    assert.equal(person.me.tours.core.outcome, "skipped");
    await page.context().close();
  });

  await check("an invited viewer sees only what they have", async () => {
    const person = core({ role: "viewer" });
    const page = await open(person);
    await page
      .getByRole("heading", { level: 1, name: "Welcome, Ada" })
      .waitFor();
    await page.getByText(/as a Viewer/).waitFor();
    assert.equal(await page.getByText("Is This Install Healthy?").count(), 0);
    assert.equal(await page.getByText("Add Your First Server").count(), 0);
    const offered = await page
      .locator(".ob-cards a[href^='#']")
      .evaluateAll((a) => a.map((x) => x.getAttribute("href")));
    assert.ok(offered.length >= 2, offered.join(" "));
    await shoot(page, "welcome-viewer-dark");
    await page.context().close();
  });

  await check("What's New opens once per version", async () => {
    const person = core({ first: false, whatsNew: true });
    const page = await open(person);
    const panel = page.getByRole("dialog", { name: /What's New In 2\.0\.0/ });
    await panel.waitFor();
    await panel.getByRole("heading", { name: "Restore Tests" }).waitFor();
    await shoot(page, "whats-new-dark");
    await panel.getByRole("button", { name: "Got It" }).click();
    await panel.waitFor({ state: "detached" });
    assert.equal(person.me.news, false);
    await page.goto("http://wmi.test/#Alerts");
    await page.reload();
    await page.locator("#main-content h1:visible").first().waitFor();
    await page.waitForTimeout(500);
    assert.equal(await panel.count(), 0, "it does not open again");
    // It stays under Help, and closing returns focus there.
    const help = page.getByRole("button", { name: "Help", exact: true });
    await help.click();
    await page.getByRole("menuitem", { name: /What's New/ }).click();
    await panel.waitFor();
    await page.keyboard.press("Escape");
    await panel.waitFor({ state: "detached" });
    assert.ok(await help.evaluate((b) => b === document.activeElement));
    await page.context().close();
  });

  await check("the Help menu and a page's tour banner", async () => {
    const person = core({ first: false });
    const page = await open(person, { at: "#Flows" });
    const banner = page.getByRole("region", { name: "Page tour" });
    await banner.getByText("New to Flows?").waitFor();
    const help = page.getByRole("button", { name: "Help", exact: true });
    await help.focus();
    await page.keyboard.press("Enter");
    const menu = page.getByRole("menu", { name: "Help" });
    for (const name of [
      "Welcome Page",
      "Take the Tour",
      /Tour of This Page/,
      /Setup Checklist/,
      /What's New/,
      "Documentation",
      "Keyboard Shortcuts",
    ])
      await menu.getByRole("menuitem", { name }).waitFor();
    await menu.getByRole("menuitemcheckbox", { name: /Help Hints/ }).waitFor();
    await shoot(page, "help-dark");
    await page.keyboard.press("ArrowDown");
    assert.ok(
      await menu
        .getByRole("menuitem", { name: "Take the Tour" })
        .evaluate((b) => b === document.activeElement),
    );
    await page.keyboard.press("Escape");
    assert.ok(await help.evaluate((b) => b === document.activeElement));
    await banner.getByRole("button", { name: "Not Now" }).click();
    await banner.waitFor({ state: "detached" });
    assert.equal(person.me.tours["page:flows"].outcome, "dismissed");
    await page.reload();
    await page.getByRole("heading", { level: 1, name: "Flows" }).waitFor();
    await page.waitForTimeout(400);
    assert.equal(await banner.count(), 0);
    // Its own address still plays it.
    await page.goto("http://wmi.test/tour/flows");
    await card(page).getByText("Your Flows").waitFor();
    await page.keyboard.press("Escape");
    await page.context().close();
  });

  await check("the tour of the main pages", async () => {
    const titles = [
      "Start Here",
      "Your Servers",
      "Stacks",
      "Monitors",
      "Metrics and Logs",
      "Backups",
      "Automation",
      "Alerts",
    ];
    const person = core({ first: false });
    const page = await open(person, {
      at: "#Alerts",
      extra: { "/auth/status": { setupRequired: false, demo: {} } },
    });
    // The banner of the demo starts it.
    const start = page
      .locator(".demo-banner")
      .getByRole("button", { name: "Take the Tour" });
    await start.click();
    for (const [i, title] of titles.entries()) {
      await card(page)
        .getByText(`Step ${i + 1} of ${titles.length}`)
        .waitFor();
      await card(page).getByRole("heading", { name: title }).waitFor();
      // Every step points at its own page's title.
      await page.locator(".tour-spot").waitFor();
      if (i === 1) await shoot(page, "tour-pages-dark");
      if (i < titles.length - 1) await page.keyboard.press("ArrowRight");
    }
    await card(page).getByRole("button", { name: "Done" }).click();
    await card(page).waitFor({ state: "detached" });
    assert.equal(person.me.tours.pages.outcome, "completed");
    await page.goto("http://wmi.test/tour/pages");
    await card(page).getByText("Step 1 of 8").waitFor();
    await page.keyboard.press("Escape");
    await page.context().close();
  });

  await check("the sample data switch", async () => {
    const sample = { state: "off" },
      changes = [];
    const page = await open(core({ first: false }), {
      at: "#Welcome",
      changes,
      extra: { "/sample-data": sample },
    });
    const toggle = page.getByRole("switch", { name: /sample data/ });
    await toggle.waitFor();
    assert.equal(await toggle.getAttribute("aria-checked"), "false");
    // What Core answers next is what the switch then shows.
    sample.state = "ready";
    await toggle.click();
    await page.getByRole("button", { name: "Open the Sample" }).waitFor();
    assert.equal(await toggle.getAttribute("aria-checked"), "true");
    sample.state = "off";
    await toggle.click();
    await page
      .getByRole("button", { name: "Open the Sample" })
      .waitFor({ state: "detached" });
    assert.deepEqual(changes, ["POST /sample-data", "DELETE /sample-data"]);
    sample.unavailable = "Not on this server";
    await page.reload();
    await page.getByRole("heading", { name: /^Welcome to/ }).waitFor();
    await page.waitForTimeout(400);
    assert.equal(await toggle.count(), 0);
    await page.context().close();
  });

  await check("a plugin's tour stays with its page", async () => {
    const id = "dev.example.panel",
      hash = "#plugin/" + id;
    const plugin = {
      id,
      version: "1.0.0",
      tier: "community",
      source: "upload",
      sourceName: "Uploaded",
      configured: false,
      values: {},
      saved: [],
      operations: [],
      testedAt: null,
      testOk: null,
      testError: "",
      revision: 1,
      manifest: {
        api: 21,
        id,
        version: "1.0.0",
        name: "Example Panel",
        publisher: "Example",
        summary: "Game servers",
        category: "other",
        license: "MIT",
        connection: { fields: [] },
        handlers: { list: { export: "list", mode: "read" } },
        page: {
          title: "Servers",
          tabs: [],
          tour: {
            version: 1,
            steps: [
              {
                target: "page-title",
                title: "Your Servers",
                text: "See [Alerts](#Alerts), not [this](#Welcome?tour=core).",
              },
              { title: "Done", text: "That is all." },
            ],
          },
        },
      },
    };
    const person = core({ first: false });
    const page = await open(person, { at: hash, plugins: [plugin] });
    const from = card(page).getByText("From Plugin Example Panel", {
        exact: true,
      }),
      refused = page.getByText(
        "A plugin's tour starts from the plugin's own page.",
      );
    const start = page
      .getByRole("region", { name: "Page tour" })
      .getByRole("button", { name: "Take the Tour" });
    await start.click();
    await card(page).getByText("Step 1 of 2").waitFor();
    await from.waitFor();
    assert.match(
      await page.locator(".tour [role=status]").textContent(),
      /^Step 1 of 2\. From Plugin Example Panel\. Your Servers/,
    );
    assert.deepEqual(
      await card(page)
        .locator("a")
        .evaluateAll((a) => a.map((x) => x.getAttribute("href"))),
      ["#Alerts"],
    );
    await shoot(page, "tour-plugin-dark");
    await page.keyboard.press("ArrowRight");
    await card(page).getByText("Step 2 of 2").waitFor();
    await from.waitFor();
    // Leaving the page ends it.
    await page.evaluate(() => (location.hash = "#Alerts"));
    await card(page).waitFor({ state: "detached" });
    assert.equal(person.me.tours["plugin:" + id], undefined);
    // No link starts it: not while its page is open, nor from elsewhere.
    await page.evaluate((h) => (location.hash = h), hash);
    await start.waitFor();
    await page.evaluate(
      (t) => (location.hash = "#Welcome?tour=plugin%3A" + t),
      id,
    );
    await refused.waitFor();
    await page.waitForTimeout(500);
    assert.equal(await card(page).count(), 0, "a link started it");
    await page.goto("http://wmi.test/tour/plugin:" + id);
    await refused.waitFor();
    await page.waitForTimeout(500);
    assert.equal(await card(page).count(), 0, "its address started it");
    await page.context().close();
  });

  await check("opening a page's link changes nothing", async () => {
    // Every page of lib/workspaces.ts, and links that carry more.
    const source = fs.readFileSync(
      path.join(web, "src/lib/workspaces.ts"),
      "utf8",
    );
    const list = source.slice(source.indexOf("export const pageAreas"));
    const pages = [
      ...list
        .slice(0, list.indexOf("};"))
        .matchAll(/^\s*"?([^":\n]+?)"?:\s*"/gm),
    ].map((m) => "#" + encodeURIComponent(m[1]));
    assert.ok(pages.length > 40, pages.length + " pages");
    // These only read, and are sent as POST for their length.
    const reads = [
      "POST /observe/query",
      "POST /work/search",
      "POST /changes/check",
    ];
    const changes = [],
      made = () => changes.filter((c) => !reads.includes(c));
    let page;
    for (const hash of [
      ...pages,
      "#settings",
      "#observe/silences?new=1",
      "#observe/snapshot/k",
      "#Flows?flow=f1&run=r1",
      "#Actions?workspace=w1",
      "#Remote%20connections?connection=c1&open=1",
      "#server/e1/terminal",
      "#stack/s1/deploy",
      "#container/e1/web/console",
      "#plugin/dev.example.panel/logs?detail=1",
      "#runbook-run/1",
      "#/shared/run/token",
    ]) {
      if (!page || !(await page.locator("#main-content").count())) {
        await page?.context().close();
        page = await open(core({ first: false }), { at: hash, changes });
        await page.locator("#root > *").first().waitFor();
      } else await page.evaluate((h) => (location.hash = h), hash);
      await page.waitForTimeout(350);
      assert.deepEqual(made(), [], "by opening " + hash);
    }
    await page.context().close();
  });

  await check("small windows and the light theme", async () => {
    for (const [name, at, width, height] of [
      ["welcome-admin-light", "#Welcome", 1440, 900],
      ["welcome-phone-light", "#Welcome", 320, 700],
    ]) {
      const page = await open(core({ first: false }), {
        at,
        width,
        height,
        scheme: "light",
      });
      await page.getByRole("heading", { name: /^Welcome to/ }).waitFor();
      await shoot(page, name);
      const over = await sideways(page);
      assert.ok(over <= 0, `${name} scrolls ${over} px sideways`);
      await page
        .getByRole("button", { name: /Take the 2-Minute Tour/ })
        .click();
      // Every step fits the window: 320 px is also 1280 px at 400% zoom.
      for (;;) {
        await card(page).waitFor();
        await page.waitForTimeout(150);
        const box = await card(page).boundingBox();
        assert.ok(
          box.x >= 0 && box.x + box.width <= width && box.y >= 0,
          `${name}: card at ${JSON.stringify(box)}`,
        );
        if (await card(page).getByRole("button", { name: "Done" }).count())
          break;
        const before = await card(page).locator("h2").textContent();
        if (/Find anything/.test(before)) await shoot(page, name + "-tour");
        await page.keyboard.press("ArrowRight");
        await page.waitForFunction(
          (t) => document.querySelector(".tour-card h2")?.textContent !== t,
          before,
        );
      }
      // Targets are 24 px at least, the main button 44.
      const small = await card(page).evaluate((c) =>
        [...c.querySelectorAll("button")]
          .map((b) => [b.textContent, b.getBoundingClientRect()])
          .filter(([, r]) => r.height < 24 || r.width < 24)
          .map(([t]) => t),
      );
      assert.deepEqual(small, []);
      const main = await card(page).locator(".primary").boundingBox();
      assert.ok(main.height >= 44, `primary is ${main.height}`);
      await page.context().close();
    }
    const page = await open(core({ first: false, whatsNew: true }), {
      scheme: "light",
      width: 1440,
    });
    await page.getByRole("dialog", { name: /What's New/ }).waitFor();
    await shoot(page, "whats-new-light");
    await page.keyboard.press("Escape");
    await page.goto("http://wmi.test/#Flows");
    await page.getByRole("region", { name: "Page tour" }).waitFor();
    await page.getByRole("button", { name: "Help", exact: true }).click();
    await shoot(page, "help-light");
    await page.context().close();
    const guest = await open(core({ role: "viewer" }), { scheme: "light" });
    await guest.getByRole("heading", { name: "Welcome, Ada" }).waitFor();
    await shoot(guest, "welcome-viewer-light");
    await guest.context().close();
  });

  assert.deepEqual(errors, []);
  assert.deepEqual(outside, [], "requests to other hosts");
} finally {
  await browser.close();
}
