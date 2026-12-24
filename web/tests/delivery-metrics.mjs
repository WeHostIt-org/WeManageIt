// Delivery Metrics against a simulated Core: the numbers, what they are made
// of, a webhook source's secret and the settings. Run it after a build:
//   npm run test:delivery-metrics
import assert from "node:assert/strict";
import { mockApp } from "./mock-app.mjs";

const day = 86_400_000,
  now = Date.now();
const at = (d) => new Date(now - d * day).toISOString();
const metric = (value, previous, count, band) => ({
  value,
  previous,
  count,
  band,
});
const summary = (deployments, failed, incidents = 0) => ({
  frequency: metric(deployments / 30, 0.9, deployments, "top"),
  lead: metric(5.2 * 3600, 9 * 3600, deployments - 2, "top"),
  failure: metric(failed / (deployments + 1), 0.12, deployments + 1, "high"),
  restore: metric(incidents ? 2700 : null, 5400, incidents, ""),
  deployments,
  failed,
  incidents,
});
const buckets = [
  "< 1 h",
  "1–4 h",
  "4–24 h",
  "1–3 d",
  "3–7 d",
  "7–30 d",
  "> 30 d",
];
const spread = (...counts) => ({
  count: counts.reduce((a, b) => a + b, 0),
  p50: 5.2 * 3600,
  p75: 20 * 3600,
  p90: 3 * 86400,
  max: 9 * 86400,
  buckets: buckets.map((label, i) => ({ label, seconds: 0, count: counts[i] })),
});
const overview = {
  from: at(30),
  to: at(0),
  timezone: "UTC",
  summary: summary(42, 4, 3),
  unit: "day",
  trend: Array.from({ length: 30 }, (_, i) => ({
    start: at(30 - i),
    end: at(29 - i),
    deployments: [2, 1, 3, 0, 1, 2, 1][i % 7],
    failed: i % 9 === 4 ? 1 : 0,
    changes: 2,
    leadP50: i % 7 === 3 ? null : (2 + (i % 5) * 3) * 3600,
    restoreP50: null,
    incidents: 0,
  })),
  lead: spread(6, 12, 14, 5, 2, 1, 0),
  restore: {
    ...spread(2, 1, 0, 0, 0, 0, 0),
    p50: 2700,
    p75: 4200,
    p90: 5400,
    max: 6000,
  },
  services: [
    ["s1", "shop", "Storefront", 24, 2, 2],
    ["s2", "billing", "Payments", 12, 2, 1],
    ["s3", "team/docs", "", 6, 0, 0],
  ].map(([id, name, team, n, failed, incidents]) => ({
    id,
    name,
    team,
    environment: "production",
    summary: summary(n, failed, incidents),
  })),
  teams: ["Payments", "Storefront"],
  environments: ["production", "staging"],
  manage: true,
};
const deployment = (id, service, hours, more = {}) => ({
  id,
  serviceId: "s1",
  service,
  team: "Storefront",
  environment: "production",
  source: "core",
  kind: "git.deploy",
  label: service,
  at: at(hours / 24),
  state: "succeeded",
  commit: "0123456789abcdef",
  committedAt: at(1),
  url: "https://git.example.com/shop/commit/0123456789abcdef",
  jobId: "",
  rollback: false,
  hotfix: false,
  repeat: false,
  leadSeconds: 18720,
  failures: [],
  ...more,
});
const deployments = [
  deployment("d1", "shop", 3),
  deployment("d2", "shop", 9, { rollback: true, leadSeconds: null }),
  deployment("d3", "shop", 11, { failures: ["rollback", "incident"] }),
  deployment("d4", "team/docs", 20, {
    source: "Docs pipeline",
    state: "failed",
    failures: ["failed"],
    leadSeconds: null,
    commit: "",
    url: "",
  }),
];
const sources = [];
const settings = {
  definitions: {
    kinds: ["compose.deploy", "git.deploy"],
    production: ["production", "prod", "live"],
    untagged: "production",
    failedDeploys: true,
    rollbacks: true,
    hotfixes: true,
    incidentHours: 24,
    unhealthyMinutes: 15,
    rollbackWords: ["rollback"],
    hotfixWords: ["hotfix"],
    severity: 4,
    restored: "resolved",
    onlyAfterDeploy: false,
    timezone: "UTC",
  },
  keepDays: 730,
  report: { weekly: true, day: 1, hour: 8 },
  revision: 1,
  updatedBy: "",
  updatedAt: at(3),
  kinds: ["compose.deploy", "git.deploy", "gitops.apply", "updates.apply"],
};

