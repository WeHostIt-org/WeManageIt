// Notifications' event types with their routes, who an audience reaches now
// and an event's trace to each delivery, in a real browser, no Core needed:
// bundles the pages and mocks the API.
//
//   node tests/notify-trace.mjs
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
  "wmi-notify-trace",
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
import { Events } from ${src("modules/notify/Events")};
import { Subscribers } from ${src("modules/notify/Subscribers")};
import { Upcoming } from ${src("modules/notify/Notifications")};
const user = { id: "u1", username: "ada", role: "admin" };
const pages = {
  types: () => <Upcoming page="Event types" title="Event Types" />,
  subscribers: () => <Subscribers user={user} />,
  events: () => <Events user={user} />,
};
const Page = pages[new URLSearchParams(location.search).get("page")];
createRoot(document.getElementById("root")).render(
  <div className="app-shell"><div className="main-shell" style={{ marginLeft: 0 }}>
    <main id="main-content"><Page /></main>
  </div></div>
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
      name: "virtual-wiki-docs",
      setup(b) {
        // Monaco's workers are Vite's; no page here opens an editor.
        b.onResolve({ filter: /\?worker$/ }, () => ({
          path: "worker",
          namespace: "virtual",
        }));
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
const css = [
  ...[
    ...fs
      .readFileSync(path.join(web, "src", "main.tsx"), "utf8")
      .matchAll(/import "\.\/([^"]+\.css)"/g),
  ].map((m) => fs.readFileSync(path.join(web, "src", m[1]), "utf8")),
  fs.existsSync(path.join(dir, "page.css"))
    ? fs.readFileSync(path.join(dir, "page.css"), "utf8")
    : "",
].join("\n");
const html = `<!doctype html><html lang="en"><meta charset="utf-8"><title>Notifications</title><link rel="stylesheet" href="/page.css"><div id="root"></div><script src="/page.js"></script></html>`;

const browser = await chromium.launch({
  headless: true,
  ...(process.env.WMI_BROWSER_EXECUTABLE
    ? { executablePath: process.env.WMI_BROWSER_EXECUTABLE }
    : { channel: "msedge" }),
});
const ago = (minutes) => new Date(Date.now() - minutes * 60_000).toISOString();
const match = (more) => ({
  types: [],
  sources: [],
  minLevel: "",
  actions: [],
  allow: [],
  block: [],
  filter: "",
  ...more,
});
const route = (id, name, more) => ({
  id,
  name,
  description: "",
  enabled: true,
  priority: 1,
  stop: false,
  match: match(),
  steps: [],
  version: 1,
  createdAt: ago(9),
  updatedAt: ago(9),
  deletedAt: null,
  sent7d: 0,
  channels: {},
  ...more,
});
const type = (key, label, origin, more) => ({
  key,
  label,
  description: "",
  origin,
  defaultSeverity: "warning",
  confirmed: origin !== "learned",
  ...more,
});
const step = (kind, decision, detail, stepId) => ({
  at: ago(5),
  kind,
  decision,
  detail,
  stepId,
});
const delivery = (id, channel, state, more) => ({
  id,
  runId: 1,
  stepId: "s1",
  channelId: "c" + id,
  channel,
  kind: "email",
  state,
  attempts: 1,
  lastError: "",
  nextAttempt: null,
  sentAt: null,
  maxAttempts: 8,
  ...more,
});
const answers = {
  "/notify/event-types": [
    type("job.failed", "Execution Failed", "core", {
      sourceId: "wmi",
      description: "An execution ends with an error.",
    }),
    type("job.succeeded", "Execution Succeeded", "core", {
      sourceId: "wmi",
      defaultSeverity: "info",
    }),
    type("shop.order.created", "shop.order.created", "learned", {
      sourceId: "shop",
    }),
  ],
  "/notify/routes": [
    route("r1", "Failures", {
      match: match({ types: ["job.failed"], minLevel: "critical" }),
    }),
    route("r2", "Jobs", { enabled: false, match: match({ types: ["job.*"] }) }),
  ],
  "/notify/sources": [
    { id: "wmi", name: "WeManageIt" },
    { id: "shop", name: "Shop" },
  ],
  "/notify/subscribers": [],
  "/notify/subscriber-summaries": {},
  "/notify/audiences": [
    {
      id: "a1",
      name: "Operations",
      description: "",
      kind: "list",
      ref: {},
      members: ["p1", "p2"],
      reaches: 2,
      version: 1,
      createdAt: ago(9),
      updatedAt: ago(9),
      deletedAt: null,
    },
  ],
  "/notify/audiences/a1/resolve": [
    {
      subscriberId: "p1",
      kind: "user",
      name: "ada",
      minLevel: "warning",
      inbox: true,
      contacts: [
        { kind: "email", label: "Email", off: "" },
        { kind: "sms", label: "Phone", off: "preference" },
      ],
      quietHours: {
        timezone: "UTC",
        days: [1, 2, 3, 4, 5],
        start: "22:00",
        end: "07:00",
      },
      quietUntil: ago(-60),
      mutedUntil: null,
      exceptions: 1,
    },
    {
      subscriberId: "p2",
      kind: "external",
      name: "Example Ltd",
      minLevel: "info",
      inbox: false,
      contacts: [{ kind: "email", label: "Email", off: "unsubscribed" }],
      quietHours: null,
      quietUntil: null,
      mutedUntil: null,
      exceptions: 0,
    },
  ],
  "/notify/events/7": {
    id: 7,
    sourceId: "wmi",
    source: "WeManageIt",
    type: "job.failed",
    severity: "warning",
    action: "open",
    title: "Nightly Export Failed",
    body: "It ended with an error.",
    subject: {
      kind: "job",
      id: "1",
      name: "Nightly Export",
      environmentId: "",
    },
    fields: {},
    dedupKey: "",
    link: "",
    receivedAt: ago(5),
    runs: [
      {
        id: 1,
        eventId: 7,
        routeId: "r1",
        route: "Failures",
        routeVersion: 1,
        state: "done",
        step: 1,
        resumeAt: null,
        createdAt: ago(5),
        trace: [
          step("match", "matched", "job.failed"),
          step(
            "send",
            "templated",
            "Used the job.* email template for email",
            "s1",
          ),
          step("send", "sent", "Queued for Team Mail", "s1"),
          step("send", "sent", "Queued for ada · Email", "s1"),
          step("send", "suppressed", "sam gets critical and above", "s1"),
        ],
      },
    ],
    deliveries: [
      delivery(1, "Team Mail", "sent", { sentAt: ago(4) }),
      delivery(2, "ada · Email", "exhausted", {
        attempts: 8,
        lastError: "The mail server refused the address.",
      }),
    ],
    unmatched: [
      {
        routeId: "r2",
        route: "Jobs",
        matched: false,
        reason: "the severity is too low",
        trace: [],
      },
    ],
  },
};
async function open(name, width = 1280, hash = "") {
  const page = await browser.newPage({ viewport: { width, height: 800 } });
  page.setDefaultTimeout(60000);
  await page.route("http://wmi.test/**", (route) => {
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
    const a = answers[url.pathname.replace(/^\/api/, "")];
    return route
      .fulfill(
        a === undefined
          ? { status: 404, json: { error: "Not found" } }
          : { json: a },
      )
      .catch(() => {});
  });
  await page.goto("http://wmi.test/?page=" + name + hash);
  return page;
}
const shot = async (page, name) => {
  if (shots) await page.screenshot({ path: path.join(shots, name + ".png") });
};
let failed = 0;
async function check(name, fn) {
  try {
    await fn();
    console.log("ok  ", name);
  } catch (e) {
    failed++;
    console.error("FAIL", name, "\n    ", e.stack);
  }
}
const sideways = (page) =>
  page.evaluate(() => document.documentElement.scrollWidth > innerWidth + 1);

for (const width of [1280, 390])
  await check(
    "Event Types lists each type with its routes at " + width + "px",
    async () => {
      const page = await open("types", width);
      const row = (key) => page.getByRole("row").filter({ hasText: key });
      await row("job.failed").getByRole("link", { name: "Failures" }).waitFor();
      assert.match(
        await row("job.failed").innerText(),
        /Failures\s+critical\+[\s\S]*Jobs\s+Off/,
      );
      assert.match(await row("job.succeeded").innerText(), /Jobs\s+Off/);
      assert.match(
        await row("shop.order.created").innerText(),
        /Learned[\s\S]*No route/,
      );
      assert.equal(await sideways(page), false);
      await shot(page, "notify-types-" + width);
      await page.getByLabel("Routes").selectOption("used");
      await row("shop.order.created").waitFor({ state: "detached" });
      // A route that is off takes nothing now.
      assert.equal(await row("job.succeeded").count(), 0);
      await page.close();
    },
  );

for (const width of [1280, 390])
  await check(
    "an audience shows who it reaches now at " + width + "px",
    async () => {
      const page = await open(
        "subscribers",
        width,
        "#Subscribers?tab=audiences",
      );
      await page
        .getByRole("button", { name: /who Operations reaches now/ })
        .click();
      const dialog = page.getByRole("dialog", {
        name: "Who Operations Reaches Now",
      });
      const ada = dialog.getByRole("listitem").filter({ hasText: "ada" });
      await ada.waitFor();
      const text = await ada.innerText();
      for (const want of [
        /Quiet Until/,
        /Inbox, Email/,
        /SMS \(Phone\): off in their preferences/,
        /Warning and above \(different for 1 event type\)/,
        /22:00 to 07:00/,
      ])
        assert.match(text, want);
      const other = await dialog
        .getByRole("listitem")
        .filter({ hasText: "Example Ltd" })
        .innerText();
      assert.match(other, /Unreachable[\s\S]*Email: unsubscribed/);
      assert.equal(await sideways(page), false);
      await shot(page, "notify-audience-" + width);
      await page.close();
    },
  );

for (const width of [1280, 390])
  await check(
    "an event is traced to each delivery at " + width + "px",
    async () => {
      const page = await open(
        "events",
        width,
        "#Notification%20events?event=7",
      );
      const send = page.locator(".notify-send");
      await send.getByText("Used the job.* email template for email").waitFor();
      const text = await send.innerText();
      assert.match(
        text,
        /Team Mail[\s\S]*Sent [\s\S]*ada · Email[\s\S]*Given Up[\s\S]*refused the address[\s\S]*sam gets critical/,
      );
      assert.doesNotMatch(text, /Queued for/);
      await page.getByText("not matched: the severity is too low").waitFor();
      assert.equal(await sideways(page), false);
      await shot(page, "notify-trace-" + width);
      await page.close();
    },
  );

await browser.close();
if (failed) {
  console.error(`${failed} check(s) failed.`);
  process.exit(1);
}
console.log("All notification trace checks passed.");
