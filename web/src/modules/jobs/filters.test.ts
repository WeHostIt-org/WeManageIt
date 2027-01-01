import { assert, test } from "../observe/lib/testing";
import {
  empty,
  format,
  groupsQuery,
  none,
  parse,
  query,
  toLocation,
} from "./filters";

test("the workspace is asked for beside the filter line, not in it", () => {
  const f = { ...parse("state:failed"), workspace: "status" };
  assert.equal(format(f), "state:failed");
  assert.ok(empty({ ...none, workspace: "status" }));
  assert.equal(query(f), "/jobs?state=failed&workspace=status");
  assert.equal(
    groupsQuery({ ...none, workspace: "status" }),
    "/jobs/groups?workspace=status",
  );
  assert.equal(
    toLocation("state:failed", "", "status"),
    "#Executions?workspace=status&q=state%3Afailed",
  );
  assert.equal(toLocation("", ""), "#Executions");
});
