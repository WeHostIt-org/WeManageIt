import { assert, test } from "../../observe/lib/testing";
import { parseCases, skipsByDefault } from "./evalcases";
import type { Graph, GraphNode, NodeSpec } from "./graph";
import { diffGraphs, previewOf, usageText } from "./proposal";

const node = (id: string, extra: Partial<GraphNode> = {}): GraphNode => ({
  id,
  name: id.toUpperCase(),
  type: "core.set",
  position: [0, 0],
  parameters: {},
  settings: {},
  ...extra,
});
const graph = (...nodes: GraphNode[]): Graph => ({
  nodes,
  edges: [],
  settings: {},
});

test("diffGraphs lists added, changed and removed nodes", () => {
  const before = graph(
    node("a"),
    node("b", { parameters: { x: 1 } }),
    node("c"),
  );
  const after = graph(
    node("a"),
    node("b", { parameters: { x: 2 } }),
    node("d"),
  );
  const got = diffGraphs(before, after);
  assert.deepEqual(
    got.map((c) => [c.kind, c.node, c.fields ?? []]),
    [
      ["changed", "b", ["x"]],
      ["added", "d", []],
      ["removed", "c", []],
    ],
  );
});

test("previewOf keeps removed nodes on the canvas to strike through", () => {
  const current = graph(node("a"), node("gone"));
  const p = {
    graph: graph(node("a"), node("new")),
    summary: "",
    changes: diffGraphs(current, graph(node("a"), node("new"))),
    problems: [],
    checks: 1,
  };
  const v = previewOf(current, p);
  assert.deepEqual(
    v.graph.nodes.map((n) => n.id),
    ["a", "new", "gone"],
  );
  assert.equal(v.marks.gone, "removed");
  assert.equal(v.marks.new, "added");
  assert.equal(v.marks.a, undefined);
});

test("usageText shows tokens and cost", () => {
  assert.equal(
    usageText({ inputTokens: 1200, outputTokens: 30, costUsd: 0.0123 }),
    "1,200 tokens in · 30 out · $0.0123",
  );
  assert.equal(usageText(), "");
});

test("parseCases reads JSON and CSV", () => {
  const json = parseCases(
    '[{"name":"Ada","input":{"name":"Ada"},"expected":{"reply":"Hi Ada"}}]',
  );
  assert.deepEqual(json, [
    { name: "Ada", input: { name: "Ada" }, expected: { reply: "Hi Ada" } },
  ]);
  const csv = parseCases(
    'name,user,count,expected.reply\nAda,ada,3,"Hi, Ada"\n\nBob,bob,x,Hi Bob\n',
  );
  assert.deepEqual(csv, [
    {
      name: "Ada",
      input: { user: "ada", count: 3 },
      expected: { reply: "Hi, Ada" },
    },
    {
      name: "Bob",
      input: { user: "bob", count: "x" },
      expected: { reply: "Hi Bob" },
    },
  ]);
  assert.throws(() => parseCases("name\n"));
});

test("skipsByDefault matches what evaluations skip", () => {
  const specs: Record<string, NodeSpec> = {};
  const is = (type: string, parameters: Record<string, unknown> = {}) =>
    skipsByDefault(node("n", { type, parameters }), specs);
  assert.equal(is("core.http", { method: "GET" }), false);
  assert.equal(is("core.http", { method: "post" }), true);
  assert.equal(is("wmi.stack", { operation: "status" }), false);
  assert.equal(is("wmi.stack", { operation: "deploy" }), true);
  assert.equal(is("wmi.inventory"), false);
  assert.equal(is("wmi.action"), true);
  assert.equal(is("core.approval"), true);
  assert.equal(is("core.set"), false);
});
