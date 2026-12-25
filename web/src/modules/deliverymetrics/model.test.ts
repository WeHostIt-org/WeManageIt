import { assert, test } from "../observe/lib/testing";
import {
  detail,
  frequency,
  listOf,
  query,
  routeFrom,
  routeHash,
  scale,
  span,
} from "./model";

test("durations and frequencies use the unit people would", () => {
  assert.equal(span(null), "No data");
  assert.equal(span(1), "1 second");
  assert.equal(span(5400), "1.5 hours");
  assert.equal(span(86400 * 3), "3 days");
  assert.equal(frequency(0), "None");
  assert.equal(frequency(12.4), "12 a day");
  assert.equal(frequency(2 / 7), "2 a week");
  assert.equal(frequency(1 / 30), "1 a month");
});

test("a metric says the period before and its range", () => {
  const m = { value: 60, previous: 120, count: 9, band: "top" as const };
  assert.equal(detail(m, span), "Was 2 minutes, Top range");
  assert.equal(detail({ ...m, previous: null, band: "" }, span), undefined);
});

test("the address keeps the filters", () => {
  const r = routeFrom(
    "#Delivery%20metrics?tab=deployments&team=Web+%26+Co&metric=failed",
  );
  assert.equal(r.team, "Web & Co");
  assert.equal(r.days, "30");
  assert.deepEqual(routeFrom(routeHash(r)), r);
  assert.equal(routeHash(routeFrom("#Other?tab=x")), "#Delivery%20metrics");
  assert.equal(
    query(r, { metric: r.metric }),
    "?days=30&team=Web+%26+Co&metric=failed",
  );
});

test("lists and chart units", () => {
  assert.deepEqual(listOf(" prod, live,,prod "), ["prod", "live"]);
  assert.deepEqual(scale([null, 60]), ["minutes", 60]);
  assert.deepEqual(scale([86400 * 5]), ["days", 86400]);
});
