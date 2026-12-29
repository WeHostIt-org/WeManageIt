// Web Analytics against a simulated Core: the report, its filters, live
// visitors, adding a site, share links, the shared page, and the script
// other sites load. Run it after a build:
//   npm run test:web-analytics
import assert from "node:assert/strict";
import fs from "node:fs";
import http from "node:http";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { mockApp } from "./mock-app.mjs";

const here = path.dirname(fileURLToPath(import.meta.url));
const script = fs.readFileSync(
  path.join(here, "..", "..", "internal/modules/webanalytics/script.js"),
  "utf8",
);
const dist = path.resolve(process.argv[2] || path.join(here, "..", "dist"));
// The servers of the script's part, closed with the test.
const servers = [];
const origin = (s) => `http://127.0.0.1:${s.address().port}`;
const day = 86_400_000,
  now = Date.now();
const at = (d) => new Date(now - d * day).toISOString();
const site = (id, name, domain, more = {}) => ({
  id,
  name,
  domains: [domain],
  enabled: true,
  timezone: "UTC",
  keepMonths: 24,
  respectSignals: true,
  keepQuery: [],
  goals: [{ name: "Signed Up", kind: "event", match: "signup" }],
  funnels: [],
  report: "weekly",
  logServer: "",
  logPath: "",
  key: "0123456789abcdef01234567",
  revision: 1,
  lastAt: at(0),
  events: 18240,
  refused: 0,
  logState: "",
  logMessage: "",
  createdAt: at(90),
  ...more,
});
const limits = {
  concurrent: 64,
  concurrentSite: 16,
  importRows: 2000000,
  secretParameters: ["token", "code"],
};
const sites = [
  site("s1", "Online Shop", "example.com"),
  site("s2", "Documentation", "example.org"),
];
const rows = (...list) =>
  list.map(([value, visitors, count]) => ({
    value,
    visitors,
    visits: visitors,
    count,
  }));
const report = (filtered) => ({
  site: "Online Shop",
  timezone: "UTC",
  from: at(30),
  to: at(0),
  totals: {
    visitors: filtered ? 812 : 6240,
    visits: filtered ? 930 : 7105,
    views: filtered ? 2104 : 18240,
    events: 412,
    bounce: 0.38,
    seconds: 154,
  },
  previous: {
    visitors: 5710,
    visits: 6602,
    views: 16950,
    events: 380,
    bounce: 0.41,
    seconds: 141,
  },
  unit: "day",
  series: Array.from({ length: 30 }, (_, i) => {
    const n = 150 + ((i * 37) % 90) + (i % 7 < 5 ? 60 : 0);
    return { at: at(29 - i), visitors: n, visits: n + 20, views: n * 3 };
  }),
  breakdowns: {
    page: rows(
      ["/", 3120, 4410],
      ["/products/chair", 1480, 2204],
      ["/<img src=x onerror=window.stolen=1>", 12, 12],
    ),
    entry: rows(["/", 2900, 2900]),
    exit: rows(["/checkout", 700, 700]),
    source: rows(["", 2610, 7300], ["Google", 2204, 6120], ["news", 310, 802]),
    referrer: rows(["google.com", 2204, 6120]),
    medium: rows(["email", 310, 802]),
    campaign: [],
    country: rows(["DE", 2410, 7020], ["US", 1630, 4800], ["", 120, 300]),
    device: rows(["Desktop", 3500, 11020], ["Phone", 2400, 6300]),
    browser: rows(["Chrome", 3300, 9900]),
    os: rows(["Windows", 2700, 8100]),
    event: rows(["signup", 214, 220]),
    outbound: rows(["example.net/partner", 80, 91]),
    download: [],
  },
  goals: [
    {
      name: "Signed Up",
      kind: "event",
      match: "signup",
      visits: 214,
      rate: 0.03,
    },
  ],
  funnels: [
    {
      name: "Order",
      steps: [
        {
          name: "Shop",
          kind: "page",
          match: "/shop*",
          visits: 900,
          rate: 1,
          kept: null,
        },
        {
          name: "Cart",
          kind: "page",
          match: "/cart",
          visits: 360,
          rate: 0.4,
          kept: 0.4,
        },
        {
          name: "Paid",
          kind: "event",
          match: "paid",
          visits: 90,
          rate: 0.1,
          kept: 0.25,
        },
      ],
    },
  ],
  imported: false,
});
const views = [{ id: "v1", name: "Phones", query: "days=7&device=Phone" }];
const shares = [];
let asked = "";

