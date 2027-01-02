import { assert, test } from "../observe/lib/testing";
import {
  isKey,
  joinable,
  named,
  parentQuery,
  parentTypes,
  splitLabels,
  pinnedFirst,
  timeOf,
  typeChoices,
} from "./issueFields";
import type { IssueType, Sprint } from "./model";

const type = (id: string, level: number, archived = false) =>
  ({ id, name: id, level, archived }) as IssueType;

test("a parent is one level above, and a standard issue for a sub-task", () => {
  const types = [
    type("Initiative", 2),
    type("Epic", 1),
    type("Task", 0),
    type("Old", 0, true),
    type("Story", 0),
    type("Sub-task", -1),
  ];
  const used = ["Epic", "Task", "Old", "Sub-task"];
  const names = (level: number) =>
    parentTypes(types, level, used).map((t) => t.id);
  assert.deepEqual(names(-1), ["Task"]);
  assert.deepEqual(names(0), ["Epic"]);
  // An initiative may be of another project.
  assert.deepEqual(names(1), ["Initiative"]);
});

test("a parent search cannot leave its quotes", () => {
  assert.equal(
    parentQuery("OPS", [type("Epic", 1)], ' pay" OR key = "X'),
    'project = "OPS" AND type IN ("Epic") AND summary ~ "pay  OR key =  X" ORDER BY updated DESC',
  );
  assert.equal(
    parentQuery("OPS", [type("Epic", 1)], "ops-12"),
    'project = "OPS" AND type IN ("Epic") AND (key = "OPS-12" OR summary ~ "ops-12") ORDER BY updated DESC',
  );
  assert.equal(
    parentQuery("OPS", [type("Epic", 1)], " 12 "),
    'project = "OPS" AND type IN ("Epic") AND (key = "OPS-12" OR summary ~ "12") ORDER BY updated DESC',
  );
  assert.equal(
    parentQuery("OPS", [type("Initiative", 2)], "pay"),
    'type IN ("Initiative") AND summary ~ "pay" ORDER BY updated DESC',
  );
  assert.ok(isKey("ops-12"));
  assert.ok(!isKey("ops 12"));
});

test("labels are split on spaces and commas, each once", () => {
  assert.deepEqual(splitLabels(" web, api  web\tdb "), ["web", "api", "db"]);
  assert.deepEqual(splitLabels("  "), []);
});

test("closed sprints take no issues, and started ones need Manage Sprints", () => {
  const list = [
    { id: "a", state: "active" },
    { id: "b", state: "future" },
    { id: "c", state: "closed" },
  ] as Sprint[];
  assert.deepEqual(
    joinable(list, false).map((s) => s.id),
    ["b"],
  );
  assert.deepEqual(
    joinable(list, true).map((s) => s.id),
    ["a", "b"],
  );
});

test("names stand for ids, also for one that is gone", () => {
  assert.equal(named(["1", "2"], [{ id: "1", name: "API" }]), "API, Unknown");
});

test("the time bar covers what was planned, logged and left", () => {
  const time = (e: number | null, r: number | null, s: number) =>
    timeOf({ originalEstimate: e, remainingEstimate: r, timeSpent: s });
  assert.deepEqual(time(null, null, 0), { whole: 0, left: 0, over: 0 });
  assert.deepEqual(time(300, null, 120), { whole: 300, left: 180, over: 0 });
  assert.deepEqual(time(300, 240, 120), { whole: 360, left: 240, over: 0 });
  assert.deepEqual(time(60, 0, 90), { whole: 90, left: 0, over: 30 });
});

test("pinned details come first, also while empty", () => {
  const row = (label: string, empty: boolean, id?: string) => ({
    label,
    empty,
    id,
  });
  const rows = [
    row("Assignee", false),
    row("Labels", true),
    row("Room", true, "f1"),
  ];
  const { shown, more } = pinnedFirst(rows, ["f1", "gone"], false);
  assert.deepEqual(
    shown.map((r) => r.label),
    ["Room", "Assignee"],
  );
  assert.equal(more, 1);
  assert.equal(pinnedFirst(rows, [], true).shown.length, 3);
});

test("a type changes at its own level, or to any when moving freely", () => {
  const type = (id: string, level: number, archived = false) =>
    ({ id, level, archived }) as IssueType;
  const types = [
    type("epic", 1),
    type("story", 0),
    type("task", 0),
    type("old", 0, true),
    type("other", 0),
  ];
  const offered = (freeMoves: boolean) =>
    typeChoices(types, "story", {
      issueTypeIds: ["epic", "story", "task", "old"],
      freeMoves,
    }).map((t) => t.id);
  assert.deepEqual(offered(false), ["story", "task"]);
  assert.deepEqual(offered(true), ["epic", "story", "task"]);
});
