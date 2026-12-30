import { assert, test } from "../observe/lib/testing";
import {
  busiest,
  drawn,
  metricCharts,
  type TenantSeries,
} from "./metricsModel";

const s = (
  name: string,
  server: string,
  ...values: number[]
): TenantSeries => ({
  labels: { name, wmi_environment: server },
  points: values.map((v, i) => [i * 1000, v]),
});
const named = (id: string) => ({ a: "Web", b: "Database" })[id] ?? "Unknown";

test("the busiest containers come first, without the tenant's prefix", () => {
  const got = busiest(
    [s("t7-api", "a", 1, 2), s("t7-web", "a", 9, 3)],
    7,
    "",
    named,
  );
  assert.deepEqual(
    got.series.map((x) => x.label),
    ["web", "api"],
  );
  assert.equal(got.left, 0);
});

test("a server is named only when there are several, and can be chosen", () => {
  const both = [s("t7-web", "a", 1), s("t7-web", "b", 2)];
  assert.deepEqual(
    busiest(both, 7, "", named).series.map((x) => x.label),
    ["web on Database", "web on Web"],
  );
  assert.deepEqual(
    busiest(both, 7, "a", named).series.map((x) => x.label),
    ["web"],
  );
});

test("more lines than can be told apart are counted, not drawn", () => {
  const many = Array.from({ length: drawn + 3 }, (_, i) =>
    s("t7-c" + i, "a", i),
  );
  const got = busiest(many, 7, "", named);
  assert.equal(got.series.length, drawn);
  assert.equal(got.left, 3);
});

test("no query names the owner: the server adds it", () => {
  assert.equal(
    metricCharts.some((c) => /owner/.test(c.query)),
    false,
  );
});
