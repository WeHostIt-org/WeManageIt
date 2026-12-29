// Errors against a simulated Core: the issue list and its filters, an issue
// with its stack trace, resolving, merging, setup steps, releases and a
// project's settings. Run it after a build:
//   npm run test:errors
import assert from "node:assert/strict";
import { mockApp } from "./mock-app.mjs";

const day = 86_400_000,
  now = Date.now();
const at = (d) => new Date(now - d * day).toISOString();
const hostile = "<img src=x onerror=window.stolen=1>";
const project = (id, number, name, more = {}) => ({
  id,
  number,
  name,
  platform: "",
  enabled: true,
  origins: ["https://www.example.com"],
  keepDays: 30,
  perMinute: 300,
  sample: 100,
  protect: true,
  privacy: {
    keepEmails: false,
    keepAddresses: false,
    keepBodies: false,
    keepVariables: false,
    names: [],
    patterns: [],
  },
  filters: {
    local: true,
    crawlers: true,
    extensions: true,
    messages: ["ResizeObserver*"],
    releases: [],
    environments: [],
  },
  rules: [],
  alerts: {
    new: true,
    regression: true,
    hourly: 0,
    spike: true,
    level: "warning",
  },
  deploys: { stack: "", service: "", prefix: "", environment: "" },
  revision: 1,
  unresolved: 3,
  events: 5240,
  filtered: 318,
  refused: 0,
  refusal: "",
  refusedAt: null,
  lastAt: at(0),
  createdAt: at(60),
  ...more,
});
const limits = {
  concurrent: 16,
  concurrentProject: 4,
  mapStorage: 2 * 1024 ** 3,
};
const projects = [
  project("p1", 1, "Online Shop"),
  project("p2", 2, "Order Service"),
];
const issue = (n, title, culprit, more = {}) => ({
  id: "i" + n,
  projectId: "p1",
  project: "Online Shop",
  number: n,
  title,
  culprit,
  platform: "javascript",
  level: "error",
  status: "unresolved",
  resolvedIn: "",
  nextRelease: false,
  ignoredUntil: null,
  ignoredEvents: null,
  assignee: "",
  firstAt: at(9),
  lastAt: at(0.01 * n),
  events: 4000 / n,
  users: 900 / n,
  firstRelease: "shop@1.3.0",
  lastRelease: "shop@1.4.0",
  regressedAt: null,
  revision: 4,
  trend: Array.from({ length: 14 }, (_, i) => (i < 5 ? 0 : (i * 13 * n) % 40)),
  ...more,
});
const issues = [
  issue(
    1,
    "TypeError: Cannot read properties of undefined",
    "total in src/cart.ts",
    { assignee: "ada" },
  ),
  issue(2, "OrderError: The payment was declined", "place in shop/orders", {
    projectId: "p2",
    project: "Order Service",
    regressedAt: at(1),
  }),
  issue(4, hostile, "render in src/page.ts", { level: "warning" }),
];
const releases = [
  {
    id: "r2",
    version: "shop@1.4.0",
    commit: "4f2a91c0b7de",
    url: "https://git.example.com/shop/-/tags/1.4.0",
    environment: "production",
    createdAt: at(3),
    deployedAt: at(3),
    lastAt: at(0),
    events: 2100,
    newIssues: 1,
    sourceMaps: 1,
  },
  {
    id: "r1",
    version: "shop@1.3.0",
    commit: "",
    url: "",
    environment: "production",
    createdAt: at(20),
    deployedAt: null,
    lastAt: at(2),
    events: 9120,
    newIssues: 4,
    sourceMaps: 0,
  },
];
const detail = (i) => ({
  ...i,
  from: at(14),
  hours: 24,
  environments: [
    { value: "production", count: 3900 },
    { value: "staging", count: 100 },
  ],
  releases: [{ value: "shop@1.4.0", count: 80 }],
  tags: [{ name: "browser", values: [{ value: "Firefox", count: 60 }] }],
  groups: [
    { hash: "aa", title: "TypeError: Cannot read properties", kept: 80 },
    { hash: "bb", title: "TypeError: x is undefined", kept: 12 },
  ],
  stack: "",
  deployed: [releases[0]],
  kept: 92,
});
const frame = (fn, file, line, inApp, more = {}) => ({
  function: fn,
  file,
  line,
  column: 11,
  inApp,
  ...more,
});
const event = {
  id: "e".repeat(32),
  at: at(0),
  platform: "javascript",
  level: "error",
  environment: "production",
  release: "shop@1.4.0",
  library: "example.browser 9.1.0",
  transaction: "/cart",
  exceptions: [
    {
      type: "TypeError",
      value: `Cannot read properties of undefined ${hostile}`,
      handled: false,
      frames: [
        frame("dispatch", "node_modules/framework/index.js", 910, false),
        frame("flush", "node_modules/framework/index.js", 1204, false),
        frame("render", "src/cart-page.ts", 40, true),
        frame("total", "src/cart.ts", 18, true, {
          mapped: true,
          before: ["export function total(items: Item[]) {", "  let sum = 0;"],
          code: "  for (const i of items) sum += i.price.amount;",
          after: ["  return sum;", "}"],
        }),
      ],
    },
  ],
  crumbs: [
    { at: at(0), category: "navigation", message: "/cart", data: {} },
    {
      at: at(0),
      category: "fetch",
      message: "",
      data: { url: "/api/cart", status_code: "200" },
    },
  ],
  request: {
    method: "GET",
    url: "https://www.example.com/cart?token=[removed]",
    headers: { "user-agent": "Mozilla/5.0" },
  },
  tags: { browser: "Firefox" },
  contexts: { "browser.name": "Firefox", "browser.version": "144.0" },
  older: "d".repeat(32),
  newer: "",
};
const keys = [
  {
    id: "k1",
    name: "Default",
    key: "0123456789abcdef0123456789abcdef",
    createdBy: "ada",
    createdAt: at(60),
  },
];
const maps = [
  {
    id: "m1",
    release: "shop@1.4.0",
    file: "/assets/app.js",
    debugId: "",
    size: 1_840_200,
    createdAt: at(3),
  },
];
let asked;

