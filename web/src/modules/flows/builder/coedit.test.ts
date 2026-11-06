import * as Y from "yjs";
import { assert, test } from "../../observe/lib/testing";
import {
  applyRepairs,
  canon,
  LOCAL,
  readFlow,
  seedFlow,
  writeEdit,
  type FlowState,
} from "./coedit";
import {
  addNode,
  connect,
  moveNodes,
  nodeId,
  normalizeGraph,
  removeItems,
  setIdSuffix,
  updateNode,
  type Graph,
  type GraphNode,
  type NodeSpec,
} from "./graph";

// Browsers co-editing one Flow, simulated with Y.Docs that exchange
// updates as Core relays them. Each browser edits from the Flow it last
// read (its base), as the editor does.

const noop: NodeSpec = {
  type: "core.noop",
  version: 1,
  title: "No Operation",
  group: "core",
  description: "",
  mode: "",
  parameters: [],
};

const saved: FlowState = {
  name: "patch",
  description: "Patches servers",
  graph: normalizeGraph({
    nodes: [
      {
        id: "start",
        name: "Start",
        type: "trigger.manual",
        typeVersion: 1,
        position: [0, 0],
        settings: {},
      },
      {
        id: "list",
        name: "List Servers",
        type: "core.noop",
        position: [240, 0],
        parameters: { filter: "web", limit: 10 },
        settings: {},
      },
      {
        id: "report",
        name: "Send Report",
        type: "core.noop",
        position: [480, 0],
        parameters: {},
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
      {
        id: "e2",
        source: "list",
        sourceHandle: "main",
        target: "report",
        targetHandle: "main",
      },
    ],
    settings: { concurrency: 1 },
    pinData: { list: [{ json: { host: "a" } }] },
    notes: [{ id: "note1", text: "Runs nightly", x: 0, y: -120 }],
  }),
};

type Browser = { doc: Y.Doc; base: FlowState };

function room(count: number): Browser[] {
  const first = new Y.Doc();
  seedFlow(first, saved);
  const out = [first];
  for (let i = 1; i < count; i++) {
    const d = new Y.Doc();
    Y.applyUpdate(d, Y.encodeStateAsUpdate(first), "remote");
    out.push(d);
  }
  return out.map((doc) => ({ doc, base: readFlow(doc).state }));
}

// relay delivers every update between the browsers, then each one reads
// the Flow again and writes its repairs, as FlowRoom does.
function relay(bs: Browser[]) {
  for (let round = 0; round < 2; round++) {
    for (const a of bs)
      for (const b of bs)
        if (a !== b)
          Y.applyUpdate(
            b.doc,
            Y.encodeStateAsUpdate(a.doc, Y.encodeStateVector(b.doc)),
            "remote",
          );
    for (const b of bs) {
      const r = readFlow(b.doc);
      applyRepairs(b.doc, r.repairs);
      b.base = readFlow(b.doc).state;
    }
  }
}

function edit(
  b: Browser,
  change: (g: Graph) => Graph,
  meta?: Partial<FlowState>,
) {
  const next = { ...b.base, ...meta, graph: change(b.base.graph) };
  writeEdit(b.doc, b.base, next);
  b.base = readFlow(b.doc).state;
}

const upd = (g: Graph, id: string, patch: Partial<GraphNode>) =>
  updateNode(g, id, (n) => ({ ...n, ...patch }));
const node = (b: Browser, id: string) =>
  b.base.graph.nodes.find((n) => n.id === id);
const converged = (bs: Browser[]) => {
  for (const b of bs.slice(1))
    assert.equal(
      canon(b.base),
      canon(bs[0].base),
      "every browser ends with the same Flow",
    );
};

test("a seeded room reads back as the saved Flow", () => {
  const [a] = room(1);
  assert.equal(canon(a.base), canon(saved));
  // Order and defaults do not count as changes.
  assert.deepEqual(
    a.base.graph.nodes.map((n) => n.id),
    ["start", "list", "report"],
  );
});

test("edits to different nodes are both kept", () => {
  const bs = room(2);
  const [a, b] = bs;
  edit(a, (g) => moveNodes(g, { list: [260, 40] }));
  edit(b, (g) => upd(g, "report", { parameters: { to: "ops@example.com" } }));
  relay(bs);
  converged(bs);
  assert.deepEqual(node(a, "list")!.position, [260, 40]);
  assert.deepEqual(node(a, "report")!.parameters, { to: "ops@example.com" });
});

test("edits to different fields of one node are both kept", () => {
  const bs = room(2);
  const [a, b] = bs;
  edit(a, (g) => upd(g, "list", { parameters: { filter: "db", limit: 10 } }));
  edit(b, (g) => upd(g, "list", { parameters: { filter: "web", limit: 50 } }));
  edit(b, (g) => upd(g, "list", { settings: { onError: "continue" } }));
  relay(bs);
  converged(bs);
  assert.deepEqual(node(a, "list")!.parameters, { filter: "db", limit: 50 });
  assert.equal(node(a, "list")!.settings.onError, "continue");
});

test("the same field set at once settles on one value everywhere", () => {
  const bs = room(3);
  bs.forEach((b, i) =>
    edit(b, (g) => moveNodes(g, { report: [500 + i * 10, 20] })),
  );
  bs.forEach((b, i) =>
    edit(b, (g) => upd(g, "report", { name: "Report " + i })),
  );
  relay(bs);
  converged(bs);
  assert.match(node(bs[0], "report")!.name, /^Report [012]$/);
});

test("deleting a node wins over editing it, and its connections go", () => {
  const bs = room(2);
  const [a, b] = bs;
  edit(a, (g) => removeItems(g, { nodes: ["report"] }));
  edit(b, (g) => upd(g, "report", { parameters: { to: "x" } }));
  relay(bs);
  converged(bs);
  assert.equal(node(a, "report"), undefined);
  assert.deepEqual(
    a.base.graph.edges.map((e) => e.id),
    ["e1"],
  );
});

test("a connection to a node someone deleted is dropped", () => {
  const bs = room(2);
  const [a, b] = bs;
  edit(a, (g) => removeItems(g, { nodes: ["report"] }));
  edit(
    b,
    (g) =>
      connect(
        g,
        {
          source: "start",
          sourceHandle: "main",
          target: "report",
          targetHandle: "main",
        },
        {},
      ).graph!,
  );
  assert.equal(b.base.graph.edges.length, 3);
  relay(bs);
  converged(bs);
  assert.ok(a.base.graph.edges.every((e) => e.target !== "report"));
});

test("two nodes added with the same name stay unique", () => {
  const bs = room(2);
  const [a, b] = bs;
  setIdSuffix("aaaa");
  edit(a, (g) => addNode(g, noop, [0, 200]).graph);
  setIdSuffix("bbbb");
  edit(b, (g) => addNode(g, noop, [0, 300]).graph);
  setIdSuffix("");
  relay(bs);
  converged(bs);
  const added = a.base.graph.nodes.filter(
    (n) => n.type === "core.noop" && n.id.startsWith("no_operation"),
  );
  assert.equal(added.length, 2, "both nodes are kept");
  assert.deepEqual(added.map((n) => n.name).sort(), [
    "No Operation",
    "No Operation 2",
  ]);
  assert.deepEqual(added.map((n) => n.id).sort(), [
    "no_operation_aaaa",
    "no_operation_bbbb",
  ]);
});

test("connections that together make a loop: the later one is dropped", () => {
  const bs = room(2);
  const [a, b] = bs;
  // list → report exists; a connects report → start, b start → … no loop
  // alone, but a's report → list closes one with the existing edge.
  edit(a, (g) => ({
    ...g,
    edges: [
      ...g.edges,
      {
        id: "ea",
        source: "report",
        sourceHandle: "main",
        target: "start",
        targetHandle: "main",
      },
    ],
  }));
  edit(b, (g) => removeItems(g, { edges: ["e1"] }));
  edit(b, (g) => ({
    ...g,
    edges: [
      ...g.edges,
      {
        id: "eb",
        source: "start",
        sourceHandle: "main",
        target: "list",
        targetHandle: "main",
      },
    ],
  }));
  relay(bs);
  converged(bs);
  const r = readFlow(a.doc);
  assert.equal(r.repairs.dropped.length, 0, "repairs are written back");
  const ids = a.base.graph.edges.map((e) => e.id).sort();
  assert.equal(
    ids.includes("ea") && ids.includes("eb"),
    false,
    "the loop is broken",
  );
  assert.ok(ids.includes("e2"));
});

test("a repair is reported to the browser that made the dropped connection", () => {
  const [a, b] = room(2);
  edit(a, (g) => ({
    ...g,
    edges: [
      ...g.edges,
      {
        id: "ea",
        source: "report",
        sourceHandle: "main",
        target: "list",
        targetHandle: "main",
      },
    ],
  }));
  // Alone, a's own edit is a loop too: dropped and flagged as a's.
  const r = readFlow(a.doc);
  assert.deepEqual(r.repairs.dropped, [
    { id: "ea", by: a.doc.clientID, why: "loop" },
  ]);
  relay([a, b]);
  converged([a, b]);
});

test("Flow name, settings, notes and pinned data merge per field", () => {
  const bs = room(2);
  const [a, b] = bs;
  edit(
    a,
    (g) => ({ ...g, settings: { ...g.settings, timezone: "Europe/London" } }),
    { name: "patch-nightly" },
  );
  edit(
    b,
    (g) => ({
      ...g,
      settings: { ...g.settings, concurrency: 4 },
      notes: [{ ...g.notes![0], text: "Runs at 06:00" }],
    }),
    { description: "Patches web servers" },
  );
  edit(b, (g) => ({ ...g, pinData: {} }));
  relay(bs);
  converged(bs);
  assert.equal(a.base.name, "patch-nightly");
  assert.equal(a.base.description, "Patches web servers");
  assert.deepEqual(a.base.graph.settings, {
    concurrency: 4,
    timezone: "Europe/London",
  });
  assert.equal(a.base.graph.notes![0].text, "Runs at 06:00");
  assert.equal(a.base.graph.pinData, undefined);
});

test("edits made from an old base keep others' newer changes", () => {
  const bs = room(2);
  const [a, b] = bs;
  const stale = a.base;
  edit(b, (g) => addNode(g, { ...noop, title: "Notify" }, [0, 400]).graph);
  relay(bs);
  // a's editor had not shown b's node yet when a moved List Servers.
  writeEdit(a.doc, stale, {
    ...stale,
    graph: moveNodes(stale.graph, { list: [1, 2] }),
  });
  a.base = readFlow(a.doc).state;
  relay(bs);
  converged(bs);
  assert.ok(node(a, "notify"), "b's node survives a's stale edit");
  assert.deepEqual(node(a, "list")!.position, [1, 2]);
});

test("undo takes back only your own changes", () => {
  const bs = room(2);
  const [a, b] = bs;
  const m = ["meta", "flow", "pins", "nodes", "edges", "notes", "groups"].map(
    (k) => a.doc.getMap(k),
  );
  const undo = new Y.UndoManager(m, { trackedOrigins: new Set([LOCAL]) });
  edit(a, (g) => moveNodes(g, { list: [999, 999] }));
  edit(b, (g) => moveNodes(g, { report: [7, 7] }));
  relay(bs);
  undo.undo();
  a.base = readFlow(a.doc).state;
  relay(bs);
  converged(bs);
  assert.deepEqual(node(a, "list")!.position, [240, 0]);
  assert.deepEqual(node(a, "report")!.position, [7, 7]);
});

test("a late joiner gets the same Flow", () => {
  const bs = room(2);
  edit(bs[0], (g) => moveNodes(g, { list: [5, 5] }));
  edit(bs[1], (g) => removeItems(g, { nodes: ["report"] }));
  relay(bs);
  const late = new Y.Doc();
  Y.applyUpdate(late, Y.encodeStateAsUpdate(bs[0].doc), "remote");
  assert.equal(canon(readFlow(late).state), canon(bs[0].base));
});

test("IDs carry the suffix while others co-edit", () => {
  setIdSuffix("k3x9");
  assert.equal(nodeId("Send Report", []), "send_report_k3x9");
  setIdSuffix("");
  assert.equal(nodeId("Send Report", []), "send_report");
});
