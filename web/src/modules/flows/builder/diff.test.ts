import { assert, test } from "../../observe/lib/testing";
import { diffGraphs, lineDiff } from "./diff";
import { normalizeGraph, type Graph } from "./graph";

const v1: Graph = normalizeGraph({
  nodes: [
    {
      id: "start",
      name: "Start",
      type: "trigger.manual",
      position: [0, 0],
      settings: {},
    },
    {
      id: "list",
      name: "List Servers",
      type: "wmi.servers",
      position: [240, 0],
      parameters: { filter: "web" },
      settings: { onError: "stop" },
    },
    {
      id: "check",
      name: "Check Updates",
      type: "wmi.updates",
      position: [480, 0],
      settings: {},
    },
    {
      id: "tidy",
      name: "Tidy",
      type: "core.noop",
      position: [0, 200],
      settings: {},
    },
  ],
  edges: [
    { id: "e1", source: "start", target: "list" },
    { id: "e2", source: "list", sourceHandle: "main", target: "check" },
  ],
  settings: { concurrency: 1 },
  notes: [{ id: "note1", text: "Runs nightly", x: 0, y: -100 }],
});

const v2: Graph = normalizeGraph({
  nodes: [
    {
      id: "start",
      name: "Start",
      type: "trigger.manual",
      position: [0, 0],
      settings: {},
    },
    {
      id: "list",
      name: "List Linux Servers",
      type: "wmi.servers",
      position: [240, 0],
      parameters: { filter: "web and linux" },
      settings: { onError: "continue" },
    },
    {
      id: "patch",
      name: "Patch Servers",
      type: "wmi.patch",
      position: [480, 120],
      settings: {},
    },
    {
      id: "tidy",
      name: "Tidy",
      type: "core.noop",
      position: [40, 260],
      settings: {},
    },
  ],
  edges: [
    {
      id: "e1",
      source: "start",
      sourceHandle: "main",
      target: "list",
      targetHandle: "main",
    },
    { id: "e2", source: "list", target: "patch" },
  ],
  settings: { concurrency: 2 },
  notes: [{ id: "note1", text: "Runs at 06:00", x: 0, y: -100 }],
});

test("nodes are added, removed, changed or moved", () => {
  const d = diffGraphs(v1, v2);
  assert.deepEqual(d.status.nodes, {
    list: "changed",
    patch: "added",
    tidy: "moved",
    check: "removed",
  });
  assert.deepEqual(
    d.nodes.map((n) => [n.name, n.status]),
    [
      ["List Linux Servers", "changed"],
      ["Patch Servers", "added"],
      ["Check Updates", "removed"],
      ["Tidy", "moved"],
    ],
  );
  const list = d.nodes[0];
  assert.deepEqual(
    list.fields.map((f) => [f.label, f.before, f.after]),
    [
      ["Name", "List Servers", "List Linux Servers"],
      ["Parameter: filter", "web", "web and linux"],
      ["Setting: on error", "stop", "continue"],
    ],
  );
});

test("connections match by their ends, not their IDs", () => {
  const d = diffGraphs(v1, v2);
  // e1 only gained explicit main handles: unchanged.
  assert.equal(d.status.edges.e1, undefined);
  assert.deepEqual(
    d.edges.map((e) => [e.status, e.from, e.to]),
    [
      ["added", "List Linux Servers", "Patch Servers"],
      ["removed", "List Linux Servers", "Check Updates"],
    ],
  );
  // The removed e2 is drawn beside the new e2 under another ID.
  assert.deepEqual(
    d.merged.edges.map((e) => e.id),
    ["e1", "e2", "old:e2"],
  );
  assert.equal(d.status.edges["old:e2"], "removed");
});

test("the merged graph keeps removed nodes where they were", () => {
  const d = diffGraphs(v1, v2);
  const check = d.merged.nodes.find((n) => n.id === "check")!;
  assert.deepEqual(check.position, [480, 0]);
  assert.equal(d.merged.nodes.length, 5);
});

test("Flow settings and notes are listed as Flow changes", () => {
  const d = diffGraphs(v1, v2);
  assert.deepEqual(
    d.flow.map((f) => [f.label, f.before, f.after]),
    [
      ["Flow setting: concurrency", "1", "2"],
      ["Note changed", "Runs nightly", "Runs at 06:00"],
    ],
  );
  assert.equal(d.count, 8);
});

test("a version compared with itself has no changes", () => {
  const d = diffGraphs(v2, structuredClone(v2));
  assert.equal(d.count, 0);
});

test("lineDiff marks removed and added lines", () => {
  assert.deepEqual(lineDiff("a\nb\nc", "a\nB\nc\nd"), [
    { kind: "same", text: "a" },
    { kind: "add", text: "B" },
    { kind: "del", text: "b" },
    { kind: "same", text: "c" },
    { kind: "add", text: "d" },
  ]);
  assert.deepEqual(lineDiff(undefined, "x"), [{ kind: "add", text: "x" }]);
});