function answer({ path: p, method, body, query }) {
  const one = issues.find((i) => p.startsWith("/errors/issues/" + i.id));
  switch (`${method} ${p}`) {
    case "GET /errors/projects":
      return {
        projects,
        manage: true,
        triage: true,
        tenant: false,
        mapStorage: 2 * 1024 ** 3,
        mapsKept: 48 * 1024 ** 2,
      };
    case "GET /errors/settings":
      return { limits, revision: 3 };
    case "PUT /errors/settings":
      return { limits, revision: 4 };
    case "POST /errors/projects": {
      const made = project("p3", 3, body.name, { ...body, lastAt: null });
      projects.push(made);
      return { status: 201, json: made };
    }
    case "GET /errors/projects/p1/releases":
      return releases;
    case "GET /errors/projects/p1/sourcemaps":
      return maps;
    case "GET /errors/projects/p1/keys":
    case "GET /errors/projects/p3/keys":
      return keys;
    case "GET /errors/issues": {
      asked = query;
      const items = issues.filter(
        (i) =>
          (!query.get("level") || i.level === query.get("level")) &&
          (query.get("status") === "all" || i.status === query.get("status")),
      );
      return {
        total: items.length,
        items,
        environments: ["production", "staging"],
      };
    }
    case "GET /errors/issues/i1/events/latest":
      return event;
    case "GET /errors/issues/i1/events/" + event.older:
      return { ...event, id: event.older, older: "", newer: event.id };
    case "GET /errors/issues/i1/events":
      return [
        {
          id: event.id,
          at: event.at,
          environment: "production",
          release: "shop@1.4.0",
          traceId: "",
          hash: "aa",
        },
      ];
    case "GET /errors/issues/i1":
      return detail(one);
    case "PUT /errors/issues/i1":
      Object.assign(one, {
        status: body.status,
        nextRelease: body.nextRelease,
        assignee: body.assignee,
      });
      return one;
    case "POST /errors/issues/i1/merge":
      issues.splice(1, 1);
      return one;
  }
}