function answer({ path, method, body, query }) {
  const failed = query.get("metric");
  switch (`${method} ${path}`) {
    case "GET /delivery-metrics":
      return overview;
    case "GET /delivery-metrics/deployments": {
      const items = deployments.filter(
        (d) => failed !== "failed" || d.failures.length,
      );
      return { total: items.length, items };
    }
    case "GET /delivery-metrics/incidents":
      return {
        total: 2,
        items: [
          {
            id: "i1",
            number: 12,
            title: "Shop is down",
            severity: 1,
            service: "shop",
            openedAt: at(2),
            restoredAt: at(1.97),
            restoreSeconds: 2700,
            deploymentId: "d3",
          },
          {
            id: "",
            number: 0,
            title: "",
            severity: 3,
            service: "billing",
            openedAt: at(0.1),
            restoredAt: null,
            restoreSeconds: null,
            deploymentId: "",
          },
        ],
      };
    case "GET /delivery-metrics/services":
      return overview.services.map((s, i) => ({
        ...s,
        environment: "",
        mergedInto: i === 2 ? "s1" : "",
        origin: i === 2 ? "Docs pipeline" : "stack",
        stackId: "",
        deployments: 9,
        lastAt: at(i),
        revision: 1,
      }));
    case "GET /delivery-metrics/sources":
      return sources;
    case "POST /delivery-metrics/sources":
      sources.push({
        ...body,
        id: "x1",
        path: "/hooks/delivery-metrics/x1",
        lastAt: null,
        lastResult: "",
        deployments: 1204,
        revision: 1,
      });
      return {
        id: "x1",
        path: "/hooks/delivery-metrics/x1",
        secret: "simulated-secret",
      };
    case "DELETE /delivery-metrics/sources/x1":
      sources.length = 0;
      return { ok: true };
    case "GET /delivery-metrics/settings":
      return settings;
    case "PUT /delivery-metrics/settings":
      return { ...settings, ...body, revision: 2 };
  }
}

const base = "#Delivery%20metrics";
const answers = Object.fromEntries(
  [
    "",
    "/deployments",
    "/incidents",
    "/services",
    "/sources",
    "/sources/x1",
    "/settings",
  ].map((p) => ["/delivery-metrics" + p, answer]),
);
const app = await mockApp(answers);
try {
  const page = await app.open(base);
  await page.getByText("1.4 a day", { exact: true }).waitFor();
  await page.getByText("5.2 hours", { exact: true }).first().waitFor();
  await app.shoot(page, "delivery-metrics-overview");

  // A number opens what it is made of, and the address keeps it.
  await page.getByRole("button", { name: "Show Deployments" }).first().click();
  await page.getByText("Rolled back, Caused an incident").waitFor();
  await page.getByRole("combobox", { name: /^Show/ }).selectOption("failed");
  await page.waitForFunction(
    () => document.querySelectorAll("tbody tr").length === 2,
  );
  assert.ok(page.url().includes("tab=deployments&metric=failed"), page.url());
  await page.getByRole("combobox", { name: /^Show/ }).selectOption("");
  await app.shoot(page, "delivery-metrics-deployments");

  await page.getByRole("tab", { name: /^Incidents/ }).click();
  await page.getByText("Incident you may not open").waitFor();
  await page.getByRole("tab", { name: "Services" }).click();
  await page.getByText("Counted as shop").waitFor();
  await app.shoot(page, "delivery-metrics-services");

  await page.getByRole("tab", { name: "Webhook Sources" }).click();
  await page.getByRole("button", { name: "New Source" }).click();
  const dialog = page.getByRole("dialog");
  await dialog.getByRole("textbox", { name: /^Name/ }).fill("Docs pipeline");
  await dialog.getByRole("button", { name: "Create Source" }).click();
  await page.getByRole("dialog", { name: "Connect The Pipeline" }).waitFor();
  await app.shoot(page, "delivery-metrics-source");
  await page.getByRole("button", { name: "Done" }).click();
  assert.equal(await page.getByText("simulated-secret").count(), 0);
  // Removing it names what is at stake, and keeps the history by default.
  const remove = async () => {
    await page
      .getByRole("button", { name: "Actions for Docs pipeline" })
      .click();
    await page.getByRole("menuitem", { name: "Remove Source" }).click();
    return page.getByRole("dialog", { name: /Remove Source/ });
  };
  let asked = await remove();
  await asked.getByText("1,204 deployments came from it").waitFor();
  const choice = asked.getByRole("combobox", { name: /^Its Deployments/ });
  assert.equal(await choice.inputValue(), "keep");
  await app.shoot(page, "delivery-metrics-remove-source");
  await choice.selectOption("remove");
  await asked.getByText("1,204 deployments will be deleted for good").waitFor();
  await asked.getByRole("button", { name: "Cancel" }).click();
  asked = await remove();
  await asked.getByRole("button", { name: "Remove Source" }).click();
  await page.getByText("No Webhook Sources Yet").waitFor();
  assert.ok(app.calls.some((c) => c.method === "DELETE"));

  await page.getByRole("tab", { name: "Settings" }).click();
  await page
    .getByRole("textbox", { name: "Production Environments" })
    .fill("live, , main");
  await app.shoot(page, "delivery-metrics-settings");
  await page.getByRole("button", { name: "Save Settings" }).click();
  await page.getByText("Settings saved.").waitFor();
  const sent = app.calls.findLast((c) => c.method === "PUT");
  assert.deepEqual(sent.body.definitions.production, ["live", "main"]);
  assert.equal("kinds" in sent.body, false);

  for (const tab of ["", "?tab=deployments", "?tab=settings"])
    await app.narrow(base + tab);
  console.log("ok  delivery metrics");
} finally {
  await app.close();
}
