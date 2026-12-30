import { assert, test } from "../../observe/lib/testing";
import {
  addNode,
  blankGraph,
  connect,
  copyItems,
  docsSlug,
  emptyHistory,
  groupNodes,
  nodeId,
  outline,
  paletteEntries,
  paramShown,
  shownParams,
  withTestMode,
  parseClip,
  parseGraph,
  pasteClip,
  ports,
  pruneEdges,
  record,
  redo,
  removeItems,
  toggleOption,
  toolName,
  toolsOf,
  resources,
  undo,
  uniqueName,
  type Graph,
  type NodeSpec,
  handleLabel,
} from "./graph";

test("toggleOption keeps the choices' order", () => {
  const choices = ["ban", "captcha", "throttle"].map((value) => ({
    value,
    label: value,
  }));
  assert.deepEqual(toggleOption(choices, ["throttle"], "ban"), [
    "ban",
    "throttle",
  ]);
  assert.deepEqual(toggleOption(choices, ["ban", "throttle"], "ban"), [
    "throttle",
  ]);
  assert.deepEqual(toggleOption(choices, ["ban", "gone"], "captcha"), [
    "ban",
    "captcha",
  ]);
});

const spec = (
  type: string,
  title: string,
  extra: Partial<NodeSpec> = {},
): NodeSpec => ({
  type,
  version: 1,
  title,
  group: type.split(".")[0],
  description: "",
  mode: "once",
  parameters: [],
  ...extra,
});
const specs: Record<string, NodeSpec> = {
  "trigger.manual": spec("trigger.manual", "Start", {
    trigger: true,
    group: "trigger",
  }),
  "core.noop": spec("core.noop", "No Operation"),
  "core.if": spec("core.if", "If"),
  "core.merge": spec("core.merge", "Merge", {
    parameters: [
      { name: "inputs", label: "Inputs", type: "number", default: 2 },
    ],
  }),
  "core.switch": spec("core.switch", "Switch"),
  "ai.agent": spec("ai.agent", "AI Agent", { group: "ai" }),
  "ai.mcp": spec("ai.mcp", "MCP Client", { group: "ai" }),
};

// chain builds Start → If → (true: A, false: B) → Merge.
function diamond(): Graph {
  let g = blankGraph();
  const add = (t: string, x: number, y: number) => {
    const r = addNode(g, specs[t], [x, y]);
    g = r.graph;
    return r.id;
  };
  const iff = add("core.if", 300, 0);
  const a = add("core.noop", 600, -100);
  const b = add("core.noop", 600, 100);
  const m = add("core.merge", 900, 0);
  for (const c of [
    { source: "start", target: iff },
    { source: iff, sourceHandle: "true", target: a },
    { source: iff, sourceHandle: "false", target: b },
    { source: a, target: m, targetHandle: "in0" },
    { source: b, target: m, targetHandle: "in1" },
  ]) {
    const r = connect(g, c, specs);
    assert.ok(r.graph, r.error);
    g = r.graph!;
  }
  return g;
}

test("ports follow the engine's handles", () => {
  assert.deepEqual(
    ports({ type: "trigger.manual", settings: {} }, specs["trigger.manual"]),
    {
      inputs: [],
      outputs: ["main"],
    },
  );
  assert.deepEqual(
    ports({ type: "core.merge", parameters: { inputs: 3 }, settings: {} })
      .inputs,
    ["in0", "in1", "in2"],
  );
  assert.deepEqual(
    ports({ type: "core.merge", parameters: { inputs: 40 }, settings: {} })
      .inputs.length,
    10,
  );
  assert.deepEqual(
    ports({ type: "core.if", settings: { onError: "errorOutput" } }).outputs,
    ["true", "false", "error"],
  );
  assert.deepEqual(
    ports({
      type: "core.switch",
      parameters: { rules: [{}, {}], fallback: false },
      settings: {},
    }).outputs,
    ["out0", "out1"],
  );
  assert.deepEqual(
    ports({ type: "core.switch", parameters: { rules: [{}] }, settings: {} })
      .outputs,
    ["out0", "fallback"],
  );
  assert.deepEqual(ports({ type: "core.compare", settings: {} }), {
    inputs: ["in0", "in1"],
    outputs: ["inA", "same", "different", "inB"],
  });
  const cmp = { type: "core.compare" };
  assert.deepEqual(
    ["in0", "in1", "inA", "same", "different", "inB"].map((h) =>
      handleLabel(cmp, h),
    ),
    ["Input A", "Input B", "In A Only", "Same", "Different", "In B Only"],
  );
  assert.equal(handleLabel({ type: "core.merge" }, "in1"), "Input 2");
});

