import { assert, test } from "../../modules/observe/lib/testing";
import { areaIds, workspaceAreas } from "../../lib/workspaces";
import {
  areaGroups,
  columnsFor,
  matchAreas,
  nextStop,
  shownGroups,
  switcherOf,
  togglePin,
} from "./areas";
import { factSignals, signalOf, sources } from "./signals";
import { needCount } from "../header/needs";
import { initials } from "../header/initials";

test("every workspace is in exactly one group", () => {
  assert.deepEqual(
    areaGroups.flatMap((g) => g.areas).sort(),
    [...workspaceAreas].sort(),
  );
});

test("groups hold what a person can open, and pins stay in both places", () => {
  const groups = shownGroups(
    ["Observe", "Docs"],
    [areaIds.Docs, areaIds.Websites, "gone"],
  );
  assert.deepEqual(
    groups.map((g) => [g.title, g.areas]),
    [
      ["Pinned", ["Docs"]],
      ["Watch", ["Observe"]],
      ["Team", ["Docs"]],
    ],
  );
  assert.deepEqual(togglePin(["docs", "gone"], "Observe"), [
    "docs",
    "gone",
    "observe",
  ]);
  assert.deepEqual(togglePin(["docs", "observe"], "Docs"), ["observe"]);
});

test("a group never leaves one tile alone where rows can be even", () => {
  assert.deepEqual(
    [1, 2, 3, 4].map((room) => columnsFor(4, room)),
    [1, 2, 2, 4],
  );
  assert.deepEqual(
    [1, 2, 3, 4, 5, 6, 7].map((n) => columnsFor(n, 3)),
    [1, 2, 3, 2, 3, 3, 3],
  );
  assert.equal(columnsFor(3, 2), 2);
  assert.equal(columnsFor(5, 4), 3);
});

test("search finds a workspace by name before what it is for", () => {
  assert.equal(matchAreas("incid", workspaceAreas)[0], "Incidents");
  assert.deepEqual(matchAreas("sprints", workspaceAreas), ["Work"]);
  assert.deepEqual(matchAreas("incidents", ["Work"]), []);
  assert.deepEqual(matchAreas("  ", workspaceAreas), []);
});

test("a person's choice beats the instance's, and new is the default", () => {
  assert.equal(switcherOf({}), "new");
  assert.equal(switcherOf({ switcherDefault: "classic" }), "classic");
  assert.equal(
    switcherOf({ switcher: "default", switcherDefault: "classic" }),
    "classic",
  );
  assert.equal(
    switcherOf({ switcher: "new", switcherDefault: "classic" }),
    "new",
  );
  assert.equal(switcherOf({ switcher: "classic" }), "classic");
  assert.equal(switcherOf({ switcher: "menu" }), "menu");
  assert.equal(switcherOf({ switcherDefault: "menu" }), "menu");
});

test("arrow keys go by row and column", () => {
  // Two tiles, then three under them.
  const at = (left: number, top: number) => ({
    left,
    top,
    width: 90,
    height: 40,
  });
  const boxes = [at(0, 0), at(100, 0), at(0, 60), at(100, 60), at(200, 60)];
  assert.equal(nextStop(boxes, -1, "ArrowDown"), 0);
  assert.equal(nextStop(boxes, -1, "ArrowUp"), 4);
  assert.equal(nextStop(boxes, 1, "ArrowDown"), 3);
  assert.equal(nextStop(boxes, 4, "ArrowUp"), 1);
  assert.equal(nextStop(boxes, 0, "ArrowUp"), -1);
  assert.equal(nextStop(boxes, 3, "ArrowDown"), 3);
  assert.equal(nextStop(boxes, 4, "ArrowRight"), 4);
  assert.equal(nextStop(boxes, 0, "ArrowLeft"), -1);
  assert.equal(nextStop(boxes, 2, "End"), 4);
});

test("the lines say what is known and nothing else", () => {
  assert.deepEqual(factSignals({}), {});
  // A server that has not answered yet is neither online nor offline.
  assert.deepEqual(
    factSignals({
      servers: { ids: ["a", "b"], health: { a: {} }, failures: {} },
    }),
    {},
  );
  const f = factSignals({
    servers: { ids: ["a", "b"], health: { a: {} }, failures: { b: "x" } },
    waiting: 1,
    running: 3,
    plugins: 0,
  });
  assert.equal(f.Infrastructure?.text, "1 of 2 servers offline");
  assert.equal(f.Automation?.text, "1 approval waiting for you");
  assert.equal(f.Integrations?.text, "No plugins yet");
});

test("each source reads its answer and leaves out what it does not know", () => {
  const read = (area: string, answer: unknown) =>
    signalOf(
      sources.find((s) => s.area === area)!,
      answer,
    );
  assert.deepEqual(
    read("Backup & recovery", [
      { enabled: true, lastRun: { status: "failed" } },
      { enabled: false, lastRun: { status: "failed" } },
    ]),
    { tone: "bad", text: "1 backup failed" },
  );
  // A backup that has not finished is not a success.
  assert.equal(
    read("Backup & recovery", [
      { enabled: true, lastRun: { status: "running" } },
    ]),
    undefined,
  );
  assert.equal(read("Observe", [{ standing: { state: "x" } }]), undefined);
  assert.equal(
    read("Status", { counts: { total: 3, up: 2, down: 1 } })?.tone,
    "bad",
  );
  assert.equal(
    read("Status", { counts: { total: 3, up: 2, paused: 1 } })?.text,
    "2 of 3 monitors up",
  );
  assert.equal(
    read("Incidents", { items: Array(100), next: 5 })?.text,
    "100+ open incidents",
  );
});

test("the bell counts approvals and incidents", () => {
  assert.equal(needCount({ waiting: null, incidents: null }), 0);
  assert.equal(
    needCount({ waiting: [{}, {}] as never, incidents: [{}] as never }),
    3,
  );
});

test("initials", () => {
  assert.equal(initials("Ada Park"), "AP");
  assert.equal(initials("ada.b.park"), "AB");
  assert.equal(initials("ada"), "A");
});
