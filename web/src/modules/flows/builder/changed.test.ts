import { assert, test } from "../../observe/lib/testing";
import { changeMarks, changedNodes } from "./changed";
import type { Graph } from "./graph";
// The cases the server's changed_test.go runs too.
import fixture from "../../../../../internal/modules/flows/testdata/changed.json";

type Edit = {
  op: string;
  node?: string;
  id?: string;
  path?: (string | number)[];
  value?: unknown;
};
type Case = { name: string; edits: Edit[]; changed: string[]; stale: string[] };

function setPath(target: unknown, path: (string | number)[], value: unknown) {
  let v = target as Record<string | number, unknown>;
  path.forEach((key, i) => {
    if (i === path.length - 1) v[key] = value;
    else {
      v[key] ??= {};
      v = v[key] as Record<string | number, unknown>;
    }
  });
}

function apply(g: Graph, e: Edit) {
  const node = () => g.nodes.find((n) => n.id === e.node)!;
  const edge = () => g.edges.find((x) => x.id === e.id)!;
  switch (e.op) {
    case "set":
      return setPath(node(), e.path!, e.value);
    case "edge":
      return setPath(edge(), e.path!, e.value);
    case "graph":
      return setPath(g, e.path!, e.value);
    case "removeEdge":
      g.edges = g.edges.filter((x) => x.id !== e.id);
      return;
    case "addNode":
      g.nodes.push(e.value as Graph["nodes"][number]);
      return;
    case "addEdge":
      g.edges.push(e.value as Graph["edges"][number]);
      return;
  }
  throw new Error("unknown edit " + e.op);
}

const base = fixture.base as unknown as Graph;
for (const c of fixture.cases as Case[]) {
  test("changed nodes: " + c.name, () => {
    const after = structuredClone(base);
    for (const e of c.edits) apply(after, e);
    const got = changedNodes(base, after);
    assert.deepEqual(got, { changed: c.changed, stale: c.stale });
  });
}

test("changed nodes: without an earlier run every node is changed", () => {
  const got = changedNodes(null, base);
  assert.equal(got.changed.length, base.nodes.length);
  assert.deepEqual(got.stale, []);
});

test("change marks: changed wins over stale", () => {
  assert.deepEqual(changeMarks({ changed: ["a"], stale: ["b"] }), {
    a: "changed",
    b: "stale",
  });
  assert.deepEqual(changeMarks(null), {});
});
