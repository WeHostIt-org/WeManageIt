import { assert, test } from "../modules/observe/lib/testing";
import { pinCandidate } from "./pinview";

const explore =
  "#observe/explore?ds=prom&queries=" +
  encodeURIComponent(JSON.stringify([{ refId: "A", expr: "core_latency" }]));

test("pages that keep their view in the link can be pinned", () => {
  const e = pinCandidate(explore);
  assert.equal(e?.page, "Explore");
  assert.equal(e?.pageKey, "observe/explore");
  assert.equal(e?.href, explore);
  assert.equal(e?.label, "Explore: core_latency");
  const s = pinCandidate("#server/env-1/overview", {
    detailName: "Authentik Postgres",
  });
  assert.equal(s?.pageKey, "infrastructure/environments");
  assert.equal(s?.label, "Authentik Postgres");
  assert.equal(
    pinCandidate("#container/env-1/web/logs")?.pageKey,
    "infrastructure/containers",
  );
  assert.equal(pinCandidate("#container/env-1/web/logs")?.label, "web");
  assert.equal(
    pinCandidate("#dashboard/core-health", { heading: "Core Health" })?.label,
    "Core Health",
  );
  assert.equal(pinCandidate("#dashboard/core-health")?.label, "core health");
  assert.equal(pinCandidate("#incident/42")?.pageKey, "incidents/incidents");
  assert.equal(
    pinCandidate("#inventory/asset/a1", { heading: "Rack 3" })?.label,
    "Rack 3",
  );
  assert.equal(pinCandidate("#monitor/m1")?.pageKey, "status/monitors");
  assert.equal(pinCandidate("#runbook/r1")?.pageKey, "automation/runbooks");
  assert.equal(pinCandidate("#page/p1")?.pageKey, "status/status-pages");
  assert.equal(
    pinCandidate("#observe/rules?uid=abc")?.pageKey,
    "observe/alert-rules",
  );
  const f = pinCandidate("#Compose%20stacks?state=running");
  assert.equal(f?.pageKey, "infrastructure/compose-stacks");
  assert.equal(f?.label, "Compose Stacks (Filtered)");
  // The Stack open beside the list is not part of the view.
  assert.equal(
    pinCandidate("#Compose%20stacks?stack=k1&state=running")?.href,
    f?.href,
  );
  assert.equal(pinCandidate("#Compose%20stacks?stack=k1"), null);
});

test("pages without a view in their link have nothing to pin", () => {
  for (const h of [
    "#Servers",
    "#observe/explore",
    "#observe/explore?queries=%5B%5D",
    "#observe/explore?queries=not-json",
    "#observe/explore?queries=" +
      encodeURIComponent(JSON.stringify([{ refId: "A", expr: " " }])),
    "#observe/rules",
    "#Compose%20stacks",
    "#Inventory?project=p1",
    "#Flows?flow=f1",
    "#settings/account",
    "#plugin/x/y",
    "#Search?q=up",
    "#dashboard/",
    "",
    "/files/",
    "#a b",
  ])
    assert.equal(pinCandidate(h), null, h);
});

test("labels are short and on one line", () => {
  const long = pinCandidate(
    "#observe/explore?queries=" +
      encodeURIComponent(JSON.stringify([{ expr: "x".repeat(200) }])),
  );
  assert.ok((long?.label.length ?? 0) <= 80);
  const lines = pinCandidate("#server/e1", { detailName: "a\nb" });
  assert.equal(lines?.label, "a b");
});

test("Work views are pinned by their links", () => {
  const issue = pinCandidate("#work/OPS-12", { detailName: "OPS-12 Fix it" });
  assert.equal(issue?.pageKey, "work/issues");
  assert.equal(issue?.label, "OPS-12 Fix it");
  const board = pinCandidate("#work-project/OPS/board?board=b1", {
    heading: "Operations",
  });
  assert.equal(board?.pageKey, "work/work-boards");
  assert.equal(board?.label, "Operations: Board");
  assert.equal(board?.href, "#work-project/OPS/board?board=b1");
  assert.equal(
    pinCandidate("#Work%20filters?filter=f1")?.pageKey,
    "work/work-filters",
  );
  assert.equal(
    pinCandidate("#Work%20dashboards?dashboard=d1")?.pageKey,
    "work/work-dashboards",
  );
  assert.equal(pinCandidate("#Work%20boards"), null);
});
