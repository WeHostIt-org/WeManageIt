// The Advertising workspace against a simulated Core: the first visit, the
// overview with its chart and campaigns, connecting a network, choosing
// accounts and who may use one. Run it after a build:
//   npm run test:advertising
import assert from "node:assert/strict";
import { mockApp } from "./mock-app.mjs";

const now = Date.now(),
  day = 86_400_000;
const at = (d) => new Date(now - d * day).toISOString();
const date = (d) => at(d).slice(0, 10);
const M = 1e6;
const account = (id, connectionId, network, name, more = {}) => ({
  id,
  connectionId,
  network,
  externalId: "99" + id.slice(1),
  name,
  currency: "USD",
  zone: "America/Los_Angeles",
  status: "active",
  statusNote: "",
  used: true,
  listed: true,
  readAt: at(0.005),
  triedAt: at(0.005),
  nextAt: at(-0.04),
  message: "",
  level: "admin",
  grants: 1,
  ...more,
});
const accounts = [
  account("a1", "c1", "meta", "Tidewell US", { grants: 0 }),
  account("a2", "c1", "meta", "Tidewell Europe", {
    currency: "EUR",
    zone: "Europe/Berlin",
    grants: 2,
  }),
  account("a3", "c2", "google", "Tidewell Search"),
  account("a4", "c3", "tiktok", "Tidewell", {
    zone: "America/New_York",
    message: "TikTok answered: Too many requests",
  }),
];
const spare = account("a5", "c1", "meta", "Old Shop", {
  used: false,
  status: "closed",
  statusNote: "The account is closed.",
});
const connection = (id, network, person, more = {}) => ({
  id,
  network,
  person,
  state: "connected",
  message: "",
  expiresAt: null,
  connectedBy: "ada",
  connectedAt: at(40),
  listedAt: at(1),
  accounts: [...accounts, spare].filter((a) => a.connectionId === id),
  ...more,
});
const connections = [
  connection("c1", "meta", "Ada Example", { expiresAt: at(-5.5) }),
  connection("c2", "google", "ads@example.com"),
  connection("c3", "tiktok", "Example Shop"),
];
const week = [
  [412, 142, 68],
  [438, 150, 74],
  [391, 121, 60],
  [228, 64, 41],
  [502, 171, 96],
  [547, 182, 0],
  [486, 163, 88],
];
const days = (n, scale = 1, only = false) =>
  Array.from({ length: n }, (_, i) => {
    const [meta, google, tiktok] = week[i % 7].map((v) => v * scale * M);
    return {
      day: date(n - 1 - i),
      meta,
      google: only ? 0 : google,
      tiktok: only ? 0 : tiktok,
    };
  });