const app = await mockApp(
  Object.fromEntries(
    [
      "/settings",
      "/projects",
      "/projects/p1/releases",
      "/projects/p1/sourcemaps",
      "/projects/p1/keys",
      "/projects/p3/keys",
      "/issues",
      "/issues/i1",
      "/issues/i1/events",
      "/issues/i1/events/latest",
      "/issues/i1/events/" + event.older,
      "/issues/i1/merge",
    ].map((p) => ["/errors" + p, answer]),
  ),
);
try {
  const page = await app.open("#Errors");
  await page.getByRole("link", { name: /TypeError/ }).waitFor();
  // What an application sent is text, never markup.
  await page.getByRole("link", { name: hostile }).waitFor();
  assert.equal(await page.evaluate(() => window.stolen), undefined);
  await app.shoot(page, "errors-issues");

  await page.getByRole("button", { name: "Filters" }).click();
  await page.getByRole("combobox", { name: "Level" }).selectOption("warning");
  await page
    .getByRole("link", { name: /TypeError/ })
    .waitFor({ state: "detached" });
  assert.equal(asked.get("level"), "warning");
  assert.ok(page.url().includes("level=warning"), page.url());
  await page.getByRole("button", { name: "Clear Filters" }).click();

  await page.getByRole("link", { name: /TypeError/ }).click();
  await page.getByRole("heading", { level: 1, name: /TypeError/ }).waitFor();
  await page.getByText("sum += i.price.amount").waitFor();
  assert.equal(await page.evaluate(() => window.stolen), undefined);
  assert.equal(await page.getByText("2 library calls").count(), 1);
  await app.shoot(page, "errors-issue");
  await page.getByRole("button", { name: "Show Library Calls" }).click();
  await page.getByText("dispatch").waitFor();
  await page.getByRole("button", { name: "Older" }).click();
  await page.getByRole("button", { name: "Newer", disabled: false }).waitFor();
  assert.ok(page.url().includes("event=" + event.older), page.url());

  // Resolving keeps who has it, from the revision that was read.
  await page.getByRole("button", { name: /^Resolve/ }).click();
  await page.getByRole("button", { name: /^Reopen/ }).waitFor();
  assert.deepEqual(app.calls.findLast((c) => c.method === "PUT").body, {
    status: "resolved",
    assignee: "ada",
    resolvedIn: "",
    nextRelease: false,
    ignoreHours: 0,
    ignoreEvents: 0,
    revision: 4,
  });
  await page.getByRole("button", { name: /^Reopen/ }).click();
  await page.getByRole("button", { name: /^Resolve/ }).waitFor();

  await page.getByRole("button", { name: /^More/ }).first().click();
  await page.getByRole("menuitem", { name: "Merge Issues Into This" }).click();
  await page.getByRole("checkbox", { name: /OrderError/ }).check();
  await app.shoot(page, "errors-merge");
  await page.getByRole("button", { name: "Merge", exact: true }).click();
  await page.getByRole("dialog").waitFor({ state: "detached" });
  assert.deepEqual(app.calls.findLast((c) => c.path.endsWith("/merge")).body, {
    issues: ["i2"],
  });

  // Back returns to the list.
  await page.goBack();
  await page.getByRole("tab", { name: "Releases" }).click();
  await page.getByText("4f2a91c0b7de").waitFor();
  await page.getByText("/assets/app.js").waitFor();
  await page.getByText(/^48(\.0)? Mi?B of 2(\.0)? Gi?B used/).waitFor();
  await app.shoot(page, "errors-releases");

  await page.getByRole("button", { name: "Platform Limits" }).click();
  await page
    .getByRole("spinbutton", { name: /^Source Map Storage/ })
    .fill("1.5");
  await app.shoot(page, "errors-limits");
  await page.getByRole("button", { name: "Save Limits" }).click();
  await page.getByRole("dialog").waitFor({ state: "detached" });
  assert.deepEqual(
    app.calls.findLast((c) => c.path.endsWith("/settings")).body,
    { limits: { ...limits, mapStorage: 1.5 * 1024 ** 3 }, revision: 3 },
  );

  await page.getByRole("tab", { name: "Setup" }).click();
  await page
    .getByText(
      /dsn: "http:\/\/0123456789abcdef0123456789abcdef@wmi\.test\/hooks\/errors\/1"/,
    )
    .waitFor();
  await page
    .getByRole("combobox", { name: "Application" })
    .selectOption("python");
  await page.getByText("pip install sentry-sdk").waitFor();
  await app.shoot(page, "errors-setup");

  await page.getByRole("tab", { name: "Projects" }).click();
  await page.getByRole("button", { name: "Add Project" }).click();
  const form = page.getByRole("dialog", { name: "Add Project" });
  await form.getByRole("textbox", { name: /^Name/ }).fill("Blog");
  await form
    .getByRole("textbox", { name: /^Websites/ })
    .fill("https://blog.example.com\nhttps://*.example.org");
  await form.getByRole("button", { name: "Add Rule" }).click();
  await form.getByRole("textbox", { name: "Matches" }).fill("Network*");
  await form
    .getByRole("textbox", { name: "Group", exact: true })
    .fill("network");
  await app.shoot(page, "errors-settings");
  await form.getByRole("button", { name: "Save Project" }).click();
  await form.waitFor({ state: "detached" });
  const made = app.calls.findLast(
    (c) => c.method === "POST" && c.path.endsWith("/errors/projects"),
  ).body;
  assert.deepEqual(made.origins, [
    "https://blog.example.com",
    "https://*.example.org",
  ]);
  assert.deepEqual(made.rules, [
    { field: "type", match: "Network*", group: "network" },
  ]);
  assert.equal(made.privacy.keepEmails, false);
  await page.getByText("Send Errors of Blog").waitFor();

  for (const at of [
    "",
    "?issue=i1",
    "?tab=releases&project=p1",
    "?tab=setup&project=p1",
    "?tab=projects",
  ])
    await app.narrow("#Errors" + at);
  console.log("ok  errors");
} finally {
  await app.close();
}
