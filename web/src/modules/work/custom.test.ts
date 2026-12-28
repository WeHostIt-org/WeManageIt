import { assert, test } from "../observe/lib/testing";
import type { IssueType, ProjectTemplate } from "./model";
import {
  customInput,
  customTabs,
  exampleValue,
  moved,
  nextId,
  offeredTypes,
  startSetup,
  withOptions,
} from "./custom";

test("issue types come from Work and from the templates, once each", () => {
  const types = [
    { name: "Task", icon: "square-check", archived: false },
    { name: "Idea", icon: "zap", archived: true },
  ] as IssueType[];
  const templates = [
    {
      issueTypes: [
        { name: "task", icon: "bug" },
        { name: "Idea", icon: "lightbulb" },
        { name: "Deal", icon: "handshake" },
      ],
    },
  ] as ProjectTemplate[];
  assert.deepEqual(offeredTypes(types, templates), [
    { name: "Task", icon: "square-check" },
    { name: "Deal", icon: "handshake" },
  ]);
});

test("a project never opens on a tab it does not have", () => {
  const s = withOptions(startSetup(), { sprints: true, view: "backlog" });
  assert.equal(s.view, "backlog");
  assert.equal(withOptions(s, { sprints: false }).view, "board");
  assert.ok(customTabs({ sprints: false, desk: true }).includes("queues"));
});

test("rows move one place and stop at the ends", () => {
  assert.deepEqual(moved([1, 2, 3], 0, 1), [2, 1, 3]);
  assert.deepEqual(moved([1, 2, 3], 0, -1), [1, 2, 3]);
  assert.deepEqual(moved([1, 2, 3], 2, 1), [1, 2, 3]);
  assert.equal(nextId([{ id: 4 }, { id: 2 }]), 5);
  assert.equal(nextId([]), 1);
});

test("choices are sent for choice fields alone, each once", () => {
  const s = startSetup();
  s.fields = [
    { id: 1, name: "Room", type: "select", options: "Kitchen, Bath,, Kitchen" },
    { id: 2, name: "Cost", type: "money", options: "left over" },
  ];
  const { custom, template } = customInput(s);
  assert.equal(template, "custom");
  assert.deepEqual(
    custom.fields.map((f) => f.options),
    [["Kitchen", "Bath"], []],
  );
  assert.equal(custom.board, "kanban");
  assert.equal(custom.freeMoves, true);
  assert.equal(exampleValue(s.fields[0]), "Kitchen");
});
