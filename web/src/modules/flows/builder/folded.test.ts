import { assert, test } from "../../observe/lib/testing";
import { readFolded, toggled } from "./folded";

test("folded categories are read back, whatever is stored", () => {
  assert.deepEqual([...readFolded('["ai","plugin"]')], ["ai", "plugin"]);
  for (const bad of [null, "", "{", "3", '{"a":1}', "[1,null]"])
    assert.equal(readFolded(bad).size, 0);
});

test("a category folds and unfolds without changing the set before it", () => {
  const before = new Set(["ai"]);
  assert.deepEqual([...toggled(before, "plugin")], ["ai", "plugin"]);
  assert.deepEqual([...toggled(before, "ai")], []);
  assert.deepEqual([...before], ["ai"]);
});
