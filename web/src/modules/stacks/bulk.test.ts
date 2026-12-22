import { assert, test } from "../observe/lib/testing";
import type { Row, StackStatus } from "./filters";
import {
  drifted,
  gateKinds,
  lastLine,
  plan,
  refused,
  runLimited,
  steps,
  suggested,
  withUpdates,
} from "./bulk";

const row = (
  name: string,
  status?: Partial<StackStatus>,
  over: Partial<Row> = {},
): Row => ({
  stack: {
    id: name,
    environmentId: "e",
    name,
    definition: "",
    updated: "",
    version: 3,
    configuration: {
      source: "editor",
      files: [],
      hostFiles: [],
      envFile: "",
      bindings: {},
      arguments: {},
      ignoredServices: [],
    },
  },
  server: "one",
  repository: "",
  status: status
    ? {
        id: name,
        state: "running",
        health: "",
        running: 1,
        containers: 1,
        ...status,
      }
    : undefined,
  tags: [],
  autoUpdate: false,
  updates: false,
  ...over,
});

test("plan skips Stacks an action does not apply to, with the reason", () => {
  const up = row("up", { state: "running" }),
    down = row("down", { state: "stopped", running: 0 }),
    fresh = row("fresh", { state: "stopped", running: 0, containers: 0 }),
    unknown = row("unknown");
  const start = plan("start", [up, down, fresh, unknown]);
  assert.deepEqual(
    start.run.map((r) => r.stack.id),
    ["down", "unknown"],
  );
  assert.deepEqual(
    start.skipped.map((s) => [s.row.stack.id, s.reason]),
    [
      ["up", "Already running"],
      ["fresh", "No containers yet; deploy it first"],
    ],
  );
  assert.deepEqual(
    plan("stop", [up, down, fresh]).skipped.map((s) => s.row.stack.id),
    ["down", "fresh"],
  );
  assert.deepEqual(
    plan("restart", [up, down, fresh]).skipped.map((s) => s.row.stack.id),
    ["fresh"],
  );
  for (const a of ["deploy", "update", "pull"] as const)
    assert.equal(plan(a, [up, down, fresh]).skipped.length, 0);
});

test("plan skips Stacks whose Server cannot be reached", () => {
  const { run, skipped } = plan("deploy", [row("up", {})], (server) =>
    server === "e" ? "one cannot be reached." : "",
  );
  assert.equal(run.length, 0);
  assert.equal(skipped[0].reason, "one cannot be reached.");
});

test("steps use the single actions' endpoints", () => {
  assert.deepEqual(steps("update", 3), [
    { action: "deploy", body: { version: 3, services: [], pull: true } },
  ]);
  assert.deepEqual(
    steps("restart", 3).map((s) => s.action),
    ["stop", "start"],
  );
  assert.deepEqual(steps("pull", 2), [
    { action: "pull", body: { version: 2, services: [] } },
  ]);
  assert.deepEqual(gateKinds("restart"), ["compose.stop", "compose.start"]);
  assert.deepEqual(gateKinds("update"), ["compose.deploy"]);
});

test("selections and the leading action", () => {
  const a = row("a", undefined, { updates: true }),
    b = row("b", undefined, { drift: 2 }),
    c = row("c");
  assert.deepEqual(withUpdates([a, b, c]), ["a"]);
  assert.deepEqual(drifted([a, b, c]), ["b"]);
  assert.equal(suggested([b, a]), "update");
  assert.equal(suggested([b, c]), "deploy");
});

test("runLimited keeps at most the limit in flight and can stop", async () => {
  let inFlight = 0,
    most = 0;
  const done: number[] = [];
  await runLimited([1, 2, 3, 4, 5, 6, 7], 3, async (n) => {
    inFlight++;
    most = Math.max(most, inFlight);
    await new Promise((r) => setTimeout(r, 5));
    done.push(n);
    inFlight--;
  });
  assert.equal(most, 3);
  assert.equal(done.length, 7);
  const ran: number[] = [];
  await runLimited(
    [1, 2, 3, 4],
    1,
    async (n) => {
      ran.push(n);
    },
    () => ran.length >= 2,
  );
  assert.deepEqual(ran, [1, 2]);
});

test("errors and failures", () => {
  assert.equal(
    lastLine("Pulling\nCompose up failed: exit 1\n\n"),
    "Compose up failed: exit 1",
  );
  assert.equal(lastLine(undefined), "");
  assert.ok(refused(403) && refused(409) && refused(423));
  assert.ok(!refused(400) && !refused(undefined));
});