const sum = (network, list, before) => ({
  network,
  spend: list.reduce((t, d) => t + d[network], 0),
  before: before * M,
  impressions: 120400,
  clicks: 3100,
  results: 167,
});
const setup = {
  publicUrl: true,
  app: true,
  connected: true,
  chosen: true,
  read: true,
};
let started = false;
const overview = ({ query }) => {
  const n = Number(query.get("days"));
  if (!started)
    return {
      manage: true,
      setup: {
        ...setup,
        app: false,
        connected: false,
        chosen: false,
        read: false,
      },
      days: n,
      since: date(n - 1),
      until: date(0),
      needs: [],
      spend: [],
      accounts: [],
    };
  const usd = days(n),
    eur = days(n, 0.4, true);
  return {
    manage: true,
    setup,
    days: n,
    since: date(n - 1),
    until: date(0),
    needs: [
      {
        kind: "ending",
        level: "warning",
        network: "meta",
        accountId: "",
        connectionId: "c1",
        title: "Meta Sign-In Ends Soon",
        message: "Sign in again before 3 January to keep Meta updating.",
      },
      {
        kind: "unread",
        level: "warning",
        network: "tiktok",
        accountId: "a4",
        connectionId: "c3",
        title: "Could Not Read Tidewell",
        message: "TikTok answered: Too many requests",
      },
    ],
    spend: [
      {
        currency: "USD",
        totals: [
          sum("meta", usd, 2700),
          sum("google", usd, 993),
          sum("tiktok", usd, 0),
        ],
        days: usd,
      },
      { currency: "EUR", totals: [sum("meta", eur, 1400)], days: eur },
    ],
    accounts,
  };
};
const campaign = (id, name, a, state, budget, spend, results, more = {}) => ({
  accountId: a.id,
  account: a.name,
  network: a.network,
  currency: a.currency,
  id,
  name,
  state,
  networkState: state.toUpperCase(),
  objective: "",
  budget: budget === null ? null : budget * M,
  budgetKind: budget === null ? "" : "daily",
  spend: spend * M,
  impressions: 1000,
  clicks: 100,
  results,
  costPerResult: results ? Math.trunc((spend * M) / results) : null,
  ...more,
});
const campaigns = [
  campaign("1", "Holiday Sampler", accounts[0], "running", 175, 1204.1, 104),
  campaign("2", "Winter Subscribers", accounts[1], "running", 260, 1799.9, 63),
  campaign("3", "Brand Search", accounts[2], "attention", null, 993, 81),
  campaign(
    "4",
    "<img src=x onerror=window.stolen=1>",
    accounts[3],
    "paused",
    80,
    531,
    0,
  ),
];
let asked = "";
const network = (id, label, configured, more = {}) => ({
  network: id,
  label,
  configured,
  clientId: configured ? "1203948576" : "",
  hasDeveloperToken: false,
  needsDeveloperToken: id === "google",
  revision: configured ? 1 : 0,
  updatedBy: "",
  updatedAt: null,
  ...more,
});
const networks = [
  network("meta", "Meta", true),
  network("google", "Google Ads", false),
  network("tiktok", "TikTok", false),
];
const people = [
  { kind: "group", id: "g1", name: "Growth" },
  { kind: "user", id: "u2", name: "ben" },
];
const app = await mockApp({
  "/advertising": overview,
  "/advertising/campaigns": ({ query }) => {
    asked = query.toString();
    const found = campaigns.filter(
      (c) =>
        c.name.toLowerCase().includes((query.get("q") ?? "").toLowerCase()) &&
        (!query.get("network") || c.network === query.get("network")),
    );
    return {
      since: date(6),
      until: date(0),
      total: found.length,
      campaigns: found,
    };
  },
  "/advertising/connections": () => ({
    connections: started ? connections : [],
  }),
  "/advertising/networks": {
    redirectUrl: "https://wemanageit.example.com/oauth/advertising",
    networks,
  },
  "PUT /advertising/networks/google": () => {
    networks[1] = network("google", "Google Ads", true, {
      hasDeveloperToken: true,
    });
    return { redirectUrl: "", networks };
  },
  // The page refuses to leave for an address that is not safe.
  "POST /advertising/networks/meta/sign-in": { url: "javascript:alert(1)" },
  "PUT /advertising/connections/c1/accounts": { ok: true },
  "POST /advertising/connections/c2/disconnect": { revoked: false },
  "GET /advertising/accounts/a1/access": { account: "a1", grants: [] },
  "PUT /advertising/accounts/a1/access": ({ body }) => ({
    account: "a1",
    ...body,
  }),
  "/advertising/accounts/a1/people": ({ query }) =>
    people.filter((p) => p.name.toLowerCase().includes(query.get("q"))),
});
const last = (method) => app.calls.findLast((c) => c.method === method);
const overviewPage = "#Advertising%20overview",
  connectionsPage = "#Advertising%20connections";
