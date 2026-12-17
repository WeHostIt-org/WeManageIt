import { assert, test } from "../observe/lib/testing";
import {
  applySuggestion,
  cleanStep,
  changeText,
  moveStage,
  moveStep,
  newID,
  planStatus,
  plansLink,
  refName,
  removeStep,
  stepProblems,
  variablesIn,
  waitCandidates,
  type Definition,
} from "./planModel";

function plan(): Definition {
  return {
    variables: [{ name: "domain", value: "shop.example.test" }],
    environments: [],
    stages: [
      {
        id: "stage-1",
        name: "Data",
        steps: [
          {
            id: "db",
            type: "manual",
            title: "Database",
            instructions: "Restore it",
          },
        ],
      },
      {
        id: "stage-2",
        name: "Apps",
        steps: [
          {
            id: "app",
            type: "manual",
            title: "App",
            instructions: "Start it",
            dependsOn: ["db"],
          },
          {
            id: "web",
            type: "manual",
            title: "Web",
            instructions: "Open {{vars.domain}}",
          },
        ],
      },
    ],
  };
}

test("moving a step by buttons does what a drag does", () => {
  const d = moveStep(plan(), { stage: 1, index: 1 }, { stage: 1, index: 0 });
  assert.deepEqual(
    d.stages[1].steps.map((s) => s.id),
    ["web", "app"],
  );
  // Into an earlier stage: a wait for a later step is dropped.
  const e = moveStep(plan(), { stage: 0, index: 0 }, { stage: 1, index: 2 });
  assert.deepEqual(e.stages[0].steps, []);
  assert.equal(e.stages[1].steps[0].dependsOn?.[0], "db");
  const f = moveStep(plan(), { stage: 1, index: 0 }, { stage: 0, index: 0 });
  assert.equal(f.stages[0].steps[0].id, "app");
  assert.equal(f.stages[0].steps[0].dependsOn?.[0], "db");
  const g = moveStage(plan(), 1, -1);
  assert.equal(g.stages[0].id, "stage-2");
  assert.equal(g.stages[0].steps[0].dependsOn, undefined);
  // The original is untouched.
  assert.equal(plan().stages[0].steps.length, 1);
});

test("removing a step removes the waits for it", () => {
  const d = removeStep(plan(), "db");
  assert.equal(d.stages[1].steps[0].dependsOn, undefined);
});

test("waits and suggestions keep the order", () => {
  assert.deepEqual(
    waitCandidates(plan(), "app").map((s) => s.id),
    ["db", "web"],
  );
  assert.deepEqual(
    waitCandidates(plan(), "db").map((s) => s.id),
    [],
  );
  const d = applySuggestion(plan(), { step: "web", after: "app", reason: "" });
  assert.deepEqual(d.stages[1].steps[1].dependsOn, ["app"]);
  const same = plan();
  assert.equal(
    applySuggestion(same, { step: "db", after: "web", reason: "" }),
    same,
  );
});

test("steps keep only their type's fields", () => {
  const s = cleanStep({
    id: "x",
    type: "wait",
    title: " Wait ",
    credential: "c",
    item: "i",
    minutes: 10,
  });
  assert.deepEqual(s, { id: "x", type: "wait", title: "Wait", minutes: 10 });
  assert.equal(
    stepProblems({ id: "x", type: "restore", title: "R" }).length,
    1,
  );
  assert.equal(stepProblems({ id: "x", type: "manual", title: "" }).length, 2);
  assert.deepEqual(variablesIn(plan().stages[1].steps[1]), ["domain"]);
});

test("labels", () => {
  assert.equal(newID(plan(), "step"), "step-1");
  assert.equal(newID(plan(), "stage"), "stage-3");
  assert.deepEqual(
    planStatus({
      archived: false,
      pending: null,
      publishedVersion: 0,
      changed: true,
    }),
    ["Draft", "neutral"],
  );
  assert.deepEqual(
    planStatus({
      archived: false,
      pending: {},
      publishedVersion: 1,
      changed: true,
    }),
    ["Waiting for Approval", "warn"],
  );
  assert.deepEqual(
    planStatus({
      archived: false,
      pending: null,
      publishedVersion: 2,
      changed: false,
    }),
    ["Version 2", "good"],
  );
  assert.equal(
    changeText({
      kind: "changed",
      of: "step",
      id: "a",
      name: "App",
      fields: ["title", "target"],
    }),
    "Step App changed: title, target",
  );
  assert.equal(
    refName(
      { "credential:c": { name: "", missing: true, usable: false } },
      [],
      "credential",
      "c",
    ),
    "Missing",
  );
  assert.equal(
    refName({}, [{ id: "c", name: "Login" }], "credential", "c"),
    "Login",
  );
  assert.equal(plansLink("a b"), "#Recovery%20plans?plan=a%20b");
});
