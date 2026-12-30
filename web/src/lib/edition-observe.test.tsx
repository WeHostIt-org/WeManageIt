// WeObserveIt (the observe edition, docs/WEOBSERVEIT.md) keeps metrics,
// logs, traces and dashboards, and leaves out what needs Core add-ons
// (storage engines, collectors and profiles) or modules it does not serve.
import { assert, test } from "../modules/observe/lib/testing";
import {
  editionFromStatus,
  editionRuns,
  fullEdition,
  pageServed,
  serverTabServed,
} from "./edition";
import {
  views,
  widgetModules,
  widgetServed,
} from "../modules/dashboard/widgets";

const observeIt = editionFromStatus({
  edition: "observe",
  product: "WeObserveIt",
  family: "WeManageIt",
  modules: [
    "agents",
    "alerts",
    "auth",
    "dashboards",
    "environments",
    "errortracking",
    "jobs",
    "netquality",
    "notify",
    "observability",
    "webanalytics",
  ],
});

test("WeObserveIt keeps Observe's pages but Profiles, which need an add-on", () => {
  for (const p of [
    "Explore",
    "Metrics browser",
    "Logs browser",
    "Traces",
    "Alert rules",
    "Data sources",
    "Ingestion",
    "Telemetry storage",
    "Network quality",
    "Web analytics",
    "Errors",
    "Dashboard",
  ])
    assert.ok(pageServed(observeIt, p), p);
  assert.ok(!pageServed(observeIt, "Profiles"));
  assert.ok(pageServed(fullEdition, "Profiles"));
  assert.ok(!/profiles/.test(editionRuns(observeIt)));
});

test("a Server's page in WeObserveIt keeps the overview and its telemetry", () => {
  const tabs = [
    "overview",
    "containers",
    "software",
    "host",
    "observe",
    "cost",
  ];
  assert.deepEqual(
    tabs.filter((t) => serverTabServed(observeIt, t)),
    ["overview", "observe"],
  );
});

test("dashboards in WeObserveIt leave out widgets of absent modules", () => {
  const left = Object.keys(views).filter((t) => !widgetServed(observeIt, t));
  assert.deepEqual(left.sort(), [
    "ai-usage",
    "approvals",
    "backups",
    "costs",
    "delivery",
    "estate-health",
    "flow-runs",
    "incidents",
    "monitors",
    "readiness",
    "servers",
    "verdict",
    "work",
  ]);
  assert.ok(widgetServed(observeIt, "slos"));
  assert.ok(Object.keys(views).every((t) => widgetServed(fullEdition, t)));
  // Every widget that needs a module is one the dashboard can draw.
  for (const t of Object.keys(widgetModules)) assert.ok(views[t], t);
});
