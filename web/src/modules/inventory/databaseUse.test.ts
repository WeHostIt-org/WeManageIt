import { assert, test } from "../observe/lib/testing";
import { databaseOverlay, usedAs, type DatabaseUse } from "./databaseUse";

const stack = (id: string, more = {}) => ({
  id,
  stackId: id,
  name: id,
  services: [],
  own: false,
  suggested: false,
  ...more,
});
const database = (id: string, stacks: DatabaseUse["stacks"]): DatabaseUse => ({
  id,
  databaseId: id,
  name: id,
  engine: "postgres",
  health: "ok",
  stacks,
  hidden: 0,
});

test("the overlay links Stacks to databases and adds what the map leaves out", () => {
  const list = [
    database("db", [
      stack("shop", { own: true, services: ["web", "jobs"] }),
      stack("blog", { suggested: true }),
    ]),
    database("idle", []),
  ];
  const { nodes, edges } = databaseOverlay(list, [{ id: "shop" }]);
  assert.deepEqual(
    nodes.map((n) => n.id),
    ["db", "blog"],
  );
  assert.deepEqual(
    edges.map((e) => [e.from, e.to, e.label, e.dashed]),
    [
      ["shop", "db", "runs", false],
      ["blog", "db", "maybe", true],
    ],
  );
  assert.equal(usedAs(list[0].stacks[0]), "runs it, used by web, jobs");
  assert.equal(usedAs(stack("x")), "uses it");
  assert.deepEqual(databaseOverlay([], []), { nodes: [], edges: [] });
});