test("IDs and names are unique and valid", () => {
  assert.equal(nodeId("Is Unhealthy?", []), "is_unhealthy");
  assert.equal(nodeId("Merge", ["merge"]), "merge_2");
  assert.equal(nodeId("42 things", []), "node_42_things");
  assert.equal(nodeId("!!!", []), "node");
  assert.match(nodeId("x".repeat(100), []), /^[a-z][a-z0-9_]{0,63}$/);
  assert.equal(uniqueName("Merge", ["merge"]), "Merge 2");
  assert.equal(uniqueName("Merge 2", ["Merge", "Merge 2"]), "Merge 3");
  const g = addNode(blankGraph(), specs["core.merge"], [10.4, 20.6]).graph;
  assert.deepEqual(g.nodes[1].position, [10, 21]);
  assert.deepEqual(g.nodes[1].parameters, { inputs: 2 });
});

test("connect refuses loops, triggers, self and duplicates", () => {
  const g = diamond();
  assert.equal(g.edges.length, 5);
  assert.equal(g.edges[1].sourceHandle, "true");
  assert.equal(
    g.edges[0].sourceHandle,
    undefined,
    "main handles are left empty",
  );
  assert.match(
    connect(g, { source: "merge", target: "if" }, specs).error!,
    /loop/,
  );
  assert.match(
    connect(g, { source: "if", target: "start" }, specs).error!,
    /trigger/,
  );
  assert.match(
    connect(g, { source: "if", target: "if" }, specs).error!,
    /itself/,
  );
  assert.match(
    connect(
      g,
      { source: "if", sourceHandle: "true", target: "no_operation" },
      specs,
    ).error!,
    /already/,
  );
  assert.match(
    connect(g, { source: "if", sourceHandle: "maybe", target: "merge" }, specs)
      .error!,
    /no output/,
  );
  assert.ok(
    connect(g, { source: "start", target: "merge", targetHandle: "in1" }, specs)
      .graph,
  );
});

test("removing nodes removes their edges, groups and pins", () => {
  let g = diamond();
  g = groupNodes(g, ["no_operation", "no_operation_2"], "Branches").graph;
  g = { ...g, pinData: { no_operation: [{ json: { a: 1 } }] } };
  const r = removeItems(g, { nodes: ["no_operation"] });
  assert.equal(r.nodes.length, 4);
  assert.ok(
    !r.edges.some(
      (e) => e.source === "no_operation" || e.target === "no_operation",
    ),
  );
  assert.deepEqual(r.groups![0].modules, ["no_operation_2"]);
  assert.equal(r.pinData, undefined);
  const r2 = removeItems(r, { nodes: ["no_operation_2"] });
  assert.equal(r2.groups, undefined, "an empty group goes");
});

test("shrinking a Merge prunes edges to the inputs it lost", () => {
  let g = diamond();
  g = {
    ...g,
    nodes: g.nodes.map((n) =>
      n.id === "merge" ? { ...n, parameters: { inputs: 1 } } : n,
    ),
  };
  // Merge keeps at least 2 inputs, so nothing goes.
  assert.equal(pruneEdges(g, specs).edges.length, 5);
  g = {
    ...g,
    nodes: g.nodes.map((n) =>
      n.id === "if" ? { ...n, type: "core.noop" } : n,
    ),
  };
  assert.equal(
    pruneEdges(g, specs).edges.length,
    3,
    "true and false edges go when If becomes a plain node",
  );
});

test("copy and paste keeps internal edges with new IDs and names", () => {
  const g = diamond();
  const clip = copyItems(g, ["if", "no_operation"]);
  assert.equal(clip.edges.length, 1);
  const back = parseClip(JSON.stringify(clip));
  assert.ok(back);
  const p = pasteClip(g, back!, [40, 40]);
  assert.deepEqual(p.nodes, ["if_2", "no_operation_3"]);
  const names = p.graph.nodes.map((n) => n.name);
  assert.ok(
    names.includes("If 2") && names.includes("No Operation 3"),
    names.join(),
  );
  const e = p.graph.edges[p.graph.edges.length - 1];
  assert.equal(e.source, "if_2");
  assert.equal(e.target, "no_operation_3");
  assert.equal(e.sourceHandle, "true");
  assert.equal(
    new Set(p.graph.edges.map((x) => x.id)).size,
    p.graph.edges.length,
  );
  assert.deepEqual(
    p.graph.nodes.find((n) => n.id === "if_2")!.position,
    [340, 40],
  );
  assert.equal(parseClip("hello"), null);
  assert.equal(parseClip('{"kind":"other","nodes":[]}'), null);
});

