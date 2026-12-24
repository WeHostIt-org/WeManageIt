import { assert, test } from "../lib/testing";
import {
  canRelate,
  exploreService,
  serviceFromLabels,
  serviceQuery,
} from "../inventory";
import { isBlank, startersFor, starterTarget } from "./starters";
import type { Datasource } from "./api";

const source = (queryLanguage: string, builtin = true) =>
  ({ uid: "s", kind: "k", queryLanguage, builtin }) as Datasource;

test("starters exist for metrics, logs and traces and are ready to run", () => {
  for (const language of ["promql", "logql", "traceql"])
    for (const builtin of [true, false]) {
      const ds = source(language, builtin);
      const list = startersFor(ds);
      assert(list.length >= 2, language);
      for (const s of list) assert(!isBlank(starterTarget(ds, s)), s.title);
    }
  assert.equal(startersFor(source("sql")).length, 0);
  assert(isBlank({ refId: "A", datasource: { uid: "s" }, expr: " " }));
});

test("labels lead to a service", () => {
  assert.deepEqual(serviceFromLabels({ job: "shop/checkout" }), {
    service: "checkout",
  });
  assert.deepEqual(
    serviceFromLabels({ service_name: "api", wmi_environment: "e1" }),
    { service: "api", environment: "e1" },
  );
  // An exporter's job on a Server's series is no service.
  assert.equal(serviceFromLabels({ job: "node", wmi_environment: "e1" }), null);
  assert(canRelate({ "service.name": "api" }));
  assert(!canRelate({ level: "info" }));
});

test("a service's signals keep its labels and the time range", () => {
  const api = { service: "api.v2", environment: "e1" };
  assert.equal(
    serviceQuery(api, "metrics").expr,
    'limitk(20, {job=~"(.+/)?api\\\\.v2", wmi_environment="e1"})',
  );
  assert.equal(
    serviceQuery(api, "logs").expr,
    '{service_name="api.v2", wmi_environment="e1"}',
  );
  assert.equal(
    serviceQuery(api, "traces").query,
    '{ resource.service.name = "api.v2" && resource.wmi_environment = "e1" }',
  );
  const p = new URLSearchParams(
    exploreService(api, "traces", { from: "1000", to: "2000" }).split("?")[1],
  );
  assert.equal(p.get("ds"), "wmi-traces");
  assert.equal(p.get("from"), "1000");
  assert.equal(p.get("to"), "2000");
});
