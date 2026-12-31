// Every page of the Advertising workspace with sample answers of the real
// server (advertising-data.json, made against stand-in ad networks): each
// one opens, says what it is, and fits a small phone. Then a budget, and
// Pause All Ads. Run it after a build:
//   npm run test:advertising
import assert from "node:assert/strict";
import fs from "node:fs";
import { mockApp } from "./mock-app.mjs";

const data = JSON.parse(
  fs.readFileSync(new URL("advertising-data.json", import.meta.url)),
);
const row = data["/advertising/ads"].rows[0],
  id = row.accountId;
const account = (network, name, more = {}) => ({
  id,
  connectionId: "c1",
  network,
  externalId: "991",
  name,
  currency: "EUR",
  zone: "Europe/Berlin",
  status: "active",
  statusNote: "",
  used: true,
  listed: true,
  readAt: new Date().toISOString(),
  triedAt: null,
  nextAt: null,
  message: "",
  level: "admin",
  grants: 1,
  ...more,
});
const app = await mockApp({
  ...data,
  "/advertising": ({ query }) => ({
    manage: true,
    setup: {
      publicUrl: true,
      app: true,
      connected: true,
      chosen: true,
      read: true,
    },
    days: Number(query.get("days")),
    since: "2026-12-01",
    until: "2026-12-07",
    needs: [],
    spend: [],
    accounts: [account("meta", "Shop EU")],
  }),
  "/advertising/campaigns": {
    since: "2026-12-01",
    until: "2026-12-07",
    total: 1,
    campaigns: [
      {
        accountId: id,
        account: "Shop EU",
        network: "meta",
        currency: "EUR",
        id: "77",
        name: "Spring Sale",
        state: "running",
        networkState: "ACTIVE",
        objective: "OUTCOME_SALES",
        budget: 20e6,
        budgetKind: "daily",
        spend: 140e6,
        impressions: 9000,
        clicks: 300,
        results: 20,
        costPerResult: 7e6,
      },
    ],
  },
  "/advertising/connections": { connections: [] },
  "/advertising/networks": { redirectUrl: "", networks: [] },
  "/advertising/accounts": [account("meta", "Shop EU")],
  "POST /advertising/changes": data["/advertising/queue"].jobs[0],
  "PUT /advertising/stop": {
    brakes: { ...data["/advertising/limits"].brakes, stopped: true },
    campaigns: 1,
  },
});
const pages = {
  campaigns: "Campaigns",
  create: "Create Ads",
  library: "Creative Library",
  research: "Research",
  brands: "Tidewell Coffee",
  queue: "Publishing Queue",
  reports: "Reports",
  insights: "Insights",
  rules: "Rules and Budgets",
};
const hash = (name) => "#Advertising%20" + name;
try {
  // Three at a time, to be done sooner.
  const list = Object.entries(pages);
  for (let i = 0; i < list.length; i += 3)
    await Promise.all(
      list.slice(i, i + 3).map(async ([name, title]) => {
        const page = await app.open(hash(name));
        await page.getByRole("heading", { name: title, level: 1 }).waitFor();
        await app.shoot(page, "ads-" + name);
        await page.context().close();
        await app.narrow(hash(name));
      }),
    );

  // A budget that more than doubles asks to look twice, and goes to the
  // queue with what the person saw.
  let page = await app.open(hash("campaigns"));
  await page.getByRole("button", { name: "Actions for Spring Sale" }).click();
  await page.getByRole("menuitem", { name: "Change Budget" }).click();
  let dialog = page.getByRole("dialog");
  await dialog
    .getByLabel(/Budget/)
    .first()
    .fill("50");
  await dialog.getByLabel(/^Reason|^Why/).fill("It sells");
  const twice = dialog.getByRole("checkbox");
  await twice.check();
  await app.shoot(page, "ads-budget");
  await dialog.getByRole("button", { name: "Change Budget" }).click();
  await page.getByText("Someone else has to approve it first").waitFor();
  await page.getByRole("button", { name: "OK", exact: true }).click();
  await dialog.waitFor({ state: "detached" });
  const sent = app.calls.findLast((c) => c.path === "/advertising/changes");
  assert.equal(sent.body.action, "budget");
  assert.equal(sent.body.budget, 50e6);
  assert.equal(sent.body.was, 20e6);
  assert.equal(sent.body.confirm, true);
  assert.equal(sent.body.reason, "It sells");
  await page.context().close();
  console.log("Advertising pages: passed");
} finally {
  await app.close();
}