try {
  // The first visit says what is missing, one step after another.
  let page = await app.open(overviewPage);
  await page
    .getByRole("heading", { name: "Connect One Ad Account to Begin" })
    .waitFor();
  await page.getByText("To Do").waitFor();
  await app.shoot(page, "first-visit");
  await page.context().close();
  page = await app.open(connectionsPage);
  await page.getByRole("heading", { name: "No Network Connected" }).waitFor();
  await app.shoot(page, "no-connection");
  await page.context().close();

  started = true;
  for (const scheme of ["light", "dark"]) {
    page = await app.open(overviewPage, { scheme });
    await page.getByText("Holiday Sampler").waitFor();
    await app.shoot(page, "overview-" + scheme);
    if (scheme === "light") await page.context().close();
  }
  // A name from a network is text, never markup.
  await page.getByText("<img src=x onerror=window.stolen=1>").waitFor();
  assert.equal(await page.evaluate(() => window.stolen), undefined);
  // Currencies keep to themselves.
  await page
    .getByRole("heading", { name: "Spend, Last 7 Days, in USD" })
    .waitFor();
  await page
    .getByRole("heading", { name: "Spend, Last 7 Days, in EUR" })
    .waitFor();
  assert.equal(await page.locator(".ad-chart").count(), 2);
  const euros = page.locator(".ad-chart").nth(1);
  assert.deepEqual(await euros.locator(".chart-legend li").allInnerTexts(), [
    "Meta",
  ]);
  await euros.getByText("Show as a Table").click();
  await euros.getByRole("columnheader", { name: "Total" }).waitFor();
  assert.equal(await euros.locator("tbody tr").count(), 7);

  await page.getByRole("combobox", { name: "Period" }).selectOption("30");
  await page
    .getByRole("heading", { name: "Spend, Last 30 Days, in USD" })
    .waitFor();
  assert.ok(page.url().endsWith("?days=30"), page.url());
  await page.getByRole("combobox", { name: "Network" }).selectOption("google");
  await page.getByRole("searchbox", { name: "Search" }).fill("brand");
  await page.getByText("Holiday Sampler").waitFor({ state: "detached" });
  await page.getByText("Brand Search").waitFor();
  assert.equal(asked, "days=30&limit=50&q=brand&network=google");
  await page.getByRole("searchbox", { name: "Search" }).fill("nothing");
  await page.getByRole("button", { name: "Clear Filters" }).click();
  await page.getByText("Holiday Sampler").waitFor();
  await page.context().close();

  // Coming back from a network opens its accounts, once.
  page = await app.open(connectionsPage + "?connected=c1");
  let dialog = page.getByRole("dialog", { name: "Choose Accounts" });
  await dialog.getByText("Tidewell Europe").waitFor();
  assert.ok(page.url().endsWith(connectionsPage), page.url());
  await app.shoot(page, "choose-accounts");
  await dialog.getByRole("checkbox", { name: /Tidewell Europe/ }).uncheck();
  await dialog.getByRole("button", { name: "Use These Accounts" }).click();
  await dialog.waitFor({ state: "detached" });
  assert.deepEqual(last("PUT").body, { use: ["a1"] });
  await app.shoot(page, "connections");

  await page.getByRole("button", { name: "Connect a Network" }).click();
  dialog = page.getByRole("dialog", { name: "Connect a Network" });
  await dialog.getByText("/oauth/advertising").waitFor();
  await app.shoot(page, "connect");
  await dialog.getByRole("button", { name: "Sign In: Meta" }).click();
  await dialog.getByText("The sign-in address is not safe").waitFor();
  await dialog.getByRole("button", { name: "Add App: Google Ads" }).click();
  dialog = page.getByRole("dialog", { name: "Add Google Ads App" });
  await dialog.getByLabel(/^Client ID/).fill("client");
  await dialog.getByLabel(/^Client Secret/).fill("secret");
  await dialog.getByLabel(/^Developer Token/).fill("developer");
  await app.shoot(page, "app");
  await dialog.getByRole("button", { name: "Save App" }).click();
  await page.getByRole("button", { name: "Sign In: Google Ads" }).waitFor();
  assert.deepEqual(last("PUT").body, {
    clientId: "client",
    clientSecret: "secret",
    developerToken: "developer",
    revision: 0,
  });
  await page.getByRole("button", { name: "Close dialog" }).click();

  // Who may use an account.
  await page.getByRole("button", { name: "Actions for Tidewell US" }).click();
  await page.getByRole("menuitem", { name: "Change Who May Use It" }).click();
  dialog = page.getByRole("dialog", { name: "Who May Use Tidewell US" });
  await dialog.getByText("Nobody else has access.").waitFor();
  await dialog.getByRole("combobox", { name: "Add a Person" }).fill("gro");
  await page.getByRole("option", { name: /Growth/ }).click();
  await dialog
    .getByRole("combobox", { name: "Level for Growth" })
    .selectOption("buyer");
  await app.shoot(page, "access");
  await dialog.getByRole("button", { name: "Save Access" }).click();
  await dialog.waitFor({ state: "detached" });
  assert.deepEqual(last("PUT").body, {
    grants: [{ kind: "group", id: "g1", name: "Growth", level: "buyer" }],
  });

  // Disconnecting asks first, and says when the network did not confirm.
  await page
    .getByRole("button", { name: "Actions for Google, ads@example.com" })
    .click();
  await page.getByRole("menuitem", { name: "Disconnect" }).click();
  await page
    .getByRole("alertdialog")
    .getByRole("button", { name: "Disconnect" })
    .click();
  await page.getByText(/Google did not confirm it/).waitFor();
  await page.context().close();

  for (const hash of [overviewPage, connectionsPage]) {
    page = await app.open(hash, { width: 390, height: 844 });
    await page.waitForTimeout(400);
    await app.shoot(page, "phone" + hash.slice(15));
    await page.context().close();
    await app.narrow(hash);
  }
  console.log("Advertising: passed");
} finally {
  await app.close();
}
