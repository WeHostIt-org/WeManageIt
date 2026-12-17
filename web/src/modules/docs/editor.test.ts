import { assert, test } from "../observe/lib/testing";
import { ancestors, childrenOf, dropFor, type TreeNode } from "./model";
import { merge3, mergeDraft } from "./diff";

const node = (id: string, parentId = "", position = 0): TreeNode => ({
  id,
  parentId,
  title: id,
  slug: id,
  path: id,
  position,
  access: "admin",
});

test("a loop of parents neither hangs the tree nor hides its pages", () => {
  const nodes = [node("a", "b"), node("b", "a"), node("c", "b"), node("d")];
  const kids = childrenOf(nodes);
  const seen: string[] = [];
  const walk = (p: string, depth: number) => {
    assert.ok(depth < 10, "the walk goes round");
    for (const n of kids.get(p) ?? []) {
      seen.push(n.id);
      walk(n.id, depth + 1);
    }
  };
  walk("", 0);
  assert.deepEqual([...seen].sort(), ["a", "b", "c", "d"]);
  assert.deepEqual(ancestors(nodes, "c").slice(0, 3), ["c", "b", "a"]);
  assert.equal(ancestors(nodes, "c").length, 3);
  // A drop decision ends too.
  assert.equal(dropFor(nodes, "d", "c", "inside")?.parentId, "c");
  assert.equal(dropFor(nodes, "a", "c", "inside"), null);
});

test("a restored stale draft keeps what others saved since", () => {
  const ancestor = "l1\nl2\nl3";
  const current = "l1 by other\nl2\nl3";
  const draft = "l1\nl2\nl3 mine";
  const m = mergeDraft(ancestor, draft, current);
  assert.ok(m.clean);
  assert.equal(m.text, "l1 by other\nl2\nl3 mine");
  // Using the saved page as the ancestor, as before, lost their line.
  assert.equal(merge3(current, draft, current).text, draft);
});
