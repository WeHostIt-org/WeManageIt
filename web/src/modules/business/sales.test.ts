import { assert, test } from "../observe/lib/testing";
import type { Deal } from "./model";
import {
  forecast,
  groupOf,
  localTime,
  playbookGraph,
  readyPlaybooks,
  remindAt,
} from "./sales";

const chances = { new: 10, talking: 30, quote: 60, agreed: 95 };
const deal = (more: Partial<Deal>) =>
  ({
    stage: "new",
    value: "100",
    per: "month",
    expectedOn: "",
    ...more,
  }) as Deal;

test("the forecast goes by month, with what is late first", () => {
  const rows = forecast(
    [
      deal({}),
      deal({ stage: "quote", expectedOn: "2027-02-20", value: "1200.50" }),
      deal({ stage: "talking", expectedOn: "2027-02-01", per: "once" }),
      deal({
        stage: "talking",
        expectedOn: "2026-12-30",
        per: "year",
        value: "1200",
      }),
      deal({ stage: "agreed", expectedOn: "2026-12-30" }),
      deal({ stage: "lost", expectedOn: "2027-02-01" }),
    ],
    chances,
    "2026-12-31",
  );
  assert.deepEqual(
    rows.map((r) => [r.month, r.deals.length, r.monthly, r.expected]),
    [
      ["past", 1, 10000n, 3000n],
      ["2026-12", 1, 10000n, 9500n],
      ["2027-02", 2, 120050n, 72030n],
      ["", 1, 10000n, 1000n],
    ],
  );
  assert.equal(rows[2].expectedOnce, 3000n);
});

test("follow-ups are grouped by the day Work has", () => {
  const now = new Date(2026, 11, 31, 15),
    at = new Date(2026, 11, 31, 9).toISOString();
  assert.equal(groupOf({ at, day: "" }, now), "Today");
  assert.equal(groupOf({ at, day: "2026-12-30" }, now), "Overdue");
  assert.equal(groupOf({ at, day: "2027-01-07" }, now), "Next 7 Days");
  assert.equal(groupOf({ at, day: "2027-01-08" }, now), "Later");
});

test("a reminder comes 15 minutes or a morning before", () => {
  const at = new Date(2027, 0, 1, 10);
  assert.equal(remindAt(at, "none"), null);
  assert.equal(localTime(new Date(remindAt(at, "soon")!)), "2027-01-01T09:45");
  assert.equal(
    localTime(new Date(remindAt(at, "morning")!)),
    "2026-12-31T08:00",
  );
});

test("a playbook is a task with a sub-task for each step", () => {
  const g = playbookGraph(
    { ...readyPlaybooks[1], task: "Welcome {company} {{ $env.KEY }}" },
    "CUS",
  );
  assert.equal(g.nodes.length, 7);
  assert.equal(g.edges.length, 6);
  // Someone's own braces never become an expression.
  assert.equal(
    g.nodes[1].parameters!.summary,
    "Welcome {{ $('When').item.json.company }}  $env.KEY ",
  );
  assert.equal(g.nodes[1].parameters!.due, "+14");
  assert.equal(g.nodes[2].parameters!.type, "Sub-task");
});
