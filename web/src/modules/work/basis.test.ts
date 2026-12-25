import assert from "node:assert/strict";
import { test } from "../observe/lib/testing";
import { gadgetBasis, gadgetHref, reportBasis } from "./basis";
import type { Gadget, GadgetData } from "./model";

test("a report names its board, unit and period", () => {
  const flow = reportBasis({ kind: "age", unit: "days" }, "Team", 90);
  assert.equal(flow.source, "Issues of the board Team");
  assert.equal(flow.period, "The last 90 days");
  const burn = reportBasis({ kind: "burndown", unit: "points" }, "Team", 30, {
    sprint: "Sprint 4",
  });
  assert.equal(burn.period, "Sprint 4");
  assert.match(String(burn.leftOut), /without an estimate/);
  const epic = reportBasis(
    { kind: "epic", unit: "points", forecast: {} as never },
    "Team",
    30,
  );
  assert.equal(epic.period, "Now; the forecast uses the last six weeks");
});

test("a gadget says what it counted, and opens it", () => {
  const g = (p: Partial<Gadget>) =>
    ({ kind: "stats", filterId: "", wql: "", days: 0, ...p }) as Gadget;
  const d = { total: 1 } as GadgetData;
  assert.equal(
    gadgetBasis(g({ wql: "status = Done" }), d),
    "From its own query, 1 issue, as they are now.",
  );
  assert.equal(
    gadgetBasis(g({ kind: "created-resolved", filterId: "f1" }), d),
    "From a saved filter, the last 30 days.",
  );
  assert.equal(gadgetHref(g({ filterId: "f1" })), "#Work filters?filter=f1");
  assert.equal(
    gadgetHref(g({ wql: "a = b" })),
    "#Work filters?wql=a%20%3D%20b",
  );
  assert.equal(gadgetHref(g({ kind: "assigned" })), "");
});
