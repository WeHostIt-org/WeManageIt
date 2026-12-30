import { assert, test } from "../../observe/lib/testing";
import { layout, type GraphNode } from "./ModelGraph";

const node = (id: string, ...reads: string[]): GraphNode => ({
  id,
  name: id,
  reads,
  meta: "",
});

test("a model stands to the right of everything it reads, in any order", () => {
  const { at } = layout([
    node("facts", "staged", "regions"),
    node("staged", "raw"),
    node("raw"),
    node("regions"),
  ]);
  assert.ok(at.raw.x < at.staged.x && at.staged.x < at.facts.x);
  assert.equal(at.regions.x, at.raw.x);
  assert.notEqual(at.regions.y, at.raw.y);
});

test("a loop and a missing table still give every node a place", () => {
  const { at } = layout([node("a", "b", "gone"), node("b", "a")]);
  assert.deepEqual(Object.keys(at).sort(), ["a", "b"]);
});
