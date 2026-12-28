import { assert, test } from "../observe/lib/testing";
import { cleanStep, isDestructive, stepProblems } from "./planModel";
import {
  currentStep,
  duration,
  isStale,
  objectiveText,
  runStatus,
  runsLink,
  safeLink,
  stagesOf,
  stepStatus,
  type Run,
  type RunStep,
} from "./runModel";

function step(
  id: string,
  stageIndex: number,
  state: RunStep["state"],
): RunStep {
  return {
    stepId: id,
    title: id,
    type: "action",
    stage: "Stage " + stageIndex,
    stageIndex,
    rollback: false,
    state,
    attempt: 1,
    tries: 1,
    owner: "",
    optional: false,
    destructive: false,
    replaces: "",
    message: "",
    link: "",
    doneBy: "",
    retriedBy: "",
    startedAt: null,
    finishedAt: null,
    deadline: null,
    notBefore: null,
    dependsOn: [],
    evidence: [],
    instructions: "",
    canComplete: false,
    skipBy: "",
    snapshot: "",
    stillRunning: false,
  };
}

function run(steps: RunStep[], next: Run["next"]): Run {
  return {
    id: "r1",
    planId: "p1",
    planName: "Shop",
    planVersion: 1,
    state: "running",
    mode: "forward",
    kind: "live",
    environment: "",
    reason: "Outage",
    breakGlass: false,
    startedBy: "admin",
    createdAt: "",
    startedAt: null,
    finishedAt: null,
    done: 0,
    outcome: "",
    approvalId: "",
    version: 1,
    steps,
    events: [],
    next,
    measured: { elapsedSeconds: 0, rtoMinutes: 0, services: [] },
    hasRollback: false,
    canAct: true,
  };
}

test("durations read in hours, minutes and seconds", () => {
  assert.equal(duration(42), "42 s");
  assert.equal(duration(125), "2 min 5 s");
  assert.equal(duration(3 * 3600 + 120), "3 h 2 min");
  assert.equal(duration(-5), "0 s");
});

test("measured times say how they compare with the RTO", () => {
  const base = { key: "server:a", name: "alpha", rtoMinutes: 60 };
  assert.equal(
    objectiveText({ ...base, seconds: 600, within: true }),
    "Back after 10 min 0 s, within the RTO of 60 min",
  );
  assert.equal(
    objectiveText({ ...base, seconds: 4000, within: false }),
    "Back after 1 h 6 min, over the RTO of 60 min",
  );
  assert.equal(
    objectiveText({ ...base, seconds: null, within: null }),
    "Not back yet",
  );
});

test("the current step is the one the next action names", () => {
  const r = run(
    [
      step("a", 0, "succeeded"),
      step("b", 0, "running"),
      step("c", 1, "decision"),
    ],
    {
      kind: "decide",
      stepId: "c",
      text: "",
    },
  );
  assert.equal(currentStep(r)?.stepId, "c");
  assert.equal(
    currentStep({ ...r, next: { kind: "wait", stepId: "", text: "" } })?.stepId,
    "b",
  );
  assert.deepEqual(
    stagesOf(r).map((s) => s.steps.length),
    [2, 1],
  );
});

test("run states read in words", () => {
  assert.deepEqual(runStatus("attention"), ["Needs Someone", "bad"]);
  assert.deepEqual(runStatus("rolled_back"), ["Rolled Back", "neutral"]);
});

test("only links inside WeManageIt are followed", () => {
  assert.equal(safeLink("#Executions?job=1"), "#Executions?job=1");
  assert.equal(safeLink("https://example.com/x"), "");
  assert.equal(safeLink("javascript:alert(1)"), "");
  assert.equal(runsLink("a b"), "#Recovery%20runs?run=a%20b");
});

test("new step fields are kept only where they apply", () => {
  const s = cleanStep({
    id: "s",
    type: "wait",
    title: "Wait",
    minutes: 5,
    retries: 3,
    destructive: true,
    replaces: "x",
    owner: " alice ",
  });
  assert.equal(s.retries, undefined);
  assert.equal(s.destructive, undefined);
  assert.equal(s.replaces, undefined);
  assert.equal(s.owner, "alice");
  const r = cleanStep({
    id: "r",
    type: "restore",
    title: "Restore",
    restoreMode: "replace",
    replaces: "The shop files",
  });
  assert.equal(isDestructive(r), true);
  assert.equal(r.replaces, "The shop files");
  assert.equal(isDestructive({ ...r, restoreMode: "" }), false);
});

test("step problems check the new fields", () => {
  const ok = {
    id: "n",
    type: "notify" as const,
    title: "Tell",
    instructions: "Fail-over started",
  };
  assert.deepEqual(stepProblems(ok), []);
  assert.equal(stepProblems({ ...ok, instructions: "" }).length, 1);
  assert.equal(stepProblems({ ...ok, when: "vars.site == b" }).length, 0);
  assert.equal(stepProblems({ ...ok, when: "site is b" }).length, 1);
  assert.equal(stepProblems({ ...ok, owner: "not a name" }).length, 1);
  assert.equal(stepProblems({ ...ok, retries: 9 }).length, 1);
});

test("rollback mode, skipped steps and stale data read honestly", () => {
  assert.equal(runStatus("running", "rollback")[0], "Rolling Back");
  assert.equal(runStatus("finished_skipped")[0], "Finished with Skipped Steps");
  assert.equal(stepStatus("skipped", "engine")[0], "Skipped After a Failure");
  assert.equal(stepStatus("skipped", "person")[0], "Skipped");
  assert.equal(isStale(0, 31_000), true);
  assert.equal(isStale(0, 10_000), false);
});
