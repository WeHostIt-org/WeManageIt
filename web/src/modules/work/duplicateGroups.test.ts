import { assert, test } from "../observe/lib/testing";
import { copies, extrasOf, groupId, ticked } from "./duplicateGroups";
import type { DuplicateGroup } from "./model";

const group = (kind: DuplicateGroup["kind"], ...ids: string[]) =>
  ({
    kind,
    keepId: ids[0],
    issues: ids.map((id) => ({ id })),
  }) as DuplicateGroup;

test("a group keeps its name whatever the order of its issues", () => {
  assert.equal(
    groupId(group("title", "b", "a")),
    groupId(group("title", "a", "b")),
  );
});

test("copies of the same source start ticked, the others do not", () => {
  const same = group("source", "a", "b"),
    text = group("text", "c", "d");
  assert.equal(ticked(same, []), true);
  assert.equal(ticked(text, []), false);
  assert.equal(ticked(same, [groupId(same)]), false);
  assert.equal(ticked(text, [groupId(text)]), true);
});

test("the extra copies are all but the kept one", () => {
  const g = group("source", "a", "b", "c");
  assert.deepEqual(
    extrasOf(g, "b").map((x) => x.id),
    ["a", "c"],
  );
  assert.equal(copies(1), "1 extra copy");
  assert.equal(copies(2), "2 extra copies");
});