function answer({ path: p, method, body, query }) {
  switch (`${method} ${p}`) {
    case "GET /web-analytics/sites":
      return {
        sites,
        manage: true,
        tenant: false,
        importRows: 2000000,
        imported: 1240,
      };
    case "GET /web-analytics/settings":
      return { limits, revision: 1 };
    case "PUT /web-analytics/settings":
      return { limits, revision: 2 };
    case "POST /web-analytics/sites": {
      const made = { ...site("s3", "", ""), ...body, lastAt: null };
      sites.push(made);
      return { status: 201, json: { ...made, secret: "simulated-secret" } };
    }
    case "PUT /web-analytics/sites/s1":
      return sites[0];
    case "GET /web-analytics/sites/s1/report":
      asked = query.toString();
      return report([...query.keys()].length > 1);
    case "GET /web-analytics/sites/s1/live":
      return {
        visitors: 17,
        minutes: Array.from({ length: 30 }, (_, i) => (i * 7) % 11),
        pages: rows(["/", 9, 12], ["/products/chair", 5, 8]),
      };
    case "GET /web-analytics/sites/s1/views":
      return views;
    case "GET /web-analytics/sites/s3/views":
      return [];
    case "GET /web-analytics/sites/s1/shares":
      return shares;
    case "POST /web-analytics/sites/s1/shares":
      shares.push({
        id: "h1",
        name: body.name,
        expiresAt: at(-body.days),
        createdBy: "ada",
        createdAt: at(0),
      });
      return { status: 201, json: { ...shares[0], path: "/analytics/token" } };
  }
}

