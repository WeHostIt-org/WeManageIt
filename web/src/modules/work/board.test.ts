import { assert, test } from "../observe/lib/testing";
import {
  blockedColumns,
  dragLevel,
  epicLanes,
  isDoneColumn,
  laneFields,
  laneOf,
  levelIn,
  outlineTree,
  passes,
  perPerson,
} from "./board";
import { cardEstimate, type Card, type OutlineItem } from "./model";

const card: Card = {
  id: "1",
  key: "OPS-1",
  summary: "Fix the backup",
  typeId: "t",
  typeName: "Task",
  typeIcon: "",
  statusId: "s",
  statusCategory: "todo",
  priority: "high",
  assigneeId: "u1",
  assigneeName: "Ada",
  labels: ["db"],
  componentIds: ["c1"],
  dueDate: null,
  storyPoints: 5,
  size: "m",
  originalEstimate: 5400,
  epicId: "e1",
  epicKey: "OPS-9",
  epicSummary: "Backups",
  rank: "a",
  revision: 1,
  updatedAt: new Date().toISOString(),
  children: 0,
  childrenDone: 0,
};

test("quick filters match cards", () => {
  assert(passes(card, { name: "Mine", field: "assignee", value: "me" }, "u1"));
  assert(!passes(card, { name: "Mine", field: "assignee", value: "me" }, "u2"));
  assert(!passes(card, { name: "None", field: "assignee", value: "none" }, ""));
  assert(passes(card, { name: "DB", field: "label", value: "db" }, ""));
  assert(passes(card, { name: "Epic", field: "epic", value: "e1" }, ""));
  assert(passes(card, { name: "Recent", field: "updated", value: "1" }, ""));
  assert(
    !passes(
      { ...card, updatedAt: "2020-01-01T00:00:00Z" },
      { name: "Recent", field: "updated", value: "1" },
      "",
    ),
  );
});

test("swimlanes name their rows", () => {
  assert(laneOf(card, "assignee") === "Ada");
  assert(laneOf({ ...card, assigneeName: "" }, "assignee") === "Unassigned");
  assert(laneOf(card, "epic") === "OPS-9 Backups");
  assert(laneOf({ ...card, epicKey: "" }, "epic") === "No Epic");
  assert(laneOf(card, "none") === "");
});

test("cards show estimates in the board's unit", () => {
  assert(cardEstimate(card, "points") === "5");
  assert(cardEstimate(card, "size") === "M");
  assert(cardEstimate(card, "count") === "");
  assert(cardEstimate({ ...card, storyPoints: null }, "points") === "");
  assert(cardEstimate(card, "time") !== "");
});

test("a new issue takes what its swimlane says", () => {
  assert.deepEqual<unknown>(laneFields(card, "assignee", ["assign"]), {
    assigneeId: "u1",
  });
  assert.deepEqual<unknown>(laneFields(card, "assignee", []), {});
  assert.deepEqual<unknown>(laneFields(card, "epic", []), {
    parentId: "OPS-9",
  });
  assert.deepEqual<unknown>(laneFields(card, "priority", []), {
    priority: "high",
  });
  assert.deepEqual<unknown>(laneFields(undefined, "epic", []), {});
});

test("a sprint's work adds up for each person", () => {
  const of = (assigneeId: string, storyPoints: number | null) => ({
    assigneeId,
    assigneeName: assigneeId.toUpperCase(),
    storyPoints,
  });
  assert.deepEqual(
    perPerson([of("", 9), of("a", 2), of("b", 5), of("a", null)], "points"),
    [
      { id: "b", name: "B", issues: 1, estimate: 5 },
      { id: "a", name: "A", issues: 2, estimate: 2 },
      { id: "", name: "", issues: 1, estimate: 9 },
    ],
  );
});

test("columns no transition leads to are blocked", () => {
  const columns = [["a"], ["b", "c"], ["d"], ["e"]].map((statusIds) => ({
    statusIds,
  }));
  const at = (status: string, ...to: string[]) =>
    blockedColumns(
      columns,
      status,
      to.map((toId) => ({ toId })),
    ).join();
  assert(at("a", "c") === "2,3");
  assert(at("b") === "0,2,3");
  assert(at("a", "a", "b", "d", "e") === "");
});

test("epic lanes keep the epics' order, with No Epic last", () => {
  const epic = (key: string, summary: string) => ({
    id: key,
    key,
    summary,
    open: 1,
    done: 0,
    estimate: 0,
  });
  const lanes = new Map([
    ["No Epic", [card]],
    ["OPS-9 Backups", [card]],
  ]);
  const names = (empty: boolean) =>
    epicLanes(lanes, [epic("OPS-2", "Empty"), epic("OPS-9", "Backups")], empty)
      .map((l) => `${l.name}:${l.cards.length}:${l.epic?.key ?? ""}`)
      .join();
  assert(names(false) === "OPS-9 Backups:1:OPS-9,No Epic:1:");
  assert(
    names(true) === "OPS-2 Empty:0:OPS-2,OPS-9 Backups:1:OPS-9,No Epic:1:",
  );
  // An epic the board does not list still has its cards.
  assert(epicLanes(lanes, [], true).length === 2);
  assert(epicLanes(new Map(), [], true)[0].name === "No Epic");
});

test("the outline nests epics in initiatives and keeps the loose ones", () => {
  const item = (id: string, level: number, parentId = "") =>
    ({ id, level, parentId }) as OutlineItem;
  const { top, loose } = outlineTree([
    item("theme", 3),
    item("fast", 2, "theme"),
    item("slow", 2),
    item("epic", 1, "fast"),
    item("alone", 1),
  ]);
  assert.deepEqual(
    top.map((n) => n.item.id),
    ["theme", "slow"],
  );
  assert.equal(top[0].children[0].children[0].item.id, "epic");
  assert.deepEqual(
    loose.map((n) => n.item.id),
    ["alone"],
  );
});

test("a place takes only the level below it", () => {
  assert.ok(levelIn(["text/plain", dragLevel(1)], 1));
  assert.ok(!levelIn(["text/plain", dragLevel(0)], 1));
});

test("only a column of finished work can be collapsed", () => {
  const statuses = [
    { id: "s", category: "todo" as const },
    { id: "d", category: "done" as const },
    { id: "x", category: "done" as const },
  ];
  const done = (statusIds: string[], cards: Card[] = []) =>
    isDoneColumn({ statusIds }, statuses, cards);
  assert(done(["d"]));
  assert(done(["d", "x"]));
  assert(!done(["s"]));
  assert(!done(["s", "d"]));
  assert(!done([]));
  // A status of another project is known by its cards.
  assert(!done(["other"]));
  assert(
    done(["other"], [{ ...card, statusId: "other", statusCategory: "done" }]),
  );
  assert(!done(["d", "other"], [{ ...card, statusId: "other" }]));
});
