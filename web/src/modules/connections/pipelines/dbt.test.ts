import { assert, test } from "../../observe/lib/testing";
import {
  commandOf,
  nodeState,
  outcome,
  projectPaths,
  type DbtNode,
  type DbtRun,
} from "./dbt";

const node = (last: string | null, ...tests: string[]) =>
  ({
    last: last && {
      id: "m",
      status: last,
      seconds: 0.44,
      message: "",
      failures: 0,
    },
    testResults: tests.map((status, i) => ({
      id: String(i),
      status,
      seconds: 0,
      message: "",
      failures: 0,
    })),
  }) as unknown as DbtNode;

test("a model that was built with a failing test shows the test", () => {
  assert.deepEqual(nodeState(node("success", "pass")), {
    tone: "good",
    text: "Built in 0.4 s",
  });
  assert.deepEqual(nodeState(node("success", "pass", "fail")), {
    tone: "bad",
    text: "1 test failed",
  });
  assert.deepEqual(nodeState(node("error", "pass")), {
    tone: "bad",
    text: "Failed",
  });
  assert.deepEqual(nodeState(node("skipped")), {
    tone: "warn",
    text: "Skipped",
  });
  assert.equal(nodeState(node(null)), null);
});

test("runs read as commands with what they did", () => {
  assert.equal(
    commandOf({ command: "build", select: "stg_orders+", fullRefresh: true }),
    "dbt build -s stg_orders+ --full-refresh",
  );
  const run = {
    state: "failed",
    passed: 6,
    failed: 1,
    skipped: 0,
    error: "1 failed",
  } as DbtRun;
  assert.deepEqual(outcome(run), { tone: "bad", text: "6 passed, 1 failed" });
  assert.equal(
    outcome({ ...run, passed: 0, failed: 0, error: "dbt could not run" }).text,
    "dbt could not run",
  );
});

test("an uploaded folder keeps the project's own files", () => {
  assert.deepEqual(
    projectPaths([
      "repo/README.md",
      "repo/shop/dbt_project.yml",
      "repo/shop/models/a.sql",
      "repo/shop/target/run.sql",
      "repo/shop/profiles.yml",
      "repo/shop/dbt_packages/utils/dbt_project.yml",
    ]),
    {
      "repo/shop/dbt_project.yml": "dbt_project.yml",
      "repo/shop/models/a.sql": "models/a.sql",
    },
  );
  assert.deepEqual(projectPaths(["a/models/x.sql"]), {});
});