const base = "#Web%20analytics";
const answers = Object.fromEntries(
  ["", "/s1", "/s1/report", "/s1/live", "/s1/views", "/s1/shares", "/s3/views"]
    .map((p) => ["/web-analytics/sites" + p, answer])
    .concat([["/web-analytics/settings", answer]]),
);
const app = await mockApp(answers);
try {
  const page = await app.open(base);
  await page.getByText((6240).toLocaleString("en-US")).first().waitFor();
  // What a visitor's browser sent is text, never markup.
  await page.getByText("/<img src=x onerror=window.stolen=1>").waitFor();
  assert.equal(await page.evaluate(() => window.stolen), undefined);
  await page.getByRole("button", { name: "Germany" }).waitFor();
  await app.shoot(page, "web-analytics-overview");

  // A value filters the report, the address keeps it, and it comes off again.
  await page.getByRole("button", { name: "Google" }).click();
  await page.getByText("Source: Google").waitFor();
  await page.getByText("812", { exact: true }).first().waitFor();
  assert.ok(page.url().includes("source=Google"), page.url());
  assert.equal(asked, "days=30&source=Google");
  await page.getByRole("button", { name: /^Remove filter Source/ }).click();
  await page.getByRole("combobox", { name: "Saved View" }).selectOption("v1");
  await page.getByText("Device: Phone").waitFor();
  assert.equal(asked, "days=7&device=Phone");

  await page.getByRole("tab", { name: "Live" }).click();
  await page.getByText("17", { exact: true }).waitFor();
  await app.shoot(page, "web-analytics-live");

  await page.getByRole("button", { name: "Site Settings" }).click();
  await page.getByRole("dialog").waitFor();
  await app.shoot(page, "web-analytics-settings");
  await page.getByRole("button", { name: "Add Goal" }).click();
  await page.getByRole("textbox", { name: "Goal Name" }).nth(1).fill("Read");
  await page.getByRole("textbox", { name: "Path" }).fill("/docs/*");
  await page.getByRole("button", { name: "Add Funnel" }).click();
  const funnel = page.getByRole("group", { name: /^Funnel/ });
  await funnel.getByRole("textbox", { name: "Funnel Name" }).fill("Order");
  await funnel.getByRole("button", { name: "Add Step" }).click();
  for (const [i, x] of ["shop", "cart", "paid"].entries()) {
    await funnel.getByRole("textbox", { name: "Step Name" }).nth(i).fill(x);
    await funnel
      .getByRole("textbox", { name: "Path" })
      .nth(i)
      .fill("/" + x);
  }
  await app.shoot(page, "web-analytics-funnel-settings");
  await funnel.getByRole("button", { name: "Remove Step cart" }).click();
  assert.equal(
    await funnel.getByRole("button", { name: /^Remove Step/ }).count(),
    0,
    "a funnel keeps two steps",
  );
  await page.getByRole("button", { name: "Save Site" }).click();
  await page.getByRole("dialog").waitFor({ state: "detached" });
  const saved = app.calls.findLast((c) => c.method === "PUT").body;
  assert.deepEqual(saved.goals[1], {
    name: "Read",
    kind: "page",
    match: "/docs/*",
  });
  assert.deepEqual(saved.funnels, [
    {
      name: "Order",
      steps: ["shop", "paid"].map((x) => ({
        name: x,
        kind: "page",
        match: "/" + x,
      })),
    },
  ]);
  assert.equal(saved.revision, 1);
  assert.equal("key" in saved, false);

  await page.getByRole("button", { name: "Platform Limits" }).click();
  const words = page.getByRole("textbox", { name: /^Parameters Never Sent/ });
  await words.fill("token, code\ninvite");
  await app.shoot(page, "web-analytics-limits");
  await page.getByRole("button", { name: "Save Limits" }).click();
  await page.getByRole("dialog").waitFor({ state: "detached" });
  assert.deepEqual(
    app.calls.findLast((c) => c.path.endsWith("/settings")).body,
    {
      limits: { ...limits, secretParameters: ["token", "code", "invite"] },
      revision: 1,
    },
  );

  await page.getByRole("tab", { name: "Sharing and Import" }).click();
  await page.getByText(/1,240 of 2,000,000 rows used/).waitFor();
  await page.getByRole("button", { name: "New Share Link" }).click();
  await page.getByRole("textbox", { name: /^Name/ }).fill("Client");
  await page.getByRole("button", { name: "Make Link" }).click();
  const link = page.getByRole("dialog", { name: "Your Share Link" });
  assert.equal(
    await link.getByRole("textbox").inputValue(),
    "http://wmi.test/analytics/token",
  );
  await page.getByRole("button", { name: "Done" }).click();
  await page.getByText("Client").waitFor();
  await app.shoot(page, "web-analytics-sharing");

  await page.getByRole("button", { name: "Add Site" }).click();
  const form = page.getByRole("dialog", { name: "Add Site" });
  await form.getByRole("textbox", { name: /^Name/ }).fill("Blog");
  await form
    .getByRole("textbox", { name: /^Domains/ })
    .fill("blog.example.com, blog.example.org");
  await form.getByRole("button", { name: "Save Site" }).click();
  await page.getByRole("dialog", { name: /Server Secret/ }).waitFor();
  await page.getByRole("button", { name: "Done" }).click();
  assert.equal(await page.getByText("simulated-secret").count(), 0);
  await page.getByText(/data-site="0123456789abcdef01234567"/).waitFor();
  await app.shoot(page, "web-analytics-install");
  assert.deepEqual(
    app.calls.findLast((c) => c.path.endsWith("/sites")).body.domains,
    ["blog.example.com", "blog.example.org"],
  );

  // A shared link opens the report alone, without the app or a session.
  const context = page.context();
  let sharedFor = "";
  await context.route("http://wmi.test/analytics/**", (r) =>
    r.fulfill({
      body: fs.readFileSync(path.join(dist, "index.html")),
      contentType: "text/html",
    }),
  );
  await context.route("http://wmi.test/hooks/web-analytics/shared/**", (r) => {
    sharedFor = new URL(r.request().url()).pathname;
    return sharedFor.endsWith("/token")
      ? r.fulfill({ json: report(false) })
      : r.fulfill({
          status: 404,
          json: { error: "This link does not exist or has expired" },
        });
  });
  const shared = await context.newPage();
  await shared.goto("http://wmi.test/analytics/token");
  await shared.getByRole("heading", { name: "Online Shop" }).waitFor();
  await shared.getByText((6240).toLocaleString("en-US")).first().waitFor();
  assert.equal(await shared.getByText("Site Settings").count(), 0);
  await app.shoot(shared, "web-analytics-shared");
  await shared.goto("http://wmi.test/analytics/old");
  await shared.getByText("This link does not exist or has expired").waitFor();

  // The script in another site's page. Real local servers, because the
  // browser sends requests that outlive their page past route().
  const sent = [];
  const collector = http.createServer(async (q, r) => {
    if (q.url.endsWith("/script.js")) {
      r.writeHead(200, { "Content-Type": "text/javascript" });
      return r.end(script.replace("SECRET_PARAMETERS", '["token","code"]'));
    }
    let body = "";
    for await (const part of q) body += part;
    sent.push({ ...JSON.parse(body), cookie: q.headers.cookie });
    r.writeHead(204, { "Access-Control-Allow-Origin": "*" });
    r.end();
  });
  const shop = http.createServer((_, r) => {
    r.writeHead(200, { "Content-Type": "text/html" });
    r.end(`<script defer src="${origin(collector)}/hooks/web-analytics/script.js" data-site="k1"></script>
<a id="out" href="http://partner.test/deal?user=1" target="_blank">Partner</a>`);
  });
  servers.push(collector, shop);
  for (const s of servers)
    await new Promise((done) => s.listen(0, "127.0.0.1", done));
  await context.route("http://partner.test/**", (r) =>
    r.fulfill({ body: "ok", contentType: "text/html" }),
  );
  // Test browsers may ask not to be tracked by themselves.
  const signals = async (doNotTrack, globalPrivacyControl) => {
    const p = await context.newPage();
    await p.addInitScript(
      (all) => {
        for (const [name, value] of Object.entries(all))
          Object.defineProperty(navigator, name, { value });
      },
      { doNotTrack, globalPrivacyControl },
    );
    return p;
  };
  const visit = await signals(null, false);
  const until = async (n) => {
    for (let i = 0; i < 100 && sent.length < n; i++)
      await visit.waitForTimeout(50);
    assert.equal(sent.length, n, JSON.stringify(sent));
  };
  await visit.goto(origin(shop) + "/start");
  await until(1);
  await visit.evaluate(() => history.pushState({}, "", "/next"));
  await until(2);
  await visit.evaluate(() => window.wmiAnalytics("signup"));
  await until(3);
  await visit.click("#out");
  await until(4);
  assert.deepEqual(
    sent.map((s) => [
      s.cookie,
      s.site,
      s.kind,
      new URL(s.url).pathname,
      s.name,
    ]),
    [
      [undefined, "k1", "view", "/start", ""],
      [undefined, "k1", "view", "/next", ""],
      [undefined, "k1", "event", "/next", "signup"],
      [undefined, "k1", "outbound", "/next", "http://partner.test/deal"],
    ],
  );
  // What signs someone in never leaves the browser.
  sent.length = 0;
  await visit.goto(
    origin(shop) +
      "/back?access_token=q1&page=2&CODE=q2&utm_source=news#id_token=q3",
  );
  await until(2); // with the last page's end
  assert.equal(
    sent.find((s) => s.kind === "view").url,
    origin(shop) + "/back?page=2&utm_source=news",
  );
  assert.doesNotMatch(JSON.stringify(sent), /q1|q2|q3/);
  // It leaves nothing in the browser.
  assert.deepEqual(
    await visit.evaluate(() => [
      document.cookie,
      localStorage.length,
      sessionStorage.length,
    ]),
    ["", 0, 0],
  );
  // And it stays silent for someone who asks not to be counted.
  sent.length = 0;
  for (const asked of [
    [null, true],
    ["1", false],
  ]) {
    const quiet = await signals(...asked);
    await quiet.goto(origin(shop) + "/start");
    await quiet.waitForTimeout(400);
    assert.deepEqual(sent, []);
  }

  for (const tab of ["", "?tab=live", "?tab=install", "?tab=sharing"])
    await app.narrow(base + tab);
  console.log("ok  web analytics");
} finally {
  for (const s of servers) {
    s.closeAllConnections();
    s.close();
  }
  await app.close();
}
