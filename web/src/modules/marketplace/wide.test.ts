import { assert, test } from "../observe/lib/testing";
import { maxWideConnections, wideTargets } from "./PluginWorkspace";

// A table across connections (plugin API 17) reads at most ten
// connections, as live search does; the table says when more exist.
test("a table across connections reads at most ten of them", () => {
  const all = Array.from({ length: 14 }, (_, i) => ({ id: `c${i}` }));
  assert.equal(maxWideConnections, 10);
  assert.equal(wideTargets(all).length, 10);
  assert.equal(wideTargets(all)[9].id, "c9");
  assert.equal(wideTargets(all.slice(0, 3)).length, 3);
});
