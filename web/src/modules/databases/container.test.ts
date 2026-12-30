import { assert, test } from "../observe/lib/testing";
import { databaseIn, type Instance } from "./model";

test("a container's page finds the database running in it, on its own Server", () => {
  const list = [
    { id: "other", source: "discovered", environmentId: "b", container: "db" },
    { id: "typed", source: "manual", environmentId: "a", container: "db" },
    { id: "own", source: "discovered", environmentId: "a", container: "db" },
  ] as Instance[];
  assert.equal(databaseIn(list, "a", "db")?.id, "own");
  assert.equal(databaseIn(list, "a", "web"), undefined);
  assert.equal(databaseIn([], "a", "db"), undefined);
});