test("groups take nodes from other groups", () => {
  let g = diamond();
  g = groupNodes(g, ["if", "no_operation"]).graph;
  g = groupNodes(g, ["no_operation", "merge"]).graph;
  assert.deepEqual(
    g.groups!.map((x) => [x.summary, x.modules]),
    [
      ["Group", ["if"]],
      ["Group 2", ["no_operation", "merge"]],
    ],
  );
});

test("outline lists run order with branches indented", () => {
  const rows = outline(diamond(), specs).map(
    (r) => `${r.depth}:${r.node.id}:${r.branch}`,
  );
  assert.deepEqual(rows, [
    "0:start:",
    "0:if:",
    "1:no_operation:True",
    "1:no_operation_2:False",
    "0:merge:",
  ]);
});

test("the JSON view checks a graph's shape", () => {
  assert.match((parseGraph("{") as { error: string }).error, /not valid JSON/);
  assert.match((parseGraph("[]") as { error: string }).error, /object/);
  assert.match(
    (
      parseGraph('{"nodes":[{"id":"Bad","type":"x","name":"x"}]}') as {
        error: string;
      }
    ).error,
    /id/,
  );
  assert.match(
    (
      parseGraph(
        '{"nodes":[{"id":"a","type":"x","name":"A"}],"edges":[{"source":"a","target":"b"}]}',
      ) as {
        error: string;
      }
    ).error,
    /does not exist/,
  );
  const ok = parseGraph(JSON.stringify(diamond()));
  assert.ok("graph" in ok);
});

test("history undoes, redoes and merges keyed edits", () => {
  const a = blankGraph(),
    b = { ...a, settings: { concurrency: 2 } },
    c = { ...a, settings: { concurrency: 3 } };
  let h = record(emptyHistory(), a, "", 0);
  h = record(h, b, "name", 10);
  h = record(h, b, "name", 500);
  assert.equal(
    h.past.length,
    2,
    "edits with one key within a second are one step",
  );
  h = record(h, b, "name", 2000);
  assert.equal(h.past.length, 3);
  const u = undo(h, c)!;
  assert.equal(u.graph, b);
  const r = redo(u.history, u.graph)!;
  assert.equal(r.graph, c);
  assert.equal(undo(emptyHistory(), a), null);
  let big = emptyHistory();
  for (let i = 0; i < 150; i++) big = record(big, a, "", i * 2000);
  assert.equal(big.past.length, 100);
});

test("an agent's tools hang from its Tools handle", () => {
  let g = blankGraph();
  const add = (t: string) => {
    const r = addNode(g, specs[t], [0, 0]);
    g = r.graph;
    return r.id;
  };
  const agent = add("ai.agent"),
    tool = add("core.noop"),
    mcp = add("ai.mcp"),
    after = add("core.noop");
  let r = connect(g, { source: "start", target: agent }, specs);
  g = r.graph!;
  r = connect(g, { source: agent, target: after }, specs);
  g = r.graph!;
  r = connect(g, { source: agent, sourceHandle: "tools", target: tool }, specs);
  assert.ok(r.graph, r.error);
  g = r.graph!;
  const e = g.edges[g.edges.length - 1];
  assert.equal(
    e.targetHandle,
    "tool",
    "tool connections end on the tool handle",
  );
  assert.match(
    connect(g, { source: after, target: mcp }, specs).error ?? "",
    /only a tool/,
  );
  r = connect(g, { source: agent, sourceHandle: "tools", target: mcp }, specs);
  assert.ok(r.graph, r.error);
  g = r.graph!;
  assert.deepEqual([...toolsOf(g).keys()].sort(), [tool, mcp].sort());
  assert.deepEqual(ports(g.nodes.find((n) => n.id === mcp)!), {
    inputs: [],
    outputs: [],
  });
  assert.match(
    connect(g, { source: tool, target: after }, specs).error ?? "",
    /is a tool of/,
  );
  assert.match(
    connect(g, { source: agent, sourceHandle: "tools", target: after }, specs)
      .error ?? "",
    /other connections/,
  );
  assert.match(
    connect(g, { source: agent, sourceHandle: "tools", target: "start" }, specs)
      .error ?? "",
    /cannot be a tool/,
  );
  // Tool connections are no loop, and survive pruning.
  assert.equal(pruneEdges(g, specs), g);
  const t = g.nodes.find((n) => n.id === tool)!;
  assert.equal(toolName({ ...t, name: "Restart Stack!" }), "restart_stack");
  assert.equal(toolName({ ...t, settings: { tool: { name: "own" } } }), "own");
});

