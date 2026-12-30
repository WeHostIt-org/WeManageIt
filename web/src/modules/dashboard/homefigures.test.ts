import { assert, test } from "../observe/lib/testing";
import { estateRows, policyRows, spending } from "./homefigures";

const use = (model: string, costUsd: number, calls = 1, unpricedCalls = 0) => ({
  userId: "u",
  provider: "p",
  model,
  feature: "assistant",
  calls,
  unpricedCalls,
  inputTokens: 0,
  outputTokens: 0,
  costUsd,
});
const cap = (capUsd: number | null, provider = "", userId = "") => ({
  userId,
  provider,
  capUsd,
  tokens: null,
});

test("spending sums each model and takes the tightest limit", () => {
  const s = spending(
    {
      usage: [use("a", 1), use("b", 3), use("a", 4), use("c", 0, 2, 2)],
      totals: { calls: 5, tokens: 0, costUsd: 8 },
      limits: [cap(50), cap(20, "", "u"), cap(5, "openai"), cap(null)],
    },
    2,
  );
  assert.equal(s.cap, 20);
  assert.equal(s.used, 40);
  assert.deepEqual(
    s.models.map((m) => [m.name, m.cost]),
    [
      ["a", 5],
      ["b", 3],
    ],
  );
  const none = spending(
    {
      usage: [use("c", 0, 2, 2)],
      totals: { calls: 2, tokens: 0, costUsd: 0 },
      limits: [],
    },
    3,
  );
  assert.equal(none.cap, null);
  assert.equal(none.models[0].priced, false);
});

test("policyRows puts what went wrong first", () => {
  const p = (name: string, status: string | null, enabled = true) => ({
    name,
    enabled,
    lastRun: status ? { status } : null,
  });
  const all = [
    p("ok", "succeeded"),
    p("new", null),
    p("bad", "failed"),
    p("off", "failed", false),
    p("part", "partial"),
    p("now", "running"),
  ];
  assert.deepEqual(
    policyRows(all, false).map((r) => r.policy.name + ": " + r.state),
    [
      "bad: Failed",
      "part: Partly done",
      "new: Never run",
      "now: Running",
      "off: Off",
      "ok: Succeeded",
    ],
  );
  assert.deepEqual(
    policyRows(all, true).map((r) => r.policy.name),
    ["bad", "part"],
  );
});

test("estateRows says which environments answer", () => {
  const health = { running: 2, containers: 3 } as never;
  const envs = ["a", "b", "c", "k"].map((id) => ({
    id,
    name: id,
    kind: id === "k" ? "kubernetes" : "docker",
  }));
  const checks = {
    a: { health, healthAt: 1 },
    b: { health, healthAt: 1, failure: "timeout" },
  };
  assert.deepEqual(
    estateRows(envs, checks, false).map((r) => [r.id, r.state, !!r.stale]),
    [
      ["b", "unreachable", true],
      ["a", "connected", false],
      ["c", "checking", false],
      ["k", "cluster", false],
    ],
  );
  assert.deepEqual(
    estateRows(envs, checks, true).map((r) => r.id),
    ["b"],
  );
});
