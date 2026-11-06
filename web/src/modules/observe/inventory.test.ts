import { assert, test } from "./lib/testing";
import {
  deployAnnotations,
  deployQuery,
  exploreFor,
  logSelector,
  metricQueries,
  refFromLabels,
  traceQL,
} from "./inventory";

const E = "6f1c2b0e-0000-4000-8000-000000000001";

test("queries are scoped to the object", () => {
  assert.equal(logSelector({ environment: E }), `{wmi_environment="${E}"}`);
  assert.equal(
    logSelector({ environment: E, stack: "shop" }),
    `{wmi_environment="${E}", compose_project="shop"}`,
  );
  assert.equal(
    logSelector({ environment: E, container: 'odd"name' }),
    `{wmi_environment="${E}", container="odd\\"name"}`,
  );
  assert.equal(
    traceQL({ environment: E, container: "shop-web-1" }),
    `{ resource.wmi_environment = "${E}" && resource.container.name = "shop-web-1" }`,
  );
  const host = metricQueries({ environment: E });
  assert.match(
    String(host.cpu.expr),
    /node_cpu_seconds_total\{mode="idle", wmi_environment="6f1c/,
  );
  const stack = metricQueries({ environment: E, stack: "shop" });
  assert.match(
    String(stack.memory.expr),
    /container_memory_working_set_bytes\{wmi_environment="6f1c[^}]*container_label_com_docker_compose_project="shop"\}/,
  );
  assert.deepEqual(deployQuery({ environment: E, stack: "shop" }), {
    refId: "Deploys",
    datasource: { uid: "wmi-annotations" },
    type: "deploys",
    environment: E,
    stack: "shop",
  });
});

test("Explore links carry the scoped query", () => {
  const h = exploreFor({ environment: E, stack: "shop" }, "logs");
  assert.match(h, /^#observe\/explore\?/);
  const p = new URLSearchParams(h.slice(h.indexOf("?") + 1));
  assert.equal(p.get("ds"), "wmi-logs");
  assert.equal(
    JSON.parse(p.get("queries")!)[0].expr,
    `{wmi_environment="${E}", compose_project="shop"}`,
  );
  assert.equal(p.get("from"), "now-1h");
});

test("labels lead back to the object", () => {
  assert.equal(refFromLabels({ container: "x" }), null);
  assert.deepEqual(
    refFromLabels({
      wmi_environment: E,
      container: "shop-web-1",
      compose_project: "shop",
      source: "container",
    }),
    { environment: E, stack: "shop", container: "shop-web-1" },
  );
  // cAdvisor series: name is the container only beside container labels.
  assert.deepEqual(
    refFromLabels({
      wmi_environment: E,
      name: "shop-web-1",
      container_label_com_docker_compose_project: "shop",
    }),
    { environment: E, stack: "shop", container: "shop-web-1" },
  );
  assert.deepEqual(refFromLabels({ wmi_environment: E, name: "eth0" }), {
    environment: E,
  });
  assert.deepEqual(
    refFromLabels({
      wmi_environment: E,
      "service.namespace": "shop",
      "container.name": "c1",
    }),
    { environment: E, stack: "shop", container: "c1" },
  );
});

test("events frames become deploy annotations, newest first", () => {
  const a = deployAnnotations([
    {
      fields: [
        { name: "time", type: "time", values: [1000, 3000] },
        { name: "timeEnd", type: "time", values: [2000, null] },
        {
          name: "title",
          type: "string",
          values: ["shop · web-1", "redis · web-1"],
        },
        { name: "text", type: "string", values: ["succeeded", "running"] },
        { name: "tags", type: "string", values: ["deploys", "deploys"] },
      ],
    },
  ]);
  assert.equal(a.length, 2);
  assert.equal(a[0].time, 3000);
  assert.equal(a[0].timeEnd, undefined);
  assert.equal(a[1].timeEnd, 2000);
  assert.equal(a[1].text, "State: succeeded");
  assert.deepEqual(a[1].tags, ["deploy"]);
});