test("an agent is another agent's tool, four deep and never in a circle", () => {
  let g = blankGraph();
  const agents: string[] = [];
  for (let i = 0; i < 5; i++) {
    const r = addNode(g, specs["ai.agent"], [0, 0]);
    g = r.graph;
    agents.push(r.id);
  }
  const join = (from: number, to: number) =>
    connect(
      g,
      { source: agents[from], sourceHandle: "tools", target: agents[to] },
      specs,
    );
  // From the bottom up, so each joined agent already has tools of its own.
  for (const i of [2, 1, 0]) g = join(i, i + 1).graph!;
  assert.equal(pruneEdges(g, specs), g);
  assert.match(join(3, 0).error ?? "", /each other's tools/);
  assert.match(join(3, 4).error ?? "", /more than 4 deep/);
  assert.match(join(4, 0).error ?? "", /more than 4 deep/);
  assert.match(join(4, 1).error ?? "", /other connections/);
  assert.equal(join(2, 4).error, undefined);
});

// A plugin node (plugin API 7): two operations under one resource.
const ticket = spec("plugin:dev.example.tickets:ticket", "Example", {
  group: "plugin",
  plugin: {
    id: "dev.example.tickets",
    name: "Tickets",
    version: "1.0.0",
    installed: true,
  },
  operations: [
    { id: "list", resource: "Ticket", title: "List Tickets", action: "read" },
    {
      id: "create",
      resource: "Ticket",
      title: "Create Ticket",
      action: "write",
    },
    { id: "me", resource: "User", title: "Get Me", action: "read" },
  ],
  parameters: [
    { name: "operation", label: "Operation", type: "options", default: "list" },
    {
      name: "status",
      label: "Status",
      type: "options",
      showWhen: { operation: ["list"] },
    },
    {
      name: "title",
      label: "Title",
      type: "string",
      showWhen: { operation: ["create"] },
    },
  ],
});

test("plugin nodes show each operation's parameters", () => {
  const all = ticket.parameters;
  const shown = (params: Record<string, unknown>) =>
    all
      .filter((p) => paramShown(p, params, all))
      .map((p) => p.name)
      .join(",");
  assert.equal(shown({}), "operation,status", "a missing value is its default");
  assert.equal(shown({ operation: "create" }), "operation,title");
  assert.deepEqual(resources(ticket), ["Ticket", "User"]);
});

test("the node panel finds plugin operations", () => {
  const list = [specs["trigger.manual"], ticket];
  const hits = paletteEntries(list, "create ticket");
  assert.equal(hits.length, 1);
  assert.equal(hits[0].operation?.id, "create");
  assert.equal(
    paletteEntries(list, "tickets").some(
      (e) => e.spec === ticket && !e.operation,
    ),
    true,
    "the plugin's name finds its nodes",
  );
  assert.equal(
    paletteEntries(list, "").length,
    2,
    "no search lists node types only",
  );
  const added = addNode(blankGraph(), ticket, [0, 0], { operation: "create" });
  assert.equal(
    added.graph.nodes.find((n) => n.id === added.id)?.parameters?.operation,
    "create",
  );
});

test("If nodes saved before conditions show their expression", () => {
  const all = [
    {
      name: "mode",
      label: "Test with",
      type: "options",
      default: "conditions",
    },
    {
      name: "conditions",
      label: "Conditions",
      type: "conditions",
      showWhen: { mode: ["conditions"] },
    },
    {
      name: "condition",
      label: "Condition",
      type: "expression",
      showWhen: { mode: ["expression"] },
    },
  ];
  const names = (type: string, params: Record<string, unknown>) =>
    shownParams(type, params, all)
      .map((p) => p.name)
      .join(",");
  assert.equal(names("core.if", { condition: "{{ 1 }}" }), "mode,condition");
  assert.equal(names("core.if", {}), "mode,conditions");
  assert.equal(
    names("core.if", { mode: "conditions", condition: "{{ 1 }}" }),
    "mode,conditions",
  );
  assert.equal(
    names("core.filter", { condition: "{{ 1 }}" }),
    "mode,conditions",
  );
  assert.deepEqual(withTestMode("core.if", { condition: "" }), {
    condition: "",
    mode: "expression",
  });
  assert.deepEqual(withTestMode("core.if", {}), {});
});

test("a node's reference page is its Wiki slug", () => {
  assert.equal(docsSlug({ docs: "flow-nodes/if.md" }), "flow-nodes-if");
  assert.equal(
    docsSlug({ docs: "flow-nodes/run-command-on-server.md" }),
    "flow-nodes-run-command-on-server",
  );
  assert.equal(docsSlug({ docs: "" }), "");
  assert.equal(docsSlug({}), "");
  assert.equal(docsSlug(undefined), "");
  // Only the node reference folder: other paths are not Wiki pages.
  assert.equal(docsSlug({ docs: "../secrets.md" }), "");
  assert.equal(docsSlug({ docs: "flow-nodes/a/b.md" }), "");
});
